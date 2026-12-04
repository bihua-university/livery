package icons

import (
	"embed"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed flags/*.svg
var flagFiles embed.FS

// flags holds each flag parsed, once it was asked for: nil for a code without one.
var flags sync.Map

// Flag returns the round flag of the country whose ISO 3166-1 alpha-2 code is code, in either
// case, or nil when there is none (flags/README.md). It is parsed the first time it is asked for.
func Flag(code string) *ui.SVG {
	code = strings.ToLower(code)
	if len(code) != 2 || code[0] < 'a' || code[0] > 'z' || code[1] < 'a' || code[1] > 'z' {
		return nil
	}
	if v, ok := flags.Load(code); ok {
		return v.(*ui.SVG)
	}
	var svg *ui.SVG
	if data, err := flagFiles.ReadFile("flags/" + code + ".svg"); err == nil {
		svg, _ = ui.ParseSVG(data)
	}
	v, _ := flags.LoadOrStore(code, svg)
	return v.(*ui.SVG)
}
