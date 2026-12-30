package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/profile"
)

// capture saves a screenshot of the window to the directory LIVERY_E2E_SCREENSHOT_DIR names,
// when it is set, so that a run can show what the scenario saw.
func (h *e2eHarness) capture(name string) {
	h.t.Helper()
	dir := strings.TrimSpace(os.Getenv("LIVERY_E2E_SCREENSHOT_DIR"))
	if dir == "" {
		return
	}
	h.idle(2000)
	raw := h.mustCall("capture", map[string]any{"window": h.winID})
	var res struct {
		PNG []byte `json:"png"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		h.t.Fatalf("decode capture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), res.PNG, 0o644); err != nil {
		h.t.Fatalf("save screenshot: %v", err)
	}
}

// loopbackInterface returns the name the OS gives its loopback interface, which a test core
// reports as its TUN device so that the check finds it up.
func loopbackInterface(t *testing.T) string {
	t.Helper()
	ifs, err := net.Interfaces()
	if err != nil {
		t.Fatalf("list interfaces: %v", err)
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagLoopback != 0 && ifc.Flags&net.FlagUp != 0 {
			return ifc.Name
		}
	}
	t.Skip("no loopback interface to stand for a TUN device")
	return ""
}

func diagStatus(nodes []autoNode, id string) string { return nodeTextWithin(nodes, "diag-status-"+id) }

func diagCount(nodes []autoNode, kind string) string {
	return nodeTextWithin(nodes, "diag-count-"+kind)
}

// assertNoLeak fails when any text the window shows holds one of secrets.
func assertNoLeak(t *testing.T, nodes []autoNode, secrets ...string) {
	t.Helper()
	for _, n := range nodes {
		for _, secret := range secrets {
			if strings.Contains(n.Label, secret) || strings.Contains(n.Value, secret) {
				t.Fatalf("the window shows %q in %s %q", secret, n.Role, n.Label+n.Value)
			}
		}
	}
}

// waitReports waits for n exported reports in dir and returns their contents, oldest first.
func waitReports(t *testing.T, dir string, n int) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		names, _ := filepath.Glob(filepath.Join(dir, "livery-diagnosis-*.txt"))
		if len(names) >= n {
			slices.Sort(names)
			out := make([]string, len(names))
			for i, name := range names {
				b, err := os.ReadFile(name)
				if err != nil {
					t.Fatalf("read report: %v", err)
				}
				out[i] = string(b)
			}
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d exported reports in %s, found %v", n, dir, names)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestE2ENetworkDiagnosis(t *testing.T) {
	skipIfNoE2E(t)
	mock := startMockMihomo(t)
	loopback := loopbackInterface(t)
	mock.mu.Lock()
	mock.tun = map[string]any{"enable": false, "device": "livery-tun", "stack": "mixed"}
	mock.mu.Unlock()

	// The network check dials this instead of public resolvers, and DNS resolves localhost.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen probe: %v", err)
	}
	t.Cleanup(func() { _ = probe.Close() })
	go func() {
		for {
			conn, err := probe.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	// The subscription refuses access slowly at first, as an expired one does, then serves.
	const (
		token    = "e2eDiagToken7Q2x"
		pathKey  = "e2eDiagPathKey55"
		subUser  = "e2e-diag-user"
		subPass  = "e2eDiagPass9"
		secret   = "e2e-api-secret-91X"
		otherIP  = "10.20.30.40"
		subRoute = "/api/v1/client/"
	)
	var subOK atomic.Bool
	subOK.Store(true) // for the import below
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != subRoute+pathKey || r.URL.Query().Get("token") != token {
			http.NotFound(w, r)
			return
		}
		if !subOK.Load() {
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
			http.Error(w, "token "+token+" expired", http.StatusForbidden)
			return
		}
		fmt.Fprintln(w, "proxies: []\nrules:\n  - MATCH,DIRECT")
	}))
	t.Cleanup(sub.Close)
	subURL, _ := url.Parse(sub.URL)
	subURL.User = url.UserPassword(subUser, subPass)
	subURL.Path = subRoute + pathKey
	subURL.RawQuery = url.Values{"token": {token}}.Encode()

	reportDir := t.TempDir()
	shotDir := strings.TrimSpace(os.Getenv("LIVERY_E2E_SCREENSHOT_DIR"))
	sysproxyFile := filepath.Join(t.TempDir(), "sysproxy.json")
	writeSysproxy := func(server string) {
		b, _ := json.Marshal(map[string]any{"enabled": true, "server": server, "bypass": "localhost"})
		if err := os.WriteFile(sysproxyFile, b, 0o600); err != nil {
			t.Fatalf("write sysproxy state: %v", err)
		}
	}

	settings := baseTestSettings(mock.port)
	settings.ClashAPISecret = secret
	settings.TUNEnabled = true
	h := launchE2EAppWith(t, settings, e2eLaunchOptions{
		extraEnv: []string{
			"LIVERY_E2E_DIAG_PROBES=" + probe.Addr().String(),
			"LIVERY_E2E_DIAG_DNS_HOSTS=localhost",
			"LIVERY_E2E_SYSPROXY_FILE=" + sysproxyFile,
			"LIVERY_E2E_DIAG_REPORT_DIR=" + reportDir,
		},
		setupDataDir: func(dataDir string) {
			pm, err := profile.NewManager(dataDir)
			if err != nil {
				t.Fatalf("seed profile manager: %v", err)
			}
			prof, err := pm.ImportRemote(t.Context(), "诊断测试订阅", subURL.String(), "", false)
			if err != nil {
				t.Fatalf("seed subscription: %v", err)
			}
			if err := pm.SetActive(prof.ID); err != nil {
				t.Fatalf("activate subscription: %v", err)
			}
			// A system proxy left pointing at Livery, which has it off: a stale setting.
			writeSysproxy(fmt.Sprintf("127.0.0.1:%d", pm.Settings().MixedPort))
		},
	})
	subOK.Store(false)
	leaks := []string{token, pathKey, subUser, subPass, secret}

	h.waitUntil(8*time.Second, "attached Mihomo", func(nodes []autoNode) bool { return hasNodeText(nodes, "已接管") })

	// 1. The sidebar offers the diagnosis, apart from the egress quality check.
	nodes := h.waitUntil(5*time.Second, "diagnose entry in the sidebar", func(nodes []autoNode) bool {
		n, ok := findByKey(nodes, "nav-diagnose")
		return ok && strings.Contains(nodeTextWithin(nodes, "nav-diagnose")+n.Label, "诊断")
	})
	if _, ok := findByKey(nodes, "ov-check-quality"); !ok {
		t.Fatal("the overview's egress quality check should stay where it was")
	}
	h.pressKey("nav-diagnose")
	h.waitUntil(5*time.Second, "diagnose page before any run", func(nodes []autoNode) bool {
		export, ok := findByKey(nodes, "diag-export")
		return ok && slices.Contains(export.States, "disabled") &&
			hasNodeText(nodes, "检查客户端和本机网络") && hasNodeText(nodes, "开始检测") &&
			hasNodeText(nodes, "不会修改配置或系统网络设置")
	})
	h.capture("diagnose-0-idle.png")

	// 2. One press runs every check; the slow subscription shows the run in progress.
	h.pressKey("diag-run")
	nodes = h.waitUntil(5*time.Second, "diagnosis in progress", func(nodes []autoNode) bool {
		run, ok := findByKey(nodes, "diag-run")
		return ok && slices.Contains(run.States, "disabled") &&
			strings.Contains(nodeTextWithin(nodes, "diag-verdict"), "正在检测") &&
			strings.Contains(nodeTextWithin(nodes, "diag-progress-text"), "已完成") &&
			diagStatus(nodes, "subscription") == "检测中"
	})
	h.capture("diagnose-1-running.png")

	// 3. Results: what works passes, the stale system proxy, the missing TUN and the refused
	// subscription fail, each with its cause and advice.
	nodes = h.waitUntil(15*time.Second, "diagnosis results", func(nodes []autoNode) bool {
		return strings.Contains(nodeTextWithin(nodes, "diag-progress-text"), "检测完成") &&
			nodeTextWithin(nodes, "diag-verdict") == "发现 3 项异常" && diagCount(nodes, "fail") == "3"
	})
	want := map[string]string{
		"network": "正常", "core": "正常", "controller": "正常", "mixed-port": "正常",
		"system-proxy": "异常", "dns": "正常", "tun": "异常", "subscription": "异常",
	}
	for id, status := range want {
		if got := diagStatus(nodes, id); got != status {
			t.Fatalf("check %s: status %q, want %q; texts %v", id, got, status, collectTexts(nodes))
		}
	}
	if got := diagCount(nodes, "pass"); got != "5" {
		t.Fatalf("pass count %q, want 5", got)
	}
	for _, text := range []string{
		"订阅服务器拒绝访问 (HTTP 403)", "确认订阅没有过期",
		"已开启 TUN 模式，但核心没有启用 TUN", "需要以 root 运行",
		"系统设置仍指向 Livery", "把“系统代理”打开再关闭",
	} {
		if !hasNodeText(nodes, text) {
			t.Fatalf("problems panel lacks %q: %v", text, collectTexts(nodes))
		}
	}
	// A problem's evidence shows once, with its advice, not again in the list of checks.
	if cause := nodeTextWithin(nodes, "diag-cause-system-proxy"); !strings.Contains(cause, "127.0.0.1:") {
		t.Fatalf("system proxy cause should name the address it points at: %q", cause)
	}
	if _, ok := findByKey(nodes, "diag-detail-system-proxy"); ok {
		t.Fatal("the list of checks should not repeat a problem's detail")
	}
	if dns := nodeTextWithin(nodes, "diag-detail-dns"); !strings.Contains(dns, "系统 DNS") || !strings.Contains(dns, "核心 DNS: localhost → 198.18.0.7") {
		t.Fatalf("DNS detail should show both the system's and the core's answers: %q", dns)
	}
	assertNoLeak(t, nodes, leaks...)
	if export, _ := findByKey(nodes, "diag-export"); slices.Contains(export.States, "disabled") {
		t.Fatal("export should be offered once the run is done")
	}
	h.capture("diagnose-2-problems.png")
	if shotDir != "" {
		h.mustCall("input", map[string]any{"window": h.winID, "events": []map[string]any{
			{"type": "pointerMove", "x": 900, "y": 500},
			{"type": "wheel", "x": 900, "y": 500, "dy": 700},
		}})
		h.capture("diagnose-3-all-checks.png")
		h.mustCall("input", map[string]any{"window": h.winID, "events": []map[string]any{
			{"type": "wheel", "x": 900, "y": 500, "dy": -2000},
		}})
	}

	// 4. Fixed: the subscription serves, the core runs TUN, the OS proxy belongs to another
	// program. Running again clears every problem.
	subOK.Store(true)
	mock.mu.Lock()
	mock.tun = map[string]any{"enable": true, "device": loopback, "stack": "mixed"}
	mock.mu.Unlock()
	writeSysproxy(otherIP + ":3128")
	h.pressKey("diag-run")
	nodes = h.waitUntil(15*time.Second, "clean second run", func(nodes []autoNode) bool {
		_, clear := findByKey(nodes, "diag-all-clear")
		return clear && nodeTextWithin(nodes, "diag-verdict") == "未发现异常" &&
			diagCount(nodes, "fail") == "0"
	})
	for id, status := range map[string]string{"subscription": "正常", "tun": "正常", "system-proxy": "跳过"} {
		if got := diagStatus(nodes, id); got != status {
			t.Fatalf("after the fix, check %s: status %q, want %q", id, got, status)
		}
	}
	h.capture("diagnose-4-clean.png")
	if !strings.Contains(nodeTextWithin(nodes, "diag-summary-system-proxy"), "其他程序") {
		t.Fatalf("system proxy summary: %q", nodeTextWithin(nodes, "diag-summary-system-proxy"))
	}

	// 5. Export: redacted by default, IP addresses masked; kept only when asked.
	h.pressKey("diag-export")
	reports := waitReports(t, reportDir, 1)
	report := reports[0]
	for _, text := range []string{"Livery 网络诊断报告", "未发现异常", "[正常] 远程订阅可达性", "[跳过] 系统代理", "x.x.x.x", "已隐藏订阅地址"} {
		if !strings.Contains(report, text) {
			t.Fatalf("report lacks %q:\n%s", text, report)
		}
	}
	for _, leak := range append(slices.Clone(leaks), otherIP, sub.URL) {
		if strings.Contains(report, leak) {
			t.Fatalf("report leaks %q:\n%s", leak, report)
		}
	}
	time.Sleep(1100 * time.Millisecond) // the next report's name, stamped to the second, differs
	h.pressKey("diag-keep-ip")
	h.pressKey("diag-export")
	reports = waitReports(t, reportDir, 2)
	if !strings.Contains(reports[1], otherIP) {
		t.Fatalf("a report keeping addresses should show %s:\n%s", otherIP, reports[1])
	}
	for _, leak := range leaks {
		if strings.Contains(reports[1], leak) {
			t.Fatalf("report keeping addresses still leaks %q", leak)
		}
	}

	// 6. Errors are redacted too: with the subscription server gone, the connection error
	// names neither its address nor its credentials.
	sub.Close()
	h.pressKey("diag-run")
	nodes = h.waitUntil(15*time.Second, "subscription unreachable", func(nodes []autoNode) bool {
		return strings.Contains(nodeTextWithin(nodes, "diag-progress-text"), "检测完成") &&
			diagStatus(nodes, "subscription") == "异常"
	})
	cause := nodeTextWithin(nodes, "diag-cause-subscription")
	if !strings.Contains(cause, "refused") && !strings.Contains(cause, "拒绝") {
		t.Fatalf("subscription cause should tell the connection was refused: %q", cause)
	}
	assertNoLeak(t, nodes, leaks...)
	time.Sleep(1100 * time.Millisecond)
	h.pressKey("diag-export")
	reports = waitReports(t, reportDir, 3)
	for _, leak := range leaks {
		if strings.Contains(reports[2], leak) {
			t.Fatalf("report of the failed run leaks %q:\n%s", leak, reports[2])
		}
	}

	// 7. The page speaks English when the interface does.
	h.pressKey("nav-settings")
	h.pressLabel("English")
	h.pressKey("nav-diagnose")
	h.waitUntil(5*time.Second, "English diagnosis page", func(nodes []autoNode) bool {
		return nodeTextWithin(nodes, "diag-verdict") == "1 problem found" && hasNodeText(nodes, "Needs attention") &&
			hasNodeText(nodes, "What to try") && diagStatus(nodes, "subscription") == "Problem"
	})
}
