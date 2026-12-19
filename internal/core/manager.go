package core

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bihua-university/livery/internal/model"
)

// Manager supervises the Mihomo subprocess or delegates it to the Windows Core Service when available.
type Manager struct {
	mu          sync.Mutex
	binDir      string
	workDir     string
	geoDataDir  string
	customPath  string
	service     ServiceBackend
	cmd         *exec.Cmd
	svcSession  ServiceSession
	cancel      context.CancelFunc
	waitDone    chan struct{}
	guard       *processGuard
	startCancel context.CancelFunc
	closed      bool
	info        model.CoreInfo
	onState     func(model.CoreInfo)
	onLog       func(model.LogEntry)
	stopping    bool
	lastErrLine string
}

// NewManager creates a Mihomo core supervisor.
func NewManager(binDir, workDir string, onState func(model.CoreInfo), onLog func(model.LogEntry)) *Manager {
	return NewManagerWithConfig("", "", binDir, workDir, onState, onLog)
}

// NewManagerWithConfig creates a Mihomo core supervisor preconfigured with custom paths
// so startup probes the binary only once.
func NewManagerWithConfig(customPath, geoDataDir, binDir, workDir string, onState func(model.CoreInfo), onLog func(model.LogEntry)) *Manager {
	geo := strings.TrimSpace(geoDataDir)
	if geo != "" {
		geo = filepath.Clean(geo)
	}
	m := &Manager{
		binDir:     binDir,
		workDir:    workDir,
		geoDataDir: geo,
		service:    defaultServiceBackend(),
		onState:    onState,
		onLog:      onLog,
		info: model.CoreInfo{
			Status:     model.CoreStopped,
			IsElevated: IsElevated(),
		},
	}
	m.RefreshBinaryInfo(customPath)
	return m
}

// SetServiceBackend overrides the Core Service backend (nil restores the platform default).
func (m *Manager) SetServiceBackend(b ServiceBackend) {
	if b == nil {
		b = defaultServiceBackend()
	}
	m.mu.Lock()
	m.service = b
	m.mu.Unlock()
}

func (m *Manager) serviceBackend() ServiceBackend {
	m.mu.Lock()
	b := m.service
	m.mu.Unlock()
	if b == nil {
		return defaultServiceBackend()
	}
	return b
}

// InspectService returns the current availability and version status of the Core Service.
func (m *Manager) InspectService() model.ServiceInfo {
	return m.serviceBackend().Inspect()
}

// InstallService installs or upgrades and starts the Windows Core Service via UAC.
func (m *Manager) InstallService(ctx context.Context) error {
	return m.serviceBackend().Install(ctx)
}

// StartService starts an already-installed Windows Core Service via UAC.
func (m *Manager) StartService(ctx context.Context) error {
	return m.serviceBackend().Start(ctx)
}

// UninstallService stops and removes the Windows Core Service via UAC.
func (m *Manager) UninstallService(ctx context.Context) error {
	return m.serviceBackend().Uninstall(ctx)
}

// CoreServiceMemory queries the Core Service for the running core's private working set bytes.
func (m *Manager) CoreServiceMemory(ctx context.Context) int64 {
	return m.serviceBackend().CoreMemory(ctx)
}

// Info returns a snapshot of the current core status.
func (m *Manager) Info() model.CoreInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.info
}

// SetGeoDataDir configures a custom GeoData/working directory for core execution (blank = default).
func (m *Manager) SetGeoDataDir(dir string) {
	trimmed := strings.TrimSpace(dir)
	if trimmed != "" {
		trimmed = filepath.Clean(trimmed)
	}
	m.mu.Lock()
	m.geoDataDir = trimmed
	m.mu.Unlock()
}

