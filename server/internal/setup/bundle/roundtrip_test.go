package bundle

import (
	"bytes"
	"strings"
	"testing"
)

// Export a populated install, import it into a fresh checkout: every file and secret
// directory arrives with the same bytes, mode and owner.
func TestRoundTripIntoAnEmptyCheckout(t *testing.T) {
	src, so := checkout(t), &memOwner{}
	populate(t, src, so, installFiles())
	ct := sealed(t, src, so)
	noSentinel(t, "the encrypted bundle", string(ct))

	b, err := Open(bytes.NewReader(ct), passphraseIdentity(t, testPassphrase))
	if err != nil {
		t.Fatal(err)
	}
	dst, do := checkout(t), &memOwner{}
	p, err := PlanImport(dst, b, do)
	if err != nil {
		t.Fatal(err)
	}
	if p.Conflicts() != 0 {
		t.Fatalf("conflicts importing into an empty checkout: %+v", p.Actions)
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	want, got := tree(t, src, so), tree(t, dst, do)
	for rel, w := range want {
		g, ok := got[rel]
		switch {
		case !ok:
			t.Errorf("%s was not imported", rel)
		case g.data != w.data:
			t.Errorf("%s: content differs", rel)
		case g.mode != w.mode || g.ids != w.ids:
			t.Errorf("%s: mode %04o owner %v, want %04o %v", rel, g.mode, g.ids, w.mode, w.ids)
		}
	}
	for rel := range got {
		if _, ok := want[rel]; !ok {
			t.Errorf("import wrote %s, which the source does not have", rel)
		}
	}
	var text strings.Builder
	p.WriteText(&text)
	noSentinel(t, "the import plan", text.String())
}
