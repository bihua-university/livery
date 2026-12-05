package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/bihua-university/livery/internal/locate"
	"github.com/bihua-university/livery/internal/model"
)

type fakeGroupController struct {
	mu           sync.Mutex
	groups       []model.ProxyGroup
	nodes        map[string]model.ProxyNode
	probe        bool
	realDelays   map[string]int // >0 reachable latency, <=0 unreachable/timeout
	groupErr     map[string]error
	testedGroups []string
	testedNodes  []string
	selected     [][2]string
	beforeGroup  func(groupName string) // optional hook invoked while TestGroupDelay runs
}

func newFakeGroupController(groups []model.ProxyGroup, nodes map[string]model.ProxyNode, realDelays map[string]int) *fakeGroupController {
	return &fakeGroupController{
		groups:     cloneProxyGroups(groups),
		nodes:      cloneProxyNodes(nodes),
		probe:      true,
		realDelays: realDelays,
	}
}

func (f *fakeGroupController) TestGroupDelay(_ context.Context, groupName, _ string, _ int) (map[string]int, error) {
	f.mu.Lock()
	hook := f.beforeGroup
	f.testedGroups = append(f.testedGroups, groupName)
	err := f.groupErr[groupName]
	f.mu.Unlock()

	if hook != nil {
		hook(groupName)
	}
	if err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	index := buildGroupIndex(f.groups)
	idx, ok := index[groupName]
	if !ok {
		return nil, errors.New("clash api HTTP 404: group not found")
	}
	leaves := collectGroupLeafNodes(f.groups[idx], index, f.groups, f.nodes, 0)
	delays := make(map[string]int)
	for _, leaf := range leaves {
		d := f.realDelays[leaf]
		n := f.nodes[leaf]
		if d > 0 {
			delays[leaf] = d
			n.Delay = d
		} else {
			n.Delay = 0
		}
		f.nodes[leaf] = n
	}

	// Emulate Mihomo/sing-box updating URLTest/Fallback selections after a delay test.
	f.refreshAutoGroup(idx, index)
	for _, member := range f.groups[idx].All {
		if subIdx, isGroup := index[member]; isGroup {
			f.refreshAutoGroup(subIdx, index)
		}
	}

	if len(delays) == 0 {
		return nil, errors.New("clash api HTTP 504: An error occurred in the delay test")
	}
	return delays, nil
}

func (f *fakeGroupController) refreshAutoGroup(idx int, index map[string]int) {
	g := &f.groups[idx]
	if !isAutoSelectGroup(g.Type) {
		return
	}
	best := ""
	bestDelay := 0
	for _, m := range g.All {
		if isDeadEndNode(f.nodes, m) {
			continue
		}
		leaf := resolveLeafWithIndex(index, f.groups, m)
		d := f.nodes[leaf].Delay
		if d <= 0 {
			continue
		}
		if stringsEqualFoldFallback(g.Type) {
			best = m
			break
		}
		if best == "" || d < bestDelay {
			best = m
			bestDelay = d
		}
	}
	if best != "" {
		g.Now = best
	}
}

func stringsEqualFoldFallback(typ string) bool {
	return typ == "Fallback" || typ == "fallback"
}

func (f *fakeGroupController) TestDelay(_ context.Context, proxyName, _ string, _ int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.testedNodes = append(f.testedNodes, proxyName)
	d := f.realDelays[proxyName]
	n := f.nodes[proxyName]
	if d > 0 {
		n.Delay = d
		f.nodes[proxyName] = n
		return d, nil
	}
	n.Delay = 0
	f.nodes[proxyName] = n
	return 0, errors.New("clash api HTTP 504: timeout")
}

func (f *fakeGroupController) SelectProxy(_ context.Context, group, target string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.selected = append(f.selected, [2]string{group, target})
	for i := range f.groups {
		if f.groups[i].Name == group {
			f.groups[i].Now = target
			return nil
		}
	}
	return errors.New("clash api HTTP 404: group not found")
}

func (f *fakeGroupController) GetProxies(_ context.Context) ([]model.ProxyGroup, map[string]model.ProxyNode, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneProxyGroups(f.groups), cloneProxyNodes(f.nodes), f.probe, nil
}

