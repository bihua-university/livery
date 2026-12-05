package pages

import (
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// Profiles renders the subscription & local configuration management page.
func Profiles(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale) {
	ui.Column(c).Fill().Padding(16).Gap(12).MinHeight(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			if components.PrimaryActionButton(c, p, s, icons.Download, a.Tr("导入订阅链接", "Import URL")).Clicked() {
				a.ImportURL = ""
				a.ImportName = ""
				a.ImportUA = ""
				a.ShowImportModal = true
			}
			if components.ActionButton(c, p, s, icons.Folder, a.Tr("导入本地文件", "Import File")).Clicked() {
				go a.PickLocalProfile()
			}
			if components.ActionButton(c, p, s, icons.Plus, a.Tr("新建空白配置", "New Blank")).Clicked() {
				a.NewProfileName = ""
				a.ShowNewProfileModal = true
			}
			ui.Spacer(c)
			if components.ActionButton(c.Key("profiles-runtime-preview"), p, s, icons.Code, a.Tr("查看运行配置", "Runtime Config")).Clicked() {
				a.OpenRuntimePreview()
			}
			if components.ActionButton(c, p, s, icons.Refresh, a.Tr("全部更新", "Update All")).Clicked() {
				a.RefreshAllProfilesAsync()
			}
		})

		globalScriptBar(c, a, p, s)

		ui.Scroll(c.Key("profiles-scroll")).TrackScroll(&a.ProfilesScroll).Grow(1).MinHeight(0).Children(func() {
			ui.Grid(c).Columns(2).Gap(12).Children(func() {
				for _, prof := range a.Profiles {
					profileCard(c.Key("prof-"+prof.ID), a, p, s, prof)
				}
			})
		})
	})
}

func globalScriptBar(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale) {
	isMihomo := model.NormalizeCoreType(a.SettingsData.CoreType) == model.CoreMihomo
	ui.Row(c).
		FillWidth().
		Background(p.Card).
		Border(1, p.CardBorder).
		Radius(theme.RadiusXL).
		Padding(10, 14).
		Gap(12).
		AlignItems(ui.Center).
		Children(func() {
			ui.Box(c).
				Size(28, 28).
				Shrink(0).
				Radius(theme.RadiusMD).
				Background(p.Surface).
				Border(1, p.Border).
				Center().
				Children(func() {
					ui.Icon(c, icons.Code).FontSize(14).TextColor(p.ForegroundSubtle)
				})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, a.Tr("全局扩展脚本", "Global Script")).FontSize(s.Base).FontWeight(600).TextColor(p.Foreground).SingleLine()
					switch {
					case !isMihomo:
						components.StatusChip(c, s, a.Tr("仅 Mihomo 生效", "Mihomo only"), p.Tag, p.ForegroundSubtle, p.ForegroundSubtlest)
					case a.SettingsData.GlobalScriptEnabled:
						components.StatusChip(c, s, a.Tr("已启用", "Enabled"), p.SuccessSurface, p.SuccessSurfaceForeground, p.Success)
					default:
						components.StatusChip(c, s, a.Tr("未启用", "Disabled"), p.Tag, p.ForegroundSubtle, p.ForegroundSubtlest)
					}
				})
				desc := a.Tr("通过 JavaScript main(config, profileName) 统一覆写 Mihomo 运行配置，关闭后还原原设置", "Transform Mihomo runtime configs via JavaScript main(config, profileName); disabling restores settings")
				if !isMihomo {
					desc = a.Tr("当前为 sing-box 核心模式，全局与单配置扩展脚本会自动跳过", "Extension scripts are skipped while sing-box core mode is active")
				}
				ui.Text(c, desc).FontSize(s.XS).TextColor(p.ForegroundSubtle).SingleLine()
			})
			ui.Row(c).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
				sw := components.Toggle(c.Key("global-script-toggle"), p, &a.SettingsData.GlobalScriptEnabled).
					Label(a.Tr("启用全局扩展脚本", "Enable Global Script")).
					Disabled(!isMihomo || a.SavingScript || a.IsCoreBusy())
				if sw.Changed() {
					a.SetGlobalScriptEnabled(a.SettingsData.GlobalScriptEnabled)
				}
				if components.ActionButton(c.Key("global-script-edit"), p, s, icons.Edit, a.Tr("编辑脚本", "Edit Script")).
					Disabled(!isMihomo || a.SavingScript).Clicked() {
					a.OpenGlobalScriptEditor()
				}
			})
		})
}

