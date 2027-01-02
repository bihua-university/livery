package model

import (
	"cmp"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bihua-university/livery/internal/sysproxy"
)

// ThemeMode selects the active appearance mode.
type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeLight  ThemeMode = "light"
	ThemeDark   ThemeMode = "dark"
)

// LanguageMode selects the UI language.
type LanguageMode string

const (
	LangZH LanguageMode = "zh"
	LangEN LanguageMode = "en"
)

// DownloadSource selects how GitHub-hosted Mihomo binaries and GeoIP/GeoSite databases are fetched.
type DownloadSource string

const (
	DownloadSourceCN     DownloadSource = "cn"     // China mirrors with automatic GitHub fallback
	DownloadSourceGitHub DownloadSource = "github" // GitHub direct only
)

// DownloadCandidate pairs a candidate download URL with whether it routes through a China mirror.
type DownloadCandidate struct {
	URL    string
	Mirror bool
}

// NormalizeDownloadSource maps unknown or empty values to the default China mirror strategy.
func NormalizeDownloadSource(src DownloadSource) DownloadSource {
	if DownloadSource(strings.ToLower(strings.TrimSpace(string(src)))) == DownloadSourceGitHub {
		return DownloadSourceGitHub
	}
	return DownloadSourceCN
}

const (
	metaRulesReleasePrefix = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/"
	metaRulesLatestPrefix  = "https://github.com/MetaCubeX/meta-rules-dat/releases/latest/download/"
)

var defaultGitHubReleaseMirrors = []string{
	"https://gh-proxy.org/",
	"https://ghfast.top/",
}

// ResolveGeoCandidates returns ordered candidate download targets for rawURL under source.
// DownloadSourceCN prefers cdn.jsdmirror.com and falls back to GitHub; DownloadSourceGitHub
// connects directly to GitHub only.
func ResolveGeoCandidates(source DownloadSource, rawURL string) []DownloadCandidate {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return nil
	}
	if NormalizeDownloadSource(source) == DownloadSourceGitHub {
		return []DownloadCandidate{{URL: raw, Mirror: false}}
	}
	if file, ok := extractMetaRulesFile(raw); ok {
		return []DownloadCandidate{
			{URL: "https://cdn.jsdmirror.com/gh/MetaCubeX/meta-rules-dat@release/" + file, Mirror: true},
			{URL: raw, Mirror: false},
		}
	}
	return []DownloadCandidate{{URL: raw, Mirror: false}}
}

// ResolveGeoURLs returns ordered candidate download URLs for rawURL under source.
func ResolveGeoURLs(source DownloadSource, rawURL string) []string {
	cands := ResolveGeoCandidates(source, rawURL)
	if len(cands) == 0 {
		return nil
	}
	out := make([]string, len(cands))
	for i, c := range cands {
		out[i] = c.URL
	}
	return out
}

// ResolveGitHubReleaseCandidates returns ordered candidate targets for a GitHub API or release
// asset URL under source. DownloadSourceCN tries built-in China mirrors first and falls back to
// GitHub direct; DownloadSourceGitHub uses the direct GitHub URL only.
func ResolveGitHubReleaseCandidates(source DownloadSource, rawURL string) []DownloadCandidate {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return nil
	}
	if NormalizeDownloadSource(source) == DownloadSourceGitHub {
		return []DownloadCandidate{{URL: raw, Mirror: false}}
	}
	if strings.HasPrefix(raw, "https://api.github.com/") || strings.HasPrefix(raw, "https://github.com/") {
		out := make([]DownloadCandidate, 0, len(defaultGitHubReleaseMirrors)+1)
		for _, prefix := range defaultGitHubReleaseMirrors {
			out = append(out, DownloadCandidate{URL: prefix + raw, Mirror: true})
		}
		out = append(out, DownloadCandidate{URL: raw, Mirror: false})
		return out
	}
	return []DownloadCandidate{{URL: raw, Mirror: false}}
}

