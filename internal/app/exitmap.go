package app

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/locate"
	"github.com/bihua-university/livery/internal/model"
)

const (
	// selfLocationTTL is how long a measured place of this device is trusted before asking again.
	selfLocationTTL = 24 * time.Hour
	// selfLocateBackoff is how long a failed attempt waits before the map tries again by itself.
	selfLocateBackoff = 5 * time.Minute
	// maxExitRoutes caps the arcs the map draws, beyond which it would read as a tangle.
	maxExitRoutes = 12
	// minExitSample is the shortest stretch between connection snapshots worth a rate.
	minExitSample = 250 * time.Millisecond
	// exitFlowHold is how many snapshots an exit keeps flowing for after bytes last moved.
	exitFlowHold = 2
)

// ExitRoute is one node that traffic leaves through now, as the exit map draws it: an arc from
// this device to where the node is.
type ExitRoute struct {
	// Key stays with the route when its group switches to another node, so that its arc slides
	// to the new place: the first group that leads to the node, or the node itself when only
	// traffic reveals it.
	Key  string
	Node string
	// Groups are the proxy groups that lead to the node now, in display order.
	Groups []string
	// Place is where the node exits, unless Source is ExitUnknown: where a request through it
	// came out (ExitMeasured), else where its name says (ExitByName). Named is where the name
	// says, if anywhere. Locating says a measurement is on its way, and MeasureFailed that the
	// last one found nothing.
	Place         geo.Place
	Source        ExitSource
	Named         geo.Place
	Locating      bool
	MeasureFailed bool
	// IP is the address the node was measured to exit from, and ASN and Org the network it
	// belongs to, when the core's geodata knows.
	IP  string
	ASN uint32
	Org string
	// Rate is the bytes a second that passed through the node between the last two connection
	// snapshots, Share its part of all proxied traffic (0 to 1), and Conns its open connections.
	Rate  int64
	Share float64
	Conns int
	// Flowing says bytes moved through the node in one of the last exitFlowHold snapshots: an
	// open connection carrying nothing does not flow, and a pause between bursts is bridged.
	Flowing bool
}

// Located reports whether the map knows where the node exits, measured or by its name.
func (r ExitRoute) Located() bool { return r.Source != ExitUnknown }

// Equal reports whether r and other carry the same route state.
func (r ExitRoute) Equal(other ExitRoute) bool {
	return r.Key == other.Key &&
		r.Node == other.Node &&
		r.Place == other.Place &&
		r.Source == other.Source &&
		r.Named == other.Named &&
		r.Locating == other.Locating &&
		r.MeasureFailed == other.MeasureFailed &&
		r.IP == other.IP &&
		r.ASN == other.ASN &&
		r.Org == other.Org &&
		r.Rate == other.Rate &&
		r.Share == other.Share &&
		r.Conns == other.Conns &&
		r.Flowing == other.Flowing &&
		slices.Equal(r.Groups, other.Groups)
}

// Mismatch reports whether the node was measured to exit in another country than its name says.
func (r ExitRoute) Mismatch() bool {
	return r.Source == ExitMeasured && r.Named.Country != "" && r.Named.Country != r.Place.Country
}

// GlideTime is how long a Glide takes to reach a new target.
const GlideTime = 650 * time.Millisecond

// Glide is a value on its way to a target. Whoever paints it asks where it is at the frame's
// time, so that it eases in frames that only paint again: the view is not built anew for it.
type Glide struct {
	From, To float32
	Start    time.Time
	set      bool
}

// Go heads for a new target from wherever the value is at now. The first target is where it
// starts, and the target it already has changes nothing.
func (g *Glide) Go(to float32, now time.Time) {
	switch {
	case !g.set:
		g.Set(to)
	case to != g.To:
		g.From, g.To, g.Start = g.At(now), to, now
	}
}

// Set puts the value on to at once.
func (g *Glide) Set(to float32) { *g = Glide{From: to, To: to, set: true} }

