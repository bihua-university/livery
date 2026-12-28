package pages

import (
	"context"
	"fmt"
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

// Connections renders the active and closed network connections table.
func Connections(a *app.App, p theme.Palette, ts theme.TypeScale) {
	c := ui.Current()
	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(toolbarStyle).Children(func() {
			tab, commitTab := components.Field(a, &a.ConnFilterTab)
			components.SegmentedFunc(p, ts, tab, []func() string{
				live(a, func() string { return fmt.Sprintf("%s (%d)", a.Tr("活跃连接", "Active"), len(a.Conns)) }),
				live(a, func() string { return fmt.Sprintf("%s (%d)", a.Tr("已关闭", "Closed"), len(a.ClosedConns)) }),
			}).Key("conn-tab-seg").OnChange(commitTab)

			search, commitSearch := components.Field(a, &a.ConnSearch)
			ui.SearchField(search).OnChange(commitSearch).
				Placeholder(a.Tr("搜索域名、IP、规则或链...", "Filter host, IP, rule, chain...")).
				Key("conn-search").Style(s.Width(260))

			ui.Spacer()

			ui.Text(live(a, func() string {
				return fmt.Sprintf("↓ %s   ↑ %s", components.FormatBytes(a.TotalDown), components.FormatBytes(a.TotalUp))
			})).Style(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtle))

			components.LiveActionButton(p, ts, func() (*ui.SVG, string) {
				if a.Track(); a.ConnPaused {
					return icons.Play, a.Tr("继续", "Resume")
				}
				return icons.Pause, a.Tr("暂停", "Pause")
			}).OnClick(a.Act(func() { a.ConnPaused = !a.ConnPaused }))
			components.ActionButton(p, ts, icons.Trash, a.Tr("断开全部", "Close All")).OnClick(func() {
				go func() {
					if err := a.APIClient().CloseAllConnections(context.Background()); err != nil {
						a.UpdateUI(func() { a.Notify(err.Error()) })
						return
					}
					a.UpdateUI(func() {
						a.Conns = nil
						a.Notify(a.Tr("已断开全部活跃连接", "Closed all active connections"))
					})
				}()
			})
		})

		rows := ui.NewMemoFunc(live(a, a.ConnectionRows), nil)
		tableTheme := live(a, func() *ui.Theme {
			return theme.BuildTableTheme(c.Theme().Dark, a.SettingsData.UIFontSize)
		})

		ui.Themed(tableTheme).Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Background(p.Card),
			s.BorderWidth(1),
			s.BorderColor(p.CardBorder),
			s.Radius(theme.RadiusXL),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
				ui.DynamicOn(live(a, func() bool { return a.CoreInfo.Status == model.CoreRunning }), func(running bool) {
					msg := a.Tr("暂无匹配连接", "No matching connections")
					if !running {
						msg = a.Tr("核心未运行", "Core is not running")
					}
					components.EmptyState(p, ts, icons.Connections, msg, "", nil)
				})
			}, func() {
				ui.DynamicOn(live(a, func() bool { return a.ConnFilterTab == 1 }), func(closed bool) {
					connectionsTable(a, p, ts, rows, closed)
				})
			})
		})
	})
}

