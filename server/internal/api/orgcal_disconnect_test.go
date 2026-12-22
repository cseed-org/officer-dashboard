package api

import (
	"context"
	"slices"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

// Disconnecting the club calendar revokes its grant at Google, except while Drive uses the
// same Google account, or that can't be read. The answer then says it may remain.
func TestOrgGoogleDisconnectRevokesOnlyAnUnsharedGrant(t *testing.T) {
	ctx := context.Background()
	drive := func(sub string) func(*store.Queries) error {
		return func(q *store.Queries) error {
			return q.ConnectDriveGoogle(ctx, store.DriveGoogleAccount{Subject: sub, Email: "x@example.org", SealedRefresh: "x", SealedAccess: "x"})
		}
	}
	for name, c := range map[string]struct {
		setup   func(*store.Queries) error
		refuse  bool
		revokes int
		kept    bool
	}{
		"only connection":          {revokes: 1},
		"Drive uses another":       {setup: drive("drive-sub"), revokes: 1},
		"Drive uses it":            {setup: drive("org-sub"), kept: true},
		"Drive cannot be read":     {setup: func(q *store.Queries) error { return q.Exec(ctx, `DROP TABLE drive_google_account`) }, kept: true},
		"Google refuses to revoke": {refuse: true, revokes: 1, kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			f.refuseRevoke = c.refuse
			if c.setup != nil {
				if err := e.db.Write(ctx, c.setup); err != nil {
					t.Fatal(err)
				}
			}
			r := e.mustOK(e.do("DELETE", "/api/settings/org-google", nil, e.owner()))
			f.mu.Lock()
			defer f.mu.Unlock()
			revokes := 0
			for _, q := range f.requests {
				if q.Path == "/revoke" {
					revokes++
				}
			}
			if r.at("connected") != false || revokes != c.revokes || r.at("grantKept") != c.kept {
				t.Errorf("%d revokes, want %d; grantKept want %v: %s", revokes, c.revokes, c.kept, r.Raw)
			}
		})
	}
}

// Connecting the same account after a disconnect goes on with its calendars; another gets new ones.
func TestOrgGoogleDisconnectThenConnectReusesTheCalendars(t *testing.T) {
	e, f := orgGoogleEnv(t)
	body := map[string]any{"calendarKey": "internal", "title": "Planning", "startsAt": "2026-11-24T18:00:00Z", "endsAt": "2026-11-24T19:00:00Z", "invitees": []any{map[string]any{"kind": "email", "ref": "guest@example.org"}}}
	before := e.orgGoogleID(e.meeting(body))
	disconnect := func() {
		e.mustOK(e.do("DELETE", "/api/settings/org-google", nil, e.owner()))
		e.srv.WaitBackground()
		f.clear()
	}
	posts := func() (paths []string) {
		for _, w := range f.writes("POST", "/calendars") {
			paths = append(paths, w.Path)
		}
		return paths
	}
	disconnect()
	if n := e.scalar(`SELECT count(*) FROM org_google_account WHERE email||sealed_refresh||sealed_access<>'' OR connected_by IS NOT NULL`); n != int64(0) {
		t.Error("the disconnected account's email or tokens are still stored")
	}
	body["title"] = "Made meanwhile"
	e.meeting(body)
	reconnectOrg(t, e)
	if got := posts(); !slices.Equal(got, []string{"/calendars/internal/events"}) {
		t.Error("the same account: wanted only the new meeting, got", got)
	}
	if n := len(f.writes("PATCH", before)); n != 0 {
		t.Error("sent the old meeting again:", n)
	}
	disconnect()
	e.srv.orgRunMu.Lock()
	e.srv.orgQuotaUntil = e.clock.Add(time.Hour)
	e.srv.orgRunMu.Unlock()
	reconnectOrg(t, e)
	if !e.srv.orgQuotaHeld() {
		t.Error("the same account: its usage limit was forgotten")
	}
	disconnect()
	e.exec(`UPDATE org_google_account SET subject='another'`)
	reconnectOrg(t, e)
	made := map[string]int{}
	for _, path := range posts() {
		made[path]++
	}
	if made["/calendars"] != 4 || made["/calendars/internal/events"] != 2 {
		t.Error("another account, after the old one's usage limit: created", made)
	}
}
