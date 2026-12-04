package pages

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// ExitMap renders the exit map page: the world as dots, an arc from this device to each node
// traffic leaves through, and beside it the list of those exits.
func ExitMap(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale) {
	routes := a.ExitRoutes()
	ui.Column(c).Fill().Padding(16).Gap(12).MinHeight(0).Children(func() {
		exitMapToolbar(c, a, p, s, routes)

		ui.Row(c).Grow(1).MinHeight(0).Gap(12).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).
				Grow(1).
				MinWidth(0).
				MinHeight(0).
				Background(p.Card).
				Border(1, p.CardBorder).
				Radius(theme.RadiusXL).
				Clip().
				Children(func() {
					sc := exitMapCanvas(c, "exit-map", a, p, s, routes, p.Card, false)
					exitMapOverlays(c, a, p, s, routes, sc)
				})
			exitMapList(c, a, p, s, routes)
		})
	})
}

func exitMapToolbar(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale, routes []app.ExitRoute) {
	summary := a.Tr("出口地图画出流量从本机去往的代理出口。", "The exit map draws where traffic leaves this device for the proxy.")
	if len(routes) > 0 {
		summary = fmt.Sprintf(a.Tr("流量正经 %d 个出口离开 · 线越粗流量越大，光点是正在传输的数据", "Traffic leaves through %d exits · thicker arcs carry more, moving dots are data in transit"), len(routes))
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Text(c, summary).FontSize(s.SM).TextColor(p.ForegroundSubtle).Grow(1).MinWidth(0).SingleLine()

		if components.IconActionButton(c.Key("map-zoom-out"), p, icons.Minus, a.Tr("缩小", "Zoom out")).Clicked() {
			exitMapZoom(c, a, 1/1.6)
		}
		if components.IconActionButton(c.Key("map-zoom-in"), p, icons.Plus, a.Tr("放大", "Zoom in")).Clicked() {
			exitMapZoom(c, a, 1.6)
		}
		if components.ActionButton(c.Key("map-reset"), p, s, icons.Crosshair, a.Tr("复位视图", "Reset view")).Disabled(a.Map.Camera.IsZero()).Clicked() {
			a.Map.Camera = geo.Camera{}
		}
	})
}

// exitMapZoom zooms the map about its middle, easing there.
func exitMapZoom(c *ui.Context, a *app.App, factor float64) {
	box := a.Map.Canvas.Bounds(c)
	if box.W <= 0 || box.H <= 0 {
		return
	}
	a.Map.Camera.ZoomAt(exitMapFrame(a.Map.Content, box.W, box.H), 0.5, 0.5, factor)
}

