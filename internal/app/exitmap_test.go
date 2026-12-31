package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/locate"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

// isolateAppTestPorts binds ClashAPIPort and MixedPort to ephemeral loopback handlers so unit
// tests never reach a live proxy core running on the developer's host (e.g. 127.0.0.1:9090).
func isolateAppTestPorts(tb testing.TB, pm *profile.Manager) {
	tb.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	tb.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	s := pm.Settings()
	s.ClashAPIHost = "127.0.0.1"
	s.ClashAPIPort = port
	s.MixedPort = port
	if err := pm.SaveSettings(s); err != nil {
		tb.Fatalf("isolateAppTestPorts: %v", err)
	}
}

func newExitMapApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateAppTestPorts(t, pm)
	a := New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)

	a.CoreInfo.Status = model.CoreRunning
	a.SettingsData.ProxyMode = model.ModeRule
	a.Groups = []model.ProxyGroup{
		{Name: "Proxy", Type: "Selector", Now: "Auto", All: []string{"Auto", "🇯🇵 东京 01", "🇺🇸 洛杉矶 02"}},
		{Name: "Auto", Type: "URLTest", Now: "🇯🇵 东京 01", All: []string{"🇯🇵 东京 01", "🇺🇸 洛杉矶 02"}},
		{Name: "Streaming", Type: "Selector", Now: "🇺🇸 洛杉矶 02", All: []string{"🇺🇸 洛杉矶 02", "Relay-7 专线"}},
		{Name: "Final", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT", "Proxy"}},
		{Name: "Ads", Type: "Selector", Now: "REJECT", All: []string{"REJECT", "DIRECT"}},
		{Name: "GLOBAL", Type: "Selector", Now: "🇸🇬 新加坡 03", All: []string{"Proxy", "🇸🇬 新加坡 03"}},
	}
	a.Nodes = map[string]model.ProxyNode{
		"Proxy":      {Name: "Proxy", Type: "Selector"},
		"Auto":       {Name: "Auto", Type: "URLTest"},
		"Streaming":  {Name: "Streaming", Type: "Selector"},
		"Final":      {Name: "Final", Type: "Selector"},
		"Ads":        {Name: "Ads", Type: "Selector"},
		"GLOBAL":     {Name: "GLOBAL", Type: "Selector"},
		"DIRECT":     {Name: "DIRECT", Type: "Direct"},
		"REJECT":     {Name: "REJECT", Type: "Reject"},
		"🇯🇵 东京 01":   {Name: "🇯🇵 东京 01", Type: "Trojan", Delay: 62},
		"🇺🇸 洛杉矶 02":  {Name: "🇺🇸 洛杉矶 02", Type: "Vmess", Delay: 148},
		"🇸🇬 新加坡 03":  {Name: "🇸🇬 新加坡 03", Type: "Shadowsocks", Delay: 80},
		"Relay-7 专线": {Name: "Relay-7 专线", Type: "Vless", Delay: 33},
	}
	return a
}

func routeNodes(routes []ExitRoute) []string {
	names := make([]string, len(routes))
	for i, r := range routes {
		names[i] = r.Node
	}
	return names
}

func conn(id string, bytes int64, chains ...string) model.Connection {
	return model.Connection{ID: id, Download: bytes, Chains: chains}
}

func TestExitRoutesFollowGroupsToTheNodesTheyUse(t *testing.T) {
	a := newExitMapApp(t)
	routes := a.ExitRoutes()
	if got, want := routeNodes(routes), []string{"🇯🇵 东京 01", "🇺🇸 洛杉矶 02"}; !slices.Equal(got, want) {
		t.Fatalf("exits = %q, want %q: one per node in use, without DIRECT, REJECT or GLOBAL", got, want)
	}
	tokyo, la := routes[0], routes[1]
	if !slices.Equal(tokyo.Groups, []string{"Proxy", "Auto"}) {
		t.Errorf("Tokyo is reached by %q, want Proxy (through Auto) and Auto", tokyo.Groups)
	}
	if !slices.Equal(la.Groups, []string{"Streaming"}) {
		t.Errorf("Los Angeles is reached by %q, want Streaming", la.Groups)
	}
	if !tokyo.Located() || tokyo.Place.EN != "Tokyo" || !la.Located() || la.Place.EN != "Los Angeles" {
		t.Errorf("places = %+v (%v), %+v (%v)", tokyo.Place, tokyo.Source, la.Place, la.Source)
	}
}

