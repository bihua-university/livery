package pages

import (
	"fmt"
	"reflect"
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
	"github.com/bihua-university/livery/internal/sysproxy"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// Settings renders core, network, appearance, updates, and data directory settings
// in a centered, hairline-divided layout optimized for scannability.
func Settings(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.ScrollView().Key("settings-scroll").TrackScroll(a.SettingsScroll).Style(s.Grow(1), s.Padding(16, 20, 28, 20)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(840), s.Gap(16)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					ui.Text(a.Tr("设置", "Settings")).Style(s.FontSize(ts.SettingsTitle), s.FontWeight(s.Semibold), s.TextColor(p.Foreground))
					ui.Text(a.Tr("管理代理核心、系统网络接管、规则数据库与桌面偏好", "Manage proxy core, system networking, rule databases, and desktop preferences")).
						Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
				})

				// The sections about the core are made for the core chosen, and anew as it changes.
				ui.DynamicOn(live(a, func() model.CoreType { return model.NormalizeCoreType(a.SettingsData.CoreType) }), func(coreType model.CoreType) {
					ui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
						settingsCoreSection(a, p, ts, coreType)
						if coreType == model.CoreMihomo {
							settingsMihomoSection(a, p, ts)
						}
						settingsNetworkSection(a, p, ts)
						settingsGeoSection(a, p, ts, coreType)
					})
				})
				settingsAppearanceSection(a, p, ts)
				settingsUpdatesSection(a, p, ts)
				settingsDataSection(a, p, ts)
			})
		})
	})
}