// RefreshBinaryInfo resolves the Mihomo binary path and queries its version.
func (m *Manager) RefreshBinaryInfo(customPath string) model.CoreInfo {
	m.mu.Lock()
	m.customPath = strings.TrimSpace(customPath)
	cp := m.customPath
	m.mu.Unlock()

	binPath, found := m.resolveBinary(cp)
	version := ""
	if found {
		version = probeVersion(binPath)
	}

	m.mu.Lock()
	m.info.BinaryPath = binPath
	m.info.Found = found
	m.info.Version = version
	m.info.IsElevated = IsElevated()
	snap := m.info
	m.mu.Unlock()
	m.emitState(snap)
	return snap
}

var disableLocalBinaries bool // Set only by the E2E automation build.

func (m *Manager) resolveBinary(custom string) (string, bool) {
	if disableLocalBinaries {
		return "", false
	}
	names := binaryNames()
	custom = strings.TrimSpace(custom)
	if custom != "" {
		if st, err := os.Stat(custom); err == nil {
			if !st.IsDir() {
				return custom, true
			}
			for _, name := range names {
				cand := filepath.Join(custom, name)
				if fst, err := os.Stat(cand); err == nil && !fst.IsDir() {
					return cand, true
				}
			}
		} else if p, err := exec.LookPath(custom); err == nil {
			return p, true
		}
	}
	var dirs []string
	dirs = append(dirs, m.binDir, m.workDir)
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		for _, name := range names {
			cand := filepath.Join(d, name)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand, true
			}
		}
	}
	for _, name := range names {
		if p, err := exec.LookPath(name); err == nil {
			return p, true
		}
	}
	return "", false
}

func probeVersion(binPath string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, "-v")
	configureCommand(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return parseVersionOutput(string(out))
}

func parseVersionOutput(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) == 0 {
		return ""
	}
	for _, field := range strings.Fields(lines[0]) {
		if strings.HasPrefix(field, "v") && len(field) > 1 && field[1] >= '0' && field[1] <= '9' {
			return strings.TrimPrefix(field, "v")
		}
	}
	return strings.TrimSpace(lines[0])
}

func (m *Manager) mihomoWorkDir() string {
	m.mu.Lock()
	custom := m.geoDataDir
	base := m.workDir
	m.mu.Unlock()
	return ResolveGeoDataDir(base, custom)
}

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

func stripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	return ansiPattern.ReplaceAllString(s, "")
}

func (m *Manager) emitLog(level, msg string) {
	if m.onLog == nil {
		return
	}
	msg = strings.TrimSpace(stripANSI(msg))
	if msg == "" {
		return
	}
	m.onLog(model.LogEntry{
		Time:    time.Now(),
		Level:   level,
		Source:  "mihomo",
		Message: msg,
	})
}

// CheckConfig validates config syntax & schema using the Mihomo binary.
func (m *Manager) CheckConfig(configPath string) error {
	return m.checkConfigContext(context.Background(), configPath)
}

