package pages

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// ProfilesState holds window-lifetime UI state owned by the Profiles page
// (scroll offset, modal visibility, and dialog draft fields).
type ProfilesState struct {
	Scroll *ui.ScrollState

	ShowImport     *ui.Signal[bool]
	ImportURL      *ui.Signal[string]
	ImportName     *ui.Signal[string]
	ImportUA       *ui.Signal[string]
	ImportUseProxy *ui.Signal[bool]
	Importing      *ui.Signal[bool]

	ShowNew *ui.Signal[bool]
	NewName *ui.Signal[string]

	ShowMeta       *ui.Signal[bool]
	metaBase       model.Profile
	MetaName       *ui.Signal[string]
	MetaURL        *ui.Signal[string]
	MetaAutoUpdate *ui.Signal[bool]
	MetaUseProxy   *ui.Signal[bool]
	MetaOverrideIn *ui.Signal[bool]
	MetaOverrideLg *ui.Signal[bool]
	MetaPatchJSON  *ui.Signal[string]

	ShowDelete     *ui.Signal[bool]
	DeleteTargetID string
}

// NewProfilesState returns fresh default UI state for the Profiles page.
func NewProfilesState() *ProfilesState {
	return &ProfilesState{
		Scroll:         ui.NewScrollState(),
		ShowImport:     ui.NewSignal(false),
		ImportURL:      ui.NewSignal(""),
		ImportName:     ui.NewSignal(""),
		ImportUA:       ui.NewSignal(""),
		ImportUseProxy: ui.NewSignal(false),
		Importing:      ui.NewSignal(false),
		ShowNew:        ui.NewSignal(false),
		NewName:        ui.NewSignal(""),
		ShowMeta:       ui.NewSignal(false),
		MetaName:       ui.NewSignal(""),
		MetaURL:        ui.NewSignal(""),
		MetaAutoUpdate: ui.NewSignal(false),
		MetaUseProxy:   ui.NewSignal(false),
		MetaOverrideIn: ui.NewSignal(false),
		MetaOverrideLg: ui.NewSignal(false),
		MetaPatchJSON:  ui.NewSignal(""),
		ShowDelete:     ui.NewSignal(false),
	}
}

func (pst *ProfilesState) openMeta(prof model.Profile) {
	pst.metaBase = prof
	pst.MetaName.Set(prof.Name)
	pst.MetaURL.Set(prof.URL)
	pst.MetaAutoUpdate.Set(prof.AutoUpdate)
	pst.MetaUseProxy.Set(prof.UseProxyUpdate)
	pst.MetaOverrideIn.Set(prof.Override.OverrideInbounds)
	pst.MetaOverrideLg.Set(prof.Override.OverrideLog)
	pst.MetaPatchJSON.Set(prof.Override.PatchJSON)
	pst.ShowMeta.Set(true)
}

// Profiles renders the Profiles page with fresh local UI state.
func Profiles(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ProfilesWith(a, nil, p, ts)
}

// ProfilesWith renders the subscription & local configuration management page as a single-column,
// borderless canvas list aligned with the Proxies page.
func ProfilesWith(a *app.App, pst *ProfilesState, p theme.Palette, ts theme.TypeScale) {
	if pst == nil {
		pst = NewProfilesState()
	}
	st := newProfileStyles(p, ts)

	ui.Column().Style(pageStyle).Children(func() {
		profilesToolbar(a, pst, p, ts, st)

		ui.ScrollView().Key("profiles-scroll").TrackScroll(pst.Scroll).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 16, 0)).Children(func() {
				// Primary section: profiles list directly on canvas.
				ui.Row().Style(st.sectionHead).Children(func() {
					ui.Text(a.Tr("配置", "Profiles")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
					ui.Text(live(a, func() string { return fmt.Sprintf("%d", len(a.Profiles)) })).
						Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtlest), s.SingleLine(true))
				})

				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					ui.For(live(a, func() []profileRowModel { return profileRows(a) }), func(m profileRowModel) string {
						return m.prof.ID
					}, func(m profileRowModel) {
						profileRow(a, pst, p, ts, st, m)
					})
				})

				// Secondary section: global JavaScript transform hook.
				ui.Row().Style(st.sectionHeadSpaced).Children(func() {
					ui.Text(a.Tr("扩展", "Extensions")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
				})

				globalScriptRow(a, p, ts, st)
			})
		})
	})

	importModal(a, pst, p, ts)
	newProfileModal(a, pst, p, ts)
	metaModal(a, pst, p, ts)
	deleteProfileAlert(a, pst)
}

