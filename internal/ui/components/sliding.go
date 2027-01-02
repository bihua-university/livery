package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/theme"
)

// Sidebar inactive text color: slightly richer than generic muted copy so navigation items stay
// crisp and scannable while the active capsule remains clearly distinct.
var navIdleFg = s.LightDark(s.RGBA(23, 23, 23, 0.78), s.RGBA(245, 245, 245, 0.80))

// NavItem describes one entry in a vertical sliding navigation list.
type NavItem struct {
	ID    string
	Icon  *ui.SVG
	Label string
	// Badge, if any, returns the count shown beside the label, following the App's state; ""
	// and "0" show none.
	Badge func() string
}

// SlidingNav renders a vertical navigation list with a spring-animated borderless capsule
// indicator. active returns the chosen item's ID, following the App's state, and onSelect
// runs as the user chooses another.
func SlidingNav(p theme.Palette, ts theme.TypeScale, items []NavItem, active func() string, onSelect func(id string)) {
	const (
		itemHeight float32 = 36
		itemGap    float32 = 4
		itemRadius float32 = 10
	)
	activeID := ui.NewMemo(active)
	selected := ui.NewSelector(activeID)
	activeIndex := ui.NewMemo(func() int {
		id := activeID.Get()
		for i, item := range items {
			if item.ID == id {
				return i
			}
		}
		return -1
	})
	activeStyle := s.Of(s.TextColor(p.Foreground), s.FontWeight(s.Semibold))
	hoverStyle := s.Hover(s.Background(p.Hover))
	ui.Column().Key("sliding-nav").Style(s.Grow(1), s.Gap(itemGap)).Children(func() {
		// Paint the active capsule as a sibling before all nav buttons so its opaque
		// background never covers earlier tabs while gliding downward.
		ui.Show(func() bool { return activeIndex.Get() >= 0 }, func() {
			ui.Box().Key("sliding-nav-pill").Style(
				s.Position(s.Absolute),
				s.Left(0), s.Right(0),
				s.Height(itemHeight),
				s.Top(func() float32 { return float32(max(activeIndex.Get(), 0)) * (itemHeight + itemGap) }),
				s.Radius(itemRadius),
				s.Background(p.NavActive),
				ui.Animate(&ui.Transition{Animation: ui.Snappy, Position: true}),
			)
		})
		for _, item := range items {
			id := item.ID
			ui.ButtonBase().Key("nav-"+id).Style(
				s.Height(itemHeight),
				s.Padding(0, 12),
				s.Gap(10),
				s.Radius(itemRadius),
				s.Justify(s.Start),
				s.Cursor(s.CursorPointer),
				s.TextColor(navIdleFg),
				s.Dynamic(func() s.Attr {
					if selected.Is(id) {
						return activeStyle
					}
					return hoverStyle
				}),
			).Label(item.Label).OnClick(func() { onSelect(id) }).Children(func() {
				ui.Icon(item.Icon).Style(s.FontSize(16))
				ui.Text(item.Label).Style(s.FontSize(ts.Base), s.Grow(1), s.SingleLine(true))
				if item.Badge != nil {
					shown := func() bool {
						b := item.Badge()
						return b != "" && b != "0"
					}
					ui.Show(shown, func() {
						ui.Text(item.Badge).Style(
							s.FontSize(ts.XS),
							s.Font(theme.MonoFont()),
							s.FontFeatures("tnum"),
							s.TextColor(p.ForegroundSubtle),
							s.FontWeight(s.Regular),
							s.NoShrink(true),
							s.SingleLine(true),
						)
					})
				}
			})
		}
	})
}
