package netdiag

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bihua-university/livery/internal/clashapi"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/sysproxy"
)

const (
	dialTimeout    = 3 * time.Second
	apiTimeout     = 4 * time.Second
	dnsTimeout     = 4 * time.Second
	readTimeout    = 5 * time.Second
	fetchTimeout   = 10 * time.Second
	defaultSubUA   = "mihomo/1.19.0 (clash.meta; Livery)"
	maxIfacesShown = 3
)

func pass(summary Text, detail Text) Result {
	return Result{Status: Pass, Summary: summary, Detail: detail}
}

func skip(summary Text, detail Text) Result {
	return Result{Status: Skip, Summary: summary, Detail: detail}
}

func fail(summary Text, detail Text, advice ...Text) Result {
	return Result{Status: Fail, Summary: summary, Detail: detail, Advice: advice}
}

func unknown(summary Text, detail Text, advice ...Text) Result {
	return Result{Status: Unknown, Summary: summary, Detail: detail, Advice: advice}
}

// joinText joins the parts that are set with "；" in Chinese and "; " in English.
func joinText(parts ...Text) Text {
	var zh, en []string
	for _, p := range parts {
		if p.ZH != "" {
			zh = append(zh, p.ZH)
		}
		if p.EN != "" {
			en = append(en, p.EN)
		}
	}
	return Text{strings.Join(zh, "；"), strings.Join(en, "; ")}
}

func ms(d time.Duration) string { return fmt.Sprintf("%d ms", d.Milliseconds()) }

// errReason describes a network error in words, and the error itself without the URL a request
// error wraps it in.
func errReason(err error) (Text, string) {
	raw := err
	if ue, ok := errors.AsType[*url.Error](err); ok {
		raw = ue.Err
	}
	text := raw.Error()
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var unknownAuthority x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var recordErr tls.RecordHeaderError
	switch {
	case errors.Is(err, context.Canceled):
		return T("检测已取消", "canceled"), text
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return T("域名无法解析", "the name does not resolve"), text
	case errors.As(err, &dnsErr):
		return T("DNS 查询失败", "the DNS lookup failed"), text
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		return T("连接超时", "the connection timed out"), text
	case errors.Is(err, syscall.ECONNREFUSED):
		return T("连接被拒绝（端口无程序监听）", "the connection was refused (nothing listens there)"), text
	case errors.Is(err, syscall.ECONNRESET):
		return T("连接被重置", "the connection was reset"), text
	case errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH):
		return T("网络不可达", "the network is unreachable"), text
	case errors.As(err, &certErr) || errors.As(err, &unknownAuthority) || errors.As(err, &hostnameErr) || errors.As(err, &recordErr):
		return T("TLS 证书校验或握手失败", "TLS verification or handshake failed"), text
	}
	return T("连接失败", "the connection failed"), text
}

func isTimeout(err error) bool {
	ne, ok := errors.AsType[net.Error](err)
	return ok && ne.Timeout()
}

// usableInterfaces returns the interfaces that are up, not loopback and hold an address beyond
// link-local, leaving out the TUN interface, which the core makes.
func usableInterfaces(ifs []Interface, tunDevice string) []Interface {
	var out []Interface
	for _, ifc := range ifs {
		if !ifc.Up || ifc.Loopback || (tunDevice != "" && strings.EqualFold(ifc.Name, tunDevice)) {
			continue
		}
		var addrs []netip.Addr
		for _, a := range ifc.Addrs {
			if a.IsGlobalUnicast() && !isFakeIP(a) {
				addrs = append(addrs, a)
			}
		}
		if len(addrs) > 0 {
			ifc.Addrs = addrs
			out = append(out, ifc)
		}
	}
	return out
}

// fakeIPRange is Mihomo's default fake-IP pool, and that of TUN interfaces.
var fakeIPRange = netip.MustParsePrefix("198.18.0.0/15")

func isFakeIP(a netip.Addr) bool { return fakeIPRange.Contains(a.Unmap()) }