// fieldCaption is the look of the caption above a field in a settings grid.
func fieldCaption(p theme.Palette, ts theme.TypeScale) s.Attr {
	return s.Of(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
}

// grid is the look of a settings grid of n equal columns.
func grid(n int, gap float32) s.Attr {
	return s.Of(s.Columns(s.Repeat(n, s.Fr(1))), s.Gap(gap))
}

func settingsCoreSection(a *app.App, p theme.Palette, ts theme.TypeScale, coreType model.CoreType) {
	coreName := model.CoreDisplayName(coreType)

	components.SettingsGroup(p, ts, icons.Zap,
		coreName+a.Tr(" 核心", " Core"),
		a.Tr("配置底层代理内核、监听端口与节点测速行为", "Configure the proxy core binary, inbound ports, and latency testing"),
		func() {
			components.LiveStatusChip(ts, live(a, func() components.ChipLook {
				if a.CoreInfo.Found {
					return components.ChipLook{Label: "v" + strings.TrimSpace(a.CoreInfo.Version), Bg: p.SuccessSurface, Fg: p.SuccessSurfaceForeground, Dot: p.Success}
				}
				return components.ChipLook{Label: a.Tr("未找到", "Not Found"), Bg: p.WarningSurface, Fg: p.WarningSurfaceForeground, Dot: p.Warning}
			}))
		},
		func() {
			components.SettingItem(p, ts,
				a.Tr("核心引擎", "Core Engine"),
				a.Tr("切换底层代理内核，核心运行时将自动重启生效", "Switch the underlying proxy engine; restarts automatically if running"),
				nil,
				func() {
					components.SegmentedValue(a, p, ts, func() model.CoreType { return coreType }, []components.SegmentOption[model.CoreType]{
						{Value: model.CoreMihomo, Label: "Mihomo"},
						{Value: model.CoreSingBox, Label: "sing-box"},
					}, a.SwitchCoreType).Key("set-core-type-seg")
				},
			)

			components.SettingDivider(p)

			pathPtr := &a.SettingsData.MihomoPath
			if coreType == model.CoreSingBox {
				pathPtr = &a.SettingsData.CorePath
			}
			components.SettingBlock(p, ts,
				fmt.Sprintf(a.Tr("%s 核心路径", "%s Binary Path"), coreName),
				a.Tr("留空自动探测默认 bin/ 目录或系统 PATH；点击下载将保存至此处", "Leave blank to auto-detect in default bin/ or PATH; downloads save here"),
				nil,
				func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						components.TextField(a, pathPtr, "", func() {
							a.ApplySettings(false)
							a.CoreInfo = a.CM.RefreshBinaryInfo(*pathPtr)
						}).Placeholder(live(a, func() string {
							if a.CoreInfo.BinaryPath != "" {
								return a.CoreInfo.BinaryPath
							}
							return a.Tr("自动探测默认 bin/ 目录或系统 PATH", "Auto-detect default bin/ or PATH")
						})).Key("set-core-path-" + string(coreType)).Style(s.Grow(1))
						components.ActionButton(p, ts, icons.Profiles, a.Tr("选文件", "File")).OnClick(func() {
							go pickCorePath(a, false)
						})
						components.ActionButton(p, ts, icons.Folder, a.Tr("选目录", "Folder")).OnClick(func() {
							go pickCorePath(a, true)
						})
						components.ActionButton(p, ts, icons.Download, a.Tr("下载最新版", "Install Latest")).
							Disabled(live(a, func() bool { return a.InstallingCore })).
							OnClick(a.Act(a.StartInstallCore))
					})
					ui.Show(live(a, func() bool { return a.InstallStatus != "" }), func() {
						ui.Text(live(a, func() string { return a.InstallStatus })).Style(s.FontSize(ts.XS), s.TextColor(p.IconBlue))
					})
				},
			)

			components.SettingDivider(p)

			components.SettingSubheader(p, ts, a.Tr("监听端口与控制接口", "Ports & Controller"), func() {
				components.PrimaryActionButton(p, ts, icons.Check, a.Tr("应用端口与核心设置", "Apply Core Settings")).
					Disabled(live(a, func() bool { return a.ApplyingInbound })).
					OnClick(a.Act(func() { commitNumericSettings(a) }))
			})

			components.SettingBlock(p, ts, "", "", nil, func() {
				commit := func() { commitNumericSettings(a) }
				ui.Box().Style(grid(3, 10)).Children(func() {
					components.LabeledInput(a, p, ts, "set-mixed-port", a.Tr("Mixed 入站端口 (HTTP/SOCKS5)", "Mixed Inbound Port"), "7890", &a.MixedPortDraft, commit).
						Disabled(live(a, func() bool { return a.ApplyingInbound }))
					components.LabeledInput(a, p, ts, "set-api-port", a.Tr("Clash API 端口", "Clash API Port"), "9090", &a.APIPortDraft, commit)
					components.LabeledInput(a, p, ts, "set-api-secret", "Clash API Secret", a.Tr("可选，留空不鉴权", "Optional"), &a.SettingsData.ClashAPISecret, func() {
						a.ApplySettings(true)
					})
				})

				ui.Box().Style(grid(2, 10)).Children(func() {
					components.SettingToggleTile(a, p, ts, "set-allow-lan",
						a.Tr("允许局域网连接 (0.0.0.0)", "Allow LAN (0.0.0.0)"),
						a.Tr("允许局域网内其他设备通过本机代理端口连接", "Allow LAN devices to use your mixed port"),
						&a.SettingsData.AllowLAN, func() { a.ApplyInbound("allow-lan") }).
						Disabled(live(a, func() bool { return a.ApplyingInbound }))
					components.SettingToggleTile(a, p, ts, "set-autostart",
						a.Tr("启动应用时自动运行核心", "Auto-start core on launch"),
						a.Tr("打开 Livery 后自动启动当前激活配置", "Start active profile automatically on launch"),
						&a.SettingsData.AutoStartCore, func() { a.ApplySettings(false) })
				})
			})

			components.SettingDivider(p)

			components.SettingSubheader(p, ts, a.Tr("测速、日志与切换行为", "Latency, Logging & Switching"), nil)

			components.SettingBlock(p, ts, "", "", nil, func() {
				ui.Box().Style(s.Columns(s.Tracks(s.Fr(2).Min(180), s.Fr(1).Min(110), s.Fr(1).Min(110))), s.Gap(10)).Children(func() {
					ui.Column().Style(s.MinWidth(0), s.Gap(4)).Children(func() {
						ui.Text(a.Tr("延迟测速 URL", "Latency Test URL")).Style(fieldCaption(p, ts))
						components.TextField(a, &a.SettingsData.DelayTestURL, "", func() { a.ApplySettings(false) }).
							Key("set-test-url").Style(s.Width(s.Fill))
					})
					ui.Column().Style(s.MinWidth(0), s.Gap(4)).Children(func() {
						ui.Text(a.Tr("测速超时 (ms)", "Test timeout (ms)")).Style(fieldCaption(p, ts))
						ui.Row().Style(s.Gap(4)).Children(func() {
							save := func() {
								ms, err := strconv.Atoi(strings.TrimSpace(a.DelayTimeoutDraft))
								if err != nil || ms < 1 || ms > 65535 {
									a.Notify(a.Tr("测速超时须为 1–65535 毫秒", "Enter a timeout from 1 to 65535 ms"))
									return
								}
								a.SavePreference(func(s *model.AppSettings) { s.DelayTestTimeoutMs = ms }, nil)
							}
							components.TextField(a, &a.DelayTimeoutDraft, "", save).Key("delay-timeout").Style(s.Grow(1), s.MinWidth(54))
							components.IconActionButton(p, icons.Check, a.Tr("保存测速超时", "Save test timeout")).Key("save-delay-timeout").
								Disabled(live(a, func() bool { return a.SavingPreference })).
								OnClick(a.Act(save))
						})
					})
					components.LabeledSelect(a, p, ts, "set-log-lvl", a.Tr("日志级别", "Log Level"), &a.SettingsData.LogLevel,
						[]string{"trace", "debug", "info", "warn", "error"}, func() { a.ApplySettings(true) })
				})
			})

			components.SettingDivider(p)

			components.SettingToggleItem(a, p, ts, "set-close-connections-on-switch",
				a.Tr("切换节点成功后断开所有活动连接", "Close all active connections after switching nodes"),
				a.Tr("切换节点后主动中断旧连接，让正在进行的流量立即切到新节点", "Interrupt existing connections on node switch so traffic immediately uses the new node"),
				&a.SettingsData.CloseConnectionsOnSwitch, nil, func() { a.ApplySettings(false) })

			if coreType == model.CoreMihomo {
				settingsDNSMode(a, p, ts)
			}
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
		components.SettingDivider(p)
		components.SettingItem(p, ts,
			a.Tr("DNS 增强模式", "DNS enhanced mode"),
			a.Tr("fake-ip 响应更快；redir-host 返回真实 IP；跟随配置保留订阅原设置", "fake-ip resolves faster; redir-host returns real IPs; Use profile keeps subscription defaults"),
			func() { components.TagChip(p, ts, prof.name) },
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

func settingsMihomoSection(a *app.App, p theme.Palette, ts theme.TypeScale) {
	useProfileLabel := a.Tr("跟随配置", "Use profile")
	boolOpts := []components.SegmentOption[boolOverride]{
		{Value: boolOverrideDefault, Label: useProfileLabel},
		{Value: boolOverrideOn, Label: a.Tr("开启", "On")},
		{Value: boolOverrideOff, Label: a.Tr("关闭", "Off")},
	}
	busy := live(a, func() bool { return a.SavingPreference || a.IsCoreBusy() })
	boolItem := func(key, title, desc string, value func() *bool, set func(*model.AppSettings, *bool)) {
		cur := func() boolOverride {
			switch v := value(); {
			case v == nil:
				return boolOverrideDefault
			case *v:
				return boolOverrideOn
			}
			return boolOverrideOff
		}
		components.SettingItem(p, ts, title, desc, nil, func() {
			components.SegmentedValue(a, p, ts, cur, boolOpts, func(choice boolOverride) {
				var override *bool
				if choice != boolOverrideDefault {
					on := choice == boolOverrideOn
					override = &on
				}
				a.SavePreference(func(s *model.AppSettings) { set(s, override) }, a.ApplyProfileChanges)
			}).Key(key).Disabled(busy)
		})
	}

	components.SettingsGroup(p, ts, icons.Sliders,
		a.Tr("Mihomo 进阶选项与 DNS 缓存", "Mihomo Options & DNS Cache"),
		a.Tr("覆写内核运行参数并管理本地 DNS 与 Fake-IP 缓存", "Override Mihomo runtime behavior and manage local DNS / Fake-IP caches"),
		nil,
		func() {
			boolItem("set-tcp-concurrent",
				a.Tr("TCP 并发连接", "Concurrent TCP connections"),
				a.Tr("并发连接同一域名解析出的多个 IP，加快建连速度", "Dial multiple resolved IPs concurrently for faster connection setup"),
				func() *bool { return a.SettingsData.TCPConcurrent }, func(s *model.AppSettings, v *bool) { s.TCPConcurrent = v })

			components.SettingDivider(p)

			boolItem("set-ipv6",
				"IPv6",
				a.Tr("允许内核处理 IPv6 流量与解析；纯 IPv4 环境建议关闭", "Allow IPv6 routing and AAAA lookups; turn off on IPv4-only networks"),
				func() *bool { return a.SettingsData.IPv6 }, func(s *model.AppSettings, v *bool) { s.IPv6 = v })

			components.SettingDivider(p)

			components.SettingItem(p, ts,
				a.Tr("Geo 数据加载器", "Geo data loader"),
				a.Tr("低内存模式可显著降低 Mihomo 常驻内存占用", "Low memory mode reduces Mihomo resident RAM usage"),
				nil,
				func() {
					components.SegmentedValue(a, p, ts, func() string { return a.SettingsData.GeoDataLoader }, []components.SegmentOption[string]{
						{Value: "", Label: useProfileLabel},
						{Value: "standard", Label: a.Tr("标准", "Standard")},
						{Value: "memconservative", Label: a.Tr("低内存", "Low memory")},
					}, func(loader string) {
						a.SavePreference(func(s *model.AppSettings) { s.GeoDataLoader = loader }, a.ApplyProfileChanges)
					}).Key("set-geodata-loader").Disabled(busy)
				},
			)

			components.SettingDivider(p)

			components.SettingItem(p, ts,
				a.Tr("扩展脚本执行超时 (ms)", "Extension script timeout (ms)"),
				a.Tr("单次 JavaScript 扩展脚本执行上限（500–30000 毫秒），超时自动中断", "Max time for a single JavaScript extension script run (500–30000 ms) before interruption"),
				nil,
				func() {
					save := func() {
						ms, err := strconv.Atoi(strings.TrimSpace(a.ScriptTimeoutDraft))
						if err != nil || ms < model.MinScriptTimeoutMs || ms > model.MaxScriptTimeoutMs {
							a.Notify(a.Tr("脚本超时须为 500–30000 毫秒", "Enter a script timeout from 500 to 30000 ms"))
							return
						}
						a.SavePreference(func(s *model.AppSettings) { s.ScriptTimeoutMs = ms }, nil)
					}
					components.TextField(a, &a.ScriptTimeoutDraft, "", save).Key("script-timeout").Style(s.Width(92))
					components.IconActionButton(p, icons.Check, a.Tr("保存脚本超时", "Save script timeout")).Key("save-script-timeout").
						Disabled(live(a, func() bool { return a.SavingPreference })).
						OnClick(a.Act(save))
				},
			)

			components.SettingDivider(p)

			components.SettingSubheader(p, ts, a.Tr("DNS 缓存", "DNS Cache"), func() {
				components.ActionButton(p, ts, icons.Refresh, a.Tr("清理缓存", "Clear cache")).Key("dns-cache-flush").
					Disabled(live(a, func() bool { return a.CoreInfo.Status != model.CoreRunning || a.FlushingDNS })).
					OnClick(a.Act(a.FlushDNSCaches))
			})

			components.SettingToggleItem(a, p, ts, "dns-cache-auto",
				a.Tr("切换网络后自动清理 DNS 和 Fake-IP 缓存", "Clear DNS and Fake-IP caches on network changes"),
				a.Tr("检测到 Wi-Fi 或网络切换时自动刷新缓存，避免旧解析失效", "Automatically flush stale DNS and Fake-IP records after network handoffs"),
				&a.SettingsData.FlushDNSOnNetworkChange, nil, func() { a.ApplySettings(false) })
		},
	)
}

func settingsNetworkSection(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts, icons.Shield,
		a.Tr("系统代理与 TUN 接管", "System Proxy & TUN"),
		a.Tr("配置操作系统代理守卫、绕过名单与 TUN 虚拟网卡参数", "Configure OS proxy guard, bypass rules, and TUN virtual interface options"),
		nil,
		func() {
			components.SettingSubheader(p, ts, a.Tr("系统代理", "System Proxy"), nil)

			components.SettingToggleItem(a, p, ts, "set-guard",
				a.Tr("系统代理守卫 (Proxy Guard)", "System Proxy Guard"),
				a.Tr("定期检查并防止系统代理设置被其他程序意外覆盖", "Periodically restore system proxy if altered by another app"),
				&a.SettingsData.ProxyGuard, nil, func() {
					a.ApplySettings(false)
					a.WakeProxyGuard()
				})

			ui.Show(live(a, func() bool { return a.SettingsData.ProxyGuard }), func() {
				components.SettingDivider(p)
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

			components.SettingDivider(p)

			applyBypass := func() {
				a.SettingsData.SystemProxyBypass = sysproxy.NormalizeBypass(a.SettingsData.SystemProxyBypass)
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
				nil,
				func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						components.TextField(a, &a.SettingsData.SystemProxyBypass, "", applyBypass).Key("set-bypass").Style(s.Grow(1))
						components.ActionButton(p, ts, nil, a.Tr("恢复默认", "Reset")).OnClick(a.Act(func() {
							a.SettingsData.SystemProxyBypass = sysproxy.DefaultBypass()
							applyBypass()
						}))
						components.ActionButton(p, ts, icons.Check, a.Tr("应用", "Apply")).OnClick(a.Act(applyBypass))
					})
				},
			)

			components.SettingDivider(p)

			components.SettingSubheader(p, ts, a.Tr("TUN 虚拟网卡", "TUN Virtual Interface"), nil)

			ui.Show(live(a, func() bool { return a.ServiceInfo.State != model.ServiceUnsupported }), func() {
				settingsCoreServiceRow(a, p, ts)
				components.SettingDivider(p)
			})

			applyTUN := func() { a.ApplySettings(a.SettingsData.TUNEnabled) }
			components.SettingBlock(p, ts, "", "", nil, func() {
				ui.Box().Style(grid(3, 10)).Children(func() {
					components.LabeledSelect(a, p, ts, "set-tun-stack", a.Tr("TUN 协议栈", "TUN Stack"), &a.SettingsData.TUNStack, []string{"mixed", "system", "gvisor"}, applyTUN)
					components.LabeledInput(a, p, ts, "set-tun-iface", a.Tr("TUN 网卡名", "TUN Interface"), "sing-tun", &a.SettingsData.TUNInterfaceName, applyTUN)
					components.LabeledInput(a, p, ts, "set-tun-mtu", "TUN MTU", "9000", &a.TUNMTUDraft, func() { commitNumericSettings(a) })
				})

				ui.Box().Style(grid(3, 10)).Children(func() {
					components.SettingToggleTile(a, p, ts, "set-tun-auto",
						"Auto Route",
						a.Tr("自动配置默认路由接管流量", "Auto-configure system routes"),
						&a.SettingsData.TUNAutoRoute, applyTUN)
					components.SettingToggleTile(a, p, ts, "set-tun-strict",
						"Strict Route",
						a.Tr("严格路由防止直连泄露", "Prevent non-TUN traffic leaks"),
						&a.SettingsData.TUNStrictRoute, applyTUN)
					components.SettingToggleTile(a, p, ts, "set-tun-bypass-private",
						a.Tr("绕过私有路由", "Bypass Private Route"),
						a.Tr("直连局域网与 Tailscale 网段", "Keep LAN & Tailscale direct"),
						&a.SettingsData.TUNBypassPrivateRoute, applyTUN)
				})
			})
		},
	)
}