func profileCard(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale, prof model.Profile) {
	active := prof.ID == a.SettingsData.ActiveProfileID
	isMihomo := model.NormalizeCoreType(a.SettingsData.CoreType) == model.CoreMihomo
	box := ui.Column(c).
		Background(p.Card).
		Border(1, p.CardBorder).
		Radius(theme.RadiusXL).
		Padding(16).
		Gap(10)
	if active {
		box.BorderColor(p.Primary).Background(p.CardSelected)
	}
	box.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, prof.Name).FontSize(s.Base).FontWeight(600).TextColor(p.Foreground).Grow(1).SingleLine()
			if active {
				components.StatusChip(c, s, a.Tr("使用中", "Active"), p.SuccessSurface, p.SuccessSurfaceForeground, p.Success)
			}
			if isMihomo && prof.ScriptEnabled {
				components.StatusChip(c, s, a.Tr("脚本", "Script"), p.ProgressSurface, p.ProgressSurfaceForeground, p.IconBlue)
			}
			kindLabel := a.Tr("本地", "Local")
			if prof.Kind == "remote" {
				kindLabel = a.Tr("订阅", "Remote")
			}
			components.TagChip(c, p, s, kindLabel)
		})

		if prof.Kind == "remote" {
			ui.Text(c, prof.URL).FontSize(s.XS).Font(theme.MonoFont()).TextColor(p.ForegroundSubtle).SingleLine()
		} else {
			ui.Text(c, prof.FileName).FontSize(s.XS).Font(theme.MonoFont()).TextColor(p.ForegroundSubtle).SingleLine()
		}

		components.QuotaBar(c, p, s, prof.Usage, "")

		if prof.LastError != "" {
			ui.Box(c).Background(p.DestructiveSurface).Radius(theme.RadiusMD).Padding(6, 8).Children(func() {
				ui.Text(c, prof.LastError).FontSize(s.XS).TextColor(p.DestructiveSurfaceFg).MaxLines(2)
			})
		}

		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, a.Tr("更新于 ", "Updated ")+components.FormatRelativeTime(prof.UpdatedAt, a.SettingsData.Language)).
				FontSize(s.XS).TextColor(p.ForegroundSubtlest).Grow(1)

			if !active {
				id := prof.ID
				components.PrimaryActionButton(c, p, s, icons.Check, a.Tr("启用", "Use")).OnClick(func() {
					a.ActivateProfile(id)
				})
			}
			if prof.Kind == "remote" {
				id := prof.ID
				components.IconActionButton(c, p, icons.Refresh, a.Tr("更新订阅", "Refresh")).OnClick(func() {
					a.RefreshProfileAsync(id)
				})
			}
			id := prof.ID
			components.IconActionButton(c, p, icons.Code, a.Tr("编辑配置", "Edit Config")).OnClick(func() {
				a.OpenProfileEditor(id)
			})
			if isMihomo {
				components.IconActionButton(c.Key("prof-script-"+id), p, icons.Edit, a.Tr("扩展脚本", "Profile Script")).OnClick(func() {
					a.OpenProfileScriptEditor(id)
				})
			}
			profCopy := prof
			components.IconActionButton(c, p, icons.Sliders, a.Tr("覆写与属性", "Overrides & Info")).OnClick(func() {
				a.MetaDraft = profCopy
				a.ShowMetaModal = true
			})
			components.IconActionButton(c, p, icons.Copy, a.Tr("复制一份", "Duplicate")).OnClick(func() {
				if _, err := a.PM.Duplicate(id); err != nil {
					a.Notify(err.Error())
				} else {
					a.Profiles = a.PM.Profiles()
					a.Notify(a.Tr("已复制配置", "Profile duplicated"))
				}
			})
			if len(a.Profiles) > 1 {
				components.IconActionButton(c, p, icons.Trash, a.Tr("删除", "Delete")).OnClick(func() {
					a.DeleteTargetID = id
					a.ShowDeleteAlert = true
				})
			}
		})
	})
}
