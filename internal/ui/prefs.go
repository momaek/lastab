package appui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/agentlog"
	"github.com/momaek/lastab/internal/paths"
	"github.com/momaek/lastab/internal/store"
	"github.com/momaek/lastab/internal/theme"
	"github.com/momaek/lastab/internal/ui/keys"
	"github.com/momaek/lastab/locales"
)

// Settings sections, in the order of the page's navigation.
const (
	secGeneral = iota
	secShortcuts
	secEditing
	secAgent
	secStorage
	secAbout
)

// prefsPage is the settings page (Cmd+,): a list of sections on the left,
// the chosen one on the right. Every change applies at once.
type prefsPage struct {
	open      bool
	section   int
	recording keys.Action
	errs      map[keys.Action]string
	loginErr  string

	log       []logRow
	logLoaded bool
	storage   storageInfo
	fonts     []string

	// The lastab command and the Claude Code skill.
	cli, skill    installRow
	installLoaded bool
}

type logRow struct {
	agentlog.Entry
	target string
	undo   bool // an agent's rename the user can still undo
}

// undoRetitle puts back the title an agent's rename replaced, unless the
// title changed since, then shows it and reloads the log.
func (a *App) undoRetitle(r logRow) {
	if len(r.SnippetIDs) != 1 {
		return
	}
	id := r.SnippetIDs[0]
	str := func(k string) string { s, _ := r.Args[k].(string); return s }
	agentTitle := str("title")
	prev := store.Snippet{Title: str("from"), TitleSource: store.TitleSource(str("from_source")), TitleBy: str("from_by")}
	svc := a.d.Service
	a.async(func() func() {
		ok, err := svc.Store.UndoAgentTitle(a.ctx(), id, agentTitle, r.Client, prev)
		if err != nil {
			a.d.Log.Error("undo rename", "err", err)
		}
		if !ok {
			return func() { a.loadAccessLog() }
		}
		// A title that was pending, or automatic, is made again.
		title, src, err := svc.UpdateTitle(a.ctx(), id)
		return func() {
			if err == nil {
				a.applyTitle(id, title, src)
			}
			a.loadAccessLog()
		}
	})
}

type storageInfo struct {
	loaded   bool
	snippets int
	versions int
	bytes    int64
}

// OpenSettings shows the settings page, on section sec when sec >= 0.
func (a *App) OpenSettings(sec int) {
	a.FlushAll()
	a.switcher.open = false
	if a.lib.open {
		a.CloseLibrary()
	}
	if a.history.open {
		a.CloseHistory()
	}
	p := &a.prefs
	cur := p.section
	*p = prefsPage{open: true, section: cur, errs: map[keys.Action]string{}}
	if sec >= 0 {
		p.section = sec
	}
	if a.d.Platform != nil {
		a.settings.OpenAtLogin = a.d.Platform.OpenAtLogin()
	}
	a.loadSection()
	a.changed()
}

// loadSection reads, off the main thread, what the section showing shows
// from the disk: the access log and the installs, the storage's sizes.
func (a *App) loadSection() {
	pg := &a.prefs
	switch pg.section {
	case secAgent:
		if !pg.logLoaded {
			pg.logLoaded = true
			a.loadAccessLog()
		}
		if !pg.installLoaded {
			pg.installLoaded = true
			a.loadInstallStatus()
		}
	case secStorage:
		if !pg.storage.loaded {
			pg.storage.loaded = true
			a.loadStorage()
		}
	}
}

// CloseSettings goes back to the editor.
func (a *App) CloseSettings() {
	a.stopRecording()
	a.prefs.open = false
	a.focusEditor = true
	a.changed()
}

// SettingsOpen reports whether the settings page shows.
func (a *App) SettingsOpen() bool { return a.prefs.open }

// Recording returns the action whose new shortcut is being recorded.
func (a *App) Recording() keys.Action { return a.prefs.recording }

func (a *App) startRecording(act keys.Action) {
	a.prefs.recording = act
	delete(a.prefs.errs, act)
	if a.d.Platform != nil {
		a.d.Platform.SuspendShortcuts(true)
	}
}

func (a *App) stopRecording() {
	if a.prefs.recording == "" {
		return
	}
	a.prefs.recording = ""
	if a.d.Platform != nil {
		a.d.Platform.SuspendShortcuts(false)
	}
}

