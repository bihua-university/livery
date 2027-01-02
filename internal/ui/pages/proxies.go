package pages

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// Borderless tonal washes shared by canvas list pages (Proxies and Profiles) so selected
// and hovered rows sit softly on the page canvas without framed card borders.
var (
	canvasRowSelected = s.LightDark(s.RGBA(13, 13, 13, 0.055), s.RGBA(255, 255, 255, 0.075))
	canvasRowHover    = s.LightDark(s.RGBA(13, 13, 13, 0.032), s.RGBA(255, 255, 255, 0.042))
)

// proxiesShown is what the proxies page shows under its toolbar.
type proxiesShown uint8

const (
	proxiesStopped proxiesShown = iota
	proxiesLoading
	proxiesGroups
)

// ProxiesState holds Proxies-page-local UI state (search filter, sort mode, scroll position).
type ProxiesState struct {
	Search *ui.Signal[string]
	Sort   *ui.Signal[int] // 0=Default, 1=Latency, 2=Name
	Scroll *ui.ScrollState
}

// NewProxiesState constructs default UI state for the Proxies page.
func NewProxiesState() *ProxiesState {
	return &ProxiesState{
		Search: ui.NewSignal(""),
		Sort:   ui.NewSignal(0),
		Scroll: ui.NewScrollState(),
	}
}

// Proxies renders the Proxies page with fresh standalone page state.
func Proxies(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ProxiesWith(a, nil, p, ts)
}

// ProxiesWith renders the proxy toolbar and a single-column stack of collapsible proxy group
// sections with cardless canvas rows and a quiet lifted surface for the active node.
func ProxiesWith(a *app.App, pst *ProxiesState, p theme.Palette, ts theme.TypeScale) {
	if pst == nil {
		pst = NewProxiesState()
	}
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
		proxiesToolbar(a, pst, p, ts)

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
				proxyGroups(a, pst, p, ts)
			}
		})
	})
}