func settingsCoreServiceRow(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.DynamicOn(live(a, func() model.ServiceInfo { return a.ServiceInfo }), func(svc model.ServiceInfo) {
		var desc string
		var chip components.ChipLook
		switch svc.State {
		case model.ServiceRunning:
			if svc.UpdateAvailable {
				desc = fmt.Sprintf(
					a.Tr("服务运行中 (v%s)，随包新版本 v%s 可用；常规使用无需立即更新", "Service running (v%s); bundled update v%s available"),
					svc.Version, svc.BundledVersion,
				)
				chip = components.ChipLook{Label: a.Tr("可更新", "Update"), Bg: p.ProgressSurface, Fg: p.ProgressSurfaceForeground, Dot: p.IconBlue}
			} else {
				verSuffix := ""
				if svc.Version != "" {
					verSuffix = " (v" + svc.Version + ")"
				}
				desc = a.Tr("后台托管代理核心，切换 TUN 模式与冷启动无需重复 UAC 授权", "Manages the proxy core in the background so TUN mode needs no repeated UAC prompts") + verSuffix
				chip = components.ChipLook{Label: a.Tr("运行中", "Running"), Bg: p.SuccessSurface, Fg: p.SuccessSurfaceForeground, Dot: p.Success}
			}
		case model.ServiceStopped:
			desc = a.Tr("提权服务已安装但未运行，启动后可免 UAC 使用 TUN 模式", "Core Service is installed but stopped; start it to use TUN mode without UAC")
			chip = components.ChipLook{Label: a.Tr("已停止", "Stopped"), Bg: p.WarningSurface, Fg: p.WarningSurfaceForeground, Dot: p.Warning}
		case model.ServiceOutdated:
			desc = a.Tr("提权服务协议版本已过旧，请更新服务后继续使用 TUN 模式", "Installed Core Service protocol is outdated; update it to continue using TUN mode")
			chip = components.ChipLook{Label: a.Tr("需更新", "Outdated"), Bg: p.WarningSurface, Fg: p.WarningSurfaceForeground, Dot: p.Warning}
		default:
			desc = a.Tr("安装独立后台提权服务后，开启 TUN 模式与日常启动无需每次弹出 UAC", "Install the background Core Service to run TUN mode without repeated UAC prompts")
			chip = components.ChipLook{Label: a.Tr("未安装", "Not Installed"), Bg: p.Tag, Fg: p.ForegroundSubtle, Dot: p.ForegroundSubtlest}
		}

		busy := live(a, func() bool { return a.ServiceBusy })
		install := a.Act(a.InstallCoreService)
		uninstall := func() {
			components.ActionButton(p, ts, icons.Trash, a.Tr("卸载服务", "Uninstall")).Key("svc-uninstall").Disabled(busy).OnClick(a.Act(a.UninstallCoreService))
		}
		components.SettingItem(p, ts,
			a.Tr("提权服务", "Core Service"),
			desc,
			func() {
				components.StatusChip(ts, chip.Label, chip.Bg, chip.Fg, chip.Dot)
			},
			func() {
				switch svc.State {
				case model.ServiceRunning:
					if svc.UpdateAvailable {
						components.PrimaryActionButton(p, ts, icons.Refresh, a.Tr("更新服务", "Update Service")).Key("svc-update").Disabled(busy).OnClick(install)
					} else {
						components.ActionButton(p, ts, icons.Refresh, a.Tr("重装服务", "Reinstall")).Key("svc-reinstall").Disabled(busy).OnClick(install)
					}
					uninstall()
				case model.ServiceStopped:
					components.PrimaryActionButton(p, ts, icons.Play, a.Tr("启动服务", "Start Service")).Key("svc-start").Disabled(busy).OnClick(a.Act(a.StartCoreService))
					uninstall()
				case model.ServiceOutdated:
					components.PrimaryActionButton(p, ts, icons.Refresh, a.Tr("更新服务", "Update Service")).Key("svc-update").Disabled(busy).OnClick(install)
					uninstall()
				default:
					components.PrimaryActionButton(p, ts, icons.Shield, a.Tr("安装服务", "Install Service")).Key("svc-install").Disabled(busy).OnClick(install)
				}
			},
		)
	})
}

