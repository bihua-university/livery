package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bihua-university/livery/internal/clashapi"
	"github.com/bihua-university/livery/internal/model"
)

const (
	// exitAutoSelectBackoff limits repeated auto-selection retries on a group
	// whose selection remains unresolved or whose members are all unreachable.
	exitAutoSelectBackoff = 5 * time.Minute
	// exitAutoSelectConcurrency caps parallel group/node delay checks started by the map.
	exitAutoSelectConcurrency = 4
	// exitAutoFallbackNodeLimit caps per-node fallback delay tests when a core
	// does not expose /group/{name}/delay.
	exitAutoFallbackNodeLimit = 32
)

// exitGroupController abstracts the Clash API operations used to delay-test
// and auto-select reachable lowest-latency nodes for exit map groups.
type exitGroupController interface {
	TestGroupDelay(ctx context.Context, groupName, testURL string, timeoutMs int) (map[string]int, error)
	TestDelay(ctx context.Context, proxyName, testURL string, timeoutMs int) (int, error)
	SelectProxy(ctx context.Context, group, target string) error
	GetProxies(ctx context.Context) ([]model.ProxyGroup, map[string]model.ProxyNode, bool, error)
}

type exitAutoAttempt struct {
	at       time.Time
	selected string
}

type exitSelectorTarget struct {
	name    string
	origNow string
}

func (a *App) groupController() exitGroupController {
	if a.exitGroupAPI != nil {
		return a.exitGroupAPI
	}
	return a.APIClient()
}

// ensureExitRoutes verifies that groups shown on the exit map resolve to
// reachable lowest-latency nodes before measuring their actual egress places.
func (a *App) ensureExitRoutes(force bool) {
	if a.autoSelectExitGroups(force) {
		return
	}
	a.measureExits(force)
}

// autoSelectExitGroups triggers delay testing for map-visible proxy groups whose
// active selection is untested or unreachable. URLTest/Fallback groups rely on
// the core to update their selection during delay testing; Selector groups are
// automatically switched to their lowest-latency reachable candidate when their
// current selection is unreachable. It reports whether an async pass is active.
func (a *App) autoSelectExitGroups(force bool) bool {
	if a.shuttingDown.Load() || a.CoreInfo.Status != model.CoreRunning {
		return false
	}
	if !a.exitMapShown && !a.overviewMapShown {
		return false
	}
	if a.exitAutoSelecting {
		return true
	}

	now := time.Now()
	autoTargets, selectorTargets := a.planExitAutoSelect(now, force)
	if len(autoTargets) == 0 && len(selectorTargets) == 0 {
		return false
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.exitAutoGen++
	gen := a.exitAutoGen
	a.exitAutoSelecting = true
	a.exitAutoStop = cancel
	if a.exitAutoGroups == nil {
		a.exitAutoGroups = make(map[string]bool, len(autoTargets)+len(selectorTargets))
	} else {
		clear(a.exitAutoGroups)
	}
	for _, name := range autoTargets {
		a.exitAutoGroups[name] = true
	}
	for _, t := range selectorTargets {
		a.exitAutoGroups[t.name] = true
	}
	a.exitMeasureRev++

	client := a.groupController()
	groupsSnap := cloneProxyGroups(a.Groups)
	nodesSnap := cloneProxyNodes(a.Nodes)
	probeSnap := a.exitProbeReady
	testURL := a.SettingsData.DelayTestURL
	timeoutMs := a.SettingsData.DelayTestTimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = model.DefaultDelayTestTimeoutMs
	}
	run := a.exitMeasureRun

	go func() {
		defer cancel()
		res := executeExitAutoSelect(ctx, client, groupsSnap, nodesSnap, probeSnap, autoTargets, selectorTargets, testURL, timeoutMs)
		if ctx.Err() != nil {
			return
		}
		a.UpdateUI(func() {
			if run != a.exitMeasureRun || gen != a.exitAutoGen {
				return
			}
			a.exitAutoSelecting = false
			a.exitAutoStop = nil
			clear(a.exitAutoGroups)

			if res.hasSnapshot && a.CoreInfo.Status == model.CoreRunning && !a.WindowHidden.Load() {
				a.SetGroups(res.groups)
				a.Nodes = res.nodes
				a.exitProbeReady = res.probe
			}
			if a.exitAutoTried == nil {
				a.exitAutoTried = make(map[string]exitAutoAttempt, len(res.tried))
			}
			finishedAt := time.Now()
			currentNow := make(map[string]string, len(a.Groups))
			for _, g := range a.Groups {
				currentNow[g.Name] = g.Now
			}
			for _, groupName := range res.tried {
				a.exitAutoTried[groupName] = exitAutoAttempt{
					at:       finishedAt,
					selected: currentNow[groupName],
				}
			}
			if res.switched {
				a.resetQuality()
			}
			a.exitMeasureRev++
			if !a.autoSelectExitGroups(false) {
				a.measureExits(force)
			}
		})
	}()
	return true
}

