package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/theme"
)

// SettingsGroup renders a clean section heading aligned with a hairline-divided card container.
func SettingsGroup(p theme.Palette, ts theme.TypeScale, title string, content func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text(title).Style(
			s.FontSize(ts.Base),
			s.FontWeight(s.Semibold),
			s.TextColor(p.Foreground),
			s.SingleLine(true),
		)

		ui.Column().Style(
			s.Width(s.Fill),
			s.Background(p.Card),
			s.BorderWidth(1),
			s.BorderColor(p.CardBorder),
			s.Radius(theme.RadiusXL),
			s.Padding(6, 0),
			s.Overflow(s.Clip),
		).Children(content)
	})
}

// SettingDivider renders a hairline separator between distinct sub-groups inside a card.
func SettingDivider(p theme.Palette) {
	ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Margin(6, 0), s.Background(p.Border))
}

// SettingSubheader renders an untinted inline sub-group heading inside a card, paired tightly
// with the controls directly beneath it.
func SettingSubheader(p theme.Palette, ts theme.TypeScale, title string, trailing func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(6, 16, 4, 16),
		s.Gap(8),
	).Children(func() {
		ui.Text(title).Style(
			s.FontSize(ts.SM),
			s.FontWeight(s.Semibold),
			s.TextColor(p.ForegroundSubtle),
			s.Grow(1),
			s.SingleLine(true),
		)
		if trailing != nil {
			ui.Row().Style(s.NoShrink(true), s.Gap(8)).Children(trailing)
		}
	})
}

// settingText renders a setting's title with an optional inline badge and its description.
func settingText(p theme.Palette, ts theme.TypeScale, title, desc string, badge func()) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Text(title).Style(s.FontSize(ts.Caption), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
			if badge != nil {
				badge()
			}
		})
		if desc != "" {
			ui.Text(desc).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
		}
	})
}

// SettingItem renders a two-column configuration row with a title, optional plain-language
// description, optional inline badge, and right-aligned control.
func SettingItem(p theme.Palette, ts theme.TypeScale, title, desc string, badge, trailing func()) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(9, 16), s.Gap(16)).Children(func() {
		settingText(p, ts, title, desc, badge)
		if trailing != nil {
			ui.Row().Style(s.NoShrink(true), s.Gap(8)).Children(trailing)
		}
	})
}

// SettingToggleItem renders a full-row interactive switch setting with title, description,
// subtle hover feedback, and a right-aligned animated toggle pill, editing the App's field
// *val. onChange, if any, runs after the user turns it, the field already holding the change.
func SettingToggleItem(t Tracker, p theme.Palette, ts theme.TypeScale, key, title, desc string, val *bool, badge, onChange func()) ui.Element {
	sig, commit := Field(t, val)
	sw := ui.SwitchBase(sig).OnChange(commit).Key(key).Style(
		s.Width(s.Fill),
		s.Padding(9, 16),
		s.Gap(16),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(p.SurfaceHover)),
	).Label(title)
	onUserChange(t, sw, onChange)
	sw.Children(func() {
		settingText(p, ts, title, desc, badge)
		toggleTrack(ui.Box(), p, sig, 36, 20)
	})
	return sw
}

// SettingBlock renders a vertical configuration block inside a SettingsGroup card (optional
// title/description/badge + optional right-aligned actions above full-width inputs or grids).
func SettingBlock(p theme.Palette, ts theme.TypeScale, title, desc string, badge, trailing, content func()) {
	pad := s.Padding(9, 16)
	if title == "" && desc == "" && badge == nil && trailing == nil {
		pad = s.Padding(4, 16, 10, 16)
	}
	ui.Column().Style(s.Width(s.Fill), pad, s.Gap(8)).Children(func() {
		if title != "" || desc != "" || badge != nil || trailing != nil {
			ui.Row().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
				settingText(p, ts, title, desc, badge)
				if trailing != nil {
					ui.Row().Style(s.NoShrink(true), s.Gap(8)).Children(trailing)
				}
			})
		}
		if content != nil {
			content()
		}
	})
}
