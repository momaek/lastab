package main

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"testing"
)

// The icons and the brand marks are drawn by two programs, this one and
// design/brand/gen.mjs; their shared colours must stay the same.
func TestColorsMatchBrand(t *testing.T) {
	src, err := os.ReadFile("../../design/brand/gen.mjs")
	if err != nil {
		t.Fatal(err)
	}
	brand := map[string]string{}
	for _, m := range regexp.MustCompile(`(\w+): "(#[0-9A-Fa-f]{6})"`).FindAllStringSubmatch(string(src), -1) {
		brand[m[1]] = m[2]
	}
	byte := func(v float64) int { return int(math.Round(v * 255)) }
	for name, c := range map[string]rgba{
		"ink": ink, "white": white, "blue": blue, "greyOnWhite": greyOnWhite, "line": line,
	} {
		want, ok := brand[name]
		if !ok {
			t.Errorf("gen.mjs has no colour %q", name)
			continue
		}
		if got := fmt.Sprintf("#%02X%02X%02X", byte(c.r), byte(c.g), byte(c.b)); got != want {
			t.Errorf("%s is %s here but %s in gen.mjs", name, got, want)
		}
	}
}
