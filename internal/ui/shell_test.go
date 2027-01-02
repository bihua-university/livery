package appui

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/ui/pages"
)

func isolateShellTestPorts(tb testing.TB, pm *profile.Manager) {
	tb.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	tb.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	s := pm.Settings()
	s.ClashAPIHost = "127.0.0.1"
	s.ClashAPIPort = port
	s.MixedPort = port
	if err := pm.SaveSettings(s); err != nil {
		tb.Fatalf("isolateShellTestPorts: %v", err)
	}
}

func TestSidebarOpensTheExitMap(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateShellTestPorts(t, pm)
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.SetMainRunner(func(fn func()) {})
	a.CoreInfo.Status = model.CoreRunning
	// Under TUN the map places this device from memory alone: the test stays off the network.
	a.SettingsData.TUNEnabled = true
	a.Groups = []model.ProxyGroup{{Name: "Proxy", Type: "Selector", Now: "🇯🇵 东京 01", All: []string{"🇯🇵 东京 01"}}}
	a.Nodes = map[string]model.ProxyNode{"🇯🇵 东京 01": {Name: "🇯🇵 东京 01", Type: "Trojan", Delay: 62}}

	tester := ui.NewTester(func() { View(a) }, 1120, 740)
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
	tester.Frame()
	for _, text := range []string{"出口地图", "出口节点", "东京 · Proxy"} {
		if !tester.HasText(text) {
			t.Errorf("the exit map page should show %q", text)
		}
	}
	if tester.HasText("概览仪表盘") {
		t.Error("the overview's title should be gone")
	}
	assertReactiveClean(t, tester)
}

// assertReactiveClean fails the test for the mistakes MyGo's graph saw while it ran: signals read
// once where a binding should follow them, writes outside handlers, and effects that follow nothing.
func assertReactiveClean(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if u := tester.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Errorf("signal writes outside handlers: %v", w)
	}
	if e := tester.StaticEffects(); len(e) > 0 {
		t.Errorf("effects that follow nothing: %v", e)
	}
}

// TestEveryPageShowsAndFollowsTheApp opens each page in turn, under each language and a larger
// font, and checks that MyGo's graph saw no mistakes on the way.
func TestEveryPageShowsAndFollowsTheApp(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateShellTestPorts(t, pm)
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.CoreInfo.Status = model.CoreRunning
	a.SettingsData.TUNEnabled = true
	a.Groups = []model.ProxyGroup{{Name: "Proxy", Type: "Selector", Now: "🇯🇵 东京 01", All: []string{"🇯🇵 东京 01", "🇺🇸 洛杉矶 02"}}}
	a.Nodes = map[string]model.ProxyNode{
		"🇯🇵 东京 01":  {Name: "🇯🇵 东京 01", Type: "Trojan", Delay: 62},
		"🇺🇸 洛杉矶 02": {Name: "🇺🇸 洛杉矶 02", Type: "VLESS", Delay: 180},
	}
	a.Conns = []model.Connection{{ID: "c1", Metadata: model.ConnectionMetadata{Host: "example.com", Network: "tcp", Type: "HTTPS"}, Chains: []string{"🇯🇵 东京 01"}, Rule: "Match"}}

	tester := ui.NewTester(func() { View(a) }, 1120, 740)
	pagesZH := []struct{ nav, title string }{
		{"代理", "代理节点"},
		{"地图", "出口地图"},
		{"配置", "配置订阅"},
		{"连接", "实时连接"},
		{"规则", "分流规则"},
		{"日志", "运行日志"},
		{"设置", "系统设置"},
		{"概览", "概览仪表盘"},
	}
	for _, pg := range pagesZH {
		if err := tester.Click(pg.nav); err != nil {
			t.Fatalf("Click(%s): %v", pg.nav, err)
		}
		tester.Advance(300 * time.Millisecond)
		if !tester.HasText(pg.title) {
			t.Errorf("after choosing %s the header should say %q", pg.nav, pg.title)
		}
	}

	// The traffic the App takes in shows on the overview without the view being made again.
	a.UpdateUI(func() { a.CurrentDown = 2048 })
	tester.Frame()
	if !tester.HasText("2.0 KB/s") {
		t.Error("the overview should show the download rate the App took in")
	}

	// A modal opens as the App asks for it, and closes as it stops asking.
	a.UpdateUI(func() { a.ShowQualityModal = true })
	tester.Advance(300 * time.Millisecond)
	if !tester.HasText("请在核心运行时检测当前出口。") {
		t.Error("the quality modal should show while the App asks for it")
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatalf("Click(关闭): %v", err)
	}
	tester.Advance(300 * time.Millisecond)
	if a.ShowQualityModal {
		t.Error("closing the modal should tell the App it closed")
	}

	// The interface is made anew in English, and follows a larger font in place.
	a.UpdateUI(func() {
		a.SettingsData.Language = model.LangEN
		a.SettingsData.UIFontSize = 16
	})
	tester.Advance(300 * time.Millisecond)
	for _, nav := range []string{"Proxies", "Map", "Profiles", "Connections", "Rules", "Logs", "Settings", "Overview"} {
		if err := tester.Click(nav); err != nil {
			t.Fatalf("Click(%s): %v", nav, err)
		}
		tester.Advance(300 * time.Millisecond)
	}
	if !tester.HasText("Overview") {
		t.Error("the English interface should name the overview")
	}
	assertReactiveClean(t, tester)
}

