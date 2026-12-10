package appui

import (
	"fmt"
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/momaek/lastab/internal/store"
	"github.com/momaek/lastab/internal/theme"
	"github.com/momaek/lastab/internal/todo"
	"github.com/momaek/lastab/internal/ui/keys"
	"github.com/momaek/lastab/locales"
)

// page is what the window shows.
type page int

const (
	pageEditor page = iota
	pageLibrary
	pageSettings
)

func (a *App) page() page {
	switch {
	case a.prefs.open:
		return pageSettings
	case a.lib.open:
		return pageLibrary
	}
	return pageEditor
}

// View makes the main window. It runs once; what it shows follows the
// app's state through rev.
func (a *App) View() {
	c := ui.Current()
	a.c = c
	ui.Effect(func() {
		light, dark := theme.Themes(a.accentHex())
		c.SetThemes(light, dark)
	})
	a.startRecovered()
	// The history follows the active snippet.
	ui.Watch(func() *Tab { a.follow(); return a.Active() }, func(*Tab, *Tab) { a.followHistory() })
	a.shortcuts()
	a.holdHints()
	ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Bg)).Children(func() {
		ui.DynamicOn(func() page { a.follow(); return a.page() }, func(pg page) {
			switch pg {
			case pageSettings:
				a.prefsView()
			case pageLibrary:
				a.libraryView()
			default:
				a.editorPage()
			}
		})
	})
	a.switcherView()
	a.toastView()
	a.poke()
}

// accentHex is the accent in effect, following it.
func (a *App) accentHex() string {
	a.accent.Get()
	return a.d.Accent
}

// editorPage is the sidebar, the editor or the history's comparison with
// its title bar and status bar, and the history's drawer.
func (a *App) editorPage() {
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Show(func() bool { a.follow(); return !a.sidebarHidden }, a.sidebar)
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
			a.mainHeader()
			ui.Show(func() bool { a.follow(); return a.history.open }, a.compareView, func() {
				a.editorArea()
				a.statusBar()
			})
		})
		ui.Show(func() bool { a.follow(); return a.history.open }, a.historyDrawer)
	})
}

// shortcuts registers the window's keys from the shortcut table in effect,
// the user's own included. While a new shortcut is recorded, none: the
// recorder takes every key.
func (a *App) shortcuts() {
	ui.DynamicOn(func() string { a.follow(); return a.shortcutKey() }, func(string) {
		if a.prefs.recording != "" {
			return
		}
		table := a.Shortcuts()
		for _, act := range append(append([]keys.Action{}, keys.Customizable...), keys.Settings) {
			if keys.IsGlobal(act) {
				continue
			}
			if m, k, ok := parseAccel(table[act]); ok {
				act := act
				ui.Shortcut(m, k, func() {
					if act == keys.Recent && a.switcher.open {
						return // the switcher's field takes it
					}
					a.Run(act, a.now())
				})
			}
		}
		ui.Shortcut(0, ui.KeyEscape, a.escape)
		ui.Shortcut(0, ui.KeyDown, func() { a.arrow(1) })
		ui.Shortcut(0, ui.KeyUp, func() { a.arrow(-1) })
	})
}

// shortcutKey changes when the window's shortcuts do: the table, or a
// recording starting or ending.
func (a *App) shortcutKey() string {
	return fmt.Sprint(a.Shortcuts(), a.prefs.recording)
}

// escape goes back a step: out of the settings, the library or the
// history, as their pages say.
func (a *App) escape() {
	switch {
	case a.switcher.open:
	case a.prefs.open:
		a.CloseSettings()
	case a.lib.open && !a.lib.confirm:
		a.CloseLibrary()
	case a.history.open:
		a.CloseHistory()
	}
}

// arrow moves the selection of the page showing, wherever the focus is in
// it; a field that takes the arrows itself gets them first.
func (a *App) arrow(d int) {
	switch {
	case a.switcher.open || a.prefs.open:
	case a.lib.open && !a.lib.confirm:
		a.lib.move(d)
		a.changed()
	case a.history.open:
		a.moveHistory(d)
	}
}

func tabTitle(t *Tab) string {
	switch {
	case t.title != "":
		return t.title
	case t.id == "":
		return locales.NewTab()
	default:
		return locales.Untitled(t.createdAt.Local().Format("15:04"))
	}
}

// editorArea is the active tab: its editor, or its to-do list. Another tab
// makes it anew; the editor's State keeps its text, caret and scroll.
func (a *App) editorArea() {
	ui.DynamicOn(func() *Tab { a.follow(); return a.Active() }, func(t *Tab) {
		if t.kind == store.KindTodo {
			a.todoView(t)
			return
		}
		st := t.ed
		st.Theme = editorTheme
		st.Placeholder = locales.EditorPlaceholder()
		st.Label = locales.EditorLabel()
		st.Refresh()
		a.watchTab(t)
		ed := editor.View(st).Style(s.Grow(1), fillW).Role(ui.RoleTabPanel)
		c := ui.Current()
		ui.Watch(func() bool { a.follow(); return a.focusEditor && !a.switcher.open }, func(want, _ bool) {
			if want {
				a.focusEditor = false
				c.After(0, func() { ed.Focus() })
			}
		})
	})
}

