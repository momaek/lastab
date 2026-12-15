package appui

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/todo"
	"github.com/momaek/lastab/internal/ui/keys"
	"github.com/momaek/lastab/locales"
)

// SettleFor is how long a checked item stays struck through in place
// before it sinks to the Done group.
const SettleFor = 900 * time.Millisecond

// draftID is the focus target of the row that adds an item.
const draftID = -1

// todoItem is one row of a to-do list.
type todoItem struct {
	id   int
	text string
	done bool
	// in is the text its input edits; text follows it.
	in *ui.Signal[string]
	// checkedAt is when the user checked it: the item stays in place,
	// struck through, until SettleFor after. Zero for items read checked.
	checkedAt time.Time
	// fresh items came from a paste; they show highlighted for a moment.
	fresh bool
}

// todoList is the state of a to-do tab's view. The tab's buffer stays the
// body: the list is read from it, and every change is written back to it
// as todo.Format's plain text, so saving, versions, Copy all, search and
// titles work on to-dos as on any snippet.
type todoList struct {
	items  []*todoItem
	draft  string // the row that adds an item; part of the body once not blank
	nextID int

	// out is the body the list was last read from or written as, as
	// todo.Format writes it; ver is the buffer version that matches it.
	out string
	ver uint64

	hideDone   bool
	freshUntil time.Time
	// focus asks the next frame to focus the row of this item (draftID for
	// the add row), with the caret at caret runes, -1 for the end.
	focus int
	caret int

	drag *todoDrag
	rows map[int]ui.Element // each open row, by id, for where it was laid out
	// gen counts the changes of the list's shape: items added, removed,
	// moved, checked or the Done group folded. The view makes its rows
	// anew for each; typing in an item changes only its text.
	gen int
	// draftIn is the add row's text.
	draftIn *ui.Signal[string]
	// col is the open rows' column, which a lifted row is placed in.
	col ui.Element
	// asked counts the focus asked for, for the inputs to follow.
	asked *ui.Signal[int]
}

// todoDrag is an open item being dragged by its grip. Once the pointer
// moved a few DIPs the item lifts: it follows the pointer, smaller and
// tilted, over the others, which part around a line where it would drop.
// Not ui.List.Reorder: its drop line is always the accent color and it
// doesn't report where a drag would drop, which this design needs.
type todoDrag struct {
	id     int
	pressY float32 // the pointer as the press began, in the window
	grab   float32 // the pointer's offset into the row as it was pressed
	h      float32 // the row's height
	y      float32 // the lifted row's top, in the window
	to     int     // the other open items it would go before
	active bool    // moved far enough to lift
	cancel bool    // Escape put it back; it waits for the release
}

// Drag motion, after the design.
const (
	dragSlop    = 4    // DIPs the pointer moves before the item lifts
	dragScale   = 0.9  // the lifted row's size
	dragTilt    = -0.6 // its tilt, in degrees
	dragPart    = 8    // how far the rows next to the line move aside
	dragFalloff = 0.7  // and those further, each by this much less
)

// todoSnap is a list as it was, for undo.
type todoSnap struct {
	items []todoItem
	draft string
}

func (l *todoList) snap() todoSnap {
	s := todoSnap{draft: l.draft}
	for _, it := range l.items {
		s.items = append(s.items, *it)
	}
	return s
}

func (l *todoList) restore(s todoSnap) {
	l.items = l.items[:0]
	for _, it := range s.items {
		it := it
		it.fresh = false
		l.items = append(l.items, &it)
	}
	l.draft = s.draft
	if l.draftIn != nil {
		l.draftIn.Set(s.draft)
	}
}

func (l *todoList) newItem(text string, done bool) *todoItem {
	l.nextID++
	return &todoItem{id: l.nextID, text: text, done: done}
}

// read loads the list from a body.
func (l *todoList) read(body string, ver uint64) {
	l.items = l.items[:0]
	for _, it := range todo.Parse(body) {
		l.items = append(l.items, l.newItem(it.Text, it.Done))
	}
	l.draft = ""
	l.normalize(time.Time{})
	l.out, l.ver = l.format(), ver
	l.gen++
}

