//go:build windows

package core

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/bihua-university/livery/internal/model"
)

const (
	seeMaskNoCloseProcess = 0x00000040
	swHide                = 0
	errorCancelled        = syscall.Errno(1223)
	errorPipeBusy         = syscall.Errno(231)
)

var (
	shellExecuteExW = shell32.NewProc("ShellExecuteExW")
	waitNamedPipeW  = kernel32.NewProc("WaitNamedPipeW")
)

type shellExecuteInfoW struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

type svcRequest struct {
	Op         string `json:"op"`
	BinaryPath string `json:"binary_path,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`
	WorkDir    string `json:"work_dir,omitempty"`
}

type svcResponse struct {
	Event           string `json:"event"`
	ProtocolVersion int    `json:"protocol_version"`
	ServiceVersion  string `json:"service_version"`
	Running         bool   `json:"running"`
	PID             int    `json:"pid"`
	MemoryBytes     int64  `json:"memory_bytes"`
	LastError       string `json:"last_error"`
	Message         string `json:"message"`
	Stream          string `json:"stream"`
	Line            string `json:"line"`
	Code            *int   `json:"code"`
	Stopped         bool   `json:"stopped"`
}

type windowsServiceBackend struct {
	pipeName string

	verMu          sync.Mutex
	cachedExe      string
	cachedModTime  time.Time
	cachedSize     int64
	cachedVersion  string
}

func defaultServiceBackend() ServiceBackend {
	return &windowsServiceBackend{pipeName: ServicePipeName}
}

func (b *windowsServiceBackend) Inspect() model.ServiceInfo {
	if disableHostService {
		return model.ServiceInfo{State: model.ServiceNotInstalled}
	}
	bundledPath := bundledServiceExePath()
	bundledVer := ""
	if bundledPath != "" {
		bundledVer = b.probeBundledVersion(bundledPath)
	}
	info := model.ServiceInfo{
		State:          model.ServiceNotInstalled,
		BundledFound:   bundledPath != "",
		BundledVersion: bundledVer,
	}

	scmState, err := queryWindowsServiceState(ServiceName)
	if err != nil {
		info.LastError = err.Error()
		return info
	}
	info.State = scmState
	if scmState != model.ServiceRunning {
		return info
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	resp, err := b.callControl(ctx, svcRequest{Op: "version"})
	if err != nil {
		info.State = model.ServiceStopped
		info.LastError = err.Error()
		return info
	}
	if resp.Event == "error" {
		info.State = model.ServiceStopped
		info.LastError = resp.Message
		return info
	}
	info.Version = resp.ServiceVersion
	info.ProtocolVersion = resp.ProtocolVersion
	if resp.ProtocolVersion != ServiceProtocolVersion {
		info.State = model.ServiceOutdated
		info.UpdateAvailable = info.BundledFound
		return info
	}
	info.UpdateAvailable = serviceVersionsDiffer(resp.ServiceVersion, bundledVer)
	return info
}

func (b *windowsServiceBackend) Install(ctx context.Context) error {
	bundled := bundledServiceExePath()
	if bundled == "" {
		return ErrServiceBinaryMissing
	}
	if err := runElevatedServiceHelper(ctx, bundled, "install"); err != nil {
		return err
	}
	return b.waitPipeReady(ctx)
}

func (b *windowsServiceBackend) Start(ctx context.Context) error {
	exe := installedServiceExePath()
	if _, err := os.Stat(exe); err != nil {
		exe = bundledServiceExePath()
	}
	if exe == "" {
		return ErrServiceBinaryMissing
	}
	if err := runElevatedServiceHelper(ctx, exe, "start"); err != nil {
		return err
	}
	return b.waitPipeReady(ctx)
}

func (b *windowsServiceBackend) waitPipeReady(ctx context.Context) error {
	deadline := time.Now().Add(3 * time.Second)
	var lastErr error
	for {
		callCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		resp, err := b.callControl(callCtx, svcRequest{Op: "version"})
		cancel()
		if err == nil && resp.Event == "ok" {
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) || ctx.Err() != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return lastErr
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (b *windowsServiceBackend) Uninstall(ctx context.Context) error {
	// Prefer the bundled copy so the installed binary in %ProgramData% can be deleted immediately.
	exe := bundledServiceExePath()
	if exe == "" {
		exe = installedServiceExePath()
		if _, err := os.Stat(exe); err != nil {
			return ErrServiceBinaryMissing
		}
	}
	return runElevatedServiceHelper(ctx, exe, "uninstall")
}

func (b *windowsServiceBackend) StopCore(ctx context.Context) error {
	resp, err := b.callControl(ctx, svcRequest{Op: "stop"})
	if err != nil {
		return err
	}
	if resp.Event == "error" {
		return errors.New(resp.Message)
	}
	return nil
}

func (b *windowsServiceBackend) CoreMemory(ctx context.Context) int64 {
	resp, err := b.callControl(ctx, svcRequest{Op: "status"})
	if err != nil || resp.Event != "ok" || !resp.Running {
		return 0
	}
	return resp.MemoryBytes
}

func (b *windowsServiceBackend) StartCore(
	ctx context.Context,
	req ServiceStartRequest,
	onLog func(stream, line string),
) (ServiceSession, error) {
	handle, err := dialNamedPipe(ctx, b.pipeName)
	if err != nil {
		return nil, err
	}

	payload, err := json.Marshal(svcRequest{
		Op:         "start",
		BinaryPath: req.BinaryPath,
		ConfigPath: req.ConfigPath,
		WorkDir:    req.WorkDir,
	})
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}
	payload = append(payload, '\n')
	if err := writeAllHandle(handle, payload); err != nil {
		_ = windows.CloseHandle(handle)
		return nil, err
	}

	file := os.NewFile(uintptr(handle), b.pipeName)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 32*1024), 512*1024)

	type firstResult struct {
		resp svcResponse
		err  error
	}
	firstCh := make(chan firstResult, 1)
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		if !scanner.Scan() {
			err := scanner.Err()
			if err == nil {
				err = errors.New("core service closed pipe before startup confirmation")
			}
			firstCh <- firstResult{err: err}
			return
		}
		var resp svcResponse
		if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
			firstCh <- firstResult{err: fmt.Errorf("invalid core service response: %w", err)}
			return
		}
		firstCh <- firstResult{resp: resp}
	}()

	var first firstResult
	select {
	case first = <-firstCh:
	case <-ctx.Done():
		cancelPipeUntilDone(handle, firstDone)
		<-firstCh
		_ = file.Close()
		return nil, ctx.Err()
	}
	if first.err != nil {
		_ = file.Close()
		return nil, first.err
	}
	if first.resp.Event == "error" {
		_ = file.Close()
		return nil, errors.New(cmp.Or(first.resp.Message, "core service rejected start request"))
	}
	if first.resp.Event != "started" || first.resp.PID <= 0 {
		_ = file.Close()
		return nil, fmt.Errorf("unexpected core service startup event: %q", first.resp.Event)
	}

	sess := &windowsServiceSession{
		backend: b,
		file:    file,
		handle:  handle,
		pid:     first.resp.PID,
		done:    make(chan struct{}),
	}

	go func() {
		defer close(sess.done)
		defer func() {
			sess.closeOnce.Do(func() {
				_ = file.Close()
			})
		}()

		var exit ServiceExit
		sawExit := false
		for scanner.Scan() {
			var ev svcResponse
			if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
				continue
			}
			switch ev.Event {
			case "log":
				if onLog != nil {
					onLog(ev.Stream, ev.Line)
				}
			case "exited":
				sawExit = true
				exit.Stopped = ev.Stopped
				exit.LastError = ev.LastError
				if ev.Code != nil {
					exit.HasCode = true
					exit.Code = *ev.Code
				}
			case "error":
				exit.LastError = ev.Message
			}
		}
		if !sawExit && exit.LastError == "" {
			if err := scanner.Err(); err != nil {
				exit.LastError = err.Error()
			} else {
				exit.LastError = "connection to core service closed"
			}
		}
		sess.mu.Lock()
		sess.exit = exit
		sess.mu.Unlock()
	}()

	return sess, nil
}

