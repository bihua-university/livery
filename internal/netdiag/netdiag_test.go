package netdiag

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/clashapi"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/sysproxy"
)

type fakeController struct {
	version    string
	versionErr error
	runtime    clashapi.RuntimeConfig
	runtimeErr error
	dns        []string
	dnsErr     error
}

func (f fakeController) Version(context.Context) (string, error) { return f.version, f.versionErr }
func (f fakeController) Runtime(context.Context) (clashapi.RuntimeConfig, error) {
	return f.runtime, f.runtimeErr
}
func (f fakeController) QueryDNS(context.Context, string) ([]string, error) { return f.dns, f.dnsErr }

func intPtr(v int) *int { return &v }

// listener serves TCP on the loopback and returns its address.
func listener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return ln.Addr().String()
}

// closedPort returns a loopback port nothing listens on.
func closedPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

func portOf(addr string) int {
	_, p, _ := net.SplitHostPort(addr)
	var n int
	fmt.Sscan(p, &n)
	return n
}

func testEnv() Env {
	var d net.Dialer
	return Env{
		Interfaces: func() ([]Interface, error) {
			return []Interface{
				{Name: "lo", Up: true, Loopback: true, Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}},
				{Name: "eth0", Up: true, Addrs: []netip.Addr{netip.MustParseAddr("fe80::1"), netip.MustParseAddr("192.168.1.20")}},
			}, nil
		},
		Dial:        d.DialContext,
		LookupHost:  func(context.Context, string) ([]string, error) { return []string{"93.184.216.34"}, nil },
		SystemProxy: func() (sysproxy.Status, error) { return sysproxy.Status{}, nil },
		HTTPClient:  func(*url.URL) *http.Client { return &http.Client{} },
		DNSHosts:    []string{"example.com"},
	}
}

func runningInput(mixed int) Input {
	return Input{
		GOOS:      "linux",
		Core:      Core{Found: true, Status: model.CoreRunning, Version: "1.19.34", PID: 42},
		APIHost:   "127.0.0.1",
		APIPort:   9090,
		MixedPort: mixed,
	}
}

func TestCheckCoreOutcomes(t *testing.T) {
	cases := []struct {
		core Core
		want Status
	}{
		{Core{Found: true, Status: model.CoreRunning}, Pass},
		{Core{Status: model.CoreRunning, External: true}, Pass},
		{Core{Found: true, Status: model.CoreStarting}, Unknown},
		{Core{Found: true, Status: model.CoreError, LastError: "listen tcp :7890: bind: address already in use"}, Fail},
		{Core{Found: false, Status: model.CoreStopped}, Fail},
		{Core{Found: true, Status: model.CoreStopped}, Skip}, // stopped on purpose is no problem
	}
	for _, tc := range cases {
		r := checkCore(context.Background(), Input{Core: tc.core}, Env{}, nil)
		if r.Status != tc.want {
			t.Errorf("core %+v: %v, want %v (%s)", tc.core, r.Status, tc.want, r.Summary.ZH)
		}
		if r.Status == Fail && len(r.Advice) == 0 {
			t.Errorf("core %+v fails without advice", tc.core)
		}
	}
}

func TestCheckControllerOutcomes(t *testing.T) {
	in := runningInput(7890)
	if r := checkController(context.Background(), in, Env{}, fakeController{version: "1.19.34"}); r.Status != Pass || !strings.Contains(r.Detail.ZH, "v1.19.34") {
		t.Fatalf("answering controller: %+v", r)
	}
	r := checkController(context.Background(), in, Env{}, fakeController{versionErr: &clashapi.StatusError{Code: 401, Body: "Unauthorized"}})
	if r.Status != Fail || !strings.Contains(r.Summary.ZH, "密钥不匹配") {
		t.Fatalf("401: %+v", r)
	}
	r = checkController(context.Background(), in, Env{}, fakeController{versionErr: syscall.ECONNREFUSED})
	if r.Status != Fail || !strings.Contains(r.Summary.ZH, "连接被拒绝") {
		t.Fatalf("refused: %+v", r)
	}
	in.Core.Status = model.CoreStopped
	if r := checkController(context.Background(), in, Env{}, nil); r.Status != Skip {
		t.Fatalf("stopped core: %+v", r)
	}
}

