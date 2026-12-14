package api

import (
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// CI runs the dev build of this package with -run, because the other tests already ran in
// the normal build. A test that exists only in the dev build and that the pattern misses
// would run nowhere, so this fails for it. ./cmd/... runs whole.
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

	builds := func(expr constraint.Expr, dev bool) bool {
		return expr.Eval(func(tag string) bool {
			return tag == "linux" || tag == "unix" || tag == "cgo" || (dev && tag == "dev")
		})
	}
	found := 0
	err = filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		devOnly := false
		for _, group := range f.Comments {
			for _, c := range group.List {
				if c.Pos() < f.Package && constraint.IsGoBuild(c.Text) {
					expr, err := constraint.Parse(c.Text)
					if err != nil {
						return err
					}
					devOnly = builds(expr, true) && !builds(expr, false)
				}
			}
		}
		if !devOnly {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(path))
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !regexp.MustCompile(`^(Test|Fuzz|Example)`).MatchString(fn.Name.Name) {
				continue
			}
			found++
			switch {
			case strings.HasPrefix(dir, "../../cmd/"):
			case dir != "../../internal/api":
				t.Errorf("%s: CI does not run the dev build of this package, so %s never runs", path, fn.Name.Name)
			case !selected.MatchString(fn.Name.Name):
				t.Errorf("%s: the dev step in ci.yml does not select %s; add it to -run", path, fn.Name.Name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Fatal("no dev-build test found: the search is broken")
	}
}
