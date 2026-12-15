package appui

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/redact"
	"github.com/momaek/lastab/internal/search"
	"github.com/momaek/lastab/internal/store"
	"github.com/momaek/lastab/internal/theme"
	"github.com/momaek/lastab/internal/ui/keys"
	"github.com/momaek/lastab/locales"
)

// LibraryLimit is the most results the library shows.
const LibraryLimit = 300

// monoFont is the monospaced text of lists and previews: JetBrains Mono,
// Chinese falling back to the system's, without ligatures.
const monoFont = theme.MonoFamily

// previewMax is the most bytes of a body the preview lays out.
const previewMax = 20000

// Filter choices; 0 is "all" in each.
const (
	timeAll = iota
	timeToday
	time7Days
	time30Days
	timeCustom // from and to, whole days
)

const (
	scopeAll = iota
	scopeOpen
	scopeClosed
)

const (
	kindAll = iota
	kindText
	kindTodo
)

// library is All snippets and search (Cmd+K): a page over the editor that
// finds every snippet, closed ones too, and opens, copies or deletes it.
type library struct {
	open   bool
	query  *ui.Signal[string]
	when   int
	scope  int
	kind   int
	items  []libItem
	total  int
	sel    int
	loaded bool

	stale   bool
	gen     int
	cancel  context.CancelFunc
	reveal  bool
	confirm bool
	// focus asks for the search field to take the focus.
	focus bool

	// from and to are the days of the custom time range, inclusive;
	// draftFrom and draftTo what its popover shows until applied.
	from, to           time.Time
	draftFrom, draftTo time.Time
	rangeOpen          bool

	// rows are the list's rows: a header for each day, then its results.
	rows []libRow
	// scrollTo shows the selected row once, wherever it is, as after a
	// query restores the selection further down.
	scrollTo bool
}

// libRow is a row of the result list: a day's header, or a result.
type libRow struct {
	header string
	item   int // index in items; -1 for a header
	key    string
}

// group lays the results out under the days they were edited. The results
// are in order of their last edit, so each day comes once.
func (l *library) group(now time.Time, loc string) {
	l.rows = l.rows[:0]
	day := ""
	for i := range l.items {
		if d := dayLabel(now, l.items[i].ModifiedAt, loc); d != day {
			day = d
			l.rows = append(l.rows, libRow{header: d, item: -1, key: fmt.Sprint("day:", len(l.rows))})
		}
		l.rows = append(l.rows, libRow{item: i, key: l.items[i].ID})
	}
}

// rowOf returns the row showing result i.
func (l *library) rowOf(i int) int {
	for r, row := range l.rows {
		if row.item == i {
			return r
		}
	}
	return 0
}

type libItem struct {
	search.Result
	versions int
}

func (l *library) queryText() string {
	if l.query == nil {
		return ""
	}
	return l.query.Peek()
}

func (l *library) filtered() bool {
	return l.when != timeAll || l.scope != scopeAll || l.kind != kindAll
}

func (l *library) options(now time.Time) store.ListOptions {
	o := store.ListOptions{Limit: LibraryLimit}
	switch l.when {
	case timeToday:
		o.Since = startOfDay(now)
	case time7Days:
		o.Since = now.AddDate(0, 0, -7)
	case time30Days:
		o.Since = now.AddDate(0, 0, -30)
	case timeCustom:
		o.Since = startOfDay(l.from)
		o.Until = startOfDay(l.to).AddDate(0, 0, 1)
	}
	switch l.scope {
	case scopeOpen:
		o.OpenOnly = true
	case scopeClosed:
		o.ClosedOnly = true
	}
	switch l.kind {
	case kindText:
		o.Kind = store.KindText
	case kindTodo:
		o.Kind = store.KindTodo
	}
	return o
}

func (l *library) selected() *libItem {
	if l.sel < 0 || l.sel >= len(l.items) {
		return nil
	}
	return &l.items[l.sel]
}

func (l *library) move(d int) {
	if len(l.items) == 0 {
		return
	}
	l.sel = min(max(l.sel+d, 0), len(l.items)-1)
	l.scrollTo = true
	l.reveal, l.confirm = false, false
}

