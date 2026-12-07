package pages

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/theme"
)

func place(t *testing.T, name string) geo.Place {
	t.Helper()
	p, ok := geo.Infer(name)
	if !ok {
		t.Fatalf("geo.Infer(%q) found nothing", name)
	}
	return p
}

// sourcedRoutes are exits placed each way there is: measured where the name says, measured
// elsewhere, by name, being located, and not at all.
func sourcedRoutes(t *testing.T) []app.ExitRoute {
	tokyo, dallas, la := place(t, "东京"), place(t, "达拉斯"), place(t, "洛杉矶")
	return []app.ExitRoute{
		{Key: "la", Node: "🇺🇸 洛杉矶 02", Place: la, Source: app.ExitMeasured, Named: la, IP: "203.0.113.9"},
		{Key: "jp", Node: "🇯🇵 东京 01", Place: dallas, Source: app.ExitMeasured, Named: tokyo,
			IP: "203.0.113.7", ASN: 13335, Org: "Cloudflare, Inc."},
		{Key: "sg", Node: "🇸🇬 新加坡 03", Place: place(t, "新加坡"), Source: app.ExitByName, MeasureFailed: true},
		{Key: "hk", Node: "🇭🇰 香港 04", Place: place(t, "香港"), Source: app.ExitByName, Locating: true},
		{Key: "x", Node: "Relay-7 专线"},
	}
}

// rowsTester shows the exit list's rows for routes.
func rowsTester(a *app.App, routes []app.ExitRoute) *ui.Tester {
	return pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		ui.Column().Style(s.Width(292), s.Gap(6)).Children(func() {
			for i, r := range routes {
				node, ok := a.Nodes[r.Node]
				if !ok {
					node.Delay = -1
				}
				exitMapRow(a, p, ts, exitRow{i, r, node.Delay, node.Testing})
			}
		})
	}, 400, 500)
}

// fixedRoutes is a memo of routes that do not change, as the map takes them.
func fixedRoutes(routes []app.ExitRoute) *ui.Memo[[]app.ExitRoute] {
	return ui.NewMemoFunc(func() []app.ExitRoute { return routes }, nil)
}

// canvasTester shows the map of routes alone, 600 by 360 DIPs, and returns the scene it paints.
func canvasTester(a *app.App, routes []app.ExitRoute, compact bool) (*ui.Tester, *exitMapScene) {
	var sc *exitMapScene
	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		ui.Box().Style(s.Width(600), s.Height(360)).Children(func() {
			camera := ui.NewSignal(uint64(0))
			sc = exitMapCanvas(a, p, ts, "test-map", fixedRoutes(routes), p.Card, compact, camera, func() { camera.Set(camera.Peek() + 1) })
		})
	}, 600, 360)
	return tester, sc
}

func TestExitRowsSayHowEachExitWasPlaced(t *testing.T) {
	a := exitMapApp(t)
	routes := sourcedRoutes(t)
	tester := rowsTester(a, routes)

	for _, text := range []string{"实测", "按名称", "定位中", "未知", "达拉斯", "节点名写的是日本，实测在美国"} {
		if !tester.HasText(text) {
			t.Errorf("the rows should show %q", text)
		}
	}
	if tester.HasText("节点名写的是美国，实测在美国") {
		t.Error("an exit measured where its name says should not be called out")
	}
}

func TestExitTooltipGivesTheMeasuredAddressAndItsNetwork(t *testing.T) {
	a := exitMapApp(t)
	routes := sourcedRoutes(t)
	tip := exitTooltip(a, routes[1])
	for _, want := range []string{"🇯🇵 东京 01", "位置经该节点实测", "出口 IP 203.0.113.7 · AS13335 Cloudflare, Inc."} {
		if !strings.Contains(tip, want) {
			t.Errorf("tooltip %q should say %q", tip, want)
		}
	}
	if tip := exitTooltip(a, routes[0]); !strings.HasSuffix(tip, "出口 IP 203.0.113.9") {
		t.Errorf("without a network known the tooltip should end at the address: %q", tip)
	}
	if tip := exitTooltip(a, routes[2]); !strings.Contains(tip, "实测失败，位置按节点名推断") || strings.Contains(tip, "出口 IP") {
		t.Errorf("a failed measurement should say the place comes from the name: %q", tip)
	}
}

func TestExitMapDrawsMeasuredExitsSolidAndNamedOnesAsRings(t *testing.T) {
	a := exitMapApp(t)
	routes := sourcedRoutes(t)[1:3] // Dallas, measured; Singapore, by name
	tester, sc := canvasTester(a, routes, true)
	img := tester.Image()
	if len(sc.marks) != 2 {
		t.Fatalf("marks = %+v, want one for each exit", sc.marks)
	}
	ground := theme.Light().Card
	for _, mark := range sc.marks {
		px := img.RGBAAt(int(mark.x), int(mark.y))
		center := s.RGBA(px.R, px.G, px.B, 1)
		solid := center != ground
		if solid != mark.measured {
			t.Errorf("mark %q at (%.0f, %.0f): center %v, measured %v", mark.name, mark.x, mark.y, px, mark.measured)
		}
	}
	if !sc.marks[0].measured || sc.marks[1].measured {
		t.Fatalf("marks = %+v, want Dallas measured and Singapore not", sc.marks)
	}
}