// exitMapCanvas builds the map over ground and returns what it paints, so that overlays built
// after it can ask its names to keep clear of them.
//
// The page's map is three elements, one over another, each painting a layer (exitMapScene), and
// takes the pointer. Its motion lives in a.Map between builds: each build only sets where
// things are headed, and painting eases them there. The compact map, the overview's, is one
// element that takes no input and shows each build as it is: easing it would have the overview
// painted again for a card in its corner.
func exitMapCanvas(c *ui.Context, key string, a *app.App, p theme.Palette, s theme.TypeScale, routes []app.ExitRoute, ground ui.Color, compact bool) *exitMapScene {
	sc := &exitMapScene{
		palette:  p,
		ground:   ground,
		youName:  a.Tr("你", "You"),
		youKnown: a.SelfKnown,
		compact:  compact,
		nameSize: s.XS + 1,
		points:   &a.Map.ArcPoints,
		dots:     &a.Map.LandDots,
	}

	// The window is fitted around this device and every exit whose place is known.
	places := make([]geo.Point, 0, len(routes)+1)
	if a.SelfKnown {
		sc.you = a.SelfPlace.Point()
		places = append(places, sc.you)
	}
	for _, r := range routes {
		if r.Located() {
			places = append(places, r.Place.Point())
		}
	}
	content := geo.Bounds(places)
	window := [4]float32{float32(content.West), float32(content.East), float32(content.South), float32(content.North)}
	midLon := (content.West + content.East) / 2
	lit := float32(0)
	if a.CoreInfo.Status == model.CoreRunning {
		lit = 1
	}

	// An arc ends where its node is, the short way round from the window's middle. It is lit
	// while connections are open through its node, as heavy as its share of the traffic makes
	// it, and dots move along it while bytes do.
	en := a.English()
	arcTo := func(r app.ExitRoute) (lat, lon, width, glow, flow float32) {
		lat, lon, width = float32(r.Place.Lat), float32(geo.Nearest(r.Place.Lon, midLon)), 1
		if r.Conns > 0 {
			width, glow = 1.4+3*float32(r.Share), 1
		}
		if r.Flowing {
			flow = 1
		}
		return lat, lon, width, glow, flow
	}
	lead := true
	arc := func(i int, r app.ExitRoute) *exitArc {
		sc.arcs = append(sc.arcs, exitArc{
			color:    exitColor(p, i),
			name:     r.Place.Label(en),
			phase:    float32(i) * 0.37,
			lead:     lead,
			measured: r.Source == app.ExitMeasured,
		})
		lead = false
		return &sc.arcs[len(sc.arcs)-1]
	}

	// Head everything for where this build puts it. The page's map eases there from wherever it
	// is, but for the camera following the pointer, which moves at once; the overview's is set
	// there, on motion of its own that it drops after the build.
	m, now := &a.Map, c.Now()
	if compact {
		m = &app.ExitMapView{}
	} else {
		m.Content = content
	}
	head := func(g *app.Glide, to float32, ease bool) {
		if ease && !compact {
			g.Go(to, now)
		} else {
			g.Set(to)
		}
	}
	for i := range window {
		head(&m.Window[i], window[i], true)
	}
	head(&m.Lit, lit, true)
	head(&m.Zoom, float32(m.Camera.Scale()), !m.Moved)
	head(&m.DLon, float32(m.Camera.DLon), !m.Moved)
	head(&m.DLat, float32(m.Camera.DLat), !m.Moved)
	m.Moved = false
	sc.window, sc.zoom, sc.dlon, sc.dlat, sc.lit = m.Window, m.Zoom, m.DLon, m.DLat, m.Lit
	for i, r := range routes {
		lat, lon, width, glow, flow := arcTo(r)
		if !r.Located() {
			// An exit with no known place still has its arc, dashed to a spot of the map's own.
			// It does not move: it goes nowhere the map could follow.
			to := arc(i, r)
			to.unplaced, to.name = true, a.Tr("位置未知", "Unknown place")
			if r.Locating {
				to.name = a.Tr("定位中", "Locating")
			}
			to.Width.Set(width)
			to.Glow.Set(glow)
			continue
		}
		motion := m.Arc(r.Key)
		head(&motion.Lat, lat, true)
		head(&motion.Lon, lon, true)
		head(&motion.Width, width, true)
		head(&motion.Glow, glow, true)
		head(&motion.Flow, flow, true)
		arc(i, r).ExitArcMotion = *motion
	}
	if compact {
		ui.Box(c.Key(key)).Fill().Draw(sc.paint)
		return sc
	}
	m.Sweep()

	land := ui.Box(c.Key(key)).Fill().Bind(&m.Canvas).Label(a.Tr("出口地图", "Exit map")).Draw(sc.paintLand)
	exitMapInput(c, land, m)
	layer := func(name string, paint func(*ui.Painter, ui.Rect)) {
		ui.Box(c.Key(key + name)).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true).Draw(paint)
	}
	layer("-arcs", sc.paintArcs)
	layer("-marks", sc.paintMarks)
	return sc
}

