package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/bihua-university/livery/internal/applog"
	"github.com/bihua-university/livery/internal/asn"
	"github.com/bihua-university/livery/internal/clashapi"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/diagnostics"
	"github.com/bihua-university/livery/internal/locate"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/sysproxy"
)

const (
	PageOverview    = "overview"
	PageProxies     = "proxies"
	PageMap         = "map"
	PageProfiles    = "profiles"
	PageConnections = "connections"
	PageRules       = "rules"
	PageLogs        = "logs"
	PageSettings    = "settings"
)

const (
	maxTrafficSamples = 60
	maxVisibleLogs    = 300
	maxClosedConns    = 50
)

// App holds application state and orchestrates core, profile, proxy, and telemetry operations.
type App struct {
	PM       *profile.Manager
	CM       *core.Manager
	LogStore *applog.Store

	win           atomic.Pointer[mygo.Window]
	onTrayRefresh func()

	Page         string
	PrevPage     string
	SettingsData model.AppSettings
	CoreInfo     model.CoreInfo
	Profiles     []model.Profile

	// Live telemetry
	TrafficHistory []model.TrafficSample
	CurrentUp      int64
	CurrentDown    int64
	PeakUp         int64
	PeakDown       int64
	TotalUp        int64
	TotalDown      int64
	MemoryBytes    int64
	AppMemoryBytes int64
	CoreStartedAt  time.Time
	LocalIP        string
	ChartPtsDown   [][2]float32
	ChartPtsUp     [][2]float32
	ChartSlopes    []float32

	exitMapState

	ShowQualityModal bool
	QualityReport    diagnostics.Report
	qualityChecker   *diagnostics.Checker
	qualityCancel    context.CancelFunc

	Groups          []model.ProxyGroup
	Nodes           map[string]model.ProxyNode
	SelectedGroup   string
	ExpandedGroups  map[string]bool
	ProxySearch     string
	ProxySort       int // 0=Default, 1=Latency, 2=Name
	ProxiesScrolled *ui.ScrollState

	// Connections state
	Conns          []model.Connection
	ClosedConns    []model.Connection
	ConnFilterTab  int // 0=Active, 1=Closed
	ConnSearch     string
	ConnPaused     bool
	ConnSort       ui.SortOrder
	connRevision   uint64
	connView       connectionView
	SelectedConnID string
	ShowConnModal  bool
	seenConnByID   map[string]model.Connection
	connActiveSet  map[string]struct{}
	connUsage      map[string]connUsage // what each connection had carried by connUsageAt
	connUsageAt    time.Time

	// Rules state (lazily loaded asynchronously only while Page == PageRules; released on navigate away or hide)
	Rules            []model.RuleEntry
	RuleSearch       string
	RulesLoading     bool
	hasLoadedRules   bool
	rulesCoreSynced  bool
	rulesSyncRetryAt time.Time
	rulesLoadGen     uint64
	ShowRuleModal    bool
	DraftRuleType    string
	DraftRulePat     string
	DraftRuleOut     string
	DraftRulePrep    bool

	// Logs state (disk-backed via LogStore; loaded asynchronously only while Page == PageLogs)
	Logs             []model.LogEntry
	LogLevelIdx      int // 0=All, 1=Info, 2=Warn, 3=Error, 4=Debug
	LogSearch        string
	LogPaused        bool
	logPaused        atomic.Bool
	LogAutoScroll    bool
	LogsLoading      bool
	loadedLogRev     uint64
	loadedLogLevel   int
	loadedLogSearch  string
	pendingLogRev    uint64
	pendingLogLevel  int
	pendingLogSearch string
	hasLoadedLogs    bool
	logsLoadGen      uint64

	// Profiles UI & Modals
	pendingClashImports map[string]bool
	SavingDNSMode       bool
	SavingPreference    bool
	ApplyingInbound     bool
	FlushingDNS         bool
	networkChanged      atomic.Bool
	ShowImportModal     bool
	ImportURL           string
	ImportName          string
	ImportUA            string
	ImportUseProxy      bool
	Importing           bool
	ShowNewProfileModal bool
	NewProfileName      string

	EditingProfileID    string
	EditorKind          EditorKind
	ShowEditorModal     bool
	EditorTitle         string
	EditorReadOnly      bool
	EditorScriptEnabled bool
	EditorState         *editor.State
	EditorError         string
	SavingEditor        bool
	SavingScript        bool

	ShowMetaModal   bool
	MetaDraft       model.Profile
	ShowDeleteAlert bool
	DeleteTargetID  string

	// Core installer & service status
	InstallingCore bool
	InstallStatus  string
	CoreStarting   bool
	CoreRestarting bool
	ServiceInfo    model.ServiceInfo
	ServiceBusy    bool

	// GeoIP / GeoSite database status
	UpdatingGeo bool
	GeoStatus   string
	GeoFiles    []model.GeoFileStatus

	downloadMu    sync.Mutex
	installCancel context.CancelFunc
	installGen    uint64
	geoCancel     context.CancelFunc
	geoGen        uint64

	// App OTA update state (wired in main.go when updater plugin is active)
	AppUpdate    AppUpdateState
	updateHooks  AppUpdateHooks
	loginHooksMu sync.Mutex
	loginHooks   LoginHooks

	// Settings draft buffers & effective follow-profile values
	SettingsScroll         *ui.ScrollState
	ProfilesScroll         *ui.ScrollState
	MihomoPathDraft        string
	MixedPortDraft         string
	DelayTestURLDraft      string
	DelayTimeoutDraft      string
	ScriptTimeoutDraft     string
	APIPortDraft           string
	APISecretDraft         string
	SystemProxyBypassDraft string
	TUNInterfaceDraft      string
	TUNMTUDraft            string
	GeoDataDirDraft        string
	UIFontDraft            float64
	EffectiveFollow        profile.EffectiveFollowSettings
	effectiveGen           uint64
	PendingToasts          []string
	Maximized          bool
	WindowHidden       atomic.Bool

	apiMu           sync.Mutex
	apiClient       *clashapi.Client
	apiClientHost   string
	apiClientPort   int
	apiClientSecret string

	bgMu                     sync.Mutex
	coreOpMu                 sync.Mutex
	coreOpBusy               atomic.Bool
	serviceOpBusy            atomic.Bool
	tunPendingServiceRestore atomic.Bool
	sysproxyMu               sync.Mutex
	shuttingDown      atomic.Bool
	shutdownOnce      sync.Once
	proxyGuardWakeCh  chan struct{}
	streamCancel      context.CancelFunc
	syncWakeCh        chan struct{}
	freeMemPending    atomic.Bool
	trimMemPending    atomic.Bool
	hiddenTraffic     [maxTrafficSamples]model.TrafficSample
	hiddenTrafficHead int
	hiddenTrafficLen  int
	hiddenUp          int64
	hiddenDown        int64
	hiddenPeakUp      int64
	hiddenPeakDown    int64
	hasHiddenTraffic  bool
	streamedCoreMem   atomic.Int64
	overviewVisible   atomic.Bool
	activeMixedPort   atomic.Int32
	activePage        atomic.Value // stores string

	// rev counts changes of the state views show; see uistate.go.
	rev            *ui.Signal[uint64]
	uiPost         atomic.Pointer[func(func())]
	logWakePending atomic.Bool

	mainRunner       func(func())
	mainQueueMu      sync.Mutex
	mainQueue        []func()
	mainQueueRunning bool
}

// New constructs the application controller.
func New(pm *profile.Manager, cm *core.Manager) *App {
	logStore, _ := applog.NewStore(filepath.Join(pm.DataDir(), "logs"))
	s := pm.Settings()
	a := &App{
		PM:                 pm,
		CM:                 cm,
		LogStore:           logStore,
		Page:               PageOverview,
		PrevPage:           PageOverview,
		SettingsData:       s,
		CoreInfo:           cm.Info(),
		ServiceInfo:        cm.InspectService(),
		Profiles:           pm.Profiles(),
		ExpandedGroups:     make(map[string]bool),
		LogAutoScroll:      true,
		DraftRuleType:      "domain_suffix",
		DraftRuleOut:       "direct",
		DraftRulePrep:      true,
		MihomoPathDraft:        s.MihomoPath,
		MixedPortDraft:         fmt.Sprintf("%d", s.MixedPort),
		DelayTestURLDraft:      s.DelayTestURL,
		DelayTimeoutDraft:      fmt.Sprint(s.DelayTestTimeoutMs),
		ScriptTimeoutDraft:     fmt.Sprint(s.ScriptTimeoutMs),
		APIPortDraft:           fmt.Sprintf("%d", s.ClashAPIPort),
		APISecretDraft:         s.ClashAPISecret,
		SystemProxyBypassDraft: s.SystemProxyBypass,
		TUNInterfaceDraft:      s.TUNInterfaceName,
		TUNMTUDraft:            fmt.Sprintf("%d", s.TUNMTU),
		GeoDataDirDraft:        s.GeoDataDir,
		UIFontDraft:            float64(s.UIFontSize),
		EffectiveFollow:        pm.InspectEffectiveFollowSettings(s),
		LocalIP:            detectLocalIPv4(),
		qualityChecker:     diagnostics.New(pm.DataDir()),
		exitMapState:       exitMapState{selfLoc: locate.New(pm.DataDir())},
		AppMemoryBytes:     sampleAppMemory(),
		TrafficHistory:     make([]model.TrafficSample, maxTrafficSamples),
		proxyGuardWakeCh:   make(chan struct{}, 1),
		ProxiesScrolled:    ui.NewScrollState(),
		SettingsScroll:     ui.NewScrollState(),
		ProfilesScroll:     ui.NewScrollState(),
		rev:                ui.NewSignal(uint64(0)),
		syncWakeCh:         make(chan struct{}, 1),
	}
	a.activePage.Store(PageOverview)
	pm.SetEffectiveMixedPortProvider(a.activeEffectiveMixedPort)
	now := time.Now()
	for i := range a.TrafficHistory {
		a.TrafficHistory[i] = model.TrafficSample{Timestamp: now.Add(-time.Duration(maxTrafficSamples-1-i) * time.Second)}
	}
	a.GeoFiles = core.InspectGeoFiles(s, pm.DataDir())
	a.exitSelect = a.selectExitProbe
	a.exitNet = asn.New(func() string { return core.ASNDatabasePath(pm.Settings(), pm.DataDir()) })
	pm.SetScriptLogger(func(level, msg string) {
		a.OnLog(model.LogEntry{
			Time:    time.Now(),
			Level:   level,
			Source:  "script",
			Message: msg,
		})
	})
	a.LogApp("info", fmt.Sprintf("Livery initialized (data: %s)", pm.DataDir()))
	return a
}

// LogApp appends an application-level log line to the log viewer.
func (a *App) LogApp(level, msg string) {
	a.OnLog(model.LogEntry{
		Time:    time.Now(),
		Level:   level,
		Source:  "livery",
		Message: msg,
	})
}

// English reports whether the interface speaks English rather than Chinese.
func (a *App) English() bool { return a.SettingsData.Language == model.LangEN }

// Tr returns localized copy for Chinese or English.
func (a *App) Tr(zh, en string) string {
	if a.SettingsData.Language == model.LangEN {
		return en
	}
	return zh
}

// SetWindow attaches the main MyGo window for thread-safe UI updates.
func (a *App) SetWindow(w *mygo.Window) {
	a.win.Store(w)
}