func TestExitRoutesFollowTheProxyMode(t *testing.T) {
	a := newExitMapApp(t)

	a.SettingsData.ProxyMode = model.ModeGlobal
	if got := routeNodes(a.ExitRoutes()); !slices.Equal(got, []string{"🇸🇬 新加坡 03"}) {
		t.Fatalf("global mode exits = %q, want only what GLOBAL selects", got)
	}
	a.SettingsData.ProxyMode = model.ModeDirect
	if got := a.ExitRoutes(); len(got) != 0 {
		t.Fatalf("direct mode exits = %q, want none", routeNodes(got))
	}
	a.SettingsData.ProxyMode = model.ModeRule
	a.CoreInfo.Status = model.CoreStopped
	if got := a.ExitRoutes(); len(got) != 0 {
		t.Fatalf("exits with the core stopped = %q, want none", routeNodes(got))
	}
}

func TestExitRouteKeepsItsKeyWhenItsGroupSwitchesNode(t *testing.T) {
	a := newExitMapApp(t)
	before := a.ExitRoutes()[1]
	a.Groups[2].Now = "Relay-7 专线"
	after := a.ExitRoutes()[1]
	if after.Node != "Relay-7 专线" || after.Key != before.Key {
		t.Fatalf("after switching, route = %q keyed %q, want the new node under key %q", after.Node, after.Key, before.Key)
	}
	if after.Located() {
		t.Fatalf("a node whose name says nothing of a place should not be located: %+v", after.Place)
	}
}

func TestExitRoutesShareTrafficByWhatEachNodeCarries(t *testing.T) {
	a := newExitMapApp(t)
	start := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	a.ObserveExitTraffic([]model.Connection{
		conn("a", 1<<20, "🇯🇵 东京 01", "Auto", "Proxy"),
		conn("b", 5<<20, "🇺🇸 洛杉矶 02", "Streaming"),
		conn("c", 9<<20, "DIRECT", "Final"),
	}, start)
	for _, r := range a.ExitRoutes() {
		if r.Rate != 0 || r.Share != 0 {
			t.Fatalf("%s has rate %d and share %.2f after one snapshot: nothing to compare with yet", r.Node, r.Rate, r.Share)
		}
		if r.Conns != 1 {
			t.Fatalf("%s has %d connections, want 1", r.Node, r.Conns)
		}
	}

	// Two seconds on: 6 MiB more through Tokyo on two connections, 2 MiB more through Los Angeles.
	a.ObserveExitTraffic([]model.Connection{
		conn("a", 5<<20, "🇯🇵 东京 01", "Auto", "Proxy"),
		conn("d", 2<<20, "🇯🇵 东京 01", "Auto", "Proxy"),
		conn("b", 7<<20, "🇺🇸 洛杉矶 02", "Streaming"),
		conn("c", 90<<20, "DIRECT", "Final"),
	}, start.Add(2*time.Second))
	routes := a.ExitRoutes()
	tokyo, la := routes[0], routes[1]
	if tokyo.Rate != 3<<20 || la.Rate != 1<<20 {
		t.Fatalf("rates = %d, %d bytes/s, want %d, %d", tokyo.Rate, la.Rate, 3<<20, 1<<20)
	}
	if tokyo.Share != 0.75 || la.Share != 0.25 {
		t.Fatalf("shares = %.2f, %.2f, want 0.75, 0.25: direct traffic takes no part", tokyo.Share, la.Share)
	}
	if tokyo.Conns != 2 || la.Conns != 1 {
		t.Fatalf("connections = %d, %d, want 2, 1", tokyo.Conns, la.Conns)
	}

	// Its connections closed, a node carries nothing.
	a.ObserveExitTraffic([]model.Connection{conn("b", 8<<20, "🇺🇸 洛杉矶 02", "Streaming")}, start.Add(4*time.Second))
	routes = a.ExitRoutes()
	if routes[0].Rate != 0 || routes[0].Conns != 0 || routes[1].Share != 1 {
		t.Fatalf("after Tokyo's connections closed: %+v, %+v", routes[0], routes[1])
	}
}

