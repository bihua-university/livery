package profile

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/bihua-university/livery/internal/model"
)

func parseTxtarFixture(t *testing.T, archive string) map[string][]byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "script", archive))
	if err != nil {
		t.Fatalf("read txtar fixture %s: %v", archive, err)
	}
	files := make(map[string][]byte)
	var curName string
	var curBuf strings.Builder
	flush := func() {
		if curName != "" {
			files[curName] = []byte(curBuf.String())
			curBuf.Reset()
		}
	}
	for _, line := range strings.SplitAfter(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSuffix(line, "\n")
		if strings.HasPrefix(trimmed, "-- ") && strings.HasSuffix(trimmed, " --") && len(trimmed) > 6 {
			flush()
			curName = strings.TrimSpace(trimmed[3 : len(trimmed)-3])
			continue
		}
		if curName != "" {
			curBuf.WriteString(line)
		}
	}
	flush()
	return files
}

func fixtureFile(t *testing.T, files map[string][]byte, name string) string {
	t.Helper()
	b, ok := files[name]
	if !ok {
		t.Fatalf("missing file %q in txtar fixture", name)
	}
	return string(b)
}

func TestMihomoExtensionScriptChainOverridesAndInvariants(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.PrepareExitProbe(); err != nil {
		t.Fatal(err)
	}

	var logs []string
	mgr.SetScriptLogger(func(level, msg string) {
		logs = append(logs, level+":"+msg)
	})

	prof, ok := mgr.ActiveProfile()
	if !ok {
		t.Fatal("expected default profile")
	}

	fx := parseTxtarFixture(t, "chain_overrides.txtar")
	globalJS := fixtureFile(t, fx, "global.js")
	profileJS := fixtureFile(t, fx, "profile.js")
	if err := mgr.WriteGlobalScript(globalJS); err != nil {
		t.Fatal(err)
	}
	if err := mgr.WriteProfileScript(prof.ID, profileJS); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetProfileScriptEnabled(prof.ID, true); err != nil {
		t.Fatal(err)
	}

	settings := mgr.Settings()
	settings.MixedPort = 7890
	settings.ClashAPIHost = "127.0.0.1"
	settings.ClashAPIPort = 19090
	settings.ClashAPISecret = "real-secret"
	settings.TUNEnabled = false
	settings.TUNStack = "mixed"
	settings.GlobalScriptEnabled = true
	settings.CustomRules = []model.CustomRule{
		{ID: "c1", Enabled: true, MatchType: "domain", Pattern: "custom.example", Outbound: "ScriptGroup", Prepend: true, FromConnection: true},
	}

	out, err := mgr.RenderActive(settings)
	if err != nil {
		t.Fatalf("RenderActive with scripts: %v", err)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}

	// Script overrides win over AppSettings (Global -> Profile order).
	if intVal(cfg["mixed-port"]) != 17899 {
		t.Fatalf("expected script mixed-port=17899, got %v", cfg["mixed-port"])
	}
	if EffectiveMihomoMixedPort(out, settings.MixedPort) != 17899 {
		t.Fatalf("EffectiveMihomoMixedPort=%d, want 17899", EffectiveMihomoMixedPort(out, settings.MixedPort))
	}
	if cfg["log-level"] != "debug" {
		t.Fatalf("expected script log-level=debug, got %v", cfg["log-level"])
	}
	tunObj, _ := cfg["tun"].(map[string]any)
	if tunObj == nil || tunObj["stack"] != "gvisor" || intVal(tunObj["mtu"]) != 1400 {
		t.Fatalf("expected script tun stack=gvisor mtu=1400, got %+v", tunObj)
	}
	// Post-script invariants hold: controller/secret, tun.enable gate, CustomRules, LIVERY-PROBE.
	if tunObj["enable"] != false {
		t.Fatalf("expected tun.enable gated to false when TUNEnabled=false, got %v", tunObj["enable"])
	}
	if cfg["external-controller"] != "127.0.0.1:19090" || cfg["secret"] != "real-secret" {
		t.Fatalf("expected controller/secret enforced, got %v / %v", cfg["external-controller"], cfg["secret"])
	}
	rules := strSlice(cfg["rules"])
	if !slices.Contains(rules, "DOMAIN,custom.example,ScriptGroup") ||
		!slices.Contains(rules, "DOMAIN-SUFFIX,profile.example,DIRECT") ||
		!slices.Contains(rules, "DOMAIN-SUFFIX,global.example,ScriptGroup") {
		t.Fatalf("unexpected merged rules: %v", rules)
	}
	if !strings.Contains(string(out), model.ExitProbeGroup) {
		t.Fatalf("expected LIVERY-PROBE preserved after script rewrite")
	}
	if len(logs) != 2 || !strings.Contains(logs[0], "global ran for "+prof.Name) || !strings.Contains(logs[1], "profile ran for "+prof.Name) {
		t.Fatalf("expected console logs captured in order, got %v", logs)
	}

	// Enabling TUN in settings preserves script tun.stack/mtu while turning tun.enable on.
	settings.TUNEnabled = true
	outTUN, err := mgr.RenderActive(settings)
	if err != nil {
		t.Fatalf("RenderActive with TUNEnabled: %v", err)
	}
	var cfgTUN map[string]any
	if err := yaml.Unmarshal(outTUN, &cfgTUN); err != nil {
		t.Fatal(err)
	}
	tunOn, _ := cfgTUN["tun"].(map[string]any)
	if tunOn == nil || tunOn["enable"] != true || tunOn["stack"] != "gvisor" || intVal(tunOn["mtu"]) != 1400 {
		t.Fatalf("expected tun.enable=true with script overrides, got %+v", tunOn)
	}

	// Disabling scripts restores the user's original AppSettings cleanly.
	settings.GlobalScriptEnabled = false
	if err := mgr.SetProfileScriptEnabled(prof.ID, false); err != nil {
		t.Fatal(err)
	}
	outRestored, err := mgr.RenderActive(settings)
	if err != nil {
		t.Fatalf("RenderActive restored: %v", err)
	}
	var cfgRestored map[string]any
	if err := yaml.Unmarshal(outRestored, &cfgRestored); err != nil {
		t.Fatal(err)
	}
	if intVal(cfgRestored["mixed-port"]) != 7890 || cfgRestored["tun"].(map[string]any)["stack"] != "mixed" {
		t.Fatalf("expected original settings restored, got mixed-port=%v tun=%+v", cfgRestored["mixed-port"], cfgRestored["tun"])
	}
}

