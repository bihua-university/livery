package pages

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

var diagRecordTypes = []string{"A", "AAAA", "CNAME", "TXT"}

type rulesDiagOutcome struct {
	Ran        bool
	Target     string
	IsIP       bool
	ProxyMode  model.ProxyMode
	CoreActive bool
	Match      profile.RuleMatchResult
	DNS        model.DNSQueryResult
	DNSError   string
}

// RulesDiagState holds Rules-page-local state for the Routing & DNS Diagnostics modal.
type RulesDiagState struct {
	Open      *ui.Signal[bool]
	Target    *ui.Signal[string]
	RecordIdx *ui.Signal[int] // 0=A, 1=AAAA, 2=CNAME, 3=TXT
	Running   *ui.Signal[bool]
	ResultRev *ui.Signal[uint64]

	outcome rulesDiagOutcome
	runGen  atomic.Uint64
}

// NewRulesDiagState constructs default state for the Routing & DNS Diagnostics modal.
func NewRulesDiagState() *RulesDiagState {
	return &RulesDiagState{
		Open:      ui.NewSignal(false),
		Target:    ui.NewSignal(""),
		RecordIdx: ui.NewSignal(0),
		Running:   ui.NewSignal(false),
		ResultRev: ui.NewSignal(uint64(0)),
	}
}

// OpenModal displays the diagnostics modal.
func (st *RulesDiagState) OpenModal() {
	st.Open.Set(true)
}

// Release cancels any in-flight lookup and clears cached result state when hidden/closed.
func (st *RulesDiagState) Release() {
	st.runGen.Add(1)
	st.Running.Set(false)
	st.outcome = rulesDiagOutcome{}
	st.ResultRev.Set(st.ResultRev.Peek() + 1)
}

func (st *RulesDiagState) run(a *app.App) {
	if st.Running.Peek() {
		return
	}
	host, _, isIP := profile.NormalizeLookupTarget(st.Target.Peek())
	if host == "" {
		a.Notify(a.Tr("请输入要诊断的域名、URL 或 IP", "Enter a domain, URL, or IP to test"))
		return
	}
	st.Target.Set(host)

	qIdx := st.RecordIdx.Peek()
	if qIdx < 0 || qIdx >= len(diagRecordTypes) {
		qIdx = 0
	}
	qtype := diagRecordTypes[qIdx]

	gen := st.runGen.Add(1)
	st.Running.Set(true)
	coreActive := a.CoreInfo.Status == model.CoreRunning
	mode := a.SettingsData.ProxyMode
	rulesSnap := append([]model.RuleEntry(nil), a.Rules...)
	client := a.APIClient()

	go func() {
		out := rulesDiagOutcome{
			Ran:        true,
			Target:     host,
			IsIP:       isIP,
			ProxyMode:  mode,
			CoreActive: coreActive,
		}

		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()

		if len(rulesSnap) == 0 {
			if coreActive {
				if liveRules, err := client.GetRules(ctx); err == nil && len(liveRules) > 0 {
					rulesSnap = liveRules
				}
			}
			if len(rulesSnap) == 0 {
				rulesSnap = a.PM.ActiveRules()
			}
		}

		var resolvedIPs []string
		if coreActive && !isIP {
			dnsRes, err := client.QueryDNS(ctx, host, qtype)
			if err != nil {
				out.DNSError = err.Error()
			} else {
				out.DNS = dnsRes
				for _, ans := range dnsRes.Answers {
					if ans.Type == 1 || ans.Type == 28 {
						resolvedIPs = append(resolvedIPs, ans.Data)
					}
				}
			}
		}

		out.Match = profile.MatchRules(host, resolvedIPs, rulesSnap)

		a.UpdateUI(func() {
			if st.runGen.Load() != gen {
				return
			}
			st.Running.Set(false)
			if !st.Open.Peek() {
				return
			}
			st.outcome = out
			st.ResultRev.Set(st.ResultRev.Peek() + 1)
		})
	}()
}

type diagBodyKey struct {
	running bool
	rev     uint64
}

