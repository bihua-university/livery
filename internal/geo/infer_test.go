package geo

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInferNodeNames(t *testing.T) {
	cases := []struct {
		name    string
		country string
		en      string
	}{
		// Flags, Chinese names, and cities beating their country.
		{"🇭🇰 香港 03 IPLC", "HK", "Hong Kong"},
		{"🇯🇵 日本东京 01", "JP", "Tokyo"},
		{"日本 01", "JP", "Japan"},
		{"美国 圣何塞 03", "US", "San Jose"},
		{"韩国首尔 02", "KR", "Seoul"},
		{"澳大利亚 悉尼", "AU", "Sydney"},
		{"英国 伦敦 家宽", "GB", "London"},
		{"台湾 HiNet", "TW", "Taiwan"},
		{"🇸🇬 狮城 01", "SG", "Singapore"},
		{"中国香港 BGP", "HK", "Hong Kong"},

		// Traditional Chinese spellings.
		{"臺灣 01", "TW", "Taiwan"},
		{"美國 洛杉磯", "US", "Los Angeles"},

		// A name inside a longer name is not a match of its own.
		{"印度尼西亚 01", "ID", "Indonesia"},
		{"罗马尼亚 01", "RO", "Romania"},
		{"墨西哥城 02", "MX", "Mexico City"},

		// Latin names, codes and airport codes.
		{"JP-Tokyo-02", "JP", "Tokyo"},
		{"US Los Angeles 01", "US", "Los Angeles"},
		{"US-LosAngeles-1", "US", "Los Angeles"},
		{"SG 01", "SG", "Singapore"},
		{"HKG 05", "HK", "Hong Kong"},
		{"LAX-01", "US", "Los Angeles"},
		{"NRT 02", "JP", "Tokyo"},
		{"Frankfurt DE", "DE", "Frankfurt"},
		{"UK London 3", "GB", "London"},
		{"United States 04", "US", "United States"},
		{"Türkiye Istanbul", "TR", "Istanbul"},
		{"São Paulo 01", "BR", "São Paulo"},
		{"ＨＫ 01", "HK", "Hong Kong"},
		{"Made in HK", "HK", "Hong Kong"},
		{"IN 01", "IN", "India"},

		// Lower-case naming schemes.
		{"us-west-2", "US", "United States"},
		{"jp-tokyo-01", "JP", "Tokyo"},
		{"tw-hinet-01", "TW", "Taiwan"},

		// Relay lines enter in mainland China and exit elsewhere.
		{"上海-东京 IPLC", "JP", "Tokyo"},
		{"CN2 GIA 日本", "JP", "Japan"},
		{"沪日 IEPL 01", "JP", "Japan"},
		{"深港专线 02", "HK", "Hong Kong"},
		{"广新 IEPL", "SG", "Singapore"},
		{"北京 回国", "CN", "Beijing"},

		// Where a line is relayed says less than where it leaves.
		{"日本 东京 香港中转", "JP", "Tokyo"},
		{"香港中转 01", "HK", "Hong Kong"},
		{"Tokyo via HK relay", "JP", "Tokyo"},

		// The flag a provider leads with is the exit's, except China's, which some put on
		// nodes in Taiwan and Hong Kong.
		{"🇯🇵 日本 | 香港中转", "JP", "Japan"},
		{"🇸🇬 Singapore | US Netflix", "SG", "Singapore"},
		{"🇺🇸 Seattle → Tokyo", "US", "Seattle"},
		{"🇨🇳 台湾 01", "TW", "Taiwan"},
	}
	for _, tc := range cases {
		got, ok := Infer(tc.name)
		if !ok {
			t.Errorf("Infer(%q): no place, want %s %s", tc.name, tc.country, tc.en)
			continue
		}
		if got.Country != tc.country || got.EN != tc.en {
			t.Errorf("Infer(%q) = %s %q, want %s %q", tc.name, got.Country, got.EN, tc.country, tc.en)
		}
	}
}

func TestInferRejectsNamesWithoutAPlace(t *testing.T) {
	for _, name := range []string{
		"",
		"DIRECT",
		"Auto",
		"Relay-7 专线",
		"IPLC Premium 03",
		"剩余流量：100 GB",
		"套餐到期：2026-12-31",
		"CN2 GIA",
		"NO.1 高速",
		"my node",
		"最新地址 更新订阅",
		// Place names that only happen to be spelled out across other words.
		"这里加速",
		"今日本站已更新",
	} {
		if got, ok := Infer(name); ok {
			t.Errorf("Infer(%q) = %s %q, want no place", name, got.Country, got.EN)
		}
	}
}