// record takes a key pressed while recording: Escape cancels, a modifier
// alone waits for the key, anything else becomes the shortcut if allowed.
func (a *App) record(ev ui.KeyEvent) bool {
	act := a.prefs.recording
	if act == "" {
		return false
	}
	defer a.changed()
	if ev.Key == ui.KeyEscape && ev.Mods == 0 {
		a.stopRecording()
		return true
	}
	acc, ok := formatAccel(ev.Mods, ev.Key)
	if !ok {
		return true // a modifier alone, or a key shortcuts can't use
	}
	a.stopRecording()
	if err := a.SetShortcut(act, acc); err != nil {
		a.prefs.errs[act] = shortcutErrorText(err, acc)
	}
	return true
}

func shortcutErrorText(err error, acc string) string {
	var se *ShortcutError
	if !errors.As(err, &se) {
		return err.Error()
	}
	switch {
	case se.Conflict != "":
		return locales.ShortcutConflict(keys.Display(acc, runtime.GOOS), actionLabel(se.Conflict))
	case se.NoModifier:
		return locales.ShortcutNeedsModifier(modifierHint())
	}
	return locales.ShortcutTaken(keys.Display(acc, runtime.GOOS))
}

func modifierHint() string {
	if runtime.GOOS == "darwin" {
		return "⌘ ⌃ ⌥"
	}
	return "Ctrl / Alt"
}

func actionLabel(a keys.Action) string {
	switch a {
	case keys.NewText:
		return locales.NewSnippetMenu()
	case keys.NewTodo:
		return locales.NewTodoMenu()
	case keys.Summon:
		return locales.SummonAction()
	case keys.Recent:
		return locales.SwitcherTitle()
	case keys.AllSnippets:
		return locales.AllSnippets()
	case keys.CopyAll:
		return locales.CopyAll()
	case keys.History:
		return locales.HistoryTitle()
	case keys.CloseTab:
		return locales.CloseSnippetMenu()
	case keys.ToggleSidebar:
		return locales.ToggleSidebarMenu()
	case keys.Settings:
		return locales.SettingsTitle()
	}
	return string(a)
}

func actionDesc(a keys.Action) string {
	switch a {
	case keys.NewText:
		return locales.DescNewText()
	case keys.NewTodo:
		return locales.DescNewTodo()
	case keys.Summon:
		return locales.DescSummon()
	case keys.Recent:
		return locales.DescRecent()
	case keys.AllSnippets:
		return locales.DescAllSnippets()
	case keys.CopyAll:
		return locales.DescCopyAll()
	case keys.History:
		if runtime.GOOS != "darwin" {
			return locales.DescHistoryWin()
		}
		return locales.DescHistory()
	case keys.CloseTab:
		return locales.DescCloseTab()
	case keys.ToggleSidebar:
		return locales.DescToggleSidebar()
	}
	return ""
}

// navItem is a button of the settings' section list.
var navItem = s.Of(s.Height(32), s.Padding(0, 12), s.Radius(8), row, s.Align(s.Center), s.Justify(s.Start), hoverChrome)