func proxiesToolbar(a *app.App, pst *ProxiesState, p theme.Palette, ts theme.TypeScale) {
	ui.Row().Style(toolbarStyle, s.Gap(8)).Children(func() {
		components.SegmentedValue(a, p, ts, live(a, func() model.ProxyMode { return a.SettingsData.ProxyMode }), []components.SegmentOption[model.ProxyMode]{
			{Value: model.ModeRule, Label: a.Tr("规则模式", "Rule")},
			{Value: model.ModeGlobal, Label: a.Tr("全局模式", "Global")},
			{Value: model.ModeDirect, Label: a.Tr("直连模式", "Direct")},
		}, a.SetProxyMode).Key("px-mode-seg")

		components.SearchField(pst.Search, a.Tr("搜索节点或分组...", "Search nodes or groups...")).
			Key("proxy-search").Style(s.Width(188), s.Height(30))

		components.Segmented(p, ts, pst.Sort, []string{a.Tr("默认", "Default"), a.Tr("延迟", "Latency"), a.Tr("名称", "Name")}).
			Key("px-sort-seg")

		hide := components.Mirror(a, func() bool { return a.SettingsData.HideTimedOutNodes })
		ui.Checkbox(hide, a.Tr("隐藏超时节点", "Hide timed-out nodes")).Key("px-hide-timeouts").
			Disabled(live(a, func() bool { return a.SavingPreference })).
			OnChange(a.Act(func() {
				on := hide.Peek()
				a.SavePreference(func(s *model.AppSettings) { s.HideTimedOutNodes = on }, nil)
			}))

		ui.Spacer()

		ui.Show(live(a, func() bool { return a.CoreInfo.Status == model.CoreRunning && len(a.Groups) > 0 }), func() {
			layoutIdx := components.Mirror(a, func() int {
				if model.NormalizeProxyNodeColumns(a.SettingsData.ProxyNodeColumns) == 2 {
					return 1
				}
				return 0
			})
			components.SegmentedIcons(p, layoutIdx, []components.IconSegmentOption{
				{Icon: icons.LayoutSingle, Label: a.Tr("单列布局", "Single Column")},
				{Icon: icons.LayoutGrid, Label: a.Tr("双列布局", "Two Columns")},
			}).Key("px-layout-seg").OnChange(a.Act(func() {
				cols := 1
				if layoutIdx.Peek() == 1 {
					cols = 2
				}
				a.SetProxyNodeColumns(cols)
			}))

			allExpanded := func() bool {
				for _, g := range a.Groups {
					if !a.IsGroupExpanded(g.Name) {
						return false
					}
				}
				return true
			}
			ui.ButtonBase().Style(
				s.Height(30),
				s.Padding(0, 10),
				s.Gap(6),
				s.Radius(theme.RadiusLG),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(canvasRowHover)),
			).OnClick(a.Act(func() { a.SetAllGroupsExpanded(!allExpanded()) })).Children(func() {
				ui.Icon(icons.Layers).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
				ui.Text(live(a, func() string {
					if allExpanded() {
						return a.Tr("全部折叠", "Collapse All")
					}
					return a.Tr("全部展开", "Expand All")
				})).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
			})

			ui.ButtonBase().Style(
				s.Width(30), s.Height(30),
				s.Radius(theme.RadiusLG),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(canvasRowHover)),
			).Label(a.Tr("刷新列表", "Refresh")).Tooltip(a.Tr("刷新列表", "Refresh")).OnClick(a.Act(a.RefreshProxiesAsync)).Children(func() {
				ui.Icon(icons.Refresh).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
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
func proxyQuery(pst *ProxiesState) string { return strings.ToLower(strings.TrimSpace(pst.Search.Get())) }

// visibleGroups lists the groups the search leaves, in their order.
func visibleGroups(a *app.App, pst *ProxiesState) []groupEntry {
	q := proxyQuery(pst)
	sortMode := pst.Sort.Get()
	groups := a.OrderedGroups()
	visible := make([]groupEntry, 0, len(groups))
	for _, g := range groups {
		groupMatches := q != "" && strings.Contains(strings.ToLower(g.Name), q)
		if q != "" && !groupMatches && len(filteredSortedNodes(a, g, q, sortMode, groupMatches)) == 0 {
			continue
		}
		visible = append(visible, groupEntry{name: g.Name, groupMatches: groupMatches})
	}
	return visible
}

func proxyGroups(a *app.App, pst *ProxiesState, p theme.Palette, ts theme.TypeScale) {
	visible := ui.NewMemoFunc(live(a, func() []groupEntry { return visibleGroups(a, pst) }), slices.Equal)
	st := newProxyStyles(p, ts)
	section := func(e groupEntry) { proxyGroupSection(a, pst, p, ts, st, e) }
	key := func(e groupEntry) string { return e.name }

	ui.ScrollView().Key("proxy-groups-scroll").TrackScroll(pst.Scroll).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Show(func() bool { return len(visible.Get()) == 0 }, func() {
			ui.Box().Style(s.Padding(24), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(a.Tr("没有匹配的代理分组或节点", "No matching proxy groups or nodes")).
					Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
			})
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(0, 0, 12, 0)).Children(func() {
				ui.For(visible, key, section)
			})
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

var (
	proxyTracks1 = s.Repeat(1, s.Fr(1))
	proxyTracks2 = s.Repeat(2, s.Fr(1))
)

// proxyStyles holds pre-built style bundles shared across all proxy group sections and node rows.
type proxyStyles struct {
	header        s.Attr
	ghostBtn      s.Attr
	chevronWrap   s.Attr
	rowBase       s.Attr
	rowSelected   s.Attr
	rowSelectedRO s.Attr
	rowSelectable s.Attr
	avatarFlag    s.Attr
	avatarBadge   s.Attr
	dotActive     s.Attr
	latBtn        s.Attr
	zapBtn        s.Attr
	latMono       s.Attr
}

func newProxyStyles(p theme.Palette, ts theme.TypeScale) proxyStyles {
	rowBase := s.Of(
		s.Width(s.Fill),
		s.MinWidth(0),
		s.Padding(9, 12),
		s.Gap(12),
		s.Justify(s.Start),
		s.Radius(theme.RadiusXL),
	)
	rowSelectedRO := s.Of(rowBase, s.Background(canvasRowSelected))
	avatarSlot := s.Of(s.Width(26), s.Height(26), s.NoShrink(true), s.Radius(theme.RadiusFull))
	return proxyStyles{
		header: s.Of(
			s.Width(s.Fill),
			s.Padding(8, 10),
			s.Gap(8),
			s.Justify(s.Start),
			s.Radius(theme.RadiusLG),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.Hover)),
		),
		ghostBtn: s.Of(
			s.Width(26), s.Height(26),
			s.NoShrink(true),
			s.Radius(theme.RadiusMD),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.SurfaceHover)),
		),
		chevronWrap: s.Of(
			s.Width(18), s.Height(18),
			s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center),
		),
		rowBase:       rowBase,
		rowSelectedRO: rowSelectedRO,
		rowSelected:   s.Of(rowSelectedRO, s.Cursor(s.CursorPointer)),
		rowSelectable: s.Of(rowBase, s.Hover(s.Background(canvasRowHover)), s.Cursor(s.CursorPointer)),
		avatarFlag:    avatarSlot,
		avatarBadge:   s.Of(avatarSlot, s.Background(p.SurfaceHover), s.Align(s.Center), s.Justify(s.Center)),
		dotActive:     s.Of(s.Width(6), s.Height(6), s.NoShrink(true), s.Radius(theme.RadiusFull), s.Background(p.Accent)),
		latBtn: s.Of(
			s.NoShrink(true),
			s.MinWidth(56),
			s.Justify(s.End),
			s.Padding(3, 4),
			s.Radius(theme.RadiusSM),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.SurfaceHover)),
		),
		zapBtn: s.Of(
			s.Width(26), s.Height(24),
			s.NoShrink(true),
			s.Radius(theme.RadiusSM),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.SurfaceHover)),
		),
		latMono: s.Of(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.SingleLine(true)),
	}
}