func settingsGeoSection(a *app.App, p theme.Palette, ts theme.TypeScale, coreType model.CoreType) {
	components.SettingsGroup(p, ts, icons.Proxies,
		a.Tr("GeoIP 与规则数据库", "GeoIP & GeoData"),
		a.Tr("管理按国家/地区与域名集合进行分流匹配的本地数据库", "Manage local databases used for region and domain-set routing rules"),
		func() {
			components.LiveStatusChip(ts, live(a, func() components.ChipLook {
				ready := 0
				for _, f := range a.GeoFiles {
					if f.Exists {
						ready++
					}
				}
				if ready > 0 {
					return components.ChipLook{Label: fmt.Sprintf("%d/%d %s", ready, len(a.GeoFiles), a.Tr("就绪", "Ready")), Bg: p.SuccessSurface, Fg: p.SuccessSurfaceForeground, Dot: p.Success}
				}
				return components.ChipLook{Label: a.Tr("未下载", "Missing"), Bg: p.WarningSurface, Fg: p.WarningSurfaceForeground, Dot: p.Warning}
			}))
			components.PrimaryActionButton(p, ts, icons.Refresh, live(a, func() string {
				if a.UpdatingGeo {
					return a.Tr("更新中...", "Updating...")
				}
				return a.Tr("立即更新 GeoIP", "Update GeoIP")
			})).Disabled(live(a, func() bool { return a.UpdatingGeo })).OnClick(a.Act(a.StartGeoUpdate))
		},
		func() {
			ui.Show(live(a, func() bool { return len(a.GeoFiles) > 0 || a.GeoStatus != "" }), func() {
				components.SettingBlock(p, ts, "", "", nil, func() {
					ui.Show(live(a, func() bool { return a.GeoStatus != "" }), func() {
						ui.Text(live(a, func() string { return a.GeoStatus })).Style(s.FontSize(ts.XS), s.TextColor(p.IconBlue))
					})
					ui.Box().Style(grid(2, 8)).Children(func() {
						ui.For(live(a, func() []model.GeoFileStatus { return a.GeoFiles }), func(f model.GeoFileStatus) string { return f.Name }, func(f model.GeoFileStatus) {
							geoFileRow(a, p, ts, f)
						})
					})
				})
				components.SettingDivider(p)
			})

			components.SettingBlock(p, ts,
				a.Tr("Geo 数据目录", "GeoData Directory"),
				a.Tr("留空使用默认配置目录，修改后仍兼容读取默认目录中的已有文件", "Blank uses the default data directory while staying compatible with existing files"),
				func() {
					components.ActionButton(p, ts, icons.Folder, a.Tr("打开 Geo 目录", "Open Geo Folder")).OnClick(func() {
						app.OpenFolderInOS(core.EffectiveGeoDataDir(a.SettingsData, a.PM.DataDir()))
					})
					components.IconActionButton(p, icons.Refresh, a.Tr("刷新状态", "Refresh Status")).OnClick(a.Act(a.RefreshGeoStatus))
				},
				func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						components.TextField(a, &a.SettingsData.GeoDataDir, core.GeoDataDir(coreType, a.PM.DataDir()), a.ApplyGeoDataDir).
							Key("set-geo-dir").Style(s.Grow(1))
						components.ActionButton(p, ts, icons.Folder, a.Tr("选目录", "Folder")).OnClick(func() {
							go pickGeoDataDir(a)
						})
						components.ActionButton(p, ts, icons.Check, a.Tr("应用", "Apply")).OnClick(a.Act(a.ApplyGeoDataDir))
						ui.Show(live(a, func() bool { return strings.TrimSpace(a.SettingsData.GeoDataDir) != "" }), func() {
							components.ActionButton(p, ts, nil, a.Tr("恢复默认", "Default")).OnClick(a.Act(func() {
								a.SettingsData.GeoDataDir = ""
								a.ApplyGeoDataDir()
							}))
						})
					})
				},
			)

			components.SettingDivider(p)

			components.SettingItem(p, ts,
				a.Tr("数据库下载源", "Database Download Source"),
				a.Tr("优先通过 cdn.jsdmirror.com 下载，失败自动回退 GitHub", "Prefer cdn.jsdmirror.com and fall back to GitHub automatically"),
				nil,
				func() {
					components.SegmentedValue(a, p, ts, func() model.GeoSource { return model.NormalizeGeoSource(a.SettingsData.GeoSource) }, []components.SegmentOption[model.GeoSource]{
						{Value: model.GeoSourceCN, Label: a.Tr("国内镜像", "CN Mirror")},
						{Value: model.GeoSourceGitHub, Label: a.Tr("GitHub 直连", "GitHub")},
					}, func(src model.GeoSource) {
						a.SettingsData.GeoSource = src
						a.ApplySettings(true)
					}).Key("set-geo-source")
				},
			)

			if coreType == model.CoreMihomo {
				components.SettingDivider(p)

				components.SettingBlock(p, ts, "", "", nil, func() {
					ui.Box().Style(grid(2, 10)).Children(func() {
						components.SettingToggleTile(a, p, ts, "set-geo-dat",
							a.Tr("启用 Geodata 模式 (.dat)", "Use Geodata (.dat) mode"),
							a.Tr("使用 .dat 替代 MMDB 兼容更多规则集", "Use .dat files for broader ruleset support"),
							&a.SettingsData.GeoDataMode, func() { a.ApplySettings(true) })
						components.SettingToggleTile(a, p, ts, "set-geo-auto",
							a.Tr("自动更新 Geo 数据库 (24h)", "Auto-update Geo databases (24h)"),
							a.Tr("每 24 小时后台自动刷新规则库", "Auto-refresh Geo databases every 24h"),
							&a.SettingsData.GeoAutoUpdate, func() { a.ApplySettings(true) })
					})
				})
			}
		},
	)
}

