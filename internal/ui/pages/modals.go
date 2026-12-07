package pages

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// Modals renders all modal dialogs and confirmation alerts, each showing while the App asks
// for it.
func Modals(a *app.App, p theme.Palette, ts theme.TypeScale) {
	importModal(a, p, ts)
	newProfileModal(a, p, ts)
	editorModal(a, p, ts)
	metaModal(a, p, ts)
	ruleModal(a, p, ts)
	connDetailModal(a, p, ts)
	qualityModal(a, p, ts)

	ui.AlertDialog(components.Synced(a, &a.ShowDeleteAlert),
		a.Tr("删除配置", "Delete Profile"),
		a.Tr("确定要删除此配置文件吗？此操作无法撤销。", "Are you sure you want to delete this profile? This cannot be undone."),
		ui.AlertButton{Label: a.Tr("取消", "Cancel")},
		ui.AlertButton{Label: a.Tr("删除", "Delete"), OnClick: a.Act(func() {
			if err := a.PM.Delete(a.DeleteTargetID); err != nil {
				a.Notify(err.Error())
				return
			}
			a.Profiles = a.PM.Profiles()
			a.SettingsData = a.PM.Settings()
			a.Notify(a.Tr("已删除配置", "Profile deleted"))
		})},
	)
}

// modalTitle is the look of a modal's title.
func modalTitle(p theme.Palette, ts theme.TypeScale) s.Attr {
	return s.Of(s.FontSize(ts.LG), s.FontWeight(s.Semibold), s.TextColor(p.Foreground))
}

// fieldLabel is the look of the label above a field of a modal.
func fieldLabel(p theme.Palette, ts theme.TypeScale) s.Attr {
	return s.Of(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
}

func importModal(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.ModalShell(a, p, &a.ShowImportModal, 460, func() {
		ui.Text(a.Tr("导入订阅链接", "Import Subscription URL")).Style(modalTitle(p, ts))
		ui.Column().Style(s.Gap(8)).Children(func() {
			ui.Text(a.Tr("订阅链接 (支持 sing-box JSON / Clash YAML / Base64)", "Subscription URL (sing-box JSON / Clash YAML / Base64)")).Style(fieldLabel(p, ts))
			components.TextField(a, &a.ImportURL, "https://example.com/sub", nil).Key("imp-url").AutoFocus().Style(s.Width(s.Fill))

			ui.Text(a.Tr("配置名称 (可选)", "Profile Name (optional)")).Style(fieldLabel(p, ts))
			components.TextField(a, &a.ImportName, a.Tr("留空则自动识别", "Auto-detect if blank"), nil).Key("imp-name").Style(s.Width(s.Fill))

			ui.Text("User-Agent").Style(fieldLabel(p, ts))
			uaPlaceholder := "mihomo/1.19.0 (clash.meta; Livery)"
			if model.NormalizeCoreType(a.SettingsData.CoreType) == model.CoreSingBox {
				uaPlaceholder = "sing-box 1.11.0 (Livery)"
			}
			components.TextField(a, &a.ImportUA, uaPlaceholder, nil).Key("imp-ua").Style(s.Width(s.Fill))

			components.Checkbox(a, "imp-proxy", &a.ImportUseProxy, a.Tr("通过当前本地代理端口下载", "Download via local proxy port"), nil)
		})
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("取消", "Cancel")).OnClick(a.Act(func() {
				a.ShowImportModal = false
			}))
			label := live(a, func() string {
				if a.Importing {
					return a.Tr("下载中...", "Importing...")
				}
				return a.Tr("导入", "Import")
			})
			components.PrimaryActionButton(p, ts, icons.Download, label).
				Disabled(live(a, func() bool { return a.Importing })).
				OnClick(a.Act(func() {
					u, name, ua, useP := a.ImportURL, a.ImportName, a.ImportUA, a.ImportUseProxy
					a.Importing = true
					go func() {
						prof, err := a.PM.ImportRemote(context.Background(), name, u, ua, useP)
						a.UpdateUI(func() {
							a.Importing = false
							if err != nil {
								a.Notify(a.Tr("导入失败: ", "Import failed: ") + err.Error())
								return
							}
							a.Profiles = a.PM.Profiles()
							a.ShowImportModal = false
							a.ActivateProfile(prof.ID)
						})
					}()
				}))
		})
	})
}

