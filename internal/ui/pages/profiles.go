package pages

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// Profiles renders the subscription & local configuration management page.
func Profiles(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
			components.PrimaryActionButton(p, ts, icons.Download, a.Tr("导入订阅链接", "Import URL")).OnClick(a.Act(func() {
				a.ImportURL = ""
				a.ImportName = ""
				a.ImportUA = ""
				a.ShowImportModal = true
			}))
			components.ActionButton(p, ts, icons.Folder, a.Tr("导入本地文件", "Import File")).OnClick(func() {
				go a.PickLocalProfile()
			})
			components.ActionButton(p, ts, icons.Plus, a.Tr("新建空白配置", "New Blank")).OnClick(a.Act(func() {
				a.NewProfileName = ""
				a.ShowNewProfileModal = true
			}))
			ui.Spacer()
			components.ActionButton(p, ts, icons.Code, a.Tr("查看运行配置", "Runtime Config")).Key("profiles-runtime-preview").OnClick(a.Act(a.OpenRuntimePreview))
			components.ActionButton(p, ts, icons.Refresh, a.Tr("全部更新", "Update All")).OnClick(a.Act(a.RefreshAllProfilesAsync))
		})

		globalScriptBar(a, p, ts)

		ui.ScrollView().Key("profiles-scroll").TrackScroll(a.ProfilesScroll).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Box().Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(12)).Children(func() {
				ui.For(live(a, func() []profileCardModel { return profileCards(a) }), func(m profileCardModel) string {
					return m.prof.ID
				}, func(m profileCardModel) {
					profileCard(a, p, ts, m)
				})
			})
		})
	})
}

// profileCardModel is what a profile's card shows.
type profileCardModel struct {
	prof      model.Profile
	active    bool
	isMihomo  bool
	canDelete bool
	updated   string
}

func profileCards(a *app.App) []profileCardModel {
	isMihomo := model.NormalizeCoreType(a.SettingsData.CoreType) == model.CoreMihomo
	out := make([]profileCardModel, 0, len(a.Profiles))
	for _, prof := range a.Profiles {
		out = append(out, profileCardModel{
			prof:      prof,
			active:    prof.ID == a.SettingsData.ActiveProfileID,
			isMihomo:  isMihomo,
			canDelete: len(a.Profiles) > 1,
			updated:   a.Tr("更新于 ", "Updated ") + components.FormatRelativeTime(prof.UpdatedAt, a.SettingsData.Language),
		})
	}
	return out
}

func globalScriptBar(a *app.App, p theme.Palette, ts theme.TypeScale) {
	isMihomo := live(a, func() bool { return model.NormalizeCoreType(a.SettingsData.CoreType) == model.CoreMihomo })
	ui.Row().Style(
		s.Width(s.Fill),
		s.Background(p.Card),
		s.BorderWidth(1),
		s.BorderColor(p.CardBorder),
		s.Radius(theme.RadiusXL),
		s.Padding(10, 14),
		s.Gap(12),
	).Children(func() {
		ui.Box().Style(
			s.Width(28), s.Height(28),
			s.NoShrink(true),
			s.Radius(theme.RadiusMD),
			s.Background(p.Surface),
			s.BorderWidth(1),
			s.BorderColor(p.Border),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			ui.Icon(icons.Code).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Text(a.Tr("全局扩展脚本", "Global Script")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
				components.LiveStatusChip(ts, live(a, func() components.ChipLook {
					switch {
					case model.NormalizeCoreType(a.SettingsData.CoreType) != model.CoreMihomo:
						return components.ChipLook{Label: a.Tr("仅 Mihomo 生效", "Mihomo only"), Bg: p.Tag, Fg: p.ForegroundSubtle, Dot: p.ForegroundSubtlest}
					case a.SettingsData.GlobalScriptEnabled:
						return components.ChipLook{Label: a.Tr("已启用", "Enabled"), Bg: p.SuccessSurface, Fg: p.SuccessSurfaceForeground, Dot: p.Success}
					default:
						return components.ChipLook{Label: a.Tr("未启用", "Disabled"), Bg: p.Tag, Fg: p.ForegroundSubtle, Dot: p.ForegroundSubtlest}
					}
				}))
			})
			ui.Text(func() string {
				if !isMihomo() {
					return a.Tr("当前为 sing-box 核心模式，全局与单配置扩展脚本会自动跳过", "Extension scripts are skipped while sing-box core mode is active")
				}
				return a.Tr("通过 JavaScript main(config, profileName) 统一覆写 Mihomo 运行配置，关闭后还原原设置", "Transform Mihomo runtime configs via JavaScript main(config, profileName); disabling restores settings")
			}).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		})
		ui.Row().Style(s.NoShrink(true), s.Gap(8)).Children(func() {
			enabled, commit := components.Field(a, &a.SettingsData.GlobalScriptEnabled)
			components.Toggle(p, enabled).Key("global-script-toggle").
				OnChange(commit).
				OnChange(a.Act(func() { a.SetGlobalScriptEnabled(a.SettingsData.GlobalScriptEnabled) })).
				Label(a.Tr("启用全局扩展脚本", "Enable Global Script")).
				Disabled(live(a, func() bool { return !isMihomo() || a.SavingScript || a.IsCoreBusy() }))
			components.ActionButton(p, ts, icons.Edit, a.Tr("编辑脚本", "Edit Script")).Key("global-script-edit").
				Disabled(live(a, func() bool { return !isMihomo() || a.SavingScript })).
				OnClick(a.Act(a.OpenGlobalScriptEditor))
		})
	})
}

