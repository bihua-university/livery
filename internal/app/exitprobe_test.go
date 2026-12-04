package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/asn/asntest"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/locate"
	"github.com/bihua-university/livery/internal/model"
)

// fakeCore stands in for the probe group and Cloudflare: the trace answers for whichever node
// the group was last pointed at.
type fakeCore struct {
	mu       sync.Mutex
	traces   map[string]locate.Trace
	refuse   map[string]error // the controller's answer to selecting a node
	selected []string
	current  string
	entries  []string // the proxies traces were asked through
}

func (f *fakeCore) Select(_ context.Context, node string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.selected = append(f.selected, node)
	if err := f.refuse[node]; err != nil {
		return err
	}
	f.current = node
	return nil
}

func (f *fakeCore) Through(_ context.Context, proxy *url.URL) (locate.Trace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, proxy.String())
	t, ok := f.traces[f.current]
	if !ok {
		return locate.Trace{}, fmt.Errorf("%s: timed out", f.current)
	}
	return t, nil
}

func (f *fakeCore) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.selected)
}

// measuringApp is an app whose core has the probe group, faked by core, and whose UI updates
// run under a lock the test shares.
func measuringApp(t *testing.T, core *fakeCore) (*App, *fakeLocator, func(func())) {
	t.Helper()
	loc := &fakeLocator{core: core}
	a, ui := locatingApp(t, loc)
	if _, err := a.PM.PrepareExitProbe(); err != nil {
		t.Fatal(err)
	}
	a.exitSelect = core.Select
	a.exitProbeReady = true // as /proxies says of a core with the group
	return a, loc, ui
}

// waitMeasured waits until no measurement is on its way.
func waitMeasured(t *testing.T, a *App, ui func(func())) {
	t.Helper()
	waitFor(t, ui, "measuring the exits", func() bool { return !a.exitProbing && !a.SelfLocating })
}

func routeOf(routes []ExitRoute, node string) ExitRoute {
	for _, r := range routes {
		if r.Node == node {
			return r
		}
	}
	return ExitRoute{}
}

var (
	traceShanghai = locate.Trace{IP: "198.51.100.2", Loc: "CN", Colo: "SHA"}
	traceDallas   = locate.Trace{IP: "203.0.113.7", Loc: "US", Colo: "DFW"}
	traceLA       = locate.Trace{IP: "203.0.113.9", Loc: "US", Colo: "LAX"}
)

// allTraces is where each of the app's exits comes out, and this device: Tokyo's node, named
// for Japan, leaves in Dallas.
func allTraces() map[string]locate.Trace {
	return map[string]locate.Trace{"DIRECT": traceShanghai, "🇯🇵 东京 01": traceDallas, "🇺🇸 洛杉矶 02": traceLA}
}

func TestExitMapMeasuresWhereItsExitsReallyComeOut(t *testing.T) {
	core := &fakeCore{traces: map[string]locate.Trace{
		"DIRECT":    traceShanghai,
		"🇯🇵 东京 01":  traceDallas, // named for Tokyo, out in Dallas
		"🇺🇸 洛杉矶 02": traceLA,
	}}
	a, loc, ui := measuringApp(t, core)

	ui(func() { a.SetExitMapVisible(true, false) })
	waitMeasured(t, a, ui)

	if got, want := core.asked(), []string{"DIRECT", "🇯🇵 东京 01", "🇺🇸 洛杉矶 02"}; !slices.Equal(got, want) {
		t.Fatalf("measured %q, want this device first and then each exit in turn", got)
	}
	probe := a.PM.ExitProbe()
	for _, entry := range core.entries {
		if want := fmt.Sprintf("http://%s:%s@127.0.0.1:%d", probe.Username, probe.Password, probe.Port); entry != want {
			t.Fatalf("traced through %q, want the probe entry %q", entry, want)
		}
	}
	if n := loc.probed(); n != 0 {
		t.Fatalf("this device was located directly %d times, though the core could measure it", n)
	}

	ui(func() {
		if !a.SelfKnown || a.SelfPlace.Country != "CN" {
			t.Fatalf("self = %+v (%v), want measured in China", a.SelfPlace, a.SelfKnown)
		}
		tokyo := routeOf(a.ExitRoutes(), "🇯🇵 东京 01")
		if tokyo.Source != ExitMeasured || tokyo.Place.EN != "Dallas" {
			t.Fatalf("Tokyo's exit = %+v (%v), want measured in Dallas", tokyo.Place, tokyo.Source)
		}
		if tokyo.Named.Country != "JP" || !tokyo.Mismatch() {
			t.Fatalf("Tokyo's name says %+v, and should disagree with the measurement", tokyo.Named)
		}
		if tokyo.IP != "203.0.113.7" {
			t.Fatalf("Tokyo's exit address = %q", tokyo.IP)
		}
		la := routeOf(a.ExitRoutes(), "🇺🇸 洛杉矶 02")
		if la.Source != ExitMeasured || la.Mismatch() {
			t.Fatalf("LA = %+v (%v), want measured where its name says", la.Place, la.Source)
		}
	})
}

