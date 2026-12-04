package geo

import "math"

//go:generate go run ./landgen -in ne_110m_land.geojson -out land_gen.go

// landCells is one degree of latitude of the land grid, nil beyond the poles. The grid knows the
// land from the sea to the nearest degree: enough for a dotted sketch of the continents, not a
// chart of their coasts.
type landCells struct{ bits *[6]uint64 }

func landRow(lat float64) landCells {
	if !(lat > -maxLat && lat < maxLat) {
		return landCells{}
	}
	return landCells{&landBits[int(maxLat-lat)]}
}

func (r landCells) at(lon float64) bool {
	if r.bits == nil {
		return false
	}
	col := int(math.Floor(lon+180)) % 360
	if col < 0 {
		col += 360
	}
	return r.bits[col>>6]>>(col&63)&1 != 0
}