// At returns the value at now: it sets off and arrives gently.
func (g Glide) At(now time.Time) float32 {
	if g.From == g.To {
		return g.To
	}
	t := float32(now.Sub(g.Start)) / float32(GlideTime)
	switch {
	case t <= 0:
		return g.From
	case t >= 1:
		return g.To
	}
	return g.From + (g.To-g.From)*t*t*(3-2*t)
}

// Moving reports whether the value is still on its way at now.
func (g Glide) Moving(now time.Time) bool {
	return g.From != g.To && now.Sub(g.Start) < GlideTime
}

// ExitArcMotion is where an exit's arc ends and how it is drawn, on their way to where the
// route puts them: the end slides to a new place as its group switches node, the weight
// follows the traffic, and the dots along it fade in as bytes start to move.
type ExitArcMotion struct {
	Lat, Lon, Width, Glow, Flow Glide
	drawn                       bool
}

// ExitMapView is the state of the interactive exit map between frames.
type ExitMapView struct {
	// Camera is how far the user has panned and zoomed away from Content, the window around
	// this device and the exits before it is shaped for the canvas that draws it.
	Camera  geo.Camera
	Content geo.Viewport
	// Canvas is the map's element, whose box input is measured against.
	Canvas ui.Element
	// Moved says the pointer moved Camera since the last frame: the map follows at once
	// instead of easing.
	Moved bool
	// Pressed says the pointer is down on the map, last seen at PressX, PressY, and Dragging
	// that it has moved far enough since to pan.
	Pressed, Dragging bool
	PressX, PressY    float32

	// Window is Content, and Zoom, DLon and DLat are Camera, as the map shows them on the way
	// there; Lit goes from 0 to 1 as the core starts.
	Window           [4]Glide // west, east, south, north
	Zoom, DLon, DLat Glide
	Lit              Glide
	arcs             map[string]*ExitArcMotion

	// ArcPoints and LandDots are reused from frame to frame, to trace arcs and to set a row of
	// the land's dots without allocating.
	ArcPoints [][2]float32
	LandDots  []ui.Glyph
}

// Arc returns the motion of the arc of the route keyed key, kept from frame to frame.
func (m *ExitMapView) Arc(key string) *ExitArcMotion {
	arc := m.arcs[key]
	if arc == nil {
		if m.arcs == nil {
			m.arcs = make(map[string]*ExitArcMotion)
		}
		arc = &ExitArcMotion{}
		m.arcs[key] = arc
	}
	arc.drawn = true
	return arc
}

// Sweep forgets the motion of the arcs not asked for (Arc) since the last Sweep: their routes
// are gone.
func (m *ExitMapView) Sweep() {
	for key, arc := range m.arcs {
		if !arc.drawn {
			delete(m.arcs, key)
		}
		arc.drawn = false
	}
}

var disableLocating bool // Set only by the E2E automation build: it asks the network nothing.

// selfLocator finds where this device connects from, and where a request through a proxy comes
// out; locate.Locator in the app.
type selfLocator interface {
	Last() (geo.Place, time.Time, bool)
	Probe(ctx context.Context) (geo.Place, error)
	Through(ctx context.Context, proxy *url.URL) (locate.Trace, error)
	Remember(t locate.Trace) (geo.Place, bool)
}

// exitFlow is what the connections through one node carried between two snapshots.
type exitFlow struct {
	bytes int64
	rate  int64
	conns int
	quiet int    // snapshots since bytes last moved through it
	via   string // the outermost group of a connection through it
}

// exitMapState is the App's share of the exit map: where this device is, and where traffic leaves.
type exitMapState struct {
	Map ExitMapView
	exitMeasureState

	// SelfPlace is where this device connects from, when SelfKnown; SelfLocating while that is
	// being measured.
	SelfPlace    geo.Place
	SelfKnown    bool
	SelfLocating bool
	selfLoc      selfLocator
	selfAt       time.Time // when SelfPlace was measured
	selfTriedAt  time.Time
	selfRecalled bool // the remembered place was read, or is being
	// exitMapShown and overviewMapShown say whether the Map page's map, and the Overview's small
	// one, show (SetExitMapVisible).
	exitMapShown, overviewMapShown bool

	exitRoutes    []ExitRoute
	exitShape     uint64 // what the routes were built from (exitSignature)
	exitShapeOK   bool
	exitFilled    uint64              // the exitRev the routes' traffic was taken at
	exitIndex     map[string]int      // reused by buildExitRoutes: group name to its index
	exitByNode    map[string]int      // reused by buildExitRoutes: node to its route
	exitFlows     map[string]exitFlow // by node
	exitFlowNodes uint64              // which nodes exitFlows holds, hashed whatever their order
	exitSeen      map[string]int64    // bytes each open connection had carried at the last snapshot
	exitSeenSpare map[string]int64
	exitSeenAt    time.Time
	exitRev       uint64
}

