package api

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// CI runs the normal build of every test, then the dev build of all of ./cmd/... but only
// of the tests of this package that -run selects. The tests below keep that enough: they
// fail when something that needs the dev build would not run in one.

// sharedDevUses lists the code outside the dev-build files that behaves differently in a dev
// build ("file function name"), with the selected test that covers the difference.
var sharedDevUses = map[string]string{
	// Registers the /auth/dev routes, which only a dev build has.
	"routes.go routes registerDev": "TestDevLoginNeedsTheDevBuildAndDEV_AUTH",
	// Refuses to run against the live Google account in a normal build.
	"orgcal_copy_check.go CheckCalendarCopy DevBuild": "TestCalendarCopyLiveCheckAgainstFake",
}

func TestCIRunsEveryDevBuildTest(t *testing.T) {
	raw, err := os.ReadFile("../../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var selected *regexp.Regexp
	cmdWhole := false
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.Contains(line, "go test ") || !strings.Contains(line, "-tags dev") {
			continue
		}
		run := regexp.MustCompile(`-run '([^']*)'`).FindStringSubmatch(line)
		if strings.Contains(line, "./internal/api") {
			if run == nil || selected != nil {
				t.Fatalf("want one dev-build run of ./internal/api, with -run '…': %s", line)
			}
			selected = regexp.MustCompile(run[1])
		}
		if strings.Contains(line, "./cmd/...") && run == nil {
			cmdWhole = true
		}
	}
	if selected == nil || !cmdWhole {
		t.Fatalf("ci.yml must run the dev build of ./internal/api (found: %v) and of all of ./cmd/... (found: %v)", selected != nil, cmdWhole)
	}
	if !selected.MatchString("TestP2AnonymousRouteMatrix") {
		t.Error("the dev build must run TestP2AnonymousRouteMatrix: it has routes the normal build lacks")
	}
	for _, problem := range devBuildGaps(t, "../..", selected, sharedDevUses) {
		t.Error(problem)
	}
}

