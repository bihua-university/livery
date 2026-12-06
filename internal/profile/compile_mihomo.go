package profile

import (
	"bytes"
	"fmt"
	"net/netip"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/bihua-university/livery/internal/model"
)

// CompileForCore compiles a profile (Mihomo/Clash YAML, sing-box JSON, or URI list)
// into a ready-to-run configuration for settings.CoreType without mutating the source profile.
// It opens no exit probe: what a core runs comes from Manager.RenderActive.
func CompileForCore(raw []byte, prof model.Profile, settings model.AppSettings) ([]byte, error) {
	return compileForCore(raw, prof, settings, model.ExitProbe{}, mihomoScripts{})
}

func compileForCore(raw []byte, prof model.Profile, settings model.AppSettings, probe model.ExitProbe, scripts mihomoScripts) ([]byte, error) {
	if model.NormalizeCoreType(settings.CoreType) == model.CoreSingBox {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			converted, _, err := ConvertToSingBox(raw)
			if err != nil {
				return nil, err
			}
			raw = converted
		}
		return compileSingBox(raw, prof, settings, probe)
	}
	return compileMihomo(raw, prof, settings, probe, scripts)
}

// CompileMihomo merges a raw Clash/Mihomo YAML (or sing-box JSON / URI) profile with
// AppSettings, ProfileOverride, and CustomRules into a ready-to-run Mihomo YAML config.
func CompileMihomo(raw []byte, prof model.Profile, settings model.AppSettings) ([]byte, error) {
	return compileMihomo(raw, prof, settings, model.ExitProbe{}, mihomoScripts{})
}