func TestExitRoutesIncludeNodesOnlyTrafficReveals(t *testing.T) {
	a := newExitMapApp(t)
	// A load-balancing group has no one node selected: only its connections say where it goes.
	a.ObserveExitTraffic([]model.Connection{conn("x", 1024, "🇸🇬 新加坡 03", "Balance")}, time.Now())
	routes := a.ExitRoutes()
	if got, want := routeNodes(routes), []string{"🇯🇵 东京 01", "🇺🇸 洛杉矶 02", "🇸🇬 新加坡 03"}; !slices.Equal(got, want) {
		t.Fatalf("exits = %q, want %q", got, want)
	}
	if sg := routes[2]; !slices.Equal(sg.Groups, []string{"Balance"}) || sg.Place.Country != "SG" {
		t.Fatalf("Singapore route = %+v, want it reached by Balance", sg)
	}
}

func TestHidingTheWindowForgetsExitTraffic(t *testing.T) {
	a := newExitMapApp(t)
	now := time.Now()
	a.ObserveExitTraffic([]model.Connection{conn("a", 1<<20, "🇯🇵 东京 01", "Auto", "Proxy")}, now)
	a.ObserveExitTraffic([]model.Connection{conn("a", 3<<20, "🇯🇵 东京 01", "Auto", "Proxy")}, now.Add(time.Second))
	if a.ExitRoutes()[0].Rate == 0 {
		t.Fatal("expected traffic through Tokyo before hiding")
	}
	a.ReleaseHiddenData()
	// What the connection had carried is forgotten: the next snapshot starts afresh, so the
	// 2 MiB it carried since is not taken for a second's traffic.
	a.ObserveExitTraffic([]model.Connection{conn("a", 5<<20, "🇯🇵 东京 01", "Auto", "Proxy")}, now.Add(2*time.Second))
	if r := routeOf(a.ExitRoutes(), "🇯🇵 东京 01"); r.Node == "" || r.Rate != 0 {
		t.Fatalf("Tokyo after hiding = %+v, want it seen afresh with no rate yet", r)
	}
}

// fakeLocator stands in for the network.
type fakeLocator struct {
	mu      sync.Mutex
	last    geo.Place
	lastAt  time.Time
	answer  geo.Place
	err     error
	probes  int
	blocked chan struct{}
	core    *fakeCore // what traces through the probe entry find
	kept    []locate.Trace
}

func (f *fakeLocator) Through(ctx context.Context, proxy *url.URL) (locate.Trace, error) {
	if f.core == nil || proxy == nil {
		return locate.Trace{}, errors.New("no proxy to trace through")
	}
	return f.core.Through(ctx, proxy)
}

func (f *fakeLocator) Remember(t locate.Trace) (geo.Place, bool) {
	place, ok := t.Place()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kept = append(f.kept, t)
	if ok {
		f.last, f.lastAt = place, time.Now()
	}
	return place, ok
}

func (f *fakeLocator) remembered() []locate.Trace {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.kept)
}

func (f *fakeLocator) Last() (geo.Place, time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last, f.lastAt, !f.lastAt.IsZero()
}

func (f *fakeLocator) Probe(ctx context.Context) (geo.Place, error) {
	if f.blocked != nil {
		<-f.blocked
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probes++
	if f.err != nil {
		return geo.Place{}, f.err
	}
	f.last, f.lastAt = f.answer, time.Now()
	return f.answer, nil
}

func (f *fakeLocator) probed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.probes
}

// locatingApp is an app whose UI updates run under a lock the test shares.
func locatingApp(t *testing.T, loc *fakeLocator) (*App, func(func())) {
	t.Helper()
	a := newExitMapApp(t)
	a.selfLoc = loc
	var uiMu sync.Mutex
	a.SetMainRunner(func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	})
	return a, func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}
}

