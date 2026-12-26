package lumasync

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"officerdashboard/internal/cloudflare"
	"officerdashboard/internal/store"
)

// BenchmarkSaveGuests is what saving one Luma Plus guest list costs, commit included: "unchanged" is
// the same list again, "changed" has another status on 1 guest in 20. The members are the club's own
// ESTIMATE (2,000 to 10,000) and ten times the low end; the guests are assumptions.
func BenchmarkSaveGuests(b *testing.B) {
	ctx := context.Background()
	for _, size := range []struct {
		name            string
		members, guests int
	}{{"low", 2000, 100}, {"high", 10000, 200}, {"growth", 20000, 400}} {
		db, err := store.Open(b.TempDir() + "/luma.db")
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(db.Close)
		clock := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
		s := New(Deps{DB: db, Now: func() time.Time { return clock }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
		write := func(b *testing.B, fn func(*store.Queries) error) {
			b.Helper()
			if err := db.Write(ctx, fn); err != nil {
				b.Fatal(err)
			}
		}
		guests := make([]Guest, size.guests)
		write(b, func(q *store.Queries) error {
			for i := range size.members {
				uw := fmt.Sprintf("net%d@uw.edu", i)
				if err := q.SaveMember(ctx, cloudflare.Person{ID: fmt.Sprintf("m-%06d", i), FirstName: fmt.Sprintf("Fïrst%d", i), LastName: fmt.Sprintf("O'Last-%d", i), UWEmail: &uw, JoinDate: "2026-01-02"}); err != nil {
					return err
				}
			}
			return q.InsertEvent(ctx, store.Event{ID: "ev", Name: "Demo", StartsAt: "2026-12-01T00:00:00.000Z", Status: "published", DesignNeed: "unknown"})
		})
		for i := range guests {
			guests[i] = Guest{ID: fmt.Sprintf("gst-%06d", i), Email: fmt.Sprintf("a%d@guest.example", i), Name: fmt.Sprintf("Guest Number%d", i), Status: "approved", RegisteredAt: "2026-11-20T10:00:00.000Z"}
			if i%5 < 2 {
				guests[i].Email, guests[i].Name = fmt.Sprintf("net%d@uw.edu", i*7), fmt.Sprintf("Fïrst%d O'Last-%d", i*7, i*7)
			}
			if i%10 < 3 {
				guests[i].CheckedInAt = "2026-12-01T18:05:00.000Z"
			}
		}
		write(b, func(q *store.Queries) error { return s.saveGuests(ctx, q, "ev", guests) })
		for _, c := range []struct {
			name  string
			every int
		}{{"unchanged", 0}, {"changed", 20}} {
			b.Run(size.name+"/"+c.name, func(b *testing.B) {
				b.ReportAllocs()
				turn := 0
				for b.Loop() {
					turn++
					clock = clock.Add(time.Minute)
					for i := 0; c.every > 0 && i < len(guests); i += c.every {
						guests[i].Status = []string{"approved", "declined"}[turn%2]
					}
					write(b, func(q *store.Queries) error { return s.saveGuests(ctx, q, "ev", guests) })
				}
			})
		}
	}
}
