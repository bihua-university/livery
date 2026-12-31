package pages

import (
	"image"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/theme"
)

// exitMapApp is an app with a running core whose groups exit in Tokyo and Los Angeles, seen
// from Shanghai.
func exitMapApp(t testing.TB) *app.App {
	t.Helper()
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateTestPorts(t, pm)
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)

	a.CoreInfo.Status = model.CoreRunning
	a.Groups = []model.ProxyGroup{
		{Name: "Proxy", Type: "Selector", Now: "🇯🇵 东京 01", All: []string{"🇯🇵 东京 01", "🇺🇸 洛杉矶 02"}},
		{Name: "Streaming", Type: "Selector", Now: "🇺🇸 洛杉矶 02", All: []string{"🇺🇸 洛杉矶 02", "Relay-7 专线"}},
		{Name: "Final", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT", "Proxy"}},
	}
	a.Nodes = map[string]model.ProxyNode{
		"DIRECT":       {Name: "DIRECT", Type: "Direct"},
		"🇯🇵 东京 01":     {Name: "🇯🇵 东京 01", Type: "Trojan", Delay: 62},
		"🇺🇸 洛杉矶 02":    {Name: "🇺🇸 洛杉矶 02", Type: "Vmess", Delay: 148},
		"Relay-7 专线":   {Name: "Relay-7 专线", Type: "Vless", Delay: 33},
		"Proxy":        {Name: "Proxy", Type: "Selector"},
		"Streaming":    {Name: "Streaming", Type: "Selector"},
		"Final":        {Name: "Final", Type: "Selector"},
		"unused-extra": {Name: "unused-extra", Type: "Trojan", Delay: -1},
	}
	a.SelfPlace, _ = geo.Infer("上海")
	a.SelfKnown = true
	return a
}

func exitMapTester(a *app.App) *ui.Tester {
	return pageTester(a, ExitMap, 960, 700)
}

func TestExitMapListsTheExitsInUse(t *testing.T) {
	a := exitMapApp(t)
	tester := exitMapTester(a)

	for _, text := range []string{"🇯🇵 东京 01", "🇺🇸 洛杉矶 02", "东京 · Proxy", "洛杉矶 · Streaming", "62 ms", "148 ms", "上海"} {
		if !tester.HasText(text) {
			t.Errorf("the page should show %q", text)
		}
	}
	for _, text := range []string{"DIRECT", "Relay-7 专线", "unused-extra"} {
		if tester.HasText(text) {
			t.Errorf("the page should not show %q, which no traffic leaves through", text)
		}
	}
	if _, ok := tester.Find("出口地图"); !ok {
		t.Error("the map should be labeled for tests and assistive technology")
	}
}

func TestExitMapMarksExitsItCannotPlace(t *testing.T) {
	a := exitMapApp(t)
	a.Groups[1].Now = "Relay-7 专线"
	tester := exitMapTester(a)
	if !tester.HasText("Relay-7 专线") || !tester.HasText("位置未知 · Streaming") {
		t.Fatal("an exit whose name says nothing of a place should be listed as of unknown location")
	}
	if !tester.HasText("1 个出口位置未知：未能实测，节点名也看不出") {
		t.Fatal("the map should say that it leaves an exit out")
	}
}

func TestExitMapExitOpensItsGroupOnTheProxiesPage(t *testing.T) {
	a := exitMapApp(t)
	a.Page = app.PageMap
	tester := exitMapTester(a)
	if err := tester.Click("洛杉矶 02"); err != nil { // its flag is a badge beside it
		t.Fatalf("Click: %v", err)
	}
	if a.Page != app.PageProxies || !a.IsGroupExpanded("Streaming") || a.SelectedGroup != "Streaming" {
		t.Fatalf("page = %q, selected group = %q, expanded = %v; want the Proxies page with Streaming open",
			a.Page, a.SelectedGroup, a.IsGroupExpanded("Streaming"))
	}
}