// editorTheme is the editor's look over its default: the palette's
// colors, light and dark paired; the editor fills the rest from the
// window's theme and follows it.
var editorTheme = &editor.Theme{
	Background: p.Bg, Text: p.Text, ActiveLine: p.CurLine,
	LineNumber: p.Faint, ActiveLineNumber: p.Muted, Match: p.Mark,
}

// watchTab has the keeping follow a tab's edits.
func (a *App) watchTab(t *Tab) {
	ui.Watch(t.ed.Version, func(uint64, uint64) { a.changed() })
}

func lineEndingName(e string) string {
	switch e {
	case "\r\n":
		return "CRLF"
	case "\r":
		return "CR"
	}
	return "LF"
}

func clock(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.Local()
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	return t.Format("2006-01-02 15:04")
}

// keepState is what the status bar says of the active tab's keeping.
type keepState int

const (
	keepNone keepState = iota
	keepFailed
	keepSaving
	keepRecovered
	keepSaved
)

func (a *App) keepState() keepState {
	t := a.Active()
	switch {
	case t.saveErr != nil:
		return keepFailed
	case t.saving || t.buf().Version() != t.savedVer:
		return keepSaving
	case a.recoveredShowing():
		return keepRecovered
	case t.id != "":
		return keepSaved
	}
	return keepNone
}

var (
	small  = s.FontSize(theme.SmallFontSize)
	dot    = s.Of(s.Size(6, 6), s.Radius(3))
	status = s.Of(row, s.Height(theme.StatusBarHeight), s.Padding(0, 8, 0, 12), s.Gap(12), s.Align(s.Center),
		s.Background(p.Status), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Line))
)

func (a *App) statusBar() {
	ui.Row().Style(status).Children(func() {
		// Keeping state, on the left; failures stay with a retry.
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Role(ui.RoleStatus).Children(func() {
			ui.DynamicOn(func() keepState { a.follow(); return a.keepState() }, func(k keepState) {
				switch k {
				case keepFailed:
					ui.Box().Style(dot, s.Background(p.Danger))
					ui.Text(func() string {
						a.follow()
						if err := a.Active().saveErr; err != nil {
							return locales.SaveFailed(err.Error())
						}
						return ""
					}).Style(small, s.TextColor(p.Danger), s.SingleLine(true), s.MaxWidth(320))
					ui.Button(locales.Retry()).Style(small).OnClick(func() { a.Retry(a.Active()) })
				case keepSaving:
					ui.Text(locales.Saving()).Style(small, faint)
				case keepRecovered:
					ui.Box().Style(dot, s.Background(p.OkDot))
					ui.Text(locales.Recovered()).Style(small, s.TextColor(p.OkText))
				case keepSaved:
					ui.Box().Style(dot, s.Background(p.OkDot))
					ui.Text(locales.Saved()).Style(small, muted)
				}
			})
		})
		ui.Text(func() string {
			a.follow()
			if t := a.Active(); t.id != "" {
				return locales.Modified(clock(t.modifiedAt))
			}
			return ""
		}).Style(small, faint, tnum).Tooltip(func() string {
			a.follow()
			return locales.Created(clock(a.Active().createdAt))
		})
		ui.Spacer()
		ui.DynamicOn(func() store.Kind { a.follow(); return a.Active().kind }, func(k store.Kind) {
			if k == store.KindTodo {
				ui.Text(todoHints()).Style(small, faint, shrinkText)
				ui.Text(func() string {
					a.follow()
					prog := todo.Count(todo.Parse(a.Active().Body()))
					return locales.TodoProgress(prog.Done, prog.Total)
				}).Style(small, muted, tnum)
				return
			}
			ui.Text(func() string {
				a.follow()
				return fmt.Sprintf("%s · UTF-8 · %s", locales.PlainText(), lineEndingName(a.Active().buf().LineEnding()))
			}).Style(small, faint)
			ui.Text(func() string { a.follow(); return locales.Chars(charCount(a.Active())) }).Style(small, faint, tnum)
		})
		a.copyButton()
	})
}

var copyBtn = s.Of(row, s.Align(s.Center), s.Height(24), s.Padding(0, 10), s.Radius(6),
	s.BorderWidth(1), s.BorderColor(p.BtnLine), s.Background(p.Btn), hoverChrome)

func (a *App) copyButton() {
	c := ui.Current()
	label := func() string {
		a.follow()
		if a.copied() {
			return locales.Copied()
		}
		return locales.CopyAll()
	}
	b := ui.ButtonBase().Style(copyBtn).Label(label).KeyShortcuts(ui.Cmd|ui.Shift, ui.KeyC).
		Tooltip(func() string {
			a.follow()
			return locales.CopyAll() + "  " + keys.Display(a.Shortcuts()[keys.CopyAll], runtime.GOOS)
		})
	b.Children(func() {
		color := func() s.Color {
			a.follow()
			if a.copied() {
				return p.OkText
			}
			return p.Text2
		}
		ui.Text("✓ ").Style(small, s.TextColor(p.OkText)).Hidden(func() bool { a.follow(); return !a.copied() })
		ui.Text(label).Style(small, s.TextColor(color))
	})
	a.keyBadge(b, keys.CopyAll)
	b.OnClick(func() {
		a.CopyAll(a.now())
		if a.Active().kind == store.KindTodo {
			c.Announce(locales.TodoCopiedAnnounce(a.copiedItems))
		} else {
			c.Announce(locales.CopiedAnnounce())
		}
	})
}
