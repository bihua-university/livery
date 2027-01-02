package profile

import (
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/bihua-university/livery/internal/model"
)

var (
	fakeIPv4Range = netip.MustParsePrefix("198.18.0.0/15")
	fakeIPv6Range = netip.MustParsePrefix("fc00::/18")
)

// IsFakeIP reports whether raw parses as an IP inside Mihomo's standard Fake-IP ranges
// (198.18.0.0/15 or fc00::/18).
func IsFakeIP(raw string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return fakeIPv4Range.Contains(addr) || fakeIPv6Range.Contains(addr)
}

// NormalizeLookupTarget extracts a clean lowercase host or IP from a user-entered domain,
// URL (e.g. https://api.openai.com/v1), or host:port string.
func NormalizeLookupTarget(raw string) (host string, ip netip.Addr, isIP bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", netip.Addr{}, false
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			s = u.Hostname()
		}
	} else {
		// Strip path/query when user pastes "example.com/foo" without a scheme.
		if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
			s = s[:idx]
		}
		if h, _, err := net.SplitHostPort(s); err == nil && h != "" {
			s = h
		}
	}
	s = strings.TrimSuffix(strings.Trim(strings.TrimSpace(s), "[]"), ".")
	if addr, err := netip.ParseAddr(s); err == nil {
		addr = addr.Unmap()
		return addr.String(), addr, true
	}
	return strings.ToLower(s), netip.Addr{}, false
}

// RuleMatchResult describes the first explicit routing rule matched for a target host/IP,
// alongside any preceding opaque kernel-evaluated rules (RuleSet, GeoSite, GeoIP, IPASN)
// that Mihomo evaluates dynamically before reaching the matched rule.
type RuleMatchResult struct {
	Matched         bool
	Index           int // 1-based position in the active rule table
	Rule            model.RuleEntry
	MatchedIP       string            // populated when matched via an IP-CIDR rule using a resolved IP
	PrecedingOpaque []model.RuleEntry // opaque rules appearing before the matched rule
}

// MatchRules evaluates rules in priority order against targetHost and optional resolvedIPs.
// Fake-IP addresses in resolvedIPs are ignored for IP-CIDR rules so synthetic addresses do not
// trigger false CIDR hits.
func MatchRules(targetHost string, resolvedIPs []string, rules []model.RuleEntry) RuleMatchResult {
	host, directIP, isIP := NormalizeLookupTarget(targetHost)
	if host == "" {
		return RuleMatchResult{}
	}

	var candidateIPs []netip.Addr
	if isIP {
		candidateIPs = append(candidateIPs, directIP)
	}
	for _, raw := range resolvedIPs {
		addr, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		addr = addr.Unmap()
		if fakeIPv4Range.Contains(addr) || fakeIPv6Range.Contains(addr) {
			continue
		}
		candidateIPs = append(candidateIPs, addr)
	}

	var opaque []model.RuleEntry
	for i, r := range rules {
		kind := normalizeRuleKind(r.Type)
		switch kind {
		case "MATCH", "FINAL":
			return RuleMatchResult{
				Matched:         true,
				Index:           i + 1,
				Rule:            r,
				PrecedingOpaque: opaque,
			}
		case "DOMAIN":
			if !isIP && strings.EqualFold(host, strings.TrimSuffix(strings.TrimSpace(r.Payload), ".")) {
				return RuleMatchResult{Matched: true, Index: i + 1, Rule: r, PrecedingOpaque: opaque}
			}
		case "DOMAINSUFFIX":
			suf := strings.ToLower(strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(r.Payload), "."), "."))
			if !isIP && suf != "" && (host == suf || strings.HasSuffix(host, "."+suf)) {
				return RuleMatchResult{Matched: true, Index: i + 1, Rule: r, PrecedingOpaque: opaque}
			}
		case "DOMAINKEYWORD":
			kw := strings.ToLower(strings.TrimSpace(r.Payload))
			if !isIP && kw != "" && strings.Contains(host, kw) {
				return RuleMatchResult{Matched: true, Index: i + 1, Rule: r, PrecedingOpaque: opaque}
			}
		case "DOMAINWILDCARD":
			if !isIP && matchDomainWildcard(host, strings.ToLower(strings.TrimSpace(r.Payload))) {
				return RuleMatchResult{Matched: true, Index: i + 1, Rule: r, PrecedingOpaque: opaque}
			}
		case "DOMAINREGEX":
			if !isIP {
				if re, err := regexp.Compile(strings.TrimSpace(r.Payload)); err == nil && re.MatchString(host) {
					return RuleMatchResult{Matched: true, Index: i + 1, Rule: r, PrecedingOpaque: opaque}
				}
			}
		case "IPCIDR", "IPCIDR6":
			cidr := strings.TrimSpace(r.Payload)
			if pfx, err := netip.ParsePrefix(cidr); err == nil {
				for _, addr := range candidateIPs {
					if kind == "IPCIDR6" && addr.Is4() {
						continue
					}
					if pfx.Contains(addr) {
						return RuleMatchResult{
							Matched:         true,
							Index:           i + 1,
							Rule:            r,
							MatchedIP:       addr.String(),
							PrecedingOpaque: opaque,
						}
					}
				}
			}
		case "RULESET", "GEOSITE", "GEOIP", "IPASN":
			// Only relevant if domain-based (for domains) or IP-based (for IPs / resolved IPs).
			if (kind == "GEOSITE" && isIP) || ((kind == "GEOIP" || kind == "IPASN") && len(candidateIPs) == 0 && !isIP) {
				continue
			}
			opaque = append(opaque, r)
		}
	}
	return RuleMatchResult{PrecedingOpaque: opaque}
}

func normalizeRuleKind(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := range len(raw) {
		c := raw[i]
		if c == '-' || c == '_' || c == ' ' {
			continue
		}
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

// matchDomainWildcard matches Mihomo DOMAIN-WILDCARD patterns where '*' matches a single label
// (or segment without dots) and '+' matches one or more labels (including dots).
func matchDomainWildcard(host, pattern string) bool {
	if pattern == "" {
		return false
	}
	var b strings.Builder
	b.WriteString("^")
	if strings.HasPrefix(pattern, "+.") {
		b.WriteString(`(?:.+\.)?`)
		pattern = pattern[2:]
	}
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(`[^.]*`)
		case '+':
			b.WriteString(`.+`)
		case '.':
			b.WriteString(`\.`)
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(host)
}