func TestExitMapWithTheCoreStoppedOffersToStartIt(t *testing.T) {
	a := exitMapApp(t)
	a.CoreInfo.Status = model.CoreStopped
	tester := exitMapTester(a)
	if !tester.HasText("核心未运行") || !tester.HasText("立即启动核心") {
		t.Fatal("with the core stopped the page should say so and offer to start it")
	}
	if tester.HasText("🇯🇵 东京 01") {
		t.Fatal("no exits should be listed while the core is stopped")
	}
	if _, ok := tester.Find("出口地图"); !ok {
		t.Fatal("the map itself should still be drawn")
	}
}

func TestExitMapInDirectModeSaysTrafficLeavesDirectly(t *testing.T) {
	a := exitMapApp(t)
	a.SettingsData.ProxyMode = model.ModeDirect
	if tester := exitMapTester(a); !tester.HasText("直连模式下流量不经过代理出口") {
		t.Fatal("direct mode should be explained rather than shown as an empty list")
	}
}

func TestExitMapPansZoomsAndResets(t *testing.T) {
	a := exitMapApp(t)
	tester := exitMapTester(a)
	box, ok := tester.Find("出口地图")
	if !ok {
		t.Fatal("map not found")
	}
	cx, cy := box.X+box.W/2, box.Y+box.H/2

	// Pinching zooms about the pointer.
	center := ui.Point{X: cx, Y: cy}
	tester.Pinch(center, 2)
	if z := a.Map.Camera.Zoom; z < 1.99 || z > 2.01 {
		t.Fatalf("after pinching to twice the size, zoom = %.3f", z)
	}
	if d := a.Map.Camera; d.DLon < -1e-6 || d.DLon > 1e-6 || d.DLat < -1e-6 || d.DLat > 1e-6 {
		t.Fatalf("pinching at the middle moved the view: %+v", a.Map.Camera)
	}

	// Dragging right shows what lies west; dragging down, what lies north.
	tester.Press(center, 0)
	tester.MoveTo(ui.Point{X: cx + 60, Y: cy + 30})
	tester.Release(ui.Point{X: cx + 60, Y: cy + 30})
	if a.Map.Camera.DLon >= 0 || a.Map.Camera.DLat <= 0 {
		t.Fatalf("after dragging right and down, camera = %+v, want it moved west and north", a.Map.Camera)
	}
	if a.Map.Dragging || a.Map.Pressed {
		t.Fatal("the map should let go when the pointer does")
	}

	// A press that does not move pans nothing.
	tester.Advance(time.Second)
	before := a.Map.Camera
	tester.Press(center, 0)
	tester.Release(center)
	if a.Map.Camera != before {
		t.Fatalf("a click moved the camera from %+v to %+v", before, a.Map.Camera)
	}

	if err := tester.Click("放大"); err != nil {
		t.Fatalf("Click(放大): %v", err)
	}
	if a.Map.Camera.Zoom <= before.Zoom {
		t.Fatalf("the zoom-in button left zoom at %.3f", a.Map.Camera.Zoom)
	}
	if err := tester.Click("缩小"); err != nil {
		t.Fatalf("Click(缩小): %v", err)
	}
	if z := a.Map.Camera.Zoom; z < before.Zoom-0.01 || z > before.Zoom+0.01 {
		t.Fatalf("zooming in then out left zoom at %.3f, want %.3f", z, before.Zoom)
	}

	if err := tester.Click("复位视图"); err != nil {
		t.Fatalf("Click(复位视图): %v", err)
	}
	if !a.Map.Camera.IsZero() {
		t.Fatalf("after resetting, camera = %+v", a.Map.Camera)
	}
}

