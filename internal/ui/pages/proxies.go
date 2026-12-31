package pages

import (
	"cmp"
	"context"
	"slices"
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

// proxiesShown is what the proxies page shows under its toolbar.
type proxiesShown uint8

const (
	proxiesStopped proxiesShown = iota
	proxiesLoading
	proxiesGroups
)

// Proxies renders the proxy toolbar and two-column accordion proxy group cards.
func Proxies(a *app.App, p theme.Palette, ts theme.TypeScale) {
	// The first group starts open while none is.
	ui.Watch(live(a, func() string {
		if len(a.ExpandedGroups) > 0 || a.CoreInfo.Status != model.CoreRunning {
			return ""
		}
		if groups := a.OrderedGroups(); len(groups) > 0 {
			return groups[0].Name
		}
		return ""
	}), func(first, _ string) {
		if first == "" {
			return
		}
		if a.ExpandedGroups == nil {
			a.ExpandedGroups = make(map[string]bool)
		}
		a.ExpandedGroups[first] = true
		a.Touch()
	})

	ui.Column().Style(pageStyle).Children(func() {
		proxiesToolbar(a, p, ts)

		ui.DynamicOn(live(a, func() proxiesShown {
			switch {
			case a.CoreInfo.Status != model.CoreRunning:
				return proxiesStopped
			case len(a.Groups) == 0:
				return proxiesLoading
			}
			return proxiesGroups
		}), func(shown proxiesShown) {
			switch shown {
			case proxiesStopped:
				coreStoppedState(a, p, ts, icons.Proxies,
					a.Tr("启动核心后可在此切换策略组与测试节点延迟。", "Start the core to switch outbound groups and measure node latency."))
			case proxiesLoading:
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					ui.Spinner()
					ui.Text(a.Tr("正在读取代理策略组...", "Loading proxy groups...")).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
				})
			default:
				proxyGroups(a, p, ts)
			}
		})
	})
}

func proxiesToolbar(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.Row().Style(toolbarStyle).Children(func() {
		components.SegmentedValue(a, p, ts, live(a, func() model.ProxyMode { return a.SettingsData.ProxyMode }), []components.SegmentOption[model.ProxyMode]{
			{Value: model.ModeRule, Label: a.Tr("规则模式", "Rule")},
			{Value: model.ModeGlobal, Label: a.Tr("全局模式", "Global")},
			{Value: model.ModeDirect, Label: a.Tr("直连模式", "Direct")},
		}, a.SetProxyMode).Key("px-mode-seg")

		search, commitSearch := components.Field(a, &a.ProxySearch)
		ui.SearchField(search).OnChange(commitSearch).
			Placeholder(a.Tr("搜索分组、节点或协议...", "Search groups or nodes...")).
			Key("proxy-search").Style(s.Width(220))

		sort, commitSort := components.Field(a, &a.ProxySort)
		components.Segmented(p, ts, sort, []string{a.Tr("默认", "Default"), a.Tr("延迟", "Latency"), a.Tr("名称", "Name")}).
			Key("px-sort-seg").OnChange(commitSort)

		hide := components.Mirror(a, func() bool { return a.SettingsData.HideTimedOutNodes })
		ui.Checkbox(hide, a.Tr("隐藏超时节点", "Hide timed-out nodes")).Key("px-hide-timeouts").
			Disabled(live(a, func() bool { return a.SavingPreference })).
			OnChange(a.Act(func() {
				on := hide.Peek()
				a.SavePreference(func(s *model.AppSettings) { s.HideTimedOutNodes = on }, nil)
			}))

		ui.Spacer()

		ui.Show(live(a, func() bool { return a.CoreInfo.Status == model.CoreRunning && len(a.Groups) > 0 }), func() {
			allExpanded := func() bool {
				for _, g := range a.Groups {
					if !a.IsGroupExpanded(g.Name) {
						return false
					}
				}
				return true
			}
			components.ActionButton(p, ts, icons.Layers, live(a, func() string {
				if allExpanded() {
					return a.Tr("全部折叠", "Collapse All")
				}
				return a.Tr("全部展开", "Expand All")
			})).OnClick(a.Act(func() { a.SetAllGroupsExpanded(!allExpanded()) }))

			components.IconActionButton(p, icons.Refresh, a.Tr("刷新列表", "Refresh")).OnClick(func() {
				go func() {
					if groups, nodes, _, err := a.APIClient().GetProxies(context.Background()); err == nil {
						a.UpdateUI(func() {
							a.SetGroups(groups)
							a.Nodes = nodes
						})
					}
				}()
			})
		})
	})
}

// groupEntry is a proxy group the page shows: whether the search matched its own name.
type groupEntry struct {
	name         string
	groupMatches bool
}

