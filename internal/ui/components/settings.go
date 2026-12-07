package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/theme"
)

// SettingsGroup renders a titled settings section header above a hairline-divided card container.
func SettingsGroup(p theme.Palette, ts theme.TypeScale, icon *ui.SVG, title, subtitle string, trailing, content func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 2), s.Gap(8)).Children(func() {
			if icon != nil {
				ui.Box().Style(
					s.Width(24), s.Height(24),
					s.NoShrink(true),
					s.Radius(theme.RadiusMD),
					s.Background(p.Surface),
					s.BorderWidth(1),
					s.BorderColor(p.Border),
					s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					ui.Icon(icon).Style(s.FontSize(13), s.TextColor(p.ForegroundSubtle))
				})
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(title).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.SingleLine(true))
				if subtitle != "" {
					ui.Text(subtitle).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
				}
			})
			if trailing != nil {
				ui.Row().Style(s.NoShrink(true), s.Gap(8)).Children(trailing)
			}
		})

		ui.Column().Style(
			s.Width(s.Fill),
			s.Background(p.Card),
			s.BorderWidth(1),
			s.BorderColor(p.CardBorder),
			s.Radius(theme.RadiusXL),
			s.Overflow(s.Clip),
		).Children(content)
	})
}

// SettingDivider renders a hairline separator between rows inside a SettingsGroup card.
func SettingDivider(p theme.Palette) {
	ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(p.Border))
}

// SettingSubheader renders a subtle tinted band inside a card to separate sub-groups of settings.
func SettingSubheader(p theme.Palette, ts theme.TypeScale, title string, trailing func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.Background(p.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(p.Border),
		s.Padding(6, 14),
		s.Gap(8),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(ts.XS), s.FontWeight(s.Semibold), s.TextColor(p.ForegroundSubtle), s.Grow(1), s.SingleLine(true))
		if trailing != nil {
			ui.Row().Style(s.NoShrink(true), s.Gap(6)).Children(trailing)
		}
	})
}

// settingText renders a setting's title with an optional inline badge and its description.
func settingText(p theme.Palette, ts theme.TypeScale, titleSize func() float32, title, desc string, badge func()) {
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Text(title).Style(s.FontSize(titleSize), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
			if badge != nil {
				badge()
			}
		})
		if desc != "" {
			ui.Text(desc).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
		}
	})
}

// SettingItem renders a two-column configuration row with a title, plain-language description,
// optional inline badge, and right-aligned control.
func SettingItem(p theme.Palette, ts theme.TypeScale, title, desc string, badge, trailing func()) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(14)).Children(func() {
		settingText(p, ts, ts.Base, title, desc, badge)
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
		s.Padding(10, 14),
		s.Gap(14),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(p.SurfaceHover)),
	).Label(title)
	onUserChange(t, sw, onChange)
	sw.Children(func() {
		settingText(p, ts, ts.Base, title, desc, badge)
		toggleTrack(ui.Box(), p, sig, 36, 20)
	})
	return sw
}

// SettingToggleTile renders a compact Bento-style interactive toggle tile for multi-column
// grids of closely related boolean options, editing the App's field *val as SettingToggleItem.
func SettingToggleTile(t Tracker, p theme.Palette, ts theme.TypeScale, key, title, desc string, val *bool, onChange func()) ui.Element {
	sig, commit := Field(t, val)
	sw := ui.SwitchBase(sig).OnChange(commit).Key(key).Style(
		s.Width(s.Fill),
		s.Padding(9, 12),
		s.Gap(10),
		s.Radius(theme.RadiusLG),
		s.Background(p.Surface),
		s.BorderWidth(1),
		s.BorderColor(p.Border),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(p.SurfaceHover), s.BorderColor(p.BorderHover)),
	).Label(title)
	onUserChange(t, sw, onChange)
	sw.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
			if desc != "" {
				ui.Text(desc).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
			}
		})
		toggleTrack(ui.Box(), p, sig, 36, 20)
	})
	return sw
}

// SettingBlock renders a vertical configuration block inside a SettingsGroup card (title/description
// + optional right-aligned actions above full-width inputs or grids).
func SettingBlock(p theme.Palette, ts theme.TypeScale, title, desc string, trailing, content func()) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(8)).Children(func() {
		if title != "" || desc != "" || trailing != nil {
			ui.Row().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					if title != "" {
						ui.Text(title).Style(s.FontSize(ts.Base), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
					}
					if desc != "" {
						ui.Text(desc).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle))
					}
				})
				if trailing != nil {
					ui.Row().Style(s.NoShrink(true), s.Gap(6)).Children(trailing)
				}
			})
		}
		if content != nil {
			content()
		}
	})
}
