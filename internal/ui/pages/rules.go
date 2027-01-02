package pages

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// rulesShown is what the routing rules card shows in place of its list.
type rulesShown uint8

const (
	rulesShowList rulesShown = iota
	rulesLoading
	rulesEmpty
)

// RulesState holds Rules-page-local UI state (search filter, diagnostics modal, and Add Rule drafts).
type RulesState struct {
	Search       *ui.Signal[string]
	ShowAddModal *ui.Signal[bool]
	DraftType    *ui.Signal[string]
	DraftPat     *ui.Signal[string]
	DraftOut     *ui.Signal[string]
	DraftPrep    *ui.Signal[bool]
	Diag         *RulesDiagState
}

// NewRulesState constructs default UI state for the Rules page.
func NewRulesState() *RulesState {
	return &RulesState{
		Search:       ui.NewSignal(""),
		ShowAddModal: ui.NewSignal(false),
		DraftType:    ui.NewSignal("domain_suffix"),
		DraftPat:     ui.NewSignal(""),
		DraftOut:     ui.NewSignal("direct"),
		DraftPrep:    ui.NewSignal(true),
		Diag:         NewRulesDiagState(),
	}
}

// Rules renders custom override rules and active Mihomo routing rules with fresh standalone page state.
func Rules(a *app.App, p theme.Palette, ts theme.TypeScale) {
	RulesWith(a, nil, p, ts)
}

// RulesWith renders custom override rules and active Mihomo routing rules.
func RulesWith(a *app.App, rst *RulesState, p theme.Palette, ts theme.TypeScale) {
	if rst == nil {
		rst = NewRulesState()
	}
	// The page loads the rules it shows while it shows them, and again as they go stale.
	ui.WatchFunc(a.Rev, func(_, _ uint64) {
		if a.SyncRulesForView() {
			a.Touch()
		}
	}, nil)

	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(toolbarStyle).Children(func() {
			components.SearchField(rst.Search, a.Tr("搜索规则类型、内容或出站...", "Search rule type, pattern, or outbound...")).
				Key("rule-search").Style(s.Width(280))
			ui.Spacer()
			components.IconActionButton(p, icons.Refresh, a.Tr("刷新规则", "Refresh Rules")).
				Disabled(live(a, func() bool { return a.RulesLoading })).
				OnClick(a.Act(a.RefreshRulesNow))
			components.ActionButton(p, ts, icons.Zap, a.Tr("分流与 DNS 诊断", "DNS & Rule Test")).
				Key("open-rules-diag").
				OnClick(func() { rst.Diag.OpenModal() })
			components.PrimaryActionButton(p, ts, icons.Plus, a.Tr("添加自定义规则", "Add Custom Rule")).OnClick(func() {
				rst.DraftType.Set("domain_suffix")
				rst.DraftPat.Set("")
				rst.DraftOut.Set("direct")
				rst.DraftPrep.Set(true)
				rst.ShowAddModal.Set(true)
			})
		})

		ui.Show(live(a, func() bool { return len(a.SettingsData.CustomRules) > 0 }), func() {
			customRulesCard(a, p, ts)
		})

		filtered := ui.NewMemoFunc(live(a, func() []model.RuleEntry { return filteredRules(a, rst.Search.Get()) }), nil)
		components.ListCard(p, ts,
			a.Tr("生效路由规则", "Active Routing Rules"),
			func() {
				ui.Show(live(a, func() bool { return a.RulesLoading && a.IsRulesLoaded() }), func() {
					ui.Spinner().Style(s.FontSize(13), s.TextColor(p.Primary)).Label(a.Tr("正在刷新规则", "Refreshing rules"))
				})
				ui.Show(live(a, a.IsRulesLoaded), func() {
					ui.Text(func() string { return fmt.Sprintf("%d %s", len(filtered.Get()), a.Tr("条", "rules")) }).
						Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle))
				})
			},
			func() {
				ui.DynamicOn(live(a, func() rulesShown {
					switch {
					case a.RulesLoading && !a.IsRulesLoaded():
						return rulesLoading
					case len(filtered.Get()) == 0:
						return rulesEmpty
					}
					return rulesShowList
				}), func(shown rulesShown) {
					switch shown {
					case rulesLoading:
						components.LoadingState(p, ts,
							a.Tr("正在加载分流规则...", "Loading routing rules..."),
							a.Tr("按需读取当前配置与核心生效规则", "Loading active profile and core rules on demand"))
					case rulesEmpty:
						components.EmptyState(p, ts, icons.Rules, a.Tr("暂无匹配规则", "No matching rules"), "", nil)
					default:
						rulesList(a, p, ts, filtered)
					}
				})
			},
		).Style(s.Grow(1), s.MinHeight(0))
	})

	addRuleModal(a, rst, p, ts)
	rulesDiagModal(a, rst.Diag, p, ts)
}

