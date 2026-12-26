package conformance

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// repoRoot is the repository, seen from the directory of this package.
//
//declscope:shared // the tests of the repository's data read it
const repoRoot = "../.."

// tree answers whether the things the data refers to exist.
//
//declscope:shared // check and tally look references up in it
type tree struct {
	root     string
	sections map[string]bool      // of docs/SPEC.md
	tests    map[string]*testFunc // by "dir.Name"
	symbols  map[string]map[string]bool
}

// testFunc is a function of a test file.
//
//declscope:shared // check and tally read what loadTree found
type testFunc struct {
	// plain: a plain "go test ./..." on Linux builds it, without tags.
	plain bool
	// skips: it, one of its subtests, or a function of the package it calls
	// can skip. Methods and helpers of other packages are not followed.
	skips bool

	// calls are the functions of the package it calls.
	//
	//declscope:private // only spreadSkips follows them
	calls []string
}

// specHeading matches the numbered headings and the appendices of the SPEC.
var specHeading = regexp.MustCompile(`(?m)^#{2,4} (?:Appendix )?([0-9]+(?:\.[0-9]+)*|[A-Z])\.? `)

// loadTree reads the SPEC and the test files under root.
//
//declscope:shared // the tests of the repository's data need it
func loadTree(root string) (*tree, error) {
	tr := &tree{root: root, sections: map[string]bool{}, tests: map[string]*testFunc{}, symbols: map[string]map[string]bool{}}
	spec, err := os.ReadFile(filepath.Join(root, "docs", "SPEC.md"))
	if err != nil {
		return nil, fmt.Errorf("read the SPEC: %w", err)
	}
	for _, m := range specHeading.FindAllSubmatch(spec, -1) {
		tr.sections[string(m[1])] = true
	}
	// The conditions of a plain test run: no tag but those of the platform.
	plain := build.Default
	plain.GOOS, plain.GOARCH, plain.CgoEnabled, plain.BuildTags = "linux", "amd64", false, nil
	err = filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Hidden directories hold no package; .claude holds worktrees.
			if name != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, "_test.go") {
			return nil
		}
		dir, err := filepath.Rel(root, filepath.Dir(name))
		if err != nil {
			return fmt.Errorf("directory of %s: %w", name, err)
		}
		matches, err := plain.MatchFile(filepath.Dir(name), d.Name())
		if err != nil {
			return fmt.Errorf("build constraints of %s: %w", name, err)
		}
		return tr.addTests(name, filepath.ToSlash(dir), matches)
	})
	if err != nil {
		return nil, fmt.Errorf("read the tests: %w", err)
	}
	tr.spreadSkips()
	return tr, nil
}

// addTests adds the functions of one test file.
func (tr *tree) addTests(name, dir string, plain bool) error {
	f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("parse: %w", err)
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil {
			continue
		}
		t := &testFunc{plain: plain}
		t.inspect(fn.Body)
		for i, c := range t.calls {
			t.calls[i] = dir + "." + c
		}
		tr.tests[dir+"."+fn.Name.Name] = t
	}
	return nil
}

// inspect finds the calls that decide whether n can skip, those in subtests
// included.
func (t *testFunc) inspect(n ast.Node) {
	ast.Inspect(n, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch f := call.Fun.(type) {
		case *ast.Ident:
			t.calls = append(t.calls, f.Name)
		case *ast.SelectorExpr:
			switch f.Sel.Name {
			case "Skip", "Skipf", "SkipNow":
				t.skips = true
			}
		}
		return true
	})
}

// spreadSkips marks the functions that call one that can skip.
func (tr *tree) spreadSkips() {
	for changed := true; changed; {
		changed = false
		for _, t := range tr.tests {
			for _, c := range t.calls {
				if callee := tr.tests[c]; !t.skips && callee != nil && callee.skips {
					t.skips, changed = true, true
				}
			}
		}
	}
}

// test returns the test function ref names, as "dir.TestName", or nil.
//
//declscope:shared // check looks references up, tally asks whether they count
func (tr *tree) test(ref string) *testFunc {
	if !strings.HasPrefix(ref[strings.LastIndex(ref, ".")+1:], "Test") {
		return nil
	}
	return tr.tests[ref]
}

// exists reports whether the repository has the file name.
//
//declscope:shared // check looks up the files evidence links to
func (tr *tree) exists(name string) bool {
	if !filepath.IsLocal(name) {
		return false
	}
	st, err := os.Stat(filepath.Join(tr.root, filepath.FromSlash(name)))
	return err == nil && st.Mode().IsRegular()
}

