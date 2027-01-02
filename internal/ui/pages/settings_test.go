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

	tester := pageTester(a, Settings, 960, 900)

	// Scroll down to reveal the Software Updates section.
	tester.Scroll(ui.Point{X: 480, Y: 450}, 0, 1200)
	tester.Scroll(ui.Point{X: 480, Y: 450}, 0, 1200)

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
	tester := pageTester(a, Settings, 960, 900)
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

	tester := pageTester(a, Settings, 960, 900)

	if !tester.HasText("绕过私有路由") {
		t.Fatalf("expected 绕过私有路由 checkbox, texts: %v", tester.Texts())
	}
	scrollToShow(t, tester, ui.Point{X: 480, Y: 450}, 900, "绕过私有路由")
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

	tester := pageTester(a, Settings, 960, 900)

	// Scroll to Appearance section and switch ThemeMode and CloseAction via SegmentedValue.
	tester.Scroll(ui.Point{X: 480, Y: 450}, 0, 1000)
	tester.Scroll(ui.Point{X: 480, Y: 450}, 0, 600)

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
	tester := pageTester(a, Settings, 960, 900)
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
	tester2 := pageTester(a, Settings, 960, 900)
	if !tester2.HasText("可更新") || !tester2.HasText("更新服务") || !tester2.HasText("卸载服务") {
		t.Fatalf("expected Core Service update & uninstall buttons, texts: %v", tester2.Texts())
	}
}

func TestSettingsDownloadSourceSelection(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)

	if a.SettingsData.DownloadSource != model.DownloadSourceCN {
		t.Fatalf("expected default DownloadSource cn, got %q", a.SettingsData.DownloadSource)
	}

	tester := pageTester(a, Settings, 960, 900)
	if !tester.HasText("资源下载源") {
		t.Fatalf("expected 资源下载源 setting row at top of Mihomo Core card, texts: %v", tester.Texts())
	}
	if tester.HasText("数据库下载源") || tester.HasText("自定义数据库下载源") {
		t.Fatalf("legacy Geo download source rows should be removed, texts: %v", tester.Texts())
	}
	if err := tester.Click("GitHub 直连"); err != nil {
		t.Fatalf("Click(GitHub 直连): %v", err)
	}
	if a.SettingsData.DownloadSource != model.DownloadSourceGitHub {
		t.Fatalf("expected DownloadSource github after click, got %q", a.SettingsData.DownloadSource)
	}
}

func assertCleanReactiveState(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if got := tester.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", got)
	}
	if got := tester.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected OwnedWrites: %v", got)
	}
	if got := tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", got)
	}
}

func TestSettingsDirtyStateButtonsAndUnsavedHint(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.SetMainRunner(func(fn func()) { fn() })

	sst := NewSettingsState(a)
	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		sst.Watch(a)
		SettingsWith(a, sst, p, ts)
	}, 960, 900)

	btn, ok := tester.AccessNamed("应用端口与核心设置")
	if !ok {
		t.Fatal("expected 应用端口与核心设置 button")
	}
	if !btn.Disabled {
		t.Fatal("expected 应用端口与核心设置 button disabled when clean")
	}
	if tester.HasText("有未保存修改") {
		t.Fatalf("expected no unsaved hint when clean, texts: %v", tester.Texts())
	}

	// Mutate MixedPort draft -> dirty state shows unsaved chip and enables Apply button.
	sst.MixedPort.Set("7897")
	tester.Frame()

	btn, _ = tester.AccessNamed("应用端口与核心设置")
	if btn.Disabled {
		t.Fatal("expected 应用端口与核心设置 button enabled after editing MixedPort draft")
	}
	if !tester.HasText("有未保存修改") {
		t.Fatalf("expected 有未保存修改 hint when port draft is dirty, texts: %v", tester.Texts())
	}

	// Toggling ApplyingInbound true -> false must re-enable the Apply button when ports are dirty
	// (guarding against short-circuiting a.Track() on a.ApplyingInbound || !portsDirty()).
	a.ApplyingInbound = true
	a.Touch()
	tester.Frame()
	btn, _ = tester.AccessNamed("应用端口与核心设置")
	if !btn.Disabled {
		t.Fatal("expected 应用端口与核心设置 disabled while ApplyingInbound is true")
	}
	a.ApplyingInbound = false
	a.Touch()
	tester.Frame()
	btn, _ = tester.AccessNamed("应用端口与核心设置")
	if btn.Disabled {
		t.Fatal("expected 应用端口与核心设置 re-enabled after ApplyingInbound returns false")
	}

	// Revert MixedPort draft back to 7890 -> button returns to disabled and hint disappears.
	sst.MixedPort.Set("7890")
	tester.Frame()

	btn, _ = tester.AccessNamed("应用端口与核心设置")
	if !btn.Disabled {
		t.Fatal("expected 应用端口与核心设置 button re-disabled after reverting 7897 -> 7890")
	}
	if tester.HasText("有未保存修改") {
		t.Fatalf("expected 有未保存修改 hint hidden after reverting value, texts: %v", tester.Texts())
	}

	// Editing TUN MTU enables 应用 TUN 设置 without making core ports dirty.
	sst.TUNMTU.Set("1500")
	tester.Frame()

	btn, _ = tester.AccessNamed("应用端口与核心设置")
	if !btn.Disabled {
		t.Fatal("editing TUN MTU must not mark core ports dirty")
	}
	tunBtn, ok := tester.AccessNamed("应用 TUN 设置")
	if !ok {
		t.Fatal("expected 应用 TUN 设置 button")
	}
	if tunBtn.Disabled {
		t.Fatal("expected 应用 TUN 设置 enabled after editing TUNMTU draft")
	}

	scrollToShow(t, tester, ui.Point{X: 480, Y: 450}, 900, "应用 TUN 设置")
	if err := tester.Click("应用 TUN 设置"); err != nil {
		t.Fatalf("Click(应用 TUN 设置): %v", err)
	}
	if a.PM.Settings().TUNMTU != 1500 {
		t.Fatalf("expected TUNMTU 1500 persisted, got %d", a.PM.Settings().TUNMTU)
	}
	tunBtn, _ = tester.AccessNamed("应用 TUN 设置")
	if !tunBtn.Disabled {
		t.Fatal("expected 应用 TUN 设置 disabled again after saving")
	}

	assertCleanReactiveState(t, tester)
}

