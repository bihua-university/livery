// Package locate finds where traffic reaches the internet from: this device's own, so the exit
// map knows where to draw "you", and a node's, measured through a proxy that leaves by it.
package locate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bihua-university/livery/internal/geo"
)

const (
	// traceURL answers with the caller's address, its country and the nearest Cloudflare data
	// centre.
	traceURL  = "https://www.cloudflare.com/cdn-cgi/trace"
	cacheFile = "self-location.json"
)

// Trace is what Cloudflare's trace says of a request: the address it came from, that address's
// country, and the data centre that answered it.
type Trace struct {
	IP, Loc, Colo string
}

// Place is where the trace puts the request.
func (t Trace) Place() (geo.Place, bool) { return geo.FromTrace(t.Loc, t.Colo) }

// record is what the cache file keeps of a trace: the codes that place the device, never its
// address.
type record struct {
	Loc  string    `json:"loc"`
	Colo string    `json:"colo"`
	At   time.Time `json:"at"`
}

// Locator measures this device's place and remembers the last answer across runs.
type Locator struct {
	cachePath string
	endpoint  string

	mu     sync.Mutex
	loaded bool
	last   record
}

// New returns a locator that keeps its last answer in dataDir.
func New(dataDir string) *Locator {
	return &Locator{cachePath: filepath.Join(dataDir, cacheFile), endpoint: traceURL}
}

// Last returns the place last measured and when, without asking the network.
func (l *Locator) Last() (geo.Place, time.Time, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.loaded {
		l.loaded = true
		if data, err := os.ReadFile(l.cachePath); err == nil {
			var r record
			if json.Unmarshal(data, &r) == nil {
				l.last = r
			}
		}
	}
	place, ok := geo.FromTrace(l.last.Loc, l.last.Colo)
	return place, l.last.At, ok
}

// Probe asks Cloudflare where this device connects from and remembers the answer. The request
// goes out directly, past any proxy the environment names, so it is only right while nothing
// tunnels the device's own traffic: under TUN it would find the proxy's exit instead.
func (l *Locator) Probe(ctx context.Context) (geo.Place, error) {
	t, err := l.Through(ctx, nil)
	if err != nil {
		return geo.Place{}, err
	}
	place, ok := l.Remember(t)
	if !ok {
		return geo.Place{}, fmt.Errorf("no known country in the trace (loc=%q)", t.Loc)
	}
	return place, nil
}

// Through asks for the trace through the HTTP proxy at proxy, whose user info is its login, on a
// connection of its own: one kept alive would still leave the way the proxy sent it before. A
// nil proxy asks directly, past any proxy the environment names. Nothing is remembered.
func (l *Locator) Through(ctx context.Context, proxy *url.URL) (Trace, error) {
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	if proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	}
	client := &http.Client{Transport: transport, Timeout: 8 * time.Second}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.endpoint, nil)
	if err != nil {
		return Trace{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Trace{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Trace{}, fmt.Errorf("%s: HTTP %d", req.URL.Host, resp.StatusCode)
	}

	var t Trace
	lines := bufio.NewScanner(io.LimitReader(resp.Body, 16<<10))
	for lines.Scan() {
		switch key, value, _ := strings.Cut(strings.TrimSpace(lines.Text()), "="); key {
		case "ip":
			t.IP = value
		case "loc":
			t.Loc = value
		case "colo":
			t.Colo = value
		}
	}
	if err := lines.Err(); err != nil {
		return Trace{}, err
	}
	if t.IP == "" && t.Loc == "" {
		return Trace{}, errors.New(req.URL.Host + ": not a trace")
	}
	return t, nil
}

// Remember keeps t as where this device is, when it names a known country, and returns that
// place. The cache file keeps the codes that place the device, never its address.
func (l *Locator) Remember(t Trace) (geo.Place, bool) {
	place, ok := t.Place()
	if !ok {
		return geo.Place{}, false
	}
	r := record{Loc: t.Loc, Colo: t.Colo, At: time.Now()}
	l.mu.Lock()
	l.loaded, l.last = true, r
	l.mu.Unlock()
	l.save(r)
	return place, true
}

// save writes the cache file; a read-only or full data directory still leaves the answer in memory.
func (l *Locator) save(r record) {
	data, err := json.Marshal(r)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(l.cachePath), ".self-location-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	if err := tmp.Close(); err == nil && writeErr == nil {
		_ = os.Rename(tmp.Name(), l.cachePath)
	}
}
