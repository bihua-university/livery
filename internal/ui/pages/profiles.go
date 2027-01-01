package pages

import (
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

// Profiles renders the subscription & local configuration management page as a single-column,
// borderless canvas list aligned with the Proxies page.
func Profiles(a *app.App, p theme.Palette, ts theme.TypeScale) {
	st := newProfileStyles(p, ts)

	ui.Column().Style(pageStyle).Children(func() {
		profilesToolbar(a, p, ts, st)

		ui.ScrollView().Key("profiles-scroll").TrackScroll(a.ProfilesScroll).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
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
						profileRow(a, p, ts, st, m)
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

func profilesToolbar(a *app.App, p theme.Palette, ts theme.TypeScale, st profileStyles) {
	ghostBtn := func(icon *ui.SVG, label string) ui.Element {
		return ui.ButtonBase().Style(st.toolbarGhost).Children(func() {
			ui.Icon(icon).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
			ui.Text(label).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
		})
	}
	ui.Row().Style(s.Gap(4), s.Wrap(true)).Children(func() {
		components.PrimaryActionButton(p, ts, icons.Download, a.Tr("导入订阅链接", "Import URL")).
			Style(s.Margin(0, 4, 0, 0)).
			OnClick(a.Act(func() {
				a.ImportURL = ""
				a.ImportName = ""
				a.ImportUA = ""
				a.ShowImportModal = true
			}))
		ghostBtn(icons.Folder, a.Tr("导入本地文件", "Import File")).OnClick(func() {
			go a.PickLocalProfile()
		})
		ghostBtn(icons.Plus, a.Tr("新建空白配置", "New Blank")).OnClick(a.Act(func() {
			a.NewProfileName = ""
			a.ShowNewProfileModal = true
		}))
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

func profileRow(a *app.App, p theme.Palette, ts theme.TypeScale, st profileStyles, m profileRowModel) {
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
			iconBtn(icons.Sliders, a.Tr("覆写与属性", "Overrides & Info"), st.ghostIcon, p.ForegroundSubtle).OnClick(a.Act(func() {
				a.MetaDraft = prof
				a.ShowMetaModal = true
			}))
			iconBtn(icons.Copy, a.Tr("复制一份", "Duplicate"), st.ghostIcon, p.ForegroundSubtle).OnClick(a.Act(func() {
				if _, err := a.PM.Duplicate(id); err != nil {
					a.Notify(err.Error())
					return
				}
				a.Profiles = a.PM.Profiles()
				a.Notify(a.Tr("已复制配置", "Profile duplicated"))
			}))
			if m.canDelete {
				iconBtn(icons.Trash, a.Tr("删除", "Delete"), st.deleteIcon, p.ForegroundSubtle).OnClick(a.Act(func() {
					a.DeleteTargetID = id
					a.ShowDeleteAlert = true
				}))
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

			enabled, commit := components.Field(a, &a.SettingsData.GlobalScriptEnabled)
			components.Toggle(p, enabled).Key("global-script-toggle").
				OnChange(commit).
				OnChange(a.Act(func() { a.SetGlobalScriptEnabled(a.SettingsData.GlobalScriptEnabled) })).
				Label(a.Tr("启用全局扩展脚本", "Enable Global Script")).
				Disabled(live(a, func() bool { return a.SavingScript || a.IsCoreBusy() }))
		})
	})
}