func geoFileRow(a *app.App, p theme.Palette, ts theme.TypeScale, f model.GeoFileStatus) {
	dotColor := p.ForegroundSubtlest
	if f.Exists {
		dotColor = p.Success
	}
	small := s.Of(s.FontSize(ts.XS), s.SingleLine(true))
	ui.Row().Key("geo-file-"+f.Name).Style(
		s.Background(p.Surface),
		s.BorderWidth(1),
		s.BorderColor(p.Border),
		s.Radius(theme.RadiusLG),
		s.Padding(8, 10),
		s.Gap(8),
	).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.NoShrink(true), s.Radius(theme.RadiusFull), s.Background(dotColor))
		ui.Text(f.Name).Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
		if f.Exists {
			ui.Text(components.FormatBytes(f.Size)).Style(small, s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle))
			ui.Text(live(a, func() string { return components.FormatRelativeTime(f.UpdatedAt, a.SettingsData.Language) })).
				Style(small, s.TextColor(p.ForegroundSubtlest))
		} else {
			ui.Text(a.Tr("未下载", "Not found")).Style(small, s.TextColor(p.ForegroundSubtlest))
		}
	})
}

func settingsAppearanceSection(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts, icons.Settings,
		a.Tr("外观与桌面行为", "Appearance & Behavior"),
		a.Tr("个性化主题配色、界面缩放、语言与窗口启动/关闭行为", "Customize theme, typography scaling, language, and window lifecycle"),
		nil,
		func() {
			components.SettingItem(p, ts,
				a.Tr("主题模式", "Theme Mode"),
				a.Tr("选择浅色、深色或自动跟随操作系统外观", "Use light, dark, or match your system appearance"),
				nil,
				func() {
					components.SegmentedValue(a, p, ts, func() model.ThemeMode { return a.SettingsData.ThemeMode }, []components.SegmentOption[model.ThemeMode]{
						{Value: model.ThemeSystem, Label: a.Tr("跟随系统", "System")},
						{Value: model.ThemeLight, Label: a.Tr("浅色", "Light")},
						{Value: model.ThemeDark, Label: a.Tr("深色", "Dark")},
					}, a.SetThemeMode).Key("set-theme-seg")
				},
			)

			components.SettingDivider(p)

			components.SettingItem(p, ts,
				a.Tr("界面字号", "UI Font Size"),
				a.Tr("调整界面全局文字缩放比例（12–16 px）", "Adjust overall UI text size (12–16 px)"),
				nil,
				func() {
					components.TagChip(p, ts, live(a, func() string { return fmt.Sprintf("%.0f px", a.UIFontDraft) }))
					size, commit := components.Field(a, &a.UIFontDraft)
					ui.Slider(size, 12, 16).OnChange(commit).OnChange(a.Act(func() {
						a.SettingsData.UIFontSize = float32(a.UIFontDraft)
						_ = a.PM.SaveSettings(a.SettingsData)
					})).Step(1).Key("set-font-size").Style(s.Width(150))
				},
			)

			components.SettingDivider(p)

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

			components.SettingDivider(p)

			components.SettingItem(p, ts,
				a.Tr("关闭主窗口时", "On Window Close"),
				a.Tr("决定点击主窗口关闭按钮后隐藏到托盘或直接退出应用", "Choose whether closing the main window minimizes to tray or quits"),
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

			components.SettingDivider(p)

			components.SettingBlock(p, ts, "", "", nil, func() {
				ui.Box().Style(grid(2, 10)).Children(func() {
					components.SettingToggleTile(a, p, ts, "set-login",
						a.Tr("开机自启动", "Launch at Login"),
						a.Tr("登录系统后自动启动 Livery", "Launch Livery when you sign in"),
						&a.SettingsData.LaunchAtLogin, func() {
							if err := mygo.App.SetOpenAtLogin(a.SettingsData.LaunchAtLogin); err != nil {
								a.Notify(err.Error())
							}
							_ = a.PM.SaveSettings(a.SettingsData)
						})
					components.SettingToggleTile(a, p, ts, "set-silent",
						a.Tr("静默启动 (隐藏到托盘)", "Silent Start (start in tray)"),
						a.Tr("启动时不弹出主窗口，驻留托盘运行", "Start minimized in the system tray"),
						&a.SettingsData.SilentStart, func() { _ = a.PM.SaveSettings(a.SettingsData) })
				})
			})
		},
	)
}

