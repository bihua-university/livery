package pages

import (
	"fmt"
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/icons"
	"github.com/bihua-university/livery/internal/model"
	"github.com/bihua-university/livery/internal/theme"
	"github.com/bihua-university/livery/internal/ui/components"
)

// exitRoutesMemo follows the routes traffic leaves through. App.ExitRoutes reuses its slice from
// call to call, so the memo keeps a copy of its own.
func exitRoutesMemo(a *app.App) *ui.Memo[[]app.ExitRoute] {
	return ui.NewMemoFunc(live(a, func() []app.ExitRoute { return slices.Clone(a.ExitRoutes()) }), func(x, y []app.ExitRoute) bool {
		return slices.EqualFunc(x, y, app.ExitRoute.Equal)
	})
}

// ExitMap renders the exit map page: the world as dots, an arc from this device to each node
// traffic leaves through, and beside it the list of those exits.
func ExitMap(a *app.App, p theme.Palette, ts theme.TypeScale) {
	routes := exitRoutesMemo(a)
	// camera counts the user's pans and zooms, which the map follows without the App's state
	// changing.
	camera := ui.NewSignal(uint64(0))
	moved := func() { camera.Set(camera.Peek() + 1) }

	ui.Column().Style(pageStyle).Children(func() {
		exitMapToolbar(a, p, ts, routes, camera, moved)

		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Gap(12), s.Align(s.Stretch)).Children(func() {
			ui.Column().Style(
				s.Grow(1),
				s.MinWidth(0),
				s.MinHeight(0),
				s.Background(p.Card),
				s.BorderWidth(1),
				s.BorderColor(p.CardBorder),
				s.Radius(theme.RadiusXL),
				s.Overflow(s.Clip),
			).Children(func() {
				sc := exitMapCanvas(a, p, ts, "exit-map", routes, p.Card, false, camera, moved)
				exitMapOverlays(a, p, ts, routes, sc)
			})
			exitMapList(a, p, ts, routes)
		})
	})
}

func exitMapToolbar(a *app.App, p theme.Palette, ts theme.TypeScale, routes *ui.Memo[[]app.ExitRoute], camera *ui.Signal[uint64], moved func()) {
	ui.Row().Style(s.Gap(10)).Children(func() {
		ui.Text(func() string {
			if n := len(routes.Get()); n > 0 {
				return fmt.Sprintf(a.Tr("流量正经 %d 个出口离开 · 线越粗流量越大，光点是正在传输的数据", "Traffic leaves through %d exits · thicker arcs carry more, moving dots are data in transit"), n)
			}
			return a.Tr("出口地图画出流量从本机去往的代理出口。", "The exit map draws where traffic leaves this device for the proxy.")
		}).Style(s.FontSize(ts.SM), s.TextColor(p.ForegroundSubtle), s.Grow(1), s.MinWidth(0), s.SingleLine(true))

		components.IconActionButton(p, icons.Minus, a.Tr("缩小", "Zoom out")).Key("map-zoom-out").OnClick(func() {
			exitMapZoom(a, 1/1.6)
			moved()
		})
		components.IconActionButton(p, icons.Plus, a.Tr("放大", "Zoom in")).Key("map-zoom-in").OnClick(func() {
			exitMapZoom(a, 1.6)
			moved()
		})
		components.ActionButton(p, ts, icons.Crosshair, a.Tr("复位视图", "Reset view")).Key("map-reset").
			Disabled(func() bool {
				camera.Get()
				return a.Map.Camera.IsZero()
			}).
			OnClick(func() {
				a.Map.Camera = geo.Camera{}
				moved()
			})
	})
}

// exitMapZoom zooms the map about its middle, easing there.
func exitMapZoom(a *app.App, factor float64) {
	box := a.Map.Canvas.Bounds()
	if box.W <= 0 || box.H <= 0 {
		return
	}
	a.Map.Camera.ZoomAt(exitMapFrame(a.Map.Content, box.W, box.H), 0.5, 0.5, factor)
}

// sceneInputs is what the exit map's scene is settled from besides its routes: other changes of
// the App leave the map as it is, and paint nothing.
type sceneInputs struct {
	selfKnown bool
	self      geo.Place
	running   bool
	english   bool
	nameSize  float32
	camera    uint64
}

