package profile

import (
	"bytes"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/bihua-university/livery/internal/model"
)

// ParseRulesFromConfig extracts human-readable rule entries from a Mihomo YAML config.
func ParseRulesFromConfig(raw []byte) []model.RuleEntry {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	var doc struct {
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(trimmed, &doc); err != nil {
		return nil
	}
	entries := make([]model.RuleEntry, 0, len(doc.Rules))
	for _, line := range doc.Rules {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) < 2 {
			continue
		}
		typ := strings.TrimSpace(parts[0])
		upper := strings.ToUpper(typ)
		if upper == "MATCH" || upper == "FINAL" {
			entries = append(entries, model.RuleEntry{
				Type:    typ,
				Payload: "*",
				Proxy:   strings.TrimSpace(parts[1]),
			})
			continue
		}
		if len(parts) < 3 {
			continue
		}
		entries = append(entries, model.RuleEntry{
			Type:    typ,
			Payload: strings.TrimSpace(parts[1]),
			Proxy:   strings.TrimSpace(parts[2]),
		})
	}
	return entries
}