func settingsUpdatesSection(a *app.App, p theme.Palette, ts theme.TypeScale) {
	appVer := strings.TrimSpace(mygo.App.Version())
	verChip := "dev"
	if appVer != "" {
		verChip = "v" + strings.TrimPrefix(appVer, "v")
	}
	availVer := func() string { return strings.TrimPrefix(strings.TrimSpace(a.AppUpdate.AvailableVersion), "v") }

	components.SettingsGroup(p, ts, icons.Download,
		a.Tr("应用更新", "Software Updates"),
		a.Tr("检查 Livery 新版本并配置自动更新策略", "Check for Livery releases and configure automatic update behavior"),
		func() {
			components.LiveStatusChip(ts, live(a, func() components.ChipLook {
				switch v := availVer(); {
				case v != "":
					return components.ChipLook{Label: fmt.Sprintf(a.Tr("发现新版本 v%s", "Update v%s"), v), Bg: p.ProgressSurface, Fg: p.ProgressSurfaceForeground, Dot: p.IconBlue}
				case a.AppUpdate.Supported:
					return components.ChipLook{Label: verChip, Bg: p.SuccessSurface, Fg: p.SuccessSurfaceForeground, Dot: p.Success}
				}
				return components.ChipLook{Label: verChip, Bg: p.Tag, Fg: p.ForegroundSubtle, Dot: p.ForegroundSubtlest}
			}))
			components.PrimaryActionButton(p, ts, icons.Refresh, live(a, func() string {
				if availVer() != "" {
					return a.Tr("立即更新", "Update Now")
				}
				return a.Tr("检查更新", "Check for Updates")
			})).OnClick(a.Act(a.CheckAppUpdates))
		},
		func() {
			ui.Show(live(a, func() bool { return !a.AppUpdate.LastCheck.IsZero() }), func() {
				components.SettingItem(p, ts,
					a.Tr("上次检查时间", "Last Checked"), "", nil,
					func() {
						ui.Text(live(a, func() string { return components.FormatRelativeTime(a.AppUpdate.LastCheck, a.SettingsData.Language) })).
							Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
					},
				)
				components.SettingDivider(p)
			})
			ui.Show(live(a, func() bool { return !a.AppUpdate.Supported }), func() {
				ui.Row().Style(s.Width(s.Fill), s.Background(p.Surface), s.Padding(8, 14), s.Gap(8)).Children(func() {
					ui.Icon(icons.Alert).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
					ui.Text(a.Tr("当前为开发构建或只读安装目录，不支持原地自动更新；点击「检查更新」可查看说明。", "Development builds or read-only installs do not support in-place OTA updates.")).
						Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.Grow(1))
				})
				components.SettingDivider(p)
			})

			components.SettingToggleItem(a, p, ts, "set-ota-auto-check",
				a.Tr("自动检查更新 (24h)", "Check automatically (24h)"),
				a.Tr("每天在后台自动检查最新发行版本", "Check for new releases daily in the background"),
				&a.AppUpdate.AutomaticChecks, nil, func() { a.SetUpdateAutomaticChecks(a.AppUpdate.AutomaticChecks) })

			components.SettingDivider(p)

			components.SettingToggleItem(a, p, ts, "set-ota-auto-dl",
				a.Tr("自动下载并安装更新", "Download & install automatically"),
				a.Tr("检测到新版本后在后台静默准备更新包", "Automatically prepare updates in the background when available"),
				&a.AppUpdate.AutomaticDownloads, nil, func() { a.SetUpdateAutomaticDownloads(a.AppUpdate.AutomaticDownloads) })

			components.SettingDivider(p)

			components.SettingToggleItem(a, p, ts, "set-ota-beta",
				a.Tr("接收预发布版 (Beta)", "Include pre-releases (Beta)"),
				a.Tr("抢先体验测试版新功能，稳定性可能低于正式版本", "Opt into preview builds ahead of stable releases"),
				&a.SettingsData.UpdatePrereleases, nil, func() { a.SetUpdatePrereleases(a.SettingsData.UpdatePrereleases) })
		},
	)
}