// waitFor waits, a few seconds at most, until done says so under the UI lock.
func waitFor(t *testing.T, ui func(func()), what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		ok := false
		ui(func() { ok = done() })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never happened", what)
		}
	}
}

func waitLocated(t *testing.T, a *App, ui func(func())) {
	t.Helper()
	waitFor(t, ui, "locating this device", func() bool { return !a.SelfLocating })
}

func TestShowingTheExitMapLocatesThisDeviceOnce(t *testing.T) {
	shanghai, _ := geo.Infer("上海")
	loc := &fakeLocator{answer: shanghai}
	a, ui := locatingApp(t, loc)

	ui(func() { a.SetExitMapVisible(true, false) })
	waitLocated(t, a, ui)
	ui(func() {
		if !a.SelfKnown || a.SelfPlace != shanghai {
			t.Fatalf("self = %+v (%v), want Shanghai", a.SelfPlace, a.SelfKnown)
		}
	})

	// Leaving and coming back within the day asks nothing again.
	ui(func() { a.SetExitMapVisible(false, false); a.SetExitMapVisible(true, false) })
	waitLocated(t, a, ui)
	if n := loc.probed(); n != 1 {
		t.Fatalf("probed %d times, want once a day", n)
	}
}

func TestExitMapUsesARememberedPlaceWithoutAsking(t *testing.T) {
	tokyo, _ := geo.Infer("东京")
	loc := &fakeLocator{last: tokyo, lastAt: time.Now().Add(-3 * time.Hour)}
	a, ui := locatingApp(t, loc)

	ui(func() { a.SetExitMapVisible(true, false) })
	waitLocated(t, a, ui)
	ui(func() {
		if !a.SelfKnown || a.SelfPlace != tokyo {
			t.Fatalf("self = %+v (%v), want the remembered Tokyo", a.SelfPlace, a.SelfKnown)
		}
	})
	if n := loc.probed(); n != 0 {
		t.Fatalf("probed %d times with an answer three hours old", n)
	}
}

func TestExitMapDoesNotLocateThroughTUN(t *testing.T) {
	tokyo, _ := geo.Infer("东京")
	stale := &fakeLocator{last: tokyo, lastAt: time.Now().Add(-72 * time.Hour), answer: tokyo}
	a, ui := locatingApp(t, stale)
	ui(func() {
		a.SettingsData.TUNEnabled = true
		a.SetExitMapVisible(true, false)
	})
	waitLocated(t, a, ui)
	if n := stale.probed(); n != 0 {
		t.Fatalf("probed %d times under TUN, where the answer would be the proxy's exit", n)
	}
	ui(func() {
		if !a.SelfKnown || a.SelfPlace != tokyo {
			t.Fatalf("self = %+v (%v), want the stale answer kept rather than none", a.SelfPlace, a.SelfKnown)
		}
		// Asking by hand says why not.
		a.PendingToasts = nil
		a.LocateSelf(true)
		if len(a.PendingToasts) != 1 {
			t.Fatalf("toasts = %q, want one explaining TUN", a.PendingToasts)
		}
	})
	if n := stale.probed(); n != 0 {
		t.Fatalf("a forced locate probed %d times under TUN", n)
	}
}

func TestExitMapRetriesAFailedLocateOnlyLaterOrByHand(t *testing.T) {
	loc := &fakeLocator{err: errors.New("network unreachable")}
	a, ui := locatingApp(t, loc)

	ui(func() { a.SetExitMapVisible(true, false) })
	waitLocated(t, a, ui)
	ui(func() {
		if a.SelfKnown {
			t.Fatalf("self = %+v after a failed probe, want unknown", a.SelfPlace)
		}
		if len(a.PendingToasts) != 0 {
			t.Fatalf("a background failure should stay quiet, got %q", a.PendingToasts)
		}
		a.SetExitMapVisible(false, false)
		a.SetExitMapVisible(true, false)
	})
	waitLocated(t, a, ui)
	if n := loc.probed(); n != 1 {
		t.Fatalf("probed %d times, want no retry so soon", n)
	}

	ui(func() { a.LocateSelf(true) })
	waitLocated(t, a, ui)
	if n := loc.probed(); n != 2 {
		t.Fatalf("probed %d times, want the forced retry", n)
	}
	ui(func() {
		if len(a.PendingToasts) != 1 {
			t.Fatalf("toasts = %q, want the failure of a locate asked for by hand", a.PendingToasts)
		}
	})
}

