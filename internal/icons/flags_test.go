package icons

import (
	"strings"
	"testing"
)

func TestFlagsParseAndAreDrawnWhole(t *testing.T) {
	entries, err := flagFiles.ReadDir("flags")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		code, ok := flagCode(e.Name())
		if !ok {
			continue
		}
		n++
		svg := Flag(code)
		if svg == nil {
			t.Errorf("%s: no flag", code)
			continue
		}
		if missing := svg.Unsupported(); len(missing) > 0 {
			t.Errorf("%s: MyGo does not draw %v", code, missing)
		}
		if Flag(code) != svg {
			t.Errorf("%s: parsed again", code)
		}
	}
	if n < 79 {
		t.Fatalf("only %d flags", n)
	}
}

func TestFlagOfACodeWithoutOneIsNil(t *testing.T) {
	for _, code := range []string{"", "ZZ", "../LICENSE", "jp"} {
		if got := Flag(code); (got != nil) != (code == "jp") {
			t.Errorf("Flag(%q) = %v", code, got)
		}
	}
	if Flag("JP") != Flag("jp") {
		t.Error("codes should be read in either case")
	}
}

// flagCode returns the country code a file of flags/ is named by.
func flagCode(file string) (string, bool) {
	code, ok := strings.CutSuffix(file, ".svg")
	return code, ok && len(code) == 2
}