func describeInterfaces(ifs []Interface) string {
	parts := make([]string, 0, min(len(ifs), maxIfacesShown))
	for i, ifc := range ifs {
		if i == maxIfacesShown {
			parts = append(parts, fmt.Sprintf("+%d", len(ifs)-maxIfacesShown))
			break
		}
		addr := ifc.Addrs[0]
		for _, a := range ifc.Addrs {
			if a.Is4() {
				addr = a
				break
			}
		}
		parts = append(parts, ifc.Name+" "+addr.String())
	}
	return strings.Join(parts, ", ")
}

func checkNetwork(ctx context.Context, in Input, env Env, _ Controller) Result {
	tunDevice := ""
	if in.TUN {
		tunDevice = in.TUNDevice
	}
	ifs, ifErr := env.Interfaces()
	usable := usableInterfaces(ifs, tunDevice)

	type probe struct {
		addr    string
		elapsed time.Duration
		err     error
	}
	results := make(chan probe, len(env.ProbeAddrs))
	probeCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	for _, addr := range env.ProbeAddrs {
		go func() {
			start := time.Now()
			conn, err := env.Dial(probeCtx, "tcp", addr)
			if err == nil {
				conn.Close()
			}
			results <- probe{addr, time.Since(start), err}
		}()
	}
	var firstErr error
	for range env.ProbeAddrs {
		p := <-results
		if p.err == nil {
			cancel()
			detail := Same(fmt.Sprintf("TCP %s · %s", p.addr, ms(p.elapsed)))
			if len(usable) > 0 {
				detail = joinText(T("网卡: "+describeInterfaces(usable), "Interfaces: "+describeInterfaces(usable)), detail)
			}
			return pass(T("可以直连公网", "The internet is reachable directly"), detail)
		}
		if firstErr == nil {
			firstErr = p.err
		}
	}

	tunAdvice := T("已开启 TUN 模式时，直连也会经过核心，请同时查看 TUN 与 Mihomo 两项。", "With TUN Mode on, direct connections pass through the core too: see the TUN and Mihomo checks as well.")
	var detail Text
	if firstErr != nil {
		reason, raw := errReason(firstErr)
		detail = T(fmt.Sprintf("直连 %s 失败：%s（%s）", strings.Join(env.ProbeAddrs, "、"), reason.ZH, raw),
			fmt.Sprintf("Direct connections to %s failed: %s (%s)", strings.Join(env.ProbeAddrs, ", "), reason.EN, raw))
	}
	if len(usable) == 0 {
		if ifErr != nil {
			detail = joinText(detail, T("读取网卡失败: "+ifErr.Error(), "Reading interfaces failed: "+ifErr.Error()))
		}
		advice := []Text{
			T("检查网线、Wi-Fi 或移动热点是否已连接，飞行模式是否关闭。", "Check that the cable, Wi-Fi or hotspot is connected and airplane mode is off."),
			T("在系统网络设置中确认网卡已启用并获取到 IP 地址。", "In the system's network settings, make sure the adapter is enabled and has an IP address."),
		}
		if in.TUN {
			advice = append(advice, tunAdvice)
		}
		return fail(T("未检测到可用的网络连接", "No usable network connection"), detail, advice...)
	}
	detail = joinText(T("网卡: "+describeInterfaces(usable), "Interfaces: "+describeInterfaces(usable)), detail)
	advice := []Text{
		T("已连接局域网但无法访问公网：检查路由器或光猫，校园网、公司网可能需要先登录认证。", "The LAN is up but the internet is not: check the router or modem; campus or office networks may need you to sign in first."),
		T("检查防火墙或安全软件是否拦截了出站连接。", "Check whether a firewall or security software blocks outgoing connections."),
		T("如果所在网络只允许经代理上网，此项可以忽略。", "If this network only allows traffic through a proxy, you can ignore this."),
	}
	if in.TUN {
		advice = append(advice, tunAdvice)
	}
	return fail(T("已连接局域网，但无法直连公网", "Connected to a LAN, but the internet is unreachable"), detail, advice...)
}