func (f *fakeGroupController) snapshot() (testedGroups, testedNodes []string, selected [][2]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.testedGroups), slices.Clone(f.testedNodes), slices.Clone(f.selected)
}

func waitSettled(t *testing.T, a *App, ui func(func())) {
	t.Helper()
	waitFor(t, ui, "exit auto-select and probing", func() bool {
		return !a.exitAutoSelecting && !a.exitProbing && !a.SelfLocating
	})
}

func TestActivePrimaryNodeFollowsProxyModeAndResolvesNestedGroups(t *testing.T) {
	a := newExitMapApp(t)
	a.SetGroups([]model.ProxyGroup{
		{Name: "GLOBAL", Type: "Selector", Now: "🇸🇬 新加坡 03", All: []string{"Proxy", "🇸🇬 新加坡 03", "DIRECT"}},
		{Name: "Streaming", Type: "Selector", Now: "🇺🇸 洛杉矶 02", All: []string{"🇺🇸 洛杉矶 02"}},
		{Name: "Auto", Type: "URLTest", Now: "🇯🇵 东京 01", All: []string{"🇯🇵 东京 01", "🇺🇸 洛杉矶 02"}},
		{Name: "节点选择", Type: "Selector", Now: "Auto", All: []string{"Auto", "🇺🇸 洛杉矶 02"}},
	})

	a.SettingsData.ProxyMode = model.ModeRule
	if got := a.ActivePrimaryNode(); got != "🇯🇵 东京 01" {
		t.Fatalf("rule mode primary node = %q, want resolved leaf 🇯🇵 东京 01", got)
	}

	a.SettingsData.ProxyMode = model.ModeGlobal
	if got := a.ActivePrimaryNode(); got != "🇸🇬 新加坡 03" {
		t.Fatalf("global mode primary node = %q, want 🇸🇬 新加坡 03", got)
	}

	// Nested GLOBAL -> selector -> URLTest resolves to the underlying leaf node.
	for i := range a.Groups {
		if a.Groups[i].Name == "GLOBAL" {
			a.Groups[i].Now = "节点选择"
		}
	}
	if got := a.ActivePrimaryNode(); got != "🇯🇵 东京 01" {
		t.Fatalf("nested global primary node = %q, want 🇯🇵 东京 01", got)
	}

	// Direct mode always reports DIRECT.
	a.SettingsData.ProxyMode = model.ModeDirect
	if got := a.ActivePrimaryNode(); got != "DIRECT" {
		t.Fatalf("direct mode primary node = %q, want DIRECT", got)
	}

	// Cycle protection terminates cleanly.
	a.SettingsData.ProxyMode = model.ModeRule
	a.Groups = []model.ProxyGroup{
		{Name: "LoopA", Type: "Selector", Now: "LoopB"},
		{Name: "LoopB", Type: "Selector", Now: "LoopA"},
	}
	if got := a.ActivePrimaryNode(); got != "LoopA" {
		t.Fatalf("cyclic group primary node = %q, want LoopA without infinite loop", got)
	}
}

