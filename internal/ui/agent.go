package appui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/momaek/lastab/internal/install"
	"github.com/momaek/lastab/locales"
)

// installRow is the state of an item of Settings > Agent access > Install:
// the lastab command or the Claude Code skill. Nothing is written until the
// user clicks; a failure stays on the row with its reason and Retry.
type installRow struct {
	st     install.Status
	busy   bool
	err    string // why the last install failed, shown with Retry
	admin  bool   // the last install asked for an administrator
	justOK bool   // installed by a click on this page
}

// Which items installItem draws.
const (
	itemCLI = iota
	itemSkill
)

func (a *App) loadInstallStatus() {
	plat := a.d.Platform
	if plat == nil {
		return
	}
	a.async(func() func() {
		cli, sk := plat.CLIStatus(), plat.SkillStatus()
		return func() {
			if !a.prefs.cli.busy {
				a.prefs.cli.st = cli
			}
			if !a.prefs.skill.busy {
				a.prefs.skill.st = sk
			}
		}
	})
}

// InstallCLI puts the lastab command on the PATH, off the main thread; admin
// asks for an administrator's password to write /usr/local/bin (macOS).
func (a *App) InstallCLI(admin bool) {
	a.runInstall(itemCLI, admin)
}

// InstallSkill writes the Claude Code skill, off the main thread.
func (a *App) InstallSkill() {
	a.runInstall(itemSkill, false)
}

func (a *App) rowOf(item int) *installRow {
	if item == itemCLI {
		return &a.prefs.cli
	}
	return &a.prefs.skill
}

func (a *App) runInstall(item int, admin bool) {
	plat := a.d.Platform
	r := a.rowOf(item)
	if plat == nil || r.busy {
		return
	}
	r.busy, r.err, r.admin, r.justOK = true, "", admin, false
	a.changed()
	a.async(func() func() {
		var st install.Status
		var err error
		if item == itemCLI {
			st, err = plat.InstallCLI(admin)
		} else {
			st, err = plat.InstallSkill()
		}
		return func() {
			r := a.rowOf(item)
			r.busy, r.st = false, st
			switch {
			case err == nil:
				r.justOK = true
			case errors.Is(err, install.ErrCanceled):
				// The user closed the password dialog: nothing to report.
			default:
				r.err = installErrorText(err)
			}
		}
	})
}

// installErrorText says why an install failed, and what to do.
func installErrorText(err error) string {
	var de *install.DirError
	var ee *install.ExistsError
	switch {
	case errors.Is(err, install.ErrNoCLI):
		return locales.InstallNoCLI()
	case errors.Is(err, install.ErrNotInstalled):
		return locales.InstallMoveApp()
	case errors.As(err, &ee):
		return locales.InstallExists(displayPath(ee.Path))
	case errors.As(err, &de) && errors.Is(err, fs.ErrPermission):
		return locales.InstallNoPermission(displayPath(de.Dir))
	case errors.As(err, &de):
		return locales.InstallFailed(displayPath(de.Dir) + ": " + de.Err.Error())
	}
	return locales.InstallFailed(err.Error())
}

// displayPath writes a path as the user would: ~/.claude/… on macOS,
// %LOCALAPPDATA%\… or %USERPROFILE%\… on Windows.
func displayPath(p string) string {
	if p == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		for _, v := range []string{"LOCALAPPDATA", "USERPROFILE"} {
			if dir := os.Getenv(v); dir != "" && hasDirPrefix(p, dir) {
				return "%" + v + "%" + p[len(dir):]
			}
		}
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && hasDirPrefix(p, home) {
		return "~" + p[len(home):]
	}
	return p
}

func hasDirPrefix(p, dir string) bool {
	dir = strings.TrimRight(dir, `\/`)
	if len(p) <= len(dir) || !strings.EqualFold(p[:len(dir)], dir) {
		return false
	}
	return p[len(dir)] == filepath.Separator || p[len(dir)] == '/'
}

// agentInstall is the Install group of Agent access: the command and the
// skill, each with its state and button, then how other agents call it.
func (a *App) agentInstall() {
	ui.Column().Style(s.Align(s.Stretch), s.Gap(8), s.Margin(8, 0, 0, 0)).Children(func() {
		ui.Text(locales.InstallHeading()).Style(s.FontSize(13), s.FontWeight(s.Semibold)).Role(ui.RoleHeading)
		ui.Column().Style(s.Align(s.Stretch), s.Radius(12), s.BorderWidth(1), s.BorderColor(p.Line)).Children(func() {
			a.installItem(itemCLI)
			a.installItem(itemSkill)
		})
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Text(locales.AgentOther()).Style(s.FontSize(12), muted)
				ui.Text(`lastab search "curl staging" --since 1d --json`).Style(mono, s.FontSize(12), s.TextColor(p.Text)).Selectable()
			})
			ui.Text(locales.AgentJSONNote()).Style(s.FontSize(12), s.LineHeight(1.5), muted)
		})
	})
}

