package appui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/store"
	"github.com/momaek/lastab/locales"
)

// renaming is a title being renamed in place: where (the editor's header
// or the library's preview) and for which snippet.
type renaming struct {
	where string
	id    string
	text  *ui.Signal[string]
}

// startRename edits the title of snippet id in place, starting from title.
func (a *App) startRename(where, id, title string) {
	a.rename = renaming{where: where, id: id, text: ui.NewSignal(title)}
	a.changed()
}

// renamingHere reports whether a rename goes on there, for snippet id.
func (a *App) renamingHere(where, id string) bool {
	return a.rename.where == where && a.rename.id == id && id != ""
}

var renameStyle = s.Of(s.Grow(1), s.Shrink(1), s.FontWeight(s.Semibold), s.Padding(2, 6), s.Radius(6),
	s.BorderWidth(1.5), s.Background(p.Bg))

// renameField is the field of the rename going on, as the place that
// shows it made sure. Enter or leaving the field saves; Escape cancels.
func (a *App) renameField(where, id string, size float32) {
	r := a.rename
	in := ui.TextInput(r.text).Placeholder(locales.RenamePlaceholder())
	in.Style(renameStyle, s.FontSize(size), s.BorderColor(a.accentOf(func(x accentShades) s.Color { return x.Accent })))
	in.Label(locales.RenameTitle()).AutoFocus()
	in.OnSubmit(a.commitRename)
	in.OnShortcut(0, ui.KeyEscape, func() {
		a.rename = renaming{}
		a.changed()
	})
	in.OnFocus(func(focused bool) {
		if !focused && a.rename.text == r.text {
			a.commitRename() // clicked elsewhere
		}
	})
}

// renameButton is the pencil beside a title: snippet gives the snippet's
// ID and title as the click comes.
func (a *App) renameButton(where string, snippet func() (id, title string)) {
	ui.Show(func() bool { a.follow(); id, _ := snippet(); return id != "" && a.rename.where == "" }, func() {
		a.iconButton(iconRename, locales.RenameTitle(), "").OnClick(func() {
			id, title := snippet()
			a.startRename(where, id, title)
		})
	})
}

// commitRename saves the title being edited. An empty title goes back to
// the automatic one.
func (a *App) commitRename() {
	r := a.rename
	a.rename = renaming{}
	a.changed()
	if r.id == "" || r.text == nil {
		return
	}
	text := strings.TrimSpace(r.text.Peek())
	svc := a.d.Service
	a.async(func() func() {
		if err := svc.Rename(a.ctx(), r.id, text); err != nil {
			a.d.Log.Error("rename", "err", err)
			return nil
		}
		title, src, err := svc.UpdateTitle(a.ctx(), r.id)
		if err != nil {
			return nil
		}
		return func() { a.applyTitle(r.id, title, src) }
	})
}

// RefreshTitles reads the stored titles of the open tabs again, and has All
// snippets query again, so that a rename made outside the window, by an
// agent through `lastab retitle`, shows. The shell calls it when the window
// gets the focus back.
func (a *App) RefreshTitles() {
	if a.lib.open {
		a.lib.stale = true
		a.changed()
	}
	var ids []string
	for _, t := range a.tabs {
		if t.id != "" {
			ids = append(ids, t.id)
		}
	}
	if len(ids) == 0 {
		return
	}
	st := a.d.Service.Store
	a.async(func() func() {
		var got []store.Snippet
		for _, id := range ids {
			if sn, err := st.Get(a.ctx(), id); err == nil {
				got = append(got, sn)
			}
		}
		return func() {
			for _, sn := range got {
				a.applyTitle(sn.ID, sn.Title, sn.TitleSource)
			}
		}
	})
}

// maskAutoTitles masks, off the main thread, secrets an older Lastab let
// into automatic titles, and shows the masked titles.
func (a *App) maskAutoTitles() {
	svc := a.d.Service
	a.async(func() func() {
		changed, err := svc.MaskAutoTitles(a.ctx())
		if err != nil {
			a.d.Log.Error("mask titles", "err", err)
		}
		if len(changed) == 0 {
			return nil
		}
		return func() {
			for id, t := range changed {
				a.applyTitle(id, t, store.TitleAuto)
			}
		}
	})
}

// applyTitle shows a snippet's new title wherever it shows.
func (a *App) applyTitle(id, title string, src store.TitleSource) {
	for _, t := range a.tabs {
		if t.id == id {
			t.title, t.titleSource = title, src
		}
	}
	for i := range a.lib.items {
		if a.lib.items[i].ID == id {
			a.lib.items[i].Title, a.lib.items[i].TitleSource = title, src
		}
	}
	a.changed()
}