func TestExitMapDoubleClickResetsTheView(t *testing.T) {
	a := exitMapApp(t)
	tester := exitMapTester(a)
	box, ok := tester.Find("出口地图")
	if !ok {
		t.Fatal("map not found")
	}
	cx, cy := box.X+box.W/2, box.Y+box.H/2
	center := ui.Point{X: cx, Y: cy}
	tester.Pinch(center, 3)
	if a.Map.Camera.IsZero() {
		t.Fatal("pinching should have moved the camera")
	}
	tester.Advance(time.Second)
	tester.ClickCount(center, 2)
	if !a.Map.Camera.IsZero() {
		t.Fatalf("after a double click, camera = %+v, want the view reset", a.Map.Camera)
	}
}

func painted(img *image.RGBA, box ui.Rect) (inked, tinted int) {
	spread := func(a, b int) int { return max(a, b) - min(a, b) }
	for y := int(box.Y) + 16; y < int(box.Y+box.H)-16; y++ {
		for x := int(box.X) + 16; x < int(box.X+box.W)-16; x++ {
			px := img.RGBAAt(x, y)
			if px.R == 255 && px.G == 255 && px.B == 255 {
				continue
			}
			inked++
			// Average across 5 horizontal pixels to match LCD subpixel filters
			// (such as Windows ClearType) on grayscale glyphs while keeping colored arcs.
			var sumR, sumG, sumB int
			for dx := -2; dx <= 2; dx++ {
				p := img.RGBAAt(x+dx, y)
				sumR += int(p.R)
				sumG += int(p.G)
				sumB += int(p.B)
			}
			if spread(sumR/5, sumG/5) > 24 || spread(sumG/5, sumB/5) > 24 {
				tinted++
			}
		}
	}
	return inked, tinted
}

func TestExitMapPaintsLandAndAnArcForEachExit(t *testing.T) {
	a := exitMapApp(t)
	a.Groups = nil
	bare := exitMapTester(a)
	box, ok := bare.Find("出口地图")
	if !ok {
		t.Fatal("map not found")
	}
	land, tinted := painted(bare.Image(), box)
	if land < 2000 {
		t.Fatalf("only %d pixels of land drawn around Shanghai", land)
	}
	if tinted != 0 {
		t.Fatalf("%d tinted pixels on a map with no exits, which should be all land and names", tinted)
	}

	b := exitMapApp(t)
	withExits := exitMapTester(b)
	box, _ = withExits.Find("出口地图")
	if _, tinted := painted(withExits.Image(), box); tinted < 200 {
		t.Fatalf("only %d tinted pixels with two exits: their arcs are missing", tinted)
	}
}

func TestOverviewShowsTheExitMapAndOpensItsPage(t *testing.T) {
	a := exitMapApp(t)
	a.Page = app.PageOverview
	tester := pageTester(a, Overview, 1040, 720)
	if !tester.HasText("出口地图") || !tester.HasText("2 个出口") {
		t.Fatal("the overview should show the exit map card with its count of exits")
	}
	if !tester.HasText("实时流量趋势 (60s)") || !tester.HasText("策略组") {
		t.Fatal("the overview should keep its traffic chart and proxy groups beside the map")
	}
	if err := tester.Click("查看地图"); err != nil {
		t.Fatalf("Click(查看地图): %v", err)
	}
	if a.Page != app.PageMap {
		t.Fatalf("page = %q after opening the map from the overview", a.Page)
	}
}

func TestOverviewDropsTheExitMapWhenTooNarrowForThreeCards(t *testing.T) {
	a := exitMapApp(t)
	tester := pageTester(a, Overview, 780, 720)
	if tester.HasText("出口地图") {
		t.Fatal("at the window's least width the overview should keep to the chart and the groups")
	}
	if !tester.HasText("实时流量趋势 (60s)") || !tester.HasText("策略组") {
		t.Fatal("the overview should still show its traffic chart and proxy groups")
	}
}

// madeAndBound returns how many elements the tester's window made and how many bindings and
// effects ran, so far: a frame that only moves a drawing makes and runs none.
func madeAndBound(tester *ui.Tester) (made, bound int) {
	st := tester.Stats()
	return st.Made, st.Bindings
}

// exitMapPage is a tester of the map page about the size the window gives it.
func exitMapPage(a *app.App) *ui.Tester { return pageTester(a, ExitMap, 996, 696) }