// exitMapCanvas makes the map over ground and returns the scene it paints, to which overlays made
// after it add what its names keep clear of.
//
// The page's map is three elements, one over another, each painting a layer (exitMapScene), and
// takes the pointer. Its motion lives in a.Map: as the routes, this device's place, the core or
// the camera change, the scene sets only where things are headed, and painting eases them there.
// The compact map, the overview's, is one element that takes no input and shows the scene as it
// is: easing it would have the overview painted again for a card in its corner.
//
// camera, given for the page's map, counts the user's pans and zooms, and moved adds one.
func exitMapCanvas(a *app.App, p theme.Palette, ts theme.TypeScale, key string, routes *ui.Memo[[]app.ExitRoute], ground s.Color, compact bool, camera *ui.Signal[uint64], moved func()) *exitMapScene {
	c := ui.Current()
	sc := &exitMapScene{
		palette: p,
		ground:  ground,
		youName: a.Tr("你", "You"),
		compact: compact,
		points:  &a.Map.ArcPoints,
		dots:    &a.Map.LandDots,
	}
	m := &a.Map
	if compact {
		m = &app.ExitMapView{}
	}

	inputs := ui.NewMemo(func() sceneInputs {
		a.Track()
		in := sceneInputs{
			selfKnown: a.SelfKnown,
			self:      a.SelfPlace,
			running:   a.CoreInfo.Status == model.CoreRunning,
			english:   a.English(),
			nameSize:  ts.XS() + 1,
		}
		if camera != nil {
			in.camera = camera.Get()
		}
		return in
	})

	// build settles the scene for the routes and what else it shows: where everything is headed.
	// It reports whether the land's window, camera or light are headed elsewhere than before.
	build := func(routes []app.ExitRoute, in sceneInputs) (landMoved bool) {
		landWas := [...]float32{m.Window[0].To, m.Window[1].To, m.Window[2].To, m.Window[3].To, m.Zoom.To, m.DLon.To, m.DLat.To, m.Lit.To}
		sc.youKnown = in.selfKnown
		sc.nameSize = in.nameSize
		sc.arcs = sc.arcs[:0]

		// The window is fitted around this device and every exit whose place is known.
		places := make([]geo.Point, 0, len(routes)+1)
		if in.selfKnown {
			sc.you = in.self.Point()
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
		if in.running {
			lit = 1
		}

		// An arc ends where its node is, the short way round from the window's middle. It is lit
		// while connections are open through its node, as heavy as its share of the traffic makes
		// it, and dots move along it while bytes do.
		en := in.english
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

		// Head everything for where this puts it. The page's map eases there from wherever it
		// is, but for the camera following the pointer, which moves at once; the overview's is
		// set there, on motion of its own that it drops after.
		now := c.Now()
		if compact {
			*m = app.ExitMapView{}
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
		if !compact {
			m.Sweep()
		}
		landIs := [...]float32{m.Window[0].To, m.Window[1].To, m.Window[2].To, m.Window[3].To, m.Zoom.To, m.DLon.To, m.DLat.To, m.Lit.To}
		return compact || landIs != landWas
	}

	fill := s.Of(s.Width(s.Fill), s.Height(s.Fill))
	var layers []ui.Element
	if compact {
		layers = append(layers, ui.Box().Key(key).Style(fill).Draw(sc.paint))
	} else {
		land := ui.Box().Key(key).Style(fill).Ref(&m.Canvas).Label(a.Tr("出口地图", "Exit map")).Draw(sc.paintLand)
		exitMapInput(land, m, camera, moved)
		layer := func(name string, paint func(*ui.Painter, ui.Rect)) ui.Element {
			return ui.Box().Key(key+name).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0)).IgnoreInput(true).Draw(paint)
		}
		layers = append(layers, land, layer("-arcs", sc.paintArcs), layer("-marks", sc.paintMarks))
	}

	// Draw follows no signal: the scene is settled again as what it shows changes, and the layers
	// it changes painted. The land, thousands of dots, is painted again only as it moves.
	ui.Effect(func() {
		rs, in := routes.Get(), inputs.Get()
		landMoved := ui.Untrack(func() bool { return build(rs, in) })
		for i, l := range layers {
			if i > 0 || landMoved {
				l.Repaint()
			}
		}
	})
	return sc
}

