package store

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"officerdashboard/internal/cloudflare"
)

// duplicatesClub fills the directory with 5,000 made-up members: 300 pairs of each of two kinds,
// three names on 200 records each, and one address on 40.
func duplicatesClub(b *testing.B) *DB {
	b.Helper()
	db, err := OpenReady(b.TempDir() + "/club.db")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(db.Close)
	ctx := context.Background()
	if err := db.Write(ctx, func(q *Queries) error {
		for i := range 5000 {
			first, last, uw := fmt.Sprintf("Fïrst%d", i), fmt.Sprintf("O'Last-%d", i), fmt.Sprintf("net%d@uw.edu", i)
			personal := fmt.Sprintf("someone%d@mail.example", i)
			switch {
			case i < 600:
				uw = fmt.Sprintf("Pair%d@%s", i/2, uwDomains[i%2])
			case i < 1200:
				first, last = fmt.Sprintf("Twin%d", i/2), "Name"
			case i < 1800:
				first, last = "Sam", fmt.Sprintf("Common%d", i%3)
			case i < 1840:
				personal = "shared@mail.example"
			}
			about := fmt.Sprintf(`{"why":"%0400d"}`, i)
			if err := q.SaveMember(ctx, cloudflare.Person{ID: fmt.Sprintf("m-%05d", i), FirstName: first, LastName: last, UWEmail: &uw, PersonalEmail: &personal, Demographics: &about, JoinDate: "2026-01-02"}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	return db
}

var errRollBack = errors.New("only measured")

func BenchmarkDuplicates(b *testing.B) {
	db, ctx := duplicatesClub(b), context.Background()
	b.Run("list", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			pairs, crowded, err := db.Read().DuplicateMembers(ctx)
			if err != nil || len(pairs) != 600 || len(crowded) != 4 {
				b.Fatal(len(pairs), len(crowded), err)
			}
		}
	})
	for kind, ids := range map[string][2]string{"uw_email": {"m-00100", "m-00101"}, "name": {"m-00700", "m-00701"}} {
		b.Run("answer/"+kind, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := db.Write(ctx, func(q *Queries) error {
					pair, err := q.WaitingDuplicate(ctx, ids[0], ids[1])
					if err != nil {
						return err
					}
					if _, err := q.DismissDuplicate(ctx, pair, nil, 1); err != nil {
						return err
					}
					return errRollBack
				}); !errors.Is(err, errRollBack) {
					b.Fatal(err)
				}
			}
		})
	}
}
