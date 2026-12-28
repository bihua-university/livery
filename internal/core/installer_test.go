package core

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/model"
)

func buildTestMihomoArchive(t *testing.T, payload []byte) (assetName string, archiveBytes []byte) {
	t.Helper()
	binName := defaultCoreBinaryName()
	prefix := fmt.Sprintf("mihomo-%s-%s-v1.19.34", runtime.GOOS, runtime.GOARCH)
	var buf bytes.Buffer
	if runtime.GOOS == "windows" {
		zw := zip.NewWriter(&buf)
		w, err := zw.Create(binName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return prefix + ".zip", buf.Bytes()
	}
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return prefix + ".gz", buf.Bytes()
}

func TestDownloadLatestToMirrorFallbackAndCancellation(t *testing.T) {
	assetName, archiveData := buildTestMihomoArchive(t, []byte("mihomo-binary-payload"))

	var mirrorHits, directHits atomic.Int32
	mirrorFail := atomic.Bool{}
	mirrorHang := atomic.Bool{}
	mirrorStarted := make(chan struct{}, 2)

	var mirrorSrv, directSrv *httptest.Server
	mirrorSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mirrorHits.Add(1)
		if mirrorHang.Load() {
			select {
			case mirrorStarted <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		if mirrorFail.Load() {
			http.Error(w, "mirror unavailable", http.StatusBadGateway)
			return
		}
		if r.URL.Path == "/latest" {
			_ = json.NewEncoder(w).Encode(mihomoRelease{
				TagName: "v1.19.34",
				Assets:  []releaseAsset{{Name: assetName, BrowserDownloadURL: mirrorSrv.URL + "/asset/" + assetName}},
			})
			return
		}
		_, _ = w.Write(archiveData)
	}))
	defer mirrorSrv.Close()

	directSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		if r.URL.Path == "/latest" {
			_ = json.NewEncoder(w).Encode(mihomoRelease{
				TagName: "v1.19.34",
				Assets:  []releaseAsset{{Name: assetName, BrowserDownloadURL: directSrv.URL + "/asset/" + assetName}},
			})
			return
		}
		_, _ = w.Write(archiveData)
	}))
	defer directSrv.Close()

	prev := overrideMihomoReleaseCandidates
	overrideMihomoReleaseCandidates = func(src model.DownloadSource) []model.DownloadCandidate {
		if model.NormalizeDownloadSource(src) == model.DownloadSourceGitHub {
			return []model.DownloadCandidate{{URL: directSrv.URL + "/latest", Mirror: false}}
		}
		return []model.DownloadCandidate{
			{URL: mirrorSrv.URL + "/latest", Mirror: true},
			{URL: directSrv.URL + "/latest", Mirror: false},
		}
	}
	t.Cleanup(func() { overrideMihomoReleaseCandidates = prev })

	// 1. CN Mirror succeeds directly without touching GitHub direct.
	dir1 := t.TempDir()
	bin1, err := DownloadLatestTo(context.Background(), dir1, "", CoreDownloadOptions{Source: model.DownloadSourceCN}, nil)
	if err != nil {
		t.Fatalf("CN mirror download failed: %v", err)
	}
	if got, err := os.ReadFile(bin1); err != nil || string(got) != "mihomo-binary-payload" {
		t.Fatalf("unexpected extracted binary: %q, %v", got, err)
	}
	if mirrorHits.Load() < 2 || directHits.Load() != 0 {
		t.Fatalf("expected mirror only, got mirror=%d direct=%d", mirrorHits.Load(), directHits.Load())
	}

	// 2. Failing CN mirror falls back automatically to GitHub direct.
	mirrorHits.Store(0)
	directHits.Store(0)
	mirrorFail.Store(true)
	dir2 := t.TempDir()
	if _, err := DownloadLatestTo(context.Background(), dir2, "", CoreDownloadOptions{Source: model.DownloadSourceCN}, nil); err != nil {
		t.Fatalf("CN mirror fallback failed: %v", err)
	}
	if mirrorHits.Load() != 1 || directHits.Load() < 2 {
		t.Fatalf("expected 1 mirror failure + direct fallback, got mirror=%d direct=%d", mirrorHits.Load(), directHits.Load())
	}

	// 3. GitHub Direct strictly uses direct only without hitting mirror.
	mirrorHits.Store(0)
	directHits.Store(0)
	dir3 := t.TempDir()
	if _, err := DownloadLatestTo(context.Background(), dir3, "", CoreDownloadOptions{Source: model.DownloadSourceGitHub}, nil); err != nil {
		t.Fatalf("GitHub direct download failed: %v", err)
	}
	if mirrorHits.Load() != 0 || directHits.Load() < 2 {
		t.Fatalf("expected direct only, got mirror=%d direct=%d", mirrorHits.Load(), directHits.Load())
	}

	// 4. Context cancellation aborts immediately without falling back to direct.
	mirrorHits.Store(0)
	directHits.Store(0)
	mirrorFail.Store(false)
	mirrorHang.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, dlErr := DownloadLatestTo(ctx, t.TempDir(), "", CoreDownloadOptions{Source: model.DownloadSourceCN}, nil)
		errCh <- dlErr
	}()
	select {
	case <-mirrorStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mirror request to start")
	}
	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled download to return")
	}
	if directHits.Load() != 0 {
		t.Fatalf("canceled mirror download must not fall back to direct, got direct=%d", directHits.Load())
	}
}

