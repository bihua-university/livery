package profile

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/bihua-university/livery/internal/model"
)

var testProbe = model.ExitProbe{Port: 17999, Username: "livery", Password: "secret"}

func TestCompileMihomoOpensTheExitProbe(t *testing.T) {
	raw := []byte(`proxies:
  - {name: HK-01, type: socks5, server: 1.1.1.1, port: 1080}
proxy-providers:
  airport: {type: http, url: "https://example.com/sub", path: ./airport.yaml}
proxy-groups:
  - {name: Proxy, type: select, proxies: [HK-01]}
  - {name: LIVERY-PROBE, type: select, proxies: [DIRECT]}
listeners:
  - {name: socks-in, type: socks, port: 10808}
  - {name: livery-exit-probe, type: http, port: 1}
rules:
  - MATCH,Proxy
`)
	out, err := compileMihomo(raw, model.Profile{}, model.DefaultSettings(), testProbe, mihomoScripts{})
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}

	var probes []map[string]any
	for _, g := range toSlice(cfg["proxy-groups"]) {
		if g := g.(map[string]any); g["name"] == model.ExitProbeGroup {
			probes = append(probes, g)
		}
	}
	if len(probes) != 1 {
		t.Fatalf("want one probe group, the profile's own replaced, got %v", probes)
	}
	group := probes[0]
	if group["type"] != "select" || group["include-all"] != true || !slices.Equal(strSlice(group["proxies"]), []string{"DIRECT"}) {
		t.Fatalf("the probe group should hold DIRECT and every node and provider: %v", group)
	}

	listeners := toSlice(cfg["listeners"])
	if len(listeners) != 2 || listeners[0].(map[string]any)["name"] != "socks-in" {
		t.Fatalf("the profile's own listeners should stay and a stale probe entry go: %v", listeners)
	}
	entry := listeners[1].(map[string]any)
	if entry["name"] != "livery-exit-probe" || entry["type"] != "mixed" || entry["listen"] != "127.0.0.1" ||
		intVal(entry["port"]) != testProbe.Port || entry["proxy"] != model.ExitProbeGroup || entry["udp"] != false {
		t.Fatalf("unexpected probe entry: %v", entry)
	}
	users := toSlice(entry["users"])
	if len(users) != 1 || users[0].(map[string]any)["username"] != "livery" || users[0].(map[string]any)["password"] != "secret" {
		t.Fatalf("the probe entry should ask for its own login: %v", entry["users"])
	}
	if !slices.Equal(strSlice(cfg["rules"]), []string{"DOMAIN-SUFFIX,ts.net,DIRECT", "IP-CIDR,100.64.0.0/10,DIRECT,no-resolve", "IP-CIDR6,fd7a:115c:a1e0::/48,DIRECT,no-resolve", "MATCH,Proxy"}) {
		t.Fatalf("the probe entry should need no rule: %v", cfg["rules"])
	}
}