type windowsServiceSession struct {
	backend   *windowsServiceBackend
	file      *os.File
	handle    windows.Handle
	pid       int
	done      chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex
	exit      ServiceExit
}

func (s *windowsServiceSession) PID() int { return s.pid }

func (s *windowsServiceSession) Wait() ServiceExit {
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exit
}

func (s *windowsServiceSession) Stop() error {
	// Send stop on a separate control pipe so we never contend with synchronous reads on s.handle.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := s.backend.StopCore(ctx)

	select {
	case <-s.done:
		return err
	case <-time.After(1500 * time.Millisecond):
	}
	// Repeatedly cancel any stuck blocking read until the reader goroutine exits, then close.
	cancelPipeUntilDone(s.handle, s.done)
	s.closeOnce.Do(func() {
		_ = s.file.Close()
	})
	<-s.done
	return err
}

// cancelPipeUntilDone cancels pending synchronous pipe I/O on handle until done closes,
// avoiding the TOCTOU window where a single CancelIoEx fires before ReadFile begins.
func cancelPipeUntilDone(handle windows.Handle, done <-chan struct{}) {
	_ = windows.CancelIoEx(handle, nil)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			_ = windows.CancelIoEx(handle, nil)
		}
	}
}

func (b *windowsServiceBackend) callControl(ctx context.Context, req svcRequest) (svcResponse, error) {
	handle, err := dialNamedPipe(ctx, b.pipeName)
	if err != nil {
		return svcResponse{}, err
	}
	file := os.NewFile(uintptr(handle), b.pipeName)
	defer file.Close()

	done := make(chan struct{})
	var cancelWG sync.WaitGroup
	cancelWG.Add(1)
	defer func() {
		close(done)
		cancelWG.Wait()
	}()
	go func() {
		defer cancelWG.Done()
		select {
		case <-ctx.Done():
			cancelPipeUntilDone(handle, done)
		case <-done:
		}
	}()

	payload, err := json.Marshal(req)
	if err != nil {
		return svcResponse{}, err
	}
	payload = append(payload, '\n')
	if err := writeAllHandle(handle, payload); err != nil {
		return svcResponse{}, err
	}

	reader := bufio.NewReader(file)
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return svcResponse{}, err
	}
	var resp svcResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return svcResponse{}, err
	}
	return resp, nil
}