func TestExitMapAutoSelectsLowestLatencyNodeForURLTestGroup(t *testing.T) {
	traceHK := locate.Trace{IP: "203.0.113.21", Loc: "HK", Colo: "HKG"}
	core := &fakeCore{traces: map[string]locate.Trace{
		"DIRECT":    traceShanghai,
		"🇭🇰 香港 01": traceHK,
	}}
	a, _, ui := measuringApp(t, core)

	groups := []model.ProxyGroup{
		{Name: "节点选择", Type: "Selector", Now: "自动选择", All: []string{"自动选择", "剩余流量：100GB", "🇭🇰 香港 01", "🇺🇸 洛杉矶 02"}},
		{Name: "自动选择", Type: "URLTest", Now: "剩余流量：100GB", All: []string{"剩余流量：100GB", "🇺🇸 洛杉矶 02", "🇭🇰 香港 01"}},
		{Name: "Final", Type: "Selector", Now: "DIRECT", All: []string{"DIRECT", "节点选择"}},
	}
	nodes := map[string]model.ProxyNode{
		"节点选择":        {Name: "节点选择", Type: "Selector", Delay: -1},
		"自动选择":        {Name: "自动选择", Type: "URLTest", Delay: -1},
		"Final":       {Name: "Final", Type: "Selector", Delay: -1},
		"DIRECT":      {Name: "DIRECT", Type: "Direct", Delay: -1},
		"剩余流量：100GB":  {Name: "剩余流量：100GB", Type: "Trojan", Delay: -1},
		"🇺🇸 洛杉矶 02":   {Name: "🇺🇸 洛杉矶 02", Type: "Vmess", Delay: -1},
		"🇭🇰 香港 01":    {Name: "🇭🇰 香港 01", Type: "Trojan", Delay: -1},
	}
	ctrl := newFakeGroupController(groups, nodes, map[string]int{
		"剩余流量：100GB": 0,
		"🇺🇸 洛杉矶 02":  180,
		"🇭🇰 香港 01":   38,
	})
	a.exitGroupAPI = ctrl
	a.SetGroups(groups)
	a.Nodes = nodes

	ui(func() { a.SetExitMapVisible(true, false) })
	waitSettled(t, a, ui)

	testedGroups, _, selected := ctrl.snapshot()
	if !slices.Equal(testedGroups, []string{"自动选择"}) {
		t.Fatalf("tested groups = %v, want only [自动选择]", testedGroups)
	}
	if len(selected) != 0 {
		t.Fatalf("expected parent Selector to keep pointing at 自动选择, got selections %v", selected)
	}

	ui(func() {
		if got := a.ActivePrimaryNode(); got != "🇭🇰 香港 01" {
			t.Fatalf("primary node = %q, want 🇭🇰 香港 01", got)
		}
		routes := a.ExitRoutes()
		if got := routeNodes(routes); !slices.Equal(got, []string{"🇭🇰 香港 01"}) {
			t.Fatalf("exit routes = %v, want [🇭🇰 香港 01]", got)
		}
		if routes[0].Source != ExitMeasured || routes[0].Place.Country != "HK" {
			t.Fatalf("route = %+v, want measured in HK", routes[0])
		}
	})

	if asked := core.asked(); slices.Contains(asked, "剩余流量：100GB") {
		t.Fatalf("exit probe wasted a trace on unreachable default node: %v", asked)
	}
}

func TestExitMapAutoSwitchesUnreachableSelectorToLowestLatencyReachableNode(t *testing.T) {
	traceHK := locate.Trace{IP: "203.0.113.21", Loc: "HK", Colo: "HKG"}
	core := &fakeCore{traces: map[string]locate.Trace{
		"DIRECT":    traceShanghai,
		"🇭🇰 香港 01": traceHK,
	}}
	a, _, ui := measuringApp(t, core)

	groups := []model.ProxyGroup{
		{Name: "Proxy", Type: "Selector", Now: "DeadNode", All: []string{"DeadNode", "DIRECT", "🇺🇸 洛杉矶 02", "🇭🇰 香港 01", "🇯🇵 东京 01"}},
		{Name: "Ads", Type: "Selector", Now: "REJECT", All: []string{"REJECT", "DIRECT"}},
	}
	nodes := map[string]model.ProxyNode{
		"Proxy":      {Name: "Proxy", Type: "Selector", Delay: -1},
		"Ads":        {Name: "Ads", Type: "Selector", Delay: -1},
		"DIRECT":     {Name: "DIRECT", Type: "Direct", Delay: 5},
		"REJECT":     {Name: "REJECT", Type: "Reject", Delay: -1},
		"DeadNode":   {Name: "DeadNode", Type: "Trojan", Delay: -1},
		"🇺🇸 洛杉矶 02":  {Name: "🇺🇸 洛杉矶 02", Type: "Vmess", Delay: -1},
		"🇭🇰 香港 01":   {Name: "🇭🇰 香港 01", Type: "Trojan", Delay: -1},
		"🇯🇵 东京 01":   {Name: "🇯🇵 东京 01", Type: "Trojan", Delay: -1},
	}
	ctrl := newFakeGroupController(groups, nodes, map[string]int{
		"DeadNode":  0,
		"🇺🇸 洛杉矶 02": 180,
		"🇭🇰 香港 01":  38,
		"🇯🇵 东京 01":  74,
	})
	a.exitGroupAPI = ctrl
	a.SetGroups(groups)
	a.Nodes = nodes

	ui(func() { a.SetExitMapVisible(true, false) })
	waitSettled(t, a, ui)

	_, _, selected := ctrl.snapshot()
	wantSelect := [][2]string{{"Proxy", "🇭🇰 香港 01"}}
	if !slices.Equal(selected, wantSelect) {
		t.Fatalf("SelectProxy calls = %v, want %v (ignoring DIRECT and higher latency nodes)", selected, wantSelect)
	}
	ui(func() {
		if got := routeNodes(a.ExitRoutes()); !slices.Equal(got, []string{"🇭🇰 香港 01"}) {
			t.Fatalf("exit routes = %v, want [🇭🇰 香港 01]", got)
		}
		if a.Nodes["🇭🇰 香港 01"].Delay != 38 {
			t.Fatalf("HK delay = %d, want 38", a.Nodes["🇭🇰 香港 01"].Delay)
		}
	})
}