type profileStyles struct {
	sectionHead       s.Attr
	sectionHeadSpaced s.Attr
	toolbarGhost      s.Attr
	rowBase           s.Attr
	rowNormal         s.Attr
	rowActive         s.Attr
	avatar            s.Attr
	dotActive         s.Attr
	useBtn            s.Attr
	activeSlot        s.Attr
	ghostIcon         s.Attr
	deleteIcon        s.Attr
	ghostTextBtn      s.Attr
	quotaMono         s.Attr
}

func newProfileStyles(p theme.Palette, ts theme.TypeScale) profileStyles {
	rowBase := s.Of(
		s.Width(s.Fill),
		s.Padding(10, 12),
		s.Gap(12),
		s.Justify(s.Start),
		s.Radius(theme.RadiusXL),
	)
	ghostIcon := s.Of(
		s.Width(28), s.Height(28),
		s.NoShrink(true),
		s.Radius(theme.RadiusMD),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(p.SurfaceHover)),
	)
	return profileStyles{
		sectionHead: s.Of(
			s.Width(s.Fill),
			s.Padding(4, 12, 6, 12),
			s.Gap(8),
			s.Justify(s.Start),
		),
		sectionHeadSpaced: s.Of(
			s.Width(s.Fill),
			s.Padding(22, 12, 6, 12),
			s.Gap(8),
			s.Justify(s.Start),
		),
		toolbarGhost: s.Of(
			s.Height(28),
			s.Padding(0, 10),
			s.Gap(6),
			s.Radius(theme.RadiusLG),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(canvasRowHover)),
			s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
		),
		rowBase:   rowBase,
		rowNormal: s.Of(rowBase, s.Hover(s.Background(canvasRowHover))),
		rowActive: s.Of(rowBase, s.Background(canvasRowSelected)),
		avatar: s.Of(
			s.Width(26), s.Height(26),
			s.NoShrink(true),
			s.Radius(theme.RadiusFull),
			s.Background(p.SurfaceHover),
			s.Align(s.Center), s.Justify(s.Center),
		),
		dotActive: s.Of(s.Width(6), s.Height(6), s.NoShrink(true), s.Radius(theme.RadiusFull), s.Background(p.Accent)),
		useBtn: s.Of(
			s.Width(54),
			s.Height(26),
			s.Margin(0, 0, 0, 8),
			s.NoShrink(true),
			s.Justify(s.Center),
			s.Radius(theme.RadiusMD),
			s.Background(p.SurfaceHover),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.Selected)),
		),
		activeSlot: s.Of(
			s.Width(54),
			s.Height(26),
			s.Margin(0, 0, 0, 8),
			s.NoShrink(true),
			s.Align(s.Center),
			s.Justify(s.Center),
		),
		ghostIcon:  ghostIcon,
		deleteIcon: s.Of(ghostIcon, s.Hover(s.Background(p.DestructiveSurface))),
		ghostTextBtn: s.Of(
			s.Height(26),
			s.Padding(0, 8),
			s.Gap(5),
			s.NoShrink(true),
			s.Radius(theme.RadiusMD),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.SurfaceHover)),
			s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
		),
		quotaMono: s.Of(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle), s.SingleLine(true)),
	}
}

func profilesToolbar(a *app.App, pst *ProfilesState, p theme.Palette, ts theme.TypeScale, st profileStyles) {
	ghostBtn := func(icon *ui.SVG, label string) ui.Element {
		return ui.ButtonBase().Style(st.toolbarGhost).Children(func() {
			ui.Icon(icon).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
			ui.Text(label).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
		})
	}
	ui.Row().Style(s.Gap(4), s.Wrap(true)).Children(func() {
		components.PrimaryActionButton(p, ts, icons.Download, a.Tr("导入订阅链接", "Import URL")).
			Style(s.Margin(0, 4, 0, 0)).
			OnClick(func() {
				pst.ImportURL.Set("")
				pst.ImportName.Set("")
				pst.ImportUA.Set("")
				pst.ShowImport.Set(true)
			})
		ghostBtn(icons.Folder, a.Tr("导入本地文件", "Import File")).OnClick(func() {
			go a.PickLocalProfile()
		})
		ghostBtn(icons.Plus, a.Tr("新建空白配置", "New Blank")).OnClick(func() {
			pst.NewName.Set("")
			pst.ShowNew.Set(true)
		})
		ui.Spacer()
		ghostBtn(icons.Code, a.Tr("查看运行配置", "Runtime Config")).Key("profiles-runtime-preview").OnClick(a.Act(a.OpenRuntimePreview))
		ghostBtn(icons.Refresh, a.Tr("全部更新", "Update All")).OnClick(a.Act(a.RefreshAllProfilesAsync))
	})
}

