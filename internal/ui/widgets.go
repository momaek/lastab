package appui

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/theme"
	"github.com/momaek/lastab/internal/ui/keys"
)

// p is the palette the views paint with: each color a pair of the light
// and the dark one, which shows as the window's appearance is.
var p = theme.P

// accentShades are the accent and its shades, light and dark paired, made
// as the accent changes.
type accentShades struct {
	Accent, OnAccent, Sel, SelLine s.Color
}

func shadesOf(hex string) accentShades {
	d := theme.Derive(hex)
	return accentShades{d.Accent, d.OnAccent, d.Sel, d.SelLine}
}

// acc returns the accent's shades, following them: read it in a binding.
func (a *App) acc() accentShades { return a.accent.Get() }

// accentOf returns one of the accent's shades as a function, for a style
// attribute to follow.
func (a *App) accentOf(pick func(accentShades) s.Color) func() s.Color {
	return func() s.Color { return pick(a.accent.Get()) }
}

// Shared styles.
var (
	row      = s.Direction(s.Horizontal)
	centered = s.Of(s.Align(s.Center), s.Justify(s.Center))
	tnum     = s.FontFeatures("tnum")
	mono     = s.Of(s.Font(monoFont), s.FontFeatures(theme.NoLigatures))
	muted    = s.TextColor(p.Muted)
	faint    = s.TextColor(p.Faint)
	spacer   = s.Grow(1)
	fillW    = s.Width(s.Fill)
	// shrinkText is a text that shrinks with "…" in a row.
	shrinkText = s.Of(s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
	// hoverChrome lights a plain button as the pointer is over it.
	hoverChrome = s.Hover(s.Background(p.Chrome))
	hoverBadge  = s.Hover(s.Background(p.BadgeTab))

	// iconBtn is a small square button with a glyph.
	iconBtn = s.Of(row, centered, s.Size(28, 28), s.Radius(6), hoverBadge)

	// outline is a bordered button.
	outline = s.Of(row, s.Gap(8), s.Align(s.Center), s.Height(32), s.Padding(0, 12), s.Radius(8),
		s.BorderWidth(1), s.BorderColor(p.BtnLine), s.Background(p.Btn), hoverChrome)
)

// iconButton is a small square button with a glyph, its name and key in
// the tooltip.
func (a *App) iconButton(icon *ui.SVG, label string, act keys.Action) ui.Element {
	tip := func() string {
		if act == "" {
			return label
		}
		a.follow()
		return label + "  " + keys.Display(a.Shortcuts()[act], runtime.GOOS)
	}
	b := ui.ButtonBase().Style(iconBtn).Label(label).Tooltip(tip).Children(func() {
		ui.Icon(icon).Style(s.Size(16, 16), muted)
	})
	a.keyBadge(b, act)
	return b
}

// outlineButton is a bordered button: its label, and a hint after it.
func (a *App) outlineButton(label, hint string) ui.Element {
	return a.outlineButtonOf(func() string { return label }, hint)
}

// outlineButtonOf is outlineButton with a label that changes.
func (a *App) outlineButtonOf(label func() string, hint string) ui.Element {
	return ui.ButtonBase().Style(outline).Label(label).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.TextColor(p.Text))
		if hint != "" {
			ui.Text(hint).Style(s.FontSize(13), muted)
		}
	})
}

// outlineIconButton is outlineButton showing an icon, named label.
func (a *App) outlineIconButton(icon *ui.SVG, label string) ui.Element {
	return ui.ButtonBase().Style(outline, s.Padding(0), s.Justify(s.Center)).Label(label).Children(func() {
		ui.Icon(icon).Style(s.Size(14, 14), s.TextColor(p.Text))
	})
}

// titleBarRoom is the header's height and the room the window controls
// take on each side, following the title bar.
func titleBarRoom() ui.Reader[ui.TitleBar] { return ui.Current().TitleBar() }

func headerHeight(bar ui.Reader[ui.TitleBar]) func() s.Length {
	return func() s.Length { return s.Px(max(bar.Get().Height, theme.TitleBarHeight)) }
}

// bound returns a signal for a widget that edits a value of the app's:
// get reads the app's value, which the signal follows; set takes the
// user's edits.
func bound[T comparable](a *App, get func() T, set func(T)) *ui.Signal[T] {
	sig := ui.NewSignal(get())
	ui.Watch(func() T { a.follow(); return get() }, func(v, _ T) { sig.Set(v) })
	ui.Watch(sig.Get, func(v, _ T) {
		if v != get() {
			set(v)
			a.changed()
		}
	})
	return sig
}
