package netdiag

import (
	"fmt"
	"strings"
	"time"
)

// StatusLabel returns how a status reads.
func StatusLabel(s Status) Text {
	switch s {
	case Running:
		return T("检测中", "Checking")
	case Pass:
		return T("正常", "OK")
	case Fail:
		return T("异常", "Problem")
	case Skip:
		return T("跳过", "Skipped")
	case Unknown:
		return T("无法判断", "Undetermined")
	}
	return T("等待中", "Waiting")
}

// Counts is how many checks ended in each outcome.
type Counts struct{ Pass, Fail, Skip, Unknown, Done, Total int }

// Count tallies results.
func Count(results []Result) Counts {
	c := Counts{Total: len(results)}
	for _, r := range results {
		switch r.Status {
		case Pass:
			c.Pass++
		case Fail:
			c.Fail++
		case Skip:
			c.Skip++
		case Unknown:
			c.Unknown++
		}
		if r.Status.Done() {
			c.Done++
		}
	}
	return c
}

// ReportMeta is what a report says of where it was made.
type ReportMeta struct {
	GeneratedAt time.Time
	Duration    time.Duration
	AppVersion  string
	Platform    string // GOOS/GOARCH
	// KeepAddresses leaves IP addresses in; by default they are masked.
	KeepAddresses bool
	// ProbeAddrs are the public resolvers the network check dials, which masking keeps.
	ProbeAddrs []string
}

// Report renders results as the text file users export, in English when en is set. The results
// carry no subscription address, secret or account name already; unless meta.KeepAddresses, the
// report masks IP addresses too.
func Report(results []Result, meta ReportMeta, en bool) string {
	tr := func(zh, eng string) string {
		if en {
			return eng
		}
		return zh
	}
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	line("%s", tr("Livery 网络诊断报告", "Livery network diagnosis report"))
	line("%s", strings.Repeat("=", 32))
	line("%s: %s", tr("生成时间", "Generated"), meta.GeneratedAt.Format("2006-01-02 15:04:05 -07:00"))
	if meta.AppVersion != "" {
		line("%s: %s", tr("Livery 版本", "Livery version"), meta.AppVersion)
	}
	if meta.Platform != "" {
		line("%s: %s", tr("系统平台", "Platform"), meta.Platform)
	}
	if meta.Duration > 0 {
		line("%s: %s", tr("检测用时", "Took"), meta.Duration.Round(10*time.Millisecond))
	}
	privacy := tr("已隐藏订阅地址、令牌、密钥、用户名和 IP 地址", "Subscription address, tokens, secrets, user name and IP addresses are hidden")
	if meta.KeepAddresses {
		privacy = tr("已隐藏订阅地址、令牌、密钥和用户名（保留了 IP 地址）", "Subscription address, tokens, secrets and user name are hidden (IP addresses kept)")
	}
	line("%s: %s", tr("脱敏", "Privacy"), privacy)
	c := Count(results)
	line("%s: %s %d · %s %d · %s %d · %s %d", tr("汇总", "Summary"),
		StatusLabel(Pass).In(en), c.Pass, StatusLabel(Fail).In(en), c.Fail,
		StatusLabel(Skip).In(en), c.Skip, StatusLabel(Unknown).In(en), c.Unknown)
	line("")

	var notable []Result
	for _, r := range results {
		if r.Status.Notable() {
			notable = append(notable, r)
		}
	}
	if len(notable) == 0 {
		line("%s", tr("未发现异常。", "No problems found."))
	} else {
		line("%s", tr("需要处理:", "Needs attention:"))
		for _, r := range notable {
			line("  - [%s] %s: %s", StatusLabel(r.Status).In(en), Title(r.ID).In(en), r.Summary.In(en))
		}
	}
	line("")

	for _, r := range results {
		line("[%s] %s", StatusLabel(r.Status).In(en), Title(r.ID).In(en))
		if s := r.Summary.In(en); s != "" {
			line("  %s: %s", tr("结果", "Result"), s)
		}
		if d := r.Detail.In(en); d != "" {
			line("  %s: %s", tr("详情", "Detail"), d)
		}
		if r.Elapsed > 0 {
			line("  %s: %s", tr("用时", "Took"), ms(r.Elapsed))
		}
		if len(r.Advice) > 0 {
			line("  %s:", tr("建议", "Suggestions"))
			for _, a := range r.Advice {
				line("    - %s", a.In(en))
			}
		}
		line("")
	}
	out := b.String()
	if !meta.KeepAddresses {
		out = MaskAddresses(out, meta.ProbeAddrs)
	}
	return out
}

// ReportFileName is the name an export of a report made at t is offered under.
func ReportFileName(t time.Time) string {
	return "livery-diagnosis-" + t.Format("20060102-150405") + ".txt"
}