func TestInferPlaceCarriesCoordinatesAndBothNames(t *testing.T) {
	got, ok := Infer("🇯🇵 东京 01")
	if !ok {
		t.Fatal("expected Tokyo to be inferred")
	}
	if got.ZH != "东京" || got.EN != "Tokyo" {
		t.Fatalf("names = %q / %q, want 东京 / Tokyo", got.ZH, got.EN)
	}
	if math.Abs(got.Lat-35.68) > 0.5 || math.Abs(got.Lon-139.69) > 0.5 {
		t.Fatalf("Tokyo at %.2f, %.2f", got.Lat, got.Lon)
	}
	if got.Label(false) != "东京" || got.Label(true) != "Tokyo" {
		t.Fatalf("Label = %q / %q", got.Label(false), got.Label(true))
	}

	// A country alone is drawn at its hub city but keeps the country's name.
	country, ok := Infer("日本 01")
	if !ok || country.ZH != "日本" || country.Lat != got.Lat || country.Lon != got.Lon {
		t.Fatalf("Japan = %+v, want the country's name at Tokyo's coordinates", country)
	}
}

func TestFromTrace(t *testing.T) {
	cases := []struct {
		loc, colo string
		country   string
		en        string
	}{
		{"JP", "NRT", "JP", "Tokyo"},
		{"us", "lax", "US", "Los Angeles"},
		{"DE", "FRA", "DE", "Frankfurt"},
		// A data centre across the border says nothing about the city.
		{"CN", "HKG", "CN", "China"},
		{"VN", "SIN", "VN", "Vietnam"},
		// An airport the table does not know falls back to the country.
		{"US", "ZZZ", "US", "United States"},
	}
	for _, tc := range cases {
		got, ok := FromTrace(tc.loc, tc.colo)
		if !ok || got.Country != tc.country || got.EN != tc.en {
			t.Errorf("FromTrace(%q, %q) = %s %q (%v), want %s %q", tc.loc, tc.colo, got.Country, got.EN, ok, tc.country, tc.en)
		}
	}
	if got, ok := FromTrace("XX", "NRT"); ok {
		t.Errorf("FromTrace of an unknown country = %+v, want no place", got)
	}
}

func TestGazetteerIsConsistent(t *testing.T) {
	g := gazetteer()
	if len(g.countries) < 60 {
		t.Fatalf("only %d countries", len(g.countries))
	}
	for code, c := range g.countries {
		if c.ZH == "" || c.EN == "" {
			t.Errorf("country %s lacks a name: %+v", code, c)
		}
		if c.Lat < -60 || c.Lat > 72 || c.Lon < -180 || c.Lon > 180 || (c.Lat == 0 && c.Lon == 0) {
			t.Errorf("country %s has implausible coordinates %.2f, %.2f", code, c.Lat, c.Lon)
		}
	}
	for code := range g.airports {
		if len(code) != 3 {
			t.Errorf("airport code %q is not three letters", code)
		}
	}
}

func TestForgetDropsTheIndexUntilItIsNeededAgain(t *testing.T) {
	before := gazetteer()
	if again := gazetteer(); again != before {
		t.Fatal("the index should be built once and kept")
	}
	Forget()
	// What was inferred before is inferred again, from an index built anew.
	if got, ok := Infer("🇯🇵 东京 01"); !ok || got.EN != "Tokyo" {
		t.Fatalf("after Forget, Infer = %+v (%v), want Tokyo", got, ok)
	}
	if after := gazetteer(); after == before {
		t.Fatal("Forget should have dropped the index that was built")
	}
	if got, ok := FromTrace("JP", "NRT"); !ok || got.EN != "Tokyo" {
		t.Fatalf("after Forget, FromTrace = %+v (%v), want Tokyo", got, ok)
	}
}

func TestCountryNameNamesACountryByItsCode(t *testing.T) {
	for _, tc := range []struct {
		code string
		en   bool
		want string
	}{
		{"JP", false, "日本"},
		{"us", true, "United States"},
		{"ZZ", true, "ZZ"},
	} {
		if got := CountryName(tc.code, tc.en); got != tc.want {
			t.Errorf("CountryName(%q, %v) = %q, want %q", tc.code, tc.en, got, tc.want)
		}
	}
}

func TestEveryCountryTheMapCanPlaceHasAFlag(t *testing.T) {
	for code := range gazetteer().countries {
		if _, err := os.Stat(filepath.Join("..", "icons", "flags", strings.ToLower(code)+".svg")); err != nil {
			t.Errorf("%s has no flag in internal/icons/flags: %v", code, err)
		}
	}
}

func TestTrimFlagLeavesTheBadgeTheFlag(t *testing.T) {
	for in, want := range map[string]string{
		"🇯🇵 东京 01":      "东京 01",
		"🇺🇸Los Angeles": "Los Angeles",
		"东京 🇯🇵 01":      "东京 🇯🇵 01",
		"🇯🇵":            "🇯🇵",
		"Relay-7 专线":    "Relay-7 专线",
		"":              "",
	} {
		if got := TrimFlag(in); got != want {
			t.Errorf("TrimFlag(%q) = %q, want %q", in, got, want)
		}
	}
}
