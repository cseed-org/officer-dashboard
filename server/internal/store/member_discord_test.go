package store

import (
	"context"
	"reflect"
	"testing"

	"officerdashboard/internal/cloudflare"
)

// Migration 0077 only adds a table. A last release's server that has the database again doesn't know the
// table, and can still sync and delete members.
func TestMemberDiscordUpgradeFromV142(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0070") // v1.4.2 ends at 0069
	must(`INSERT INTO members_mirror(person_id,first_name,last_name,join_date,has_been_officer,record_json) VALUES('m-1','Ana','One','2026-01-01',0,'{"person_id":"m-1"}')`)
	ctx := context.Background()
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	must(`PRAGMA foreign_keys=ON`)
	q := &Queries{q: db}
	one := cloudflare.DiscordAccount{ID: "100000000000000061", PersonID: "m-1", Username: "ana"}
	unknown := cloudflare.DiscordAccount{ID: "100000000000000063", PersonID: "m-2", Username: "nobody"}
	if err := q.ReplaceMemberDiscord(ctx, []cloudflare.DiscordAccount{one, unknown}); err != nil {
		t.Fatal(err)
	}
	if got, err := q.MemberDiscord(ctx, "m-1", "m-2"); err != nil || len(got) != 1 || len(got["m-1"]) != 1 || got["m-1"][0] != one {
		t.Fatalf("copied %+v %v", got, err)
	}
	must(`DELETE FROM members_mirror`)
	if got, err := q.MemberDiscord(ctx, "m-1"); err != nil || len(got) != 0 {
		t.Fatalf("left after the member: %+v %v", got, err)
	}
}

// A sync leaves the accounts of an unsettled merge's two members as they were, whatever D1 says half way.
func TestMemberDiscordOfAnUnsettledMergeStays(t *testing.T) {
	t.Parallel()
	db, must := upgradeFrom(t, "0078")
	for _, id := range []string{"kept", "extra", "free"} {
		must(`INSERT INTO members_mirror(person_id,first_name,last_name,join_date,has_been_officer,record_json) VALUES('` + id + `','A','B','2026-01-01',0,'{}')`)
		must(`INSERT INTO member_discord VALUES('d-` + id + `','` + id + `','old')`)
	}
	must(`INSERT INTO member_merges(id,kept_id,extra_id,state,started_at,undo_until,plan_json,local_json) VALUES('mg','kept','extra','merging',1,1,'{}','{}')`)
	ctx, q := context.Background(), &Queries{q: db}
	if err := q.ReplaceMemberDiscord(ctx, []cloudflare.DiscordAccount{{ID: "d-extra", PersonID: "kept", Username: "new"}, {ID: "d-more", PersonID: "kept", Username: "new"}, {ID: "d-free", PersonID: "free", Username: "new"}}); err != nil {
		t.Fatal(err)
	}
	got, err := q.MemberDiscord(ctx, "kept", "extra", "free")
	want := map[string][]cloudflare.DiscordAccount{"kept": {{ID: "d-kept", PersonID: "kept", Username: "old"}}, "extra": {{ID: "d-extra", PersonID: "extra", Username: "old"}}, "free": {{ID: "d-free", PersonID: "free", Username: "new"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v %v", got, err)
	}
}