func TestLocateSelfRunsOneProbeAtATime(t *testing.T) {
	tokyo, _ := geo.Infer("东京")
	loc := &fakeLocator{answer: tokyo, blocked: make(chan struct{})}
	a, ui := locatingApp(t, loc)

	ui(func() {
		a.LocateSelf(true)
		a.LocateSelf(true)
		a.LocateSelf(true)
		if !a.SelfLocating {
			t.Fatal("expected SelfLocating while the probe is in flight")
		}
	})
	close(loc.blocked)
	waitLocated(t, a, ui)
	if n := loc.probed(); n != 1 {
		t.Fatalf("probed %d times, want one probe for three requests", n)
	}
}

func TestOverviewRecallsThisDeviceButNeverAsks(t *testing.T) {
	// The overview's small map shows where this device was last measured to be, however long
	// ago: only opening the map page asks the network.
	tokyo, _ := geo.Infer("东京")
	loc := &fakeLocator{last: tokyo, lastAt: time.Now().Add(-72 * time.Hour), answer: tokyo}
	a, ui := locatingApp(t, loc)

	ui(func() { a.SetOverviewVisible(true) })
	waitFor(t, ui, "the overview recalling where this device is", func() bool { return a.SelfKnown })
	ui(func() {
		if a.SelfPlace != tokyo {
			t.Fatalf("self = %+v, want the remembered Tokyo", a.SelfPlace)
		}
	})
	if n := loc.probed(); n != 0 {
		t.Fatalf("showing the overview probed %d times", n)
	}

	// The map page, opened next, finds the answer three days old and asks anew.
	ui(func() { a.SetExitMapVisible(true, false) })
	waitLocated(t, a, ui)
	if n := loc.probed(); n != 1 {
		t.Fatalf("opening the map page probed %d times, want once for a stale answer", n)
	}
}

func TestOverviewWithNothingRememberedLeavesThisDeviceUnknown(t *testing.T) {
	loc := &fakeLocator{}
	a, ui := locatingApp(t, loc)
	ui(func() { a.SetOverviewVisible(true) })
	time.Sleep(50 * time.Millisecond)
	ui(func() {
		if a.SelfKnown || a.SelfLocating {
			t.Fatalf("self known=%v locating=%v with nothing remembered", a.SelfKnown, a.SelfLocating)
		}
	})
	if n := loc.probed(); n != 0 {
		t.Fatalf("showing the overview probed %d times", n)
	}
}

func TestGlideEasesFromWhereItIsToItsTarget(t *testing.T) {
	t0 := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	var g Glide

	// The first target is where it starts: nothing to ease from.
	g.Go(10, t0)
	if g.At(t0) != 10 || g.Moving(t0) {
		t.Fatalf("a new glide is at %.2f (moving %v), want it at its first target", g.At(t0), g.Moving(t0))
	}

	g.Go(20, t0)
	if got := g.At(t0); got != 10 {
		t.Fatalf("at the start of a glide it is at %.2f, want 10", got)
	}
	mid := g.At(t0.Add(GlideTime / 2))
	if mid <= 14 || mid >= 16 {
		t.Fatalf("halfway it is at %.2f, want about 15", mid)
	}
	if early, late := g.At(t0.Add(GlideTime/10)), g.At(t0.Add(GlideTime*9/10)); early-10 > 1 || 20-late > 1 {
		t.Fatalf("it should set off and arrive gently: %.2f after a tenth, %.2f after nine", early, late)
	}
	if !g.Moving(t0.Add(GlideTime/2)) || g.Moving(t0.Add(GlideTime)) || g.At(t0.Add(2*GlideTime)) != 20 {
		t.Fatal("it should be moving on the way and at rest on its target after")
	}

	// A new target on the way takes over from where it is, not from where it began.
	half := t0.Add(GlideTime / 2)
	g.Go(0, half)
	if got := g.At(half); got != mid {
		t.Fatalf("retargeted halfway it is at %.2f, want to stay at %.2f", got, mid)
	}
	// The same target again changes nothing.
	g.Go(0, half.Add(GlideTime/2))
	if got := g.At(half.Add(GlideTime)); got != 0 {
		t.Fatalf("asking for the same target restarted the glide: at %.2f", got)
	}

	g.Set(7)
	if g.At(half) != 7 || g.Moving(half) {
		t.Fatal("Set should put it on the value at once")
	}
}