// SetMainRunner registers the host main-thread executor (typically mygo.RunOnMain)
// used to serialize async state mutations when no UI window is open (e.g. silent start or tray mode).
func (a *App) SetMainRunner(fn func(func())) {
	a.mainRunner = fn
}

// Window returns the attached MyGo window, if any.
func (a *App) Window() *mygo.Window {
	return a.win.Load()
}

// SetTrayRefresh registers a callback invoked when tray state changes.
func (a *App) SetTrayRefresh(fn func()) {
	a.onTrayRefresh = fn
}

// UpdateUI executes fn on the window's main thread and wakes the views that show what it changed.
func (a *App) UpdateUI(fn func()) {
	run := func() {
		fn()
		a.Touch()
	}
	if w := a.win.Load(); w != nil && !w.IsDestroyed() {
		w.Update(run)
		return
	}
	if a.mainRunner != nil {
		a.dispatchMainAsync(run)
		return
	}
	if post := a.uiPost.Load(); post != nil {
		// A view without a window, as a test's: its context runs what is posted on its thread.
		(*post)(run)
		return
	}
	fn()
}

func (a *App) dispatchMainAsync(fn func()) {
	a.mainQueueMu.Lock()
	a.mainQueue = append(a.mainQueue, fn)
	start := !a.mainQueueRunning
	if start {
		a.mainQueueRunning = true
	}
	a.mainQueueMu.Unlock()
	if !start {
		return
	}
	go func() {
		for {
			a.mainQueueMu.Lock()
			if len(a.mainQueue) == 0 {
				a.mainQueueRunning = false
				a.mainQueueMu.Unlock()
				return
			}
			batch := a.mainQueue
			a.mainQueue = nil
			a.mainQueueMu.Unlock()
			a.mainRunner(func() {
				for _, f := range batch {
					f()
				}
			})
		}
	}()
}

// Notify queues a toast message for the next UI frame.
func (a *App) Notify(msg string) {
	a.PendingToasts = append(a.PendingToasts, msg)
}

// RefreshTray triggers tray icon and menu synchronization without blocking background workers on the UI thread.
func (a *App) RefreshTray() {
	if a.onTrayRefresh == nil {
		return
	}
	a.UpdateUI(func() {
		if a.onTrayRefresh != nil {
			a.onTrayRefresh()
		}
	})
}

// IsCoreBusy reports whether a core start or restart operation is currently in flight.
func (a *App) IsCoreBusy() bool {
	return a.CoreStarting || a.CoreRestarting || a.coreOpBusy.Load()
}

// Settings returns the current settings snapshot.
func (a *App) Settings() model.AppSettings {
	return a.SettingsData
}

// Info returns the current core info snapshot.
func (a *App) Info() model.CoreInfo {
	return a.CoreInfo
}

// SetThemeMode updates the theme mode and syncs the native window appearance when running.
func (a *App) SetThemeMode(mode model.ThemeMode) {
	a.SettingsData.ThemeMode = mode
	_ = a.PM.SaveSettings(a.SettingsData)
	if a.win.Load() != nil {
		switch mode {
		case model.ThemeLight:
			mygo.Theme.SetSource(mygo.ThemeLight)
		case model.ThemeDark:
			mygo.Theme.SetSource(mygo.ThemeDark)
		default:
			mygo.Theme.SetSource(mygo.ThemeSystem)
		}
	}
}

// OnCoreState is invoked by core.Manager when the Mihomo subprocess transitions.
func (a *App) OnCoreState(info model.CoreInfo) {
	if info.Status != model.CoreRunning {
		a.bgMu.Lock()
		a.hiddenTrafficHead = 0
		a.hiddenTrafficLen = 0
		a.hiddenUp = 0
		a.hiddenDown = 0
		a.hiddenPeakUp = 0
		a.hiddenPeakDown = 0
		a.hasHiddenTraffic = false
		a.bgMu.Unlock()
	}
	a.UpdateUI(func() {
		if info.Status != model.CoreRunning || info.StartedAt != a.CoreInfo.StartedAt {
			a.resetQuality()
			a.forgetExitMeasures()
		}
		a.CoreInfo = info
		if info.Status == model.CoreRunning {
			if a.CoreStartedAt.IsZero() {
				a.CoreStartedAt = time.Now()
			}
		} else {
			a.CoreStartedAt = time.Time{}
			a.CurrentUp = 0
			a.CurrentDown = 0
			a.PeakUp = 0
			a.PeakDown = 0
			a.MemoryBytes = 0
			a.streamedCoreMem.Store(0)
			if info.Status != model.CoreStarting {
				a.Groups = nil
				a.Nodes = nil
				a.ReleaseConnectionView()
				a.Conns = nil
				a.ClosedConns = nil
				a.seenConnByID = nil
				a.connActiveSet = nil
				a.connUsage = nil
				a.ShowConnModal = false
				a.FreeOSMemoryAsync()
			}
		}
		if a.onTrayRefresh != nil {
			a.onTrayRefresh()
		}
	})
	if info.Status == model.CoreRunning && !a.WindowHidden.Load() && !a.shuttingDown.Load() {
		a.startStreams()
	} else {
		a.stopStreams()
	}
}

// SetLogPaused updates the UI log-pause state and mirrors it atomically for background OnLog readers.
func (a *App) SetLogPaused(paused bool) {
	a.LogPaused = paused
	a.logPaused.Store(paused)
}

// OnLog persists a log entry directly to disk and wakes the Logs view only while it is visible.
func (a *App) OnLog(entry model.LogEntry) {
	if a.LogStore != nil {
		a.LogStore.Append(entry)
	}
	if a.currentPage() == PageLogs && !a.WindowHidden.Load() && !a.logPaused.Load() {
		a.wakeLogsView()
	}
}

// SyncLogsForView lazily loads only the matching tail window from disk off the UI thread while the Logs page is open.
// It reports whether it started a load.
func (a *App) SyncLogsForView() bool {
	a.logPaused.Store(a.LogPaused)
	if a.LogStore == nil || a.Page != PageLogs || a.WindowHidden.Load() {
		return false
	}
	rev := a.LogStore.Revision()
	lvl := a.LogLevelIdx
	search := a.LogSearch

	if a.hasLoadedLogs && a.loadedLogRev == rev && a.loadedLogLevel == lvl && a.loadedLogSearch == search {
		return false
	}
	if a.LogPaused && a.hasLoadedLogs && a.loadedLogLevel == lvl && a.loadedLogSearch == search {
		return false
	}
	if a.LogsLoading && a.pendingLogRev == rev && a.pendingLogLevel == lvl && a.pendingLogSearch == search {
		return false
	}

	wantLevel := ""
	switch lvl {
	case 1:
		wantLevel = "info"
	case 2:
		wantLevel = "warn"
	case 3:
		wantLevel = "error"
	case 4:
		wantLevel = "debug"
	}

	a.logsLoadGen++
	gen := a.logsLoadGen
	a.LogsLoading = true
	a.pendingLogRev = rev
	a.pendingLogLevel = lvl
	a.pendingLogSearch = search
	store := a.LogStore

	go func() {
		entries, err := store.Tail(maxVisibleLogs, wantLevel, search)
		a.UpdateUI(func() {
			if gen != a.logsLoadGen {
				return
			}
			a.LogsLoading = false
			if a.Page != PageLogs || a.WindowHidden.Load() {
				return
			}
			if err == nil {
				a.Logs = entries
				a.loadedLogRev = rev
				a.loadedLogLevel = lvl
				a.loadedLogSearch = search
				a.hasLoadedLogs = true
			}
		})
	}()
	return true
}

// ReleaseLogsView drops the in-memory log slice when navigating away or hiding the window.
func (a *App) ReleaseLogsView() {
	hadLogs := len(a.Logs) > 0
	if a.Logs != nil || a.hasLoadedLogs || a.LogsLoading {
		a.logsLoadGen++
		a.Logs = nil
		a.hasLoadedLogs = false
		a.LogsLoading = false
		if hadLogs {
			a.FreeOSMemoryAsync()
		}
	}
}

// ReleaseEditorState drops the code editor buffer and syntax state when the editor modal closes.
func (a *App) ReleaseEditorState() {
	hadEditor := a.EditorState != nil
	if hadEditor || a.EditorError != "" || a.EditingProfileID != "" || a.EditorTitle != "" || a.EditorKind != EditorNone {
		a.EditorState = nil
		a.EditorError = ""
		a.EditingProfileID = ""
		a.EditorKind = EditorNone
		a.EditorScriptEnabled = false
		a.EditorTitle = ""
		if hadEditor {
			a.FreeOSMemoryAsync()
		}
	}
}

// SetWindowHidden updates the hidden flag before a window is created (e.g. silent start).
func (a *App) SetWindowHidden(hidden bool) {
	a.WindowHidden.Store(hidden)
	if hidden {
		a.SetOverviewVisible(false)
		a.stopStreams()
	}
}

// OnWindowShown resumes UI telemetry streams and syncs fresh snapshots when the window becomes visible.
func (a *App) OnWindowShown() {
	a.FlushHiddenTraffic()
	if !a.shuttingDown.Load() && a.CM.Info().Status == model.CoreRunning {
		a.bgMu.Lock()
		running := a.streamCancel != nil
		a.bgMu.Unlock()
		if !running {
			a.startStreams()
		}
	}
	a.RequestSnapshotSync()
}

// OnWindowClosed detaches the closed window, stops UI telemetry streams, drops transient UI data, and trims unused OS memory.
func (a *App) OnWindowClosed() {
	a.resetQuality()
	a.win.Store(nil)
	a.WindowHidden.Store(true)
	a.SetOverviewVisible(false)
	a.SetExitMapVisible(false, false)
	a.stopStreams()
	a.ReleaseLogsView()
	a.ReleaseRulesView()
	a.ReleaseEditorState()
	a.releaseExitMap()
	a.Groups = nil
	a.Nodes = nil
	a.ReleaseConnectionView()
	a.Conns = nil
	a.ClosedConns = nil
	a.seenConnByID = nil
	a.connActiveSet = nil
	a.connUsage = nil
	a.ShowConnModal = false
	a.ChartPtsDown = nil
	a.ChartPtsUp = nil
	a.ChartSlopes = nil
	a.FreeOSMemoryAndTrimAsync()
}

// ReleaseHiddenData stops UI telemetry streams, drops transient proxy/connection state when hidden to tray, and returns freed memory to OS.
func (a *App) ReleaseHiddenData() {
	a.resetQuality()
	a.ShowQualityModal = false
	a.stopStreams()
	a.releaseExitMap()
	a.Groups = nil
	a.Nodes = nil
	a.ReleaseConnectionView()
	a.Conns = nil
	a.ClosedConns = nil
	a.seenConnByID = nil
	a.connActiveSet = nil
	a.connUsage = nil
	a.ShowConnModal = false
	a.FreeOSMemoryAndTrimAsync()
}

// FreeOSMemoryAsync runs GC and scavenges unused heap memory back to the OS asynchronously.
func (a *App) FreeOSMemoryAsync() {
	a.freeOSMemoryAsync(false)
}

// FreeOSMemoryAndTrimAsync runs GC, scavenges unused heap memory, and trims OS working set pages (used when hidden/closed to tray).
func (a *App) FreeOSMemoryAndTrimAsync() {
	a.freeOSMemoryAsync(true)
}