func TestExitMapKeepsReachableSelectorChoiceWithoutOverwriting(t *testing.T) {
	core := &fakeCore{traces: map[string]locate.Trace{
		"DIRECT":    traceShanghai,
		"🇺🇸 洛杉矶 02": traceLA,
	}}
	a, _, ui := measuringApp(t, core)

	groups := []model.ProxyGroup{
		{Name: "Proxy", Type: "Selector", Now: "🇺🇸 洛杉矶 02", All: []string{"🇺🇸 洛杉矶 02", "🇭🇰 香港 01"}},
	}
	nodes := map[string]model.ProxyNode{
		"Proxy":     {Name: "Proxy", Type: "Selector", Delay: -1},
		"🇺🇸 洛杉矶 02": {Name: "🇺🇸 洛杉矶 02", Type: "Vmess", Delay: -1},
		"🇭🇰 香港 01":  {Name: "🇭🇰 香港 01", Type: "Trojan", Delay: -1},
	}
	ctrl := newFakeGroupController(groups, nodes, map[string]int{
		"🇺🇸 洛杉矶 02": 180,
		"🇭🇰 香港 01":  38,
	})
	a.exitGroupAPI = ctrl
	a.SetGroups(groups)
	a.Nodes = nodes

	ui(func() { a.SetExitMapVisible(true, false) })
	waitSettled(t, a, ui)

	_, _, selected := ctrl.snapshot()
	if len(selected) != 0 {
		t.Fatalf("reachable user-selected node should not be switched, got %v", selected)
	}
	ui(func() {
		if got := routeNodes(a.ExitRoutes()); !slices.Equal(got, []string{"🇺🇸 洛杉矶 02"}) {
			t.Fatalf("exit routes = %v, want [🇺🇸 洛杉矶 02]", got)
		}
	})
}

func TestExitMapGlobalModeAutoSelectsInnerSelectorBeforeGlobal(t *testing.T) {
	traceSG := locate.Trace{IP: "203.0.113.31", Loc: "SG", Colo: "SIN"}
	core := &fakeCore{traces: map[string]locate.Trace{
		"DIRECT":    traceShanghai,
		"🇸🇬 新加坡 03": traceSG,
	}}
	a, _, ui := measuringApp(t, core)

	groups := []model.ProxyGroup{
		{Name: "GLOBAL", Type: "Selector", Now: "Proxy", All: []string{"Proxy", "DeadNode", "🇸🇬 新加坡 03", "🇺🇸 洛杉矶 02"}},
		{Name: "Proxy", Type: "Selector", Now: "DeadNode", All: []string{"DeadNode", "🇸🇬 新加坡 03", "🇺🇸 洛杉矶 02"}},
	}
	nodes := map[string]model.ProxyNode{
		"GLOBAL":    {Name: "GLOBAL", Type: "Selector", Delay: -1},
		"Proxy":     {Name: "Proxy", Type: "Selector", Delay: -1},
		"DeadNode":  {Name: "DeadNode", Type: "Trojan", Delay: 0},
		"🇸🇬 新加坡 03": {Name: "🇸🇬 新加坡 03", Type: "Shadowsocks", Delay: -1},
		"🇺🇸 洛杉矶 02": {Name: "🇺🇸 洛杉矶 02", Type: "Vmess", Delay: -1},
	}
	ctrl := newFakeGroupController(groups, nodes, map[string]int{
		"DeadNode":  0,
		"🇸🇬 新加坡 03": 55,
		"🇺🇸 洛杉矶 02": 160,
	})
	a.exitGroupAPI = ctrl
	a.SettingsData.ProxyMode = model.ModeGlobal
	a.SetGroups(groups)
	a.Nodes = nodes

	ui(func() { a.SetExitMapVisible(true, false) })
	waitSettled(t, a, ui)

	_, _, selected := ctrl.snapshot()
	if !slices.Equal(selected, [][2]string{{"Proxy", "🇸🇬 新加坡 03"}}) {
		t.Fatalf("SelectProxy calls = %v, want inner Proxy fixed without detaching GLOBAL from Proxy", selected)
	}
	ui(func() {
		if got := a.ActivePrimaryNode(); got != "🇸🇬 新加坡 03" {
			t.Fatalf("global primary node = %q, want 🇸🇬 新加坡 03", got)
		}
	})
}