// format writes the list as its body: the open items, the draft once it is
// not blank, then the done ones.
func (l *todoList) format() string {
	items := make([]todo.Item, 0, len(l.items)+1)
	k := l.openCount()
	for _, it := range l.items[:k] {
		items = append(items, todo.Item{Text: it.text, Done: it.done})
	}
	if strings.TrimSpace(l.draft) != "" {
		items = append(items, todo.Item{Text: l.draft})
	}
	for _, it := range l.items[k:] {
		items = append(items, todo.Item{Text: it.text, Done: it.done})
	}
	return todo.Format(items)
}

// settling reports whether a checked item still shows in place.
func (it *todoItem) settling(now time.Time) bool {
	return it.done && !it.checkedAt.IsZero() && now.Before(it.checkedAt.Add(SettleFor))
}

func (it *todoItem) open(now time.Time) bool { return !it.done || it.settling(now) }

// normalize puts the open items first and the done ones after, each in
// their order, and reports whether anything moved. Items settling count
// as open until they sink.
func (l *todoList) normalize(now time.Time) bool {
	var open, done []*todoItem
	moved, sawDone := false, false
	for _, it := range l.items {
		if it.open(now) {
			open = append(open, it)
			moved = moved || sawDone
		} else {
			if !it.checkedAt.IsZero() {
				it.checkedAt = time.Time{}
			}
			done = append(done, it)
			sawDone = true
		}
	}
	if moved {
		l.items = append(open, done...)
	}
	return moved
}

// openCount returns the number of leading open items: the open group.
func (l *todoList) openCount() int {
	for i, it := range l.items {
		if it.done && it.checkedAt.IsZero() {
			return i
		}
	}
	return len(l.items)
}

func (l *todoList) index(id int) int {
	for i, it := range l.items {
		if it.id == id {
			return i
		}
	}
	return -1
}

// focusOn asks for the input of item id (draftID: the add row) to take the
// focus, with the caret at caret runes, -1 for the end, -2 where it is.
func (l *todoList) focusOn(id, caret int) {
	l.focus, l.caret = id, caret
	if l.asked != nil {
		l.asked.Update(func(n int) int { return n + 1 })
	}
}

// todoOf returns the list of a to-do tab, read from its buffer again when
// the buffer changed from elsewhere, as a version restored.
func (a *App) todoOf(t *Tab) *todoList {
	if t.todo == nil {
		t.todo = &todoList{}
		t.todo.read(t.Body(), t.buf().Version())
	} else if v := t.buf().Version(); v != t.todo.ver {
		t.todo.read(t.Body(), v)
	}
	return t.todo
}

// itemText is the text of an item as its input shows it.
func (it *todoItem) input() *ui.Signal[string] {
	if it.in == nil {
		it.in = ui.NewSignal(it.text)
	}
	return it.in
}

// setText sets an item's text, in its input too.
func (it *todoItem) setText(v string) {
	it.text = v
	if it.in != nil {
		it.in.Set(v)
	}
}

// writeTodo writes the list into the tab's buffer, if it changed: the
// keeping of the tab takes it from there.
func (a *App) writeTodo(t *Tab) {
	l := t.todo
	if l == nil {
		return
	}
	out := l.format()
	if out == l.out {
		return
	}
	t.buf().Set(out)
	l.out, l.ver = out, t.buf().Version()
	a.changed()
}

// reshape tells the view the list's shape changed, and writes the body.
func (a *App) reshape(t *Tab) {
	t.todo.gen++
	a.writeTodo(t)
	a.changed()
}

// TodoItems returns the items of a to-do tab as they show, for tests.
func (a *App) TodoItems(t *Tab) []todo.Item {
	l := a.todoOf(t)
	var items []todo.Item
	for _, it := range l.items {
		items = append(items, todo.Item{Text: it.text, Done: it.done})
	}
	return items
}

// Actions. Each changes the list and writes the body at once; the keys
// run them between frames, the buttons through OnClick, never while the
// rows are being built.

