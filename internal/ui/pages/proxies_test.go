package pages

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/core"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
)

func TestProxyGroupAccordionAnimation(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateTestPorts(t, pm)
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(func() {
		a.Shutdown()
	})
	a.CoreInfo.Status = model.CoreRunning
	a.ExpandedGroups = map[string]bool{
		"Primary":   true,
		"Secondary": false,
	}
	a.Groups = []model.ProxyGroup{
		{Name: "Primary", Type: "Selector", Now: "NodeA", All: []string{"NodeA", "NodeB"}},
		{Name: "Secondary", Type: "Selector", Now: "NodeC", All: []string{"NodeC", "NodeD", "NodeE", "NodeF"}},
	}
	a.Nodes = map[string]model.ProxyNode{
		"NodeA": {Name: "NodeA", Type: "Shadowsocks", Delay: 50},
		"NodeB": {Name: "NodeB", Type: "VMess", Delay: 80},
		"NodeC": {Name: "NodeC", Type: "Trojan", Delay: 40},
		"NodeD": {Name: "NodeD", Type: "VLESS", Delay: 60},
		"NodeE": {Name: "NodeE", Type: "Hysteria2", Delay: 90},
		"NodeF": {Name: "NodeF", Type: "Direct", Delay: 10},
	}

	tester := pageTester(a, Proxies, 960, 700)

	// Initially Primary is expanded, Secondary is collapsed (NodeD in body should not be rendered).
	if tester.HasText("NodeD") {
		t.Fatal("expected Secondary group to start collapsed without NodeD rendered")
	}

	// Click Secondary toggle to expand it and start the animation.
	if err := tester.Click("Secondary"); err != nil {
		t.Fatalf("Click(Secondary): %v", err)
	}
	if !a.IsGroupExpanded("Secondary") {
		t.Fatal("expected Secondary to be marked expanded after click")
	}
	if !tester.HasText("NodeD") {
		t.Fatal("expected NodeD to enter the animated clip container during expansion")
	}

	// Advance partway through the 220ms animation and verify it is animating smoothly.
	tester.Advance(110 * time.Millisecond)
	midNode, ok := tester.Find("NodeD")
	if !ok {
		t.Fatal("expected NodeD to be measurable mid-animation")
	}
	if !tester.FrameRequested() {
		t.Fatal("expected pending animation frame mid-expansion")
	}

	// Finish the animation and verify Secondary is settled at full height.
	tester.Advance(1000 * time.Millisecond)
	if tester.FrameRequested() {
		t.Fatal("expected animation to settle with no pending frames after 1s")
	}
	endNode, ok := tester.Find("NodeD")
	if !ok || endNode.H <= 0 || endNode.H < midNode.H {
		t.Fatalf("unexpected NodeD bounds after animation settled: end=%+v mid=%+v", endNode, midNode)
	}

	// Collapse Secondary and verify body remains rendered mid-collapse and is removed once settled.
	if err := tester.Click("Secondary"); err != nil {
		t.Fatalf("Click(Secondary) to collapse: %v", err)
	}
	if a.IsGroupExpanded("Secondary") {
		t.Fatal("expected Secondary to be marked collapsed after second click")
	}
	tester.Advance(80 * time.Millisecond)
	// The body plays its exit, collapsing; the Tester lists no text of what is leaving.
	if !tester.FrameRequested() {
		t.Fatal("expected the group's body to be collapsing")
	}

	tester.Advance(300 * time.Millisecond)
	if tester.HasText("NodeD") {
		t.Fatal("expected NodeD to be removed once collapse animation finishes")
	}
}

