package appui

import (
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/ui/keys"
	"github.com/momaek/lastab/locales"
)

// HoldDelay is how long the primary modifier (⌘, or Ctrl on Windows) is
// held alone before the buttons show their shortcuts.
const HoldDelay = 500 * time.Millisecond

// holdHint shows each button's shortcut under it while ⌘ is held alone.
type holdHint struct {
	showing bool
	// held says ⌘ is held alone, waiting for HoldDelay.
	held bool
}

// HintsShowing reports whether the buttons show their shortcuts.
func (a *App) HintsShowing() bool { return a.hold.showing }

// holdHints follows the modifiers: ⌘ held alone for HoldDelay shows the
// hints; another key or letting go hides them. Never while the switcher or
// a recording is up, or when the user turned hints off.
func (a *App) holdHints() {
	c := ui.Current()
	ui.Watch(func() bool {
		a.follow()
		alone := c.Modifiers() == ui.Cmd && len(c.KeysDown()) == 0
		return alone && a.settings.HoldHint && !a.switcher.open && a.prefs.recording == ""
	}, func(alone, _ bool) {
		h := &a.hold
		if !alone {
			a.cancelTimer("hold")
			if h.held || h.showing {
				*h = holdHint{}
				a.changed()
			}
			return
		}
		h.held = true
		a.after("hold", HoldDelay, func() {
			h.showing = true
			a.changed()
		})
	})
}

var badge = s.Of(s.FontSize(11), mono, s.Padding(2, 6), s.Radius(4), s.Background(p.InvBg), s.TextColor(p.InvText), s.NoWrap(true))

// keyBadge shows an action's shortcut under an element while hints show.
func (a *App) keyBadge(anchor ui.Element, act keys.Action) {
	a.keyBadgeIf(anchor, act, func() bool { return true })
}

// keyBadgeIf is keyBadge for an element whose badge also needs when.
func (a *App) keyBadgeIf(anchor ui.Element, act keys.Action, when func() bool) {
	if act == "" {
		return
	}
	ui.Show(func() bool {
		a.follow()
		return a.hold.showing && a.Shortcuts()[act] != "" && when()
	}, func() {
		ui.AttachTo(anchor, ui.Placement{Side: ui.SideBottom, Align: s.Center, Offset: 4}, func(panel ui.Element) {
			panel.PassThrough(true).AccessHidden(true)
			ui.Text(func() string { a.follow(); return keys.Display(a.Shortcuts()[act], runtime.GOOS) }).Style(badge)
		})
	})
}

// headerTools are the buttons at the right of the editor's title bar.
func (a *App) headerTools() {
	ui.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
		for _, tool := range []struct {
			label string
			icon  *ui.SVG
			act   keys.Action
		}{
			{locales.AllSnippetsMenu(), iconSearch, keys.AllSnippets},
			{locales.RecentMenu(), iconRecent, keys.Recent},
			{locales.HistoryMenu(), iconHistory, keys.History},
		} {
			act := tool.act
			a.iconButton(tool.icon, tool.label, act).OnClick(func() { a.Run(act, a.now()) })
		}
	})
}

// displayAccel writes an accelerator as this platform shows it.
func displayAccel(acc string) string { return keys.Display(acc, runtime.GOOS) }