func newProfileModal(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.ModalShell(a, p, &a.ShowNewProfileModal, 380, func() {
		ui.Text(a.Tr("新建空白配置", "New Blank Profile")).Style(modalTitle(p, ts))
		components.TextField(a, &a.NewProfileName, a.Tr("配置名称", "Profile name"), nil).Key("new-prof-name").AutoFocus().Style(s.Width(s.Fill))
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("取消", "Cancel")).OnClick(a.Act(func() {
				a.ShowNewProfileModal = false
			}))
			components.PrimaryActionButton(p, ts, icons.Plus, a.Tr("创建", "Create")).OnClick(a.Act(func() {
				prof, err := a.PM.CreateBlank(a.NewProfileName)
				if err != nil {
					a.Notify(err.Error())
					return
				}
				a.Profiles = a.PM.Profiles()
				a.ShowNewProfileModal = false
				a.OpenProfileEditor(prof.ID)
			}))
		})
	})
}

func editorModal(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.ModalShell(a, p, &a.ShowEditorModal, 780, func() {
		isScript := a.EditorKind == app.EditorGlobalScript || a.EditorKind == app.EditorProfileScript
		readOnly := a.EditorReadOnly
		saving := live(a, func() bool { return a.SavingEditor })

		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text(live(a, func() string { return a.EditorTitle })).Style(modalTitle(p, ts), s.Grow(1))
			if isScript {
				components.Checkbox(a, "editor-script-enable", &a.EditorScriptEnabled, a.Tr("启用脚本", "Enable script"), nil).Disabled(saving)
			}
		})
		ui.Show(live(a, func() bool { return a.EditorError != "" }), func() {
			ui.Box().Style(s.Width(s.Fill), s.Background(p.DestructiveSurface), s.Radius(theme.RadiusMD), s.Padding(8, 10)).Children(func() {
				ui.Text(live(a, func() string { return a.EditorError })).
					Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.DestructiveSurfaceFg), s.MaxLines(4))
			})
		})
		ui.Box().Key("editor-box").Style(
			s.Height(420),
			s.Width(s.Fill),
			s.Radius(theme.RadiusXL),
			s.BorderWidth(1),
			s.BorderColor(p.Border),
			s.Overflow(s.Clip),
		).Children(func() {
			// A script imported from a file replaces the editor's state: the view follows it.
			ui.DynamicOn(live(a, func() *editor.State { return a.EditorState }), func(st *editor.State) {
				if st == nil {
					return
				}
				st.ReadOnly = readOnly
				editor.View(st).Key("editor-view").Style(s.Width(s.Fill), s.Height(s.Fill))
			})
		})
		components.ModalActions(func() {
			if isScript {
				components.ActionButton(p, ts, icons.Folder, a.Tr("从文件导入", "Import File")).Key("editor-import-file").
					Disabled(saving).
					OnClick(func() { go a.ImportScriptFileIntoEditor() })
				ui.Spacer()
			}
			components.ActionButton(p, ts, nil, a.Tr("关闭", "Close")).Key("editor-close").OnClick(a.Act(func() {
				a.ShowEditorModal = false
			}))
			if !readOnly {
				label := live(a, func() string {
					if a.SavingEditor {
						return a.Tr("校验中...", "Validating...")
					}
					return a.Tr("校验并保存", "Validate & Save")
				})
				components.PrimaryActionButton(p, ts, icons.Check, label).Key("editor-save").
					Disabled(saving).
					OnClick(a.Act(a.SaveEditorProfileAsync))
			}
		}).Style(s.Width(s.Fill))
	})
}

