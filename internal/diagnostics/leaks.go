package diagnostics

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// LeakStatus summarizes the outcome of a DNS or IPv6 leak probe.
type LeakStatus uint8

const (
	LeakUnknown LeakStatus = iota
	LeakSafe
	LeakDetected
)

// DNSServer describes an upstream DNS resolver observed during a DNS leak check.
type DNSServer struct {
	IP      string
	Country string
	ASN     string
}

// DNSLeakResult holds the DNS leak verdict and the upstream resolvers observed.
type DNSLeakResult struct {
	Status  LeakStatus
	Servers []DNSServer
	Err     error
}

// IPv6LeakResult holds the IPv6 leak verdict and observed proxied/direct IPv6 addresses.
type IPv6LeakResult struct {
	Status   LeakStatus
	ProxyIP  string
	DirectIP string
}

type leakProbes struct {
	directIPv6  *http.Client
	lookupHost  func(ctx context.Context, host string) ([]string, error)
	settleDelay time.Duration
}

func defaultLeakProbes() leakProbes {
	dialer := &net.Dialer{Timeout: 2500 * time.Millisecond}
	directV6 := &http.Client{
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				return dialer.DialContext(ctx, "tcp6", addr)
			},
		},
		Timeout:       3500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return leakProbes{
		directIPv6:  directV6,
		lookupHost:  net.DefaultResolver.LookupHost,
		settleDelay: 350 * time.Millisecond,
	}
}

func (p leakProbes) close() {
	if p.directIPv6 != nil {
		p.directIPv6.CloseIdleConnections()
	}
}

func probeIPv6(ctx context.Context, client *http.Client) string {
	if client == nil {
		return ""
	}
	sub, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	body, err := get(sub, client, "https://api6.ipify.org/")
	if err != nil {
		return ""
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(string(body)))
	if err != nil || addr.Zone() != "" || !addr.Is6() || addr.Is4In6() {
		return ""
	}
	return addr.String()
}

func checkIPv6Leak(ctx context.Context, proxyClient, directClient *http.Client) IPv6LeakResult {
	var proxyIP, directIP string
	var wg sync.WaitGroup
	wg.Go(func() { proxyIP = probeIPv6(ctx, proxyClient) })
	wg.Go(func() { directIP = probeIPv6(ctx, directClient) })
	wg.Wait()

	res := IPv6LeakResult{ProxyIP: proxyIP, DirectIP: directIP}
	switch {
	case directIP == "":
		res.Status = LeakSafe
	case proxyIP != "" && strings.EqualFold(directIP, proxyIP):
		res.Status = LeakSafe
	default:
		res.Status = LeakDetected
	}
	return res
}

type dnsLeakRaw struct {
	servers     []DNSServer
	exitCountry string
	conclusion  string
	err         error
}

func runDNSLeakProbe(ctx context.Context, proxyClient *http.Client, lookup func(context.Context, string) ([]string, error), settle time.Duration) dnsLeakRaw {
	id := randomLeakTestID()

	// Fire 4 concurrent system DNS lookups so the authoritative server observes the active OS resolvers.
	lookupCtx, cancelLookups := context.WithTimeout(ctx, 2500*time.Millisecond)
	var wg sync.WaitGroup
	for i := range 4 {
		host := fmt.Sprintf("%d.%s.bash.ws", i+1, id)
		wg.Go(func() {
			_, _ = lookup(lookupCtx, host)
		})
	}
	wg.Wait()
	cancelLookups()

	if settle > 0 {
		select {
		case <-ctx.Done():
			return dnsLeakRaw{err: ctx.Err()}
		case <-time.After(settle):
		}
	}

	sub, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := get(sub, proxyClient, fmt.Sprintf("https://bash.ws/dnsleak/test/%s?json=2", id))
	if err != nil {
		return dnsLeakRaw{err: err}
	}

	var items []struct {
		Type        string `json:"type"`
		IP          string `json:"ip"`
		CountryName string `json:"country_name"`
		ASN         string `json:"asn"`
	}
	if err := json.Unmarshal(body, &items); err != nil {
		return dnsLeakRaw{err: err}
	}

	var out dnsLeakRaw
	seen := make(map[string]struct{})
	for _, it := range items {
		switch strings.ToLower(strings.TrimSpace(it.Type)) {
		case "ip":
			if out.exitCountry == "" {
				out.exitCountry = strings.TrimSpace(it.CountryName)
			}
		case "dns":
			ip := strings.TrimSpace(it.IP)
			if ip == "" {
				continue
			}
			if _, dup := seen[ip]; dup {
				continue
			}
			seen[ip] = struct{}{}
			out.servers = append(out.servers, DNSServer{
				IP:      ip,
				Country: strings.TrimSpace(it.CountryName),
				ASN:     strings.TrimSpace(it.ASN),
			})
		case "conclusion":
			out.conclusion = strings.TrimSpace(it.IP)
		}
	}
	return out
}

func evaluateDNSLeak(raw dnsLeakRaw, proxyCountry string) DNSLeakResult {
	if raw.err != nil {
		return DNSLeakResult{Status: LeakUnknown, Err: raw.err}
	}
	if len(raw.servers) == 0 {
		return DNSLeakResult{Status: LeakUnknown}
	}
	refCountry := strings.TrimSpace(proxyCountry)
	if refCountry == "" {
		refCountry = raw.exitCountry
	}

	leaked := false
	for _, srv := range raw.servers {
		if refCountry != "" && srv.Country != "" && !countriesMatch(srv.Country, refCountry) {
			if !isGlobalAnycastResolver(srv) {
				leaked = true
				break
			}
		}
	}
	concl := strings.ToLower(raw.conclusion)
	if !leaked && refCountry == "" && strings.Contains(concl, "leak") && !strings.Contains(concl, "not leak") && !strings.Contains(concl, "no leak") {
		leaked = true
	}

	status := LeakSafe
	if leaked {
		status = LeakDetected
	}
	return DNSLeakResult{Status: status, Servers: raw.servers}
}

func countriesMatch(a, b string) bool {
	na := normalizeCountryName(a)
	nb := normalizeCountryName(b)
	return na != "" && na == nb
}

func normalizeCountryName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "us", "usa", "united states of america":
		return "united states"
	case "uk", "gb", "united kingdom of great britain and northern ireland":
		return "united kingdom"
	case "cn", "china", "people's republic of china":
		return "china"
	case "hk", "hong kong sar":
		return "hong kong"
	case "tw", "taiwan, province of china":
		return "taiwan"
	case "jp":
		return "japan"
	case "sg":
		return "singapore"
	}
	return s
}

// isGlobalAnycastResolver reports whether srv belongs to a well-known global public
// DoH/DoT provider operating outside China, avoiding false-positive DNS leak alerts
// when a proxy routes DoH through Cloudflare/Google/Quad9 anycast in a neighboring region.
func isGlobalAnycastResolver(srv DNSServer) bool {
	if normalizeCountryName(srv.Country) == "china" {
		return false
	}
	asn := strings.ToLower(srv.ASN)
	for _, provider := range []string{"cloudflare", "google", "quad9", "opendns", "cisco", "nextdns", "adguard", "woodynet"} {
		if strings.Contains(asn, provider) {
			return true
		}
	}
	return false
}

func randomLeakTestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	n := 1_000_000_000 + (binary.BigEndian.Uint64(b[:]) % 8_999_999_999)
	return fmt.Sprintf("%d", n)
}
