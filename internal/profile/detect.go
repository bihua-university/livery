package profile

import (
	"bytes"
	"errors"

	"gopkg.in/yaml.v3"
)

type payloadKind string

const (
	payloadClash payloadKind = "clash"
	payloadURI   payloadKind = "uri"
)

type detectedPayload struct {
	kind payloadKind
	raw  []byte
	text string
}

func detectSubscription(raw []byte) (detectedPayload, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return detectedPayload{}, errors.New("empty subscription content")
	}

	if p, ok := detectDirectPayload(trimmed); ok {
		return p, nil
	}

	text := string(trimmed)
	if looksLikeURIList(text) {
		return detectedPayload{kind: payloadURI, text: text}, nil
	}

	if decoded, ok := decodeBase64Flexible(text); ok {
		if looksLikeURIList(decoded) {
			return detectedPayload{kind: payloadURI, text: decoded}, nil
		}
		if dt := bytes.TrimSpace([]byte(decoded)); len(dt) > 0 {
			if p, ok := detectDirectPayload(dt); ok {
				return p, nil
			}
		}
	}

	return detectedPayload{}, errors.New("unrecognized subscription format (expected Mihomo/Clash YAML or Base64/URI links)")
}

func detectDirectPayload(trimmed []byte) (detectedPayload, bool) {
	if isClashYAML(trimmed) {
		return detectedPayload{kind: payloadClash, raw: trimmed}, true
	}
	return detectedPayload{}, false
}

// DetectAndNormalizeProfile detects Mihomo/Clash YAML or Base64/URI share links and returns
// normalized Mihomo YAML bytes.
func DetectAndNormalizeProfile(raw []byte) ([]byte, error) {
	p, err := detectSubscription(raw)
	if err != nil {
		return nil, err
	}
	switch p.kind {
	case payloadClash:
		return append(p.raw[:len(p.raw):len(p.raw)], '\n'), nil
	case payloadURI:
		return convertURIListToMihomo(p.text)
	}
	return nil, errors.New("unrecognized subscription format (expected Mihomo/Clash YAML or Base64/URI links)")
}

// ConvertToMihomo detects Mihomo/Clash YAML or Base64/URI share links and converts the input
// into Mihomo YAML.
func ConvertToMihomo(raw []byte) ([]byte, string, error) {
	p, err := detectSubscription(raw)
	if err != nil {
		return nil, "", err
	}
	switch p.kind {
	case payloadClash:
		return append(p.raw[:len(p.raw):len(p.raw)], '\n'), "clash", nil
	case payloadURI:
		out, err := convertURIListToMihomo(p.text)
		if err != nil {
			return nil, "", err
		}
		return out, "uri", nil
	}
	return nil, "", errors.New("unrecognized subscription format (expected Mihomo/Clash YAML or Base64/URI links)")
}

func isClashYAML(data []byte) bool {
	if len(data) == 0 || data[0] == '{' || data[0] == '[' {
		return false
	}
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		return false
	}
	return isClashYAMLMap(m)
}

func isClashYAMLMap(m map[string]any) bool {
	if m == nil {
		return false
	}
	for _, k := range []string{"proxies", "proxy-groups", "proxy-providers"} {
		if _, ok := m[k]; ok {
			return true
		}
	}
	if _, hasRules := m["rules"]; hasRules {
		for _, k := range []string{"mixed-port", "port", "socks-port", "mode", "external-controller"} {
			if _, ok := m[k]; ok {
				return true
			}
		}
	}
	return false
}