// exitMapInput pans the map as the pointer drags it or two fingers scroll over it, zooms it
// about the pointer as they pinch or a wheel turns, and resets it on a double click.
func exitMapInput(e ui.Element, m *app.ExitMapView, camera *ui.Signal[uint64], moved func()) {
	e.Style(s.Cursor(func() s.CursorShape {
		camera.Get()
		if m.Dragging {
			return s.CursorGrabbing
		}
		return s.CursorGrab
	}))
	frame := func() (ui.Rect, bool) {
		box := e.Bounds()
		return box, box.W > 0 && box.H > 0
	}
	e.OnPointer(func(ev ui.PointerEvent) {
		box, ok := frame()
		if !ok {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if ev.Clicks >= 2 {
				m.Camera, m.Pressed, m.Dragging = geo.Camera{}, false, false
				moved()
				return
			}
			m.Pressed, m.Dragging, m.PressX, m.PressY = true, false, ev.X, ev.Y
		case ui.PointerMove:
			if !m.Pressed {
				return
			}
			dx, dy := ev.X-m.PressX, ev.Y-m.PressY
			if !m.Dragging && dx*dx+dy*dy < 9 {
				return // not yet a drag
			}
			m.Dragging = true
			m.Camera.Pan(exitMapFrame(m.Content, box.W, box.H), float64(dx/box.W), float64(dy/box.H))
			m.PressX, m.PressY, m.Moved = ev.X, ev.Y, true
			moved()
		case ui.PointerRelease, ui.PointerCancel:
			if !m.Pressed {
				return
			}
			m.Pressed, m.Dragging = false, false
			moved()
		}
	})
	e.OnScroll(func(ev ui.ScrollEvent) bool {
		box, ok := frame()
		if !ok {
			return false
		}
		f := exitMapFrame(m.Content, box.W, box.H)
		if ev.Precise && ev.Mods&ui.Ctrl == 0 {
			m.Camera.Pan(f, float64(-ev.DX/box.W), float64(-ev.DY/box.H))
		} else {
			m.Camera.ZoomAt(f, float64(ev.X/box.W), float64(ev.Y/box.H), math.Exp(float64(-ev.DY)*0.0035))
		}
		m.Moved = true
		moved()
		return true
	})
	e.OnPinch(func(ev ui.Pinch) {
		box, ok := frame()
		if !ok {
			return
		}
		m.Camera.ZoomAt(exitMapFrame(m.Content, box.W, box.H), float64(ev.X/box.W), float64(ev.Y/box.H), float64(ev.Scale))
		m.Moved = true
		moved()
	})
}

// exitMapOverlays lays the map's notes over it; the pointer passes through them to the map.
func exitMapOverlays(a *app.App, p theme.Palette, ts theme.TypeScale, routes *ui.Memo[[]app.ExitRoute], sc *exitMapScene) {
	unplaced := func() int {
		n := 0
		for _, r := range routes.Get() {
			if !r.Located() && !r.Locating {
				n++
			}
		}
		return n
	}
	var note ui.Element
	ui.Show(func() bool { return unplaced() > 0 }, func() {
		note = components.LiveStatusChip(ts, func() components.ChipLook {
			return components.ChipLook{
				Label: fmt.Sprintf(a.Tr("%d 个出口位置未知：未能实测，节点名也看不出", "%d exits not placed: not measured, and their names do not tell"), unplaced()),
				Bg:    p.WarningSurface, Fg: p.WarningSurfaceForeground, Dot: p.Warning,
			}
		}).Style(s.Position(s.Absolute), s.Left(12), s.Top(12)).IgnoreInput(true)
	})
	foot := ui.Column().Style(s.Gap(4), s.Position(s.Absolute), s.Left(14), s.Bottom(10)).IgnoreInput(true).Children(func() {
		ui.Row().Style(s.Gap(10)).Children(func() {
			legend := func(mark s.Attr, label string) {
				ui.Row().Style(s.Gap(5)).Children(func() {
					ui.Box().Style(mark, s.Width(8), s.Height(8), s.Radius(theme.RadiusFull), s.NoShrink(true))
					ui.Text(label).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
				})
			}
			legend(s.Background(p.Foreground), a.Tr("实测位置", "Measured"))
			legend(s.Of(s.BorderWidth(1.5), s.BorderColor(p.Foreground)), a.Tr("按节点名推断", "By node name"))
		})
		ui.Text(a.Tr("拖动平移 · 滚轮或捏合缩放 · 双击复位", "Drag to pan · scroll or pinch to zoom · double-click to reset")).
			Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtlest), s.SingleLine(true))
	})
	sc.avoid = func() []ui.Rect { return []ui.Rect{note.LayoutBounds(), foot.LayoutBounds()} }
}

