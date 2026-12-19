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

func TestSetDownloadSourceCancelsAndRestartsActiveDownloads(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := New(pm, cm)
	t.Cleanup(a.Shutdown)

	var uiMu sync.Mutex
	a.SetMainRunner(func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	})

	type callEvent struct {
		source   model.DownloadSource
		canceled chan struct{}
	}
	coreCalls := make(chan callEvent, 4)
	geoCalls := make(chan callEvent, 4)

	prevCoreFn := downloadLatestCoreFn
	prevGeoFn := downloadGeoDatabasesFn
	t.Cleanup(func() {
		downloadLatestCoreFn = prevCoreFn
		downloadGeoDatabasesFn = prevGeoFn
	})

	downloadLatestCoreFn = func(ctx context.Context, targetDir, targetName string, opts core.CoreDownloadOptions, onProgress func(string)) (string, error) {
		ev := callEvent{source: opts.Source, canceled: make(chan struct{})}
		coreCalls <- ev
		if opts.Source == model.DownloadSourceCN {
			<-ctx.Done()
			close(ev.canceled)
			return "", ctx.Err()
		}
		if onProgress != nil {
			onProgress("downloading via direct")
		}
		return targetDir + "/mihomo", nil
	}

	downloadGeoDatabasesFn = func(ctx context.Context, settings model.AppSettings, dataDir string, useProxy bool, onProgress func(string)) ([]model.GeoFileStatus, error) {
		ev := callEvent{source: settings.DownloadSource, canceled: make(chan struct{})}
		geoCalls <- ev
		if settings.DownloadSource == model.DownloadSourceCN {
			<-ctx.Done()
			close(ev.canceled)
			return nil, ctx.Err()
		}
		if onProgress != nil {
			onProgress("updating geo via direct")
		}
		return []model.GeoFileStatus{{Name: "geoip.metadb", Exists: true, Size: 128}}, nil
	}

	// Start both Mihomo install and GeoIP update under the default CN Mirror source.
	uiMu.Lock()
	a.StartInstallCore()
	a.StartGeoUpdate()
	uiMu.Unlock()

	var firstCore, firstGeo callEvent
	select {
	case firstCore = <-coreCalls:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial Mihomo download")
	}
	select {
	case firstGeo = <-geoCalls:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial GeoIP download")
	}
	if firstCore.source != model.DownloadSourceCN || firstGeo.source != model.DownloadSourceCN {
		t.Fatalf("expected initial CN downloads, got core=%q geo=%q", firstCore.source, firstGeo.source)
	}

	// Switch Download Source mid-download: both CN downloads cancel immediately and restart under GitHub Direct.
	uiMu.Lock()
	a.SetDownloadSource(model.DownloadSourceGitHub)
	uiMu.Unlock()

	select {
	case <-firstCore.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected initial CN Mihomo download context to be canceled immediately")
	}
	select {
	case <-firstGeo.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected initial CN GeoIP download context to be canceled immediately")
	}

	select {
	case secondCore := <-coreCalls:
		if secondCore.source != model.DownloadSourceGitHub {
			t.Fatalf("expected restarted Mihomo download with GitHub Direct, got %q", secondCore.source)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for restarted Mihomo download")
	}
	select {
	case secondGeo := <-geoCalls:
		if secondGeo.source != model.DownloadSourceGitHub {
			t.Fatalf("expected restarted GeoIP download with GitHub Direct, got %q", secondGeo.source)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for restarted GeoIP download")
	}

	waitAppCondition(t, "both restarted downloads to finish cleanly", func() bool {
		uiMu.Lock()
		defer uiMu.Unlock()
		return !a.InstallingCore && !a.UpdatingGeo && len(a.GeoFiles) == 1 && a.GeoFiles[0].Exists
	})

	if got := a.PM.Settings().DownloadSource; got != model.DownloadSourceGitHub {
		t.Fatalf("expected persisted DownloadSource github, got %q", got)
	}

	// Idle switch persists preference without launching any new download or touching CoreRestarting.
	uiMu.Lock()
	a.SetDownloadSource(model.DownloadSourceCN)
	restarting := a.CoreRestarting
	installing := a.InstallingCore
	updatingGeo := a.UpdatingGeo
	uiMu.Unlock()

	if restarting || installing || updatingGeo {
		t.Fatalf("idle switch should not restart core or start downloads: restarting=%v installing=%v geo=%v", restarting, installing, updatingGeo)
	}
	if got := a.PM.Settings().DownloadSource; got != model.DownloadSourceCN {
		t.Fatalf("expected persisted DownloadSource cn after idle switch, got %q", got)
	}
}