func TestExitMapAutoSelectRespectsConcurrentUserSwitch(t *testing.T) {
	core := &fakeCore{traces: map[string]locate.Trace{
		"DIRECT":   traceShanghai,
		"🇯🇵 东京 01": traceDallas,
	}}
	a, _, ui := measuringApp(t, core)

	groups := []model.ProxyGroup{
		{Name: "Proxy", Type: "Selector", Now: "DeadNode", All: []string{"DeadNode", "🇭🇰 香港 01", "🇯🇵 东京 01"}},
	}
	nodes := map[string]model.ProxyNode{
		"Proxy":    {Name: "Proxy", Type: "Selector", Delay: -1},
		"DeadNode": {Name: "DeadNode", Type: "Trojan", Delay: 0},
		"🇭🇰 香港 01": {Name: "🇭🇰 香港 01", Type: "Trojan", Delay: -1},
		"🇯🇵 东京 01": {Name: "🇯🇵 东京 01", Type: "Trojan", Delay: -1},
	}
	ctrl := newFakeGroupController(groups, nodes, map[string]int{
		"DeadNode": 0,
		"🇭🇰 香港 01": 35,
		"🇯🇵 东京 01": 90,
	})
	ctrl.beforeGroup = func(string) {
		// Simulate the user manually switching Proxy while delay test is in flight.
		ctrl.mu.Lock()
		ctrl.groups[0].Now = "🇯🇵 东京 01"
		ctrl.mu.Unlock()
	}
	a.exitGroupAPI = ctrl
	a.SetGroups(groups)
	a.Nodes = nodes

	ui(func() { a.SetExitMapVisible(true, false) })
	waitSettled(t, a, ui)

	_, _, selected := ctrl.snapshot()
	if len(selected) != 0 {
		t.Fatalf("auto-select overrode concurrent user switch: %v", selected)
	}
	ui(func() {
		if got := a.ActivePrimaryNode(); got != "🇯🇵 东京 01" {
			t.Fatalf("primary node = %q, want user-selected 🇯🇵 东京 01", got)
		}
	})
}