func TestExitMapViewKeepsMotionOnlyForArcsStillDrawn(t *testing.T) {
	var m ExitMapView
	now := time.Now()
	m.Arc("Proxy").Width.Go(3, now)
	m.Arc("Streaming").Width.Go(1, now)
	m.Sweep()

	// The next frame draws only Proxy's arc: Streaming's motion is forgotten, Proxy's is kept.
	if got := m.Arc("Proxy").Width.At(now); got != 3 {
		t.Fatalf("Proxy's arc lost its width: %.1f", got)
	}
	m.Sweep()
	if len(m.arcs) != 1 {
		t.Fatalf("%d arcs kept, want only the one still drawn", len(m.arcs))
	}
}

func TestExitRoutesCostNothingWhileTrafficHoldsSteady(t *testing.T) {
	a := newExitMapApp(t)
	now := time.Now()
	snapshot := []model.Connection{
		conn("a", 1<<20, "🇯🇵 东京 01", "Auto", "Proxy"),
		conn("b", 5<<20, "🇺🇸 洛杉矶 02", "Streaming"),
	}
	// Idle connections: open, carrying nothing between snapshots.
	for i := range 4 {
		a.ObserveExitTraffic(snapshot, now.Add(time.Duration(i)*time.Second))
		a.ExitRoutes()
	}
	tick := 4
	if allocs := testing.AllocsPerRun(50, func() {
		tick++
		a.ObserveExitTraffic(snapshot, now.Add(time.Duration(tick)*time.Second))
		a.ExitRoutes()
	}); allocs != 0 {
		t.Fatalf("a sync with nothing changed allocates %.0f times", allocs)
	}
	if r := a.ExitRoutes(); len(r) != 2 || r[0].Conns != 1 || r[0].Rate != 0 {
		t.Fatalf("routes after idle syncs = %+v", r)
	}
}

func TestExitRoutesRebuildOnlyWhatTrafficChanges(t *testing.T) {
	a := newExitMapApp(t)
	now := time.Now()
	a.ObserveExitTraffic([]model.Connection{conn("a", 1<<20, "🇯🇵 东京 01", "Auto", "Proxy")}, now)
	a.ExitRoutes()
	// Traffic that keeps flowing through the same exits updates their numbers in place.
	bytes := int64(1 << 20)
	tick := 0
	allocs := testing.AllocsPerRun(50, func() {
		tick++
		bytes += 1 << 20
		a.ObserveExitTraffic([]model.Connection{{ID: "a", Download: bytes, Chains: []string{"🇯🇵 东京 01", "Auto", "Proxy"}}}, now.Add(time.Duration(tick)*time.Second))
		a.ExitRoutes()
	})
	// The snapshot's own slices are the caller's: what the app keeps of it must not allocate.
	if allocs > 2 {
		t.Fatalf("a sync with traffic flowing through the same exits allocates %.0f times, want none of its own", allocs)
	}
	if r := a.ExitRoutes()[0]; r.Rate != 1<<20 || r.Share != 1 || r.Conns != 1 {
		t.Fatalf("Tokyo after steady traffic = %+v", r)
	}
}

