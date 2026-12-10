// Package archtest checks rules about the repository's layout that the
// compiler doesn't: which packages may import MyGo, what views may not
// hard-code, and that .gitignore keeps scripts/build. It parses sources
// with the standard library only, so it runs without the module cache.
package archtest

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	module = "github.com/momaek/lastab"
	mygo   = "github.com/egoist/mygo"
	root   = "../.."
)

// imports returns the import paths of the non-test Go files in dir.
func imports(t *testing.T, dir string) map[string][]string {
	t.Helper()
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join(root, dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range af.Imports {
			p, _ := strconv.Unquote(s.Path.Value)
			out[p] = append(out[p], filepath.Base(f))
		}
	}
	return out
}

// goPackages lists the directories under dir, relative to the repository,
// that hold Go files.
func goPackages(t *testing.T, dir string) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if m, _ := filepath.Glob(filepath.Join(p, "*.go")); len(m) > 0 {
			rel, _ := filepath.Rel(root, p)
			dirs = append(dirs, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

// mygoAllowed are the internal packages that may import MyGo, exactly:
// subpackages such as internal/ui/keys are checked. The rest are the
// business layer the CLI shares, which must build without MyGo.
var mygoAllowed = []string{"internal/ui", "internal/shell", "internal/theme"}

func TestOnlyUIPackagesImportMyGo(t *testing.T) {
	for _, dir := range goPackages(t, "internal") {
		if slices.Contains(mygoAllowed, dir) {
			continue
		}
		for p, files := range imports(t, dir) {
			if p == mygo || strings.HasPrefix(p, mygo+"/") {
				t.Errorf("%s imports %s (%v); only %v may", dir, p, files, mygoAllowed)
			}
		}
	}
}

// The lastab CLI runs without the app: it must not reach MyGo, directly or
// through another package of this module.
func TestCLIDoesNotReachMyGo(t *testing.T) {
	seen := map[string]bool{}
	var walk func(dir string, path []string)
	walk = func(dir string, path []string) {
		if seen[dir] {
			return
		}
		seen[dir] = true
		for p := range imports(t, dir) {
			if p == mygo || strings.HasPrefix(p, mygo+"/") {
				t.Errorf("cmd/lastab reaches %s through %s", p, strings.Join(append(path, dir), " -> "))
			}
			if rel, ok := strings.CutPrefix(p, module+"/"); ok {
				walk(rel, append(path, dir))
			}
		}
	}
	walk("cmd/lastab", nil)
}

// Views take colors from theme.P, never literals, so both appearances
// and the accent apply. Shadows are rgba of black by design (tokens.json's
// "shadow"), so s.RGBA(0, 0, 0, a) is allowed. MyGo's colors are in package
// style, imported as s.
func TestViewsHaveNoColorLiterals(t *testing.T) {
	blackShadow := regexp.MustCompile(`^s\.RGBA\(0, 0, 0, [0-9.]+\)$`)
	files, _ := filepath.Glob(filepath.Join(root, "internal/ui", "*.go"))
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		af, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "s" && x.Name != "style" {
				return true
			}
			switch sel.Sel.Name {
			case "Hex", "RGB", "RGBA", "ParseHex", "Oklch", "P3":
				text := string(src[fset.Position(call.Pos()).Offset:fset.Position(call.End()).Offset])
				if !blackShadow.MatchString(text) {
					t.Errorf("%s: %s; use a color of theme.P", fset.Position(call.Pos()), text)
				}
			}
			return true
		})
	}
}

// .gitignore must anchor the build output: a bare "build/" also ignores
// scripts/build, which once went missing from a commit that way.
func TestGitignoreKeepsScriptsBuild(t *testing.T) {
	f, err := os.Open(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "build/" || line == "build" || line == "**/build/" {
			t.Errorf(".gitignore has %q, which ignores scripts/build; write /build/", line)
		}
	}
}
