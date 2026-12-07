package pages

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/bihua-university/livery/internal/app"
	"github.com/bihua-university/livery/internal/geo"
	"github.com/bihua-university/livery/internal/theme"
)

const (
	exitMapPitch = 7 // DIPs between the land's dots where they are closest
	exitMapDot   = 2 // DIPs across a dot
	// A full stop of this size is a dot about exitMapDot across in the fonts of every desktop.
	exitMapDotFont = 18
	// exitMapLatticePoints is the most points the land's lattice lays out in a canvas: what the
	// renderer keeps for the land is bounded by it, however large the window.
	exitMapLatticePoints = 10000
	exitArcSteps         = 40 // straight pieces an arc is traced in
	exitArcBands         = 8  // tones an arc goes through, from faint at this device to full at the exit

	exitDashOn, exitDashOff = 4, 3.5 // DIPs drawn and left out along an arc to an exit with no place

	exitFlowPeriod  = 3200 * time.Millisecond // a moving dot's journey along its arc
	exitPulsePeriod = 2400 * time.Millisecond // the ring spreading from this device
	exitFlowRate    = 30                      // frames a second the moving dots are painted at
)

// exitMapScene is what the exit map paints, settled as what it shows changes so that painting only
// draws. What changes between settlings (the window, the camera, where an arc ends and how heavy
// it is) is held as glides: painting asks each where it is at the frame's time, so the map eases
// in frames that only paint again.
//
// The map is painted in three layers, each an element's Draw: the land, the arcs with what
// flows along them, and the marks with their names. A frame that only paints again runs just
// the Draw callbacks that asked for it, so while traffic flows only the arcs are painted anew,
// not the dots under them nor the text over them.
type exitMapScene struct {
	palette theme.Palette
	// ground is the color the map is drawn on. Lines are drawn opaque, mixed towards it rather
	// than translucent, which keeps them on the GPU's fast path. It and the arcs' colors follow
	// the theme: painting resolves them to the theme's before it mixes them.
	ground s.Color

	// window is the window around this device and the exits, before it is shaped for the
	// canvas (west, east, south, north), and zoom, dlon and dlat how the user moved from it.
	window           [4]app.Glide
	zoom, dlon, dlat app.Glide
	// lit goes from 0 to 1 as the core starts: the land brightens and the arcs reach out.
	lit app.Glide

	you      geo.Point
	youKnown bool
	youName  string
	arcs     []exitArc
	// compact is the overview's small map: nothing moves, and only the leading exit is named.
	compact  bool
	nameSize float32
	// avoid returns the boxes laid over the map that names keep clear of, as last laid out.
	avoid func() []ui.Rect

	points *[][2]float32
	dots   *[]ui.Glyph
	dash   [2][2]float32 // a piece of a dashed arc, as StrokePolyline takes it
	marks  []exitMark
	taken  []ui.Rect
}

// exitMapLattice returns how far apart the land's dots are where they are closest in a canvas
// w by h DIPs, and how large: as designed while the canvas holds no more than
// exitMapLatticePoints of the lattice, and beyond that further apart and larger in proportion,
// so that a large window shows the same map larger rather than several times the dots.
func exitMapLattice(w, h float32) (pitch, dot float32) {
	pitch = max(exitMapPitch, float32(math.Sqrt(float64(w)*float64(h)/exitMapLatticePoints)))
	return pitch, exitMapDot * pitch / exitMapPitch
}

// landDotShaped remembers the glyph last shaped for the land's dots, and its size.
var landDotShaped struct {
	size  float32
	glyph *ui.Glyph
}

// landDot returns the glyph a dot of the land size DIPs across is drawn with: a full stop,
// shaped once for each size. A row of the lattice is then one run of glyphs, which the
// renderer draws as it draws text, instead of an operation of the scene for every dot: a map
// zoomed into a continent holds thousands. It is nil where the font has no such glyph.
func landDot(size float32) *ui.Glyph {
	font := float32(math.Round(float64(exitMapDotFont*size/exitMapDot)*2)) / 2
	if c := &landDotShaped; c.size != font {
		c.size, c.glyph = font, nil
		if run := ui.Shape(".", ui.Font{Size: font}); len(run) == 1 && run[0].Advance > 0 {
			c.glyph = &run[0]
		}
	}
	return landDotShaped.glyph
}

