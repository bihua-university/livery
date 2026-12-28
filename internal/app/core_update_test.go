package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

// TestUpdatingTheRunningCoreRestartsIt checks that an update ends with the new version running,
// rather than installed beside a process of the old one.
func TestUpdatingTheRunningCoreRestartsIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in core is a shell script")
	}
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateAppTestPorts(t, pm)
	// Starting a core fetches this database when it is missing.
	geoDir := core.EffectiveGeoDataDir(pm.Settings(), pm.DataDir())
	if err := os.MkdirAll(geoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(geoDir, "geoip.metadb"), []byte("geo"), 0o644); err != nil {
		t.Fatal(err)
	}
	install := func(version string) string {
		path := filepath.Join(pm.BinDir(), "mihomo")
		script := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in\n-v) echo 'Mihomo Meta v%s' ;;\n-t) ;;\n*) exec sleep 30 ;;\nesac\n", version)
		if err := os.MkdirAll(pm.BinDir(), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+".tmp", []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	install("1.0.0")

	prev := downloadLatestCoreFn
	t.Cleanup(func() { downloadLatestCoreFn = prev })
	downloadLatestCoreFn = func(context.Context, string, string, core.CoreDownloadOptions, func(string)) (string, error) {
		return install("2.0.0"), nil
	}

	var a *App
	cm := core.NewManager(pm.BinDir(), dir, func(info model.CoreInfo) {
		if a != nil {
			a.OnCoreState(info)
		}
	}, nil)
	cm.SetServiceBackend(&stubServiceBackend{info: model.ServiceInfo{State: model.ServiceNotInstalled}})
	a = New(pm, cm)
	t.Cleanup(a.Shutdown)
	var uiMu sync.Mutex
	a.SetMainRunner(func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	})

	a.RestartCore()
	before := cm.Info()
	if before.Status != model.CoreRunning || before.Version != "1.0.0" {
		t.Fatalf("the old core should run first: %+v", before)
	}
	waitAppCondition(t, "the App to see the core running", func() bool {
		uiMu.Lock()
		defer uiMu.Unlock()
		return a.CoreInfo.Status == model.CoreRunning
	})

	uiMu.Lock()
	a.StartInstallCore()
	uiMu.Unlock()
	waitAppCondition(t, "the new core to run", func() bool {
		info := cm.Info()
		return info.Status == model.CoreRunning && info.Version == "2.0.0" && info.PID != before.PID
	})
}