func (a *App) prefsView() {
	pg := &a.prefs
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(p.Bg)).Children(func() {
		a.pageHeader(locales.SettingsTitle(), a.CloseSettings)
		ui.Row().Style(s.Grow(1), s.Align(s.Stretch)).Children(func() {
			ui.Column().Style(s.Width(200), s.NoShrink(true), s.Gap(2), s.Padding(12, 8), s.Background(p.Side),
				s.BorderWidth(0, 1, 0, 0), s.BorderColor(p.Line)).Role(ui.RoleTabList).Orientation(ui.Vertical).
				Label(locales.SettingsSections()).Children(func() {
				for i, label := range []string{locales.SecGeneral(), locales.SecShortcuts(), locales.SecEditing(),
					locales.SecAgent(), locales.SecStorage(), locales.SecAbout()} {
					on := func() bool { a.follow(); return pg.section == i }
					ui.ButtonBase().Style(navItem, s.When(on, s.Hover()), s.Background(func() s.Color {
						if on() {
							return a.acc().Sel
						}
						return s.Transparent
					})).Role(ui.RoleTab).AccessSelected(on).Label(label).Children(func() {
						ui.Text(label).Style(s.FontSize(13),
							s.FontWeight(func() s.Weight {
								if on() {
									return s.Medium
								}
								return s.Regular
							}),
							s.TextColor(func() s.Color {
								if on() {
									return p.Text
								}
								return p.Text2
							}))
					}).OnClick(func() {
						if pg.section == i {
							return
						}
						a.stopRecording()
						pg.section = i
						a.loadSection()
						a.changed()
					})
				}
			})
			ui.DynamicOn(func() int { a.follow(); return pg.section }, func(sec int) {
				ui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Align(s.Stretch), s.Padding(24, 32), s.Gap(4)).
					Role(ui.RoleTabPanel).Children(func() {
					ui.Column().Style(s.MaxWidth(720), s.Align(s.Stretch), s.Gap(4)).Children(func() {
						switch sec {
						case secGeneral:
							a.prefsGeneral()
						case secShortcuts:
							a.prefsShortcuts()
						case secEditing:
							a.prefsEditing()
						case secAgent:
							a.prefsAgent()
						case secStorage:
							a.prefsStorage()
						case secAbout:
							a.prefsAbout()
						}
					})
				})
			})
		})
	})
}

func (a *App) sectionTitle(title, sub string) {
	ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.Margin(0, 0, 4, 0)).Role(ui.RoleHeading)
	if sub != "" {
		ui.Text(sub).Style(s.FontSize(12.5), s.LineHeight(1.5), muted, s.Margin(0, 0, 12, 0))
	}
}

var prefRowStyle = s.Of(row, s.Gap(24), s.Align(s.Center), s.Padding(14, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft))

// prefRow is a setting: its name and description on the left, its control
// on the right, a line under it.
func (a *App) prefRow(label, desc string, control func()) {
	ui.Row().Style(prefRowStyle).Children(func() {
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(4)).Children(func() {
			ui.Text(label).Style(s.FontSize(13.5), s.FontWeight(s.Medium), s.NoWrap(true)) // a long control wraps, not the label
			if desc != "" {
				ui.Text(desc).Style(s.FontSize(12), s.LineHeight(1.5), muted)
			}
		})
		control()
	})
}

// segmentedOf is a segmented control choosing one of values for a setting.
func (a *App) segmentedOf(label string, values []string, get func() string, set func(string), labels ...string) {
	sel := bound(a, func() int { return max(slices.Index(values, get()), 0) }, func(i int) { set(values[i]) })
	ui.Segmented(sel, labels...).Label(label)
}

// switchOf is a switch for a setting.
func (a *App) switchOf(label string, get func() bool, set func(bool)) {
	ui.Switch(bound(a, get, set), "").Label(label)
}

func (a *App) prefsGeneral() {
	set := &a.settings
	a.sectionTitle(locales.SecGeneral(), "")
	a.prefRow(locales.Appearance(), locales.AppearanceDesc(), func() {
		a.segmentedOf(locales.Appearance(), []string{"system", "light", "dark"}, func() string { return set.Appearance }, a.SetAppearance,
			locales.FollowSystem(), locales.Light(), locales.Dark())
	})
	a.prefRow(locales.Language(), locales.LanguageDesc(), func() {
		a.segmentedOf(locales.Language(), []string{"system", "zh-Hans", "en"}, func() string { return set.Language }, a.SetLanguage,
			locales.FollowSystem(), "简体中文", "English")
	})
	a.prefRow(locales.AccentColor(), "", func() {
		ui.Row().Style(s.Gap(10)).Role(ui.RoleRadioGroup).Label(locales.AccentColor()).Children(func() {
			for _, hex := range theme.AccentPresets {
				on := func() bool { a.follow(); return strings.EqualFold(set.Accent, hex) }
				swatch := s.LightDark(theme.Accent(hex, false), theme.Accent(hex, true))
				ui.ButtonBase().Style(s.Size(24, 24), s.Radius(12), s.Background(swatch),
					s.When(on, s.BorderWidth(2), s.BorderColor(p.Bg), s.Shadow(s.BoxShadow{Spread: 2, Color: swatch}))).
					Role(ui.RoleRadio).Checked(on).Label(hex).OnClick(func() {
					if !strings.EqualFold(set.Accent, hex) {
						a.SetAccent(hex)
					}
				})
			}
		})
	})
	a.prefRow(locales.HoldHintLabel(modName()), locales.HoldHintDesc(), func() {
		a.switchOf(locales.HoldHintLabel(modName()), func() bool { return set.HoldHint }, a.SetHoldHint)
	})
	a.prefRow(trayLabel(), locales.TrayDesc(), func() {
		a.switchOf(trayLabel(), func() bool { return set.Tray }, a.SetTray)
	})
	a.prefRow(locales.OpenAtLoginLabel(), locales.OpenAtLoginDesc(), func() {
		a.switchOf(locales.OpenAtLoginLabel(), func() bool { return set.OpenAtLogin }, func(on bool) {
			a.prefs.loginErr = ""
			if err := a.SetOpenAtLogin(on); err != nil {
				a.prefs.loginErr = err.Error()
			}
		})
	})
	ui.Text(func() string { a.follow(); return a.prefs.loginErr }).Style(s.FontSize(12), s.TextColor(p.Danger)).
		Hidden(func() bool { a.follow(); return a.prefs.loginErr == "" })
}