func checkCore(_ context.Context, in Input, _ Env, _ Controller) Result {
	c := in.Core
	switch c.Status {
	case model.CoreRunning:
		var parts []string
		if c.Version != "" {
			parts = append(parts, "Mihomo v"+strings.TrimPrefix(c.Version, "v"))
		}
		if c.PID > 0 {
			parts = append(parts, fmt.Sprintf("PID %d", c.PID))
		}
		if !c.StartedAt.IsZero() {
			parts = append(parts, time.Since(c.StartedAt).Round(time.Second).String())
		}
		summary := T("核心运行中", "The core is running")
		switch {
		case c.External:
			summary = T("已接管外部运行的核心", "Attached to a core running outside Livery")
		case c.ManagedByService:
			summary = T("核心由提权服务运行中", "The core runs under the Core Service")
		}
		return pass(summary, Same(strings.Join(parts, " · ")))
	case model.CoreStarting:
		return unknown(T("核心正在启动", "The core is starting"), Text{},
			T("等待几秒后重新检测。", "Wait a few seconds and run the check again."))
	case model.CoreError:
		return fail(T("核心启动或运行出错", "The core failed to start or crashed"), Same(c.LastError),
			T("在“日志”页查看核心输出的错误。", "See the core's errors on the Logs page."),
			T("端口被占用时在设置中更换 Mixed 端口或控制接口端口。", "If a port is taken, change the mixed or controller port in Settings."),
			T("配置文件有误时更新订阅或改用其他配置。", "If the profile is broken, update the subscription or switch profiles."))
	}
	if !c.Found {
		return fail(T("未找到 Mihomo 核心", "Mihomo core not found"), Text{},
			T("在概览页下载核心，或在设置中指定核心路径。", "Download the core on the Overview, or set its path in Settings."))
	}
	return skip(T("核心未运行", "The core is not running"),
		T("Livery 当前没有启动代理核心；需要代理时点击右上角“启动”。", "Livery has not started the proxy core; press Start at the top right when you need the proxy."))
}

// coreNotRunning is the result of checks that need the core while it does not run.
func coreNotRunning(in Input, what Text) Result {
	if in.Core.Status == model.CoreStarting {
		return unknown(T("核心正在启动", "The core is starting"), Text{},
			T("等待几秒后重新检测。", "Wait a few seconds and run the check again."))
	}
	return skip(T("核心未运行，跳过"+what.ZH, "The core is not running; "+what.EN+" skipped"), Text{})
}

func apiEndpoint(in Input) string {
	host := strings.TrimSpace(in.APIHost)
	if host == "" {
		host = model.DefaultClashAPIHost
	}
	return net.JoinHostPort(host, strconv.Itoa(in.APIPort))
}

func checkController(ctx context.Context, in Input, _ Env, ctrl Controller) Result {
	if !in.Core.running() {
		return coreNotRunning(in, T("控制接口检测", "the controller check"))
	}
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	start := time.Now()
	version, err := ctrl.Version(ctx)
	endpoint := apiEndpoint(in)
	if err == nil {
		detail := endpoint + " · " + ms(time.Since(start))
		if version != "" {
			detail = endpoint + " · v" + version + " · " + ms(time.Since(start))
		}
		return pass(T("控制接口响应正常", "The controller answers"), Same(detail))
	}
	switch code := clashapi.StatusCode(err); {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return fail(T("控制接口拒绝访问，密钥不匹配", "The controller refused access: the secret does not match"),
			Same(fmt.Sprintf("%s · HTTP %d", endpoint, code)),
			T("在设置中核对 Clash API 密钥。", "Check the Clash API secret in Settings."),
			T("接管外部核心时，密钥需与其配置中的 secret 一致。", "When attached to an outside core, the secret must match the secret in its config."))
	case code != 0:
		return fail(T(fmt.Sprintf("控制接口返回错误 HTTP %d", code), fmt.Sprintf("The controller answered HTTP %d", code)), Same(endpoint),
			T("确认该端口运行的是 Mihomo，而不是其他程序。", "Make sure Mihomo, not another program, listens on that port."))
	}
	reason, raw := errReason(err)
	return fail(T("无法连接控制接口："+reason.ZH, "Cannot reach the controller: "+reason.EN), Same(endpoint+" · "+raw),
		T("核心可能已退出，在“日志”页查看原因后重新启动。", "The core may have exited: see the Logs page, then start it again."),
		T("确认控制接口端口没有被其他程序占用。", "Make sure no other program holds the controller port."))
}

