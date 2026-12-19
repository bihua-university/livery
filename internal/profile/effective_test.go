package profile

import "testing"

func TestInspectEffectiveFollowSettingsProfileDefaultsAndScriptOverrides(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	prof, ok := mgr.ActiveProfile()
	if !ok {
		t.Fatal("expected default profile")
	}

	// 1. Minimal profile omitting tcp-concurrent, ipv6, geodata-loader, and dns uses Mihomo defaults.
	minimal := "proxies: []\nrules:\n  - MATCH,DIRECT\n"
	if err := mgr.WriteProfileRaw(prof.ID, []byte(minimal)); err != nil {
		t.Fatal(err)
	}
	settings := mgr.Settings()
	got := mgr.InspectEffectiveFollowSettings(settings)
	if got.DNSMode != (EffectiveValue{Value: "disabled", Origin: OriginDefault}) {
		t.Fatalf("DNSMode = %+v, want disabled/default", got.DNSMode)
	}
	if got.TCPConcurrent != (EffectiveValue{Value: "false", Origin: OriginDefault}) {
		t.Fatalf("TCPConcurrent = %+v, want false/default", got.TCPConcurrent)
	}
	if got.IPv6 != (EffectiveValue{Value: "true", Origin: OriginDefault}) {
		t.Fatalf("IPv6 = %+v, want true/default", got.IPv6)
	}
	if got.GeoDataLoader != (EffectiveValue{Value: "memconservative", Origin: OriginDefault}) {
		t.Fatalf("GeoDataLoader = %+v, want memconservative/default", got.GeoDataLoader)
	}

	// 2. Profile explicitly setting all four fields surfaces OriginProfile values.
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
	if err := mgr.WriteProfileRaw(prof.ID, []byte(explicitYAML)); err != nil {
		t.Fatal(err)
	}
	got = mgr.InspectEffectiveFollowSettings(settings)
	if got.DNSMode != (EffectiveValue{Value: "redir-host", Origin: OriginProfile}) ||
		got.TCPConcurrent != (EffectiveValue{Value: "true", Origin: OriginProfile}) ||
		got.IPv6 != (EffectiveValue{Value: "false", Origin: OriginProfile}) ||
		got.GeoDataLoader != (EffectiveValue{Value: "standard", Origin: OriginProfile}) {
		t.Fatalf("unexpected explicit profile values: %+v", got)
	}

	// 3. Enabled Global Script overriding fields marks them OriginScript (even over explicit AppSettings).
	script := `function main(config) {
  config.ipv6 = true;
  config["tcp-concurrent"] = false;
  config["geodata-loader"] = "memconservative";
  config.dns = { enable: true, "enhanced-mode": "fake-ip" };
  return config;
}`
	if err := mgr.WriteGlobalScript(script); err != nil {
		t.Fatal(err)
	}
	off := false
	settings.GlobalScriptEnabled = true
	settings.IPv6 = &off // explicit setting overridden by script
	got = mgr.InspectEffectiveFollowSettings(settings)
	if got.DNSMode != (EffectiveValue{Value: "fake-ip", Origin: OriginScript}) ||
		got.TCPConcurrent != (EffectiveValue{Value: "false", Origin: OriginScript}) ||
		got.IPv6 != (EffectiveValue{Value: "true", Origin: OriginScript}) ||
		got.GeoDataLoader != (EffectiveValue{Value: "memconservative", Origin: OriginScript}) {
		t.Fatalf("expected all four fields marked OriginScript, got %+v", got)
	}

	// 4. Disabling Global Script immediately reverts back to profile values.
	settings.GlobalScriptEnabled = false
	settings.IPv6 = nil
	got = mgr.InspectEffectiveFollowSettings(settings)
	if got.DNSMode != (EffectiveValue{Value: "redir-host", Origin: OriginProfile}) ||
		got.IPv6 != (EffectiveValue{Value: "false", Origin: OriginProfile}) {
		t.Fatalf("expected profile values restored after disabling script, got %+v", got)
	}
}
