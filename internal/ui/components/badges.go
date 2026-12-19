package components

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
)

// StatusChip renders a semantic status badge with an indicator dot.
func StatusChip(ts theme.TypeScale, label string, bg, fg, dot s.Color) ui.Element {
	return statusChip(ts, label, bg, fg, dot)
}

// ChipLook is what a status chip says and how: its label and colors.
type ChipLook struct {
	Label       string
	Bg, Fg, Dot s.Color
}

// LiveStatusChip renders a status chip whose label and colors follow look, which reads the
// App's state.
func LiveStatusChip(ts theme.TypeScale, look func() ChipLook) ui.Element {
	return statusChip(ts,
		func() string { return look().Label },
		func() s.Color { return look().Bg },
		func() s.Color { return look().Fg },
		func() s.Color { return look().Dot },
	)
}

// statusChip is a status chip of a label and colors, each a value or something to follow.
func statusChip[L ui.StringValue, C s.ColorValue](ts theme.TypeScale, label L, bg, fg, dot C) ui.Element {
	return ui.Row().Style(
		s.Background(bg),
		s.Radius(theme.RadiusMD),
		s.Padding(3, 8),
		s.Gap(6),
	).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(theme.RadiusFull), s.Background(dot))
		ui.Text(label).Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(fg), s.SingleLine(true))
	})
}

// TagChip renders a neutral monospace micro badge.
func TagChip[V ui.StringValue](p theme.Palette, ts theme.TypeScale, label V) ui.Element {
	return ui.Box().Style(
		s.Background(p.Tag),
		s.Radius(theme.RadiusSM),
		s.Padding(2, 6),
	).Children(func() {
		ui.Text(label).Style(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
	})
}

// TintedChipLook holds the label and colors for a compact dotless micro badge.
type TintedChipLook struct {
	Label  string
	Bg, Fg s.Color
}

// LiveTintedChip renders a compact dotless micro badge whose label and colors follow look.
func LiveTintedChip(ts theme.TypeScale, look func() TintedChipLook) ui.Element {
	return ui.Box().Style(
		s.Background(func() s.Color { return look().Bg }),
		s.Radius(theme.RadiusSM),
		s.Padding(2, 6),
	).Children(func() {
		ui.Text(func() string { return look().Label }).Style(
			s.FontSize(ts.XS),
			s.FontWeight(s.Medium),
			s.TextColor(func() s.Color { return look().Fg }),
			s.SingleLine(true),
		)
	})
}

// LatencyColors returns the badge background and foreground colors for a delay measurement.
func LatencyColors(p theme.Palette, delay int, testing bool) (s.Color, s.Color) {
	if testing || delay < 0 {
		return p.Tag, p.ForegroundSubtle
	}
	switch {
	case delay > 0 && delay < 150:
		return p.SuccessSurface, p.SuccessSurfaceForeground
	case delay >= 150 && delay < 400:
		return p.WarningSurface, p.WarningSurfaceForeground
	default:
		return p.DestructiveSurface, p.DestructiveSurfaceFg
	}
}

// LatencyTextColor is the color a delay is written in without a pill: its pill's text color,
// and the success color for one under 150 ms.
func LatencyTextColor(p theme.Palette, delay int, testing bool) s.Color {
	if delay > 0 && delay < 150 && !testing {
		return p.Success
	}
	_, fg := LatencyColors(p, delay, testing)
	return fg
}

// KeyValueRow renders a single label/value metadata row. Its value may follow the App's state.
func KeyValueRow[V ui.StringValue](p theme.Palette, ts theme.TypeScale, k string, v V, mono bool) {
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Text(k).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.Grow(1))
		txt := ui.Text(v).Style(s.FontSize(ts.SM), s.TextColor(p.Foreground), s.SingleLine(true))
		if mono {
			txt.Style(s.Font(theme.MonoFont()), s.FontFeatures("tnum"))
		}
	})
}

// QuotaBar renders subscription traffic usage progress and optional expiry date.
func QuotaBar(p theme.Palette, ts theme.TypeScale, usage model.SubscriptionInfo, expirePrefix string) {
	if usage.Total <= 0 {
		return
	}
	used := usage.Upload + usage.Download
	ratio := float64(used) / float64(usage.Total)
	if ratio > 1 {
		ratio = 1
	}
	mono := s.Of(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.TextColor(p.ForegroundSubtle))
	ui.Column().Style(s.Gap(4)).Children(func() {
		ui.Row().Children(func() {
			ui.Text(fmt.Sprintf("%s / %s", FormatBytes(used), FormatBytes(usage.Total))).
				Style(mono, s.FontFeatures("tnum"), s.Grow(1))
			if usage.Expire > 0 {
				exp := time.Unix(usage.Expire, 0).Format("2006-01-02")
				ui.Text(expirePrefix + exp).Style(mono)
			}
		})
		ui.ProgressBar(ratio).Style(s.Width(s.Fill), s.Height(5))
	})
}