func proxyGroupSection(a *app.App, pst *ProxiesState, p theme.Palette, ts theme.TypeScale, st proxyStyles, e groupEntry) {
	gName := e.name
	group := func() model.ProxyGroup {
		for _, g := range a.Groups {
			if g.Name == gName {
				return g
			}
		}
		return model.ProxyGroup{Name: gName}
	}
	expanded := live(a, func() bool { return a.IsGroupExpanded(gName) || proxyQuery(pst) != "" })

	ui.Column().Key("grp-card-" + gName).Style(s.Width(s.Fill)).Children(func() {
		// Collapsible section heading on the page canvas; entire strip highlights on hover.
		ui.ButtonBase().Key("grp-toggle-" + gName).Style(st.header).Label(gName).OnClick(a.Act(func() {
			a.SelectedGroup = gName
			a.ToggleGroupExpanded(gName)
		})).Children(func() {
			ui.Box().Style(st.chevronWrap).Children(func() {
				ui.Icon(icons.ChevronDown).Style(
					s.FontSize(14),
					s.TextColor(p.ForegroundSubtle),
					s.Rotate(func() float32 {
						if expanded() {
							return 0
						}
						return -90
					}),
					chevronMotion,
				)
			})

			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(8)).Children(func() {
				ui.Text(gName).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.NoShrink(true), s.SingleLine(true))

				ui.Text(live(a, func() string { return fmt.Sprintf("%d", len(group().All)) })).
					Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtlest), s.NoShrink(true), s.SingleLine(true))

				ui.Text(live(a, func() string {
					g := group()
					switch {
					case g.Fixed != "":
						return a.Tr("已固定 · ", "Pinned · ") + geo.TrimFlag(g.Fixed)
					case g.Now != "":
						return geo.TrimFlag(g.Now)
					}
					return ""
				})).Style(
					s.FontSize(ts.SM),
					s.TextColor(p.ForegroundSubtle),
					s.When(live(a, func() bool { return group().Fixed != "" }), s.TextColor(p.IconBlue)),
					s.Grow(1),
					s.MinWidth(0),
					s.Padding(0, 0, 0, 4),
					s.SingleLine(true),
				)
			})

			ui.Show(live(a, func() bool { return group().Fixed != "" }), func() {
				ui.ButtonBase().Key("grp-unfix-" + gName).Style(st.ghostBtn).
					Label(a.Tr("取消固定 ", "Unpin ") + gName).
					Tooltip(a.Tr("取消固定，恢复自动", "Unpin and resume auto")).
					OnClick(a.Act(func() { a.UnfixProxy(gName) })).
					Children(func() {
						ui.Icon(icons.X).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
					})
			})

			ui.Show(expanded, func() {
				ui.ButtonBase().Key("grp-test-" + gName).Style(st.ghostBtn).
					Label(a.Tr("组测速", "Test Group") + " " + gName).
					Tooltip(a.Tr("组测速", "Test Group")).
					OnClick(a.Act(func() { a.TestGroupDelay(gName) })).
					Children(func() {
						ui.Icon(icons.Zap).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
					})
			}, func() {
				ui.Text(live(a, func() string { return group().Type })).
					Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtlest), s.NoShrink(true), s.Padding(0, 4), s.SingleLine(true))
			})
		})

		ui.Show(expanded, func() {
			twoCol := live(a, func() bool { return model.NormalizeProxyNodeColumns(a.SettingsData.ProxyNodeColumns) == 2 })
			ui.Column().Key("grp-body-"+gName).Style(
				s.NoShrink(true),
				s.Width(s.Fill),
				s.Padding(4, 0, 20, 24),
				groupPanelMotion,
			).Children(func() {
				tiles := live(a, func() []nodeTile { return groupTiles(a, pst, group(), e.groupMatches) })
				ui.Show(func() bool { return len(tiles()) == 0 }, func() {
					ui.Box().Style(s.Padding(12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(a.Tr("该分组下没有匹配的节点", "No matching nodes in this group")).
							Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
					})
				}, func() {
					ui.Box().Key("grp-grid-"+gName).Style(
						s.Width(s.Fill),
						s.Columns(func() s.TrackList {
							if twoCol() {
								return proxyTracks2
							}
							return proxyTracks1
						}),
						s.GapX(16),
						s.GapY(func() float32 {
							if twoCol() {
								return 4
							}
							return 2
						}),
					).Children(func() {
						ui.For(tiles, func(t nodeTile) string { return t.node.Name }, func(t nodeTile) {
							proxyNodeRow(a, p, ts, st, gName, t)
						})
					})
				})
			})
		})
	})
}

