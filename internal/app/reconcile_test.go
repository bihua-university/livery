package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

func TestReconcileHostLocalStateAutoRestoresLoginSilently(t *testing.T) {
	svc := &stubServiceBackend{info: model.ServiceInfo{State: model.ServiceUnsupported}}
	a, uiMu := newTestAppWithService(t, svc)

	s := a.PM.Settings()
	s.LaunchAtLogin = true
	if err := a.PM.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	uiMu.Lock()
	a.SettingsData.LaunchAtLogin = true
	a.PendingToasts = nil
	uiMu.Unlock()

	var (
		mu         sync.Mutex
		osEnabled  bool
		setHistory []bool
	)
	a.SetLoginHooks(LoginHooks{
		OpenAtLogin: func() bool {
			mu.Lock()
			defer mu.Unlock()
			return osEnabled
		},
		SetOpenAtLogin: func(on bool) error {
			mu.Lock()
			defer mu.Unlock()
			setHistory = append(setHistory, on)
			osEnabled = on
			return nil
		},
	})

	a.reconcileHostLocalStateOnStartup()

	mu.Lock()
	gotEnabled := osEnabled
	gotCalls := append([]bool(nil), setHistory...)
	mu.Unlock()

	if !gotEnabled || len(gotCalls) != 1 || !gotCalls[0] {
		t.Fatalf("expected auto-restore SetOpenAtLogin(true) once, got enabled=%v calls=%v", gotEnabled, gotCalls)
	}
	if !a.PM.Settings().LaunchAtLogin || !a.SettingsData.LaunchAtLogin {
		t.Fatal("expected LaunchAtLogin to stay true after successful auto-restore")
	}
	uiMu.Lock()
	toasts := append([]string(nil), a.PendingToasts...)
	uiMu.Unlock()
	if len(toasts) != 0 {
		t.Fatalf("expected silent auto-restore without user toast, got %v", toasts)
	}

	// Second reconciliation sees OS already registered and performs no redundant SetOpenAtLogin call.
	a.reconcileHostLocalStateOnStartup()
	mu.Lock()
	callCount := len(setHistory)
	mu.Unlock()
	if callCount != 1 {
		t.Fatalf("expected no redundant SetOpenAtLogin call when already registered, got %d", callCount)
	}
}

func TestReconcileHostLocalStateResetsFailedLoginAndMissingPaths(t *testing.T) {
	svc := &stubServiceBackend{info: model.ServiceInfo{State: model.ServiceUnsupported}}
	a, uiMu := newTestAppWithService(t, svc)

	missingCore := filepath.Join(t.TempDir(), "missing", "mihomo.exe")
	missingGeo := filepath.Join(t.TempDir(), "missing-geo-dir")

	s := a.PM.Settings()
	s.LaunchAtLogin = true
	s.MihomoPath = missingCore
	s.GeoDataDir = missingGeo
	s.ActiveProfileID = "non-existent-profile-id"
	if err := a.PM.SaveSettings(s); err != nil {
		t.Fatal(err)
	}

	uiMu.Lock()
	a.SettingsData = s
	a.MihomoPathDraft = missingCore
	a.GeoDataDirDraft = missingGeo
	a.PendingToasts = nil
	uiMu.Unlock()

	a.SetLoginHooks(LoginHooks{
		OpenAtLogin: func() bool { return false },
		SetOpenAtLogin: func(bool) error {
			return errors.New("registry denied")
		},
	})

	a.reconcileHostLocalStateOnStartup()

	waitAppCondition(t, "startup reconciliation UI updates", func() bool {
		uiMu.Lock()
		defer uiMu.Unlock()
		return !a.SettingsData.LaunchAtLogin && a.SettingsData.MihomoPath == "" && a.SettingsData.GeoDataDir == ""
	})

	persisted := a.PM.Settings()
	if persisted.LaunchAtLogin {
		t.Fatal("expected LaunchAtLogin reset to false when OS registration fails")
	}
	if persisted.MihomoPath != "" || persisted.GeoDataDir != "" {
		t.Fatalf("expected missing paths cleared, got mihomo=%q geo=%q", persisted.MihomoPath, persisted.GeoDataDir)
	}
	if persisted.ActiveProfileID == "" || persisted.ActiveProfileID == "non-existent-profile-id" {
		t.Fatalf("expected missing ActiveProfileID repaired, got %q", persisted.ActiveProfileID)
	}

	uiMu.Lock()
	coreDraft := a.MihomoPathDraft
	geoDraft := a.GeoDataDirDraft
	toasts := append([]string(nil), a.PendingToasts...)
	uiMu.Unlock()
	if coreDraft != "" || geoDraft != "" {
		t.Fatalf("expected draft fields cleared alongside persisted paths, got core=%q geo=%q", coreDraft, geoDraft)
	}
	if len(toasts) != 1 {
		t.Fatalf("expected one coalesced startup adjustment toast, got %d: %v", len(toasts), toasts)
	}
	if !strings.Contains(toasts[0], "开机自启") || !strings.Contains(toasts[0], "核心路径") || !strings.Contains(toasts[0], "Geo 数据目录") {
		t.Fatalf("expected coalesced toast to list all adjusted items, got %q", toasts[0])
	}
}

func TestReconcileHostLocalStatePreservesValidPathsAndSetLaunchAtLoginRevertsOnError(t *testing.T) {
	dir := t.TempDir()
	validCore := filepath.Join(dir, "mihomo")
	if err := os.WriteFile(validCore, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	validGeo := filepath.Join(dir, "geo")
	if err := os.MkdirAll(validGeo, 0o755); err != nil {
		t.Fatal(err)
	}

	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := pm.Settings()
	s.MihomoPath = validCore
	s.GeoDataDir = validGeo
	if err := pm.SaveSettings(s); err != nil {
		t.Fatal(err)
	}

	cm := core.NewManager(dir, dir, nil, nil)
	cm.SetServiceBackend(&stubServiceBackend{info: model.ServiceInfo{State: model.ServiceUnsupported}})
	a := New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.SetMainRunner(func(fn func()) { fn() })

	a.reconcileHostLocalStateOnStartup()
	if got := a.PM.Settings(); got.MihomoPath != validCore || got.GeoDataDir != validGeo {
		t.Fatalf("valid host paths should be preserved, got mihomo=%q geo=%q", got.MihomoPath, got.GeoDataDir)
	}

	// Interactive SetLaunchAtLogin reverts on error and notifies the user.
	a.PendingToasts = nil
	a.SetLoginHooks(LoginHooks{
		OpenAtLogin:    func() bool { return false },
		SetOpenAtLogin: func(bool) error { return errors.New("access denied") },
	})
	a.SetLaunchAtLogin(true)
	if a.SettingsData.LaunchAtLogin || a.PM.Settings().LaunchAtLogin {
		t.Fatal("expected LaunchAtLogin reverted to false on SetOpenAtLogin failure")
	}
	if len(a.PendingToasts) == 0 || !strings.Contains(a.PendingToasts[0], "access denied") {
		t.Fatalf("expected failure notification toast, got %v", a.PendingToasts)
	}
}