// OpenLibrary shows All snippets, writing unsaved bodies first so the
// search sees them.
func (a *App) OpenLibrary() {
	a.FlushAll()
	a.switcher.open = false
	l := &a.lib
	l.open, l.query, l.sel, l.stale, l.focus = true, ui.NewSignal(""), 0, true, true
	l.reveal, l.confirm = false, false
	a.refresh(time.Now())
	a.changed()
}

// ToggleLibrary shows or hides All snippets, as Cmd+K does.
func (a *App) ToggleLibrary() {
	if a.lib.open {
		a.CloseLibrary()
		return
	}
	a.OpenLibrary()
}

// CloseLibrary goes back to the editor.
func (a *App) CloseLibrary() {
	if l := &a.lib; l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	a.lib.open = false
	a.Resort()
	a.focusEditor = true
	a.changed()
}

// LibraryOpen reports whether All snippets shows.
func (a *App) LibraryOpen() bool { return a.lib.open }

// requery runs the query again with what the page shows now.
func (a *App) requery() {
	a.lib.stale = true
	a.refresh(time.Now())
	a.changed()
}

// refresh runs the query when it changed, cancelling the one before.
func (a *App) refresh(now time.Time) {
	l := &a.lib
	if !l.stale || !l.open {
		return
	}
	l.stale = false
	if l.cancel != nil {
		l.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	l.gen++
	gen, q, o := l.gen, l.queryText(), l.options(now)
	keep := ""
	if it := l.selected(); it != nil {
		keep = it.ID
	}
	st := a.d.Service.Store
	a.async(func() func() {
		res, err := search.Searcher{Store: st}.Query(ctx, q, o)
		if err != nil {
			if ctx.Err() == nil {
				a.d.Log.Error("search", "err", err)
			}
			return nil
		}
		ids := make([]string, len(res))
		for i, r := range res {
			ids[i] = r.ID
		}
		counts, _ := st.VersionCounts(ctx, ids)
		total, _ := st.Count(ctx)
		return func() {
			if gen != l.gen {
				return // a newer query is on its way
			}
			// Relevance chose which results come back; they show in order
			// of their last edit, as the page says, grouped by day.
			slices.SortStableFunc(res, func(x, y search.Result) int { return y.ModifiedAt.Compare(x.ModifiedAt) })
			l.items = l.items[:0]
			for _, r := range res {
				l.items = append(l.items, libItem{r, counts[r.ID]})
			}
			l.total, l.loaded = total, true
			l.sel = 0
			for i, it := range l.items {
				if it.ID == keep && q == "" {
					l.sel = i
				}
			}
			l.group(time.Now(), i18n.Locale())
			l.scrollTo = l.sel > 0
		}
	})
}

// OpenSelected opens the selected snippet in a tab, or switches to its tab.
func (a *App) OpenSelected() {
	it := a.lib.selected()
	if it == nil {
		return
	}
	a.openSnippet(it.ID)
}

func (a *App) openSnippet(id string) {
	a.CloseLibrary()
	for i, t := range a.tabs {
		if t.id == id {
			a.Activate(i)
			return
		}
	}
	a.leave(a.Active())
	a.async(func() func() {
		sn, err := a.d.Service.Open(a.ctx(), id)
		if err != nil {
			a.d.Log.Error("open snippet", "err", err)
			return nil
		}
		return func() {
			// A blank tab with nothing typed gives its place to the snippet.
			if cur := a.Active(); cur.id == "" && cur.buf().Len() == 0 && len(a.tabs) == 1 {
				a.tabs = a.tabs[:0]
			}
			t := a.tabFor(sn)
			t.touchedAt = time.Now()
			a.tabs = append(a.tabs, t)
			a.active = len(a.tabs) - 1
			a.Resort()
			a.focusEditor = true
			a.persistOrder()
			if a.pendingHistory == sn.ID {
				a.pendingHistory = ""
				a.OpenHistory()
			}
		}
	})
}

// HistoryOfSelected opens the selected snippet with its version history.
func (a *App) HistoryOfSelected() {
	it := a.lib.selected()
	if it == nil {
		return
	}
	a.pendingHistory = it.ID
	a.openSnippet(it.ID)
	if a.pendingHistory != "" && a.Active().id == it.ID { // it was open already
		a.pendingHistory = ""
		a.OpenHistory()
	}
}

// CopySelected copies the selected snippet's body exactly.
func (a *App) CopySelected(now time.Time) {
	it := a.lib.selected()
	if it == nil {
		return
	}
	if a.d.Clipboard != nil {
		a.d.Clipboard.WriteText(it.Body)
	}
	a.markCopied(now)
}

// DeleteSelected deletes the selected snippet for good, with its versions.
func (a *App) DeleteSelected() {
	it := a.lib.selected()
	if it == nil {
		return
	}
	id := it.ID
	a.lib.confirm = false
	a.lib.items = slices.Delete(a.lib.items, a.lib.sel, a.lib.sel+1)
	a.lib.total--
	a.lib.sel = min(a.lib.sel, max(len(a.lib.items)-1, 0))
	a.lib.group(time.Now(), i18n.Locale())
	if i := slices.IndexFunc(a.tabs, func(t *Tab) bool { return t.id == id }); i >= 0 {
		a.tabs = slices.Delete(a.tabs, i, i+1)
		if len(a.tabs) == 0 {
			a.tabs = []*Tab{a.blankTab(store.KindText)}
		}
		if a.active >= i && a.active > 0 {
			a.active--
		}
		a.active = min(a.active, len(a.tabs)-1)
	}
	a.changed()
	a.async(func() func() {
		if err := a.d.Service.Delete(a.ctx(), id); err != nil {
			a.d.Log.Error("delete", "err", err)
		}
		return func() { a.requery() }
	})
}

// selectResult selects result i, as a click on its row does.
func (a *App) selectResult(i int) {
	l := &a.lib
	l.sel = i
	l.reveal, l.confirm = false, false
	a.changed()
}

var (
	libResults = s.Of(s.Width(472), s.NoShrink(true), s.Align(s.Stretch), s.BorderWidth(0, 1, 0, 0), s.BorderColor(p.Line))
	libPreview = s.Of(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Align(s.Stretch))
)

func (a *App) libraryView() {
	l := &a.lib
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(p.Bg)).Children(func() {
		a.libraryHeader()
		a.librarySearch()
		ui.Row().Style(s.Grow(1), s.Align(s.Stretch)).Children(func() {
			ui.Column().Style(libResults).Children(func() {
				ui.Show(func() bool { a.follow(); return l.loaded && len(l.items) == 0 }, a.libraryEmpty, a.libraryList)
			})
			ui.Column().Style(libPreview).Children(func() {
				ui.DynamicOn(func() string {
					a.follow()
					if it := l.selected(); it != nil {
						return it.ID
					}
					return ""
				}, func(id string) {
					if id == "" {
						ui.Column().Style(s.Grow(1), s.Background(p.Sunken), centered, s.Padding(32)).Children(func() {
							ui.Text(locales.NoPreview()).Style(s.FontSize(12.5), muted)
						})
						return
					}
					a.libraryPreview(id)
				})
			})
		})
	})
}