func (a *App) freeOSMemoryAsync(trim bool) {
	if trim {
		a.trimMemPending.Store(true)
	}
	if !a.freeMemPending.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.freeMemPending.Store(false)
		runtime.GC()
		debug.FreeOSMemory()
		if a.trimMemPending.Swap(false) {
			// Allow native renderer teardown (e.g. D3D11 device release) to settle before trimming cold working set pages.
			time.Sleep(150 * time.Millisecond)
			runtime.GC()
			debug.FreeOSMemory()
			trimProcessMemory()
		}
	}()
}

// RequestSnapshotSync wakes the background telemetry sync loop immediately when visible.
func (a *App) RequestSnapshotSync() {
	if a.syncWakeCh == nil {
		return
	}
	select {
	case a.syncWakeCh <- struct{}{}:
	default:
	}
}

// SetActivePage updates the active UI page and mirrors it for lock-free background reads.
func (a *App) SetActivePage(page string) {
	a.Page = page
	a.activePage.Store(page)
}

// SyncActivePage mirrors the current UI-thread Page field for lock-free background reads.
func (a *App) SyncActivePage() {
	a.activePage.Store(a.Page)
}

func (a *App) currentPage() string {
	if p, ok := a.activePage.Load().(string); ok && p != "" {
		return p
	}
	return PageOverview
}

// SetOverviewVisible tracks whether the Overview page is currently visible; on entry it refreshes app RSS
// and recalls where this device was last measured to be, for its exit map.
func (a *App) SetOverviewVisible(visible bool) {
	was := a.overviewVisible.Swap(visible)
	if visible && !was {
		a.RefreshAppMemoryAsync()
		a.recallSelf()
	}
}

// RefreshAppMemoryAsync samples current app and core private memory off the UI thread and publishes updates to Overview.
func (a *App) RefreshAppMemoryAsync() {
	go func() {
		if a.shuttingDown.Load() || a.WindowHidden.Load() || !a.overviewVisible.Load() {
			return
		}
		appMem := sampleAppMemory()
		var coreMem int64
		if info := a.CM.Info(); info.Status == model.CoreRunning {
			coreMem = a.sampleCoreMemory(info, a.PM.Settings().ClashAPIPort)
		}
		a.UpdateUI(func() {
			if a.WindowHidden.Load() || a.Page != PageOverview {
				return
			}
			a.AppMemoryBytes = appMem
			if coreMem > 0 && a.CoreInfo.Status == model.CoreRunning {
				a.MemoryBytes = coreMem
			}
		})
	}()
}

// IsRulesLoaded reports whether the Rules tab has finished at least one load since entering.
func (a *App) IsRulesLoaded() bool { return a.hasLoadedRules }

// IsLogsLoaded reports whether the Logs tab has finished at least one load since entering.
func (a *App) IsLogsLoaded() bool { return a.hasLoadedLogs }

// RefreshRulesNow forces an asynchronous reload of routing rules while on the Rules tab.
func (a *App) RefreshRulesNow() {
	if a.Page != PageRules || a.WindowHidden.Load() {
		return
	}
	a.rulesCoreSynced = false
	a.rulesSyncRetryAt = time.Time{}
	a.startRulesLoadLocked(true)
}

// SyncRulesForView lazily loads routing rules asynchronously only while the Rules page is open.
// It reports whether it started a load.
func (a *App) SyncRulesForView() bool {
	if a.Page != PageRules || a.WindowHidden.Load() {
		return false
	}
	if a.RulesLoading {
		return false
	}
	if !a.hasLoadedRules {
		a.startRulesLoadLocked(false)
		return true
	}
	if a.CoreInfo.Status == model.CoreRunning && !a.rulesCoreSynced && time.Now().After(a.rulesSyncRetryAt) {
		a.startRulesLoadLocked(false)
		return true
	}
	return false
}

func (a *App) startRulesLoadLocked(force bool) {
	if a.RulesLoading && !force {
		return
	}
	a.rulesLoadGen++
	gen := a.rulesLoadGen
	a.RulesLoading = true
	coreRunning := a.CoreInfo.Status == model.CoreRunning
	client := a.APIClient()

	go func() {
		var rules []model.RuleEntry
		syncedFromCore := false
		if coreRunning {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			live, err := client.GetRules(ctx)
			cancel()
			if err == nil && len(live) > 0 {
				rules = live
				syncedFromCore = true
			}
		}
		if len(rules) == 0 {
			rules = a.PM.ActiveRules()
		}

		a.UpdateUI(func() {
			if gen != a.rulesLoadGen {
				return
			}
			a.RulesLoading = false
			if a.Page != PageRules || a.WindowHidden.Load() {
				return
			}
			a.Rules = rules
			a.hasLoadedRules = true
			if syncedFromCore {
				a.rulesCoreSynced = true
				a.rulesSyncRetryAt = time.Time{}
			} else if coreRunning {
				a.rulesSyncRetryAt = time.Now().Add(5 * time.Second)
			}
		})
	}()
}

// ReleaseRulesView drops the in-memory rules slice when navigating away or hiding the window.
func (a *App) ReleaseRulesView() {
	hadRules := len(a.Rules) > 0
	if a.Rules != nil || a.hasLoadedRules || a.RulesLoading || a.rulesCoreSynced || !a.rulesSyncRetryAt.IsZero() {
		a.rulesLoadGen++
		a.Rules = nil
		a.hasLoadedRules = false
		a.RulesLoading = false
		a.rulesCoreSynced = false
		a.rulesSyncRetryAt = time.Time{}
		if hadRules {
			a.FreeOSMemoryAsync()
		}
	}
}

// ClearLogs truncates the disk log file and clears the view cache.
func (a *App) ClearLogs() {
	if a.LogStore != nil {
		_ = a.LogStore.Clear()
	}
	a.logsLoadGen++
	a.Logs = nil
	a.LogsLoading = false
	a.hasLoadedLogs = false
}

// APIClient returns a cached Clash API client for the configured management endpoint.
func (a *App) APIClient() *clashapi.Client {
	return a.apiClientFor(a.PM.Settings())
}

func (a *App) apiClientFor(s model.AppSettings) *clashapi.Client {
	host, port, secret := s.ClashAPIHost, s.ClashAPIPort, s.ClashAPISecret

	a.apiMu.Lock()
	defer a.apiMu.Unlock()
	if a.apiClient == nil || a.apiClientHost != host || a.apiClientPort != port || a.apiClientSecret != secret {
		a.apiClient = clashapi.New(host, port, secret)
		a.apiClientHost = host
		a.apiClientPort = port
		a.apiClientSecret = secret
	}
	return a.apiClient
}

// TryAttachCore probes the configured Clash API management port and attaches if an external core is already active.
func (a *App) TryAttachCore(ctx context.Context) bool {
	s := a.PM.Settings()
	if s.ClashAPIPort <= 0 {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()

	client := a.apiClientFor(s)
	ver, err := client.Version(probeCtx)
	if err != nil {
		return false
	}
	host := s.ClashAPIHost
	if host == "" {
		host = "127.0.0.1"
	}
	a.CM.AttachExternal(ver, fmt.Sprintf("%s:%d", host, s.ClashAPIPort))
	return true
}

// StartBackground launches periodic background tasks.
func (a *App) StartBackground(ctx context.Context) {
	go a.watchDNSNetwork(ctx)
	go func() {
		a.reconcileHostLocalStateOnStartup()
		a.coreOpMu.Lock()
		attached := a.TryAttachCore(ctx)
		a.coreOpMu.Unlock()
		s := a.PM.Settings()
		if !attached && s.AutoStartCore && a.CM.Info().Found {
			a.StartCore()
		}
		a.reconcileSystemProxyOnStartup()
	}()
	go func() {
		guardTimer := time.NewTimer(a.proxyGuardDuration())
		subTicker := time.NewTicker(5 * time.Minute)
		defer guardTimer.Stop()
		defer subTicker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-a.proxyGuardWakeCh:
				if a.shuttingDown.Load() {
					return
				}
				if !guardTimer.Stop() {
					select {
					case <-guardTimer.C:
					default:
					}
				}
				guardTimer.Reset(a.proxyGuardDuration())
			case <-guardTimer.C:
				if a.shuttingDown.Load() {
					return
				}
				a.runProxyGuardTick()
				guardTimer.Reset(a.proxyGuardDuration())
			case <-subTicker.C:
				a.checkAutoUpdates(ctx)
			}
		}
	}()
	go func() {
		// Return transient startup allocations (SVG parsing, config loading, first frame) to the OS once settled.
		startupScavenge := time.NewTimer(2500 * time.Millisecond)
		defer startupScavenge.Stop()
		// Poll slower than MyGo's 2s frameIdle so idle shaping/frame caches can release cleanly.
		memTicker := time.NewTicker(5 * time.Second)
		defer memTicker.Stop()
		var lastMem int64
		for {
			select {
			case <-ctx.Done():
				return
			case <-startupScavenge.C:
				if !a.shuttingDown.Load() {
					if a.WindowHidden.Load() {
						a.FreeOSMemoryAndTrimAsync()
					} else {
						a.FreeOSMemoryAsync()
					}
				}
			case <-memTicker.C:
				if a.shuttingDown.Load() || a.WindowHidden.Load() || !a.overviewVisible.Load() {
					continue
				}
				if a.CM.Info().Status == model.CoreRunning {
					continue
				}
				appMem := sampleAppMemory()
				diff := appMem - lastMem
				if diff < 0 {
					diff = -diff
				}
				if lastMem > 0 && diff < 64*1024 {
					continue
				}
				lastMem = appMem
				a.UpdateUI(func() {
					if a.WindowHidden.Load() || a.Page != PageOverview {
						return
					}
					a.AppMemoryBytes = appMem
				})
			}
		}
	}()
}

// WakeProxyGuard resets the proxy guard timer immediately after settings changes.
func (a *App) WakeProxyGuard() {
	if a.proxyGuardWakeCh == nil {
		return
	}
	select {
	case a.proxyGuardWakeCh <- struct{}{}:
	default:
	}
}

func (a *App) proxyGuardDuration() time.Duration {
	s := a.PM.Settings()
	if !s.ProxyGuard || !s.SystemProxyEnabled {
		return 24 * time.Hour
	}
	sec := s.ProxyGuardInterval
	if sec <= 0 {
		sec = 10
	}
	if sec < 3 {
		sec = 3
	}
	return time.Duration(sec) * time.Second
}

func effectiveMixedPort(s model.AppSettings) int {
	if s.MixedPort > 0 && s.MixedPort <= 65535 {
		return s.MixedPort
	}
	return 7890
}

func (a *App) reconcileSystemProxyOnStartup() {
	a.sysproxyMu.Lock()
	defer a.sysproxyMu.Unlock()
	if a.shuttingDown.Load() {
		return
	}
	s := a.PM.Settings()
	if !s.SystemProxyEnabled {
		return
	}
	if a.CM.Info().Status == model.CoreRunning {
		port := a.activeEffectiveMixedPort(s)
		if err := sysproxy.Enable("127.0.0.1", port, s.SystemProxyBypass); err != nil {
			a.LogApp("warning", "Startup system proxy sync failed: "+err.Error())
			s.SystemProxyEnabled = false
			_ = a.PM.SaveSettings(s)
			a.UpdateUI(func() {
				a.SettingsData.SystemProxyEnabled = false
				a.Notify(a.Tr("系统代理恢复失败: ", "System proxy restore failed: ") + err.Error())
				if a.onTrayRefresh != nil {
					a.onTrayRefresh()
				}
			})
		}
		return
	}
	if st, err := sysproxy.Current(); err == nil && !st.Enabled {
		s.SystemProxyEnabled = false
		_ = a.PM.SaveSettings(s)
		a.UpdateUI(func() {
			a.SettingsData.SystemProxyEnabled = false
			if a.onTrayRefresh != nil {
				a.onTrayRefresh()
			}
		})
	}
}