func (a *App) todoInsertAfter(t *Tab, id int) {
	l := t.todo
	i := l.index(id)
	at := l.openCount()
	if i >= 0 && i < at {
		at = i + 1
	}
	it := l.newItem("", false)
	l.items = append(l.items[:at], append([]*todoItem{it}, l.items[at:]...)...)
	l.focusOn(it.id, 0)
	a.reshape(t)
}

// todoCommitDraft makes the draft an item, at the end of the open group.
func (a *App) todoCommitDraft(t *Tab) bool {
	l := t.todo
	if strings.TrimSpace(l.draft) == "" {
		return false
	}
	it := l.newItem(l.draft, false)
	at := l.openCount()
	l.items = append(l.items[:at], append([]*todoItem{it}, l.items[at:]...)...)
	l.draft = ""
	if l.draftIn != nil {
		l.draftIn.Set("")
	}
	l.focusOn(draftID, 0)
	a.reshape(t)
	return true
}

func (a *App) todoToggle(t *Tab, id int, now time.Time) {
	l := t.todo
	i := l.index(id)
	if i < 0 {
		return
	}
	it := l.items[i]
	it.done = !it.done
	a.todoChecked(t, it, now)
}

// todoChecked follows an item checked or unchecked: checked, it stays
// struck through in place for a moment; unchecked, it goes back up to the
// end of the open group as the next frame starts.
func (a *App) todoChecked(t *Tab, it *todoItem, now time.Time) {
	if it.done {
		it.checkedAt = now
		// It sinks to the Done group once it has settled, with the others
		// checked just before it, in their order: the list doesn't move
		// under the pointer while the user checks several.
		a.after(fmt.Sprint("settle", t.key), SettleFor, func() { a.settleTodo(t) })
	} else {
		it.checkedAt = time.Time{}
	}
	a.reshape(t)
}

// settleTodo moves the items that settled to the Done group.
func (a *App) settleTodo(t *Tab) {
	if l := t.todo; l != nil && l.normalize(a.now()) {
		a.reshape(t)
	}
}

// todoMove moves an item up (-1) or down (1) within its group.
func (a *App) todoMove(t *Tab, id, by int) {
	l := t.todo
	i := l.index(id)
	if i < 0 {
		return
	}
	k := l.openCount()
	lo, hi := 0, k
	if i >= k {
		lo, hi = k, len(l.items)
	}
	j := i + by
	if j < lo || j >= hi {
		return
	}
	l.items[i], l.items[j] = l.items[j], l.items[i]
	l.focusOn(id, -2) // keep the caret where it is
	a.reshape(t)
}

// todoDelete deletes an item. With undo, a toast offers to bring it back;
// the focus goes to the next item, or the one before.
func (a *App) todoDelete(t *Tab, id int, undo bool, now time.Time) {
	l := t.todo
	i := l.index(id)
	if i < 0 {
		return
	}
	before := l.snap()
	it := l.items[i]
	l.items = append(l.items[:i], l.items[i+1:]...)
	switch {
	case !undo && i > 0:
		// Backspace on an empty item: back to the end of the one before.
		l.focusOn(l.items[i-1].id, -1)
	case i < len(l.items):
		l.focusOn(l.items[i].id, -1)
	case i > 0:
		l.focusOn(l.items[i-1].id, -1)
	default:
		l.focusOn(draftID, -1)
	}
	a.reshape(t)
	if undo {
		a.showToast(locales.TodoDeleted(it.text), UndoFor, locales.Undo(), func() { a.todoUndo(t, before) }, now)
	}
}

// TodoClearDone deletes the done items, with a toast to undo it.
func (a *App) TodoClearDone(t *Tab, now time.Time) {
	l := a.todoOf(t)
	before := l.snap()
	n := 0
	kept := l.items[:0]
	for _, it := range l.items {
		if it.done {
			n++
			continue
		}
		kept = append(kept, it)
	}
	if n == 0 {
		return
	}
	l.items = kept
	if l.index(l.focus) < 0 {
		l.focusOn(draftID, -1)
	}
	a.reshape(t)
	a.showToast(locales.TodoCleared(n), UndoFor, locales.Undo(), func() { a.todoUndo(t, before) }, now)
}

