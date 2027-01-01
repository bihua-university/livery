package appui

import (
	"fmt"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
	"github.com/bihua-university/livery/internal/ui/pages"
)

// viewState is what the window shows that decides which of the App's data to keep loaded.
type viewState struct {
	page       string
	hidden     bool
	mapWide    bool
	editorOpen bool
}

// View renders the main window shell (sidebar, inset rounded workspace, header with window controls, modals, toasts).
// It runs once for the window: what it shows follows the App's state through a.Track.
func View(a *app.App) {
	c := ui.Current()
	a.AttachUI(c)
	p := theme.Colors()

	fontSize := ui.NewMemo(func() float32 {
		a.Track()
		return a.SettingsData.UIFontSize
	})
	ts := theme.NewScale(fontSize.Get)
	ui.Watch(fontSize.Get, func(size, _ float32) {
		c.SetThemes(theme.BuildUIThemes(size))
	})
	c.Root().Style(s.Background(p.Sidebar))

	// What the window shows decides what the App keeps loaded and streaming.
	hidden, size := c.WindowHidden(), c.Size()
	ui.Watch(func() viewState {
		a.Track()
		return viewState{
			page:       a.Page,
			hidden:     hidden.Get(),
			mapWide:    pages.OverviewShowsMap(size.Get().Width),
			editorOpen: a.ShowEditorModal,
		}
	}, func(v, _ viewState) {
		syncViewState(a, v)
		a.Touch()
	})

	// Toasts the App queued show as the state that queued them does.
	ui.Watch(a.Rev, func(_, _ uint64) {
		for _, msg := range a.PendingToasts {
			c.Toast(msg)
		}
		a.PendingToasts = nil
	})

	// The interface is made in the language chosen, and made anew as it changes.
	ui.DynamicOn(func() model.LanguageMode {
		a.Track()
		return a.SettingsData.Language
	}, func(model.LanguageMode) {
		shell(a, p, ts)
	})
}

// syncViewState loads, streams and releases the App's data for what the window shows.
func syncViewState(a *app.App, v viewState) {
	a.SyncActivePage()
	wasHidden := a.WindowHidden.Swap(v.hidden)
	a.SetOverviewVisible(!v.hidden && v.page == app.PageOverview)
	a.SetExitMapVisible(!v.hidden && v.page == app.PageMap, !v.hidden && v.page == app.PageOverview && v.mapWide)
	if v.hidden {
		a.ReleaseLogsView()
		a.ReleaseRulesView()
		a.ReleaseEditorState()
		if !wasHidden {
			a.ReleaseHiddenData()
		}
		return
	}
	if wasHidden {
		a.OnWindowShown()
	}
	if v.page != a.PrevPage {
		if a.PrevPage == app.PageConnections {
			a.ReleaseConnectionView()
		}
		a.PrevPage = v.page
		if v.page == app.PageOverview || v.page == app.PageProxies || v.page == app.PageMap || v.page == app.PageConnections {
			a.RequestSnapshotSync()
		}
		if v.page == app.PageSettings {
			a.RefreshServiceInfo()
			a.RefreshEffectiveFollowSettings()
		}
	}
	if v.page != app.PageLogs {
		a.ReleaseLogsView()
	}
	if v.page != app.PageRules {
		a.ReleaseRulesView()
	}
	if !v.editorOpen {
		a.ReleaseEditorState()
	}
}

func shell(a *app.App, p theme.Palette, ts theme.TypeScale) {
	bar := ui.Current().TitleBar()
	maximizedFrame := s.Of(s.Margin(0), s.Radius(0))
	windowedFrame := s.Of(s.Margin(4, 4, 4, 0), s.Radius(theme.RadiusXL), s.BorderWidth(1), s.BorderColor(p.Border))
	maximized := ui.NewMemo(components.Live(a, func() bool { return a.Maximized }))
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		buildSidebar(a, p, ts, bar)

		ui.Column().Style(
			s.Grow(1),
			s.MinWidth(0),
			s.MinHeight(0),
			s.Background(p.Background),
			s.Overflow(s.Clip),
			s.Dynamic(func() s.Attr {
				if maximized.Get() {
					return maximizedFrame
				}
				return windowedFrame
			}),
		).Children(func() {
			buildHeader(a, p, ts, bar)
			ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(p.Border))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
				ui.DynamicOn(func() string {
					a.Track()
					return a.Page
				}, func(page string) {
					switch page {
					case app.PageOverview:
						pages.Overview(a, p, ts)
					case app.PageProxies:
						pages.Proxies(a, p, ts)
					case app.PageMap:
						pages.ExitMap(a, p, ts)
					case app.PageProfiles:
						pages.Profiles(a, p, ts)
					case app.PageConnections:
						pages.Connections(a, p, ts)
					case app.PageRules:
						pages.Rules(a, p, ts)
					case app.PageLogs:
						pages.Logs(a, p, ts)
					case app.PageDiagnose:
						pages.Diagnose(a, p, ts)
					case app.PageSettings:
						pages.Settings(a, p, ts)
					}
				})
			})
		})
	})

	pages.Modals(a, p, ts)
}