// EffectiveGeoURL returns the primary URL to emit in Mihomo configs (e.g. geox-url).
func EffectiveGeoURL(source DownloadSource, rawURL string) string {
	urls := ResolveGeoURLs(source, rawURL)
	if len(urls) == 0 {
		return ""
	}
	return urls[0]
}

func extractMetaRulesFile(raw string) (string, bool) {
	for _, prefix := range []string{metaRulesReleasePrefix, metaRulesLatestPrefix} {
		if strings.HasPrefix(raw, prefix) {
			file := strings.TrimPrefix(raw, prefix)
			if file != "" && !strings.ContainsAny(file, "/?\\") {
				return file, true
			}
		}
	}
	return "", false
}

// CloseAction controls what happens when the main window is closed.
type CloseAction string

const (
	CloseToTray CloseAction = "tray"
	CloseQuit   CloseAction = "quit"
)

// ProxyMode mirrors Mihomo / Clash routing modes.
type ProxyMode string

const (
	ModeRule   ProxyMode = "rule"
	ModeGlobal ProxyMode = "global"
	ModeDirect ProxyMode = "direct"
)

// CustomRule defines a user-managed routing rule injected into the compiled Mihomo config.
type CustomRule struct {
	ID             string `json:"id"`
	Enabled        bool   `json:"enabled"`
	MatchType      string `json:"match_type"` // domain_suffix, domain_keyword, domain, ip_cidr, process_name
	Pattern        string `json:"pattern"`
	Outbound       string `json:"outbound"` // proxy, direct, block, or custom tag
	Prepend        bool   `json:"prepend"`
	FromConnection bool   `json:"from_connection,omitempty"`
}

// ProfileOverride holds Clash-Verge-style per-profile override options.
type ProfileOverride struct {
	DNSMode          string `json:"dns_mode,omitempty"` // Empty inherits the profile's Mihomo DNS configuration.
	OverrideInbounds bool   `json:"override_inbounds"`
	OverrideLog      bool   `json:"override_log"`
	PatchJSON        string `json:"patch_json,omitempty"`
}

// DefaultProfileOverride returns the default per-profile override options.
func DefaultProfileOverride() ProfileOverride {
	return ProfileOverride{
		OverrideInbounds: true,
		OverrideLog:      true,
	}
}

// SubscriptionInfo stores Subscription-Userinfo quota metadata from remote subscriptions.
type SubscriptionInfo struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
	Total    int64 `json:"total"`
	Expire   int64 `json:"expire"` // unix seconds, 0 if unknown
}

// Profile represents a local or remote Mihomo configuration profile.
type Profile struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Kind            string           `json:"kind"` // "remote" or "local"
	URL             string           `json:"url,omitempty"`
	UserAgent       string           `json:"user_agent,omitempty"`
	AutoUpdate      bool             `json:"auto_update"`
	UpdateIntervalH int              `json:"update_interval_h"`
	UseProxyUpdate  bool             `json:"use_proxy_update"`
	FileName        string           `json:"file_name"`
	UpdatedAt       time.Time        `json:"updated_at"`
	Usage           SubscriptionInfo `json:"usage"`
	Override        ProfileOverride  `json:"override"`
	ScriptEnabled   bool             `json:"script_enabled,omitempty"`
	LastError       string           `json:"last_error,omitempty"`
}

