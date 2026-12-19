package theme

import (
	"reflect"
	"runtime"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Radius hierarchy:
// First rounded container: RadiusXL (12), nested: RadiusLG (8) -> RadiusMD (6) -> RadiusSM (4).
// Dialog shells: RadiusDialog (16). Pills/dots: RadiusFull (999).
const (
	RadiusDialog float32 = 16
	RadiusXL     float32 = 12
	RadiusLG     float32 = 8
	RadiusMD     float32 = 6
	RadiusSM     float32 = 4
	RadiusFull   float32 = 999
)

// Palette holds semantic design tokens for light and dark themes.
type Palette struct {
	Dark bool

	// Structural layout surfaces
	Background    style.Color
	BackgroundAlt style.Color
	Header        style.Color
	Panel         style.Color
	Sidebar       style.Color

	// Content & interactive surfaces
	Surface      style.Color
	SurfaceHover style.Color
	Card         style.Color
	CardSelected style.Color
	CardBorder   style.Color
	Popover      style.Color
	PopoverHead  style.Color
	PopoverBdr   style.Color
	Menu         style.Color
	MenuHover    style.Color
	Input        style.Color
	InputFocused style.Color
	InputBorder  style.Color
	Hover        style.Color
	Selected     style.Color
	NavActive    style.Color
	Tab          style.Color
	TabActive    style.Color
	TabBorder    style.Color
	Tag          style.Color
	ToggleOff    style.Color

	// Borders
	Border      style.Color
	BorderHover style.Color

	// Text hierarchy
	Foreground         style.Color
	ForegroundSubtle   style.Color
	ForegroundSubtlest style.Color
	ForegroundInverse  style.Color

	// Brand & action fills
	Brand             style.Color
	Primary           style.Color
	PrimaryForeground style.Color
	Secondary         style.Color
	Accent            style.Color
	AccentForeground  style.Color
	AccentSurface     style.Color
	IconBlue          style.Color
	IconPurple        style.Color

	// Semantic feedback colors & translucent surfaces
	Success                   style.Color
	SuccessForeground         style.Color
	SuccessSurface            style.Color
	SuccessSurfaceForeground  style.Color
	Warning                   style.Color
	WarningForeground         style.Color
	WarningSurface            style.Color
	WarningSurfaceForeground  style.Color
	Destructive               style.Color
	DestructiveForeground     style.Color
	DestructiveSurface        style.Color
	DestructiveSurfaceFg      style.Color
	ProgressSurface           style.Color
	ProgressSurfaceForeground style.Color
	ScriptSurface             style.Color
	ScriptSurfaceForeground   style.Color

	// Telemetry chart series
	ChartDown style.Color
	ChartUp   style.Color
}

// Light returns the light theme palette.
func Light() Palette {
	bdr := style.RGBA(13, 13, 13, 0.10)
	bdrHover := style.RGBA(13, 13, 13, 0.15)
	return Palette{
		Dark:                      false,
		Background:                style.Hex("#f8f8f8"),
		BackgroundAlt:             style.Hex("#ececee"),
		Header:                    style.Hex("#ffffff"),
		Panel:                     style.Hex("#ffffff"),
		Sidebar:                   style.Hex("#ececee"),
		Surface:                   style.RGBA(13, 13, 13, 0.03),
		SurfaceHover:              style.RGBA(13, 13, 13, 0.05),
		Card:                      style.Hex("#ffffff"),
		CardSelected:              style.Hex("#f5f5f5"),
		CardBorder:                bdr,
		Popover:                   style.Hex("#ffffff"),
		PopoverHead:               style.Hex("#f8f8f8"),
		PopoverBdr:                bdr,
		Menu:                      style.Hex("#ffffff"),
		MenuHover:                 style.Hex("#f0f0f0"),
		Input:                     style.Hex("#ffffff"),
		InputFocused:              style.Hex("#ffffff"),
		InputBorder:               bdr,
		Hover:                     style.RGBA(13, 13, 13, 0.05),
		Selected:                  style.RGBA(13, 13, 13, 0.06),
		NavActive:                 style.Hex("#ffffff"),
		Tab:                       style.Hex("#f0f0f0"),
		TabActive:                 style.Hex("#ffffff"),
		TabBorder:                 bdr,
		Tag:                       style.Hex("#e6e6e6"),
		ToggleOff:                 style.RGBA(13, 13, 13, 0.20),
		Border:                    bdr,
		BorderHover:               bdrHover,
		Foreground:                style.Hex("#171717"),
		ForegroundSubtle:          style.RGBA(23, 23, 23, 0.70),
		ForegroundSubtlest:        style.RGBA(23, 23, 23, 0.42),
		ForegroundInverse:         style.Hex("#ffffff"),
		Brand:                     style.Hex("#000000"),
		Primary:                   style.Hex("#000000"),
		PrimaryForeground:         style.Hex("#ffffff"),
		Secondary:                 style.Hex("#e6e6e6"),
		Accent:                    style.Hex("#3B82F6"),
		AccentForeground:          style.Hex("#FFFFFF"),
		AccentSurface:             style.Hex("#ebf4ff"),
		IconBlue:                  style.Hex("#0066dd"),
		IconPurple:                style.Hex("#9e77ed"),
		Success:                   style.Hex("#1e8a3e"),
		SuccessForeground:         style.Hex("#ffffff"),
		SuccessSurface:            style.Hex("#eaf7ee"),
		SuccessSurfaceForeground:  style.Hex("#166b32"),
		Warning:                   style.Hex("#e07b00"),
		WarningForeground:         style.Hex("#ffffff"),
		WarningSurface:            style.RGBA(224, 123, 0, 0.12),
		WarningSurfaceForeground:  style.Hex("#914e00"),
		Destructive:               style.Hex("#e03131"),
		DestructiveForeground:     style.Hex("#ffffff"),
		DestructiveSurface:        style.RGBA(224, 49, 49, 0.10),
		DestructiveSurfaceFg:      style.Hex("#b42020"),
		ProgressSurface:           style.Hex("#ebf4ff"),
		ProgressSurfaceForeground: style.Hex("#0867ce"),
		ScriptSurface:             style.Hex("#f3eeff"),
		ScriptSurfaceForeground:   style.Hex("#6941c6"),
		ChartDown:                 style.Hex("#0b7fff"),
		ChartUp:                   style.Hex("#1e8a3e"),
	}
}

// For returns the concrete light or dark palette, for colors mixed or blended per frame (which
// the adaptive palette would turn into new light/dark pairs each time).
func For(dark bool) Palette {
	if dark {
		return darkPalette()
	}
	return lightPalette()
}

var (
	lightPalette = sync.OnceValue(Light)
	darkPalette  = sync.OnceValue(Dark)
)

// Colors returns the palette whose every color follows the window's appearance: the light
// palette's color while the window is light and the dark one's while it is dark, chosen as it
// paints (style.LightDark). Styles given these colors follow the theme without a binding.
func Colors() Palette { return adaptive() }

var adaptive = sync.OnceValue(func() Palette {
	light, dark := lightPalette(), darkPalette()
	var out Palette
	lv, dv, ov := reflect.ValueOf(light), reflect.ValueOf(dark), reflect.ValueOf(&out).Elem()
	colorType := reflect.TypeFor[style.Color]()
	for i := range ov.NumField() {
		if ov.Field(i).Type() != colorType {
			continue
		}
		ov.Field(i).Set(reflect.ValueOf(style.LightDark(lv.Field(i).Interface().(style.Color), dv.Field(i).Interface().(style.Color))))
	}
	return out
})

// Dark returns the dark theme palette.
func Dark() Palette {
	bdr := style.RGBA(255, 255, 255, 0.10)
	bdrHover := style.RGBA(255, 255, 255, 0.15)
	return Palette{
		Dark:                      true,
		Background:                style.Hex("#161616"),
		BackgroundAlt:             style.Hex("#2b2b2b"),
		Header:                    style.Hex("#161616"),
		Panel:                     style.Hex("#202020"),
		Sidebar:                   style.Hex("#2B2B2B"),
		Surface:                   style.RGBA(255, 255, 255, 0.05),
		SurfaceHover:              style.RGBA(255, 255, 255, 0.10),
		Card:                      style.Hex("#2b2b2b"),
		CardSelected:              style.Hex("#363636"),
		CardBorder:                bdr,
		Popover:                   style.Hex("#2b2b2b"),
		PopoverHead:               style.Hex("#202020"),
		PopoverBdr:                bdr,
		Menu:                      style.Hex("#2b2b2b"),
		MenuHover:                 style.Hex("#363636"),
		Input:                     style.Hex("#2b2b2b"),
		InputFocused:              style.Hex("#2b2b2b"),
		InputBorder:               bdr,
		Hover:                     style.RGBA(255, 255, 255, 0.06),
		Selected:                  style.RGBA(255, 255, 255, 0.10),
		NavActive:                 style.Hex("#383838"),
		Tab:                       style.Hex("#202020"),
		TabActive:                 style.Hex("#161616"),
		TabBorder:                 bdr,
		Tag:                       style.Hex("#363636"),
		ToggleOff:                 style.RGBA(255, 255, 255, 0.22),
		Border:                    bdr,
		BorderHover:               bdrHover,
		Foreground:                style.Hex("#f5f5f5"),
		ForegroundSubtle:          style.RGBA(212, 212, 212, 0.65),
		ForegroundSubtlest:        style.RGBA(212, 212, 212, 0.35),
		ForegroundInverse:         style.Hex("#000000"),
		Brand:                     style.Hex("#ffffff"),
		Primary:                   style.Hex("#ffffff"),
		PrimaryForeground:         style.Hex("#000000"),
		Secondary:                 style.Hex("#363636"),
		Accent:                    style.Hex("#3B82F6"),
		AccentForeground:          style.Hex("#FFFFFF"),
		AccentSurface:             style.Hex("#001d3d"),
		IconBlue:                  style.Hex("#4099ff"),
		IconPurple:                style.Hex("#7b5ce5"),
		Success:                   style.Hex("#46bf72"),
		SuccessForeground:         style.Hex("#000000"),
		SuccessSurface:            style.RGBA(70, 191, 114, 0.16),
		SuccessSurfaceForeground:  style.Hex("#87d9a4"),
		Warning:                   style.Hex("#ff8a30"),
		WarningForeground:         style.Hex("#000000"),
		WarningSurface:            style.RGBA(255, 138, 48, 0.16),
		WarningSurfaceForeground:  style.Hex("#ffa159"),
		Destructive:               style.Hex("#ff5c5c"),
		DestructiveForeground:     style.Hex("#ffffff"),
		DestructiveSurface:        style.RGBA(255, 92, 92, 0.16),
		DestructiveSurfaceFg:      style.Hex("#ff8585"),
		ProgressSurface:           style.RGBA(70, 130, 240, 0.16),
		ProgressSurfaceForeground: style.Hex("#8fc0ff"),
		ScriptSurface:             style.RGBA(158, 119, 237, 0.18),
		ScriptSurfaceForeground:   style.Hex("#c4b5fd"),
		ChartDown:                 style.Hex("#4099ff"),
		ChartUp:                   style.Hex("#46bf72"),
	}
}

type uiThemeCacheKey struct {
	dark     bool
	fontSize float32
	table    bool
}

var (
	uiThemeMu    sync.RWMutex
	uiThemeCache = make(map[uiThemeCacheKey]*ui.Theme, 4)
)

// BuildUITheme converts a Palette into a MyGo ui.Theme so native widgets match.
func BuildUITheme(p Palette, uiFontSize float32) *ui.Theme {
	if uiFontSize < 12 || uiFontSize > 18 {
		uiFontSize = 14
	}
	key := uiThemeCacheKey{dark: p.Dark, fontSize: uiFontSize}
	uiThemeMu.RLock()
	cached := uiThemeCache[key]
	uiThemeMu.RUnlock()
	if cached != nil {
		return cached
	}

	uiThemeMu.Lock()
	defer uiThemeMu.Unlock()
	if cached := uiThemeCache[key]; cached != nil {
		return cached
	}
	t := ui.LightTheme()
	if p.Dark {
		t = ui.DarkTheme()
	}
	copyTheme := *t
	copyTheme.Dark = p.Dark
	copyTheme.Background = p.Background
	copyTheme.Surface = p.Card
	copyTheme.SurfaceHover = p.SurfaceHover
	copyTheme.SurfacePressed = p.Selected
	copyTheme.Border = p.Border
	copyTheme.Text = p.Foreground
	copyTheme.TextMuted = p.ForegroundSubtle
	copyTheme.Accent = p.Primary
	copyTheme.AccentHover = p.Primary.Mix(p.ForegroundSubtle, 0.15)
	copyTheme.AccentPressed = p.Primary.Mix(p.ForegroundSubtle, 0.25)
	copyTheme.AccentText = p.PrimaryForeground
	copyTheme.InactiveAccent = p.Secondary
	copyTheme.Danger = p.Destructive
	copyTheme.Warning = p.Warning
	copyTheme.Success = p.Success
	copyTheme.Selection = p.IconBlue.Alpha(0.28)
	copyTheme.Focus = p.IconBlue.Alpha(0.55)
	copyTheme.Inverse = p.Popover
	copyTheme.InverseText = p.Foreground
	copyTheme.Radius = RadiusLG
	copyTheme.Spacing = 4
	copyTheme.FontSize = uiFontSize
	if runtime.GOOS == "windows" {
		copyTheme.Font = "Microsoft YaHei UI"
	}
	uiThemeCache[key] = &copyTheme
	return &copyTheme
}

// BuildUIThemes returns the light and dark MyGo themes for the app's palettes at uiFontSize.
func BuildUIThemes(uiFontSize float32) (light, dark *ui.Theme) {
	return BuildUITheme(Light(), uiFontSize), BuildUITheme(Dark(), uiFontSize)
}

// BuildTableTheme returns a cached table-styled ui.Theme variant of the light or dark palette.
func BuildTableTheme(dark bool, uiFontSize float32) *ui.Theme {
	fontSize := clampBase(uiFontSize)
	key := uiThemeCacheKey{dark: dark, fontSize: fontSize, table: true}
	uiThemeMu.RLock()
	cached := uiThemeCache[key]
	uiThemeMu.RUnlock()
	if cached != nil {
		return cached
	}

	p := Light()
	if dark {
		p = Dark()
	}
	uiBase := BuildUITheme(p, fontSize)
	uiThemeMu.Lock()
	defer uiThemeMu.Unlock()
	if cached := uiThemeCache[key]; cached != nil {
		return cached
	}
	copyTheme := *uiBase
	copyTheme.Background = p.Card
	copyTheme.Accent = p.Card.Mix(p.Foreground, 0.11)
	copyTheme.InactiveAccent = copyTheme.Accent
	copyTheme.AccentText = p.Foreground
	uiThemeCache[key] = &copyTheme
	return &copyTheme
}

// MonoFont returns a readable monospace font stack for technical values.
func MonoFont() string {
	switch runtime.GOOS {
	case "darwin":
		return "SF Mono"
	case "windows":
		return "Consolas"
	default:
		return "monospace"
	}
}

// TypeScale is the application's typography hierarchy. Each size is a function that a style
// attribute binds (style.FontSize(s.SM)), so text follows the UI font size setting in place.
type TypeScale struct {
	Base          func() float32
	XL            func() float32
	LG            func() float32
	Caption       func() float32
	SM            func() float32
	XS            func() float32
	SettingsTitle func() float32
}

// NewScale returns the typography hierarchy anchored at the base size base returns (default 14px),
// following it wherever a binding reads a size.
func NewScale(base func() float32) TypeScale {
	at := func(d float32) func() float32 {
		return func() float32 { return clampBase(base()) + d }
	}
	return TypeScale{
		Base:          at(0),
		XL:            at(4),
		LG:            at(2),
		Caption:       at(-1),
		SM:            at(-2),
		XS:            at(-4),
		SettingsTitle: at(10),
	}
}

// Scale returns the typography hierarchy fixed at base (default 14px).
func Scale(base float32) TypeScale {
	return NewScale(func() float32 { return base })
}

// Plus returns the size d DIPs larger than size, following it.
func Plus(size func() float32, d float32) func() float32 {
	return func() float32 { return size() + d }
}

func clampBase(base float32) float32 {
	if base < 12 || base > 18 {
		return 14
	}
	return base
}