var (
	recBox = s.Of(row, s.Gap(8), s.Align(s.Center), s.Height(28), s.Padding(0, 10), s.Radius(6), s.BorderWidth(1.5))
	keyCap = s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(p.Text2), s.MinWidth(22), s.Height(22), s.TextAlign(s.Center),
		s.Padding(2, 6), s.Radius(4), s.Background(p.Badge), s.BorderWidth(1), s.BorderColor(p.BtnLine))
	globalTag = s.Of(s.FontSize(11), s.Radius(4), s.Padding(1, 6))
)

func (a *App) prefsShortcuts() {
	pg := &a.prefs
	a.sectionTitle(locales.SecShortcuts(), locales.ShortcutsDesc())
	for _, act := range keys.Customizable {
		recording := func() bool { a.follow(); return pg.recording == act }
		ui.Column().Style(s.Gap(6), s.Padding(12, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft)).Children(func() {
			ui.Row().Style(s.Gap(16), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Shrink(1), s.Gap(4)).Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text(actionLabel(act)).Style(s.FontSize(13.5), s.FontWeight(s.Medium))
						if keys.IsGlobal(act) {
							ui.Text(locales.GlobalBadge()).Style(globalTag,
								s.TextColor(a.accentOf(func(x accentShades) s.Color { return x.Accent })),
								s.Background(a.accentOf(func(x accentShades) s.Color { return x.Sel })))
						}
					})
					ui.Text(actionDesc(act)).Style(s.FontSize(12), muted)
				})
				ui.DynamicOn(recording, func(rec bool) {
					if !rec {
						keyCaps(func() string { a.follow(); return keys.Display(a.Shortcuts()[act], runtime.GOOS) })
						return
					}
					ui.Box().Style(recBox, s.BorderColor(a.accentOf(func(x accentShades) s.Color { return x.Accent })),
						s.Background(a.accentOf(func(x accentShades) s.Color { return x.Sel }))).
						Focusable().Role(ui.RoleStatus).Label(locales.Recording()).OnKey(a.record).AutoFocus().Children(func() {
						ui.Text(locales.Recording()).Style(s.FontSize(12.5), s.TextColor(p.Text))
						ui.Text(locales.EscCancels(keyName("esc"))).Style(s.FontSize(12), muted)
					})
				})
				a.outlineButtonOf(func() string {
					if recording() {
						return locales.Cancel()
					}
					return locales.Change()
				}, "").Style(s.Height(28)).OnClick(func() {
					was := pg.recording == act
					a.stopRecording()
					if !was {
						a.startRecording(act)
					}
					a.changed()
				})
			})
			ui.Text(func() string { a.follow(); return pg.errs[act] }).Style(s.FontSize(12), s.TextColor(p.Danger)).
				Role(ui.RoleAlert).Hidden(func() bool { a.follow(); return pg.errs[act] == "" })
		})
	}
	ui.Row().Style(s.Justify(s.End), s.Padding(16, 0, 0, 0)).Children(func() {
		a.outlineButton(locales.ResetShortcuts(), "").OnClick(func() {
			a.stopRecording()
			pg.errs = map[keys.Action]string{}
			if err := a.ResetShortcuts(); err != nil {
				pg.errs[keys.Summon] = shortcutErrorText(&ShortcutError{System: err}, a.Shortcuts()[keys.Summon])
			}
			a.changed()
		})
	})
}

