package pages

import (
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/netdiag"
	"github.com/bihua-university/livery/internal/profile"
)

func TestDiagnosePageShowsProgressResultsAndProblems(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateTestPorts(t, pm)
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.Page = app.PageDiagnose

	tester := pageTester(a, Diagnose, 1000, 1400)
	for _, text := range []string{"检查客户端和本机网络", "开始检测", "不会修改配置或系统网络设置", "节点质量检测"} {
		if !tester.HasText(text) {
			t.Errorf("before a run the page should show %q", text)
		}
	}
	if tester.HasText("全部检测项") || tester.HasText("需要处理") {
		t.Error("no results before a run")
	}

	// A run in progress: every check listed, the finished ones with their outcome.
	start := time.Unix(1_000_000, 0)
	a.UpdateUI(func() {
		a.DiagRunning = true
		a.DiagStartedAt = start
		a.DiagResults = netdiag.PendingResults()
		a.DiagResults[0] = netdiag.Result{ID: netdiag.CheckNetwork, Status: netdiag.Pass, Summary: netdiag.T("可以直连公网", "reachable")}
		a.DiagResults[1] = netdiag.Result{ID: netdiag.CheckCore, Status: netdiag.Running}
	})
	tester.Advance(300 * time.Millisecond)
	for _, text := range []string{"检测中...", "正在检测...", "已完成 1/8 项", "本地网络连通性", "可以直连公网", "远程订阅可达性", "等待中"} {
		if !tester.HasText(text) {
			t.Errorf("while running the page should show %q", text)
		}
	}

	// Done: the problems found, with their detail and advice, and the counts.
	a.UpdateUI(func() {
		a.DiagRunning = false
		a.DiagFinishedAt = start.Add(1500 * time.Millisecond)
		for i := range a.DiagResults {
			a.DiagResults[i].Status = netdiag.Pass
		}
		a.DiagResults[4] = netdiag.Result{ID: netdiag.CheckSystemProxy, Status: netdiag.Fail,
			Summary: netdiag.T("系统代理已被关闭，与 Livery 设置不一致", "off"), Detail: netdiag.Same("127.0.0.1:7890"),
			Advice: []netdiag.Text{netdiag.T("开启“系统代理守卫”可以自动恢复。", "Proxy Guard")}}
		a.DiagResults[6] = netdiag.Result{ID: netdiag.CheckTUN, Status: netdiag.Skip, Summary: netdiag.T("未开启 TUN 模式", "off")}
		a.DiagResults[7] = netdiag.Result{ID: netdiag.CheckSubscription, Status: netdiag.Unknown, Summary: netdiag.T("订阅设置为经本地代理更新，但核心未运行", "unknown")}
	})
	tester.Advance(300 * time.Millisecond)
	for _, text := range []string{"重新检测", "检测完成于", "用时 1.5 s", "发现 1 项异常，1 项无法判断", "需要处理", "系统代理已被关闭，与 Livery 设置不一致", "127.0.0.1:7890", "开启“系统代理守卫”可以自动恢复。", "订阅设置为经本地代理更新，但核心未运行", "未开启 TUN 模式", "全部检测项"} {
		if !tester.HasText(text) {
			t.Errorf("after the run the page should show %q", text)
		}
	}
	// What needs the user comes before the list of every check.
	problems, _ := tester.Find("需要处理")
	checks, _ := tester.Find("全部检测项")
	if problems.Y >= checks.Y {
		t.Errorf("problems at y=%v should show above all checks at y=%v", problems.Y, checks.Y)
	}
	if tester.HasText("检测中...") {
		t.Error("the run button should offer a new run")
	}

	// A clean run says so.
	a.UpdateUI(func() {
		for i := range a.DiagResults {
			a.DiagResults[i] = netdiag.Result{ID: a.DiagResults[i].ID, Status: netdiag.Pass}
		}
	})
	tester.Advance(300 * time.Millisecond)
	if !tester.HasText("未发现异常") || tester.HasText("需要处理") {
		t.Error("a clean run should say no problems were found, and list none")
	}
	if !tester.HasText("如果仍然打不开网站，问题可能在节点：请用概览页的“节点质量检测”。") {
		t.Error("a clean run should point at the egress check")
	}

	// In English.
	a.SettingsData.Language = model.LangEN
	en := pageTester(a, Diagnose, 1000, 1400)
	for _, text := range []string{"No problems found", "Run again", "All checks", "Subscription reachability"} {
		if !en.HasText(text) {
			t.Errorf("in English the page should show %q", text)
		}
	}

	if u, w, e := tester.Untracked(), tester.OwnedWrites(), tester.StaticEffects(); len(u)+len(w)+len(e) > 0 {
		t.Errorf("reactive mistakes: untracked %v, owned writes %v, static effects %v", u, w, e)
	}
}

func TestDiagHeadlineCountsProblems(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateTestPorts(t, pm)
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.DiagStartedAt = time.Unix(1_000_000, 0)
	a.DiagFinishedAt = a.DiagStartedAt.Add(time.Second)
	set := func(statuses ...netdiag.Status) {
		a.DiagResults = netdiag.PendingResults()
		for i, st := range statuses {
			a.DiagResults[i].Status = st
		}
	}
	cases := []struct {
		statuses []netdiag.Status
		lang     model.LanguageMode
		want     string
	}{
		{[]netdiag.Status{netdiag.Fail, netdiag.Fail, netdiag.Unknown}, model.LangZH, "发现 2 项异常，1 项无法判断"},
		{[]netdiag.Status{netdiag.Fail, netdiag.Pass}, model.LangEN, "1 problem found"},
		{[]netdiag.Status{netdiag.Fail, netdiag.Fail, netdiag.Unknown}, model.LangEN, "2 problems found, 1 undetermined"},
		{[]netdiag.Status{netdiag.Unknown, netdiag.Pass}, model.LangZH, "1 项无法判断"},
		{[]netdiag.Status{netdiag.Unknown, netdiag.Unknown}, model.LangEN, "2 checks undetermined"},
		{[]netdiag.Status{netdiag.Pass, netdiag.Skip}, model.LangZH, "未发现异常"},
	}
	for _, tc := range cases {
		a.SettingsData.Language = tc.lang
		set(tc.statuses...)
		if got := diagHeadline(a); got != tc.want {
			t.Errorf("%v in %s: headline %q, want %q", tc.statuses, tc.lang, got, tc.want)
		}
	}
}