// profileRowModel is what one profile row renders.
type profileRowModel struct {
	prof      model.Profile
	active    bool
	canDelete bool
	updated   string
}

func profileRows(a *app.App) []profileRowModel {
	out := make([]profileRowModel, 0, len(a.Profiles))
	for _, prof := range a.Profiles {
		out = append(out, profileRowModel{
			prof:      prof,
			active:    prof.ID == a.SettingsData.ActiveProfileID,
			canDelete: len(a.Profiles) > 1,
			updated:   a.Tr("更新于 ", "Updated ") + components.FormatRelativeTime(prof.UpdatedAt, a.SettingsData.Language),
		})
	}
	return out
}

// profileSourceLabel returns the host for remote URLs (keeping secret query/path tokens off the
// main list while still exposing the full URL via tooltip) and the file name for local profiles.
func profileSourceLabel(prof model.Profile) (display, tooltip string) {
	if prof.Kind != "remote" {
		return prof.FileName, prof.FileName
	}
	raw := strings.TrimSpace(prof.URL)
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host, raw
	}
	return raw, raw
}

func profileRow(a *app.App, pst *ProfilesState, p theme.Palette, ts theme.TypeScale, st profileStyles, m profileRowModel) {
	prof := m.prof
	look := st.rowNormal
	nameWeight := s.Medium
	if m.active {
		look = st.rowActive
		nameWeight = s.Semibold
	}

	kindIcon := icons.Profiles
	kindLabel := a.Tr("本地", "Local")
	if prof.Kind == "remote" {
		kindIcon = icons.Proxies
		kindLabel = a.Tr("订阅", "Remote")
	}
	srcDisplay, srcTooltip := profileSourceLabel(prof)
	metaLine := kindLabel
	if srcDisplay != "" {
		metaLine += " · " + srcDisplay
	}
	metaLine += " · " + m.updated

	iconBtn := func(icon *ui.SVG, tooltip string, btnStyle s.Attr, iconColor s.Color) ui.Element {
		return ui.ButtonBase().Style(btnStyle).Label(tooltip).Tooltip(tooltip).Children(func() {
			ui.Icon(icon).Style(s.FontSize(14), s.TextColor(iconColor))
		})
	}

	ui.Row().Key("prof-" + prof.ID).Style(look).Children(func() {
		ui.Box().Style(st.avatar).Children(func() {
			iconColor := p.ForegroundSubtle
			if m.active {
				iconColor = p.Foreground
			}
			ui.Icon(kindIcon).Style(s.FontSize(13), s.TextColor(iconColor))
		})

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Gap(7), s.MinWidth(0)).Children(func() {
				ui.Text(prof.Name).Style(
					s.FontSize(ts.Caption),
					s.FontWeight(nameWeight),
					s.TextColor(p.Foreground),
					s.Shrink(1),
					s.MinWidth(0),
					s.SingleLine(true),
				)
				if m.active {
					ui.Box().Style(st.dotActive)
				}
				if prof.ScriptEnabled {
					ui.Text(a.Tr("脚本", "Script")).Style(
						s.FontSize(ts.XS),
						s.FontWeight(s.Medium),
						s.TextColor(p.IconBlue),
						s.NoShrink(true),
						s.SingleLine(true),
					)
				}
			})

			meta := ui.Text(metaLine).Style(
				s.FontSize(ts.SM),
				s.TextColor(p.ForegroundSubtle),
				s.SingleLine(true),
			)
			if srcTooltip != "" {
				meta.Tooltip(srcTooltip)
			}

			if prof.Usage.Total > 0 {
				profileInlineQuota(st, prof.Usage)
			}

			if prof.LastError != "" {
				ui.Text(prof.LastError).Style(s.FontSize(ts.XS), s.TextColor(p.Destructive), s.MaxLines(2))
			}
		})

		ui.Row().Style(s.NoShrink(true), s.Gap(2)).Children(func() {
			id := prof.ID
			if prof.Kind == "remote" {
				iconBtn(icons.Refresh, a.Tr("更新订阅", "Refresh"), st.ghostIcon, p.ForegroundSubtle).OnClick(a.Act(func() {
					a.RefreshProfileAsync(id)
				}))
			}
			iconBtn(icons.Code, a.Tr("编辑配置", "Edit Config"), st.ghostIcon, p.ForegroundSubtle).OnClick(a.Act(func() {
				a.OpenProfileEditor(id)
			}))
			iconBtn(icons.Edit, a.Tr("扩展脚本", "Profile Script"), st.ghostIcon, p.ForegroundSubtle).Key("prof-script-" + id).OnClick(a.Act(func() {
				a.OpenProfileScriptEditor(id)
			}))
			iconBtn(icons.Sliders, a.Tr("覆写与属性", "Overrides & Info"), st.ghostIcon, p.ForegroundSubtle).OnClick(func() {
				pst.openMeta(prof)
			})
			iconBtn(icons.Copy, a.Tr("复制一份", "Duplicate"), st.ghostIcon, p.ForegroundSubtle).OnClick(a.Act(func() {
				if _, err := a.PM.Duplicate(id); err != nil {
					a.Notify(err.Error())
					return
				}
				a.Profiles = a.PM.Profiles()
				a.Notify(a.Tr("已复制配置", "Profile duplicated"))
			}))
			if m.canDelete {
				iconBtn(icons.Trash, a.Tr("删除", "Delete"), st.deleteIcon, p.ForegroundSubtle).OnClick(func() {
					pst.DeleteTargetID = id
					pst.ShowDelete.Set(true)
				})
			}
			if m.active {
				ui.Box().Style(st.activeSlot).Children(func() {
					ui.Text(a.Tr("使用中", "Active")).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
				})
			} else {
				ui.ButtonBase().Style(st.useBtn).Label(a.Tr("启用 ", "Use ") + prof.Name).OnClick(a.Act(func() {
					a.ActivateProfile(id)
				})).Children(func() {
					ui.Text(a.Tr("启用", "Use")).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
				})
			}
		})
	})
}

