package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"officerdashboard/internal/store"
)

// An account is shared when any other member's record has any of its addresses, whatever the case
// and the space around them.
func TestLinkedAccountsFindEverySharedAddress(t *testing.T) {
	t.Parallel()
	addresses := []string{"", "ann@uw.example", " Ann@UW.example\t", "bo@uw.example", "\vbo@uw.example", "cy@home.example", "\u00a0cy@home.example",
		"ren\u00e9e@home.example", "REN\u00c9E@home.example", "kay@home.example", "\u212aay@home.example", "di@home.example", "eve@home.example", "fay@home.example"}
	e, ctx := newEnv(t), context.Background()
	linked, shared := 0, 0
	for seed := range uint64(80) {
		r := rand.New(rand.NewPCG(seed, 3))
		pick := func() string { return addresses[r.IntN(len(addresses))] }
		records := linkedRecords(t, e, r, pick)
		q := e.db.Read()
		users, err := q.Users(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := range records {
			mine := foldEmails(records[i]...)
			want, both := linkedByHand(users, records, i)
			linked, shared = linked+len(want), shared+both
			found, err := linkedAccounts(ctx, q, fmt.Sprint("m-", i), mine)
			if err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, a := range found {
				got = append(got, fmt.Sprint(a.ID, a.shared))
			}
			if !slices.Equal(got, want) {
				t.Errorf("seed %d, m-%d\n got %v\nwant %v\nrecords %q", seed, i, got, want, records)
			}
		}
	}
	if shared == 0 || shared == linked {
		t.Errorf("the data tests nothing: %d linked, %d shared", linked, shared)
	}
}

// linkedRecords replaces the members and some accounts with random ones, and gives the members' emails.
func linkedRecords(t *testing.T, e *testEnv, r *rand.Rand, pick func() string) (records [5][]string) {
	t.Helper()
	ctx := context.Background()
	if err := e.db.Write(ctx, func(w *store.Queries) error {
		if err := w.Exec(ctx, `DELETE FROM users WHERE id LIKE 'x-%'`); err != nil {
			return err
		}
		if err := w.Exec(ctx, `DELETE FROM members_mirror`); err != nil {
			return err
		}
		for i := range records {
			records[i] = []string{pick(), pick(), pick()}
			raw, err := json.Marshal(map[string]string{"cs_email": records[i][1], "personal_email": records[i][2]})
			if err != nil {
				return err
			}
			if err := w.Exec(ctx, `INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES(?,'A','B',?,'2025-01-01',0,?)`,
				fmt.Sprint("m-", i), records[i][0], string(raw)); err != nil {
				return err
			}
		}
		for i := range 4 {
			if err := w.Exec(ctx, `INSERT INTO users(id,discord_id,name,role,is_owner,active,personal_email,email) VALUES(?,?,'X','officer',0,?,nullif(lower(trim(?)),''),?)`,
				fmt.Sprint("x-", i), fmt.Sprint(300000000000000000+i), min(1, r.IntN(4)), pick(), pick()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return records
}

// linkedByHand compares every account with every record, and counts those that are shared.
func linkedByHand(users []store.User, records [5][]string, i int) (want []string, shared int) {
	others := []string{}
	for j := range records {
		if j != i {
			others = append(others, foldEmails(records[j]...)...)
		}
	}
	has := func(u store.User, list []string) bool {
		return slices.ContainsFunc([]*string{u.SchoolEmail, u.PersonalEmail, u.Email}, func(a *string) bool {
			return a != nil && slices.Contains(list, store.Fold(strings.TrimSpace(*a)))
		})
	}
	for _, u := range users {
		if u.Active && has(u, foldEmails(records[i]...)) {
			want = append(want, fmt.Sprint(u.ID, has(u, others)))
			if has(u, others) {
				shared++
			}
		}
	}
	return want, shared
}
