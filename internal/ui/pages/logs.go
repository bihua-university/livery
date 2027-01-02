package pages

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// logsShown is what the logs view shows: a placeholder or the mounted log list.
type logsShown uint8

const (
	logsShowList logsShown = iota
	logsLoading
	logsEmpty
)

// LogsState holds Logs-page-local UI state (level filter, search query, auto-scroll toggle).
type LogsState struct {
	LevelIdx   *ui.Signal[int] // 0=All, 1=Info, 2=Warn, 3=Error, 4=Debug
	Search     *ui.Signal[string]
	AutoScroll *ui.Signal[bool]
}

// NewLogsState constructs default UI state for the Logs page.
func NewLogsState() *LogsState {
	return &LogsState{
		LevelIdx:   ui.NewSignal(0),
		Search:     ui.NewSignal(""),
		AutoScroll: ui.NewSignal(true),
	}
}

type logsSyncKey struct {
	rev    uint64
	level  int
	search string
}

// Logs renders the Logs page with fresh standalone page state.
func Logs(a *app.App, p theme.Palette, ts theme.TypeScale) {
	LogsWith(a, nil, p, ts)
}

// LogsWith renders the dense terminal-style core log viewer directly on the page canvas with
// borderless toolbar actions and fixed-width level columns.
func LogsWith(a *app.App, lst *LogsState, p theme.Palette, ts theme.TypeScale) {
	if lst == nil {
		lst = NewLogsState()
	}
	// The page loads the entries it shows as the filter changes and new ones arrive.
	ui.WatchFunc(func() logsSyncKey {
		return logsSyncKey{rev: a.Rev(), level: lst.LevelIdx.Get(), search: lst.Search.Get()}
	}, func(k, _ logsSyncKey) {
		if a.SyncLogsForView(k.level, k.search) {
			a.Touch()
		}
	}, nil)

	ghostBtn := s.Of(
		s.Height(28),
		s.Padding(0, 10),
		s.Gap(6),
		s.Radius(theme.RadiusLG),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(canvasRowHover)),
	)
	ghostIcon := s.Of(
		s.Width(28), s.Height(28),
		s.NoShrink(true),
		s.Radius(theme.RadiusLG),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(canvasRowHover)),
	)
	dangerGhostIcon := s.Of(ghostIcon, s.Hover(s.Background(p.DestructiveSurface)))
	autoScrollOn := lst.AutoScroll.Get

	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(toolbarStyle).Children(func() {
			components.Segmented(p, ts, lst.LevelIdx, []string{
				a.Tr("全部", "All"),
				"Info",
				"Warn",
				"Error",
				"Debug",
			}).Key("log-lvl-seg")

			ui.SearchField(lst.Search).
				Placeholder(a.Tr("过滤日志关键字...", "Filter logs...")).
				Key("log-search").Style(s.Width(220))

			ui.Spacer()

			ui.Show(live(a, func() bool { return a.LogsLoading && a.IsLogsLoaded() }), func() {
				ui.Spinner().Style(s.FontSize(13), s.TextColor(p.Primary)).Label(a.Tr("正在刷新日志", "Refreshing logs"))
			})

			ui.ButtonBase().Style(
				ghostBtn,
				s.When(autoScrollOn, s.Background(canvasRowSelected)),
			).OnClick(func() { lst.AutoScroll.Set(!lst.AutoScroll.Peek()) }).Children(func() {
				ui.Box().Style(
					s.Width(6), s.Height(6),
					s.NoShrink(true),
					s.Radius(theme.RadiusFull),
					s.Background(p.ForegroundSubtlest),
					s.When(autoScrollOn, s.Background(p.Accent)),
				)
				ui.Text(a.Tr("自动滚动", "Auto-scroll")).Style(
					s.FontSize(ts.SM),
					s.FontWeight(s.Medium),
					s.TextColor(p.ForegroundSubtle),
					s.When(autoScrollOn, s.TextColor(p.Foreground)),
					s.SingleLine(true),
				)
			})

			ui.ButtonBase().Style(ghostBtn).OnClick(a.Act(func() { a.SetLogPaused(!a.LogPaused) })).Children(func() {
				ui.Icon(live(a, func() *ui.SVG {
					if a.LogPaused {
						return icons.Play
					}
					return icons.Pause
				})).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
				ui.Text(live(a, func() string {
					if a.LogPaused {
						return a.Tr("继续", "Resume")
					}
					return a.Tr("暂停", "Pause")
				})).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
			})

			if a.LogStore != nil {
				ui.ButtonBase().Style(ghostIcon).
					Label(a.Tr("打开日志目录", "Open Logs Folder")).
					Tooltip(a.Tr("打开日志目录", "Open Logs Folder")).
					OnClick(func() { app.OpenFolderInOS(a.LogStore.Dir()) }).
					Children(func() {
						ui.Icon(icons.Folder).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
					})
			}
			ui.ButtonBase().Style(ghostIcon).
				Label(a.Tr("复制日志", "Copy Logs")).
				Tooltip(a.Tr("复制日志", "Copy Logs")).
				OnClick(a.Act(func() { copyVisibleLogs(a) })).
				Children(func() {
					ui.Icon(icons.Copy).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
				})
			ui.ButtonBase().Style(dangerGhostIcon).
				Label(a.Tr("清空日志", "Clear Logs")).
				Tooltip(a.Tr("清空日志", "Clear Logs")).
				OnClick(a.Act(a.ClearLogs)).
				Children(func() {
					ui.Icon(icons.Trash).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
				})
		})

		ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.DynamicOn(live(a, func() logsShown {
				switch {
				case a.LogsLoading && !a.IsLogsLoaded():
					return logsLoading
				case len(a.Logs) == 0:
					return logsEmpty
				}
				return logsShowList
			}), func(shown logsShown) {
				switch shown {
				case logsLoading:
					components.LoadingState(p, ts,
						a.Tr("正在加载运行日志...", "Loading logs..."),
						a.Tr("按需从本地日志文件中读取最近记录", "Reading recent entries from local log file on demand"))
				case logsEmpty:
					components.EmptyState(p, ts, icons.Logs, a.Tr("暂无日志输出", "No log entries"), "", nil)
				default:
					logsList(a, lst, p, ts)
				}
			})
		})
	})
}

