// Package archtest checks the structure that docs/architecture.md describes.
package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// sqlOwners write SQL: the store, the sample data, and packages that keep their own tables.
var sqlOwners = []string{"internal/store", "internal/seed", "internal/lumasync"}

type source struct {
	pkg  string // such as internal/store
	file *ast.File
}

var fset = token.NewFileSet()

// sources parses the server's Go files except tests, whatever their build tags.
func sources(t *testing.T) []source {
	t.Helper()
	root := filepath.Join("..", "..")
	var out []source
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		dir, err := filepath.Rel(root, filepath.Dir(path))
		out = append(out, source{filepath.ToSlash(dir), f})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// imports lists the packages of this module that each package imports.
func imports(t *testing.T) map[string][]string {
	out := map[string][]string{}
	for _, s := range sources(t) {
		for _, spec := range s.file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if rel, ours := strings.CutPrefix(path, "officerdashboard/"); ours {
				out[s.pkg] = append(out[s.pkg], rel)
			}
		}
	}
	return out
}

func TestOnlyCommandsImportTheAPI(t *testing.T) {
	for pkg, list := range imports(t) {
		// verifytest is a dashboard for other packages' tests.
		if slices.Contains(list, "internal/api") && !strings.HasPrefix(pkg, "cmd/") && pkg != "internal/setup/verify/verifytest" {
			t.Errorf("%s imports internal/api", pkg)
		}
	}
}

func TestStoreDependsOnNoHandlerOrSyncPackage(t *testing.T) {
	graph := imports(t)
	deps := []string{"internal/store"}
	for i := 0; i < len(deps); i++ {
		for _, next := range graph[deps[i]] {
			if !slices.Contains(deps, next) {
				deps = append(deps, next)
			}
		}
	}
	for _, pkg := range []string{"api", "accesssync", "cfsync", "driveexport", "lumasync", "notion", "orgcal"} {
		if slices.Contains(deps, "internal/"+pkg) {
			t.Errorf("internal/store depends on internal/%s", pkg)
		}
	}
}

func TestBasePackagesImportNothingInternal(t *testing.T) {
	graph := imports(t)
	for _, pkg := range []string{"internal/money", "internal/fiscal", "internal/validate"} {
		if len(graph[pkg]) > 0 {
			t.Errorf("%s imports %v", pkg, graph[pkg])
		}
	}
}

func TestOnlySQLOwnersWriteSQL(t *testing.T) {
	raw := []string{"Exec", "ExecContext", "QueryContext", "QueryRowContext"}
	for _, s := range sources(t) {
		// devauth_on.go is the development sign-in: it resets the sample data.
		if slices.Contains(sqlOwners, s.pkg) || filepath.Base(fset.Position(s.file.Pos()).Filename) == "devauth_on.go" {
			continue
		}
		ast.Inspect(s.file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				// sql.DB.Conn takes a context, Queries.Conn nothing.
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (slices.Contains(raw, sel.Sel.Name) || sel.Sel.Name == "Conn" && len(call.Args) == 0) {
					t.Errorf("%s calls %s: add a method to internal/store", fset.Position(n.Pos()), sel.Sel.Name)
				}
			}
			return true
		})
	}
}