// AppSettings stores persistent client settings.
type AppSettings struct {
	// Proxy core & inbound settings
	MihomoPath         string `json:"mihomo_path"` // custom Mihomo binary path or directory
	AutoStartCore      bool   `json:"auto_start_core"`
	ClashAPIHost       string   `json:"clash_api_host"`
	ClashAPIPort       int      `json:"clash_api_port"`
	ClashAPISecret     string   `json:"clash_api_secret"`
	MixedPort          int      `json:"mixed_port"`
	AllowLAN           bool     `json:"allow_lan"`
	LogLevel           string   `json:"log_level"`
	DelayTestURL       string   `json:"delay_test_url"`
	DelayTestTimeoutMs int      `json:"delay_test_timeout_ms"`
	HideTimedOutNodes  bool     `json:"hide_timed_out_nodes,omitempty"`
	ProxyNodeColumns   int      `json:"proxy_node_columns,omitempty"` // 1 (default) or 2
	TCPConcurrent      *bool    `json:"tcp_concurrent,omitempty"`
	IPv6               *bool    `json:"ipv6,omitempty"`
	GeoDataLoader      string   `json:"geodata_loader,omitempty"`
	GlobalScriptEnabled bool    `json:"global_script_enabled,omitempty"`
	ScriptTimeoutMs    int      `json:"script_timeout_ms,omitempty"`

	// Routing & system proxy
	CloseConnectionsOnSwitch bool `json:"close_connections_on_switch"`
	FlushDNSOnNetworkChange bool `json:"flush_dns_on_network_change"`
	ProxyMode          ProxyMode `json:"proxy_mode"`
	SystemProxyEnabled bool      `json:"system_proxy_enabled"`
	SystemProxyBypass  string    `json:"system_proxy_bypass"`
	ProxyGuard         bool      `json:"proxy_guard"`
	ProxyGuardInterval int       `json:"proxy_guard_interval_sec"`

	// TUN mode
	TUNEnabled            bool   `json:"tun_enabled"`
	TUNStack              string `json:"tun_stack"` // mixed, system, gvisor
	TUNMTU                int    `json:"tun_mtu"`
	TUNAutoRoute          bool   `json:"tun_auto_route"`
	TUNStrictRoute        bool   `json:"tun_strict_route"`
	TUNBypassPrivateRoute bool   `json:"tun_bypass_private_route"`
	TUNInterfaceName      string `json:"tun_interface_name"`

	// Appearance & desktop behavior
	ThemeMode       ThemeMode    `json:"theme_mode"`
	UIFontSize      float32      `json:"ui_font_size"`
	Language        LanguageMode `json:"language"`
	LaunchAtLogin   bool         `json:"launch_at_login"`
	SilentStart     bool         `json:"silent_start"`
	CloseAction     CloseAction  `json:"close_action"`
	ActiveProfileID string       `json:"active_profile_id"`

	// Resource downloads & GeoIP / GeoSite database settings
	DownloadSource     DownloadSource `json:"download_source"`
	GeoDataMode        bool           `json:"geodata_mode"`
	GeoDataDir         string    `json:"geo_data_dir"`
	GeoAutoUpdate      bool      `json:"geo_auto_update"`
	GeoUpdateIntervalH int       `json:"geo_update_interval_h"`
	GeoIPURL           string    `json:"geoip_url"`
	GeoSiteURL         string    `json:"geosite_url"`
	MMDBURL            string    `json:"mmdb_url"`
	ASNURL             string    `json:"asn_url"`

	// Custom user routing rules
	CustomRules []CustomRule `json:"custom_rules"`

	// App OTA updates
	UpdatePrereleases bool `json:"update_prereleases"`
}

// ExitProbeGroup is the selector group Livery adds to the configs it runs, behind a loopback
// entry of its own: pointed at a node, it shows where that node really comes out, so that the
// exit map need not trust the node's name. Views leave it out, and the connections it carries.
const ExitProbeGroup = "LIVERY-PROBE"

// ExitProbeDirect is the member of ExitProbeGroup that leaves directly from the core, which TUN
// does not capture: pointed at it, the probe measures where this device is.
const ExitProbeDirect = "DIRECT"

// ExitProbeHost is the address the exit probe's entry listens on: the loopback only.
const ExitProbeHost = "127.0.0.1"