func TestMihomoExtensionScriptErrorsTimeoutAndLifecycle(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	prof, _ := mgr.ActiveProfile()
	raw, _ := mgr.ReadProfileRaw(prof.ID)
	settings := mgr.Settings()
	settings.GlobalScriptEnabled = true
	settings.ScriptTimeoutMs = 500

	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{"syntax error", `function main( {`, "global script"},
		{"missing main", `const x = 1;`, "not defined"},
		{"throws", `function main() { throw new Error("boom"); }`, "boom"},
		{"returns null", `function main() { return null; }`, "config object"},
		{"returns array", `function main() { return [1, 2]; }`, "plain config object"},
		{"no fetch or require", `function main(c) { if (typeof fetch !== "undefined" || typeof require !== "undefined") throw new Error("leaked io"); return c; }`, ""},
		{"timeout", `function main(c) { while (true) {} return c; }`, "timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.src
			on := true
			_, err := mgr.Render(prof, raw, settings, RenderOptions{GlobalEnabled: &on, GlobalSource: &src})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			var sErr *ScriptError
			if !errors.As(err, &sErr) || sErr.Scope != ScriptScopeGlobal || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want global ScriptError containing %q", err, tc.want)
			}
		})
	}

	// Profile Script lifecycle: Duplicate copies script, UpdateProfileMeta preserves ScriptEnabled, Delete removes file.
	if err := mgr.WriteProfileScript(prof.ID, DefaultScriptTemplate); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetProfileScriptEnabled(prof.ID, true); err != nil {
		t.Fatal(err)
	}
	meta := prof
	meta.Name = "Renamed"
	meta.ScriptEnabled = false // stale copy from MetaModal must not clear ScriptEnabled
	if err := mgr.UpdateProfileMeta(meta); err != nil {
		t.Fatal(err)
	}
	updatedProf, _ := mgr.ActiveProfile()
	if !updatedProf.ScriptEnabled {
		t.Fatal("expected UpdateProfileMeta to preserve ScriptEnabled")
	}
	dup, err := mgr.Duplicate(prof.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !dup.ScriptEnabled {
		t.Fatal("expected Duplicate to preserve ScriptEnabled")
	}
	dupSrc, err := mgr.ReadProfileScript(dup.ID)
	if err != nil || dupSrc != DefaultScriptTemplate {
		t.Fatalf("expected Duplicate to copy Profile Script, got %q err=%v", dupSrc, err)
	}
	if err := mgr.Delete(dup.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mgr.ProfileScriptPath(dup.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected Delete to remove Profile Script file, stat err=%v", err)
	}
}

func TestMihomoExtensionScriptFakeIPv6CarvedFromTUNExcludes(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}

	fx := parseTxtarFixture(t, "fake_ipv6_dns.txtar")
	globalJS := fixtureFile(t, fx, "global.js")
	if err := mgr.WriteGlobalScript(globalJS); err != nil {
		t.Fatal(err)
	}

	settings := mgr.Settings()
	settings.TUNEnabled = true
	settings.TUNBypassPrivateRoute = true
	settings.GlobalScriptEnabled = true

	out, err := mgr.RenderActive(settings)
	if err != nil {
		t.Fatalf("RenderActive: %v", err)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	excludes := strSlice(cfg["tun"].(map[string]any)["route-exclude-address"])
	for _, raw := range excludes {
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			t.Fatalf("invalid CIDR %q: %v", raw, err)
		}
		if p.Contains(netip.MustParseAddr("fdfe:dcba:9876::24")) {
			t.Fatalf("script fake-ip-range6 address was excluded by %q", raw)
		}
	}
	if !routesContainIP(t, excludes, "fd12:3456::1") || !routesContainIP(t, excludes, "fd7a:115c:a1e0::1") {
		t.Fatalf("expected non-Fake-IP ULA and Tailscale addresses excluded, got %v", excludes)
	}
	filters := strSlice(cfg["dns"].(map[string]any)["fake-ip-filter"])
	if !slices.Contains(filters, "ipv6.msftconnecttest.com") || !slices.Contains(filters, "dns.msftncsi.com") {
		t.Fatalf("expected IPv4/IPv6 NCSI hosts preserved after script DNS replacement, got %v", filters)
	}

	// If a script deletes config.dns under TUN + IPv6=true, enforceMihomoTUNInvariant restores IPv6 DNS.
	on := true
	settings.IPv6 = &on
	if err := mgr.WriteGlobalScript(`function main(config) { delete config.dns; return config; }`); err != nil {
		t.Fatal(err)
	}
	restoredOut, err := mgr.RenderActive(settings)
	if err != nil {
		t.Fatalf("RenderActive(delete dns): %v", err)
	}
	var restored map[string]any
	if err := yaml.Unmarshal(restoredOut, &restored); err != nil {
		t.Fatal(err)
	}
	restoredDNS := restored["dns"].(map[string]any)
	if restoredDNS["enable"] != true || restoredDNS["ipv6"] != true || restoredDNS["fake-ip-range6"] != defaultMihomoFakeIPRange6 {
		t.Fatalf("expected TUN invariant to restore IPv6 DNS after deletion, got %+v", restoredDNS)
	}
}

