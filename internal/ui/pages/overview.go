package pages

import (
	"fmt"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// Overview renders the Bento dashboard filling the viewport without vertical scrolling,
// keeping the card grid intact while removing nested card/button boxes inside cards.
func Overview(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(14), s.Gap(10), s.MinHeight(0)).Children(func() {
		overviewAlerts(a, p, ts)

		// Row 1: Hero core status + Upload + Download (2fr : 1fr : 1fr)
		ui.Box().Style(s.NoShrink(true), s.Columns(wideFirstTracks), s.Gap(10)).Children(func() {
			overviewHeroCard(a, p, ts)
			trafficMetricCard(a, p, ts,
				a.Tr("上传", "Upload"), icons.ArrowUp, p.ChartUp,
				func() (int64, int64, int64) { return a.CurrentUp, a.PeakUp, a.TotalUp })
			trafficMetricCard(a, p, ts,
				a.Tr("下载", "Download"), icons.ArrowDown, p.ChartDown,
				func() (int64, int64, int64) { return a.CurrentDown, a.PeakDown, a.TotalDown })
		})

		// Row 2: Proxy Mode + System Proxy + TUN Mode (aligned 2fr : 1fr : 1fr)
		overviewQuickControlsRow(a, p, ts)

		// Row 3: Local IP & LAN + Active Profile + Memory Info
		overviewInfoTrio(a, p, ts)

		// Row 4: Live Traffic Chart + Exit Map + Proxy Groups Summary (stretches to fill remaining height)
		overviewBottomRow(a, p, ts)
	})
}

// wideFirstTracks are the columns of the overview's first rows: a wide card, then two narrow.
var wideFirstTracks = s.Tracks(s.Fr(2).Min(280), s.Fr(1).Min(150), s.Fr(1).Min(150))

// overviewAlert is the banner the overview shows about the core.
type overviewAlert uint8

const (
	alertNone overviewAlert = iota
	alertNoCore
	alertCoreError
)

func overviewAlerts(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.DynamicOn(live(a, func() overviewAlert {
		switch {
		case !a.CoreInfo.Found:
			return alertNoCore
		case a.CoreInfo.Status == model.CoreError && a.CoreInfo.LastError != "":
			return alertCoreError
		}
		return alertNone
	}), func(alert overviewAlert) {
		switch alert {
		case alertNoCore:
			msg := live(a, func() string {
				if a.InstallStatus != "" {
					return a.InstallStatus
				}
				srcLabel := a.DownloadSourceLabel(a.SettingsData.DownloadSource)
				return a.Tr("您可以一键通过"+srcLabel+"下载最新版 Mihomo 核心，或在设置中切换下载源或指定本地路径。", "Download the latest Mihomo release via "+srcLabel+", or switch Download Source / set a custom binary path in Settings.")
			})
			components.AlertBanner(p, ts,
				a.Tr("未找到 Mihomo 核心二进制文件", "Mihomo core binary not found"),
				msg, p.WarningSurface, p.Warning.Alpha(0.35), p.WarningSurfaceForeground, false,
				func() {
					components.PrimaryActionButton(p, ts, icons.Download, a.Tr("下载核心", "Install Core")).
						Disabled(live(a, func() bool { return a.InstallingCore })).
						OnClick(a.Act(a.StartInstallCore))
					components.ActionButton(p, ts, icons.Settings, a.Tr("前往设置", "Settings")).OnClick(a.Act(func() {
						a.SetActivePage(app.PageSettings)
					}))
				},
			)
		case alertCoreError:
			components.AlertBanner(p, ts,
				a.Tr("Mihomo 启动或运行出错", "Mihomo core error"),
				live(a, func() string { return a.CoreInfo.LastError }), p.DestructiveSurface, p.Destructive.Alpha(0.35), p.DestructiveSurfaceFg, true,
				func() {
					components.ActionButton(p, ts, icons.Play, a.Tr("重试启动", "Retry Start")).
						Disabled(live(a, a.IsCoreBusy)).
						OnClick(func() { go a.StartCore() })
					components.ActionButton(p, ts, icons.Logs, a.Tr("查看日志", "Logs")).OnClick(a.Act(func() {
						a.SetActivePage(app.PageLogs)
					}))
				},
			)
		}
	})

	if runtime.GOOS != "windows" {
		ui.Show(live(a, func() bool { return !a.CoreInfo.IsElevated && a.SettingsData.TUNEnabled }), func() {
			components.AlertBanner(p, ts,
				a.Tr("TUN 模式需要更高权限", "TUN mode requires elevated privileges"),
				a.Tr("请使用 Root 权限运行，或为代理核心授予 CAP_NET_ADMIN 能力以创建 TUN 虚拟网卡。", "Run with root privileges or grant CAP_NET_ADMIN to the core binary to create the TUN interface."),
				p.WarningSurface, p.Warning.Alpha(0.35), p.WarningSurfaceForeground, false, nil,
			)
		})
	}
}

