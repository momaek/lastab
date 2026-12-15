package appui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/store"
	"github.com/momaek/lastab/internal/theme"
	"github.com/momaek/lastab/internal/todo"
	"github.com/momaek/lastab/internal/ui/keys"
	"github.com/momaek/lastab/locales"
)

// SidebarWidth is the width of the list of open snippets. Open snippets
// are a vertical list rather than a tab strip: past about 20, horizontal
// tabs shrink to a few characters and can't be told apart.
const SidebarWidth = 232

// RelativeEvery is how often relative times ("4 min ago") move on.
const RelativeEvery = 30 * time.Second

// ToggleSidebar shows or hides the list of open snippets.
func (a *App) ToggleSidebar() {
	a.sidebarHidden = !a.sidebarHidden
	a.changed()
}

// SidebarHidden reports whether the list of open snippets is hidden.
func (a *App) SidebarHidden() bool { return a.sidebarHidden }

var (
	sidebarStyle = s.Of(s.Width(SidebarWidth), s.NoShrink(true), s.Align(s.Stretch), s.Background(p.Side),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(p.ChromeLine))
	tabList  = s.Of(s.Grow(1), s.Shrink(1), s.Align(s.Stretch), s.Gap(2), s.Padding(0, 8, 8, 8))
	tabItem  = s.Of(row, s.Align(s.Center), s.Justify(s.Start), s.NoShrink(false), s.Gap(8), s.Padding(7, 6, 7, 10), s.Radius(8), hoverChrome)
	closeBtn = s.Of(row, centered, s.Size(20, 20), s.Radius(4), s.Hover(s.Background(p.BadgeTab)))
	small115 = s.FontSize(11.5)
)

// sidebar lists the open snippets down the left, the most recent first,
// each with its title and when it was last edited. The traffic lights of
// macOS sit over its top.
func (a *App) sidebar() {
	bar := titleBarRoom()
	ticks := a.ticker()
	ui.Column().Style(sidebarStyle).Children(func() {
		// The header: room for the traffic lights, the mark, then Settings,
		// Hide and New.
		ui.Row().Style(s.Height(headerHeight(bar)), s.Padding(func() s.Edges { return s.Pad(0, 8, 0, bar.Get().Left+12) }),
			s.Gap(2), s.Align(s.Center)).DragWindow().Children(func() {
			ui.DynamicOn(func() bool { return bar.Get().Left > 0 }, func(beside bool) {
				if beside {
					brandIcon(30)
				} else {
					brandMark(24)
				}
			})
			ui.Spacer()
			a.iconButton(iconSettings, locales.OpenSettings(), keys.Settings).OnClick(func() { a.OpenSettings(-1) })
			a.iconButton(iconHideSide, locales.HideSidebar(), keys.ToggleSidebar).OnClick(a.ToggleSidebar)
			a.iconButton(iconPlus, locales.NewSnippetMenu(), keys.NewText).OnClick(func() { a.NewTab(store.KindText) })
		})
		ui.ScrollView().Style(tabList).Role(ui.RoleTabList).Orientation(ui.Vertical).Label(locales.TabsLabel()).Children(func() {
			ui.For(func() []*Tab { a.follow(); return append([]*Tab(nil), a.tabs...) },
				func(t *Tab) int { return t.key }, func(t *Tab) { a.sidebarItem(t, ticks) })
		})
	})
}

// ticker returns a signal that moves on every RelativeEvery while the view
// that made it shows, for relative times to follow.
func (a *App) ticker() *ui.Signal[int] {
	n := ui.NewSignal(0)
	c := ui.Current()
	var tick func()
	var cancel func()
	tick = func() {
		n.Update(func(v int) int { return v + 1 })
		cancel = c.After(RelativeEvery, tick)
	}
	cancel = c.After(RelativeEvery, tick)
	ui.OnCleanup(func() { cancel() })
	return n
}

