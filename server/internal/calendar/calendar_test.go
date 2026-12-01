package calendar

import (
	"strings"
	"testing"
	"time"
)

func TestICSEscapesFoldsAndCancels(t *testing.T) {
	start := time.Date(2026, 11, 20, 18, 0, 0, 0, time.FixedZone("PST", -8*3600))
	e := Event{UID: "event-1@x", Summary: "a, b; c\\d\nnext " + strings.Repeat("é", 60), Start: start, End: start.Add(time.Hour)}
	out := ICS(e, "from@x.test", "to@x.test", start)
	if !strings.Contains(out, `SUMMARY:a\, b\; c\\d\nnext`) || !strings.Contains(out, "DTSTART:20261121T020000Z") || !strings.Contains(out, "METHOD:REQUEST") {
		t.Fatal(out)
	}
	for _, line := range strings.Split(out, "\r\n") {
		if len(line) > 75 {
			t.Fatalf("unfolded line %q", line)
		}
	}
	e.Cancelled = true
	if c := ICS(e, "f@x.test", "t@x.test", start); !strings.Contains(c, "METHOD:CANCEL") || !strings.Contains(c, "STATUS:CANCELLED") {
		t.Fatal(c)
	}
}

func TestWindowDefaultsToOneHour(t *testing.T) {
	s, e, err := Window("2026-11-20T18:00:00-08:00", nil)
	if err != nil || e.Sub(s) != time.Hour {
		t.Fatal(s, e, err)
	}
	bad := "2026-11-20T17:00:00-08:00"
	if _, e2, _ := Window("2026-11-20T18:00:00-08:00", &bad); e2.Sub(s) != time.Hour {
		t.Fatal("an end before the start falls back to one hour")
	}
}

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

func TestBuildMIMEHasCalendarPart(t *testing.T) {
	m := Build("from@x.test", Message{To: "to@x.test", Subject: "Invitation: Hack Night", Text: "hi", ICS: "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"}, time.Now())
	s := string(m)
	if !strings.Contains(s, "text/calendar; charset=utf-8; method=REQUEST") || !strings.Contains(s, `filename="invite.ics"`) {
		t.Fatal(s)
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
