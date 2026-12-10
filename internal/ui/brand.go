package appui

import (
	_ "embed"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The Lastab marks, which design/brand/gen.mjs writes: the tab and the
// wordmark take the color of the text around them, the dot stays blue and
// follows the appearance.
var (
	//go:embed brand/symbol.svg
	symbolSVG []byte
	//go:embed brand/horizontal.svg
	horizontalSVG []byte

	brandSymbol     = ui.MustParseSVG(symbolSVG)
	brandHorizontal = ui.MustParseSVG(horizontalSVG)
)

// brandMark shows the horizontal mark h DIPs tall, in the text's color.
func brandMark(h float32) ui.Element {
	w, sh := ui.ImageSize(brandHorizontal)
	return ui.Image(brandHorizontal).Style(s.Size(s.Px(h*w/sh), s.Px(h)), s.TextColor(p.Text)).Label("Lastab")
}

// brandIcon shows the symbol h DIPs tall, in the text's color.
func brandIcon(h float32) ui.Element {
	return ui.Image(brandSymbol).Style(s.Size(s.Px(h), s.Px(h)), s.TextColor(p.Text)).Label("Lastab")
}