func (a *App) stopAutoSelecting() {
	if a.exitAutoStop != nil {
		a.exitAutoStop()
	}
	a.exitAutoGen++
	a.exitAutoSelecting = false
	a.exitAutoStop = nil
	clear(a.exitAutoGroups)
	a.exitMeasureRev++
}

func (a *App) planExitAutoSelect(now time.Time, force bool) (autoTargets []string, selectorTargets []exitSelectorTarget) {
	if a.SettingsData.ProxyMode == model.ModeDirect || len(a.Groups) == 0 {
		return nil, nil
	}

	index := buildGroupIndex(a.Groups)
	hasGlobal := false
	for _, g := range a.Groups {
		if strings.EqualFold(g.Name, "GLOBAL") {
			hasGlobal = true
			break
		}
	}
	globalOnly := a.SettingsData.ProxyMode == model.ModeGlobal && hasGlobal

	seenAuto := make(map[string]bool)
	seenSel := make(map[string]bool)
	seenRoutes := make(map[string]bool)
	routeCount := 0

	for _, g := range a.Groups {
		if strings.EqualFold(g.Name, "GLOBAL") != globalOnly {
			continue
		}
		leaf := resolveLeafWithIndex(index, a.Groups, g.Name)
		if leaf != "" && isDeadEndNode(a.Nodes, leaf) {
			continue
		}
		routeKey := leaf
		if routeKey == "" {
			routeKey = "group:" + g.Name
		}
		if !seenRoutes[routeKey] {
			if routeCount >= maxExitRoutes {
				break
			}
			seenRoutes[routeKey] = true
			routeCount++
		}

		chain := collectGroupChain(index, a.Groups, g.Name)
		// Walk innermost-first so child auto/selector groups are resolved before parents.
		for i := len(chain) - 1; i >= 0; i-- {
			cg := a.Groups[index[chain[i]]]
			if !groupHasTestableMember(cg, index, a.Groups, a.Nodes) {
				continue
			}
			if !force && a.exitAutoInBackoff(cg.Name, cg.Now, now) {
				continue
			}
			switch {
			case isAutoSelectGroup(cg.Type):
				if !seenAuto[cg.Name] && a.autoGroupNeedsTest(cg, index) {
					seenAuto[cg.Name] = true
					autoTargets = append(autoTargets, cg.Name)
				}
			case isSelectorGroup(cg.Type):
				if !seenSel[cg.Name] && selectorGroupNeedsCheck(cg, index, a.Groups, a.Nodes) {
					seenSel[cg.Name] = true
					selectorTargets = append(selectorTargets, exitSelectorTarget{name: cg.Name, origNow: cg.Now})
				}
			}
		}
	}
	return autoTargets, selectorTargets
}

func (a *App) exitAutoInBackoff(groupName, selected string, now time.Time) bool {
	att, ok := a.exitAutoTried[groupName]
	return ok && att.selected == selected && now.Sub(att.at) < exitAutoSelectBackoff
}

func (a *App) autoGroupNeedsTest(g model.ProxyGroup, index map[string]int) bool {
	leaf := resolveLeafWithIndex(index, a.Groups, g.Name)
	if leaf != "" && isDeadEndNode(a.Nodes, leaf) {
		return false
	}
	if leaf == "" || !nodeReachable(a.Nodes, leaf) {
		return true
	}
	if _, tried := a.exitAutoTried[g.Name]; !tried && groupHasUntestedMember(g, index, a.Groups, a.Nodes) {
		return true
	}
	return false
}

func selectorGroupNeedsCheck(g model.ProxyGroup, index map[string]int, groups []model.ProxyGroup, nodes map[string]model.ProxyNode) bool {
	if g.Now != "" && isDeadEndNode(nodes, g.Now) {
		return false
	}
	leaf := resolveLeafWithIndex(index, groups, g.Name)
	if leaf != "" && isDeadEndNode(nodes, leaf) {
		return false
	}
	return leaf == "" || !nodeReachable(nodes, leaf)
}

