package calendar

import (
	"strings"
	"testing"
)

func TestSealerRoundTripAndKeySeparation(t *testing.T) {
	a, b := NewSealer("one"), NewSealer("two")
	sealed := a.Seal("refresh-token")
	if strings.Contains(sealed, "refresh") {
		t.Fatal("not sealed")
	}
	if got, err := a.Open(sealed); err != nil || got != "refresh-token" {
		t.Fatal(got, err)
	}
	if _, err := b.Open(sealed); err == nil {
		t.Fatal("another key opened the token")
	}
}

func TestKeyedSealerOpensLegacyValuesAndMovesThem(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	if _, err := ParseSealingKey("abc"); err == nil {
		t.Fatal("a short key was accepted")
	}
	if k, err := ParseSealingKey(" 30313233343536373839616263646566303132333435363738396162636465\n66"); err == nil || k != nil {
		t.Fatal("a malformed key was accepted")
	}
	if k, err := ParseSealingKey("3031323334353637383961626364656630313233343536373839616263646566\n"); err != nil || string(k) != string(key) {
		t.Fatalf("ParseSealingKey: %q %v", k, err)
	}
	legacy := NewSealer("client-secret").Seal("refresh")
	keyed := NewKeyedSealer(key, "client-secret")
	plain, moved, err := keyed.OpenMigrating(legacy)
	if err != nil || plain != "refresh" || moved == "" {
		t.Fatalf("legacy value: %q %q %v", plain, moved, err)
	}
	// The moved value opens with the key alone; a keyed value is not moved again.
	alone := NewKeyedSealer(key, "")
	if p, again, err := alone.OpenMigrating(moved); err != nil || p != "refresh" || again != "" {
		t.Fatalf("moved value: %q %q %v", p, again, err)
	}
	if _, err := alone.Open(legacy); err == nil {
		t.Fatal("a legacy value opened without its client secret")
	}
	if _, err := NewKeyedSealer([]byte("another key, 32 bytes long......"), "").Open(moved); err == nil {
		t.Fatal("another sealing key opened the value")
	}
	if _, err := NewSealer("client-secret").Open(moved); err == nil {
		t.Fatal("the client secret opened a value sealed under the sealing key")
	}
	if out, changed, ok := keyed.Reseal(legacy); !ok || !changed || out == legacy {
		t.Fatal("Reseal did not move a legacy value")
	}
	if !keyed.Keyed() || NewSealer("x").Keyed() || (*Sealer)(nil).Keyed() {
		t.Fatal("Keyed")
	}
}