func (m *Manager) checkConfigContext(parent context.Context, configPath string) error {
	info := m.Info()
	if !info.Found {
		return errors.New("Mihomo binary not found")
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()

	homeDir := m.mihomoWorkDir()
	_ = os.MkdirAll(homeDir, 0o755)
	cmd := exec.CommandContext(ctx, info.BinaryPath, "-t", "-d", homeDir, "-f", configPath)
	configureCommand(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(stripANSI(string(out)))
		if msg == "" {
			msg = err.Error()
		}
		for _, line := range strings.Split(msg, "\n") {
			m.emitLog("error", line)
		}
		return errors.New(msg)
	}
	return nil
}

// Start launches Mihomo with the compiled runtime config file.
func (m *Manager) Start(configPath string) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("core manager is shutting down")
	}
	m.mu.Unlock()

	m.Stop()

	startCtx, startCancel := context.WithCancel(context.Background())
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		startCancel()
		return errors.New("core manager is shutting down")
	}
	m.startCancel = startCancel
	cp := m.customPath
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.startCancel = nil
		m.mu.Unlock()
		startCancel()
	}()

	info := m.RefreshBinaryInfo(cp)
	if !info.Found {
		err := errors.New("Mihomo binary not found; configure Mihomo Path or download Mihomo in Settings")
		m.emitLog("error", err.Error())
		m.setError(err.Error())
		return err
	}

	m.emitLog("info", fmt.Sprintf("Checking config: %s", configPath))
	if err := m.checkConfigContext(startCtx, configPath); err != nil {
		if m.isClosed() {
			return errors.New("core manager is shutting down")
		}
		m.setError(err.Error())
		return err
	}

	if svc := m.serviceBackend(); svc.Inspect().State == model.ServiceRunning {
		return m.startViaService(startCtx, svc, info, configPath)
	}

	ctx, cancel := context.WithCancel(context.Background())
	homeDir := m.mihomoWorkDir()
	_ = os.MkdirAll(homeDir, 0o755)
	cmd := exec.CommandContext(ctx, info.BinaryPath, "-d", homeDir, "-f", configPath)
	configureCommand(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		m.setError(err.Error())
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		m.setError(err.Error())
		return err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		return errors.New("core manager is shutting down")
	}
	m.info.Status = model.CoreStarting
	m.info.ManagedByService = false
	m.info.LastError = ""
	m.info.RuntimePath = configPath
	m.stopping = false
	m.lastErrLine = ""
	m.mu.Unlock()
	m.emitState(m.Info())

	if err := cmd.Start(); err != nil {
		cancel()
		m.emitLog("error", fmt.Sprintf("Failed to start Mihomo: %v", err))
		m.setError(err.Error())
		return err
	}
	guard := attachProcessGuard(cmd)

	waitDone := make(chan struct{})
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		terminateProcessForce(cmd, guard)
		cancel()
		_ = cmd.Wait()
		guard.Close()
		return errors.New("core manager is shutting down")
	}
	m.cmd = cmd
	m.svcSession = nil
	m.cancel = cancel
	m.waitDone = waitDone
	m.guard = guard
	m.info.Status = model.CoreRunning
	m.info.External = false
	m.info.ManagedByService = false
	m.info.PID = cmd.Process.Pid
	m.info.StartedAt = time.Now()
	m.info.LastError = ""
	snap := m.info
	m.mu.Unlock()

	m.emitLog("info", fmt.Sprintf("Mihomo %s started (PID %d)", info.Version, cmd.Process.Pid))
	m.emitState(snap)

	var logWG sync.WaitGroup
	logWG.Add(2)
	go func() {
		defer logWG.Done()
		m.pipeLogs(stdout, "info")
	}()
	go func() {
		defer logWG.Done()
		m.pipeLogs(stderr, "warning")
	}()

	go func(c *exec.Cmd, g *processGuard, wd chan struct{}) {
		defer close(wd)
		defer g.Close()
		logWG.Wait()
		waitErr := c.Wait()
		m.mu.Lock()
		// Ignore exit if a newer process has replaced this one.
		if m.cmd != c {
			m.mu.Unlock()
			return
		}
		wasStopping := m.stopping || m.closed
		errDetail := m.lastErrLine
		m.cmd = nil
		m.cancel = nil
		m.waitDone = nil
		m.guard = nil
		m.info.PID = 0
		var logLevel, logMsg string
		if wasStopping || waitErr == nil {
			m.info.Status = model.CoreStopped
			logLevel = "info"
			logMsg = "Mihomo stopped"
		} else {
			m.info.Status = model.CoreError
			if errDetail != "" {
				m.info.LastError = errDetail
			} else {
				m.info.LastError = waitErr.Error()
			}
			logLevel = "error"
			logMsg = "Mihomo exited unexpectedly: " + waitErr.Error()
		}
		snap := m.info
		m.mu.Unlock()

		m.emitLog(logLevel, logMsg)
		m.emitState(snap)
	}(cmd, guard, waitDone)

	return nil
}