func metaModal(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.ModalShell(a, p, &a.ShowMetaModal, 480, func() {
		ui.Text(a.Tr("配置属性与覆写", "Profile Properties & Overrides")).Style(modalTitle(p, ts))
		ui.Column().Style(s.Gap(10)).Children(func() {
			ui.Text(a.Tr("名称", "Name")).Style(fieldLabel(p, ts))
			components.TextField(a, &a.MetaDraft.Name, "", nil).Key("meta-name").Style(s.Width(s.Fill))

			if a.MetaDraft.Kind == "remote" {
				ui.Text(a.Tr("订阅链接", "Subscription URL")).Style(fieldLabel(p, ts))
				components.TextField(a, &a.MetaDraft.URL, "", nil).Key("meta-url").Style(s.Width(s.Fill))

				components.Checkbox(a, "meta-autoup", &a.MetaDraft.AutoUpdate, a.Tr("定期自动更新订阅", "Auto-update subscription"), nil)
				components.Checkbox(a, "meta-proxyup", &a.MetaDraft.UseProxyUpdate, a.Tr("通过本地代理端口更新", "Update via local proxy"), nil)
			}

			ui.Divider()
			ui.Text(a.Tr("运行时覆写 (Mixin)", "Runtime Overrides (Mixin)")).Style(s.FontSize(ts.SM), s.FontWeight(s.Semibold), s.TextColor(p.Foreground))
			components.Checkbox(a, "meta-ov-in", &a.MetaDraft.Override.OverrideInbounds, a.Tr("接管 Mixed 入站端口与局域网设置", "Override mixed inbound & LAN settings"), nil)
			components.Checkbox(a, "meta-ov-api", &a.MetaDraft.Override.InjectClashAPI, a.Tr("注入 Clash API 控制器 (用于测速与监控)", "Inject Clash API controller (telemetry & delay test)"), nil)
			components.Checkbox(a, "meta-ov-log", &a.MetaDraft.Override.OverrideLog, a.Tr("应用全局日志级别设置", "Apply global log level"), nil)

			ui.Text(a.Tr("自定义 JSON/YAML Merge Patch (可选)", "Custom JSON/YAML Merge Patch (optional)")).Style(fieldLabel(p, ts))
			patch, commit := components.Field(a, &a.MetaDraft.Override.PatchJSON)
			ui.TextArea(patch).OnChange(commit).Placeholder(`{"dns": {"strategy": "prefer_ipv4"}}`).Key("meta-patch").Style(s.Height(90), s.Width(s.Fill))
		})
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("取消", "Cancel")).OnClick(a.Act(func() {
				a.ShowMetaModal = false
			}))
			components.PrimaryActionButton(p, ts, icons.Check, a.Tr("保存", "Save")).OnClick(a.Act(func() {
				if err := a.PM.UpdateProfileMeta(a.MetaDraft); err != nil {
					a.Notify(err.Error())
					return
				}
				a.Profiles = a.PM.Profiles()
				a.ShowMetaModal = false
				a.Notify(a.Tr("配置属性已保存", "Profile updated"))
				if a.MetaDraft.ID == a.SettingsData.ActiveProfileID && a.CoreInfo.Status == model.CoreRunning {
					a.ApplyProfileChanges()
				}
			}))
		})
	})
}

func ruleModal(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.ModalShell(a, p, &a.ShowRuleModal, 440, func() {
		ui.Text(a.Tr("添加自定义规则", "Add Custom Rule")).Style(modalTitle(p, ts))
		ui.Column().Style(s.Gap(10)).Children(func() {
			ui.Text(a.Tr("匹配类型", "Match Type")).Style(fieldLabel(p, ts))
			ruleType, commitType := components.Field(a, &a.DraftRuleType)
			ui.Select(ruleType, []string{
				"domain_suffix", "domain", "domain_keyword", "ip_cidr", "process_name",
			}).OnChange(commitType).Key("rule-type-sel").Style(s.Width(s.Fill))

			ui.Text(a.Tr("匹配内容 (支持逗号分隔多个)", "Pattern (comma-separated allowed)")).Style(fieldLabel(p, ts))
			components.TextField(a, &a.DraftRulePat, "example.com, openai.com", nil).Key("rule-pat-in").AutoFocus().Style(s.Width(s.Fill))

			ui.Text(a.Tr("目标出站 (proxy / direct / block / 组名)", "Target Outbound")).Style(fieldLabel(p, ts))
			components.TextField(a, &a.DraftRuleOut, "direct", nil).Key("rule-out-in").Style(s.Width(s.Fill))

			components.Checkbox(a, "rule-prep-cb", &a.DraftRulePrep, a.Tr("优先于订阅规则匹配 (前置)", "Higher priority than profile rules (Prepend)"), nil)
		})
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("取消", "Cancel")).OnClick(a.Act(func() {
				a.ShowRuleModal = false
			}))
			components.PrimaryActionButton(p, ts, icons.Plus, a.Tr("添加并应用", "Add & Apply")).
				Disabled(live(a, func() bool { return a.SavingPreference })).
				OnClick(a.Act(func() {
					if strings.TrimSpace(a.DraftRulePat) == "" || strings.TrimSpace(a.DraftRuleOut) == "" {
						a.Notify(a.Tr("请填写匹配内容与目标出站", "Pattern and outbound are required"))
						return
					}
					a.AddCustomRule(model.CustomRule{
						Enabled:   true,
						MatchType: a.DraftRuleType,
						Pattern:   strings.TrimSpace(a.DraftRulePat),
						Outbound:  strings.TrimSpace(a.DraftRuleOut),
						Prepend:   a.DraftRulePrep,
					})
				}))
		})
	})
}

