package hostfiles

import (
	"os"
	"path/filepath"
	"testing"
)

// Review F-2 of #133: with Placeholder, Env needs no template to know the unset value, so
// an edited template in the directory never makes a real value count as unset.
func TestPlaceholderCountsAsUnsetWithoutATemplate(t *testing.T) {
	for _, c := range []struct {
		name, env string
		want      Kind
	}{
		{"placeholder", "K=age1...\n", Update},
		{"empty", "K=\n", Update},
		{"absent", "A=1\n", Update},
		{"real value", "K=age1real\n", Conflict},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "backup.env"), []byte(c.env), 0o600); err != nil {
				t.Fatal(err)
			}
			// An edited template beside it holds the real value; Env is not given it.
			if err := os.WriteFile(filepath.Join(dir, "backup.env.example"), []byte("K=age1real\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			pl := NewPlanner(dir, newFakeOwner())
			pl.Placeholder("K", "age1...")
			pl.Env("backup.env", "", []KV{{Key: "K", Value: "age1new"}})
			p, err := pl.Plan()
			if err != nil {
				t.Fatal(err)
			}
			var got Kind
			for _, a := range p.Actions {
				if a.Key == "K" {
					got = a.Kind
				}
			}
			if got != c.want {
				t.Fatalf("K is %s, want %s", got, c.want)
			}
		})
	}
	// Without Placeholder and without a template, the placeholder is a value like any other.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "backup.env"), []byte("K=age1...\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pl := NewPlanner(dir, newFakeOwner())
	pl.Env("backup.env", "", []KV{{Key: "K", Value: "age1new"}})
	p, _ := pl.Plan()
	for _, a := range p.Actions {
		if a.Key == "K" && a.Kind != Conflict {
			t.Fatalf("K is %s without Placeholder", a.Kind)
		}
	}
}