func compileMihomo(raw []byte, prof model.Profile, settings model.AppSettings, probe model.ExitProbe, scripts mihomoScripts) ([]byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty profile")
	}

	var cfg map[string]any
	if trimmed[0] != '{' && trimmed[0] != '[' {
		if err := yaml.Unmarshal(trimmed, &cfg); err != nil || !isClashYAMLMap(cfg) {
			cfg = nil
		}
	}
	if cfg == nil {
		converted, _, err := ConvertToMihomo(trimmed)
		if err != nil {
			return nil, err
		}
		if err := yaml.Unmarshal(converted, &cfg); err != nil {
			return nil, fmt.Errorf("invalid profile YAML: %w", err)
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
	}

	// 1. Optional profile-level JSON/YAML merge patch.
	if strings.TrimSpace(prof.Override.PatchJSON) != "" {
		var patch map[string]any
		if err := yaml.Unmarshal([]byte(prof.Override.PatchJSON), &patch); err != nil {
			return nil, fmt.Errorf("invalid override patch: %w", err)
		}
		if patch != nil {
			cfg = deepMerge(cfg, patch)
		}
	}

	// Preserve profile values until a core option is explicitly set.
	if settings.TCPConcurrent != nil {
		cfg["tcp-concurrent"] = *settings.TCPConcurrent
	}
	if settings.IPv6 != nil {
		cfg["ipv6"] = *settings.IPv6
	}
	if settings.GeoDataLoader == "standard" || settings.GeoDataLoader == "memconservative" {
		cfg["geodata-loader"] = settings.GeoDataLoader
	}

	// 2. Log level override.
	if prof.Override.OverrideLog || cfg["log-level"] == nil {
		if lvl := mapMihomoLogLevel(settings.LogLevel); lvl != "" {
			cfg["log-level"] = lvl
		}
	}

	// 3. Clash API controller injection (required for telemetry, proxies, connections, rules).
	applyMihomoController(cfg, settings)
	if settings.ProxyMode != "" {
		cfg["mode"] = string(settings.ProxyMode)
	}

	// 4. Mixed inbound & LAN access.
	_, hasPort := cfg["port"]
	_, hasSocks := cfg["socks-port"]
	_, hasMixed := cfg["mixed-port"]
	if prof.Override.OverrideInbounds || (!hasPort && !hasSocks && !hasMixed) {
		mPort := settings.MixedPort
		if mPort <= 0 {
			mPort = model.DefaultMixedPort
		}
		cfg["mixed-port"] = mPort
		cfg["allow-lan"] = settings.AllowLAN
		if prof.Override.OverrideInbounds {
			delete(cfg, "port")
			delete(cfg, "socks-port")
		}
	}

	// 5. TUN mode.
	if settings.TUNEnabled {
		stack := settings.TUNStack
		if stack == "" {
			stack = model.DefaultTUNStack
		}
		mtu := settings.TUNMTU
		if mtu <= 0 {
			mtu = model.DefaultTUNMTU
		}
		iface := settings.TUNInterfaceName
		if iface == "" {
			iface = model.DefaultTUNInterfaceName
		}
		tunObj, _ := cfg["tun"].(map[string]any)
		if tunObj == nil {
			tunObj = map[string]any{}
		}
		tunObj["enable"] = true
		tunObj["stack"] = stack
		tunObj["mtu"] = mtu
		tunObj["auto-route"] = settings.TUNAutoRoute
		tunObj["strict-route"] = settings.TUNStrictRoute
		tunObj["auto-detect-interface"] = true
		tunObj["device"] = iface
		if isIPv4OnlyDNSHijack(strSlice(tunObj["dns-hijack"])) {
			tunObj["dns-hijack"] = []string{"any:53", "tcp://any:53"}
		}
		if runtime.GOOS == "darwin" && strings.TrimSpace(strVal(tunObj["dns-mode"])) == "" {
			tunObj["dns-mode"] = "native"
		}
		excludes := strSlice(tunObj["route-exclude-address"])
		if settings.TUNBypassPrivateRoute {
			excludes = appendUniqueStrings(excludes, privateRouteAddresses...)
		}
		excludes = appendUniqueStrings(excludes, tailscaleRouteExcludeAddresses...)
		tunObj["route-exclude-address"] = excludes
		cfg["tun"] = tunObj
	} else {
		if tunObj, ok := cfg["tun"].(map[string]any); ok && tunObj != nil {
			tunObj["enable"] = false
			cfg["tun"] = tunObj
		}
	}

	mode := prof.Override.DNSMode
	overrideDNS := mode == "fake-ip" || mode == "redir-host"
	dns, _ := cfg["dns"].(map[string]any)
	if settings.TUNEnabled || overrideDNS {
		if dns == nil {
			dns = defaultMihomoDNSMap()
			cfg["dns"] = dns
		}
		dns["enable"] = true
	}
	if overrideDNS {
		dns["enhanced-mode"] = mode
		if len(strSlice(dns["nameserver"])) == 0 {
			dns["nameserver"] = defaultMihomoDNSMap()["nameserver"]
		}
	}
	applyMihomoIPv6DNS(dns, settings.IPv6)
	if boolVal(dns["enable"]) {
		ensureMihomoTailscaleDNS(dns)
	}

	// 5b. GeoIP / GeoSite database settings.
	if settings.GeoDataMode {
		cfg["geodata-mode"] = true
	}
	if settings.GeoAutoUpdate {
		cfg["geo-auto-update"] = true
		if settings.GeoUpdateIntervalH > 0 {
			cfg["geo-update-interval"] = settings.GeoUpdateIntervalH
		}
	}
	geox, _ := cfg["geox-url"].(map[string]any)
	if geox == nil {
		geox = map[string]any{}
	}
	if u := model.EffectiveGeoURL(settings.GeoSource, settings.GeoIPURL); u != "" {
		geox["geoip"] = u
	}
	if u := model.EffectiveGeoURL(settings.GeoSource, settings.GeoSiteURL); u != "" {
		geox["geosite"] = u
	}
	if u := model.EffectiveGeoURL(settings.GeoSource, settings.MMDBURL); u != "" {
		geox["mmdb"] = u
	}
	if u := model.EffectiveGeoURL(settings.GeoSource, settings.ASNURL); u != "" {
		geox["asn"] = u
	}
	if len(geox) > 0 {
		cfg["geox-url"] = geox
	}

	// 5c. Extension scripts (Global Script -> Profile Script) run after AppSettings so script
	// overrides take precedence without mutating persisted settings, followed by Livery invariants.
	ranScript := false
	if strings.TrimSpace(scripts.GlobalSource) != "" {
		var err error
		cfg, err = runMihomoScript(ScriptScopeGlobal, prof.ID, prof.Name, scripts.GlobalSource, cfg, scripts.TimeoutMs, scripts.OnLog)
		if err != nil {
			return nil, err
		}
		ranScript = true
	}
	if strings.TrimSpace(scripts.ProfileSource) != "" {
		var err error
		cfg, err = runMihomoScript(ScriptScopeProfile, prof.ID, prof.Name, scripts.ProfileSource, cfg, scripts.TimeoutMs, scripts.OnLog)
		if err != nil {
			return nil, err
		}
		ranScript = true
	}
	if ranScript {
		applyMihomoController(cfg, settings)
		enforceMihomoTUNInvariant(cfg, settings)
	}
	ensureMihomoTUNFakeIPRoutes(cfg)

	// 6. Custom routing rules & Tailscale direct bypass rules injection.
	existing := strSlice(cfg["rules"])
	var prepended, appended []string
	for _, r := range settings.CustomRules {
		if !r.Enabled || strings.TrimSpace(r.Pattern) == "" || strings.TrimSpace(r.Outbound) == "" {
			continue
		}
		if r.FromConnection && r.Outbound != "direct" && r.Outbound != "block" && r.Outbound != "GLOBAL" && !hasNamedEntry(cfg["proxy-groups"], "name", r.Outbound) {
			continue // This profile does not provide the selected group.
		}
		lines := customRuleToClashLines(r, cfg)
		if r.Prepend {
			prepended = append(prepended, lines...)
		} else {
			appended = append(appended, lines...)
		}
	}
	tailscaleDirect := missingTailscaleClashRules(existing)
	var beforeMatch, afterOrMatch []string
	for _, line := range existing {
		upper := strings.ToUpper(strings.TrimSpace(line))
		if strings.HasPrefix(upper, "MATCH,") || strings.HasPrefix(upper, "FINAL,") || len(afterOrMatch) > 0 {
			afterOrMatch = append(afterOrMatch, line)
		} else {
			beforeMatch = append(beforeMatch, line)
		}
	}
	merged := make([]string, 0, len(prepended)+len(tailscaleDirect)+len(existing)+len(appended))
	merged = append(merged, prepended...)
	merged = append(merged, tailscaleDirect...)
	merged = append(merged, beforeMatch...)
	merged = append(merged, appended...)
	merged = append(merged, afterOrMatch...)
	if len(merged) > 0 || cfg["rules"] != nil {
		cfg["rules"] = merged
	}

	// 7. The exit map's probe entry.
	addMihomoExitProbe(cfg, probe)

	out, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func applyMihomoController(cfg map[string]any, settings model.AppSettings) {
	host := settings.ClashAPIHost
	if host == "" {
		host = model.DefaultClashAPIHost
	}
	port := settings.ClashAPIPort
	if port <= 0 {
		port = model.DefaultClashAPIPort
	}
	cfg["external-controller"] = fmt.Sprintf("%s:%d", host, port)
	if settings.ClashAPISecret != "" {
		cfg["secret"] = settings.ClashAPISecret
	} else {
		delete(cfg, "secret")
	}
}

// enforceMihomoTUNInvariant preserves script TUN overrides (stack, mtu, dns-hijack, etc.)
// while keeping tun.enable gated by Livery's privilege-checked TUNEnabled switch.
func enforceMihomoTUNInvariant(cfg map[string]any, settings model.AppSettings) {
	if settings.TUNEnabled {
		tunObj, _ := cfg["tun"].(map[string]any)
		if tunObj == nil {
			tunObj = map[string]any{}
		}
		tunObj["enable"] = true
		cfg["tun"] = tunObj
		dns, _ := cfg["dns"].(map[string]any)
		if dns == nil {
			dns = defaultMihomoDNSMap()
			applyMihomoIPv6DNS(dns, settings.IPv6)
			cfg["dns"] = dns
		}
		dns["enable"] = true
		ensureMihomoTailscaleDNS(dns)
		return
	}
	if tunObj, ok := cfg["tun"].(map[string]any); ok && tunObj != nil {
		tunObj["enable"] = false
		cfg["tun"] = tunObj
	}
	if dns, ok := cfg["dns"].(map[string]any); ok && boolVal(dns["enable"]) {
		ensureMihomoTailscaleDNS(dns)
	}
}

// EffectiveMihomoMixedPort extracts the active mixed or HTTP proxy port from compiled Mihomo YAML.
func EffectiveMihomoMixedPort(compiled []byte, fallback int) int {
	var parsed struct {
		MixedPort int `yaml:"mixed-port"`
		Port      int `yaml:"port"`
	}
	if err := yaml.Unmarshal(compiled, &parsed); err == nil {
		if parsed.MixedPort > 0 && parsed.MixedPort <= 65535 {
			return parsed.MixedPort
		}
		if parsed.Port > 0 && parsed.Port <= 65535 {
			return parsed.Port
		}
	}
	if fallback > 0 && fallback <= 65535 {
		return fallback
	}
	return model.DefaultMixedPort
}

var privateRouteAddresses = []string{
	"0.0.0.0/8",
	"10.0.0.0/8",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"224.0.0.0/4",
	"255.255.255.255/32",
	"fc00::/7",
	"fe80::/10",
	"ff00::/8",
}

var tailscaleRouteExcludeAddresses = []string{
	"100.64.0.0/10",
	"fd7a:115c:a1e0::/48",
}

var microsoftNCSIFakeIPFilters = []string{
	"dns.msftncsi.com",
	"www.msftncsi.com",
	"ipv6.msftncsi.com",
	"www.msftconnecttest.com",
	"ipv6.msftconnecttest.com",
}

const (
	defaultMihomoFakeIPRange  = "198.18.0.1/16"
	// RFC 5180 IPv6 benchmarking block: mirrors 198.18.0.1/16, avoids fc00::/7 ULA exclusions,
	// and is required because Mihomo returns ENODATA for AAAA queries when fake-ip-range6 is empty.
	defaultMihomoFakeIPRange6 = "2001:2::1/48"
)

func isIPv4OnlyDNSHijack(entries []string) bool {
	if len(entries) == 0 {
		return true
	}
	for _, raw := range entries {
		s := strings.ToLower(strings.TrimSpace(raw))
		s = strings.TrimPrefix(s, "udp://")
		s = strings.TrimPrefix(s, "tcp://")
		if s != "0.0.0.0:53" {
			return false
		}
	}
	return true
}

func applyMihomoIPv6DNS(dnsObj map[string]any, ipv6 *bool) {
	if ipv6 == nil || dnsObj == nil {
		return
	}
	dnsObj["ipv6"] = *ipv6
	if *ipv6 && strings.EqualFold(strings.TrimSpace(strVal(dnsObj["enhanced-mode"])), "fake-ip") &&
		strings.TrimSpace(strVal(dnsObj["fake-ip-range6"])) == "" {
		dnsObj["fake-ip-range6"] = defaultMihomoFakeIPRange6
	}
}

// ensureMihomoTUNFakeIPRoutes carves active Fake-IP CIDRs out of Mihomo's TUN route-exclude lists
// so private-route bypasses (notably fc00::/7) do not blackhole Fake-IP traffic.
func ensureMihomoTUNFakeIPRoutes(cfg map[string]any) {
	tunObj, _ := cfg["tun"].(map[string]any)
	if tunObj == nil || !boolVal(tunObj["enable"]) {
		return
	}
	dnsObj, _ := cfg["dns"].(map[string]any)
	if dnsObj == nil || !boolVal(dnsObj["enable"]) {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(strVal(dnsObj["enhanced-mode"])), "fake-ip") {
		return
	}

	var keep []netip.Prefix
	v4Raw := strings.TrimSpace(strVal(dnsObj["fake-ip-range"]))
	if v4Raw == "" {
		v4Raw = defaultMihomoFakeIPRange
	}
	if p, err := netip.ParsePrefix(v4Raw); err == nil {
		keep = append(keep, p.Masked())
	}
	if boolVal(dnsObj["ipv6"]) {
		if v6Raw := strings.TrimSpace(strVal(dnsObj["fake-ip-range6"])); v6Raw != "" {
			if p, err := netip.ParsePrefix(v6Raw); err == nil {
				keep = append(keep, p.Masked())
			}
		}
	}
	if len(keep) == 0 {
		return
	}

	for _, key := range []string{"route-exclude-address", "inet4-route-exclude-address", "inet6-route-exclude-address"} {
		excludes := strSlice(tunObj[key])
		if len(excludes) == 0 {
			continue
		}
		if adjusted, changed := excludePrefixesFromRoutes(excludes, keep); changed {
			tunObj[key] = adjusted
		}
	}
}

func excludePrefixesFromRoutes(excludes []string, keep []netip.Prefix) ([]string, bool) {
	out := make([]string, 0, len(excludes))
	changed := false
	for _, raw := range excludes {
		p, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			out = append(out, raw)
			continue
		}
		parts := []netip.Prefix{p.Masked()}
		split := false
		for _, k := range keep {
			var next []netip.Prefix
			for _, cur := range parts {
				if !cur.Overlaps(k) {
					next = append(next, cur)
					continue
				}
				split = true
				next = append(next, subtractPrefix(cur, k)...)
			}
			parts = next
		}
		if !split {
			out = append(out, raw)
			continue
		}
		changed = true
		for _, part := range parts {
			out = append(out, part.String())
		}
	}
	if !changed {
		return excludes, false
	}
	return appendUniqueStrings(nil, out...), true
}