// coreStatusChip is how the status chip shows what the core is doing.
func coreStatusChip(a *app.App, p theme.Palette) components.ChipLook {
	look := components.ChipLook{Label: a.Tr("未运行", "Stopped"), Bg: p.Tag, Fg: p.ForegroundSubtle, Dot: p.ForegroundSubtlest}
	if a.CoreRestarting {
		return components.ChipLook{Label: a.Tr("重启中", "Restarting"), Bg: p.WarningSurface, Fg: p.WarningSurfaceForeground, Dot: p.Warning}
	}
	switch a.CoreInfo.Status {
	case model.CoreRunning:
		look = components.ChipLook{Label: a.Tr("运行中", "Running"), Bg: p.SuccessSurface, Fg: p.SuccessSurfaceForeground, Dot: p.Success}
		if a.CoreInfo.External {
			look.Label = a.Tr("已接管", "Attached")
		}
	case model.CoreStarting:
		look = components.ChipLook{Label: a.Tr("启动中", "Starting"), Bg: p.WarningSurface, Fg: p.WarningSurfaceForeground, Dot: p.Warning}
	case model.CoreError:
		look = components.ChipLook{Label: a.Tr("异常", "Error"), Bg: p.DestructiveSurface, Fg: p.DestructiveSurfaceFg, Dot: p.Destructive}
	}
	return look
}

// heroHeadline is the overview's headline: the node traffic leaves through while the core runs,
// else the active profile's name.
func heroHeadline(a *app.App) string {
	headline := a.ActivePrimaryNode()
	if a.CoreInfo.Status != model.CoreRunning || headline == "--" {
		if prof, ok := a.PM.ActiveProfile(); ok {
			return prof.Name
		}
		return "Livery"
	}
	return headline
}

// monoSmall is the look of the overview's small tabular figures.
func monoSmall(p theme.Palette, ts theme.TypeScale) s.Attr {
	return s.Of(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
}

func overviewGhostBtn(p theme.Palette, ts theme.TypeScale, icon *ui.SVG, label string) ui.Element {
	return ui.ButtonBase().Style(
		s.Height(24),
		s.Padding(0, 8),
		s.Gap(5),
		s.NoShrink(true),
		s.Radius(theme.RadiusMD),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(canvasRowHover)),
		s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
	).Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
		}
		ui.Text(label).Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
	})
}

func overviewGhostIconBtn(p theme.Palette, icon *ui.SVG, tooltip string) ui.Element {
	return ui.ButtonBase().Style(
		s.Width(24), s.Height(24),
		s.NoShrink(true),
		s.Radius(theme.RadiusMD),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(canvasRowHover)),
		s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
	).Label(tooltip).Tooltip(tooltip).Children(func() {
		ui.Icon(icon).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
	})
}

