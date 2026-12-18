package components

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/theme"
)

func TestSlidingNavKeepsTextVisibleWhileSliding(t *testing.T) {
	p := theme.Colors()
	ts := theme.NewScale(func() float32 { return 14 })
	active := ui.NewSignal("overview")
	items := []NavItem{
		{ID: "overview", Icon: icons.Overview, Label: "概览"},
		{ID: "proxies", Icon: icons.Proxies, Label: "代理"},
		{ID: "settings", Icon: icons.Settings, Label: "设置"},
	}

	tester := ui.NewTester(func() {
		ui.Current().SetThemes(theme.BuildUIThemes(14))
		ui.Column().Style(s.Width(124), s.Padding(8), s.Background(p.Sidebar)).Children(func() {
			SlidingNav(p, ts, items, active.Get, func(id string) { active.Set(id) })
		})
	}, 200, 200)
	tester.Frame()

	bounds := make(map[string]ui.Rect, len(items))
	for _, it := range items {
		r, ok := tester.Find(it.Label)
		if !ok {
			t.Fatalf("missing nav item %q", it.Label)
		}
		bounds[it.ID] = r
	}

	bgAt := func(id string) color.RGBA {
		r := bounds[id]
		return tester.Image().RGBAAt(int(r.X)+100, int(r.Y+r.H/2))
	}
	inkAt := func(id string) int {
		img, r, bg := tester.Image(), bounds[id], bgAt(id)
		n := 0
		for y := int(r.Y) + 4; y < int(r.Y+r.H)-4; y++ {
			for x := int(r.X) + 4; x < int(r.X+r.W)-4; x++ {
				c := img.RGBAAt(x, y)
				if int(bg.R)-int(c.R) > 40 || int(bg.G)-int(c.G) > 40 || int(bg.B)-int(c.B) > 40 {
					n++
				}
			}
		}
		return n
	}

	// Verify downward switching keeps earlier tabs visible while the pill slides across them.
	baseline := inkAt("proxies")
	if err := tester.Click("设置"); err != nil {
		t.Fatalf("Click(设置): %v", err)
	}
	if got, want := bgAt("overview"), (color.RGBA{R: 255, G: 255, B: 255, A: 255}); got != want {
		t.Fatalf("frame 0 pill did not start at overview: bg=%v", got)
	}
	for f := 0; f < 8; f++ {
		for _, id := range []string{"overview", "proxies"} {
			if ink := inkAt(id); ink < baseline*3/4 {
				t.Errorf("frame %d: %s text occluded (ink=%d, baseline=%d, bg=%v)", f, id, ink, baseline, bgAt(id))
			}
		}
		tester.Advance(16 * time.Millisecond)
	}

	if u, w, e := tester.Untracked(), tester.OwnedWrites(), tester.StaticEffects(); len(u)+len(w)+len(e) > 0 {
		t.Errorf("reactive issues: untracked=%v ownedWrites=%v staticEffects=%v", u, w, e)
	}
}