// subtractPrefix returns the minimal disjoint set of prefixes covering outer \ inner.
func subtractPrefix(outer, inner netip.Prefix) []netip.Prefix {
	outer = outer.Masked()
	inner = inner.Masked()
	if !outer.Overlaps(inner) {
		return []netip.Prefix{outer}
	}
	if outer.Bits() >= inner.Bits() {
		return nil
	}
	var out []netip.Prefix
	cur := outer
	for cur.Bits() < inner.Bits() {
		left, right := splitPrefix(cur)
		if left.Overlaps(inner) {
			out = append(out, right)
			cur = left
		} else {
			out = append(out, left)
			cur = right
		}
	}
	return out
}

func splitPrefix(p netip.Prefix) (netip.Prefix, netip.Prefix) {
	p = p.Masked()
	bits := p.Bits()
	addr := p.Addr()
	left := netip.PrefixFrom(addr, bits+1)
	if addr.Is4() {
		b := addr.As4()
		b[bits/8] |= 1 << (7 - bits%8)
		return left, netip.PrefixFrom(netip.AddrFrom4(b), bits+1)
	}
	b := addr.As16()
	b[bits/8] |= 1 << (7 - bits%8)
	return left, netip.PrefixFrom(netip.AddrFrom16(b), bits+1)
}