// exitMapInput pans the map as the pointer drags it or two fingers scroll over it, zooms it
// about the pointer as they pinch or a wheel turns, and resets it on a double click.
func exitMapInput(c *ui.Context, e ui.Element, m *app.ExitMapView) {
	e.Cursor(ui.CursorGrab)
	if m.Dragging {
		e.Cursor(ui.CursorGrabbing)
	}
	e.HandleInput(func(ev ui.InputEvent) bool {
		box := m.Canvas.Bounds(c)
		if box.W <= 0 || box.H <= 0 {
			return false
		}
		frame := exitMapFrame(m.Content, box.W, box.H)
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			if ev.Clicks >= 2 {
				m.Camera, m.Pressed, m.Dragging = geo.Camera{}, false, false
				return true
			}
			m.Pressed, m.Dragging, m.PressX, m.PressY = true, false, ev.X, ev.Y
		case ui.InputPointerMove:
			if !m.Pressed {
				return false
			}
			dx, dy := ev.X-m.PressX, ev.Y-m.PressY
			if !m.Dragging && dx*dx+dy*dy < 9 {
				return true // not yet a drag
			}
			m.Dragging = true
			m.Camera.Pan(frame, float64(dx/box.W), float64(dy/box.H))
			m.PressX, m.PressY, m.Moved = ev.X, ev.Y, true
		case ui.InputPointerUp:
			if !m.Pressed {
				return false
			}
			m.Pressed, m.Dragging = false, false
		case ui.InputScroll:
			if ev.Precise && ev.Mods&ui.Ctrl == 0 {
				m.Camera.Pan(frame, float64(-ev.DX/box.W), float64(-ev.DY/box.H))
			} else {
				m.Camera.ZoomAt(frame, float64(ev.X/box.W), float64(ev.Y/box.H), math.Exp(float64(-ev.DY)*0.0035))
			}
			m.Moved = true
		case ui.InputZoom:
			m.Camera.ZoomAt(frame, float64(ev.X/box.W), float64(ev.Y/box.H), float64(ev.Scale))
			m.Moved = true
		default:
			return false
		}
		return true
	})
}

// exitMapOverlays lays the map's notes over it; the pointer passes through them to the map.
func exitMapOverlays(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale, routes []app.ExitRoute, sc *exitMapScene) {
	unplaced := 0
	for _, r := range routes {
		if !r.Located() && !r.Locating {
			unplaced++
		}
	}
	if unplaced > 0 {
		note := components.StatusChip(c, s,
			fmt.Sprintf(a.Tr("%d 个出口位置未知：未能实测，节点名也看不出", "%d exits not placed: not measured, and their names do not tell"), unplaced),
			p.WarningSurface, p.WarningSurfaceForeground, p.Warning).
			Absolute().Left(12).Top(12).IgnoreInput(true)
		sc.avoid = append(sc.avoid, note.LayoutBounds())
	}
	foot := ui.Column(c).Gap(4).Absolute().Left(14).Bottom(10).IgnoreInput(true).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			legend := func(mark ui.Element, label string) {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					mark.Size(8, 8).Radius(theme.RadiusFull).Shrink(0)
					ui.Text(c, label).FontSize(s.XS).TextColor(p.ForegroundSubtle).SingleLine()
				})
			}
			legend(ui.Box(c).Background(p.Foreground), a.Tr("实测位置", "Measured"))
			legend(ui.Box(c).Border(1.5, p.Foreground), a.Tr("按节点名推断", "By node name"))
		})
		ui.Text(c, a.Tr("拖动平移 · 滚轮或捏合缩放 · 双击复位", "Drag to pan · scroll or pinch to zoom · double-click to reset")).
			FontSize(s.XS).TextColor(p.ForegroundSubtlest).SingleLine()
	})
	sc.avoid = append(sc.avoid, foot.LayoutBounds())
}