// keyCaps draws a shortcut as key caps: ⌘ and K, or Ctrl and K.
func keyCaps(display func() string) {
	caps := func() []string {
		d := display()
		if runtime.GOOS != "darwin" {
			return strings.Split(d, "+")
		}
		var out []string
		for _, r := range d {
			out = append(out, string(r))
		}
		return out
	}
	ui.Row().Style(s.Gap(4)).Label(display).Children(func() {
		ui.Dynamic(func() {
			for _, k := range caps() {
				ui.Text(k).Style(keyCap).AccessHidden(true)
			}
		})
	})
}

func (a *App) prefsEditing() {
	pg := &a.prefs
	set := &a.settings
	a.sectionTitle(locales.SecEditing(), locales.FidelityDesc())
	ui.Column().Style(s.Gap(8), s.Padding(4, 0, 16, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft)).Children(func() {
		for _, label := range []string{locales.FidelityPaste(), locales.FidelityQuotes(), locales.FidelityAutocorrect(), locales.FidelityWhitespace()} {
			ui.Checkbox(ui.NewSignal(true), label).Disabled(true)
		}
	})
	if pg.fonts == nil {
		pg.fonts = []string{locales.SystemMonospace()}
		for _, f := range ui.FontFamilies() {
			if f.Monospaced {
				pg.fonts = append(pg.fonts, f.Name)
			}
		}
	}
	a.prefRow(locales.EditorFont(), locales.MonoOnly(), func() {
		chosen := bound(a, func() string {
			if set.EditorFont == "" {
				return locales.SystemMonospace()
			}
			return set.EditorFont
		}, func(family string) {
			if family == locales.SystemMonospace() {
				family = ""
			}
			a.SetEditorFont(family, set.EditorSize)
		})
		ui.Select(chosen, pg.fonts).Label(locales.EditorFont()).Style(s.Width(220))
	})
	a.prefRow(locales.EditorSize(), "", func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			a.outlineIconButton(iconMinus, "−").Style(s.Width(32)).
				Disabled(func() bool { a.follow(); return set.EditorSize <= MinEditorSize }).
				OnClick(func() { a.SetEditorFont(set.EditorFont, set.EditorSize-0.5) })
			ui.Text(func() string { a.follow(); return fmt.Sprintf("%g", set.EditorSize) }).
				Style(s.FontSize(13), tnum, s.MinWidth(36), s.TextAlign(s.Center)).Role(ui.RoleStatus).Label(locales.EditorSize())
			a.outlineIconButton(iconPlus, "+").Style(s.Width(32)).
				Disabled(func() bool { a.follow(); return set.EditorSize >= MaxEditorSize }).
				OnClick(func() { a.SetEditorFont(set.EditorFont, set.EditorSize+0.5) })
		})
	})
	ui.Text("curl -X POST 'https://api.example.com/v2/orders' -d '{\"page_size\": 50}'  “”—").Style(
		s.Font(func() string { a.follow(); return fontOrMono(set.EditorFont) }),
		s.FontSize(func() float32 { a.follow(); return set.EditorSize }),
		s.FontFeatures(theme.NoLigatures), s.TextColor(p.Text), s.Padding(12, 16), s.Radius(8),
		s.Background(p.Sunken), s.BorderWidth(1), s.BorderColor(p.Line), s.Margin(12, 0, 0, 0))
}

var (
	infoBox = s.Of(row, s.Gap(10), s.Align(s.Start), s.Padding(12, 14), s.Radius(8), s.Background(p.Info), s.Margin(16, 0, 8, 0))
	logBox  = s.Of(s.Align(s.Stretch), s.Radius(8), s.BorderWidth(1), s.BorderColor(p.Line), s.Overflow(s.Clip))
	logRowS = s.Of(row, s.Gap(12), s.Align(s.Center), s.Padding(8, 12), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft))
)

