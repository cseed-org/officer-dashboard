package archtest

import (
	"encoding/json"
	"go/ast"
	"os"
	"testing"
)

// Files have their own limit, in scripts/file-sizes.test.mjs.
func TestFunctionSizes(t *testing.T) {
	long := map[string]int{}
	for _, s := range sources(t) {
		for _, d := range s.file.Decls {
			f, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			name := f.Name.Name
			if f.Recv != nil {
				recv := f.Recv.List[0].Type
				if star, ok := recv.(*ast.StarExpr); ok {
					recv = star.X
				}
				if id, ok := recv.(*ast.Ident); ok {
					name = id.Name + "." + name
				}
			}
			if lines := fset.Position(f.End()).Line - fset.Position(f.Pos()).Line + 1; lines > 150 {
				key := s.pkg + " " + name
				long[key] = max(long[key], lines)
			}
		}
	}
	delete(long, "internal/api Server.routes") // a line for every endpoint

	raw, err := os.ReadFile("functions.json")
	if err != nil {
		t.Fatal(err)
	}
	var listed map[string]int
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	for name, lines := range long {
		if lines > listed[name] {
			t.Errorf("%s has %d lines. Split it to stay within %d lines.", name, lines, max(150, listed[name]))
		}
	}
	for name, lines := range listed {
		if long[name] < lines {
			t.Errorf("%s got shorter: lower its %d in functions.json to %d (0: take it out)", name, lines, long[name])
		}
	}
}
