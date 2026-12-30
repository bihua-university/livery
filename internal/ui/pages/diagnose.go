package pages

import (
	"fmt"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/netdiag"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// Diagnose renders the network diagnosis: the verdict and its actions first, then the problems
// found with what to do about them, then every check.
func Diagnose(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.ScrollView().Key("diag-scroll").Style(s.Grow(1), s.Padding(16, 20, 28, 20)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(840), s.Gap(16)).Children(func() {
				diagVerdict(a, p, ts)
				ui.Show(live(a, func() bool { return len(diagProblemResults(a)) > 0 }), func() {
					diagProblems(a, p, ts)
				})
				ui.Show(live(a, func() bool { return len(a.DiagResults) > 0 }), func() {
					diagChecks(a, p, ts)
				})
			})
		})
	})
}

// diagVerdictKind is what the verdict card says, and so how it looks.
type diagVerdictKind uint8

const (
	verdictNever diagVerdictKind = iota
	verdictRunning
	verdictProblems // a check failed
	verdictUnsure   // none failed, but some could not tell
	verdictClear
)

func currentVerdict(a *app.App) diagVerdictKind {
	c := a.DiagCounts()
	switch {
	case a.DiagRunning:
		return verdictRunning
	case a.DiagFinishedAt.IsZero():
		return verdictNever
	case c.Fail > 0:
		return verdictProblems
	case c.Unknown > 0:
		return verdictUnsure
	}
	return verdictClear
}

func diagVerdict(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.Card(p, func() {
		ui.Row().Style(s.Gap(12), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(12), s.Grow(1), s.MinWidth(260), s.Align(s.Center)).Children(func() {
				ui.DynamicOn(live(a, func() diagVerdictKind { return currentVerdict(a) }), func(v diagVerdictKind) {
					bg, fg := p.AccentSurface, p.Primary
					switch v {
					case verdictRunning:
						bg, fg = p.ProgressSurface, p.ProgressSurfaceForeground
					case verdictProblems:
						bg, fg = p.DestructiveSurface, p.DestructiveSurfaceFg
					case verdictUnsure:
						bg, fg = p.WarningSurface, p.WarningSurfaceForeground
					case verdictClear:
						bg, fg = p.SuccessSurface, p.SuccessSurfaceForeground
					}
					ui.Box().Style(
						s.Width(36), s.Height(36), s.NoShrink(true), s.Radius(theme.RadiusLG),
						s.Background(bg), s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
						switch v {
						case verdictRunning:
							ui.Spinner().Style(s.FontSize(18), s.TextColor(fg)).Label(a.Tr("检测中", "Checking"))
						case verdictProblems, verdictUnsure:
							ui.Icon(icons.Alert).Style(s.FontSize(18), s.TextColor(fg))
						case verdictClear:
							ui.Icon(icons.Check).Style(s.FontSize(18), s.TextColor(fg))
						default:
							ui.Icon(icons.Stethoscope).Style(s.FontSize(18), s.TextColor(fg))
						}
					})
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(live(a, func() string { return diagHeadline(a) })).Key("diag-verdict").
						Style(s.FontSize(ts.LG), s.FontWeight(s.Semibold), s.TextColor(p.Foreground))
					ui.Text(live(a, func() string { return diagProgressLine(a) })).Key("diag-progress-text").
						Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
				})
			})
			diagActions(a, p, ts)
		})

		ui.Show(live(a, func() bool { return a.DiagRunning }), func() {
			ui.ProgressBar(live(a, func() float64 {
				c := a.DiagCounts()
				if c.Total == 0 {
					return 0
				}
				return float64(c.Done) / float64(c.Total)
			})).Key("diag-progress").Style(s.Width(s.Fill), s.Height(4), s.TextColor(p.IconBlue))
		})

		// Before a run, say what it does; after a clean one, where to look next.
		ui.DynamicOn(live(a, func() diagVerdictKind { return currentVerdict(a) }), func(v diagVerdictKind) {
			note := s.Of(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
			switch v {
			case verdictNever:
				ui.Text(a.Tr("节点慢或打不开网站时，请用概览页的“节点质量检测”检查当前节点。",
					"For a slow node or sites that will not open, use “Check egress” on the Overview.")).Style(note)
			case verdictClear:
				ui.Text(a.Tr("如果仍然打不开网站，问题可能在节点：请用概览页的“节点质量检测”。",
					"If sites still do not open, the node may be at fault: use “Check egress” on the Overview.")).
					Key("diag-all-clear").Style(note)
			}
		})
	}).Style(s.Padding(14, 16), s.Gap(12))
}

