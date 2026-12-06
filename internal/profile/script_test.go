package profile

import (
	"errors"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/bihua-university/livery/internal/model"
)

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

	globalJS := `
function main(config, profileName) {
  console.log("global ran for", profileName);
  config["mixed-port"] = 17899;
  config["log-level"] = "debug";
  config.tun = { enable: true, stack: "gvisor", mtu: 1500 };
  config["external-controller"] = "0.0.0.0:9999";
  config.secret = "hijacked";
  config["proxy-groups"] = [{ name: "ScriptGroup", type: "select", proxies: ["DIRECT"] }];
  config.rules = ["DOMAIN-SUFFIX,global.example,ScriptGroup", "MATCH,ScriptGroup"];
  return config;
}
`
	profileJS := `
const main = (config, profileName) => {
  console.warn("profile ran for", profileName);
  config.tun.mtu = 1400;
  config.rules.unshift("DOMAIN-SUFFIX,profile.example,DIRECT");
  return config;
};
`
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
	settings.CoreType = model.CoreMihomo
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

	// sing-box mode skips Mihomo extension scripts entirely.
	settings.GlobalScriptEnabled = true
	settings.CoreType = model.CoreSingBox
	if err := mgr.WriteGlobalScript(`function main() { throw new Error("must not run in sing-box"); }`); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Render(prof, []byte(defaultStarterConfig), settings, RenderOptions{}); err != nil {
		t.Fatalf("expected sing-box mode to skip extension scripts, got: %v", err)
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

	globalJS := `
function main(config) {
  config.dns = {
    enable: true,
    ipv6: true,
    "enhanced-mode": "fake-ip",
    "fake-ip-range": "198.18.0.1/16",
    "fake-ip-range6": "fdfe:dcba:9876::1/64",
    nameserver: ["https://223.5.5.5/dns-query"],
  };
  return config;
}
`
	if err := mgr.WriteGlobalScript(globalJS); err != nil {
		t.Fatal(err)
	}

	settings := mgr.Settings()
	settings.CoreType = model.CoreMihomo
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
