// Package archtest checks the structure that docs/architecture.md describes.
package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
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
	for _, s := range sources(t) {
		file := s.pkg + "/" + filepath.Base(fset.Position(s.file.Pos()).Filename)
		// The development sign-in resets the sample data.
		if slices.Contains(sqlOwners, s.pkg) || file == "internal/api/devauth_on.go" {
			continue
		}
		ast.Inspect(s.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			var raw bool
			switch sel.Sel.Name {
			case "Exec", "ExecContext", "QueryContext", "QueryRowContext":
				raw = true
			case "QueryRow":
				raw = s.pkg != "cmd/dashboard" && s.pkg != "cmd/dashboard-backup"
			case "Conn": // sql.DB.Conn takes a context, Queries.Conn nothing
				raw = len(call.Args) == 0
			case "Query": // url.URL.Query takes nothing, the D1 client a context
				if len(call.Args) > 0 {
					first := types.ExprString(call.Args[0])
					raw = first != "ctx" && !strings.HasSuffix(first, ".Context()")
				}
			}
			if raw {
				t.Errorf("%s calls %s: add a method to internal/store", fset.Position(n.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
}