// exitArc is the line from this device to one exit.
type exitArc struct {
	// Where it ends (Lat, Lon), its weight (Width), how lit it is (Glow: 0 unused to 1 with
	// connections open), and how visible the dot moving along it is (Flow: 1 while bytes move).
	app.ExitArcMotion
	color    s.Color
	name     string
	phase    float32 // where its moving dot is in the cycle, so that arcs do not pulse as one
	lead     bool    // the first group's exit, whose name stands out
	measured bool    // its place was measured through its node, not inferred from its name
	// unplaced says no place is known for its exit: it ends, dashed, at a spot of the map's own.
	unplaced bool

	// Where the frame being painted puts its end, and how many arcs before it end there.
	x, y float32
	fan  int
}

// exitMark is a place on the map where one or more arcs end. It is solid when every exit there
// was measured to be there, and a ring while one is only named for it; a dashed ring is the spot
// the exits with no known place share.
type exitMark struct {
	x, y     float32
	name     string
	lead     bool
	measured bool
	unplaced bool
	arcs     int
}

// exitMapMoment is the map at the time of the frame a layer paints.
type exitMapMoment struct {
	now time.Time
	// ground and ink are the scene's colors as the window's theme shows them.
	ground, ink s.Color
	still       bool // nothing eases: the overview's map, or a desktop that asks for less motion
	view        geo.Viewport
	lit         float32
	ox, oy      float32 // this device
	// gliding says the window, the camera or the light are on their way, and sliding that an
	// arc's end is: what they move is painted again at the display's rate until they arrive.
	gliding, sliding bool
}

// exitMapFrame shapes the window around the exits for a canvas w by h DIPs.
func exitMapFrame(content geo.Viewport, w, h float32) geo.Viewport {
	return content.Shaped(float64(w) / float64(max(h, 1)))
}

// moment works out where everything is at the frame's time, and lays the arcs' ends and the
// marks they share out in r; with names, the names of the places a mark stands for, which only
// the layer that writes them needs.
func (sc *exitMapScene) moment(pt *ui.Painter, r ui.Rect, names bool) exitMapMoment {
	// The overview's map holds still though its values say where dots would flow: it is painted
	// once a build, not for them.
	m := exitMapMoment{now: pt.Now(), still: sc.compact || pt.ReduceMotion()}
	moving := false
	at := func(g app.Glide) float32 {
		if m.still {
			return g.To
		}
		moving = moving || g.Moving(m.now)
		return g.At(m.now)
	}
	content := geo.Viewport{West: float64(at(sc.window[0])), East: float64(at(sc.window[1])), South: float64(at(sc.window[2])), North: float64(at(sc.window[3]))}
	camera := geo.Camera{Zoom: float64(at(sc.zoom)), DLon: float64(at(sc.dlon)), DLat: float64(at(sc.dlat))}
	m.view = camera.Apply(exitMapFrame(content, r.W, r.H))
	m.lit = at(sc.lit)
	t := pt.Theme()
	m.ground = t.Resolve(sc.ground)
	m.ink = t.Resolve(sc.palette.Foreground)
	if m.lit < 0.5 {
		// The marks and the names are fainter while the core is stopped.
		m.ink = t.Resolve(sc.palette.ForegroundSubtle)
	}
	m.gliding, moving = moving, false

	place := func(lat, lon float32) (float32, float32) {
		x, y := m.view.Project(float64(lat), float64(lon))
		return r.X + float32(x)*r.W, r.Y + float32(y)*r.H
	}
	// This device: where it was measured to be, or a fixed spot of the view while that is unknown.
	m.ox, m.oy = r.X+r.W*0.5, r.Y+r.H*0.62
	if sc.youKnown {
		m.ox, m.oy = place(float32(sc.you.Lat), float32(sc.you.Lon))
	}

	// Arcs that end on one spot fan out, and share its mark. Exits with no known place end at a
	// spot of the view's own, in its upper right.
	sc.marks = sc.marks[:0]
	for i := range sc.arcs {
		a := &sc.arcs[i]
		if a.unplaced {
			a.x, a.y = r.X+r.W*0.84, r.Y+r.H*0.2
		} else {
			a.x, a.y = place(at(a.Lat), at(a.Lon))
		}
		a.fan = 0
		if j := sc.markAt(a.x, a.y, a.unplaced); j >= 0 {
			mark := &sc.marks[j]
			a.fan = mark.arcs
			mark.arcs++
			mark.lead = mark.lead || a.lead
			mark.measured = mark.measured && a.measured
			if names && !strings.Contains(mark.name, a.name) {
				mark.name += " · " + a.name
			}
		} else {
			sc.marks = append(sc.marks, exitMark{x: a.x, y: a.y, name: a.name, lead: a.lead, measured: a.measured, unplaced: a.unplaced, arcs: 1})
		}
	}
	m.sliding = moving
	return m
}