func (a *App) runProxyGuardTick() {
	a.sysproxyMu.Lock()
	defer a.sysproxyMu.Unlock()
	if a.shuttingDown.Load() {
		return
	}
	s := a.PM.Settings()
	if !s.ProxyGuard || !s.SystemProxyEnabled {
		return
	}
	port := a.activeEffectiveMixedPort(s)
	bypass := sysproxy.NormalizeBypass(s.SystemProxyBypass)
	st, err := sysproxy.Current()
	if err == nil && st.MatchesTarget("127.0.0.1", port, bypass) {
		return
	}
	if err := sysproxy.Enable("127.0.0.1", port, bypass); err != nil {
		a.LogApp("warning", "Proxy guard failed to restore system proxy: "+err.Error())
		return
	}
	a.LogApp("info", fmt.Sprintf("Proxy guard restored system proxy (127.0.0.1:%d)", port))
}

func (a *App) checkAutoUpdates(ctx context.Context) {
	for _, p := range a.PM.Profiles() {
		if p.Kind != "remote" || !p.AutoUpdate || p.UpdateIntervalH <= 0 {
			continue
		}
		if time.Since(p.UpdatedAt) >= time.Duration(p.UpdateIntervalH)*time.Hour {
			updated, err := a.PM.RefreshRemote(ctx, p.ID)
			if err == nil && updated.ID == a.PM.Settings().ActiveProfileID {
				a.applyRefreshedActiveProfile(updated)
			} else {
				a.UpdateUI(func() {
					a.Profiles = a.PM.Profiles()
				})
			}
		}
	}

	s := a.PM.Settings()
	if s.GeoAutoUpdate && s.GeoUpdateIntervalH > 0 {
		files := core.InspectGeoFiles(s, a.PM.DataDir())
		needsUpdate := false
		for _, f := range files {
			if !f.Exists || time.Since(f.UpdatedAt) >= time.Duration(s.GeoUpdateIntervalH)*time.Hour {
				needsUpdate = true
				break
			}
		}
		if needsUpdate {
			a.UpdateUI(func() {
				a.StartGeoUpdate()
			})
		}
	}
}

func (a *App) startStreams() {
	a.stopStreams()
	ctx, cancel := context.WithCancel(context.Background())
	a.bgMu.Lock()
	a.streamCancel = cancel
	a.bgMu.Unlock()

	client := a.APIClient()

	go func() {
		for {
			if ctx.Err() != nil {
				return
			}
			_ = client.StreamTraffic(ctx, func(sample model.TrafficSample) {
				if a.WindowHidden.Load() {
					a.recordHiddenTraffic(sample)
					return
				}
				a.UpdateUI(func() {
					if a.WindowHidden.Load() {
						a.recordHiddenTraffic(sample)
						return
					}
					a.pushTrafficSample(sample)
				})
			})
			select {
			case <-ctx.Done():
				return
			case <-time.After(1500 * time.Millisecond):
			}
		}
	}()

	// Live core memory stream (/memory).
	go func() {
		for {
			if ctx.Err() != nil {
				return
			}
			err := client.StreamMemory(ctx, func(mem int64) {
				a.streamedCoreMem.Store(mem)
				if a.WindowHidden.Load() {
					return
				}
				displayMem := mem
				if osMem := a.sampleCoreMemory(a.CM.Info(), a.PM.Settings().ClashAPIPort); osMem > 0 {
					displayMem = osMem
				}
				a.UpdateUI(func() {
					if a.WindowHidden.Load() || a.CoreInfo.Status != model.CoreRunning {
						return
					}
					a.MemoryBytes = displayMem
				})
			})
			if errors.Is(err, clashapi.ErrUnsupported) {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(1500 * time.Millisecond):
			}
		}
	}()

	// Periodic snapshot sync (/proxies, /connections); Rules are loaded strictly on-demand when opening the Rules tab.
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(350 * time.Millisecond):
		}

		syncOnce := func(includeProxies bool) {
			if a.WindowHidden.Load() {
				return
			}
			if includeProxies {
				if groups, nodes, probe, err := client.GetProxies(ctx); err == nil {
					a.UpdateUI(func() {
						if a.WindowHidden.Load() || a.CoreInfo.Status != model.CoreRunning {
							return
						}
						a.SetGroups(groups)
						a.Nodes = nodes
						a.exitProbeReady = probe
						a.ensureExitRoutes(false)
					})
				}
			}
			page := a.currentPage()
			if page == PageConnections || page == PageOverview || page == PageMap {
				if snap, err := client.GetConnections(ctx); err == nil {
					takenAt := time.Now()
					// The Map page shows no memory: only the pages that do sample it.
					withMemory := page != PageMap
					var appMem, coreMem int64
					if withMemory {
						appMem = sampleAppMemory()
						coreMem = a.sampleCoreMemory(a.CM.Info(), a.PM.Settings().ClashAPIPort)
					}
					a.UpdateUI(func() {
						if a.WindowHidden.Load() || a.CoreInfo.Status != model.CoreRunning {
							return
						}
						a.TotalUp = snap.UploadTotal
						a.TotalDown = snap.DownloadTotal
						if withMemory {
							mem := coreMem
							if mem <= 0 {
								mem = snap.Memory
							}
							if mem <= 0 {
								mem = a.streamedCoreMem.Load()
							}
							a.MemoryBytes = mem
							a.AppMemoryBytes = appMem
						}
						a.observeExitTrafficIfShown(snap.Connections, time.Now())
						// Measured while paused too, so resuming shows current rates at once.
						a.measureConnRates(snap.Connections, takenAt)
						if !a.ConnPaused {
							a.reconcileConnections(snap.Connections)
						}
					})
				}
			}
		}

		page := a.currentPage()
		syncOnce(page == PageProxies || page == PageOverview || page == PageConnections || page == PageMap)
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		ticks := 0
		extFailStreak := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-a.syncWakeCh:
				if !a.WindowHidden.Load() {
					p := a.currentPage()
					includeProxies := p == PageProxies || p == PageOverview || p == PageConnections || p == PageMap
					syncOnce(includeProxies)
				}
			case <-ticker.C:
				ticks++
				if a.CM.Info().External && ticks%3 == 0 {
					probeCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
					_, err := client.Version(probeCtx)
					cancel()
					if err != nil {
						extFailStreak++
						if extFailStreak >= 2 {
							a.CM.DetachExternal()
							return
						}
					} else {
						extFailStreak = 0
					}
				}
				if a.WindowHidden.Load() {
					continue
				}
				p := a.currentPage()
				includeProxies := p == PageProxies || p == PageOverview || p == PageMap
				syncOnce(includeProxies)
			}
		}
	}()
}

func (a *App) stopStreams() {
	a.bgMu.Lock()
	cancel := a.streamCancel
	a.streamCancel = nil
	a.bgMu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.apiMu.Lock()
	client := a.apiClient
	a.apiMu.Unlock()
	if client != nil {
		client.CloseIdleConnections()
	}
}

func (a *App) recordHiddenTraffic(sample model.TrafficSample) {
	a.bgMu.Lock()
	if a.hiddenTrafficLen < maxTrafficSamples {
		idx := (a.hiddenTrafficHead + a.hiddenTrafficLen) % maxTrafficSamples
		a.hiddenTraffic[idx] = sample
		a.hiddenTrafficLen++
	} else {
		a.hiddenTraffic[a.hiddenTrafficHead] = sample
		a.hiddenTrafficHead = (a.hiddenTrafficHead + 1) % maxTrafficSamples
	}
	a.hiddenUp = sample.Up
	a.hiddenDown = sample.Down
	if sample.Up > a.hiddenPeakUp {
		a.hiddenPeakUp = sample.Up
	}
	if sample.Down > a.hiddenPeakDown {
		a.hiddenPeakDown = sample.Down
	}
	a.hasHiddenTraffic = true
	a.bgMu.Unlock()
}

// FlushHiddenTraffic applies traffic samples collected while the window was hidden.
func (a *App) FlushHiddenTraffic() {
	a.bgMu.Lock()
	if !a.hasHiddenTraffic {
		a.bgMu.Unlock()
		return
	}
	n := a.hiddenTrafficLen
	head := a.hiddenTrafficHead
	var buf [maxTrafficSamples]model.TrafficSample
	for i := range n {
		buf[i] = a.hiddenTraffic[(head+i)%maxTrafficSamples]
	}
	up := a.hiddenUp
	down := a.hiddenDown
	peakUp := a.hiddenPeakUp
	peakDown := a.hiddenPeakDown
	a.hiddenTrafficHead = 0
	a.hiddenTrafficLen = 0
	a.hiddenPeakUp = 0
	a.hiddenPeakDown = 0
	a.hasHiddenTraffic = false
	a.bgMu.Unlock()

	a.CurrentUp = up
	a.CurrentDown = down
	if peakUp > a.PeakUp {
		a.PeakUp = peakUp
	}
	if peakDown > a.PeakDown {
		a.PeakDown = peakDown
	}
	for i := range n {
		a.appendTrafficHistory(buf[i])
	}
}

func (a *App) pushTrafficSample(sample model.TrafficSample) {
	a.CurrentUp = sample.Up
	a.CurrentDown = sample.Down
	if sample.Up > a.PeakUp {
		a.PeakUp = sample.Up
	}
	if sample.Down > a.PeakDown {
		a.PeakDown = sample.Down
	}
	a.appendTrafficHistory(sample)
}

func (a *App) appendTrafficHistory(sample model.TrafficSample) {
	if len(a.TrafficHistory) < maxTrafficSamples {
		a.TrafficHistory = append(a.TrafficHistory, sample)
		return
	}
	copy(a.TrafficHistory, a.TrafficHistory[1:])
	a.TrafficHistory[len(a.TrafficHistory)-1] = sample
}

func (a *App) reconcileConnections(active []model.Connection) {
	a.connRevision++
	if a.connActiveSet == nil {
		a.connActiveSet = make(map[string]struct{}, len(active))
	} else {
		clear(a.connActiveSet)
	}
	if a.seenConnByID == nil {
		a.seenConnByID = make(map[string]model.Connection, len(active))
	}
	prevSeenCount := len(a.seenConnByID)
	for _, c := range active {
		a.connActiveSet[c.ID] = struct{}{}
		a.seenConnByID[c.ID] = c
	}
	for id, prev := range a.seenConnByID {
		if _, ok := a.connActiveSet[id]; !ok {
			a.prependClosedConn(prev)
			delete(a.seenConnByID, id)
		}
	}
	if len(a.seenConnByID) == 0 && len(active) == 0 {
		a.seenConnByID = nil
		a.connActiveSet = nil
	} else if prevSeenCount > 256 && len(active) < 32 {
		shrunk := make(map[string]model.Connection, len(active))
		for k, v := range a.seenConnByID {
			shrunk[k] = v
		}
		a.seenConnByID = shrunk
		shrunkSet := make(map[string]struct{}, len(active))
		for k := range a.connActiveSet {
			shrunkSet[k] = struct{}{}
		}
		a.connActiveSet = shrunkSet
	}
	a.Conns = active
}

