package appui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/momaek/lastab/internal/redact"
	"github.com/momaek/lastab/internal/store"
	"github.com/momaek/lastab/internal/theme"
	"github.com/momaek/lastab/locales"
)

// HistoryWidth is the width of the drawer of versions.
const HistoryWidth = 340

// History modes: the changes from the version to the current text, or the
// version's text alone.
const (
	modeDiff = iota
	modeFull
)

// history is Version history (Cmd+Y): a drawer of the active snippet's
// versions on the right, and in place of the editor, what changed from the
// selected version to the current text. A version restores with an undo.
type history struct {
	open     bool
	tab      *Tab
	versions []versionRow
	loaded   bool
	sel      int
	mode     *ui.Signal[int]
	gen      int

	diff    *editor.DiffState
	full    *editor.State
	builtID string // the version diff and full show
}

type versionRow struct {
	store.Version
	peek string // the first line it changed, masked
}

// OpenHistory shows the active snippet's versions, recording its current
// text first so the newest version is what the editor shows.
func (a *App) OpenHistory() {
	a.switcher.open = false
	t := a.Active()
	a.history = history{open: true, tab: t, mode: ui.NewSignal(modeDiff)}
	a.loadHistory(true)
	a.changed()
}

// CloseHistory goes back to the editor.
func (a *App) CloseHistory() {
	a.history = history{}
	a.focusEditor = true
	a.changed()
}

// HistoryOpen reports whether Version history shows.
func (a *App) HistoryOpen() bool { return a.history.open }

// followHistory has the history follow the active snippet.
func (a *App) followHistory() {
	if a.history.open && a.history.tab != a.Active() {
		a.history = history{open: true, tab: a.Active(), mode: ui.NewSignal(modeDiff)}
		a.loadHistory(true)
	}
}

// loadHistory reads the versions again, selecting the one before the
// current, or the current alone.
func (a *App) loadHistory(snapshot bool) {
	h := &a.history
	t := h.tab
	h.gen++
	gen := h.gen
	if t.id == "" {
		h.versions, h.loaded = nil, true
		return
	}
	if snapshot {
		a.FlushAll()
	}
	id, body := t.id, t.Body()
	svc := a.d.Service
	a.async(func() func() {
		if snapshot {
			svc.Snapshot(a.ctx(), id, body, store.ReasonPaused)
		}
		vs, err := svc.Versions(a.ctx(), id)
		if err != nil {
			a.d.Log.Error("versions", "err", err)
		}
		rows := make([]versionRow, len(vs))
		for i, v := range vs {
			prev := ""
			if i+1 < len(vs) {
				prev = vs[i+1].Body
			}
			rows[i] = versionRow{Version: v, peek: redact.String(firstChanged(prev, v.Body))}
		}
		return func() {
			if gen != h.gen || !h.open {
				return
			}
			h.versions, h.loaded = rows, true
			h.sel = min(1, max(len(rows)-1, 0))
			h.builtID = ""
		}
	})
}

// diffText is a version's text as the history shows it: masked, ending
// in a line break.
func diffText(s string) string {
	s = redact.String(s)
	if !strings.HasSuffix(s, "\n") && !strings.HasSuffix(s, "\r") {
		s += "\n"
	}
	return s
}