// todoPaste splits pasted lines into items, after item id (draftID: after
// the open items). One line pastes as text does.
func (a *App) todoPaste(t *Tab, id int, text string, now time.Time) bool {
	pasted := todo.SplitPaste(text)
	if len(pasted) < 2 {
		return false
	}
	l := t.todo
	before := l.snap()
	if id == draftID {
		a.todoCommitDraft(t)
	}
	at := l.openCount()
	if i := l.index(id); i >= 0 {
		at = i + 1
		if strings.TrimSpace(l.items[i].text) == "" {
			// Into an empty item: it takes the first line.
			l.items = append(l.items[:i], l.items[i+1:]...)
			at = i
		}
	}
	var add []*todoItem
	for _, p := range pasted {
		it := l.newItem(p.Text, p.Done)
		it.fresh = true
		add = append(add, it)
	}
	for _, it := range l.items {
		if it.fresh && !containsItem(add, it) {
			it.fresh = false
		}
	}
	l.items = append(l.items[:at], append(add, l.items[at:]...)...)
	l.normalize(now)
	l.freshUntil = now.Add(UndoFor)
	a.after("fresh", UndoFor, a.changed)
	if id == draftID {
		l.focusOn(draftID, -1)
	} else {
		l.focusOn(add[len(add)-1].id, -1)
	}
	a.reshape(t)
	a.showToast(locales.TodoPasted(len(pasted)), UndoFor, locales.Undo(), func() { a.todoUndo(t, before) }, now)
	return true
}

func containsItem(items []*todoItem, it *todoItem) bool {
	for _, x := range items {
		if x == it {
			return true
		}
	}
	return false
}

func (a *App) todoUndo(t *Tab, s todoSnap) {
	l := a.todoOf(t)
	l.restore(s)
	l.normalize(a.now())
	l.freshUntil = time.Time{}
	a.reshape(t)
	a.showToast(locales.TodoUndone(), 3*time.Second, "", nil, a.now())
}

// todoReorder moves the open rows a drag dropped before row to.
func (l *todoList) reorder(rows []int, to int) {
	k := l.openCount()
	var moved, rest []*todoItem
	in := map[int]bool{}
	for _, r := range rows {
		if r >= 0 && r < k {
			in[r] = true
			moved = append(moved, l.items[r])
		}
	}
	if len(moved) == 0 {
		return
	}
	at := 0
	for i, it := range l.items[:k] {
		if i == to {
			at = len(rest)
		}
		if !in[i] {
			rest = append(rest, it)
		}
	}
	if to >= k {
		at = len(rest)
	}
	out := append(append(append([]*todoItem{}, rest[:at]...), moved...), rest[at:]...)
	l.items = append(out, l.items[k:]...)
}

// itemKey handles the keys of an item's input. It runs as a handler.
func (a *App) itemKey(t *Tab, id int, k ui.TextKey) bool {
	l := t.todo
	now := a.now()
	switch {
	case k.Key == ui.KeyEnter && k.Mods == 0:
		a.todoInsertAfter(t, id)
	case k.Key == ui.KeyEnter && k.Mods == ui.Cmd:
		a.todoToggle(t, id, now)
		l.focusOn(id, -2)
	case k.Key == ui.KeyUp && k.Mods == ui.Alt:
		a.todoMove(t, id, -1)
	case k.Key == ui.KeyDown && k.Mods == ui.Alt:
		a.todoMove(t, id, 1)
	case k.Key == ui.KeyBackspace && k.Mods == ui.Cmd|ui.Shift:
		a.todoDelete(t, id, true, now)
	case k.Key == ui.KeyBackspace && k.Mods == 0 && k.Text() == "":
		a.todoDelete(t, id, false, now)
	case k.Key == ui.KeyUp && k.Mods == 0:
		if i := l.index(id); i > 0 {
			l.focusOn(l.items[i-1].id, -1)
		}
	case k.Key == ui.KeyDown && k.Mods == 0:
		i := l.index(id)
		switch {
		case i < 0:
		case i+1 == l.openCount():
			l.focusOn(draftID, -1)
		case i+1 < len(l.items):
			l.focusOn(l.items[i+1].id, -1)
		}
	default:
		return false
	}
	a.changed()
	return true
}

