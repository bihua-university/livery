package profile

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/bihua-university/livery/internal/model"
)

type parsedBaseURI struct {
	host     string
	port     int
	name     string
	username string
	password string
	query    url.Values
	alpn     []string
}

func parseBaseURI(raw string) (parsedBaseURI, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return parsedBaseURI{}, false
	}
	port, _ := strconv.Atoi(u.Port())
	if port <= 0 {
		port = 443
	}
	q := u.Query()
	name := u.Fragment
	if name == "" {
		name = u.Hostname()
	}
	var alpn []string
	if a := q.Get("alpn"); a != "" {
		alpn = strings.Split(a, ",")
	}
	pw, _ := u.User.Password()
	return parsedBaseURI{
		host:     u.Hostname(),
		port:     port,
		name:     name,
		username: u.User.Username(),
		password: pw,
		query:    q,
		alpn:     alpn,
	}, true
}

func applyMihomoQueryTransport(p map[string]any, q url.Values) {
	switch strings.ToLower(q.Get("type")) {
	case "ws":
		p["network"] = "ws"
		wsOpts := map[string]any{}
		if path := q.Get("path"); path != "" {
			wsOpts["path"] = path
		}
		if host := q.Get("host"); host != "" {
			wsOpts["headers"] = map[string]any{"Host": host}
		}
		if len(wsOpts) > 0 {
			p["ws-opts"] = wsOpts
		}
	case "grpc":
		p["network"] = "grpc"
		if sn := q.Get("serviceName"); sn != "" {
			p["grpc-opts"] = map[string]any{"grpc-service-name": sn}
		}
	}
}

func convertURIListToMihomo(text string) ([]byte, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var proxies []map[string]any
	var proxyNames []string
	used := map[string]bool{"DIRECT": true, "REJECT": true, "Proxy": true, "Auto": true}

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		proxy, ok := parseShareURI(line)
		if !ok {
			continue
		}
		name := uniqueTag(strVal(proxy["name"]), used)
		proxy["name"] = name
		used[name] = true
		proxies = append(proxies, proxy)
		proxyNames = append(proxyNames, name)
	}
	if len(proxies) == 0 {
		return nil, errors.New("no valid proxy share URIs found")
	}

	proxyGroupMembers := append([]string{"Auto"}, append(proxyNames, "DIRECT")...)
	doc := map[string]any{
		"mixed-port": model.DefaultMixedPort,
		"allow-lan":  false,
		"mode":       "rule",
		"log-level":  "info",
		"dns":        defaultMihomoDNSMap(),
		"proxies":    proxies,
		"proxy-groups": []map[string]any{
			{
				"name":    "Proxy",
				"type":    "select",
				"proxies": proxyGroupMembers,
			},
			{
				"name":     "Auto",
				"type":     "url-test",
				"proxies":  proxyNames,
				"url":      model.DefaultDelayTestURL,
				"interval": 180,
			},
		},
		"rules": []string{
			"DOMAIN-SUFFIX,ts.net,DIRECT",
			"IP-CIDR,100.64.0.0/10,DIRECT,no-resolve",
			"IP-CIDR6,fd7a:115c:a1e0::/48,DIRECT,no-resolve",
			"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
			"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
			"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
			"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
			"MATCH,Proxy",
		},
	}
	return yaml.Marshal(doc)
}

func parseShareURI(raw string) (map[string]any, bool) {
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "vmess://"):
		return parseVMessURI(raw[len("vmess://"):])
	case strings.HasPrefix(lower, "vless://"):
		return parseVLESSURI(raw)
	case strings.HasPrefix(lower, "trojan://"):
		return parseTrojanURI(raw)
	case strings.HasPrefix(lower, "ss://"):
		return parseSSURI(raw)
	case strings.HasPrefix(lower, "hysteria2://"), strings.HasPrefix(lower, "hy2://"):
		return parseHysteria2URI(raw)
	case strings.HasPrefix(lower, "tuic://"):
		return parseTUICURI(raw)
	}
	return nil, false
}

