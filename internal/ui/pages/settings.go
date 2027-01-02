package pages

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/sysproxy"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// SettingsState holds window-lifetime UI state owned by the Settings page
// (scroll offset and unsaved text input drafts).
type SettingsState struct {
	Scroll            *ui.ScrollState
	MihomoPath        *ui.Signal[string]
	MixedPort         *ui.Signal[string]
	DelayTestURL      *ui.Signal[string]
	DelayTimeout      *ui.Signal[string]
	ScriptTimeout     *ui.Signal[string]
	APIPort           *ui.Signal[string]
	APISecret         *ui.Signal[string]
	SystemProxyBypass *ui.Signal[string]
	TUNInterface      *ui.Signal[string]
	TUNMTU            *ui.Signal[string]
	GeoDataDir        *ui.Signal[string]
	UWP               *UWPLoopbackState

	synced            settingsCommitted
	applyingMixedPort bool
}

// NewSettingsState seeds Settings page UI state from the current committed App settings.
func NewSettingsState(a *app.App) *SettingsState {
	s := a.SettingsData
	return &SettingsState{
		Scroll:            ui.NewScrollState(),
		MihomoPath:        ui.NewSignal(s.MihomoPath),
		MixedPort:         ui.NewSignal(strconv.Itoa(s.MixedPort)),
		DelayTestURL:      ui.NewSignal(s.DelayTestURL),
		DelayTimeout:      ui.NewSignal(strconv.Itoa(s.DelayTestTimeoutMs)),
		ScriptTimeout:     ui.NewSignal(strconv.Itoa(s.ScriptTimeoutMs)),
		APIPort:           ui.NewSignal(strconv.Itoa(s.ClashAPIPort)),
		APISecret:         ui.NewSignal(s.ClashAPISecret),
		SystemProxyBypass: ui.NewSignal(s.SystemProxyBypass),
		TUNInterface:      ui.NewSignal(s.TUNInterfaceName),
		TUNMTU:            ui.NewSignal(strconv.Itoa(s.TUNMTU)),
		GeoDataDir:        ui.NewSignal(s.GeoDataDir),
		UWP:               NewUWPLoopbackState(),
		synced:            snapshotSettingsCommitted(a),
	}
}

type settingsCommitted struct {
	mihomoPath        string
	mixedPort         int
	apiPort           int
	apiSecret         string
	delayTestURL      string
	delayTimeoutMs    int
	scriptTimeoutMs   int
	systemProxyBypass string
	tunInterface      string
	tunMTU            int
	geoDataDir        string
	applyingInbound   bool
}

func snapshotSettingsCommitted(a *app.App) settingsCommitted {
	s := a.SettingsData
	return settingsCommitted{
		mihomoPath:        s.MihomoPath,
		mixedPort:         s.MixedPort,
		apiPort:           s.ClashAPIPort,
		apiSecret:         s.ClashAPISecret,
		delayTestURL:      s.DelayTestURL,
		delayTimeoutMs:    s.DelayTestTimeoutMs,
		scriptTimeoutMs:   s.ScriptTimeoutMs,
		systemProxyBypass: s.SystemProxyBypass,
		tunInterface:      s.TUNInterfaceName,
		tunMTU:            s.TUNMTU,
		geoDataDir:        s.GeoDataDir,
		applyingInbound:   a.ApplyingInbound,
	}
}

// applyCommittedDiff updates only those draft signals whose committed values changed
// since prev, leaving unrelated unsaved user drafts intact.
func (sst *SettingsState) applyCommittedDiff(cur, prev settingsCommitted) {
	sst.synced = cur
	if cur.mihomoPath != prev.mihomoPath {
		sst.MihomoPath.Set(cur.mihomoPath)
	}
	if cur.mixedPort != prev.mixedPort {
		sst.applyingMixedPort = false
		sst.MixedPort.Set(strconv.Itoa(cur.mixedPort))
	} else if prev.applyingInbound && !cur.applyingInbound && sst.applyingMixedPort {
		sst.applyingMixedPort = false
		sst.MixedPort.Set(strconv.Itoa(cur.mixedPort))
	}
	if cur.apiPort != prev.apiPort {
		sst.APIPort.Set(strconv.Itoa(cur.apiPort))
	}
	if cur.apiSecret != prev.apiSecret {
		sst.APISecret.Set(cur.apiSecret)
	}
	if cur.delayTestURL != prev.delayTestURL {
		sst.DelayTestURL.Set(cur.delayTestURL)
	}
	if cur.delayTimeoutMs != prev.delayTimeoutMs {
		sst.DelayTimeout.Set(strconv.Itoa(cur.delayTimeoutMs))
	}
	if cur.scriptTimeoutMs != prev.scriptTimeoutMs {
		sst.ScriptTimeout.Set(strconv.Itoa(cur.scriptTimeoutMs))
	}
	if cur.systemProxyBypass != prev.systemProxyBypass {
		sst.SystemProxyBypass.Set(cur.systemProxyBypass)
	}
	if cur.tunInterface != prev.tunInterface {
		sst.TUNInterface.Set(cur.tunInterface)
	}
	if cur.tunMTU != prev.tunMTU {
		sst.TUNMTU.Set(strconv.Itoa(cur.tunMTU))
	}
	if cur.geoDataDir != prev.geoDataDir {
		sst.GeoDataDir.Set(cur.geoDataDir)
	}
}

// SyncExternal reconciles committed settings changes that happened while no window was mounted
// (e.g. startup reconciliation in silent-start mode or tray-closed periods). Call outside view builds.
func (sst *SettingsState) SyncExternal(a *app.App) {
	cur := snapshotSettingsCommitted(a)
	if cur != sst.synced {
		sst.applyCommittedDiff(cur, sst.synced)
	}
}

// Watch keeps draft signals synced when committed settings change externally
// (startup reconciliation, file pickers, or failed live mixed-port updates)
// without overwriting active user edits on unrelated App ticks or window reopens.
func (sst *SettingsState) Watch(a *app.App) {
	ui.Watch(live(a, func() settingsCommitted { return snapshotSettingsCommitted(a) }), func(cur, _ settingsCommitted) {
		if cur != sst.synced {
			sst.applyCommittedDiff(cur, sst.synced)
		}
	})
}

// Settings renders the Settings page with fresh local UI state.
func Settings(a *app.App, p theme.Palette, ts theme.TypeScale) {
	sst := NewSettingsState(a)
	sst.Watch(a)
	SettingsWith(a, sst, p, ts)
}

// SettingsWith renders core, network, appearance, updates, and data directory settings
// in a centered, hairline-divided layout aligned on a single inner rail.
func SettingsWith(a *app.App, sst *SettingsState, p theme.Palette, ts theme.TypeScale) {
	if sst == nil {
		sst = NewSettingsState(a)
		sst.Watch(a)
	}
	ui.ScrollView().Key("settings-scroll").TrackScroll(sst.Scroll).Style(s.Grow(1), s.Padding(20, 20, 32, 20)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(840), s.Gap(24)).Children(func() {
				settingsCoreSection(a, sst, p, ts)
				settingsMihomoSection(a, sst, p, ts)
				settingsNetworkSection(a, sst, p, ts)
				settingsGeoSection(a, sst, p, ts)
				settingsAppearanceSection(a, p, ts)
				settingsUpdatesSection(a, p, ts)
				settingsDataSection(a, p, ts)
			})
		})
	})

	uwpLoopbackModal(a, sst.UWP, p, ts)
}