// exitListShown is what the card beside the map lists.
type exitListShown uint8

const (
	exitListRoutes exitListShown = iota
	exitListStopped
	exitListNone
)

// exitRow is an exit as the list shows it.
type exitRow struct {
	index   int
	route   app.ExitRoute
	delay   int
	testing bool
}

// Equal reports whether r and other render the same exit row.
func (r exitRow) Equal(other exitRow) bool {
	return r.index == other.index &&
		r.delay == other.delay &&
		r.testing == other.testing &&
		r.route.Equal(other.route)
}

// selfShown is where the list says this device is.
type selfShown struct {
	place           geo.Place
	known, locating bool
}

// exitMapList renders the card beside the map: each exit with its place, groups, latency and
// rate, and under them where this device is.
func exitMapList(a *app.App, p theme.Palette, ts theme.TypeScale, routes *ui.Memo[[]app.ExitRoute]) {
	ui.Column().Style(
		s.Width(292),
		s.NoShrink(true),
		s.MinHeight(0),
		s.Background(p.Card),
		s.BorderWidth(1),
		s.BorderColor(p.CardBorder),
		s.Radius(theme.RadiusXL),
		s.Overflow(s.Clip),
	).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Padding(12, 14, 6, 14),
			s.Gap(8),
		).Children(func() {
			ui.Text(a.Tr("出口节点", "Exits")).Style(s.FontSize(ts.Base), s.FontWeight(s.Semibold), s.TextColor(p.Foreground), s.Grow(1), s.SingleLine(true))
			ui.Show(func() bool { return len(routes.Get()) > 0 }, func() {
				ui.Text(func() string { return fmt.Sprintf("%d", len(routes.Get())) }).Style(
					s.FontSize(ts.SM),
					s.Font(theme.MonoFont()),
					s.FontFeatures("tnum"),
					s.TextColor(p.ForegroundSubtle),
					s.SingleLine(true),
				)
			})
		})

		ui.DynamicOn(func() exitListShown {
			a.Track()
			switch {
			case a.CoreInfo.Status != model.CoreRunning:
				return exitListStopped
			case len(routes.Get()) == 0:
				return exitListNone
			}
			return exitListRoutes
		}, func(shown exitListShown) {
			switch shown {
			case exitListStopped:
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(16)).Children(func() {
					coreStoppedState(a, p, ts, icons.Map, a.Tr("启动核心后显示流量去往的出口", "Start the core to see where traffic leaves"))
				})
			case exitListNone:
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(16)).Children(func() {
					ui.DynamicOn(live(a, func() bool { return a.SettingsData.ProxyMode == model.ModeDirect }), func(direct bool) {
						sub := a.Tr("当前没有策略组指向代理节点", "No proxy group points at a proxy node now")
						if direct {
							sub = a.Tr("直连模式下流量不经过代理出口", "In direct mode traffic leaves without a proxy")
						}
						components.EmptyState(p, ts, icons.Map, a.Tr("暂无代理出口", "No proxy exits"), sub, nil)
					})
				})
			default:
				rows := live(a, func() []exitRow {
					rs := routes.Get()
					out := make([]exitRow, len(rs))
					for i, r := range rs {
						node, ok := a.Nodes[r.Node]
						if !ok {
							node.Delay = -1
						}
						out[i] = exitRow{i, r, node.Delay, node.Testing}
					}
					return out
				})
				st := newExitRowStyles(p, ts)
				ui.ScrollView().Key("exit-list").Style(s.Grow(1), s.MinHeight(0), s.Padding(2, 0, 6, 0)).Children(func() {
					ui.For(rows, func(r exitRow) string { return r.route.Key }, func(r exitRow) {
						exitMapRowStyled(a, p, ts, st, r)
					})
				})
			}
		})

		ui.Show(func() bool {
			a.Track()
			return a.ASNMissing && slices.ContainsFunc(routes.Get(), func(r app.ExitRoute) bool { return r.IP != "" })
		}, func() {
			exitMapASNNotice(a, p, ts)
		})

		ui.Row().Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			s.Padding(10, 14),
			s.Gap(8),
			s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(p.Border),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(a.Tr("本机位置", "This device")).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
				ui.Row().Style(s.Gap(6), s.MinWidth(0)).Children(func() {
					ui.DynamicOn(live(a, func() selfShown { return selfShown{a.SelfPlace, a.SelfKnown, a.SelfLocating} }), func(self selfShown) {
						where := a.Tr("未知", "Unknown")
						switch {
						case self.known:
							where = self.place.Label(a.English())
						case self.locating:
							where = a.Tr("正在定位...", "Locating...")
						}
						flagBadge(p, self.place, self.known, theme.Plus(ts.SM, 2))
						ui.Text(where).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
					})
				})
			})
			components.IconActionButton(p, icons.Refresh, a.Tr("重新定位", "Locate again")).Key("map-locate").
				Disabled(live(a, a.Locating)).
				OnClick(a.Act(func() { a.LocateSelf(true) }))
		})
	})
}

