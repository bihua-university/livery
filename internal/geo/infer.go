package geo

import (
	"strings"
	"sync"
	"unicode/utf8"
)

// How much a name found in a node's name says about where the node exits: the lower, the more.
const (
	rankCity     = iota // a city, or a country that is one
	rankCountry         // a country, drawn at its hub city
	rankRelay           // the far end of a relay line named by one character an end
	rankMainland = 3    // added for places in mainland China, where relay lines enter
)

// atlas indexes the gazetteer for Infer and FromTrace.
type atlas struct {
	countries map[string]Place // by ISO code, each at its hub city
	airports  map[string]Place // by IATA code

	entries []entry
	nations map[string]int      // entry of each country, by ISO code
	relays  map[rune]int        // entry of each relay exit, by its character
	han     []hanName           // names matched anywhere in a node's name
	words   map[string][]phrase // Latin names, by their first word
	joined  map[string]int      // Latin names of several words, written as one
	codes   map[string]int      // code words, in capitals
}

type entry struct {
	place Place
	rank  int
}

type hanName struct {
	text  string
	entry int
}

// nowhere is the entry of a false friend: a phrase that is no place, and hides the names in it.
const nowhere = -1

type phrase struct {
	words []string
	entry int
}

var (
	indexMu sync.Mutex
	index   *atlas
)

// gazetteer returns the index of the tables in gazetteer.go, built when first needed and kept
// until Forget.
func gazetteer() *atlas {
	indexMu.Lock()
	defer indexMu.Unlock()
	if index == nil {
		index = buildAtlas()
	}
	return index
}

// Forget drops the index Infer and FromTrace look names up in, some tens of kilobytes that
// nothing needs while no map shows; the next lookup builds it again in a fraction of a
// millisecond. Callers keep what they inferred: places hold nothing of the index.
func Forget() {
	indexMu.Lock()
	index = nil
	indexMu.Unlock()
}

func buildAtlas() *atlas {
	a := &atlas{
		countries: make(map[string]Place, len(countryRows)),
		airports:  make(map[string]Place, len(cityRows)),
		nations:   make(map[string]int, len(countryRows)),
		relays:    make(map[rune]int, len(relayExits)),
		words:     make(map[string][]phrase),
		joined:    make(map[string]int),
		codes:     make(map[string]int),
	}
	cities := make(map[string]cityRow, len(cityRows))
	for _, c := range cityRows {
		if _, dup := cities[c.en]; dup {
			panic("geo: duplicate city " + c.en)
		}
		cities[c.en] = c
	}
	for _, r := range countryRows {
		hub, ok := cities[r.hub]
		if !ok || hub.country != r.code {
			panic("geo: " + r.code + " has no hub city " + r.hub)
		}
		if _, dup := a.countries[r.code]; dup {
			panic("geo: duplicate country " + r.code)
		}
		p := Place{Country: r.code, ZH: r.zh, EN: r.en, Lat: hub.lat, Lon: hub.lon}
		a.countries[r.code] = p
		rank := rankCountry
		if hub.en == r.en {
			rank = rankCity
		}
		id := a.add(p, rank)
		a.nations[r.code] = id
		a.name(id, r.zh, r.en, r.names, r.codes)
	}
	for _, c := range cityRows {
		country, ok := a.countries[c.country]
		if !ok {
			panic("geo: " + c.en + " is in unknown country " + c.country)
		}
		p := Place{Country: c.country, ZH: c.zh, EN: c.en, Lat: c.lat, Lon: c.lon}
		for _, code := range strings.Fields(c.airports) {
			if _, dup := a.airports[code]; dup {
				panic("geo: duplicate airport " + code)
			}
			a.airports[code] = p
		}
		if c.en == country.EN {
			continue
		}
		a.name(a.add(p, rankCity), c.zh, c.en, c.names, c.codes)
	}
	for char, code := range relayExits {
		p, ok := a.countries[code]
		if !ok {
			panic("geo: relay exit in unknown country " + code)
		}
		a.relays[char] = a.add(p, rankRelay)
	}
	for _, f := range falseFriends {
		a.han = append(a.han, hanName{text: f, entry: nowhere})
	}
	return a
}

func (a *atlas) add(p Place, rank int) int {
	if p.Country == "CN" {
		rank += rankMainland
	}
	a.entries = append(a.entries, entry{place: p, rank: rank})
	return len(a.entries) - 1
}