func dialNamedPipe(ctx context.Context, pipeName string) (windows.Handle, error) {
	namePtr, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return 0, err
	}
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		deadline = time.Now().Add(3 * time.Second)
	}
	for {
		h, err := windows.CreateFile(
			namePtr,
			windows.GENERIC_READ|windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			0,
			0,
		)
		if err == nil {
			return h, nil
		}
		if err != errorPipeBusy {
			return 0, err
		}
		rem := time.Until(deadline)
		if rem <= 0 || ctx.Err() != nil {
			return 0, cmp.Or(ctx.Err(), err)
		}
		waitMs := uint32(min(rem.Milliseconds(), 250))
		if waitMs == 0 {
			waitMs = 1
		}
		_, _, _ = waitNamedPipeW.Call(uintptr(unsafe.Pointer(namePtr)), uintptr(waitMs))
	}
}

func writeAllHandle(h windows.Handle, data []byte) error {
	for len(data) > 0 {
		var written uint32
		if err := windows.WriteFile(h, data, &written, nil); err != nil {
			return err
		}
		data = data[written:]
	}
	return nil
}

func queryWindowsServiceState(name string) (model.ServiceState, error) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return model.ServiceNotInstalled, err
	}
	defer windows.CloseServiceHandle(scm)

	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return model.ServiceNotInstalled, err
	}
	svc, err := windows.OpenService(scm, namePtr, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return model.ServiceNotInstalled, nil
		}
		return model.ServiceNotInstalled, err
	}
	defer windows.CloseServiceHandle(svc)

	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(svc, &st); err != nil {
		return model.ServiceStopped, err
	}
	if st.CurrentState == windows.SERVICE_RUNNING {
		return model.ServiceRunning, nil
	}
	return model.ServiceStopped, nil
}

func runElevatedServiceHelper(ctx context.Context, exePath, subcommand string) error {
	errFile, err := os.CreateTemp("", "livery-service-*.err")
	if err != nil {
		return err
	}
	errPath := errFile.Name()
	_ = errFile.Close()
	_ = os.Remove(errPath)
	defer os.Remove(errPath)

	params := fmt.Sprintf(`%s --error-file "%s"`, subcommand, errPath)
	verbPtr, err := syscall.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	filePtr, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	paramsPtr, err := syscall.UTF16PtrFromString(params)
	if err != nil {
		return err
	}

	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramsPtr,
		nShow:        swHide,
	}
	ok, _, callErr := shellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if ok == 0 {
		if errors.Is(callErr, errorCancelled) {
			return ErrElevationCanceled
		}
		return fmt.Errorf("elevation failed: %w", callErr)
	}
	if sei.hProcess == 0 {
		return nil
	}
	defer windows.CloseHandle(sei.hProcess)

	for {
		st, wErr := windows.WaitForSingleObject(sei.hProcess, 100)
		if st == windows.WAIT_OBJECT_0 {
			break
		}
		if st == uint32(windows.WAIT_TIMEOUT) {
			if err := ctx.Err(); err != nil {
				return err
			}
			continue
		}
		if wErr != nil {
			return wErr
		}
		return fmt.Errorf("unexpected wait status %d waiting for elevated service helper", st)
	}

	var exitCode uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err != nil {
		return err
	}
	if exitCode == 0 {
		return nil
	}
	if raw, readErr := os.ReadFile(errPath); readErr == nil {
		if msg := strings.TrimSpace(string(raw)); msg != "" {
			return errors.New(msg)
		}
	}
	return fmt.Errorf("service helper exited with code %d", exitCode)
}

func (b *windowsServiceBackend) probeBundledVersion(exePath string) string {
	st, err := os.Stat(exePath)
	if err != nil {
		return ""
	}
	b.verMu.Lock()
	if b.cachedExe == exePath && b.cachedSize == st.Size() && b.cachedModTime.Equal(st.ModTime()) {
		v := b.cachedVersion
		b.verMu.Unlock()
		return v
	}
	b.verMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exePath, "version")
	configureCommand(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	var payload struct {
		ServiceVersion string `json:"service_version"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return ""
	}
	ver := strings.TrimSpace(payload.ServiceVersion)

	b.verMu.Lock()
	b.cachedExe = exePath
	b.cachedSize = st.Size()
	b.cachedModTime = st.ModTime()
	b.cachedVersion = ver
	b.verMu.Unlock()
	return ver
}

func installedServiceExePath() string {
	base := strings.TrimSpace(os.Getenv("ProgramData"))
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "Livery", "service", "livery-service.exe")
}

func bundledServiceExePath() string {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "livery-service.exe"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "resources", "windows-"+runtime.GOARCH, "livery-service.exe"),
			filepath.Join(wd, "service", "windows", "target", "release", "livery-service.exe"),
		)
	}
	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}