func diagActions(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.Row().Style(s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
		components.Checkbox(a, "diag-keep-ip", &a.DiagKeepAddresses, a.Tr("导出时保留 IP", "Keep IPs in export"), nil).
			Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
		components.ActionButton(p, ts, icons.Download, live(a, func() string {
			if a.DiagExporting {
				return a.Tr("导出中...", "Exporting...")
			}
			return a.Tr("导出报告", "Export report")
		})).Key("diag-export").
			Disabled(live(a, func() bool { return a.DiagRunning || a.DiagFinishedAt.IsZero() || a.DiagExporting })).
			OnClick(a.Act(a.ExportDiagnosis))
		// The label follows the run, so the button keeps its key and focus across it.
		components.PrimaryActionButton(p, ts, icons.Play, live(a, func() string {
			switch currentVerdict(a) {
			case verdictNever:
				return a.Tr("开始检测", "Start")
			case verdictRunning:
				return a.Tr("检测中...", "Checking...")
			}
			return a.Tr("重新检测", "Run again")
		})).Key("diag-run").
			Disabled(live(a, func() bool { return a.DiagRunning })).
			OnClick(a.Act(a.StartDiagnosis))
	})
}

func diagHeadline(a *app.App) string {
	c := a.DiagCounts()
	switch currentVerdict(a) {
	case verdictRunning:
		return a.Tr("正在检测...", "Checking...")
	case verdictProblems:
		if a.English() {
			line := fmt.Sprintf("%d problem%s found", c.Fail, plural(c.Fail))
			if c.Unknown > 0 {
				line += fmt.Sprintf(", %d undetermined", c.Unknown)
			}
			return line
		}
		if c.Unknown > 0 {
			return fmt.Sprintf("发现 %d 项异常，%d 项无法判断", c.Fail, c.Unknown)
		}
		return fmt.Sprintf("发现 %d 项异常", c.Fail)
	case verdictUnsure:
		return a.Tr(fmt.Sprintf("%d 项无法判断", c.Unknown), fmt.Sprintf("%d check%s undetermined", c.Unknown, plural(c.Unknown)))
	case verdictClear:
		return a.Tr("未发现异常", "No problems found")
	}
	return a.Tr("检查客户端和本机网络", "Check the client and this device's network")
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func diagProgressLine(a *app.App) string {
	c := a.DiagCounts()
	switch currentVerdict(a) {
	case verdictNever:
		return a.Tr("检查本地网络、Mihomo 核心、控制接口、Mixed 端口、系统代理、DNS、TUN 和当前订阅。只读取状态，不会修改配置或系统网络设置。",
			"Checks the local network, the Mihomo core, its controller and mixed port, the system proxy, DNS, TUN and the active subscription. It only reads: no setting is changed.")
	case verdictRunning:
		return fmt.Sprintf(a.Tr("已完成 %d/%d 项，只读取状态，不改动设置", "%d of %d done; nothing is changed"), c.Done, c.Total)
	}
	return fmt.Sprintf(a.Tr("检测完成于 %s，用时 %s", "Checked at %s in %s"), a.DiagFinishedAt.Format("15:04:05"), diagTook(a.DiagFinishedAt.Sub(a.DiagStartedAt)))
}

// diagTook formats how long a run took. Many runs end within a second, which whole seconds
// would show as 0.
func diagTook(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%d ms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}

func diagProblemResults(a *app.App) []netdiag.Result {
	var out []netdiag.Result
	for _, r := range a.DiagResults {
		if r.Status.Notable() {
			out = append(out, r)
		}
	}
	return out
}

// diagLook is how a status shows: its chip's colors.
func diagLook(p theme.Palette, st netdiag.Status) (bg, fg, dot s.Color) {
	switch st {
	case netdiag.Pass:
		return p.SuccessSurface, p.SuccessSurfaceForeground, p.Success
	case netdiag.Fail:
		return p.DestructiveSurface, p.DestructiveSurfaceFg, p.Destructive
	case netdiag.Unknown:
		return p.WarningSurface, p.WarningSurfaceForeground, p.Warning
	case netdiag.Running:
		return p.ProgressSurface, p.ProgressSurfaceForeground, p.IconBlue
	}
	return p.Tag, p.ForegroundSubtle, p.ForegroundSubtlest
}

func tr(a *app.App, t netdiag.Text) string { return a.Tr(t.ZH, t.EN) }

func diagProblems(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts, nil, a.Tr("需要处理", "Needs attention"), "", nil, func() {
		ui.Column().Key("diag-problems").Style(s.Width(s.Fill)).Children(func() {
			ui.For(live(a, func() []netdiag.Result { return diagProblemResults(a) }), func(r netdiag.Result) netdiag.ID {
				return r.ID
			}, func(r netdiag.Result) {
				diagProblem(a, p, ts, r)
			})
		})
	})
}