type exitAutoSelectResult struct {
	groups      []model.ProxyGroup
	nodes       map[string]model.ProxyNode
	probe       bool
	hasSnapshot bool
	tried       []string
	switched    bool
}

func executeExitAutoSelect(
	ctx context.Context,
	client exitGroupController,
	groups []model.ProxyGroup,
	nodes map[string]model.ProxyNode,
	probe bool,
	autoTargets []string,
	selectorTargets []exitSelectorTarget,
	testURL string,
	timeoutMs int,
) exitAutoSelectResult {
	res := exitAutoSelectResult{
		groups: groups,
		nodes:  nodes,
		probe:  probe,
	}
	triedSet := make(map[string]bool, len(autoTargets)+len(selectorTargets))
	markTried := func(name string) {
		if !triedSet[name] {
			triedSet[name] = true
			res.tried = append(res.tried, name)
		}
	}

	measuredDelays := make(map[string]int)

	// Stage 1: Trigger delay tests for URLTest/Fallback groups so the core selects
	// their lowest-latency reachable nodes before inspecting parent selectors.
	if len(autoTargets) > 0 {
		autoDelays := testGroupsConcurrently(ctx, client, autoTargets, res.groups, res.nodes, testURL, timeoutMs)
		if ctx.Err() != nil {
			return res
		}
		for _, name := range autoTargets {
			markTried(name)
			mergeMeasuredDelays(measuredDelays, autoDelays[name])
		}
		if refreshedGroups, refreshedNodes, refreshedProbe, err := client.GetProxies(ctx); err == nil {
			res.groups, res.nodes, res.probe, res.hasSnapshot = refreshedGroups, refreshedNodes, refreshedProbe, true
		}
		if ctx.Err() != nil {
			return res
		}
	}

	// Stage 2: Re-check Selector groups (innermost-first). Any selector whose child
	// auto group just became reachable is skipped; remaining untested/unreachable
	// selectors are delay-tested and switched only if their current selection is unreachable.
	latestIndex := buildGroupIndex(res.groups)
	var pendingSelectors []exitSelectorTarget
	for _, target := range selectorTargets {
		idx, ok := latestIndex[target.name]
		if !ok {
			continue
		}
		g := res.groups[idx]
		if !isSelectorGroup(g.Type) || g.Now != target.origNow {
			continue
		}
		if !selectorGroupNeedsCheck(g, latestIndex, res.groups, res.nodes) {
			markTried(target.name)
			continue
		}
		pendingSelectors = append(pendingSelectors, target)
	}

	if len(pendingSelectors) > 0 {
		selNames := make([]string, len(pendingSelectors))
		for i, t := range pendingSelectors {
			selNames[i] = t.name
		}
		selDelays := testGroupsConcurrently(ctx, client, selNames, res.groups, res.nodes, testURL, timeoutMs)
		if ctx.Err() != nil {
			return res
		}
		for _, name := range selNames {
			markTried(name)
			mergeMeasuredDelays(measuredDelays, selDelays[name])
		}

		// Refresh after group delay tests so nested URLTest/Fallback updates and any
		// concurrent user switches are visible before deciding on SelectProxy.
		if refreshedGroups, refreshedNodes, refreshedProbe, err := client.GetProxies(ctx); err == nil {
			res.groups, res.nodes, res.probe, res.hasSnapshot = refreshedGroups, refreshedNodes, refreshedProbe, true
		}
		if ctx.Err() != nil {
			return res
		}

		latestIndex = buildGroupIndex(res.groups)
		for _, target := range pendingSelectors {
			idx, ok := latestIndex[target.name]
			if !ok {
				continue
			}
			g := res.groups[idx]
			if !isSelectorGroup(g.Type) || g.Now != target.origNow {
				continue
			}

			groupRes := selDelays[target.name]
			curLeaf := resolveLeafWithIndex(latestIndex, res.groups, g.Name)
			if curLeaf != "" && isDeadEndNode(res.nodes, curLeaf) {
				continue
			}
			if isCurrentSelectionReachable(curLeaf, groupRes, res.nodes) {
				continue
			}

			best := pickLowestLatencyCandidate(g, latestIndex, res.groups, res.nodes, groupRes)
			if best == "" || best == g.Now {
				continue
			}
			if err := client.SelectProxy(ctx, g.Name, best); err == nil {
				res.groups[idx].Now = best
				res.switched = true
			}
			if ctx.Err() != nil {
				return res
			}
		}

		if res.switched {
			if refreshedGroups, refreshedNodes, refreshedProbe, err := client.GetProxies(ctx); err == nil {
				res.groups, res.nodes, res.probe, res.hasSnapshot = refreshedGroups, refreshedNodes, refreshedProbe, true
			}
		}
	}

	if len(measuredDelays) > 0 {
		for name, d := range measuredDelays {
			if n, ok := res.nodes[name]; ok && n.Delay <= 0 {
				n.Delay = d
				res.nodes[name] = n
				res.hasSnapshot = true
			}
		}
	}
	return res
}

