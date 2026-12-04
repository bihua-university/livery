package profile

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/bihua-university/livery/internal/model"
)

const (
	// exitProbeInbound names the loopback entry to model.ExitProbeGroup in a compiled config.
	exitProbeInbound = "livery-exit-probe"
	exitProbeFile    = "exit-probe.json"
)

// ExitProbe returns the entry compiled configs open for the exit map, as last prepared; a zero
// Port while none has been.
func (m *Manager) ExitProbe() model.ExitProbe {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.probe
}

// loadExitProbe reads the entry the last run prepared, if any.
func loadExitProbe(dataDir string) model.ExitProbe {
	var probe model.ExitProbe
	if b, err := os.ReadFile(filepath.Join(dataDir, exitProbeFile)); err == nil {
		_ = json.Unmarshal(b, &probe)
	}
	return probe
}

// PrepareExitProbe readies the exit probe's entry for a core about to start: it keeps the port
// of the last run while that is free and clear of the ports the preferences name, else takes a
// free one, and makes up a login the first time. The entry is kept in the data directory, so
// that a core left running by an earlier run can still be measured through.
func (m *Manager) PrepareExitProbe() (model.ExitProbe, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	probe := m.probe
	taken := []int{m.settings.MixedPort, m.settings.ClashAPIPort}
	if probe.Port <= 0 || slices.Contains(taken, probe.Port) || !portFree(probe.Port) {
		port, err := freePort(taken)
		if err != nil {
			return model.ExitProbe{}, fmt.Errorf("exit probe port: %w", err)
		}
		probe.Port = port
	}
	if probe.Username == "" || probe.Password == "" {
		probe.Username, probe.Password = "livery", rand.Text()
	}
	if probe != m.probe {
		if err := writeJSONAtomic(filepath.Join(m.dataDir, exitProbeFile), probe); err != nil {
			return model.ExitProbe{}, err
		}
		m.probe = probe
	}
	return probe, nil
}

// portFree reports whether nothing listens on the loopback port.
func portFree(port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// freePort asks the system for a free loopback port that is none of taken.
func freePort(taken []int) (int, error) {
	for range 8 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if !slices.Contains(taken, port) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free port")
}

// addMihomoExitProbe opens the exit probe's entry in a Mihomo config: a mixed listener on the
// loopback, behind its own login, that hands all it takes to a selector of DIRECT and every node,
// past the rules. A profile's own entry or group of the same name gives way.
func addMihomoExitProbe(cfg map[string]any, probe model.ExitProbe) {
	if probe.Port <= 0 {
		return
	}
	cfg["proxy-groups"] = append(withoutNamed(cfg["proxy-groups"], "name", model.ExitProbeGroup), map[string]any{
		"name":        model.ExitProbeGroup,
		"type":        "select",
		"proxies":     []string{model.ExitProbeDirect},
		"include-all": true,
	})
	cfg["listeners"] = append(withoutNamed(cfg["listeners"], "name", exitProbeInbound), map[string]any{
		"name":   exitProbeInbound,
		"type":   "mixed",
		"listen": model.ExitProbeHost,
		"port":   probe.Port,
		"udp":    false,
		"users":  []any{map[string]any{"username": probe.Username, "password": probe.Password}},
		"proxy":  model.ExitProbeGroup,
	})
}

// addSingBoxExitProbe opens the exit probe's entry in a sing-box config: a mixed inbound on the
// loopback, behind its own login, routed before every other rule to a selector of a direct
// outbound tagged as Mihomo's built-in one is, and every node. Groups stay out of the selector:
// what it measures is a node.
func addSingBoxExitProbe(cfg map[string]any, probe model.ExitProbe) {
	if probe.Port <= 0 {
		return
	}
	if !hasNamedEntry(cfg["outbounds"], "tag", model.ExitProbeDirect) {
		cfg["outbounds"] = append(toSlice(cfg["outbounds"]), map[string]any{"type": "direct", "tag": model.ExitProbeDirect})
	}
	members := []string{model.ExitProbeDirect}
	for _, raw := range toSlice(cfg["outbounds"]) {
		ob, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch strings.ToLower(strVal(ob["type"])) {
		case "selector", "urltest", "direct", "block", "dns":
			continue
		}
		if tag := strVal(ob["tag"]); tag != "" && tag != model.ExitProbeGroup {
			members = append(members, tag)
		}
	}
	for _, raw := range toSlice(cfg["endpoints"]) {
		if ep, ok := raw.(map[string]any); ok && strVal(ep["tag"]) != "" {
			members = append(members, strVal(ep["tag"]))
		}
	}
	cfg["outbounds"] = append(withoutNamed(cfg["outbounds"], "tag", model.ExitProbeGroup), map[string]any{
		"type":      "selector",
		"tag":       model.ExitProbeGroup,
		"outbounds": members,
	})
	cfg["inbounds"] = append(withoutNamed(cfg["inbounds"], "tag", exitProbeInbound), map[string]any{
		"type":        "mixed",
		"tag":         exitProbeInbound,
		"listen":      model.ExitProbeHost,
		"listen_port": probe.Port,
		"users":       []any{map[string]any{"username": probe.Username, "password": probe.Password}},
	})
	route, _ := cfg["route"].(map[string]any)
	if route == nil {
		route = map[string]any{}
	}
	route["rules"] = append([]any{map[string]any{
		"inbound":  []string{exitProbeInbound},
		"outbound": model.ExitProbeGroup,
	}}, toSlice(route["rules"])...)
	cfg["route"] = route
}