func TestExitRouteFlowsOnlyWhileBytesMove(t *testing.T) {
	a := newExitMapApp(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	tokyo := func(bytes int64) []model.Connection {
		return []model.Connection{conn("a", bytes, "🇯🇵 东京 01", "Auto", "Proxy")}
	}
	step := func(i int, bytes int64) ExitRoute {
		a.ObserveExitTraffic(tokyo(bytes), now.Add(time.Duration(i)*time.Second))
		return a.ExitRoutes()[0]
	}

	// A connection merely open carries nothing: the exit is in use, but nothing flows.
	if r := step(0, 1<<20); r.Conns != 1 || r.Flowing {
		t.Fatalf("first sight of an open connection: %+v, want it in use and not flowing", r)
	}
	if r := step(1, 1<<20); r.Flowing {
		t.Fatalf("an idle connection flows: %+v", r)
	}
	// Bytes move: it flows.
	if r := step(2, 3<<20); !r.Flowing || r.Rate != 2<<20 {
		t.Fatalf("with bytes moving: %+v, want it flowing", r)
	}
	// A pause of one snapshot is bridged, so that bursts do not flicker.
	if r := step(3, 3<<20); !r.Flowing || r.Rate != 0 {
		t.Fatalf("one quiet snapshot after traffic: %+v, want it still flowing", r)
	}
	// Quiet for longer, it rests, though the connection stays open.
	if r := step(4, 3<<20); r.Flowing || r.Conns != 1 {
		t.Fatalf("two quiet snapshots after traffic: %+v, want it at rest and still in use", r)
	}
	if r := step(5, 4<<20); !r.Flowing {
		t.Fatalf("traffic again: %+v, want it flowing", r)
	}
}

func TestExitRouteEqual(t *testing.T) {
	tokyo := geo.Place{Country: "JP", ZH: "东京", EN: "Tokyo", Lat: 35.68, Lon: 139.69}
	la := geo.Place{Country: "US", ZH: "洛杉矶", EN: "Los Angeles", Lat: 34.05, Lon: -118.24}
	base := ExitRoute{
		Key:           "Proxy",
		Node:          "JP-01",
		Groups:        []string{"Proxy", "Streaming"},
		Place:         tokyo,
		Source:        ExitMeasured,
		Named:         tokyo,
		Locating:      false,
		MeasureFailed: false,
		IP:            "203.0.113.1",
		ASN:           13335,
		Org:           "Cloudflare, Inc.",
		Rate:          1024,
		Share:         0.5,
		Conns:         2,
		Flowing:       true,
	}

	clone := base
	clone.Groups = slices.Clone(base.Groups)
	if !base.Equal(clone) {
		t.Fatal("identical ExitRoute with cloned Groups should be equal")
	}

	mutations := []struct {
		name   string
		mutate func(*ExitRoute)
	}{
		{"Key", func(r *ExitRoute) { r.Key = "Other" }},
		{"Node", func(r *ExitRoute) { r.Node = "US-01" }},
		{"Groups", func(r *ExitRoute) { r.Groups = []string{"Proxy"} }},
		{"Place", func(r *ExitRoute) { r.Place = la }},
		{"Source", func(r *ExitRoute) { r.Source = ExitByName }},
		{"Named", func(r *ExitRoute) { r.Named = la }},
		{"Locating", func(r *ExitRoute) { r.Locating = true }},
		{"MeasureFailed", func(r *ExitRoute) { r.MeasureFailed = true }},
		{"IP", func(r *ExitRoute) { r.IP = "203.0.113.2" }},
		{"ASN", func(r *ExitRoute) { r.ASN = 15169 }},
		{"Org", func(r *ExitRoute) { r.Org = "Google LLC" }},
		{"Rate", func(r *ExitRoute) { r.Rate = 2048 }},
		{"Share", func(r *ExitRoute) { r.Share = 0.75 }},
		{"Conns", func(r *ExitRoute) { r.Conns = 3 }},
		{"Flowing", func(r *ExitRoute) { r.Flowing = false }},
	}
	if got, want := len(mutations), reflect.TypeFor[ExitRoute]().NumField(); got != want {
		t.Fatalf("TestExitRouteEqual covers %d fields, ExitRoute has %d: update ExitRoute.Equal and this test", got, want)
	}
	for _, tc := range mutations {
		other := base
		other.Groups = slices.Clone(base.Groups)
		tc.mutate(&other)
		if base.Equal(other) {
			t.Errorf("ExitRoute.Equal ignored change to %s", tc.name)
		}
	}
}