func (a *App) prefsAgent() {
	pg := &a.prefs
	set := &a.settings
	a.sectionTitle(locales.SecAgent(), locales.AgentDesc())
	a.prefRow(locales.AgentAccessLabel(), locales.AgentAccessDesc(), func() {
		a.switchOf(locales.AgentAccessLabel(), func() bool { return set.AgentAccess }, a.SetAgentAccess)
	})
	a.prefRow(locales.AgentMaskLabel(), locales.AgentMaskDesc(), func() {
		a.switchOf(locales.AgentMaskLabel(), func() bool { return set.AgentMask }, a.SetAgentMask)
	})
	a.prefRow(locales.AgentRenameLabel(), locales.AgentRenameDesc(), func() {
		a.switchOf(locales.AgentRenameLabel(), func() bool { return set.AgentRename }, a.SetAgentRename)
	})
	ui.Row().Style(infoBox).Children(func() {
		ui.Icon(iconInfo).Style(s.Size(15, 15), muted)
		ui.Text(locales.AgentInfo()).Style(s.FontSize(12.5), s.LineHeight(1.5), s.TextColor(p.Text2), s.Shrink(1))
	})
	a.agentInstall()

	// Access log.
	ui.Row().Style(s.Align(s.Center), s.Margin(24, 0, 8, 0)).Children(func() {
		ui.Text(locales.AccessLog()).Style(s.FontSize(14), s.FontWeight(s.Semibold)).Role(ui.RoleHeading)
	})
	ui.Show(func() bool { a.follow(); return len(pg.log) == 0 }, func() {
		ui.Text(locales.AccessLogEmpty()).Style(s.FontSize(12.5), muted, s.Padding(12, 0))
	}, func() {
		ui.Column().Style(logBox).Role(ui.RoleTable).Label(locales.AccessLog()).Children(func() {
			logLine(true, nil, locales.ColTime(), locales.ColSource(), locales.ColAction(), locales.ColSnippet())
			ui.Dynamic(func() {
				a.follow()
				now, loc := time.Now(), i18n.Locale()
				for _, e := range pg.log {
					var undo func()
					if e.undo {
						undo = func() {
							a.outlineButton(locales.Undo(), "").Style(s.Height(24)).OnClick(func() { a.undoRetitle(e) })
						}
					}
					logLine(false, undo, relTime(now, e.At, loc), e.Client, opText(e.Entry), e.target)
				}
			})
		})
	})
}

// logLine is a row of the access log; extra, when not nil, follows the
// last cell: Undo on an agent's rename.
func logLine(head bool, extra func(), cells ...string) {
	r := ui.Row().Style(logRowS).Role(ui.RoleRow)
	if head {
		r.Style(s.Background(p.Status))
	}
	r.Children(func() {
		for i, cell := range cells {
			t := ui.Text(cell).Style(s.FontSize(12), s.SingleLine(true))
			switch i {
			case 0:
				t.Style(s.Width(110), tnum)
			case 1:
				t.Style(s.Width(100))
			case 2:
				t.Style(s.Grow(1), s.Shrink(1), mono)
			case 3:
				t.Style(s.Width(180))
			}
			if head {
				t.Style(muted, s.FontWeight(s.Medium)).Role(ui.RoleColumnHeader)
			} else {
				t.Role(ui.RoleCell)
			}
		}
		if extra != nil {
			extra()
		}
	})
}

func (a *App) prefsStorage() {
	pg := &a.prefs
	a.sectionTitle(locales.SecStorage(), locales.StorageDesc())
	dir := a.d.DataDir
	a.prefRow(locales.DataFolder(), "", func() {
		ui.Text(dir).Style(mono, s.FontSize(12), s.TextColor(p.Text2), s.Shrink(1)).Selectable()
		a.outlineButton(locales.ShowInFolder(), "").Style(s.Height(28)).OnClick(func() {
			if a.d.Platform != nil {
				a.d.Platform.ShowInFolder(filepath.Join(dir, paths.DBFile))
			}
		})
	})
	a.prefRow(locales.StoredLabel(), "", func() {
		ui.Text(func() string {
			a.follow()
			st := pg.storage
			return locales.StoredCounts(st.snippets, st.versions, humanBytes(st.bytes))
		}).Style(s.FontSize(12.5), s.TextColor(p.Text2), tnum)
	})
}