func diagProblem(a *app.App, p theme.Palette, ts theme.TypeScale, r netdiag.Result) {
	id := string(r.ID)
	bg, fg, dot := diagLook(p, r.Status)
	ui.Column().Key("diag-problem-"+id).Style(
		s.Width(s.Fill), s.Gap(6), s.Padding(12, 14), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Border),
	).Children(func() {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text(tr(a, netdiag.Title(r.ID))).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
			label := netdiag.StatusLabel(r.Status)
			components.StatusChip(ts, tr(a, label), bg, fg, dot)
		})
		ui.Text(tr(a, r.Summary)).Style(s.FontSize(ts.SM), s.TextColor(p.Foreground))
		if detail := tr(a, r.Detail); detail != "" {
			ui.Text(detail).Key("diag-cause-"+id).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtle))
		}
		if len(r.Advice) > 0 {
			ui.Column().Key("diag-advice-"+id).Style(s.Gap(3), s.Padding(4, 0, 0, 0)).Children(func() {
				ui.Text(a.Tr("建议", "What to try")).Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle))
				for i, advice := range r.Advice {
					mark := "•"
					if len(r.Advice) > 1 {
						mark = fmt.Sprintf("%d.", i+1)
					}
					ui.Row().Style(s.Gap(6), s.Align(s.Start)).Children(func() {
						ui.Text(mark).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.FontFeatures("tnum"), s.NoShrink(true))
						ui.Text(tr(a, advice)).Style(s.FontSize(ts.SM), s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0))
					})
				}
			})
		}
	})
}

func diagChecks(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.SettingsGroup(p, ts, nil, a.Tr("全部检测项", "All checks"), "", func() {
		diagCounts(a, p, ts)
	}, func() {
		ui.For(live(a, func() []netdiag.Result { return slices.Clone(a.DiagResults) }), func(r netdiag.Result) netdiag.ID {
			return r.ID
		}, func(r netdiag.Result) {
			diagCheckRow(a, p, ts, r)
		})
	})
}

// diagCounts tallies the outcomes beside the list's title.
func diagCounts(a *app.App, p theme.Palette, ts theme.TypeScale) {
	tallies := []struct {
		key   string
		st    netdiag.Status
		count func(netdiag.Counts) int
	}{
		{"diag-count-pass", netdiag.Pass, func(c netdiag.Counts) int { return c.Pass }},
		{"diag-count-fail", netdiag.Fail, func(c netdiag.Counts) int { return c.Fail }},
		{"diag-count-skip", netdiag.Skip, func(c netdiag.Counts) int { return c.Skip }},
		{"diag-count-unknown", netdiag.Unknown, func(c netdiag.Counts) int { return c.Unknown }},
	}
	ui.Row().Key("diag-summary").Style(s.Gap(12), s.Wrap(true)).Children(func() {
		for _, t := range tallies {
			_, _, dot := diagLook(p, t.st)
			ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(theme.RadiusFull), s.Background(dot))
				ui.Text(tr(a, netdiag.StatusLabel(t.st))).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
				ui.Text(live(a, func() string { return fmt.Sprint(t.count(a.DiagCounts())) })).Key(t.key).
					Style(s.FontSize(ts.XS), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(p.Foreground))
			})
		}
	})
}

func diagCheckRow(a *app.App, p theme.Palette, ts theme.TypeScale, r netdiag.Result) {
	id := string(r.ID)
	ui.Row().Key("diag-row-"+id).Style(
		s.Width(s.Fill), s.Gap(10), s.Align(s.Start), s.Padding(10, 14), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Border),
	).Children(func() {
		label := tr(a, netdiag.StatusLabel(r.Status))
		ui.Box().Key("diag-status-"+id).Label(label).Tooltip(label).
			Style(s.Width(16), s.Height(20), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).
			Children(func() { diagStatusIcon(p, r.Status) })
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Text(tr(a, netdiag.Title(r.ID))).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
				summary := tr(a, r.Summary)
				if summary == "" {
					summary = label
				}
				color := p.ForegroundSubtle
				if r.Status.Notable() {
					_, color, _ = diagLook(p, r.Status)
				}
				ui.Text(summary).Key("diag-summary-"+id).Style(s.FontSize(ts.SM), s.TextColor(color), s.MinWidth(0))
			})
			// A problem's evidence shows above with what to do; here it would only repeat.
			if detail := tr(a, r.Detail); detail != "" && !r.Status.Notable() {
				ui.Text(detail).Key("diag-detail-"+id).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtlest), s.MaxLines(2))
			}
		})
	})
}

func diagStatusIcon(p theme.Palette, st netdiag.Status) {
	_, _, dot := diagLook(p, st)
	switch st {
	case netdiag.Running:
		ui.Spinner().Style(s.FontSize(13), s.TextColor(dot))
	case netdiag.Pass:
		ui.Icon(icons.Check).Style(s.FontSize(14), s.TextColor(dot))
	case netdiag.Fail:
		ui.Icon(icons.X).Style(s.FontSize(14), s.TextColor(dot))
	case netdiag.Unknown:
		ui.Icon(icons.Alert).Style(s.FontSize(14), s.TextColor(dot))
	case netdiag.Skip:
		ui.Icon(icons.Minus).Style(s.FontSize(14), s.TextColor(dot))
	default:
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(theme.RadiusFull), s.BorderWidth(1.5), s.BorderColor(p.ForegroundSubtlest))
	}
}