func profileInlineQuota(st profileStyles, usage model.SubscriptionInfo) {
	used := usage.Upload + usage.Download
	ratio := float64(used) / float64(usage.Total)
	if ratio > 1 {
		ratio = 1
	}
	summary := fmt.Sprintf("%s / %s", components.FormatBytes(used), components.FormatBytes(usage.Total))
	if usage.Expire > 0 {
		summary += " · " + time.Unix(usage.Expire, 0).Format("2006-01-02")
	}
	ui.Row().Style(s.Gap(10), s.Padding(2, 0, 0, 0)).Children(func() {
		ui.ProgressBar(ratio).Style(s.Width(108), s.Height(4), s.NoShrink(true))
		ui.Text(summary).Style(st.quotaMono)
	})
}

func globalScriptRow(a *app.App, p theme.Palette, ts theme.TypeScale, st profileStyles) {
	enabledLive := live(a, func() bool { return a.SettingsData.GlobalScriptEnabled })
	ui.Row().Style(st.rowNormal).Children(func() {
		ui.Box().Style(st.avatar).Children(func() {
			ui.Icon(icons.Code).Style(
				s.FontSize(13),
				s.TextColor(p.ForegroundSubtle),
				s.When(enabledLive, s.TextColor(p.Success)),
			)
		})

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Gap(8), s.MinWidth(0)).Children(func() {
				ui.Text(a.Tr("全局扩展脚本", "Global Script")).Style(
					s.FontSize(ts.Caption),
					s.FontWeight(s.Medium),
					s.TextColor(p.Foreground),
					s.SingleLine(true),
				)
				ui.Text(live(a, func() string {
					if a.SettingsData.GlobalScriptEnabled {
						return a.Tr("已启用", "Enabled")
					}
					return a.Tr("未启用", "Disabled")
				})).Style(
					s.FontSize(ts.XS),
					s.TextColor(p.ForegroundSubtlest),
					s.When(enabledLive, s.TextColor(p.Success), s.FontWeight(s.Medium)),
					s.SingleLine(true),
				)
			})
			ui.Text(a.Tr("通过 JavaScript main(config, profileName) 统一覆写 Mihomo 运行配置，关闭后还原原设置", "Transform Mihomo runtime configs via JavaScript main(config, profileName); disabling restores settings")).
				Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		})

		ui.Row().Style(s.NoShrink(true), s.Gap(8)).Children(func() {
			ui.ButtonBase().Key("global-script-edit").Style(st.ghostTextBtn).
				Disabled(live(a, func() bool { return a.SavingScript })).
				OnClick(a.Act(a.OpenGlobalScriptEditor)).
				Children(func() {
					ui.Icon(icons.Edit).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
					ui.Text(a.Tr("编辑脚本", "Edit Script")).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
				})

			enabled := components.Mirror(a, func() bool { return a.SettingsData.GlobalScriptEnabled })
			components.Toggle(p, enabled).Key("global-script-toggle").
				OnChange(a.Act(func() { a.SetGlobalScriptEnabled(enabled.Peek()) })).
				Label(a.Tr("启用全局扩展脚本", "Enable Global Script")).
				Disabled(live(a, func() bool { return a.SavingScript || a.IsCoreBusy() }))
		})
	})
}

