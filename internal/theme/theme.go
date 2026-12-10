// Package theme builds the window's themes from the design tokens: the
// palette of each appearance, the accent and its derived shades, radii and
// spacing. Views read colors from P, never literals: each of P's colors is
// a pair of the light one and the dark one, which shows as the window's
// appearance is.
package theme

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Font families, from tokens.json: Inter and JetBrains Mono (embedded by
// resources/fonts), Chinese falling back to the system's.
const (
	UIFamily   = "Inter, PingFang SC, Microsoft YaHei"
	MonoFamily = "JetBrains Mono, PingFang SC, Microsoft YaHei"
	// MonoEditor is the editor's default: JetBrains Mono alone, Chinese
	// falling back as the editor picks.
	MonoEditor = "JetBrains Mono"
)

// NoLigatures keeps code as typed: JetBrains Mono draws ->, != and ==
// as one glyph unless contextual alternates and ligatures are off.
const NoLigatures = "calt=0,liga=0"

// Derived are the accent's shades from tokens.json's rules, each a pair of
// the light appearance's and the dark one's.
type Derived struct {
	Accent   s.Color
	OnAccent s.Color // white or #111111, whichever contrasts more
	Sel      s.Color // selected rows, active nav item
	SelLine  s.Color // selected card outline
}

// For returns the palette of an appearance.
func For(dark bool) *Palette {
	if dark {
		return &Dark
	}
	return &Light
}

// Accent returns the accent for an appearance: presets are lifted on dark.
func Accent(hex string, dark bool) s.Color {
	if hex == "" {
		hex = DefaultAccent
	}
	if dark {
		if l, ok := DarkLift[strings.ToUpper(hex)]; ok {
			hex = l
		}
	}
	return s.Hex(hex)
}

// derive computes the accent's shades over one appearance's palette.
func derive(p *Palette, accent s.Color, dark bool) (acc, on, sel, line s.Color) {
	selT, lineT := float32(0.10), float32(0.30)
	if dark {
		selT, lineT = 0.20, 0.45
	}
	on = s.Hex("#FFFFFF")
	if contrast(accent, s.Hex("#111111")) > contrast(accent, on) {
		on = s.Hex("#111111")
	}
	return accent, on, p.Bg.Mix(accent, selT), p.Bg.Mix(accent, lineT)
}

// Derive returns the shades of accentHex, light and dark paired. The pairs
// are interned: call it as the accent changes, not in a binding that runs
// often.
func Derive(accentHex string) Derived {
	la, lo, ls, ll := derive(&Light, Accent(accentHex, false), false)
	da, do, ds, dl := derive(&Dark, Accent(accentHex, true), true)
	return Derived{
		Accent:   s.LightDark(la, da),
		OnAccent: s.LightDark(lo, do),
		Sel:      s.LightDark(ls, ds),
		SelLine:  s.LightDark(ll, dl),
	}
}

// Themes returns the window's light and dark themes for an accent.
func Themes(accentHex string) (light, dark *ui.Theme) {
	return build(false, accentHex), build(true, accentHex)
}

func build(dark bool, accentHex string) *ui.Theme {
	p := For(dark)
	base := ui.LightTheme()
	if dark {
		base = ui.DarkTheme()
	}
	acc := Accent(accentHex, dark)
	_, on, _, _ := derive(p, acc, dark)
	t := *base.WithAccent(acc)
	t.Background = p.Bg
	t.Surface = p.Btn
	t.SurfaceHover = p.Chrome
	t.Border = p.BtnLine
	t.Text = p.Text
	t.TextMuted = p.Muted
	t.Danger = p.Danger
	t.AccentText = on
	t.Selection = p.Bg.Mix(acc, map[bool]float32{false: 0.22, true: 0.38}[dark])
	t.Inverse = p.Toast
	t.InverseText = p.ToastText
	t.Radius = 8
	t.Spacing = 4
	t.FontSize = UIFontSize
	t.Font = UIFamily
	return &t
}

func luminance(c s.Color) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func contrast(a, b s.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}
