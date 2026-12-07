package skill

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// SKILL.md is how agents learn the lastab CLI, and Settings offers to
// reinstall it only when its version rises. These tests keep both honest.
// They read cmd/lastab's source rather than import it, so they run without
// SQLite.

var update = flag.Bool("update", false, "rewrite testdata/version.golden after a deliberate SKILL.md change")

const golden = "testdata/version.golden"

// body is SKILL.md without its version line, so the hash tracks content.
func body() []byte { return versionRe.ReplaceAll(Template, nil) }

func TestVersionRisesWithContent(t *testing.T) {
	sum := sha256.Sum256(body())
	got := fmt.Sprintf("%d %s\n", Version(Template), hex.EncodeToString(sum[:]))
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	var wantV int
	var wantSum string
	if _, err := fmt.Sscanf(string(b), "%d %s", &wantV, &wantSum); err != nil {
		t.Fatalf("%s: %v", golden, err)
	}
	switch v := Version(Template); {
	case got == string(b):
	case v <= wantV:
		t.Errorf("skill/SKILL.md changed but lastab-skill-version is still %d: raise it to %d so installed copies are offered the update, then run go test ./skill -update", v, wantV+1)
	default:
		t.Errorf("lastab-skill-version rose to %d: run go test ./skill -update to record it", v)
	}
}

// cli is what cmd/lastab/main.go declares: its exit codes, subcommands
// and flags.
type cli struct {
	exits    map[string]int
	commands []string
	flags    []string
}

func parseCLI(t *testing.T) cli {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "../cmd/lastab/main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	c := cli{exits: map[string]int{}}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ValueSpec:
			for i, name := range x.Names {
				if strings.HasPrefix(name.Name, "exit") && i < len(x.Values) {
					if lit, ok := x.Values[i].(*ast.BasicLit); ok && lit.Kind == token.INT {
						c.exits[name.Name], _ = strconv.Atoi(lit.Value)
					}
				}
			}
		case *ast.KeyValueExpr:
			if k, ok := x.Key.(*ast.Ident); ok && k.Name == "Use" {
				if lit, ok := x.Value.(*ast.BasicLit); ok {
					s, _ := strconv.Unquote(lit.Value)
					if name := strings.Fields(s)[0]; name != "lastab" {
						c.commands = append(c.commands, name)
					}
				}
			}
		case *ast.CallExpr:
			// cmd.Flags().StringVar(&v, "name", ...) and .Bool("name", ...)
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok || len(x.Args) < 2 {
				return true
			}
			idx := 1
			if !strings.HasSuffix(sel.Sel.Name, "Var") {
				idx = 0
			}
			if inner, ok := sel.X.(*ast.CallExpr); ok {
				if s, ok := inner.Fun.(*ast.SelectorExpr); ok && (s.Sel.Name == "Flags" || s.Sel.Name == "PersistentFlags") {
					if lit, ok := x.Args[idx].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						name, _ := strconv.Unquote(lit.Value)
						c.flags = append(c.flags, name)
					}
				}
			}
		}
		return true
	})
	if len(c.exits) == 0 || len(c.commands) == 0 || len(c.flags) == 0 {
		t.Fatalf("found nothing in cmd/lastab/main.go: %+v", c)
	}
	return c
}

func section(t *testing.T, heading string) string {
	t.Helper()
	i := bytes.Index(Template, []byte("\n"+heading+"\n"))
	if i < 0 {
		t.Fatalf("SKILL.md has no %q section", heading)
	}
	rest := string(Template[i+len(heading)+2:])
	if j := strings.Index(rest, "\n## "); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

func TestExitCodesMatchCLI(t *testing.T) {
	c := parseCLI(t)
	documented := map[int]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\|\s*(\d+)\s*\|`).FindAllStringSubmatch(section(t, "## Exit codes"), -1) {
		n, _ := strconv.Atoi(m[1])
		documented[n] = true
	}
	codes := map[int]bool{}
	for name, n := range c.exits {
		codes[n] = true
		if !documented[n] {
			t.Errorf("SKILL.md's exit code table lacks %d (%s in cmd/lastab)", n, name)
		}
	}
	for n := range documented {
		if !codes[n] {
			t.Errorf("SKILL.md documents exit code %d, which cmd/lastab doesn't define", n)
		}
	}
}

func TestCommandsMatchCLI(t *testing.T) {
	c := parseCLI(t)
	lines := regexp.MustCompile(`(?m)^lastab (\w+)(.*)$`).FindAllStringSubmatch(section(t, "## Commands"), -1)
	var shown []string
	for _, l := range lines {
		shown = append(shown, l[1])
		if !slices.Contains(c.commands, l[1]) {
			t.Errorf("SKILL.md shows `lastab %s`, which cmd/lastab doesn't have", l[1])
		}
		for _, f := range regexp.MustCompile(`--([a-z][a-z-]*)`).FindAllStringSubmatch(l[2], -1) {
			if !slices.Contains(c.flags, f[1]) {
				t.Errorf("SKILL.md shows `lastab %s --%s`, a flag cmd/lastab doesn't have", l[1], f[1])
			}
		}
	}
	for _, cmd := range c.commands {
		if cmd != "version" && !slices.Contains(shown, cmd) {
			t.Errorf("SKILL.md doesn't show `lastab %s`", cmd)
		}
	}
}