// fieldCaption is the look of the caption above a field in a settings grid.
func fieldCaption(p theme.Palette, ts theme.TypeScale) s.Attr {
	return s.Of(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
}

// grid is the look of a settings grid of n equal columns.
func grid(n int, gap float32) s.Attr {
	return s.Of(s.Columns(s.Repeat(n, s.Fr(1))), s.Gap(gap))
}

func normIntDraft(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if n, err := strconv.Atoi(trimmed); err == nil {
		return strconv.Itoa(n)
	}
	return trimmed
}

func normDirDraft(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}

func corePathDirty(a *app.App, raw string) bool {
	return strings.TrimSpace(raw) != strings.TrimSpace(a.SettingsData.MihomoPath)
}

func corePortsDirty(a *app.App, mixed, apiPort, apiSecret string) bool {
	return normIntDraft(mixed) != strconv.Itoa(a.SettingsData.MixedPort) ||
		normIntDraft(apiPort) != strconv.Itoa(a.SettingsData.ClashAPIPort) ||
		strings.TrimSpace(apiSecret) != strings.TrimSpace(a.SettingsData.ClashAPISecret)
}

func latencyDirty(a *app.App, testURL, timeout string) bool {
	return strings.TrimSpace(testURL) != strings.TrimSpace(a.SettingsData.DelayTestURL) ||
		normIntDraft(timeout) != strconv.Itoa(a.SettingsData.DelayTestTimeoutMs)
}

func scriptTimeoutDirty(a *app.App, raw string) bool {
	return normIntDraft(raw) != strconv.Itoa(a.SettingsData.ScriptTimeoutMs)
}

func bypassDirty(a *app.App, raw string) bool {
	return sysproxy.NormalizeBypass(raw) != sysproxy.NormalizeBypass(a.SettingsData.SystemProxyBypass)
}

func bypassCanReset(a *app.App, raw string) bool {
	def := sysproxy.NormalizeBypass(sysproxy.DefaultBypass())
	return sysproxy.NormalizeBypass(raw) != def ||
		sysproxy.NormalizeBypass(a.SettingsData.SystemProxyBypass) != def
}

func tunSettingsDirty(a *app.App, iface, mtu string) bool {
	return strings.TrimSpace(iface) != strings.TrimSpace(a.SettingsData.TUNInterfaceName) ||
		normIntDraft(mtu) != strconv.Itoa(a.SettingsData.TUNMTU)
}

func geoDirDirty(a *app.App, raw string) bool {
	return normDirDraft(raw) != normDirDraft(a.SettingsData.GeoDataDir)
}

func unsavedHint(a *app.App, p theme.Palette, ts theme.TypeScale, key string, dirty func() bool) {
	ui.Show(dirty, func() {
		components.StatusChip(ts, a.Tr("有未保存修改", "Unsaved"), p.WarningSurface, p.WarningSurfaceForeground, p.Warning).Key(key)
	})
}

func followEffectiveBadge(
	a *app.App,
	p theme.Palette,
	ts theme.TypeScale,
	key string,
	isFollowing func() bool,
	getVal func() profile.EffectiveValue,
	format func(profile.EffectiveValue) string,
) {
	visible := live(a, func() bool {
		ev := getVal()
		if ev.Value == "" {
			return false
		}
		return ev.Origin == profile.OriginScript || isFollowing()
	})
	ui.Show(visible, func() {
		components.LiveTintedChip(ts, live(a, func() components.TintedChipLook {
			ev := getVal()
			txt := format(ev)
			if ev.Origin == profile.OriginScript {
				return components.TintedChipLook{
					Label: a.Tr("脚本: ", "Script: ") + txt,
					Bg:    p.ScriptSurface,
					Fg:    p.ScriptSurfaceForeground,
				}
			}
			return components.TintedChipLook{
				Label: txt,
				Bg:    p.Tag,
				Fg:    p.ForegroundSubtle,
			}
		})).Key(key)
	})
}

type coreBinaryBadge struct {
	found   bool
	version string
}

func settingsCoreSection(a *app.App, sst *SettingsState, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts,
		a.Tr("Mihomo 核心", "Mihomo Core"),
		func() {
			components.SettingItem(p, ts,
				a.Tr("资源下载源", "Download Source"),
				a.Tr("统一用于 Mihomo 核心与 GeoIP/规则数据库下载；国内镜像失败时自动回退 GitHub，下载中切换会立即重新下载", "Used for Mihomo core and GeoIP/GeoSite downloads; CN Mirror falls back to GitHub and switching restarts active downloads"),
				nil,
				func() {
					components.SegmentedValue(a, p, ts, func() model.DownloadSource {
						return model.NormalizeDownloadSource(a.SettingsData.DownloadSource)
					}, []components.SegmentOption[model.DownloadSource]{
						{Value: model.DownloadSourceCN, Label: a.Tr("国内镜像", "CN Mirror")},
						{Value: model.DownloadSourceGitHub, Label: a.Tr("GitHub 直连", "GitHub")},
					}, a.SetDownloadSource).Key("set-download-source")
				},
			)

			pathDirty := live(a, func() bool { return corePathDirty(a, sst.MihomoPath.Get()) })
			saveCorePath := func() {
				raw := sst.MihomoPath.Peek()
				if !corePathDirty(a, raw) {
					return
				}
				cleaned := strings.TrimSpace(raw)
				sst.MihomoPath.Set(cleaned)
				a.SaveCorePath(cleaned, a.Tr("核心路径已保存", "Core path saved"))
			}
			components.SettingBlock(p, ts,
				a.Tr("Mihomo 核心路径", "Mihomo Binary Path"),
				a.Tr("留空自动探测默认 bin/ 目录或系统 PATH；点击下载将保存至此处", "Leave blank to auto-detect in default bin/ or PATH; downloads save here"),
				func() {
					ui.DynamicOn(live(a, func() coreBinaryBadge {
						return coreBinaryBadge{
							found:   a.CoreInfo.Found,
							version: strings.TrimSpace(a.CoreInfo.Version),
						}
					}), func(b coreBinaryBadge) {
						if b.found {
							ui.Text("v"+b.version).Style(
								s.FontSize(ts.SM),
								s.Font(theme.MonoFont()),
								s.TextColor(p.ForegroundSubtle),
								s.SingleLine(true),
							)
							return
						}
						components.StatusChip(ts, a.Tr("未找到", "Not Found"), p.WarningSurface, p.WarningSurfaceForeground, p.Warning)
					})
					unsavedHint(a, p, ts, "unsaved-core-path", pathDirty)
				},
				func() {
					components.ActionButton(p, ts, icons.Download, a.Tr("下载最新版", "Install Latest")).Key("btn-install-core").
						Disabled(live(a, func() bool { return a.InstallingCore })).
						OnClick(a.Act(a.StartInstallCore))
				},
				func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						components.TextField(sst.MihomoPath, "", a.Act(saveCorePath)).Placeholder(live(a, func() string {
							if a.CoreInfo.BinaryPath != "" {
								return a.CoreInfo.BinaryPath
							}
							return a.Tr("自动探测默认 bin/ 目录或系统 PATH", "Auto-detect default bin/ or PATH")
						})).Key("set-core-path").Style(s.Grow(1), s.Height(32))
						components.ActionButton(p, ts, icons.Profiles, a.Tr("选文件", "File")).Style(s.Height(32)).OnClick(func() {
							go pickCorePath(a, false)
						})
						components.ActionButton(p, ts, icons.Folder, a.Tr("选目录", "Folder")).Style(s.Height(32)).OnClick(func() {
							go pickCorePath(a, true)
						})
						components.EmphasizedActionButton(p, ts, icons.Check, a.Tr("保存", "Save"), pathDirty).Key("save-core-path").
							Style(s.Height(32)).
							Disabled(func() bool { return !pathDirty() }).
							OnClick(a.Act(saveCorePath))
					})
					ui.Show(live(a, func() bool { return a.InstallStatus != "" }), func() {
						ui.Text(live(a, func() string { return a.InstallStatus })).Style(s.FontSize(ts.SM), s.TextColor(p.IconBlue))
					})
				},
			)

			components.SettingDivider(p)

			portsDirty := live(a, func() bool {
				return corePortsDirty(a, sst.MixedPort.Get(), sst.APIPort.Get(), sst.APISecret.Get())
			})
			portsActive := live(a, func() bool { return portsDirty() && !a.ApplyingInbound })
			components.SettingSubheader(p, ts, a.Tr("监听端口与控制接口", "Ports & Controller"), func() {
				unsavedHint(a, p, ts, "unsaved-core-ports", portsDirty)
				components.EmphasizedActionButton(p, ts, icons.Check, a.Tr("应用端口与核心设置", "Apply Core Settings"), portsActive).
					Key("apply-core-settings").
					Disabled(live(a, func() bool { return a.ApplyingInbound || !portsDirty() })).
					OnClick(a.Act(func() { commitCoreSettings(a, sst) }))
			})

			components.SettingBlock(p, ts, "", "", nil, nil, func() {
				commit := a.Act(func() { commitCoreSettings(a, sst) })
				inboundBusy := live(a, func() bool { return a.ApplyingInbound })
				ui.Box().Style(grid(3, 12)).Children(func() {
					components.LabeledInput(p, ts, "set-mixed-port", a.Tr("Mixed 入站端口 (HTTP/SOCKS5)", "Mixed Inbound Port"), "7890", sst.MixedPort, commit).
						Disabled(inboundBusy)
					components.LabeledInput(p, ts, "set-api-port", a.Tr("Clash API 端口", "Clash API Port"), "9090", sst.APIPort, commit).
						Disabled(inboundBusy)
					components.LabeledInput(p, ts, "set-api-secret", "Clash API Secret", a.Tr("可选，留空不鉴权", "Optional"), sst.APISecret, commit).
						Disabled(inboundBusy)
				})
			})

			components.SettingToggleItem(a, p, ts, "set-allow-lan",
				a.Tr("允许局域网连接 (0.0.0.0)", "Allow LAN (0.0.0.0)"),
				a.Tr("允许局域网内其他设备通过本机代理端口连接", "Allow LAN devices to use your mixed port"),
				&a.SettingsData.AllowLAN, nil, func() { a.ApplyInbound("allow-lan") }).
				Disabled(live(a, func() bool { return a.ApplyingInbound }))

			components.SettingToggleItem(a, p, ts, "set-autostart",
				a.Tr("启动应用时自动运行核心", "Auto-start core on launch"),
				a.Tr("打开 Livery 后自动启动当前激活配置", "Start active profile automatically on launch"),
				&a.SettingsData.AutoStartCore, nil, func() { a.ApplySettings(false) })

			components.SettingDivider(p)

			latDirty := live(a, func() bool {
				return latencyDirty(a, sst.DelayTestURL.Get(), sst.DelayTimeout.Get())
			})
			latActive := live(a, func() bool { return latDirty() && !a.SavingPreference })
			saveLatency := func() {
				rawURL, rawTimeout := sst.DelayTestURL.Peek(), sst.DelayTimeout.Peek()
				if !latencyDirty(a, rawURL, rawTimeout) {
					return
				}
				u := strings.TrimSpace(rawURL)
				if u == "" {
					a.Notify(a.Tr("延迟测速 URL 不能为空", "Latency test URL cannot be empty"))
					return
				}
				ms, err := strconv.Atoi(strings.TrimSpace(rawTimeout))
				if err != nil || ms < 1 || ms > 65535 {
					a.Notify(a.Tr("测速超时须为 1–65535 毫秒", "Enter a timeout from 1 to 65535 ms"))
					return
				}
				a.SavePreference(func(s *model.AppSettings) {
					s.DelayTestURL = u
					s.DelayTestTimeoutMs = ms
				}, func() {
					sst.DelayTestURL.Set(u)
					sst.DelayTimeout.Set(strconv.Itoa(ms))
					a.Notify(a.Tr("测速设置已保存", "Latency settings saved"))
				})
			}

			components.SettingSubheader(p, ts, a.Tr("延迟测速", "Latency Test"), func() {
				unsavedHint(a, p, ts, "unsaved-latency", latDirty)
				components.EmphasizedActionButton(p, ts, icons.Check, a.Tr("保存测速设置", "Save Latency"), latActive).Key("save-delay-timeout").
					Disabled(live(a, func() bool { return a.SavingPreference || !latDirty() })).
					OnClick(a.Act(saveLatency))
			})

			components.SettingBlock(p, ts, "", "", nil, nil, func() {
				ui.Box().Style(s.Columns(s.Tracks(s.Fr(2).Min(200), s.Fr(1).Min(120))), s.Gap(12)).Children(func() {
					ui.Column().Style(s.MinWidth(0), s.Gap(6)).Children(func() {
						ui.Text(a.Tr("延迟测速 URL", "Latency Test URL")).Style(fieldCaption(p, ts))
						components.TextField(sst.DelayTestURL, "", a.Act(saveLatency)).
							Key("set-test-url").Style(s.Width(s.Fill), s.Height(32))
					})
					ui.Column().Style(s.MinWidth(0), s.Gap(6)).Children(func() {
						ui.Text(a.Tr("测速超时 (ms)", "Test timeout (ms)")).Style(fieldCaption(p, ts))
						components.TextField(sst.DelayTimeout, "", a.Act(saveLatency)).
							Key("delay-timeout").Style(s.Width(s.Fill), s.Height(32))
					})
				})
			})

			components.SettingDivider(p)

			components.SettingItem(p, ts,
				a.Tr("日志级别", "Log Level"),
				a.Tr("控制 Mihomo 内核输出到运行日志的详细程度", "Controls verbosity of Mihomo core log entries"),
				nil,
				func() {
					sig, commit := components.Field(a, &a.SettingsData.LogLevel)
					ui.Select(sig, []string{"trace", "debug", "info", "warn", "error"}).
						OnChange(commit).
						OnChange(a.Act(func() { a.ApplySettings(true) })).
						Key("set-log-lvl").
						Style(s.Width(136), s.Height(32))
				},
			)

			components.SettingToggleItem(a, p, ts, "set-close-connections-on-switch",
				a.Tr("切换节点成功后断开所有活动连接", "Close all active connections after switching nodes"),
				a.Tr("切换节点后主动中断旧连接，让正在进行的流量立即切到新节点", "Interrupt existing connections on node switch so traffic immediately uses the new node"),
				&a.SettingsData.CloseConnectionsOnSwitch, nil, func() { a.ApplySettings(false) })

			settingsDNSMode(a, p, ts)
		},
	)
}

