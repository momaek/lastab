package appui

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/redact"
	"github.com/momaek/lastab/internal/search"
	"github.com/momaek/lastab/locales"
)

// switcher is the recent switcher: a popup over the window listing the
// open tabs by when they were last edited. It stays open as modifiers are
// released; Tab and ↓ move down, Shift+Tab and ↑ up, Enter opens, Escape
// cancels, and typing filters.
type switcher struct {
	open   bool
	filter *ui.Signal[string]
	sel    int
	items  []*Tab // ordered when opened; filtered as the filter changes
}

// OpenSwitcher shows the switcher, the snippet edited before the current
// one selected.
func (a *App) OpenSwitcher() {
	a.Resort()
	items := slices.Clone(a.tabs) // the sidebar's order
	// The current tab first, so the default is the one before it.
	cur := a.Active()
	if i := slices.Index(items, cur); i > 0 {
		items = slices.Delete(items, i, i+1)
		items = slices.Insert(items, 0, cur)
	}
	a.switcher = switcher{open: true, items: items, sel: min(1, len(items)-1), filter: ui.NewSignal("")}
	a.changed()
}

// SwitcherOpen reports whether the switcher shows.
func (a *App) SwitcherOpen() bool { return a.switcher.open }

func (s *switcher) query() string {
	if s.filter == nil {
		return ""
	}
	return s.filter.Peek()
}

func (s *switcher) visible() []*Tab {
	q := s.query()
	if strings.TrimSpace(q) == "" {
		return s.items
	}
	var out []*Tab
	for _, t := range s.items {
		if search.Matches(tabTitle(t), t.buf().String(), q) {
			out = append(out, t)
		}
	}
	return out
}

func (s *switcher) move(d, n int) {
	if n == 0 {
		s.sel = 0
		return
	}
	s.sel = ((s.sel+d)%n + n) % n
}

func (a *App) choose(t *Tab) {
	a.switcher.open = false
	if i := slices.Index(a.tabs, t); i >= 0 {
		if i == a.active {
			a.focusEditor = true
		}
		a.Activate(i)
	}
	a.changed()
}

var (
	switcherPanel = s.Of(s.Width(560), s.MaxHeight(480), s.Radius(12), s.Background(p.Panel),
		s.BorderWidth(1), s.BorderColor(p.Frame), s.Shadow(s.BoxShadow{Y: 16, Blur: 48, Color: s.RGBA(0, 0, 0, 0.18)}),
		s.Overflow(s.Clip))
	switcherInput = s.Of(s.FontSize(14), s.Padding(12, 14), s.Background(p.Panel), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(p.Line), s.Radius(0))
	switcherRow = s.Of(s.Direction(s.Vertical), s.Justify(s.Start), s.Align(s.Stretch), s.Gap(4), s.Padding(8, 10), s.Radius(8), hoverChrome)
	previewBox  = s.Of(mono, s.FontSize(12), s.LineHeight(18.0/12), s.TextColor(p.Text2), s.MaxLines(3),
		s.TextAlign(s.Start), s.Padding(8, 12), s.Radius(4), s.Background(p.Bg))
)

func (a *App) switcherView() {
	open := ui.NewSignal(false)
	ui.Watch(func() bool { a.follow(); return a.switcher.open }, func(v, _ bool) { open.Set(v) })
	// Closed by the dialog (Escape, a click outside): the app follows.
	ui.Watch(open.Get, func(v, _ bool) {
		if !v && a.switcher.open {
			a.switcher.open = false
			a.focusEditor = true
			a.changed()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(p.Scrim), s.Align(s.Center), s.Justify(s.Start), s.Padding(64, 16, 16, 16))
		panel.Style(switcherPanel).Label(locales.SwitcherTitle())
		panel.Children(func() {
			sw := &a.switcher
			in := ui.TextInput(sw.filter).Placeholder(locales.SwitcherFilter())
			in.Style(switcherInput).Label(locales.SwitcherFilter()).Role(ui.RoleComboBox).HasPopup(ui.PopupListBox).AutoFocus()
			ui.Watch(sw.filter.Get, func(q, prev string) {
				if q == prev {
					return
				}
				sw.sel = 0
				if len(sw.visible()) > 1 && strings.TrimSpace(q) == "" {
					sw.sel = 1
				}
				a.changed()
			})
			move := func(d int) func() {
				return func() { sw.move(d, len(sw.visible())); a.changed() }
			}
			in.OnShortcut(0, ui.KeyTab, move(1))
			in.OnShortcut(0, ui.KeyDown, move(1))
			in.OnShortcut(ui.Cmd, ui.KeyBackquote, move(1))
			in.OnShortcut(ui.Shift, ui.KeyTab, move(-1))
			in.OnShortcut(0, ui.KeyUp, move(-1))
			in.OnShortcut(ui.Cmd|ui.Shift, ui.KeyBackquote, move(-1))
			openSel := func() {
				if vis := sw.visible(); len(vis) > 0 {
					a.choose(vis[min(sw.sel, len(vis)-1)])
				}
			}
			in.OnSubmit(openSel)
			in.OnShortcut(0, ui.KeyEnter, openSel)
			ui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.Padding(6), s.Gap(2)).Role(ui.RoleListBox).Children(func() {
				vis := func() []*Tab { a.follow(); sw.filter.Get(); return sw.visible() }
				ui.Show(func() bool { return len(vis()) == 0 }, func() {
					ui.Text(locales.SwitcherEmpty()).Style(faint, s.Padding(16), s.TextAlign(s.Center))
				})
				ui.For(func() []*Tab { return append([]*Tab(nil), vis()...) }, func(t *Tab) int { return t.key }, func(t *Tab) {
					a.switcherRow(t, vis)
				})
			})
			ui.Text(locales.SwitcherHint()).Style(s.FontSize(11), faint, s.Padding(8, 14), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Line))
		})
	})
}

func (a *App) switcherRow(t *Tab, vis func() []*Tab) {
	c := ui.Current()
	pos := func() int { return slices.Index(vis(), t) }
	selected := func() bool { return pos() == min(a.switcher.sel, len(vis())-1) }
	var row ui.Element
	row = ui.ButtonBase().Style(switcherRow, s.When(selected, s.Hover()), s.Background(func() s.Color {
		if selected() {
			return a.acc().Sel
		}
		return s.Transparent
	})).Role(ui.RoleOption).AccessSelected(selected).Label(tabTitle(t)).Ref(&row).OnClick(func() { a.choose(t) })
	ui.Watch(selected, func(on, _ bool) {
		if on {
			c.After(0, func() { row.ScrollIntoView(ui.ScrollIntoViewOptions{}) })
		}
	})
	row.Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { a.follow(); return tabTitle(t) }).Style(s.TextColor(p.Text), s.SingleLine(true), s.Grow(1), s.Shrink(1))
			ui.Box().Style(dot, s.Background(a.accentOf(func(x accentShades) s.Color { return x.Accent }))).AccessHidden(true).
				Hidden(func() bool { a.follow(); return t != a.Active() })
			ui.Text(func() string { a.follow(); return clock(t.modifiedAt) }).Style(s.FontSize(11), faint, tnum)
		})
		ui.Show(func() bool { return selected() && previewOf(t) != "" }, func() {
			ui.Text(func() string { a.follow(); return previewOf(t) }).Style(previewBox)
		})
	})
}

func previewOf(t *Tab) string { return previewLines(redact.String(t.buf().String()), 3) }

func previewLines(s string, n int) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		out = append(out, strings.TrimRight(l, "\r"))
		if len(out) == n {
			break
		}
	}
	return strings.Join(out, "\n")
}
