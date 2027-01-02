package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/theme"
)

// CardStyle is the look of a standard bordered content card.
func CardStyle(p theme.Palette) s.Attr {
	return s.Of(
		s.Background(p.Card),
		s.BorderWidth(1),
		s.BorderColor(p.CardBorder),
		s.Radius(theme.RadiusXL),
		s.Padding(16),
		s.Gap(12),
	)
}

// Card renders a standard bordered content card.
func Card(p theme.Palette, fn func()) ui.Element {
	return ui.Column().Style(CardStyle(p)).Children(fn)
}

// FlushCardStyle is the look of a bordered, rounded card whose children paint flush to the
// card's inner edge and clip cleanly to its corners (full-bleed hover rows, lists, maps).
// Keep card padding at zero so edge-to-edge hover fills reach the rounded border with no gap.
func FlushCardStyle(p theme.Palette) s.Attr {
	return s.Of(
		s.Background(p.Card),
		s.BorderWidth(1),
		s.BorderColor(p.CardBorder),
		s.Radius(theme.RadiusXL),
		s.Overflow(s.Clip),
	)
}

// FlushCard renders a zero-padding, corner-clipped card container for full-bleed rows or canvases.
func FlushCard(p theme.Palette, fn func()) ui.Element {
	return ui.Column().Style(FlushCardStyle(p)).Children(fn)
}

// ListCard renders a FlushCard with a standard inset header above full-bleed body content
// (lists, scroll views, or stacked hover rows).
func ListCard(p theme.Palette, ts theme.TypeScale, title string, trailing, body func()) ui.Element {
	return FlushCard(p, func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Padding(12, 14, 8, 14),
			s.Gap(8),
		).Children(func() {
			ui.Text(title).Style(
				s.FontSize(ts.Base),
				s.FontWeight(s.Semibold),
				s.TextColor(p.Foreground),
				s.Grow(1),
				s.SingleLine(true),
			)
			if trailing != nil {
				trailing()
			}
		})
		if body != nil {
			body()
		}
	})
}

// SectionHeader renders a card or section title with an optional trailing widget.
func SectionHeader(p theme.Palette, ts theme.TypeScale, title string, trailing func()) {
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Text(title).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
		if trailing != nil {
			trailing()
		}
	})
}

// AlertBanner renders a semantic warning or error banner with optional trailing action buttons.
// body is the banner's text, which may follow the App's state.
func AlertBanner[V ui.StringValue](p theme.Palette, ts theme.TypeScale, title string, body V, bg, border, fg s.Color, monoBody bool, actions func()) {
	ui.Row().Style(
		s.Background(bg),
		s.BorderWidth(1),
		s.BorderColor(border),
		s.Radius(theme.RadiusXL),
		s.Padding(12, 16),
		s.Gap(12),
	).Children(func() {
		ui.Icon(icons.Alert).Style(s.FontSize(18), s.TextColor(fg))
		ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(fg))
			txt := ui.Text(body).Style(s.FontSize(ts.SM), s.TextColor(fg), s.MaxLines(3))
			if monoBody {
				txt.Style(s.Font(theme.MonoFont()))
			}
		})
		if actions != nil {
			actions()
		}
	})
}

// EmptyState renders a centered empty placeholder with an icon, title, subtitle, and optional action.
func EmptyState(p theme.Palette, ts theme.TypeScale, icon *ui.SVG, title, subtitle string, action func()) {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
		ui.Icon(icon).Style(s.FontSize(28), s.TextColor(p.ForegroundSubtlest))
		ui.Text(title).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground))
		if subtitle != "" {
			ui.Text(subtitle).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
		}
		if action != nil {
			action()
		}
	})
}

// LoadingState renders a centered animated spinner with loading copy.
func LoadingState(p theme.Palette, ts theme.TypeScale, title, subtitle string) {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
		ui.Spinner().Style(s.FontSize(22), s.TextColor(p.Primary)).Label(title)
		ui.Text(title).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground))
		if subtitle != "" {
			ui.Text(subtitle).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle))
		}
	})
}