// activeProfileRef is the active profile as the DNS mode setting needs it.
type activeProfileRef struct {
	ok       bool
	id, name string
}

func settingsDNSMode(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.DynamicOn(live(a, func() activeProfileRef {
		prof, ok := a.PM.ActiveProfile()
		return activeProfileRef{ok, prof.ID, prof.Name}
	}), func(prof activeProfileRef) {
		if !prof.ok {
			return
		}
		isFollowing := func() bool {
			if cur, ok := a.FindProfile(prof.id); ok {
				return cur.Override.DNSMode == ""
			}
			return true
		}
		formatDNS := func(ev profile.EffectiveValue) string {
			switch ev.Value {
			case "disabled":
				return a.Tr("未启用", "Disabled")
			case "normal":
				if ev.Origin == profile.OriginDefault {
					return a.Tr("默认普通", "Default normal")
				}
				return a.Tr("普通", "normal")
			default:
				if ev.Origin == profile.OriginDefault {
					return a.Tr("默认 ", "Default ") + ev.Value
				}
				return ev.Value
			}
		}
		components.SettingItem(p, ts,
			a.Tr("DNS 增强模式", "DNS enhanced mode"),
			a.Tr("fake-ip 响应更快；redir-host 返回真实 IP；跟随配置保留订阅原设置", "fake-ip resolves faster; redir-host returns real IPs; Use profile keeps subscription defaults"),
			func() {
				components.TagChip(p, ts, prof.name)
				followEffectiveBadge(a, p, ts, "badge-eff-dns", isFollowing, func() profile.EffectiveValue { return a.EffectiveFollow.DNSMode }, formatDNS)
			},
			func() {
				components.SegmentedValue(a, p, ts, func() string {
					if cur, ok := a.FindProfile(prof.id); ok {
						return cur.Override.DNSMode
					}
					return ""
				}, []components.SegmentOption[string]{
					{Value: "", Label: a.Tr("跟随配置", "Use profile")},
					{Value: "fake-ip", Label: "fake-ip"},
					{Value: "redir-host", Label: "redir-host"},
				}, func(mode string) {
					a.SetDNSMode(prof.id, mode)
				}).Key("set-dns-mode-" + prof.id).
					Disabled(live(a, func() bool { return a.SavingDNSMode || a.IsCoreBusy() }))
			},
		)
	})
}