// devBuildGaps lists what needs the dev build and does not run in it, for the module at
// root, when the dev build of internal/api runs only the selected tests.
func devBuildGaps(t *testing.T, root string, selected *regexp.Regexp, uses map[string]string) []string {
	t.Helper()
	// The go tool's own choice of files, as on the runner, with and without the tag.
	normal := build.Default
	normal.GOOS, normal.GOARCH, normal.CgoEnabled, normal.BuildTags = "linux", "amd64", true, nil
	dev := normal
	dev.BuildTags = []string{"dev"}

	type source struct {
		name string
		ast  *ast.File
	}
	var gaps []string
	var shared []source
	inNormal, inDev := map[string]bool{}, map[string]bool{} // names declared in one build only
	devTests := map[string]bool{}                           // tests of internal/api in the dev build
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || path == filepath.Join(root, "cmd") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		dir, name := filepath.Split(path)
		n, err := normal.MatchFile(dir, name)
		if err != nil {
			return err
		}
		v, err := dev.MatchFile(dir, name)
		if err != nil {
			return err
		}
		if filepath.Clean(dir) != filepath.Join(root, "internal", "api") {
			code, err := os.ReadFile(path)
			if n != v || strings.Contains(string(code), "api.DevBuild") {
				gaps = append(gaps, fmt.Sprintf("%s: depends on the dev build, but CI runs the dev build only of internal/api and cmd", path))
			}
			return err
		}
		if !n && !v {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		if n && v {
			shared = append(shared, source{name, f})
		}
		for _, decl := range f.Decls {
			for _, declared := range declaredNames(decl) {
				if n != v {
					inNormal[declared], inDev[declared] = inNormal[declared] || n, inDev[declared] || v
				}
				if v && isTest(name, decl) {
					devTests[declared] = true
					if !n && !selected.MatchString(declared) {
						gaps = append(gaps, fmt.Sprintf("%s: %s exists only in the dev build and the dev step in ci.yml does not select it; add it to -run", name, declared))
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// A shared file can only use a name that both builds declare, each in its own way.
	left := map[string]string{}
	for use, test := range uses {
		left[use] = test
		if !devTests[test] || !selected.MatchString(test) {
			gaps = append(gaps, fmt.Sprintf("sharedDevUses: %q names %s, which the dev step does not run", use, test))
		}
	}
	for _, src := range shared {
		for _, decl := range src.ast.Decls {
			in := strings.Join(declaredNames(decl), ",")
			ast.Inspect(decl, func(node ast.Node) bool {
				id, ok := node.(*ast.Ident)
				if !ok || !inNormal[id.Name] || !inDev[id.Name] {
					return true
				}
				switch use := src.name + " " + in + " " + id.Name; {
				case isTest(src.name, decl) && selected.MatchString(in):
				case isTest(src.name, decl):
					gaps = append(gaps, fmt.Sprintf("%s: %s reads %s and the dev step in ci.yml does not select it; add it to -run", src.name, in, id.Name))
				case strings.HasSuffix(src.name, "_test.go"):
					gaps = append(gaps, fmt.Sprintf("%s: the helper %s reads %s, so the tests that call it would need the dev build; read it in a selected test instead", src.name, in, id.Name))
				case left[use] != "":
					delete(left, use) // one entry allows one use
				default:
					gaps = append(gaps, fmt.Sprintf("%s: %s uses %s, which differs in the dev build; cover it with a selected test and add %q to sharedDevUses", src.name, in, id.Name, use))
				}
				return true
			})
		}
	}
	for use := range left {
		gaps = append(gaps, fmt.Sprintf("sharedDevUses: %q is no longer in the code; remove it", use))
	}
	slices.Sort(gaps)
	return gaps
}

func declaredNames(decl ast.Decl) []string {
	var names []string
	switch d := decl.(type) {
	case *ast.FuncDecl:
		names = append(names, d.Name.Name)
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			switch s := spec.(type) {
			case *ast.ValueSpec:
				for _, id := range s.Names {
					names = append(names, id.Name)
				}
			case *ast.TypeSpec:
				names = append(names, s.Name.Name)
			}
		}
	}
	return names
}

func isTest(file string, decl ast.Decl) bool {
	fn, ok := decl.(*ast.FuncDecl)
	return ok && fn.Recv == nil && strings.HasSuffix(file, "_test.go") &&
		regexp.MustCompile(`^(Test|Fuzz|Example)`).MatchString(fn.Name.Name)
}

// Each case adds one file to a small module that has no gap, and must be reported.
func TestDevBuildGapsAreFound(t *testing.T) {
	const branch = "if DevBuild { return }"
	for _, c := range []struct{ name, file, code, want string }{
		{"nothing added", "", "", ""},
		{"selected dev-only test", "internal/api/new_test.go", "//go:build dev\n\npackage api\nfunc TestDevNew() {}", ""},
		{"dev-only test", "internal/api/new_test.go", "//go:build dev\n\npackage api\nfunc TestLogin() {}", "TestLogin exists only in the dev build"},
		{"dev and the runner's architecture", "internal/api/new_test.go", "//go:build dev && amd64\n\npackage api\nfunc TestLogin() {}", "TestLogin exists only in the dev build"},
		{"dev and the runner's system in the file name", "internal/api/new_linux_test.go", "//go:build dev\n\npackage api\nfunc TestLogin() {}", "TestLogin exists only in the dev build"},
		{"dev-only test of another package", "internal/other/new_test.go", "//go:build dev && amd64\n\npackage other\nfunc TestDevOther() {}", "only of internal/api and cmd"},
		{"dev-only code of another package", "internal/other/new.go", "//go:build !dev\n\npackage other", "only of internal/api and cmd"},
		{"shared code of another package", "internal/other/new.go", "package other\nvar dev = api.DevBuild", "only of internal/api and cmd"},
		{"cmd runs whole", "cmd/app/new_test.go", "//go:build dev\n\npackage main\nfunc TestLogin() {}", ""},
		{"shared test", "internal/api/new_test.go", "package api\nfunc TestLogin() { " + branch + " }", "TestLogin reads DevBuild"},
		{"selected shared test", "internal/api/new_test.go", "package api\nfunc TestDevShared() { " + branch + " }", ""},
		{"shared test helper", "internal/api/new_test.go", "package api\nfunc login() { " + branch + " }", "the helper login reads DevBuild"},
		{"shared code", "internal/api/new.go", "package api\nfunc login() { " + branch + " }", "login uses DevBuild"},
		{"second use in listed code", "internal/api/check.go", "package api\nfunc check() { " + branch + "; " + branch + " }", "check uses DevBuild"},
		{"listed code gone", "internal/api/check.go", "package api\nfunc check() {}", "no longer in the code"},
		{"covering test gone", "internal/api/dev_test.go", "//go:build dev\n\npackage api", "names TestDevCheck, which the dev step does not run"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			files := map[string]string{
				"internal/api/dev_on.go":   "//go:build dev\n\npackage api\nconst DevBuild = true",
				"internal/api/dev_off.go":  "//go:build !dev\n\npackage api\nconst DevBuild = false",
				"internal/api/check.go":    "package api\nfunc check() { " + branch + " }",
				"internal/api/dev_test.go": "//go:build dev\n\npackage api\nfunc TestDevCheck() {}",
			}
			if c.file != "" {
				files[c.file] = c.code
			}
			for name, code := range files {
				path := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(code), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := devBuildGaps(t, root, regexp.MustCompile("^TestDev"), map[string]string{"check.go check DevBuild": "TestDevCheck"})
			if c.want == "" && len(got) != 0 {
				t.Fatalf("no gap wanted: %q", got)
			}
			if c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)) {
				t.Fatalf("want one gap with %q, got %q", c.want, got)
			}
		})
	}
}
