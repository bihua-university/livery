package app

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

type stubServiceBackend struct {
	mu             sync.Mutex
	info           model.ServiceInfo
	installErr     error
	startErr       error
	uninstallErr   error
	installCalls   int
	startCalls     int
	uninstallCalls int
}

func (s *stubServiceBackend) Inspect() model.ServiceInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

func (s *stubServiceBackend) Install(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.installCalls++
	if s.installErr != nil {
		return s.installErr
	}
	s.info.State = model.ServiceRunning
	s.info.Version = "0.1.4"
	s.info.ProtocolVersion = core.ServiceProtocolVersion
	return nil
}

func (s *stubServiceBackend) Start(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startCalls++
	if s.startErr != nil {
		return s.startErr
	}
	s.info.State = model.ServiceRunning
	s.info.Version = "0.1.4"
	s.info.ProtocolVersion = core.ServiceProtocolVersion
	return nil
}

func (s *stubServiceBackend) Uninstall(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uninstallCalls++
	if s.uninstallErr != nil {
		return s.uninstallErr
	}
	s.info.State = model.ServiceNotInstalled
	s.info.Version = ""
	return nil
}

func (s *stubServiceBackend) StartCore(context.Context, core.ServiceStartRequest, func(string, string)) (core.ServiceSession, error) {
	return nil, core.ErrServiceUnsupported
}

func (s *stubServiceBackend) StopCore(context.Context) error  { return nil }
func (s *stubServiceBackend) CoreMemory(context.Context) int64 { return 0 }

func waitAppCondition(t *testing.T, desc string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func newTestAppWithService(t *testing.T, svc *stubServiceBackend) (*App, *sync.Mutex) {
	t.Helper()
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	cm.SetServiceBackend(svc)
	a := New(pm, cm)
	t.Cleanup(a.Shutdown)
	var uiMu sync.Mutex
	a.SetMainRunner(func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	})
	return a, &uiMu
}

func TestSetTUNModePromptsInstallAndRevertsOnCancel(t *testing.T) {
	if core.IsElevated() {
		t.Skip("test exercises non-elevated TUN service installation flow")
	}

	// 1. Canceled UAC keeps TUN off without persisting intermediate state.
	canceledSvc := &stubServiceBackend{
		info:       model.ServiceInfo{State: model.ServiceNotInstalled, BundledFound: true},
		installErr: core.ErrElevationCanceled,
	}
	a1, uiMu1 := newTestAppWithService(t, canceledSvc)
	a1.SetTUNMode(true)
	waitAppCondition(t, "canceled service op to finish", func() bool {
		uiMu1.Lock()
		defer uiMu1.Unlock()
		return !a1.ServiceBusy && len(a1.PendingToasts) > 0
	})
	if a1.SettingsData.TUNEnabled || a1.PM.Settings().TUNEnabled {
		t.Fatal("expected TUNEnabled to stay false after canceled UAC")
	}
	if canceledSvc.installCalls != 1 {
		t.Fatalf("expected 1 Install call, got %d", canceledSvc.installCalls)
	}

	// 2. Approved UAC installs service and enables TUN.
	okSvc := &stubServiceBackend{
		info: model.ServiceInfo{State: model.ServiceNotInstalled, BundledFound: true},
	}
	a2, uiMu2 := newTestAppWithService(t, okSvc)
	a2.SetTUNMode(true)
	waitAppCondition(t, "TUN enabled after service install", func() bool {
		uiMu2.Lock()
		defer uiMu2.Unlock()
		return !a2.ServiceBusy && a2.SettingsData.TUNEnabled && a2.ServiceInfo.State == model.ServiceRunning
	})
	if !a2.PM.Settings().TUNEnabled {
		t.Fatal("expected TUNEnabled persisted after service installation")
	}

	// 3. Stopped service calls Start (not Install).
	stoppedSvc := &stubServiceBackend{
		info: model.ServiceInfo{State: model.ServiceStopped, BundledFound: true},
	}
	a3, uiMu3 := newTestAppWithService(t, stoppedSvc)
	a3.SetTUNMode(true)
	waitAppCondition(t, "TUN enabled after service start", func() bool {
		uiMu3.Lock()
		defer uiMu3.Unlock()
		return !a3.ServiceBusy && a3.SettingsData.TUNEnabled
	})
	if stoppedSvc.startCalls != 1 || stoppedSvc.installCalls != 0 {
		t.Fatalf("expected Start=1 Install=0 for stopped service, got Start=%d Install=%d", stoppedSvc.startCalls, stoppedSvc.installCalls)
	}
}

