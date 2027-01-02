package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/theme"
)

// ActionButton renders a compact neutral outline button. Its label may follow the App's state.
func ActionButton[L ui.StringValue](p theme.Palette, ts theme.TypeScale, icon *ui.SVG, label L) ui.Element {
	return ui.ButtonBase().Style(
		s.Height(28),
		s.Padding(0, 10),
		s.Gap(6),
		s.Radius(theme.RadiusLG),
		s.Background(p.Card),
		s.BorderWidth(1),
		s.BorderColor(p.Border),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(p.SurfaceHover), s.BorderColor(p.BorderHover)),
		s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
	).Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
		}
		ui.Text(label).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
	})
}

// PrimaryActionButton renders a compact high-emphasis primary button. Its label may follow the
// App's state.
func PrimaryActionButton[L ui.StringValue](p theme.Palette, ts theme.TypeScale, icon *ui.SVG, label L) ui.Element {
	return ui.ButtonBase().Style(
		s.Height(28),
		s.Padding(0, 12),
		s.Gap(6),
		s.Radius(theme.RadiusLG),
		s.Background(p.Primary),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Opacity(0.9)),
		s.Disabled(s.Opacity(0.40), s.Cursor(s.CursorDefault)),
	).Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(s.FontSize(14), s.TextColor(p.PrimaryForeground))
		}
		ui.Text(label).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.PrimaryForeground), s.SingleLine(true))
	})
}

// EmphasizedActionButton renders a quiet neutral outline button that switches to filled primary
// styling only while active returns true (for example, when a form has unsaved changes or an
// update is ready to install).
func EmphasizedActionButton[L ui.StringValue](p theme.Palette, ts theme.TypeScale, icon *ui.SVG, label L, active func() bool) ui.Element {
	return ui.ButtonBase().Style(
		s.Height(28),
		s.Padding(0, 10),
		s.Gap(6),
		s.Radius(theme.RadiusLG),
		s.Background(p.Card),
		s.BorderWidth(1),
		s.BorderColor(p.Border),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(p.SurfaceHover), s.BorderColor(p.BorderHover)),
		s.When(active,
			s.Background(p.Primary),
			s.BorderColor(p.Primary),
			s.Hover(s.Background(p.Primary), s.BorderColor(p.Primary), s.Opacity(0.9)),
		),
		s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
	).Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(
				s.FontSize(14),
				s.TextColor(p.ForegroundSubtle),
				s.When(active, s.TextColor(p.PrimaryForeground)),
			)
		}
		ui.Text(label).Style(
			s.FontSize(ts.SM),
			s.FontWeight(s.Medium),
			s.TextColor(p.Foreground),
			s.When(active, s.TextColor(p.PrimaryForeground)),
			s.SingleLine(true),
		)
	})
}

// LiveActionButton is ActionButton whose icon and label follow the state label reads, for a
// button whose wording changes with what it does (Pause/Resume).
func LiveActionButton(p theme.Palette, ts theme.TypeScale, look func() (icon *ui.SVG, label string)) ui.Element {
	return ui.ButtonBase().Style(
		s.Height(28),
		s.Padding(0, 10),
		s.Gap(6),
		s.Radius(theme.RadiusLG),
		s.Background(p.Card),
		s.BorderWidth(1),
		s.BorderColor(p.Border),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(p.SurfaceHover), s.BorderColor(p.BorderHover)),
	).Children(func() {
		ui.Icon(func() *ui.SVG { icon, _ := look(); return icon }).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
		ui.Text(func() string { _, label := look(); return label }).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
	})
}

// IconActionButton renders a square 28x28 icon-only button with an accessible label and tooltip.
func IconActionButton(p theme.Palette, icon *ui.SVG, tooltip string) ui.Element {
	return ui.ButtonBase().Style(
		s.Width(28),
		s.Height(28),
		s.Radius(theme.RadiusLG),
		s.Background(p.Card),
		s.BorderWidth(1),
		s.BorderColor(p.Border),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(p.SurfaceHover), s.BorderColor(p.BorderHover)),
		s.Disabled(s.Opacity(0.45), s.Cursor(s.CursorDefault)),
	).Label(tooltip).Tooltip(tooltip).Children(func() {
		ui.Icon(icon).Style(s.FontSize(14), s.TextColor(p.ForegroundSubtle))
	})
}

// slidingPill is the identity a segmented control's or the navigation's active pill shares with
// itself in the item chosen before, so that it slides from there (ui.Transition.Match).
type slidingPill struct{ owner *byte }

// newSlidingPill returns the attributes of a pill that fills the item holding it, behind its
// content, and slides from the item that held it before.
func newSlidingPill(look s.Attr) s.Attr {
	return s.Of(
		s.Position(s.Absolute),
		s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
		s.ZIndex(-1),
		look,
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Match: slidingPill{new(byte)}, Position: true, Size: true}),
	)
}