func TestCheckMixedPort(t *testing.T) {
	env := testEnv()
	busy := listener(t)
	port := portOf(busy)

	in := runningInput(port)
	if r := checkMixedPort(context.Background(), in, env, fakeController{runtime: clashapi.RuntimeConfig{MixedPort: intPtr(port)}}); r.Status != Pass {
		t.Fatalf("listening port: %+v", r)
	}
	// The profile keeps a port of its own: that one is checked, and the difference noted.
	other := closedPort(t)
	in = runningInput(other)
	r := checkMixedPort(context.Background(), in, env, fakeController{runtime: clashapi.RuntimeConfig{MixedPort: intPtr(port)}})
	if r.Status != Pass || !strings.Contains(r.Detail.ZH, fmt.Sprintf("当前配置使用端口 %d", port)) {
		t.Fatalf("profile port: %+v", r)
	}
	if r := checkMixedPort(context.Background(), in, env, fakeController{runtime: clashapi.RuntimeConfig{MixedPort: intPtr(other)}}); r.Status != Fail {
		t.Fatalf("closed port: %+v", r)
	}
	if r := checkMixedPort(context.Background(), in, env, fakeController{runtime: clashapi.RuntimeConfig{MixedPort: intPtr(0)}}); r.Status != Fail || !strings.Contains(r.Summary.ZH, "没有开启") {
		t.Fatalf("no inbound: %+v", r)
	}

	stopped := runningInput(port)
	stopped.Core.Status = model.CoreStopped
	if r := checkMixedPort(context.Background(), stopped, env, nil); r.Status != Unknown || !strings.Contains(r.Summary.ZH, "占用") {
		t.Fatalf("stopped core, taken port: %+v", r)
	}
	stopped.MixedPort = other
	if r := checkMixedPort(context.Background(), stopped, env, nil); r.Status != Skip {
		t.Fatalf("stopped core, free port: %+v", r)
	}
}

func TestCheckSystemProxyMatchesExpectation(t *testing.T) {
	const port = 7890
	here := sysproxy.Status{Enabled: true, Server: "127.0.0.1:7890", Bypass: sysproxy.NormalizeBypass("")}
	cases := []struct {
		name    string
		want    bool
		running bool
		st      sysproxy.Status
		err     error
		status  Status
		phrase  string
	}{
		{"off and clear", false, true, sysproxy.Status{}, nil, Skip, "系统代理未开启"},
		{"off and unreadable", false, true, sysproxy.Status{}, errors.New("no gsettings"), Skip, "系统代理未开启"},
		{"off, other program", false, true, sysproxy.Status{Enabled: true, Server: "10.0.0.2:3128"}, nil, Skip, "其他程序"},
		{"off, PAC", false, true, sysproxy.Status{AutoConfigURL: "http://wpad/proxy.pac"}, nil, Skip, "PAC"},
		{"off, leftover, core stopped", false, false, here, nil, Fail, "残留"},
		{"off, leftover, core running", false, true, here, nil, Fail, "仍指向 Livery"},
		{"on and matching", true, true, here, nil, Pass, "一致"},
		{"on, core stopped", true, false, here, nil, Fail, "核心未运行"},
		{"on, unreadable", true, true, sysproxy.Status{}, errors.New("no gsettings"), Unknown, "无法读取"},
		{"on, turned off", true, true, sysproxy.Status{}, nil, Fail, "已被关闭"},
		{"on, elsewhere", true, true, sysproxy.Status{Enabled: true, Server: "127.0.0.1:1080", Bypass: here.Bypass}, nil, Fail, "其他地址"},
		{"on, bypass differs", true, true, sysproxy.Status{Enabled: true, Server: "127.0.0.1:7890", Bypass: "localhost"}, nil, Fail, "绕过列表"},
		{"on, PAC", true, true, sysproxy.Status{AutoConfigURL: "http://wpad/proxy.pac"}, nil, Fail, "PAC"},
	}
	for _, tc := range cases {
		env := testEnv()
		env.SystemProxy = func() (sysproxy.Status, error) { return tc.st, tc.err }
		in := runningInput(port)
		in.SystemProxy = tc.want
		if !tc.running {
			in.Core.Status = model.CoreStopped
		}
		r := checkSystemProxy(context.Background(), in, env, nil)
		if r.Status != tc.status || !strings.Contains(r.Summary.ZH, tc.phrase) {
			t.Errorf("%s: %v %q, want %v containing %q", tc.name, r.Status, r.Summary.ZH, tc.status, tc.phrase)
		}
	}
}