func buildSidebar(a *app.App, p theme.Palette, ts theme.TypeScale, bar ui.Reader[ui.TitleBar]) {
	ui.Column().Style(
		s.Width(124),
		s.NoShrink(true),
		s.Background(p.Sidebar),
		s.Padding(func() s.Edges { return s.Pad(max(bar.Get().Bottom, 10), 8, 10, 8) }),
		s.Gap(10),
	).Children(func() {
		ui.Row().Style(s.Padding(4, 4), s.Gap(8)).DragWindow().Children(func() {
			ui.Box().Style(
				s.Width(22), s.Height(22),
				s.Radius(theme.RadiusMD),
				s.Background(p.Primary),
				s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Icon(icons.Livery).Style(s.FontSize(13), s.TextColor(p.PrimaryForeground))
			})
			ui.Text("Livery").Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
		})

		count := func(n func() int) func() string {
			return components.Live(a, func() string { return fmt.Sprintf("%d", n()) })
		}
		navItems := []components.NavItem{
			{ID: app.PageOverview, Icon: icons.Overview, Label: a.Tr("概览", "Overview")},
			{ID: app.PageProxies, Icon: icons.Proxies, Label: a.Tr("代理", "Proxies")},
			{ID: app.PageMap, Icon: icons.Map, Label: a.Tr("地图", "Map")},
			{ID: app.PageProfiles, Icon: icons.Profiles, Label: a.Tr("配置", "Profiles"), Badge: count(func() int { return len(a.Profiles) })},
			{ID: app.PageConnections, Icon: icons.Connections, Label: a.Tr("连接", "Connections"), Badge: count(func() int { return len(a.Conns) })},
			{ID: app.PageRules, Icon: icons.Rules, Label: a.Tr("规则", "Rules")},
			{ID: app.PageLogs, Icon: icons.Logs, Label: a.Tr("日志", "Logs")},
			{ID: app.PageDiagnose, Icon: icons.Stethoscope, Label: a.Tr("诊断", "Diagnose")},
			{ID: app.PageSettings, Icon: icons.Settings, Label: a.Tr("设置", "Settings")},
		}
		components.SlidingNav(p, ts, navItems, components.Live(a, func() string { return a.Page }), func(id string) {
			a.SetActivePage(id)
			a.Touch()
		})
	})
}

// coreAction is which buttons the header offers for the core.
type coreAction uint8

const (
	coreStart coreAction = iota
	coreStarting
	coreRestarting
	coreRunning
	coreAttached
)

func headerCoreAction(a *app.App) coreAction {
	switch {
	case a.CoreRestarting:
		return coreRestarting
	case a.CoreStarting || a.CoreInfo.Status == model.CoreStarting:
		return coreStarting
	case a.CoreInfo.Status == model.CoreRunning && a.CoreInfo.External:
		return coreAttached
	case a.CoreInfo.Status == model.CoreRunning:
		return coreRunning
	default:
		return coreStart
	}
}

