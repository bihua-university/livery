package geo

import "math"

// Point is a position on the globe in decimal degrees.
type Point struct{ Lat, Lon float64 }

// Viewport is the window of the world a map shows, drawn equirectangularly: longitude runs
// evenly from West to East across it and latitude from North down to South. West may fall
// below -180 or East rise above 180 when the window straddles the antimeridian.
type Viewport struct{ West, East, South, North float64 }

const (
	// The poles, beyond which there is no land to draw.
	maxLat = 90.0
	// Framed views keep clear of the polar ice, which is all an equirectangular map shows
	// there: Antarctica, south of frameSouth, is not drawn at all. A camera goes no further
	// south than cameraSouth: the two share a middle, where a window too tall for the globe
	// settles.
	frameNorth, frameSouth = 84.0, -60.0
	cameraSouth            = -66.0
	// The least a framed view shows, so that one city alone still reads as a region.
	minFrameLon, minFrameLat = 46.0, 26.0
	// The room a framed view leaves around its points, as a share of their extent on each side.
	frameMargin = 0.15
	// The closest a camera zooms in, in degrees of longitude across the window.
	minViewLon = 10.0
)

// Project maps a position to the unit square of the window, x growing east and y growing south.
// The longitude is taken a whole turn round where that brings it nearer the window's middle.
func (v Viewport) Project(lat, lon float64) (x, y float64) {
	lon = Nearest(lon, (v.West+v.East)/2)
	return (lon - v.West) / (v.East - v.West), (v.North - lat) / (v.North - v.South)
}

// wrapDegrees brings an angle into [-180, 180).
func wrapDegrees(d float64) float64 {
	d = math.Mod(d+180, 360)
	if d < 0 {
		d += 360
	}
	return d - 180
}

// Bounds returns the least window that shows every point with room around them, whatever the
// shape of the area that will draw it. Longitudes are laid out the short way round from the
// first point, so a view from East Asia reaches America across the Pacific. No points bound
// East Asia.
func Bounds(pts []Point) Viewport {
	west, east, south, north := 100.0, 140.0, 20.0, 42.0
	if len(pts) > 0 {
		origin := pts[0].Lon
		west, east, south, north = origin, origin, pts[0].Lat, pts[0].Lat
		for _, p := range pts[1:] {
			lon := Nearest(p.Lon, origin)
			west, east = math.Min(west, lon), math.Max(east, lon)
			south, north = math.Min(south, p.Lat), math.Max(north, p.Lat)
		}
	}
	midLon, midLat := (west+east)/2, (south+north)/2
	halfLon := math.Max((east-west)*(1+2*frameMargin), minFrameLon) / 2
	halfLat := math.Max((north-south)*(1+2*frameMargin), minFrameLat) / 2
	return Viewport{West: midLon - halfLon, East: midLon + halfLon, South: midLat - halfLat, North: midLat + halfLat}
}

// Shaped widens or heightens the window, about its middle, to suit an area aspect times as wide
// as it is tall, and keeps it off the polar ice while it fits between the caps. A window that
// must be taller than the globe to keep the land true to shape reaches past the poles, where
// nothing is drawn, rather than stretch the land to fill the area.
func (v Viewport) Shaped(aspect float64) Viewport {
	if aspect <= 0 || math.IsNaN(aspect) || math.IsInf(aspect, 0) {
		aspect = 1.6
	}
	midLon, midLat := (v.West+v.East)/2, (v.South+v.North)/2
	lonSpan, latSpan := v.East-v.West, v.North-v.South

	// A degree of longitude is shorter than one of latitude away from the equator: add to
	// whichever span falls short, so that the window is true to shape at its middle.
	shrink := math.Cos(midLat * math.Pi / 180)
	if lonSpan*shrink < latSpan*aspect {
		lonSpan = latSpan * aspect / shrink
	} else {
		latSpan = lonSpan * shrink / aspect
	}
	midLat = between(midLat, latSpan, frameSouth, frameNorth)
	return Viewport{West: midLon - lonSpan/2, East: midLon + lonSpan/2, South: midLat - latSpan/2, North: midLat + latSpan/2}
}

// between moves the middle of a span of latitude so that the span stays within south and north,
// or onto their middle when it is too tall to.
func between(mid, span, south, north float64) float64 {
	if span >= north-south {
		return (south + north) / 2
	}
	return math.Max(south+span/2, math.Min(north-span/2, mid))
}

// Nearest returns the longitude moved by whole turns to within half a turn of around, so that
// something sliding between the two takes the short way.
func Nearest(lon, around float64) float64 {
	return around + wrapDegrees(lon-around)
}