// firstChanged returns the first line of body that prev doesn't have.
func firstChanged(prev, body string) string {
	had := map[string]bool{}
	for _, l := range splitLines(prev) {
		had[l] = true
	}
	for _, l := range splitLines(body) {
		if strings.TrimSpace(l) != "" && !had[l] {
			return strings.TrimSpace(l)
		}
	}
	for _, l := range splitLines(body) {
		if strings.TrimSpace(l) != "" {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n")
}

func (h *history) selected() *versionRow {
	if h.sel < 0 || h.sel >= len(h.versions) {
		return nil
	}
	return &h.versions[h.sel]
}

// reasonLabel says why a version was recorded.
func (h *history) reasonLabel(i int, now time.Time, loc string) string {
	v := h.versions[i]
	if i == len(h.versions)-1 {
		return locales.ReasonFirst()
	}
	switch v.Reason {
	case store.ReasonSwitch:
		return locales.ReasonSwitch()
	case store.ReasonClose:
		return locales.ReasonClose()
	case store.ReasonCopy:
		return locales.ReasonCopy()
	case store.ReasonRestore:
		if v.RestoredFrom == "" {
			return locales.ReasonBeforeRestore()
		}
		for _, o := range h.versions {
			if o.ID == v.RestoredFrom {
				return locales.ReasonRestoredFrom(versionTime(now, o.CreatedAt, loc))
			}
		}
		return locales.ReasonRestoredFrom("")
	}
	return locales.ReasonPaused()
}

// versionTime is a version's time: the clock today, else the date too.
func versionTime(now, t time.Time, loc string) string {
	if sameDay(now, t) {
		return i18n.FormatDate(loc, t.Local(), i18n.DateOptions{Skeleton: "Hm"})
	}
	return exactTime(now, t, loc)
}

// RestoreSelected puts the selected version's text in the editor, saving
// the current text as a version first, and offers to undo it.
func (a *App) RestoreSelected(now time.Time) {
	h := &a.history
	v := h.selected()
	if v == nil || h.sel == 0 || h.tab == nil || h.tab.id == "" {
		return
	}
	t := h.tab
	before, restored, fromID := t.Body(), v.Body, v.ID
	when := versionTime(now, v.CreatedAt, i18n.Locale())
	t.buf().Set(restored)
	t.flushNow = true
	t.snapVer = t.buf().Version() // recorded below, not again when typing pauses
	id := t.id
	a.async(func() func() {
		if err := a.d.Service.RecordRestore(a.ctx(), id, before, restored, fromID); err != nil {
			a.d.Log.Error("restore", "err", err)
		}
		return func() {
			if h.open && h.tab == t {
				a.loadHistory(false)
			}
		}
	})
	a.showToast(locales.RestoredToast(when), UndoFor, locales.Undo(), func() { a.undoRestore(t, before) }, now)
}

// undoRestore puts back the text a restore replaced.
func (a *App) undoRestore(t *Tab, before string) {
	t.buf().Set(before)
	t.flushNow = true
	t.snapVer = t.buf().Version()
	id := t.id
	a.async(func() func() {
		a.d.Service.Snapshot(a.ctx(), id, before, store.ReasonPaused)
		return func() {
			if a.history.open && a.history.tab == t {
				a.loadHistory(false)
			}
		}
	})
	a.showToast(locales.UndoneToast(), 3*time.Second, "", nil, a.now())
}

// CopyVersion copies the selected version's text exactly.
func (a *App) CopyVersion() {
	if v := a.history.selected(); v != nil && a.d.Clipboard != nil {
		a.d.Clipboard.WriteText(v.Body)
	}
}

func (a *App) moveHistory(d int) {
	h := &a.history
	if len(h.versions) == 0 {
		return
	}
	h.sel = min(max(h.sel+d, 0), len(h.versions)-1)
	a.changed()
}

func (a *App) selectVersion(i int) {
	a.history.sel = i
	a.changed()
}

// diffTheme is the comparison's look over the editor's default.
var diffTheme = &editor.Theme{Background: p.Bg, Text: p.Text, Added: p.AddText, Deleted: p.DelText}

var histFont = editor.Font{Family: theme.MonoEditor, Size: 13, Features: theme.NoLigatures}

// build makes the diff and the full text of the selected version.
func (h *history) build() {
	v := h.selected()
	if v == nil || h.builtID == v.ID {
		return
	}
	h.builtID = v.ID
	// Masked, as lists are, and compared as snippets rather than files:
	// no "No newline at end of file" notes. Copy and restore use the
	// versions' own text.
	old := editor.NewBuffer(diffText(v.Body))
	cur := editor.NewBuffer(diffText(h.tab.Body()))
	h.diff = &editor.DiffState{
		Old: old, New: cur, Layout: editor.DiffUnified, Indicators: editor.DiffClassic,
		Wrap: true, Font: histFont, LineHeight: 22.0 / 13, ContextLines: 3,
	}
	h.full = &editor.State{Buffer: old, ReadOnly: true, SoftWrap: true, NoFolding: true,
		Font: histFont, LineHeight: 22.0 / 13, Label: locales.FullText()}
}

// compareShows is what the comparison shows.
type compareShows struct {
	versionID string
	mode      int
	loaded    bool
	none      bool
	single    bool
	current   bool
}

func (a *App) compareShowing() compareShows {
	h := &a.history
	k := compareShows{loaded: h.loaded, none: len(h.versions) == 0, single: len(h.versions) <= 1, current: h.sel == 0}
	if v := h.selected(); v != nil {
		k.versionID = v.ID
	}
	if h.mode != nil {
		k.mode = h.mode.Get()
	}
	return k
}

// compareView takes the editor's place while the history shows.
func (a *App) compareView() {
	h := &a.history
	ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Height(44), s.Gap(12), s.Align(s.Center), s.Padding(0, 20), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Line)).Children(func() {
			ui.DynamicOn(func() compareShows { a.follow(); return a.compareShowing() }, func(k compareShows) {
				v := h.selected()
				now, loc := time.Now(), i18n.Locale()
				switch {
				case v == nil:
				case k.current:
					ui.Text(locales.CurrentAt(versionTime(now, v.CreatedAt, loc))).Style(s.FontSize(12.5), s.FontWeight(s.Medium))
				default:
					h.build()
					ui.Text(locales.CompareHead(versionTime(now, v.CreatedAt, loc), h.reasonLabel(h.sel, now, loc))).
						Style(s.FontSize(12.5), s.FontWeight(s.Medium), shrinkText)
					if d := h.diff; d != nil && k.mode == modeDiff {
						ui.Text(func() string { return locales.ChangesCount(len(d.Hunks())) }).Style(s.FontSize(12.5), muted, tnum)
					}
				}
				ui.Spacer()
				if v != nil && !k.current {
					ui.Segmented(h.mode, locales.DiffMode(), locales.FullText())
				}
			})
		})
		ui.DynamicOn(func() compareShows { a.follow(); return a.compareShowing() }, func(k compareShows) {
			switch {
			case !k.loaded:
				ui.Spacer()
			case k.none || k.single:
				a.historyEmpty(k.none)
			case k.current || k.mode == modeFull:
				h.build()
				h.full.Theme = editorTheme
				editor.View(h.full).Style(s.Grow(1), fillW)
			default:
				h.build()
				h.diff.Theme = diffTheme
				editor.DiffView(h.diff).Style(s.Grow(1), fillW)
			}
		})
	})
}

