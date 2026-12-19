package profile

import (
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/bihua-university/livery/internal/model"
)

// SettingOrigin identifies where an effective Mihomo setting value originated.
type SettingOrigin uint8

const (
	OriginDefault SettingOrigin = iota // Omitted by profile & scripts; Mihomo built-in default applies
	OriginProfile                      // Explicitly set by active profile (including PatchJSON / TUN fill-in)
	OriginScript                       // Modified or injected by an enabled Global Script or Profile Script
)

// EffectiveValue holds a resolved Mihomo setting value and where it came from.
type EffectiveValue struct {
	Value  string
	Origin SettingOrigin
}

// EffectiveFollowSettings captures the effective compiled values for Settings controls that
// support "Use profile" (plus extension-script overrides of explicit settings).
type EffectiveFollowSettings struct {
	ProfileID     string
	DNSMode       EffectiveValue // "fake-ip", "redir-host", "normal", "disabled", or custom mode
	TCPConcurrent EffectiveValue // "true" or "false"
	IPv6          EffectiveValue // "true" or "false"
	GeoDataLoader EffectiveValue // "memconservative" or "standard"
}

type parsedFollowFields struct {
	dnsMode      string
	dnsExplicit  bool
	tcp          string
	tcpExplicit  bool
	ipv6         string
	ipv6Explicit bool
	loader       string
	loaderExp    bool
}

// InspectEffectiveFollowSettings compiles the active profile (silently, without opening an exit
// probe) to determine the actual runtime values for the four "Use profile" settings and whether
// enabled extension scripts changed them.
func (m *Manager) InspectEffectiveFollowSettings(settings model.AppSettings) EffectiveFollowSettings {
	prof, ok := m.ActiveProfile()
	if !ok {
		return EffectiveFollowSettings{}
	}
	raw, err := os.ReadFile(m.ProfilePath(prof))
	if err != nil {
		return EffectiveFollowSettings{ProfileID: prof.ID}
	}

	off := false
	baseBytes, err := m.Render(prof, raw, settings, RenderOptions{
		IncludeProbe:   false,
		LogOutput:      false,
		GlobalEnabled:  &off,
		ProfileEnabled: &off,
	})
	if err != nil {
		return EffectiveFollowSettings{ProfileID: prof.ID}
	}
	baseFields := extractFollowFields(baseBytes)

	res := EffectiveFollowSettings{
		ProfileID:     prof.ID,
		DNSMode:       toEffectiveValue(baseFields.dnsMode, baseFields.dnsExplicit),
		TCPConcurrent: toEffectiveValue(baseFields.tcp, baseFields.tcpExplicit),
		IPv6:          toEffectiveValue(baseFields.ipv6, baseFields.ipv6Explicit),
		GeoDataLoader: toEffectiveValue(baseFields.loader, baseFields.loaderExp),
	}

	if !settings.GlobalScriptEnabled && !prof.ScriptEnabled {
		return res
	}

	scriptBytes, err := m.Render(prof, raw, settings, RenderOptions{
		IncludeProbe: false,
		LogOutput:    false,
	})
	if err != nil {
		return res
	}
	postFields := extractFollowFields(scriptBytes)

	if postFields.dnsMode != baseFields.dnsMode || (!baseFields.dnsExplicit && postFields.dnsExplicit) {
		res.DNSMode = EffectiveValue{Value: postFields.dnsMode, Origin: OriginScript}
	}
	if postFields.tcp != baseFields.tcp || (!baseFields.tcpExplicit && postFields.tcpExplicit) {
		res.TCPConcurrent = EffectiveValue{Value: postFields.tcp, Origin: OriginScript}
	}
	if postFields.ipv6 != baseFields.ipv6 || (!baseFields.ipv6Explicit && postFields.ipv6Explicit) {
		res.IPv6 = EffectiveValue{Value: postFields.ipv6, Origin: OriginScript}
	}
	if postFields.loader != baseFields.loader || (!baseFields.loaderExp && postFields.loaderExp) {
		res.GeoDataLoader = EffectiveValue{Value: postFields.loader, Origin: OriginScript}
	}
	return res
}

func toEffectiveValue(val string, explicit bool) EffectiveValue {
	if explicit {
		return EffectiveValue{Value: val, Origin: OriginProfile}
	}
	return EffectiveValue{Value: val, Origin: OriginDefault}
}

func extractFollowFields(compiled []byte) parsedFollowFields {
	var cfg map[string]any
	_ = yaml.Unmarshal(compiled, &cfg)

	out := parsedFollowFields{
		dnsMode: "disabled",
		tcp:     "false",
		ipv6:    "true",
		loader:  "memconservative",
	}
	if cfg == nil {
		return out
	}

	if dnsObj, ok := cfg["dns"].(map[string]any); ok && dnsObj != nil {
		if boolVal(dnsObj["enable"]) {
			mode := strings.ToLower(strings.TrimSpace(strVal(dnsObj["enhanced-mode"])))
			if mode != "" {
				out.dnsMode = mode
				out.dnsExplicit = true
			} else {
				out.dnsMode = "normal"
				out.dnsExplicit = false
			}
		}
	}

	if raw, exists := cfg["tcp-concurrent"]; exists && raw != nil {
		out.tcp = strconv.FormatBool(boolVal(raw))
		out.tcpExplicit = true
	}

	if raw, exists := cfg["ipv6"]; exists && raw != nil {
		out.ipv6 = strconv.FormatBool(boolVal(raw))
		out.ipv6Explicit = true
	}

	if raw, exists := cfg["geodata-loader"]; exists && raw != nil {
		if loader := strings.ToLower(strings.TrimSpace(strVal(raw))); loader != "" {
			out.loader = loader
			out.loaderExp = true
		}
	}
	return out
}