func parseVMessURI(payload string) (map[string]any, bool) {
	decoded, ok := decodeBase64Flexible(payload)
	if !ok {
		return nil, false
	}
	var v struct {
		PS   string `json:"ps"`
		Add  string `json:"add"`
		Port any    `json:"port"`
		ID   string `json:"id"`
		Aid  any    `json:"aid"`
		Scy  string `json:"scy"`
		Net  string `json:"net"`
		Type string `json:"type"`
		Host string `json:"host"`
		Path string `json:"path"`
		TLS  string `json:"tls"`
		SNI  string `json:"sni"`
		Fp   string `json:"fp"`
	}
	if err := json.Unmarshal([]byte(decoded), &v); err != nil || v.Add == "" || v.ID == "" {
		return nil, false
	}
	port := intVal(v.Port)
	if port <= 0 {
		return nil, false
	}
	name := v.PS
	if name == "" {
		name = v.Add
	}
	cipher := v.Scy
	if cipher == "" {
		cipher = "auto"
	}
	p := map[string]any{
		"name":    name,
		"type":    "vmess",
		"server":  v.Add,
		"port":    port,
		"uuid":    v.ID,
		"alterId": intVal(v.Aid),
		"cipher":  cipher,
		"udp":     true,
	}
	if strings.EqualFold(v.TLS, "tls") {
		p["tls"] = true
		sni := v.SNI
		if sni == "" {
			sni = v.Host
		}
		if sni != "" {
			p["servername"] = sni
		}
		if v.Fp != "" {
			p["client-fingerprint"] = v.Fp
		}
	}
	if strings.EqualFold(v.Net, "ws") {
		p["network"] = "ws"
		wsOpts := map[string]any{}
		if v.Path != "" {
			wsOpts["path"] = v.Path
		}
		if v.Host != "" {
			wsOpts["headers"] = map[string]any{"Host": v.Host}
		}
		if len(wsOpts) > 0 {
			p["ws-opts"] = wsOpts
		}
	} else if strings.EqualFold(v.Net, "grpc") {
		p["network"] = "grpc"
		if v.Path != "" {
			p["grpc-opts"] = map[string]any{"grpc-service-name": v.Path}
		}
	}
	return p, true
}

func parseVLESSURI(raw string) (map[string]any, bool) {
	b, ok := parseBaseURI(raw)
	if !ok {
		return nil, false
	}
	p := map[string]any{
		"name":   b.name,
		"type":   "vless",
		"server": b.host,
		"port":   b.port,
		"uuid":   b.username,
		"udp":    true,
	}
	if flow := b.query.Get("flow"); flow != "" {
		p["flow"] = flow
	}
	sec := strings.ToLower(b.query.Get("security"))
	if sec == "tls" || sec == "reality" {
		p["tls"] = true
		if sni := b.query.Get("sni"); sni != "" {
			p["servername"] = sni
		}
		if b.query.Get("allowInsecure") == "1" {
			p["skip-cert-verify"] = true
		}
		if len(b.alpn) > 0 {
			p["alpn"] = b.alpn
		}
		if fp := b.query.Get("fp"); fp != "" {
			p["client-fingerprint"] = fp
		}
		if sec == "reality" {
			p["reality-opts"] = map[string]any{
				"public-key": b.query.Get("pbk"),
				"short-id":   b.query.Get("sid"),
			}
		}
	}
	applyMihomoQueryTransport(p, b.query)
	return p, true
}

func parseTrojanURI(raw string) (map[string]any, bool) {
	b, ok := parseBaseURI(raw)
	if !ok {
		return nil, false
	}
	p := map[string]any{
		"name":     b.name,
		"type":     "trojan",
		"server":   b.host,
		"port":     b.port,
		"password": b.username,
		"udp":      true,
	}
	if sni := b.query.Get("sni"); sni != "" {
		p["sni"] = sni
	}
	if b.query.Get("allowInsecure") == "1" {
		p["skip-cert-verify"] = true
	}
	if len(b.alpn) > 0 {
		p["alpn"] = b.alpn
	}
	if fp := b.query.Get("fp"); fp != "" {
		p["client-fingerprint"] = fp
	}
	applyMihomoQueryTransport(p, b.query)
	return p, true
}