// exitMapList renders the card beside the map: each exit with its place, groups, latency and
// rate, and under them where this device is.
func exitMapList(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale, routes []app.ExitRoute) {
	components.Card(c, p, func() {
		components.SectionHeader(c, p, s, a.Tr("出口节点", "Exits"), func() {
			if len(routes) > 0 {
				components.TagChip(c, p, s, fmt.Sprintf("%d", len(routes)))
			}
		})

		switch {
		case a.CoreInfo.Status != model.CoreRunning:
			startLbl := a.Tr("立即启动核心", "Start Core")
			if a.CoreRestarting {
				startLbl = a.Tr("重启中...", "Restarting...")
			} else if a.CoreStarting || a.CoreInfo.Status == model.CoreStarting {
				startLbl = a.Tr("启动中...", "Starting...")
			}
			components.EmptyState(c, p, s, icons.Map,
				a.CoreDisplayName()+a.Tr(" 核心未运行", " core is not running"),
				a.Tr("启动核心后显示流量去往的出口", "Start the core to see where traffic leaves"),
				func() {
					if components.PrimaryActionButton(c, p, s, icons.Play, startLbl).Disabled(a.IsCoreBusy()).Clicked() {
						go a.StartCore()
					}
				},
			)
		case len(routes) == 0:
			sub := a.Tr("当前没有策略组指向代理节点", "No proxy group points at a proxy node now")
			if a.SettingsData.ProxyMode == model.ModeDirect {
				sub = a.Tr("直连模式下流量不经过代理出口", "In direct mode traffic leaves without a proxy")
			}
			components.EmptyState(c, p, s, icons.Map, a.Tr("暂无代理出口", "No proxy exits"), sub, nil)
		default:
			ui.Scroll(c.Key("exit-list")).Grow(1).MinHeight(0).Gap(6).Children(func() {
				for i, r := range routes {
					exitMapRow(c, a, p, s, i, r)
				}
			})
		}

		if a.ASNMissing && slices.ContainsFunc(routes, func(r app.ExitRoute) bool { return r.IP != "" }) {
			exitMapASNNotice(c, a, p, s)
		}
		ui.Box(c).Height(1).FillWidth().Shrink(0).Background(p.Border)
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			where := a.Tr("未知", "Unknown")
			switch {
			case a.SelfKnown:
				where = a.SelfPlace.Label(a.English())
			case a.SelfLocating:
				where = a.Tr("正在定位...", "Locating...")
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, a.Tr("本机位置", "This device")).FontSize(s.XS).TextColor(p.ForegroundSubtle).SingleLine()
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					flagBadge(c, p, s, a.SelfPlace, a.SelfKnown, s.SM+2)
					ui.Text(c, where).FontSize(s.SM).FontWeight(500).TextColor(p.Foreground).SingleLine()
				})
			})
			if components.IconActionButton(c.Key("map-locate"), p, icons.Refresh, a.Tr("重新定位", "Locate again")).Disabled(a.Locating()).Clicked() {
				a.LocateSelf(true)
			}
		})
	}).Width(292).Shrink(0).MinHeight(0).Padding(12, 14).Gap(8)
}

func exitMapRow(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale, i int, r app.ExitRoute) {
	where := a.Tr("位置未知", "Unknown location")
	if r.Located() {
		where = r.Place.Label(a.English())
	}
	if len(r.Groups) > 0 {
		where += " · " + strings.Join(r.Groups, a.Tr("、", ", "))
	}

	row := ui.ButtonBase(c.Key("exit-"+r.Key)).
		Row().
		Padding(8, 10).
		Gap(10).
		Radius(theme.RadiusLG).
		Background(p.Surface).
		Border(1, p.Border).
		AlignItems(ui.Center).
		Label(r.Node + " · " + where).
		Tooltip(exitTooltip(a, r)).
		Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(p.SurfaceHover).BorderColor(p.BorderHover)
	}
	group := ""
	if len(r.Groups) > 0 {
		group = r.Groups[0]
	}
	row.OnClick(func() {
		if group == "" {
			a.Page = app.PageProxies
			return
		}
		a.OpenGroup(group)
	})
	row.Children(func() {
		swatch := ui.Box(c).Size(8, 8).Shrink(0).Radius(theme.RadiusFull).Background(exitColor(p, i))
		if r.Conns == 0 {
			swatch.Opacity(0.4)
		}

		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
				flagBadge(c, p, s, r.Place, r.Located(), s.SM+2)
				ui.Text(c, geo.TrimFlag(r.Node)).FontSize(s.SM).FontWeight(500).TextColor(p.Foreground).SingleLine().Shrink(1).MinWidth(0)
				exitSourceChip(c, a, p, s, r)
			})
			ui.Text(c, where).FontSize(s.XS).TextColor(p.ForegroundSubtle).SingleLine()
			if r.Mismatch() {
				ui.Text(c, fmt.Sprintf(a.Tr("节点名写的是%s，实测在%s", "Named for %s, measured in %s"),
					countryName(a, r.Named), countryName(a, r.Place))).
					FontSize(s.XS).TextColor(p.Warning).SingleLine()
			}
		})

		node, ok := a.Nodes[r.Node]
		if !ok {
			node.Delay = -1
		}
		delayFg := components.LatencyTextColor(p, node.Delay, node.Testing)
		rate := a.Tr("空闲", "Idle")
		if r.Conns > 0 {
			rate = components.FormatRate(r.Rate)
		}
		ui.Column(c).Shrink(0).Gap(2).AlignItems(ui.End).Children(func() {
			ui.Text(c, components.FormatLatency(node.Delay, node.Testing, a.Tr("超时", "Timeout"))).
				FontSize(s.XS).Font(theme.MonoFont()).FontFeatures("tnum").TextColor(delayFg).SingleLine()
			ui.Text(c, rate).
				FontSize(s.XS).Font(theme.MonoFont()).FontFeatures("tnum").TextColor(p.ForegroundSubtlest).SingleLine()
		})
	})
}

