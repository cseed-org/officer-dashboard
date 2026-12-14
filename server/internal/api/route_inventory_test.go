package api

import (
	"errors"
	"flag"
	"fmt"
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
// cannot work out fails the test.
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
		found, err := scanRoutes(files, parsed, filepath.Base(dir) == "api")
		if err != nil {
			t.Fatal(err)
		}
		routes = append(routes, found...)
	}
	slices.SortFunc(routes, func(a, b route) int { return strings.Compare(a.pattern+"\t"+a.file, b.pattern+"\t"+b.file) })
	return routes
}

// scanRoutes reads one package. helper: its routes are registered through h.
func scanRoutes(files *token.FileSet, parsed []*ast.File, helper bool) ([]route, error) {
	s := &routeScan{files: files, helper: helper}
	names := stringConstants(parsed)
	for _, f := range parsed {
		s.walk(f, names)
	}
	return s.routes, errors.Join(s.unread...)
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
	files    *token.FileSet
	helper   bool
	forwards string // inside the body of h: the parameter it passes on to the mux
	routes   []route
	unread   []error
}

// walk collects the registrations under n. names are the strings an identifier can stand for:
// constants, and inside a loop over literals each of them.
func (s *routeScan) walk(n ast.Node, names map[string][]string) {
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if body, param := helperBody(n); s.helper && body != nil {
				s.forwards = param
				s.walk(body, names)
				s.forwards = ""
				return false
			}
		case *ast.RangeStmt:
			if name, ok := n.Value.(*ast.Ident); ok {
				inside := maps.Clone(names)
				inside[name.Name] = listValues(n.X, names)
				s.walk(n.Body, inside)
				return false
			}
		case *ast.CallExpr:
			if !s.registers(n) {
				return true
			}
			at := s.files.Position(n.Pos())
			patterns := stringValues(n.Args[0], names)
			if len(patterns) == 0 {
				s.unread = append(s.unread, fmt.Errorf("%s: cannot read this route's pattern: use a literal, a constant or a loop over literals", at))
			}
			for _, p := range patterns {
				s.routes = append(s.routes, route{p, filepath.Base(at.Filename)})
			}
		}
		return true
	})
}

// helperBody is the body of `h := func(pattern string, …) { … }` and the name of its pattern.
func helperBody(n *ast.AssignStmt) (*ast.BlockStmt, string) {
	if len(n.Lhs) != 1 || len(n.Rhs) != 1 {
		return nil, ""
	}
	name, isName := n.Lhs[0].(*ast.Ident)
	fn, isFunc := n.Rhs[0].(*ast.FuncLit)
	if !isName || !isFunc || name.Name != "h" || len(fn.Type.Params.List) == 0 || len(fn.Type.Params.List[0].Names) == 0 {
		return nil, ""
	}
	return fn.Body, fn.Type.Params.List[0].Names[0].Name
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
		// h passing its own pattern on: the calls of h are the registrations.
		param, ok := call.Args[0].(*ast.Ident)
		return s.forwards == "" || !ok || param.Name != s.forwards
	}
	return false
}

// listValues are the strings in a list literal, or nil when any of them cannot be read: a route
// that uses the loop variable then fails the scan instead of losing that element.
func listValues(e ast.Expr, names map[string][]string) []string {
	list, ok := e.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range list.Elts {
		values := stringValues(item, names)
		if len(values) == 0 {
			return nil
		}
		out = append(out, values...)
	}
	return out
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
	for _, problem := range matrixProblems(string(doc), registeredRoutes(t)) {
		t.Error(problem)
	}
}

func matrixProblems(doc string, routes []route) []string {
	cell := regexp.MustCompile("^\\| `([^`]+)`")
	rows := map[string]int{}
	inTable := false
	for _, line := range strings.Split(doc, "\n") {
		if !strings.HasPrefix(line, "|") {
			inTable = false
		} else if strings.HasPrefix(line, "| Method / path |") {
			inTable = true
		} else if m := cell.FindStringSubmatch(line); inTable && m != nil {
			rows[strings.TrimPrefix(m[1], "* ")]++
		}
	}
	var problems []string
	for _, r := range routes {
		if n := rows[r.pattern]; n != 1 {
			problems = append(problems, fmt.Sprintf("%q (%s) has %d rows in the route authorization matrix, want 1", r.pattern, r.file, n))
		}
	}
	for pattern := range rows {
		if !slices.ContainsFunc(routes, func(r route) bool { return r.pattern == pattern }) {
			problems = append(problems, fmt.Sprintf("the route authorization matrix has a row for %q, which is not registered", pattern))
		}
	}
	return problems
}

// TestRouteScanner: every way of registering a route is either read or fails the scan.
func TestRouteScanner(t *testing.T) {
	const helper = "h := func(pattern string, fn handlerFunc) { mux.HandleFunc(pattern, s.wrap(fn)) }\n"
	for _, c := range []struct {
		name, body string
		want       []string
		unread     int // the line of the call that cannot be read
	}{
		{"through h", helper + `h("GET /api/a", list)`, []string{"GET /api/a"}, 0},
		{"wrapped, but not through h", helper + `mux.HandleFunc("GET /api/direct", s.wrap(list))`, []string{"GET /api/direct"}, 0},
		{"a literal inside h", `h := func(pattern string, fn handlerFunc) { mux.HandleFunc(pattern, s.wrap(fn)); mux.HandleFunc("GET /api/inner", s.wrap(fn)) }`, []string{"GET /api/inner"}, 0},
		{"another helper", helper + `g := func(p string, fn handlerFunc) { mux.HandleFunc(p, s.wrap(fn)) }`, nil, 5},
		{"a loop over literals and a constant", helper + `for _, p := range []string{"/a", hook} { h("OPTIONS "+p, cors) }`, []string{"OPTIONS /a", "OPTIONS /hook"}, 0},
		{"a loop with an imported constant", helper + `for _, p := range []string{"/a", other.Path} { h("OPTIONS "+p, cors) }`, nil, 5},
		{"a loop with a call", helper + `for _, p := range []string{"/a", path()} { h("OPTIONS "+p, cors) }`, nil, 5},
		{"a loop that registers nothing", helper + `for _, p := range []string{"/a", path()} { use(p) }`, nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := token.NewFileSet()
			f, err := parser.ParseFile(files, "fixture.go", "package api\nconst hook = \"/hook\"\nfunc (s *Server) routes(mux *http.ServeMux) {\n"+c.body+"\n}", parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			routes, err := scanRoutes(files, []*ast.File{f}, true)
			if c.unread > 0 {
				if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("fixture.go:%d:", c.unread)) {
					t.Fatalf("error %v, want one at line %d", err, c.unread)
				}
				return
			}
			var got []string
			for _, r := range routes {
				got = append(got, r.pattern)
			}
			if err != nil || !slices.Equal(got, c.want) {
				t.Fatalf("read %q, error %v, want %q", got, err, c.want)
			}
			if problems := matrixProblems("", routes); len(problems) != len(c.want) {
				t.Fatalf("without any row: %q", problems)
			}
		})
	}
}