type exitRowStyles struct {
	row        s.Attr
	swatchBase s.Attr
	swatchIdle s.Attr
	mono       s.Attr
}

func newExitRowStyles(p theme.Palette, ts theme.TypeScale) exitRowStyles {
	swatchBase := s.Of(s.Width(8), s.Height(8), s.NoShrink(true), s.Radius(theme.RadiusFull))
	return exitRowStyles{
		row: s.Of(
			s.Width(s.Fill),
			s.Padding(9, 14),
			s.Gap(10),
			s.Justify(s.Start),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(p.SurfaceHover)),
		),
		swatchBase: swatchBase,
		swatchIdle: s.Of(swatchBase, s.Opacity(0.4)),
		mono:       s.Of(s.FontSize(ts.XS), s.Font(theme.MonoFont()), s.FontFeatures("tnum"), s.SingleLine(true)),
	}
}

func exitMapRow(a *app.App, p theme.Palette, ts theme.TypeScale, row exitRow) {
	exitMapRowStyled(a, p, ts, newExitRowStyles(p, ts), row)
}

func exitMapRowStyled(a *app.App, p theme.Palette, ts theme.TypeScale, st exitRowStyles, row exitRow) {
	r := row.route
	where := a.Tr("位置未知", "Unknown location")
	if r.Located() {
		where = r.Place.Label(a.English())
	}
	if len(r.Groups) > 0 {
		where += " · " + strings.Join(r.Groups, a.Tr("、", ", "))
	}
	group := ""
	if len(r.Groups) > 0 {
		group = r.Groups[0]
	}

	ui.ButtonBase().Key("exit-" + r.Key).Style(st.row).Label(r.Node + " · " + where).Tooltip(exitTooltip(a, r)).OnClick(a.Act(func() {
		if group == "" {
			a.SetActivePage(app.PageProxies)
			return
		}
		a.OpenGroup(group)
	})).Children(func() {
		swatch := st.swatchBase
		if r.Conns == 0 {
			swatch = st.swatchIdle
		}
		ui.Box().Style(swatch, s.Background(exitColor(p, row.index)))

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.MinWidth(0)).Children(func() {
				flagBadge(p, r.Place, r.Located(), theme.Plus(ts.SM, 2))
				ui.Text(geo.TrimFlag(r.Node)).Style(s.FontSize(ts.SM), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				exitSourceChip(a, p, ts, r)
			})
			ui.Text(where).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
			if r.Mismatch() {
				ui.Text(fmt.Sprintf(a.Tr("节点名写的是%s，实测在%s", "Named for %s, measured in %s"),
					countryName(a, r.Named), countryName(a, r.Place))).
					Style(s.FontSize(ts.XS), s.TextColor(p.Warning), s.SingleLine(true))
			}
		})

		rate := a.Tr("空闲", "Idle")
		if r.Conns > 0 {
			rate = components.FormatRate(r.Rate)
		}
		ui.Column().Style(s.NoShrink(true), s.Gap(2), s.Align(s.End)).Children(func() {
			ui.Text(components.FormatLatency(row.delay, row.testing, a.Tr("超时", "Timeout"))).
				Style(st.mono, s.TextColor(components.LatencyTextColor(p, row.delay, row.testing)))
			ui.Text(rate).Style(st.mono, s.TextColor(p.ForegroundSubtlest))
		})
	})
}

