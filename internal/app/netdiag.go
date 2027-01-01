package app

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/netdiag"
)

// diagState is the network diagnosis the Diagnose page shows: the results of the last run,
// updated as each check ends.
type diagState struct {
	DiagResults    []netdiag.Result
	DiagRunning    bool
	DiagStartedAt  time.Time
	DiagFinishedAt time.Time
	DiagExporting  bool
	// DiagKeepAddresses keeps IP addresses in exported reports, which mask them by default.
	DiagKeepAddresses bool

	diagMu     sync.Mutex // guards diagCancel, which Shutdown reads from any goroutine
	diagCancel context.CancelFunc
	diagGen    uint64
}

// diagEnv is how the diagnosis reaches the system; E2E builds replace it.
var diagEnv = netdiag.DefaultEnv

// diagReportPath asks where to save a report offered as name, "" when the user cancels; E2E
// builds replace it.
var diagReportPath = func(a *App, name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      a.win,
		Title:       a.Tr("导出诊断报告", "Export diagnosis report"),
		DefaultPath: name,
		Filters:     []mygo.FileFilter{{Name: a.Tr("文本文件", "Text file"), Extensions: []string{"txt"}}},
	})
}

// diagInput is what the diagnosis checks against, taken on the main thread as it starts.
func (a *App) diagInput() netdiag.Input {
	s := a.PM.Settings()
	in := netdiag.Input{
		GOOS: runtime.GOOS,
		Core: netdiag.Core{
			Found:            a.CoreInfo.Found,
			Status:           a.CoreInfo.Status,
			External:         a.CoreInfo.External,
			ManagedByService: a.CoreInfo.ManagedByService,
			PID:              a.CoreInfo.PID,
			Version:          a.CoreInfo.Version,
			LastError:        a.CoreInfo.LastError,
			StartedAt:        a.CoreStartedAt,
		},
		APIHost:           s.ClashAPIHost,
		APIPort:           s.ClashAPIPort,
		APISecret:         s.ClashAPISecret,
		MixedPort:         a.activeEffectiveMixedPort(s),
		SystemProxy:       s.SystemProxyEnabled,
		SystemProxyBypass: s.SystemProxyBypass,
		TUN:               s.TUNEnabled,
		TUNDevice:         s.TUNInterfaceName,
	}
	if a.CoreRestarting || a.CoreStarting {
		in.Core.Status = model.CoreStarting
	}
	if prof, ok := a.PM.ActiveProfile(); ok {
		in.Subscription = netdiag.Subscription{Kind: prof.Kind, URL: prof.URL, UserAgent: prof.UserAgent, UseProxy: prof.UseProxyUpdate}
		if prof.Kind != "remote" {
			in.Subscription = netdiag.Subscription{Kind: "local"}
		}
	}
	return in
}

// withAccount adds the OS account's name and home to in, for redaction. The lookup may ask a
// directory service, so it runs off the main thread.
func withAccount(in netdiag.Input) netdiag.Input {
	if u, err := user.Current(); err == nil {
		in.Username = u.Username
	}
	in.HomeDir, _ = os.UserHomeDir()
	return in
}

// DiagCounts tallies the results shown.
func (a *App) DiagCounts() netdiag.Counts { return netdiag.Count(a.DiagResults) }

// StartDiagnosis runs every check of the network diagnosis in the background, unless one runs.
// Results arrive on the main thread as each check ends. It reads only: nothing is changed.
func (a *App) StartDiagnosis() {
	if a.DiagRunning || a.shuttingDown.Load() {
		return
	}
	in := a.diagInput()
	ctrl := a.APIClient()
	env := diagEnv()
	a.diagGen++
	gen := a.diagGen
	ctx, cancel := context.WithCancel(context.Background())
	a.diagMu.Lock()
	a.diagCancel = cancel
	a.diagMu.Unlock()
	a.DiagRunning = true
	a.DiagStartedAt = time.Now()
	a.DiagFinishedAt = time.Time{}
	a.DiagResults = netdiag.PendingResults()
	a.LogApp("info", "Network diagnosis started")

	go func() {
		defer cancel()
		netdiag.Run(ctx, withAccount(in), env, ctrl, func(r netdiag.Result) {
			a.UpdateUI(func() {
				if gen != a.diagGen {
					return
				}
				for i := range a.DiagResults {
					if a.DiagResults[i].ID == r.ID {
						a.DiagResults[i] = r
					}
				}
			})
		})
		a.UpdateUI(func() {
			if gen != a.diagGen {
				return
			}
			a.DiagRunning = false
			a.diagMu.Lock()
			a.diagCancel = nil
			a.diagMu.Unlock()
			a.DiagFinishedAt = time.Now()
			c := a.DiagCounts()
			a.LogApp("info", "Network diagnosis finished: "+countsLine(c))
		})
	}()
}

func countsLine(c netdiag.Counts) string {
	return fmt.Sprintf("ok %d, problems %d, skipped %d, undetermined %d", c.Pass, c.Fail, c.Skip, c.Unknown)
}

// cancelDiagnosis stops a run in flight, whose results are then dropped.
func (a *App) cancelDiagnosis() {
	a.diagMu.Lock()
	defer a.diagMu.Unlock()
	if a.diagCancel != nil {
		a.diagCancel()
		a.diagCancel = nil
	}
}

// DiagnosisReport renders the results shown as the exported report, in the interface's language.
func (a *App) DiagnosisReport(now time.Time) string {
	var took time.Duration
	if !a.DiagFinishedAt.IsZero() {
		took = a.DiagFinishedAt.Sub(a.DiagStartedAt)
	}
	return netdiag.Report(a.DiagResults, netdiag.ReportMeta{
		GeneratedAt:   now,
		Duration:      took,
		AppVersion:    strings.TrimSpace(mygo.App.Version()),
		Platform:      runtime.GOOS + "/" + runtime.GOARCH,
		KeepAddresses: a.DiagKeepAddresses,
		ProbeAddrs:    diagEnv().ProbeAddrs,
	}, a.English())
}

// ExportDiagnosis asks where to save the report of the last finished run, and saves it there.
func (a *App) ExportDiagnosis() {
	if a.DiagRunning || a.DiagExporting || a.DiagFinishedAt.IsZero() {
		return
	}
	now := time.Now()
	report := a.DiagnosisReport(now)
	name := netdiag.ReportFileName(now)
	a.DiagExporting = true
	go func() {
		path, err := diagReportPath(a, name)
		if err == nil && path != "" {
			if filepath.Ext(path) == "" {
				path += ".txt"
			}
			err = os.WriteFile(path, []byte(report), 0o600)
		}
		a.UpdateUI(func() {
			a.DiagExporting = false
			switch {
			case err != nil:
				a.Notify(a.Tr("导出诊断报告失败: ", "Exporting the report failed: ") + err.Error())
			case path != "":
				a.Notify(a.Tr("诊断报告已导出: ", "Report exported: ") + filepath.Base(path))
			}
		})
	}()
}