func importModal(a *app.App, pst *ProfilesState, p theme.Palette, ts theme.TypeScale) {
	components.SignalModalShell(p, pst.ShowImport, 460, func() {
		ui.Text(a.Tr("导入订阅链接", "Import Subscription URL")).Style(modalTitle(p, ts))
		ui.Column().Style(s.Gap(8)).Children(func() {
			ui.Text(a.Tr("订阅链接 (支持 Mihomo/Clash YAML / Base64)", "Subscription URL (Mihomo/Clash YAML / Base64)")).Style(fieldLabel(p, ts))
			components.TextField(pst.ImportURL, "https://example.com/sub", nil).Key("imp-url").AutoFocus().Style(s.Width(s.Fill))

			ui.Text(a.Tr("配置名称 (可选)", "Profile Name (optional)")).Style(fieldLabel(p, ts))
			components.TextField(pst.ImportName, a.Tr("留空则自动识别", "Auto-detect if blank"), nil).Key("imp-name").Style(s.Width(s.Fill))

			ui.Text("User-Agent").Style(fieldLabel(p, ts))
			components.TextField(pst.ImportUA, "mihomo/1.19.0 (clash.meta; Livery)", nil).Key("imp-ua").Style(s.Width(s.Fill))

			ui.Checkbox(pst.ImportUseProxy, a.Tr("通过当前本地代理端口下载", "Download via local proxy port")).Key("imp-proxy")
		})
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("取消", "Cancel")).OnClick(func() {
				pst.ShowImport.Set(false)
			})
			label := func() string {
				if pst.Importing.Get() {
					return a.Tr("下载中...", "Importing...")
				}
				return a.Tr("导入", "Import")
			}
			components.PrimaryActionButton(p, ts, icons.Download, label).
				Disabled(pst.Importing.Get).
				OnClick(func() {
					if pst.Importing.Peek() {
						return
					}
					u, name, ua, useP := pst.ImportURL.Peek(), pst.ImportName.Peek(), pst.ImportUA.Peek(), pst.ImportUseProxy.Peek()
					pst.Importing.Set(true)
					go func() {
						prof, err := a.PM.ImportRemote(context.Background(), name, u, ua, useP)
						a.UpdateUI(func() {
							pst.Importing.Set(false)
							if err != nil {
								a.Notify(a.Tr("导入失败: ", "Import failed: ") + err.Error())
								return
							}
							a.Profiles = a.PM.Profiles()
							pst.ShowImport.Set(false)
							a.ActivateProfile(prof.ID)
						})
					}()
				})
		})
	})
}

func newProfileModal(a *app.App, pst *ProfilesState, p theme.Palette, ts theme.TypeScale) {
	components.SignalModalShell(p, pst.ShowNew, 380, func() {
		ui.Text(a.Tr("新建空白配置", "New Blank Profile")).Style(modalTitle(p, ts))
		components.TextField(pst.NewName, a.Tr("配置名称", "Profile name"), nil).Key("new-prof-name").AutoFocus().Style(s.Width(s.Fill))
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("取消", "Cancel")).OnClick(func() {
				pst.ShowNew.Set(false)
			})
			components.PrimaryActionButton(p, ts, icons.Plus, a.Tr("创建", "Create")).OnClick(a.Act(func() {
				prof, err := a.PM.CreateBlank(pst.NewName.Peek())
				if err != nil {
					a.Notify(err.Error())
					return
				}
				a.Profiles = a.PM.Profiles()
				pst.ShowNew.Set(false)
				a.OpenProfileEditor(prof.ID)
			}))
		})
	})
}