// TestShellPreservesPageStateAcrossTabsLanguageAndReopen checks that page-local UI state
// (filters, sort modes, tabs, auto-scroll, and unsaved settings drafts) survives switching
// tabs, switching languages, and destroying/recreating the window (hide-to-tray reopen).
func TestShellPreservesPageStateAcrossTabsLanguageAndReopen(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateShellTestPorts(t, pm)
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.CoreInfo.Status = model.CoreRunning
	a.SettingsData.TUNEnabled = true
	a.SettingsData.MihomoPath = "/missing/mihomo"
	a.Groups = []model.ProxyGroup{{Name: "Proxy", Type: "Selector", Now: "🇯🇵 东京 01", All: []string{"🇯🇵 东京 01"}}}
	a.Nodes = map[string]model.ProxyNode{"🇯🇵 东京 01": {Name: "🇯🇵 东京 01", Type: "Trojan", Delay: 42}}

	shellState := pages.NewShellState(a)
	tester := ui.NewTester(func() { ViewWith(a, shellState) }, 1120, 740)

	// Mutate page-local state across pages.
	shellState.Proxies.Search.Set("东京")
	shellState.Proxies.Sort.Set(1)
	shellState.Connections.Tab.Set(1)
	shellState.Connections.Search.Set("example")
	shellState.Rules.Search.Set("google")
	shellState.Logs.LevelIdx.Set(3)
	shellState.Logs.Search.Set("err")
	shellState.Logs.AutoScroll.Set(false)
	shellState.Settings.MixedPort.Set("7899")

	// Switch across tabs and language; page-local state must stay intact.
	for _, nav := range []string{"代理", "连接", "规则", "日志", "设置", "概览"} {
		if err := tester.Click(nav); err != nil {
			t.Fatalf("Click(%s): %v", nav, err)
		}
		tester.Advance(100 * time.Millisecond)
	}
	a.UpdateUI(func() { a.SettingsData.Language = model.LangEN })
	tester.Advance(100 * time.Millisecond)
	if err := tester.Click("Settings"); err != nil {
		t.Fatalf("Click(Settings): %v", err)
	}
	tester.Advance(100 * time.Millisecond)
	if !tester.HasText("Unsaved") {
		t.Fatalf("expected unsaved hint for preserved MixedPort draft after tab/language switch, texts: %v", tester.Texts())
	}
	assertReactiveClean(t, tester)

	// Simulate close-to-tray + external startup reconciliation while closed + window reopen.
	tester.Close()
	a.SettingsData.MihomoPath = ""
	shellState.Connections.ShowDetail.Set(true)
	shellState.SyncBeforeShow(a)

	reopened := ui.NewTester(func() { ViewWith(a, shellState) }, 1120, 740)
	reopened.Advance(100 * time.Millisecond)

	if shellState.Proxies.Search.Peek() != "东京" || shellState.Proxies.Sort.Peek() != 1 {
		t.Fatalf("Proxies state lost on reopen: search=%q sort=%d", shellState.Proxies.Search.Peek(), shellState.Proxies.Sort.Peek())
	}
	if shellState.Connections.Tab.Peek() != 1 || shellState.Connections.Search.Peek() != "example" || shellState.Connections.ShowDetail.Peek() {
		t.Fatalf("Connections state mismatch on reopen: tab=%d search=%q showDetail=%v",
			shellState.Connections.Tab.Peek(), shellState.Connections.Search.Peek(), shellState.Connections.ShowDetail.Peek())
	}
	if shellState.Rules.Search.Peek() != "google" {
		t.Fatalf("Rules search lost on reopen: %q", shellState.Rules.Search.Peek())
	}
	if shellState.Logs.LevelIdx.Peek() != 3 || shellState.Logs.Search.Peek() != "err" || shellState.Logs.AutoScroll.Peek() {
		t.Fatalf("Logs state lost on reopen: level=%d search=%q autoScroll=%v",
			shellState.Logs.LevelIdx.Peek(), shellState.Logs.Search.Peek(), shellState.Logs.AutoScroll.Peek())
	}
	if shellState.Settings.MixedPort.Peek() != "7899" {
		t.Fatalf("unsaved MixedPort draft lost on reopen: %q", shellState.Settings.MixedPort.Peek())
	}
	if shellState.Settings.MihomoPath.Peek() != "" {
		t.Fatalf("externally cleared MihomoPath should sync on reopen, got %q", shellState.Settings.MihomoPath.Peek())
	}
	if !reopened.HasText("Unsaved") {
		t.Fatalf("expected unsaved hint visible after reopen, texts: %v", reopened.Texts())
	}
	assertReactiveClean(t, reopened)
}