// connectionsTable lists rows. Closed connections have no rates, so their table has no such columns.
func connectionsTable(a *app.App, p theme.Palette, ts theme.TypeScale, rows *ui.Memo[[]model.Connection], closed bool) {
	cols := []ui.TableColumn{
		{ID: "host", Sortable: true, Title: a.Tr("目标地址", "Host"), MinWidth: 150},
		{ID: "type", Sortable: true, Title: a.Tr("类型", "Type"), Width: 80},
		{ID: "rule", Sortable: true, Title: a.Tr("规则", "Rule"), Width: 110},
		{ID: "chains", Sortable: true, Title: a.Tr("节点链", "Chains"), Width: 130},
		{ID: "down-rate", Sortable: true, Title: a.Tr("下行速度", "Down/s"), Width: 98, Align: s.End},
		{ID: "up-rate", Sortable: true, Title: a.Tr("上行速度", "Up/s"), Width: 98, Align: s.End},
		{ID: "down", Sortable: true, Title: a.Tr("下行", "Down"), Width: 88, Align: s.End},
		{ID: "up", Sortable: true, Title: a.Tr("上行", "Up"), Width: 88, Align: s.End},
		{ID: "duration", Sortable: true, Title: a.Tr("时长", "Time"), Width: 74, Align: s.End},
	}
	if closed {
		cols = slices.DeleteFunc(cols, func(c ui.TableColumn) bool { return c.ID == "down-rate" || c.ID == "up-rate" })
	}

	order := components.Synced(a, &a.ConnSort)
	selected := components.Synced(a, &a.SelectedConnID)

	mono := s.Of(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.SingleLine(true))
	ui.Table(rows, func(conn model.Connection) string { return conn.ID }, cols, func(conn model.Connection, col int) {
		switch cols[col].ID {
		case "host":
			ui.Row().Style(s.Gap(4), s.Width(s.Fill)).Children(func() {
				connectionRuleButton(a, p, conn)
				ui.Text(app.ConnectionAddress(conn)).Style(s.Grow(1), s.MinWidth(0), s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.TextColor(p.Foreground), s.SingleLine(true))
			})
		case "type":
			typ := strings.ToUpper(conn.Metadata.Network)
			if conn.Metadata.Type != "" {
				typ = typ + "/" + conn.Metadata.Type
			}
			ui.Text(typ).Style(mono, s.TextColor(p.ForegroundSubtle))
		case "rule":
			rule := conn.Rule
			if conn.RulePayload != "" {
				rule = rule + "(" + conn.RulePayload + ")"
			}
			ui.Text(rule).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		case "chains":
			ui.Text(strings.Join(conn.Chains, " → ")).Style(s.FontSize(ts.XS), s.TextColor(p.IconBlue), s.SingleLine(true))
		case "down-rate":
			ui.Text(connectionRate(conn, conn.DownloadRate)).Style(mono, s.TextColor(p.Foreground))
		case "up-rate":
			ui.Text(connectionRate(conn, conn.UploadRate)).Style(mono, s.TextColor(p.ForegroundSubtle))
		case "down":
			ui.Text(components.FormatBytes(conn.Download)).Style(mono, s.TextColor(p.Foreground))
		case "up":
			ui.Text(components.FormatBytes(conn.Upload)).Style(mono, s.TextColor(p.ForegroundSubtle))
		case "duration":
			// The time goes on between the snapshots that remake the row.
			start := conn.Start
			ui.Text(live(a, func() string { return time.Since(start).Truncate(time.Second).String() })).
				Style(mono, s.PaddingRight(10), s.TextColor(p.ForegroundSubtle))
		}
	}).Sort(order).
		Select(selected).
		RowHeight(32).
		// Every snapshot may reorder the rows: stay where the user scrolled to, instead of
		// following the connection that was at the top.
		KeepOffset(true).
		OnActivate(func(conn model.Connection) {
			a.SelectedConnID = conn.ID
			a.ShowConnModal = true
			a.Touch()
		}).
		Style(s.Width(s.Fill), s.Height(s.Fill)).
		Key("conn-table")
}

// connectionRate shows rate, one of conn's, or a dash until two snapshots have told it.
func connectionRate(conn model.Connection, rate int64) string {
	if !conn.RateKnown {
		return "-"
	}
	return components.FormatRate(rate)
}

func connectionRuleButton(a *app.App, p theme.Palette, conn model.Connection) {
	kind, pattern := app.ConnectionRuleTarget(conn.Metadata)
	label := a.Tr("添加规则", "Add rule")
	components.IconActionButton(p, icons.Plus, label).Key("conn-rule-" + conn.ID).
		Disabled(live(a, func() bool { return pattern == "" || a.SavingPreference })).
		PopoverMenuButton(func(m *ui.Menu) {
			add := func(out string) func() {
				return a.Act(func() {
					a.AddCustomRule(model.CustomRule{Enabled: true, Prepend: true, FromConnection: true, MatchType: kind, Pattern: pattern, Outbound: out})
				})
			}
			m.Item(pattern).Disabled(true)
			m.Separator()
			m.Item(a.Tr("直连", "Direct")).OnClick(add("direct"))
			for _, g := range a.OrderedGroups() {
				if strings.ContainsAny(g.Name, ",\r\n") {
					continue
				}
				m.Item(a.Tr("代理", "Proxy") + " · " + g.Name).OnClick(add(g.Name))
			}
			m.Item(a.Tr("拦截", "Block")).OnClick(add("block"))
		})
}