func checkMixedPort(ctx context.Context, in Input, env Env, ctrl Controller) Result {
	host := model.DefaultClashAPIHost
	if h := strings.TrimSpace(in.APIHost); h != "" && h != "0.0.0.0" && h != "::" {
		host = h
	}
	dial := func(port int) (time.Duration, error) {
		dctx, cancel := context.WithTimeout(ctx, dialTimeout)
		defer cancel()
		start := time.Now()
		conn, err := env.Dial(dctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err == nil {
			conn.Close()
		}
		return time.Since(start), err
	}

	if !in.Core.running() {
		if in.Core.Status == model.CoreStarting {
			return coreNotRunning(in, Text{})
		}
		if _, err := dial(in.MixedPort); err == nil {
			return unknown(T(fmt.Sprintf("核心未运行，但端口 %d 已被其他程序占用", in.MixedPort), fmt.Sprintf("The core is not running, but another program holds port %d", in.MixedPort)),
				Same(net.JoinHostPort(host, strconv.Itoa(in.MixedPort))),
				T("启动核心前关闭占用该端口的程序，或在设置中更换 Mixed 端口。", "Before starting the core, close the program on that port or change the mixed port in Settings."))
		}
		return skip(T(fmt.Sprintf("核心未运行，端口 %d 空闲", in.MixedPort), fmt.Sprintf("The core is not running; port %d is free", in.MixedPort)), Text{})
	}

	port := in.MixedPort
	var notes []Text
	actx, cancel := context.WithTimeout(ctx, apiTimeout)
	cfg, err := ctrl.Runtime(actx)
	cancel()
	if err != nil {
		notes = append(notes, T("无法从控制接口读取端口，按设置检测", "Could not read the ports from the controller; checked the configured one"))
	} else if p, reported := cfg.InboundPort(); p > 0 {
		if p != in.MixedPort {
			notes = append(notes, T(fmt.Sprintf("当前配置使用端口 %d，与设置中的 %d 不同", p, in.MixedPort), fmt.Sprintf("The profile uses port %d instead of %d from Settings", p, in.MixedPort)))
		}
		port = p
	} else if reported {
		return fail(T("核心没有开启任何 HTTP/SOCKS 入站端口", "The core opens no HTTP or SOCKS inbound"), Text{},
			T("在配置属性中勾选“接管 Mixed 入站端口”，或在配置文件中设置 mixed-port。", "Tick “Override mixed inbound” in the profile's properties, or set mixed-port in the profile."))
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	elapsed, err := dial(port)
	if err != nil {
		reason, raw := errReason(err)
		return fail(T(fmt.Sprintf("Mixed 端口 %d 无法连接：%s", port, reason.ZH), fmt.Sprintf("Mixed port %d is unreachable: %s", port, reason.EN)),
			joinText(append([]Text{Same(addr + " · " + raw)}, notes...)...),
			T("在“日志”页查看是否有端口冲突（address already in use）。", "Look for a port conflict (address already in use) on the Logs page."),
			T("在设置中更换 Mixed 端口后应用。", "Change the mixed port in Settings and apply it."))
	}
	return pass(T(fmt.Sprintf("Mixed 端口 %d 正在监听", port), fmt.Sprintf("Mixed port %d is listening", port)),
		joinText(append([]Text{Same(addr + " · " + ms(elapsed))}, notes...)...))
}

// readSystemProxy reads the OS proxy within the read timeout: the commands it runs may hang.
func readSystemProxy(ctx context.Context, env Env) (sysproxy.Status, error) {
	type res struct {
		st  sysproxy.Status
		err error
	}
	ch := make(chan res, 1)
	go func() {
		st, err := env.SystemProxy()
		ch <- res{st, err}
	}()
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	select {
	case r := <-ch:
		return r.st, r.err
	case <-ctx.Done():
		return sysproxy.Status{}, errors.New("reading the system proxy timed out")
	}
}

func checkSystemProxy(ctx context.Context, in Input, env Env, _ Controller) Result {
	st, err := readSystemProxy(ctx, env)
	want := net.JoinHostPort("127.0.0.1", strconv.Itoa(in.MixedPort))
	pointsHere := err == nil && st.Enabled && strings.EqualFold(strings.TrimSpace(st.Server), want)
	pac := err == nil && strings.TrimSpace(st.AutoConfigURL) != ""

	if !in.SystemProxy {
		switch {
		case pointsHere:
			summary := T("Livery 已关闭系统代理，但系统代理仍指向 Livery", "Livery has the system proxy off, yet the OS still points at Livery")
			if !in.Core.running() {
				summary = T("残留的系统代理指向未运行的核心，浏览器等应用可能无法上网", "A leftover system proxy points at the stopped core: browsers and other apps may be offline")
			}
			return fail(summary, Same(want),
				T("在概览页打开再关闭“系统代理”，即可清除残留设置。", "Turn System Proxy on and off again on the Overview to clear it."),
				T("也可以在系统网络设置中关闭手动代理。", "Or turn off the manual proxy in the system's network settings."))
		case err == nil && st.Enabled:
			return skip(T("未开启系统代理，当前系统代理由其他程序设置", "System proxy off in Livery; another program set the OS proxy"), Same(st.Server))
		case pac:
			return skip(T("未开启系统代理，系统正在使用 PAC 自动配置", "System proxy off in Livery; the OS uses a PAC script"), Text{})
		}
		return skip(T("未开启系统代理", "System proxy is off"), Text{})
	}

	if err != nil {
		return unknown(T("无法读取系统代理设置", "Cannot read the system proxy"), Same(err.Error()),
			T(fmt.Sprintf("在系统网络设置中手动确认 HTTP/HTTPS 代理为 %s。", want), fmt.Sprintf("Check in the system's network settings that the HTTP/HTTPS proxy is %s.", want)),
			T("Linux 上需要 GNOME 的 gsettings 或 KDE 的 kwriteconfig 才能读取和设置系统代理。", "On Linux, reading and setting it needs GNOME's gsettings or KDE's kwriteconfig."))
	}
	reapply := T("在概览页关闭再打开“系统代理”重新设置；开启“代理守护”可自动恢复。", "Turn System Proxy off and on again on the Overview; Proxy Guard restores it automatically.")
	switch {
	case pac:
		return fail(T("系统代理被 PAC 自动配置覆盖", "A PAC script overrides the system proxy"), Same(want),
			T("在系统网络设置中关闭“自动代理配置”。", "Turn off automatic proxy configuration in the system's network settings."), reapply)
	case !st.Enabled:
		return fail(T("系统代理已被关闭，与 Livery 设置不一致", "The OS proxy is off, unlike Livery's setting"), Same(want),
			T("可能被其他代理软件、安全软件或系统修改。", "Another proxy app, security software or the OS may have changed it."), reapply)
	case !pointsHere:
		return fail(T("系统代理被改为其他地址", "The OS proxy points elsewhere"),
			T(fmt.Sprintf("当前 %s，期望 %s", st.Server, want), fmt.Sprintf("now %s, expected %s", st.Server, want)),
			T("关闭同时运行的其他代理软件。", "Quit other proxy apps running at the same time."), reapply)
	case !st.MatchesTarget("127.0.0.1", in.MixedPort, sysproxy.NormalizeBypass(in.SystemProxyBypass)):
		return fail(T("代理地址正确，但绕过列表与设置不一致", "The address is right, but the bypass list differs from Settings"), Same(want), reapply)
	case !in.Core.running():
		return fail(T("系统代理已开启，但核心未运行，依赖系统代理的应用将无法上网", "The system proxy is on but the core is not running: apps using it are offline"), Same(want),
			T("启动核心，或在不需要代理时关闭系统代理。", "Start the core, or turn the system proxy off when you do not need it."))
	}
	return pass(T("系统代理与设置一致", "The system proxy matches Settings"), Same(want))
}

func checkDNS(ctx context.Context, in Input, env Env, ctrl Controller) Result {
	type lookup struct {
		host    string
		addrs   []string
		elapsed time.Duration
		err     error
	}
	resolve := func(fn func(context.Context, string) ([]string, error)) lookup {
		var last lookup
		for _, host := range env.DNSHosts {
			lctx, cancel := context.WithTimeout(ctx, dnsTimeout)
			start := time.Now()
			addrs, err := fn(lctx, host)
			cancel()
			last = lookup{host, addrs, time.Since(start), err}
			if err == nil && len(addrs) > 0 {
				return last
			}
		}
		return last
	}
	describe := func(l lookup) string {
		shown := l.addrs[:min(len(l.addrs), 2)]
		out := fmt.Sprintf("%s → %s (%s)", l.host, strings.Join(shown, ", "), ms(l.elapsed))
		return out
	}
	fake := func(l lookup) bool {
		for _, a := range l.addrs {
			if ip, err := netip.ParseAddr(a); err == nil && isFakeIP(ip) {
				return true
			}
		}
		return false
	}

	sys := resolve(env.LookupHost)
	sysOK := sys.err == nil && len(sys.addrs) > 0
	var details []Text
	if sysOK {
		details = append(details, T("系统 DNS: "+describe(sys), "System DNS: "+describe(sys)))
		if fake(sys) {
			details = append(details, T("返回 Fake-IP，DNS 已由 Mihomo 接管", "Answered with fake IPs: Mihomo handles DNS"))
		}
	} else {
		reason, raw := Text{}, "no address"
		if sys.err != nil {
			reason, raw = errReason(sys.err)
		}
		details = append(details, T(fmt.Sprintf("系统 DNS 解析 %s 失败：%s（%s）", sys.host, reason.ZH, raw), fmt.Sprintf("System DNS failed for %s: %s (%s)", sys.host, reason.EN, raw)))
	}

	coreChecked, coreOK := false, false
	if in.Core.running() {
		core := resolve(ctrl.QueryDNS)
		switch se, _ := errors.AsType[*clashapi.StatusError](core.err); {
		case errors.Is(core.err, clashapi.ErrUnsupported):
			details = append(details, T("当前核心不支持 DNS 查询接口，未检测核心 DNS", "This core has no DNS query endpoint; core DNS not checked"))
		case se != nil && strings.Contains(strings.ToLower(se.Body), "disabled"):
			details = append(details, T("核心未启用 DNS 模块，由系统解析", "The core's DNS module is off; the system resolves"))
		case core.err == nil && len(core.addrs) > 0:
			coreChecked, coreOK = true, true
			details = append(details, T("核心 DNS: "+describe(core), "Core DNS: "+describe(core)))
		default:
			coreChecked = true
			reason, raw := Text{}, "no address"
			if core.err != nil {
				reason, raw = errReason(core.err)
			}
			details = append(details, T(fmt.Sprintf("核心 DNS 解析 %s 失败：%s（%s）", core.host, reason.ZH, raw), fmt.Sprintf("Core DNS failed for %s: %s (%s)", core.host, reason.EN, raw)))
		}
	}
	detail := joinText(details...)

	flush := T("在设置页刷新 DNS 缓存后重新检测。", "Flush the DNS cache in Settings and run the check again.")
	switch {
	case sysOK && (!coreChecked || coreOK):
		return pass(T("DNS 解析正常", "DNS resolves"), detail)
	case sysOK:
		return fail(T("系统 DNS 正常，但核心 DNS 解析失败", "System DNS works, but the core's DNS fails"), detail,
			T("检查配置文件 dns 段的 nameserver 是否可用，或在配置的 DNS 模式中改用“跟随配置”。", "Check that the nameservers in the profile's dns section work, or set the profile's DNS mode to follow the profile."),
			flush)
	case coreOK:
		return fail(T("核心 DNS 正常，但系统 DNS 无法解析", "The core's DNS works, but system DNS fails"), detail,
			T("不经过代理的应用会无法访问网络：检查网卡或路由器的 DNS 设置，可改用 223.5.5.5 等公共 DNS。", "Apps outside the proxy cannot resolve names: check the adapter's or router's DNS, or use a public resolver such as 223.5.5.5."),
			flush)
	}
	return fail(T("DNS 解析失败", "DNS resolution fails"), detail,
		T("检查网卡或路由器的 DNS 设置，可改用 223.5.5.5 或 119.29.29.29 等公共 DNS。", "Check the adapter's or router's DNS, or use a public resolver such as 223.5.5.5 or 119.29.29.29."),
		T("本地网络不通时先排查本地网络连通性。", "If the local network is down, fix that first."),
		flush)
}

func tunPrivilegeAdvice(in Input) Text {
	switch in.GOOS {
	case "windows":
		return T("Windows 上需要安装“提权服务”或以管理员身份运行 Livery。", "On Windows, install the Core Service or run Livery as administrator.")
	case "darwin":
		return T("macOS 上需要以管理员权限运行核心。", "On macOS, the core needs administrator rights.")
	}
	return T("需要以 root 运行，或为核心授予 CAP_NET_ADMIN 能力。", "Run as root, or grant the core CAP_NET_ADMIN.")
}

func checkTUN(ctx context.Context, in Input, env Env, ctrl Controller) Result {
	if !in.TUN {
		return skip(T("未开启 TUN 模式", "TUN Mode is off"), Text{})
	}
	if !in.Core.running() {
		return coreNotRunning(in, T("TUN 网卡检测", "the TUN check"))
	}
	actx, cancel := context.WithTimeout(ctx, apiTimeout)
	cfg, err := ctrl.Runtime(actx)
	cancel()
	if err != nil {
		reason, raw := errReason(err)
		return unknown(T("无法从控制接口读取 TUN 状态："+reason.ZH, "Cannot read the TUN state from the controller: "+reason.EN), Same(raw),
			T("先排查“控制接口”一项。", "Fix the controller check first."))
	}
	if cfg.TUN == nil {
		return unknown(T("核心没有报告 TUN 状态", "The core reports no TUN state"), Text{},
			T("更新 Mihomo 核心后重新检测。", "Update the Mihomo core and run the check again."))
	}
	device := strings.TrimSpace(cfg.TUN.Device)
	if device == "" {
		device = in.TUNDevice
	}
	logs := T("在“日志”页查看 TUN 相关的错误。", "See TUN errors on the Logs page.")
	if !cfg.TUN.Enable {
		advice := []Text{tunPrivilegeAdvice(in), logs}
		if in.Core.External {
			advice = append(advice, T("外部核心的 TUN 由其自身配置决定，Livery 的开关对它不生效。", "An outside core's TUN follows its own config, not Livery's switch."))
		}
		return fail(T("已开启 TUN 模式，但核心没有启用 TUN", "TUN Mode is on, but the core has not enabled TUN"), Same(device), advice...)
	}
	if in.GOOS == "darwin" && !strings.HasPrefix(device, "utun") {
		return pass(T("核心已启用 TUN", "The core has TUN enabled"),
			T("macOS 由系统分配 utun 网卡名，只核对了核心状态", "macOS names utun interfaces itself; only the core's state was checked"))
	}
	ifs, err := env.Interfaces()
	if err != nil {
		return unknown(T("无法读取系统网卡", "Cannot read the system's interfaces"), Same(err.Error()))
	}
	for _, ifc := range ifs {
		if !strings.EqualFold(ifc.Name, device) {
			continue
		}
		if !ifc.Up {
			return fail(T("TUN 网卡已创建但未启用", "The TUN interface exists but is down"), Same(device), logs,
				T("重启核心以重新创建网卡。", "Restart the core to make the interface again."))
		}
		detail := device
		if cfg.TUN.Stack != "" {
			detail += " · " + cfg.TUN.Stack
		}
		return pass(T("TUN 网卡已就绪", "The TUN interface is up"), Same(detail))
	}
	return fail(T("核心报告已启用 TUN，但系统中找不到网卡", "The core reports TUN enabled, but the interface is missing"), Same(device),
		tunPrivilegeAdvice(in), logs,
		T("关闭其他 VPN 或虚拟网卡软件后重启核心。", "Quit other VPN or virtual adapter software and restart the core."))
}

func checkSubscription(ctx context.Context, in Input, env Env, _ Controller) Result {
	sub := in.Subscription
	switch sub.Kind {
	case "":
		return skip(T("未选择配置", "No active profile"), Text{})
	case "remote":
	default:
		return skip(T("当前配置为本地文件，无需访问订阅", "The active profile is a local file; no subscription to reach"), Text{})
	}
	if strings.TrimSpace(sub.URL) == "" {
		return unknown(T("当前订阅没有链接", "The subscription has no URL"), Text{},
			T("在配置属性中填写订阅链接。", "Fill in the subscription URL in the profile's properties."))
	}
	var proxy *url.URL
	route := T("直连", "direct")
	if sub.UseProxy {
		if !in.Core.running() {
			return unknown(T("订阅设置为经本地代理更新，但核心未运行", "The subscription updates through the local proxy, but the core is not running"), Text{},
				T("启动核心后重新检测，或在配置属性中取消“通过本地代理端口更新”。", "Start the core and run the check again, or untick “Update via local proxy” in the profile's properties."))
		}
		proxy = &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(in.MixedPort))}
		route = T("经本地代理", "through the local proxy")
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sub.URL, nil)
	if err != nil {
		return fail(T("订阅链接格式无效", "The subscription URL is invalid"), Text{},
			T("从服务商处重新复制订阅链接。", "Copy the subscription URL from the provider again."))
	}
	ua := strings.TrimSpace(sub.UserAgent)
	if ua == "" {
		ua = defaultSubUA
	}
	req.Header.Set("User-Agent", ua)
	client := env.HTTPClient(proxy)
	defer client.CloseIdleConnections()
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		reason, raw := errReason(err)
		advice := []Text{T("确认本地网络与 DNS 正常。", "Make sure the local network and DNS work.")}
		if sub.UseProxy {
			advice = append(advice, T("当前经本地代理访问：确认节点可用，或取消“通过本地代理端口更新”后直连。", "It goes through the local proxy: make sure the node works, or untick “Update via local proxy”."))
		} else {
			advice = append(advice, T("订阅域名被阻断时，可在配置属性中勾选“通过本地代理端口更新”。", "If the subscription's domain is blocked, tick “Update via local proxy” in the profile's properties."))
		}
		return fail(T("无法访问订阅服务器："+reason.ZH, "Cannot reach the subscription server: "+reason.EN),
			T(route.ZH+" · "+raw, route.EN+" · "+raw), advice...)
	}
	resp.Body.Close()
	elapsed := time.Since(start)
	code := resp.StatusCode
	detail := T(fmt.Sprintf("%s · HTTP %d · %s", route.ZH, code, ms(elapsed)), fmt.Sprintf("%s · HTTP %d · %s", route.EN, code, ms(elapsed)))
	refetch := T("从服务商处重新获取订阅链接。", "Get the subscription URL from the provider again.")
	switch {
	case code >= 200 && code < 300:
		return pass(T("订阅服务器可以访问", "The subscription server answers"), detail)
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return fail(T(fmt.Sprintf("订阅服务器拒绝访问 (HTTP %d)", code), fmt.Sprintf("The subscription server refused access (HTTP %d)", code)), detail,
			T("订阅可能已过期、流量用尽或令牌失效。", "The subscription may have expired, run out of traffic, or its token may be revoked."), refetch,
			T("部分服务商限制 User-Agent，可在导入时改用 clash.meta 等标识。", "Some providers check the User-Agent: try one such as clash.meta."))
	case code == http.StatusNotFound || code == http.StatusGone:
		return fail(T(fmt.Sprintf("订阅地址不存在 (HTTP %d)", code), fmt.Sprintf("The subscription is gone (HTTP %d)", code)), detail, refetch)
	case code == http.StatusTooManyRequests:
		return fail(T("订阅请求过于频繁 (HTTP 429)", "Too many subscription requests (HTTP 429)"), detail,
			T("稍后再试，并避免频繁手动更新。", "Try again later, and update less often."))
	case code >= 500:
		return fail(T(fmt.Sprintf("订阅服务器出错 (HTTP %d)", code), fmt.Sprintf("The subscription server failed (HTTP %d)", code)), detail,
			T("服务商暂时故障，稍后重试或联系服务商。", "The provider has a problem: try later or contact them."))
	}
	return fail(T(fmt.Sprintf("订阅服务器返回 HTTP %d", code), fmt.Sprintf("The subscription server answered HTTP %d", code)), detail, refetch)
}