// exitMapASNNotice offers the ASN database that names the network an exit's address belongs to.
// Livery downloads no geodata unasked, so it is fetched only when the button is pressed.
func exitMapASNNotice(a *app.App, p theme.Palette, ts theme.TypeScale) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.Gap(8),
		s.Padding(10, 14),
		s.Background(p.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(p.Border),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(a.Tr("显示出口所属网络", "Show the exits' networks")).Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(p.Foreground), s.SingleLine(true))
			ui.Text(a.Tr("需要 ASN 数据库，约 9 MB", "Needs the ASN database, about 9 MB")).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true))
		})
		components.ActionButton(p, ts, icons.Download, live(a, func() string {
			if a.DownloadingASN {
				return a.Tr("下载中...", "Downloading...")
			}
			return a.Tr("下载", "Download")
		})).Key("map-asn-download").Style(s.NoShrink(true)).
			Disabled(live(a, func() bool { return a.DownloadingASN })).
			OnClick(a.Act(a.DownloadASNDatabase))
	})
}

// flagBadge is the round flag of the country place is in, as many DIPs across as size returns,
// with a hairline that keeps a white flag apart from what it sits on; a dashed ring while the
// place is not known, and the country's code on a plain disc for one without a flag.
func flagBadge(p theme.Palette, place geo.Place, known bool, size func() float32) ui.Element {
	var flag *ui.SVG
	if known {
		flag = icons.Flag(place.Country)
	}
	country := place.Country
	unknown, disc, code, hairline := p.ForegroundSubtlest, p.Tag, p.ForegroundSubtle, p.Foreground.Alpha(0.12)
	return ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).Draw(func(pt *ui.Painter, r ui.Rect) {
		rad := r.W / 2
		switch {
		case !known:
			pt.StrokeDashed(r, unknown, rad, 1)
			return
		case flag != nil:
			pt.Image(flag, r, ui.Contain)
		default:
			pt.Fill(r, disc, rad)
			l := pt.ShapeText(country, s.Of(s.FontSize(r.W*0.42), s.FontWeight(s.Bold)), 0)
			pt.Text(l, r.X+(r.W-l.Width)/2, r.Y+(r.H-l.Height)/2, code)
		}
		pt.Border(r, hairline, 0.75, rad)
	})
}

// exitSourceChip says how the row's exit was placed: measured through its node, inferred from
// its name, being located, or not at all.
func exitSourceChip(a *app.App, p theme.Palette, ts theme.TypeScale, r app.ExitRoute) {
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
	ui.Box().Style(s.NoShrink(true), s.Background(bg), s.Radius(theme.RadiusSM), s.Padding(1, 5)).Children(func() {
		ui.Text(label).Style(s.FontSize(ts.XS), s.FontWeight(s.Medium), s.TextColor(fg), s.SingleLine(true))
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
func exitColor(p theme.Palette, i int) s.Color {
	series := [...]s.Color{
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
func overviewExitMapCard(a *app.App, p theme.Palette, ts theme.TypeScale) {
	routes := exitRoutesMemo(a)
	components.Card(p, func() {
		components.SectionHeader(p, ts, a.Tr("出口地图", "Exit Map"), func() {
			components.ActionButton(p, ts, icons.Map, a.Tr("查看地图", "Open Map")).Key("ov-map-open").OnClick(a.Act(func() {
				a.SetActivePage(app.PageMap)
			}))
		})

		ui.ButtonBase().Key("ov-map").Style(
			s.Grow(1),
			s.MinHeight(0),
			s.Width(s.Fill),
			s.Radius(theme.RadiusLG),
			s.Background(p.Surface),
			s.BorderWidth(1),
			s.BorderColor(p.Border),
			s.Overflow(s.Clip),
			s.Cursor(s.CursorPointer),
			s.Hover(s.BorderColor(p.BorderHover)),
		).Label(a.Tr("打开出口地图", "Open the exit map")).OnClick(a.Act(func() {
			a.SetActivePage(app.PageMap)
		})).Children(func() {
			sc := exitMapCanvas(a, p, ts, "ov-map-canvas", routes, p.Surface.Over(p.Card), true, nil, nil)
			caption := ui.Text(func() string {
				a.Track()
				if a.CoreInfo.Status != model.CoreRunning {
					return a.Tr("Mihomo 核心未运行", "Mihomo core is not running")
				}
				return fmt.Sprintf(a.Tr("%d 个出口", "%d exits"), len(routes.Get()))
			}).Style(s.FontSize(ts.XS), s.TextColor(p.ForegroundSubtle), s.SingleLine(true), s.Position(s.Absolute), s.Left(10), s.Bottom(8))
			sc.avoid = func() []ui.Rect { return []ui.Rect{caption.LayoutBounds()} }
		})
	}).Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0), s.Padding(12, 14), s.Gap(8))
}
