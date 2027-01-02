package diagnostics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCheckWithProbesDetectsDNSAndIPv6Leaks(t *testing.T) {
	dir := t.TempDir()
	var lookedUp atomic.Int32

	proxyClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host {
		case "api64.ipify.org":
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("203.0.113.19"))}, nil
		case "api.ipquery.io":
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ip":"203.0.113.19","risk":{"risk_score":5},"location":{"country":"Japan","city":"Tokyo"}}`))}, nil
		case "api6.ipify.org":
			return nil, errors.New("proxy has no IPv6")
		case "bash.ws":
			body := `[
				{"type":"ip","ip":"203.0.113.19","country_name":"Japan","asn":"AS12345 ProxyNet"},
				{"type":"dns","ip":"223.5.5.5","country_name":"China","asn":"AS37963 Alibaba Cloud"},
				{"type":"conclusion","ip":"DNS may be leaking."}
			]`
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		default:
			return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})}
	directV6 := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("240e:1234::1"))}, nil
	})}

	checker := New(dir)
	probes := leakProbes{
		directIPv6: directV6,
		lookupHost: func(_ context.Context, host string) ([]string, error) {
			if strings.HasSuffix(host, ".bash.ws") {
				lookedUp.Add(1)
			}
			return nil, nil
		},
		settleDelay: 0,
	}

	report := checker.checkWithProbes(context.Background(), proxyClient, &probes)
	if lookedUp.Load() != 4 {
		t.Fatalf("expected 4 bash.ws DNS lookups, got %d", lookedUp.Load())
	}
	if report.IPv6Leak.Status != LeakDetected || report.IPv6Leak.DirectIP != "240e:1234::1" || report.IPv6Leak.ProxyIP != "" {
		t.Fatalf("expected IPv6 leak detected, got %+v", report.IPv6Leak)
	}
	if report.DNSLeak.Status != LeakDetected || len(report.DNSLeak.Servers) != 1 || report.DNSLeak.Servers[0].IP != "223.5.5.5" {
		t.Fatalf("expected DNS leak detected for China resolver on Japan exit, got %+v", report.DNSLeak)
	}
}

func TestEvaluateDNSLeakAllowsGlobalAnycastAndMatchingIPv6(t *testing.T) {
	// Cloudflare DoH anycast in United States with Japan proxy exit is NOT a local ISP DNS leak.
	res := evaluateDNSLeak(dnsLeakRaw{
		servers: []DNSServer{
			{IP: "172.71.100.5", Country: "United States", ASN: "AS13335 Cloudflare, Inc."},
		},
		conclusion: "DNS may be leaking.",
	}, "Japan")
	if res.Status != LeakSafe {
		t.Fatalf("expected global Cloudflare anycast outside China to be LeakSafe, got %+v", res)
	}

	// Same IPv6 observed via direct (TUN) and proxy sockets -> LeakSafe.
	sameV6 := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("2606:4700::1"))}, nil
	})}
	v6 := checkIPv6Leak(context.Background(), sameV6, sameV6)
	if v6.Status != LeakSafe || v6.ProxyIP != "2606:4700::1" || v6.DirectIP != "2606:4700::1" {
		t.Fatalf("expected matching IPv6 to be LeakSafe, got %+v", v6)
	}

	// No direct IPv6 at all -> LeakSafe.
	failV6 := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return nil, errors.New("network unreachable")
	})}
	v6 = checkIPv6Leak(context.Background(), sameV6, failV6)
	if v6.Status != LeakSafe || v6.ProxyIP != "2606:4700::1" || v6.DirectIP != "" {
		t.Fatalf("expected no direct IPv6 to be LeakSafe, got %+v", v6)
	}
}