func overviewHeroCard(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.Card(p, func() {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text(a.Tr("状态", "Status")).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
			components.LiveStatusChip(ts, live(a, func() components.ChipLook { return coreStatusChip(a, p) }))
			ui.Spacer()
			ui.Text(live(a, func() string {
				label := "Mihomo"
				if a.CoreInfo.Version != "" {
					label += " v" + a.CoreInfo.Version
				}
				return label
			})).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtlest), s.SingleLine(true))
		})

		ui.Spacer()
		ui.Row().Style(s.Gap(10), s.MinWidth(0)).Children(func() {
			ui.Text(live(a, func() string { return heroHeadline(a) })).
				Style(s.FontSize(theme.Plus(ts.XL, 2)), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			ui.ButtonBase().Key("ov-check-quality").Style(
				s.Height(26),
				s.Padding(0, 10),
				s.Gap(5),
				s.NoShrink(true),
				s.Radius(theme.RadiusMD),
				s.Background(p.SurfaceHover),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(p.Selected)),
				s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
			).Disabled(live(a, func() bool { return a.CoreInfo.Status != model.CoreRunning || a.IsCoreBusy() })).
				OnClick(a.Act(func() {
					a.ShowQualityModal = true
					a.CheckQuality()
				})).Children(func() {
				ui.Icon(icons.Zap).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
				ui.Text(a.Tr("节点质量检测", "Check egress")).Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
			})
		})

		ui.Row().Style(s.Gap(16)).Children(func() {
			ui.Text(live(a, func() string {
				return fmt.Sprintf("%s %s", a.Tr("运行时长", "Uptime"), components.FormatUptime(a.CoreStartedAt))
			})).Style(monoSmall(p, ts))
			ui.Text(live(a, func() string { return fmt.Sprintf("%s %d", a.Tr("连接", "Conn"), len(a.Conns)) })).Style(monoSmall(p, ts))
			ui.Text(live(a, func() string { return fmt.Sprintf("127.0.0.1:%d", a.SettingsData.MixedPort) })).Style(monoSmall(p, ts))
		})
	}).Style(s.Padding(12, 14), s.Gap(8))
}

func trafficMetricCard(a *app.App, p theme.Palette, ts theme.TypeScale, title string, icon *ui.SVG, accent s.Color, figures func() (current, peak, total int64)) {
	components.Card(p, func() {
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Icon(icon).Style(s.FontSize(13), s.TextColor(accent))
			ui.Text(title).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.Grow(1), s.SingleLine(true))
			ui.Text(live(a, func() string {
				_, peak, _ := figures()
				return a.Tr("峰值 ", "Peak ") + components.FormatRate(peak)
			})).Style(monoSmall(p, ts), s.TextColor(p.ForegroundSubtlest))
		})
		ui.Spacer()
		ui.Text(live(a, func() string {
			current, _, _ := figures()
			return components.FormatRate(current)
		})).Style(s.FontSize(theme.Plus(ts.XL, 2)), s.FontWeight(s.Semibold), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.Foreground), s.SingleLine(true))
		ui.Text(live(a, func() string {
			_, _, total := figures()
			return a.Tr("累计 ", "Total ") + components.FormatBytes(total)
		})).Style(monoSmall(p, ts), s.TextColor(p.ForegroundSubtlest))
	}).Style(s.Padding(12, 14), s.Gap(8))
}