func (a *App) prependClosedConn(prev model.Connection) {
	prev.UploadRate, prev.DownloadRate, prev.RateKnown = 0, 0, false
	if len(a.ClosedConns) < maxClosedConns {
		a.ClosedConns = append(a.ClosedConns, model.Connection{})
	}
	copy(a.ClosedConns[1:], a.ClosedConns[:len(a.ClosedConns)-1])
	a.ClosedConns[0] = prev
}

// StartCore attaches to an active management port if reachable, or compiles and launches the active core.
func (a *App) StartCore() {
	if !a.coreOpBusy.CompareAndSwap(false, true) {
		return
	}
	defer a.coreOpBusy.Store(false)

	a.coreOpMu.Lock()
	defer a.coreOpMu.Unlock()

	a.UpdateUI(func() {
		a.CoreStarting = true
		if a.onTrayRefresh != nil {
			a.onTrayRefresh()
		}
	})
	defer a.UpdateUI(func() {
		a.CoreStarting = false
		if a.onTrayRefresh != nil {
			a.onTrayRefresh()
		}
	})

	a.startCoreLocked(true)
}

func (a *App) startCoreLocked(tryAttach bool) {
	if a.shuttingDown.Load() || a.CM.Info().Status == model.CoreRunning {
		return
	}
	if tryAttach && a.TryAttachCore(context.Background()) {
		a.UpdateUI(func() {
			a.Notify(a.Tr("检测到后台核心运行中，已通过管理端口连接", "Connected to running core via Clash API"))
		})
		return
	}

	if _, err := a.PM.PrepareExitProbe(); err != nil {
		a.LogApp("warning", "Exit map probe unavailable, exits are placed by name: "+err.Error())
	}
	runtimePath, compiled, err := a.PM.CompileActive()
	if err != nil {
		a.LogApp("error", "Compile active profile failed: "+err.Error())
		a.UpdateUI(func() {
			a.Notify(a.Tr("配置编译失败: ", "Compile failed: ") + err.Error())
		})
		return
	}
	a.recordActiveMixedPort(compiled, a.PM.Settings())
	if a.shuttingDown.Load() {
		return
	}
	if a.CM.Info().Found {
		settings := a.PM.Settings()
		dataDir := a.PM.DataDir()
		geoCtx, geoCancel := context.WithTimeout(context.Background(), 90*time.Second)
		fetched, geoErr := core.EnsureStartupGeoDatabases(geoCtx, settings, dataDir, func(msg string) {
			a.LogApp("info", msg)
		})
		geoCancel()
		if geoErr != nil {
			a.LogApp("warning", "Startup GeoData download failed (continuing start): "+geoErr.Error())
		}
		if fetched {
			files := core.InspectGeoFiles(settings, dataDir)
			a.UpdateUI(func() {
				a.GeoFiles = files
			})
		}
		if a.shuttingDown.Load() {
			return
		}
	}
	a.UpdateUI(func() {
		a.ReloadRulesFromActiveProfile()
	})
	if err := a.CM.Start(runtimePath); err != nil {
		if a.shuttingDown.Load() {
			return
		}
		a.UpdateUI(func() {
			a.Notify(a.Tr("启动失败: ", "Start failed: ") + err.Error())
		})
		return
	}
	a.UpdateUI(func() {
		a.Notify(a.Tr("Mihomo 核心已启动", "Mihomo core started"))
	})
}

// StopCore terminates the active core (or disconnects if attached to an external core).
func (a *App) StopCore() {
	a.coreOpMu.Lock()
	wasExternal := a.CM.Info().External
	a.CM.Stop()
	a.activeMixedPort.Store(0)
	a.coreOpMu.Unlock()
	a.UpdateUI(func() {
		if wasExternal {
			a.Notify(a.Tr("已断开外部 Mihomo 核心连接", "Disconnected from external Mihomo core"))
		} else {
			a.Notify(a.Tr("Mihomo 核心已停止", "Mihomo core stopped"))
		}
	})
}

// RestartCore compiles and restarts a managed core instance cleanly under lock.
func (a *App) RestartCore() {
	if a.shuttingDown.Load() {
		return
	}
	if !a.coreOpBusy.CompareAndSwap(false, true) {
		return
	}
	defer a.coreOpBusy.Store(false)

	a.coreOpMu.Lock()
	defer a.coreOpMu.Unlock()
	if a.shuttingDown.Load() {
		return
	}

	if a.CM.Info().External {
		a.UpdateUI(func() {
			a.Notify(a.Tr("当前已连接后台外部核心，请先关闭外部进程再由 Livery 启动", "Attached to external core; stop the external process before restarting"))
		})
		return
	}

	a.UpdateUI(func() {
		a.CoreRestarting = true
		if a.onTrayRefresh != nil {
			a.onTrayRefresh()
		}
	})
	defer a.UpdateUI(func() {
		a.CoreRestarting = false
		if a.onTrayRefresh != nil {
			a.onTrayRefresh()
		}
	})

	settings := a.PM.Settings()
	compiled, checkErr := a.PM.RenderActive(settings)
	if checkErr == nil && a.CM.Info().Found {
		checkErr = a.checkCompiledConfig(compiled)
	}
	if checkErr != nil {
		a.LogApp("error", "Restart aborted due to config error: "+checkErr.Error())
		a.UpdateUI(func() {
			a.Notify(a.Tr("配置校验失败，已保持当前核心运行：", "Config check failed; keeping core running: ") + checkErr.Error())
		})
		return
	}

	a.CM.Stop()
	a.startCoreLocked(false)
}

// SetSystemProxy enables or disables the OS system proxy.
func (a *App) SetSystemProxy(enable bool) {
	a.sysproxyMu.Lock()
	defer a.sysproxyMu.Unlock()
	if a.shuttingDown.Load() {
		return
	}

	s := a.PM.Settings()
	port := a.activeEffectiveMixedPort(s)
	var err error
	if enable {
		err = sysproxy.Enable("127.0.0.1", port, s.SystemProxyBypass)
	} else {
		err = sysproxy.Disable()
	}
	if err != nil {
		a.LogApp("error", "System proxy update failed: "+err.Error())
		a.UpdateUI(func() {
			a.Notify(a.Tr("系统代理设置失败: ", "System proxy error: ") + err.Error())
			if a.onTrayRefresh != nil {
				a.onTrayRefresh()
			}
		})
		return
	}
	s.SystemProxyEnabled = enable
	_ = a.PM.SaveSettings(s)
	a.UpdateUI(func() {
		a.SettingsData.SystemProxyEnabled = enable
		if enable {
			a.Notify(fmt.Sprintf(a.Tr("已开启系统代理 (127.0.0.1:%d)", "System proxy enabled (127.0.0.1:%d)"), port))
		} else {
			a.Notify(a.Tr("已关闭系统代理", "System proxy disabled"))
		}
		if a.onTrayRefresh != nil {
			a.onTrayRefresh()
		}
	})
	a.WakeProxyGuard()
}

// SetProxyMode updates proxy mode (rule/global/direct) via Clash API & settings.
func (a *App) SetProxyMode(mode model.ProxyMode) {
	changed := mode != a.SettingsData.ProxyMode
	if changed {
		a.resetQuality()
	}
	a.SettingsData.ProxyMode = mode
	sortGroups(a.Groups, mode)
	_ = a.PM.SaveSettings(a.SettingsData)
	a.RefreshTray()
	if a.CoreInfo.Status == model.CoreRunning {
		if changed {
			if a.exitAutoSelecting {
				a.stopAutoSelecting()
			}
			a.ensureExitRoutes(false)
		}
		go func() {
			_ = a.APIClient().SetMode(context.Background(), mode)
		}()
	}
}

// Shutdown cleans up core, drains proxy guard, disables system proxy, and closes logs before exit.
func (a *App) Shutdown() {
	a.shuttingDown.Store(true)
	a.shutdownOnce.Do(func() {
		a.cancelActiveDownloads()
		a.WakeProxyGuard()
		a.stopStreams()

		info := a.CM.Info()
		s := a.PM.Settings()
		a.CM.Close()
		if info.External {
			terminateOwnedExternalCore(s.ClashAPIPort, a.PM.BinDir(), info.BinaryPath)
		}

		a.sysproxyMu.Lock()
		if s.SystemProxyEnabled {
			_ = sysproxy.Disable()
		}
		a.sysproxyMu.Unlock()

		if a.LogStore != nil {
			_ = a.LogStore.Close()
		}
	})
}

// SelectProxy selects an outbound node inside a selector group, or pins a fixed node on a Mihomo Fallback/URLTest group.
func (a *App) SelectProxy(group, target string) {
	previous, previousFixed := "", ""
	isAuto := false
	closeConnections := false
	for i := range a.Groups {
		if a.Groups[i].Name == group {
			previous = a.Groups[i].Now
			previousFixed = a.Groups[i].Fixed
			isAuto = strings.EqualFold(a.Groups[i].Type, "Fallback") || strings.EqualFold(a.Groups[i].Type, "URLTest")
			if (!isAuto && previous == target) || (isAuto && previousFixed == target) {
				return
			}
			closeConnections = a.SettingsData.CloseConnectionsOnSwitch
			a.resetQuality()
			a.Groups[i].Now = target
			if isAuto {
				a.Groups[i].Fixed = target
			}
			break
		}
	}
	client := a.APIClient()
	go func() {
		ctx := context.Background()
		if err := client.SelectProxy(ctx, group, target); err != nil {
			a.UpdateUI(func() {
				for i := range a.Groups {
					if a.Groups[i].Name == group && a.Groups[i].Now == target {
						a.Groups[i].Now = previous
						if isAuto {
							a.Groups[i].Fixed = previousFixed
						}
						break
					}
				}
				a.Notify(a.Tr("切换节点失败: ", "Switch failed: ") + err.Error())
			})
			return
		}
		if closeConnections {
			if err := client.CloseAllConnections(ctx); err != nil {
				a.UpdateUI(func() {
					a.Notify(a.Tr("节点已切换，断开连接失败: ", "Node switched, but closing connections failed: ") + err.Error())
				})
			}
		}
	}()
}

// UnfixProxy clears a manually pinned node on a Mihomo Fallback/URLTest group so automatic selection resumes.
func (a *App) UnfixProxy(group string) {
	previousFixed := ""
	found := false
	for i := range a.Groups {
		if a.Groups[i].Name == group {
			if a.Groups[i].Fixed == "" {
				return
			}
			previousFixed = a.Groups[i].Fixed
			a.Groups[i].Fixed = ""
			found = true
			break
		}
	}
	if !found {
		return
	}
	client := a.APIClient()
	go func() {
		if err := client.UnfixProxy(context.Background(), group); err != nil {
			a.UpdateUI(func() {
				for i := range a.Groups {
					if a.Groups[i].Name == group && a.Groups[i].Fixed == "" {
						a.Groups[i].Fixed = previousFixed
						break
					}
				}
				a.Notify(a.Tr("取消固定失败: ", "Unpin failed: ") + err.Error())
			})
			return
		}
		a.RequestSnapshotSync()
	}()
}