var backBtn = s.Of(row, s.Gap(8), s.Align(s.Center), s.Height(28), s.Padding(0, 12), s.Radius(8),
	s.BorderWidth(1), s.BorderColor(p.BtnLine), hoverBadge)

// pageHeader is the title bar of a full page: its title, and Back.
func (a *App) pageHeader(title string, back func()) {
	bar := titleBarRoom()
	ui.Row().Style(row, s.Height(headerHeight(bar)), s.Padding(func() s.Edges {
		b := bar.Get()
		return s.Pad(0, b.Right+8, 0, b.Left+16)
	}), s.Gap(16), s.Align(s.Center), s.Background(p.Chrome), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.ChromeLine)).
		DragWindow().Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Semibold)).Role(ui.RoleHeading)
		ui.Spacer()
		ui.ButtonBase().Style(backBtn).Label(locales.BackToEditor()).Children(func() {
			ui.Text(locales.BackToEditor()).Style(s.FontSize(12), s.TextColor(p.Text))
			ui.Text(keyName("esc")).Style(s.FontSize(12), muted)
		}).OnClick(back)
	})
}

func (a *App) libraryHeader() { a.pageHeader(locales.AllSnippets(), a.CloseLibrary) }

// keyName writes a key as the platform does: esc and ↵ on macOS, Esc and
// Enter elsewhere.
func keyName(k string) string {
	mac := runtime.GOOS == "darwin"
	switch k {
	case "esc":
		if mac {
			return "esc"
		}
		return "Esc"
	case "enter":
		if mac {
			return "↵"
		}
		return "Enter"
	case "alt":
		if mac {
			return "⌥"
		}
		return "Alt"
	}
	return k
}

