package app

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/netdiag"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/sysproxy"
)

// newDiagApp returns an App whose diagnosis reaches nothing outside the test, and the lock its
// main-thread work runs under.
func newDiagApp(t *testing.T) (*App, *sync.Mutex) {
	t.Helper()
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateAppTestPorts(t, pm)
	a := New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	var mu sync.Mutex
	a.SetMainRunner(func(fn func()) {
		mu.Lock()
		defer mu.Unlock()
		fn()
	})

	prev := diagEnv
	t.Cleanup(func() { diagEnv = prev })
	var d net.Dialer
	diagEnv = func() netdiag.Env {
		return netdiag.Env{
			Interfaces:  func() ([]netdiag.Interface, error) { return nil, nil },
			Dial:        d.DialContext,
			LookupHost:  func(context.Context, string) ([]string, error) { return []string{"192.0.2.10"}, nil },
			SystemProxy: func() (sysproxy.Status, error) { return sysproxy.Status{Enabled: true, Server: "192.0.2.80:3128"}, nil },
			HTTPClient:  func(*url.URL) *http.Client { return &http.Client{} },
			DNSHosts:    []string{"example.com"},
		}
	}
	return a, &mu
}

func waitDiagnosis(t *testing.T, a *App, mu *sync.Mutex) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		done := !a.DiagRunning && !a.DiagFinishedAt.IsZero()
		mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the diagnosis never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartDiagnosisRunsEveryCheckWithoutChangingSettings(t *testing.T) {
	a, mu := newDiagApp(t)
	before, _ := os.ReadFile(filepath.Join(a.PM.DataDir(), "settings.json"))

	mu.Lock()
	a.StartDiagnosis()
	if !a.DiagRunning || len(a.DiagResults) != len(netdiag.Order) {
		mu.Unlock()
		t.Fatalf("running=%v results=%d", a.DiagRunning, len(a.DiagResults))
	}
	a.StartDiagnosis() // ignored while one runs
	mu.Unlock()
	waitDiagnosis(t, a, mu)

	mu.Lock()
	defer mu.Unlock()
	byID := map[netdiag.ID]netdiag.Status{}
	for _, r := range a.DiagResults {
		byID[r.ID] = r.Status
	}
	// No core binary here: that is the problem; what needs a running core is skipped, and the
	// system proxy another program set, which Livery has off, is no problem of Livery's.
	for id, want := range map[netdiag.ID]netdiag.Status{
		netdiag.CheckCore:         netdiag.Fail,
		netdiag.CheckController:   netdiag.Skip,
		netdiag.CheckSystemProxy:  netdiag.Skip,
		netdiag.CheckTUN:          netdiag.Skip,
		netdiag.CheckDNS:          netdiag.Pass,
		netdiag.CheckSubscription: netdiag.Skip,
	} {
		if byID[id] != want {
			t.Errorf("%s: %v, want %v", id, byID[id], want)
		}
	}
	after, _ := os.ReadFile(filepath.Join(a.PM.DataDir(), "settings.json"))
	if string(before) != string(after) {
		t.Error("the diagnosis changed the settings")
	}
}

func TestExportDiagnosisWritesARedactedReport(t *testing.T) {
	a, mu := newDiagApp(t)
	out := t.TempDir()
	prev := diagReportPath
	t.Cleanup(func() { diagReportPath = prev })
	var offered string
	diagReportPath = func(_ *App, name string) (string, error) {
		offered = name
		return filepath.Join(out, "report"), nil
	}

	mu.Lock()
	a.ExportDiagnosis() // nothing to export before a run
	if a.DiagExporting {
		mu.Unlock()
		t.Fatal("export started without results")
	}
	a.SettingsData.SystemProxyEnabled = false
	a.StartDiagnosis()
	mu.Unlock()
	waitDiagnosis(t, a, mu)

	mu.Lock()
	a.ExportDiagnosis()
	mu.Unlock()
	path := filepath.Join(out, "report.txt")
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		exporting := a.DiagExporting
		mu.Unlock()
		if _, err := os.Stat(path); err == nil && !exporting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the report was never written")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.HasPrefix(offered, "livery-diagnosis-") || !strings.HasSuffix(offered, ".txt") {
		t.Fatalf("offered name %q", offered)
	}
	b, _ := os.ReadFile(path)
	report := string(b)
	if !strings.Contains(report, "Livery 网络诊断报告") || strings.Contains(report, "192.0.2.80") || strings.Contains(report, "192.0.2.10") {
		t.Fatalf("report:\n%s", report)
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("the report should be private to the user: %v", err)
	}
}
