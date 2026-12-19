package model

import (
	"testing"

	"github.com/bihua-university/livery/internal/sysproxy"
)

func TestDefaultProfileOverride(t *testing.T) {
	got := DefaultProfileOverride()
	if !got.OverrideInbounds || !got.InjectClashAPI || !got.OverrideLog || got.DNSMode != "" || got.PatchJSON != "" {
		t.Fatalf("unexpected DefaultProfileOverride: %+v", got)
	}
}

func TestAppSettingsWithDefaults(t *testing.T) {
	def := DefaultSettings()

	got := (AppSettings{}).WithDefaults()
	if got.ClashAPIHost != DefaultClashAPIHost ||
		got.ClashAPIPort != DefaultClashAPIPort ||
		got.MixedPort != DefaultMixedPort ||
		got.DelayTestURL != DefaultDelayTestURL ||
		got.DelayTestTimeoutMs != DefaultDelayTestTimeoutMs ||
		got.TUNStack != DefaultTUNStack ||
		got.TUNMTU != DefaultTUNMTU ||
		got.TUNInterfaceName != DefaultTUNInterfaceName ||
		got.UIFontSize != def.UIFontSize ||
		got.ThemeMode != ThemeSystem ||
		got.Language != LangZH ||
		got.CloseAction != CloseToTray ||
		got.ProxyMode != ModeRule ||
		got.GeoUpdateIntervalH != def.GeoUpdateIntervalH ||
		got.GeoIPURL != DefaultGeoIPURL ||
		got.GeoSiteURL != DefaultGeoSiteURL ||
		got.MMDBURL != DefaultMMDBURL ||
		got.ASNURL != DefaultASNURL ||
		got.SystemProxyBypass != sysproxy.DefaultBypass() {
		t.Fatalf("WithDefaults did not populate zero fields: %+v", got)
	}

	custom := AppSettings{
		ClashAPIHost:       "0.0.0.0",
		ClashAPIPort:       19090,
		MixedPort:          17890,
		DelayTestURL:       "https://example.com/204",
		DelayTestTimeoutMs: 3000,
		TUNStack:           "gvisor",
		TUNMTU:             1500,
		TUNInterfaceName:   "utun9",
		UIFontSize:         16,
		ThemeMode:          ThemeDark,
		Language:           LangEN,
		CloseAction:        CloseQuit,
		ProxyMode:          ModeGlobal,
		GeoUpdateIntervalH: 48,
		GeoIPURL:           "https://mirror.example/geoip.dat",
		GeoSiteURL:         "https://mirror.example/geosite.dat",
		MMDBURL:            "https://mirror.example/mmdb",
		ASNURL:             "https://mirror.example/asn",
		SystemProxyBypass:  "localhost;*.internal",
	}.WithDefaults()
	if custom.UIFontSize != 16 || custom.SystemProxyBypass != "localhost;*.internal" || custom.ClashAPIPort != 19090 {
		t.Fatalf("WithDefaults overwrote valid custom values: %+v", custom)
	}

	outOfRange := AppSettings{
		ClashAPIPort:       -1,
		MixedPort:          -5,
		DelayTestTimeoutMs: -10,
		TUNMTU:             -100,
		UIFontSize:         24,
		GeoUpdateIntervalH: -2,
	}.WithDefaults()
	if outOfRange.ClashAPIPort != DefaultClashAPIPort ||
		outOfRange.MixedPort != DefaultMixedPort ||
		outOfRange.DelayTestTimeoutMs != DefaultDelayTestTimeoutMs ||
		outOfRange.TUNMTU != DefaultTUNMTU ||
		outOfRange.UIFontSize != def.UIFontSize ||
		outOfRange.GeoUpdateIntervalH != def.GeoUpdateIntervalH ||
		outOfRange.DownloadSource != DownloadSourceCN {
		t.Fatalf("WithDefaults did not reset invalid values: %+v", outOfRange)
	}
}

func TestResolveGeoURLsMirrorsAndFallback(t *testing.T) {
	cn := ResolveGeoURLs(DownloadSourceCN, DefaultMMDBURL)
	if len(cn) != 2 || cn[0] != "https://cdn.jsdmirror.com/gh/MetaCubeX/meta-rules-dat@release/geoip.metadb" || cn[1] != DefaultMMDBURL {
		t.Fatalf("unexpected CN mirror chain: %+v", cn)
	}

	direct := ResolveGeoURLs(DownloadSourceGitHub, DefaultMMDBURL)
	if len(direct) != 1 || direct[0] != DefaultMMDBURL {
		t.Fatalf("unexpected GitHub direct chain: %+v", direct)
	}

	custom := "https://mirror.example.com/geoip.metadb"
	gotCustom := ResolveGeoURLs(DownloadSourceCN, custom)
	if len(gotCustom) != 1 || gotCustom[0] != custom {
		t.Fatalf("custom non-GitHub URL should remain unchanged, got %+v", gotCustom)
	}
}

func TestResolveGitHubReleaseCandidates(t *testing.T) {
	api := "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest"
	cn := ResolveGitHubReleaseCandidates(DownloadSourceCN, api)
	if len(cn) < 2 || !cn[0].Mirror || cn[len(cn)-1].Mirror || cn[len(cn)-1].URL != api {
		t.Fatalf("unexpected CN release candidate chain: %+v", cn)
	}

	direct := ResolveGitHubReleaseCandidates(DownloadSourceGitHub, api)
	if len(direct) != 1 || direct[0].Mirror || direct[0].URL != api {
		t.Fatalf("unexpected GitHub direct release chain: %+v", direct)
	}
}