func settingsMihomoSection(a *app.App, sst *SettingsState, p theme.Palette, ts theme.TypeScale) {
	useProfileLabel := a.Tr("跟随配置", "Use profile")
	boolOpts := []components.SegmentOption[boolOverride]{
		{Value: boolOverrideDefault, Label: useProfileLabel},
		{Value: boolOverrideOn, Label: a.Tr("开启", "On")},
		{Value: boolOverrideOff, Label: a.Tr("关闭", "Off")},
	}
	busy := live(a, func() bool { return a.SavingPreference || a.IsCoreBusy() })
	formatBool := func(ev profile.EffectiveValue) string {
		val := a.Tr("关闭", "Off")
		if ev.Value == "true" {
			val = a.Tr("开启", "On")
		}
		if ev.Origin == profile.OriginDefault {
			return a.Tr("默认", "Default ") + val
		}
		return val
	}
	boolItem := func(key, badgeKey, title, desc string, value func() *bool, eff func() profile.EffectiveValue, set func(*model.AppSettings, *bool)) {
		cur := func() boolOverride {
			switch v := value(); {
			case v == nil:
				return boolOverrideDefault
			case *v:
				return boolOverrideOn
			}
			return boolOverrideOff
		}
		components.SettingItem(p, ts, title, desc, func() {
			followEffectiveBadge(a, p, ts, badgeKey, func() bool { return value() == nil }, eff, formatBool)
		}, func() {
			components.SegmentedValue(a, p, ts, cur, boolOpts, func(choice boolOverride) {
				var override *bool
				if choice != boolOverrideDefault {
					on := choice == boolOverrideOn
					override = &on
				}
				a.SavePreference(func(s *model.AppSettings) { set(s, override) }, func() {
					a.RefreshEffectiveFollowSettings()
					a.ApplyProfileChanges()
				})
			}).Key(key).Disabled(busy)
		})
	}

	components.SettingsGroup(p, ts,
		a.Tr("Mihomo 进阶选项与 DNS 缓存", "Mihomo Options & DNS Cache"),
		func() {
			boolItem("set-tcp-concurrent", "badge-eff-tcp",
				a.Tr("TCP 并发连接", "Concurrent TCP connections"),
				a.Tr("并发连接同一域名解析出的多个 IP，加快建连速度", "Dial multiple resolved IPs concurrently for faster connection setup"),
				func() *bool { return a.SettingsData.TCPConcurrent },
				func() profile.EffectiveValue { return a.EffectiveFollow.TCPConcurrent },
				func(s *model.AppSettings, v *bool) { s.TCPConcurrent = v })

			boolItem("set-ipv6", "badge-eff-ipv6",
				"IPv6",
				a.Tr("允许内核处理 IPv6 流量与解析；纯 IPv4 环境建议关闭", "Allow IPv6 routing and AAAA lookups; turn off on IPv4-only networks"),
				func() *bool { return a.SettingsData.IPv6 },
				func() profile.EffectiveValue { return a.EffectiveFollow.IPv6 },
				func(s *model.AppSettings, v *bool) { s.IPv6 = v })

			formatLoader := func(ev profile.EffectiveValue) string {
				val := a.Tr("低内存", "Low memory")
				if ev.Value == "standard" {
					val = a.Tr("标准", "Standard")
				} else if ev.Value != "" && ev.Value != "memconservative" {
					val = ev.Value
				}
				if ev.Origin == profile.OriginDefault {
					return a.Tr("默认", "Default ") + val
				}
				return val
			}
			components.SettingItem(p, ts,
				a.Tr("Geo 数据加载器", "Geo data loader"),
				a.Tr("低内存模式可显著降低 Mihomo 常驻内存占用", "Low memory mode reduces Mihomo resident RAM usage"),
				func() {
					followEffectiveBadge(a, p, ts, "badge-eff-geoloader",
						func() bool { return a.SettingsData.GeoDataLoader == "" },
						func() profile.EffectiveValue { return a.EffectiveFollow.GeoDataLoader },
						formatLoader)
				},
				func() {
					components.SegmentedValue(a, p, ts, func() string { return a.SettingsData.GeoDataLoader }, []components.SegmentOption[string]{
						{Value: "", Label: useProfileLabel},
						{Value: "standard", Label: a.Tr("标准", "Standard")},
						{Value: "memconservative", Label: a.Tr("低内存", "Low memory")},
					}, func(loader string) {
						a.SavePreference(func(s *model.AppSettings) { s.GeoDataLoader = loader }, func() {
							a.RefreshEffectiveFollowSettings()
							a.ApplyProfileChanges()
						})
					}).Key("set-geodata-loader").Disabled(busy)
				},
			)

			stDirty := live(a, func() bool { return scriptTimeoutDirty(a, sst.ScriptTimeout.Get()) })
			stActive := live(a, func() bool { return stDirty() && !a.SavingPreference })
			components.SettingItem(p, ts,
				a.Tr("扩展脚本执行超时 (ms)", "Extension script timeout (ms)"),
				a.Tr("单次 JavaScript 扩展脚本执行上限（500–30000 毫秒），超时自动中断", "Max time for a single JavaScript extension script run (500–30000 ms) before interruption"),
				func() { unsavedHint(a, p, ts, "unsaved-script-timeout", stDirty) },
				func() {
					save := func() {
						raw := sst.ScriptTimeout.Peek()
						if !scriptTimeoutDirty(a, raw) {
							return
						}
						ms, err := strconv.Atoi(strings.TrimSpace(raw))
						if err != nil || ms < model.MinScriptTimeoutMs || ms > model.MaxScriptTimeoutMs {
							a.Notify(a.Tr("脚本超时须为 500–30000 毫秒", "Enter a script timeout from 500 to 30000 ms"))
							return
						}
						a.SavePreference(func(s *model.AppSettings) { s.ScriptTimeoutMs = ms }, func() {
							sst.ScriptTimeout.Set(strconv.Itoa(ms))
							a.Notify(a.Tr("脚本超时已保存", "Script timeout saved"))
						})
					}
					components.TextField(sst.ScriptTimeout, "", a.Act(save)).Key("script-timeout").Style(s.Width(96), s.Height(32))
					components.EmphasizedActionButton(p, ts, icons.Check, a.Tr("保存", "Save"), stActive).Key("save-script-timeout").
						Style(s.Height(32)).
						Disabled(live(a, func() bool { return a.SavingPreference || !stDirty() })).
						OnClick(a.Act(save))
				},
			)

			components.SettingDivider(p)

			components.SettingItem(p, ts,
				a.Tr("DNS 缓存", "DNS Cache"),
				"",
				nil,
				func() {
					components.ActionButton(p, ts, icons.Refresh, a.Tr("清理缓存", "Clear cache")).Key("dns-cache-flush").
						Disabled(live(a, func() bool { return a.CoreInfo.Status != model.CoreRunning || a.FlushingDNS })).
						OnClick(a.Act(a.FlushDNSCaches))
				},
			)

			components.SettingToggleItem(a, p, ts, "dns-cache-auto",
				a.Tr("切换网络后自动清理 DNS 和 Fake-IP 缓存", "Clear DNS and Fake-IP caches on network changes"),
				a.Tr("检测到 Wi-Fi 或网络切换时自动刷新缓存，避免旧解析失效", "Automatically flush stale DNS and Fake-IP records after network handoffs"),
				&a.SettingsData.FlushDNSOnNetworkChange, nil, func() { a.ApplySettings(false) })
		},
	)
}

