// Package geo places proxy nodes on a map of the world: it infers where a node exits from the
// way providers name it, knows the land from the sea to the nearest degree, and frames the
// window of the globe a map draws.
package geo

import "strings"

// Place is somewhere the exit map can draw: a city, or a country drawn at its hub city.
type Place struct {
	Country  string // ISO 3166-1 alpha-2 code
	ZH, EN   string // what it is called in each UI language
	Lat, Lon float64
}

// Label returns the place's name in English or in Chinese.
func (p Place) Label(en bool) string {
	if en {
		return p.EN
	}
	return p.ZH
}

// Point returns where the place is drawn.
func (p Place) Point() Point { return Point{Lat: p.Lat, Lon: p.Lon} }

// CountryName is the name of the country whose ISO code is code, in English or in Chinese; the
// code itself for a country the gazetteer does not know.
func CountryName(code string, en bool) string {
	if p, ok := gazetteer().countries[strings.ToUpper(code)]; ok {
		return p.Label(en)
	}
	return code
}

// FromTrace places the caller of a Cloudflare /cdn-cgi/trace request from its answer: loc is the
// caller's country and colo the airport code of the data centre that answered, which names the
// caller's city when it lies in that country. A data centre across a border, as Hong Kong's
// answering a caller in Vietnam, says nothing about the city, and the country stands alone.
func FromTrace(loc, colo string) (Place, bool) {
	a := gazetteer()
	country, ok := a.countries[strings.ToUpper(strings.TrimSpace(loc))]
	if !ok {
		return Place{}, false
	}
	if city, ok := a.airports[strings.ToUpper(strings.TrimSpace(colo))]; ok && city.Country == country.Country {
		return city, true
	}
	return country, true
}