func settingsDataSection(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts, icons.Folder,
		a.Tr("数据目录与诊断", "Data & Diagnostics"),
		a.Tr("查看本地配置与日志存储路径，或预览当前编译后的运行时配置", "Inspect local storage paths or preview the compiled runtime configuration"),
		nil,
		func() {
			pathRow := func(label, path string) {
				ui.Row().Style(s.Width(s.Fill), s.Padding(9, 14), s.Gap(12)).Children(func() {
					ui.Text(label).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.Width(136), s.NoShrink(true), s.SingleLine(true))
					ui.Text(path).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				})
			}

			pathRow(a.Tr("配置数据目录", "Data Directory"), a.PM.DataDir())
			components.SettingDivider(p)
			pathRow(a.Tr("运行时配置文件", "Runtime Config"), a.PM.RuntimeConfigPath())
			if a.LogStore != nil {
				components.SettingDivider(p)
				pathRow(a.Tr("日志文件 (磁盘滚动)", "Log File (Disk Rotating)"), a.LogStore.Path())
			}

			components.SettingDivider(p)

			ui.Row().Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(8)).Children(func() {
				components.ActionButton(p, ts, icons.Folder, a.Tr("打开数据目录", "Open Data Folder")).OnClick(func() {
					app.OpenFolderInOS(a.PM.DataDir())
				})
				if a.LogStore != nil {
					components.ActionButton(p, ts, icons.Logs, a.Tr("打开日志目录", "Open Logs Folder")).OnClick(func() {
						app.OpenFolderInOS(a.LogStore.Dir())
					})
				}
				ui.Spacer()
				components.ActionButton(p, ts, icons.Code, a.Tr("预览编译配置", "Inspect Runtime Config")).OnClick(a.Act(a.OpenRuntimePreview))
			})
		},
	)
}

