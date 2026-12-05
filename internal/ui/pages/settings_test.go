package pages

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/theme"
)

func TestSettingsSoftwareUpdatesSection(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)

	var checkedCount int
	var autoChecks, autoDownloads, prereleases bool
	a.SetAppUpdateHooks(app.AppUpdateHooks{
		State: func() app.AppUpdateState {
			return app.AppUpdateState{
				Supported:          true,
				AutomaticChecks:    autoChecks,
				AutomaticDownloads: autoDownloads,
				AvailableVersion:   "0.2.0",
				LastCheck:          time.Now().Add(-5 * time.Minute),
			}
		},
		CheckForUpdates: func() { checkedCount++ },
		SetAutomaticChecks: func(on bool) {
			autoChecks = on
		},
		SetAutomaticDownloads: func(on bool) {
			autoDownloads = on
		},
		SetPrereleases: func(on bool) {
			prereleases = on
		},
	})

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		c.SetTheme(theme.BuildUITheme(p, a.SettingsData.UIFontSize))
		Settings(c, a, p, theme.Scale(14))
	}, 960, 900)

	// Scroll down to reveal the Software Updates section.
	tester.Scroll(480, 450, 0, 1200)
	tester.Scroll(480, 450, 0, 1200)

	if !tester.HasText("应用更新") {
		t.Fatalf("expected 应用更新 heading, texts: %v", tester.Texts())
	}
	if !tester.HasText("发现新版本 v0.2.0") {
		t.Fatalf("expected available version chip, texts: %v", tester.Texts())
	}

	if err := tester.Click("立即更新"); err != nil {
		t.Fatalf("Click(立即更新): %v", err)
	}
	if checkedCount != 1 {
		t.Fatalf("expected CheckForUpdates called once, got %d", checkedCount)
	}

	if err := tester.Click("自动检查更新 (24h)"); err != nil {
		t.Fatalf("Click(自动检查更新): %v", err)
	}
	if !autoChecks {
		t.Fatal("expected AutomaticChecks hook enabled after toggle")
	}

	if err := tester.Click("自动下载并安装更新"); err != nil {
		t.Fatalf("Click(自动下载并安装更新): %v", err)
	}
	if !autoDownloads {
		t.Fatal("expected AutomaticDownloads hook enabled after toggle")
	}

	if err := tester.Click("接收预发布版 (Beta)"); err != nil {
		t.Fatalf("Click(接收预发布版): %v", err)
	}
	if !prereleases || !a.SettingsData.UpdatePrereleases {
		t.Fatal("expected UpdatePrereleases persisted and hook called")
	}
}

func TestSettingsCloseConnectionsOnSwitch(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	tester := ui.NewTester(func(c *ui.Context) {
		Settings(c, a, theme.Light(), theme.Scale(14))
	}, 960, 900)
	if a.SettingsData.CloseConnectionsOnSwitch {
		t.Fatal("disconnect on node change should be opt-in")
	}
	if err := tester.Click("切换节点成功后断开所有活动连接"); err != nil {
		t.Fatal(err)
	}
	reloaded, err := profile.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Settings().CloseConnectionsOnSwitch {
		t.Fatal("disconnect on node change was not saved")
	}
}

func TestSettingsTUNBypassPrivateRouteCheckbox(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)

	if !a.SettingsData.TUNBypassPrivateRoute {
		t.Fatal("expected TUNBypassPrivateRoute default true")
	}

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		c.SetTheme(theme.BuildUITheme(p, a.SettingsData.UIFontSize))
		Settings(c, a, p, theme.Scale(14))
	}, 960, 900)

	if !tester.HasText("绕过私有路由") {
		t.Fatalf("expected 绕过私有路由 checkbox, texts: %v", tester.Texts())
	}
	tester.Scroll(480, 450, 0, 450)
	if err := tester.Click("绕过私有路由"); err != nil {
		t.Fatalf("Click(绕过私有路由): %v", err)
	}
	if a.SettingsData.TUNBypassPrivateRoute {
		t.Fatal("expected TUNBypassPrivateRoute to toggle false after click")
	}
}

func TestSettingsSegmentedControls(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		c.SetTheme(theme.BuildUITheme(p, a.SettingsData.UIFontSize))
		Settings(c, a, p, theme.Scale(14))
	}, 960, 900)

	// Scroll to Appearance section and switch ThemeMode and CloseAction via SegmentedValue.
	tester.Scroll(480, 450, 0, 1000)
	tester.Scroll(480, 450, 0, 600)

	if err := tester.Click("深色"); err != nil {
		t.Fatalf("Click(深色): %v", err)
	}
	if a.SettingsData.ThemeMode != model.ThemeDark {
		t.Fatalf("expected ThemeDark after click, got %q", a.SettingsData.ThemeMode)
	}

	if err := tester.Click("直接退出"); err != nil {
		t.Fatalf("Click(直接退出): %v", err)
	}
	if a.SettingsData.CloseAction != model.CloseQuit {
		t.Fatalf("expected CloseQuit after click, got %q", a.SettingsData.CloseAction)
	}
}

func TestSettingsCoreServiceControlsRenderByState(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)

	a.ServiceInfo = model.ServiceInfo{State: model.ServiceNotInstalled, BundledFound: true}
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		c.SetTheme(theme.BuildUITheme(p, a.SettingsData.UIFontSize))
		Settings(c, a, p, theme.Scale(14))
	}, 960, 900)
	if !tester.HasText("提权服务") || !tester.HasText("安装服务") {
		t.Fatalf("expected Core Service install button, texts: %v", tester.Texts())
	}

	a.ServiceInfo = model.ServiceInfo{
		State:           model.ServiceRunning,
		Version:         "0.1.3",
		BundledFound:    true,
		BundledVersion:  "0.1.4",
		UpdateAvailable: true,
	}
	tester2 := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		c.SetTheme(theme.BuildUITheme(p, a.SettingsData.UIFontSize))
		Settings(c, a, p, theme.Scale(14))
	}, 960, 900)
	if !tester2.HasText("可更新") || !tester2.HasText("更新服务") || !tester2.HasText("卸载服务") {
		t.Fatalf("expected Core Service update & uninstall buttons, texts: %v", tester2.Texts())
	}
}

func TestSettingsGeoSourceSelection(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)

	if a.SettingsData.GeoSource != model.GeoSourceCN {
		t.Fatalf("expected default GeoSource cn, got %q", a.SettingsData.GeoSource)
	}

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		c.SetTheme(theme.BuildUITheme(p, a.SettingsData.UIFontSize))
		Settings(c, a, p, theme.Scale(14))
	}, 960, 900)
	tester.Scroll(480, 450, 0, 750)
	if !tester.HasText("数据库下载源") {
		t.Fatalf("expected 数据库下载源 setting row, texts: %v", tester.Texts())
	}
	if tester.HasText("自定义数据库下载源") {
		t.Fatalf("custom Geo URL section should be removed, texts: %v", tester.Texts())
	}
	if err := tester.Click("GitHub 直连"); err != nil {
		t.Fatalf("Click(GitHub 直连): %v", err)
	}
	if a.SettingsData.GeoSource != model.GeoSourceGitHub {
		t.Fatalf("expected GeoSource github after click, got %q", a.SettingsData.GeoSource)
	}
}