func TestProxyGroupHeaderFullHoverAndNoInitialBox(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateTestPorts(t, pm)
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.CoreInfo.Status = model.CoreRunning
	a.ExpandedGroups = map[string]bool{
		"Primary":   true,
		"Secondary": false,
	}
	a.Groups = []model.ProxyGroup{
		{Name: "Primary", Type: "Selector", Now: "NodeA", All: []string{"NodeA"}},
		{Name: "Secondary", Type: "Selector", Now: "NodeB", All: []string{"NodeB"}},
	}
	a.Nodes = map[string]model.ProxyNode{
		"NodeA": {Name: "NodeA", Type: "Direct", Delay: 10},
		"NodeB": {Name: "NodeB", Type: "Direct", Delay: 20},
	}

	tester := pageTester(a, Proxies, 960, 700)

	// Generated single-letter initial boxes ("P", "S") should not be rendered.
	for _, txt := range tester.Texts() {
		if txt == "P" || txt == "S" {
			t.Fatalf("unexpected generated initial square badge %q in texts: %v", txt, tester.Texts())
		}
	}

	// Clicking the nested speed test button inside an expanded header must not collapse the group.
	if err := tester.Click("组测速 Primary"); err != nil {
		t.Fatalf("Click(组测速 Primary): %v", err)
	}
	if !a.IsGroupExpanded("Primary") {
		t.Fatal("expected Primary to remain expanded when clicking speed test button")
	}

	// Verify hovering over the right side ("Selector" label) highlights the entire header,
	// including both the left and right ends of the Secondary header row.
	secHeader, ok := tester.Find("Secondary")
	if !ok {
		t.Fatal("expected Secondary header element")
	}
	selBadge, ok := tester.Find("Selector")
	if !ok {
		t.Fatal("expected Selector text inside Secondary header")
	}
	sampleY := int(secHeader.Y + 4)
	leftX := int(secHeader.X + 4)
	rightX := int(secHeader.X + secHeader.W - 4)

	tester.MoveTo(ui.Point{})
	baseImg := tester.Image()
	baseLeft := baseImg.RGBAAt(leftX, sampleY)
	baseRight := baseImg.RGBAAt(rightX, sampleY)

	tester.MoveTo(ui.Point{X: selBadge.X + selBadge.W/2, Y: selBadge.Y + selBadge.H/2})
	hoverImg := tester.Image()
	hoverLeft := hoverImg.RGBAAt(leftX, sampleY)
	hoverRight := hoverImg.RGBAAt(rightX, sampleY)

	if hoverLeft == baseLeft {
		t.Fatalf("expected left side of header to highlight when hovering right side (remained %v)", hoverLeft)
	}
	if hoverRight == baseRight {
		t.Fatalf("expected right side of header to highlight when hovering right side (remained %v)", hoverRight)
	}
}