// ruleRow is a routing rule as the list shows it, keyed by what it matches and how many equal
// rules came before it, so that filtering keeps the rows of the rules that stay.
type ruleRow struct {
	key  string
	rule model.RuleEntry
}

func rulesList(a *app.App, p theme.Palette, ts theme.TypeScale, filtered *ui.Memo[[]model.RuleEntry]) {
	rows := func() []ruleRow {
		rules := filtered.Get()
		out := make([]ruleRow, len(rules))
		seen := make(map[model.RuleEntry]int, len(rules))
		for i, r := range rules {
			out[i] = ruleRow{fmt.Sprintf("%s-%s-%s-%d", r.Type, r.Payload, r.Proxy, seen[r]), r}
			seen[r]++
		}
		return out
	}
	key := func(r ruleRow) string { return r.key }
	mono := s.Of(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.SingleLine(true))
	rowStyle := s.Of(s.Padding(8, 14), s.Gap(10), s.Hover(s.Background(p.SurfaceHover)))
	ui.List(rows, key, func(row ruleRow, _ ui.ListRow) {
		r := row.rule
		ui.Row().Style(rowStyle).Children(func() {
			components.TagChip(p, ts, r.Type).Style(s.NoShrink(true))
			ui.Text(r.Payload).Style(mono, s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0))
			ui.Text(r.Proxy).Style(mono, s.FontWeight(s.Medium), s.TextColor(ruleOutboundColor(p, r.Proxy)))
		})
	}).Key("rules-list").Style(s.Grow(1))
}

func ruleOutboundColor(p theme.Palette, outbound string) s.Color {
	switch {
	case strings.EqualFold(outbound, "direct"):
		return p.Success
	case strings.EqualFold(outbound, "reject"), strings.EqualFold(outbound, "block"):
		return p.Destructive
	default:
		return p.IconBlue
	}
}

func customRulesCard(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.ListCard(p, ts,
		a.Tr("自定义覆写规则", "Custom Override Rules"),
		func() {
			ui.Text(live(a, func() string { return fmt.Sprintf("%d", len(a.SettingsData.CustomRules)) })).
				Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		},
		func() {
			rowStyle := s.Of(
				s.Width(s.Fill),
				s.Padding(8, 14),
				s.Gap(10),
				s.Hover(s.Background(p.SurfaceHover)),
			)
			deleteStyle := s.Of(
				s.Width(28),
				s.Height(28),
				s.NoShrink(true),
				s.Radius(theme.RadiusMD),
				s.Cursor(s.CursorPointer),
				s.TextColor(p.ForegroundSubtle),
				s.Hover(s.Background(p.DestructiveSurface), s.TextColor(p.Destructive)),
			)
			mono := s.Of(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.SingleLine(true))
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.For(live(a, func() []ruleRowCustom {
					out := make([]ruleRowCustom, len(a.SettingsData.CustomRules))
					for i, r := range a.SettingsData.CustomRules {
						out[i] = ruleRowCustom{
							id:        r.ID,
							matchType: r.MatchType,
							pattern:   r.Pattern,
							outbound:  r.Outbound,
							prepend:   r.Prepend,
						}
					}
					return out
				}), func(r ruleRowCustom) string { return r.id }, func(r ruleRowCustom) {
					customRuleRow(a, p, ts, rowStyle, deleteStyle, mono, r)
				})
			})
		},
	).Style(s.Width(s.Fill))
}

// ruleRowCustom holds the immutable identity and display fields of a custom rule row.
// Enabled is mirrored reactively inside customRuleRow so toggling preserves switch animation and focus.
type ruleRowCustom struct {
	id        string
	matchType string
	pattern   string
	outbound  string
	prepend   bool
}

