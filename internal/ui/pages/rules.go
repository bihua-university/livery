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

// Rules renders custom override rules and active Mihomo routing rules.
func Rules(a *app.App, p theme.Palette, ts theme.TypeScale) {
	// The page loads the rules it shows while it shows them, and again as they go stale.
	ui.WatchFunc(a.Rev, func(_, _ uint64) {
		if a.SyncRulesForView() {
			a.Touch()
		}
	}, nil)

	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(toolbarStyle).Children(func() {
			search, commit := components.Field(a, &a.RuleSearch)
			ui.SearchField(search).OnChange(commit).
				Placeholder(a.Tr("搜索规则类型、内容或出站...", "Search rule type, pattern, or outbound...")).
				Key("rule-search").Style(s.Width(280))
			ui.Spacer()
			components.IconActionButton(p, icons.Refresh, a.Tr("刷新规则", "Refresh Rules")).
				Disabled(live(a, func() bool { return a.RulesLoading })).
				OnClick(a.Act(a.RefreshRulesNow))
			components.PrimaryActionButton(p, ts, icons.Plus, a.Tr("添加自定义规则", "Add Custom Rule")).OnClick(a.Act(func() {
				a.DraftRuleType = "domain_suffix"
				a.DraftRulePat = ""
				a.DraftRuleOut = "direct"
				a.DraftRulePrep = true
				a.ShowRuleModal = true
			}))
		})

		ui.Show(live(a, func() bool { return len(a.SettingsData.CustomRules) > 0 }), func() {
			customRulesCard(a, p, ts)
		})

		filtered := ui.NewMemoFunc(live(a, func() []model.RuleEntry { return filteredRules(a) }), nil)
		ui.Column().Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Background(p.Card),
			s.BorderWidth(1),
			s.BorderColor(p.CardBorder),
			s.Radius(theme.RadiusXL),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.Row().Style(
				s.Padding(12, 14, 6, 14),
				s.Gap(8),
			).Children(func() {
				ui.Text(a.Tr("生效路由规则", "Active Routing Rules")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
				ui.Show(live(a, func() bool { return a.RulesLoading && a.IsRulesLoaded() }), func() {
					ui.Spinner().Style(s.FontSize(13), s.TextColor(p.Primary)).Label(a.Tr("正在刷新规则", "Refreshing rules"))
				})
				ui.Show(live(a, a.IsRulesLoaded), func() {
					ui.Text(func() string { return fmt.Sprintf("%d %s", len(filtered.Get()), a.Tr("条", "rules")) }).
						Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle))
				})
			})
			ui.DynamicOn(live(a, func() rulesShown {
				switch {
				case a.RulesLoading && !a.IsRulesLoaded():
					return rulesLoading
				case len(filteredRules(a)) == 0:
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
		})
	})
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
	rowStyle := s.Of(s.Padding(7, 14), s.Gap(10), s.Hover(s.Background(p.SurfaceHover)))
	ui.List(rows, key, func(row ruleRow, _ ui.ListRow) {
		r := row.rule
		ui.Row().Style(rowStyle).Children(func() {
			components.TagChip(p, ts, r.Type).Style(s.NoShrink(true))
			ui.Text(r.Payload).Style(mono, s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0))
			ui.Text(r.Proxy).Style(mono, s.FontWeight(s.Medium), s.TextColor(ruleOutboundColor(p, r.Proxy)))
		})
	}).Key("rules-list").Style(s.Grow(1), s.Padding(2, 0, 6, 0))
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
	ui.Column().Style(
		s.Width(s.Fill),
		s.Background(p.Card),
		s.BorderWidth(1),
		s.BorderColor(p.CardBorder),
		s.Radius(theme.RadiusXL),
		s.Padding(0, 0, 6, 0),
		s.Overflow(s.Clip),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(12, 14, 6, 14), s.Gap(8)).Children(func() {
			ui.Text(a.Tr("自定义覆写规则", "Custom Override Rules")).Style(
				s.FontSize(ts.Base),
				s.FontWeight(s.Semibold),
				s.TextColor(p.Foreground),
				s.Grow(1),
				s.SingleLine(true),
			)
			ui.Text(live(a, func() string { return fmt.Sprintf("%d", len(a.SettingsData.CustomRules)) })).
				Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		})
		rowStyle := s.Of(
			s.Width(s.Fill),
			s.Padding(7, 14),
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
					out[i] = ruleRowCustom{i, r}
				}
				return out
			}), func(r ruleRowCustom) string { return r.rule.ID }, func(r ruleRowCustom) {
				customRuleRow(a, p, ts, rowStyle, deleteStyle, mono, r)
			})
		})
	})
}

// ruleRowCustom is a custom rule with its place among them.
type ruleRowCustom struct {
	index int
	rule  model.CustomRule
}

func customRuleRow(a *app.App, p theme.Palette, ts theme.TypeScale, rowStyle, deleteStyle, mono s.Attr, cr ruleRowCustom) {
	r, idx := cr.rule, cr.index
	ui.Row().Key("crule-" + r.ID).Style(rowStyle).Children(func() {
		enabled := ui.NewSignal(r.Enabled)
		components.Toggle(p, enabled).Key("crule-sw-" + r.ID).Label(r.Pattern).OnChange(a.Act(func() {
			if idx >= len(a.SettingsData.CustomRules) || a.SettingsData.CustomRules[idx].ID != r.ID {
				return
			}
			a.SettingsData.CustomRules[idx].Enabled = enabled.Peek()
			_ = a.PM.SaveSettings(a.SettingsData)
			a.ReloadRulesFromActiveProfile()
			a.ApplyProfileChanges()
		}))
		prio := a.Tr("前置", "Prepend")
		if !r.Prepend {
			prio = a.Tr("追加", "Append")
		}
		components.TagChip(p, ts, prio)
		components.TagChip(p, ts, r.MatchType)
		ui.Text(r.Pattern).Style(mono, s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0))
		ui.Text(r.Outbound).Style(mono, s.FontWeight(s.Medium), s.TextColor(ruleOutboundColor(p, r.Outbound)))
		delLabel := a.Tr("删除", "Delete")
		ui.ButtonBase().Style(deleteStyle).Label(delLabel).Tooltip(delLabel).OnClick(a.Act(func() {
			a.DeleteCustomRuleAt(idx)
		})).Children(func() {
			ui.Icon(icons.Trash).Style(s.FontSize(14))
		})
	})
}

func filteredRules(a *app.App) []model.RuleEntry {
	q := strings.ToLower(strings.TrimSpace(a.RuleSearch))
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
