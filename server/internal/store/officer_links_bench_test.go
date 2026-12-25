package store

import (
	"context"
	"fmt"
	"testing"

	"officerdashboard/internal/cloudflare"
)

// BenchmarkOfficerLinks is what looking at the links before every commit costs, with 5,000 members
// and 100 linked accounts: "without" is the same write with neither the triggers nor the check.
func BenchmarkOfficerLinks(b *testing.B) {
	db := duplicatesClub(b)
	ctx := context.Background()
	if err := db.Write(ctx, func(q *Queries) error {
		for i := range 100 {
			id := fmt.Sprintf("u-%03d", i)
			if err := q.Exec(ctx, `INSERT INTO users(id,discord_id,name,role,is_owner,active,school_email,personal_email) VALUES(?,?,?,'officer',0,1,?,?)`, id, id, id, id+"@desk.example", id+"@home.example"); err != nil {
				return err
			}
			if _, err := q.SaveOfficerLink(ctx, id, fmt.Sprintf("m-%05d", 2000+i), nil, 1); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	people := make([]cloudflare.Person, 5000)
	for i := range people {
		p, err := db.Read().Member(ctx, fmt.Sprintf("m-%05d", i))
		if err != nil {
			b.Fatal(err)
		}
		people[i] = p
	}
	small := func(q *Queries) error { return q.Exec(ctx, `UPDATE users SET title='Title' WHERE id='u-001'`) }
	sync := func(q *Queries) error { return q.ReplaceMembers(ctx, people, nil, 1) }
	with := func(b *testing.B, fn func(*Queries) error) {
		for b.Loop() {
			if err := db.Write(ctx, fn); err != nil {
				b.Fatal(err)
			}
		}
	}
	without := func(b *testing.B, fn func(*Queries) error) {
		for b.Loop() {
			tx, err := db.W.BeginTx(ctx, nil)
			if err != nil {
				b.Fatal(err)
			}
			if err := fn(&Queries{q: tx}); err != nil {
				b.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.Run("small/with", func(b *testing.B) { with(b, small) })
	b.Run("sync/with", func(b *testing.B) { with(b, sync) })
	for _, t := range []string{"account", "account_moved", "member_insert", "member_update", "member_delete", "email_insert", "email_update", "email_delete"} {
		if _, err := db.W.Exec(`DROP TRIGGER officer_links_` + t); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("small/without", func(b *testing.B) { without(b, small) })
	b.Run("sync/without", func(b *testing.B) { without(b, sync) })
}