var searchBox = s.Of(row, s.Height(40), s.Gap(8), s.Align(s.Center), s.Padding(0, 12), s.BorderWidth(1.5), s.Radius(8), s.Background(p.Bg))

func (a *App) librarySearch() {
	l := &a.lib
	ui.Column().Style(s.Gap(12), s.Padding(16, 20, 12, 20), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Line)).Children(func() {
		ui.Row().Style(searchBox, s.BorderColor(a.accentOf(func(x accentShades) s.Color { return x.Accent }))).Role(ui.RoleSearch).Children(func() {
			ui.Icon(iconSearch).Style(s.Size(16, 16), muted)
			in := ui.TextInput(l.query).Placeholder(locales.SearchPlaceholder())
			in.Style(s.Grow(1), s.Shrink(1), s.FontSize(14), mono, s.Background(s.Transparent), s.BorderWidth(0), s.Padding(0)).
				Label(locales.SearchAll()).Role(ui.RoleComboBox).HasPopup(ui.PopupListBox).AutoFocus()
			ui.Watch(l.query.Get, func(q, prev string) {
				if q == prev {
					return
				}
				l.reveal, l.confirm = false, false
				a.requery()
			})
			in.OnShortcut(0, ui.KeyDown, func() { l.move(1); a.changed() })
			in.OnShortcut(0, ui.KeyUp, func() { l.move(-1); a.changed() })
			in.OnSubmit(a.OpenSelected)
			ui.Text(func() string {
				a.follow()
				l.query.Get()
				if !l.loaded {
					return ""
				}
				if strings.TrimSpace(l.queryText()) != "" || l.filtered() {
					return locales.MatchCount(len(l.items), l.total)
				}
				return locales.TotalCount(l.total)
			}).Style(s.FontSize(12), muted, tnum).Role(ui.RoleStatus)
		})
		ui.Row().Style(s.Wrap(true), s.GapX(20), s.GapY(8), s.Align(s.Center)).Children(func() {
			a.chipsWith(locales.FilterTime(), &l.when, a.customRangeChip,
				locales.OptAll(), locales.OptToday(), locales.Opt7Days(), locales.Opt30Days())
			a.chips(locales.FilterScope(), &l.scope, locales.OptAll(), locales.OptOpen(), locales.OptClosed())
			a.chips(locales.FilterKind(), &l.kind, locales.OptAll(), locales.OptText(), locales.OptTodo())
			ui.Spacer()
			ui.Text(locales.SortedByEdit()).Style(s.FontSize(12.5), muted)
		})
	})
}

var (
	chip    = s.Of(s.Height(28), s.Padding(0, 12), s.Radius(14), s.BorderWidth(1), s.Justify(s.Center))
	chipOn  = s.Of(s.Background(p.InvBg), s.BorderColor(p.InvBg), s.TextColor(p.InvText), s.Hover(s.Background(p.InvBg)))
	chipOff = s.Of(s.Background(p.Btn), s.BorderColor(p.BtnLine), s.TextColor(p.Text),
		s.Hover(s.Background(p.Chrome), s.BorderColor(p.BtnLine)))
)

// chips is a group of pill buttons choosing one value.
func (a *App) chips(label string, value *int, opts ...string) {
	a.chipsWith(label, value, nil, opts...)
}

// chipsWith is chips with more made after the options, in the group.
func (a *App) chipsWith(label string, value *int, extra func(), opts ...string) {
	ui.Row().Style(s.Gap(4), s.Align(s.Center)).Role(ui.RoleRadioGroup).Label(label).Children(func() {
		ui.Text(label).Style(s.FontSize(12.5), muted, s.Margin(0, 4, 0, 0))
		for i, o := range opts {
			on := func() bool { a.follow(); return *value == i }
			ui.ButtonBase().Style(chip, chipOff, s.When(on, chipOn)).Role(ui.RoleRadio).Checked(on).Label(o).Children(func() {
				ui.Text(o).Style(s.FontSize(12.5))
			}).OnClick(func() {
				if *value == i {
					return
				}
				*value = i
				a.lib.sel = 0
				a.lib.focus = true
				a.requery()
			})
		}
		if extra != nil {
			extra()
		}
	})
}