func (a *App) historyEmpty(none bool) {
	ui.Column().Style(s.Grow(1), s.Gap(8), s.Padding(32), centered).Children(func() {
		ui.Icon(iconHistory).Style(s.Size(28, 28), faint)
		title := locales.SingleTitle()
		if none {
			title = locales.NoVersionsTitle()
		}
		ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Semibold))
		ui.Text(locales.SingleBody()).Style(s.FontSize(12.5), s.LineHeight(1.5), muted, s.MaxWidth(360), s.TextAlign(s.Center))
	})
}

var (
	drawer   = s.Of(s.Width(HistoryWidth), s.NoShrink(true), s.Align(s.Stretch), s.Background(p.Side), s.BorderWidth(0, 0, 0, 1), s.BorderColor(p.Line))
	wideBtn  = s.Of(row, centered, s.Grow(1), s.Height(32), s.Radius(8))
	versionB = s.Of(s.Direction(s.Vertical), s.Justify(s.Start), s.Align(s.Stretch), s.Gap(4), s.Padding(8, 12), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Transparent), hoverChrome)
)

// historyDrawer is the list of versions on the right, newest first.
func (a *App) historyDrawer() {
	h := &a.history
	c := ui.Current()
	ui.Column().Style(drawer).Role(ui.RoleDialog).Label(locales.HistoryTitle()).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Start), s.Padding(12, 16), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Line)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(4)).Children(func() {
				ui.Text(locales.HistoryTitle()).Style(s.FontSize(13.5), s.FontWeight(s.Semibold)).Role(ui.RoleHeading)
				ui.Text(locales.HistorySub()).Style(s.FontSize(12), s.LineHeight(17.0/12), muted)
			})
			// Pulled up so the × lines up with the title rather than below it.
			a.iconButton(iconClose, locales.CloseHistory(), "").Style(s.Margin(-5, -6, 0, 0)).OnClick(a.CloseHistory)
		})
		ui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.Align(s.Stretch), s.Gap(4), s.Padding(8)).
			Role(ui.RoleListBox).Label(locales.VersionsList()).Children(func() {
			ui.For(func() []versionRow { a.follow(); return append([]versionRow(nil), h.versions...) },
				func(v versionRow) string { return v.ID }, func(v versionRow) { a.versionItem(v) })
		})
		ui.Column().Style(s.Gap(8), s.Padding(12, 16, 16, 16), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Line)).Children(func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				canRestore := func() bool { a.follow(); return len(h.versions) > 1 && h.sel > 0 }
				accent := a.accentOf(func(x accentShades) s.Color { return x.Accent })
				ui.ButtonBase().Style(wideBtn, s.Background(p.Badge), s.When(canRestore, s.Hover(s.Background(s.Palette.AccentHover))),
					s.Background(func() s.Color {
						if canRestore() {
							return accent()
						}
						return p.Badge
					})).
					Label(locales.RestoreVersion()).Disabled(func() bool { return !canRestore() }).Children(func() {
					ui.Text(locales.RestoreVersion()).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(func() s.Color {
						if canRestore() {
							return a.acc().OnAccent
						}
						return p.Faint
					}))
				}).OnClick(func() { a.RestoreSelected(a.now()) })
				hasSel := func() bool { a.follow(); return h.selected() != nil }
				ui.ButtonBase().Style(wideBtn, s.BorderWidth(1), s.BorderColor(p.BtnLine), s.Background(p.Btn), hoverChrome).
					Label(locales.CopyVersion()).Disabled(func() bool { return !hasSel() }).Children(func() {
					ui.Text(locales.CopyVersion()).Style(s.FontSize(13), s.TextColor(func() s.Color {
						if hasSel() {
							return p.Text
						}
						return p.Faint
					}))
				}).OnClick(func() {
					a.CopyVersion()
					c.Announce(locales.CopiedAnnounce())
				})
			})
			ui.Text(locales.RestoreNote()).Style(small115, s.LineHeight(17.0/11.5), muted)
		})
	})
}

