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

// logsShown is what the logs card shows: a placeholder, or the list following its end or not.
type logsShown uint8

const (
	logsShowList logsShown = iota
	logsShowFollowing
	logsLoading
	logsEmpty
)

// Logs renders the dense terminal-style core log viewer backed by on-demand disk tailing.
func Logs(a *app.App, p theme.Palette, ts theme.TypeScale) {
	// The page loads the entries it shows as the filter changes and new ones arrive.
	ui.WatchFunc(a.Rev, func(_, _ uint64) {
		if a.SyncLogsForView() {
			a.Touch()
		}
	}, nil)

	ui.Column().Style(pageStyle).Children(func() {
		ui.Row().Style(toolbarStyle).Children(func() {
			level, commitLevel := components.Field(a, &a.LogLevelIdx)
			components.Segmented(p, ts, level, []string{
				a.Tr("全部", "All"),
				"Info",
				"Warn",
				"Error",
				"Debug",
			}).Key("log-lvl-seg").OnChange(commitLevel)

			search, commitSearch := components.Field(a, &a.LogSearch)
			ui.SearchField(search).OnChange(commitSearch).
				Placeholder(a.Tr("过滤日志关键字...", "Filter logs...")).
				Key("log-search").Style(s.Width(220))

			ui.Spacer()

			ui.Show(live(a, func() bool { return a.LogsLoading && a.IsLogsLoaded() }), func() {
				ui.Spinner().Style(s.FontSize(13), s.TextColor(p.Primary)).Label(a.Tr("正在刷新日志", "Refreshing logs"))
			})

			components.ActionButton(p, ts, nil, a.Tr("自动滚动", "Auto-scroll")).
				Style(s.When(live(a, func() bool { return a.LogAutoScroll }), s.Background(p.Selected), s.BorderColor(p.Primary))).
				OnClick(a.Act(func() { a.LogAutoScroll = !a.LogAutoScroll }))

			components.LiveActionButton(p, ts, func() (*ui.SVG, string) {
				if a.Track(); a.LogPaused {
					return icons.Play, a.Tr("继续", "Resume")
				}
				return icons.Pause, a.Tr("暂停", "Pause")
			}).OnClick(a.Act(func() { a.LogPaused = !a.LogPaused }))
			if a.LogStore != nil {
				components.IconActionButton(p, icons.Folder, a.Tr("打开日志目录", "Open Logs Folder")).OnClick(func() {
					app.OpenFolderInOS(a.LogStore.Dir())
				})
			}
			components.IconActionButton(p, icons.Copy, a.Tr("复制日志", "Copy Logs")).OnClick(a.Act(func() { copyVisibleLogs(a) }))
			components.IconActionButton(p, icons.Trash, a.Tr("清空日志", "Clear Logs")).OnClick(a.Act(a.ClearLogs))
		})

		ui.Column().Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Background(p.Card),
			s.BorderWidth(1),
			s.BorderColor(p.CardBorder),
			s.Radius(theme.RadiusXL),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.DynamicOn(live(a, func() logsShown {
				switch {
				case a.LogsLoading && !a.IsLogsLoaded():
					return logsLoading
				case len(a.Logs) == 0:
					return logsEmpty
				case a.LogAutoScroll:
					return logsShowFollowing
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
					logsList(a, p, ts, shown == logsShowFollowing)
				}
			})
		})
	})
}

// logRow is a log entry as the list shows it, keyed by its time and how many entries of that
// time came before it: the key stays as the window of entries slides, so rows already shown stay.
type logRow struct {
	key   string
	entry model.LogEntry
}

func logsList(a *app.App, p theme.Palette, ts theme.TypeScale, follow bool) {
	rows := live(a, func() []logRow {
		out := make([]logRow, len(a.Logs))
		seen := make(map[int64]int, len(a.Logs))
		for i, e := range a.Logs {
			at := e.Time.UnixNano()
			out[i] = logRow{fmt.Sprintf("%d-%d", at, seen[at]), e}
			seen[at]++
		}
		return out
	})
	key := func(r logRow) string { return r.key }
	mono := s.Of(s.FontSize(ts.SM), s.Font(theme.MonoFont()))
	rowBase := s.Of(s.Padding(4, 12), s.Gap(10), s.Align(s.Start))
	rowWarn := s.Of(rowBase, s.Background(p.WarningSurface))
	rowErr := s.Of(rowBase, s.Background(p.DestructiveSurface))
	list := ui.List(rows, key, func(r logRow, _ ui.ListRow) {
		entry := r.entry
		row := rowBase
		lvlColor := p.ForegroundSubtle
		switch entry.Level {
		case "warning", "warn":
			row = rowWarn
			lvlColor = p.WarningSurfaceForeground
		case "error", "fatal":
			row = rowErr
			lvlColor = p.DestructiveSurfaceFg
		case "info":
			lvlColor = p.IconBlue
		}
		ui.Row().Style(row).Children(func() {
			ui.Text(entry.Time.Format("15:04:05")).
				Style(mono, s.FontFeatures("tnum"), s.TextColor(p.ForegroundSubtlest), s.NoWrap(true))
			ui.Text(fmt.Sprintf("%-5s", strings.ToUpper(shortLevel(entry.Level)))).
				Style(mono, s.FontWeight(s.Semibold), s.TextColor(lvlColor), s.NoWrap(true))
			ui.Text(entry.Message).
				Style(mono, s.TextColor(p.Foreground), s.Grow(1)).Selectable()
		})
	}).Style(s.Grow(1))
	if follow {
		list.FollowEnd()
	}
	list.Key("logs-list")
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