type groupDelayResult struct {
	delays map[string]int
	ok     bool
}

func testGroupsConcurrently(
	ctx context.Context,
	client exitGroupController,
	groupNames []string,
	groups []model.ProxyGroup,
	nodes map[string]model.ProxyNode,
	testURL string,
	timeoutMs int,
) map[string]groupDelayResult {
	out := make(map[string]groupDelayResult, len(groupNames))
	if len(groupNames) == 0 {
		return out
	}

	index := buildGroupIndex(groups)
	sem := make(chan struct{}, min(exitAutoSelectConcurrency, len(groupNames)))
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, name := range groupNames {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(groupName string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			delays, err := testGroupDelayWithFallback(ctx, client, groupName, index, groups, nodes, testURL, timeoutMs)
			mu.Lock()
			out[groupName] = groupDelayResult{delays: delays, ok: err == nil}
			mu.Unlock()
		}(name)
	}
	wg.Wait()
	return out
}

func testGroupDelayWithFallback(
	ctx context.Context,
	client exitGroupController,
	groupName string,
	index map[string]int,
	groups []model.ProxyGroup,
	nodes map[string]model.ProxyNode,
	testURL string,
	timeoutMs int,
) (map[string]int, error) {
	delays, err := client.TestGroupDelay(ctx, groupName, testURL, timeoutMs)
	if err == nil || ctx.Err() != nil || !isUnsupportedGroupDelayErr(err) {
		return delays, err
	}

	// Fallback for cores that do not implement /group/{name}/delay: test leaf
	// members directly with bounded concurrency.
	idx, ok := index[groupName]
	if !ok {
		return nil, err
	}
	candidates := collectGroupLeafNodes(groups[idx], index, groups, nodes, exitAutoFallbackNodeLimit)
	if len(candidates) == 0 {
		return map[string]int{}, nil
	}

	res := make(map[string]int, len(candidates))
	sem := make(chan struct{}, min(exitAutoSelectConcurrency, len(candidates)))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, node := range candidates {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(nodeName string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if d, derr := client.TestDelay(ctx, nodeName, testURL, timeoutMs); derr == nil && d > 0 {
				mu.Lock()
				res[nodeName] = d
				mu.Unlock()
			}
		}(node)
	}
	wg.Wait()
	return res, nil
}

func isUnsupportedGroupDelayErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, clashapi.ErrUnsupported) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "HTTP 405") || strings.Contains(msg, "HTTP 501")
}

func isCurrentSelectionReachable(curLeaf string, tested groupDelayResult, nodes map[string]model.ProxyNode) bool {
	if curLeaf == "" {
		return false
	}
	if tested.ok {
		return tested.delays[curLeaf] > 0
	}
	return nodeReachable(nodes, curLeaf)
}

func pickLowestLatencyCandidate(
	g model.ProxyGroup,
	index map[string]int,
	groups []model.ProxyGroup,
	nodes map[string]model.ProxyNode,
	tested groupDelayResult,
) string {
	if !tested.ok {
		return ""
	}
	bestName := ""
	bestDelay := 0
	bestDirect := false

	for _, member := range g.All {
		if member == "" || isDeadEndNode(nodes, member) {
			continue
		}
		leaf := resolveLeafWithIndex(index, groups, member)
		if leaf == "" || isDeadEndNode(nodes, leaf) {
			continue
		}
		delay := tested.delays[leaf]
		if delay <= 0 {
			delay = tested.delays[member]
		}
		if delay <= 0 {
			continue
		}
		isDirect := member == leaf
		if bestName == "" || delay < bestDelay || (delay == bestDelay && isDirect && !bestDirect) {
			bestName = member
			bestDelay = delay
			bestDirect = isDirect
		}
	}
	return bestName
}