// draftKey handles the keys of the row that adds an item.
func (a *App) draftKey(t *Tab, k ui.TextKey) bool {
	l := t.todo
	switch {
	case k.Key == ui.KeyEnter && k.Mods == 0:
		l.draft = k.Text()
		a.todoCommitDraft(t)
		k.SetText("")
	case k.Key == ui.KeyBackspace && k.Mods == 0 && k.Text() == "":
		if n := l.openCount(); n > 0 {
			l.focusOn(l.items[n-1].id, -1)
		}
	case k.Key == ui.KeyUp && k.Mods == 0:
		if n := l.openCount(); n > 0 {
			l.focusOn(l.items[n-1].id, -1)
		}
	case k.Key == ui.KeyDown && k.Mods == 0:
		if n := l.openCount(); n < len(l.items) && !l.hideDone {
			l.focusOn(l.items[n].id, -1)
		}
	default:
		return false
	}
	a.changed()
	return true
}

// todoShape is what the list's rows show: they are made anew as it changes.
type todoShape struct {
	gen      int
	hideDone bool
	ver      uint64
}

var (
	todoPanel = s.Of(s.Grow(1), s.Shrink(1), s.MinHeight(0), fillW, s.Align(s.Stretch), s.Padding(16, 48, 24, 24))
	todoRowS  = s.Of(row, s.MinHeight(36), s.Gap(8), s.Align(s.Center))
	todoInput = s.Of(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Height(32), s.FontSize(14),
		s.Background(s.Transparent), s.BorderWidth(0), s.Padding(0))
	gripS   = s.Of(row, centered, s.Width(16), s.Height(28), s.Cursor(s.CursorGrab))
	delItem = s.Of(row, centered, s.Size(28, 28), s.Radius(8), hoverChrome)
	lifted  = s.Of(s.Padding(0, 12), s.Radius(8), s.Background(p.Panel), s.BorderWidth(1), s.BorderColor(p.BtnLine),
		s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.LightDark(s.RGBA(0, 0, 0, 0.14), s.RGBA(0, 0, 0, 0.45))}),
		s.Origin(0, 0.5), s.Scale(dragScale), s.Rotate(dragTilt), s.Cursor(s.CursorGrabbing), s.ZIndex(1))
)

// todoView is the body of a to-do tab: its open items, the row that adds
// one, then the Done group.
func (a *App) todoView(t *Tab) {
	c := ui.Current()
	l := a.todoOf(t)
	if l.draftIn == nil {
		l.draftIn = ui.NewSignal(l.draft)
	}
	if l.asked == nil {
		l.asked = ui.NewSignal(0)
	}
	ui.Watch(l.draftIn.Get, func(v, _ string) {
		if v != l.draft {
			l.draft = v
			a.writeTodo(t)
		}
	})
	// The list follows its buffer: a version restored, an undo. A to-do
	// tab mounts no editor, whose edits would wake the bindings; whatever
	// sets the buffer tells the app (a.changed), which this follows.
	ui.Watch(func() uint64 { a.follow(); return t.buf().Version() }, func(v, _ uint64) {
		if v != l.ver {
			l.read(t.Body(), v)
			a.changed()
		}
	})
	// Asked for the editor's focus, the list gives it to the add row.
	ui.Watch(func() bool { a.follow(); return a.focusEditor && !a.switcher.open }, func(want, _ bool) {
		if want {
			a.focusEditor = false
			l.focusOn(draftID, -1)
		}
	})
	ui.ScrollView().Style(todoPanel).Role(ui.RoleTabPanel).Label(func() string { a.follow(); return tabTitle(t) }).Children(func() {
		ui.DynamicOn(func() todoShape { a.follow(); return todoShape{l.gen, l.hideDone, l.ver} }, func(todoShape) {
			k := l.openCount()
			open, done := l.items[:k], l.items[k:]
			a.todoOpenRows(c, t, open)
			a.todoDraftRow(t)
			if len(done) == 0 {
				return
			}
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(16, 0, 4, 24)).Children(func() {
				chev := iconChevDown
				if l.hideDone {
					chev = iconChevRight
				}
				label := locales.TodoDoneGroup(len(done))
				ui.ButtonBase().Style(row, s.Gap(8), s.Align(s.Center), s.Height(28), s.Padding(0, 8, 0, 0)).
					Label(label).Expanded(!l.hideDone).Children(func() {
					ui.Icon(chev).Style(s.Size(14, 14), muted)
					ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(s.Medium), muted, tnum)
				}).OnClick(func() {
					l.hideDone = !l.hideDone
					a.changed()
				})
				ui.Spacer()
				ui.ButtonBase().Style(s.Height(28), s.Padding(0, 8), s.Radius(8), s.Justify(s.Center), hoverChrome).
					Label(locales.TodoClearDone()).Children(func() {
					ui.Text(locales.TodoClearDone()).Style(s.FontSize(12), muted)
				}).OnClick(func() { a.TodoClearDone(t, a.now()) })
			})
			if l.hideDone {
				return
			}
			for _, it := range done {
				a.todoRow(c, t, it, rowDone)
			}
		})
	})
}