// name indexes what an entry is called: its display names, further names separated by |, and
// space-separated code words.
func (a *atlas) name(id int, zh, en, names, codes string) {
	all := append([]string{zh, en}, strings.Split(names, "|")...)
	for _, n := range all {
		n = fold(n)
		if n == "" {
			continue
		}
		if !isASCII(n) {
			a.han = append(a.han, hanName{text: n, entry: id})
			continue
		}
		var words []string
		for _, w := range latinWords(n) {
			words = append(words, w.text)
		}
		if len(words) == 0 {
			continue
		}
		a.words[words[0]] = append(a.words[words[0]], phrase{words: words, entry: id})
		if len(words) > 1 {
			a.joined[strings.Join(words, "")] = id
		}
	}
	for _, code := range strings.Fields(codes) {
		a.codes[code] = id
	}
}

// hit is a name found in a node's name, at bytes start to end of it.
type hit struct {
	start, end int
	entry      int
	relayed    bool // the line is only relayed through it
}

// rank is how much the hit says about where the node exits: the lower, the more.
func (a *atlas) rank(h hit) int {
	r := a.entries[h.entry].rank
	if h.relayed {
		r += rankMainland
	}
	return r
}

// Infer guesses where a proxy node exits from its name, as providers write them: "🇭🇰 香港 03
// IPLC", "JP-Tokyo-02", "美国 圣何塞", "us-west-2". It reports false when the name says nothing
// of a place, as "Relay-7 专线" or a subscription's "剩余流量：100 GB".
//
// A flag names its country. Chinese names match anywhere in the name; Latin names and codes
// match whole words, codes only in capitals unless the whole name is in small letters. A name
// inside a longer one does not count, so 印度尼西亚 is not 印度. A city says more than a country,
// and either more than a place the line only passes through: one marked as a relay (香港中转),
// or mainland China, where a line such as "上海-东京" enters. Among equals the first in the name
// wins. A flag settles the country when the name mentions several, unless it is China's, which
// some providers put on nodes in Taiwan and Hong Kong.
func Infer(name string) (Place, bool) {
	s := fold(name)
	if s == "" {
		return Place{}, false
	}
	a := gazetteer()
	hits := a.flags(s, nil)
	// hits begins with the flags, in the order they come.
	flagged := ""
	for _, h := range hits {
		if c := a.entries[h.entry].place.Country; c != "CN" {
			flagged = c
			break
		}
	}
	hits = a.hanNames(s, hits)
	hits = a.latinNames(s, hits)

	best := -1
	for i, h := range hits {
		if h.entry == nowhere || inside(hits, i) {
			continue
		}
		if flagged != "" && a.entries[h.entry].place.Country != flagged {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		if r, br := a.rank(h), a.rank(hits[best]); r < br || r == br && h.start < hits[best].start {
			best = i
		}
	}
	if best < 0 {
		return Place{}, false
	}
	return a.entries[hits[best].entry].place, true
}

// inside reports whether hit i lies within a longer hit.
func inside(hits []hit, i int) bool {
	h := hits[i]
	for j, o := range hits {
		if j != i && o.start <= h.start && h.end <= o.end && o.end-o.start > h.end-h.start {
			return true
		}
	}
	return false
}

const flagA, flagZ = rune(0x1F1E6), rune(0x1F1FF) // regional indicator symbols A and Z

// TrimFlag returns name without the flag emoji it begins with, a pair of regional indicators,
// and the spaces after it: for a badge to show the flag instead, since not every desktop draws
// such a pair as a flag (Windows writes its two letters). A name that is nothing else stays.
func TrimFlag(name string) string {
	r1, n1 := utf8.DecodeRuneInString(name)
	r2, n2 := utf8.DecodeRuneInString(name[n1:])
	if r1 < flagA || r1 > flagZ || r2 < flagA || r2 > flagZ {
		return name
	}
	if rest := strings.TrimLeft(name[n1+n2:], " "); rest != "" {
		return rest
	}
	return name
}

// flags finds flag emoji, each a pair of regional indicators spelling an ISO code.
func (a *atlas) flags(s string, hits []hit) []hit {
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r >= flagA && r <= flagZ {
			if r2, n2 := utf8.DecodeRuneInString(s[i+n:]); r2 >= flagA && r2 <= flagZ {
				code := string([]byte{byte('A' + r - flagA), byte('A' + r2 - flagA)})
				if id, ok := a.nations[code]; ok {
					hits = append(hits, hit{start: i, end: i + n + n2, entry: id})
				}
				i += n + n2
				continue
			}
		}
		i += n
	}
	return hits
}