func mergeMeasuredDelays(dst map[string]int, res groupDelayResult) {
	if !res.ok {
		return
	}
	for k, v := range res.delays {
		if v > 0 {
			dst[k] = v
		}
	}
}

func isAutoSelectGroup(typ string) bool {
	return strings.EqualFold(typ, "URLTest") || strings.EqualFold(typ, "Fallback")
}

func isSelectorGroup(typ string) bool {
	return strings.EqualFold(typ, "Selector")
}

func nodeReachable(nodes map[string]model.ProxyNode, name string) bool {
	n, ok := nodes[name]
	return ok && n.Delay > 0
}

func buildGroupIndex(groups []model.ProxyGroup) map[string]int {
	index := make(map[string]int, len(groups))
	for i, g := range groups {
		index[g.Name] = i
	}
	return index
}

func collectGroupChain(index map[string]int, groups []model.ProxyGroup, start string) []string {
	var chain []string
	cur := start
	for range 8 {
		i, ok := index[cur]
		if !ok || slices.Contains(chain, cur) {
			break
		}
		chain = append(chain, cur)
		next := groups[i].Now
		if next == "" {
			break
		}
		cur = next
	}
	return chain
}

func resolveLeafWithIndex(index map[string]int, groups []model.ProxyGroup, name string) string {
	var visited [8]string
	cur := name
	for step := range len(visited) {
		i, ok := index[cur]
		if !ok {
			return cur
		}
		for j := range step {
			if visited[j] == cur {
				return ""
			}
		}
		visited[step] = cur
		cur = groups[i].Now
		if cur == "" {
			return ""
		}
	}
	return ""
}

func isDeadEndNode(nodes map[string]model.ProxyNode, node string) bool {
	kind := node
	if n, ok := nodes[node]; ok && n.Type != "" {
		kind = n.Type
	}
	for _, k := range [...]string{kind, node} {
		switch strings.ToLower(strings.ReplaceAll(k, "-", "")) {
		case "direct", "reject", "rejectdrop", "pass", "compatible", "block", "dns":
			return true
		}
	}
	return false
}

func groupHasTestableMember(g model.ProxyGroup, index map[string]int, groups []model.ProxyGroup, nodes map[string]model.ProxyNode) bool {
	return len(collectGroupLeafNodes(g, index, groups, nodes, 1)) > 0
}

func groupHasUntestedMember(g model.ProxyGroup, index map[string]int, groups []model.ProxyGroup, nodes map[string]model.ProxyNode) bool {
	leaves := collectGroupLeafNodes(g, index, groups, nodes, 0)
	for _, leaf := range leaves {
		n, ok := nodes[leaf]
		if !ok || n.Delay < 0 {
			return true
		}
	}
	return false
}

func collectGroupLeafNodes(g model.ProxyGroup, index map[string]int, groups []model.ProxyGroup, nodes map[string]model.ProxyNode, limit int) []string {
	var out []string
	seenNodes := make(map[string]bool)
	seenGroups := make(map[string]bool)

	var walk func(name string, depth int)
	walk = func(name string, depth int) {
		if depth > 8 || name == "" || (limit > 0 && len(out) >= limit) {
			return
		}
		if isDeadEndNode(nodes, name) {
			return
		}
		if idx, isGroup := index[name]; isGroup {
			if seenGroups[name] {
				return
			}
			seenGroups[name] = true
			grp := groups[idx]
			if grp.Now != "" {
				walk(grp.Now, depth+1)
			}
			for _, m := range grp.All {
				walk(m, depth+1)
				if limit > 0 && len(out) >= limit {
					return
				}
			}
			return
		}
		if !seenNodes[name] {
			seenNodes[name] = true
			out = append(out, name)
		}
	}

	seenGroups[g.Name] = true
	if g.Now != "" {
		walk(g.Now, 1)
	}
	for _, m := range g.All {
		walk(m, 1)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func cloneProxyGroups(groups []model.ProxyGroup) []model.ProxyGroup {
	out := make([]model.ProxyGroup, len(groups))
	for i, g := range groups {
		g.All = slices.Clone(g.All)
		out[i] = g
	}
	return out
}

func cloneProxyNodes(nodes map[string]model.ProxyNode) map[string]model.ProxyNode {
	out := make(map[string]model.ProxyNode, len(nodes))
	for k, v := range nodes {
		out[k] = v
	}
	return out
}
