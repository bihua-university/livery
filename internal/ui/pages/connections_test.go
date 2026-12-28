package pages

import (
	"testing"
	"time"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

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