// Camera is how far the user has moved a map away from its framed window. The zero Camera shows
// the frame itself.
type Camera struct {
	Zoom       float64 // magnification of the frame; zero stands for 1
	DLon, DLat float64 // how far the window's middle has moved, in degrees
}

// IsZero reports whether the camera shows the frame untouched.
func (c Camera) IsZero() bool { return c.Scale() == 1 && c.DLon == 0 && c.DLat == 0 }

// Scale is how many times the camera magnifies the frame: 1 for the zero camera.
func (c Camera) Scale() float64 {
	if c.Zoom <= 0 {
		return 1
	}
	return c.Zoom
}

// Apply returns the window the camera shows of frame.
func (c Camera) Apply(frame Viewport) Viewport {
	if c.IsZero() {
		return frame
	}
	z := c.Scale()
	midLon, midLat := (frame.West+frame.East)/2+c.DLon, (frame.South+frame.North)/2+c.DLat
	halfLon, halfLat := (frame.East-frame.West)/z/2, (frame.North-frame.South)/z/2
	return Viewport{West: midLon - halfLon, East: midLon + halfLon, South: midLat - halfLat, North: midLat + halfLat}
}

// Pan drags the map by dx and dy window sizes: a positive dx moves the land to the right, showing
// what lay to the west, and a positive dy moves it down, showing what lay to the north.
func (c *Camera) Pan(frame Viewport, dx, dy float64) {
	v := c.Apply(frame)
	c.DLon -= dx * (v.East - v.West)
	c.DLat += dy * (v.North - v.South)
	c.clamp(frame)
}

// ZoomAt magnifies the map by factor about the point (x, y) of the window's unit square, which
// keeps showing the same place.
func (c *Camera) ZoomAt(frame Viewport, x, y, factor float64) {
	if factor <= 0 || math.IsNaN(factor) {
		return
	}
	before := c.Apply(frame)
	lon := before.West + x*(before.East-before.West)
	lat := before.North - y*(before.North-before.South)

	lonSpan, latSpan := frame.East-frame.West, frame.North-frame.South
	// From the whole world, or the frame where that already shows more, down to a few cities
	// across.
	widest := math.Min(1, math.Max(lonSpan/360, latSpan/(2*maxLat)))
	closest := math.Max(widest, lonSpan/minViewLon)
	c.Zoom = math.Max(widest, math.Min(c.Scale()*factor, closest))

	after := c.Apply(frame)
	c.DLon += lon - (after.West + x*(after.East-after.West))
	c.DLat += lat - (after.North - y*(after.North-after.South))
	c.clamp(frame)
}

// clamp keeps the window off the poles, or where the frame put it when it is taller than the
// globe.
func (c *Camera) clamp(frame Viewport) {
	v := c.Apply(frame)
	mid := (v.North + v.South) / 2
	c.DLat += between(mid, v.North-v.South, cameraSouth, maxLat) - mid
	c.DLon = wrapDegrees(c.DLon)
}

// LandDots calls dot for every point of a lattice that falls on land inside the window, drawn w
// by h pixels, with x and y measured from its top-left corner. The lattice is fixed to the globe,
// so its dots move with the land as the window pans, and it is at least pitch pixels apart and
// less than twice that: zooming in spreads the dots until a finer lattice, which keeps every dot
// of the coarser one, fits between them. Antarctica is left out: a band of ice along the bottom
// of a map helps place nothing.
func (v Viewport) LandDots(w, h, pitch float64, dot func(x, y float64)) {
	lonSpan, latSpan := v.East-v.West, v.North-v.South
	if w <= 0 || h <= 0 || pitch <= 0 || lonSpan <= 0 || latSpan <= 0 {
		return
	}
	pxPerLat, pxPerLon := h/latSpan, w/lonSpan
	// The lattice's step in latitude: a power of two degrees.
	latStep := math.Pow(2, math.Ceil(math.Log2(pitch/pxPerLat)))
	// And in longitude, as far apart on screen.
	lonStep := latStep * pxPerLat / pxPerLon

	firstRow := int(math.Floor(math.Min(v.North, maxLat) / latStep))
	firstCol := int(math.Ceil(v.West / lonStep))
	for i := firstRow; ; i-- {
		lat := float64(i) * latStep
		if lat < v.South || lat < frameSouth {
			break
		}
		if lat >= maxLat {
			continue
		}
		y := (v.North - lat) * pxPerLat
		row := landRow(lat)
		for j := firstCol; ; j++ {
			lon := float64(j) * lonStep
			if lon > v.East {
				break
			}
			if row.at(lon) {
				dot((lon-v.West)*pxPerLon, y)
			}
		}
	}
}