func commitNumericSettings(a *app.App) {
	prev := a.PM.Settings()
	if port, err := strconv.Atoi(strings.TrimSpace(a.MixedPortDraft)); err == nil && port > 0 && port <= 65535 {
		a.SettingsData.MixedPort = port
	}
	if port, err := strconv.Atoi(strings.TrimSpace(a.APIPortDraft)); err == nil && port > 0 && port <= 65535 {
		a.SettingsData.ClashAPIPort = port
	}
	if mtu, err := strconv.Atoi(strings.TrimSpace(a.TUNMTUDraft)); err == nil && mtu >= 576 && mtu <= 65535 {
		a.SettingsData.TUNMTU = mtu
	}
	otherSettings := a.SettingsData
	otherSettings.MixedPort = prev.MixedPort
	if reflect.DeepEqual(otherSettings, prev) {
		if a.SettingsData.MixedPort != prev.MixedPort {
			a.ApplyInbound("mixed-port")
		} else if !a.CoreInfo.External {
			a.ApplyProfileChanges()
		}
		return
	}
	if err := a.PM.SaveSettings(a.SettingsData); err != nil {
		a.Notify(err.Error())
		return
	}
	a.Notify(a.Tr("设置已保存", "Settings saved"))
	if a.SettingsData.SystemProxyEnabled && a.SettingsData.MixedPort != prev.MixedPort {
		go a.SetSystemProxy(true)
	}
	if a.CoreInfo.Status == model.CoreRunning {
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
	targetCore := model.NormalizeCoreType(a.SettingsData.CoreType)
	opts := mygo.OpenDialogOptions{
		Parent: a.Window(),
		Title:  fmt.Sprintf(a.Tr("选择 %s 可执行文件", "Select %s executable"), model.CoreDisplayName(targetCore)),
	}
	notifyMsg := a.Tr("已更新核心路径", "Core path updated")
	if dir {
		opts.Title = fmt.Sprintf(a.Tr("选择 %s 核心存放目录", "Select %s core directory"), model.CoreDisplayName(targetCore))
		opts.Directory = true
		opts.CreateDirectories = true
		notifyMsg = a.Tr("已更新核心目录", "Core directory updated")
	}
	paths, err := mygo.Dialog.Open(opts)
	if err != nil || len(paths) == 0 {
		return
	}
	a.UpdateUI(func() {
		a.SettingsData.SetCorePathFor(targetCore, paths[0])
		_ = a.PM.SaveSettings(a.SettingsData)
		if a.SettingsData.CoreType == targetCore {
			a.CoreInfo = a.CM.RefreshBinaryInfo(paths[0])
		}
		a.Notify(notifyMsg)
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
		a.SettingsData.GeoDataDir = paths[0]
		a.ApplyGeoDataDir()
	})
}