// IsGroupExpanded returns whether a proxy group accordion card is currently expanded.
func (a *App) IsGroupExpanded(name string) bool {
	if a.ExpandedGroups == nil {
		return false
	}
	return a.ExpandedGroups[name]
}

// OpenGroup shows the proxy group name on the Proxies page, selected and expanded.
func (a *App) OpenGroup(name string) {
	a.SelectedGroup = name
	if a.ExpandedGroups == nil {
		a.ExpandedGroups = make(map[string]bool)
	}
	a.ExpandedGroups[name] = true
	a.Page = PageProxies
}

// ToggleGroupExpanded toggles the expanded state of a proxy group accordion card.
func (a *App) ToggleGroupExpanded(name string) {
	if a.ExpandedGroups == nil {
		a.ExpandedGroups = make(map[string]bool)
	}
	a.ExpandedGroups[name] = !a.ExpandedGroups[name]
}

// SetAllGroupsExpanded expands or collapses all loaded proxy groups.
func (a *App) SetAllGroupsExpanded(expanded bool) {
	if a.ExpandedGroups == nil {
		a.ExpandedGroups = make(map[string]bool)
	}
	for _, g := range a.Groups {
		a.ExpandedGroups[g.Name] = expanded
	}
}

// TestNodeDelay measures latency for a single node.
func (a *App) TestNodeDelay(name string) {
	if n, ok := a.Nodes[name]; ok {
		n.Testing = true
		a.Nodes[name] = n
	}
	client, url, timeout := a.APIClient(), a.SettingsData.DelayTestURL, a.SettingsData.DelayTestTimeoutMs
	go func() {
		d, err := client.TestDelay(context.Background(), name, url, timeout)
		a.UpdateUI(func() {
			if n, ok := a.Nodes[name]; ok {
				n.Testing = false
				if err != nil {
					n.Delay = 0
				} else {
					n.Delay = d
				}
				a.Nodes[name] = n
			}
		})
	}()
}

// TestGroupDelay measures latency for all nodes in a group.
func (a *App) TestGroupDelay(groupName string) {
	for i := range a.Groups {
		if a.Groups[i].Name == groupName {
			a.Groups[i].Testing = true
			for _, member := range a.Groups[i].All {
				if n, ok := a.Nodes[member]; ok {
					n.Testing = true
					a.Nodes[member] = n
				}
			}
			break
		}
	}
	client, url, timeout := a.APIClient(), a.SettingsData.DelayTestURL, a.SettingsData.DelayTestTimeoutMs
	go func() {
		delays, err := client.TestGroupDelay(context.Background(), groupName, url, timeout)
		a.UpdateUI(func() {
			for i := range a.Groups {
				if a.Groups[i].Name == groupName {
					a.Groups[i].Testing = false
					for _, member := range a.Groups[i].All {
						if n, ok := a.Nodes[member]; ok {
							n.Testing = false
							if err == nil {
								if d, exists := delays[member]; exists {
									n.Delay = d
								} else {
									n.Delay = 0
								}
							}
							a.Nodes[member] = n
						}
					}
					break
				}
			}
			if err != nil {
				a.Notify(a.Tr("测速失败: ", "Latency test failed: ") + err.Error())
			}
		})
	}()
}

// ReloadRulesFromActiveProfile invalidates cached rules and refreshes them asynchronously only while viewing the Rules page.
func (a *App) ReloadRulesFromActiveProfile() {
	a.rulesCoreSynced = false
	a.rulesSyncRetryAt = time.Time{}
	if a.Page != PageRules || a.WindowHidden.Load() {
		a.ReleaseRulesView()
		return
	}
	a.startRulesLoadLocked(true)
}

// SetGroups replaces and pre-sorts the active proxy groups slice.
func (a *App) SetGroups(groups []model.ProxyGroup) {
	sortGroups(groups, a.SettingsData.ProxyMode)
	if len(a.Groups) > 0 && (a.QualityChecking() || !a.QualityReport.CheckedAt.IsZero()) && !slices.EqualFunc(a.Groups, groups, func(old, next model.ProxyGroup) bool {
		return old.Name == next.Name && old.Now == next.Now
	}) {
		a.resetQuality()
	}
	a.Groups = groups
	if a.SelectedGroup == "" && len(a.Groups) > 0 {
		a.SelectedGroup = a.Groups[0].Name
	}
}

// ActivePrimaryNode returns the resolved outbound node name for overview display
// according to the active proxy mode (rule, global, or direct).
func (a *App) ActivePrimaryNode() string {
	switch a.SettingsData.ProxyMode {
	case model.ModeDirect:
		return "DIRECT"
	case model.ModeGlobal:
		for _, g := range a.Groups {
			if strings.EqualFold(g.Name, "GLOBAL") {
				if leaf := a.resolveGroupLeaf(g.Name); leaf != "" {
					return leaf
				}
				break
			}
		}
	}

	for _, g := range a.OrderedGroups() {
		if !strings.EqualFold(g.Name, "GLOBAL") {
			if leaf := a.resolveGroupLeaf(g.Name); leaf != "" {
				return leaf
			}
		}
	}
	if len(a.Groups) > 0 {
		if leaf := a.resolveGroupLeaf(a.Groups[0].Name); leaf != "" {
			return leaf
		}
	}
	return "--"
}

// resolveGroupLeaf follows a group's selection through nested groups to the
// underlying leaf outbound name, stopping on empty selections or cycles.
func (a *App) resolveGroupLeaf(start string) string {
	cur := strings.TrimSpace(start)
	if cur == "" {
		return ""
	}
	var visited [8]string
	for step := range len(visited) {
		idx := -1
		for i := range a.Groups {
			if a.Groups[i].Name == cur {
				idx = i
				break
			}
		}
		if idx < 0 {
			return cur
		}
		for i := range step {
			if visited[i] == cur {
				return cur
			}
		}
		visited[step] = cur
		next := strings.TrimSpace(a.Groups[idx].Now)
		if next == "" {
			if step == 0 {
				return ""
			}
			return cur
		}
		cur = next
	}
	return cur
}

// OrderedGroups returns proxy groups prioritized with primary selector groups on top.
func (a *App) OrderedGroups() []model.ProxyGroup {
	return a.Groups
}

func sortGroups(groups []model.ProxyGroup, mode model.ProxyMode) {
	if len(groups) < 2 {
		return
	}
	slices.SortStableFunc(groups, func(a, b model.ProxyGroup) int {
		return cmp.Compare(groupOrderRank(a, mode), groupOrderRank(b, mode))
	})
}

func groupOrderRank(g model.ProxyGroup, mode model.ProxyMode) int {
	if strings.EqualFold(g.Name, "GLOBAL") {
		if mode == model.ModeGlobal {
			return 2
		}
		return 4
	}
	if strings.EqualFold(g.Type, "Selector") {
		name := strings.TrimSpace(g.Name)
		if strings.Contains(name, "选择节点") || strings.Contains(name, "节点选择") {
			return 0
		}
		if name == "默认代理" || name == "手动选择" || name == "手动切换" ||
			strings.EqualFold(name, "proxy") || strings.EqualFold(name, "select") || strings.EqualFold(name, "proxies") {
			return 1
		}
	}
	return 3
}

func detectLocalIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil && !ip4.IsLoopback() {
				return ip4.String()
			}
		}
	}
	return "127.0.0.1"
}

// ModeLabel returns a localized label for a proxy mode.
func (a *App) ModeLabel(m model.ProxyMode) string {
	switch m {
	case model.ModeGlobal:
		return a.Tr("全局", "Global")
	case model.ModeDirect:
		return a.Tr("直连", "Direct")
	default:
		return a.Tr("规则", "Rule")
	}
}

// ActivateProfile switches the active profile and reloads or restarts the core if running.
func (a *App) ActivateProfile(id string) {
	if a.CoreInfo.Status == model.CoreRunning && !a.CoreInfo.External {
		a.activateProfileLiveMihomo(id)
		return
	}
	if err := a.PM.SetActive(id); err != nil {
		a.Notify(err.Error())
		return
	}
	a.SettingsData = a.PM.Settings()
	a.ReloadRulesFromActiveProfile()
	a.RefreshEffectiveFollowSettings()
	a.Notify(a.Tr("已切换配置", "Profile activated"))
	if a.CoreInfo.Status == model.CoreRunning {
		go a.RestartCore()
	}
}

// ImportClashLink adds a subscription opened by the OS to the profile library.
func (a *App) ImportClashLink(raw string) {
	a.SetActivePage(PageProfiles)
	target, name, ok := profile.ParseClashInstallURL(raw)
	if !ok {
		a.Notify(a.Tr("无效的 Clash 订阅导入链接", "Invalid Clash subscription link"))
		return
	}
	for _, p := range a.PM.Profiles() {
		if p.Kind == "remote" && p.URL == target {
			a.Notify(a.Tr("订阅已存在：", "Subscription already exists: ") + p.Name)
			return
		}
	}
	if a.pendingClashImports[target] {
		return
	}
	if a.pendingClashImports == nil {
		a.pendingClashImports = make(map[string]bool)
	}
	a.pendingClashImports[target] = true
	a.Notify(a.Tr("正在导入订阅…", "Importing subscription…"))
	go func() {
		p, err := a.PM.ImportRemote(context.Background(), name, target, "", false)
		a.UpdateUI(func() {
			delete(a.pendingClashImports, target)
			if err != nil {
				a.Notify(a.Tr("订阅导入失败，请检查地址和网络后重试", "Import failed. Check the subscription address and network, then try again."))
				return
			}
			a.Profiles = a.PM.Profiles()
			a.Notify(a.Tr("已导入订阅：", "Subscription imported: ") + p.Name)
		})
	}()
}

// PickLocalProfile opens a file chooser to import a local Mihomo YAML or URI profile.
func (a *App) PickLocalProfile() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: a.win.Load(),
		Title:  a.Tr("选择配置文件 (Mihomo / Clash YAML / URI)", "Select config file (Mihomo / Clash YAML / URI)"),
		Filters: []mygo.FileFilter{
			{Name: "Subscription / Config", Extensions: []string{"yaml", "yml", "txt"}},
		},
	})
	if err != nil || len(paths) == 0 {
		return
	}
	p, err := a.PM.ImportLocal("", paths[0])
	a.UpdateUI(func() {
		if err != nil {
			a.Notify(a.Tr("导入失败: ", "Import failed: ") + err.Error())
			return
		}
		a.Profiles = a.PM.Profiles()
		a.Notify(a.Tr("已导入配置: ", "Imported profile: ") + p.Name)
	})
}

// RefreshProfileAsync updates a remote subscription profile in the background.
func (a *App) RefreshProfileAsync(id string) {
	a.Notify(a.Tr("正在更新订阅...", "Updating subscription..."))
	go func() {
		updated, err := a.PM.RefreshRemote(context.Background(), id)
		if err != nil {
			a.UpdateUI(func() {
				a.Profiles = a.PM.Profiles()
				a.Notify(a.Tr("更新失败: ", "Update failed: ") + err.Error())
			})
			return
		}
		if updated.ID == a.PM.Settings().ActiveProfileID {
			a.applyRefreshedActiveProfile(updated)
			return
		}
		a.UpdateUI(func() {
			a.Profiles = a.PM.Profiles()
			a.Notify(a.Tr("订阅已更新: ", "Updated: ") + updated.Name)
		})
	}()
}