func overviewQuickControlsRow(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.Box().Style(s.NoShrink(true), s.Columns(wideFirstTracks), s.Gap(10)).Children(func() {
		components.Card(p, func() {
			ui.Row().Style(s.Gap(12)).Children(func() {
				ui.Row().Style(s.Gap(6)).Children(func() {
					ui.Icon(icons.Proxies).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
					ui.Text(a.Tr("出站模式", "Proxy Mode")).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
				})

				components.SegmentedValue(a, p, ts, live(a, func() model.ProxyMode { return a.SettingsData.ProxyMode }), []components.SegmentOption[model.ProxyMode]{
					{Value: model.ModeRule, Label: a.Tr("规则", "Rule")},
					{Value: model.ModeGlobal, Label: a.Tr("全局", "Global")},
					{Value: model.ModeDirect, Label: a.Tr("直连", "Direct")},
				}, a.SetProxyMode).Key("ov-mode-seg").Style(components.EqualSegments(3))
			})
		}).Style(s.Padding(12, 16))

		components.Card(p, func() {
			sysOn := components.Mirror(a, func() bool { return a.SettingsData.SystemProxyEnabled })
			ui.Row().Style(s.Gap(10)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Text(a.Tr("系统代理", "System Proxy")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
					ui.Text(live(a, func() string {
						if a.SettingsData.SystemProxyEnabled {
							return fmt.Sprintf(a.Tr("端口 %d", "Port %d"), a.SettingsData.MixedPort)
						}
						return a.Tr("已关闭", "Disabled")
					})).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
				})
				components.Toggle(p, sysOn).Key("ov-sysproxy").Label(a.Tr("系统代理", "System Proxy")).OnChange(func() {
					go a.SetSystemProxy(sysOn.Peek())
				})
			})
		}).Style(s.Padding(12, 16))

		components.Card(p, func() {
			tunOn := components.Mirror(a, func() bool { return a.SettingsData.TUNEnabled })
			ui.Row().Style(s.Gap(10)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(6)).Children(func() {
						ui.Text(a.Tr("TUN 模式", "TUN Mode")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
						ui.DynamicOn(live(a, func() string {
							switch {
							case a.ServiceInfo.State == model.ServiceRunning:
								return a.Tr("服务", "Service")
							case a.CoreInfo.IsElevated:
								return a.Tr("管理员", "Admin")
							}
							return ""
						}), func(tag string) {
							if tag != "" {
								ui.Text(tag).Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.IconBlue), s.SingleLine(true))
							}
						})
					})
					ui.Text(live(a, func() string {
						switch {
						case a.ServiceBusy:
							return a.Tr("正在配置提权服务...", "Configuring Core Service...")
						case a.SettingsData.TUNEnabled:
							return fmt.Sprintf("%s (%s)", a.SettingsData.TUNInterfaceName, a.SettingsData.TUNStack)
						}
						return a.Tr("已关闭", "Disabled")
					})).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
				})
				components.Toggle(p, tunOn).Key("ov-tun").Label(a.Tr("TUN 模式", "TUN Mode")).
					Disabled(live(a, func() bool { return a.ServiceBusy })).
					OnChange(a.Act(func() { a.SetTUNMode(tunOn.Peek()) }))
			})
		}).Style(s.Padding(12, 16))
	})
}

// activeProfileShown is what the active profile card shows of it.
type activeProfileShown struct {
	ok    bool
	id    string
	name  string
	kind  string
	url   string
	usage model.SubscriptionInfo
}