// markAt returns the mark at (x, y), of a place or of none, or -1 when no such arc ended there yet.
func (sc *exitMapScene) markAt(x, y float32, unplaced bool) int {
	for i := range sc.marks {
		if m := &sc.marks[i]; m.unplaced == unplaced && abs32(m.x-x) < 4 && abs32(m.y-y) < 4 {
			return i
		}
	}
	return -1
}

// paint paints the whole map at once: the overview's, which never moves.
func (sc *exitMapScene) paint(pt *ui.Painter, r ui.Rect) {
	sc.paintLand(pt, r)
	sc.paintArcs(pt, r)
	sc.paintMarks(pt, r)
}

// paintLand paints the bottom layer: a dot at each point of a lattice fixed to the globe, set
// on whole pixels so that none blurs away between two.
func (sc *exitMapScene) paintLand(pt *ui.Painter, r ui.Rect) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	m := sc.moment(pt, r, false)
	scale := pt.Scale()
	crisp := func(v float32) float32 { return float32(math.Round(float64(v*scale))) / scale }
	land := pt.Theme().Resolve(sc.palette.Foreground).Alpha(0.13 + 0.09*m.lit)
	pitch, size := exitMapLattice(r.W, r.H)
	if dot := landDot(size); dot != nil {
		// A full stop sits on the baseline in the middle of its advance.
		row, rowY := (*sc.dots)[:0], float32(0)
		flush := func() {
			if len(row) > 0 {
				pt.Glyphs(row, r.X, crisp(rowY+size/2), land)
			}
			row = row[:0]
		}
		m.view.LandDots(float64(r.W), float64(r.H), float64(pitch), func(x, y float64) {
			if at := r.Y + float32(y); at != rowY {
				flush()
				rowY = at
			}
			g := *dot
			g.X = crisp(float32(x)) - g.Advance/2
			row = append(row, g)
		})
		flush()
		*sc.dots = row
	} else {
		m.view.LandDots(float64(r.W), float64(r.H), float64(pitch), func(x, y float64) {
			pt.Fill(ui.Rect{X: crisp(r.X + float32(x) - size/2), Y: crisp(r.Y + float32(y) - size/2), W: size, H: size}, land, size/2)
		})
	}
	if m.gliding {
		pt.AnimationFrame()
	}
}