func customRuleRow(a *app.App, p theme.Palette, ts theme.TypeScale, rowStyle, deleteStyle, mono s.Attr, r ruleRowCustom) {
	id := r.id
	saving := live(a, func() bool { return a.SavingPreference })
	ui.Row().Key("crule-" + id).Style(rowStyle).Children(func() {
		enabled := components.Mirror(a, func() bool {
			for _, cur := range a.SettingsData.CustomRules {
				if cur.ID == id {
					return cur.Enabled
				}
			}
			return false
		})
		components.Toggle(p, enabled).Key("crule-sw-" + id).Label(r.pattern).
			Disabled(saving).
			OnChange(a.Act(func() {
				a.ToggleCustomRule(id, enabled.Peek())
			}))
		prio := a.Tr("前置", "Prepend")
		if !r.prepend {
			prio = a.Tr("追加", "Append")
		}
		components.TagChip(p, ts, prio)
		components.TagChip(p, ts, r.matchType)
		ui.Text(r.pattern).Style(mono, s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0))
		ui.Text(r.outbound).Style(mono, s.FontWeight(s.Medium), s.TextColor(ruleOutboundColor(p, r.outbound)))
		delLabel := a.Tr("删除", "Delete")
		ui.ButtonBase().Style(deleteStyle).Label(delLabel).Tooltip(delLabel).
			Disabled(saving).
			OnClick(a.Act(func() {
				a.DeleteCustomRule(id)
			})).Children(func() {
			ui.Icon(icons.Trash).Style(s.FontSize(14))
		})
	})
}

func addRuleModal(a *app.App, rst *RulesState, p theme.Palette, ts theme.TypeScale) {
	components.SignalModalShell(p, rst.ShowAddModal, 440, func() {
		ui.Text(a.Tr("添加自定义规则", "Add Custom Rule")).Style(modalTitle(p, ts))
		ui.Column().Style(s.Gap(10)).Children(func() {
			ui.Text(a.Tr("匹配类型", "Match Type")).Style(fieldLabel(p, ts))
			ui.Select(rst.DraftType, []string{
				"domain_suffix", "domain", "domain_keyword", "ip_cidr", "process_name",
			}).Key("rule-type-sel").Style(s.Width(s.Fill))

			ui.Text(a.Tr("匹配内容 (支持逗号分隔多个)", "Pattern (comma-separated allowed)")).Style(fieldLabel(p, ts))
			components.TextField(rst.DraftPat, "example.com, openai.com", nil).Key("rule-pat-in").AutoFocus().Style(s.Width(s.Fill))

			ui.Text(a.Tr("目标出站 (proxy / direct / block / 组名)", "Target Outbound")).Style(fieldLabel(p, ts))
			components.TextField(rst.DraftOut, "direct", nil).Key("rule-out-in").Style(s.Width(s.Fill))

			ui.Checkbox(rst.DraftPrep, a.Tr("优先于订阅规则匹配 (前置)", "Higher priority than profile rules (Prepend)")).Key("rule-prep-cb")
		})
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("取消", "Cancel")).OnClick(func() {
				rst.ShowAddModal.Set(false)
			})
			components.PrimaryActionButton(p, ts, icons.Plus, a.Tr("添加并应用", "Add & Apply")).
				Disabled(live(a, func() bool { return a.SavingPreference })).
				OnClick(a.Act(func() {
					pat := strings.TrimSpace(rst.DraftPat.Peek())
					out := strings.TrimSpace(rst.DraftOut.Peek())
					if pat == "" || out == "" {
						a.Notify(a.Tr("请填写匹配内容与目标出站", "Pattern and outbound are required"))
						return
					}
					a.AddCustomRule(model.CustomRule{
						Enabled:   true,
						MatchType: rst.DraftType.Peek(),
						Pattern:   pat,
						Outbound:  out,
						Prepend:   rst.DraftPrep.Peek(),
					}, func() {
						rst.ShowAddModal.Set(false)
					})
				}))
		})
	})
}

func filteredRules(a *app.App, query string) []model.RuleEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return a.Rules
	}
	var out []model.RuleEntry
	for _, r := range a.Rules {
		if strings.Contains(strings.ToLower(r.Type), q) ||
			strings.Contains(strings.ToLower(r.Payload), q) ||
			strings.Contains(strings.ToLower(r.Proxy), q) {
			out = append(out, r)
		}
	}
	return out
}