func TestMihomoScriptLiveryProfileAPI(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}

	active, ok := mgr.ActiveProfile()
	if !ok {
		t.Fatal("expected active profile")
	}
	fx := parseTxtarFixture(t, "livery_profile_api.txtar")
	if err := os.WriteFile(mgr.ProfilePath(active), fx["entry.yaml"], 0o600); err != nil {
		t.Fatal(err)
	}

	exitProf, err := mgr.CreateBlank("Home Exit")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mgr.ProfilePath(exitProf), fx["exit.yaml"], 0o600); err != nil {
		t.Fatal(err)
	}
	// Attach a script to exitProf that must NOT run recursively when read from active's script.
	if err := mgr.WriteProfileScript(exitProf.ID, fixtureFile(t, fx, "exit_no_recurse.js")); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetProfileScriptEnabled(exitProf.ID, true); err != nil {
		t.Fatal(err)
	}

	profileJS := fixtureFile(t, fx, "chain_profiles.js")
	if err := mgr.WriteProfileScript(active.ID, profileJS); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetProfileScriptEnabled(active.ID, true); err != nil {
		t.Fatal(err)
	}

	out, err := mgr.RenderActive(mgr.Settings())
	if err != nil {
		t.Fatalf("RenderActive with livery.readProfile: %v", err)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	proxies, _ := cfg["proxies"].([]any)
	foundChain := false
	for _, raw := range proxies {
		m, _ := raw.(map[string]any)
		if m["name"] == "Chain-US-Home" && m["dialer-proxy"] == "Transit" && m["server"] == "203.0.113.10" {
			foundChain = true
		}
	}
	if !foundChain {
		t.Fatalf("expected chained proxy from Home Exit, got %+v", proxies)
	}
	if !hasNamedEntry(cfg["proxy-groups"], "name", "Chain-Group") {
		t.Fatalf("expected Chain-Group in proxy-groups, got %+v", cfg["proxy-groups"])
	}

	// Non-string arg must not match a profile literally named "undefined".
	undefProf, err := mgr.CreateBlank("undefined")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mgr.ProfilePath(undefProf), fx["exit.yaml"], 0o600); err != nil {
		t.Fatal(err)
	}
	// Render with unsaved in-memory raw bytes and verify:
	// 1. livery.profiles() marks the rendered profile active (not settings.ActiveProfileID).
	// 2. livery.readProfile(prof.ID) sees the in-memory raw bytes instead of stale on-disk bytes.
	// 3. livery.readProfile(undefined) returns null even though profile "undefined" exists.
	unsavedRaw := []byte("proxies:\n  - name: UnsavedNode\n    type: socks5\n    server: 198.51.100.7\n    port: 1080\n")
	checkScript := `
function main(config, profileName) {
  if (livery.readProfile(undefined) !== null) {
    throw new Error("undefined matched a profile");
  }
  const activeMeta = livery.profiles().find((p) => p.active);
  if (!activeMeta || activeMeta.name !== profileName) {
    throw new Error("active profile mismatch: " + JSON.stringify(activeMeta));
  }
  const self = livery.readProfile(activeMeta.id);
  if (!self || !self.proxies || self.proxies[0].name !== "UnsavedNode") {
    throw new Error("expected unsaved in-memory raw profile");
  }
  return config;
}
`
	on := true
	if _, err := mgr.Render(undefProf, unsavedRaw, mgr.Settings(), RenderOptions{
		ProfileEnabled: &on,
		ProfileSource:  &checkScript,
	}); err != nil {
		t.Fatalf("Render with in-memory raw and non-active profile: %v", err)
	}
}
