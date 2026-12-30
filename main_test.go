package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

var (
	e2eBuildOnce sync.Once
	e2eBinDir    string
	e2eBinPath   string
	e2eBuildErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if e2eBinDir != "" {
		_ = os.RemoveAll(e2eBinDir)
	}
	os.Exit(code)
}

func skipIfNoE2E(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping E2E test in short mode")
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("skipping E2E test on headless Linux without DISPLAY or WAYLAND_DISPLAY")
	}
}

func ensureE2EBinary(t *testing.T) string {
	t.Helper()
	e2eBuildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "livery-e2e-bin-*")
		if err != nil {
			e2eBuildErr = err
			return
		}
		e2eBinDir = dir
		name := "livery-e2e"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		outPath := filepath.Join(dir, name)
		var manifest struct {
			URLSchemes []string `json:"urlSchemes"`
		}
		b, err := os.ReadFile("mygo.json")
		if err != nil {
			e2eBuildErr = err
			return
		}
		if err := json.Unmarshal(b, &manifest); err != nil {
			e2eBuildErr = err
			return
		}
		// Mirror the scheme metadata linked by mygo build, without installing an OS handler.
		schemes := "-X github.com/egoist/mygo.packageURLSchemes=" + strings.Join(manifest.URLSchemes, ",")
		cmd := exec.Command("go", "build", "-tags", "e2e", "-ldflags", schemes, "-o", outPath, ".")
		if out, err := cmd.CombinedOutput(); err != nil {
			e2eBuildErr = fmt.Errorf("go build -tags e2e failed: %w\n%s", err, string(out))
			return
		}
		e2eBinPath = outPath
	})
	if e2eBuildErr != nil {
		t.Fatal(e2eBuildErr)
	}
	return e2eBinPath
}

type autoWindow struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Focused bool   `json:"focused"`
	Visible bool   `json:"visible"`
}

type autoNode struct {
	ID      string   `json:"id"`
	Parent  string   `json:"parent"`
	Role    string   `json:"role"`
	Key     any      `json:"key"`
	Label   string   `json:"label"`
	Value   string   `json:"value"`
	States  []string `json:"states"`
	Actions []string `json:"actions"`
}

func (n autoNode) keyString() string {
	if n.Key == nil {
		return ""
	}
	return fmt.Sprint(n.Key)
}

func (n autoNode) hasAction(act string) bool {
	return slices.Contains(n.Actions, act)
}

type e2eHarness struct {
	t       *testing.T
	dataDir string
	desktop *e2eDesktop
	proc    *e2eProcess
	conn    net.Conn
	reader  *bufio.Reader
	nextID  atomic.Int64
	winID   int64
}

type e2eLaunchOptions struct {
	args         []string
	extraEnv     []string
	setupDataDir func(dataDir string)
}

func launchE2EApp(t *testing.T, settings model.AppSettings, args ...string) *e2eHarness {
	t.Helper()
	return launchE2EAppWith(t, settings, e2eLaunchOptions{args: args})
}

