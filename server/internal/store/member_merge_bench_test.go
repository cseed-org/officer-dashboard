package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

// mergeClub is a large club and a merge in it: 5,000 members, 150 events
// with 200 guests each, two members who were at all of them, 200 officers with links and 2,000 open
// questions.
func mergeClub(b *testing.B) (*DB, MergeMove) {
	db, ctx := duplicatesClub(b), context.Background()
	if err := db.Write(ctx, func(q *Queries) error {
		for i := range 200 {
			id := fmt.Sprintf("u-%03d", i)
			if err := q.Exec(ctx, `INSERT INTO users(id,discord_id,name,role,is_owner,active,school_email) VALUES(?1,?1,?1,'officer',0,1,?1||'@desk.example')`, id); err != nil {
				return err
			}
			if _, err := q.SaveOfficerLink(ctx, id, fmt.Sprintf("m-%05d", 3000+i), nil, 1); err != nil {
				return err
			}
		}
		for e := range 150 {
			event := fmt.Sprintf("ev-%03d", e)
			if err := q.InsertEvent(ctx, Event{ID: event, Name: event, StartsAt: "2026-10-01T18:00:00-07:00", Status: "published"}); err != nil {
				return err
			}
			for g := range 200 {
				member, email := fmt.Sprintf("m-%05d", 2000+(e*7+g)%2500), fmt.Sprintf("net%d@uw.edu", 2000+(e*7+g)%2500)
				if g < 2 {
					member, email = fmt.Sprintf("m-%05d", 2000+g), fmt.Sprintf("someone%d@mail.example", 2000+g)
				}
				if err := q.Exec(ctx, `INSERT OR IGNORE INTO event_guests(id,event_id,email,luma_guest_id,checked_in_at,member_id,match) VALUES(?1,?2,?3,?1,1,?4,'email')`, fmt.Sprintf("%s-%d", event, g), event, email, member); err != nil {
					return err
				}
				if err := q.Exec(ctx, `INSERT INTO luma_guests(event_id,guest_id,email,status,member_id,updated_at) VALUES(?,?,?,'approved',?,1)`, event, fmt.Sprintf("%s-%d", event, g), email, member); err != nil {
					return err
				}
			}
		}
		for i := range 2000 {
			if err := q.Exec(ctx, `INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,created_at) VALUES(?1,?1||'@guest.example','G',?2,1)`, fmt.Sprintf("r-%d", i), fmt.Sprintf("m-%05d", i)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	kept, err := db.Read().Member(ctx, "m-02000")
	if err != nil {
		b.Fatal(err)
	}
	extra, err := db.Read().Member(ctx, "m-02001")
	if err != nil {
		b.Fatal(err)
	}
	return db, MergeMove{ID: "op", Now: 1, WasKept: kept, WasExtra: extra, Kept: kept}
}

// BenchmarkMergeTrial is how long asking for a merge keeps the one writer.
func BenchmarkMergeTrial(b *testing.B) {
	db, move := mergeClub(b)
	ctx, size := context.Background(), 0
	b.ResetTimer()
	for b.Loop() {
		if err := db.Write(ctx, func(q *Queries) error {
			return q.Trial(ctx, func() error {
				out, err := q.MoveMerged(ctx, move)
				raw, _ := json.Marshal(out)
				size = len(raw)
				return err
			})
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(size)/1024, "saved-KB")
}

// BenchmarkMergeUndo is the same club's merge taken back: what a look at the undo costs.
func BenchmarkMergeUndo(b *testing.B) {
	db, move := mergeClub(b)
	ctx := context.Background()
	var moved MergeLocal
	if err := db.Write(ctx, func(q *Queries) (err error) { moved, err = q.MoveMerged(ctx, move); return err }); err != nil {
		b.Fatal(err)
	}
	back := MergeBack{Merged: move.Kept, Kept: move.WasKept, Extra: move.WasExtra, Moved: moved}
	b.ResetTimer()
	for b.Loop() {
		if err := db.Write(ctx, func(q *Queries) error {
			return q.Trial(ctx, func() error { _, err := q.MoveBack(ctx, back); return err })
		}); err != nil {
			b.Fatal(err)
		}
	}
}
