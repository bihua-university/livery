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

// diagTracks lay the checks beside the problems found, the problems below on narrow windows.
var diagTracks = s.Tracks(s.Fr(3).Min(320), s.Fr(2).Min(260))

// Diagnose renders the one-click network diagnosis: what it checks, its progress, every
// check's outcome, and the problems found with what to try.
func Diagnose(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.ScrollView().Key("diag-scroll").Style(s.Grow(1), s.Padding(16, 20, 28, 20)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			diagHeader(a, p, ts)
			ui.Show(live(a, func() bool { return len(a.DiagResults) > 0 }), func() {
				diagSummary(a, p, ts)
				ui.Box().Style(s.Width(s.Fill), s.Columns(diagTracks), s.Gap(12), s.Align(s.Start)).Children(func() {
					diagChecks(a, p, ts)
					diagProblems(a, p, ts)
				})
			})
		})
	})
}

// diagPhase is where the diagnosis is: never run, running, or done.
type diagPhase uint8

const (
	diagNever diagPhase = iota
	diagRunning
	diagDone
)

func currentDiagPhase(a *app.App) diagPhase {
	switch {
	case a.DiagRunning:
		return diagRunning
	case a.DiagFinishedAt.IsZero():
		return diagNever
	}
	return diagDone
}

func diagHeader(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.Card(p, func() {
		ui.Row().Style(s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Box().Style(
				s.Width(36), s.Height(36), s.Radius(theme.RadiusLG),
				s.Background(p.AccentSurface), s.Align(s.Center), s.Justify(s.Center),
			).Children(func() {
				ui.Icon(icons.Stethoscope).Style(s.FontSize(18), s.TextColor(p.Primary))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(220), s.Gap(2)).Children(func() {
				ui.Text(a.Tr("网络故障诊断", "Network diagnosis")).Key("diag-title").
					Style(s.FontSize(ts.LG), s.FontWeight(s.Semibold), s.TextColor(p.Foreground))
				ui.Text(a.Tr("排查客户端与本机网络问题；节点出口质量请用概览页的“节点质量检测”。",
					"Troubleshoot the client and this device's network; for the node's egress, use “Check egress” on the Overview.")).
					Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
			})
			ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
				components.Checkbox(a, "diag-keep-ip", &a.DiagKeepAddresses, a.Tr("报告保留 IP 地址", "Keep IPs in report"), nil)
				components.ActionButton(p, ts, icons.Download, live(a, func() string {
					if a.DiagExporting {
						return a.Tr("导出中...", "Exporting...")
					}
					return a.Tr("导出报告", "Export report")
				})).Key("diag-export").
					Disabled(live(a, func() bool { return currentDiagPhase(a) != diagDone || a.DiagExporting })).
					OnClick(a.Act(a.ExportDiagnosis))
				components.LiveActionButton(p, ts, func() (*ui.SVG, string) {
					a.Track()
					switch currentDiagPhase(a) {
					case diagRunning:
						return icons.Refresh, a.Tr("检测中...", "Checking...")
					case diagDone:
						return icons.Refresh, a.Tr("重新检测", "Run again")
					}
					return icons.Play, a.Tr("开始检测", "Start")
				}).Key("diag-run").
					Disabled(live(a, func() bool { return a.DiagRunning })).
					OnClick(a.Act(a.StartDiagnosis))
			})
		})

		ui.ProgressBar(live(a, func() float64 {
			c := a.DiagCounts()
			if c.Total == 0 {
				return 0
			}
			return float64(c.Done) / float64(c.Total)
		})).Key("diag-progress").Style(s.Width(s.Fill), s.Height(5))

		ui.Text(live(a, func() string { return diagProgressLine(a) })).Key("diag-progress-text").
			Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
	}).Style(s.Padding(14, 16), s.Gap(10))
}