// ExitRoutes returns the nodes traffic leaves through in the current proxy mode: what each
// proxy group resolves to, DIRECT and REJECT aside, then any other node that open connections
// pass through, as a load-balancing group's. Nodes several groups share appear once. The slice
// is valid until the next call. It is rebuilt only when the groups, the mode or the set of nodes
// carrying connections change; traffic shifting between the same exits updates their numbers
// in place, and a call with nothing changed costs a hash of the groups.
func (a *App) ExitRoutes() []ExitRoute {
	if shape := a.exitSignature(); !a.exitShapeOK || shape != a.exitShape {
		a.exitShape, a.exitShapeOK = shape, true
		a.exitRoutes = a.buildExitRoutes(a.exitRoutes[:0])
		a.exitFilled = a.exitRev - 1
	}
	if a.exitFilled != a.exitRev {
		a.exitFilled = a.exitRev
		a.fillExitTraffic(a.exitRoutes)
	}
	return a.exitRoutes
}

const fnvOffset, fnvPrime = 14695981039346656037, 1099511628211

// hashString mixes s into the FNV-1a hash h.
func hashString(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * fnvPrime
	}
	return (h ^ 0xff) * fnvPrime
}

// exitSignature hashes what the routes are built from, without allocating: traffic counts only
// by which nodes carry it.
func (a *App) exitSignature() uint64 {
	h := hashString(fnvOffset, string(a.CoreInfo.Status))
	h = hashString(h, string(a.SettingsData.ProxyMode))
	h = (h ^ a.exitFlowNodes) * fnvPrime
	h = (h ^ a.exitMeasureRev) * fnvPrime
	h = (h ^ uint64(len(a.Nodes))) * fnvPrime
	for i := range a.Groups {
		h = hashString(h, a.Groups[i].Name)
		h = hashString(h, a.Groups[i].Now)
	}
	return h
}

func (a *App) buildExitRoutes(routes []ExitRoute) []ExitRoute {
	if a.CoreInfo.Status != model.CoreRunning || a.SettingsData.ProxyMode == model.ModeDirect {
		return routes
	}
	if a.exitIndex == nil {
		a.exitIndex, a.exitByNode = make(map[string]int, len(a.Groups)), make(map[string]int)
	}
	index, byNode := a.exitIndex, a.exitByNode
	clear(index)
	clear(byNode)
	hasGlobal := false
	for i, g := range a.Groups {
		index[g.Name] = i
		hasGlobal = hasGlobal || strings.EqualFold(g.Name, "GLOBAL")
	}
	globalOnly := a.SettingsData.ProxyMode == model.ModeGlobal && hasGlobal

	for _, g := range a.Groups {
		if strings.EqualFold(g.Name, "GLOBAL") != globalOnly {
			continue
		}
		node := a.exitLeaf(index, g.Name)
		if node == "" || a.isDeadEnd(node) {
			continue
		}
		if i, ok := byNode[node]; ok {
			routes[i].Groups = append(routes[i].Groups, g.Name)
			continue
		}
		byNode[node] = len(routes)
		routes = append(routes, a.exitRoute(g.Name, node, []string{g.Name}))
	}

	// Nodes that only traffic reveals, in a steady order.
	var extra []string
	for node, f := range a.exitFlows {
		if _, ok := byNode[node]; !ok && f.conns > 0 && !a.isDeadEnd(node) {
			extra = append(extra, node)
		}
	}
	slices.Sort(extra)
	for _, node := range extra {
		var groups []string
		if via := a.exitFlows[node].via; via != "" && via != node {
			groups = []string{via}
		}
		routes = append(routes, a.exitRoute("node:"+node, node, groups))
	}
	if len(routes) > maxExitRoutes {
		routes = routes[:maxExitRoutes]
	}
	return routes
}