func TestCompileSingBoxOpensTheExitProbe(t *testing.T) {
	raw := []byte(`{
  "inbounds": [{"type": "mixed", "tag": "mixed-in", "listen_port": 7890}],
  "outbounds": [
    {"type": "selector", "tag": "Proxy", "outbounds": ["HK-01", "JP-01"]},
    {"type": "urltest", "tag": "Auto", "outbounds": ["HK-01", "JP-01"]},
    {"type": "shadowsocks", "tag": "HK-01", "server": "1.1.1.1", "server_port": 1},
    {"type": "vmess", "tag": "JP-01", "server": "2.2.2.2", "server_port": 2},
    {"type": "block", "tag": "block"}
  ],
  "endpoints": [{"type": "wireguard", "tag": "WG-US"}],
  "route": {"rules": [{"action": "sniff"}, {"domain_suffix": ["example.com"], "outbound": "Proxy"}], "final": "Proxy"}
}`)
	settings := model.DefaultSettings()
	settings.CoreType = model.CoreSingBox
	out, err := compileSingBox(raw, model.Profile{}, settings, testProbe)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}

	var group, direct map[string]any
	for _, o := range toSlice(cfg["outbounds"]) {
		switch o := o.(map[string]any); o["tag"] {
		case model.ExitProbeGroup:
			group = o
		case "DIRECT":
			direct = o
		}
	}
	if direct == nil || direct["type"] != "direct" {
		t.Fatalf("measuring this device needs a direct outbound tagged as Mihomo's: %v", cfg["outbounds"])
	}
	if group == nil || group["type"] != "selector" || !slices.Equal(strSlice(group["outbounds"]), []string{"DIRECT", "HK-01", "JP-01", "WG-US"}) {
		t.Fatalf("the probe selector should hold direct and every node, no groups: %v", group)
	}
	if first := toSlice(cfg["outbounds"])[0].(map[string]any); first["tag"] != "Proxy" {
		t.Fatalf("the first outbound, sing-box's default, should stay the profile's: %v", first)
	}

	var entry map[string]any
	for _, in := range toSlice(cfg["inbounds"]) {
		if in := in.(map[string]any); in["tag"] == "livery-exit-probe" {
			entry = in
		}
	}
	if entry["tag"] != "livery-exit-probe" || entry["listen"] != "127.0.0.1" || intVal(entry["listen_port"]) != testProbe.Port {
		t.Fatalf("unexpected probe entry: %v", entry)
	}
	users := toSlice(entry["users"])
	if len(users) != 1 || users[0].(map[string]any)["username"] != "livery" || users[0].(map[string]any)["password"] != "secret" {
		t.Fatalf("the probe entry should ask for its own login: %v", entry["users"])
	}

	rules := toSlice(cfg["route"].(map[string]any)["rules"])
	first := rules[0].(map[string]any)
	if !slices.Equal(strSlice(first["inbound"]), []string{"livery-exit-probe"}) || first["outbound"] != model.ExitProbeGroup {
		t.Fatalf("the probe entry's rule should come before all others: %v", rules)
	}
}

func TestOnlyTheConfigACoreRunsOpensTheExitProbe(t *testing.T) {
	m, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.PrepareExitProbe(); err != nil {
		t.Fatal(err)
	}
	running, err := m.RenderActive(m.Settings())
	if err != nil {
		t.Fatal(err)
	}
	prof, _ := m.ActiveProfile()
	raw, err := m.ReadProfileRaw(prof.ID)
	if err != nil {
		t.Fatal(err)
	}
	// What the rules page and the editor's check compile is the profile as the user wrote it.
	shown, err := CompileForCore(raw, prof, m.Settings())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(running), exitProbeInbound) || strings.Contains(string(shown), exitProbeInbound) {
		t.Fatalf("the probe should be in the running config only:\nrunning:\n%s\nshown:\n%s", running, shown)
	}
}

func TestManagerKeepsTheExitProbeAndMovesOffATakenPort(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.ExitProbe(); got.Port != 0 {
		t.Fatalf("no probe before one is prepared, got %+v", got)
	}
	first, err := m.PrepareExitProbe()
	if err != nil {
		t.Fatal(err)
	}
	if first.Port <= 0 || first.Username == "" || len(first.Password) < 16 {
		t.Fatalf("unexpected probe: %+v", first)
	}
	again, err := m.PrepareExitProbe()
	if err != nil || again != first {
		t.Fatalf("a free port should be kept: %+v, %v", again, err)
	}

	reopened, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.ExitProbe(); got != first {
		t.Fatalf("the probe should outlive the run: %+v, want %+v", got, first)
	}
	info, err := os.Stat(filepath.Join(dir, "exit-probe.json"))
	if err != nil {
		t.Fatalf("stat exit-probe.json: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("the probe's login should be private to the user: %v", info.Mode().Perm())
	}

	busy, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(first.Port))
	if err != nil {
		t.Skip("cannot hold the probe port: ", err)
	}
	defer busy.Close()
	moved, err := reopened.PrepareExitProbe()
	if err != nil {
		t.Fatal(err)
	}
	if moved.Port == first.Port || moved.Password != first.Password {
		t.Fatalf("a taken port should move, the login stay: %+v", moved)
	}

	settings := reopened.Settings()
	settings.MixedPort = moved.Port
	if err := reopened.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if clash, err := reopened.PrepareExitProbe(); err != nil || clash.Port == moved.Port {
		t.Fatalf("the probe should not sit on the mixed port: %+v, %v", clash, err)
	}
}
