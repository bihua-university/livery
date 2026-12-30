// Package netdiag runs Livery's one-click network troubleshooting. It looks at this device's
// network and at the client itself (core, controller, inbound port, system proxy, DNS, TUN and
// the active subscription) and answers each check passed, failed, skipped or undetermined, with
// the reason and what to try. It only reads: it never changes settings, the OS proxy or routes.
//
// It is apart from package diagnostics, which measures the egress of the selected node.
package netdiag

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"time"

	"github.com/bihua-university/livery/internal/clashapi"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/sysproxy"
)

// Status is the outcome of a check.
type Status uint8

const (
	Pending Status = iota // not started yet
	Running               // in progress
	Pass                  // works as expected
	Fail                  // a problem was found
	Skip                  // turned off or not applicable here
	Unknown               // could not be determined
)

// Done reports whether the check has its outcome.
func (s Status) Done() bool { return s >= Pass }

// Notable reports whether the outcome needs the user's attention.
func (s Status) Notable() bool { return s == Fail || s == Unknown }

// ID names a check.
type ID string

const (
	CheckNetwork      ID = "network"
	CheckCore         ID = "core"
	CheckController   ID = "controller"
	CheckMixedPort    ID = "mixed-port"
	CheckSystemProxy  ID = "system-proxy"
	CheckDNS          ID = "dns"
	CheckTUN          ID = "tun"
	CheckSubscription ID = "subscription"
)

// Order is the order checks are listed and reported in.
var Order = []ID{
	CheckNetwork, CheckCore, CheckController, CheckMixedPort,
	CheckSystemProxy, CheckDNS, CheckTUN, CheckSubscription,
}

// Text is copy in both of the interface's languages.
type Text struct{ ZH, EN string }

// T returns the copy zh in Chinese and en in English.
func T(zh, en string) Text { return Text{zh, en} }

// Same returns copy that reads the same in both languages, as technical detail does.
func Same(s string) Text { return Text{s, s} }

// In returns the copy in English when en is set, else in Chinese.
func (t Text) In(en bool) string {
	if en {
		return t.EN
	}
	return t.ZH
}

// Result is the outcome of one check.
type Result struct {
	ID      ID
	Status  Status
	Summary Text   // one line: what was found
	Detail  Text   // the evidence: addresses, codes, errors (already redacted)
	Advice  []Text // what to try, for failed and undetermined checks
	Elapsed time.Duration
}

// Title returns the name of check id.
func Title(id ID) Text {
	switch id {
	case CheckNetwork:
		return T("本地网络连通性", "Local network")
	case CheckCore:
		return T("Mihomo 运行状态", "Mihomo core")
	case CheckController:
		return T("控制接口", "Controller API")
	case CheckMixedPort:
		return T("Mixed 端口", "Mixed port")
	case CheckSystemProxy:
		return T("系统代理", "System proxy")
	case CheckDNS:
		return T("DNS 解析", "DNS resolution")
	case CheckTUN:
		return T("TUN 网卡", "TUN interface")
	case CheckSubscription:
		return T("远程订阅可达性", "Subscription reachability")
	}
	return Same(string(id))
}

// PendingResults returns the results of a run about to start: every check waiting.
func PendingResults() []Result {
	out := make([]Result, len(Order))
	for i, id := range Order {
		out[i] = Result{ID: id, Status: Pending}
	}
	return out
}

// Core is what Livery knows of the core as the run starts.
type Core struct {
	Found            bool
	Status           model.CoreStatus
	External         bool
	ManagedByService bool
	PID              int
	Version          string
	LastError        string
	StartedAt        time.Time
}

// running reports whether the core serves.
func (c Core) running() bool { return c.Status == model.CoreRunning }

// Subscription is the active profile, as far as fetching it goes.
type Subscription struct {
	Kind      string // "remote", "local", or "" without an active profile
	URL       string
	UserAgent string
	UseProxy  bool
}

// Input is the state a run checks against, taken as it starts.
type Input struct {
	GOOS              string
	Core              Core
	APIHost           string
	APIPort           int
	APISecret         string
	MixedPort         int // the port Livery expects the core's mixed inbound on
	SystemProxy       bool
	SystemProxyBypass string
	TUN               bool
	TUNDevice         string
	Subscription      Subscription
	// Username and HomeDir are the OS account's, taken out of every text.
	Username string
	HomeDir  string
}