// proxyQuery is the search the proxies page filters by, lowercased.
func proxyQuery(a *app.App) string { return strings.ToLower(strings.TrimSpace(a.ProxySearch)) }

// visibleGroups lists the groups the search leaves, in their order.
func visibleGroups(a *app.App) []groupEntry {
	q := proxyQuery(a)
	groups := a.OrderedGroups()
	visible := make([]groupEntry, 0, len(groups))
	for _, g := range groups {
		groupMatches := q != "" && strings.Contains(strings.ToLower(g.Name), q)
		if q != "" && !groupMatches && len(filteredSortedNodes(a, g, q, groupMatches)) == 0 {
			continue
		}
		visible = append(visible, groupEntry{name: g.Name, groupMatches: groupMatches})
	}
	return visible
}

func proxyGroups(a *app.App, p theme.Palette, ts theme.TypeScale) {
	visible := ui.NewMemoFunc(live(a, func() []groupEntry { return visibleGroups(a) }), slices.Equal)
	column := func(parity int) func() []groupEntry {
		return func() []groupEntry {
			var out []groupEntry
			for i, e := range visible.Get() {
				if i%2 == parity {
					out = append(out, e)
				}
			}
			return out
		}
	}
	st := newProxyStyles(p, ts)
	card := func(e groupEntry) { proxyGroupAccordionCard(a, p, ts, st, e) }
	key := func(e groupEntry) string { return e.name }

	ui.ScrollView().Key("proxy-groups-scroll").TrackScroll(a.ProxiesScrolled).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.DynamicOn(func() int { return min(len(visible.Get()), 2) }, func(n int) {
			switch n {
			case 0:
				ui.Box().Style(s.Padding(24), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(a.Tr("没有匹配的代理分组或节点", "No matching proxy groups or nodes")).
						Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
				})
			case 1:
				ui.For(visible, key, card)
			default:
				// Split visible groups across two independent vertical columns so expanding
				// a group in one column never leaves whitespace beside it in the same row.
				ui.Row().Style(s.Gap(12), s.Align(s.Start)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(10)).Children(func() {
						ui.For(column(0), key, card)
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(10)).Children(func() {
						ui.For(column(1), key, card)
					})
				})
			}
		})
	})
}

// groupPanelMotion opens and closes a group's nodes, their room growing and shrinking.
var groupPanelMotion = s.Of(
	ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut}}),
	s.Enter(s.Collapse(true), s.Opacity(0.15)),
	s.Exit(s.Collapse(true), s.Opacity(0.15)),
)

// chevronMotion turns a group's chevron as it opens and closes.
var chevronMotion = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut}, Pose: true})

// proxyStyles holds pre-built style bundles shared across all proxy group cards and node tiles.
type proxyStyles struct {
	card           s.Attr
	header         s.Attr
	roundBtn       s.Attr
	chevronWrap    s.Attr
	tileBase       s.Attr
	tileSelected   s.Attr
	tileSelectedRO s.Attr
	tileSelectable s.Attr
	checkBadge     s.Attr
	latBtn         s.Attr
	zapBtn         s.Attr
	latMono        s.Attr
}

func newProxyStyles(p theme.Palette, ts theme.TypeScale) proxyStyles {
	tileBase := s.Of(
		s.Direction(s.Vertical),
		s.Padding(10, 12),
		s.Gap(10),
		s.Radius(theme.RadiusLG),
		s.BorderWidth(1),
		s.BorderColor(p.Border),
		s.Background(p.Surface),
	)
	tileSelectedRO := s.Of(tileBase, s.Background(p.CardSelected), s.BorderColor(p.BorderHover))
	return proxyStyles{
		card: s.Of(
			s.Width(s.Fill),
			s.Background(p.Card),
			s.BorderWidth(1),
			s.BorderColor(p.CardBorder),
			s.Radius(theme.RadiusXL),
			s.Overflow(s.Clip),
		),
		header: s.Of(
			s.Width(s.Fill),
			s.Padding(10, 12),
			s.Gap(10),
			s.Justify(s.Start),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.SurfaceHover)),
		),
		roundBtn: s.Of(
			s.Width(26), s.Height(26),
			s.Radius(theme.RadiusFull),
			s.Background(p.Surface),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.Hover)),
		),
		chevronWrap: s.Of(
			s.Width(26), s.Height(26),
			s.Radius(theme.RadiusFull),
			s.Background(p.Surface),
			s.Align(s.Center), s.Justify(s.Center),
		),
		tileBase:       tileBase,
		tileSelectedRO: tileSelectedRO,
		tileSelected:   s.Of(tileSelectedRO, s.Cursor(s.CursorPointer)),
		tileSelectable: s.Of(tileBase, s.Hover(s.Background(p.SurfaceHover), s.BorderColor(p.BorderHover)), s.Cursor(s.CursorPointer)),
		checkBadge: s.Of(
			s.Width(18), s.Height(18),
			s.Radius(theme.RadiusFull),
			s.Background(p.Accent),
			s.Align(s.Center), s.Justify(s.Center),
		),
		latBtn: s.Of(
			s.Padding(1, 4),
			s.Radius(theme.RadiusSM),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.Hover)),
		),
		zapBtn: s.Of(
			s.Width(20), s.Height(20),
			s.Radius(theme.RadiusSM),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.Hover)),
		),
		latMono: s.Of(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.SingleLine(true)),
	}
}