// logRow is a log entry as the list shows it, keyed by its time and how many entries of that
// time came before it: the key stays as the window of entries slides, so rows already shown stay.
// cornerMask encodes which ends of a tinted row round so adjacent warn/error rows merge seamlessly.
type logRow struct {
	key        string
	entry      model.LogEntry
	cornerMask uint8 // bit 0: round top, bit 1: round bottom
}

func logRowTint(lvl string) uint8 {
	switch lvl {
	case "warning", "warn":
		return 1
	case "error", "fatal":
		return 2
	default:
		return 0
	}
}

type logsAutoScrollState struct {
	auto     bool
	count    int
	lastUnix int64
}

func logsList(a *app.App, lst *LogsState, p theme.Palette, ts theme.TypeScale) {
	rows := live(a, func() []logRow {
		n := len(a.Logs)
		out := make([]logRow, n)
		seen := make(map[int64]int, n)
		for i, e := range a.Logs {
			at := e.Time.UnixNano()
			var mask uint8
			if logRowTint(e.Level) != 0 {
				if i == 0 || logRowTint(a.Logs[i-1].Level) == 0 {
					mask |= 1
				}
				if i == n-1 || logRowTint(a.Logs[i+1].Level) == 0 {
					mask |= 2
				}
			}
			out[i] = logRow{key: fmt.Sprintf("%d-%d", at, seen[at]), entry: e, cornerMask: mask}
			seen[at]++
		}
		return out
	})
	key := func(r logRow) string { return r.key }
	mono := s.Of(s.FontSize(ts.SM), s.Font(theme.MonoFont()))
	rowBase := s.Of(s.Width(s.Fill), s.Padding(5, 10), s.Gap(12), s.Align(s.Start))
	radii := [4]s.Attr{
		s.Radius(0),
		s.Radius(theme.RadiusMD, theme.RadiusMD, 0, 0),
		s.Radius(0, 0, theme.RadiusMD, theme.RadiusMD),
		s.Radius(theme.RadiusMD),
	}
	var rowWarn, rowErr [4]s.Attr
	for i, rad := range radii {
		rowWarn[i] = s.Of(rowBase, s.Background(p.WarningSurface), rad)
		rowErr[i] = s.Of(rowBase, s.Background(p.DestructiveSurface), rad)
	}
	lvlStyle := s.Of(mono, s.Width(42), s.NoShrink(true), s.FontWeight(s.Semibold), s.SingleLine(true))
	list := ui.List(rows, key, func(r logRow, _ ui.ListRow) {
		entry := r.entry
		row := rowBase
		lvlColor := p.ForegroundSubtle
		switch entry.Level {
		case "warning", "warn":
			row = rowWarn[r.cornerMask]
			lvlColor = p.WarningSurfaceForeground
		case "error", "fatal":
			row = rowErr[r.cornerMask]
			lvlColor = p.DestructiveSurfaceFg
		case "info":
			lvlColor = p.IconBlue
		}
		ui.Row().Style(row).Children(func() {
			ui.Text(entry.Time.Format("15:04:05")).
				Style(mono, s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtlest), s.NoShrink(true), s.NoWrap(true))
			ui.Text(strings.ToUpper(shortLevel(entry.Level))).
				Style(lvlStyle, s.TextColor(lvlColor))
			ui.Text(entry.Message).
				Style(mono, s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0)).Selectable()
		})
	})
	list.Style(s.Grow(1)).Key("logs-list")
	if lst.AutoScroll.Peek() {
		list.ScrollToEnd()
	}
	ui.Watch(live(a, func() logsAutoScrollState {
		var last int64
		if n := len(a.Logs); n > 0 {
			last = a.Logs[n-1].Time.UnixNano()
		}
		return logsAutoScrollState{auto: lst.AutoScroll.Get(), count: len(a.Logs), lastUnix: last}
	}), func(st, _ logsAutoScrollState) {
		if st.auto {
			list.ScrollToEnd()
		}
	})
}

func copyVisibleLogs(a *app.App) {
	entries := a.Logs
	var sb strings.Builder
	for _, e := range entries {
		sb.WriteString(fmt.Sprintf("%s [%s] %s\n", e.Time.Format("15:04:05"), strings.ToUpper(e.Level), e.Message))
	}
	mygo.Clipboard.WriteText(sb.String())
	a.Notify(fmt.Sprintf(a.Tr("已复制 %d 条日志", "Copied %d log lines"), len(entries)))
}

func shortLevel(lvl string) string {
	if strings.EqualFold(lvl, "warning") {
		return "warn"
	}
	return lvl
}
