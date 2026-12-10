package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestOnAccent(t *testing.T) {
	if _, on, _, _ := derive(&Light, s.Hex("#2F5BD3"), false); on != s.Hex("#FFFFFF") {
		t.Errorf("blue accent: %v", on)
	}
	if _, on, _, _ := derive(&Dark, Accent("#1C1C1A", true), true); on != s.Hex("#111111") {
		t.Errorf("lifted near-black accent on dark: %v", on)
	}
}

func TestThemes(t *testing.T) {
	light, dark := Themes("")
	if dark.Background != Dark.Bg || !dark.Dark || light.Dark || light.Background != Light.Bg {
		t.Error("themes")
	}
	if dark.Accent != Accent(DefaultAccent, true) {
		t.Errorf("dark accent %v", dark.Accent)
	}
}

// Every color of P follows the appearance: none collapses to its light side
// because LightDark ran out of the pairs it tells apart.
func TestPaletteIsPaired(t *testing.T) {
	d := Derive(DefaultAccent)
	for name, c := range map[string][2]s.Color{
		"Bg": {P.Bg, s.LightDark(Light.Bg, Dark.Bg)}, "WarnText": {P.WarnText, s.LightDark(Light.WarnText, Dark.WarnText)},
		"Accent": {d.Accent, s.LightDark(Accent(DefaultAccent, false), Accent(DefaultAccent, true))},
	} {
		l, dk, ok := c[0].Pair()
		if !ok || c[0] != c[1] || l == dk {
			t.Errorf("%s is not a light/dark pair: %v %v %v", name, l, dk, ok)
		}
	}
	if l, _, _ := P.Text.Pair(); l != Light.Text {
		t.Errorf("P.Text light side %v", l)
	}
}