func TestExitMapShowsWhatIsBeingMeasured(t *testing.T) {
	core := &fakeCore{traces: allTraces()}
	a, _, ui := measuringApp(t, core)
	core.mu.Lock() // holds the first selection
	ui(func() {
		a.SetExitMapVisible(true, false)
		for _, r := range a.ExitRoutes() {
			if !r.Locating || r.Source != ExitByName {
				t.Errorf("%s while measuring: locating=%v source=%v, want located by name meanwhile", r.Node, r.Locating, r.Source)
			}
		}
	})
	core.mu.Unlock()
	waitMeasured(t, a, ui)
	ui(func() {
		for _, r := range a.ExitRoutes() {
			if r.Locating {
				t.Errorf("%s still locating once measured", r.Node)
			}
		}
	})
}

func TestExitsAreMeasuredOncePerCoreRun(t *testing.T) {
	core := &fakeCore{traces: allTraces()}
	a, _, ui := measuringApp(t, core)
	started := time.Now()
	ui(func() {
		a.CoreInfo.StartedAt = started
		a.SetExitMapVisible(true, false)
	})
	waitMeasured(t, a, ui)
	ui(func() {
		a.SetExitMapVisible(false, false)
		a.SetExitMapVisible(true, false)
		a.measureExits(false)
	})
	waitMeasured(t, a, ui)
	if n := len(core.asked()); n != 3 {
		t.Fatalf("measured %d times, want each exit once while the core runs", n)
	}

	// A group switching to another node measures that one.
	var groups []model.ProxyGroup
	var nodes map[string]model.ProxyNode
	ui(func() {
		a.Groups[2].Now = "Relay-7 专线" // Streaming
		groups, nodes = a.Groups, a.Nodes
		a.measureExits(false)
	})
	waitMeasured(t, a, ui)
	if got := core.asked(); len(got) != 4 || got[3] != "Relay-7 专线" {
		t.Fatalf("measured %q, want the new exit measured", got)
	}

	// The core starting again may lead the same names elsewhere: measure them anew.
	stopped := a.CoreInfo
	stopped.Status = model.CoreStopped
	a.OnCoreState(stopped)
	waitFor(t, ui, "the core stopping reaching the app", func() bool { return a.CoreInfo.Status == model.CoreStopped })
	ui(func() {
		// The core runs again, and the next /proxies says what it has.
		a.CoreInfo.Status, a.CoreInfo.StartedAt = model.CoreRunning, started.Add(time.Minute)
		a.Groups, a.Nodes, a.exitProbeReady = groups, nodes, true
		if r := routeOf(a.ExitRoutes(), "🇯🇵 东京 01"); r.Source == ExitMeasured {
			t.Fatal("a measurement from the last core run outlived it")
		}
		a.measureExits(false)
	})
	waitMeasured(t, a, ui)
	if n := len(core.asked()); n != 6 {
		t.Fatalf("measured %d times in all, want the two exits again after the core restarted, not this device", n)
	}
}