// exitMapASNNotice offers the ASN database that names the network an exit's address belongs to.
// Livery downloads no geodata unasked, so it is fetched only when the button is pressed.
func exitMapASNNotice(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale) {
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Padding(8, 10).
		Radius(theme.RadiusLG).Background(p.Surface).Border(1, p.Border).
		Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, a.Tr("显示出口所属网络", "Show the exits' networks")).FontSize(s.XS).FontWeight(500).TextColor(p.Foreground).SingleLine()
				ui.Text(c, a.Tr("需要 ASN 数据库，约 9 MB", "Needs the ASN database, about 9 MB")).FontSize(s.XS).TextColor(p.ForegroundSubtle).SingleLine()
			})
			label := a.Tr("下载", "Download")
			if a.DownloadingASN {
				label = a.Tr("下载中...", "Downloading...")
			}
			if components.ActionButton(c.Key("map-asn-download"), p, s, icons.Download, label).Shrink(0).Disabled(a.DownloadingASN).Clicked() {
				a.DownloadASNDatabase()
			}
		})
}

// flagBadge is the round flag of the country place is in, d DIPs across, with a hairline that keeps
// a white flag apart from what it sits on; a dashed ring while the place is not known, and the
// country's code on a plain disc for one without a flag.
func flagBadge(c *ui.Context, p theme.Palette, s theme.TypeScale, place geo.Place, known bool, d float32) ui.Element {
	var flag *ui.SVG
	if known {
		flag = icons.Flag(place.Country)
	}
	// The drawing keeps the colors it needs, not the palette: rows are built often.
	country := place.Country
	unknown, disc, code, hairline := p.ForegroundSubtlest, p.Tag, p.ForegroundSubtle, p.Foreground.Alpha(0.12)
	return ui.Box(c).Size(d, d).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
		rad := r.W / 2
		switch {
		case !known:
			pt.StrokeDashed(r, unknown, rad, 1)
			return
		case flag != nil:
			pt.Image(flag, r, ui.Contain)
		default:
			pt.Fill(r, disc, rad)
			letters := ui.Span{Text: country, Size: d * 0.42, Weight: 700, Color: code}
			w, h := pt.MeasureText(0, letters)
			pt.RichText(r.X+(r.W-w)/2, r.Y+(r.H-h)/2, 0, letters)
		}
		pt.Stroke(r, hairline, rad, 0.75)
	})
}