func diagProgressLine(a *app.App) string {
	c := a.DiagCounts()
	switch currentDiagPhase(a) {
	case diagRunning:
		return fmt.Sprintf(a.Tr("正在检测 %d/%d，只读取状态，不修改任何设置…", "Checking %d of %d; nothing is changed…"), c.Done, c.Total)
	case diagDone:
		took := a.DiagFinishedAt.Sub(a.DiagStartedAt).Round(100 * time.Millisecond)
		line := fmt.Sprintf(a.Tr("检测完成 · %s · 用时 %s", "Done · %s · took %s"), a.DiagFinishedAt.Format("15:04:05"), took)
		if n := c.Fail + c.Unknown; n > 0 {
			return line + fmt.Sprintf(a.Tr(" · %d 项需要关注", " · %d need attention"), n)
		}
		return line + a.Tr(" · 未发现异常", " · no problems found")
	}
	return a.Tr("一次检查本地网络、Mihomo 核心、控制接口、Mixed 端口、系统代理、DNS、TUN 和当前订阅；只读取状态，不会修改配置或系统网络设置。",
		"Checks the local network, the Mihomo core, its controller and mixed port, the system proxy, DNS, TUN and the active subscription at once. It only reads: no setting is changed.")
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

func diagStatusChip(a *app.App, p theme.Palette, ts theme.TypeScale, st netdiag.Status) ui.Element {
	bg, fg, dot := diagLook(p, st)
	label := netdiag.StatusLabel(st)
	return components.StatusChip(ts, a.Tr(label.ZH, label.EN), bg, fg, dot)
}

func tr(a *app.App, t netdiag.Text) string { return a.Tr(t.ZH, t.EN) }

func diagSummary(a *app.App, p theme.Palette, ts theme.TypeScale) {
	tiles := []struct {
		key   string
		st    netdiag.Status
		count func(netdiag.Counts) int
	}{
		{"diag-count-pass", netdiag.Pass, func(c netdiag.Counts) int { return c.Pass }},
		{"diag-count-fail", netdiag.Fail, func(c netdiag.Counts) int { return c.Fail }},
		{"diag-count-skip", netdiag.Skip, func(c netdiag.Counts) int { return c.Skip }},
		{"diag-count-unknown", netdiag.Unknown, func(c netdiag.Counts) int { return c.Unknown }},
	}
	ui.Box().Key("diag-summary").Style(s.Width(s.Fill), s.Columns(s.Repeat(4, s.Fr(1).Min(110))), s.Gap(10)).Children(func() {
		for _, tile := range tiles {
			_, fg, dot := diagLook(p, tile.st)
			if tile.st == netdiag.Pass || tile.st == netdiag.Skip {
				fg = p.Foreground
			}
			label := netdiag.StatusLabel(tile.st)
			components.Card(p, func() {
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Box().Style(s.Width(8), s.Height(8), s.Radius(theme.RadiusFull), s.Background(dot))
					ui.Text(tr(a, label)).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.SingleLine(true), s.Grow(1))
					ui.Text(live(a, func() string { return fmt.Sprint(tile.count(a.DiagCounts())) })).Key(tile.key).
						Style(s.FontSize(ts.XL), s.FontWeight(s.Semibold), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.TextColor(fg))
				})
			}).Style(s.Padding(8, 14), s.Gap(0))
		}
	})
}

func diagChecks(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.Card(p, func() {
		components.SectionHeader(p, ts, a.Tr("检测项目", "Checks"), nil)
		ui.Column().Style(s.Gap(0)).Children(func() {
			ui.For(live(a, func() []netdiag.Result { return slices.Clone(a.DiagResults) }), func(r netdiag.Result) netdiag.ID {
				return r.ID
			}, func(r netdiag.Result) {
				diagCheckRow(a, p, ts, r)
			})
		})
	}).Style(s.Padding(14, 16), s.Gap(8), s.MinWidth(0))
}

