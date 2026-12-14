package api

import (
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var updateRoutes = flag.Bool("update", false, "rewrite testdata/routes.txt from the route registrations")

const (
	serverDir      = "../.." // the Go module, from this package
	routeInventory = "testdata/routes.txt"
	routeMatrix    = "../../../docs/security/route-authorization.md"
	routeHeader    = `# Every route the server registers and the file that registers it, read from the source.
# A pattern without a method answers every method. Routes in devauth_on.go exist in dev builds only.
# Written by: go test ./internal/api -run TestRouteInventory -update
`
)

type route struct{ pattern, file string }

// registeredRoutes reads every registration in the module's source, whatever its build tag:
// h("GET /path", …) in this package, and mux.Handle or mux.HandleFunc anywhere. A pattern it
// cannot work out fails the test, so a new way to register a route cannot go unnoticed.
func registeredRoutes(t *testing.T) []route {
	t.Helper()
	files := token.NewFileSet()
	packages := map[string][]*ast.File{}
	err := filepath.WalkDir(serverDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		packages[filepath.Dir(path)] = append(packages[filepath.Dir(path)], f)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var routes []route
	for dir, parsed := range packages {
		names := stringConstants(parsed)
		for _, f := range parsed {
			s := &routeScan{t: t, files: files, helper: filepath.Base(dir) == "api"}
			s.walk(f, names)
			routes = append(routes, s.routes...)
		}
	}
	slices.SortFunc(routes, func(a, b route) int { return strings.Compare(a.pattern+"\t"+a.file, b.pattern+"\t"+b.file) })
	return routes
}

// stringConstants are a package's constants that are string literals.
func stringConstants(parsed []*ast.File) map[string][]string {
	names := map[string][]string{}
	for _, f := range parsed {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				v := spec.(*ast.ValueSpec)
				for i, name := range v.Names {
					if i < len(v.Values) {
						if s := stringValues(v.Values[i], nil); s != nil {
							names[name.Name] = s
						}
					}
				}
			}
		}
	}
	return names
}

type routeScan struct {
	t      *testing.T
	files  *token.FileSet
	helper bool // h registers routes in this package
	routes []route
}

// walk collects the registrations under n. names are the strings an identifier can stand for:
// constants, and inside a loop over literals each of them.
func (s *routeScan) walk(n ast.Node, names map[string][]string) {
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.RangeStmt:
			list, isList := n.X.(*ast.CompositeLit)
			name, isName := n.Value.(*ast.Ident)
			if !isList || !isName {
				return true
			}
			inside := maps.Clone(names)
			inside[name.Name] = nil
			for _, e := range list.Elts {
				inside[name.Name] = append(inside[name.Name], stringValues(e, names)...)
			}
			s.walk(n.Body, inside)
			return false
		case *ast.CallExpr:
			if s.registers(n) {
				at := s.files.Position(n.Pos())
				patterns := stringValues(n.Args[0], names)
				if len(patterns) == 0 {
					s.t.Fatalf("%s: cannot read this route's pattern: use a literal, a constant or a loop over literals", at)
				}
				for _, p := range patterns {
					s.routes = append(s.routes, route{p, filepath.Base(at.Filename)})
				}
			}
		}
		return true
	})
}

func (s *routeScan) registers(call *ast.CallExpr) bool {
	if len(call.Args) != 2 {
		return false
	}
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return s.helper && fn.Name == "h"
	case *ast.SelectorExpr:
		if fn.Sel.Name != "Handle" && fn.Sel.Name != "HandleFunc" {
			return false
		}
		// The body of h itself: mux.HandleFunc(pattern, s.wrap(fn)).
		if inner, ok := call.Args[1].(*ast.CallExpr); ok {
			if wrap, ok := inner.Fun.(*ast.SelectorExpr); ok && wrap.Sel.Name == "wrap" {
				return false
			}
		}
		return true
	}
	return false
}

// stringValues are the strings e can be, or nil when that cannot be read from the source.
func stringValues(e ast.Expr, names map[string][]string) []string {
	switch e := e.(type) {
	case *ast.BasicLit:
		if s, err := strconv.Unquote(e.Value); err == nil && e.Kind == token.STRING {
			return []string{s}
		}
	case *ast.Ident:
		return names[e.Name]
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return nil
		}
		var out []string
		for _, a := range stringValues(e.X, names) {
			for _, b := range stringValues(e.Y, names) {
				out = append(out, a+b)
			}
		}
		return out
	}
	return nil
}

// TestRouteInventory keeps testdata/routes.txt equal to the registrations, and checks the list
// against the router itself: each pattern must be the one that answers its own path.
func TestRouteInventory(t *testing.T) {
	routes := registeredRoutes(t)
	var b strings.Builder
	b.WriteString(routeHeader)
	for _, r := range routes {
		b.WriteString(r.pattern + "\t" + r.file + "\n")
	}
	if *updateRoutes {
		if err := os.WriteFile(routeInventory, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := os.ReadFile(routeInventory)
	if err != nil {
		t.Fatal(err)
	}
	have, want := strings.Split(strings.ReplaceAll(string(saved), "\r\n", "\n"), "\n"), strings.Split(b.String(), "\n")
	if !slices.Equal(have, want) {
		for _, line := range want {
			if !slices.Contains(have, line) {
				t.Errorf("registered but not listed: %q", line)
			}
		}
		for _, line := range have {
			if !slices.Contains(want, line) {
				t.Errorf("listed but not registered: %q", line)
			}
		}
		t.Fatalf("%s is out of date: run go test ./internal/api -run TestRouteInventory -update", routeInventory)
	}

	e := newEnv(t)
	mux := http.NewServeMux()
	e.srv.routes(mux)
	e.srv.luma.Routes(mux)
	wildcard := regexp.MustCompile(`\{\w+\}`)
	for _, r := range routes {
		method, path, ok := strings.Cut(r.pattern, " ")
		if !ok {
			method, path = http.MethodPost, r.pattern
		}
		path = wildcard.ReplaceAllString(strings.TrimSuffix(path, "{$}"), "x")
		want := r.pattern
		if r.file == "devauth_on.go" && !DevBuild {
			want = "/" // not registered in a release: the front end answers
		}
		if _, got := mux.Handler(httptest.NewRequest(method, path, nil)); got != want {
			t.Errorf("%s %s is answered by %q, want %q", method, path, got, want)
		}
	}
	t.Logf("%d registrations", len(routes))
}

// TestRouteAuthorizationMatrixListsEveryRoute: each registered route has one row in the matrix,
// and each row a registered route. A row for every method is written `* /path`.
func TestRouteAuthorizationMatrixListsEveryRoute(t *testing.T) {
	doc, err := os.ReadFile(routeMatrix)
	if err != nil {
		t.Fatal(err)
	}
	cell := regexp.MustCompile("^\\| `([^`]+)`")
	rows := map[string]int{}
	inTable := false
	for _, line := range strings.Split(string(doc), "\n") {
		if !strings.HasPrefix(line, "|") {
			inTable = false
		} else if strings.HasPrefix(line, "| Method / path |") {
			inTable = true
		} else if m := cell.FindStringSubmatch(line); inTable && m != nil {
			rows[strings.TrimPrefix(m[1], "* ")]++
		}
	}
	for _, r := range registeredRoutes(t) {
		if n := rows[r.pattern]; n != 1 {
			t.Errorf("%q (%s) has %d rows in the route authorization matrix, want 1", r.pattern, r.file, n)
		}
		delete(rows, r.pattern)
	}
	for pattern := range rows {
		t.Errorf("the route authorization matrix has a row for %q, which is not registered", pattern)
	}
}