// exitSourceChip says how the row's exit was placed: measured through its node, inferred from
// its name, being located, or not at all.
func exitSourceChip(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale, r app.ExitRoute) {
	label, bg, fg := a.Tr("未知", "Unknown"), p.Tag, p.ForegroundSubtle
	switch {
	case r.Locating:
		label = a.Tr("定位中", "Locating")
	case r.Mismatch():
		label, bg, fg = a.Tr("实测", "Measured"), p.WarningSurface, p.WarningSurfaceForeground
	case r.Source == app.ExitMeasured:
		label, bg, fg = a.Tr("实测", "Measured"), p.SuccessSurface, p.SuccessSurfaceForeground
	case r.Source == app.ExitByName:
		label = a.Tr("按名称", "By name")
	}
	ui.Box(c).Shrink(0).Background(bg).Radius(theme.RadiusSM).Padding(1, 5).Children(func() {
		ui.Text(c, label).FontSize(s.XS - 1).FontWeight(500).TextColor(fg).SingleLine()
	})
}

// exitTooltip is the row's tooltip: the node's whole name, and how its place is known, with the
// address it was measured to exit from and that address's network.
func exitTooltip(a *app.App, r app.ExitRoute) string {
	lines := []string{r.Node}
	switch {
	case r.Source == app.ExitMeasured:
		lines = append(lines, a.Tr("位置经该节点实测", "Place measured through this node"))
	case r.MeasureFailed && r.Source == app.ExitByName:
		lines = append(lines, a.Tr("实测失败，位置按节点名推断", "Not measured; placed by the node's name"))
	case r.Source == app.ExitByName:
		lines = append(lines, a.Tr("位置按节点名推断", "Placed by the node's name"))
	}
	if r.IP != "" {
		where := a.Tr("出口 IP ", "Exit IP ") + r.IP
		if r.ASN != 0 {
			where += fmt.Sprintf(" · AS%d", r.ASN)
			if r.Org != "" {
				where += " " + r.Org
			}
		}
		lines = append(lines, where)
	}
	return strings.Join(lines, "\n")
}

// countryName is the country of place, as the map's language names it.
func countryName(a *app.App, place geo.Place) string {
	return geo.CountryName(place.Country, a.English())
}

// exitColor is the color of the i-th exit's arc and swatch: the chart colors first, then others
// the palette already uses, round again past the last.
func exitColor(p theme.Palette, i int) ui.Color {
	series := [...]ui.Color{
		p.ChartDown,
		p.ChartUp,
		p.IconPurple,
		p.Warning,
		p.ChartDown.Mix(p.ChartUp, 0.5),
		p.IconPurple.Mix(p.Destructive, 0.5),
	}
	return series[i%len(series)]
}

// overviewExitMapCard renders the overview's small exit map, which opens the map page.
func overviewExitMapCard(c *ui.Context, a *app.App, p theme.Palette, s theme.TypeScale) {
	components.Card(c, p, func() {
		components.SectionHeader(c, p, s, a.Tr("出口地图", "Exit Map"), func() {
			if components.ActionButton(c.Key("ov-map-open"), p, s, icons.Map, a.Tr("查看地图", "Open Map")).Clicked() {
				a.Page = app.PageMap
			}
		})

		routes := a.ExitRoutes()
		note := a.CoreDisplayName() + a.Tr(" 核心未运行", " core is not running")
		if a.CoreInfo.Status == model.CoreRunning {
			note = fmt.Sprintf(a.Tr("%d 个出口", "%d exits"), len(routes))
		}
		panel := ui.ButtonBase(c.Key("ov-map")).
			Grow(1).
			MinHeight(0).
			FillWidth().
			Radius(theme.RadiusLG).
			Background(p.Surface).
			Border(1, p.Border).
			Clip().
			Label(a.Tr("打开出口地图", "Open the exit map")).
			Cursor(ui.CursorPointer)
		if panel.Hovered() {
			panel.BorderColor(p.BorderHover)
		}
		panel.OnClick(func() { a.Page = app.PageMap })
		panel.Children(func() {
			sc := exitMapCanvas(c, "ov-map-canvas", a, p, s, routes, p.Surface.Over(p.Card), true)
			caption := ui.Text(c, note).FontSize(s.XS).TextColor(p.ForegroundSubtle).SingleLine().
				Absolute().Left(10).Bottom(8)
			sc.avoid = append(sc.avoid, caption.LayoutBounds())
		})
	}).Fill().MinHeight(0).Padding(12, 14).Gap(8)
}