var popPanel = s.Of(s.Gap(12), s.Padding(16), s.Radius(12), s.Background(p.Panel), s.BorderWidth(1), s.BorderColor(p.BtnLine),
	s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.14)}))

// customRangeChip is the last time chip: "Custom…", or the range chosen,
// which a popover of two dates sets.
func (a *App) customRangeChip() {
	l := &a.lib
	on := func() bool { a.follow(); return l.when == timeCustom }
	open := ui.NewSignal(false)
	ui.Watch(func() bool { a.follow(); return l.rangeOpen }, func(v, _ bool) { open.Set(v) })
	ui.Watch(open.Get, func(v, _ bool) {
		if v != l.rangeOpen {
			l.rangeOpen = v
			a.changed()
		}
	})
	var b ui.Element
	b = ui.ButtonBase().Style(chip, chipOff, s.When(on, chipOn)).Role(ui.RoleRadio).Checked(on).
		Label(locales.OptCustom()).HasPopup(ui.PopupDialog).Expanded(open).Ref(&b).Children(func() {
		ui.Text(func() string {
			if on() {
				return i18n.FormatDateRange(i18n.Locale(), l.from, l.to, i18n.DateOptions{Skeleton: "MMMd"})
			}
			return locales.OptCustom()
		}).Style(s.FontSize(12.5), tnum)
	}).OnClick(func() {
		today := startOfDay(time.Now())
		l.draftFrom, l.draftTo = today.AddDate(0, 0, -7), today
		if l.when == timeCustom {
			l.draftFrom, l.draftTo = l.from, l.to
		}
		l.rangeOpen = !l.rangeOpen
		a.changed()
	})
	ui.PopoverBase(b, open, func(panel ui.Element) {
		panel.Style(popPanel).Role(ui.RoleDialog).Label(locales.OptCustom())
		panel.Children(func() {
			from, to := ui.NewSignal(l.draftFrom), ui.NewSignal(l.draftTo)
			ui.Watch(from.Get, func(v, _ time.Time) { l.draftFrom = v })
			ui.Watch(to.Get, func(v, _ time.Time) { l.draftTo = v })
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(locales.RangeFrom()).Style(s.FontSize(12.5), muted)
				ui.DateInput(from).Label(locales.RangeFrom())
				ui.Text(locales.RangeTo()).Style(s.FontSize(12.5), muted)
				ui.DateInput(to).Label(locales.RangeTo())
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				a.outlineButton(locales.Cancel(), "").OnClick(func() {
					l.rangeOpen = false
					a.changed()
				})
				ui.PrimaryButton(locales.Apply()).OnClick(func() {
					from, to := startOfDay(l.draftFrom), startOfDay(l.draftTo)
					if to.Before(from) {
						from, to = to, from
					}
					l.from, l.to, l.when = from, to, timeCustom
					l.rangeOpen, l.sel, l.focus = false, 0, true
					a.requery()
				})
			})
		})
	})
}

var (
	resultRow = s.Of(s.Direction(s.Vertical), s.Justify(s.Start), s.NoShrink(false), s.Align(s.Stretch), s.Gap(4), s.Padding(8, 12), s.Radius(8), hoverChrome)
	dayHeader = s.Of(s.FontSize(11.5), s.FontWeight(s.Semibold), muted, s.Padding(8, 12, 4, 12), s.Background(p.Bg))
)

func (a *App) libraryList() {
	l := &a.lib
	c := ui.Current()
	rows := ui.NewMemoFunc(func() []libRow { a.follow(); return append([]libRow(nil), l.rows...) }, nil)
	exact := func() bool { return c.Modifiers()&ui.Alt != 0 }
	// A virtual list: only the rows in view are made, so 300 results lay
	// out as fast as ten.
	list := ui.List(rows, func(r libRow) string { return r.key }, func(r libRow, _ ui.ListRow) {
		if r.item < 0 {
			ui.Text(r.header).Style(dayHeader).AccessHidden(true)
			return
		}
		a.libraryRow(r.item, exact)
	}).Header(func(r libRow) bool { return r.item < 0 }).
		RowLabel(func(r libRow) string {
			if r.item >= 0 && r.item < len(l.items) {
				return listTitle(l.items[r.item].Snippet)
			}
			return r.header
		}).Style(s.Grow(1), s.Shrink(1), s.Padding(8)).Role(ui.RoleListBox).Label(locales.AllSnippets())
	// The selected row shows as the selection moves by the keys, or as a
	// query restores it further down.
	ui.Watch(func() int { a.follow(); return l.sel }, func(int, int) {
		if !l.scrollTo {
			return
		}
		l.scrollTo = false
		r := l.rowOf(l.sel)
		c.After(0, func() { list.ScrollTo(r, 0) })
	})
	ui.Text(func() string {
		if exact() {
			return locales.LibraryHintExact(keyName("enter"), keyName("alt"))
		}
		return locales.LibraryHint(keyName("enter"), keyName("alt"))
	}).Style(small115, muted, s.Padding(8, 20), s.SingleLine(true))
}

