package pages

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/theme"
)

// pageTester shows page for a in a Tester w by h DIPs, as the window shows it: attached to the
// App, whose changes then wake it, in the app's themes.
func pageTester(a *app.App, page func(*app.App, theme.Palette, theme.TypeScale), w, h float32) *ui.Tester {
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