// overviewRowTester shows the overview's bottom row, which holds the small exit map between the
// traffic chart and the proxy groups, apart from the controls above it.
func overviewRowTester(a *app.App) *ui.Tester {
	return pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { overviewBottomRow(a, p, ts) })
	}, 1040, 400)
}

func TestOverviewIsNotBuiltAgainForItsMap(t *testing.T) {
	// Traffic shifts between exits with every sync of the core. The overview's small map shows
	// the new weights in the frame the sync builds, and asks for no frames of its own.
	a := exitMapApp(t)
	start := time.Now()
	liveTraffic(a, start, 1, 0.5)
	liveTraffic(a, start.Add(time.Second), 2, 0.5)
	tester := overviewRowTester(a)
	tester.Advance(3 * time.Second)
	if !tester.HasText("出口地图") {
		t.Fatal("the row should hold the exit map card")
	}

	a.UpdateUI(func() { liveTraffic(a, start.Add(2*time.Second), 3, 0.9) })
	tester.Frame() // the frame the sync wakes
	made, bound := madeAndBound(tester)
	tester.Advance(2 * time.Second)
	if m, b := madeAndBound(tester); m != made || b != bound {
		t.Fatalf("the overview's bottom row made %d elements and ran %d bindings after the sync's own frame", m-made, b-bound)
	}
	if animating(tester) {
		t.Fatal("the overview's map should ask for no frames of its own")
	}
}

func TestExitMapEasesToNewTrafficWithoutBuildingTheView(t *testing.T) {
	a := exitMapApp(t)
	start := time.Now()
	liveTraffic(a, start, 1, 0.5)
	liveTraffic(a, start.Add(time.Second), 2, 0.5)
	tester := exitMapPage(a)
	tester.Advance(3 * time.Second)

	a.UpdateUI(func() { liveTraffic(a, start.Add(2*time.Second), 3, 0.9) })
	tester.Frame() // the frame the sync wakes
	if !tester.FrameRequested() {
		t.Fatal("the arcs should be on their way to their new weights")
	}
	// Frames that only move a drawing only paint.
	made, bound := madeAndBound(tester)
	tester.Advance(2 * time.Second)
	if m, b := madeAndBound(tester); m != made || b != bound {
		t.Fatalf("the map page made %d elements and ran %d bindings while its arcs eased: they should ease in frames that only paint", m-made, b-bound)
	}
	if !animating(tester) {
		t.Fatal("with traffic flowing the dots should keep moving")
	}
}

func TestExitMapArcSlidesToANewNodeThenRests(t *testing.T) {
	a := exitMapApp(t)
	tester := exitMapPage(a)
	tester.Advance(3 * time.Second)
	box, _ := tester.Find("出口地图")
	_, before := painted(tester.Image(), box)

	// Streaming switches from Los Angeles to a node in Frankfurt.
	a.UpdateUI(func() {
		a.Nodes["DE Frankfurt 01"] = model.ProxyNode{Name: "DE Frankfurt 01", Type: "Trojan", Delay: 210}
		a.Groups[1].Now = "DE Frankfurt 01"
	})
	tester.Frame()
	if !tester.FrameRequested() {
		t.Fatal("the arc should be sliding to its new end")
	}
	made, bound := madeAndBound(tester)
	tester.Advance(app.GlideTime / 2)
	_, midway := painted(tester.Image(), box)
	tester.Advance(2 * time.Second)
	if animating(tester) {
		t.Fatal("the arc should rest once it arrived")
	}
	if m, b := madeAndBound(tester); m != made || b != bound {
		t.Fatalf("the map page made %d elements and ran %d bindings while the arc slid", m-made, b-bound)
	}
	_, after := painted(tester.Image(), box)
	if before == 0 || midway == 0 || after == 0 {
		t.Fatalf("arcs went missing during the slide: %d tinted pixels before, %d midway, %d after", before, midway, after)
	}
}