func defaultMihomoDNSMap() map[string]any {
	return map[string]any{
		"enable":                  true,
		"enhanced-mode":           "fake-ip",
		"fake-ip-range":           "198.18.0.1/16",
		"fake-ip-filter":          append([]string{"+.lan", "+.local", "+.ts.net"}, microsoftNCSIFakeIPFilters...),
		"proxy-server-nameserver": []string{"223.5.5.5", "119.29.29.29"},
		"nameserver":              []string{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query", "223.5.5.5"},
		"fallback":                []string{"https://dns.cloudflare.com/dns-query", "https://dns.google/dns-query"},
		"fallback-filter": map[string]any{
			"geoip":      true,
			"geoip-code": "CN",
			"ipcidr":     []string{"240.0.0.0/4"},
		},
		"nameserver-policy": map[string]any{
			"+.ts.net": "system",
		},
	}
}

func ensureMihomoTailscaleDNS(dnsObj map[string]any) {
	if dnsObj == nil {
		return
	}
	// These bypass domains are blacklist entries. A whitelist reverses their
	// meaning, and a rule-mode filter requires full routing rules.
	switch strings.ToLower(strVal(dnsObj["fake-ip-filter-mode"])) {
	case "", "blacklist":
		filters := strSlice(dnsObj["fake-ip-filter"])
		dnsObj["fake-ip-filter"] = appendUniqueStrings(filters, append([]string{"+.ts.net"}, microsoftNCSIFakeIPFilters...)...)
	}

	policy, _ := dnsObj["nameserver-policy"].(map[string]any)
	if policy == nil {
		policy = map[string]any{}
	}
	if _, has := policy["+.ts.net"]; !has {
		policy["+.ts.net"] = "system"
	}
	dnsObj["nameserver-policy"] = policy
}

func missingTailscaleClashRules(existing []string) []string {
	hasRule := func(substr string) bool {
		upperSub := strings.ToUpper(substr)
		for _, line := range existing {
			compact := strings.ReplaceAll(strings.ToUpper(line), " ", "")
			if strings.Contains(compact, upperSub) {
				return true
			}
		}
		return false
	}
	var out []string
	if !hasRule(",TS.NET,") {
		out = append(out, "DOMAIN-SUFFIX,ts.net,DIRECT")
	}
	if !hasRule(",100.64.0.0/10,") {
		out = append(out, "IP-CIDR,100.64.0.0/10,DIRECT,no-resolve")
	}
	if !hasRule(",FD7A:115C:A1E0::/48,") {
		out = append(out, "IP-CIDR6,fd7a:115c:a1e0::/48,DIRECT,no-resolve")
	}
	return out
}

func mapMihomoLogLevel(lvl string) string {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case "warn", "warning":
		return "warning"
	case "trace", "debug":
		return "debug"
	case "info", "error", "silent":
		return strings.ToLower(strings.TrimSpace(lvl))
	default:
		return "info"
	}
}