// todoOpenRows makes the open items. While one is dragged, it lifts over
// the others where the pointer holds it, and the others part around a
// line where it would drop.
func (a *App) todoOpenRows(c *ui.Context, t *Tab, open []*todoItem) {
	l := t.todo
	if l.rows == nil {
		l.rows = map[int]ui.Element{}
	}
	var col ui.Element
	col = ui.Column().Style(s.Align(s.Stretch), s.Position(s.Relative)).Role(ui.RoleList).Label(locales.TodoListLabel()).Ref(&col)
	l.col = col
	col.Children(func() {
		for j, it := range open {
			// The line where the lifted item would drop, before this row.
			ui.Box().Style(dropLine).AccessHidden(true).Hidden(func() bool {
				a.follow()
				d := l.drag
				return d == nil || !d.active || d.to != a.dropSlot(l, open, j)
			})
			a.todoRow(c, t, it, rowOpen)
		}
		ui.Box().Style(dropLine).AccessHidden(true).Hidden(func() bool {
			a.follow()
			d := l.drag
			return d == nil || !d.active || d.to != len(open)-1
		})
	})
	// Escape puts a lifted item back.
	ui.Shortcut(0, ui.KeyEscape, func() {
		if d := l.drag; d != nil && d.active {
			d.active, d.cancel = false, true
			a.changed()
		}
	})
}

var dropLine = s.Of(s.Height(2), s.Margin(0, 0, 0, 48), s.Radius(1), s.Background(p.DropLine))

// dropSlot is where the line before open row j stands among the rows other
// than the lifted one.
func (a *App) dropSlot(l *todoList, open []*todoItem, j int) int {
	d := l.drag
	from := -1
	for i, it := range open {
		if it.id == d.id {
			from = i
		}
	}
	if from >= 0 && j > from {
		return j - 1
	}
	return j
}

// todoGrip follows the pointer on an item's grip: a press holds the item,
// a move of a few DIPs lifts it, and letting go drops it where the line
// shows.
func (a *App) todoGrip(t *Tab, it *todoItem, rowEl *ui.Element) func(ui.PointerEvent) {
	l := t.todo
	return func(ev ui.PointerEvent) {
		d := l.drag
		y := ev.Window.Y
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			b := rowEl.LayoutBounds()
			l.drag = &todoDrag{id: it.id, pressY: y, grab: y - b.Y, h: b.H, to: -1}
		case ui.PointerMove:
			if d == nil || d.id != it.id || d.cancel {
				return
			}
			if !d.active && abs32(y-d.pressY) > dragSlop {
				d.active = true
			}
			if d.active {
				d.y = y - d.grab
				d.to = a.dropTarget(l, it.id, d.y+d.h/2)
			}
			a.changed()
		case ui.PointerRelease, ui.PointerCancel:
			if d == nil || d.id != it.id {
				return
			}
			l.drag = nil
			if d.active && d.to >= 0 && ev.Kind == ui.PointerRelease {
				from := l.index(it.id)
				to := d.to
				if to >= from {
					to++ // counted among the others, without it
				}
				l.reorder([]int{from}, to)
				l.focusOn(0, 0)
				a.reshape(t)
				return
			}
			a.changed()
		}
	}
}