// paintArcs paints the middle layer: the arcs, and while bytes move the dots travelling along
// them and the ring spreading from this device. It is the only layer painted for those.
func (sc *exitMapScene) paintArcs(pt *ui.Painter, r ui.Rect) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	m := sc.moment(pt, r, false)
	t := pt.Theme()
	weighing, flowing := false, false
	if m.lit >= 0.01 {
		for i := range sc.arcs {
			a := &sc.arcs[i]
			color := t.Resolve(a.color)
			width, glow, moving := a.Width.To, a.Glow.To, float32(0)
			if !m.still {
				width, glow, moving = a.Width.At(m.now), a.Glow.At(m.now), a.Flow.At(m.now)
				weighing = weighing || a.Width.Moving(m.now) || a.Glow.Moving(m.now) || a.Flow.Moving(m.now)
			}
			curve := arcBetween(m.ox, m.oy, a.x, a.y, a.fan)
			pts := curve.trace((*sc.points)[:0], m.lit)
			*sc.points = pts
			strength := 0.46 + 0.4*glow
			if a.unplaced {
				// Where it goes is not known: dashed, in one tone, and nothing seen to arrive.
				dashed := m.ground.Mix(color, strength*0.8)
				dashes(pts, exitDashOn, exitDashOff, func(from, to [2]float32) {
					sc.dash = [2][2]float32{from, to}
					pt.StrokePolyline(sc.dash[:], width, dashed)
				})
				continue
			}
			for b := range exitArcBands {
				lo, hi := b*(len(pts)-1)/exitArcBands, (b+1)*(len(pts)-1)/exitArcBands
				if hi > lo {
					tone := strength * (0.45 + 0.55*float32(b+1)/exitArcBands)
					pt.StrokePolyline(pts[lo:hi+1], width, m.ground.Mix(color, tone))
				}
			}
			if moving > 0.01 && m.lit > 0.99 {
				flowing = true
				sc.flow(pt, curve, a, m.ground, color, width, strength, moving, m.now)
			}
		}
	}
	// The ring spreads only while something flows: a map no bytes move across is at rest.
	if flowing && sc.youKnown {
		u := float32(m.now.UnixMilli()%exitPulsePeriod.Milliseconds()) / float32(exitPulsePeriod.Milliseconds())
		rad := 6 + 11*u
		pt.Border(disc(m.ox, m.oy, rad), m.ink.Alpha(0.32*(1-u)), 1, rad)
	}

	// What moves by itself asks for frames that only paint, no faster than it needs.
	switch {
	case m.gliding || m.sliding || weighing:
		pt.AnimationFrame()
	case flowing:
		pt.AnimationFrameRate(exitFlowRate)
	}
}

// paintMarks paints the top layer: a mark where arcs end, the names, and this device over
// everything that leaves it. Names keep clear of this device, the marks, each other and what is
// laid over the map.
func (sc *exitMapScene) paintMarks(pt *ui.Painter, r ui.Rect) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	m := sc.moment(pt, r, true)
	ink := m.ink
	you := pt.ShapeText(sc.youName, s.Of(s.FontSize(sc.nameSize+1), s.FontWeight(s.Bold)), 0)
	within := ui.Rect{X: r.X + 6, Y: r.Y + 6, W: r.W - 12, H: r.H - 12}
	sc.taken = sc.taken[:0]
	if sc.avoid != nil {
		for _, box := range sc.avoid() {
			if box.W > 0 && box.H > 0 {
				sc.taken = append(sc.taken, box)
			}
		}
	}
	sc.taken = append(sc.taken, disc(m.ox, m.oy, 9))
	for _, mark := range sc.marks {
		sc.taken = append(sc.taken, disc(mark.x, mark.y, mark.radius()+2))
	}
	youAt := seat(within, sc.taken, m.ox, m.oy, 10, you.Width, you.Height)
	sc.taken = append(sc.taken, youAt)

	for pass := range 2 {
		for _, mark := range sc.marks {
			if mark.lead != (pass == 0) {
				continue // the leading exit takes its seat first
			}
			rad := mark.radius()
			switch {
			case mark.unplaced:
				// A question, in a dashed ring large enough for its dashes to show.
				pt.Fill(disc(mark.x, mark.y, rad), m.ground, rad)
				pt.StrokeDashed(disc(mark.x, mark.y, rad), ink, rad, 1.2)
				q := pt.ShapeText("?", s.Of(s.FontSize(rad*1.5), s.FontWeight(s.Bold)), 0)
				pt.Text(q, mark.x-q.Width/2, mark.y-q.Height/2, ink)
			case mark.measured:
				pt.Fill(disc(mark.x, mark.y, rad), ink, rad)
			default:
				pt.Fill(disc(mark.x, mark.y, rad), m.ground, rad)
				pt.Border(disc(mark.x, mark.y, rad), ink, mark.ring(), rad)
			}
			if sc.compact && !mark.lead {
				continue
			}
			look := s.Of(s.FontSize(sc.nameSize), s.FontWeight(s.Medium))
			if mark.lead {
				look = s.Of(s.FontSize(sc.nameSize+1), s.FontWeight(s.Semibold))
			}
			name := pt.ShapeText(mark.name, look, 0)
			at := seat(within, sc.taken, mark.x, mark.y, rad+5, name.Width, name.Height)
			sc.taken = append(sc.taken, at)
			sc.caption(pt, at, m.ground)
			pt.Text(name, at.X, at.Y, ink)
		}
	}

	pt.Fill(disc(m.ox, m.oy, 6.5), m.ground, 6.5)
	if sc.youKnown {
		pt.Fill(disc(m.ox, m.oy, 4.5), ink, 4.5)
	} else {
		pt.StrokeDashed(disc(m.ox, m.oy, 5.5), ink, 5.5, 1.5)
	}
	sc.caption(pt, youAt, m.ground)
	pt.Text(you, youAt.X, youAt.Y, ink)

	if m.gliding || m.sliding {
		pt.AnimationFrame()
	}
}