func (a *App) prefsAbout() {
	a.sectionTitle(locales.SecAbout(), "")
	brandMark(36).Style(s.Margin(4, 0, 8, 0))
	v := ""
	if a.d.Platform != nil {
		v = a.d.Platform.Version()
	}
	ui.Text(v).Style(s.FontSize(12.5), muted, tnum).Selectable()
	ui.Text(locales.AboutDesc()).Style(s.FontSize(12.5), s.LineHeight(1.5), s.TextColor(p.Text2), s.Margin(12, 0, 0, 0), s.MaxWidth(520))
	ui.Text(locales.SchemaVersion(store.LatestVersion())).Style(s.FontSize(12), faint, s.Margin(12, 0, 0, 0))
}

// opText writes an access as a command line would. A rename shows the
// title it gave; what it replaced stays in the log, for Undo.
func opText(e agentlog.Entry) string {
	if e.Op == "retitle" {
		t, _ := e.Args["title"].(string)
		return fmt.Sprintf("retitle %q", t)
	}
	return e.Op + argsText(e.Args)
}

// argsText writes an access's arguments as a command line would.
func argsText(args map[string]any) string {
	var b strings.Builder
	if q, ok := args["query"].(string); ok {
		fmt.Fprintf(&b, " %q", q)
	}
	if id, ok := args["id"].(string); ok {
		b.WriteString(" " + id)
	}
	var names []string
	for k := range args {
		if k != "query" && k != "id" && k != "limit" {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	for _, k := range names {
		fmt.Fprintf(&b, " --%s %v", k, args[k])
	}
	return b.String()
}

func (a *App) loadAccessLog() {
	path := a.d.AgentLog
	if path == "" {
		return
	}
	st := a.d.Service.Store
	a.async(func() func() {
		if _, err := os.Stat(path); err != nil {
			return nil // no agent has read anything yet
		}
		l, err := agentlog.Open(path)
		if err != nil {
			a.d.Log.Error("access log", "err", err)
			return nil
		}
		defer l.Close()
		es, err := l.Recent(a.ctx(), 20)
		if err != nil {
			a.d.Log.Error("access log", "err", err)
			return nil
		}
		rows := make([]logRow, len(es))
		renamed := map[string]bool{} // snippets with a newer rename
		for i, e := range es {
			rows[i] = logRow{Entry: e, target: locales.ResultsCount(len(e.SnippetIDs))}
			if (e.Op == "read" || e.Op == "retitle") && len(e.SnippetIDs) == 1 {
				id := e.SnippetIDs[0]
				sn, err := st.Get(a.ctx(), id)
				if err != nil {
					continue
				}
				rows[i].target = listTitle(sn)
				if e.Op == "retitle" {
					// Only the newest rename of a snippet undoes, and only
					// while its title is still the one that agent gave.
					t, _ := e.Args["title"].(string)
					rows[i].undo = !renamed[id] && sn.TitleSource == store.TitleManual &&
						sn.TitleBy == e.Client && sn.Title == t
					renamed[id] = true
				}
			}
		}
		return func() { a.prefs.log = rows }
	})
}

func (a *App) loadStorage() {
	st := a.d.Service.Store
	dir := a.d.DataDir
	a.async(func() func() {
		var info storageInfo
		info.loaded = true
		info.snippets, _ = st.Count(a.ctx())
		info.versions, _ = st.VersionCount(a.ctx())
		for _, name := range []string{paths.DBFile, paths.DBFile + "-wal", paths.AgentLogFile} {
			if fi, err := os.Stat(filepath.Join(dir, name)); err == nil {
				info.bytes += fi.Size()
			}
		}
		return func() { a.prefs.storage = info }
	})
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// modName is the primary modifier as the platform writes it.
func modName() string {
	if runtime.GOOS == "darwin" {
		return "⌘"
	}
	return "Ctrl"
}

func trayLabel() string {
	if runtime.GOOS == "darwin" {
		return locales.TrayLabelMac()
	}
	return locales.TrayLabelWin()
}

// fontOrMono is the editor font setting as a family: "" is the system's
// monospaced font.
func fontOrMono(f string) string {
	if f == "" {
		return "monospace"
	}
	return f
}