func metaModal(a *app.App, pst *ProfilesState, p theme.Palette, ts theme.TypeScale) {
	components.SignalModalShell(p, pst.ShowMeta, 480, func() {
		ui.Text(a.Tr("配置属性与覆写", "Profile Properties & Overrides")).Style(modalTitle(p, ts))
		ui.Column().Style(s.Gap(10)).Children(func() {
			ui.Text(a.Tr("名称", "Name")).Style(fieldLabel(p, ts))
			components.TextField(pst.MetaName, "", nil).Key("meta-name").Style(s.Width(s.Fill))

			if pst.metaBase.Kind == "remote" {
				ui.Text(a.Tr("订阅链接", "Subscription URL")).Style(fieldLabel(p, ts))
				components.TextField(pst.MetaURL, "", nil).Key("meta-url").Style(s.Width(s.Fill))

				ui.Checkbox(pst.MetaAutoUpdate, a.Tr("定期自动更新订阅", "Auto-update subscription")).Key("meta-autoup")
				ui.Checkbox(pst.MetaUseProxy, a.Tr("通过本地代理端口更新", "Update via local proxy")).Key("meta-proxyup")
			}

			ui.Divider()
			ui.Text(a.Tr("运行时覆写 (Mixin)", "Runtime Overrides (Mixin)")).Style(s.FontSize(ts.SM), s.FontWeight(s.Semibold), s.TextColor(p.Foreground))
			ui.Checkbox(pst.MetaOverrideIn, a.Tr("接管 Mixed 入站端口与局域网设置", "Override mixed inbound & LAN settings")).Key("meta-ov-in")
			ui.Checkbox(pst.MetaOverrideLg, a.Tr("应用全局日志级别设置", "Apply global log level")).Key("meta-ov-log")

			ui.Text(a.Tr("自定义 JSON/YAML Merge Patch (可选)", "Custom JSON/YAML Merge Patch (optional)")).Style(fieldLabel(p, ts))
			ui.TextArea(pst.MetaPatchJSON).Placeholder(`{"dns": {"strategy": "prefer_ipv4"}}`).Key("meta-patch").Style(s.Height(90), s.Width(s.Fill))
		})
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("取消", "Cancel")).OnClick(func() {
				pst.ShowMeta.Set(false)
			})
			components.PrimaryActionButton(p, ts, icons.Check, a.Tr("保存", "Save")).OnClick(a.Act(func() {
				draft := pst.metaBase
				draft.Name = pst.MetaName.Peek()
				draft.URL = pst.MetaURL.Peek()
				draft.AutoUpdate = pst.MetaAutoUpdate.Peek()
				draft.UseProxyUpdate = pst.MetaUseProxy.Peek()
				draft.Override.OverrideInbounds = pst.MetaOverrideIn.Peek()
				draft.Override.OverrideLog = pst.MetaOverrideLg.Peek()
				draft.Override.PatchJSON = pst.MetaPatchJSON.Peek()
				if err := a.PM.UpdateProfileMeta(draft); err != nil {
					a.Notify(err.Error())
					return
				}
				a.Profiles = a.PM.Profiles()
				pst.ShowMeta.Set(false)
				a.Notify(a.Tr("配置属性已保存", "Profile updated"))
				if draft.ID == a.SettingsData.ActiveProfileID {
					a.RefreshEffectiveFollowSettings()
					if a.CoreInfo.Status == model.CoreRunning {
						a.ApplyProfileChanges()
					}
				}
			}))
		})
	})
}

func deleteProfileAlert(a *app.App, pst *ProfilesState) {
	ui.AlertDialog(pst.ShowDelete,
		a.Tr("删除配置", "Delete Profile"),
		a.Tr("确定要删除此配置文件吗？此操作无法撤销。", "Are you sure you want to delete this profile? This cannot be undone."),
		ui.AlertButton{Label: a.Tr("取消", "Cancel")},
		ui.AlertButton{Label: a.Tr("删除", "Delete"), Destructive: true, OnClick: a.Act(func() {
			if err := a.PM.Delete(pst.DeleteTargetID); err != nil {
				a.Notify(err.Error())
				return
			}
			a.Profiles = a.PM.Profiles()
			a.SettingsData = a.PM.Settings()
			a.Notify(a.Tr("已删除配置", "Profile deleted"))
		})},
	)
}