func TestNothingIsMeasuredWhileNoMapShows(t *testing.T) {
	core := &fakeCore{traces: map[string]locate.Trace{"DIRECT": traceShanghai}}
	a, _, ui := measuringApp(t, core)
	ui(func() {
		a.SetOverviewVisible(true) // too narrow for its map
		a.measureExits(false)
	})
	time.Sleep(30 * time.Millisecond)
	if got := core.asked(); len(got) != 0 {
		t.Fatalf("measured %q with no map showing", got)
	}
	ui(func() { a.SetExitMapVisible(false, true) })
	waitMeasured(t, a, ui)
	if got := core.asked(); len(got) == 0 {
		t.Fatal("the overview's map showing should measure its exits")
	}
}

func TestACoreWithoutTheProbeGroupFallsBackToNames(t *testing.T) {
	core := &fakeCore{traces: allTraces()}
	a, loc, ui := measuringApp(t, core)
	shanghai, _ := geo.Infer("上海")
	loc.answer = shanghai
	a.exitProbeReady = false // /proxies of a core started without Livery's config

	ui(func() { a.SetExitMapVisible(true, false) })
	waitMeasured(t, a, ui)
	ui(func() {
		for _, r := range a.ExitRoutes() {
			if r.Source != ExitByName || r.Locating {
				t.Errorf("%s: source %v locating %v, want placed by its name", r.Node, r.Source, r.Locating)
			}
		}
		a.LocateSelf(true)
	})
	waitMeasured(t, a, ui)
	if got := core.asked(); len(got) != 0 {
		t.Fatalf("asked the core %q, which has no probe group", got)
	}
	// This device is located as before the probe existed: directly.
	ui(func() {
		if !a.SelfKnown || a.SelfPlace != shanghai {
			t.Fatalf("self = %+v (%v), want located directly", a.SelfPlace, a.SelfKnown)
		}
	})
}

func TestAFailedMeasurementIsRetriedOnlyLaterOrByHand(t *testing.T) {
	core := &fakeCore{
		traces: map[string]locate.Trace{"DIRECT": traceShanghai, "🇺🇸 洛杉矶 02": traceLA},
		refuse: map[string]error{"🇯🇵 东京 01": errors.New("clash api HTTP 400: Selector update error")},
	}
	a, _, ui := measuringApp(t, core)
	ui(func() { a.SetExitMapVisible(true, false) })
	waitMeasured(t, a, ui)
	ui(func() {
		tokyo := routeOf(a.ExitRoutes(), "🇯🇵 东京 01")
		if tokyo.Source != ExitByName || !tokyo.MeasureFailed || tokyo.Place.EN != "Tokyo" {
			t.Fatalf("Tokyo = %+v (%v, failed %v), want its name's place after a failed measurement", tokyo.Place, tokyo.Source, tokyo.MeasureFailed)
		}
		a.measureExits(false)
	})
	waitMeasured(t, a, ui)
	if n := len(core.asked()); n != 3 {
		t.Fatalf("measured %d times, want no retry so soon", n)
	}

	ui(func() { a.LocateSelf(true) })
	waitMeasured(t, a, ui)
	if got := core.asked(); len(got) != 6 || got[3] != "DIRECT" {
		t.Fatalf("measured %q, want locating again by hand to measure this device and every exit", got)
	}
}

func TestUnderTUNThisDeviceIsMeasuredThroughTheCore(t *testing.T) {
	core := &fakeCore{traces: allTraces()}
	a, loc, ui := measuringApp(t, core)
	ui(func() {
		a.SettingsData.TUNEnabled = true
		a.SetExitMapVisible(true, false)
	})
	waitMeasured(t, a, ui)
	ui(func() {
		if !a.SelfKnown || a.SelfPlace.Country != "CN" {
			t.Fatalf("self = %+v (%v), want measured through the core's direct way out", a.SelfPlace, a.SelfKnown)
		}
	})
	if n := loc.probed(); n != 0 {
		t.Fatalf("located directly %d times under TUN", n)
	}
	if got := loc.remembered(); len(got) != 1 || got[0] != traceShanghai {
		t.Fatalf("remembered %v, want this device's trace kept for the next run", got)
	}
}