func customRuleToClashLines(r model.CustomRule, cfg map[string]any) []string {
	var clashType, extra string
	switch r.MatchType {
	case "domain":
		clashType = "DOMAIN"
	case "domain_suffix":
		clashType = "DOMAIN-SUFFIX"
	case "domain_keyword":
		clashType = "DOMAIN-KEYWORD"
	case "domain_regex":
		clashType = "DOMAIN-REGEX"
	case "ip_cidr":
		clashType = "IP-CIDR"
		extra = ",no-resolve"
	case "process_name":
		clashType = "PROCESS-NAME"
	default:
		return nil
	}
	target := resolveClashOutbound(r.Outbound, cfg)
	parts := strings.Split(r.Pattern, ",")
	var lines []string
	for _, pat := range parts {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s,%s,%s%s", clashType, pat, target, extra))
	}
	return lines
}

func resolveClashOutbound(outbound string, cfg map[string]any) string {
	trimmed := strings.TrimSpace(outbound)
	switch strings.ToLower(trimmed) {
	case "direct":
		return "DIRECT"
	case "reject", "block":
		return "REJECT"
	}
	if groups, ok := cfg["proxy-groups"].([]any); ok {
		for _, raw := range groups {
			if gm, ok := raw.(map[string]any); ok {
				if name, _ := gm["name"].(string); strings.EqualFold(name, trimmed) {
					return name
				}
			}
		}
	}
	return trimmed
}
