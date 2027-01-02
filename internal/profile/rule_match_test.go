package profile

import (
	"testing"

	"github.com/bihua-university/livery/internal/model"
)

func TestNormalizeLookupTarget(t *testing.T) {
	cases := []struct {
		in   string
		host string
		isIP bool
	}{
		{"https://API.OpenAI.com/v1/chat?k=1", "api.openai.com", false},
		{"example.com:443", "example.com", false},
		{"google.com.", "google.com", false},
		{"1.1.1.1:53", "1.1.1.1", true},
		{"[2606:4700::1111]:443", "2606:4700::1111", true},
	}
	for _, tc := range cases {
		host, _, isIP := NormalizeLookupTarget(tc.in)
		if host != tc.host || isIP != tc.isIP {
			t.Errorf("NormalizeLookupTarget(%q) = (%q, %v), want (%q, %v)", tc.in, host, isIP, tc.host, tc.isIP)
		}
	}
}

func TestIsFakeIP(t *testing.T) {
	if !IsFakeIP("198.18.0.42") || !IsFakeIP("fc00::1") {
		t.Fatal("expected Mihomo Fake-IP addresses to be detected")
	}
	if IsFakeIP("1.1.1.1") || IsFakeIP("2606:4700::1111") {
		t.Fatal("public IPs must not be flagged as Fake-IP")
	}
}

func TestMatchRulesPriorityResolvedIPAndOpaque(t *testing.T) {
	rules := []model.RuleEntry{
		{Type: "Domain", Payload: "exact.example.com", Proxy: "DIRECT"},
		{Type: "DomainSuffix", Payload: "openai.com", Proxy: "Proxy"},
		{Type: "DomainWildcard", Payload: "+.github.io", Proxy: "Proxy"},
		{Type: "RuleSet", Payload: "gfw", Proxy: "Proxy"},
		{Type: "IPCIDR", Payload: "198.18.0.0/15", Proxy: "REJECT"}, // must NOT match Fake-IP
		{Type: "IPCIDR", Payload: "10.0.0.0/8", Proxy: "DIRECT"},
		{Type: "GeoIP", Payload: "CN", Proxy: "DIRECT"},
		{Type: "Match", Payload: "*", Proxy: "Proxy"},
	}

	// Exact domain match before opaque rules -> zero preceding opaque.
	m := MatchRules("https://api.openai.com/v1", nil, rules)
	if !m.Matched || m.Index != 2 || m.Rule.Proxy != "Proxy" || len(m.PrecedingOpaque) != 0 {
		t.Fatalf("openai.com match: %+v", m)
	}

	// Wildcard match.
	m = MatchRules("docs.github.io", nil, rules)
	if !m.Matched || m.Index != 3 {
		t.Fatalf("wildcard match: %+v", m)
	}

	// Resolved Fake-IP must NOT trigger IP-CIDR 198.18.0.0/15; falls through to Match with RuleSet opaque warning.
	m = MatchRules("unknown.test", []string{"198.18.0.42"}, rules)
	if !m.Matched || m.Index != 8 || m.Rule.Type != "Match" {
		t.Fatalf("fake-ip fallthrough: %+v", m)
	}
	if len(m.PrecedingOpaque) != 1 || m.PrecedingOpaque[0].Payload != "gfw" {
		t.Fatalf("expected only gfw RuleSet preceding opaque (GeoIP skipped when no real IP), got %+v", m.PrecedingOpaque)
	}

	// Resolved real LAN IP matches IP-CIDR 10.0.0.0/8.
	m = MatchRules("nas.internal", []string{"10.1.2.3"}, rules)
	if !m.Matched || m.Index != 6 || m.MatchedIP != "10.1.2.3" {
		t.Fatalf("resolved IP-CIDR match: %+v", m)
	}
}
