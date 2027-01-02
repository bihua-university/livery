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

// TestConnectionsStayAtTheTopAsRatesReorderThem checks that a table sorted by speed keeps showing
// the fastest connections, rather than following the one that used to be first down the list.
func TestConnectionsStayAtTheTopAsRatesReorderThem(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateTestPorts(t, pm)
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.CoreInfo.Status = model.CoreRunning
	const n = 60
	// snapshot has n connections, the first of them the fastest, or the slowest when reversed.
	snapshot := func(reversed bool) []model.Connection {
		conns := make([]model.Connection, n)
		for i := range conns {
			rate := n - i
			if reversed {
				rate = i + 1
			}
			conns[i] = model.Connection{
				ID: fmt.Sprint(i), Metadata: model.ConnectionMetadata{Host: fmt.Sprintf("host-%d.example", i), DestinationPort: "443"},
				Start: time.Now(), RateKnown: true, DownloadRate: int64(rate) << 10,
			}
		}
		return conns
	}
	cst := NewConnectionsState()
	cst.Sort.Set(ui.SortOrder{Column: "down-rate", Descending: true})
	a.Conns = snapshot(false)

	tester := pageTester(a, func(a *app.App, p theme.Palette, ts theme.TypeScale) {
		ConnectionsWith(a, cst, p, ts)
	}, 960, 400)
	// Rows are sorted off the main thread.
	waitFirst := func(host string) {
		t.Helper()
		for range 200 {
			tester.Frame()
			if rows := a.ConnectionRows(cst.Tab.Peek(), cst.Search.Peek(), cst.Sort.Peek()); len(rows) == n && app.ConnectionAddress(rows[0]) == host {
				tester.Frame()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("%s was never sorted first", host)
	}
	waitFirst("host-0.example:443")
	if !tester.HasExactText("host-0.example:443") {
		t.Fatalf("the fastest connection should show at the top: %v", tester.Texts())
	}

	// A new snapshot, as reconcileConnections takes it in, turns the order around.
	a.UpdateUI(func() {
		a.ReleaseConnectionView()
		a.Conns = snapshot(true)
	})
	waitFirst("host-59.example:443")
	if !tester.HasExactText("host-59.example:443") || tester.HasExactText("host-0.example:443") {
		t.Errorf("the table should stay at the top, on what is the fastest now: %v", tester.Texts())
	}
}

func TestConnectionsShowRatesOfActiveOnesOnly(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateTestPorts(t, pm)
	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.CoreInfo.Status = model.CoreRunning
	conn := func(id string) model.Connection {
		return model.Connection{
			ID: id, Metadata: model.ConnectionMetadata{Host: id + ".example", DestinationPort: "443", Network: "tcp", Type: "HTTPS"},
			Rule: "Match", Chains: []string{"Tokyo 01"}, Download: 8 << 20, Upload: 64 << 10, Start: time.Now(),
		}
	}
	a.Conns = []model.Connection{conn("open")}
	a.ClosedConns = []model.Connection{conn("gone")}

	tester := pageTester(a, Connections, 960, 640)
	tester.Frame()
	for _, text := range []string{"下行速度", "上行速度", "下行", "上行", "open.example:443", "-", "8.00 MB", "64.0 KB"} {
		if !tester.HasExactText(text) {
			t.Errorf("before any rate is known the table should show %q: %v", text, tester.Texts())
		}
	}

	a.UpdateUI(func() {
		c := conn("open")
		c.RateKnown, c.DownloadRate = true, 1536
		a.Conns = []model.Connection{c}
	})
	tester.Frame()
	for _, text := range []string{"1.5 KB/s", "0 B/s"} {
		if !tester.HasExactText(text) {
			t.Errorf("the table should show the rate %q: %v", text, tester.Texts())
		}
	}
	if tester.HasExactText("-") {
		t.Error("no dash should stay once the rates are known")
	}

	if err := tester.Click("已关闭 (1)"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(300 * time.Millisecond)
	if !tester.HasExactText("gone.example:443") || !tester.HasExactText("下行") || !tester.HasExactText("8.00 MB") {
		t.Errorf("the closed tab should list what each connection carried: %v", tester.Texts())
	}
	if tester.HasExactText("下行速度") || tester.HasExactText("上行速度") || tester.HasExactText("-") {
		t.Errorf("closed connections should have no rate columns: %v", tester.Texts())
	}

	if err := tester.Click("活跃连接 (1)"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(300 * time.Millisecond)
	if !tester.HasExactText("1.5 KB/s") {
		t.Errorf("the active tab should show rates again: %v", tester.Texts())
	}
	if u, w, e := tester.Untracked(), tester.OwnedWrites(), tester.StaticEffects(); len(u)+len(w)+len(e) > 0 {
		t.Errorf("reactive mistakes: untracked %v, owned writes %v, static effects %v", u, w, e)
	}
}