func TestExitMapAutoSelectAllUnreachableUsesBackoffAndRetriesOnForce(t *testing.T) {
	core := &fakeCore{traces: map[string]locate.Trace{"DIRECT": traceShanghai}}
	a, _, ui := measuringApp(t, core)

	groups := []model.ProxyGroup{
		{Name: "Proxy", Type: "Selector", Now: "Dead1", All: []string{"Dead1", "Dead2", "DIRECT"}},
	}
	nodes := map[string]model.ProxyNode{
		"Proxy":  {Name: "Proxy", Type: "Selector", Delay: -1},
		"Dead1":  {Name: "Dead1", Type: "Trojan", Delay: 0},
		"Dead2":  {Name: "Dead2", Type: "Trojan", Delay: 0},
		"DIRECT": {Name: "DIRECT", Type: "Direct", Delay: 5},
	}
	ctrl := newFakeGroupController(groups, nodes, map[string]int{
		"Dead1": 0,
		"Dead2": 0,
	})
	a.exitGroupAPI = ctrl
	a.SetGroups(groups)
	a.Nodes = nodes

	ui(func() { a.SetExitMapVisible(true, false) })
	waitSettled(t, a, ui)

	tested1, _, selected := ctrl.snapshot()
	if len(tested1) != 1 || len(selected) != 0 {
		t.Fatalf("first run: tested=%v selected=%v, want 1 test and no switch", tested1, selected)
	}

	// Second non-forced check hits backoff and does not re-test.
	ui(func() { a.ensureExitRoutes(false) })
	waitSettled(t, a, ui)
	tested2, _, _ := ctrl.snapshot()
	if len(tested2) != 1 {
		t.Fatalf("backoff should prevent immediate retry, got %v", tested2)
	}

	// Forced refresh (Locate again) bypasses backoff and picks a newly recovered node.
	ctrl.mu.Lock()
	ctrl.realDelays["Dead2"] = 64
	ctrl.mu.Unlock()

	ui(func() { a.LocateSelf(true) })
	waitSettled(t, a, ui)
	tested3, _, selected3 := ctrl.snapshot()
	if len(tested3) != 2 || !slices.Equal(selected3, [][2]string{{"Proxy", "Dead2"}}) {
		t.Fatalf("forced retry: tested=%v selected=%v, want retry and switch to Dead2", tested3, selected3)
	}
}

func TestExitMapAutoSelectFallsBackToPerNodeDelayWhenGroupEndpointUnsupported(t *testing.T) {
	traceHK := locate.Trace{IP: "203.0.113.21", Loc: "HK", Colo: "HKG"}
	core := &fakeCore{traces: map[string]locate.Trace{
		"DIRECT":    traceShanghai,
		"🇭🇰 香港 01": traceHK,
	}}
	a, _, ui := measuringApp(t, core)

	groups := []model.ProxyGroup{
		{Name: "Proxy", Type: "Selector", Now: "DeadNode", All: []string{"DeadNode", "🇺🇸 洛杉矶 02", "🇭🇰 香港 01"}},
	}
	nodes := map[string]model.ProxyNode{
		"Proxy":     {Name: "Proxy", Type: "Selector", Delay: -1},
		"DeadNode":  {Name: "DeadNode", Type: "Trojan", Delay: -1},
		"🇺🇸 洛杉矶 02": {Name: "🇺🇸 洛杉矶 02", Type: "Vmess", Delay: -1},
		"🇭🇰 香港 01":  {Name: "🇭🇰 香港 01", Type: "Trojan", Delay: -1},
	}
	ctrl := newFakeGroupController(groups, nodes, map[string]int{
		"DeadNode":  0,
		"🇺🇸 洛杉矶 02": 140,
		"🇭🇰 香港 01":  44,
	})
	ctrl.groupErr = map[string]error{
		"Proxy": errors.New("clash api HTTP 404: page not found"),
	}
	a.exitGroupAPI = ctrl
	a.SetGroups(groups)
	a.Nodes = nodes

	ui(func() { a.SetExitMapVisible(true, false) })
	waitSettled(t, a, ui)

	_, testedNodes, selected := ctrl.snapshot()
	if len(testedNodes) != 3 {
		t.Fatalf("expected fallback per-node delay tests for all 3 nodes, got %v", testedNodes)
	}
	if !slices.Equal(selected, [][2]string{{"Proxy", "🇭🇰 香港 01"}}) {
		t.Fatalf("SelectProxy calls = %v, want [Proxy -> 🇭🇰 香港 01]", selected)
	}
}