// caption lays a patch of the ground under a name at, which keeps it readable over dots and arcs.
func (sc *exitMapScene) caption(pt *ui.Painter, at ui.Rect, ground s.Color) {
	pt.Fill(ui.Rect{X: at.X - 3, Y: at.Y - 1, W: at.W + 6, H: at.H + 2}, ground.Alpha(0.8), 4)
}

// flow draws data on the move: a dot travelling from this device to the exit with a tail behind
// it, and a ripple where it lands, as visible as amount says: they fade in as bytes start to
// move and out once they stopped.
func (sc *exitMapScene) flow(pt *ui.Painter, c arcCurve, a *exitArc, ground, color s.Color, arcWidth, strength, amount float32, now time.Time) {
	period := exitFlowPeriod.Milliseconds()
	t := float32(now.UnixMilli()%period)/float32(period) + a.phase
	t -= float32(math.Floor(float64(t)))
	eased := t * t * (3 - 2*t) // sets off and lands gently
	fade := amount * min(1, eased/0.08, (1-eased)/0.1)
	width := max(arcWidth, 1.6)

	const pieces, tail = 6, 0.13
	for k := range pieces {
		from, to := eased-tail*float32(pieces-k)/pieces, eased-tail*float32(pieces-k-1)/pieces
		if to <= 0 {
			continue
		}
		x0, y0 := c.at(max(from, 0))
		x1, y1 := c.at(to)
		q := float32(k+1) / pieces
		piece := append((*sc.points)[:0], [2]float32{x0, y0}, [2]float32{x1, y1})
		*sc.points = piece
		pt.StrokePolyline(piece, width*(0.55+0.45*q), ground.Mix(color, strength+(1-strength)*q*fade))
	}

	x, y := c.at(eased)
	rad := width/2 + 1.6
	pt.Fill(disc(x, y, rad+3), color.Alpha(0.2*fade), rad+3)
	pt.Fill(disc(x, y, rad), ground.Mix(color, 0.4+0.6*fade), rad)
	pt.Fill(disc(x, y, rad*0.42), s.RGBA(255, 255, 255, 0.9*fade), rad*0.42)

	if t > 0.82 {
		u := (t - 0.82) / 0.18
		rad := 5 + 9*u
		pt.Border(disc(c.x1, c.y1, rad), color.Alpha(0.5*amount*(1-u)), 1.2, rad)
	}
}

func (m exitMark) radius() float32 {
	switch {
	case m.unplaced:
		return 7
	case m.lead:
		return 5
	}
	return 4
}

func (m exitMark) ring() float32 {
	if m.lead {
		return 2
	}
	return 1.5
}

// arcCurve is a quadratic Bézier curve from (x0, y0) to (x1, y1) by the control point (cx, cy).
type arcCurve struct{ x0, y0, cx, cy, x1, y1 float32 }