func rulesDiagModal(a *app.App, st *RulesDiagState, p theme.Palette, ts theme.TypeScale) {
	if st == nil {
		return
	}
	ui.Watch(st.Open.Get, func(open, prev bool) {
		if prev && !open {
			st.runGen.Add(1)
			st.Running.Set(false)
		}
	})
	components.SignalModalShell(p, st.Open, 600, func() {
		running := st.Running.Get
		ui.Text(a.Tr("分流与 DNS 诊断", "Routing & DNS Diagnostics")).Style(modalTitle(p, ts))

		// Query bar: target input, DNS record type selector, and Run button.
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			components.TextField(st.Target, a.Tr("域名或 IP，如 openai.com", "Domain or IP, e.g. openai.com"), func() {
				st.run(a)
			}).Key("diag-target").AutoFocus().Style(s.Grow(1), s.Height(32), s.Background(p.Panel))

			components.Segmented(p, ts, st.RecordIdx, diagRecordTypes).Key("diag-qtype")

			runLabel := func() string {
				if running() {
					return a.Tr("测试中...", "Testing...")
				}
				return a.Tr("测试", "Test")
			}
			components.PrimaryActionButton(p, ts, icons.Zap, runLabel).Key("diag-run").
				Style(s.Height(32)).
				Disabled(func() bool { return running() || strings.TrimSpace(st.Target.Get()) == "" }).
				OnClick(func() { st.run(a) })
		})

		ui.DynamicOn(func() diagBodyKey {
			return diagBodyKey{running: running(), rev: st.ResultRev.Get()}
		}, func(k diagBodyKey) {
			if k.running {
				ui.Row().Style(s.Width(s.Fill), s.Padding(20, 0), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					ui.Spinner()
					ui.Text(a.Tr("正在查询 Mihomo DNS 并匹配生效规则...", "Querying Mihomo DNS and matching rules...")).
						Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
				})
				return
			}
			out := st.outcome
			if !out.Ran {
				ui.Text(a.Tr("输入目标域名或 IP，测试当前生效分流规则的命中顺序，并通过 Mihomo /dns/query 检查实际解析结果（含 Fake-IP 识别）。", "Enter a domain or IP to trace active rule matching priority and inspect Mihomo /dns/query records (including Fake-IP detection).")).
					Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.MaxLines(3))
				return
			}
			rulesDiagResultView(a, p, ts, out)
		})

		components.ModalActions(func() {
			components.ActionButton(p, ts, nil, a.Tr("关闭", "Close")).Key("diag-close").
				OnClick(func() { st.Open.Set(false) })
		}).Style(s.Width(s.Fill))
	})
}