func (a *App) versionItem(v versionRow) {
	h := &a.history
	index := func() int {
		for i, x := range h.versions {
			if x.ID == v.ID {
				return i
			}
		}
		return -1
	}
	sel := func() bool { a.follow(); return index() == h.sel }
	labels := func() (when, reason, delta string) {
		a.follow()
		i := index()
		if i < 0 {
			return "", "", ""
		}
		now, loc := time.Now(), i18n.Locale()
		when = versionTime(now, v.CreatedAt, loc)
		if i == 0 {
			when = locales.CurrentAt(when)
		}
		reason = h.reasonLabel(i, now, loc)
		delta = locales.LinesChanged(v.LinesChanged)
		if i == len(h.versions)-1 {
			delta = locales.FirstLines(lineCount(v.Body))
		}
		return
	}
	ui.ButtonBase().Style(versionB, s.When(sel, s.Background(p.Bg), s.Hover(s.Background(p.Bg))),
		s.BorderColor(func() s.Color {
			if sel() {
				return a.acc().SelLine
			}
			return s.Transparent
		})).Role(ui.RoleOption).AccessSelected(sel).
		Label(func() string { w, r, d := labels(); return w + ", " + r + ", " + d }).
		OnClick(func() {
			if i := index(); i >= 0 {
				a.selectVersion(i)
			}
		}).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { w, _, _ := labels(); return w }).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(p.Text), tnum, s.NoWrap(true))
			ui.Text(func() string { _, r, _ := labels(); return r }).Style(s.FontSize(11), muted, s.Background(p.Badge), s.Radius(4), s.Padding(1, 4), s.NoWrap(true))
			ui.Spacer()
			ui.Text(func() string { _, _, d := labels(); return d }).Style(small115, muted, s.NoWrap(true))
		})
		if v.peek != "" {
			ui.Text(v.peek).Style(small115, mono, muted, s.SingleLine(true))
		}
	})
}