func TestReplaceBinary(t *testing.T) {
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	names := func(dir string) (names []string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}

	t.Run("moves aside what cannot be overwritten", func(t *testing.T) {
		dir := t.TempDir()
		dest, next := filepath.Join(dir, "mihomo.exe"), filepath.Join(dir, "mihomo.exe.tmp")
		// A directory stands in for a running program: no system renames a file over one.
		if err := os.Mkdir(dest, 0o755); err != nil {
			t.Fatal(err)
		}
		write(next, "new")
		if err := replaceBinary(next, dest); err != nil {
			t.Fatalf("replaceBinary: %v", err)
		}
		if got, err := os.ReadFile(dest); err != nil || string(got) != "new" {
			t.Fatalf("destination holds %q, %v", got, err)
		}
		got := names(dir)
		if len(got) != 2 || OriginalBinaryPath(got[1]) != "mihomo.exe" || got[1] == "mihomo.exe" {
			t.Fatalf("files = %v, want the new binary and the old one aside", got)
		}

		// Only what an update moved aside goes, not a backup of the user's.
		write(dest+".old", "backup")
		RemoveReplacedBinaries(dest)
		if got := names(dir); !slices.Equal(got, []string{"mihomo.exe", "mihomo.exe.old"}) {
			t.Fatalf("files after the cleanup = %v", got)
		}
	})

	t.Run("puts the old binary back on failure", func(t *testing.T) {
		dir := t.TempDir()
		dest := filepath.Join(dir, "mihomo.exe")
		write(dest, "old")
		if err := replaceBinary(filepath.Join(dir, "missing.tmp"), dest); err == nil {
			t.Fatal("expected an error without a new binary")
		}
		if got, err := os.ReadFile(dest); err != nil || string(got) != "old" {
			t.Fatalf("destination holds %q, %v, want the old binary", got, err)
		}
	})
}

func TestDownloadGeoCancellationSkipsFallback(t *testing.T) {
	var directHits atomic.Int32
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mirror" {
			started <- struct{}{}
			<-r.Context().Done()
			return
		}
		directHits.Add(1)
		_, _ = w.Write([]byte("direct"))
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	dest := filepath.Join(t.TempDir(), "geoip.metadb")
	go func() {
		errCh <- downloadCandidatesWithFallback(ctx, srv.Client(), nil, []model.DownloadCandidate{
			{URL: srv.URL + "/mirror", Mirror: true},
			{URL: srv.URL + "/direct", Mirror: false},
		}, dest)
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mirror geo request")
	}
	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled geo download")
	}
	if directHits.Load() != 0 {
		t.Fatalf("canceled geo download must not fall back to direct, got direct=%d", directHits.Load())
	}
}