// RefreshAllProfilesAsync updates every remote subscription profile.
func (a *App) RefreshAllProfilesAsync() {
	a.Notify(a.Tr("正在更新全部远程订阅...", "Updating all remote profiles..."))
	go func() {
		count := 0
		activeID := a.PM.Settings().ActiveProfileID
		var refreshedActive *model.Profile
		for _, p := range a.PM.Profiles() {
			if p.Kind == "remote" {
				if updated, err := a.PM.RefreshRemote(context.Background(), p.ID); err == nil {
					count++
					if updated.ID == activeID {
						cp := updated
						refreshedActive = &cp
					}
				}
			}
		}
		if refreshedActive != nil {
			a.applyRefreshedActiveProfile(*refreshedActive)
		}
		a.UpdateUI(func() {
			a.Profiles = a.PM.Profiles()
			a.Notify(fmt.Sprintf(a.Tr("已更新 %d 个订阅", "Updated %d remote profiles"), count))
		})
	}()
}

// OpenProfileEditor loads a profile's YAML into the code editor modal.
func (a *App) OpenProfileEditor(id string) {
	raw, err := a.PM.ReadProfileRaw(id)
	if err != nil {
		a.Notify(err.Error())
		return
	}
	buf := editor.NewBuffer(string(raw))
	buf.SetLanguage(editor.LanguageFor("config.yaml"))
	a.EditorTitle = a.Tr("编辑配置 YAML", "Edit Profile YAML")
	a.EditorKind = EditorProfile
	a.EditingProfileID = id
	a.EditorReadOnly = false
	a.EditorScriptEnabled = false
	a.EditorError = ""
	a.EditorState = &editor.State{Buffer: buf}
	a.ShowEditorModal = true
}

// OpenRuntimePreview loads the compiled runtime config into the read-only code editor modal.
func (a *App) OpenRuntimePreview() {
	compiled, err := a.PM.RenderActive(a.PM.Settings())
	if err != nil {
		a.Notify(err.Error())
		return
	}
	buf := editor.NewBuffer(string(compiled))
	buf.SetLanguage(editor.LanguageFor("runtime.yaml"))
	a.EditorKind = EditorRuntime
	a.EditingProfileID = ""
	a.EditorTitle = a.Tr("编译后的运行时配置 (只读)", "Compiled Runtime Config (Read-Only)")
	a.EditorReadOnly = true
	a.EditorScriptEnabled = false
	a.EditorError = ""
	a.EditorState = &editor.State{Buffer: buf}
	a.ShowEditorModal = true
}

// SaveEditorProfileAsync validates and persists the currently open editor buffer off the UI thread.
func (a *App) SaveEditorProfileAsync() {
	if a.SavingEditor || a.EditorState == nil || a.EditorState.Buffer == nil || a.EditorReadOnly {
		return
	}
	if a.EditorKind == EditorGlobalScript || a.EditorKind == EditorProfileScript {
		a.saveEditorScriptAsync()
		return
	}
	profileID := a.EditingProfileID
	content := []byte(a.EditorState.Buffer.String())
	coreFound := a.CoreInfo.Found
	settings := a.PM.Settings()
	prof, hasProf := a.FindProfile(profileID)

	a.SavingEditor = true
	a.EditorError = ""

	go func() {
		saveErr := profile.ValidateProfileRaw(content)
		if saveErr == nil && coreFound {
			checkBytes := content
			if hasProf {
				compiled, cErr := a.PM.Render(prof, content, settings, profile.RenderOptions{IncludeProbe: false, LogOutput: true})
				if cErr != nil {
					saveErr = cErr
				} else {
					checkBytes = compiled
				}
			}
			if saveErr == nil {
				saveErr = a.checkCompiledConfig(checkBytes)
			}
		}
		if saveErr == nil {
			saveErr = a.PM.WriteProfileRaw(profileID, content)
		}

		a.UpdateUI(func() {
			a.SavingEditor = false
			if saveErr != nil {
				if a.EditingProfileID == profileID {
					a.EditorError = saveErr.Error()
				}
				return
			}
			a.Profiles = a.PM.Profiles()
			if a.EditingProfileID == profileID {
				a.ShowEditorModal = false
			}
			a.Notify(a.Tr("配置已保存", "Profile saved"))
			if profileID == a.SettingsData.ActiveProfileID {
				a.RefreshEffectiveFollowSettings()
				if a.CoreInfo.Status == model.CoreRunning {
					a.ApplyProfileChanges()
				}
			}
		})
	}()
}

// FindProfile returns a profile by ID.
func (a *App) FindProfile(id string) (model.Profile, bool) {
	for _, p := range a.Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return model.Profile{}, false
}

// SavePreference applies the same field edit to disk and the UI, preserving
// unrelated settings that change while the write is in progress.
func (a *App) SavePreference(edit func(*model.AppSettings), applied func()) {
	if a.SavingPreference {
		return
	}
	a.SavingPreference = true
	go func() {
		err := a.PM.UpdateSettings(edit)
		a.UpdateUI(func() {
			a.SavingPreference = false
			if err != nil {
				a.Notify(a.Tr("保存设置失败：", "Could not save settings: ") + err.Error())
				return
			}
			edit(&a.SettingsData)
			if applied != nil {
				applied()
			}
		})
	}()
}

// ApplySettings persists SettingsData and optionally restarts the core.
func (a *App) ApplySettings(restartIfRunning bool) {
	_ = a.PM.SaveSettings(a.SettingsData)
	a.WakeProxyGuard()
	if restartIfRunning && a.CoreInfo.Status == model.CoreRunning {
		go a.RestartCore()
	}
}

// RefreshEffectiveFollowSettings recomputes effective values and script overrides for the
// active profile's "Use profile" settings asynchronously.
func (a *App) RefreshEffectiveFollowSettings() {
	a.effectiveGen++
	gen := a.effectiveGen
	settings := a.PM.Settings()
	go func() {
		eff := a.PM.InspectEffectiveFollowSettings(settings)
		a.UpdateUI(func() {
			if gen != a.effectiveGen {
				return
			}
			a.EffectiveFollow = eff
		})
	}()
}

// SetDNSMode applies a per-profile override to Livery-managed Mihomo configurations.
func (a *App) SetDNSMode(id, mode string) {
	if a.SavingDNSMode || a.IsCoreBusy() {
		return
	}
	a.SavingDNSMode = true
	go func() {
		err := a.PM.SetDNSMode(id, mode)
		a.UpdateUI(func() {
			a.SavingDNSMode = false
			if err != nil {
				a.Notify(a.Tr("保存 DNS 模式失败：", "Could not save DNS mode: ") + err.Error())
				return
			}
			a.Profiles = a.PM.Profiles()
			a.RefreshEffectiveFollowSettings()
			a.Notify(a.Tr("DNS 增强模式已保存", "DNS enhanced mode saved"))
			if a.SettingsData.ActiveProfileID != id || a.CoreInfo.Status != model.CoreRunning {
				return
			}
			a.ApplyProfileChanges()
		})
	}()
}

func (a *App) cancelActiveDownloads() {
	a.downloadMu.Lock()
	a.installGen++
	a.geoGen++
	ic := a.installCancel
	gc := a.geoCancel
	a.installCancel = nil
	a.geoCancel = nil
	a.downloadMu.Unlock()
	if ic != nil {
		ic()
	}
	if gc != nil {
		gc()
	}
}

func (a *App) isCurrentInstallGen(gen uint64) bool {
	a.downloadMu.Lock()
	ok := a.installGen == gen
	a.downloadMu.Unlock()
	return ok
}

func (a *App) isCurrentGeoGen(gen uint64) bool {
	a.downloadMu.Lock()
	ok := a.geoGen == gen
	a.downloadMu.Unlock()
	return ok
}

// DownloadSourceLabel returns a localized short label for src.
func (a *App) DownloadSourceLabel(src model.DownloadSource) string {
	if model.NormalizeDownloadSource(src) == model.DownloadSourceGitHub {
		return a.Tr("GitHub 直连", "GitHub Direct")
	}
	return a.Tr("国内镜像", "CN Mirror")
}

// SetDownloadSource switches the unified Download Source for Mihomo core and GeoIP downloads.
// Any in-flight Mihomo or GeoIP download is immediately canceled and restarted under the new source;
// idle switches persist the preference without restarting a running core.
func (a *App) SetDownloadSource(src model.DownloadSource) {
	src = model.NormalizeDownloadSource(src)
	if model.NormalizeDownloadSource(a.SettingsData.DownloadSource) == src {
		return
	}
	a.SettingsData.DownloadSource = src
	_ = a.PM.SaveSettings(a.SettingsData)

	restartCore := a.InstallingCore
	restartGeo := a.UpdatingGeo
	if restartCore {
		a.startInstallCore(true)
	}
	if restartGeo {
		a.startGeoUpdate(true)
	}

	label := a.DownloadSourceLabel(src)
	if restartCore || restartGeo {
		a.LogApp("info", "Download source changed to "+string(src)+"; restarted active download(s)")
		a.Notify(a.Tr("已切换为"+label+"，正在重新下载...", "Switched to "+label+"; restarting download..."))
		return
	}
	a.Notify(a.Tr("资源下载源已保存："+label, "Download source saved: "+label))
}

// StartInstallCore downloads the latest Mihomo release binary in the background.
// When a custom Mihomo path or directory is configured, it downloads directly to that location.
func (a *App) StartInstallCore() {
	a.startInstallCore(false)
}

var (
	downloadLatestCoreFn   = core.DownloadLatestTo
	downloadGeoDatabasesFn = core.DownloadGeoDatabases
)