func settingsNetworkSection(a *app.App, sst *SettingsState, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts,
		a.Tr("系统代理与 TUN 接管", "System Proxy & TUN"),
		func() {
			components.SettingToggleItem(a, p, ts, "set-guard",
				a.Tr("系统代理守卫 (Proxy Guard)", "System Proxy Guard"),
				a.Tr("定期检查并防止系统代理设置被其他程序意外覆盖", "Periodically restore system proxy if altered by another app"),
				&a.SettingsData.ProxyGuard, nil, func() {
					a.ApplySettings(false)
					a.WakeProxyGuard()
				})

			ui.Show(live(a, func() bool { return a.SettingsData.ProxyGuard }), func() {
				components.SettingItem(p, ts,
					a.Tr("守卫检查间隔", "Guard Check Interval"),
					a.Tr("间隔越短恢复越快，日常推荐 10s", "Shorter intervals recover faster; 10s is recommended"),
					nil,
					func() {
						components.SegmentedValue(a, p, ts, func() int {
							if cur := a.SettingsData.ProxyGuardInterval; slices.Contains([]int{5, 10, 30, 60}, cur) {
								return cur
							}
							return 10
						}, []components.SegmentOption[int]{
							{Value: 5, Label: "5s"},
							{Value: 10, Label: "10s"},
							{Value: 30, Label: "30s"},
							{Value: 60, Label: "60s"},
						}, func(interval int) {
							a.SettingsData.ProxyGuardInterval = interval
							a.ApplySettings(false)
							a.WakeProxyGuard()
						}).Key("set-guard-interval")
					},
				)
			})

			bpDirty := live(a, func() bool { return bypassDirty(a, sst.SystemProxyBypass.Get()) })
			applyBypass := func() {
				raw := sst.SystemProxyBypass.Peek()
				if !bypassDirty(a, raw) {
					return
				}
				norm := sysproxy.NormalizeBypass(raw)
				sst.SystemProxyBypass.Set(norm)
				a.SettingsData.SystemProxyBypass = norm
				a.ApplySettings(false)
				if a.SettingsData.SystemProxyEnabled {
					go a.SetSystemProxy(true)
				} else {
					a.Notify(a.Tr("绕过列表已保存", "Bypass list saved"))
				}
			}
			components.SettingBlock(p, ts,
				a.Tr("系统代理绕过列表 (Bypass)", "System Proxy Bypass List"),
				a.Tr("匹配这些地址或网段的流量将直接连接，支持逗号或分号分隔", "Hosts or subnets bypassing the OS proxy, separated by commas or semicolons"),
				func() { unsavedHint(a, p, ts, "unsaved-bypass", bpDirty) },
				nil,
				func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						components.TextField(sst.SystemProxyBypass, "", a.Act(applyBypass)).Key("set-bypass").Style(s.Grow(1), s.Height(32))
						components.ActionButton(p, ts, nil, a.Tr("恢复默认", "Reset")).Key("reset-bypass").
							Style(s.Height(32)).
							Disabled(live(a, func() bool { return !bypassCanReset(a, sst.SystemProxyBypass.Get()) })).
							OnClick(a.Act(func() {
								def := sysproxy.NormalizeBypass(sysproxy.DefaultBypass())
								sst.SystemProxyBypass.Set(def)
								if bypassDirty(a, def) {
									applyBypass()
								}
							}))
						components.EmphasizedActionButton(p, ts, icons.Check, a.Tr("应用", "Apply"), bpDirty).Key("apply-bypass").
							Style(s.Height(32)).
							Disabled(func() bool { return !bpDirty() }).
							OnClick(a.Act(applyBypass))
					})
				},
			)

			settingsUWPLoopbackRow(a, sst.UWP, p, ts)

			components.SettingDivider(p)

			ui.Show(live(a, func() bool { return a.ServiceInfo.State != model.ServiceUnsupported }), func() {
				settingsCoreServiceRow(a, p, ts)
			})

			tunDirty := live(a, func() bool {
				return tunSettingsDirty(a, sst.TUNInterface.Get(), sst.TUNMTU.Get())
			})
			components.SettingSubheader(p, ts, a.Tr("TUN 虚拟网卡", "TUN Virtual Interface"), func() {
				unsavedHint(a, p, ts, "unsaved-tun", tunDirty)
				components.EmphasizedActionButton(p, ts, icons.Check, a.Tr("应用 TUN 设置", "Apply TUN Settings"), tunDirty).Key("apply-tun-settings").
					Disabled(func() bool { return !tunDirty() }).
					OnClick(a.Act(func() { commitTUNSettings(a, sst) }))
			})

			applyTUN := func() { a.ApplySettings(a.SettingsData.TUNEnabled) }
			components.SettingBlock(p, ts, "", "", nil, nil, func() {
				commitTUN := a.Act(func() { commitTUNSettings(a, sst) })
				ui.Box().Style(grid(3, 12)).Children(func() {
					components.LabeledSelect(a, p, ts, "set-tun-stack", a.Tr("TUN 协议栈", "TUN Stack"), &a.SettingsData.TUNStack, []string{"mixed", "system", "gvisor"}, func() {
						applyTUN()
					})
					components.LabeledInput(p, ts, "set-tun-iface", a.Tr("TUN 网卡名", "TUN Interface"), model.DefaultTUNInterfaceName, sst.TUNInterface, commitTUN)
					components.LabeledInput(p, ts, "set-tun-mtu", "TUN MTU", "9000", sst.TUNMTU, commitTUN)
				})
			})

			components.SettingToggleItem(a, p, ts, "set-tun-auto",
				"Auto Route",
				a.Tr("自动配置默认路由接管流量", "Auto-configure system routes"),
				&a.SettingsData.TUNAutoRoute, nil, applyTUN)

			components.SettingToggleItem(a, p, ts, "set-tun-strict",
				"Strict Route",
				a.Tr("严格路由防止直连泄露", "Prevent non-TUN traffic leaks"),
				&a.SettingsData.TUNStrictRoute, nil, applyTUN)

			components.SettingToggleItem(a, p, ts, "set-tun-bypass-private",
				a.Tr("绕过私有路由", "Bypass Private Route"),
				a.Tr("直连局域网与 Tailscale 网段", "Keep LAN & Tailscale direct"),
				&a.SettingsData.TUNBypassPrivateRoute, nil, applyTUN)
		},
	)
}