func overviewInfoTrio(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.Box().Style(s.NoShrink(true), s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(10)).Children(func() {
		// 1. Local IP & LAN Proxy
		components.Card(p, func() {
			ui.Row().Style(s.Height(24), s.Gap(4)).Children(func() {
				ui.Text(a.Tr("内网 IP", "Local IP")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
				overviewGhostIconBtn(p, icons.Copy, a.Tr("复制内网 IP", "Copy Local IP")).OnClick(a.Act(func() {
					mygo.Clipboard.WriteText(a.LocalIP)
					a.Notify(a.Tr("已复制 ", "Copied ") + a.LocalIP)
				}))
			})
			ui.Text(live(a, func() string { return a.LocalIP })).
				Style(s.FontSize(ts.LG), s.FontWeight(s.Semibold), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.Foreground), s.SingleLine(true))
			ui.Row().Style(s.Gap(8)).Children(func() {
				lanOn := components.Mirror(a, func() bool { return a.SettingsData.AllowLAN })
				ui.Text(live(a, func() string {
					if a.SettingsData.AllowLAN {
						return a.Tr("局域网代理 · 0.0.0.0", "LAN Proxy · 0.0.0.0")
					}
					return a.Tr("局域网代理 · 已关闭", "LAN Proxy · Off")
				})).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.Grow(1), s.SingleLine(true))
				components.Toggle(p, lanOn).Key("ov-allow-lan").Label(a.Tr("局域网代理", "Allow LAN")).
					Disabled(live(a, func() bool { return a.ApplyingInbound })).
					OnChange(a.Act(func() {
						a.SettingsData.AllowLAN = lanOn.Peek()
						a.ApplyInbound("allow-lan")
					}))
			})
		}).Style(s.Padding(12, 14), s.Gap(8))

		// 2. Active Profile
		components.Card(p, func() {
			ui.DynamicOn(live(a, func() activeProfileShown {
				prof, ok := a.PM.ActiveProfile()
				if !ok {
					return activeProfileShown{}
				}
				return activeProfileShown{ok: true, id: prof.ID, name: prof.Name, kind: prof.Kind, url: prof.URL, usage: prof.Usage}
			}), func(prof activeProfileShown) {
				ui.Row().Style(s.Height(24), s.Gap(2)).Children(func() {
					ui.Text(a.Tr("当前配置", "Active Profile")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
					if prof.ok && prof.kind == "remote" {
						overviewGhostIconBtn(p, icons.Refresh, a.Tr("更新订阅", "Update")).OnClick(a.Act(func() {
							a.RefreshProfileAsync(prof.id)
						}))
					}
					overviewGhostIconBtn(p, icons.Profiles, a.Tr("管理配置", "Profiles")).OnClick(a.Act(func() {
						a.SetActivePage(app.PageProfiles)
					}))
				})
				if !prof.ok {
					ui.Text(a.Tr("添加配置", "Add Profile")).Style(s.FontSize(ts.LG), s.FontWeight(s.Semibold), s.TextColor(p.ForegroundSubtle))
					return
				}
				ui.Text(prof.name).Style(s.FontSize(ts.LG), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
				if prof.usage.Total > 0 {
					components.QuotaBar(p, ts, prof.usage, a.Tr("到期 ", "Expires "))
					return
				}
				sub := a.Tr("本地配置文件", "Local profile")
				if prof.kind == "remote" {
					sub, _ = profileSourceLabel(model.Profile{Kind: prof.kind, URL: prof.url})
				}
				ui.Text(sub).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
			})
		}).Style(s.Padding(12, 14), s.Gap(8))

		// 3. Memory Info
		components.Card(p, func() {
			ui.Row().Style(s.Height(24), s.Gap(8)).Children(func() {
				ui.Text(a.Tr("内存信息", "Memory")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
				ui.Text(live(a, func() string { return fmt.Sprintf("API :%d", a.SettingsData.ClashAPIPort) })).
					Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtlest), s.SingleLine(true))
			})
			ui.Text(live(a, func() string { return components.FormatBytes(a.AppMemoryBytes + a.MemoryBytes) })).
				Style(s.FontSize(ts.LG), s.FontWeight(s.Semibold), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.Foreground), s.SingleLine(true))

			ui.ProgressBar(live(a, func() float64 {
				if total := a.AppMemoryBytes + a.MemoryBytes; total > 0 {
					return float64(a.AppMemoryBytes) / float64(total)
				}
				return 0
			})).Style(s.Width(s.Fill), s.Height(5))

			ui.Row().Style(s.Gap(12)).Children(func() {
				ui.Text(live(a, func() string { return a.Tr("应用 ", "App ") + components.FormatBytes(a.AppMemoryBytes) })).Style(monoSmall(p, ts))
				ui.Text(live(a, func() string { return a.Tr("核心 ", "Core ") + components.FormatBytes(a.MemoryBytes) })).Style(monoSmall(p, ts))
			})
		}).Style(s.Padding(12, 14), s.Gap(8))
	})
}

// overviewMapMinWidth is the narrowest window whose bottom row fits the exit map between the
// traffic chart and the proxy groups; a narrower one keeps to those two.
const overviewMapMinWidth = 880

// OverviewShowsMap reports whether the overview, in a window w DIPs wide, shows its exit map.
func OverviewShowsMap(w float32) bool { return w >= overviewMapMinWidth }

var (
	bottomTracks        = s.Tracks(s.Fr(2).Min(320), s.Fr(1).Min(240))
	bottomTracksWithMap = s.Tracks(s.Fr(1).Min(240), s.Fr(1).Min(220), s.Fr(1).Min(220))
)

// groupSummary is a proxy group as the overview lists it.
type groupSummary struct {
	name, now string
}