// nodeTile is what a node's row in a group shows.
type nodeTile struct {
	node       model.ProxyNode
	selected   bool
	selectable bool
}

func groupTiles(a *app.App, pst *ProxiesState, g model.ProxyGroup, groupMatches bool) []nodeTile {
	isAutoGroup := strings.EqualFold(g.Type, "Fallback") || strings.EqualFold(g.Type, "URLTest")
	selectable := strings.EqualFold(g.Type, "Selector") || isAutoGroup
	names := filteredSortedNodes(a, g, proxyQuery(pst), pst.Sort.Get(), groupMatches)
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

func filteredSortedNodes(a *app.App, g model.ProxyGroup, q string, sortMode int, includeAllOnGroupMatch bool) []string {
	members := g.All
	if a.SettingsData.HideTimedOutNodes {
		members = slices.DeleteFunc(slices.Clone(members), func(name string) bool {
			n, ok := a.Nodes[name]
			return ok && !n.Testing && n.Delay == 0
		})
	}
	if q == "" && sortMode == 0 {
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
			if sortMode == 0 {
				return members
			}
			out = append(out, members...)
		}
	}
	switch sortMode {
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

func proxyNodeRow(a *app.App, p theme.Palette, ts theme.TypeScale, st proxyStyles, groupName string, t nodeTile) {
	node := t.node
	look := st.rowBase
	switch {
	case t.selected && t.selectable:
		look = st.rowSelected
	case t.selected:
		look = st.rowSelectedRO
	case t.selectable:
		look = st.rowSelectable
	}
	row := ui.ButtonBase().Key("node-" + groupName + "-" + node.Name).Style(look).Label(node.Name)
	if t.selectable {
		gName, nName := groupName, node.Name
		row.OnClick(a.Act(func() { a.SelectProxy(gName, nName) }))
	}

	nameWeight := s.Medium
	if t.selected {
		nameWeight = s.Semibold
	}

	row.Children(func() {
		proxyNodeAvatar(p, st, node)

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(7), s.MinWidth(0)).Children(func() {
				ui.Text(geo.TrimFlag(node.Name)).Style(
					s.FontSize(ts.Caption),
					s.FontWeight(nameWeight),
					s.TextColor(p.Foreground),
					s.Shrink(1),
					s.MinWidth(0),
					s.SingleLine(true),
				)
				if t.selected {
					ui.Box().Style(st.dotActive)
				}
			})

			proto := node.Type
			if node.UDP {
				proto += " · UDP"
			}
			ui.Text(proto).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		})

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
			ui.Row().Style(s.MinWidth(56), s.NoShrink(true), s.Justify(s.End)).Children(func() {
				ui.ButtonBase().Key("node-zap-" + groupName + "-" + nName).Style(st.zapBtn).
					Label(a.Tr("点击测速 ", "Test ") + nName).
					Tooltip(a.Tr("点击测速", "Click to test latency")).
					OnClick(a.Act(func() { a.TestNodeDelay(nName) })).
					Children(func() {
						ui.Icon(icons.Zap).Style(s.FontSize(12), s.TextColor(p.ForegroundSubtle))
					})
			})
		}
	})
}

// proxyNodeAvatar renders the node's circular country flag when one is inferred from its name,
// or a subtle neutral circular icon badge for groups and non-geographic outbounds.
func proxyNodeAvatar(p theme.Palette, st proxyStyles, node model.ProxyNode) {
	if place, ok := geo.Infer(node.Name); ok {
		if flag := icons.Flag(place.Country); flag != nil {
			fg := p.Foreground
			ui.Box().Style(st.avatarFlag).Draw(func(pt *ui.Painter, r ui.Rect) {
				rad := r.W / 2
				pt.Image(flag, r, ui.Contain)
				pt.Border(r, pt.Theme().Resolve(fg).Alpha(0.12), 0.75, rad)
			})
			return
		}
	}
	icon := icons.Proxies
	switch {
	case strings.EqualFold(node.Type, "Selector"),
		strings.EqualFold(node.Type, "URLTest"),
		strings.EqualFold(node.Type, "Fallback"),
		strings.EqualFold(node.Type, "LoadBalance"),
		strings.EqualFold(node.Type, "Relay"):
		icon = icons.Layers
	case strings.EqualFold(node.Type, "Direct"):
		icon = icons.ArrowUp
	case strings.EqualFold(node.Type, "Reject"), strings.EqualFold(node.Type, "RejectDrop"):
		icon = icons.Shield
	}
	ui.Box().Style(st.avatarBadge).Children(func() {
		ui.Icon(icon).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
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