// Controller is the core's controller API as the checks use it.
type Controller interface {
	Version(ctx context.Context) (string, error)
	Runtime(ctx context.Context) (clashapi.RuntimeConfig, error)
	QueryDNS(ctx context.Context, name string) ([]string, error)
}

// Interface is a network interface of this device.
type Interface struct {
	Name     string
	Up       bool
	Loopback bool
	Addrs    []netip.Addr
}

// Env is how the checks reach the system, replaced in tests.
type Env struct {
	Interfaces  func() ([]Interface, error)
	Dial        func(ctx context.Context, network, addr string) (net.Conn, error)
	LookupHost  func(ctx context.Context, host string) ([]string, error)
	SystemProxy func() (sysproxy.Status, error)
	// HTTPClient returns a client fetching through proxy, or directly when proxy is nil.
	HTTPClient func(proxy *url.URL) *http.Client
	// ProbeAddrs are public host:port endpoints a working network reaches directly.
	ProbeAddrs []string
	// DNSHosts are names a working resolver resolves.
	DNSHosts []string
}

// DefaultEnv reaches the real system.
func DefaultEnv() Env {
	var dialer net.Dialer
	return Env{
		Interfaces:  systemInterfaces,
		Dial:        dialer.DialContext,
		LookupHost:  net.DefaultResolver.LookupHost,
		SystemProxy: sysproxy.Current,
		HTTPClient: func(proxy *url.URL) *http.Client {
			tr := &http.Transport{Proxy: nil, DialContext: dialer.DialContext, TLSHandshakeTimeout: 6 * time.Second}
			if proxy != nil {
				tr.Proxy = http.ProxyURL(proxy)
			}
			return &http.Client{Transport: tr}
		},
		// Public resolvers on both sides of the border, by address: no DNS involved.
		ProbeAddrs: []string{"223.5.5.5:443", "119.29.29.29:53", "1.1.1.1:443", "8.8.8.8:443"},
		DNSHosts:   []string{"www.baidu.com", "www.apple.com"},
	}
}

func systemInterfaces() ([]Interface, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]Interface, 0, len(ifs))
	for _, ifc := range ifs {
		it := Interface{Name: ifc.Name, Up: ifc.Flags&net.FlagUp != 0, Loopback: ifc.Flags&net.FlagLoopback != 0}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				it.Addrs = append(it.Addrs, p.Addr())
			}
		}
		out = append(out, it)
	}
	return out, nil
}

// Timeout bounds a whole run; each check has a shorter bound of its own.
const Timeout = 20 * time.Second

// Run runs every check at once and reports each result as it changes: Running as it starts,
// then its outcome. Results are redacted of the subscription, secrets and the account's name.
// It returns once all checks have their outcome or ctx ends, the remaining ones Unknown.
func Run(ctx context.Context, in Input, env Env, ctrl Controller, report func(Result)) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	red := NewRedactor(in)
	checks := map[ID]func(context.Context, Input, Env, Controller) Result{
		CheckNetwork:      checkNetwork,
		CheckCore:         checkCore,
		CheckController:   checkController,
		CheckMixedPort:    checkMixedPort,
		CheckSystemProxy:  checkSystemProxy,
		CheckDNS:          checkDNS,
		CheckTUN:          checkTUN,
		CheckSubscription: checkSubscription,
	}
	var wg sync.WaitGroup
	for _, id := range Order {
		check := checks[id]
		report(Result{ID: id, Status: Running})
		wg.Go(func() {
			start := time.Now()
			done := make(chan Result, 1)
			go func() { done <- check(ctx, in, env, ctrl) }()
			var r Result
			select {
			case r = <-done:
			case <-ctx.Done():
				r = Result{
					Status:  Unknown,
					Summary: T("检测超时或已取消", "Timed out or canceled"),
					Advice:  []Text{T("稍后重新检测；如果持续超时，检查网络是否拥堵。", "Run it again later; if it keeps timing out, check whether the network is congested.")},
				}
			}
			r.ID = id
			r.Elapsed = time.Since(start)
			report(red.Result(r))
		})
	}
	wg.Wait()
}