func parseSSURI(raw string) (map[string]any, bool) {
	if len(raw) < 5 || !strings.EqualFold(raw[:5], "ss://") {
		return nil, false
	}
	body := raw[5:]
	var name string
	if idx := strings.IndexByte(body, '#'); idx >= 0 {
		frag := body[idx+1:]
		if unesc, err := url.QueryUnescape(frag); err == nil {
			name = unesc
		} else {
			name = frag
		}
		body = body[:idx]
	}
	if idx := strings.IndexByte(body, '?'); idx >= 0 {
		body = body[:idx]
	}
	body = strings.TrimRight(body, "/")

	var host, portStr, method, password string
	if at := strings.LastIndexByte(body, '@'); at >= 0 {
		// SIP002: userinfo@host:port (userinfo may be standard/URL base64 or method:password).
		userInfo := body[:at]
		hostPort := strings.TrimRight(body[at+1:], "/")
		h, p, err := net.SplitHostPort(hostPort)
		if err != nil {
			return nil, false
		}
		host, portStr = h, p

		if !strings.Contains(userInfo, ":") {
			if dec, ok := decodeBase64Flexible(userInfo); ok {
				if m, pw, found := strings.Cut(dec, ":"); found {
					method, password = m, pw
				}
			}
		}
		if method == "" {
			unesc := userInfo
			if u, err := url.PathUnescape(userInfo); err == nil {
				unesc = u
			}
			if m, pw, found := strings.Cut(unesc, ":"); found {
				method, password = m, pw
			}
		}
	} else if dec, ok := decodeBase64Flexible(body); ok {
		// Legacy: base64(method:password@host:port).
		if at := strings.LastIndexByte(dec, '@'); at >= 0 {
			creds, hostPort := dec[:at], strings.TrimRight(dec[at+1:], "/")
			method, password, _ = strings.Cut(creds, ":")
			if h, p, err := net.SplitHostPort(hostPort); err == nil {
				host, portStr = h, p
			}
		}
	}

	port, _ := strconv.Atoi(portStr)
	if host == "" || port <= 0 || method == "" {
		return nil, false
	}
	if name == "" {
		name = host
	}
	return map[string]any{
		"name":     name,
		"type":     "ss",
		"server":   host,
		"port":     port,
		"cipher":   method,
		"password": password,
		"udp":      true,
	}, true
}

func parseHysteria2URI(raw string) (map[string]any, bool) {
	normalized := raw
	if strings.HasPrefix(strings.ToLower(raw), "hy2://") {
		normalized = "hysteria2://" + raw[len("hy2://"):]
	}
	b, ok := parseBaseURI(normalized)
	if !ok {
		return nil, false
	}
	p := map[string]any{
		"name":     b.name,
		"type":     "hysteria2",
		"server":   b.host,
		"port":     b.port,
		"password": b.username,
		"udp":      true,
	}
	if sni := b.query.Get("sni"); sni != "" {
		p["sni"] = sni
	}
	if b.query.Get("insecure") == "1" {
		p["skip-cert-verify"] = true
	}
	if obfs := b.query.Get("obfs"); obfs != "" {
		p["obfs"] = obfs
		if pw := b.query.Get("obfs-password"); pw != "" {
			p["obfs-password"] = pw
		}
	}
	return p, true
}

func parseTUICURI(raw string) (map[string]any, bool) {
	b, ok := parseBaseURI(raw)
	if !ok {
		return nil, false
	}
	p := map[string]any{
		"name":     b.name,
		"type":     "tuic",
		"server":   b.host,
		"port":     b.port,
		"uuid":     b.username,
		"password": b.password,
		"udp":      true,
	}
	if sni := b.query.Get("sni"); sni != "" {
		p["sni"] = sni
	}
	if b.query.Get("allow_insecure") == "1" {
		p["skip-cert-verify"] = true
	}
	if len(b.alpn) > 0 {
		p["alpn"] = b.alpn
	}
	if cc := b.query.Get("congestion_control"); cc != "" {
		p["congestion-controller"] = cc
	}
	return p, true
}
