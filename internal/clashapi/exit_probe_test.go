package clashapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/bihua-university/livery/internal/model"
)

func TestTheExitProbeStaysOutOfProxiesConnectionsAndRules(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/proxies", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"proxies": map[string]any{
			"GLOBAL":             map[string]any{"name": "GLOBAL", "type": "Selector", "now": "Proxy", "all": []string{"Proxy", model.ExitProbeGroup, "HK-01"}},
			"Proxy":              map[string]any{"name": "Proxy", "type": "Selector", "now": "HK-01", "all": []string{"HK-01"}},
			model.ExitProbeGroup: map[string]any{"name": model.ExitProbeGroup, "type": "Selector", "now": "HK-01", "all": []string{"DIRECT", "HK-01"}},
			"HK-01":              map[string]any{"name": "HK-01", "type": "Shadowsocks"},
		}})
	})
	mux.HandleFunc("/rules", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"rules": []any{
			map[string]any{"type": "inbound=[livery-exit-probe]", "payload": "", "proxy": model.ExitProbeGroup},
			map[string]any{"type": "Match", "payload": "", "proxy": "Proxy"},
		}})
	})
	mux.HandleFunc("/connections", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"downloadTotal": 10, "connections": []any{
			map[string]any{"id": "user", "chains": []string{"HK-01", "Proxy"}},
			map[string]any{"id": "probe", "chains": []string{"HK-01", model.ExitProbeGroup}},
		}})
	})
	c, closeServer := newMockClient(mux)
	defer closeServer()

	groups, nodes, probe, err := c.GetProxies(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !probe {
		t.Fatal("the core's probe group should be reported, though hidden")
	}
	var names []string
	for _, g := range groups {
		names = append(names, g.Name)
		if slices.Contains(g.All, model.ExitProbeGroup) {
			t.Fatalf("%s should not offer the probe group: %v", g.Name, g.All)
		}
	}
	if !slices.Equal(names, []string{"Proxy", "GLOBAL"}) {
		t.Fatalf("the probe group should be hidden: %v", names)
	}
	if _, ok := nodes[model.ExitProbeGroup]; ok {
		t.Fatal("the probe group should not be listed as a node")
	}

	snap, err := c.GetConnections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Connections) != 1 || snap.Connections[0].ID != "user" {
		t.Fatalf("the probe's own connections should be hidden: %+v", snap.Connections)
	}

	rules, err := c.GetRules(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 1 || rules[0].Proxy != "Proxy" {
		t.Fatalf("the rule routing the probe's entry should be hidden: %+v", rules)
	}
}

func TestACoreWithoutTheProbeGroupSaysSo(t *testing.T) {
	c, closeServer := newMockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"proxies": map[string]any{
			"Proxy": map[string]any{"name": "Proxy", "type": "Selector", "now": "HK-01", "all": []string{"HK-01"}},
		}})
	}))
	defer closeServer()
	if _, _, probe, err := c.GetProxies(t.Context()); err != nil || probe {
		t.Fatalf("probe = %v, %v: a core started without Livery's config has no probe group", probe, err)
	}
}