func (m *Manager) startViaService(
	startCtx context.Context,
	svc ServiceBackend,
	info model.CoreInfo,
	configPath string,
) error {
	workDir := m.mihomoWorkDir()
	_ = os.MkdirAll(workDir, 0o755)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("core manager is shutting down")
	}
	m.info.Status = model.CoreStarting
	m.info.ManagedByService = true
	m.info.External = false
	m.info.LastError = ""
	m.info.RuntimePath = configPath
	m.stopping = false
	m.lastErrLine = ""
	m.mu.Unlock()
	m.emitState(m.Info())

	sess, err := svc.StartCore(startCtx, ServiceStartRequest{
		BinaryPath: info.BinaryPath,
		ConfigPath: configPath,
		WorkDir:    workDir,
	}, func(stream, line string) {
		defaultLevel := "info"
		if stream == "stderr" {
			defaultLevel = "warning"
		}
		m.handleLogLine(line, defaultLevel)
	})
	if err != nil {
		if m.isClosed() {
			return errors.New("core manager is shutting down")
		}
		m.emitLog("error", fmt.Sprintf("Failed to start Mihomo via Core Service: %v", err))
		m.setError(err.Error())
		return err
	}

	waitDone := make(chan struct{})
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = sess.Stop()
		return errors.New("core manager is shutting down")
	}
	m.cmd = nil
	m.svcSession = sess
	m.cancel = nil
	m.waitDone = waitDone
	m.guard = nil
	m.info.Status = model.CoreRunning
	m.info.External = false
	m.info.ManagedByService = true
	m.info.PID = sess.PID()
	m.info.StartedAt = time.Now()
	m.info.LastError = ""
	snap := m.info
	m.mu.Unlock()

	m.emitLog("info", fmt.Sprintf("Mihomo %s started via Core Service (PID %d)", info.Version, sess.PID()))
	m.emitState(snap)

	go func(s ServiceSession, wd chan struct{}) {
		defer close(wd)
		exit := s.Wait()
		m.mu.Lock()
		if m.svcSession != s {
			m.mu.Unlock()
			return
		}
		wasStopping := m.stopping || m.closed
		errDetail := m.lastErrLine
		m.svcSession = nil
		m.waitDone = nil
		m.info.PID = 0
		m.info.ManagedByService = false
		var logLevel, logMsg string
		if wasStopping || exit.Stopped || (exit.HasCode && exit.Code == 0) {
			m.info.Status = model.CoreStopped
			logLevel = "info"
			logMsg = "Mihomo stopped"
		} else {
			m.info.Status = model.CoreError
			detail := cmp.Or(exit.LastError, errDetail)
			if detail == "" {
				if exit.HasCode {
					detail = fmt.Sprintf("exit status %d", exit.Code)
				} else {
					detail = "core service session closed unexpectedly"
				}
			}
			m.info.LastError = detail
			logLevel = "error"
			logMsg = "Mihomo exited unexpectedly: " + detail
		}
		snap := m.info
		m.mu.Unlock()

		m.emitLog(logLevel, logMsg)
		m.emitState(snap)
	}(sess, waitDone)

	return nil
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// AttachExternal marks the core as running by connecting to an already-active external Clash API instance.
func (m *Manager) AttachExternal(version, endpoint string) {
	m.mu.Lock()
	if m.cmd != nil || m.svcSession != nil || m.closed {
		m.mu.Unlock()
		return
	}
	m.info.Status = model.CoreRunning
	m.info.External = true
	m.info.ManagedByService = false
	m.info.PID = 0
	m.info.StartedAt = time.Now()
	m.info.LastError = ""
	if strings.TrimSpace(version) != "" {
		m.info.Version = strings.TrimSpace(version)
	}
	snap := m.info
	m.mu.Unlock()
	m.emitLog("info", fmt.Sprintf("Attached to existing Mihomo core via Clash API (%s, v%s)", endpoint, snap.Version))
	m.emitState(snap)
}

// DetachExternal transitions an attached external core state back to stopped without killing external processes.
func (m *Manager) DetachExternal() {
	m.mu.Lock()
	if m.cmd != nil || !m.info.External {
		m.mu.Unlock()
		return
	}
	m.info.Status = model.CoreStopped
	m.info.External = false
	m.info.PID = 0
	snap := m.info
	m.mu.Unlock()
	m.emitLog("info", "Disconnected from external Mihomo core")
	m.emitState(snap)
}