func TestExitMapLatticeGrowsCoarserRatherThanLarger(t *testing.T) {
	// In the window's usual sizes the dots are as close as they were designed.
	pitch, dot := exitMapLattice(650, 590)
	if pitch != exitMapPitch || dot != exitMapDot {
		t.Fatalf("a canvas of the default window: pitch %.2f, dot %.2f, want %d and %d", pitch, dot, exitMapPitch, exitMapDot)
	}
	// A canvas several times larger holds no more of them: they are further apart, and larger
	// in proportion, so that what the renderer keeps for the land stays bounded.
	for _, size := range [][2]float32{{1300, 900}, {2100, 1300}, {3800, 2000}} {
		pitch, dot := exitMapLattice(size[0], size[1])
		if points := size[0] / pitch * size[1] / pitch; points > exitMapLatticePoints*1.01 {
			t.Errorf("canvas %v: pitch %.2f lays out %.0f lattice points, over the %d allowed", size, pitch, points, exitMapLatticePoints)
		}
		if pitch <= exitMapPitch {
			t.Errorf("canvas %v: pitch %.2f should exceed the closest", size, pitch)
		}
		if ratio := dot / pitch; ratio < 0.27 || ratio > 0.30 {
			t.Errorf("canvas %v: dot %.2f for pitch %.2f, want the proportion of the closest lattice", size, dot, pitch)
		}
	}
}

func TestExitMapComesToRestWhileNothingFlows(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(a *app.App)
	}{
		{"no connection open", func(*app.App) {}},
		// Proxy clients keep idle connections open most of the time. Their exits stay lit, but
		// nothing moves along the arcs.
		{"connections open but carrying nothing", func(a *app.App) {
			start := time.Now()
			for i := range 4 {
				liveTraffic(a, start.Add(time.Duration(i)*time.Second), 1, 0.5) // the same totals each time
			}
		}},
		{"the core stopped", func(a *app.App) { a.CoreInfo.Status = model.CoreStopped }},
	} {
		a := exitMapApp(t)
		tc.setup(a)
		tester := exitMapPage(a)
		tester.Advance(3 * time.Second)
		if animating(tester) {
			t.Fatalf("%s: the map should come to rest", tc.name)
		}
		made, bound := madeAndBound(tester)
		tester.Advance(5 * time.Second)
		if m, b := madeAndBound(tester); m != made || b != bound {
			t.Fatalf("%s: an idle map made %d elements and ran %d bindings in five seconds", tc.name, m-made, b-bound)
		}
		box, _ := tester.Find("出口地图")
		if _, tinted := painted(tester.Image(), box); tinted < 200 && a.CoreInfo.Status == model.CoreRunning {
			t.Fatalf("%s: only %d tinted pixels: the arcs of exits in use should still be drawn", tc.name, tinted)
		}
	}
}

func TestExitRowEqual(t *testing.T) {
	base := exitRow{
		index: 1,
		route: app.ExitRoute{
			Key:    "Proxy",
			Node:   "JP-01",
			Groups: []string{"Proxy"},
			Rate:   512,
		},
		delay:   42,
		testing: false,
	}
	same := base
	same.route.Groups = []string{"Proxy"}
	if !base.Equal(same) {
		t.Fatal("identical exitRow should be equal")
	}

	diffIndex := base
	diffIndex.index = 2
	if base.Equal(diffIndex) {
		t.Error("exitRow.Equal ignored index change")
	}

	diffDelay := base
	diffDelay.delay = 99
	if base.Equal(diffDelay) {
		t.Error("exitRow.Equal ignored delay change")
	}

	diffTesting := base
	diffTesting.testing = true
	if base.Equal(diffTesting) {
		t.Error("exitRow.Equal ignored testing change")
	}

	diffRoute := base
	diffRoute.route.Groups = []string{"Streaming"}
	if base.Equal(diffRoute) {
		t.Error("exitRow.Equal ignored route change")
	}
}