func settingsCoreServiceRow(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.DynamicOn(live(a, func() model.ServiceInfo { return a.ServiceInfo }), func(svc model.ServiceInfo) {
		var desc string
		var badge func()
		switch svc.State {
		case model.ServiceRunning:
			if svc.UpdateAvailable {
				desc = fmt.Sprintf(
					a.Tr("服务运行中 (v%s)，随包新版本 v%s 可用；常规使用无需立即更新", "Service running (v%s); bundled update v%s available"),
					svc.Version, svc.BundledVersion,
				)
				badge = func() {
					components.StatusChip(ts, a.Tr("可更新", "Update"), p.ProgressSurface, p.ProgressSurfaceForeground, p.IconBlue)
				}
			} else {
				verSuffix := ""
				if svc.Version != "" {
					verSuffix = " (v" + svc.Version + ")"
				}
				desc = a.Tr("后台托管代理核心，切换 TUN 模式与冷启动无需重复 UAC 授权", "Manages the proxy core in the background so TUN mode needs no repeated UAC prompts") + verSuffix
				badge = func() {
					components.StatusChip(ts, a.Tr("运行中", "Running"), p.SuccessSurface, p.SuccessSurfaceForeground, p.Success)
				}
			}
		case model.ServiceStopped:
			desc = a.Tr("提权服务已安装但未运行，启动后可免 UAC 使用 TUN 模式", "Core Service is installed but stopped; start it to use TUN mode without UAC")
			badge = func() {
				components.StatusChip(ts, a.Tr("已停止", "Stopped"), p.WarningSurface, p.WarningSurfaceForeground, p.Warning)
			}
		case model.ServiceOutdated:
			desc = a.Tr("提权服务协议版本已过旧，请更新服务后继续使用 TUN 模式", "Installed Core Service protocol is outdated; update it to continue using TUN mode")
			badge = func() {
				components.StatusChip(ts, a.Tr("需更新", "Outdated"), p.WarningSurface, p.WarningSurfaceForeground, p.Warning)
			}
		default:
			desc = a.Tr("安装独立后台提权服务后，开启 TUN 模式与日常启动无需每次弹出 UAC", "Install the background Core Service to run TUN mode without repeated UAC prompts")
			badge = func() {
				components.TagChip(p, ts, a.Tr("未安装", "Not Installed"))
			}
		}

		busy := live(a, func() bool { return a.ServiceBusy })
		install := a.Act(a.InstallCoreService)
		uninstall := func() {
			components.ActionButton(p, ts, icons.Trash, a.Tr("卸载服务", "Uninstall")).Key("svc-uninstall").Disabled(busy).OnClick(a.Act(a.UninstallCoreService))
		}
		components.SettingItem(p, ts,
			a.Tr("提权服务", "Core Service"),
			desc,
			badge,
			func() {
				switch svc.State {
				case model.ServiceRunning:
					if svc.UpdateAvailable {
						components.ActionButton(p, ts, icons.Refresh, a.Tr("更新服务", "Update Service")).Key("svc-update").Disabled(busy).OnClick(install)
					} else {
						components.ActionButton(p, ts, icons.Refresh, a.Tr("重装服务", "Reinstall")).Key("svc-reinstall").Disabled(busy).OnClick(install)
					}
					uninstall()
				case model.ServiceStopped:
					components.ActionButton(p, ts, icons.Play, a.Tr("启动服务", "Start Service")).Key("svc-start").Disabled(busy).OnClick(a.Act(a.StartCoreService))
					uninstall()
				case model.ServiceOutdated:
					components.PrimaryActionButton(p, ts, icons.Refresh, a.Tr("更新服务", "Update Service")).Key("svc-update").Disabled(busy).OnClick(install)
					uninstall()
				default:
					components.ActionButton(p, ts, icons.Shield, a.Tr("安装服务", "Install Service")).Key("svc-install").Disabled(busy).OnClick(install)
				}
			},
		)
	})
}

type geoSummary struct {
	ready int
	total int
}

func settingsGeoSection(a *app.App, sst *SettingsState, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts,
		a.Tr("GeoIP 与规则数据库", "GeoIP & GeoData"),
		func() {
			components.SettingItem(p, ts,
				a.Tr("本地数据库", "Local Databases"),
				"",
				func() {
					ui.DynamicOn(live(a, func() geoSummary {
						ready := 0
						for _, f := range a.GeoFiles {
							if f.Exists {
								ready++
							}
						}
						return geoSummary{ready: ready, total: len(a.GeoFiles)}
					}), func(g geoSummary) {
						if g.ready > 0 {
							ui.Text(fmt.Sprintf("%d/%d %s", g.ready, g.total, a.Tr("就绪", "Ready"))).Style(
								s.FontSize(ts.SM),
								s.Font(theme.MonoFont()),
								s.FontFeatures("tnum"),
								s.TextColor(p.ForegroundSubtle),
								s.SingleLine(true),
							)
							return
						}
						components.StatusChip(ts, a.Tr("未下载", "Missing"), p.WarningSurface, p.WarningSurfaceForeground, p.Warning)
					})
				},
				func() {
					components.IconActionButton(p, icons.Refresh, a.Tr("刷新状态", "Refresh Status")).OnClick(a.Act(a.RefreshGeoStatus))
					components.ActionButton(p, ts, icons.Refresh, live(a, func() string {
						if a.UpdatingGeo {
							return a.Tr("更新中...", "Updating...")
						}
						return a.Tr("立即更新 GeoIP", "Update GeoIP")
					})).Key("btn-update-geo").Disabled(live(a, func() bool { return a.UpdatingGeo })).OnClick(a.Act(a.StartGeoUpdate))
				},
			)

			ui.Show(live(a, func() bool { return a.GeoStatus != "" }), func() {
				ui.Box().Style(s.Width(s.Fill), s.Padding(0, 16, 10, 16)).Children(func() {
					ui.Text(live(a, func() string { return a.GeoStatus })).Style(s.FontSize(ts.SM), s.TextColor(p.IconBlue))
				})
			})

			ui.Show(live(a, func() bool { return len(a.GeoFiles) > 0 }), func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 6, 0)).Children(func() {
					ui.For(live(a, func() []model.GeoFileStatus { return a.GeoFiles }), func(f model.GeoFileStatus) string { return f.Name }, func(f model.GeoFileStatus) {
						geoFileRow(a, p, ts, f)
					})
				})
			})

			components.SettingDivider(p)

			gDirDirty := live(a, func() bool { return geoDirDirty(a, sst.GeoDataDir.Get()) })
			applyGeoDir := func() {
				raw := sst.GeoDataDir.Peek()
				if !geoDirDirty(a, raw) {
					return
				}
				cleaned := strings.TrimSpace(raw)
				sst.GeoDataDir.Set(cleaned)
				a.ApplyGeoDataDir(cleaned)
			}
			components.SettingBlock(p, ts,
				a.Tr("Geo 数据目录", "GeoData Directory"),
				a.Tr("留空使用默认配置目录，修改后仍兼容读取默认目录中的已有文件", "Blank uses the default data directory while staying compatible with existing files"),
				func() { unsavedHint(a, p, ts, "unsaved-geo-dir", gDirDirty) },
				func() {
					components.ActionButton(p, ts, icons.Folder, a.Tr("打开 Geo 目录", "Open Geo Folder")).OnClick(func() {
						app.OpenFolderInOS(core.EffectiveGeoDataDir(a.SettingsData, a.PM.DataDir()))
					})
				},
				func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						components.TextField(sst.GeoDataDir, core.GeoDataDir(a.PM.DataDir()), a.Act(applyGeoDir)).
							Key("set-geo-dir").Style(s.Grow(1), s.Height(32))
						components.ActionButton(p, ts, icons.Folder, a.Tr("选目录", "Folder")).Style(s.Height(32)).OnClick(func() {
							go pickGeoDataDir(a)
						})
						components.EmphasizedActionButton(p, ts, icons.Check, a.Tr("应用", "Apply"), gDirDirty).Key("apply-geo-dir").
							Style(s.Height(32)).
							Disabled(func() bool { return !gDirDirty() }).
							OnClick(a.Act(applyGeoDir))
						ui.Show(live(a, func() bool {
							return strings.TrimSpace(sst.GeoDataDir.Get()) != "" || strings.TrimSpace(a.SettingsData.GeoDataDir) != ""
						}), func() {
							components.ActionButton(p, ts, nil, a.Tr("恢复默认", "Default")).Key("reset-geo-dir").Style(s.Height(32)).OnClick(a.Act(func() {
								sst.GeoDataDir.Set("")
								if geoDirDirty(a, "") {
									a.ApplyGeoDataDir("")
								}
							}))
						})
					})
				},
			)

			components.SettingToggleItem(a, p, ts, "set-geo-dat",
				a.Tr("启用 Geodata 模式 (.dat)", "Use Geodata (.dat) mode"),
				a.Tr("使用 .dat 替代 MMDB 兼容更多规则集", "Use .dat files for broader ruleset support"),
				&a.SettingsData.GeoDataMode, nil, func() { a.ApplySettings(true) })

			components.SettingToggleItem(a, p, ts, "set-geo-auto",
				a.Tr("自动更新 Geo 数据库 (24h)", "Auto-update Geo databases (24h)"),
				a.Tr("每 24 小时后台自动刷新规则库", "Auto-refresh Geo databases every 24h"),
				&a.SettingsData.GeoAutoUpdate, nil, func() { a.ApplySettings(true) })
		},
	)
}