// fillExitTraffic gives the routes what the last snapshot says each node carries.
func (a *App) fillExitTraffic(routes []ExitRoute) {
	var total int64
	for i := range routes {
		f := a.exitFlows[routes[i].Node]
		routes[i].Rate, routes[i].Conns, routes[i].Share = f.rate, f.conns, 0
		routes[i].Flowing = f.conns > 0 && f.quiet < exitFlowHold
		total += f.rate
	}
	if total > 0 {
		for i := range routes {
			routes[i].Share = float64(routes[i].Rate) / float64(total)
		}
	}
}

func (a *App) exitRoute(key, node string, groups []string) ExitRoute {
	r := ExitRoute{Key: key, Node: node, Groups: groups}
	if place, ok := geo.Infer(node); ok {
		r.Place, r.Named, r.Source = place, place, ExitByName
	}
	a.placeExit(&r)
	return r
}

// exitLeaf follows a group's selection through nested groups to the node it uses now, "" when
// one of them has selected nothing.
func (a *App) exitLeaf(index map[string]int, name string) string {
	for range 8 {
		i, ok := index[name]
		if !ok {
			return name
		}
		if name = a.Groups[i].Now; name == "" {
			return ""
		}
	}
	return ""
}

// isDeadEnd reports whether a node sends traffic nowhere a map could show: straight out, or to
// nothing.
func (a *App) isDeadEnd(node string) bool {
	return isDeadEndNode(a.Nodes, node)
}

// ObserveExitTraffic takes a snapshot of the open connections and works out what passed through
// each node since the last one. A connection's first chain entry is the node it leaves by.
func (a *App) ObserveExitTraffic(conns []model.Connection, now time.Time) {
	first := a.exitSeenAt.IsZero()
	elapsed := now.Sub(a.exitSeenAt)
	if !first && elapsed < minExitSample {
		return
	}
	if a.exitFlows == nil {
		a.exitFlows = make(map[string]exitFlow)
	}
	for node, f := range a.exitFlows {
		f.bytes, f.conns = 0, 0
		a.exitFlows[node] = f
	}
	seen := a.exitSeenSpare
	if seen == nil {
		seen = make(map[string]int64, len(conns))
	}
	for _, c := range conns {
		if len(c.Chains) == 0 {
			continue
		}
		total := c.Upload + c.Download
		seen[c.ID] = total
		f, known := a.exitFlows[c.Chains[0]]
		if !known {
			f.quiet = exitFlowHold // nothing has moved through it yet
		}
		f.conns++
		f.via = c.Chains[len(c.Chains)-1]
		// A connection not seen before opened since the last snapshot: all it carried counts,
		// except in the first snapshot, where nothing says when.
		if before, ok := a.exitSeen[c.ID]; ok {
			total -= before
		} else if first {
			total = 0
		}
		f.bytes += max(total, 0)
		a.exitFlows[c.Chains[0]] = f
	}
	a.exitFlowNodes = 0
	for node, f := range a.exitFlows {
		if f.conns == 0 {
			delete(a.exitFlows, node)
			continue
		}
		a.exitFlowNodes ^= hashString(fnvOffset, node)
		f.rate = 0
		if !first {
			f.rate = int64(float64(f.bytes) / elapsed.Seconds())
		}
		if f.bytes > 0 {
			f.quiet = 0
		} else if f.quiet < exitFlowHold {
			f.quiet++
		}
		a.exitFlows[node] = f
	}
	if a.exitSeen != nil {
		clear(a.exitSeen)
	}
	a.exitSeen, a.exitSeenSpare = seen, a.exitSeen
	a.exitSeenAt = now
	a.exitRev++
}

// observeExitTrafficIfShown is ObserveExitTraffic while a map shows; while none does nothing
// reads it, and the next snapshot a map sees starts afresh.
func (a *App) observeExitTrafficIfShown(conns []model.Connection, now time.Time) {
	if a.exitMapShown || a.overviewMapShown {
		a.ObserveExitTraffic(conns, now)
	} else {
		a.exitSeenAt = time.Time{}
	}
}