// dropTarget is where a lifted item whose middle is at mid would go: before
// the first other open row whose middle is below it.
func (a *App) dropTarget(l *todoList, id int, mid float32) int {
	k := l.openCount()
	j := 0
	for _, it := range l.items[:k] {
		if it.id == id {
			continue
		}
		if b, ok := l.rowBox(it.id); ok && mid < b.Y+b.H/2 {
			return j
		}
		j++
	}
	return j
}

func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

// How an item shows.
type rowKind int

const (
	rowOpen rowKind = iota // in the open group
	rowDone                // in the Done group
)

// todoRow makes an item: its grip, its check box, its text and, under the
// pointer, the button that deletes it.
func (a *App) todoRow(c *ui.Context, t *Tab, it *todoItem, kind rowKind) {
	l := t.todo
	id := it.id
	isLifted := func() bool { a.follow(); d := l.drag; return d != nil && d.active && d.id == id }
	dragging := func() bool { a.follow(); d := l.drag; return d != nil && d.active }
	var rowEl ui.Element
	r := ui.Row().Group().Style(todoRowS, s.Position(s.Relative)).Ref(&rowEl)
	if kind == rowOpen {
		r.Style(s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
			s.Background(func() s.Color {
				a.follow()
				if it.fresh && a.now().Before(l.freshUntil) {
					return a.acc().Sel
				}
				return s.Transparent
			}),
			// The lifted row leaves the list and follows the pointer over
			// it, smaller and tilted; the others part around the line.
			s.When(isLifted, lifted, s.Position(s.Absolute), s.Left(64), s.Width(560)),
			s.Top(func() s.Length {
				a.follow()
				if d := l.drag; d != nil && d.active && d.id == id && l.col.Valid() {
					return s.Px(d.y - l.col.LayoutBounds().Y)
				}
				return s.Px(0)
			}),
			s.Y(func() float32 {
				a.follow()
				d := l.drag
				if d == nil || !d.active || d.id == id {
					return 0
				}
				return partShift(l, id)
			}))
		l.rows[id] = rowEl
		ui.OnCleanup(func() {
			if l.rows[id] == rowEl {
				delete(l.rows, id)
			}
		})
	}
	r.Children(func() {
		grip := ui.Box().Style(gripS, s.Opacity(0), s.GroupHover(s.Opacity(1)), s.When(isLifted, s.Opacity(1))).AccessHidden(true)
		if kind == rowDone {
			grip.Style(s.Cursor(s.CursorDefault), s.GroupHover(s.Opacity(0)))
		} else {
			grip.OnPointer(a.todoGrip(t, it, &rowEl))
		}
		grip.Children(func() {
			ui.Icon(iconGrip).Style(s.Size(10, 14), faint)
		})
		done := ui.NewSignal(it.done)
		ui.Watch(done.Get, func(v, _ bool) {
			if v != it.done {
				// The item is checked in place; it moves between the
				// groups once it has settled.
				it.done = v
				a.todoChecked(t, it, a.now())
			}
		})
		ui.Checkbox(done, "").Label(locales.TodoCheckLabel(it.text)).Style(s.Margin(0, 4, 0, 0))
		in := ui.TextInput(it.input()).OnTextKey(func(k ui.TextKey) bool { return a.itemKey(t, id, k) }).
			OnPaste(func(text string) bool { return a.todoPaste(t, id, text, a.now()) })
		in.Style(todoInput, s.TextColor(p.Text)).Label(locales.TodoItemLabel())
		if it.done {
			// A text input draws no strikethrough: a done item shows its
			// text struck through over the input, which the pointer goes
			// through to, until it takes the focus to edit.
			in.Style(s.TextColor(s.Transparent), s.FocusWithin(s.TextColor(p.Muted)))
			ui.Row().Style(s.Position(s.Absolute), s.Left(52), s.Right(36), s.Top(0), s.Bottom(0), s.Align(s.Center)).
				PassThrough(true).AccessHidden(true).Hidden(in.Focused).Children(func() {
				ui.Text(it.input()).Style(s.FontSize(14), s.TextColor(p.Muted), s.Strikethrough(true), shrinkText)
			})
		}
		ui.Watch(it.input().Get, func(v, _ string) {
			if v != it.text {
				it.text = v
				it.fresh = false
				a.writeTodo(t)
			}
		})
		a.focusWhenAsked(l, id, in, func() string { return it.text })
		ui.ButtonBase().Style(delItem, s.Opacity(0), s.GroupHover(s.Opacity(1)), s.When(dragging, s.Opacity(0))).
			Label(locales.TodoDeleteItem()).
			Tooltip(locales.TodoDeleteItem() + "  " + todoKey("CmdOrCtrl+Shift+Backspace")).Children(func() {
			ui.Icon(iconClose).Style(s.Size(14, 14), muted)
		}).OnClick(func() { a.todoDelete(t, id, true, a.now()) })
	})
}