// selectedConnection returns the connection the details modal is about, active or closed.
func selectedConnection(a *app.App) (model.Connection, bool) {
	for i := range a.Conns {
		if a.Conns[i].ID == a.SelectedConnID {
			return a.Conns[i], true
		}
	}
	for i := range a.ClosedConns {
		if a.ClosedConns[i].ID == a.SelectedConnID {
			return a.ClosedConns[i], true
		}
	}
	return model.Connection{}, false
}

func connDetailModal(a *app.App, p theme.Palette, ts theme.TypeScale) {
	// The modal closes once its connection is gone from both lists.
	ui.Watch(live(a, func() bool {
		if !a.ShowConnModal {
			return false
		}
		_, ok := selectedConnection(a)
		return !ok
	}), func(gone, _ bool) {
		if gone {
			a.ShowConnModal = false
			a.Touch()
		}
	})
	components.ModalShell(a, p, &a.ShowConnModal, 520, func() {
		conn, _ := selectedConnection(a)
		// Its traffic keeps counting while the modal shows.
		traffic := live(a, func() string {
			c, ok := selectedConnection(a)
			if !ok {
				c = conn
			}
			return fmt.Sprintf("↓ %s  ↑ %s", components.FormatBytes(c.Download), components.FormatBytes(c.Upload))
		})
		ui.Text(a.Tr("连接详情", "Connection Details")).Style(modalTitle(p, ts))
		ui.Column().Style(s.Gap(8)).Children(func() {
			components.KeyValueRow(p, ts, "ID", conn.ID, true)
			components.KeyValueRow(p, ts, a.Tr("域名", "Host"), conn.Metadata.Host, true)
			components.KeyValueRow(p, ts, a.Tr("目标 IP", "Destination"), conn.Metadata.DestinationIP+":"+conn.Metadata.DestinationPort, true)
			components.KeyValueRow(p, ts, a.Tr("来源", "Source"), conn.Metadata.SourceIP+":"+conn.Metadata.SourcePort, true)
			components.KeyValueRow(p, ts, a.Tr("协议", "Network/Type"), conn.Metadata.Network+" / "+conn.Metadata.Type, true)
			if conn.Metadata.ProcessPath != "" {
				components.KeyValueRow(p, ts, a.Tr("进程", "Process"), filepath.Base(conn.Metadata.ProcessPath), true)
			}
			components.KeyValueRow(p, ts, a.Tr("匹配规则", "Rule"), conn.Rule+" ("+conn.RulePayload+")", true)
			components.KeyValueRow(p, ts, a.Tr("代理链", "Chains"), strings.Join(conn.Chains, " → "), true)
			components.KeyValueRow(p, ts, a.Tr("流量", "Traffic"), traffic, true)
		})
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("关闭窗口", "Close")).OnClick(a.Act(func() {
				a.ShowConnModal = false
			}))
			if a.ConnFilterTab == 0 {
				id := conn.ID
				components.PrimaryActionButton(p, ts, icons.X, a.Tr("断开此连接", "Close Connection")).OnClick(a.Act(func() {
					a.ShowConnModal = false
					go func() {
						_ = a.APIClient().CloseConnection(context.Background(), id)
					}()
				}))
			}
		})
	})
}