func geoFileRow(a *app.App, p theme.Palette, ts theme.TypeScale, f model.GeoFileStatus) {
	dotColor := p.ForegroundSubtlest
	if f.Exists {
		dotColor = p.Success
	}
	meta := s.Of(s.FontSize(ts.SM), s.SingleLine(true))
	ui.Row().Key("geo-file-"+f.Name).Style(
		s.Width(s.Fill),
		s.Padding(6, 16),
		s.Gap(12),
	).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.NoShrink(true), s.Radius(theme.RadiusFull), s.Background(dotColor))
		ui.Text(f.Name).Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
		ui.Row().Style(s.Width(80), s.NoShrink(true), s.Justify(s.End)).Children(func() {
			if f.Exists {
				ui.Text(components.FormatBytes(f.Size)).Style(meta, s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle))
			}
		})
		ui.Row().Style(s.Width(84), s.NoShrink(true), s.Justify(s.End)).Children(func() {
			if f.Exists {
				ui.Text(live(a, func() string { return components.FormatRelativeTime(f.UpdatedAt, a.SettingsData.Language) })).
					Style(meta, s.TextColor(p.ForegroundSubtlest))
			} else {
				ui.Text(a.Tr("未下载", "Not found")).Style(meta, s.TextColor(p.ForegroundSubtlest))
			}
		})
	})
}

func settingsAppearanceSection(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts,
		a.Tr("外观与桌面行为", "Appearance & Behavior"),
		func() {
			components.SettingItem(p, ts,
				a.Tr("主题模式", "Theme Mode"),
				"",
				nil,
				func() {
					components.SegmentedValue(a, p, ts, func() model.ThemeMode { return a.SettingsData.ThemeMode }, []components.SegmentOption[model.ThemeMode]{
						{Value: model.ThemeSystem, Label: a.Tr("跟随系统", "System")},
						{Value: model.ThemeLight, Label: a.Tr("浅色", "Light")},
						{Value: model.ThemeDark, Label: a.Tr("深色", "Dark")},
					}, a.SetThemeMode).Key("set-theme-seg")
				},
			)

			components.SettingItem(p, ts,
				a.Tr("界面字号", "UI Font Size"),
				a.Tr("调整界面全局文字缩放比例（12–16 px）", "Adjust overall UI text size (12–16 px)"),
				nil,
				func() {
					ui.Row().Style(s.Width(44), s.NoShrink(true), s.Justify(s.End)).Children(func() {
						ui.Text(live(a, func() string { return fmt.Sprintf("%.0f px", a.SettingsData.UIFontSize) })).Style(
							s.FontSize(ts.SM),
							s.Font(theme.MonoFont()),
							s.FontFeatures("tnum"),
							s.TextColor(p.ForegroundSubtle),
							s.SingleLine(true),
						)
					})
					size := components.Mirror(a, func() float64 { return float64(a.SettingsData.UIFontSize) })
					ui.Slider(size, 12, 16).OnChange(a.Act(func() {
						a.SettingsData.UIFontSize = float32(size.Peek())
						_ = a.PM.SaveSettings(a.SettingsData)
					})).Step(1).Key("set-font-size").Style(s.Width(150))
				},
			)

			components.SettingItem(p, ts,
				a.Tr("界面语言", "Language"),
				a.Tr("切换主窗口与系统托盘菜单的显示语言", "Switch display language for the window and tray menu"),
				nil,
				func() {
					components.SegmentedValue(a, p, ts, func() model.LanguageMode { return a.SettingsData.Language }, []components.SegmentOption[model.LanguageMode]{
						{Value: model.LangZH, Label: "简体中文"},
						{Value: model.LangEN, Label: "English"},
					}, func(lang model.LanguageMode) {
						a.SettingsData.Language = lang
						if lang == model.LangEN {
							mygo.App.SetLocale("en")
						} else {
							mygo.App.SetLocale("zh-Hans")
						}
						_ = a.PM.SaveSettings(a.SettingsData)
						a.RefreshTray()
					}).Key("set-lang-seg")
				},
			)

			components.SettingItem(p, ts,
				a.Tr("关闭主窗口时", "On Window Close"),
				"",
				nil,
				func() {
					components.SegmentedValue(a, p, ts, func() model.CloseAction { return a.SettingsData.CloseAction }, []components.SegmentOption[model.CloseAction]{
						{Value: model.CloseToTray, Label: a.Tr("最小化到托盘", "Hide to Tray")},
						{Value: model.CloseQuit, Label: a.Tr("直接退出", "Quit App")},
					}, func(action model.CloseAction) {
						a.SettingsData.CloseAction = action
						_ = a.PM.SaveSettings(a.SettingsData)
					}).Key("set-close-seg")
				},
			)

			components.SettingToggleItem(a, p, ts, "set-login",
				a.Tr("开机自启动", "Launch at Login"),
				"",
				&a.SettingsData.LaunchAtLogin, nil, func() {
					a.SetLaunchAtLogin(a.SettingsData.LaunchAtLogin)
				})

			components.SettingToggleItem(a, p, ts, "set-silent",
				a.Tr("静默启动 (隐藏到托盘)", "Silent Start (start in tray)"),
				a.Tr("启动时不弹出主窗口，驻留托盘运行", "Start minimized in the system tray"),
				&a.SettingsData.SilentStart, nil, func() { _ = a.PM.SaveSettings(a.SettingsData) })
		},
	)
}

func settingsUpdatesSection(a *app.App, p theme.Palette, ts theme.TypeScale) {
	appVer := strings.TrimSpace(mygo.App.Version())
	verChip := "dev"
	if appVer != "" {
		verChip = "v" + strings.TrimPrefix(appVer, "v")
	}
	availVer := live(a, func() string { return strings.TrimPrefix(strings.TrimSpace(a.AppUpdate.AvailableVersion), "v") })
	hasUpdate := live(a, func() bool { return availVer() != "" })

	components.SettingsGroup(p, ts,
		a.Tr("应用更新", "Software Updates"),
		func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(11, 16), s.Gap(16)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Text(a.Tr("当前版本", "Current Version")).Style(
							s.FontSize(ts.Caption),
							s.FontWeight(s.Medium),
							s.TextColor(p.Foreground),
							s.SingleLine(true),
						)
						ui.DynamicOn(availVer, func(v string) {
							if v != "" {
								components.StatusChip(ts, fmt.Sprintf(a.Tr("发现新版本 v%s", "Update v%s"), v), p.ProgressSurface, p.ProgressSurfaceForeground, p.IconBlue)
								return
							}
							ui.Text(verChip).Style(
								s.FontSize(ts.SM),
								s.Font(theme.MonoFont()),
								s.TextColor(p.ForegroundSubtle),
								s.SingleLine(true),
							)
						})
					})
					ui.Show(live(a, func() bool { return !a.AppUpdate.LastCheck.IsZero() }), func() {
						ui.Text(live(a, func() string {
							return a.Tr("上次检查：", "Last checked: ") + components.FormatRelativeTime(a.AppUpdate.LastCheck, a.SettingsData.Language)
						})).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
					})
				})
				components.EmphasizedActionButton(p, ts, icons.Refresh, live(a, func() string {
					if availVer() != "" {
						return a.Tr("立即更新", "Update Now")
					}
					return a.Tr("检查更新", "Check for Updates")
				}), hasUpdate).OnClick(a.Act(a.CheckAppUpdates))
			})

			ui.Show(live(a, func() bool { return !a.AppUpdate.Supported }), func() {
				ui.Row().Style(s.Width(s.Fill), s.Padding(0, 16, 12, 16), s.Gap(8)).Children(func() {
					ui.Icon(icons.Alert).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
					ui.Text(a.Tr("当前为开发构建或只读安装目录，不支持原地自动更新；点击「检查更新」可查看说明。", "Development builds or read-only installs do not support in-place OTA updates.")).
						Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.Grow(1))
				})
			})

			components.SettingDivider(p)

			components.SettingToggleItem(a, p, ts, "set-ota-auto-check",
				a.Tr("自动检查更新 (24h)", "Check automatically (24h)"),
				"",
				&a.AppUpdate.AutomaticChecks, nil, func() { a.SetUpdateAutomaticChecks(a.AppUpdate.AutomaticChecks) })

			components.SettingToggleItem(a, p, ts, "set-ota-auto-dl",
				a.Tr("自动下载并安装更新", "Download & install automatically"),
				a.Tr("检测到新版本后在后台静默准备更新包", "Automatically prepare updates in the background when available"),
				&a.AppUpdate.AutomaticDownloads, nil, func() { a.SetUpdateAutomaticDownloads(a.AppUpdate.AutomaticDownloads) })

			components.SettingToggleItem(a, p, ts, "set-ota-beta",
				a.Tr("接收预发布版 (Beta)", "Include pre-releases (Beta)"),
				a.Tr("抢先体验测试版新功能，稳定性可能低于正式版本", "Opt into preview builds ahead of stable releases"),
				&a.SettingsData.UpdatePrereleases, nil, func() { a.SetUpdatePrereleases(a.SettingsData.UpdatePrereleases) })
		},
	)
}