// rowBox returns where open row id was laid out, before any pose moved it.
func (l *todoList) rowBox(id int) (ui.Rect, bool) {
	el, ok := l.rows[id]
	if !ok || !el.Valid() {
		return ui.Rect{}, false
	}
	return el.LayoutBounds(), true
}

// partShift is how far row id moves aside from the drop line: those next to
// it the most, those further less.
func partShift(l *todoList, id int) float32 {
	d := l.drag
	k := l.openCount()
	j := 0
	for _, it := range l.items[:k] {
		if it.id == d.id {
			continue
		}
		if it.id == id {
			if j < d.to {
				return -dragPart * float32(math.Pow(dragFalloff, float64(d.to-1-j)))
			}
			return dragPart * float32(math.Pow(dragFalloff, float64(j-d.to)))
		}
		j++
	}
	return 0
}

// focusWhenAsked gives the input of item id the focus as the list asks for
// it (todoList.focusOn), with the caret where it asks.
func (a *App) focusWhenAsked(l *todoList, id int, in *ui.TextInputElement, text func() string) {
	c := ui.Current()
	ui.Watch(func() [2]int { a.follow(); return [2]int{l.focus, l.asked.Get()} }, func(f, _ [2]int) {
		if f[0] != id {
			return
		}
		caret := l.caret
		l.focus = 0
		c.After(0, func() {
			in.Focus()
			switch {
			case caret == -1:
				n := utf8.RuneCountInString(text())
				in.SetTextSelection(n, n)
			case caret >= 0:
				in.SetTextSelection(caret, caret)
			}
		})
	})
}

// todoDraftRow is the row that adds an item: a dashed box and an input.
func (a *App) todoDraftRow(t *Tab) {
	l := t.todo
	ui.Row().Style(todoRowS, s.Padding(0, 0, 0, 24)).Children(func() {
		ui.Box().Style(s.Size(14, 14), s.Margin(1, 5, 1, 1), s.Radius(4), s.BorderWidth(1.5), s.BorderColor(p.Dashed),
			s.BorderStyle(s.Dashed)).AccessHidden(true)
		in := ui.TextInput(l.draftIn).Placeholder(locales.TodoAddPlaceholder()).
			OnTextKey(func(k ui.TextKey) bool { return a.draftKey(t, k) }).
			OnPaste(func(text string) bool { return a.todoPaste(t, draftID, text, a.now()) })
		in.Style(todoInput, s.TextColor(p.Text)).Label(locales.TodoAddLabel())
		a.focusWhenAsked(l, draftID, in, func() string { return l.draft })
	})
}

// todoKey shows an accelerator as the status bar's hints write it.
func todoKey(acc string) string {
	s := keys.Display(acc, runtime.GOOS)
	if runtime.GOOS == "darwin" {
		return s
	}
	return strings.NewReplacer("ENTER", "Enter", "BACKSPACE", "Backspace", "UP", "↑", "DOWN", "↓").Replace(s)
}

func todoHints() string {
	move := todoKey("Alt+Up") + "↓"
	if runtime.GOOS != "darwin" {
		move = "Alt+↑↓"
	}
	return locales.TodoHints(todoKey("Enter"), todoKey("CmdOrCtrl+Enter"), move, todoKey("CmdOrCtrl+Shift+Backspace"))
}