// checkCode returns an error unless ref, as "dir/file.go#Name" or
// "dir/file.go#Type.Method", names a declaration.
//
//declscope:shared // check reports the error
func (tr *tree) checkCode(ref string) error {
	name, symbol, ok := strings.Cut(ref, "#")
	if !ok || symbol == "" || path.Ext(name) != ".go" {
		return fmt.Errorf("code %q is not file.go#Symbol", ref)
	}
	if tr.symbols[name] == nil {
		if !tr.exists(name) {
			return fmt.Errorf("code %q: no such file", ref)
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(tr.root, filepath.FromSlash(name)), nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("code %q: %w", ref, err)
		}
		tr.symbols[name] = declared(f)
	}
	if !tr.symbols[name][symbol] {
		return fmt.Errorf("code %q: no such declaration in the file", ref)
	}
	return nil
}

// declared returns the names of the top-level declarations of f, methods as
// Type.Method.
func declared(f *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			name := d.Name.Name
			if d.Recv != nil {
				recv := d.Recv.List[0].Type
				if star, ok := recv.(*ast.StarExpr); ok {
					recv = star.X
				}
				if id, ok := recv.(*ast.Ident); ok {
					name = id.Name + "." + name
				}
			}
			names[name] = true
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					names[s.Name.Name] = true
				case *ast.ValueSpec:
					for _, n := range s.Names {
						names[n.Name] = true
					}
				}
			}
		}
	}
	return names
}

func TestLoadTree(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{
		"docs/SPEC.md": "## 5. Control\n### 5.4 Modes\n#### 6.4.1 Source\n### Appendix A. Defaults\n#### Server Greeting (64 octets)\n",
		"a/a.go":       "package a\n\ntype T struct{}\n\nfunc (*T) M() {}\n\nconst C, D = 1, 2\n",
		"a/a_test.go": `package a
func TestPlain(t *testing.T) { helper(t); t.Run("x", func(t *testing.T) {}) }
func TestSkipsInSubtest(t *testing.T) { t.Run("x", func(t *testing.T) { t.Skip() }) }
func TestSkips(t *testing.T) { t.Skipf("no peer") }
func TestSkipsInBubble(t *testing.T) { synctest.Test(t, func(t *testing.T) { t.SkipNow() }) }
func TestSkipsThroughHelpers(t *testing.T) { needOuter(t) }
func needOuter(t *testing.T) { need(t) }
func need(t *testing.T) { t.Skip() }
func helper(t *testing.T) {}
`,
		"a/tag_test.go":          "//go:build interop && linux\n\npackage a\n\nfunc TestTagged(t *testing.T) {}\n",
		"a/linux_test.go":        "//go:build linux\n\npackage a\n\nfunc TestLinux(t *testing.T) {}\n",
		"a/os_windows_test.go":   "package a\n\nfunc TestWindows(t *testing.T) {}\n",
		".claude/wt/b/b_test.go": "package b\n\nfunc TestOther(t *testing.T) {}\n",
	} {
		name = filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tr, err := loadTree(root)
	if err != nil {
		t.Fatal(err)
	}
	for s, want := range map[string]bool{"5": true, "5.4": true, "6.4.1": true, "A": true, "7": false, "S": false} {
		if tr.sections[s] != want {
			t.Errorf("SPEC section %s: %v, want %v", s, !want, want)
		}
	}
	for name, want := range map[string]testFunc{
		"a.TestPlain": {plain: true}, "a.TestSkips": {plain: true, skips: true}, "a.TestSkipsInSubtest": {plain: true, skips: true}, "a.TestSkipsInBubble": {plain: true, skips: true},
		"a.TestSkipsThroughHelpers": {plain: true, skips: true}, "a.TestTagged": {}, "a.TestLinux": {plain: true}, "a.TestWindows": {},
	} {
		if got := tr.test(name); got == nil || got.plain != want.plain || got.skips != want.skips {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}
	for _, name := range []string{"a.TestMissing", "a.helper", ".claude/wt/b.TestOther", "", "TestPlain"} {
		if tr.test(name) != nil {
			t.Errorf("found the test %q", name)
		}
	}
	for _, ref := range []string{"a/a.go#T", "a/a.go#T.M", "a/a.go#C", "a/a.go#D"} {
		if err := tr.checkCode(ref); err != nil {
			t.Error(err)
		}
	}
	for _, ref := range []string{"a/a.go", "a/a.go#", "a/a.go#M", "a/b.go#T", "docs/SPEC.md#T", "../a.go#T"} {
		if tr.checkCode(ref) == nil {
			t.Errorf("%q was found", ref)
		}
	}
}
