package appui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

func TestSidebarOpensTheExitMap(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.SetMainRunner(func(fn func()) {})
	a.CoreInfo.Status = model.CoreRunning
	// Under TUN the map places this device from memory alone: the test stays off the network.
	a.SettingsData.TUNEnabled = true
	a.Groups = []model.ProxyGroup{{Name: "Proxy", Type: "Selector", Now: "🇯🇵 东京 01", All: []string{"🇯🇵 东京 01"}}}
	a.Nodes = map[string]model.ProxyNode{"🇯🇵 东京 01": {Name: "🇯🇵 东京 01", Type: "Trojan", Delay: 62}}

	tester := ui.NewTester(func(c *ui.Context) { View(c, a) }, 1120, 740)
	if !tester.HasText("概览仪表盘") {
		t.Fatal("the app should open on the overview")
	}
	if err := tester.Click("地图"); err != nil {
		t.Fatalf("Click(地图): %v", err)
	}
	if a.Page != app.PageMap {
		t.Fatalf("page = %q after choosing 地图 in the sidebar", a.Page)
	}
	// The header names the page, and the page lists the exit.
	for _, text := range []string{"出口地图", "出口节点", "东京 · Proxy"} {
		if !tester.HasText(text) {
			t.Errorf("the exit map page should show %q", text)
		}
	}
	if tester.HasText("概览仪表盘") {
		t.Error("the overview's title should be gone")
	}
}