func (a *App) startInstallCore(forceRestart bool) {
	if a.InstallingCore && !forceRestart {
		return
	}
	configured := strings.TrimSpace(a.SettingsData.MihomoPath)
	a.SettingsData.MihomoPath = configured
	_ = a.PM.SaveSettings(a.SettingsData)
	targetDir, targetName := core.ResolveCoreDownloadTarget(a.PM.BinDir(), configured)

	settings := a.SettingsData
	src := model.NormalizeDownloadSource(settings.DownloadSource)
	running := a.CoreInfo.Status == model.CoreRunning
	opts := core.CoreDownloadOptions{
		Source:    src,
		MixedPort: a.activeEffectiveMixedPort(settings),
		UseProxy:  running,
	}

	a.downloadMu.Lock()
	prevCancel := a.installCancel
	a.installGen++
	gen := a.installGen
	ctx, cancel := context.WithCancel(context.Background())
	a.installCancel = cancel
	a.downloadMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	a.InstallingCore = true
	a.InstallStatus = a.Tr("正在通过"+a.DownloadSourceLabel(src)+"获取 Mihomo 最新版本...", "Fetching latest Mihomo release via "+a.DownloadSourceLabel(src)+"...")
	go func() {
		binPath, err := downloadLatestCoreFn(ctx, targetDir, targetName, opts, func(msg string) {
			if !a.isCurrentInstallGen(gen) || a.shuttingDown.Load() {
				return
			}
			a.UpdateUI(func() {
				if !a.isCurrentInstallGen(gen) {
					return
				}
				a.InstallStatus = msg
			})
		})
		a.downloadMu.Lock()
		isCurrent := a.installGen == gen
		if isCurrent {
			a.installCancel = nil
		}
		a.downloadMu.Unlock()
		if !isCurrent || a.shuttingDown.Load() {
			return
		}
		a.FreeOSMemoryAsync()
		var refreshedInfo model.CoreInfo
		var activePath string
		if err == nil {
			activePath = strings.TrimSpace(a.PM.Settings().MihomoPath)
			refreshedInfo = a.CM.RefreshBinaryInfo(activePath)
		}
		a.UpdateUI(func() {
			if !a.isCurrentInstallGen(gen) {
				return
			}
			a.InstallingCore = false
			if err != nil {
				a.InstallStatus = a.Tr("下载失败: ", "Download failed: ") + err.Error()
				a.Notify(a.InstallStatus)
				return
			}
			a.SettingsData.MihomoPath = activePath
			_ = a.PM.UpdateSettings(func(s *model.AppSettings) { s.MihomoPath = activePath })
			a.CoreInfo = refreshedInfo
			a.InstallStatus = a.Tr("核心安装成功: ", "Installed: ") + binPath
			switch {
			case a.CoreInfo.Status != model.CoreRunning:
				a.Notify(a.Tr("Mihomo 核心安装成功", "Mihomo core installed"))
			case a.CoreInfo.External:
				a.Notify(a.Tr("Mihomo 核心安装成功；当前连接的是外部核心，重启该核心后才会使用新版本", "Mihomo core installed; the attached external core keeps its version until it is restarted"))
			default:
				// The running process is still the old binary.
				a.Notify(a.Tr("Mihomo 核心安装成功，正在重启以使用新版本", "Mihomo core installed; restarting to use it"))
				go func() {
					a.RestartCore()
					core.RemoveReplacedBinaries(binPath)
				}()
			}
		})
	}()
}

// RefreshGeoStatus refreshes the cached status of local GeoIP/GeoSite files.
func (a *App) RefreshGeoStatus() {
	a.GeoFiles = core.InspectGeoFiles(a.SettingsData, a.PM.DataDir())
}

// ApplyGeoDataDir persists the draft GeoData directory, updates the core manager, and refreshes status.
func (a *App) ApplyGeoDataDir() {
	dir := strings.TrimSpace(a.GeoDataDirDraft)
	a.GeoDataDirDraft = dir
	a.SettingsData.GeoDataDir = dir
	_ = a.PM.SaveSettings(a.SettingsData)
	a.CM.SetGeoDataDir(dir)
	a.RefreshGeoStatus()
	a.Notify(a.Tr("Geo 数据目录已更新", "GeoData directory updated"))
	if a.CoreInfo.Status == model.CoreRunning {
		go a.RestartCore()
	}
}

// StartGeoUpdate downloads GeoIP/GeoSite databases using the configured Download Source.
func (a *App) StartGeoUpdate() {
	a.startGeoUpdate(false)
}

func (a *App) startGeoUpdate(forceRestart bool) {
	if a.UpdatingGeo && !forceRestart {
		return
	}
	a.SettingsData.GeoDataDir = strings.TrimSpace(a.SettingsData.GeoDataDir)
	_ = a.PM.SaveSettings(a.SettingsData)
	a.CM.SetGeoDataDir(a.SettingsData.GeoDataDir)
	settings := a.SettingsData
	settings.MixedPort = a.activeEffectiveMixedPort(settings)
	src := model.NormalizeDownloadSource(settings.DownloadSource)
	running := a.CoreInfo.Status == model.CoreRunning
	dataDir := a.PM.DataDir()

	a.downloadMu.Lock()
	prevCancel := a.geoCancel
	a.geoGen++
	gen := a.geoGen
	ctx, cancel := context.WithCancel(context.Background())
	a.geoCancel = cancel
	a.downloadMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	a.UpdatingGeo = true
	a.GeoStatus = a.Tr("正在通过"+a.DownloadSourceLabel(src)+"更新 GeoIP 数据库...", "Updating GeoIP databases via "+a.DownloadSourceLabel(src)+"...")
	nets := a.exitNet

	go func() {
		if nets != nil {
			nets.Close()
		}
		files, err := downloadGeoDatabasesFn(ctx, settings, dataDir, running, func(msg string) {
			if !a.isCurrentGeoGen(gen) || a.shuttingDown.Load() {
				return
			}
			a.UpdateUI(func() {
				if !a.isCurrentGeoGen(gen) {
					return
				}
				a.GeoStatus = msg
			})
		})
		a.downloadMu.Lock()
		isCurrent := a.geoGen == gen
		if isCurrent {
			a.geoCancel = nil
		}
		a.downloadMu.Unlock()
		if !isCurrent || a.shuttingDown.Load() {
			return
		}
		a.FreeOSMemoryAsync()
		a.UpdateUI(func() {
			if !a.isCurrentGeoGen(gen) {
				return
			}
			a.UpdatingGeo = false
			a.GeoFiles = files
			if err != nil {
				a.GeoStatus = a.Tr("更新失败: ", "Update failed: ") + err.Error()
				a.LogApp("error", "GeoIP update failed: "+err.Error())
				a.Notify(a.GeoStatus)
				return
			}
			a.LogApp("info", "GeoIP/GeoSite databases downloaded to "+core.EffectiveGeoDataDir(settings, dataDir))
			a.GeoStatus = a.Tr("GeoIP 数据库更新完成", "GeoIP databases updated")
			a.Notify(a.GeoStatus)
			if a.CoreInfo.Status == model.CoreRunning && !a.CoreInfo.External {
				a.ApplyProfileChanges()
			}
		})
	}()
}

// OpenFolderInOS reveals a folder in the OS file manager.
func OpenFolderInOS(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o755)
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("explorer", dir).Start()
	case "darwin":
		_ = exec.Command("open", dir).Start()
	default:
		_ = exec.Command("xdg-open", dir).Start()
	}
}

// SaveCorePath persists the configured Mihomo binary path and refreshes binary version info off the UI thread.
func (a *App) SaveCorePath(path, notifyMsg string) {
	cleaned := strings.TrimSpace(path)
	if err := a.PM.UpdateSettings(func(s *model.AppSettings) { s.MihomoPath = cleaned }); err != nil {
		a.Notify(err.Error())
		return
	}
	a.MihomoPathDraft = cleaned
	a.SettingsData.MihomoPath = cleaned
	if notifyMsg != "" {
		a.Notify(notifyMsg)
	}
	go func() {
		info := a.CM.RefreshBinaryInfo(cleaned)
		if a.shuttingDown.Load() {
			return
		}
		a.UpdateUI(func() {
			if strings.TrimSpace(a.SettingsData.MihomoPath) == cleaned {
				a.CoreInfo = info
			}
		})
	}()
}

// RefreshProxiesAsync fetches /proxies off the UI thread and updates state only while visible and running.
func (a *App) RefreshProxiesAsync() {
	if a.CoreInfo.Status != model.CoreRunning || a.WindowHidden.Load() || a.shuttingDown.Load() {
		return
	}
	client := a.APIClient()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		groups, nodes, probe, err := client.GetProxies(ctx)
		if err != nil || a.WindowHidden.Load() || a.shuttingDown.Load() {
			return
		}
		a.UpdateUI(func() {
			if a.WindowHidden.Load() || a.CoreInfo.Status != model.CoreRunning {
				return
			}
			a.SetGroups(groups)
			a.Nodes = nodes
			a.exitProbeReady = probe
			a.ensureExitRoutes(false)
		})
	}()
}

// ToggleCustomRule updates a custom rule's enabled flag asynchronously via SavePreference.
func (a *App) ToggleCustomRule(id string, enabled bool) {
	a.SavePreference(func(s *model.AppSettings) {
		for i := range s.CustomRules {
			if s.CustomRules[i].ID == id {
				s.CustomRules[i].Enabled = enabled
				break
			}
		}
	}, func() {
		a.ReloadRulesFromActiveProfile()
		a.ApplyProfileChanges()
	})
}

// DeleteCustomRule removes a custom rule by ID asynchronously via SavePreference.
func (a *App) DeleteCustomRule(id string) {
	a.SavePreference(func(s *model.AppSettings) {
		s.CustomRules = slices.DeleteFunc(s.CustomRules, func(r model.CustomRule) bool {
			return r.ID == id
		})
	}, func() {
		a.ReloadRulesFromActiveProfile()
		a.ApplyProfileChanges()
	})
}

// DeleteCustomRuleAt removes a custom rule at index idx and reloads rules/core.
func (a *App) DeleteCustomRuleAt(idx int) {
	if idx < 0 || idx >= len(a.SettingsData.CustomRules) {
		return
	}
	a.DeleteCustomRule(a.SettingsData.CustomRules[idx].ID)
}

// AppUpdateState summarizes OTA update availability and preferences for UI/tray rendering.
type AppUpdateState struct {
	Supported          bool
	AutomaticChecks    bool
	AutomaticDownloads bool
	AvailableVersion   string
	LastCheck          time.Time
}

// AppUpdateHooks connects App to the MyGo updater plugin without coupling unit tests to plugin registration.
type AppUpdateHooks struct {
	State                 func() AppUpdateState
	CheckForUpdates       func()
	SetAutomaticChecks    func(bool)
	SetAutomaticDownloads func(bool)
	SetPrereleases        func(bool)
}

// SetAppUpdateHooks registers OTA callbacks and initializes current update state.
func (a *App) SetAppUpdateHooks(h AppUpdateHooks) {
	a.updateHooks = h
	if h.SetPrereleases != nil {
		h.SetPrereleases(a.SettingsData.UpdatePrereleases)
	}
	if h.State != nil {
		a.AppUpdate = h.State()
	}
}

// RefreshAppUpdateState reloads OTA update state from the updater plugin and refreshes UI/tray.
func (a *App) RefreshAppUpdateState() {
	if a.updateHooks.State == nil {
		return
	}
	st := a.updateHooks.State()
	a.UpdateUI(func() {
		a.AppUpdate = st
		a.RefreshTray()
	})
}

// CheckAppUpdates opens the native OTA update window and checks for new releases.
func (a *App) CheckAppUpdates() {
	if a.updateHooks.CheckForUpdates == nil {
		a.Notify(a.Tr("当前运行环境未启用应用更新器", "App updater is not active"))
		return
	}
	a.updateHooks.CheckForUpdates()
}

// SetUpdateAutomaticChecks toggles periodic background OTA update checks.
func (a *App) SetUpdateAutomaticChecks(on bool) {
	a.AppUpdate.AutomaticChecks = on
	if a.updateHooks.SetAutomaticChecks != nil {
		a.updateHooks.SetAutomaticChecks(on)
	}
	a.RefreshAppUpdateState()
}

// SetUpdateAutomaticDownloads toggles automatic background download and install of updates.
func (a *App) SetUpdateAutomaticDownloads(on bool) {
	a.AppUpdate.AutomaticDownloads = on
	if a.updateHooks.SetAutomaticDownloads != nil {
		a.updateHooks.SetAutomaticDownloads(on)
	}
	a.RefreshAppUpdateState()
}

// SetUpdatePrereleases toggles receiving pre-release builds for OTA updates.
func (a *App) SetUpdatePrereleases(on bool) {
	a.SettingsData.UpdatePrereleases = on
	_ = a.PM.SaveSettings(a.SettingsData)
	if a.updateHooks.SetPrereleases != nil {
		a.updateHooks.SetPrereleases(on)
	}
}
