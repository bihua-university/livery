package locate

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const traceBody = "fl=71f500\nh=www.cloudflare.com\nip=203.0.113.7\nts=1796290000.123\nvisit_scheme=https\n" +
	"uag=Go-http-client/2.0\ncolo=NRT\nsliver=none\nhttp=http/2\nloc=JP\ntls=TLSv1.3\nsni=plaintext\nwarp=off\ngateway=off\n"

func traceServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestProbePlacesThisDeviceAndRemembersIt(t *testing.T) {
	dir := t.TempDir()
	srv := traceServer(t, http.StatusOK, traceBody)
	l := New(dir)
	l.endpoint = srv.URL

	if _, _, ok := l.Last(); ok {
		t.Fatal("a fresh locator should know no place")
	}
	before := time.Now()
	place, err := l.Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if place.Country != "JP" || place.EN != "Tokyo" {
		t.Fatalf("Probe = %s %q, want JP Tokyo", place.Country, place.EN)
	}

	// Another run of the app reads it back without asking again.
	srv.Close()
	again := New(dir)
	got, at, ok := again.Last()
	if !ok || got != place {
		t.Fatalf("Last after restart = %+v (%v), want %+v", got, ok, place)
	}
	if at.Before(before.Add(-time.Second)) || at.After(time.Now().Add(time.Second)) {
		t.Fatalf("Last reports it was measured at %v", at)
	}
}

func TestProbeFailureKeepsWhatWasKnown(t *testing.T) {
	dir := t.TempDir()
	l := New(dir)
	l.endpoint = traceServer(t, http.StatusOK, traceBody).URL
	known, err := l.Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}

	for name, srv := range map[string]*httptest.Server{
		"an error status":    traceServer(t, http.StatusBadGateway, "bad gateway"),
		"no country":         traceServer(t, http.StatusOK, "ip=203.0.113.7\ncolo=NRT\n"),
		"an unknown country": traceServer(t, http.StatusOK, "loc=XX\ncolo=NRT\n"),
	} {
		l.endpoint = srv.URL
		if _, err := l.Probe(context.Background()); err == nil {
			t.Errorf("Probe with %s should fail", name)
		}
		if got, _, ok := l.Last(); !ok || got != known {
			t.Errorf("after %s, Last = %+v (%v), want %+v kept", name, got, ok, known)
		}
	}
}

func TestProbeStopsWithItsContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })

	l := New(t.TempDir())
	l.endpoint = srv.URL
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := l.Probe(ctx); err == nil {
		t.Fatal("Probe should fail once its context is done")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Probe took %v to give up", took)
	}
}

func TestLastIgnoresADamagedCache(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, cacheFile), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _, ok := New(dir).Last(); ok {
		t.Fatalf("Last = %+v from a damaged cache, want nothing", got)
	}
}

func TestThroughAsksByWayOfTheProxyWithItsLogin(t *testing.T) {
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := strings.Cut(decodeBasic(r.Header.Get("Proxy-Authorization")), ":")
		asked = append(asked, r.URL.Host+" "+user+":"+pass)
		_, _ = w.Write([]byte(traceBody))
	}))
	t.Cleanup(proxy.Close)
	via, _ := url.Parse(proxy.URL)
	via.User = url.UserPassword("livery", "secret")

	dir := t.TempDir()
	l := New(dir)
	l.endpoint = "http://trace.invalid/cdn-cgi/trace"
	for range 2 {
		got, err := l.Through(context.Background(), via)
		if err != nil {
			t.Fatalf("Through: %v", err)
		}
		if got.IP != "203.0.113.7" || got.Loc != "JP" || got.Colo != "NRT" {
			t.Fatalf("Through = %+v", got)
		}
		if place, ok := got.Place(); !ok || place.EN != "Tokyo" {
			t.Fatalf("Place = %+v, %v", place, ok)
		}
	}
	if len(asked) != 2 || asked[0] != "trace.invalid livery:secret" {
		t.Fatalf("the proxy saw %q", asked)
	}
	if _, _, ok := l.Last(); ok {
		t.Fatal("a node's exit is not where this device is")
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("Through should write nothing: %v", files)
	}
}

func TestRememberKeepsWhereThisDeviceIsWithoutItsAddress(t *testing.T) {
	dir := t.TempDir()
	l := New(dir)
	place, ok := l.Remember(Trace{IP: "203.0.113.7", Loc: "JP", Colo: "NRT"})
	if !ok || place.EN != "Tokyo" {
		t.Fatalf("Remember = %+v, %v", place, ok)
	}
	got, _, ok := New(dir).Last()
	if !ok || got != place {
		t.Fatalf("Last after Remember = %+v, %v", got, ok)
	}
	data, _ := os.ReadFile(filepath.Join(dir, cacheFile))
	if strings.Contains(string(data), "203.0.113.7") {
		t.Fatalf("the cache file holds the device's address: %s", data)
	}
	if _, ok := l.Remember(Trace{IP: "203.0.113.7", Loc: "XX"}); ok {
		t.Fatal("an unknown country should not be remembered")
	}
	if got, _, _ := l.Last(); got != place {
		t.Fatalf("an unknown country replaced what was known: %+v", got)
	}
}

func decodeBasic(header string) string {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(header, "Basic "))
	if err != nil {
		return ""
	}
	return string(raw)
}
