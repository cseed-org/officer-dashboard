package store

import (
	"context"
	"strings"
	"testing"
)

// 0071 on an install in use: nothing that is there changes, and the new rules hold at once.
func TestInviteGroupsUpgrade(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0071")
	must(`INSERT INTO subteams(id,name) VALUES('team-a','A')`)
	must(`INSERT INTO users(id,discord_id,name,school_email,access_email,active) VALUES('u-1','100000000000000001','Jordan Lee','jordan@example.org','jordan@example.org',1),('u-2','100000000000000002','Priya Shah',NULL,NULL,1)`)
	must(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,school_email,access_email,expires_at,created_at) VALUES('i-1','Sam','100000000000000003','u-1','link','h1','sam@example.org','sam@example.org',99,1)`)
	must(`INSERT INTO access_sync_members(email,state,added_at,changed_at,source) VALUES('jordan@example.org','added',5,5,'account'),('sam@example.org','adding',NULL,6,'invite')`)
	dump := func() string {
		t.Helper()
		var out string
		if err := db.QueryRow(`SELECT (SELECT group_concat(id||name||coalesce(access_email,'-')||active) FROM users)||(SELECT group_concat(id||name||access_email||token_hash||expires_at) FROM invites)||(SELECT group_concat(email||state||changed_at||source) FROM access_sync_members)`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := dump()
	if err := migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if after := dump(); after != before {
		t.Fatalf("the upgrade changed people or invites:\n%s\n%s", before, after)
	}
	// Emails the sync already had belong to no group. The statement of the release before still works.
	must(`INSERT INTO access_sync_members(email,state,added_at,changed_at,note,source) VALUES('riley@example.org','adding',NULL,7,NULL,'invite')`)
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM access_sync_members WHERE invite_group_id IS NULL AND group_approved=0`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d emails without a group (%v), want 3", n, err)
	}
	must(`INSERT INTO invite_groups(id,created_by,token_hash,sealed_token,expires_at,created_at) VALUES('g-1','u-1','t1','sealed',99,1),('g-2','u-1','t2','sealed2',99,1)`)
	must(`INSERT INTO invite_group_people(id,group_id,name,email,created_at) VALUES('p-1','g-1','Alex','alex@example.org',1)`)
	refused := func(want, query string) {
		t.Helper()
		if _, err := db.Exec(query); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", query, err, want)
		}
	}
	const taken = "access email belongs"
	add := `INSERT INTO invite_group_people(id,group_id,name,email,created_at) VALUES('p-2','g-2',`
	refused(taken, add+`'J','jordan@example.org',1)`)
	refused(taken, add+`'S','sam@example.org',1)`)
	refused("UNIQUE", add+`'A','alex@example.org',1)`)
	refused("CHECK", add+`'A','Alex2@example.org',1)`)
	refused("CHECK", add+`' ','b@example.org',1)`)
	refused("CHECK", add+`'A',NULL,1)`)
	refused(taken, `UPDATE invite_group_people SET email='jordan@example.org' WHERE id='p-1'`)
	refused(taken, `UPDATE users SET access_email='alex@example.org' WHERE id='u-2'`)
	refused(taken, `INSERT INTO users(id,discord_id,name,access_email) VALUES('u-3','100000000000000005','X','alex@example.org')`)
	refused(taken, `UPDATE invites SET access_email='alex@example.org' WHERE id='i-1'`)
	refused(taken, `INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,access_email,created_at) VALUES('i-2','X','100000000000000004','u-1','link','h2','alex@example.org',1)`)
	refused("CHECK", `UPDATE invite_groups SET ended_at=5,end_reason='expired' WHERE id='g-1'`) // the link must go too
	refused("CHECK", `UPDATE invite_groups SET sealed_token=NULL WHERE id='g-1'`)

	// Everything that decides who should have Access makes the sync plan again.
	gen := func() (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT generation FROM access_sync_state`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, query := range []string{add + `'B','b@example.org',1)`, `UPDATE invite_group_people SET email='c@example.org' WHERE id='p-2'`, `DELETE FROM invite_group_people WHERE id='p-2'`, `UPDATE invite_groups SET expires_at=50 WHERE id='g-1'`} {
		was := gen()
		must(query)
		if gen() == was {
			t.Errorf("the sync isn't told: %s", query)
		}
	}
}

func groupStore(t *testing.T) *DB {
	t.Helper()
	db, err := Open(t.TempDir() + "/groups.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	ctx := context.Background()
	if err := db.Write(ctx, func(q *Queries) error {
		for _, s := range []string{
			`INSERT INTO subteams(id,name) VALUES('team-a','A')`,
			`INSERT INTO users(id,discord_id,name,active) VALUES('u-1','100000000000000001','Jordan Lee',1)`,
		} {
			if err := q.Exec(ctx, s); err != nil {
				return err
			}
		}
		email := "alex@example.org"
		if err := q.InsertInviteGroup(ctx, InviteGroup{ID: "g-1", CreatedBy: "u-1", SubteamIDs: []string{"team-a"}, ExpiresAt: 100, CreatedAt: 1}, "hash", "sealed"); err != nil {
			return err
		}
		return q.AddGroupPerson(ctx, "g-1", GroupPerson{ID: "p-1", Name: "Alex", Email: &email, CreatedAt: 1})
	}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestInviteGroupPlaceIsClaimedOnce(t *testing.T) {
	t.Parallel()
	db, ctx := groupStore(t), context.Background()
	if err := db.Write(ctx, func(q *Queries) error {
		if err := q.ClaimGroupPerson(ctx, "p-1", 5); err != nil {
			t.Errorf("first: %v", err)
		}
		if err := q.ClaimGroupPerson(ctx, "p-1", 6); err != ErrNotFound {
			t.Errorf("second: %v", err)
		}
		if err := q.UpdateGroupPerson(ctx, "g-1", "p-1", "X", "x@example.org"); err != ErrNotFound {
			t.Errorf("editing someone who joined: %v", err)
		}
		if err := q.RemoveGroupPerson(ctx, "g-1", "p-1"); err != ErrNotFound {
			t.Errorf("removing someone who joined: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// The link's sealed token moves to a new key with the Google tokens and never counts as a lost
// Google account.
func TestInviteGroupLinksAreResealed(t *testing.T) {
	t.Parallel()
	db, ctx := groupStore(t), context.Background()
	sealed := func() string {
		s, err := db.Read().SealedGroupToken(ctx, "g-1")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, c := range []struct {
		out         string
		changed, ok bool
		want        string
	}{{"", false, false, "sealed"}, {"new", true, true, "new"}} {
		if err := db.Write(ctx, func(q *Queries) error {
			changed, lost, err := q.ResealGoogleTokens(ctx, func(string) (string, bool, bool) { return c.out, c.changed, c.ok })
			if changed != 0 || lost != 0 {
				t.Errorf("counted as Google tokens: %d changed, %d lost", changed, lost)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if got := sealed(); got != c.want {
			t.Errorf("sealed token = %q, want %q", got, c.want)
		}
	}
	if err := db.Write(ctx, func(q *Queries) error { return q.EndInviteGroup(ctx, "g-1", "turned_off", 7) }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Read().SealedGroupToken(ctx, "g-1"); err != ErrNotFound {
		t.Errorf("the link outlived the group: %v", err)
	}
}
