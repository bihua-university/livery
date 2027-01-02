package app

import (
	"context"
	"errors"
	"net"
	"net/url"
	"time"

	"github.com/bihua-university/livery/internal/asn"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/locate"
	"github.com/bihua-university/livery/internal/model"
)

const (
	// exitMeasureTTL is how long a node's measured exit is trusted while the core runs.
	exitMeasureTTL = 24 * time.Hour
	// exitMeasureBackoff is how long a node that could not be measured waits before the map
	// tries it again by itself.
	exitMeasureBackoff = 10 * time.Minute
	// exitMeasureTimeout bounds one measurement: pointing the probe group, then the trace.
	exitMeasureTimeout = 12 * time.Second
)

// ExitSource says how an exit's place is known.
type ExitSource uint8

const (
	// ExitUnknown: neither measured nor told by the node's name.
	ExitUnknown ExitSource = iota
	// ExitByName: inferred from the node's name, which may not be where it exits.
	ExitByName
	// ExitMeasured: where a request through the node came out.
	ExitMeasured
)

// exitMeasure is what measuring a node found while the core ran.
type exitMeasure struct {
	at     time.Time // when it was measured, or tried
	failed bool      // the last try found nothing
	trace  locate.Trace
	place  geo.Place // where the trace says, when the map knows its country
	net    asn.Network
}

func (m exitMeasure) placed() bool { return m.place.Country != "" }

// exitMeasureState is the App's share of measuring exits: what was found this core run, and
// what is on its way.
type exitMeasureState struct {
	exitSelect     func(ctx context.Context, node string) error // points the probe group at a node
	exitGroupAPI   exitGroupController                          // nil uses a.APIClient()
	exitNet        *asn.DB
	exitMeasured   map[string]exitMeasure // by node, since the core started
	exitLocating   map[string]bool        // nodes waiting for, or in, a measurement
	exitProbing    bool
	exitSelfQueued bool // this device is among what exitProbing measures
	exitProbeReady bool // the running core has the probe group, as /proxies last said
	exitMeasureRev uint64
	// exitMeasureRun counts the core runs measured in: the answers of an earlier one are dropped.
	exitMeasureRun  uint64
	exitMeasureStop context.CancelFunc

	exitAutoSelecting bool
	exitAutoGen       uint64
	exitAutoGroups    map[string]bool            // groups currently being delay-tested / auto-selected
	exitAutoTried     map[string]exitAutoAttempt // by group name, since the core started
	exitAutoStop      context.CancelFunc

	// ASNMissing says exits were measured with no ASN database to name their networks, which
	// DownloadASNDatabase fetches when the user asks; DownloadingASN while it does.
	ASNMissing     bool
	DownloadingASN bool
}

// selectExitProbe points the running core's probe group at node.
func (a *App) selectExitProbe(ctx context.Context, node string) error {
	return a.APIClient().SelectProxy(ctx, model.ExitProbeGroup, node)
}

// exitProbeEntry returns the running core's probe entry, as a proxy URL with its login, or nil
// when exits cannot be measured: no core, a core without the probe group, or a controller on
// another machine, whose loopback is not this one's.
func (a *App) exitProbeEntry() *url.URL {
	if disableLocating || a.CoreInfo.Status != model.CoreRunning || !a.exitProbeReady || a.shuttingDown.Load() {
		return nil
	}
	if host := a.PM.Settings().ClashAPIHost; host != "" && host != "localhost" {
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return nil
		}
	}
	probe := a.PM.ExitProbe()
	if probe.Port <= 0 {
		return nil
	}
	return probe.URL()
}