func TestUnreadableSystemProxyNamesLinuxToolsOnlyOnLinux(t *testing.T) {
	env := testEnv()
	env.SystemProxy = func() (sysproxy.Status, error) { return sysproxy.Status{}, errors.New("no gsettings") }
	for goos, want := range map[string]bool{"linux": true, "windows": false, "darwin": false} {
		in := runningInput(7890)
		in.GOOS = goos
		in.SystemProxy = true
		r := checkSystemProxy(context.Background(), in, env, nil)
		named := slices.ContainsFunc(r.Advice, func(t Text) bool { return strings.Contains(t.ZH, "gsettings") })
		if r.Status != Unknown || named != want {
			t.Errorf("%s: %v, advice naming gsettings %v, want %v", goos, r.Status, named, want)
		}
	}
}

func TestCheckSystemProxyReadTimesOut(t *testing.T) {
	env := testEnv()
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	env.SystemProxy = func() (sysproxy.Status, error) { <-block; return sysproxy.Status{}, nil }
	in := runningInput(7890)
	in.SystemProxy = true
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if r := checkSystemProxy(ctx, in, env, nil); r.Status != Unknown {
		t.Fatalf("a hanging read should leave it undetermined: %+v", r)
	}
}

func TestCheckTUN(t *testing.T) {
	env := testEnv()
	env.Interfaces = func() ([]Interface, error) {
		return []Interface{{Name: "livery-tun", Up: true}, {Name: "tun-down", Up: false}}, nil
	}
	in := runningInput(7890)
	if r := checkTUN(context.Background(), in, env, nil); r.Status != Skip {
		t.Fatalf("TUN off: %+v", r)
	}
	in.TUN, in.TUNDevice = true, "livery-tun"
	ctrl := func(enable bool, device string) fakeController {
		return fakeController{runtime: clashapi.RuntimeConfig{TUN: &clashapi.TUNConfig{Enable: enable, Device: device}}}
	}
	if r := checkTUN(context.Background(), in, env, ctrl(true, "livery-tun")); r.Status != Pass {
		t.Fatalf("TUN up: %+v", r)
	}
	if r := checkTUN(context.Background(), in, env, ctrl(true, "tun-down")); r.Status != Fail {
		t.Fatalf("TUN down: %+v", r)
	}
	if r := checkTUN(context.Background(), in, env, ctrl(true, "missing")); r.Status != Fail || !strings.Contains(r.Summary.ZH, "找不到网卡") {
		t.Fatalf("TUN missing: %+v", r)
	}
	r := checkTUN(context.Background(), in, env, ctrl(false, ""))
	if r.Status != Fail || !strings.Contains(r.Advice[0].ZH, "CAP_NET_ADMIN") {
		t.Fatalf("TUN not enabled by the core: %+v", r)
	}
	in.GOOS = "windows"
	if r := checkTUN(context.Background(), in, env, ctrl(false, "")); !strings.Contains(r.Advice[0].ZH, "提权服务") {
		t.Fatalf("Windows advice: %+v", r.Advice)
	}
	in.GOOS = "darwin"
	if r := checkTUN(context.Background(), in, env, ctrl(true, "livery-tun")); r.Status != Pass {
		t.Fatalf("macOS names its utun itself: %+v", r)
	}
	in.GOOS = "linux"
	if r := checkTUN(context.Background(), in, env, fakeController{runtime: clashapi.RuntimeConfig{}}); r.Status != Unknown {
		t.Fatalf("no TUN state: %+v", r)
	}
	if r := checkTUN(context.Background(), in, env, fakeController{runtimeErr: syscall.ECONNREFUSED}); r.Status != Unknown {
		t.Fatalf("controller down: %+v", r)
	}
	in.Core.Status = model.CoreStopped
	if r := checkTUN(context.Background(), in, env, nil); r.Status != Skip {
		t.Fatalf("core stopped: %+v", r)
	}
}