// Segmented renders a compact segmented control choosing an index, with a sliding active pill.
func Segmented(p theme.Palette, ts theme.TypeScale, selected *ui.Signal[int], labels []string) ui.Element {
	fns := make([]func() string, len(labels))
	for i, lbl := range labels {
		fns[i] = func() string { return lbl }
	}
	return SegmentedFunc(p, ts, selected, fns)
}

// SegmentedFunc is Segmented whose labels follow what the functions read, as counts beside them.
func SegmentedFunc(p theme.Palette, ts theme.TypeScale, selected *ui.Signal[int], labels []func() string) ui.Element {
	seg := ui.SegmentedBase(selected)
	pill := newSlidingPill(s.Of(
		s.Radius(theme.RadiusMD),
		s.Background(p.TabActive),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.12)}),
	))
	seg.Group.Style(
		s.Background(p.Tab),
		s.Radius(theme.RadiusLG),
		s.Padding(3),
		s.Gap(2),
	).Children(func() {
		for i, lbl := range labels {
			seg.Segment().Style(
				s.Height(24),
				s.Padding(0, 10),
				s.Justify(s.Center),
				s.Radius(theme.RadiusMD),
				s.Cursor(s.CursorPointer),
				s.FontSize(ts.SM),
				s.FontWeight(s.Medium),
				s.TextColor(p.ForegroundSubtle),
				s.ZIndex(1),
				s.Hover(s.TextColor(p.Foreground)),
				s.Checked(s.ZIndex(0), s.Background(s.Transparent), s.TextColor(p.Foreground)),
			).Label(lbl).Children(func() {
				ui.Show(func() bool { return selected.Get() == i }, func() {
					ui.Box().Style(pill)
				})
				ui.Text(lbl).Style(s.SingleLine(true))
			})
		}
	})
	return seg.Group
}

// IconSegmentOption pairs an icon with its accessible label and tooltip in SegmentedIcons.
type IconSegmentOption struct {
	Icon  *ui.SVG
	Label string
}

// SegmentedIcons renders a compact icon-only segmented control with a sliding active pill.
func SegmentedIcons(p theme.Palette, selected *ui.Signal[int], opts []IconSegmentOption) ui.Element {
	seg := ui.SegmentedBase(selected)
	pill := newSlidingPill(s.Of(
		s.Radius(theme.RadiusMD),
		s.Background(p.TabActive),
		s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.12)}),
	))
	seg.Group.Style(
		s.Background(p.Tab),
		s.Radius(theme.RadiusLG),
		s.Padding(3),
		s.Gap(2),
	).Children(func() {
		for i, opt := range opts {
			seg.Segment().Style(
				s.Width(26),
				s.Height(24),
				s.Justify(s.Center),
				s.Align(s.Center),
				s.Radius(theme.RadiusMD),
				s.Cursor(s.CursorPointer),
				s.TextColor(p.ForegroundSubtle),
				s.ZIndex(1),
				s.Hover(s.TextColor(p.Foreground)),
				s.Checked(s.ZIndex(0), s.Background(s.Transparent), s.TextColor(p.Foreground)),
			).Label(opt.Label).Tooltip(opt.Label).Children(func() {
				ui.Show(func() bool { return selected.Get() == i }, func() {
					ui.Box().Style(pill)
				})
				ui.Icon(opt.Icon).Style(s.FontSize(13))
			})
		}
	})
	return seg.Group
}

// EqualSegments is the style of a segmented control of n segments filling its width, each as
// wide as the others.
func EqualSegments(n int) s.Attr {
	return s.Of(s.Grow(1), s.Columns(s.Repeat(n, s.Fr(1))))
}

// SegmentOption pairs a typed option value with its display label in SegmentedValue.
type SegmentOption[T comparable] struct {
	Value T
	Label string
}

// SegmentedValue renders a segmented control showing the option current returns, which follows
// the App's state, and calling onChange with the option the user chooses.
func SegmentedValue[T comparable](t Tracker, p theme.Palette, ts theme.TypeScale, current func() T, opts []SegmentOption[T], onChange func(T)) ui.Element {
	labels := make([]string, len(opts))
	for i, opt := range opts {
		labels[i] = opt.Label
	}
	index := func() int {
		cur := current()
		for i, opt := range opts {
			if opt.Value == cur {
				return i
			}
		}
		return 0
	}
	idx := Mirror(t, index)
	elem := Segmented(p, ts, idx, labels)
	elem.OnChange(func() {
		if i := idx.Peek(); onChange != nil && i >= 0 && i < len(opts) {
			onChange(opts[i].Value)
		}
		t.Touch()
	})
	return elem
}