func TestExitMapDrawsExitsItCannotPlaceToASpotOfTheirOwn(t *testing.T) {
	a := exitMapApp(t)
	routes := sourcedRoutes(t)
	unknown, locating := routes[4], routes[4]
	locating.Key, locating.Node, locating.Locating = "y", "Relay-8 专线", true
	for _, tc := range []struct {
		routes []app.ExitRoute
		name   string
	}{
		{[]app.ExitRoute{routes[0], unknown}, "位置未知"},
		{[]app.ExitRoute{routes[0], locating}, "定位中"},
	} {
		tester, sc := canvasTester(a, tc.routes, false)
		tester.Advance(2e9)
		var spot *exitMark
		for i := range sc.marks {
			if sc.marks[i].unplaced {
				spot = &sc.marks[i]
			}
		}
		if len(sc.marks) != 2 || spot == nil || spot.name != tc.name {
			t.Fatalf("marks = %+v, want Los Angeles and a spot named %q for the exit with no place", sc.marks, tc.name)
		}
		if spot.measured {
			t.Fatal("a spot standing for no place should not read as measured")
		}
		if spot.x < 300 || spot.y > 180 {
			t.Fatalf("the spot is at (%.0f, %.0f), want it off in the map's upper right", spot.x, spot.y)
		}
	}
}

func TestDashesBreakALineIntoEvenPieces(t *testing.T) {
	var pieces [][2][2]float32
	dashes([][2]float32{{0, 0}, {10, 0}, {10, 10}}, 3, 2, func(from, to [2]float32) {
		pieces = append(pieces, [2][2]float32{from, to})
	})
	// 20 DIPs of line, 3 on and 2 off: on at 0-3, 5-8, 10-13 (round the corner) and 15-18.
	want := [][2][2]float32{{{0, 0}, {3, 0}}, {{5, 0}, {8, 0}}, {{10, 0}, {10, 3}}, {{10, 5}, {10, 8}}}
	if len(pieces) != len(want) {
		t.Fatalf("pieces = %v, want %v", pieces, want)
	}
	for i := range want {
		for j := range 2 {
			if d := abs32(pieces[i][j][0]-want[i][j][0]) + abs32(pieces[i][j][1]-want[i][j][1]); d > 0.01 {
				t.Fatalf("pieces = %v, want %v", pieces, want)
			}
		}
	}
}

func TestExitListOffersTheASNDatabaseOnlyWhenItWouldName(t *testing.T) {
	requests := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.RequestURI
		http.Error(w, "not here", http.StatusNotFound)
	}))
	defer srv.Close()
	a := exitMapApp(t)
	settings := a.PM.Settings()
	proxy, _ := url.Parse(srv.URL)
	settings.MixedPort, _ = strconv.Atoi(proxy.Port())
	settings.ASNURL = "http://geodata.invalid/GeoLite2-ASN.mmdb"
	if err := a.PM.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}

	routes := sourcedRoutes(t)
	list := func() *ui.Tester {
		return pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
			exitMapList(a, p, ts, fixedRoutes(routes))
		}, 320, 640)
	}
	if list().HasText("显示出口所属网络") {
		t.Fatal("no offer while the database is not known to be missing")
	}
	a.ASNMissing = true
	tester := list()
	if !tester.HasText("显示出口所属网络") || !tester.HasText("需要 ASN 数据库，约 9 MB") {
		t.Fatal("the list should offer the ASN database once exits were measured without it")
	}
	// What the download reports back runs here, on the test's goroutine, as it would on the UI
	// thread.
	reports := make(chan func(), 4)
	a.SetMainRunner(func(fn func()) { reports <- fn })
	if err := tester.Click("下载"); err != nil {
		t.Fatalf("Click(下载): %v", err)
	}
	select {
	case got := <-requests:
		if got != "http://geodata.invalid/GeoLite2-ASN.mmdb" {
			t.Fatalf("downloaded %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pressing download fetched nothing")
	}
	select {
	case report := <-reports:
		report()
	case <-time.After(3 * time.Second):
		t.Fatal("the download never reported back")
	}
	if a.DownloadingASN || !a.ASNMissing || len(a.PendingToasts) == 0 {
		t.Fatalf("downloading=%v missing=%v toasts=%q: a failed download should say so and keep the offer", a.DownloadingASN, a.ASNMissing, a.PendingToasts)
	}

	a.ASNMissing = true
	for i := range routes {
		routes[i].IP = ""
	}
	if list().HasText("显示出口所属网络") {
		t.Fatal("with no exit address to name, nothing needs the database")
	}
}

func TestExitRowsWearTheFlagOfWhereTheyExit(t *testing.T) {
	a := exitMapApp(t)
	routes := sourcedRoutes(t)
	tester := rowsTester(a, routes)
	if !tester.HasText("东京 01") {
		t.Fatal("the row should name the node without the flag its badge shows")
	}
	// Tokyo's node exits in Dallas: its badge is the United States' flag, red, white and blue,
	// not Japan's red and white.
	box, ok := tester.Find("东京 01")
	if !ok {
		t.Fatal("Tokyo's row not found")
	}
	img := tester.Image()
	blue := 0
	for y := int(box.Y); y < int(box.Y+box.H); y++ {
		for x := int(box.X) - 24; x < int(box.X)-4; x++ {
			if px := img.RGBAAt(x, y); px.B > 100 && px.R < 100 {
				blue++
			}
		}
	}
	if blue < 10 {
		t.Fatalf("%d blue pixels left of the name, want the badge of the United States", blue)
	}
}