func TestCheckNetwork(t *testing.T) {
	env := testEnv()
	env.ProbeAddrs = []string{listener(t)}
	if r := checkNetwork(context.Background(), Input{}, env, nil); r.Status != Pass || !strings.Contains(r.Detail.ZH, "eth0 192.168.1.20") {
		t.Fatalf("reachable: %+v", r)
	}
	env.ProbeAddrs = []string{fmt.Sprintf("127.0.0.1:%d", closedPort(t))}
	if r := checkNetwork(context.Background(), Input{}, env, nil); r.Status != Fail || !strings.Contains(r.Summary.ZH, "已连接局域网") {
		t.Fatalf("LAN only: %+v", r)
	}
	env.Interfaces = func() ([]Interface, error) {
		return []Interface{{Name: "lo", Up: true, Loopback: true, Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}}, nil
	}
	if r := checkNetwork(context.Background(), Input{TUN: true}, env, nil); r.Status != Fail || !strings.Contains(r.Summary.ZH, "未检测到") {
		t.Fatalf("offline: %+v", r)
	}
}

func TestCheckDNS(t *testing.T) {
	env := testEnv()
	in := runningInput(7890)
	broken := func(context.Context, string) ([]string, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "example.com", IsNotFound: true}
	}
	cases := []struct {
		name   string
		sys    func(context.Context, string) ([]string, error)
		ctrl   fakeController
		status Status
		phrase string
	}{
		{"both", env.LookupHost, fakeController{dns: []string{"198.18.0.1"}}, Pass, "正常"},
		{"old core", env.LookupHost, fakeController{dnsErr: clashapi.ErrUnsupported}, Pass, "正常"},
		{"dns module off", env.LookupHost, fakeController{dnsErr: &clashapi.StatusError{Code: 500, Body: `{"message":"DNS section is disabled"}`}}, Pass, "正常"},
		{"core fails", env.LookupHost, fakeController{dnsErr: errors.New("timeout")}, Fail, "核心 DNS 解析失败"},
		{"system fails", broken, fakeController{dns: []string{"1.2.3.4"}}, Fail, "系统 DNS 无法解析"},
		{"both fail", broken, fakeController{dnsErr: errors.New("timeout")}, Fail, "DNS 解析失败"},
	}
	for _, tc := range cases {
		env.LookupHost = tc.sys
		r := checkDNS(context.Background(), in, env, tc.ctrl)
		if r.Status != tc.status || !strings.Contains(r.Summary.ZH, tc.phrase) {
			t.Errorf("%s: %v %q", tc.name, r.Status, r.Summary.ZH)
		}
	}
	env.LookupHost = func(context.Context, string) ([]string, error) { return []string{"198.18.0.9"}, nil }
	stopped := in
	stopped.Core.Status = model.CoreStopped
	if r := checkDNS(context.Background(), stopped, env, nil); r.Status != Pass || !strings.Contains(r.Detail.ZH, "Fake-IP") {
		t.Fatalf("fake-IP system answers: %+v", r)
	}
}

func TestCheckSubscription(t *testing.T) {
	var status int
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	env := testEnv()
	in := runningInput(7890)

	in.Subscription = Subscription{Kind: "local"}
	if r := checkSubscription(context.Background(), in, env, nil); r.Status != Skip {
		t.Fatalf("local profile: %+v", r)
	}
	in.Subscription = Subscription{}
	if r := checkSubscription(context.Background(), in, env, nil); r.Status != Skip {
		t.Fatalf("no profile: %+v", r)
	}

	in.Subscription = Subscription{Kind: "remote", URL: srv.URL + "/sub?token=abc"}
	for code, want := range map[int]Status{200: Pass, 204: Pass, 403: Fail, 404: Fail, 429: Fail, 502: Fail} {
		status = code
		r := checkSubscription(context.Background(), in, env, nil)
		if r.Status != want || (want == Fail && len(r.Advice) == 0) {
			t.Errorf("HTTP %d: %+v", code, r)
		}
	}
	if gotUA != defaultSubUA {
		t.Errorf("User-Agent %q, want the one updates send", gotUA)
	}

	in.Subscription.UseProxy = true
	in.Core.Status = model.CoreStopped
	if r := checkSubscription(context.Background(), in, env, nil); r.Status != Unknown {
		t.Fatalf("proxy route with the core stopped: %+v", r)
	}
}

