package store

import (
	"context"
	"testing"
)

// An event has a date or a tentative range, never both: whoever sets the date ends the range, and
// a row saved with both reads as dated.
func TestADateEndsTheTentativeRange(t *testing.T) {
	db, err := Open(t.TempDir() + "/dates.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	from, to := "2027-01-10", "2027-01-12"
	dated := func(why string) {
		t.Helper()
		e, err := db.Read().EventByID(ctx, "ev")
		if err != nil {
			t.Fatal(err)
		}
		if e.StartsAt != "2027-01-11T02:00:00.000Z" || e.TentativeFrom != nil || e.TentativeTo != nil {
			t.Errorf("%s: start %q, range %v to %v", why, e.StartsAt, e.TentativeFrom, e.TentativeTo)
		}
	}
	if err := db.Write(ctx, func(w *Queries) error {
		if err := w.InsertEvent(ctx, Event{ID: "ev", Name: "Social", TentativeFrom: &from, TentativeTo: &to}); err != nil {
			return err
		}
		return w.UpdateEvent(ctx, "ev", EventPatch{StartsAt: Opt[string]{Set: true, V: "2027-01-11T02:00:00.000Z"}}, 1)
	}); err != nil {
		t.Fatal(err)
	}
	dated("after the date was set")
	var stored int
	if err := db.Read().Conn().QueryRowContext(ctx, `SELECT count(*) FROM events WHERE tentative_from IS NULL AND tentative_to IS NULL`).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("the range is still stored: %v", err)
	}
	if err := db.Write(ctx, func(w *Queries) error {
		return w.Exec(ctx, `UPDATE events SET tentative_from = ?, tentative_to = ?`, from, to)
	}); err != nil {
		t.Fatal(err)
	}
	dated("a row from before")
}