func buildHeader(a *app.App, p theme.Palette, ts theme.TypeScale, bar ui.Reader[ui.TitleBar]) {
	padRight := func() float32 {
		if runtime.GOOS != "darwin" {
			return 8
		}
		return max(bar.Get().Right, 10)
	}
	ui.Row().Style(
		s.Height(func() float32 { return max(bar.Get().Height-4, 42) }),
		s.Padding(func() s.Edges { return s.Pad(0, padRight(), 0, 16) }),
		s.Gap(10),
		s.Background(p.Header),
	).DragWindow().Children(func() {
		ui.Text(components.Live(a, func() string { return pageTitle(a) })).
			Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
		ui.Spacer()

		rate := s.Of(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.Foreground), s.SingleLine(true))
		ui.Row().Style(
			s.Background(p.Surface),
			s.BorderWidth(1),
			s.BorderColor(p.Border),
			s.Radius(theme.RadiusLG),
			s.Padding(4, 10),
			s.Gap(10),
		).Children(func() {
			ui.Icon(icons.ArrowDown).Style(s.FontSize(12), s.TextColor(p.ChartDown))
			ui.Text(components.Live(a, func() string { return components.FormatRate(a.CurrentDown) })).Style(rate)
			ui.Box().Style(s.Width(1), s.Height(12), s.Background(p.Border))
			ui.Icon(icons.ArrowUp).Style(s.FontSize(12), s.TextColor(p.ChartUp))
			ui.Text(components.Live(a, func() string { return components.FormatRate(a.CurrentUp) })).Style(rate)
		})

		ui.Show(components.Live(a, func() bool { return a.SettingsData.SystemProxyEnabled }), func() {
			components.StatusChip(ts, a.Tr("系统代理", "SysProxy"), p.SuccessSurface, p.SuccessSurfaceForeground, p.Success)
		})
		ui.Show(components.Live(a, func() bool { return a.SettingsData.TUNEnabled }), func() {
			components.StatusChip(ts, "TUN", p.ProgressSurface, p.ProgressSurfaceForeground, p.IconBlue)
		})

		ui.DynamicOn(components.Live(a, func() coreAction { return headerCoreAction(a) }), func(action coreAction) {
			switch action {
			case coreRestarting:
				components.ActionButton(p, ts, icons.Refresh, a.Tr("重启中...", "Restarting...")).Disabled(true)
			case coreStarting:
				components.PrimaryActionButton(p, ts, icons.Play, a.Tr("启动中...", "Starting...")).Disabled(true)
			case coreAttached:
				components.ActionButton(p, ts, icons.Stop, a.Tr("断开", "Detach")).OnClick(func() { go a.StopCore() })
			case coreRunning:
				components.ActionButton(p, ts, icons.Refresh, a.Tr("重启", "Restart")).OnClick(func() { go a.RestartCore() })
				components.ActionButton(p, ts, icons.Stop, a.Tr("停止", "Stop")).OnClick(func() { go a.StopCore() })
			default:
				components.PrimaryActionButton(p, ts, icons.Play, a.Tr("启动", "Start")).OnClick(func() { go a.StartCore() })
			}
		})

		if runtime.GOOS != "darwin" {
			ui.Box().Style(s.Width(1), s.Height(14), s.Margin(0, 2), s.Background(p.Border))
			windowControls(a, p)
		}
	})
}

func windowControls(a *app.App, p theme.Palette) {
	button := func(key, label string, icon *ui.SVG, size float32, hover s.Attr) ui.Element {
		return ui.ButtonBase().Key(key).Style(
			s.Width(28), s.Height(28),
			s.Radius(theme.RadiusMD),
			s.Cursor(s.CursorPointer),
			s.TextColor(p.ForegroundSubtle),
			hover,
		).Label(label).Children(func() {
			ui.Icon(icon).Style(s.FontSize(size))
		})
	}
	ui.Row().Style(s.Gap(2)).Children(func() {
		button("win-min", a.Tr("最小化", "Minimize"), icons.WinMin, 14, s.Hover(s.Background(p.Hover))).OnClick(func() {
			if win := a.Window(); win != nil {
				win.Minimize()
			}
		})
		button("win-max", a.Tr("最大化", "Maximize"), icons.WinMax, 13, s.Hover(s.Background(p.Hover))).MaximizeButton().OnClick(func() {
			if win := a.Window(); win != nil {
				if win.IsMaximized() {
					win.Unmaximize()
				} else {
					win.Maximize()
				}
			}
		})
		button("win-close", a.Tr("关闭", "Close"), icons.WinClose, 14, s.Hover(s.Background(p.Destructive), s.TextColor(p.DestructiveForeground))).OnClick(func() {
			if win := a.Window(); win != nil {
				win.Close()
			}
		})
	})
}

func pageTitle(a *app.App) string {
	switch a.Page {
	case app.PageOverview:
		return a.Tr("概览仪表盘", "Overview")
	case app.PageProxies:
		return a.Tr("代理节点", "Proxies")
	case app.PageMap:
		return a.Tr("出口地图", "Exit Map")
	case app.PageProfiles:
		return a.Tr("配置订阅", "Profiles")
	case app.PageConnections:
		return a.Tr("实时连接", "Connections")
	case app.PageRules:
		return a.Tr("分流规则", "Rules")
	case app.PageLogs:
		return a.Tr("运行日志", "Logs")
	case app.PageDiagnose:
		return a.Tr("网络诊断", "Network Diagnosis")
	case app.PageSettings:
		return a.Tr("系统设置", "Settings")
	default:
		return "Livery"
	}
}