func overviewBottomRow(a *app.App, p theme.Palette, ts theme.TypeScale) {
	size := ui.Current().Size()
	withMap := func() bool { return OverviewShowsMap(size.Get().Width) }
	ui.Box().Style(
		s.Grow(1),
		s.MinHeight(0),
		s.Columns(func() s.TrackList {
			if withMap() {
				return bottomTracksWithMap
			}
			return bottomTracks
		}),
		s.Rows(s.Tracks(s.Fr(1))),
		s.Gap(10),
	).Children(func() {
		components.Card(p, func() {
			components.SectionHeader(p, ts, a.Tr("实时流量趋势 (60s)", "Live Traffic (60s)"), func() {
				ui.Row().Style(s.Gap(12)).Children(func() {
					legend := func(color s.Color, label string) {
						ui.Row().Style(s.Gap(5)).Children(func() {
							ui.Box().Style(s.Width(8), s.Height(8), s.Radius(theme.RadiusFull), s.Background(color))
							ui.Text(label).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
						})
					}
					legend(p.ChartDown, a.Tr("下行", "Down"))
					legend(p.ChartUp, a.Tr("上行", "Up"))
				})
			})
			trafficChart(a, p, ts)
		}).Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(12, 14), s.Gap(8))

		ui.Show(withMap, func() {
			overviewExitMapCard(a, p, ts)
		})

		components.Card(p, func() {
			ui.Row().Style(s.Padding(0, 6), s.Gap(8)).Children(func() {
				ui.Text(a.Tr("策略组", "Proxy Groups")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
				overviewGhostBtn(p, ts, icons.Proxies, a.Tr("切换节点", "Proxies")).OnClick(a.Act(func() {
					a.SetActivePage(app.PageProxies)
				}))
			})

			groups := live(a, func() []groupSummary {
				if a.CoreInfo.Status != model.CoreRunning {
					return nil
				}
				groups := a.OrderedGroups()
				out := make([]groupSummary, 0, min(len(groups), 6))
				for _, g := range groups[:min(len(groups), 6)] {
					out = append(out, groupSummary{g.Name, g.Now})
				}
				return out
			})
			ui.Show(func() bool { return len(groups()) == 0 }, func() {
				components.EmptyState(p, ts, icons.Layers,
					a.Tr("暂无策略组", "No proxy groups"),
					a.Tr("启动核心后显示当前策略组节点", "Start the core to view active groups"),
					nil)
			}, func() {
				rowStyle := s.Of(
					s.Width(s.Fill),
					s.Padding(7, 6),
					s.Gap(8),
					s.Justify(s.Start),
					s.Radius(theme.RadiusMD),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(canvasRowHover)),
				)
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Gap(2), s.Overflow(s.Clip)).Children(func() {
					ui.For(groups, func(g groupSummary) string { return g.name }, func(g groupSummary) {
						ui.ButtonBase().Key("ov-grp-"+g.name).Style(rowStyle).Label(g.name).OnClick(a.Act(func() { a.OpenGroup(g.name) })).Children(func() {
							ui.Text(g.name).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
							if g.now != "" {
								ui.Text(geo.TrimFlag(g.now)).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.NoShrink(true), s.SingleLine(true))
							}
						})
					})
				})
			})
		}).Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(12, 8), s.Gap(8))
	})
}

// trafficSeries is the traffic chart's data: its scale's ticks and each sample's place on it.
type trafficSeries struct {
	ticks          []chart.Tick
	xs, down, up   []float32
	hasDown, hasUp bool
}