func diagCheckRow(a *app.App, p theme.Palette, ts theme.TypeScale, r netdiag.Result) {
	id := string(r.ID)
	ui.Column().Key("diag-row-"+id).Style(s.Gap(3), s.Padding(8, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Border)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Start)).Children(func() {
			ui.Box().Key("diag-status-" + id).Children(func() { diagStatusChip(a, p, ts, r.Status) })
			ui.Text(tr(a, netdiag.Title(r.ID))).Style(s.FontSize(ts.SM), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true), s.NoShrink(true))
			ui.Text(tr(a, r.Summary)).Key("diag-summary-"+id).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.Grow(1), s.MinWidth(0))
			if r.Status == netdiag.Running {
				ui.Spinner().Style(s.FontSize(12), s.TextColor(p.Primary)).Label(a.Tr("检测中", "Checking"))
			}
			if r.Status.Done() && r.Elapsed > 0 {
				ui.Text(fmt.Sprintf("%d ms", r.Elapsed.Milliseconds())).Style(monoSmall(p, ts), s.TextColor(p.ForegroundSubtlest), s.NoShrink(true))
			}
		})
		if detail := tr(a, r.Detail); detail != "" {
			ui.Text(detail).Key("diag-detail-"+id).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtlest), s.MaxLines(2))
		}
	})
}

func diagProblems(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.Card(p, func() {
		components.SectionHeader(p, ts, a.Tr("异常汇总与建议", "Problems & suggestions"), nil)
		ui.DynamicOn(live(a, func() diagPhase {
			if currentDiagPhase(a) == diagDone && a.DiagCounts().Fail+a.DiagCounts().Unknown == 0 {
				return diagDone
			}
			return diagNever
		}), func(phase diagPhase) {
			if phase == diagDone {
				ui.Row().Key("diag-all-clear").Style(s.Gap(8), s.Padding(6, 0)).Children(func() {
					ui.Icon(icons.Check).Style(s.FontSize(16), s.TextColor(p.Success))
					ui.Text(a.Tr("未发现异常，客户端与本机网络工作正常。", "No problems found: the client and this device's network work.")).
						Style(s.FontSize(ts.SM), s.TextColor(p.Foreground))
				})
			}
		})
		ui.Show(live(a, func() bool { return a.DiagRunning && a.DiagCounts().Fail+a.DiagCounts().Unknown == 0 }), func() {
			ui.Text(a.Tr("检测进行中，发现的问题会显示在这里。", "Checking; problems found show here.")).
				Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
		})
		ui.Column().Key("diag-problems").Style(s.Gap(10)).Children(func() {
			ui.For(live(a, func() []netdiag.Result {
				var out []netdiag.Result
				for _, r := range a.DiagResults {
					if r.Status.Notable() {
						out = append(out, r)
					}
				}
				return out
			}), func(r netdiag.Result) netdiag.ID { return r.ID }, func(r netdiag.Result) {
				diagProblem(a, p, ts, r)
			})
		})
	}).Style(s.Padding(14, 16), s.Gap(10), s.MinWidth(0))
}

func diagProblem(a *app.App, p theme.Palette, ts theme.TypeScale, r netdiag.Result) {
	id := string(r.ID)
	bg, _, dot := diagLook(p, r.Status)
	ui.Column().Key("diag-problem-"+id).Style(
		s.Gap(6), s.Padding(10, 12), s.Radius(theme.RadiusLG), s.Background(bg),
		s.BorderWidth(0, 0, 0, 3), s.BorderColor(dot),
	).Children(func() {
		ui.Row().Style(s.Gap(8)).Children(func() {
			diagStatusChip(a, p, ts, r.Status)
			ui.Text(tr(a, netdiag.Title(r.ID))).Style(s.FontSize(ts.SM), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1))
		})
		ui.Text(tr(a, r.Summary)).Style(s.FontSize(ts.SM), s.TextColor(p.Foreground))
		if detail := tr(a, r.Detail); detail != "" {
			ui.Text(a.Tr("详情：", "Detail: ")+detail).Key("diag-cause-"+id).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtle))
		}
		if len(r.Advice) > 0 {
			ui.Column().Key("diag-advice-" + id).Style(s.Gap(3)).Children(func() {
				ui.Text(a.Tr("建议：", "Try:")).Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle))
				for _, advice := range r.Advice {
					ui.Text("• "+tr(a, advice)).Style(s.FontSize(ts.XS), s.TextColor(p.Foreground))
				}
			})
		}
	})
}