// arcBetween bows a line between two points the way a flight path is drawn: to whichever side is
// up the screen, lifted the more the further it goes, and further still for each arc fanned out
// before it to the same end.
func arcBetween(x0, y0, x1, y1 float32, fan int) arcCurve {
	dx, dy := x1-x0, y1-y0
	nx, ny := dy, -dx // across the line, as long as it
	if ny > 0 {
		nx, ny = -nx, -ny
	}
	bow := 0.16 + 0.09*float32(fan)
	lift := 0.1 * float32(math.Hypot(float64(dx), float64(dy)))
	return arcCurve{x0, y0, (x0+x1)/2 + nx*bow, (y0+y1)/2 + ny*bow - lift, x1, y1}
}

func (c arcCurve) at(t float32) (float32, float32) {
	u := 1 - t
	return u*u*c.x0 + 2*u*t*c.cx + t*t*c.x1, u*u*c.y0 + 2*u*t*c.cy + t*t*c.y1
}

// trace appends the curve's first part, upto of the whole, to pts as points a line runs through.
func (c arcCurve) trace(pts [][2]float32, upto float32) [][2]float32 {
	n := int(float32(exitArcSteps)*min(upto, 1) + 0.5)
	for i := 0; i <= n; i++ {
		x, y := c.at(float32(i) / exitArcSteps)
		pts = append(pts, [2]float32{x, y})
	}
	return pts
}

// dashes calls draw for each dash of the line through pts, on DIPs drawn and off left out from
// its start, round its corners: a dash that turns one is drawn in two pieces.
func dashes(pts [][2]float32, on, off float32, draw func(from, to [2]float32)) {
	period := on + off
	along := float32(0) // how far along the line the piece being cut starts
	for i := 1; i < len(pts); i++ {
		p0, p1 := pts[i-1], pts[i]
		dx, dy := p1[0]-p0[0], p1[1]-p0[1]
		length := float32(math.Hypot(float64(dx), float64(dy)))
		point := func(d float32) [2]float32 { return [2]float32{p0[0] + dx*d/length, p0[1] + dy*d/length} }
		for d := float32(0); d < length; {
			phase := float32(math.Mod(float64(along+d), float64(period)))
			next := d + period - phase // where the next dash starts
			if phase < on {
				next = min(length, d+on-phase)
				if next-d > 0.01 {
					draw(point(d), point(next))
				}
			}
			if next <= d {
				break
			}
			d = next
		}
		along += length
	}
}

// disc is the box of a circle of radius rad about (x, y).
func disc(x, y, rad float32) ui.Rect {
	return ui.Rect{X: x - rad, Y: y - rad, W: 2 * rad, H: 2 * rad}
}

// seat finds room for a name w by h DIPs beside the mark at (x, y): to its right, left, below or
// above, then off its corners, on the first spot that is clear, or else the one that covers
// least of what is taken. Leaving the map costs more than covering something on it.
func seat(within ui.Rect, taken []ui.Rect, x, y, gap, w, h float32) ui.Rect {
	d := gap * 0.7
	spots := [...]ui.Rect{
		{X: x + gap, Y: y - h/2, W: w, H: h},
		{X: x - gap - w, Y: y - h/2, W: w, H: h},
		{X: x - w/2, Y: y + gap, W: w, H: h},
		{X: x - w/2, Y: y - gap - h, W: w, H: h},
		{X: x + d, Y: y - d - h, W: w, H: h},
		{X: x + d, Y: y + d, W: w, H: h},
		{X: x - d - w, Y: y - d - h, W: w, H: h},
		{X: x - d - w, Y: y + d, W: w, H: h},
	}
	best, least := spots[0], float32(math.MaxFloat32)
	for _, s := range spots {
		cost := 4 * (s.W*s.H - shared(s, within))
		for _, t := range taken {
			cost += shared(s, t)
		}
		if cost < least {
			best, least = s, cost
		}
		if cost < 0.5 {
			break
		}
	}
	return best
}

// shared is the area two boxes have in common.
func shared(a, b ui.Rect) float32 {
	return max(0, min(a.X+a.W, b.X+b.W)-max(a.X, b.X)) * max(0, min(a.Y+a.H, b.Y+b.H)-max(a.Y, b.Y))
}