// ExitProbe is the loopback entry to ExitProbeGroup: the port it listens on, and the login it
// asks for so that other programs cannot use it to get past the rules. A zero Port opens none.
type ExitProbe struct {
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// URL is the entry as an HTTP proxy, with its login.
func (p ExitProbe) URL() *url.URL {
	return &url.URL{
		Scheme: "http",
		User:   url.UserPassword(p.Username, p.Password),
		Host:   net.JoinHostPort(ExitProbeHost, strconv.Itoa(p.Port)),
	}
}

const (
	DefaultClashAPIHost       = "127.0.0.1"
	DefaultClashAPIPort       = 9090
	DefaultMixedPort          = 7890
	DefaultDelayTestURL       = "http://www.gstatic.com/generate_204"
	DefaultDelayTestTimeoutMs = 5000
	DefaultScriptTimeoutMs    = 5000
	MinScriptTimeoutMs        = 500
	MaxScriptTimeoutMs        = 30000
	DefaultTUNStack           = "mixed"
	DefaultTUNMTU             = 9000
	DefaultTUNInterfaceName   = "livery-tun"

	DefaultGeoIPURL   = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.dat"
	DefaultGeoSiteURL = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geosite.dat"
	DefaultMMDBURL    = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.metadb"
	DefaultASNURL     = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/GeoLite2-ASN.mmdb"
)

// NormalizeProxyNodeColumns returns 2 for two-column proxy node layout and 1 otherwise.
func NormalizeProxyNodeColumns(n int) int {
	if n == 2 {
		return 2
	}
	return 1
}

// DefaultSettings returns sane default client settings for Mihomo.
func DefaultSettings() AppSettings {
	return AppSettings{
		FlushDNSOnNetworkChange: true,
		ClashAPIHost:            DefaultClashAPIHost,
		ClashAPIPort:            DefaultClashAPIPort,
		MixedPort:               DefaultMixedPort,
		AllowLAN:                false,
		LogLevel:                "info",
		DelayTestURL:            DefaultDelayTestURL,
		DelayTestTimeoutMs:      DefaultDelayTestTimeoutMs,
		ScriptTimeoutMs:         DefaultScriptTimeoutMs,
		ProxyMode:               ModeRule,
		SystemProxyBypass:       sysproxy.DefaultBypass(),
		ProxyGuard:              false,
		ProxyGuardInterval:      10,
		TUNEnabled:              false,
		TUNStack:                DefaultTUNStack,
		TUNMTU:                  DefaultTUNMTU,
		TUNAutoRoute:            true,
		TUNStrictRoute:          true,
		TUNBypassPrivateRoute:   true,
		TUNInterfaceName:        DefaultTUNInterfaceName,
		DownloadSource:          DownloadSourceCN,
		GeoDataMode:             false,
		GeoAutoUpdate:           false,
		GeoUpdateIntervalH:      24,
		GeoIPURL:                DefaultGeoIPURL,
		GeoSiteURL:              DefaultGeoSiteURL,
		MMDBURL:                 DefaultMMDBURL,
		ASNURL:                  DefaultASNURL,
		ThemeMode:               ThemeSystem,
		UIFontSize:              14,
		Language:                LangZH,
		CloseAction:             CloseToTray,
		AutoStartCore:           true,
	}
}

// WithDefaults fills zero or out-of-range settings fields with values from DefaultSettings.
func (s AppSettings) WithDefaults() AppSettings {
	def := DefaultSettings()
	s.ClashAPIHost = cmp.Or(s.ClashAPIHost, def.ClashAPIHost)
	if s.ClashAPIPort <= 0 {
		s.ClashAPIPort = def.ClashAPIPort
	}
	if s.MixedPort <= 0 {
		s.MixedPort = def.MixedPort
	}
	s.DelayTestURL = cmp.Or(s.DelayTestURL, def.DelayTestURL)
	if s.DelayTestTimeoutMs <= 0 {
		s.DelayTestTimeoutMs = def.DelayTestTimeoutMs
	}
	if s.ScriptTimeoutMs < MinScriptTimeoutMs || s.ScriptTimeoutMs > MaxScriptTimeoutMs {
		s.ScriptTimeoutMs = def.ScriptTimeoutMs
	}
	s.TUNStack = cmp.Or(s.TUNStack, def.TUNStack)
	if s.TUNMTU <= 0 {
		s.TUNMTU = def.TUNMTU
	}
	s.TUNInterfaceName = cmp.Or(s.TUNInterfaceName, def.TUNInterfaceName)
	if s.UIFontSize < 12 || s.UIFontSize > 18 {
		s.UIFontSize = def.UIFontSize
	}
	s.ThemeMode = cmp.Or(s.ThemeMode, def.ThemeMode)
	s.Language = cmp.Or(s.Language, def.Language)
	s.CloseAction = cmp.Or(s.CloseAction, def.CloseAction)
	s.ProxyMode = cmp.Or(s.ProxyMode, def.ProxyMode)
	s.DownloadSource = NormalizeDownloadSource(s.DownloadSource)
	if s.GeoUpdateIntervalH <= 0 {
		s.GeoUpdateIntervalH = def.GeoUpdateIntervalH
	}
	s.GeoIPURL = cmp.Or(s.GeoIPURL, def.GeoIPURL)
	s.GeoSiteURL = cmp.Or(s.GeoSiteURL, def.GeoSiteURL)
	s.MMDBURL = cmp.Or(s.MMDBURL, def.MMDBURL)
	s.ASNURL = cmp.Or(s.ASNURL, def.ASNURL)
	if strings.TrimSpace(s.SystemProxyBypass) == "" || sysproxy.IsLegacyDefaultBypass(s.SystemProxyBypass) {
		s.SystemProxyBypass = def.SystemProxyBypass
	}
	return s
}

// GeoFileStatus describes a locally cached GeoIP / GeoSite / MMDB / ASN database file.
type GeoFileStatus struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	Exists    bool      `json:"exists"`
	Size      int64     `json:"size"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CoreStatus describes the lifecycle state of the Mihomo core process.
type CoreStatus string

const (
	CoreStopped  CoreStatus = "stopped"
	CoreStarting CoreStatus = "starting"
	CoreRunning  CoreStatus = "running"
	CoreError    CoreStatus = "error"
)

// ServiceState describes the lifecycle state of the Windows Core Service.
type ServiceState string

const (
	ServiceUnsupported  ServiceState = "unsupported"
	ServiceNotInstalled ServiceState = "not_installed"
	ServiceStopped      ServiceState = "stopped"
	ServiceRunning      ServiceState = "running"
	ServiceOutdated     ServiceState = "outdated"
)

// ServiceInfo reports availability and version details for the Windows Core Service.
type ServiceInfo struct {
	State           ServiceState `json:"state"`
	Version         string       `json:"version"`
	ProtocolVersion int          `json:"protocol_version"`
	BundledFound    bool         `json:"bundled_found"`
	BundledVersion  string       `json:"bundled_version"`
	UpdateAvailable bool         `json:"update_available"`
	LastError       string       `json:"last_error"`
}

// CoreInfo holds runtime status & binary discovery info for Mihomo.
type CoreInfo struct {
	Status           CoreStatus `json:"status"`
	Version          string     `json:"version"`
	BinaryPath       string     `json:"binary_path"`
	Found            bool       `json:"found"`
	PID              int        `json:"pid"`
	External         bool       `json:"external"`
	ManagedByService bool       `json:"managed_by_service"`
	StartedAt        time.Time  `json:"started_at"`
	LastError        string     `json:"last_error"`
	IsElevated       bool       `json:"is_elevated"`
	RuntimePath      string     `json:"runtime_path"`
}

// ProxyNode represents an individual outbound proxy or group member.
type ProxyNode struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Delay   int    `json:"delay"` // -1 = untested, 0 = timeout/error, >0 = ms
	Testing bool   `json:"testing"`
	UDP     bool   `json:"udp"`
}

// ProxyGroup represents a selectable or automatic outbound group.
type ProxyGroup struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"` // Selector, URLTest, Fallback, LoadBalance
	Now     string   `json:"now"`
	Fixed   string   `json:"fixed,omitempty"`
	All     []string `json:"all"`
	Testing bool     `json:"testing"`
}