func settingsDataSection(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts,
		a.Tr("数据目录与诊断", "Data & Diagnostics"),
		func() {
			pathRow := func(label, path string, actionIcon *ui.SVG, actionLabel string, onClick func()) {
				ui.Row().Style(s.Width(s.Fill), s.Padding(11, 16), s.Gap(16)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(label).Style(s.FontSize(ts.Caption), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
						ui.Text(path).Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
					})
					components.ActionButton(p, ts, actionIcon, actionLabel).Style(s.NoShrink(true)).OnClick(onClick)
				})
			}

			pathRow(
				a.Tr("配置数据目录", "Data Directory"),
				a.PM.DataDir(),
				icons.Folder,
				a.Tr("打开数据目录", "Open Data Folder"),
				func() { app.OpenFolderInOS(a.PM.DataDir()) },
			)
			pathRow(
				a.Tr("运行时配置文件", "Runtime Config"),
				a.PM.RuntimeConfigPath(),
				icons.Code,
				a.Tr("预览编译配置", "Inspect Runtime Config"),
				a.Act(a.OpenRuntimePreview),
			)
			if a.LogStore != nil {
				pathRow(
					a.Tr("日志文件 (磁盘滚动)", "Log File (Disk Rotating)"),
					a.LogStore.Path(),
					icons.Logs,
					a.Tr("打开日志目录", "Open Logs Folder"),
					func() { app.OpenFolderInOS(a.LogStore.Dir()) },
				)
			}
		},
	)
}

func commitCoreSettings(a *app.App, sst *SettingsState) {
	rawMixed, rawAPI, rawSecret := sst.MixedPort.Peek(), sst.APIPort.Peek(), sst.APISecret.Peek()
	if a.ApplyingInbound || !corePortsDirty(a, rawMixed, rawAPI, rawSecret) {
		return
	}
	mixedPort, err := strconv.Atoi(strings.TrimSpace(rawMixed))
	if err != nil || mixedPort < 1 || mixedPort > 65535 {
		a.Notify(a.Tr("Mixed 端口须为 1–65535 的整数", "Mixed port must be an integer between 1 and 65535"))
		return
	}
	apiPort, err := strconv.Atoi(strings.TrimSpace(rawAPI))
	if err != nil || apiPort < 1 || apiPort > 65535 {
		a.Notify(a.Tr("Clash API 端口须为 1–65535 的整数", "Clash API port must be an integer between 1 and 65535"))
		return
	}
	secret := strings.TrimSpace(rawSecret)

	prev := a.PM.Settings()
	mixedChanged := mixedPort != prev.MixedPort
	apiChanged := apiPort != prev.ClashAPIPort || secret != strings.TrimSpace(prev.ClashAPISecret)

	if mixedChanged && !apiChanged {
		sst.MixedPort.Set(strconv.Itoa(mixedPort))
		a.SettingsData.MixedPort = mixedPort
		a.ApplyInbound("mixed-port")
		sst.applyingMixedPort = a.ApplyingInbound
		return
	}

	if err := a.PM.UpdateSettings(func(s *model.AppSettings) {
		s.MixedPort = mixedPort
		s.ClashAPIPort = apiPort
		s.ClashAPISecret = secret
	}); err != nil {
		a.Notify(err.Error())
		return
	}
	sst.MixedPort.Set(strconv.Itoa(mixedPort))
	sst.APIPort.Set(strconv.Itoa(apiPort))
	sst.APISecret.Set(secret)
	a.SettingsData.MixedPort = mixedPort
	a.SettingsData.ClashAPIPort = apiPort
	a.SettingsData.ClashAPISecret = secret
	a.Notify(a.Tr("端口与核心设置已保存", "Core port & API settings saved"))
	if a.SettingsData.SystemProxyEnabled && mixedChanged {
		go a.SetSystemProxy(true)
	}
	if a.CoreInfo.Status == model.CoreRunning {
		go a.RestartCore()
	}
}

func commitTUNSettings(a *app.App, sst *SettingsState) {
	rawIface, rawMTU := sst.TUNInterface.Peek(), sst.TUNMTU.Peek()
	if !tunSettingsDirty(a, rawIface, rawMTU) {
		return
	}
	mtu, err := strconv.Atoi(strings.TrimSpace(rawMTU))
	if err != nil || mtu < 576 || mtu > 65535 {
		a.Notify(a.Tr("TUN MTU 须为 576–65535 的整数", "TUN MTU must be an integer between 576 and 65535"))
		return
	}
	iface := strings.TrimSpace(rawIface)
	if iface == "" {
		iface = model.DefaultTUNInterfaceName
	}
	if err := a.PM.UpdateSettings(func(s *model.AppSettings) {
		s.TUNInterfaceName = iface
		s.TUNMTU = mtu
	}); err != nil {
		a.Notify(err.Error())
		return
	}
	sst.TUNInterface.Set(iface)
	sst.TUNMTU.Set(strconv.Itoa(mtu))
	a.SettingsData.TUNInterfaceName = iface
	a.SettingsData.TUNMTU = mtu
	a.Notify(a.Tr("TUN 设置已保存", "TUN settings saved"))
	if a.SettingsData.TUNEnabled && a.CoreInfo.Status == model.CoreRunning {
		go a.RestartCore()
	}
}

type boolOverride uint8

const (
	boolOverrideDefault boolOverride = iota
	boolOverrideOn
	boolOverrideOff
)

func pickCorePath(a *app.App, dir bool) {
	opts := mygo.OpenDialogOptions{
		Parent: a.Window(),
		Title:  a.Tr("选择 Mihomo 可执行文件", "Select Mihomo executable"),
	}
	notifyMsg := a.Tr("已更新核心路径", "Core path updated")
	if dir {
		opts.Title = a.Tr("选择 Mihomo 核心存放目录", "Select Mihomo core directory")
		opts.Directory = true
		opts.CreateDirectories = true
		notifyMsg = a.Tr("已更新核心目录", "Core directory updated")
	}
	paths, err := mygo.Dialog.Open(opts)
	if err != nil || len(paths) == 0 {
		return
	}
	a.UpdateUI(func() {
		a.SaveCorePath(paths[0], notifyMsg)
	})
}

func pickGeoDataDir(a *app.App) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:            a.Window(),
		Title:             a.Tr("选择 GeoIP / GeoData 存放目录", "Select GeoIP / GeoData directory"),
		Directory:         true,
		CreateDirectories: true,
	})
	if err != nil || len(paths) == 0 {
		return
	}
	a.UpdateUI(func() {
		a.ApplyGeoDataDir(paths[0])
	})
}