// hanNames finds the names written in Chinese, and relay lines named by a character an end.
func (a *atlas) hanNames(s string, hits []hit) []hit {
	if isASCII(s) {
		return hits
	}
	for _, n := range a.han {
		for from := 0; ; {
			i := strings.Index(s[from:], n.text)
			if i < 0 {
				break
			}
			end := from + i + len(n.text)
			relayed := false
			for _, mark := range relayMarks {
				relayed = relayed || strings.HasPrefix(s[end:], mark)
			}
			hits = append(hits, hit{start: from + i, end: end, entry: n.entry, relayed: relayed})
			from = end
		}
	}
	prev, prevAt := rune(0), 0
	for i, r := range s {
		if id, ok := a.relays[r]; ok && prev != 0 && strings.ContainsRune(relayEntries, prev) {
			hits = append(hits, hit{start: prevAt, end: i + utf8.RuneLen(r), entry: id})
		}
		prev, prevAt = r, i
	}
	return hits
}

// latinNames finds the names and codes written in Latin letters.
func (a *atlas) latinNames(s string, hits []hit) []hit {
	words := latinWords(s)
	if len(words) == 0 {
		return hits
	}
	small := !strings.ContainsFunc(s, func(r rune) bool { return r >= 'A' && r <= 'Z' })
	for i, w := range words {
		for _, ph := range a.words[w.text] {
			if end, ok := phraseAt(s, words[i:], ph.words); ok {
				hits = append(hits, hit{start: w.start, end: end, entry: ph.entry})
			}
		}
		if id, ok := a.joined[w.text]; ok {
			hits = append(hits, hit{start: w.start, end: w.end, entry: id})
		}
		id, ok := a.codes[strings.ToUpper(w.text)]
		if !ok || !(w.capitals || small && !lowerCaseWords[w.text]) {
			continue
		}
		switch w.text {
		case "gb": // "100 GB" is an amount of traffic
			if before := strings.TrimRight(s[:w.start], " "); before != "" && isDigit(before[len(before)-1]) {
				continue
			}
		case "cn": // CN2 is a network, wherever it leads
			if w.end < len(s) && s[w.end] == '2' {
				continue
			}
		}
		hits = append(hits, hit{start: w.start, end: w.end, entry: id})
	}
	return hits
}

// phraseAt reports whether words begins with the words of a name, written one after another
// with at most a separator or two between them, and where the last of them ends.
func phraseAt(s string, words []word, name []string) (end int, ok bool) {
	if len(name) > len(words) {
		return 0, false
	}
	for i, n := range name {
		if words[i].text != n {
			return 0, false
		}
		if i > 0 {
			gap := s[words[i-1].end:words[i].start]
			if len(gap) > 2 || strings.ContainsAny(gap, "0123456789") {
				return 0, false
			}
		}
	}
	return words[len(name)-1].end, true
}

// word is a run of Latin letters in a name, in small letters, at bytes start to end of it.
type word struct {
	text       string
	start, end int
	capitals   bool // written all in capitals
}

func latinWords(s string) []word {
	var words []word
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		text := s[start:end]
		words = append(words, word{text: strings.ToLower(text), start: start, end: end, capitals: text == strings.ToUpper(text)})
		start = -1
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
	}
	flush(len(s))
	return words
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// accents maps the accented Latin letters place names are written with to plain ones.
var accents = func() map[rune]rune {
	m := make(map[rune]rune)
	for plain, accented := range map[rune]string{
		'a': "àáâãäå", 'A': "ÀÁÂÃÄÅ",
		'c': "ç", 'C': "Ç",
		'e': "èéêë", 'E': "ÈÉÊË",
		'i': "ìíîïı", 'I': "ÌÍÎÏİ",
		'n': "ñ", 'N': "Ñ",
		'o': "òóôõöø", 'O': "ÒÓÔÕÖØ",
		'u': "ùúûü", 'U': "ÙÚÛÜ",
		'y': "ýÿ", 'Y': "Ý",
	} {
		for _, r := range accented {
			m[r] = plain
		}
	}
	return m
}()

// fold rewrites a name so that spellings of one thing compare equal: full-width letters and
// digits become ASCII, accented letters lose their accents, and characters that take no room,
// which some providers scatter through names, are dropped.
func fold(s string) string {
	if isASCII(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 0xFF01 && r <= 0xFF5E: // full-width forms of ASCII
			r -= 0xFEE0
		case r == 0x3000: // ideographic space
			r = ' '
		case r == 0x00AD, r == 0x200B, r == 0x2060, r == 0xFEFF: // invisible
			continue
		default:
			if plain, ok := accents[r]; ok {
				r = plain
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}