func TestFallbackGroupCanPinAndUnpinNodeInMihomo(t *testing.T) {
	putCh := make(chan string, 2)
	delCh := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			var body struct {
				Name string `json:"name"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			putCh <- r.URL.Path + "=" + body.Name
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			delCh <- r.URL.Path
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := pm.Settings()
	s.ClashAPIHost = "127.0.0.1"
	s.ClashAPIPort = srv.Listener.Addr().(*net.TCPAddr).Port
	if err := pm.SaveSettings(s); err != nil {
		t.Fatal(err)
	}

	a := app.New(pm, core.NewManager(dir, dir, nil, nil))
	t.Cleanup(a.Shutdown)
	a.CoreInfo.Status = model.CoreRunning
	a.ExpandedGroups = map[string]bool{"Failover": true}
	a.Groups = []model.ProxyGroup{
		{Name: "Failover", Type: "Fallback", Now: "NodeA", All: []string{"NodeA", "NodeB"}},
	}
	a.Nodes = map[string]model.ProxyNode{
		"NodeA": {Name: "NodeA", Type: "Trojan", Delay: 40},
		"NodeB": {Name: "NodeB", Type: "Trojan", Delay: 65},
	}

	tester := pageTester(a, Proxies, 960, 700)

	if err := tester.Click("NodeB"); err != nil {
		t.Fatalf("Click(NodeB): %v", err)
	}
	select {
	case got := <-putCh:
		if got != "/proxies/Failover=NodeB" {
			t.Fatalf("PUT = %q, want /proxies/Failover=NodeB", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PUT /proxies/Failover")
	}
	if a.Groups[0].Now != "NodeB" || a.Groups[0].Fixed != "NodeB" {
		t.Fatalf("expected Failover pinned to NodeB, got %+v", a.Groups[0])
	}
	tester.Frame()
	if !tester.HasText("已固定 · NodeB") {
		t.Fatalf("expected pinned subtitle, texts: %v", tester.Texts())
	}

	if err := tester.Click("取消固定 Failover"); err != nil {
		t.Fatalf("Click(取消固定 Failover): %v", err)
	}
	select {
	case got := <-delCh:
		if got != "/proxies/Failover" {
			t.Fatalf("DELETE = %q, want /proxies/Failover", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for DELETE /proxies/Failover")
	}
	if a.Groups[0].Fixed != "" {
		t.Fatalf("expected Fixed cleared after unpin, got %+v", a.Groups[0])
	}
}

func TestProxiesToggleSingleAndTwoColumnLayout(t *testing.T) {
	dir := t.TempDir()
	pm, err := profile.NewManager(dir)
	if err != nil {
		t.Fatalf("profile.NewManager: %v", err)
	}
	isolateTestPorts(t, pm)
	cm := core.NewManager(dir, dir, nil, nil)
	a := app.New(pm, cm)
	t.Cleanup(a.Shutdown)
	a.CoreInfo.Status = model.CoreRunning
	a.ExpandedGroups = map[string]bool{"Primary": true}
	a.Groups = []model.ProxyGroup{
		{Name: "Primary", Type: "Selector", Now: "NodeA", All: []string{"NodeA", "NodeB", "NodeC", "NodeD"}},
	}
	a.Nodes = map[string]model.ProxyNode{
		"NodeA": {Name: "NodeA", Type: "Trojan", Delay: 40},
		"NodeB": {Name: "NodeB", Type: "VLESS", Delay: 65},
		"NodeC": {Name: "NodeC", Type: "Hysteria2", Delay: 88},
		"NodeD": {Name: "NodeD", Type: "Shadowsocks", Delay: 120},
	}

	tester := pageTester(a, Proxies, 1000, 700)

	// Default 1-column layout: child nodes are indented under the group header and stack vertically.
	// (NodeA also appears in the group header subtitle because it is active.)
	rHdr, okHdr := tester.Find("Primary")
	rB, okB := tester.Find("NodeB")
	rC, okC := tester.Find("NodeC")
	if !okHdr || !okB || !okC {
		t.Fatalf("expected Primary, NodeB, and NodeC bounds in 1-column mode, okHdr=%v okB=%v okC=%v", okHdr, okB, okC)
	}
	if rB.X <= rHdr.X {
		t.Fatalf("expected child node rows to be indented under group header: hdr=%+v NodeB=%+v", rHdr, rB)
	}
	if rC.Y <= rB.Y || rC.X != rB.X {
		t.Fatalf("expected vertical stack in 1-column mode: NodeB=%+v NodeC=%+v", rB, rC)
	}

	// Switch to 2-column layout: NodeB sits at row 1 col 2; NodeC and NodeD share row 2 side-by-side.
	if err := tester.Click("双列布局"); err != nil {
		t.Fatalf("Click(双列布局): %v", err)
	}
	tester.Advance(300 * time.Millisecond)
	rB2, _ := tester.Find("NodeB")
	rC2, _ := tester.Find("NodeC")
	rD2, _ := tester.Find("NodeD")
	if rC2.Y != rD2.Y || rD2.X <= rC2.X {
		t.Fatalf("expected NodeC and NodeD side-by-side in 2-column mode: NodeC=%+v NodeD=%+v", rC2, rD2)
	}
	if rC2.Y <= rB2.Y || rB2.X != rD2.X {
		t.Fatalf("expected NodeB in row 1 col 2 above NodeD in 2-column mode: NodeB=%+v NodeC=%+v NodeD=%+v", rB2, rC2, rD2)
	}
	if a.SettingsData.ProxyNodeColumns != 2 {
		t.Fatalf("SettingsData.ProxyNodeColumns = %d, want 2", a.SettingsData.ProxyNodeColumns)
	}

	// Wait for async persistence to settings.json.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && pm.Settings().ProxyNodeColumns != 2 {
		time.Sleep(10 * time.Millisecond)
	}
	if got := pm.Settings().ProxyNodeColumns; got != 2 {
		t.Fatalf("persisted ProxyNodeColumns = %d, want 2", got)
	}

	// Switch back to 1-column layout.
	if err := tester.Click("单列布局"); err != nil {
		t.Fatalf("Click(单列布局): %v", err)
	}
	tester.Advance(300 * time.Millisecond)
	rB1, _ := tester.Find("NodeB")
	rC1, _ := tester.Find("NodeC")
	if rC1.Y <= rB1.Y || rC1.X != rB1.X {
		t.Fatalf("expected vertical stack restored in 1-column mode: NodeB=%+v NodeC=%+v", rB1, rC1)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && pm.Settings().ProxyNodeColumns != 1 {
		time.Sleep(10 * time.Millisecond)
	}
	if got := pm.Settings().ProxyNodeColumns; got != 1 {
		t.Fatalf("persisted ProxyNodeColumns = %d, want 1", got)
	}

	assertCleanReactiveState(t, tester)
}