func TestSettingsFollowProfileEffectiveBadgesAndScriptOverride(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	prof, ok := pm.ActiveProfile()
	if !ok {
		t.Fatal("expected default profile")
	}
	yamlBody := `proxies: []
tcp-concurrent: true
ipv6: false
geodata-loader: standard
dns:
  enable: true
  enhanced-mode: redir-host
rules:
  - MATCH,DIRECT
`
	if err := pm.WriteProfileRaw(prof.ID, []byte(yamlBody)); err != nil {
		t.Fatal(err)
	}

	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.SetMainRunner(func(fn func()) { fn() })

	tester := pageTester(a, Settings, 960, 900)
	if tester.HasText("当前：") {
		t.Fatalf("effective badges must not include 当前： prefix, texts: %v", tester.Texts())
	}
	if !tester.HasExactText("redir-host") || !tester.HasExactText("开启") || !tester.HasExactText("关闭") || !tester.HasExactText("标准") {
		t.Fatalf("expected follow-profile effective badges visible, texts: %v", tester.Texts())
	}

	// Enable a Global Script overriding dns.enhanced-mode and ipv6 (even over explicit IPv6=false).
	script := `function main(config) {
  config.ipv6 = true;
  config.dns = { enable: true, "enhanced-mode": "fake-ip" };
  return config;
}`
	if err := pm.WriteGlobalScript(script); err != nil {
		t.Fatal(err)
	}
	off := false
	s := pm.Settings()
	s.GlobalScriptEnabled = true
	s.IPv6 = &off
	if err := pm.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	a.SettingsData = s
	a.EffectiveFollow = pm.InspectEffectiveFollowSettings(s)
	a.Touch()
	tester.Frame()

	if !tester.HasExactText("脚本: fake-ip") || !tester.HasExactText("脚本: 开启") {
		t.Fatalf("expected purple script override badges (脚本: fake-ip, 脚本: 开启), texts: %v", tester.Texts())
	}

	assertCleanReactiveState(t, tester)
}

func TestSettingsCorePortsIgnoreSubmitWhileApplyingInbound(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.SetMainRunner(func(fn func()) { fn() })

	origPort := a.PM.Settings().ClashAPIPort
	sst := NewSettingsState(a)
	sst.APIPort.Set("19091")
	a.ApplyingInbound = true

	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		sst.Watch(a)
		SettingsWith(a, sst, p, ts)
	}, 960, 900)
	commitCoreSettings(a, sst)
	if got := a.PM.Settings().ClashAPIPort; got != origPort {
		t.Fatalf("commitCoreSettings must be a no-op while ApplyingInbound is true: got %d, want %d", got, origPort)
	}

	assertCleanReactiveState(t, tester)
}

func TestSettingsDraftsSyncOnExternalChanges(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.SettingsData.MihomoPath = "/missing/mihomo"
	a.SettingsData.GeoDataDir = "/missing/geo"

	sst := NewSettingsState(a)
	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		sst.Watch(a)
		SettingsWith(a, sst, p, ts)
	}, 960, 900)

	// Unsaved mixed-port draft must survive unrelated external updates and AllowLAN inbound patches.
	sst.MixedPort.Set("7897")
	a.SettingsData.MihomoPath = ""
	a.SettingsData.GeoDataDir = ""
	a.ApplyingInbound = true
	a.Touch()
	tester.Frame()

	a.ApplyingInbound = false
	a.Touch()
	tester.Frame()

	if got := sst.MihomoPath.Peek(); got != "" {
		t.Fatalf("expected MihomoPath draft synced to empty, got %q", got)
	}
	if got := sst.GeoDataDir.Peek(); got != "" {
		t.Fatalf("expected GeoDataDir draft synced to empty, got %q", got)
	}
	if got := sst.MixedPort.Peek(); got != "7897" {
		t.Fatalf("expected unsaved MixedPort draft preserved across AllowLAN apply, got %q", got)
	}

	// Failed mixed-port live apply must revert MixedPort draft to the committed port.
	sst.applyingMixedPort = true
	a.ApplyingInbound = true
	a.Touch()
	tester.Frame()
	a.ApplyingInbound = false
	a.Touch()
	tester.Frame()

	if got := sst.MixedPort.Peek(); got != "7890" {
		t.Fatalf("expected MixedPort draft reverted to 7890 after failed live apply, got %q", got)
	}

	assertCleanReactiveState(t, tester)
}