func trafficSeriesOf(history []model.TrafficSample) trafficSeries {
	n := len(history)
	if n < 2 {
		return trafficSeries{}
	}
	maxVal := 1024.0
	var out trafficSeries
	for _, sample := range history {
		if sample.Down > 0 {
			out.hasDown = true
			maxVal = max(maxVal, float64(sample.Down))
		}
		if sample.Up > 0 {
			out.hasUp = true
			maxVal = max(maxVal, float64(sample.Up))
		}
	}
	x := chart.NewLinear(0, float64(n-1))
	y := chart.NewLinear(0, maxVal*1.15).Nice(4)
	y.Format = func(v float64) string {
		if v <= 0 {
			return "0"
		}
		return components.FormatRate(int64(v))
	}
	out.ticks = y.Ticks(4)
	out.xs, out.down, out.up = make([]float32, n), make([]float32, n), make([]float32, n)
	for i, sample := range history {
		out.xs[i] = x.At(float64(i))
		out.down[i] = y.At(float64(sample.Down))
		out.up[i] = y.At(float64(sample.Up))
	}
	return out
}

// latestSample tells the traffic history apart from the one before: how many samples it holds and
// when the last was taken. Samples are only ever appended.
type latestSample struct {
	n  int
	at time.Time
}

func trafficChart(a *app.App, p theme.Palette, ts theme.TypeScale) {
	// The chart follows new samples, not every change of the App.
	latest := ui.NewMemo(live(a, func() latestSample {
		h := a.TrafficHistory
		if len(h) == 0 {
			return latestSample{}
		}
		return latestSample{len(h), h[len(h)-1].Timestamp}
	}))
	series := ui.NewMemoFunc(func() trafficSeries {
		latest.Get()
		return trafficSeriesOf(a.TrafficHistory)
	}, nil)
	axisLabel := func(_ chart.Side, tick chart.Tick) {
		ui.Text(tick.Label).Style(s.NoWrap(true), s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtlest))
	}
	axes := chart.Axes{
		Ticks: func(side chart.Side) []chart.Tick {
			if side == chart.Left {
				return series.Get().ticks
			}
			return nil
		},
		Label: axisLabel,
		Gap:   8,
	}
	chart.Plot(axes, func(area ui.Element) {
		area.Draw(func(painter *ui.Painter, r ui.Rect) {
			d := series.Peek()
			if len(d.xs) < 2 {
				return
			}
			t := painter.Theme()
			border, down, up := t.Resolve(p.Border), t.Resolve(p.ChartDown), t.Resolve(p.ChartUp)
			for _, tick := range d.ticks {
				yPos := chart.Y(r, tick.At)
				painter.Line(r.X, yPos, r.X+r.W, yPos, 1, border)
			}
			// Render curves with GPU-native StrokePolyline + FillGradient strips instead of
			// CPU-rasterized FillPath/StrokePath so MyGo's MaskAtlas never grows on chart frames.
			a.ChartPtsDown = sampleMonotoneSeries(a.ChartPtsDown, &a.ChartSlopes, r, d.xs, d.down, d.hasDown)
			if d.hasDown {
				fillChartAreaStrips(painter, r, a.ChartPtsDown, down, 0.16)
			}
			painter.StrokePolyline(a.ChartPtsDown, 2, opaqueColor(down))

			a.ChartPtsUp = sampleMonotoneSeries(a.ChartPtsUp, &a.ChartSlopes, r, d.xs, d.up, d.hasUp)
			if d.hasUp {
				fillChartAreaStrips(painter, r, a.ChartPtsUp, up, 0.12)
			}
			painter.StrokePolyline(a.ChartPtsUp, 1.8, opaqueColor(up))
		})
		// Draw follows no signal: paint the chart again as its data changes.
		ui.Effect(func() {
			series.Get()
			area.Repaint()
		})
	}).Label(a.Tr("流量图表", "Traffic chart")).Style(s.Grow(1), s.MinHeight(100))
}

func opaqueColor(c s.Color) s.Color {
	c.A = 255
	return c
}

