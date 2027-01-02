package pages

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/diagnostics"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/theme"
)

func TestRulesDiagModalQueriesDNSAndMatchesRules(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rules":
			_, _ = w.Write([]byte(`{"rules":[
				{"type":"DomainSuffix","payload":"openai.com","proxy":"Proxy"},
				{"type":"RuleSet","payload":"gfw","proxy":"Proxy"},
				{"type":"Match","payload":"*","proxy":"DIRECT"}
			]}`))
		case "/dns/query":
			_, _ = w.Write([]byte(`{
				"Status": 0,
				"Answer": [
					{"Name":"api.openai.com.","Type":1,"TTL":1,"Data":"198.18.0.42"}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	s := pm.Settings()
	s.ClashAPIHost = "127.0.0.1"
	s.ClashAPIPort = srv.Listener.Addr().(*net.TCPAddr).Port
	s.MixedPort = s.ClashAPIPort
	if err := pm.SaveSettings(s); err != nil {
		t.Fatal(err)
	}

	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.Page = app.PageRules
	a.SyncActivePage()
	a.CoreInfo.Status = model.CoreRunning

	rst := NewRulesState()
	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		RulesWith(a, rst, p, ts)
	}, 960, 720)

	if err := tester.Click("分流与 DNS 诊断"); err != nil {
		t.Fatalf("Click(分流与 DNS 诊断): %v", err)
	}
	tester.Frame()

	rst.Diag.Target.Set("https://api.openai.com/v1")
	tester.Frame()
	if err := tester.Click("测试"); err != nil {
		t.Fatalf("Click(测试): %v", err)
	}

	waitTesterText(t, tester, "198.18.0.42")
	for _, want := range []string{"精确命中 #1", "→ Proxy", "Fake-IP", "TTL 1s"} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q in diagnostics modal, texts: %v", want, tester.Texts())
		}
	}

	assertCleanReactiveState(t, tester)
}

func TestRulesDiagModalCloseMidQueryResetsRunningState(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rules":
			_, _ = w.Write([]byte(`{"rules":[{"type":"Match","payload":"*","proxy":"DIRECT"}]}`))
		case "/dns/query":
			close(started)
			<-release
			_, _ = w.Write([]byte(`{"Status":0,"Answer":[{"Name":"slow.test.","Type":1,"TTL":60,"Data":"1.2.3.4"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		srv.Close()
	})

	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	s := pm.Settings()
	s.ClashAPIHost = "127.0.0.1"
	s.ClashAPIPort = srv.Listener.Addr().(*net.TCPAddr).Port
	s.MixedPort = s.ClashAPIPort
	if err := pm.SaveSettings(s); err != nil {
		t.Fatal(err)
	}

	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.Page = app.PageRules
	a.SyncActivePage()
	a.CoreInfo.Status = model.CoreRunning

	rst := NewRulesState()
	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		RulesWith(a, rst, p, ts)
	}, 960, 720)

	if err := tester.Click("分流与 DNS 诊断"); err != nil {
		t.Fatalf("Click(分流与 DNS 诊断): %v", err)
	}
	tester.Frame()
	rst.Diag.Target.Set("slow.test")
	tester.Frame()
	if err := tester.Click("测试"); err != nil {
		t.Fatalf("Click(测试): %v", err)
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for /dns/query request")
	}

	// Close the modal while the DNS query is still in flight; Running must reset immediately
	// and the late response must not overwrite state or leave the modal wedged on reopen.
	rst.Diag.Open.Set(false)
	tester.Frame()
	if rst.Diag.Running.Peek() {
		t.Fatal("expected Running to clear when diagnostics modal closes mid-query")
	}
	close(release)
	time.Sleep(50 * time.Millisecond)
	rst.Diag.Open.Set(true)
	tester.Frame()
	if rst.Diag.Running.Peek() || tester.HasText("1.2.3.4") {
		t.Fatalf("stale query wedged or leaked into reopened modal; running=%v texts=%v", rst.Diag.Running.Peek(), tester.Texts())
	}

	assertCleanReactiveState(t, tester)
}

func TestQualityModalShowsDNSAndIPv6Leaks(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	score := 8
	a.ShowQualityModal = true
	a.QualityReport = diagnostics.Report{
		IP:        "203.0.113.19",
		CheckedAt: time.Now(),
		Quality: diagnostics.IPQuality{
			IP: "203.0.113.19",
		},
		DNSLeak: diagnostics.DNSLeakResult{
			Status: diagnostics.LeakDetected,
			Servers: []diagnostics.DNSServer{
				{IP: "223.5.5.5", Country: "China", ASN: "AS37963 Alibaba Cloud"},
			},
		},
		IPv6Leak: diagnostics.IPv6LeakResult{
			Status:   diagnostics.LeakDetected,
			DirectIP: "240e:1234::1",
		},
		Services: []diagnostics.ServiceResult{
			{Name: "Google", Status: 204, Elapsed: 85 * time.Millisecond},
		},
	}
	a.QualityReport.Quality.Location.Country = "Japan"
	a.QualityReport.Quality.Risk.Score = &score

	tester := pageTester(a, Modals, 960, 720)
	tester.Frame()

	for _, want := range []string{
		"DNS 泄露",
		"检测到 DNS 泄露",
		"223.5.5.5 · China · AS37963 Alibaba Cloud",
		"IPv6 泄露",
		"存在直连 IPv6",
		"240e:1234::1",
	} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q in quality modal, texts: %v", want, tester.Texts())
		}
	}

	// Switch to safe state and confirm UI updates reactively.
	a.UpdateUI(func() {
		a.QualityReport.CheckedAt = time.Now().Add(time.Second)
		a.QualityReport.DNSLeak = diagnostics.DNSLeakResult{
			Status:  diagnostics.LeakSafe,
			Servers: []diagnostics.DNSServer{{IP: "172.71.100.5", Country: "Japan", ASN: "AS13335 Cloudflare, Inc."}},
		}
		a.QualityReport.IPv6Leak = diagnostics.IPv6LeakResult{
			Status:  diagnostics.LeakSafe,
			ProxyIP: "2606:4700::1",
		}
	})
	tester.Frame()
	if !tester.HasText("未发现泄露") || !tester.HasText("代理出口正常") {
		t.Fatalf("expected safe DNS and IPv6 labels, texts: %v", tester.Texts())
	}

	assertCleanReactiveState(t, tester)
}