func rulesDiagResultView(a *app.App, p theme.Palette, ts theme.TypeScale, out rulesDiagOutcome) {
	mono := s.Of(s.FontSize(ts.SM), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.SingleLine(true))
	monoXS := s.Of(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.SingleLine(true))
	sectionLabel := s.Of(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))

	ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
		ui.Divider()

		// Warn when Global or Direct mode bypasses routing rules.
		if out.ProxyMode == model.ModeGlobal || out.ProxyMode == model.ModeDirect {
			modeName := a.Tr("全局模式", "Global Mode")
			if out.ProxyMode == model.ModeDirect {
				modeName = a.Tr("直连模式", "Direct Mode")
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Icon(icons.Alert).Style(s.FontSize(13), s.TextColor(p.Warning), s.NoShrink(true))
				ui.Text(fmt.Sprintf(a.Tr("当前为%s，所有流量将绕过以下分流规则", "Currently in %s; traffic bypasses routing rules below"), modeName)).
					Style(s.FontSize(ts.XS), s.TextColor(p.Warning), s.Grow(1))
			})
		}

		// Section 1: Routing rule match (flat on modal surface, no nested card box).
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(a.Tr("分流规则匹配", "Routing Rule Match")).Style(sectionLabel)
				ui.Spacer()
				switch {
				case !out.Match.Matched:
					ui.Text(a.Tr("未命中规则", "No rule matched")).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
				case len(out.Match.PrecedingOpaque) == 0:
					ui.Text(fmt.Sprintf(a.Tr("精确命中 #%d", "Exact #%d"), out.Match.Index)).
						Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.Success), s.SingleLine(true))
				default:
					ui.Text(fmt.Sprintf(a.Tr("候选 #%d · 上方有 %d 条动态规则", "Candidate #%d · %d dynamic above"), out.Match.Index, len(out.Match.PrecedingOpaque))).
						Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.Warning), s.SingleLine(true))
				}
			})

			if out.Match.Matched {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Text(fmt.Sprintf("#%d", out.Match.Index)).Style(monoXS, s.TextColor(p.ForegroundSubtlest), s.NoShrink(true))
					ui.Text(out.Match.Rule.Type).Style(monoXS, s.TextColor(p.ForegroundSubtle), s.NoShrink(true))
					ui.Text(out.Match.Rule.Payload).Style(mono, s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0))
					ui.Text("→ "+out.Match.Rule.Proxy).Style(mono, s.FontWeight(s.Medium), s.TextColor(ruleOutboundColor(p, out.Match.Rule.Proxy)), s.NoShrink(true))
				})
				if out.Match.MatchedIP != "" {
					ui.Text(fmt.Sprintf(a.Tr("经解析 IP %s 命中此 CIDR 规则", "Matched CIDR via resolved IP %s"), out.Match.MatchedIP)).
						Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
				}
			} else {
				ui.Text(a.Tr("当前配置规则表中未找到匹配的显式规则", "No explicit rule matched in the active rule table")).
					Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
			}

			if len(out.Match.PrecedingOpaque) > 0 {
				limit := min(len(out.Match.PrecedingOpaque), 3)
				parts := make([]string, limit)
				for i := range limit {
					r := out.Match.PrecedingOpaque[i]
					parts[i] = fmt.Sprintf("%s(%s)→%s", r.Type, r.Payload, r.Proxy)
				}
				suffix := ""
				if len(out.Match.PrecedingOpaque) > limit {
					suffix = fmt.Sprintf(a.Tr(" 等 %d 条", " +%d more"), len(out.Match.PrecedingOpaque)-limit)
				}
				ui.Text(a.Tr("上方由内核动态判定的规则：", "Kernel-evaluated rules above: ")+strings.Join(parts, "、")+suffix).
					Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.MaxLines(2))
			}
		})

		// Section 2: Mihomo /dns/query records (for domain targets)
		if !out.IsIP {
			ui.Divider()
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(a.Tr("Mihomo DNS 解析", "Mihomo DNS Lookup")).Style(sectionLabel)
					ui.Spacer()
					if out.CoreActive && out.DNSError == "" {
						summary := fmt.Sprintf("%s · %s · %d ms", out.DNS.QType, dnsRCodeName(out.DNS.Status), out.DNS.Elapsed.Milliseconds())
						ui.Text(summary).Style(monoXS, s.TextColor(p.ForegroundSubtlest))
					}
				})

				switch {
				case !out.CoreActive:
					ui.Text(a.Tr("核心未运行，已跳过 /dns/query（仅展示本地规则匹配）", "Core is stopped; skipped /dns/query and showing local rule match only.")).
						Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
				case out.DNSError != "":
					ui.Text(out.DNSError).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.Destructive), s.MaxLines(3))
				case len(out.DNS.Answers) == 0:
					ui.Text(a.Tr("未返回解析记录", "No DNS answer records returned")).
						Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
				default:
					limit := min(len(out.DNS.Answers), 8)
					for i := range limit {
						ans := out.DNS.Answers[i]
						ui.Row().Key(fmt.Sprintf("dns-ans-%d", i)).Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
							ui.Text(dnsRecordTypeName(ans.Type)).Style(monoXS, s.Width(42), s.NoShrink(true), s.TextColor(p.ForegroundSubtle))
							ui.Text(ans.Data).Style(mono, s.TextColor(p.Foreground), s.Grow(1), s.MinWidth(0))
							if (ans.Type == 1 || ans.Type == 28) && profile.IsFakeIP(ans.Data) {
								ui.Text("Fake-IP").Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.IconBlue), s.NoShrink(true), s.SingleLine(true))
							}
							ui.Text(fmt.Sprintf("TTL %ds", ans.TTL)).
								Style(monoXS, s.TextColor(p.ForegroundSubtlest), s.NoShrink(true))
						})
					}
					if len(out.DNS.Answers) > limit {
						ui.Text(fmt.Sprintf(a.Tr("其余 %d 条记录已折叠", "+%d more records"), len(out.DNS.Answers)-limit)).
							Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtlest))
					}
				}
			})
		}
	})
}

func dnsRCodeName(code int) string {
	switch code {
	case 0:
		return "NOERROR"
	case 1:
		return "FORMERR"
	case 2:
		return "SERVFAIL"
	case 3:
		return "NXDOMAIN"
	case 4:
		return "NOTIMP"
	case 5:
		return "REFUSED"
	default:
		return fmt.Sprintf("RCODE %d", code)
	}
}

func dnsRecordTypeName(t uint16) string {
	switch t {
	case 1:
		return "A"
	case 5:
		return "CNAME"
	case 12:
		return "PTR"
	case 15:
		return "MX"
	case 16:
		return "TXT"
	case 28:
		return "AAAA"
	case 33:
		return "SRV"
	case 65:
		return "HTTPS"
	default:
		return fmt.Sprintf("TYPE%d", t)
	}
}
