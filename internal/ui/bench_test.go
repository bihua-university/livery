package appui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

// benchApp is a running app of a large subscription: 25 groups of 60 nodes, three of them open,
// and 600 connections.
func benchApp(b *testing.B) *app.App {
	dir := b.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		b.Fatal(err)
	}
	isolateShellTestPorts(b, pm)
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	b.Cleanup(a.Shutdown)
	a.CoreInfo.Status, a.CoreInfo.Found = model.CoreRunning, true
	a.SettingsData.TUNEnabled = true // the map places this device from memory alone
	a.Nodes = map[string]model.ProxyNode{}
	places := []string{"🇯🇵 东京", "🇺🇸 洛杉矶", "🇭🇰 香港", "🇸🇬 新加坡", "🇩🇪 法兰克福"}
	var nodes []string
	for i := range 60 {
		n := fmt.Sprintf("%s %02d", places[i%len(places)], i)
		nodes = append(nodes, n)
		a.Nodes[n] = model.ProxyNode{Name: n, Type: "Trojan", Delay: 40 + i*7}
	}
	a.ExpandedGroups = map[string]bool{}
	for g := range 25 {
		name := fmt.Sprintf("Group %02d", g)
		a.Groups = append(a.Groups, model.ProxyGroup{Name: name, Type: "Selector", Now: nodes[g], All: nodes})
		a.ExpandedGroups[name] = g < 3
	}
	for i := range 600 {
		a.Conns = append(a.Conns, model.Connection{
			ID: fmt.Sprintf("c%d", i), Download: int64(i * 1000), Upload: int64(i * 100),
			Chains: []string{nodes[i%len(nodes)], "Group 00"}, Rule: "Match",
			Metadata: model.ConnectionMetadata{Host: fmt.Sprintf("host%d.example.com", i), Network: "tcp", DestinationPort: "443"},
		})
	}
	return a
}

// BenchmarkTick is each page following one change of the App, as a telemetry sample makes
// every second: the bindings that read the App run again, and what changed paints.
func BenchmarkTick(b *testing.B) {
	for _, page := range []string{app.PageOverview, app.PageProxies, app.PageMap, app.PageConnections, app.PageSettings} {
		b.Run(page, func(b *testing.B) {
			a := benchApp(b)
			a.Page = page
			tester := ui.NewTester(func() { View(a) }, 1280, 800)
			tester.Advance(3 * time.Second)
			before := tester.Stats()
			b.ReportAllocs()
			for b.Loop() {
				a.UpdateUI(func() { a.CurrentDown += 1024 })
				tester.Frame()
			}
			after := tester.Stats()
			b.ReportMetric(float64(after.Bindings-before.Bindings)/float64(b.N), "bindings/op")
			b.ReportMetric(float64(after.Painted-before.Painted)/float64(b.N), "painted/op")
		})
	}
}

// BenchmarkPageSwitch is going from the overview to the proxies page and back, each made anew.
func BenchmarkPageSwitch(b *testing.B) {
	a := benchApp(b)
	tester := ui.NewTester(func() { View(a) }, 1280, 800)
	tester.Advance(3 * time.Second)
	pages := [2]string{app.PageProxies, app.PageOverview}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		a.UpdateUI(func() { a.SetActivePage(pages[i%2]) })
		tester.Frame()
	}
}