func (a *App) libraryRow(i int, exact func() bool) {
	l := &a.lib
	it := func() *libItem {
		if i < len(l.items) {
			return &l.items[i]
		}
		return &libItem{}
	}
	sel := func() bool { a.follow(); return i == l.sel }
	snap := it().Snippet
	ui.ButtonBase().Style(resultRow, s.When(sel, s.Hover()), s.Background(func() s.Color {
		if sel() {
			return a.acc().Sel
		}
		return s.Transparent
	})).Role(ui.RoleOption).AccessSelected(sel).PositionInSet(i+1, len(l.items)).
		Label(func() string { a.follow(); return it().Title }).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks >= 2 {
				a.selectResult(i)
				a.OpenSelected()
			}
		}).
		OnClick(func() { a.selectResult(i) }).
		Children(func() {
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				icon := iconText
				if snap.Kind == store.KindTodo {
					icon = iconTodo
				}
				ui.Icon(icon).Style(s.Size(13, 13), muted)
				ui.Text(func() string { a.follow(); return listTitle(it().Snippet) }).
					Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.TextColor(p.Text), shrinkText)
				if !snap.Open {
					ui.Text(locales.ClosedBadge()).Style(s.FontSize(11), muted, s.Background(p.Badge), s.Radius(4), s.Padding(0, 4))
				}
				ui.Spacer()
				ui.Text(func() string {
					now, loc := time.Now(), i18n.Locale()
					if exact() {
						return exactTime(now, snap.ModifiedAt, loc)
					}
					return relTime(now, snap.ModifiedAt, loc)
				}).Style(s.FontSize(12), muted, tnum, s.NoWrap(true))
			})
			preview := oneLine(it().Preview)
			ui.Spans(func() []ui.Span {
				a.follow()
				return marked(preview, search.Highlights(preview, l.queryText()))
			}).Style(s.FontSize(12), mono, s.LineHeight(1.5), muted, s.SingleLine(true))
			created := locales.CreatedLine(exactTime(time.Now(), snap.CreatedAt, i18n.Locale()), it().versions)
			if snap.Kind == store.KindTodo {
				created += " · " + locales.TodoKind()
			}
			ui.Text(created).Style(small115, muted, tnum)
		})
}

func listTitle(sn store.Snippet) string {
	if sn.Title != "" {
		return sn.Title
	}
	return locales.Untitled(sn.CreatedAt.Local().Format("15:04"))
}

// oneLine joins a preview's lines for a single-line row.
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.ReplaceAll(s, "\r", " ")
}

var markSpan = s.Of(s.Background(p.Mark), s.TextColor(p.MarkText), s.Radius(2))

// marked splits text into spans with the ranges highlighted.
func marked(text string, hs []search.Range) []ui.Span {
	var spans []ui.Span
	last := 0
	for _, h := range hs {
		if h.Start < last || h.End > len(text) {
			continue
		}
		if h.Start > last {
			spans = append(spans, ui.Span{Text: text[last:h.Start]})
		}
		spans = append(spans, ui.Span{Text: text[h.Start:h.End], Style: markSpan})
		last = h.End
	}
	if last < len(text) || len(spans) == 0 {
		spans = append(spans, ui.Span{Text: text[last:]})
	}
	return spans
}

