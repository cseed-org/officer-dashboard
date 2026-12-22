package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestReplacingTeams(t *testing.T) {
	t.Parallel()
	x := newTDB(t)
	q, ctx := On(x.db), context.Background()
	x.must(`INSERT INTO subteams(id,name) VALUES('t-b','beta'),('t-a','Alpha')`)
	x.must(`INSERT INTO invites(id,name,discord_id,invited_by,method,token_hash,expires_at,created_at) VALUES('i1','New','100000000000000009','u1','link','h',9,1)`)
	for _, c := range []struct{ give, want []string }{
		{[]string{"t-b", "t-a", "t-b"}, []string{"t-a", "t-b"}},
		{[]string{"t-b"}, []string{"t-b"}},
		{[]string{}, []string{}},
	} {
		if err := q.UpdateInviteDetails(ctx, "i1", "New", c.give); err != nil {
			t.Fatal(err)
		}
		if i, err := q.PendingInviteByDiscordID(ctx, "100000000000000009"); err != nil || i.SubteamIDs == nil || !slices.Equal(i.SubteamIDs, c.want) {
			t.Errorf("invite given %v: %+v %v", c.give, i, err)
		}
	}
	if err := errors.Join(q.SetUserSubteams(ctx, "u1", []string{"t-a"}), q.SetUserSubteams(ctx, "u1", []string{})); err != nil {
		t.Fatal(err)
	}
	if got, err := q.UserSubteams(ctx, "u1"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("officer given no teams: %#v %v", got, err)
	}
	if err := q.UpdateInviteDetails(ctx, "none", "New", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing invite: %v", err)
	}
}

func TestListsOfIDs(t *testing.T) {
	t.Parallel()
	x := newTDB(t)
	q, ctx := On(x.db), context.Background()
	x.must(`INSERT INTO members_mirror(person_id,first_name,last_name,join_date,has_been_officer,record_json) VALUES('m1','A','A','2026-01-01',0,'{}'),('m2','B','B','2026-01-01',0,'{}'),('m3','C','C','2026-01-01',1,'{}')`)
	for _, c := range []struct {
		ids     []string
		yes, no int
	}{{nil, 1, 2}, {[]string{}, 1, 2}, {[]string{"m1", "m1", "gone"}, 2, 1}} {
		for officer, want := range map[string]int{"yes": c.yes, "no": c.no} {
			got, total, err := q.Members(ctx, MemberFilter{Officer: officer, CurrentOfficerIDs: c.ids, Limit: 9})
			if err != nil || total != want || len(got) != want {
				t.Errorf("officer=%s with %#v: %d of %d, want %d (%v)", officer, c.ids, len(got), total, want, err)
			}
		}
	}

	// A resync that read nothing removes every row; one without a list removes none.
	for _, c := range []struct {
		ids  []string
		left int64
	}{{nil, 2}, {[]string{"g1", "g1", "gone"}, 1}, {[]string{}, 0}} {
		x.must(`DELETE FROM org_cal_events`)
		x.must(`INSERT INTO org_cal_events(id,calendar_key,title,starts_at,ends_at,google_event_id,created_at,updated_at) VALUES('e1','internal','A','a','b','g1',1,1),('e2','internal','B','a','b','g2',1,1)`)
		x.must(`INSERT INTO org_cal_events(id,calendar_key,title,starts_at,ends_at,origin,source_kind,inbound_google_id,created_at,updated_at) VALUES('i1','external','A','a','b','inbound','manual','g1',1,1),('i2','external','B','a','b','inbound','manual','g2',1,1)`)
		if err := errors.Join(q.OrgFullResync(ctx, "internal", c.ids, 5), q.OrgInboxFullResync(ctx, c.ids, 5)); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"internal", "external"} {
			if got := x.scalar(`SELECT count(*) FROM org_cal_events WHERE deleted_at IS NULL AND calendar_key=?`, key); got != c.left {
				t.Errorf("%s resync with %#v left %v, want %d", key, c.ids, got, c.left)
			}
		}
	}
}

func TestMissingRows(t *testing.T) {
	t.Parallel()
	x := newTDB(t)
	q, ctx := On(x.db), context.Background()
	x.must(`DELETE FROM access_sync_state`)
	if n, err := q.AccessSyncGeneration(ctx); n != 0 || err != nil {
		t.Errorf("generation %d %v", n, err)
	}
	if archived, err := q.LaunchpadPersonArchived(ctx, "none"); archived || err != nil {
		t.Errorf("archived %v %v", archived, err)
	}
	if token, err := q.OrgSyncToken(ctx, "internal"); token != "" || err != nil {
		t.Errorf("token %q %v", token, err)
	}
	if ref, _, _, err := q.OrgChannelByID(ctx, "none"); ref != "" || !errors.Is(err, ErrNotFound) {
		t.Errorf("channel %q %v", ref, err)
	}
}

func TestOldAndAllChannels(t *testing.T) {
	t.Parallel()
	x := newTDB(t)
	q, ctx := On(x.db), context.Background()
	check := func(due, all []OrgOldChannel) {
		t.Helper()
		if got, err := q.DueOrgOldChannels(ctx, 20); err != nil || got == nil || !slices.Equal(got, due) {
			t.Errorf("due %#v %v", got, err)
		}
		got, err := q.OrgAllChannels(ctx)
		slices.SortFunc(got, func(a, b OrgOldChannel) int { return strings.Compare(a.ChannelID, b.ChannelID) })
		if err != nil || got == nil || !slices.Equal(got, all) {
			t.Errorf("all %#v %v", got, err)
		}
	}
	check(nil, nil)
	x.must(`INSERT INTO org_cal_channels(calendar_ref,channel_id,resource_id,token_hash,address,expires_at,created_at) VALUES('internal','now','r','h','a',99,1)`)
	x.must(`INSERT INTO org_cal_old_channels VALUES('late','internal','r3','h3',30),('second','internal','r2','h2',20),('first','inbox','r1','h1',10)`)
	first, second := OrgOldChannel{"first", "inbox", "r1", "h1", 10}, OrgOldChannel{"second", "internal", "r2", "h2", 20}
	check([]OrgOldChannel{first, second}, []OrgOldChannel{first, {"late", "internal", "r3", "h3", 30}, {"now", "internal", "r", "h", 0}, second})
}