// TrafficSample represents one second of upload/download telemetry.
type TrafficSample struct {
	Timestamp time.Time `json:"ts"`
	Up        int64     `json:"up"`   // bytes/sec
	Down      int64     `json:"down"` // bytes/sec
}

// ConnectionMetadata holds Clash API connection metadata.
type ConnectionMetadata struct {
	Network         string `json:"network"`
	Type            string `json:"type"`
	SourceIP        string `json:"sourceIP"`
	DestinationIP   string `json:"destinationIP"`
	SourcePort      string `json:"sourcePort"`
	DestinationPort string `json:"destinationPort"`
	Host            string `json:"host"`
	DNSMode         string `json:"dnsMode"`
	ProcessPath     string `json:"processPath"`
	RemoteDest      string `json:"remoteDestination"`
}

// Connection represents an active or closed connection from /connections.
type Connection struct {
	ID          string             `json:"id"`
	Metadata    ConnectionMetadata `json:"metadata"`
	Upload      int64              `json:"upload"`
	Download    int64              `json:"download"`
	Start       time.Time          `json:"start"`
	Chains      []string           `json:"chains"`
	Rule        string             `json:"rule"`
	RulePayload string             `json:"rulePayload"`

	// The core reports only totals. The App works these rates (bytes/sec) out between two
	// snapshots; RateKnown is false until a connection has been in both, and once it closed.
	UploadRate   int64 `json:"-"`
	DownloadRate int64 `json:"-"`
	RateKnown    bool  `json:"-"`
}