func (a *App) libraryEmpty() {
	l := &a.lib
	ui.Column().Style(s.Grow(1), s.Gap(12), s.Padding(32), centered).Children(func() {
		ui.Icon(iconSearch).Style(s.Size(32, 32), faint)
		ui.Text(func() string {
			a.follow()
			if q := strings.TrimSpace(l.queryText()); q != "" {
				return locales.EmptyQuery(q)
			}
			return locales.EmptyNone()
		}).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextAlign(s.Center))
		ui.Text(func() string {
			a.follow()
			if l.filtered() {
				return locales.EmptyFilteredBody()
			}
			return locales.EmptyBody()
		}).Style(s.FontSize(12.5), s.LineHeight(1.5), muted, s.MaxWidth(320), s.TextAlign(s.Center))
		ui.Show(func() bool { a.follow(); return l.filtered() }, func() {
			ui.Button(locales.ClearFilters()).OnClick(func() {
				l.when, l.scope, l.kind = timeAll, scopeAll, kindAll
				l.focus = true
				a.requery()
			})
		})
	})
}

var (
	openBtn = s.Of(row, s.Gap(8), s.Align(s.Center), s.Height(32), s.Padding(0, 16), s.Radius(8))
	delBtn  = s.Of(s.Height(32), s.Padding(0, 12), s.Radius(8), s.Justify(s.Center), s.Hover(s.Background(p.DangerBg)))
	factRow = s.Of(s.FontSize(12), muted, tnum)
)

// libraryPreview is the selected snippet, id: its title and facts, its
// body masked unless revealed, and what can be done with it.
func (a *App) libraryPreview(id string) {
	l := &a.lib
	c := ui.Current()
	it := func() libItem {
		for _, x := range l.items {
			if x.ID == id {
				return x
			}
		}
		return libItem{}
	}
	shownBody := func() (string, bool) {
		body := it().Body
		truncated := len(body) > previewMax
		if truncated {
			cut := previewMax
			for cut > 0 && !utf8.RuneStart(body[cut]) {
				cut--
			}
			body = body[:cut]
		}
		shown, masked := redact.Text(body)
		if l.reveal {
			shown = body
		}
		if truncated {
			shown += "\n…"
		}
		return shown, masked
	}

	// Title, state and facts.
	ui.Column().Style(s.Gap(8), s.Padding(16, 24), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Line)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(func() bool { a.follow(); return a.renamingHere("library", id) }, func(editing bool) {
				if editing {
					a.renameField("library", id, 17)
					return
				}
				ui.Text(func() string { a.follow(); return listTitle(it().Snippet) }).
					Style(s.FontSize(17), s.FontWeight(s.Semibold), s.Shrink(1), s.MaxLines(2)).Role(ui.RoleHeading)
				a.renameButton("library", func() (string, string) { return id, it().Title })
			})
			ui.Spacer()
			if it().Open {
				ui.Text(locales.OpenInWorkspace()).Style(small115, s.TextColor(p.OkText), s.Background(p.OkBg), s.Radius(4),
					s.Padding(1, 8), s.NoWrap(true))
			}
		})
		ui.Row().Style(s.Wrap(true), s.GapX(20), s.GapY(4)).Children(func() {
			ui.Text(func() string {
				a.follow()
				return locales.Created(exactTime(time.Now(), it().CreatedAt, i18n.Locale()))
			}).Style(factRow)
			ui.Text(func() string {
				a.follow()
				now, loc, mod := time.Now(), i18n.Locale(), it().ModifiedAt
				modified := exactTime(now, mod, loc)
				if sameDay(now, mod) { // "14:36 (4 min ago)"; older ones say the date alone
					modified += " (" + relTime(now, mod, loc) + ")"
				}
				return locales.Modified(modified)
			}).Style(factRow)
			ui.Text(func() string { a.follow(); return locales.VersionsCount(it().versions) }).Style(factRow)
			ui.Text(func() string {
				a.follow()
				b := it().Body
				return locales.LinesChars(lineCount(b), utf8.RuneCountInString(b))
			}).Style(factRow)
		})
	})

	// The body, masked unless revealed, with the matches marked.
	ui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.Align(s.Stretch), s.Padding(16, 24), s.Background(p.Sunken)).Children(func() {
		ui.Spans(func() []ui.Span {
			a.follow()
			shown, _ := shownBody()
			return marked(shown, search.Highlights(shown, l.queryText()))
		}).Style(s.FontSize(12.5), mono, s.LineHeight(20.0/12.5), s.TextColor(p.Text)).PreserveSpaces().Selectable()
	})

	// Actions.
	ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center), s.Padding(12, 24), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Line)).Children(func() {
		accent := a.accentOf(func(x accentShades) s.Color { return x.Accent })
		onAccent := a.accentOf(func(x accentShades) s.Color { return x.OnAccent })
		ui.ButtonBase().Style(openBtn, s.Background(accent), s.Hover(s.Background(s.Palette.AccentHover))).
			Label(locales.OpenEdit()).KeyShortcuts(0, ui.KeyEnter).Children(func() {
			ui.Text(locales.OpenEdit()).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(onAccent))
			ui.Text(keyName("enter")).Style(s.FontSize(13), s.TextColor(onAccent), s.Opacity(0.8))
		}).OnClick(a.OpenSelected)
		a.outlineButtonOf(func() string {
			a.follow()
			if a.copied() {
				return locales.Copied()
			}
			return locales.CopyAll()
		}, keys.Display(a.Shortcuts()[keys.CopyAll], runtime.GOOS)).OnClick(func() {
			a.CopySelected(a.now())
			c.Announce(locales.CopiedAnnounce())
		})
		a.outlineButton(locales.HistoryTitle(), keys.Display(a.Shortcuts()[keys.History], runtime.GOOS)).OnClick(a.HistoryOfSelected)
		ui.Show(func() bool { a.follow(); _, masked := shownBody(); return masked || l.reveal }, func() {
			a.outlineButtonOf(func() string {
				a.follow()
				if l.reveal {
					return locales.HideSecrets()
				}
				return locales.RevealSecrets()
			}, "").OnClick(func() {
				l.reveal = !l.reveal
				a.changed()
			})
		})
		// Delete keeps to the right, on the line of the others or, when
		// they leave it no room, on a line of its own.
		ui.Row().Style(s.Grow(1), s.Justify(s.End)).Children(func() {
			confirming := func() bool { a.follow(); return l.confirm }
			var del ui.Element
			del = ui.ButtonBase().Style(delBtn, s.When(confirming, s.Background(p.DangerBg))).
				Label(locales.DeleteEllipsis()).Expanded(confirming).HasPopup(ui.PopupDialog).Ref(&del).Children(func() {
				ui.Text(locales.DeleteEllipsis()).Style(s.FontSize(13), s.TextColor(p.Danger))
			}).OnClick(func() {
				l.confirm = !l.confirm
				a.changed()
			})
			a.confirmDelete(del, it)
		})
	})
}