func proxyGroupAccordionCard(a *app.App, p theme.Palette, ts theme.TypeScale, st proxyStyles, e groupEntry) {
	gName := e.name
	group := func() model.ProxyGroup {
		for _, g := range a.Groups {
			if g.Name == gName {
				return g
			}
		}
		return model.ProxyGroup{Name: gName}
	}
	expanded := live(a, func() bool { return a.IsGroupExpanded(gName) || proxyQuery(a) != "" })

	ui.Column().Key("grp-card-" + gName).Style(st.card).Children(func() {
		// Card header row: entire strip highlights on hover and toggles expand/collapse.
		ui.ButtonBase().Key("grp-toggle-" + gName).Style(st.header).Label(gName).OnClick(a.Act(func() {
			a.SelectedGroup = gName
			a.ToggleGroupExpanded(gName)
		})).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(gName).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
				ui.Text(live(a, func() string {
					g := group()
					switch {
					case g.Fixed != "":
						return a.Tr("已固定 · ", "Pinned · ") + g.Fixed
					case g.Now != "":
						return g.Now
					}
					return g.Type
				})).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
			})

			ui.Show(live(a, func() bool { return group().Fixed != "" }), func() {
				ui.ButtonBase().Key("grp-unfix-" + gName).Style(st.roundBtn).
					Label(a.Tr("取消固定 ", "Unpin ") + gName).
					Tooltip(a.Tr("取消固定，恢复自动", "Unpin and resume auto")).
					OnClick(a.Act(func() { a.UnfixProxy(gName) })).
					Children(func() {
						ui.Icon(icons.X).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
					})
			})

			ui.Show(expanded, func() {
				ui.ButtonBase().Key("grp-test-" + gName).Style(st.roundBtn).
					Label(a.Tr("组测速", "Test Group") + " " + gName).
					Tooltip(a.Tr("组测速", "Test Group")).
					OnClick(a.Act(func() { a.TestGroupDelay(gName) })).
					Children(func() {
						ui.Icon(icons.Zap).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
					})
			}, func() {
				ui.Text(live(a, func() string { return group().Type })).
					Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtlest), s.Padding(0, 4), s.SingleLine(true))
			})

			ui.Box().Style(st.chevronWrap).Children(func() {
				ui.Icon(icons.ChevronDown).Style(
					s.FontSize(14),
					s.TextColor(p.ForegroundSubtle),
					s.Rotate(func() float32 {
						if expanded() {
							return 180
						}
						return 0
					}),
					chevronMotion,
				)
			})
		})

		ui.Show(expanded, func() {
			ui.Column().Key("grp-body-"+gName).Style(
				s.NoShrink(true),
				s.Width(s.Fill),
				s.Padding(2, 12, 12, 12),
				groupPanelMotion,
			).Children(func() {
				tiles := live(a, func() []nodeTile { return groupTiles(a, group(), e.groupMatches) })
				ui.Show(func() bool { return len(tiles()) == 0 }, func() {
					ui.Box().Style(s.Padding(12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(a.Tr("该分组下没有匹配的节点", "No matching nodes in this group")).
							Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
					})
				}, func() {
					ui.Box().Style(s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(8)).Children(func() {
						ui.For(tiles, func(t nodeTile) string { return t.node.Name }, func(t nodeTile) {
							proxyNodeTile(a, p, ts, st, gName, t)
						})
					})
				})
			})
		})
	})
}

// nodeTile is what a node's tile in a group shows.
type nodeTile struct {
	node       model.ProxyNode
	selected   bool
	selectable bool
}

func groupTiles(a *app.App, g model.ProxyGroup, groupMatches bool) []nodeTile {
	isAutoGroup := strings.EqualFold(g.Type, "Fallback") || strings.EqualFold(g.Type, "URLTest")
	selectable := strings.EqualFold(g.Type, "Selector") || isAutoGroup
	names := filteredSortedNodes(a, g, proxyQuery(a), groupMatches)
	out := make([]nodeTile, 0, len(names))
	for _, name := range names {
		node, ok := a.Nodes[name]
		if !ok {
			node = model.ProxyNode{Name: name, Type: "Outbound", Delay: -1}
		}
		out = append(out, nodeTile{node: node, selected: g.Now == name, selectable: selectable})
	}
	return out
}

