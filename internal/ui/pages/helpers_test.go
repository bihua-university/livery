package pages

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/profile"
	"github.com/bihua-university/livery/internal/theme"
)

// isolateTestPorts points ClashAPIPort and MixedPort at an isolated loopback handler so UI tests
// never send requests to a real proxy core running on the host's default 9090/7890 ports.
func isolateTestPorts(tb testing.TB, pm *profile.Manager) {
	tb.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	tb.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	s := pm.Settings()
	s.ClashAPIHost = "127.0.0.1"
	s.ClashAPIPort = port
	s.MixedPort = port
	if err := pm.SaveSettings(s); err != nil {
		tb.Fatalf("isolateTestPorts: %v", err)
	}
}

// pageTester shows page for a in a Tester w by h DIPs, as the window shows it: attached to the
// App, whose changes then wake it, in the app's themes.
func pageTester(a *app.App, page func(*app.App, theme.Palette, theme.TypeScale), w, h float32) *ui.Tester {
	if a.CoreInfo.Status == model.CoreRunning && a.PM.Settings().ClashAPIPort == model.DefaultClashAPIPort {
		panic("UI test with CoreRunning must isolate ClashAPIPort from host default 9090 (call isolateTestPorts)")
	}
	return ui.NewTester(func() {
		a.AttachUI(ui.Current())
		ui.Current().SetThemes(theme.BuildUIThemes(14))
		page(a, theme.Colors(), theme.Scale(14))
	}, w, h)
}

// animating reports whether the window will paint again by itself: a frame asked for, or a timer
// that paints a drawing at a rate of its own (Painter.AnimationFrameRate) waiting.
func animating(tester *ui.Tester) bool {
	return tester.FrameRequested() || tester.Timers() > 0
}

// scrollToShow scrolls the window's scroll view under at until the element labeled label shows
// whole in a window h DIPs tall.
func scrollToShow(t *testing.T, tester *ui.Tester, at ui.Point, h float32, label string) {
	t.Helper()
	for range 60 {
		if r, ok := tester.Find(label); ok && r.Y >= 0 && r.Y+r.H <= h {
			return
		}
		tester.Scroll(at, 0, 120)
	}
	t.Fatalf("scrolling never showed %q", label)
}
