package appui

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/theme"
)

// UndoFor is how long an undoable action can be taken back.
const UndoFor = 5 * time.Second

// toast is a short message at the top center, 12 DIPs under the title bar,
// one at a time. It never takes the focus; hovering it pauses its clock.
// With an action it counts down the seconds left to take it.
type toast struct {
	text     string
	action   string
	onAction func()
	deadline time.Time
	left     time.Duration // frozen while hovered
	count    bool          // show the seconds left on the action
	hovered  bool
}

// showToast replaces the toast showing.
func (a *App) showToast(text string, d time.Duration, action string, onAction func(), now time.Time) {
	a.toast = &toast{text: text, action: action, onAction: onAction, deadline: now.Add(d), left: d, count: action != ""}
	a.tickToast()
	a.changed()
}

// Toast returns the text of the toast showing, "" for none.
func (a *App) Toast() string {
	if a.toast == nil {
		return ""
	}
	return a.toast.text
}

// tickToast follows the toast's clock: it moves the seconds shown on and
// takes the toast away when its time is up, unless the pointer holds it.
func (a *App) tickToast() {
	t := a.toast
	if t == nil {
		a.cancelTimer("toast")
		return
	}
	now := a.now()
	if t.hovered {
		t.deadline = now.Add(t.left) // paused
		a.cancelTimer("toast")
		return
	}
	t.left = t.deadline.Sub(now)
	if t.left <= 0 {
		a.toast = nil
		a.cancelTimer("toast")
		a.changed()
		return
	}
	next := t.left - t.left.Truncate(time.Second)
	if next <= 0 {
		next = time.Second
	}
	a.after("toast", min(next, t.left), func() {
		a.tickToast()
		a.changed()
	})
}

var (
	toastBox = s.Of(row, s.Position(s.Absolute), s.Gap(12), s.Align(s.Center), s.Radius(8),
		s.Background(p.Toast), s.BorderWidth(1), s.BorderColor(p.ToastLine))
	toastText = s.Of(s.FontSize(12.5), s.TextColor(p.ToastText), s.NoWrap(true))
	toastBtn  = s.Of(row, s.Gap(8), s.Align(s.Center), s.Height(28), s.Padding(0, 8), s.Radius(4))
	toastSecs = s.Of(s.FontSize(10.5), s.FontWeight(s.Medium), s.TextColor(p.ToastMuted), s.Size(18, 18), s.Radius(9),
		s.BorderWidth(1.5), s.BorderColor(p.ToastMuted), s.TextAlign(s.Center), tnum)
)

func (a *App) toastView() {
	c := ui.Current()
	bar := c.TitleBar()
	size := c.Size()
	ui.Overlay(func() {
		ui.DynamicOn(func() *toast { a.follow(); return a.toast }, func(t *toast) {
			if t == nil {
				return
			}
			ui.Row().Style(toastBox,
				s.Top(func() s.Length { return s.Px(max(bar.Get().Height, theme.TitleBarHeight) + theme.ToastOffset) }),
				s.Left(func() s.Length { return s.Px(size.Get().Width / 2) }),
				s.TranslatePercent(-50, 0), // centered by its own width
				s.Padding(func() s.Edges {
					if t.action == "" {
						return s.Pad(8, 12)
					}
					return s.Pad(4, 4, 4, 12)
				}),
			).Role(ui.RoleStatus).OnHover(func(in bool) {
				t.hovered = in
				a.tickToast()
				a.changed()
			}).Children(func() {
				ui.Icon(iconCheck).Style(s.Size(14, 14), s.TextColor(p.ToastOk))
				ui.Text(t.text).Style(toastText)
				if t.action == "" {
					return
				}
				ui.ButtonBase().Style(toastBtn).Label(t.action).KeepFocus().Children(func() {
					ui.Text(t.action).Style(s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(p.ToastLink))
					if t.count {
						ui.Text(func() string {
							a.follow()
							return fmt.Sprint(int(math.Ceil(t.left.Seconds())))
						}).Style(toastSecs)
					}
				}).OnClick(func() {
					fn := t.onAction
					a.toast = nil
					a.cancelTimer("toast")
					if fn != nil {
						fn()
					}
					a.changed()
				})
			})
		})
	})
}
