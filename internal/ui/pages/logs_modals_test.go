package pages

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/theme"
)

func TestLogsAutoScrollTogglePreservesViewport(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)

	a.Page = app.PageLogs
	a.SyncActivePage()
	lst := NewLogsState()
	base := time.Now().Add(-2 * time.Minute)
	for i := range 80 {
		a.LogStore.Append(model.LogEntry{
			Time:    base.Add(time.Duration(i) * time.Second),
			Level:   "info",
			Source:  "mihomo",
			Message: fmt.Sprintf("log-entry-%03d", i),
		})
	}

	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		LogsWith(a, lst, p, ts)
	}, 960, 420)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if tester.HasText("log-entry-079") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !tester.HasText("log-entry-079") {
		t.Fatalf("expected latest log entry visible with auto-scroll on, texts: %v", tester.Texts())
	}

	// Turning auto-scroll off must not remount ui.List or snap back to log-entry-000.
	if err := tester.Click("自动滚动"); err != nil {
		t.Fatalf("Click(自动滚动): %v", err)
	}
	tester.Frame()
	if lst.AutoScroll.Peek() {
		t.Fatal("expected AutoScroll to toggle off")
	}
	if !tester.HasText("log-entry-079") || tester.HasText("log-entry-000") {
		t.Fatalf("toggling auto-scroll off snapped viewport to top, texts: %v", tester.Texts())
	}

	assertCleanReactiveState(t, tester)
}

func TestDeleteAlertDefaultsToCancelOnEnter(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	p2, err := pm.CreateBlank("Second")
	if err != nil {
		t.Fatalf("CreateBlank: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.Profiles = pm.Profiles()
	pst := NewProfilesState()
	pst.DeleteTargetID = p2.ID
	pst.ShowDelete.Set(true)

	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		ProfilesWith(a, pst, p, ts)
	}, 960, 640)
	tester.Frame()
	tester.KeyPress(0, ui.KeyEnter)
	tester.Frame()

	if pst.ShowDelete.Peek() {
		t.Fatal("expected Enter on AlertDialog to dismiss the dialog")
	}
	if len(pm.Profiles()) != 2 {
		t.Fatalf("expected Enter to activate Cancel rather than Delete, remaining profiles: %d", len(pm.Profiles()))
	}

	assertCleanReactiveState(t, tester)
}

func TestGlobalScriptToggleDoesNotMutateWhenBusy(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.SavingScript = true

	tester := pageTester(a, Profiles, 960, 720)
	tester.Frame()
	_ = tester.Click("启用全局扩展脚本")
	tester.Frame()

	if a.SettingsData.GlobalScriptEnabled {
		t.Fatal("expected GlobalScriptEnabled to remain false while SavingScript is true")
	}

	assertCleanReactiveState(t, tester)
}

func TestCustomRuleToggleUpdatesAsyncWithoutRebuildingRow(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	if err := pm.UpdateSettings(func(s *model.AppSettings) {
		s.CustomRules = []model.CustomRule{
			{ID: "r1", Enabled: true, Prepend: true, MatchType: "domain", Pattern: "example.com", Outbound: "direct"},
		}
	}); err != nil {
		t.Fatal(err)
	}
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.Page = app.PageRules
	a.SyncActivePage()

	tester := pageTester(a, Rules, 960, 640)
	// Wait for initial async SyncRulesForView load to settle before measuring Made.
	initDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(initDeadline) {
		tester.Frame()
		if a.IsRulesLoaded() && !a.RulesLoading {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	beforeSw, ok := tester.AccessNamed("example.com")
	if !ok || !beforeSw.Checked {
		t.Fatalf("expected checked custom rule switch before toggle, ok=%v info=%+v", ok, beforeSw)
	}

	if err := tester.Click("example.com"); err != nil {
		t.Fatalf("Click(example.com toggle): %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if !a.SavingPreference && len(a.SettingsData.CustomRules) == 1 && !a.SettingsData.CustomRules[0].Enabled {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tester.Frame()

	if a.SettingsData.CustomRules[0].Enabled || pm.Settings().CustomRules[0].Enabled {
		t.Fatal("expected custom rule Enabled to persist as false")
	}
	afterSw, ok := tester.AccessNamed("example.com")
	if !ok || afterSw.Checked {
		t.Fatalf("expected unchecked custom rule switch after toggle, ok=%v info=%+v", ok, afterSw)
	}
	if afterSw.ID != beforeSw.ID {
		t.Fatalf("toggling custom rule recreated switch element: before ID=%d, after ID=%d", beforeSw.ID, afterSw.ID)
	}

	assertCleanReactiveState(t, tester)
}