// measureExits measures, one at a time and off the UI thread, where the exits a shown map draws
// really come out: those not measured since the core started, or longer ago than
// exitMeasureTTL, and not tried in vain within exitMeasureBackoff. This device comes first when
// its place is due (selfDue). force measures this device and every exit now. Nothing is
// measured while no map shows.
func (a *App) measureExits(force bool) {
	if a.exitProbing || a.exitAutoSelecting || !a.exitProbeReady || (!a.exitMapShown && !a.overviewMapShown) {
		return
	}
	now := time.Now()
	var queue []string
	if a.selfDue(force, now) {
		queue = append(queue, model.ExitProbeDirect)
	}
	for _, r := range a.ExitRoutes() {
		m, ok := a.exitMeasured[r.Node]
		switch {
		case force || !ok:
		case m.failed && now.Sub(m.at) >= exitMeasureBackoff:
		case !m.failed && now.Sub(m.at) >= exitMeasureTTL:
		default:
			continue
		}
		queue = append(queue, r.Node)
	}
	if len(queue) == 0 {
		return
	}
	entry := a.exitProbeEntry()
	if entry == nil {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.exitProbing, a.exitMeasureStop = true, cancel
	if a.exitLocating == nil {
		a.exitLocating = make(map[string]bool)
	}
	for _, node := range queue {
		if node == model.ExitProbeDirect {
			a.SelfLocating, a.exitSelfQueued, a.selfTriedAt = true, true, now
		} else {
			a.exitLocating[node] = true
		}
	}
	a.exitMeasureRev++

	pick, loc, nets, run := a.exitSelect, a.selfLoc, a.exitNet, a.exitMeasureRun
	go func() {
		defer cancel()
		defer nets.Close() // mapped only while a batch looks addresses up
		addressed := false // an exit's address was found, for its network to be looked up
		for _, node := range queue {
			m, err := measureExit(ctx, pick, loc, nets, entry, node)
			if ctx.Err() != nil {
				return // the core stopped or started again (forgetExitMeasures)
			}
			if node == model.ExitProbeDirect {
				if err == nil {
					loc.Remember(m.trace) // it writes the cache file: not on the UI thread
				}
			} else {
				addressed = addressed || m.trace.IP != ""
			}
			a.UpdateUI(func() {
				if run == a.exitMeasureRun {
					a.recordMeasure(node, m, err, force)
				}
			})
		}
		asnMissing := addressed && !nets.Available()
		a.UpdateUI(func() {
			if run != a.exitMeasureRun {
				return
			}
			if addressed {
				a.ASNMissing = asnMissing
			}
			a.stopMeasuring()
			a.ensureExitRoutes(false) // exits that appeared meanwhile
		})
	}()
}

// selfDue reports whether this device's place is to be located: never while it is being
// located; at once when forced; else when unknown or a day old, and not within
// selfLocateBackoff of an attempt.
func (a *App) selfDue(force bool, now time.Time) bool {
	switch {
	case a.SelfLocating:
		return false
	case force:
		return true
	case a.SelfKnown && now.Sub(a.selfAt) < selfLocationTTL:
		return false
	}
	return a.selfTriedAt.IsZero() || now.Sub(a.selfTriedAt) >= selfLocateBackoff
}

// measureExit points the probe group at node and asks where a request through the probe entry
// comes out, then which network that address belongs to.
func measureExit(ctx context.Context, pick func(context.Context, string) error, loc selfLocator, nets *asn.DB, entry *url.URL, node string) (exitMeasure, error) {
	ctx, cancel := context.WithTimeout(ctx, exitMeasureTimeout)
	defer cancel()
	m := exitMeasure{at: time.Now()}
	if err := pick(ctx, node); err != nil {
		return m, err
	}
	trace, err := loc.Through(ctx, entry)
	if err != nil {
		return m, err
	}
	m.trace = trace
	m.place, _ = trace.Place()
	if node != model.ExitProbeDirect && trace.IP != "" {
		m.net, _ = nets.Lookup(trace.IP)
		nets.Close()
	}
	return m, nil
}

// recordMeasure keeps what measuring node found, on the UI thread.
func (a *App) recordMeasure(node string, m exitMeasure, err error, force bool) {
	a.exitMeasureRev++
	if node == model.ExitProbeDirect {
		a.SelfLocating, a.exitSelfQueued = false, false
		switch {
		case err == nil && m.placed():
			a.SelfPlace, a.SelfKnown, a.selfAt = m.place, true, time.Now()
		case err != nil && force:
			a.notifySelfUnlocated(err)
		case force:
			a.notifySelfUnlocated(errors.New("no known country in the trace"))
		}
		return
	}
	delete(a.exitLocating, node)
	m.failed = err != nil
	if a.exitMeasured == nil {
		a.exitMeasured = make(map[string]exitMeasure)
	}
	a.exitMeasured[node] = m
}

// stopMeasuring ends the batch being measured, if any: nothing is being located any more.
func (a *App) stopMeasuring() {
	if a.exitMeasureStop != nil {
		a.exitMeasureStop()
	}
	a.exitProbing, a.exitMeasureStop = false, nil
	clear(a.exitLocating)
	if a.exitSelfQueued {
		a.SelfLocating, a.exitSelfQueued = false, false
	}
	a.exitMeasureRev++
}

// forgetExitMeasures drops what was measured through the core: once it stops, starts again or
// reloads its config, the same names may lead elsewhere, and whether it has the probe group is
// for /proxies to say again.
func (a *App) forgetExitMeasures() {
	a.stopMeasuring()
	a.stopAutoSelecting()
	a.exitMeasureRun++
	a.exitMeasured = nil
	a.exitAutoTried = nil
	a.exitProbeReady = false
}

// notifySelfUnlocated says why locating this device, which the user asked for, failed.
func (a *App) notifySelfUnlocated(err error) {
	if !a.shuttingDown.Load() {
		a.Notify(a.Tr("本机定位失败: ", "Could not locate this device: ") + err.Error())
	}
}

// Locating reports whether this device or an exit is being located or auto-selected.
func (a *App) Locating() bool { return a.SelfLocating || a.exitProbing || a.exitAutoSelecting }

// DownloadASNDatabase downloads the ASN database, when the user asks: Livery fetches no geodata
// unasked. It goes into the GeoData directory, through the proxy while the core runs, and the
// exits measured so far are then given their networks without measuring them again.
func (a *App) DownloadASNDatabase() {
	if a.DownloadingASN || a.shuttingDown.Load() {
		return
	}
	settings, dataDir := a.PM.Settings(), a.PM.DataDir()
	settings.MixedPort = a.activeEffectiveMixedPort(settings)
	running := a.CoreInfo.Status == model.CoreRunning
	addresses := make(map[string]string, len(a.exitMeasured)) // node to the address it exits from
	for node, m := range a.exitMeasured {
		if m.trace.IP != "" {
			addresses[node] = m.trace.IP
		}
	}
	nets, run := a.exitNet, a.exitMeasureRun
	a.DownloadingASN = true
	go func() {
		if nets != nil {
			nets.Close()
		}
		_, err := core.DownloadASNDatabase(context.Background(), settings, dataDir, running)
		named := make(map[string]asn.Network, len(addresses))
		if err == nil {
			for node, ip := range addresses {
				if n, ok := nets.Lookup(ip); ok {
					named[node] = n
				}
			}
			nets.Close()
		}
		files := core.InspectGeoFiles(settings, dataDir)
		a.UpdateUI(func() {
			a.DownloadingASN = false
			a.GeoFiles = files
			if err != nil {
				a.LogApp("error", "ASN database download failed: "+err.Error())
				a.Notify(a.Tr("ASN 数据库下载失败: ", "ASN database download failed: ") + err.Error())
				return
			}
			a.ASNMissing = false
			if run == a.exitMeasureRun {
				for node, n := range named {
					m := a.exitMeasured[node]
					m.net = n
					a.exitMeasured[node] = m
				}
			}
			a.exitMeasureRev++
			a.Notify(a.Tr("ASN 数据库已下载，出口将显示所属网络", "ASN database downloaded: exits now show their networks"))
		})
	}()
}

// placeExit sets where r is: where its node was measured to come out this core run, else where
// its name says.
func (a *App) placeExit(r *ExitRoute) {
	r.Locating = a.exitLocating[r.Node]
	if !r.Locating && len(a.exitAutoGroups) > 0 {
		for _, g := range r.Groups {
			if a.exitAutoGroups[g] {
				r.Locating = true
				break
			}
		}
	}
	m, ok := a.exitMeasured[r.Node]
	if !ok {
		return
	}
	r.MeasureFailed = m.failed
	r.IP, r.ASN, r.Org = m.trace.IP, m.net.Number, m.net.Org
	if m.placed() {
		r.Place, r.Source = m.place, ExitMeasured
	}
}