func (a *App) sidebarItem(t *Tab, ticks *ui.Signal[int]) {
	c := ui.Current()
	isActive := func() bool { a.follow(); return a.Active() == t }
	var item ui.Element
	// The active tab in the accent's shade, over the hover's gray.
	item = ui.ButtonBase().Group().Style(tabItem, s.When(isActive, s.Hover()),
		s.Background(func() s.Color {
			if isActive() {
				return a.acc().Sel
			}
			return s.Transparent
		})).
		Role(ui.RoleTab).AccessSelected(isActive).Label(func() string { a.follow(); return tabTitle(t) }).
		Ref(&item).OnClick(func() {
		if i := a.index(t); i >= 0 {
			a.Activate(i)
		}
	})
	ui.Watch(isActive, func(on, _ bool) {
		if on {
			c.After(0, func() { item.ScrollIntoView(ui.ScrollIntoViewOptions{}) })
		}
	})
	isTodo := t.kind == store.KindTodo
	prog := func() todo.Progress { a.follow(); return todo.Count(todo.Parse(t.Body())) }
	item.Children(func() {
		// A to-do list stands out from the text around it: its mark in the
		// accent (green once every item is done) and its progress by the time.
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				if isTodo {
					ui.Icon(iconTodo).Style(s.Size(13, 13), s.TextColor(func() s.Color {
						if pr := prog(); pr.Total > 0 && pr.Done == pr.Total {
							return p.OkDot
						}
						return a.acc().Accent
					}))
				}
				ui.Text(func() string { a.follow(); return tabTitle(t) }).Style(s.FontSize(theme.UIFontSize), shrinkText,
					s.TextColor(func() s.Color {
						if isActive() {
							return p.Text
						}
						return p.Text2
					}),
					s.FontWeight(func() s.Weight {
						if isActive() {
							return s.Semibold
						}
						return s.Regular
					}))
			})
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					a.follow()
					ticks.Get()
					now, loc := time.Now(), i18n.Locale()
					if c.Modifiers()&ui.Alt != 0 {
						return exactTime(now, t.touchedAt, loc)
					}
					return relTime(now, t.touchedAt, loc)
				}).Style(small115, faint, tnum, shrinkText)
				if isTodo {
					ui.Text(func() string {
						if pr := prog(); pr.Total > 0 {
							return fmt.Sprintf("%d/%d", pr.Done, pr.Total)
						}
						return ""
					}).Style(small115, muted, tnum, s.SingleLine(true))
				}
			})
		})
		// The close button shows on the active tab, and on the one under
		// the pointer; it stays reachable by the keyboard while hidden.
		cl := ui.ButtonBase().Style(closeBtn, s.Opacity(func() float32 {
			if isActive() {
				return 1
			}
			return 0
		}), s.GroupHover(s.Opacity(1))).Label(locales.CloseTab()).Children(func() {
			ui.Icon(iconClose).Style(s.Size(14, 14), faint)
		}).OnClick(func() {
			if i := a.index(t); i >= 0 {
				a.CloseTab(i)
			}
		})
		a.keyBadgeIf(cl, keys.CloseTab, isActive)
	})
}

// index returns where tab t is, -1 when it is gone.
func (a *App) index(t *Tab) int {
	for i, x := range a.tabs {
		if x == t {
			return i
		}
	}
	return -1
}

var headerRow = s.Of(row, s.Gap(8), s.Align(s.Center), s.Background(p.Bg), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Line))

// mainHeader is the bar over the editor: the active snippet's title, and,
// with the sidebar hidden, room for the traffic lights and the button that
// shows it again.
func (a *App) mainHeader() {
	bar := titleBarRoom()
	ui.Row().Style(headerRow, s.Height(headerHeight(bar)), s.Padding(func() s.Edges {
		a.follow()
		left := float32(16)
		if a.sidebarHidden {
			left = bar.Get().Left + 8
		}
		return s.Pad(0, bar.Get().Right+12, 0, left)
	})).DragWindow().Children(func() {
		ui.Show(func() bool { a.follow(); return a.sidebarHidden }, func() {
			// Spaced as they are in the sidebar's header.
			ui.Row().Style(s.Gap(2), s.Align(s.Center), s.Margin(0, 8, 0, 0)).Children(func() {
				a.iconButton(iconShowSide, locales.ShowSidebar(), keys.ToggleSidebar).OnClick(a.ToggleSidebar)
				a.iconButton(iconPlus, locales.NewSnippetMenu(), keys.NewText).OnClick(func() { a.NewTab(store.KindText) })
			})
		})
		ui.DynamicOn(func() renameKey { a.follow(); return renameKey{a.Active(), a.renamingHere("header", a.Active().id)} },
			func(k renameKey) {
				if k.editing {
					a.renameField("header", k.tab.id, 13)
					return
				}
				ui.Text(func() string { a.follow(); return tabTitle(a.Active()) }).
					Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(p.Text), shrinkText).Role(ui.RoleHeading)
				a.renameButton("header", func() (string, string) { t := a.Active(); return t.id, t.title })
			})
		ui.Spacer()
		a.headerTools()
	})
}

// renameKey is what the header shows: a tab's title, or the field that
// renames it.
type renameKey struct {
	tab     *Tab
	editing bool
}
