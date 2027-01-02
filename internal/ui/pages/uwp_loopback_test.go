package pages

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/uwploopback"
)

type stubUWPBackend struct {
	mu        sync.Mutex
	supported bool
	elevated  bool
	apps      []uwploopback.AppContainer
	listErr   error
	applyErr  error
	applied   []uwploopback.Changes
}

func (b *stubUWPBackend) Supported() bool  { return b.supported }
func (b *stubUWPBackend) IsElevated() bool { return b.elevated }

func (b *stubUWPBackend) List() ([]uwploopback.AppContainer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.listErr != nil {
		return nil, b.listErr
	}
	return append([]uwploopback.AppContainer(nil), b.apps...), nil
}

func (b *stubUWPBackend) Apply(_ context.Context, ch uwploopback.Changes) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.applied = append(b.applied, ch)
	return b.applyErr
}

func waitTesterText(t *testing.T, tester *ui.Tester, text string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if tester.HasText(text) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q; visible texts: %v", text, tester.Texts())
}

func TestSettingsUWPLoopbackHiddenWhenUnsupported(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)

	sst := NewSettingsState(a)
	sst.UWP.Backend = &stubUWPBackend{supported: false}

	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		sst.Watch(a)
		SettingsWith(a, sst, p, ts)
	}, 960, 900)
	tester.Scroll(ui.Point{X: 480, Y: 450}, 0, 900)

	if tester.HasText("UWP 应用回环豁免") {
		t.Fatalf("UWP loopback row must stay hidden on unsupported OSes, texts: %v", tester.Texts())
	}
	assertCleanReactiveState(t, tester)
}

func TestSettingsUWPLoopbackFilterBatchSaveAndCancel(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)

	be := &stubUWPBackend{
		supported: true,
		elevated:  false,
		apps: []uwploopback.AppContainer{
			{SID: "S-1-15-2-1", Name: "OpenAI.Codex_2p2nqsd0c76g0", DisplayName: "ChatGPT", Exempt: true},
			{SID: "S-1-15-2-2", Name: "Microsoft.WindowsStore_8wekyb3d8bbwe", DisplayName: "Microsoft Store", Exempt: false},
			{SID: "S-1-15-2-3", Name: "Microsoft.GamingApp_8wekyb3d8bbwe", DisplayName: "Xbox", Exempt: false},
		},
	}
	sst := NewSettingsState(a)
	sst.UWP.Backend = be

	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		sst.Watch(a)
		SettingsWith(a, sst, p, ts)
	}, 960, 900)

	scrollToShow(t, tester, ui.Point{X: 480, Y: 450}, 900, "配置豁免")
	if err := tester.Click("配置豁免"); err != nil {
		t.Fatalf("Click(配置豁免): %v", err)
	}
	waitTesterText(t, tester, "Microsoft Store")

	// Clean state: Save disabled, UAC hint visible, 1/3 exempt.
	if !tester.HasText("已豁免 1 / 3") {
		t.Fatalf("expected 已豁免 1 / 3 summary, texts: %v", tester.Texts())
	}
	if !tester.HasText("保存时将请求管理员授权 (UAC)") {
		t.Fatalf("expected UAC hint when unprivileged, texts: %v", tester.Texts())
	}
	saveBtn, ok := tester.AccessNamed("保存修改")
	if !ok || !saveBtn.Disabled {
		t.Fatalf("expected 保存修改 disabled when no changes made, ok=%v btn=%+v", ok, saveBtn)
	}

	// Narrow search to "Microsoft" and click Select Visible -> only Microsoft Store & Xbox selected (ChatGPT unchanged).
	sst.UWP.Search.Set("Microsoft")
	tester.Frame()
	if tester.HasText("ChatGPT") || !tester.HasText("Microsoft Store") || !tester.HasText("Xbox") {
		t.Fatalf("search filter failed, texts: %v", tester.Texts())
	}
	if err := tester.Click("全选当前列表"); err != nil {
		t.Fatalf("Click(全选当前列表): %v", err)
	}
	tester.Frame()
	if !tester.HasText("已豁免 3 / 3") || !tester.HasText("有未保存修改") {
		t.Fatalf("expected 3/3 exempt and unsaved hint, texts: %v", tester.Texts())
	}

	// Clear search, switch to Exempt filter, uncheck ChatGPT.
	sst.UWP.Search.Set("")
	tester.Frame()
	if err := tester.Click("ChatGPT"); err != nil {
		t.Fatalf("Click(ChatGPT): %v", err)
	}
	tester.Frame()
	if !tester.HasText("已豁免 2 / 3") {
		t.Fatalf("expected 2/3 exempt after unchecking ChatGPT, texts: %v", tester.Texts())
	}

	// First save attempt: simulate UAC cancel -> modal stays open and edits remain intact.
	be.mu.Lock()
	be.applyErr = uwploopback.ErrCanceled
	be.mu.Unlock()
	if err := tester.Click("保存修改"); err != nil {
		t.Fatalf("Click(保存修改) cancel path: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if !sst.UWP.Saving.Peek() && len(a.PendingToasts) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !sst.UWP.Open.Peek() {
		t.Fatal("expected modal to remain open after UAC cancellation")
	}
	if !sst.UWP.Selected.PeekHas("S-1-15-2-2") || sst.UWP.Selected.PeekHas("S-1-15-2-1") {
		t.Fatalf("expected selections preserved after UAC cancel, got %v", sst.UWP.Selected.PeekKeys())
	}

	// Second save attempt: succeeds -> exact diff applied, modal closes, cached app slice released.
	be.mu.Lock()
	be.applyErr = nil
	be.applied = nil
	be.mu.Unlock()
	if err := tester.Click("保存修改"); err != nil {
		t.Fatalf("Click(保存修改) success path: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if !sst.UWP.Open.Peek() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sst.UWP.Open.Peek() {
		t.Fatal("expected modal to close after successful apply")
	}
	if len(sst.UWP.Apps.Peek()) != 0 || sst.UWP.Selected.PeekLen() != 0 {
		t.Fatalf("expected UWP cache released on close, apps=%d sel=%d", len(sst.UWP.Apps.Peek()), sst.UWP.Selected.PeekLen())
	}

	be.mu.Lock()
	defer be.mu.Unlock()
	if len(be.applied) != 1 {
		t.Fatalf("expected 1 Apply call, got %d", len(be.applied))
	}
	got := be.applied[0]
	if !slices.Equal(got.Add, []string{"S-1-15-2-2", "S-1-15-2-3"}) {
		t.Fatalf("Apply Add = %v, want [S-1-15-2-2 S-1-15-2-3]", got.Add)
	}
	if !slices.Equal(got.Remove, []string{"S-1-15-2-1"}) {
		t.Fatalf("Apply Remove = %v, want [S-1-15-2-1]", got.Remove)
	}

	assertCleanReactiveState(t, tester)
}