func TestExitMapAutoSelectSkipsDirectModeAndTriggersOnModeSwitch(t *testing.T) {
	traceSG := locate.Trace{IP: "203.0.113.31", Loc: "SG", Colo: "SIN"}
	core := &fakeCore{traces: map[string]locate.Trace{
		"DIRECT":    traceShanghai,
		"🇸🇬 新加坡 03": traceSG,
	}}
	a, _, ui := measuringApp(t, core)

	groups := []model.ProxyGroup{
		{Name: "Proxy", Type: "Selector", Now: "🇯🇵 东京 01", All: []string{"🇯🇵 东京 01"}},
		{Name: "GLOBAL", Type: "Selector", Now: "DeadGlobal", All: []string{"DeadGlobal", "DIRECT", "🇺🇸 洛杉矶 02", "🇸🇬 新加坡 03"}},
	}
	nodes := map[string]model.ProxyNode{
		"Proxy":      {Name: "Proxy", Type: "Selector", Delay: 62},
		"GLOBAL":     {Name: "GLOBAL", Type: "Selector", Delay: -1},
		"DIRECT":     {Name: "DIRECT", Type: "Direct", Delay: 5},
		"🇯🇵 东京 01":   {Name: "🇯🇵 东京 01", Type: "Trojan", Delay: 62},
		"DeadGlobal": {Name: "DeadGlobal", Type: "Trojan", Delay: -1},
		"🇺🇸 洛杉矶 02":  {Name: "🇺🇸 洛杉矶 02", Type: "Vmess", Delay: -1},
		"🇸🇬 新加坡 03":  {Name: "🇸🇬 新加坡 03", Type: "Shadowsocks", Delay: -1},
	}
	ctrl := newFakeGroupController(groups, nodes, map[string]int{
		"🇯🇵 东京 01":   62,
		"DeadGlobal": 0,
		"🇺🇸 洛杉矶 02":  170,
		"🇸🇬 新加坡 03":  45,
	})
	a.exitGroupAPI = ctrl
	a.SettingsData.ProxyMode = model.ModeDirect
	a.SetGroups(groups)
	a.Nodes = nodes

	// Direct mode should not delay-test or switch any group.
	ui(func() { a.SetExitMapVisible(true, false) })
	waitSettled(t, a, ui)
	if tested, _, selected := ctrl.snapshot(); len(tested) != 0 || len(selected) != 0 {
		t.Fatalf("direct mode should not touch groups: tested=%v selected=%v", tested, selected)
	}

	// Switching to Global mode while the map is visible automatically fixes GLOBAL.
	ui(func() { a.SetProxyMode(model.ModeGlobal) })
	waitSettled(t, a, ui)
	_, _, selected := ctrl.snapshot()
	if !slices.Equal(selected, [][2]string{{"GLOBAL", "🇸🇬 新加坡 03"}}) {
		t.Fatalf("switching to global mode should auto-select lowest reachable node for GLOBAL, got %v", selected)
	}
	ui(func() {
		if got := a.ActivePrimaryNode(); got != "🇸🇬 新加坡 03" {
			t.Fatalf("global mode primary node = %q, want 🇸🇬 新加坡 03", got)
		}
	})
}

func TestExitMapAutoSelectTestsURLTestGroupWhenMembersAreUntested(t *testing.T) {
	traceHK := locate.Trace{IP: "203.0.113.21", Loc: "HK", Colo: "HKG"}
	core := &fakeCore{traces: map[string]locate.Trace{
		"DIRECT":    traceShanghai,
		"🇭🇰 香港 01": traceHK,
	}}
	a, _, ui := measuringApp(t, core)

	groups := []model.ProxyGroup{
		{Name: "Auto", Type: "URLTest", Now: "🇺🇸 洛杉矶 02", All: []string{"🇺🇸 洛杉矶 02", "🇭🇰 香港 01"}},
	}
	nodes := map[string]model.ProxyNode{
		"Auto":      {Name: "Auto", Type: "URLTest", Delay: -1},
		"🇺🇸 洛杉矶 02": {Name: "🇺🇸 洛杉矶 02", Type: "Vmess", Delay: 190},
		"🇭🇰 香港 01":  {Name: "🇭🇰 香港 01", Type: "Trojan", Delay: -1},
	}
	ctrl := newFakeGroupController(groups, nodes, map[string]int{
		"🇺🇸 洛杉矶 02": 190,
		"🇭🇰 香港 01":  32,
	})
	a.exitGroupAPI = ctrl
	a.SetGroups(groups)
	a.Nodes = nodes

	ui(func() { a.SetExitMapVisible(true, false) })
	waitSettled(t, a, ui)

	ui(func() {
		if got := routeNodes(a.ExitRoutes()); !slices.Equal(got, []string{"🇭🇰 香港 01"}) {
			t.Fatalf("URLTest with untested faster member should update to lowest latency node, got %v", got)
		}
	})
}
