package api

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// registeredRoutes reads the pattern of every h, handle, Handle and HandleFunc call, whatever the file's
// build tag. A pattern it cannot read is an error, and so is a Handle or HandleFunc that is not
// called on the spot: a saved one could register routes unseen.
func registeredRoutes(files *token.FileSet, parsed []*ast.File) (routes []string, err error) {
	names := map[string][]string{} // what a constant or loop variable stands for
	for _, f := range parsed {
		for _, d := range f.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.CONST {
				for _, spec := range g.Specs {
					v := spec.(*ast.ValueSpec)
					for i, value := range v.Values {
						names[v.Names[i].Name] = append(names[v.Names[i].Name], stringValues(value, nil)...)
					}
				}
			}
		}
	}
	// The one call inside h and the one inside handle: their calls are the registrations.
	forwards := map[string]bool{"handle(pattern, s.wrap(fn), n)": true, "mux.Handle(pattern, fn)": true}
	called := map[ast.Node]bool{}
	var walk func(ast.Node) bool
	walk = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.RangeStmt:
			if v, ok := n.Value.(*ast.Ident); ok {
				ast.Inspect(n.X, walk)
				names[v.Name] = stringValues(n.X, names)
				ast.Inspect(n.Body, walk)
				delete(names, v.Name)
				return false
			}
		case *ast.SelectorExpr:
			if (n.Sel.Name == "Handle" || n.Sel.Name == "HandleFunc") && !called[n] {
				err = errors.Join(err, fmt.Errorf("%s: call %s here, so that its route is seen", files.Position(n.Pos()), types.ExprString(n)))
			}
		case *ast.CallExpr:
			fn := types.ExprString(n.Fun)
			method := strings.HasSuffix(fn, ".Handle") || strings.HasSuffix(fn, ".HandleFunc")
			if !method && (len(n.Args) < 2 || fn != "h" && fn != "handle") || len(n.Args) == 0 {
				return true
			}
			called[n.Fun] = true
			if call := types.ExprString(n); forwards[call] {
				delete(forwards, call)
				return true
			}
			patterns := stringValues(n.Args[0], names)
			if patterns == nil {
				err = errors.Join(err, fmt.Errorf("%s: cannot read this route's pattern", files.Position(n.Pos())))
			}
			routes = append(routes, patterns...)
		}
		return true
	}
	for _, f := range parsed {
		ast.Inspect(f, walk)
	}
	return routes, err
}

// stringValues are the strings e stands for, or nil when any of them cannot be read.
func stringValues(e ast.Expr, names map[string][]string) (out []string) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if s, err := strconv.Unquote(e.Value); err == nil {
			return []string{s}
		}
	case *ast.Ident:
		return names[e.Name]
	case *ast.BinaryExpr:
		for _, a := range stringValues(e.X, names) {
			for _, b := range stringValues(e.Y, names) {
				out = append(out, a+b)
			}
		}
	case *ast.CompositeLit:
		for _, item := range e.Elts {
			values := stringValues(item, names)
			if values == nil {
				return nil
			}
			out = append(out, values...)
		}
	}
	return out
}

// sourceRoutes are the patterns of every route registered under server/, in either build.
func sourceRoutes(t *testing.T) []string {
	t.Helper()
	files := token.NewFileSet()
	var parsed []*ast.File
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		parsed = append(parsed, f)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	routes, err := registeredRoutes(files, parsed)
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

// TestRouteAuthorizationMatrixListsEveryRoute: each registered route has one row in the matrix and
// answers its own path, and each row has a route. A row for every method is written `* /path`.
func TestRouteAuthorizationMatrixListsEveryRoute(t *testing.T) {
	t.Parallel()
	routes := sourceRoutes(t)
	doc, err := os.ReadFile("../../../docs/security/route-authorization.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]int{}
	for _, row := range regexp.MustCompile("(?m)^\\| `([A-Z*]+ /[^`]*)`").FindAllStringSubmatch(string(doc), -1) {
		rows[strings.TrimPrefix(row[1], "* ")]++
	}

	e := newEnv(t)
	mux := http.NewServeMux()
	e.srv.routes(mux)
	e.srv.luma.Routes(mux)
	wildcard := regexp.MustCompile(`\{\w+\}`)
	for _, pattern := range routes {
		if rows[pattern] != 1 {
			t.Errorf("%q has %d rows in the route authorization matrix, want 1", pattern, rows[pattern])
		}
		delete(rows, pattern)
		method, path, ok := strings.Cut(pattern, " ")
		if !ok {
			method, path = http.MethodPost, pattern
		}
		path = wildcard.ReplaceAllString(strings.TrimSuffix(path, "{$}"), "x")
		want := pattern
		if strings.HasPrefix(path, "/auth/dev") && !DevBuild {
			want = "/" // not registered in a release: the front end answers
		}
		if _, got := mux.Handler(httptest.NewRequest(method, path, nil)); got != want {
			t.Errorf("%s %s is answered by %q, want %q", method, path, got, want)
		}
	}
	for pattern := range rows {
		t.Errorf("the route authorization matrix has a row for %q, which is not registered", pattern)
	}
}

func TestRouteScanner(t *testing.T) {
	t.Parallel()
	tests := map[string]string{}
	tests[`mux.HandleFunc("GET /api/direct", s.wrap(list))`] = "GET /api/direct"
	tests[`h("GET /api/one", list, officer); handle("GET /two", page, public)`] = "GET /api/one, GET /two"
	for _, unreadable := range []string{
		`reg := mux.HandleFunc; reg("GET /saved", page)`,
		`regs := []func(string, http.Handler){mux.Handle}; regs[0]("GET /b", page)`,
		`for _, reg := range list(mux.Handle) { reg("GET /c", page) }`,
		`(mux.Handle)("GET /d", page)`,
		`(*http.ServeMux).Handle(mux, "GET /e", page)`,
		`mux.Handle(route())`,
		`for _, p := range []string{"/a", path()} { h("OPTIONS "+p, cors, public) }`,
		`for _, p := range []string{"/a", other.Path} { h("OPTIONS "+p, cors, public) }`,
	} {
		tests[unreadable] = ""
	}
	for body, want := range tests {
		files := token.NewFileSet()
		f, err := parser.ParseFile(files, "fixture.go", "package api\nfunc routes() {\nhandle := func(pattern string, fn http.Handler, n need) { needs[pattern] = n; mux.Handle(pattern, fn) }\nh := func(pattern string, fn handlerFunc, n need) { handle(pattern, s.wrap(fn), n) }\n"+body+"\n}", parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		routes, err := registeredRoutes(files, []*ast.File{f})
		if got := strings.Join(routes, ", "); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: read %q, error %v, want %q", body, got, err, want)
		}
	}
}