func launchE2EAppWith(t *testing.T, settings model.AppSettings, opts e2eLaunchOptions) *e2eHarness {
	t.Helper()
	skipIfNoE2E(t)
	binPath := ensureE2EBinary(t)

	dataDir := t.TempDir()
	// Keep Unix socket path short for Windows AF_UNIX sun_path (108-byte limit).
	sockDir, err := os.MkdirTemp("", "liv-*")
	if err != nil {
		t.Fatalf("create socket temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "a.sock")

	// Own the mixed port as well as the controller. No test traffic can
	// reach a proxy installed on the host or leave through its default port.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "test proxy has no upstream", http.StatusBadGateway)
	}))
	t.Cleanup(proxy.Close)
	settings.MixedPort = proxy.Listener.Addr().(*net.TCPAddr).Port
	settingsBytes, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "settings.json"), settingsBytes, 0o600); err != nil {
		t.Fatalf("write settings.json: %v", err)
	}
	if opts.setupDataDir != nil {
		opts.setupDataDir(dataDir)
	}

	desktop, err := newE2EDesktop()
	if err != nil {
		t.Fatalf("create isolated E2E desktop: %v", err)
	}
	t.Cleanup(func() { _ = desktop.Close() })

	env := append(os.Environ(),
		"LIVERY_DATA_DIR="+dataDir,
		"MYGO_AUTOMATION="+sockPath,
	)
	env = append(env, opts.extraEnv...)
	proc, err := startE2EProcess(desktop, binPath, env, opts.args...)
	if err != nil {
		t.Fatalf("start livery e2e binary: %v", err)
	}

	h := &e2eHarness{
		t:       t,
		dataDir: dataDir,
		desktop: desktop,
		proc:    proc,
	}
	t.Cleanup(func() {
		if h.conn != nil {
			_ = h.conn.Close()
		}
		if h.proc != nil {
			_ = h.proc.Kill()
			_ = h.proc.Wait()
		}
	})

	deadline := time.Now().Add(15 * time.Second)
	for {
		conn, err := net.Dial("unix", sockPath)
		if err == nil {
			h.conn = conn
			h.reader = bufio.NewReader(conn)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for automation socket %s: %v", sockPath, err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	for {
		wins := h.windows()
		for _, w := range wins {
			if w.Title == "Livery" && w.Kind == "content" {
				h.winID = w.ID
				return h
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for Livery window, saw %+v", wins)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (h *e2eHarness) call(method string, params any) (json.RawMessage, error) {
	h.t.Helper()
	id := h.nextID.Add(1)
	req := map[string]any{
		"id":     id,
		"method": method,
	}
	if params != nil {
		req["params"] = params
	}
	line, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	_ = h.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := h.conn.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	_ = h.conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	respLine, err := h.reader.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respLine, &resp); err != nil {
		return nil, fmt.Errorf("decode %s response: %w (%s)", method, err, strings.TrimSpace(string(respLine)))
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("%s (%s): %s", method, resp.Error.Code, resp.Error.Message)
	}
	return resp.Result, nil
}

func (h *e2eHarness) mustCall(method string, params any) json.RawMessage {
	h.t.Helper()
	res, err := h.call(method, params)
	if err != nil {
		h.t.Fatalf("%v", err)
	}
	return res
}

func (h *e2eHarness) windows() []autoWindow {
	h.t.Helper()
	raw := h.mustCall("windows", nil)
	var res struct {
		Windows []autoWindow `json:"windows"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		h.t.Fatalf("decode windows: %v", err)
	}
	return res.Windows
}

func (h *e2eHarness) tree() []autoNode {
	h.t.Helper()
	raw := h.mustCall("tree", map[string]any{"window": h.winID})
	var res struct {
		Nodes []autoNode `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		h.t.Fatalf("decode tree: %v", err)
	}
	return res.Nodes
}

func (h *e2eHarness) idle(timeoutMs int) {
	h.t.Helper()
	_, _ = h.call("idle", map[string]any{"window": h.winID, "timeout": timeoutMs})
}

func (h *e2eHarness) pressKey(key string) {
	h.t.Helper()
	h.mustCall("act", map[string]any{
		"window": h.winID,
		"key":    key,
		"action": "press",
	})
	h.idle(2000)
}

func (h *e2eHarness) setValueKey(key, text string) {
	h.t.Helper()
	h.mustCall("act", map[string]any{
		"window": h.winID,
		"key":    key,
		"action": "setValue",
		"text":   text,
	})
	h.idle(2000)
}

func (h *e2eHarness) pressLabel(label string) {
	h.t.Helper()
	nodes := h.waitUntil(5*time.Second, fmt.Sprintf("pressable label %q", label), func(nodes []autoNode) bool {
		_, ok := findPressableByLabel(nodes, label)
		return ok
	})
	node, _ := findPressableByLabel(nodes, label)
	h.press(node)
}

// press scrolls node into view and presses it, then lets the app settle.
func (h *e2eHarness) press(node autoNode) {
	h.t.Helper()
	_, _ = h.call("act", map[string]any{
		"window": h.winID,
		"id":     node.ID,
		"action": "scrollIntoView",
	})
	h.mustCall("act", map[string]any{
		"window": h.winID,
		"id":     node.ID,
		"action": "press",
	})
	h.idle(2000)
}

// pressLabelWithin presses the element labeled label inside the element keyed key, once it can
// be pressed. Several controls of a page may show one label, as the settings' "跟随配置" options
// do: while the one meant is disabled, pressLabel would press another's.
func (h *e2eHarness) pressLabelWithin(key, label string) {
	h.t.Helper()
	var target autoNode
	h.waitUntil(5*time.Second, fmt.Sprintf("pressable label %q within %q", label, key), func(nodes []autoNode) bool {
		scope, ok := findByKey(nodes, key)
		if !ok {
			return false
		}
		parents := make(map[string]string, len(nodes))
		for _, n := range nodes {
			parents[n.ID] = n.Parent
		}
		for _, n := range nodes {
			if n.Label != label || !n.hasAction("press") || slices.Contains(n.States, "disabled") {
				continue
			}
			for id := n.Parent; id != ""; id = parents[id] {
				if id == scope.ID {
					target = n
					return true
				}
			}
		}
		return false
	})
	h.press(target)
}

func (h *e2eHarness) waitUntil(timeout time.Duration, desc string, pred func([]autoNode) bool) []autoNode {
	h.t.Helper()
	deadline := time.Now().Add(timeout)
	var last []autoNode
	for {
		last = h.tree()
		if pred(last) {
			return last
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s; visible texts: %v", desc, collectTexts(last))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (h *e2eHarness) readSettings() model.AppSettings {
	h.t.Helper()
	b, err := os.ReadFile(filepath.Join(h.dataDir, "settings.json"))
	if err != nil {
		h.t.Fatalf("read settings.json: %v", err)
	}
	var s model.AppSettings
	if err := json.Unmarshal(b, &s); err != nil {
		h.t.Fatalf("unmarshal settings.json: %v", err)
	}
	return s
}

func (h *e2eHarness) pressKeyVisible(key string) {
	h.t.Helper()
	var target autoNode
	h.waitUntil(5*time.Second, fmt.Sprintf("enabled pressable key %q", key), func(nodes []autoNode) bool {
		n, ok := findByKey(nodes, key)
		if !ok || !n.hasAction("press") || slices.Contains(n.States, "disabled") {
			return false
		}
		target = n
		return true
	})
	h.press(target)
}

func nodeTextWithin(nodes []autoNode, key string) string {
	scope, ok := findByKey(nodes, key)
	if !ok {
		return ""
	}
	if scope.Label != "" {
		return scope.Label
	}
	parents := make(map[string]string, len(nodes))
	for _, n := range nodes {
		parents[n.ID] = n.Parent
	}
	var parts []string
	for _, n := range nodes {
		if n.Label == "" {
			continue
		}
		for id := n.Parent; id != ""; id = parents[id] {
			if id == scope.ID {
				parts = append(parts, n.Label)
				break
			}
		}
	}
	return strings.Join(parts, " ")
}

func hasNodeText(nodes []autoNode, substr string) bool {
	for _, n := range nodes {
		if strings.Contains(n.Label, substr) || strings.Contains(n.Value, substr) {
			return true
		}
	}
	return false
}

func findByKey(nodes []autoNode, key string) (autoNode, bool) {
	for _, n := range nodes {
		if n.keyString() == key {
			return n, true
		}
	}
	return autoNode{}, false
}

func findPressableByLabel(nodes []autoNode, label string) (autoNode, bool) {
	for _, n := range nodes {
		if n.Label == label && n.hasAction("press") {
			return n, true
		}
	}
	return autoNode{}, false
}

func collectTexts(nodes []autoNode) []string {
	var out []string
	for _, n := range nodes {
		if n.Label != "" {
			out = append(out, fmt.Sprintf("%s[%s]", n.Role, n.Label))
		} else if n.Value != "" {
			out = append(out, fmt.Sprintf("%s=%s", n.Role, n.Value))
		}
	}
	return out
}

func baseTestSettings(apiPort int) model.AppSettings {
	s := model.DefaultSettings()
	s.ClashAPIHost = "127.0.0.1"
	s.ClashAPIPort = apiPort
	s.AutoStartCore = false
	s.ProxyGuard = false
	s.SystemProxyEnabled = false
	s.TUNEnabled = false
	s.Language = model.LangZH
	s.ThemeMode = model.ThemeLight
	s.CloseAction = model.CloseQuit
	return s
}

type mockMihomo struct {
	server *httptest.Server
	port   int

	mu                   sync.Mutex
	mode                 string
	allowLAN             bool
	mixedPort            int
	cacheFlushes         []string
	groupSelected        map[string]string
	selectedAtDisconnect []string
	tun                  map[string]any // the TUN state /configs reports, when set
}

func startMockMihomo(t *testing.T) *mockMihomo {
	t.Helper()
	m := &mockMihomo{
		mode: "rule",
		groupSelected: map[string]string{
			"选择节点":      "HK-01",
			"Streaming": "US-01",
			"GLOBAL":    "选择节点",
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /cache/{cache}/flush", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.cacheFlushes = append(m.cacheFlushes, r.PathValue("cache"))
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"meta":    true,
			"version": "v1.19.34",
		})
	})
	mux.HandleFunc("/configs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			var body struct {
				Mode      string `json:"mode"`
				AllowLAN  *bool  `json:"allow-lan"`
				MixedPort *int   `json:"mixed-port"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.mu.Lock()
			if body.Mode != "" {
				m.mode = body.Mode
			}
			if body.AllowLAN != nil {
				m.allowLAN = *body.AllowLAN
			}
			if body.MixedPort != nil {
				m.mixedPort = *body.MixedPort
			}
			m.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		m.mu.Lock()
		config := map[string]any{"mode": m.mode, "allow-lan": m.allowLAN}
		if m.mixedPort != 0 {
			config["mixed-port"] = m.mixedPort
		}
		if m.tun != nil {
			config["tun"] = m.tun
		}
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(config)
	})
	mux.HandleFunc("/proxies", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		selMain := m.groupSelected["选择节点"]
		selStream := m.groupSelected["Streaming"]
		selGlobal := m.groupSelected["GLOBAL"]
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"proxies": map[string]any{
				"GLOBAL": map[string]any{
					"name": "GLOBAL",
					"type": "Selector",
					"now":  selGlobal,
					"all":  []string{"选择节点", "Streaming"},
				},
				"选择节点": map[string]any{
					"name": "选择节点",
					"type": "Selector",
					"now":  selMain,
					"all":  []string{"HK-01", "JP-01"},
				},
				"Streaming": map[string]any{
					"name": "Streaming",
					"type": "Selector",
					"now":  selStream,
					"all":  []string{"US-01", "SG-01"},
				},
				"HK-01": map[string]any{
					"name":    "HK-01",
					"type":    "VLESS",
					"udp":     true,
					"history": []map[string]any{{"delay": 45}},
				},
				"JP-01": map[string]any{
					"name":    "JP-01",
					"type":    "Trojan",
					"udp":     true,
					"history": []map[string]any{{"delay": 180}},
				},
				"US-01": map[string]any{
					"name":    "US-01",
					"type":    "VLESS",
					"udp":     false,
					"history": []map[string]any{{"delay": 0}},
				},
				"SG-01": map[string]any{
					"name":    "SG-01",
					"type":    "Hysteria2",
					"udp":     true,
					"history": []map[string]any{{"delay": 65}},
				},
			},
		})
	})
	mux.HandleFunc("/proxies/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		groupName, _ := url.PathUnescape(strings.TrimPrefix(r.URL.Path, "/proxies/"))
		var body struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.Lock()
		m.groupSelected[groupName] = body.Name
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/connections", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			m.mu.Lock()
			m.selectedAtDisconnect = append(m.selectedAtDisconnect, m.groupSelected["选择节点"])
			m.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// Mimic real Mihomo: /connections returns memory: 0 while real memory arrives via /memory stream.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"downloadTotal": 204800,
			"uploadTotal":   40960,
			"memory":        0,
			"connections": []map[string]any{
				{
					"id": "conn-1",
					"metadata": map[string]any{
						"network":         "tcp",
						"type":            "mixed",
						"sourceIP":        "127.0.0.1",
						"sourcePort":      "54321",
						"destinationIP":   "93.184.216.34",
						"destinationPort": "443",
						"host":            "example.com",
					},
					"upload":   512,
					"download": 2048,
					"start":    time.Now().Add(-10 * time.Second).Format(time.RFC3339),
					"chains":   []string{"HK-01", "选择节点"},
					"rule":     "DomainSuffix",
				},
				{"id": "conn-2", "metadata": map[string]any{"host": "second.example"}, "download": 12, "start": time.Now().Format(time.RFC3339)},
			},
		})
	})
	mux.HandleFunc("/memory", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("{\"inuse\":0,\"oslimit\":0}\n"))
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(40 * time.Millisecond):
		}
		_, _ = w.Write([]byte("{\"inuse\":53420032,\"oslimit\":0}\n"))
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("/traffic", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("{\"up\":1024,\"down\":4096}\n"))
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("GET /dns/query", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Status": 0,
			"Answer": []map[string]any{{"name": r.URL.Query().Get("name") + ".", "type": 1, "TTL": 1, "data": "198.18.0.7"}},
		})
	})
	mux.HandleFunc("/rules", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"rules": []map[string]any{
				{
					"type":    "DomainSuffix",
					"payload": "google.com",
					"proxy":   "选择节点",
				},
			},
		})
	})

	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)

	u, err := url.Parse(m.server.URL)
	if err != nil {
		t.Fatalf("parse mock server url: %v", err)
	}
	m.port, _ = strconv.Atoi(u.Port())
	return m
}

func TestE2ENavigationStoppedStateAndQuit(t *testing.T) {
	stopped := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(stopped.Close)
	h := launchE2EApp(t, baseTestSettings(stopped.Listener.Addr().(*net.TCPAddr).Port))

	h.waitUntil(5*time.Second, "overview stopped state", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "Livery") &&
			hasNodeText(nodes, "未运行") &&
			hasNodeText(nodes, "实时流量趋势 (60s)")
	})

	pages := []struct {
		navKey     string
		expectText string
	}{
		{"nav-proxies", "Mihomo 核心未运行"},
		{"nav-map", "启动核心后显示流量去往的出口"},
		{"nav-profiles", "Default Profile"},
		{"nav-connections", "活跃连接"},
		{"nav-rules", "生效路由规则"},
		{"nav-logs", "Livery initialized"},
		{"nav-settings", "外观与桌面行为"},
	}

	for _, tc := range pages {
		h.pressKey(tc.navKey)
		h.waitUntil(5*time.Second, fmt.Sprintf("page %s contains %q", tc.navKey, tc.expectText), func(nodes []autoNode) bool {
			return hasNodeText(nodes, tc.expectText)
		})
	}

	if !hasNodeText(h.tree(), "应用更新") {
		t.Fatalf("expected OTA update card on settings page")
	}

	// Verify closing window in close_action=quit cleanly exits the process.
	_, _ = h.call("act", map[string]any{"window": h.winID, "key": "win-close", "action": "press"})
	done := make(chan error, 1)
	go func() { done <- h.proc.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected clean app exit on close, got: %v", err)
		}
		h.proc = nil // already waited
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for app to exit after pressing win-close")
	}
}

func TestE2EClashSubscriptionLaunches(t *testing.T) {
	skipIfNoE2E(t)
	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/subscription" || r.URL.Query().Get("token") != "a+b" {
			http.NotFound(w, r)
			return
		}
		downloads.Add(1)
		fmt.Fprintln(w, "proxies: []\nrules:\n  - MATCH,DIRECT")
	}))
	t.Cleanup(server.Close)
	link := func(name string) string {
		return "clash://install-config?" + url.Values{
			"url":  {server.URL + "/subscription?token=a%2Bb&id=" + url.QueryEscape(name)},
			"name": {name},
		}.Encode()
	}
	settings := baseTestSettings(server.Listener.Addr().(*net.TCPAddr).Port)
	settings.SilentStart = true
	h := launchE2EApp(t, settings, link("冷启动订阅"))
	h.waitUntil(5*time.Second, "cold launch subscription", func(nodes []autoNode) bool { return hasNodeText(nodes, "冷启动订阅") })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := runE2EProcess(ctx, h.desktop, h.proc.path, h.proc.env, link("冷启动订阅"), link("运行中订阅")); err != nil {
		t.Fatalf("forward launch: %v", err)
	}
	h.waitUntil(5*time.Second, "forwarded subscription", func(nodes []autoNode) bool { return hasNodeText(nodes, "运行中订阅") })
	if downloads.Load() != 2 {
		t.Fatalf("expected two distinct subscription downloads, got %d", downloads.Load())
	}
}

func TestE2EMihomoAttachedMemoryProxiesRulesAndSettings(t *testing.T) {
	mock := startMockMihomo(t)
	settings := baseTestSettings(mock.port)
	settings.CloseConnectionsOnSwitch = true
	settings.FlushDNSOnNetworkChange = false // Manual flush assertions are independent of host networking.
	h := launchE2EApp(t, settings)

	// 1. Overview attaches to external mock Mihomo and renders streamed /memory (50.95 MB) despite /connections memory=0.
	h.waitUntil(8*time.Second, "attached Mihomo overview with streamed core memory", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "已接管") &&
			hasNodeText(nodes, "Mihomo v1.19.34") &&
			hasNodeText(nodes, "核心 50.95 MB")
	})

	h.pressKey("ov-check-quality")
	h.waitUntil(5*time.Second, "quality check reports the mock proxy refusal", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "出口信息查询失败") && hasNodeText(nodes, "ChatGPT") && hasNodeText(nodes, "未收到响应")
	})
	h.pressKey("quality-close")

	// Switch proxy mode on Overview and verify PATCH /configs hits mock Mihomo.
	h.pressLabel("全局")
	deadline := time.Now().Add(5 * time.Second)
	for {
		mock.mu.Lock()
		mode := mock.mode
		mock.mu.Unlock()
		if mode == "global" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected mock Mihomo mode updated to global, got %q", mode)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 2. Proxies: group ordering, accordion expand/collapse, node selection, Collapse All.
	h.pressKey("nav-proxies")
	nodes := h.waitUntil(8*time.Second, "proxies groups and nodes loaded", func(nodes []autoNode) bool {
		_, hasHK := findByKey(nodes, "node-选择节点-HK-01")
		_, hasJP := findByKey(nodes, "node-选择节点-JP-01")
		_, hasMain := findByKey(nodes, "grp-toggle-选择节点")
		_, hasStream := findByKey(nodes, "grp-toggle-Streaming")
		return hasMain && hasStream && hasHK && hasJP
	})
	if _, hasSG := findByKey(nodes, "node-Streaming-SG-01"); hasSG {
		t.Fatalf("expected collapsed second group node SG-01 to be hidden initially")
	}

	h.pressKey("node-选择节点-HK-01")
	h.pressKey("node-选择节点-JP-01")
	deadline = time.Now().Add(5 * time.Second)
	for {
		mock.mu.Lock()
		closed := slices.Clone(mock.selectedAtDisconnect)
		mock.mu.Unlock()
		if slices.Equal(closed, []string{"JP-01"}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected one disconnect after switching to JP-01, got %v", closed)
		}
		time.Sleep(50 * time.Millisecond)
	}

	h.pressKey("grp-toggle-Streaming")
	h.waitUntil(5*time.Second, "Streaming group expanded showing SG-01", func(nodes []autoNode) bool {
		_, ok := findByKey(nodes, "node-Streaming-SG-01")
		return ok
	})
	h.pressKey("px-hide-timeouts")
	h.waitUntil(5*time.Second, "timed-out member hidden", func(nodes []autoNode) bool {
		_, healthy := findByKey(nodes, "node-Streaming-SG-01")
		_, failed := findByKey(nodes, "node-Streaming-US-01")
		return healthy && !failed
	})
	h.pressKey("node-Streaming-SG-01")
	deadline = time.Now().Add(5 * time.Second)
	for {
		mock.mu.Lock()
		sel := mock.groupSelected["Streaming"]
		mock.mu.Unlock()
		if sel == "SG-01" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected Streaming selected node updated to SG-01, got %q", sel)
		}
		time.Sleep(50 * time.Millisecond)
	}

	h.pressLabel("全部展开")
	h.waitUntil(5*time.Second, "all proxy groups expanded including GLOBAL", func(nodes []autoNode) bool {
		_, hasGlobalNode := findByKey(nodes, "node-GLOBAL-选择节点")
		return hasGlobalNode
	})

	h.pressLabel("全部折叠")
	h.waitUntil(5*time.Second, "all proxy groups collapsed", func(nodes []autoNode) bool {
		_, hasHK := findByKey(nodes, "node-选择节点-HK-01")
		_, hasSG := findByKey(nodes, "node-Streaming-SG-01")
		_, hasGlobalNode := findByKey(nodes, "node-GLOBAL-选择节点")
		_, hasMain := findByKey(nodes, "grp-toggle-选择节点")
		_, hasStream := findByKey(nodes, "grp-toggle-Streaming")
		return !hasHK && !hasSG && !hasGlobalNode && hasMain && hasStream
	})

	// 2b. Exit map: in global mode traffic leaves by what GLOBAL resolves to, plus the node the
	// mocked connection passes through, each placed by its name.
	h.pressKey("nav-map")
	h.waitUntil(8*time.Second, "exit map lists the exits in use with their places", func(nodes []autoNode) bool {
		_, hasGlobal := findByKey(nodes, "exit-GLOBAL")
		_, hasConn := findByKey(nodes, "exit-node:HK-01")
		_, hasStreaming := findByKey(nodes, "exit-Streaming")
		return hasGlobal && hasConn && !hasStreaming &&
			hasNodeText(nodes, "日本 · GLOBAL") &&
			hasNodeText(nodes, "香港 · 选择节点")
	})

	// 3. Connections page displays mocked active connection.
	h.pressKey("nav-connections")
	h.waitUntil(5*time.Second, "active connection rendered", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "example.com:443")
	})
	for _, first := range []string{"conn-rule-conn-2", "conn-rule-conn-1"} {
		h.pressLabel("下行")
		h.waitUntil(5*time.Second, "connections sorted by download", func(nodes []autoNode) bool {
			for _, n := range nodes {
				if strings.HasPrefix(n.keyString(), "conn-rule-") {
					return n.keyString() == first
				}
			}
			return false
		})
	}
	h.pressKey("conn-rule-conn-1")
	h.pressLabel("拦截")

	// 4. Rules page displays mock Mihomo rules and persists a custom rule via modal.
	h.pressKey("nav-rules")
	h.waitUntil(5*time.Second, "mock Mihomo rule rendered", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "google.com")
	})
	h.pressLabel("添加自定义规则")
	h.waitUntil(5*time.Second, "rule modal input visible", func(nodes []autoNode) bool {
		_, ok := findByKey(nodes, "rule-pat-in")
		return ok
	})
	h.setValueKey("rule-pat-in", "openai.com")
	h.pressLabel("添加并应用")
	h.waitUntil(5*time.Second, "custom rule rendered in rules page", func(nodes []autoNode) bool {
		_, editing := findByKey(nodes, "rule-pat-in")
		return !editing && hasNodeText(nodes, "openai.com")
	})
	s := h.readSettings()
	if len(s.CustomRules) != 2 || s.CustomRules[0].Pattern != "example.com" || s.CustomRules[0].Outbound != "block" || s.CustomRules[1].Pattern != "openai.com" {
		t.Fatalf("expected connection and manual rules persisted, got %+v", s.CustomRules)
	}

	// 5. Settings page: switch language to English and theme to Dark, verify persistence.
	h.pressKey("nav-settings")
	h.setValueKey("delay-timeout", "12000")
	h.pressKey("save-delay-timeout")
	h.pressLabel("低内存")
	mock.mu.Lock()
	mock.mixedPort = s.MixedPort
	mock.mu.Unlock()
	h.pressKey("set-allow-lan")
	h.waitUntil(5*time.Second, "confirmed Allow LAN change", func(nodes []autoNode) bool {
		node, ok := findByKey(nodes, "set-allow-lan")
		return ok && slices.Contains(node.States, "checked") && !slices.Contains(node.States, "disabled")
	})
	testProxy := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(testProxy.Close)
	newPort := testProxy.Listener.Addr().(*net.TCPAddr).Port
	h.setValueKey("set-mixed-port", strconv.Itoa(newPort))
	h.pressLabel("应用端口与核心设置")
	h.waitUntil(5*time.Second, "mixed port change", func(_ []autoNode) bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return mock.mixedPort == newPort
	})
	h.pressKey("dns-cache-flush")
	h.waitUntil(5*time.Second, "DNS and Fake-IP flush", func(_ []autoNode) bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return slices.Equal(mock.cacheFlushes, []string{"dns", "fakeip"}) && mock.allowLAN && mock.mixedPort == newPort
	})
	if saved := h.readSettings(); !saved.AllowLAN || saved.MixedPort != newPort {
		t.Fatalf("inbound settings were not persisted: allow-lan=%t mixed-port=%d", saved.AllowLAN, saved.MixedPort)
	}
	if saved := h.readSettings(); saved.DelayTestTimeoutMs != 12000 || !saved.HideTimedOutNodes || saved.GeoDataLoader != "memconservative" {
		t.Fatalf("preferences after UI changes: timeout=%d hide=%v loader=%q", saved.DelayTestTimeoutMs, saved.HideTimedOutNodes, saved.GeoDataLoader)
	}
	for _, choice := range []struct{ label, mode string }{{"redir-host", "redir-host"}, {"fake-ip", "fake-ip"}, {"跟随配置", ""}} {
		h.pressLabelWithin("set-dns-mode-"+s.ActiveProfileID, choice.label)
		h.waitUntil(5*time.Second, "persisted DNS mode "+choice.label, func(_ []autoNode) bool {
			b, err := os.ReadFile(filepath.Join(h.dataDir, "profiles.json"))
			var profiles []model.Profile
			if err != nil || json.Unmarshal(b, &profiles) != nil {
				return false
			}
			for _, p := range profiles {
				if p.ID == s.ActiveProfileID {
					return p.Override.DNSMode == choice.mode
				}
			}
			return false
		})
	}
	h.pressLabel("English")
	h.waitUntil(5*time.Second, "English settings heading", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "Appearance & Behavior")
	})
	h.pressLabel("Dark")
	deadline = time.Now().Add(5 * time.Second)
	for {
		s = h.readSettings()
		if s.Language == model.LangEN && s.ThemeMode == model.ThemeDark {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected language=en and theme_mode=dark persisted, got lang=%q theme=%q", s.Language, s.ThemeMode)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 6. Detach external core from header button.
	h.pressLabel("Detach")
	h.waitUntil(5*time.Second, "header action reverts to Start", func(nodes []autoNode) bool {
		_, ok := findPressableByLabel(nodes, "Start")
		return ok
	})
	h.pressKey("nav-overview")
	h.waitUntil(5*time.Second, "overview displays Stopped after detach", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "Stopped")
	})
}

func TestE2ETUNColdStartResetAndDownloadSource(t *testing.T) {
	stopped := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(stopped.Close)

	settings := baseTestSettings(stopped.Listener.Addr().(*net.TCPAddr).Port)
	settings.TUNEnabled = true
	settings.DownloadSource = model.DownloadSourceCN
	h := launchE2EApp(t, settings)

	h.waitUntil(5*time.Second, "overview renders canonical TUN Mode card without old relaunch banner", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "TUN 模式") && !hasNodeText(nodes, "以管理员身份重启")
	})

	if runtime.GOOS == "windows" && !core.IsElevated() {
		h.waitUntil(5*time.Second, "cold start resets persisted TUNEnabled without Core Service", func(_ []autoNode) bool {
			return !h.readSettings().TUNEnabled
		})
	}

	h.pressKey("nav-settings")
	h.waitUntil(5*time.Second, "settings renders unified Download Source without legacy geo source block", func(nodes []autoNode) bool {
		hasSource := hasNodeText(nodes, "资源下载源") && !hasNodeText(nodes, "数据库下载源") && !hasNodeText(nodes, "自定义数据库下载源")
		if runtime.GOOS == "windows" {
			_, hasInstall := findByKey(nodes, "svc-install")
			return hasSource && hasNodeText(nodes, "提权服务") && hasInstall
		}
		return hasSource
	})

	for _, tc := range []struct {
		label string
		want  model.DownloadSource
	}{
		{"GitHub 直连", model.DownloadSourceGitHub},
		{"国内镜像", model.DownloadSourceCN},
	} {
		h.pressLabelWithin("set-download-source", tc.label)
		h.waitUntil(5*time.Second, "persisted download_source "+string(tc.want), func(_ []autoNode) bool {
			return h.readSettings().DownloadSource == tc.want
		})
	}
}

func TestE2EOverviewModeStatusAndExitMapAutoSelect(t *testing.T) {
	var mu sync.Mutex
	mode := "rule"
	groupSelected := map[string]string{
		"节点选择":      "自动选择",
		"自动选择":      "剩余流量：100GB",
		"Streaming": "失效节点",
		"GLOBAL":    "不可达全局",
	}
	groupMembers := map[string][]string{
		"节点选择":      {"自动选择", "剩余流量：100GB", "🇭🇰 香港 01", "🇺🇸 洛杉矶 02"},
		"自动选择":      {"剩余流量：100GB", "🇺🇸 洛杉矶 02", "🇭🇰 香港 01"},
		"Streaming": {"失效节点", "DIRECT", "🇺🇸 洛杉矶 02", "🇸🇬 新加坡 03"},
		"GLOBAL":    {"不可达全局", "DIRECT", "🇺🇸 洛杉矶 02", "🇯🇵 东京 01"},
	}
	realDelays := map[string]int{
		"剩余流量：100GB": 0,
		"失效节点":       0,
		"不可达全局":      0,
		"🇭🇰 香港 01":   38,
		"🇸🇬 新加坡 03":  52,
		"🇯🇵 东京 01":   60,
		"🇺🇸 洛杉矶 02":  170,
	}
	nodeDelays := map[string]int{
		"DIRECT": 5,
	}
	var testedGroups []string
	var selectCalls [][2]string

	nodePayload := func(name, typ string) map[string]any {
		p := map[string]any{"name": name, "type": typ, "udp": true}
		if d, ok := nodeDelays[name]; ok {
			p["history"] = []map[string]any{{"delay": d}}
			p["alive"] = d > 0
		}
		return p
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"meta": true, "version": "v1.19.34"})
	})
	mux.HandleFunc("/configs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			var body struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if body.Mode != "" {
				mode = body.Mode
			}
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mu.Lock()
		curMode := mode
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"mode": curMode})
	})
	mux.HandleFunc("/proxies", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		proxies := map[string]any{
			"节点选择": map[string]any{
				"name": "节点选择",
				"type": "Selector",
				"now":  groupSelected["节点选择"],
				"all":  groupMembers["节点选择"],
			},
			"自动选择": map[string]any{
				"name": "自动选择",
				"type": "URLTest",
				"now":  groupSelected["自动选择"],
				"all":  groupMembers["自动选择"],
			},
			"Streaming": map[string]any{
				"name": "Streaming",
				"type": "Selector",
				"now":  groupSelected["Streaming"],
				"all":  groupMembers["Streaming"],
			},
			"GLOBAL": map[string]any{
				"name": "GLOBAL",
				"type": "Selector",
				"now":  groupSelected["GLOBAL"],
				"all":  groupMembers["GLOBAL"],
			},
			"DIRECT":     nodePayload("DIRECT", "Direct"),
			"剩余流量：100GB": nodePayload("剩余流量：100GB", "Trojan"),
			"失效节点":       nodePayload("失效节点", "Trojan"),
			"不可达全局":      nodePayload("不可达全局", "Trojan"),
			"🇭🇰 香港 01":   nodePayload("🇭🇰 香港 01", "Trojan"),
			"🇸🇬 新加坡 03":  nodePayload("🇸🇬 新加坡 03", "Shadowsocks"),
			"🇯🇵 东京 01":   nodePayload("🇯🇵 东京 01", "Trojan"),
			"🇺🇸 洛杉矶 02":  nodePayload("🇺🇸 洛杉矶 02", "Vmess"),
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"proxies": proxies})
	})
	mux.HandleFunc("GET /group/{group}/delay", func(w http.ResponseWriter, r *http.Request) {
		groupName := r.PathValue("group")
		mu.Lock()
		testedGroups = append(testedGroups, groupName)
		members, ok := groupMembers[groupName]
		if !ok {
			mu.Unlock()
			http.NotFound(w, r)
			return
		}
		delays := make(map[string]int)
		var visit func(string)
		visit = func(name string) {
			if sub, isGroup := groupMembers[name]; isGroup {
				for _, m := range sub {
					visit(m)
				}
				return
			}
			if name == "DIRECT" {
				return
			}
			d := realDelays[name]
			nodeDelays[name] = d
			if d > 0 {
				delays[name] = d
			}
		}
		for _, m := range members {
			visit(m)
		}
		if groupName == "自动选择" {
			best, bestDelay := "", 0
			for _, m := range members {
				if d := delays[m]; d > 0 && (best == "" || d < bestDelay) {
					best, bestDelay = m, d
				}
			}
			if best != "" {
				groupSelected["自动选择"] = best
			}
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(delays)
	})
	mux.HandleFunc("PUT /proxies/{group}", func(w http.ResponseWriter, r *http.Request) {
		groupName := r.PathValue("group")
		var body struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		groupSelected[groupName] = body.Name
		selectCalls = append(selectCalls, [2]string{groupName, body.Name})
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/connections", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"downloadTotal": 0,
			"uploadTotal":   0,
			"memory":        0,
			"connections":   []any{},
		})
	})
	mux.HandleFunc("/traffic", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if f, ok := w.(http.Flusher); ok {
			_, _ = w.Write([]byte("{\"up\":0,\"down\":0}\n"))
			f.Flush()
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("/memory", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if f, ok := w.(http.Flusher); ok {
			_, _ = w.Write([]byte("{\"inuse\":16777216,\"oslimit\":0}\n"))
			f.Flush()
		}
		<-r.Context().Done()
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	h := launchE2EApp(t, baseTestSettings(port))

	// 1. Rule mode: overview map auto-tests the URLTest group and auto-switches
	// the unreachable Streaming selector, while overview status resolves to the lowest-latency HK leaf node.
	h.waitUntil(8*time.Second, "rule mode auto-selects lowest latency reachable nodes and updates overview", func(nodes []autoNode) bool {
		mu.Lock()
		autoNow := groupSelected["自动选择"]
		streamNow := groupSelected["Streaming"]
		mu.Unlock()
		return hasNodeText(nodes, "已接管") &&
			hasNodeText(nodes, "🇭🇰 香港 01") &&
			autoNow == "🇭🇰 香港 01" &&
			streamNow == "🇸🇬 新加坡 03"
	})

	// 2. Exit map page lists only the auto-selected reachable lowest-latency nodes.
	h.pressKey("nav-map")
	h.waitUntil(8*time.Second, "map page displays auto-selected reachable exits", func(nodes []autoNode) bool {
		_, hasMain := findByKey(nodes, "exit-节点选择")
		_, hasStream := findByKey(nodes, "exit-Streaming")
		return hasMain && hasStream &&
			hasNodeText(nodes, "🇭🇰 香港 01 · 香港 · 节点选择、自动选择") &&
			hasNodeText(nodes, "🇸🇬 新加坡 03 · 新加坡 · Streaming") &&
			!hasNodeText(nodes, "剩余流量：100GB") &&
			!hasNodeText(nodes, "失效节点")
	})

	// 3. Switch to Global mode on Overview: GLOBAL auto-switches away from its unreachable
	// default to the lowest-latency Tokyo node and Overview status updates accordingly.
	h.pressKey("nav-overview")
	h.pressLabelWithin("ov-mode-seg", "全局")
	h.waitUntil(8*time.Second, "global mode auto-selects GLOBAL node and updates overview status", func(nodes []autoNode) bool {
		mu.Lock()
		curMode := mode
		globalNow := groupSelected["GLOBAL"]
		mu.Unlock()
		return curMode == "global" &&
			globalNow == "🇯🇵 东京 01" &&
			hasNodeText(nodes, "🇯🇵 东京 01")
	})

	h.pressKey("nav-map")
	h.waitUntil(5*time.Second, "map page in global mode shows auto-selected GLOBAL exit", func(nodes []autoNode) bool {
		_, hasGlobal := findByKey(nodes, "exit-GLOBAL")
		_, hasMain := findByKey(nodes, "exit-节点选择")
		return hasGlobal && !hasMain &&
			hasNodeText(nodes, "🇯🇵 东京 01 · 东京 · GLOBAL") &&
			!hasNodeText(nodes, "不可达全局")
	})

	// 4. Switch to Direct mode on Overview: Overview status shows DIRECT and Map shows direct notice.
	h.pressKey("nav-overview")
	h.pressLabelWithin("ov-mode-seg", "直连")
	h.waitUntil(5*time.Second, "direct mode shows DIRECT on overview status", func(nodes []autoNode) bool {
		mu.Lock()
		curMode := mode
		mu.Unlock()
		return curMode == "direct" && hasNodeText(nodes, "DIRECT")
	})

	h.pressKey("nav-map")
	h.waitUntil(5*time.Second, "map page in direct mode explains direct routing", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "直连模式下流量不经过代理出口")
	})

	// 5. Switch back to Rule mode: Overview status restores to the resolved rule leaf node.
	h.pressKey("nav-overview")
	h.pressLabelWithin("ov-mode-seg", "规则")
	h.waitUntil(5*time.Second, "switching back to rule mode restores resolved rule node", func(nodes []autoNode) bool {
		mu.Lock()
		curMode := mode
		mu.Unlock()
		return curMode == "rule" && hasNodeText(nodes, "🇭🇰 香港 01")
	})

	mu.Lock()
	gotTested := slices.Clone(testedGroups)
	gotSelected := slices.Clone(selectCalls)
	mu.Unlock()
	if !slices.Contains(gotTested, "自动选择") || !slices.Contains(gotTested, "Streaming") || !slices.Contains(gotTested, "GLOBAL") {
		t.Fatalf("expected group delay tests for 自动选择, Streaming, and GLOBAL; got %v", gotTested)
	}
	if !slices.Contains(gotSelected, [2]string{"Streaming", "🇸🇬 新加坡 03"}) || !slices.Contains(gotSelected, [2]string{"GLOBAL", "🇯🇵 东京 01"}) {
		t.Fatalf("expected auto SelectProxy switches for Streaming and GLOBAL; got %v", gotSelected)
	}
}

func (h *e2eHarness) replaceEditorText(text string) {
	h.t.Helper()
	if _, err := h.call("act", map[string]any{
		"window": h.winID,
		"key":    "editor-view",
		"action": "setValue",
		"text":   text,
	}); err == nil {
		h.idle(1500)
		return
	}
	h.mustCall("act", map[string]any{
		"window": h.winID,
		"key":    "editor-view",
		"action": "focus",
	})
	h.idle(500)
	h.mustCall("input", map[string]any{
		"window": h.winID,
		"events": []map[string]any{
			{"type": "key", "key": "CmdOrCtrl+A"},
			{"type": "key", "key": "Backspace"},
			{"type": "text", "text": text},
		},
	})
	h.waitUntil(3*time.Second, "editor buffer updated", func(nodes []autoNode) bool {
		ed, ok := findByKey(nodes, "editor-view")
		return ok && ed.Value == text
	})
}

func TestE2EExtensionScriptsWorkflow(t *testing.T) {
	stopped := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(stopped.Close)

	settings := baseTestSettings(stopped.Listener.Addr().(*net.TCPAddr).Port)
	h := launchE2EApp(t, settings)
	origMixedPort := h.readSettings().MixedPort

	// 1. Profiles page renders the Global Script bar and opens the shared editor with starter template.
	h.pressKey("nav-profiles")
	h.waitUntil(5*time.Second, "global script bar visible", func(nodes []autoNode) bool {
		_, hasToggle := findByKey(nodes, "global-script-toggle")
		_, hasEdit := findByKey(nodes, "global-script-edit")
		return hasToggle && hasEdit && hasNodeText(nodes, "全局扩展脚本") && hasNodeText(nodes, "未启用")
	})

	h.pressKey("global-script-edit")
	h.waitUntil(5*time.Second, "script editor modal open with starter template", func(nodes []autoNode) bool {
		ed, ok := findByKey(nodes, "editor-view")
		_, hasImport := findByKey(nodes, "editor-import-file")
		_, hasEnable := findByKey(nodes, "editor-script-enable")
		return ok && hasImport && hasEnable && strings.Contains(ed.Value, "function main(config, profileName)")
	})

	// 2. Broken script is rejected inline without closing modal or enabling Global Script.
	h.pressKey("editor-script-enable")
	h.replaceEditorText(`function main(config) { throw new Error("e2e-boom"); }`)
	h.pressKey("editor-save")
	h.waitUntil(5*time.Second, "invalid script shows inline error", func(nodes []autoNode) bool {
		_, stillOpen := findByKey(nodes, "editor-view")
		return stillOpen && hasNodeText(nodes, "e2e-boom")
	})
	if h.readSettings().GlobalScriptEnabled {
		t.Fatal("expected GlobalScriptEnabled to remain false after validation error")
	}

	// 3. Valid Global Script saves, persists, overrides mixed-port & tun.stack, and logs via console.log.
	globalScript := `function main(config, profileName) { console.log("e2e-global-ok", profileName); config["mixed-port"] = 17899; config.tun = { enable: true, stack: "gvisor" }; config.rules = ["DOMAIN-SUFFIX,global.example,DIRECT", ...(config.rules || [])]; return config; }`
	h.replaceEditorText(globalScript)
	h.pressKey("editor-save")
	h.waitUntil(5*time.Second, "valid global script saved and enabled", func(nodes []autoNode) bool {
		_, open := findByKey(nodes, "editor-view")
		return !open && hasNodeText(nodes, "已启用") && h.readSettings().GlobalScriptEnabled
	})

	// 4. Add a Profile Script on the active profile to verify Global -> Profile chaining.
	activeID := h.readSettings().ActiveProfileID
	h.pressKey("prof-script-" + activeID)
	h.waitUntil(5*time.Second, "profile script editor open", func(nodes []autoNode) bool {
		_, ok := findByKey(nodes, "editor-view")
		return ok && hasNodeText(nodes, "编辑扩展脚本:")
	})
	h.pressKey("editor-script-enable")
	profileScript := `function main(config) { config["log-level"] = "debug"; config.rules = ["DOMAIN-SUFFIX,profile.example,DIRECT", ...(config.rules || [])]; return config; }`
	h.replaceEditorText(profileScript)
	h.pressKey("editor-save")
	h.waitUntil(5*time.Second, "profile script saved with card badge", func(nodes []autoNode) bool {
		_, open := findByKey(nodes, "editor-view")
		return !open && hasNodeText(nodes, "脚本")
	})

	// 5. Runtime Config preview reflects both scripts' overrides while preserving the tun.enable gate.
	h.pressKey("profiles-runtime-preview")
	nodes := h.waitUntil(5*time.Second, "runtime preview shows script output", func(nodes []autoNode) bool {
		ed, ok := findByKey(nodes, "editor-view")
		return ok && strings.Contains(ed.Value, "global.example") && strings.Contains(ed.Value, "profile.example")
	})
	preview, _ := findByKey(nodes, "editor-view")
	if !strings.Contains(preview.Value, "mixed-port: 17899") ||
		!strings.Contains(preview.Value, "log-level: debug") ||
		!strings.Contains(preview.Value, "stack: gvisor") ||
		!strings.Contains(preview.Value, "enable: false") {
		t.Fatalf("unexpected compiled runtime preview:\n%s", preview.Value)
	}
	h.pressKey("editor-close")
	h.waitUntil(5*time.Second, "runtime preview closed", func(nodes []autoNode) bool {
		_, open := findByKey(nodes, "editor-view")
		return !open
	})

	// 6. Disabling Global Script immediately restores original mixed-port while keeping Profile Script active.
	h.pressKey("global-script-toggle")
	h.waitUntil(5*time.Second, "global script disabled", func(_ []autoNode) bool {
		return !h.readSettings().GlobalScriptEnabled
	})
	h.pressKey("profiles-runtime-preview")
	nodes = h.waitUntil(5*time.Second, "runtime preview restored after disabling global script", func(nodes []autoNode) bool {
		ed, ok := findByKey(nodes, "editor-view")
		return ok && strings.Contains(ed.Value, "profile.example") && !strings.Contains(ed.Value, "global.example")
	})
	preview, _ = findByKey(nodes, "editor-view")
	if !strings.Contains(preview.Value, fmt.Sprintf("mixed-port: %d", origMixedPort)) {
		t.Fatalf("expected original mixed-port %d restored:\n%s", origMixedPort, preview.Value)
	}
	h.pressKey("editor-close")

	// 7. Logs page shows console.log output captured from the moejs sandbox.
	h.pressKey("nav-logs")
	h.waitUntil(5*time.Second, "script console.log entry visible in Logs", func(nodes []autoNode) bool {
		return hasNodeText(nodes, "e2e-global-ok")
	})

	// 8. Settings page persists configurable script timeout.
	h.pressKey("nav-settings")
	h.waitUntil(5*time.Second, "script timeout input visible", func(nodes []autoNode) bool {
		_, ok := findByKey(nodes, "script-timeout")
		return ok
	})
	h.setValueKey("script-timeout", "8000")
	h.pressKey("save-script-timeout")
	h.waitUntil(5*time.Second, "script timeout persisted", func(_ []autoNode) bool {
		return h.readSettings().ScriptTimeoutMs == 8000
	})
}

func buildE2EMihomoArchive(t *testing.T, payload []byte) (binName, assetName string, archiveBytes []byte) {
	t.Helper()
	binName = "mihomo"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	prefix := fmt.Sprintf("mihomo-%s-%s-v1.19.34", runtime.GOOS, runtime.GOARCH)
	var buf bytes.Buffer
	if runtime.GOOS == "windows" {
		zw := zip.NewWriter(&buf)
		w, err := zw.Create(binName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return binName, prefix + ".zip", buf.Bytes()
	}
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return binName, prefix + ".gz", buf.Bytes()
}

func TestE2EDownloadSourceSwitchCancelsAndRestarts(t *testing.T) {
	binName, assetName, archiveData := buildE2EMihomoArchive(t, []byte("e2e-mihomo-binary"))

	var mirrorHang, directHang atomic.Bool
	var mirrorCanceled, directCanceled atomic.Int32
	mirrorStarted := make(chan struct{}, 8)
	directStarted := make(chan struct{}, 8)

	var mirrorSrv, directSrv *httptest.Server
	serveMock := func(baseURL *string, hang *atomic.Bool, started chan struct{}, canceled *atomic.Int32) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if hang.Load() {
				select {
				case started <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				canceled.Add(1)
				return
			}
			switch {
			case r.URL.Path == "/latest":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"tag_name": "v1.19.34",
					"assets": []map[string]any{{
						"name":                 assetName,
						"browser_download_url": *baseURL + "/asset/" + assetName,
					}},
				})
			case strings.HasPrefix(r.URL.Path, "/asset/"):
				_, _ = w.Write(archiveData)
			case strings.HasPrefix(r.URL.Path, "/geo/"):
				_, _ = w.Write([]byte("geo-data:" + filepath.Base(r.URL.Path)))
			default:
				http.NotFound(w, r)
			}
		}
	}

	var mirrorBase, directBase string
	mirrorSrv = httptest.NewServer(serveMock(&mirrorBase, &mirrorHang, mirrorStarted, &mirrorCanceled))
	t.Cleanup(mirrorSrv.Close)
	mirrorBase = mirrorSrv.URL

	directSrv = httptest.NewServer(serveMock(&directBase, &directHang, directStarted, &directCanceled))
	t.Cleanup(directSrv.Close)
	directBase = directSrv.URL

	stopped := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(stopped.Close)

	settings := baseTestSettings(stopped.Listener.Addr().(*net.TCPAddr).Port)
	settings.DownloadSource = model.DownloadSourceCN
	h := launchE2EAppWith(t, settings, e2eLaunchOptions{
		extraEnv: []string{
			"LIVERY_E2E_MIHOMO_MIRROR_URL=" + mirrorSrv.URL + "/latest",
			"LIVERY_E2E_MIHOMO_DIRECT_URL=" + directSrv.URL + "/latest",
			"LIVERY_E2E_GEO_MIRROR_BASE=" + mirrorSrv.URL + "/geo",
			"LIVERY_E2E_GEO_DIRECT_BASE=" + directSrv.URL + "/geo",
		},
	})

	h.pressKey("nav-settings")
	h.waitUntil(5*time.Second, "settings download source rendered", func(nodes []autoNode) bool {
		_, ok := findByKey(nodes, "set-download-source")
		return ok
	})

	// 1. Mihomo download: CN Mirror stalls -> switch to GitHub Direct cancels CN immediately and completes via direct.
	mirrorHang.Store(true)
	directHang.Store(false)
	h.pressKeyVisible("btn-install-core")
	select {
	case <-mirrorStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for CN mirror Mihomo download request")
	}

	h.pressLabelWithin("set-download-source", "GitHub 直连")
	binPath := filepath.Join(h.dataDir, "bin", binName)
	h.waitUntil(8*time.Second, "CN mirror canceled and GitHub direct Mihomo install completed", func(nodes []autoNode) bool {
		btn, ok := findByKey(nodes, "btn-install-core")
		if !ok || slices.Contains(btn.States, "disabled") {
			return false
		}
		data, err := os.ReadFile(binPath)
		return err == nil && string(data) == "e2e-mihomo-binary" && mirrorCanceled.Load() >= 1
	})
	if h.readSettings().DownloadSource != model.DownloadSourceGitHub {
		t.Fatalf("expected persisted DownloadSource github, got %q", h.readSettings().DownloadSource)
	}

	// 2. GeoIP update: GitHub Direct stalls -> switch to CN Mirror cancels Direct immediately and completes via mirror.
	mirrorHang.Store(false)
	directHang.Store(true)
	h.pressKeyVisible("btn-update-geo")
	select {
	case <-directStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for GitHub direct GeoIP download request")
	}

	h.pressLabelWithin("set-download-source", "国内镜像")
	geoDir := core.GeoDataDir(h.dataDir)
	h.waitUntil(8*time.Second, "GitHub direct GeoIP canceled and CN mirror GeoIP update completed", func(nodes []autoNode) bool {
		if directCanceled.Load() < 1 || !hasNodeText(nodes, "4/4 就绪") {
			return false
		}
		for _, name := range []string{"geoip.metadb", "geoip.dat", "geosite.dat", "GeoLite2-ASN.mmdb"} {
			if _, err := os.Stat(filepath.Join(geoDir, name)); err != nil {
				return false
			}
		}
		return true
	})
	if h.readSettings().DownloadSource != model.DownloadSourceCN {
		t.Fatalf("expected persisted DownloadSource cn, got %q", h.readSettings().DownloadSource)
	}
}

func TestE2ESettingsDirtyStateAndFollowProfileValues(t *testing.T) {
	stopped := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(stopped.Close)

	settings := baseTestSettings(stopped.Listener.Addr().(*net.TCPAddr).Port)
	h := launchE2EAppWith(t, settings, e2eLaunchOptions{
		setupDataDir: func(dataDir string) {
			pm, err := profile.NewManager(dataDir)
			if err != nil {
				t.Fatalf("seed profile manager: %v", err)
			}
			prof, ok := pm.ActiveProfile()
			if !ok {
				t.Fatal("expected seeded default profile")
			}
			explicitYAML := `proxies: []
tcp-concurrent: true
ipv6: false
geodata-loader: standard
dns:
  enable: true
  enhanced-mode: redir-host
rules:
  - MATCH,DIRECT
`
			if err := pm.WriteProfileRaw(prof.ID, []byte(explicitYAML)); err != nil {
				t.Fatalf("seed active profile YAML: %v", err)
			}
		},
	})

	origPort := h.readSettings().MixedPort
	h.pressKey("nav-settings")

	// 1. Clean state: Apply buttons disabled, no unsaved hint, follow-profile badges display real values without "当前：".
	h.waitUntil(5*time.Second, "clean settings with follow-profile badges", func(nodes []autoNode) bool {
		coreBtn, hasCore := findByKey(nodes, "apply-core-settings")
		tunBtn, hasTUN := findByKey(nodes, "apply-tun-settings")
		return hasCore && hasTUN &&
			slices.Contains(coreBtn.States, "disabled") &&
			slices.Contains(tunBtn.States, "disabled") &&
			!hasNodeText(nodes, "有未保存修改") &&
			!hasNodeText(nodes, "当前：") &&
			nodeTextWithin(nodes, "badge-eff-dns") == "redir-host" &&
			nodeTextWithin(nodes, "badge-eff-tcp") == "开启" &&
			nodeTextWithin(nodes, "badge-eff-ipv6") == "关闭" &&
			nodeTextWithin(nodes, "badge-eff-geoloader") == "标准"
	})

	// 2. Mutate port -> dirty hint appears and Apply button enables (TUN button stays disabled); revert -> disabled again.
	h.setValueKey("set-mixed-port", strconv.Itoa(origPort+7))
	h.waitUntil(5*time.Second, "port dirty enables Apply button and shows unsaved chip", func(nodes []autoNode) bool {
		coreBtn, hasCore := findByKey(nodes, "apply-core-settings")
		tunBtn, hasTUN := findByKey(nodes, "apply-tun-settings")
		_, hasHint := findByKey(nodes, "unsaved-core-ports")
		return hasCore && hasTUN &&
			!slices.Contains(coreBtn.States, "disabled") &&
			slices.Contains(tunBtn.States, "disabled") &&
			hasHint
	})

	h.setValueKey("set-mixed-port", strconv.Itoa(origPort))
	h.waitUntil(5*time.Second, "reverting port re-disables Apply button and hides unsaved chip", func(nodes []autoNode) bool {
		coreBtn, hasCore := findByKey(nodes, "apply-core-settings")
		_, hasHint := findByKey(nodes, "unsaved-core-ports")
		return hasCore && slices.Contains(coreBtn.States, "disabled") && !hasHint
	})

	// 3. Edit TUN MTU -> scoped TUN Apply saves and returns to disabled.
	h.setValueKey("set-tun-mtu", "1500")
	h.waitUntil(5*time.Second, "TUN MTU dirty enables Apply TUN button", func(nodes []autoNode) bool {
		tunBtn, ok := findByKey(nodes, "apply-tun-settings")
		_, hasHint := findByKey(nodes, "unsaved-tun")
		return ok && !slices.Contains(tunBtn.States, "disabled") && hasHint
	})
	h.pressKeyVisible("apply-tun-settings")
	h.waitUntil(5*time.Second, "TUN MTU persisted and Apply TUN button re-disabled", func(nodes []autoNode) bool {
		tunBtn, ok := findByKey(nodes, "apply-tun-settings")
		_, hasHint := findByKey(nodes, "unsaved-tun")
		return ok && slices.Contains(tunBtn.States, "disabled") && !hasHint && h.readSettings().TUNMTU == 1500
	})

	// 4. Enable Global Script overriding dns.enhanced-mode and ipv6 -> Settings badges reflect script overrides.
	h.pressKey("nav-profiles")
	h.pressKey("global-script-edit")
	h.waitUntil(5*time.Second, "script editor modal open", func(nodes []autoNode) bool {
		_, ok := findByKey(nodes, "editor-view")
		return ok
	})
	h.pressKey("editor-script-enable")
	h.replaceEditorText(`function main(config) { config.ipv6 = true; config.dns = { enable: true, "enhanced-mode": "fake-ip" }; return config; }`)
	h.pressKey("editor-save")
	h.waitUntil(5*time.Second, "global script saved", func(nodes []autoNode) bool {
		_, open := findByKey(nodes, "editor-view")
		return !open && h.readSettings().GlobalScriptEnabled
	})

	h.pressKey("nav-settings")
	h.waitUntil(5*time.Second, "settings badges reflect script overrides", func(nodes []autoNode) bool {
		return nodeTextWithin(nodes, "badge-eff-dns") == "脚本: fake-ip" &&
			nodeTextWithin(nodes, "badge-eff-ipv6") == "脚本: 开启" &&
			nodeTextWithin(nodes, "badge-eff-tcp") == "开启"
	})
}

func TestE2EMigrationReconcilesHostLocalState(t *testing.T) {
	stopped := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(stopped.Close)
	apiPort := stopped.Listener.Addr().(*net.TCPAddr).Port

	// 1. Migrated config with LaunchAtLogin=true and missing custom paths auto-restores login and clears stale paths.
	loginStateFile := filepath.Join(t.TempDir(), "login-state.txt")
	missingCore := filepath.Join(t.TempDir(), "other-host", "mihomo.exe")
	missingGeo := filepath.Join(t.TempDir(), "other-host-geo")

	s1 := baseTestSettings(apiPort)
	s1.LaunchAtLogin = true
	s1.MihomoPath = missingCore
	s1.GeoDataDir = missingGeo
	h1 := launchE2EAppWith(t, s1, e2eLaunchOptions{
		extraEnv: []string{
			"LIVERY_E2E_LOGIN_INITIAL=false",
			"LIVERY_E2E_LOGIN_STATE_FILE=" + loginStateFile,
		},
	})

	h1.waitUntil(5*time.Second, "startup auto-restores login and clears missing host paths", func(_ []autoNode) bool {
		persisted := h1.readSettings()
		rawState, err := os.ReadFile(loginStateFile)
		return err == nil &&
			strings.TrimSpace(string(rawState)) == "true" &&
			persisted.LaunchAtLogin &&
			persisted.MihomoPath == "" &&
			persisted.GeoDataDir == ""
	})

	h1.pressKey("nav-settings")
	h1.waitUntil(5*time.Second, "settings UI reflects reconciled paths and active LaunchAtLogin", func(nodes []autoNode) bool {
		loginNode, hasLogin := findByKey(nodes, "set-login")
		corePathNode, hasCore := findByKey(nodes, "set-core-path")
		geoDirNode, hasGeo := findByKey(nodes, "set-geo-dir")
		return hasLogin && hasCore && hasGeo &&
			slices.Contains(loginNode.States, "checked") &&
			corePathNode.Value == "" &&
			geoDirNode.Value == ""
	})

	// 2. When OS login registration fails on startup, LaunchAtLogin resets to false in both disk and UI.
	s2 := baseTestSettings(apiPort)
	s2.LaunchAtLogin = true
	h2 := launchE2EAppWith(t, s2, e2eLaunchOptions{
		extraEnv: []string{
			"LIVERY_E2E_LOGIN_INITIAL=false",
			"LIVERY_E2E_LOGIN_FAIL=1",
		},
	})

	h2.waitUntil(5*time.Second, "failed OS login restore resets persisted LaunchAtLogin to false", func(_ []autoNode) bool {
		return !h2.readSettings().LaunchAtLogin
	})
	h2.pressKey("nav-settings")
	h2.waitUntil(5*time.Second, "settings UI reflects reset LaunchAtLogin switch", func(nodes []autoNode) bool {
		loginNode, ok := findByKey(nodes, "set-login")
		return ok && !slices.Contains(loginNode.States, "checked")
	})
}
