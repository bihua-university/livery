package netdiag

import (
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Hidden replaces what redaction takes out.
const Hidden = "***"

// Redactor takes the subscription's address, the controller's secret and the OS account's
// name out of texts. Every result passes through one, error texts included.
type Redactor struct {
	secrets []string // longest first, so that a value inside another goes with it
	words   []*regexp.Regexp
	home    string
	user    *regexp.Regexp
}

// shortSecret is the length below which a secret is taken out only as a whole word: a short
// user name inside a longer word is a coincidence, not the name.
const shortSecret = 8

// wordPattern matches word as a whole word, with what borders it in groups 1 and 3.
func wordPattern(word string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])(` + regexp.QuoteMeta(word) + `)($|[^\p{L}\p{N}_])`)
}

var (
	// urlPattern matches URLs left in error texts, as redirect targets are.
	urlPattern = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)
	// credentialPattern matches key=value pairs that carry credentials.
	credentialPattern = regexp.MustCompile(`(?i)\b(token|access_token|key|secret|password|passwd|pwd|auth|sign|signature|uuid|sid|session|code)=([^&\s"']+)`)
	// bearerPattern matches authorization headers.
	bearerPattern = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{4,}`)
)

// NewRedactor returns a Redactor for what in holds.
func NewRedactor(in Input) *Redactor {
	r := &Redactor{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if len(v) >= 3 && !slices.Contains(r.secrets, v) {
			r.secrets = append(r.secrets, v)
		}
	}
	if raw := strings.TrimSpace(in.Subscription.URL); raw != "" {
		add(raw)
		if u, err := url.Parse(raw); err == nil {
			add(u.String())
			add(u.Redacted())
			if u.User != nil {
				add(u.User.String())
				add(u.User.Username())
				if pw, ok := u.User.Password(); ok {
					add(pw)
				}
			}
			if !isLoopbackHost(u.Hostname()) {
				add(u.Host)
				add(u.Hostname())
			}
			if len(u.Path) > 1 {
				add(u.Path)
				add(u.EscapedPath())
			}
			add(u.RawQuery)
			add(u.Fragment)
			for _, vals := range u.Query() {
				for _, v := range vals {
					add(v)
					add(url.QueryEscape(v))
				}
			}
		}
	}
	add(in.APISecret)
	slices.SortFunc(r.secrets, func(a, b string) int { return len(b) - len(a) })
	long := r.secrets[:0]
	for _, secret := range r.secrets {
		if len(secret) < shortSecret {
			r.words = append(r.words, wordPattern(secret))
		} else {
			long = append(long, secret)
		}
	}
	r.secrets = long
	if home := strings.TrimRight(strings.TrimSpace(in.HomeDir), `/\`); len(home) > 1 {
		r.home = home
	}
	if name := strings.TrimSpace(in.Username); len(name) >= 2 {
		// The account may come as DOMAIN\name on Windows: each part names the person.
		if _, after, ok := strings.Cut(name, `\`); ok {
			name = after
		}
		r.user = wordPattern(name)
	}
	return r
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// String returns s without what r takes out.
func (r *Redactor) String(s string) string {
	if s == "" {
		return s
	}
	if r.home != "" {
		s = strings.ReplaceAll(s, r.home, "~")
	}
	for _, secret := range r.secrets {
		s = strings.ReplaceAll(s, secret, Hidden)
	}
	for _, word := range r.words {
		s = replaceWord(word, s)
	}
	s = urlPattern.ReplaceAllStringFunc(s, func(m string) string {
		scheme, _, _ := strings.Cut(m, "://")
		return scheme + "://" + Hidden
	})
	s = credentialPattern.ReplaceAllString(s, "$1="+Hidden)
	s = bearerPattern.ReplaceAllString(s, "$1 "+Hidden)
	if r.user != nil {
		s = replaceWord(r.user, s)
	}
	return s
}

// replaceWord hides what word, made by wordPattern, matches in s. Matches may share a border,
// as in "a/b/a", so it runs until nothing changes.
func replaceWord(word *regexp.Regexp, s string) string {
	for range 8 {
		next := word.ReplaceAllString(s, "${1}"+Hidden+"${3}")
		if next == s {
			break
		}
		s = next
	}
	return s
}

func (r *Redactor) text(t Text) Text { return Text{r.String(t.ZH), r.String(t.EN)} }

// Result returns res with every text redacted.
func (r *Redactor) Result(res Result) Result {
	res.Summary = r.text(res.Summary)
	res.Detail = r.text(res.Detail)
	if len(res.Advice) > 0 {
		advice := make([]Text, len(res.Advice))
		for i, a := range res.Advice {
			advice[i] = r.text(a)
		}
		res.Advice = advice
	}
	return res
}

// ipCandidate matches what may be an IPv4 or IPv6 address, which MaskAddresses then parses.
var ipCandidate = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:.%\w]*:[0-9A-Fa-f.]*|\b\d{1,3}(?:\.\d{1,3}){3}\b`)

// MaskAddresses hides the IP addresses in s that say where this device or its servers are:
// all but loopback, unspecified, fake-IP and the public resolvers the checks probe.
func MaskAddresses(s string, keep []string) string {
	kept := make(map[netip.Addr]bool, len(keep))
	for _, k := range keep {
		if host, _, err := net.SplitHostPort(k); err == nil {
			k = host
		}
		if ip, err := netip.ParseAddr(k); err == nil {
			kept[ip] = true
		}
	}
	return ipCandidate.ReplaceAllStringFunc(s, func(m string) string {
		ip, err := netip.ParseAddr(m)
		if err != nil {
			// "[::1]:7890" and "fe80::1:53" leave a port glued on: try without it.
			if host, port, err2 := net.SplitHostPort(m); err2 == nil {
				if hip, err3 := netip.ParseAddr(strings.Trim(host, "[]")); err3 == nil {
					return maskAddr(hip, host, kept) + ":" + port
				}
			}
			return m
		}
		return maskAddr(ip, m, kept)
	})
}

func maskAddr(ip netip.Addr, text string, kept map[netip.Addr]bool) string {
	ip = ip.WithZone("")
	if ip.IsLoopback() || ip.IsUnspecified() || isFakeIP(ip) || kept[ip] {
		return text
	}
	if ip.Is4() {
		return "x.x.x.x"
	}
	return "x:x::x"
}