// releaseExitMap drops what the exit map derived from the core and the index it places nodes
// with, as other views drop theirs when the window hides; where this device is stays known.
func (a *App) releaseExitMap() {
	a.stopAutoSelecting()
	a.exitRoutes, a.exitShapeOK = nil, false
	a.exitIndex, a.exitByNode = nil, nil
	a.exitFlows, a.exitFlowNodes = nil, 0
	a.exitSeen, a.exitSeenSpare = nil, nil
	a.exitSeenAt = time.Time{}
	a.exitRev++
	a.Map.ArcPoints, a.Map.LandDots, a.Map.arcs = nil, nil, nil
	a.Map.Canvas = ui.Element{}
	geo.Forget()
	a.exitNet.Close()
	a.Map.Pressed, a.Map.Dragging, a.Map.Moved = false, false, false
}

// SetExitMapVisible tracks which exit maps show: the Map page's, and the Overview's small one.
// A map appearing has its exits measured (measureExits). Without the core to measure through,
// only the page asks the network where this device is; the overview's map makes do with what
// is remembered (recallSelf).
func (a *App) SetExitMapVisible(page, overview bool) {
	pageAppears := page && !a.exitMapShown
	appears := pageAppears || (overview && !a.overviewMapShown)
	a.exitMapShown, a.overviewMapShown = page, overview
	if appears {
		a.ensureExitRoutes(false)
	}
	if pageAppears {
		a.LocateSelf(false)
	}
}

// recallSelf places this device from the answer the last probe left on disk, however old, off
// the UI thread and without asking the network. It reads once a run.
func (a *App) recallSelf() {
	if a.SelfKnown || a.SelfLocating || a.selfRecalled || a.selfLoc == nil || a.shuttingDown.Load() {
		return
	}
	a.selfRecalled = true
	loc := a.selfLoc
	go func() {
		place, at, known := loc.Last()
		if !known {
			return
		}
		a.UpdateUI(func() {
			if !a.SelfKnown {
				a.SelfPlace, a.SelfKnown, a.selfAt = place, true, at
			}
		})
	}()
}

// LocateSelf places this device for the exit map, off the UI thread: from the answer remembered
// within the day, else by asking anew. force asks anew now and reports a failure; without it a
// failed attempt is retried no sooner than selfLocateBackoff. While the core has the probe
// group, the request leaves by the core's own direct way out, and force measures every exit
// again with it (measureExits). Without it the request goes out directly, which while TUN
// carries this device's own traffic would find the proxy's exit: so none is made then, and what
// was remembered, however old, stands.
func (a *App) LocateSelf(force bool) {
	if a.SelfLocating || a.shuttingDown.Load() || a.selfLoc == nil || disableLocating {
		return
	}
	if a.exitProbeEntry() != nil {
		if force {
			a.ensureExitRoutes(true)
		}
		return
	}
	if force {
		a.autoSelectExitGroups(true)
	}
	tunneled := a.SettingsData.TUNEnabled && a.CoreInfo.Status == model.CoreRunning
	if force && tunneled {
		a.Notify(a.Tr("TUN 模式下本机流量也经过代理，无法定位本机，请先关闭 TUN。", "TUN mode routes this device's own traffic through the proxy. Turn it off to locate this device."))
		return
	}
	if !a.selfDue(force, time.Now()) {
		return
	}
	a.selfTriedAt = time.Now()
	a.SelfLocating = true
	loc := a.selfLoc
	go func() {
		place, at, known := loc.Last()
		var err error
		if !tunneled && (force || !known || time.Since(at) >= selfLocationTTL) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			var probed geo.Place
			if probed, err = loc.Probe(ctx); err == nil {
				place, at, known = probed, time.Now(), true
			}
			cancel()
		}
		a.UpdateUI(func() {
			a.SelfLocating = false
			if known {
				a.SelfPlace, a.SelfKnown, a.selfAt = place, true, at
			}
			if err != nil && force {
				a.notifySelfUnlocated(err)
			}
		})
	}()
}