func TestAControllerElsewhereIsNotMeasuredThrough(t *testing.T) {
	core := &fakeCore{traces: map[string]locate.Trace{"DIRECT": traceShanghai}}
	a, _, ui := measuringApp(t, core)
	settings := a.PM.Settings()
	settings.ClashAPIHost = "192.168.1.20"
	if err := a.PM.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	ui(func() { a.SetExitMapVisible(true, false) })
	waitMeasured(t, a, ui)
	if got := core.asked(); len(got) != 0 {
		t.Fatalf("measured %q through a core on another machine, whose probe entry is its own loopback", got)
	}
}

func TestDownloadingTheASNDatabaseNamesTheMeasuredExitsNetworks(t *testing.T) {
	db := asntest.Database(13335, "Cloudflare, Inc.")
	var downloads []string
	// The server is the mixed port too: while the core runs, downloads go through it.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads = append(downloads, r.RequestURI)
		_, _ = w.Write(db)
	}))
	defer srv.Close()
	mixed, _ := url.Parse(srv.URL)

	core := &fakeCore{traces: allTraces()}
	a, _, ui := measuringApp(t, core)
	settings := a.PM.Settings()
	settings.ASNURL = "http://geodata.invalid/GeoLite2-ASN.mmdb"
	settings.MixedPort, _ = strconv.Atoi(mixed.Port())
	if err := a.PM.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}

	ui(func() { a.SetExitMapVisible(true, false) })
	waitMeasured(t, a, ui)
	ui(func() {
		if tokyo := routeOf(a.ExitRoutes(), "🇯🇵 东京 01"); !a.ASNMissing || tokyo.ASN != 0 {
			t.Fatalf("missing=%v ASN=%d: with no database the map should say it lacks one", a.ASNMissing, tokyo.ASN)
		}
		a.DownloadASNDatabase()
		a.DownloadASNDatabase() // a second press while the first downloads does nothing
	})
	waitFor(t, ui, "the download finishing", func() bool { return !a.DownloadingASN })
	ui(func() {
		tokyo := routeOf(a.ExitRoutes(), "🇯🇵 东京 01")
		if a.ASNMissing || tokyo.ASN != 13335 || tokyo.Org != "Cloudflare, Inc." {
			t.Fatalf("missing=%v network=%d %q, want the measured exits named once the database is there", a.ASNMissing, tokyo.ASN, tokyo.Org)
		}
		if len(a.PendingToasts) == 0 {
			t.Fatal("the download should say it finished")
		}
	})
	if len(downloads) != 1 || downloads[0] != "http://geodata.invalid/GeoLite2-ASN.mmdb" {
		t.Fatalf("downloads = %q, want the database once, through the running core", downloads)
	}
	if n := len(core.asked()); n != 3 {
		t.Fatalf("measured %d times: naming the networks should not measure again", n)
	}
}

func TestExitsMeasuredWithTheASNDatabaseAreNamedAtOnce(t *testing.T) {
	core := &fakeCore{traces: allTraces()}
	a, _, ui := measuringApp(t, core)
	settings := a.PM.Settings()
	path := filepath.Join(a.PM.DataDir(), "geo", "GeoLite2-ASN.mmdb")
	settings.GeoDataDir = filepath.Dir(path)
	_ = os.MkdirAll(settings.GeoDataDir, 0o755)
	if err := os.WriteFile(path, asntest.Database(4134, "Chinanet"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.PM.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	ui(func() { a.SetExitMapVisible(true, false) })
	waitMeasured(t, a, ui)
	ui(func() {
		if la := routeOf(a.ExitRoutes(), "🇺🇸 洛杉矶 02"); a.ASNMissing || la.ASN != 4134 || la.Org != "Chinanet" {
			t.Fatalf("missing=%v network=%d %q", a.ASNMissing, la.ASN, la.Org)
		}
	})
}
