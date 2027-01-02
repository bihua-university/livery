package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

func TestExtensionScriptSaveRejectionAndImportIntoEditor(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	done := make(chan struct{}, 8)
	a.SetMainRunner(func(fn func()) {
		fn()
		select {
		case done <- struct{}{}:
		default:
		}
	})

	// Seed a working Global Script first.
	goodJS := `function main(config) { config["mixed-port"] = 17891; return config; }`
	if err := pm.WriteGlobalScript(goodJS); err != nil {
		t.Fatal(err)
	}

	// Open editor, import a broken external .js file into buffer, and try saving.
	a.OpenGlobalScriptEditor()
	extFile := filepath.Join(t.TempDir(), "broken.js")
	if err := os.WriteFile(extFile, []byte(`function main() { throw new Error("bad-script"); }`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.LoadScriptFileIntoEditor(extFile)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out loading external script into editor")
	}

	a.EditorScriptEnabled = true
	a.SaveEditorProfileAsync()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for script save failure")
	}

	if !a.ShowEditorModal || !strings.Contains(a.EditorError, "bad-script") {
		t.Fatalf("expected modal open with bad-script error, open=%v err=%q", a.ShowEditorModal, a.EditorError)
	}
	gotSrc, err := pm.ReadGlobalScript()
	if err != nil || gotSrc != goodJS {
		t.Fatalf("expected existing Global Script preserved on validation failure, got %q err=%v", gotSrc, err)
	}
	if pm.Settings().GlobalScriptEnabled {
		t.Fatal("expected GlobalScriptEnabled unchanged after validation failure")
	}
}

func TestRefreshRemoteAutoDisablesFailingScriptWhileKeepingUpdatedNodes(t *testing.T) {
	subBody := "proxies:\n  - {name: NewNode-01, type: ss, server: 203.0.113.10, port: 443, cipher: aes-128-gcm, password: pwd}\nproxy-groups:\n  - {name: Proxy, type: select, proxies: [NewNode-01]}\nrules:\n  - MATCH,Proxy\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(subBody))
	}))
	defer srv.Close()

	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	prof, err := pm.ImportRemote(t.Context(), "Airport", srv.URL+"/sub", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := pm.SetActive(prof.ID); err != nil {
		t.Fatal(err)
	}

	// Script expects OldNode that disappears after refresh.
	breakingJS := `function main(config) {
  if (!config.proxies.some(p => p.name === "OldNode")) {
    throw new Error("missing OldNode");
  }
  return config;
}`
	if err := pm.WriteGlobalScript(breakingJS); err != nil {
		t.Fatal(err)
	}
	s := pm.Settings()
	s.GlobalScriptEnabled = true
	if err := pm.SaveSettings(s); err != nil {
		t.Fatal(err)
	}

	a := New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	done := make(chan struct{}, 4)
	a.SetMainRunner(func(fn func()) {
		fn()
		select {
		case done <- struct{}{}:
		default:
		}
	})

	a.RefreshProfileAsync(prof.ID)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RefreshProfileAsync recovery")
	}

	// Refreshed subscription with new node addresses is preserved, Global Script is auto-disabled,
	// and the script source remains intact so the user can fix it later.
	raw, err := pm.ReadProfileRaw(prof.ID)
	if err != nil || !strings.Contains(string(raw), "203.0.113.10") {
		t.Fatalf("expected refreshed subscription preserved, got %q err=%v", raw, err)
	}
	if pm.Settings().GlobalScriptEnabled {
		t.Fatal("expected GlobalScriptEnabled to be auto-disabled after script failure on refreshed subscription")
	}
	src, err := pm.ReadGlobalScript()
	if err != nil || src != breakingJS {
		t.Fatalf("expected Global Script source preserved on disk, got %q err=%v", src, err)
	}
	if compiled, err := pm.RenderActive(pm.Settings()); err != nil || !strings.Contains(string(compiled), "203.0.113.10") {
		t.Fatalf("expected active profile to compile cleanly with updated node after auto-disable, err=%v", err)
	}
}

func TestCheckAutoUpdatesAppliesActiveProfileFallback(t *testing.T) {
	subBody := "proxies:\n  - {name: AutoNode-01, type: ss, server: 203.0.113.20, port: 443, cipher: aes-128-gcm, password: pwd}\nproxy-groups:\n  - {name: Proxy, type: select, proxies: [AutoNode-01]}\nrules:\n  - MATCH,Proxy\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(subBody))
	}))
	defer srv.Close()

	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	prof, err := pm.ImportRemote(t.Context(), "AutoSub", srv.URL+"/sub", "", false)
	if err != nil {
		t.Fatal(err)
	}
	prof.AutoUpdate = true
	prof.UpdateIntervalH = 1
	prof.UpdatedAt = time.Now().Add(-2 * time.Hour)
	if err := pm.UpdateProfileMeta(prof); err != nil {
		t.Fatal(err)
	}
	if err := pm.SetActive(prof.ID); err != nil {
		t.Fatal(err)
	}

	if err := pm.WriteGlobalScript(`function main() { throw new Error("auto-update-script-fail"); }`); err != nil {
		t.Fatal(err)
	}
	if err := pm.UpdateSettings(func(s *model.AppSettings) { s.GlobalScriptEnabled = true }); err != nil {
		t.Fatal(err)
	}

	a := New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.SetMainRunner(func(fn func()) { fn() })

	a.checkAutoUpdates(t.Context())

	if pm.Settings().GlobalScriptEnabled {
		t.Fatal("expected checkAutoUpdates to invoke applyRefreshedActiveProfile and auto-disable failing Global Script")
	}
	raw, err := pm.ReadProfileRaw(prof.ID)
	if err != nil || !strings.Contains(string(raw), "203.0.113.20") {
		t.Fatalf("expected refreshed subscription preserved on disk, got %q err=%v", raw, err)
	}
}