func TestRunRedactsAndReportsEveryCheck(t *testing.T) {
	const token = "s3cretTok"
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // refused, with the URL in the error
	subURL := strings.Replace(srv.URL, "http://", "http://alice:pw1234@", 1) + "/path/" + token + "?token=" + token

	env := testEnv()
	env.ProbeAddrs = []string{listener(t)}
	in := runningInput(closedPort(t))
	in.APISecret = "api-secret-xyz"
	in.Subscription = Subscription{Kind: "remote", URL: subURL}
	in.Username, in.HomeDir = "alice", "/home/alice"
	in.Core.Status = model.CoreError
	in.Core.LastError = "open /home/alice/.config/livery/config.yaml: token=" + token + " Bearer api-secret-xyz"

	var mu sync.Mutex
	seen := map[ID][]Status{}
	final := map[ID]Result{}
	Run(context.Background(), in, env, fakeController{}, func(r Result) {
		mu.Lock()
		defer mu.Unlock()
		seen[r.ID] = append(seen[r.ID], r.Status)
		final[r.ID] = r
	})
	for _, id := range Order {
		if st := seen[id]; len(st) != 2 || st[0] != Running || !st[1].Done() {
			t.Errorf("%s reported %v, want Running then an outcome", id, st)
		}
	}
	if final[CheckSubscription].Status != Fail {
		t.Fatalf("subscription: %+v", final[CheckSubscription])
	}
	for id, r := range final {
		all := r.Summary.ZH + r.Summary.EN + r.Detail.ZH + r.Detail.EN
		for _, a := range r.Advice {
			all += a.ZH + a.EN
		}
		for _, leak := range []string{token, "pw1234", "alice", "api-secret-xyz", "/home/"} {
			if strings.Contains(all, leak) {
				t.Errorf("%s leaks %q: %s", id, leak, all)
			}
		}
	}
	if d := final[CheckCore].Detail.ZH; !strings.Contains(d, "~/.config/livery") {
		t.Errorf("home directory should read ~: %q", d)
	}
}

func TestRunTimesOutHangingChecks(t *testing.T) {
	env := testEnv()
	env.ProbeAddrs = nil
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	env.SystemProxy = func() (sysproxy.Status, error) { <-block; return sysproxy.Status{}, nil }
	env.LookupHost = func(ctx context.Context, _ string) ([]string, error) { <-block; return nil, ctx.Err() }
	in := Input{Core: Core{Found: true, Status: model.CoreStopped}, SystemProxy: true, MixedPort: closedPort(t)}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	var mu sync.Mutex
	final := map[ID]Status{}
	Run(ctx, in, env, nil, func(r Result) {
		mu.Lock()
		final[r.ID] = r.Status
		mu.Unlock()
	})
	if time.Since(start) > 2*time.Second {
		t.Fatalf("Run took %v past its deadline", time.Since(start))
	}
	if final[CheckDNS] != Unknown {
		t.Fatalf("a hanging DNS lookup ends undetermined, got %v", final[CheckDNS])
	}
}