// Close permanently shuts down the manager, cancels any in-flight start, and terminates any running core process.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	startCancel := m.startCancel
	m.mu.Unlock()
	if startCancel != nil {
		startCancel()
	}
	m.Stop()
}

// Stop terminates the running core process cleanly, or detaches if external.
func (m *Manager) Stop() {
	m.mu.Lock()
	cmd := m.cmd
	sess := m.svcSession
	cancel := m.cancel
	waitDone := m.waitDone
	guard := m.guard
	if sess != nil {
		m.stopping = true
		m.mu.Unlock()

		_ = sess.Stop()
		if waitDone != nil {
			select {
			case <-waitDone:
				return
			case <-time.After(2 * time.Second):
			}
		}

		m.mu.Lock()
		if m.svcSession == sess {
			m.svcSession = nil
			m.waitDone = nil
			m.info.PID = 0
			m.info.ManagedByService = false
			m.info.Status = model.CoreStopped
			snap := m.info
			m.mu.Unlock()
			m.emitLog("info", "Mihomo stopped")
			m.emitState(snap)
			return
		}
		m.mu.Unlock()
		return
	}
	if cmd == nil {
		wasExternal := m.info.External
		m.info.Status = model.CoreStopped
		m.info.External = false
		m.info.ManagedByService = false
		m.info.PID = 0
		snap := m.info
		m.mu.Unlock()
		if wasExternal {
			m.emitLog("info", "Disconnected from external Mihomo core")
		}
		m.emitState(snap)
		return
	}
	m.stopping = true
	m.mu.Unlock()

	if terminateProcessGraceful(cmd) && waitDone != nil {
		select {
		case <-waitDone:
			guard.Close()
			return
		case <-time.After(2 * time.Second):
		}
	}

	if cancel != nil {
		cancel()
	}
	terminateProcessForce(cmd, guard)
	if waitDone != nil {
		select {
		case <-waitDone:
			guard.Close()
			return
		case <-time.After(2 * time.Second):
		}
	}
	guard.Close()

	m.mu.Lock()
	if m.cmd == cmd {
		m.cmd = nil
		m.cancel = nil
		m.waitDone = nil
		m.guard = nil
		m.info.PID = 0
		m.info.Status = model.CoreStopped
		snap := m.info
		m.mu.Unlock()
		m.emitLog("info", "Mihomo stopped")
		m.emitState(snap)
		return
	}
	m.mu.Unlock()
}

func (m *Manager) setError(msg string) {
	m.mu.Lock()
	m.info.Status = model.CoreError
	m.info.External = false
	m.info.ManagedByService = false
	m.info.LastError = msg
	m.info.PID = 0
	snap := m.info
	m.mu.Unlock()
	m.emitState(snap)
}

func (m *Manager) emitState(info model.CoreInfo) {
	if m.onState != nil {
		m.onState(info)
	}
}

func (m *Manager) pipeLogs(r io.Reader, defaultLevel string) {
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 32*1024)
	scanner.Buffer(buf, 512*1024)
	for scanner.Scan() {
		m.handleLogLine(scanner.Text(), defaultLevel)
	}
}

func (m *Manager) handleLogLine(raw, defaultLevel string) {
	line := strings.TrimSpace(stripANSI(raw))
	if line == "" {
		return
	}
	level := defaultLevel
	lower := strings.ToLower(line)
	switch {
	case strings.Contains(lower, "error") || strings.Contains(lower, "fatal"):
		level = "error"
	case strings.Contains(lower, "warn"):
		level = "warning"
	case strings.Contains(lower, "debug"):
		level = "debug"
	case strings.Contains(lower, "info"):
		level = "info"
	}
	if level == "error" {
		m.mu.Lock()
		m.lastErrLine = line
		m.mu.Unlock()
	}
	m.emitLog(level, line)
}
