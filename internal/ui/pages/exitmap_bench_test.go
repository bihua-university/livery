package pages

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
)

// liveTraffic feeds the app two connection snapshots a second apart, so that both exits carry
// traffic: shareTokyo of it through Tokyo, the rest through Los Angeles.
func liveTraffic(a *app.App, at time.Time, round int64, shareTokyo float64) {
	total := int64(8 << 20)
	tokyo := int64(float64(total) * shareTokyo)
	a.ObserveExitTraffic([]model.Connection{
		{ID: "t", Download: round * tokyo, Chains: []string{"🇯🇵 东京 01", "Proxy"}},
		{ID: "l", Download: round * (total - tokyo), Chains: []string{"🇺🇸 洛杉矶 02", "Streaming"}},
	}, at)
}

// BenchmarkExitMapFrame is one frame of the map page while traffic flows: the dots move, so the
// window paints at the map's animation rate.
func BenchmarkExitMapFrame(b *testing.B) {
	a := exitMapApp(b)
	start := time.Now()
	liveTraffic(a, start, 1, 0.5)
	liveTraffic(a, start.Add(time.Second), 2, 0.7)
	tester, _ := builtView(a, exitMapView, 996, 696)
	tester.Advance(3 * time.Second)
	b.ReportAllocs()
	for b.Loop() {
		tester.Advance(33 * time.Millisecond)
	}
}

// BenchmarkExitMapBuild is one build of the map page, as each sync of the core causes. Nothing
// flows, so that the tester settles each frame it is asked for in one build.
func BenchmarkExitMapBuild(b *testing.B) {
	a := exitMapApp(b)
	tester, _ := builtView(a, exitMapView, 996, 696)
	tester.Advance(3 * time.Second)
	b.ReportAllocs()
	for b.Loop() {
		tester.Frame()
	}
}

// BenchmarkOverviewMapRowBuild is one build of the overview's bottom row, which holds the small
// exit map between the traffic chart and the proxy groups.
func BenchmarkOverviewMapRowBuild(b *testing.B) {
	a := exitMapApp(b)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { overviewBottomRow(c, a, theme.Light(), theme.Scale(14)) })
	}, 1040, 400)
	tester.Advance(3 * time.Second)
	b.ReportAllocs()
	for b.Loop() {
		tester.Frame()
	}
}