// sampleMonotoneSeries maps normalized (xs, ys) into pixel coordinates inside r using
// Steffen monotone cubic interpolation, reusing dst and slopesBuf to avoid per-frame allocations.
func sampleMonotoneSeries(dst [][2]float32, slopesBuf *[]float32, r ui.Rect, xs, ys []float32, nonZero bool) [][2]float32 {
	n := len(xs)
	if n < 2 || r.W <= 0 || r.H <= 0 {
		return dst[:0]
	}
	bottom := r.Y + r.H
	if !nonZero {
		dst = dst[:0]
		dst = append(dst,
			[2]float32{chart.X(r, xs[0]), bottom},
			[2]float32{chart.X(r, xs[n-1]), bottom},
		)
		return dst
	}

	if cap(*slopesBuf) < n {
		*slopesBuf = make([]float32, n)
	}
	m := (*slopesBuf)[:n]

	px := func(i int) float32 { return chart.X(r, xs[i]) }
	py := func(i int) float32 { return chart.Y(r, ys[i]) }

	if n >= 3 {
		for i := 1; i < n-1; i++ {
			m[i] = steffenSlope(px(i-1), py(i-1), px(i), py(i), px(i+1), py(i+1))
		}
		m[0] = steffenEndSlope(px(0), py(0), px(1), py(1), m[1])
		m[n-1] = steffenEndSlope(px(n-2), py(n-2), px(n-1), py(n-1), m[n-2])
	} else {
		for i := range m {
			m[i] = 0
		}
	}

	dst = dst[:0]
	dst = append(dst, [2]float32{px(0), py(0)})
	const subDivs = 3
	for i := 1; i < n; i++ {
		x0, y0 := px(i-1), py(i-1)
		x1, y1 := px(i), py(i)
		dx := x1 - x0
		if n < 3 || dx <= 2 || (y0 == y1 && m[i-1] == 0 && m[i] == 0) {
			dst = append(dst, [2]float32{x1, y1})
			continue
		}
		// Cubic Hermite evaluation equivalent to Steffen's Bezier control points.
		h := dx
		m0 := m[i-1] * h
		m1 := m[i] * h
		for s := 1; s < subDivs; s++ {
			t := float32(s) / float32(subDivs)
			t2 := t * t
			t3 := t2 * t
			yVal := (2*t3-3*t2+1)*y0 + (t3-2*t2+t)*m0 + (-2*t3+3*t2)*y1 + (t3-t2)*m1
			if yVal < r.Y {
				yVal = r.Y
			} else if yVal > bottom {
				yVal = bottom
			}
			dst = append(dst, [2]float32{x0 + dx*t, yVal})
		}
		dst = append(dst, [2]float32{x1, y1})
	}
	return dst
}

func steffenSlope(x0, y0, x1, y1, x2, y2 float32) float32 {
	h0, h1 := x1-x0, x2-x1
	if h0 == 0 || h1 == 0 {
		return 0
	}
	s0, s1 := (y1-y0)/h0, (y2-y1)/h1
	if (s0 > 0) != (s1 > 0) || s0 == 0 || s1 == 0 {
		return 0
	}
	p := (s0*h1 + s1*h0) / (h0 + h1)
	a0, a1, ap := abs32(s0), abs32(s1), 0.5*abs32(p)
	lim := min(a0, a1, ap)
	if s0 < 0 {
		return -2 * lim
	}
	return 2 * lim
}

func steffenEndSlope(x0, y0, x1, y1, t float32) float32 {
	h := x1 - x0
	if h == 0 {
		return t
	}
	return (3*(y1-y0)/h - t) / 2
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// fillChartAreaStrips renders a soft vertical gradient beneath non-zero curve segments using
// GPU-native FillGradient rectangles (zero MaskAtlas allocation).
func fillChartAreaStrips(painter *ui.Painter, r ui.Rect, pts [][2]float32, col s.Color, topAlpha float32) {
	if len(pts) < 2 {
		return
	}
	bottom := r.Y + r.H
	grad := ui.LinearGradient{
		From:  col.Alpha(topAlpha),
		To:    col.Alpha(0),
		Angle: 180,
	}
	for i := 1; i < len(pts); i++ {
		x0, y0 := pts[i-1][0], pts[i-1][1]
		x1, y1 := pts[i][0], pts[i][1]
		w := x1 - x0
		if w <= 0 {
			continue
		}
		top := (y0 + y1) * 0.5
		h := bottom - top
		if h <= 0.5 {
			continue
		}
		painter.FillGradient(ui.Rect{X: x0, Y: top, W: w, H: h}, grad, 0)
	}
}
