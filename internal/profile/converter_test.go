package profile

import (
	"encoding/base64"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestConvertBase64URIListToMihomo(t *testing.T) {
	links := "vless://11111111-1111-1111-1111-111111111111@us.example.com:443?security=tls&type=ws&path=/v#US-01\n" +
		"trojan://secret@sg.example.com:443?sni=sg.example.com#SG-01\n" +
		"hysteria2://pass@uk.example.com:443?sni=uk.example.com#UK-HY2\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(links))

	out, kind, err := ConvertToMihomo([]byte(encoded))
	if err != nil {
		t.Fatalf("ConvertToMihomo: %v", err)
	}
	if kind != "uri" {
		t.Fatalf("expected kind=uri, got %q", kind)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	proxies := toSlice(doc["proxies"])
	if len(proxies) != 3 {
		t.Fatalf("expected 3 proxies, got %d: %v", len(proxies), proxies)
	}
	groups := toSlice(doc["proxy-groups"])
	if len(groups) != 2 {
		t.Fatalf("expected 2 proxy groups (Proxy + Auto), got %d", len(groups))
	}
}

func TestDetectAndNormalizeProfile(t *testing.T) {
	clashYAML := "mixed-port: 7890\nproxies:\n  - name: n1\n    type: ss\n    server: 1.1.1.1\n    port: 443\n    cipher: aes-128-gcm\n    password: p\n"
	out, err := DetectAndNormalizeProfile([]byte(clashYAML))
	if err != nil {
		t.Fatalf("DetectAndNormalizeProfile yaml: %v", err)
	}
	if len(out) == 0 {
		t.Fatalf("expected non-empty normalized yaml")
	}

	links := "trojan://secret@sg.example.com:443?sni=sg.example.com#SG-01\n"
	encoded := base64.StdEncoding.EncodeToString([]byte(links))
	mOut, err := DetectAndNormalizeProfile([]byte(encoded))
	if err != nil {
		t.Fatalf("DetectAndNormalizeProfile uri->mihomo: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(mOut, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if len(toSlice(doc["proxies"])) != 1 {
		t.Fatalf("expected 1 proxy in mihomo yaml, got %v", doc["proxies"])
	}
}

func TestDetectSubscriptionBase64AndURIs(t *testing.T) {
	clashYAML := "proxies:\n  - name: n1\n    type: ss\n    server: 1.1.1.1\n    port: 443\n    cipher: aes-128-gcm\n    password: p\n"
	b64Clash := base64.StdEncoding.EncodeToString([]byte(clashYAML))
	if _, err := DetectAndNormalizeProfile([]byte(b64Clash)); err != nil {
		t.Fatalf("base64 clash detect: %v", err)
	}

	links := "vless://11111111-1111-1111-1111-111111111111@v.example.com?security=reality&pbk=pub&sid=ab&alpn=h2,http/1.1&type=grpc&serviceName=svc#VL\n" +
		"hy2://pw@h.example.com:8443?sni=h.example.com&insecure=1&obfs=salamander&obfs-password=opw#HY2\n" +
		"tuic://uid:tpw@t.example.com:443?sni=t.example.com&alpn=h3&congestion_control=bbr&allow_insecure=1#TUIC\n" +
		"ss://YWVzLTI1Ni1nY206cGFzcw==@ss.example.com:8388#SS\n"
	out, kind, err := ConvertToMihomo([]byte(links))
	if err != nil || kind != "uri" {
		t.Fatalf("ConvertToMihomo URIs: kind=%q err=%v", kind, err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if len(toSlice(doc["proxies"])) != 4 {
		t.Fatalf("expected 4 proxies, got %d: %v", len(toSlice(doc["proxies"])), doc["proxies"])
	}

	if _, err := DetectAndNormalizeProfile([]byte(`{"outbounds":[{"type":"direct","tag":"direct"}]}`)); err == nil {
		t.Fatalf("expected JSON payload to be rejected")
	}
}

func TestAppendUniqueStrings(t *testing.T) {
	got := appendUniqueStrings([]string{" Foo ", "", "bar"}, "FOO", "baz", " Bar ")
	want := []string{"Foo", "bar", "baz"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestParseSSURIEdgeCases(t *testing.T) {
	legacySpecial := base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:p@ss:word@[2001:db8::1]:8388"))
	sipSlash := base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:??/?")) // contains '/' in standard base64

	cases := []struct {
		name     string
		uri      string
		wantHost string
		wantPort int
		wantMeth string
		wantPass string
		wantName string
	}{
		{
			name:     "uppercase legacy IPv6 with @ and : in password and plugin query",
			uri:      "SS://" + legacySpecial + "/?plugin=obfs-local#Legacy%20V6",
			wantHost: "2001:db8::1",
			wantPort: 8388,
			wantMeth: "aes-256-gcm",
			wantPass: "p@ss:word",
			wantName: "Legacy V6",
		},
		{
			name:     "SIP002 standard base64 userinfo containing slash",
			uri:      "ss://" + sipSlash + "@1.2.3.4:8388#SlashB64",
			wantHost: "1.2.3.4",
			wantPort: 8388,
			wantMeth: "aes-256-gcm",
			wantPass: "??/?",
			wantName: "SlashB64",
		},
		{
			name:     "SIP002 IPv6 plain method:password",
			uri:      "ss://chacha20-ietf-poly1305:sec%40ret@[2001:db8::2]:443#V6Plain",
			wantHost: "2001:db8::2",
			wantPort: 443,
			wantMeth: "chacha20-ietf-poly1305",
			wantPass: "sec@ret",
			wantName: "V6Plain",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseShareURI(tc.uri)
			if !ok {
				t.Fatalf("parseShareURI(%q) failed", tc.uri)
			}
			if got["server"] != tc.wantHost || got["port"] != tc.wantPort || got["cipher"] != tc.wantMeth || got["password"] != tc.wantPass || got["name"] != tc.wantName {
				t.Fatalf("unexpected parsed SS proxy: got %+v", got)
			}
		})
	}
}