// Equal reports whether c and other have the same connection fields.
func (c Connection) Equal(other Connection) bool {
	return c.ID == other.ID &&
		c.Upload == other.Upload &&
		c.Download == other.Download &&
		c.UploadRate == other.UploadRate &&
		c.DownloadRate == other.DownloadRate &&
		c.RateKnown == other.RateKnown &&
		c.Rule == other.Rule &&
		c.RulePayload == other.RulePayload &&
		c.Metadata == other.Metadata &&
		c.Start.Equal(other.Start) &&
		slices.Equal(c.Chains, other.Chains)
}

// ConnectionsSnapshot is returned by Clash API /connections.
type ConnectionsSnapshot struct {
	DownloadTotal int64        `json:"downloadTotal"`
	UploadTotal   int64        `json:"uploadTotal"`
	Connections   []Connection `json:"connections"`
	Memory        int64        `json:"memory"`
}

// RuleEntry represents a parsed rule from Clash API /rules or compiled config.
type RuleEntry struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
	Proxy   string `json:"proxy"`
	Size    int    `json:"size,omitempty"`
}

// DNSAnswer represents one resource record returned by Mihomo's /dns/query endpoint.
type DNSAnswer struct {
	Name string `json:"Name"`
	Type uint16 `json:"Type"`
	TTL  uint32 `json:"TTL"`
	Data string `json:"Data"`
}

// DNSQueryResult holds the structured response from Mihomo's GET /dns/query.
type DNSQueryResult struct {
	Domain  string        `json:"domain"`
	QType   string        `json:"qtype"`
	Status  int           `json:"Status"`
	Answers []DNSAnswer   `json:"Answer"`
	Elapsed time.Duration `json:"-"`
}

// LogEntry represents a single Mihomo or app log line.
type LogEntry struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"` // info, warning, error, debug, trace
	Source  string    `json:"source"`
	Message string    `json:"message"`
}