var confirmPanel = s.Of(s.Width(320), s.Gap(8), s.Padding(16), s.Radius(12), s.Background(p.Panel),
	s.BorderWidth(1), s.BorderColor(p.BtnLine), s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.14)}))

// confirmDelete is the confirmation anchored on Delete…: it names what goes
// and says it cannot come back.
func (a *App) confirmDelete(anchor ui.Element, it func() libItem) {
	l := &a.lib
	open := ui.NewSignal(false)
	ui.Watch(func() bool { a.follow(); return l.confirm }, func(v, _ bool) { open.Set(v) })
	ui.Watch(open.Get, func(v, _ bool) {
		if v != l.confirm {
			l.confirm = v
			a.changed()
		}
	})
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Style(confirmPanel).Role(ui.RoleAlertDialog).Label(locales.ConfirmDeleteTitle())
		panel.Children(func() {
			ui.Text(locales.ConfirmDeleteTitle()).Style(s.FontSize(13.5), s.FontWeight(s.Semibold))
			ui.Text(func() string {
				x := it()
				return locales.ConfirmDeleteBody(listTitle(x.Snippet), x.versions)
			}).Style(s.FontSize(12.5), s.LineHeight(1.5), muted)
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Margin(4, 0, 0, 0)).Children(func() {
				a.outlineButton(locales.Cancel(), "").OnClick(func() {
					l.confirm = false
					a.changed()
				})
				ui.ButtonBase().Style(s.Height(32), s.Padding(0, 12), s.Radius(8), s.Background(p.Danger), s.Justify(s.Center)).
					Label(locales.DeleteSnippet()).Children(func() {
					// InvText: white on the light danger red, the page color on the dark one.
					ui.Text(locales.DeleteSnippet()).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(p.InvText))
				}).OnClick(a.DeleteSelected)
			})
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 8})
}

func lineCount(s string) int {
	if s == "" {
		return 0
	}
	n := strings.Count(s, "\n") + strings.Count(s, "\r") - strings.Count(s, "\r\n")
	if !strings.HasSuffix(s, "\n") && !strings.HasSuffix(s, "\r") {
		n++
	}
	return n
}