func filteredSortedNodes(a *app.App, g model.ProxyGroup, q string, includeAllOnGroupMatch bool) []string {
	members := g.All
	if a.SettingsData.HideTimedOutNodes {
		members = slices.DeleteFunc(slices.Clone(members), func(name string) bool {
			n, ok := a.Nodes[name]
			return ok && !n.Testing && n.Delay == 0
		})
	}
	if q == "" && a.ProxySort == 0 {
		return members
	}
	out := make([]string, 0, len(g.All))
	if q == "" {
		out = append(out, members...)
	} else {
		for _, name := range members {
			n := a.Nodes[name]
			if !strings.Contains(strings.ToLower(name), q) && !strings.Contains(strings.ToLower(n.Type), q) {
				continue
			}
			out = append(out, name)
		}
		if len(out) == 0 && includeAllOnGroupMatch {
			if a.ProxySort == 0 {
				return members
			}
			out = append(out, members...)
		}
	}
	switch a.ProxySort {
	case 1:
		slices.SortStableFunc(out, func(x, y string) int {
			di := a.Nodes[x].Delay
			dj := a.Nodes[y].Delay
			if di <= 0 {
				di = 999999
			}
			if dj <= 0 {
				dj = 999999
			}
			if c := cmp.Compare(di, dj); c != 0 {
				return c
			}
			return cmp.Compare(x, y)
		})
	case 2:
		slices.Sort(out)
	}
	return out
}

func proxyNodeTile(a *app.App, p theme.Palette, ts theme.TypeScale, st proxyStyles, groupName string, t nodeTile) {
	node := t.node
	// The tile centers its name and latency.
	look := st.tileBase
	switch {
	case t.selected && t.selectable:
		look = st.tileSelected
	case t.selected:
		look = st.tileSelectedRO
	case t.selectable:
		look = st.tileSelectable
	}
	tile := ui.ButtonBase().Key("node-" + groupName + "-" + node.Name).Style(look).Label(node.Name)
	if t.selectable {
		gName, nName := groupName, node.Name
		tile.OnClick(a.Act(func() { a.SelectProxy(gName, nName) }))
	}

	tile.Children(func() {
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Text(node.Name).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
			if t.selected {
				ui.Box().Style(st.checkBadge).Children(func() {
					ui.Icon(icons.Check).Style(s.FontSize(11), s.TextColor(p.AccentForeground))
				})
			}
		})

		ui.Row().Style(s.Gap(6)).Children(func() {
			proto := node.Type
			if node.UDP {
				proto += " · UDP"
			}
			ui.Text(proto).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.Grow(1), s.SingleLine(true))

			nName := node.Name
			if node.Testing || node.Delay >= 0 {
				ui.ButtonBase().Key("node-lat-" + groupName + "-" + nName).Style(st.latBtn).
					Label(a.Tr("点击测速 ", "Test ") + nName).
					Tooltip(a.Tr("点击测速", "Click to test latency")).
					OnClick(a.Act(func() { a.TestNodeDelay(nName) })).
					Children(func() {
						ui.Text(components.FormatLatency(node.Delay, node.Testing, a.Tr("超时", "Timeout"))).Style(
							st.latMono, s.TextColor(components.LatencyTextColor(p, node.Delay, node.Testing)),
						)
					})
			} else {
				ui.ButtonBase().Key("node-zap-" + groupName + "-" + nName).Style(st.zapBtn).
					Label(a.Tr("点击测速 ", "Test ") + nName).
					Tooltip(a.Tr("点击测速", "Click to test latency")).
					OnClick(a.Act(func() { a.TestNodeDelay(nName) })).
					Children(func() {
						ui.Icon(icons.Zap).Style(s.FontSize(12), s.TextColor(p.IconBlue))
					})
			}
		})
	})
}

// coreStoppedState is a page's empty state while the core is not running, with the button that
// starts it, labeled by what the core is doing.
func coreStoppedState(a *app.App, p theme.Palette, ts theme.TypeScale, icon *ui.SVG, subtitle string) {
	start := live(a, func() string {
		switch {
		case a.CoreRestarting:
			return a.Tr("重启中...", "Restarting...")
		case a.CoreStarting || a.CoreInfo.Status == model.CoreStarting:
			return a.Tr("启动中...", "Starting...")
		}
		return a.Tr("立即启动核心", "Start Core")
	})
	components.EmptyState(p, ts, icon, a.Tr("Mihomo 核心未运行", "Mihomo core is not running"), subtitle, func() {
		components.PrimaryActionButton(p, ts, icons.Play, start).
			Disabled(live(a, a.IsCoreBusy)).
			OnClick(func() { go a.StartCore() })
	})
}
