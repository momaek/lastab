package keys

import "testing"

func TestDisplay(t *testing.T) {
	cases := []struct{ acc, goos, want string }{
		{"CmdOrCtrl+Shift+C", "darwin", "⇧⌘C"},
		{"CmdOrCtrl+Shift+C", "windows", "Ctrl+Shift+C"},
		{"Ctrl+Alt+N", "darwin", "⌃⌥N"},
		{"CmdOrCtrl+`", "darwin", "⌘`"},
		{"Ctrl+Shift+Y", "windows", "Ctrl+Shift+Y"},
		{"CmdOrCtrl+k", "darwin", "⌘K"},
		// Named keys.
		{"Alt+Left", "darwin", "⌥←"},
		{"alt+LEFT", "windows", "Alt+Left"},
		{"Ctrl+Space", "darwin", "⌃Space"},
		{"Ctrl+Space", "windows", "Ctrl+Space"},
		{"CmdOrCtrl+Backspace", "darwin", "⌘⌫"},
		{"CmdOrCtrl+Delete", "darwin", "⌘⌦"},
		{"CmdOrCtrl+Delete", "windows", "Ctrl+Del"},
		{"Ctrl+Escape", "darwin", "⌃⎋"},
		{"CmdOrCtrl+Esc", "windows", "Ctrl+Esc"},
		{"CmdOrCtrl+Tab", "darwin", "⌘⇥"},
		{"Ctrl+Alt+PageDown", "darwin", "⌃⌥⇟"},
		{"Ctrl+PageUp", "windows", "Ctrl+PgUp"},
		{"CmdOrCtrl+Home", "darwin", "⌘↖"},
		{"CmdOrCtrl+End", "windows", "Ctrl+End"},
		{"CmdOrCtrl+Return", "windows", "Ctrl+Enter"},
		{"CmdOrCtrl+Plus", "darwin", "⌘+"},
		{"Ctrl++", "windows", "Ctrl++"},
		{"Alt+F12", "darwin", "⌥F12"},
	}
	for _, c := range cases {
		if got := Display(c.acc, c.goos); got != c.want {
			t.Errorf("Display(%q, %s) = %q; want %q", c.acc, c.goos, got, c.want)
		}
	}
	if Defaults("windows")[History] != "Ctrl+Shift+Y" || Defaults("darwin")[History] != "Cmd+Y" {
		t.Error("history defaults")
	}
}

func TestTableAndConflicts(t *testing.T) {
	tab := Table("darwin", map[Action]string{NewText: "Cmd+Alt+N"})
	if tab[NewText] != "Cmd+Alt+N" || tab[NewTodo] != "CmdOrCtrl+T" {
		t.Fatalf("table %v", tab)
	}
	if Canonical("CmdOrCtrl+Shift+c", "darwin") != "Shift+Cmd+C" || Canonical("CmdOrCtrl+Shift+c", "windows") != "Ctrl+Shift+C" {
		t.Error("canonical")
	}
	if a, ok := Conflict(tab, CopyAll, "Cmd+T", "darwin"); !ok || a != NewTodo {
		t.Errorf("conflict %v %v", a, ok)
	}
	if _, ok := Conflict(tab, NewTodo, "CmdOrCtrl+T", "darwin"); ok {
		t.Error("an action conflicts with itself")
	}
	if a, ok := Conflict(tab, NewText, "Cmd+,", "darwin"); !ok || a != Settings {
		t.Error("settings key not reserved")
	}
	if HasModifier("Shift+A", "darwin") || !HasModifier("Alt+A", "darwin") {
		t.Error("HasModifier")
	}
}