func profileCard(a *app.App, p theme.Palette, ts theme.TypeScale, m profileCardModel) {
	prof := m.prof
	card := components.CardStyle(p)
	if m.active {
		card = s.Of(card, s.BorderColor(p.Primary), s.Background(p.CardSelected))
	}
	ui.Column().Key("prof-"+prof.ID).Style(card, s.Gap(10)).Children(func() {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text(prof.Name).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
			if m.active {
				components.StatusChip(ts, a.Tr("使用中", "Active"), p.SuccessSurface, p.SuccessSurfaceForeground, p.Success)
			}
			if m.isMihomo && prof.ScriptEnabled {
				components.StatusChip(ts, a.Tr("脚本", "Script"), p.ProgressSurface, p.ProgressSurfaceForeground, p.IconBlue)
			}
			kindLabel := a.Tr("本地", "Local")
			if prof.Kind == "remote" {
				kindLabel = a.Tr("订阅", "Remote")
			}
			components.TagChip(p, ts, kindLabel)
		})

		where := prof.FileName
		if prof.Kind == "remote" {
			where = prof.URL
		}
		ui.Text(where).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))

		components.QuotaBar(p, ts, prof.Usage, "")

		if prof.LastError != "" {
			ui.Box().Style(s.Background(p.DestructiveSurface), s.Radius(theme.RadiusMD), s.Padding(6, 8)).Children(func() {
				ui.Text(prof.LastError).Style(s.FontSize(ts.XS), s.TextColor(p.DestructiveSurfaceFg), s.MaxLines(2))
			})
		}

		ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
			ui.Text(m.updated).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtlest), s.Grow(1))

			id := prof.ID
			if !m.active {
				components.PrimaryActionButton(p, ts, icons.Check, a.Tr("启用", "Use")).OnClick(a.Act(func() {
					a.ActivateProfile(id)
				}))
			}
			if prof.Kind == "remote" {
				components.IconActionButton(p, icons.Refresh, a.Tr("更新订阅", "Refresh")).OnClick(a.Act(func() {
					a.RefreshProfileAsync(id)
				}))
			}
			components.IconActionButton(p, icons.Code, a.Tr("编辑配置", "Edit Config")).OnClick(a.Act(func() {
				a.OpenProfileEditor(id)
			}))
			if m.isMihomo {
				components.IconActionButton(p, icons.Edit, a.Tr("扩展脚本", "Profile Script")).Key("prof-script-" + id).OnClick(a.Act(func() {
					a.OpenProfileScriptEditor(id)
				}))
			}
			components.IconActionButton(p, icons.Sliders, a.Tr("覆写与属性", "Overrides & Info")).OnClick(a.Act(func() {
				a.MetaDraft = prof
				a.ShowMetaModal = true
			}))
			components.IconActionButton(p, icons.Copy, a.Tr("复制一份", "Duplicate")).OnClick(a.Act(func() {
				if _, err := a.PM.Duplicate(id); err != nil {
					a.Notify(err.Error())
					return
				}
				a.Profiles = a.PM.Profiles()
				a.Notify(a.Tr("已复制配置", "Profile duplicated"))
			}))
			if m.canDelete {
				components.IconActionButton(p, icons.Trash, a.Tr("删除", "Delete")).OnClick(a.Act(func() {
					a.DeleteTargetID = id
					a.ShowDeleteAlert = true
				}))
			}
		})
	})
}