func TestReconcileTUNOnStartupAndUninstallResetsTUN(t *testing.T) {
	if core.IsElevated() {
		t.Skip("test exercises non-elevated startup reset and uninstall")
	}

	svc := &stubServiceBackend{
		info: model.ServiceInfo{State: model.ServiceStopped, BundledFound: true},
	}
	a, uiMu := newTestAppWithService(t, svc)

	s := a.PM.Settings()
	s.TUNEnabled = true
	if err := a.PM.SaveSettings(s); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	a.SettingsData.TUNEnabled = true

	a.reconcileTUNServiceOnStartup()
	waitAppCondition(t, "startup TUN reset notification", func() bool {
		uiMu.Lock()
		defer uiMu.Unlock()
		return !a.SettingsData.TUNEnabled && len(a.PendingToasts) > 0
	})
	if a.PM.Settings().TUNEnabled {
		t.Fatal("expected persisted TUNEnabled to be reset when service is stopped on startup")
	}

	// Running service keeps TUN enabled; uninstalling service resets TUN back to false.
	svc.mu.Lock()
	svc.info.State = model.ServiceRunning
	svc.mu.Unlock()
	s = a.PM.Settings()
	s.TUNEnabled = true
	_ = a.PM.SaveSettings(s)
	uiMu.Lock()
	a.SettingsData.TUNEnabled = true
	a.ServiceInfo = svc.Inspect()
	a.PendingToasts = nil
	uiMu.Unlock()

	a.reconcileTUNServiceOnStartup()
	if !a.PM.Settings().TUNEnabled {
		t.Fatal("expected persisted TUNEnabled to stay true when service is running")
	}

	a.UninstallCoreService()
	waitAppCondition(t, "TUN reset after service uninstall", func() bool {
		uiMu.Lock()
		defer uiMu.Unlock()
		return !a.ServiceBusy && a.ServiceInfo.State == model.ServiceNotInstalled && !a.SettingsData.TUNEnabled
	})
	if a.PM.Settings().TUNEnabled {
		t.Fatal("expected TUNEnabled to be reset to false after uninstalling Core Service")
	}
}

func TestServiceUpgradeAutoRestoresPausedTUN(t *testing.T) {
	if core.IsElevated() {
		t.Skip("test exercises non-elevated Core Service upgrade restore flow")
	}

	// 1. Outdated service pauses TUN on startup and auto-restores it upon InstallCoreService.
	svc1 := &stubServiceBackend{
		info: model.ServiceInfo{State: model.ServiceOutdated, Version: "0.1.7", BundledFound: true, BundledVersion: "0.2.0"},
	}
	a1, uiMu1 := newTestAppWithService(t, svc1)
	s1 := a1.PM.Settings()
	s1.TUNEnabled = true
	if err := a1.PM.SaveSettings(s1); err != nil {
		t.Fatal(err)
	}
	uiMu1.Lock()
	a1.SettingsData.TUNEnabled = true
	uiMu1.Unlock()

	a1.reconcileHostLocalStateOnStartup()
	waitAppCondition(t, "startup pauses TUN for outdated service", func() bool {
		uiMu1.Lock()
		defer uiMu1.Unlock()
		return !a1.SettingsData.TUNEnabled
	})

	a1.InstallCoreService()
	waitAppCondition(t, "TUN auto-restored after service upgrade", func() bool {
		uiMu1.Lock()
		defer uiMu1.Unlock()
		return !a1.ServiceBusy && a1.ServiceInfo.State == model.ServiceRunning && a1.SettingsData.TUNEnabled
	})
	if !a1.PM.Settings().TUNEnabled {
		t.Fatal("expected persisted TUNEnabled auto-restored to true after service upgrade")
	}

	// 2. Explicit user SetTUNMode(false) cancels pending restore so upgrade respects user choice.
	svc2 := &stubServiceBackend{
		info: model.ServiceInfo{State: model.ServiceOutdated, Version: "0.1.7", BundledFound: true, BundledVersion: "0.2.0"},
	}
	a2, uiMu2 := newTestAppWithService(t, svc2)
	s2 := a2.PM.Settings()
	s2.TUNEnabled = true
	_ = a2.PM.SaveSettings(s2)
	uiMu2.Lock()
	a2.SettingsData.TUNEnabled = true
	uiMu2.Unlock()

	a2.reconcileHostLocalStateOnStartup()
	uiMu2.Lock()
	a2.SetTUNMode(false)
	uiMu2.Unlock()

	a2.InstallCoreService()
	waitAppCondition(t, "service upgraded with explicit TUN off preserved", func() bool {
		uiMu2.Lock()
		defer uiMu2.Unlock()
		return !a2.ServiceBusy && a2.ServiceInfo.State == model.ServiceRunning
	})
	if a2.SettingsData.TUNEnabled || a2.PM.Settings().TUNEnabled {
		t.Fatal("expected TUNEnabled to stay false after explicit user toggle off")
	}
}