// installShows is what an install item shows.
type installShows struct {
	busy, failed bool
	state        install.State
	needsPath    bool
	justOK       bool
}

func (a *App) installItem(item int) {
	r := func() *installRow { return a.rowOf(item) }
	cli := item == itemCLI
	title := "Claude Code Skill"
	if cli {
		title = locales.CliTool()
	}
	path := func() string {
		a.follow()
		p := displayPath(r().st.Path)
		if v := a.appVersion(); cli && v != "" && p != "" {
			p += " · v" + v
		}
		return p
	}
	shows := func() installShows {
		a.follow()
		x := r()
		return installShows{busy: x.busy, failed: x.err != "", state: x.st.State, needsPath: x.st.NeedsPath, justOK: x.justOK}
	}
	col := ui.Column().Style(s.Align(s.Stretch), s.Gap(8), s.Padding(12, 16)).Role(ui.RoleGroup).Label(title)
	if cli {
		col.Style(s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft))
	}
	col.Children(func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium))
					if cli {
						ui.Text("lastab").Style(mono, s.FontSize(13))
					}
				})
				ui.Text(path).Style(mono, small115, muted).Selectable()
			})
			ui.DynamicOn(shows, func(k installShows) {
				switch {
				case k.busy:
					a.installButton(locales.Installing(), true)
				case k.failed:
					// The alert below holds Retry.
				case k.state == install.Installed:
					ui.Text(locales.Installed()).Style(small115, s.LineHeight(20.0/11.5), s.Padding(0, 8), s.Radius(4),
						s.Background(p.OkBg), s.TextColor(p.OkText)).Role(ui.RoleStatus)
					if cli {
						a.outlineButton(locales.Reinstall(), "").Style(s.Height(28)).OnClick(func() { a.runInstall(item, false) })
					}
				case k.state == install.Outdated:
					a.outlineButton(locales.Reinstall(), "").Style(s.Height(28)).OnClick(func() { a.runInstall(item, false) })
				default:
					label := locales.InstallSkill()
					if cli {
						label = locales.InstallCLI()
					}
					a.installButton(label, false).OnClick(func() { a.runInstall(item, false) })
				}
			})
		})
		ui.DynamicOn(shows, func(k installShows) {
			if k.busy {
				return
			}
			note := func(text string) {
				ui.Text(text).Style(s.FontSize(12), s.LineHeight(1.5), muted)
			}
			switch {
			case k.failed:
				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Padding(8, 12), s.Radius(4), s.Background(p.DangerBg)).
					Role(ui.RoleAlert).Children(func() {
					ui.Icon(iconInfo).Style(s.Size(14, 14), s.TextColor(p.Danger))
					ui.Text(r().err).Style(s.FontSize(12.5), s.LineHeight(1.5), s.TextColor(p.Danger), s.Grow(1), s.Shrink(1), s.MinWidth(0))
					a.outlineButton(locales.Retry(), "").Style(s.Height(28)).OnClick(func() { a.runInstall(item, r().admin) })
				})
			case k.state == install.Outdated && cli:
				note(locales.CliOutdated())
			case k.state == install.Outdated:
				note(locales.SkillOutdated())
			case cli && k.state == install.Installed && k.needsPath:
				ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
					ui.Text(locales.CliNeedsPath(displayPath(filepath.Dir(r().st.Path)))).
						Style(s.FontSize(12), s.LineHeight(1.5), muted, s.Grow(1), s.Shrink(1), s.MinWidth(0))
					if runtime.GOOS == "darwin" {
						a.outlineButton(locales.InstallAsAdmin(), "").Style(s.Height(28)).OnClick(func() { a.runInstall(item, true) })
					}
				})
			case cli && k.justOK && runtime.GOOS == "windows":
				note(locales.CliNewTerminal())
			}
		})
	})
}

// installButton is the accent button of an item, with a spinner while it
// installs.
func (a *App) installButton(label string, busy bool) ui.Element {
	onAccent := a.accentOf(func(x accentShades) s.Color { return x.OnAccent })
	b := ui.ButtonBase().Style(row, s.Gap(8), centered, s.MinWidth(120), s.Height(28), s.Padding(0, 12), s.Radius(8),
		s.Background(a.accentOf(func(x accentShades) s.Color { return x.Accent }))).
		Label(label).Busy(busy).Disabled(busy)
	if busy {
		b.Style(s.Opacity(0.8))
	}
	return b.Children(func() {
		if busy {
			ui.Spinner().Style(s.FontSize(12), s.TextColor(onAccent))
		}
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(s.Medium), s.TextColor(onAccent))
	})
}

// appVersion is the app's version, the first part of Platform.Version.
func (a *App) appVersion() string {
	if a.d.Platform == nil {
		return ""
	}
	v, _, _ := strings.Cut(a.d.Platform.Version(), " · ")
	if v == "dev" { // an unbundled build: no version to show
		return ""
	}
	return v
}
