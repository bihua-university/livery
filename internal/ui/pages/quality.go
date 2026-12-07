package pages

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/diagnostics"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// qualityShown is what decides the quality modal's report: whether a check runs, and when the
// report shown was checked.
type qualityShown struct {
	checking  bool
	checkedAt time.Time
}

func qualityModal(a *app.App, p theme.Palette, ts theme.TypeScale) {
	components.ModalShell(a, p, &a.ShowQualityModal, 500, func() {
		ui.Text(a.Tr("节点质量检测", "Egress quality")).Style(modalTitle(p, ts))
		muted := s.TextColor(p.ForegroundSubtle)
		ui.DynamicOn(live(a, func() qualityShown {
			return qualityShown{a.QualityChecking(), a.QualityReport.CheckedAt}
		}), func(shown qualityShown) {
			report := a.QualityReport
			switch {
			case shown.checking:
				ui.Text(a.Tr("正在通过代理检测当前出口…", "Checking the current route through the proxy…")).Style(muted)
			case report.CheckedAt.IsZero():
				ui.Text(a.Tr("请在核心运行时检测当前出口。", "Run the check while the core is active.")).Style(muted)
			default:
				qualityReport(a, p, ts, report)
			}
		})
		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("重新检测", "Check again")).Key("quality-retry").
				Disabled(live(a, func() bool {
					return a.QualityChecking() || a.CoreInfo.Status != model.CoreRunning || a.IsCoreBusy()
				})).
				OnClick(a.Act(a.CheckQuality))
			components.ActionButton(p, ts, nil, a.Tr("关闭", "Close")).Key("quality-close").OnClick(a.Act(func() {
				a.ShowQualityModal = false
			}))
		})
	})
}

func qualityReport(a *app.App, p theme.Palette, ts theme.TypeScale, report diagnostics.Report) {
	ui.Text(a.Tr("检测时间 ", "Checked at ")+report.CheckedAt.Format("15:04:05")).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
	if report.IP != "" {
		parts := []string{report.IP}
		for _, place := range []string{report.Quality.Location.Country, report.Quality.Location.City} {
			if place != "" {
				parts = append(parts, place)
			}
		}
		ui.Text(strings.Join(parts, " · ")).Style(s.FontSize(ts.LG), s.TextColor(p.Foreground))
	}
	risk := report.Quality.Risk
	switch {
	case report.IPError != nil:
		ui.Text(a.Tr("出口信息查询失败", "Egress lookup failed")).Tooltip(report.IPError.Error()).Style(s.TextColor(p.Warning))
	case risk.Score == nil:
		ui.Text(a.Tr("IPQuery 风险评分暂无数据", "IPQuery risk score unavailable")).Style(s.TextColor(p.ForegroundSubtle))
	default:
		parts := []string{fmt.Sprintf(a.Tr("IPQuery 风险评分 %d/100", "IPQuery risk score %d/100"), *risk.Score)}
		if risk.VPN {
			parts = append(parts, "VPN")
		}
		if risk.Proxy {
			parts = append(parts, a.Tr("代理", "Proxy"))
		}
		if risk.Tor {
			parts = append(parts, "Tor")
		}
		if risk.Datacenter {
			parts = append(parts, a.Tr("数据中心", "Datacenter"))
		}
		ui.Text(strings.Join(parts, " · ")).Style(s.FontSize(ts.SM), s.TextColor(p.Foreground))
	}
	ui.Divider()
	for _, service := range report.Services {
		ui.Row().Key(service.Name).Children(func() {
			ui.Text(service.Name).Style(s.Grow(1), s.TextColor(p.Foreground))
			label, color := a.Tr("未收到响应", "No response"), p.ForegroundSubtle
			if service.Status != 0 {
				label = fmt.Sprintf("HTTP %d · %d ms", service.Status, service.Elapsed.Milliseconds())
				color = p.Success
				if service.Status >= 400 {
					color = p.Warning
				}
			}
			ui.Text(label).Style(s.FontSize(ts.SM), s.TextColor(color))
		})
	}
}