func TestRedactorAndMasking(t *testing.T) {
	in := Input{
		Subscription: Subscription{URL: "https://bob:hunter22@sub.example.net:8443/api/v1/client/subscribe?token=AbCd1234&flag=clash"},
		APISecret:    "ctl-secret",
		Username:     `CORP\bob`,
		HomeDir:      `C:\Users\bob`,
	}
	r := NewRedactor(in)
	cases := map[string]string{
		`Get "https://bob:***@sub.example.net:8443/api/v1/client/subscribe?token=AbCd1234&flag=clash": EOF`: "",
		"dial tcp: lookup sub.example.net: no such host":                                                    "sub.example.net",
		"token AbCd1234 expired":                         "AbCd1234",
		"redirect to https://cdn.other.example/x?sig=zz": "cdn.other.example",
		"auth failed: password=letmein&user=x":           "letmein",
		"Authorization: Bearer abcdefgh123":              "abcdefgh123",
		`open C:\Users\bob\AppData\x: denied`:            `C:\Users\bob`,
		"secret ctl-secret rejected":                     "ctl-secret",
		"user bob is not allowed":                        "bob",
	}
	for in, leak := range cases {
		out := r.String(in)
		for _, l := range []string{leak, "hunter22", "AbCd1234", "sub.example.net"} {
			if l != "" && strings.Contains(out, l) {
				t.Errorf("String(%q) = %q still holds %q", in, out, l)
			}
		}
	}
	if got := r.String("bobcat and kebob stay"); got != "bobcat and kebob stay" {
		t.Errorf("the name is taken out as a word only: %q", got)
	}
	if got := r.String("TCP 127.0.0.1:7890 · 3 ms"); got != "TCP 127.0.0.1:7890 · 3 ms" {
		t.Errorf("plain detail changed: %q", got)
	}

	masked := MaskAddresses("lan 192.168.1.20, v6 2001:db8::5, [2001:db8::7]:53, lo 127.0.0.1:7890, ::1, fake 198.18.0.3, probe 223.5.5.5:443, ver v1.19.34, time 15:04:05", []string{"223.5.5.5:443"})
	for _, gone := range []string{"192.168.1.20", "2001:db8::5", "2001:db8::7"} {
		if strings.Contains(masked, gone) {
			t.Errorf("%q not masked: %s", gone, masked)
		}
	}
	for _, kept := range []string{"127.0.0.1:7890", "::1", "198.18.0.3", "223.5.5.5:443", "v1.19.34", "15:04:05", "x.x.x.x"} {
		if !strings.Contains(masked, kept) {
			t.Errorf("%q should stay: %s", kept, masked)
		}
	}
}

func TestReport(t *testing.T) {
	results := []Result{
		{ID: CheckNetwork, Status: Pass, Summary: T("可以直连公网", "reachable"), Detail: Same("eth0 192.168.1.20"), Elapsed: 12 * time.Millisecond},
		{ID: CheckSystemProxy, Status: Fail, Summary: T("系统代理被改为其他地址", "elsewhere"), Detail: Same("10.1.2.3:3128"), Advice: []Text{T("关闭其他代理软件", "quit others")}},
		{ID: CheckTUN, Status: Skip, Summary: T("未开启 TUN 模式", "off")},
		{ID: CheckDNS, Status: Unknown, Summary: T("超时", "timed out")},
	}
	meta := ReportMeta{GeneratedAt: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC), AppVersion: "0.2.1", Platform: "linux/amd64"}
	zh := Report(results, meta, false)
	for _, want := range []string{"Livery 网络诊断报告", "正常 1 · 异常 1 · 跳过 1 · 无法判断 1", "需要处理:", "[异常] 系统代理: 系统代理被改为其他地址", "- 关闭其他代理软件", "x.x.x.x", "已隐藏订阅地址"} {
		if !strings.Contains(zh, want) {
			t.Errorf("report lacks %q:\n%s", want, zh)
		}
	}
	if strings.Contains(zh, "192.168.1.20") || strings.Contains(zh, "10.1.2.3") {
		t.Errorf("report keeps addresses:\n%s", zh)
	}
	meta.KeepAddresses = true
	en := Report(results, meta, true)
	if !strings.Contains(en, "10.1.2.3:3128") || !strings.Contains(en, "[Problem] System proxy: elsewhere") {
		t.Errorf("English report keeping addresses:\n%s", en)
	}
	if got := ReportFileName(meta.GeneratedAt); got != "livery-diagnosis-20261230-090000.txt" {
		t.Errorf("file name %q", got)
	}
}
