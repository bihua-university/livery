package geo

import (
	"math"
	"testing"
)

var (
	beijing    = Point{Lat: 39.90, Lon: 116.40}
	tokyo      = Point{Lat: 35.68, Lon: 139.69}
	losAngeles = Point{Lat: 34.05, Lon: -118.24}
	london     = Point{Lat: 51.51, Lon: -0.13}
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// frame is the window a canvas of the given aspect draws around the points.
func frame(pts []Point, aspect float64) Viewport { return Bounds(pts).Shaped(aspect) }

// unproject is Project the other way round, its longitude within ±180.
func (v Viewport) unproject(x, y float64) (lat, lon float64) {
	return v.North - y*(v.North-v.South), wrapDegrees(v.West + x*(v.East-v.West))
}

// isLand reports whether a position is on land, to the nearest degree.
func isLand(lat, lon float64) bool { return landRow(lat).at(lon) }

func TestViewportProjectsItsMiddleAndCorner(t *testing.T) {
	v := Viewport{West: 90, East: 150, South: 10, North: 50}
	x, y := v.Project(30, 120)
	if !near(x, 0.5, 1e-9) || !near(y, 0.5, 1e-9) {
		t.Fatalf("center projects to %.3f, %.3f", x, y)
	}
	if x, y := v.Project(50, 90); !near(x, 0, 1e-9) || !near(y, 0, 1e-9) {
		t.Fatalf("north-west corner projects to %.3f, %.3f, want the origin", x, y)
	}
}

func TestViewportProjectTakesTheNearestCopyOfALongitude(t *testing.T) {
	// A view over the Pacific runs past 180°E: Los Angeles lies east of Tokyo in it.
	v := Viewport{West: 120, East: 260, South: 0, North: 60}
	xTokyo, _ := v.Project(tokyo.Lat, tokyo.Lon)
	xLA, _ := v.Project(losAngeles.Lat, losAngeles.Lon)
	if !(xTokyo > 0 && xTokyo < xLA && xLA < 1) {
		t.Fatalf("Tokyo x=%.3f, Los Angeles x=%.3f, want both in view and in that order", xTokyo, xLA)
	}
}

func TestFrameShowsEveryPointWithRoomAround(t *testing.T) {
	pts := []Point{beijing, tokyo, london}
	const aspect = 1.6
	v := frame(pts, aspect)
	for _, p := range pts {
		x, y := v.Project(p.Lat, p.Lon)
		if x < 0.05 || x > 0.95 || y < 0.05 || y > 0.95 {
			t.Errorf("point %+v projects to %.3f, %.3f, too close to the edge", p, x, y)
		}
	}
	// The window is true to shape at the latitude its points sit around.
	midLat := (tokyo.Lat + london.Lat) / 2
	got := (v.East - v.West) * math.Cos(midLat*math.Pi/180) / (v.North - v.South)
	if !near(got, aspect, 0.02) {
		t.Fatalf("frame has aspect %.3f, want %.3f", got, aspect)
	}
}

func TestFrameGoesTheShortWayAroundFromTheFirstPoint(t *testing.T) {
	v := frame([]Point{tokyo, losAngeles}, 2)
	if span := v.East - v.West; span > 200 {
		t.Fatalf("frame spans %.0f° of longitude, want the Pacific crossing", span)
	}
	xTokyo, _ := v.Project(tokyo.Lat, tokyo.Lon)
	xLA, _ := v.Project(losAngeles.Lat, losAngeles.Lon)
	if !(xTokyo < xLA) {
		t.Fatalf("Tokyo x=%.3f should be west of Los Angeles x=%.3f", xTokyo, xLA)
	}
}

func TestFrameOfOnePointOrNoneIsARegion(t *testing.T) {
	v := frame([]Point{beijing}, 1.5)
	if span := v.East - v.West; span < 40 || span > 140 {
		t.Fatalf("one point frames %.0f° of longitude", span)
	}
	x, y := v.Project(beijing.Lat, beijing.Lon)
	if !near(x, 0.5, 0.05) || !near(y, 0.5, 0.15) {
		t.Fatalf("the single point projects to %.3f, %.3f, want about the middle", x, y)
	}
	if v := frame(nil, 1.5); !(v.East > v.West && v.North > v.South) {
		t.Fatalf("empty frame is degenerate: %+v", v)
	}
}

func TestFrameTooTallForTheGlobeStaysTrueToShape(t *testing.T) {
	// Reykjavik and Auckland in a tall, narrow area: no window between the poles has that shape.
	reykjavik, auckland := Point{Lat: 64.15, Lon: -21.94}, Point{Lat: -36.85, Lon: 174.76}
	v := frame([]Point{reykjavik, auckland}, 0.6)
	midLat := (reykjavik.Lat + auckland.Lat) / 2
	if got := (v.East - v.West) * math.Cos(midLat*math.Pi/180) / (v.North - v.South); !near(got, 0.6, 0.01) {
		t.Fatalf("frame has aspect %.3f, want 0.6: the land must not be stretched to fill the area", got)
	}
	// It reaches past both poles, where nothing is drawn, with the inhabited world in its middle.
	if v.North <= 90 || v.South >= -90 {
		t.Fatalf("frame %+v should leave empty room past both poles", v)
	}
	if mid := (v.North + v.South) / 2; mid < 0 || mid > 12 {
		t.Fatalf("frame is centered on %.1f°, want between the ice caps", mid)
	}
	for _, p := range []Point{reykjavik, auckland} {
		if x, y := v.Project(p.Lat, p.Lon); x < 0.05 || x > 0.95 || y < 0.05 || y > 0.95 {
			t.Errorf("point %+v projects to %.3f, %.3f, too close to the edge", p, x, y)
		}
	}
}

func TestCameraOverAFrameTallerThanTheGlobeDoesNotJump(t *testing.T) {
	frame := frame([]Point{{Lat: 64.15, Lon: -21.94}, {Lat: -36.85, Lon: 174.76}}, 0.6)
	var cam Camera
	// Zooming by nothing, or out when the whole world already shows, leaves the view alone.
	cam.ZoomAt(frame, 0.5, 0.5, 1)
	if got := cam.Apply(frame); !near(got.North, frame.North, 1e-6) || !near(got.West, frame.West, 1e-6) {
		t.Fatalf("a zoom by 1 moved the view from %+v to %+v", frame, got)
	}
	cam.ZoomAt(frame, 0.5, 0.5, 0.5)
	if got := cam.Apply(frame); !near(got.North, frame.North, 1e-6) || !near(got.East, frame.East, 1e-6) {
		t.Fatalf("zooming out of the whole world moved the view from %+v to %+v", frame, got)
	}
}

func TestCameraZoomKeepsThePlaceUnderThePointer(t *testing.T) {
	frame := frame([]Point{beijing, tokyo, london}, 1.6)
	var cam Camera
	const fx, fy = 0.7, 0.3
	lat0, lon0 := cam.Apply(frame).unproject(fx, fy)

	cam.ZoomAt(frame, fx, fy, 2)
	zoomed := cam.Apply(frame)
	if got, want := zoomed.East-zoomed.West, (frame.East-frame.West)/2; !near(got, want, 1e-6) {
		t.Fatalf("zooming by 2 shows %.2f° of longitude, want %.2f°", got, want)
	}
	x, y := zoomed.Project(lat0, lon0)
	if !near(x, fx, 1e-6) || !near(y, fy, 1e-6) {
		t.Fatalf("the place under the pointer moved to %.4f, %.4f", x, y)
	}
}

func TestCameraPanMovesTheViewWithThePointer(t *testing.T) {
	frame := Viewport{West: 90, East: 150, South: 10, North: 50}
	var cam Camera
	// Dragging the map a quarter of its width to the right shows what was west of it.
	cam.Pan(frame, 0.25, 0)
	v := cam.Apply(frame)
	if !near(v.West, 75, 1e-9) || !near(v.East, 135, 1e-9) {
		t.Fatalf("panned view is %.1f..%.1f, want 75..135", v.West, v.East)
	}
	// Dragging it down shows what was north of it.
	cam.Pan(frame, 0, 0.5)
	v = cam.Apply(frame)
	if !near(v.South, 30, 1e-9) || !near(v.North, 70, 1e-9) {
		t.Fatalf("panned view is %.1f..%.1f north, want 30..70", v.South, v.North)
	}
}

func TestCameraStaysWithinTheWorld(t *testing.T) {
	frame := Viewport{West: 90, East: 150, South: 10, North: 50}
	var cam Camera
	cam.Pan(frame, 0, 40)
	if v := cam.Apply(frame); v.North > 90+1e-9 {
		t.Fatalf("panned past the north pole: %+v", v)
	}

	cam = Camera{}
	cam.ZoomAt(frame, 0.5, 0.5, 1e-6)
	if v := cam.Apply(frame); v.North-v.South > 180+1e-9 || v.East-v.West > 360+1e-9 {
		t.Fatalf("zoomed out past the whole world: %+v", v)
	}

	cam = Camera{}
	cam.ZoomAt(frame, 0.5, 0.5, 1e6)
	if v := cam.Apply(frame); v.East-v.West < 5 {
		t.Fatalf("zoomed in to %.3f° of longitude", v.East-v.West)
	}
}

func TestLandKnowsContinentsFromOceans(t *testing.T) {
	land := map[string]Point{
		"Beijing":       beijing,
		"Denver":        {Lat: 39.74, Lon: -104.99},
		"Berlin":        {Lat: 52.52, Lon: 13.40},
		"Brasilia":      {Lat: -15.79, Lon: -47.88},
		"Alice Springs": {Lat: -23.70, Lon: 133.88},
		"Sahara":        {Lat: 23, Lon: 12},
		"Siberia":       {Lat: 62, Lon: 100},
		"Antarctica":    {Lat: -82, Lon: 40},
	}
	for name, p := range land {
		if !isLand(p.Lat, p.Lon) {
			t.Errorf("%s (%.1f, %.1f) should be land", name, p.Lat, p.Lon)
		}
	}
	sea := map[string]Point{
		"mid Pacific":    {Lat: 0, Lon: -150},
		"mid Atlantic":   {Lat: 30, Lon: -40},
		"Indian Ocean":   {Lat: -30, Lon: 80},
		"Southern Ocean": {Lat: -55, Lon: -120},
		"Arctic Ocean":   {Lat: 88, Lon: 0},
	}
	for name, p := range sea {
		if isLand(p.Lat, p.Lon) {
			t.Errorf("%s (%.1f, %.1f) should be sea", name, p.Lat, p.Lon)
		}
	}
}

func TestLandWrapsLongitudeAndRejectsBadLatitude(t *testing.T) {
	if !isLand(beijing.Lat, beijing.Lon+360) || !isLand(beijing.Lat, beijing.Lon-360) {
		t.Fatal("a longitude a turn away should be the same place")
	}
	if isLand(91, 0) || isLand(-91, 0) || isLand(math.NaN(), 0) {
		t.Fatal("no land beyond the poles")
	}
}

func TestLandCoversAboutAThirdOfTheGrid(t *testing.T) {
	n := 0
	for lat := -89.5; lat < 90; lat++ {
		for lon := -179.5; lon < 180; lon++ {
			if isLand(lat, lon) {
				n++
			}
		}
	}
	if share := float64(n) / 64800; share < 0.27 || share > 0.40 {
		t.Fatalf("land covers %.1f%% of the grid", share*100)
	}
}

func TestLandDotsFollowGeographyNotTheWindow(t *testing.T) {
	sahara := Viewport{West: 0, East: 20, South: 16, North: 28}
	var dots [][2]float64
	sahara.LandDots(400, 240, 8, func(x, y float64) { dots = append(dots, [2]float64{x, y}) })
	if len(dots) < 800 {
		t.Fatalf("only %d dots over the Sahara, want a full lattice of about 960", len(dots))
	}
	for _, d := range dots {
		if d[0] < 0 || d[0] > 400 || d[1] < 0 || d[1] > 240 {
			t.Fatalf("dot %.1f, %.1f lies outside the 400×240 window", d[0], d[1])
		}
	}

	// Panning the window moves every dot with the ground beneath it.
	shifted := Viewport{West: 1.3, East: 21.3, South: 16.7, North: 28.7}
	at := map[[2]int64]bool{}
	for _, d := range dots {
		lat, lon := sahara.unproject(d[0]/400, d[1]/240)
		at[[2]int64{int64(math.Round(lat * 1e6)), int64(math.Round(lon * 1e6))}] = true
	}
	matched, total := 0, 0
	shifted.LandDots(400, 240, 8, func(x, y float64) {
		lat, lon := shifted.unproject(x/400, y/240)
		if lat < sahara.South || lat > sahara.North || lon < sahara.West || lon > sahara.East {
			return
		}
		total++
		if at[[2]int64{int64(math.Round(lat * 1e6)), int64(math.Round(lon * 1e6))}] {
			matched++
		}
	})
	if total == 0 || matched != total {
		t.Fatalf("%d of %d dots in the overlap stayed on their place after panning", matched, total)
	}

	var sea int
	Viewport{West: -160, East: -140, South: -6, North: 6}.LandDots(400, 240, 8, func(x, y float64) { sea++ })
	if sea != 0 {
		t.Fatalf("%d dots over the open Pacific", sea)
	}

	// Antarctica is land, but a band of ice along the bottom of the map places nothing.
	var ice int
	Viewport{West: 0, East: 60, South: -88, North: -62}.LandDots(400, 240, 8, func(x, y float64) { ice++ })
	if ice != 0 {
		t.Fatalf("%d dots over Antarctica, which the map leaves out", ice)
	}
}

func TestLandDotsKeepTheirSpacingOnScreen(t *testing.T) {
	// However far the map is zoomed, neighbours stay between one and two pitches apart.
	for _, span := range []float64{12, 20, 47, 90, 200} {
		v := Viewport{West: 10 - span/2, East: 10 + span/2, South: 22 - span*0.3, North: 22 + span*0.3}
		var xs []float64
		row := math.NaN()
		v.LandDots(600, 360, 7, func(x, y float64) {
			if math.IsNaN(row) {
				row = y
			}
			if y == row {
				xs = append(xs, x)
			}
		})
		if len(xs) < 2 {
			t.Fatalf("span %.0f°: too few dots in a row to measure", span)
		}
		gap := math.Inf(1)
		for i := 1; i < len(xs); i++ {
			gap = math.Min(gap, xs[i]-xs[i-1])
		}
		if gap < 7-1e-6 || gap >= 14 {
			t.Errorf("span %.0f°: dots are %.2f px apart, want 7 to 14", span, gap)
		}
	}
}

func TestShapingOnlyAddsToTheBounds(t *testing.T) {
	pts := []Point{beijing, tokyo, london}
	bounds := Bounds(pts)
	for _, aspect := range []float64{0.6, 1, 1.6, 3} {
		shaped := bounds.Shaped(aspect)
		// Shaping only ever adds to what the bounds show, around the same meridian.
		if shaped.East-shaped.West < bounds.East-bounds.West-1e-9 || shaped.North-shaped.South < bounds.North-bounds.South-1e-9 {
			t.Fatalf("aspect %.1f: shaped window %+v shows less than its bounds %+v", aspect, shaped, bounds)
		}
		if !near((shaped.West+shaped.East)/2, (bounds.West+bounds.East)/2, 1e-9) {
			t.Fatalf("aspect %.1f: shaping moved the window sideways", aspect)
		}
	}
}
