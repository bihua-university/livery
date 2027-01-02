package components

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/theme"
)

var (
	inputBorderIdle    = s.LightDark(s.RGBA(13, 13, 13, 0.12), s.RGBA(255, 255, 255, 0.12))
	inputBorderHover   = s.LightDark(s.RGBA(13, 13, 13, 0.18), s.RGBA(255, 255, 255, 0.18))
	inputBorderFocused = s.LightDark(s.RGBA(13, 13, 13, 0.24), s.RGBA(255, 255, 255, 0.22))
)

var textFieldBaseStyle = sync.OnceValue(func() s.Attr {
	p := theme.Colors()
	return s.Of(
		s.MinHeight(32),
		s.MinWidth(80),
		s.Padding(4, 12),
		s.Radius(theme.RadiusLG),
		s.Overflow(s.Clip),
		s.Background(p.Input),
		s.BorderWidth(0.5),
		s.BorderColor(inputBorderIdle),
		s.Cursor(s.CursorText),
		s.Hover(s.BorderColor(inputBorderHover)),
		s.Focused(s.BorderColor(inputBorderFocused)),
		s.Invalid(s.BorderColor(p.Destructive)),
		s.Disabled(s.Cursor(s.CursorDefault)),
	)
})

var searchFieldBaseStyle = sync.OnceValue(func() s.Attr {
	return s.Of(
		textFieldBaseStyle(),
		s.Padding(4, 26, 4, 30),
	)
})

// Toggle renders a capsule switch matching the blue active / white circular thumb style.
func Toggle(p theme.Palette, on *ui.Signal[bool]) ui.Element {
	return toggleTrack(ui.SwitchBase(on), p, on, 38, 22).Style(s.Cursor(s.CursorPointer))
}

// toggleTrack styles el as the capsule of a switch w by h DIPs: its fill eases from the off
// color to the accent and its knob across as on turns.
func toggleTrack(el ui.Element, p theme.Palette, on *ui.Signal[bool], w, h float32) ui.Element {
	c := ui.Current()
	pos := ui.AnimateTo(func() float32 {
		if on.Get() {
			return 1
		}
		return 0
	}, ui.Snappy)
	const inset float32 = 2.5
	d := h - 2*inset
	return el.Style(
		s.Width(w),
		s.Height(h),
		s.NoShrink(true),
		s.Radius(theme.RadiusFull),
		s.Background(func() s.Color {
			// Mixed from the concrete palette: a pair of light and dark colors made for every
			// step of the animation would run out.
			pal := theme.For(c.Theme().Dark)
			return pal.ToggleOff.Mix(pal.Accent, pos.Get())
		}),
	).Children(func() {
		ui.Box().Style(
			s.Position(s.Absolute),
			s.Left(inset),
			s.Top(inset),
			s.Width(d),
			s.Height(d),
			s.Radius(d/2),
			s.Background(p.AccentForeground),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 2.5, Color: s.RGBA(0, 0, 0, 0.22)}),
			ui.LivePose(func() s.Transform { return s.Transform{X: pos.Get() * (w - h)} }),
		)
	})
}

// TextField renders a single-line text input directly bound to a local MyGo signal.
func TextField(sig *ui.Signal[string], placeholder string, onSubmit func()) *ui.TextInputElement {
	in := ui.TextInput(sig)
	in.BaseStyle(textFieldBaseStyle())
	if placeholder != "" {
		in = in.Placeholder(placeholder)
	}
	if onSubmit != nil {
		in = in.OnSubmit(onSubmit)
	}
	return in
}

// SearchField renders a single-line search input directly bound to a local MyGo signal.
func SearchField(sig *ui.Signal[string], placeholder string) *ui.TextInputElement {
	in := ui.SearchField(sig)
	in.BaseStyle(searchFieldBaseStyle())
	if placeholder != "" {
		in = in.Placeholder(placeholder)
	}
	return in
}

// LabeledInput renders a label above a full-width single-line text input bound to a local signal.
func LabeledInput(p theme.Palette, ts theme.TypeScale, key, label, placeholder string, sig *ui.Signal[string], onSubmit func()) ui.Element {
	var input ui.Element
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
		ui.Text(label).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		input = TextField(sig, placeholder, onSubmit).Key(key).Style(s.Width(s.Fill), s.Height(32))
	})
	return input
}

// LabeledSelect renders a label above a full-width select drop-down editing *val, calling
// onChange, if any, after the user picks an option.
func LabeledSelect(t Tracker, p theme.Palette, ts theme.TypeScale, key, label string, val *string, options []string, onChange func()) ui.Element {
	var sel ui.Element
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
		ui.Text(label).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		sig, commit := Field(t, val)
		sel = ui.Select(sig, options).OnChange(commit).Key(key).Style(s.Width(s.Fill), s.Height(32))
		onUserChange(t, sel, onChange)
	})
	return sel
}

// Checkbox renders a check box editing the App's field *val, calling onChange, if any, after
// the user turns it.
func Checkbox(t Tracker, key string, val *bool, label string, onChange func()) ui.Element {
	sig, commit := Field(t, val)
	el := ui.Checkbox(sig, label).OnChange(commit).Key(key)
	onUserChange(t, el, onChange)
	return el
}

// SignalModalShell renders a dialog overlay container directly controlled by a local bool signal.
func SignalModalShell(p theme.Palette, open *ui.Signal[bool], width float32, fn func()) {
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.48)))
		panel.Style(
			s.Width(width),
			s.MaxWidth(s.Percent(92)),
			s.MaxHeight(s.Percent(88)),
			s.Background(p.Popover),
			s.BorderWidth(1),
			s.BorderColor(p.PopoverBdr),
			s.Radius(theme.RadiusDialog),
			s.Padding(20),
			s.Gap(14),
			s.Shadow(s.BoxShadow{Y: 16, Blur: 40, Color: s.RGBA(0, 0, 0, 0.25)}),
		)
		fn()
	})
}

// ModalShell renders a dialog overlay container following the dialog radius hierarchy. It
// shows while the App's field *open is true; closing it (Escape, the backdrop) sets it false.
func ModalShell(t Tracker, p theme.Palette, open *bool, width float32, fn func()) {
	SignalModalShell(p, Synced(t, open), width, fn)
}

// ModalActions renders a right-aligned action footer row for modal dialogs.
func ModalActions(fn func()) ui.Element {
	return ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(fn)
}
