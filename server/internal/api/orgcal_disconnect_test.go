package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

func (f *orgFake) revokes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, q := range f.requests {
		if q.Path == "/revoke" {
			n++
		}
	}
	return n
}

// driveRefused is a Drive account whose access Google ended: it holds no grant any more.
const driveRefused = `UPDATE drive_google_account SET revoked_at=1,sealed_refresh='',sealed_access=''`

// Disconnecting the club calendar revokes its grant at Google, except while Drive uses the
// same Google account, or that can't be read. The answer then says it may remain.
func TestOrgGoogleDisconnectRevokesOnlyAnUnsharedGrant(t *testing.T) {
	t.Parallel()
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
		"Drive used it, refused":   {setup: func(q *store.Queries) error { return errors.Join(drive("org-sub")(q), q.Exec(ctx, driveRefused)) }, revokes: 1},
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
			revokes := f.revokes()
			if r.at("connected") != false || revokes != c.revokes || r.at("grantKept") != c.kept {
				t.Errorf("%d revokes, want %d; grantKept want %v: %s", revokes, c.revokes, c.kept, r.Raw)
			}
		})
	}
}

// Revoking ends every grant of a Google account, so Google is asked only when neither the club
// calendar nor Drive uses the account of the grant. Sign-ins here are by org-sub.
func TestAGrantIsRevokedOnlyWhenNothingElseUsesTheAccount(t *testing.T) {
	t.Parallel()
	const (
		otherCalendar  = `UPDATE org_google_account SET subject='other-sub'`
		noCalendarRead = `DROP TABLE org_google_account`
		noDriveRead    = `DROP TABLE drive_google_account`
		disconnect     = ""
		driveSignIn    = "drive"
		calendarSignIn = "org"
	)
	for name, c := range map[string]struct {
		does    string
		drive   string // the account connected for Drive
		setup   string
		refuse  bool
		revokes int
		says    string // part of the text or, for a sign-in, of its return address; "$" is the end
	}{
		"Drive disconnect, the calendar's account": {drive: "org-sub", says: "This dashboard’s access stays at Google"},
		"Drive disconnect, another account":        {drive: "drive-sub", revokes: 1},
		"Drive disconnect, calendar unreadable":    {drive: "drive-sub", setup: noCalendarRead, says: "This dashboard’s access stays at Google"},
		"Drive disconnect, Google refuses":         {drive: "drive-sub", refuse: true, revokes: 1, says: "Remove it at myaccount.google.com/connections."},
		"Drive sign-in, the calendar's account":    {does: driveSignIn, says: "?drive=scope_required_shared$"},
		"Drive sign-in, the connected Drive's":     {does: driveSignIn, drive: "org-sub", setup: otherCalendar, says: "?drive=scope_required_shared$"},
		"Drive sign-in, a refused Drive's":         {does: driveSignIn, drive: "org-sub", setup: otherCalendar + `; ` + driveRefused, revokes: 1, says: "?drive=scope_required$"},
		"Drive sign-in, another account":           {does: driveSignIn, drive: "drive-sub", setup: otherCalendar, revokes: 1, says: "?drive=scope_required$"},
		"Drive sign-in, calendar unreadable":       {does: driveSignIn, setup: noCalendarRead, says: "?drive=scope_required_shared$"},
		"calendar sign-in, the calendar's account": {does: calendarSignIn, says: "?orgGoogle=scope_required_shared$"},
		"calendar sign-in, Drive's account":        {does: calendarSignIn, drive: "org-sub", setup: otherCalendar, says: "?orgGoogle=scope_required_shared$"},
		"calendar sign-in, another account":        {does: calendarSignIn, drive: "drive-sub", setup: otherCalendar, revokes: 1, says: "?orgGoogle=scope_required$"},
		"calendar sign-in, Drive unreadable":       {does: calendarSignIn, setup: otherCalendar + `; ` + noDriveRead, says: "?orgGoogle=scope_required_shared$"},
		"calendar sign-in, Google refuses":         {does: calendarSignIn, setup: otherCalendar, refuse: true, revokes: 1, says: "?orgGoogle=scope_required_kept$"},
	} {
		t.Run(name, func(t *testing.T) {
			e, f := orgGoogleEnv(t)
			f.noScope, f.refuseRevoke = true, c.refuse
			ctx := context.Background()
			if err := e.db.Write(ctx, func(q *store.Queries) error {
				if c.drive != "" {
					if err := q.ConnectDriveGoogle(ctx, store.DriveGoogleAccount{Subject: c.drive, Email: "x@example.org", SealedRefresh: e.srv.sealer().Seal("drive-refresh"), SealedAccess: "x"}); err != nil {
						return err
					}
				}
				return q.Exec(ctx, c.setup)
			}); err != nil {
				t.Fatal(err)
			}
			who, says := e.owner(), ""
			if c.does == disconnect {
				r := e.mustOK(e.do("DELETE", "/api/settings/drive", nil, who))
				if r.at("connected") != false {
					t.Errorf("still connected: %s", r.Raw)
				}
				says, _ = r.at("error").(string)
			} else {
				r := e.get("/api/settings/"+map[string]string{driveSignIn: "drive", calendarSignIn: "org-google"}[c.does]+"/connect", who)
				u, _ := url.Parse(r.Header.Get("Location"))
				who.cookies = (&http.Response{Header: r.Header}).Cookies()
				r = e.get("/auth/"+c.does+"-google/callback?state="+url.QueryEscape(u.Query().Get("state"))+"&code=code", who)
				says = r.Header.Get("Location")
			}
			revokes := f.revokes()
			if revokes != c.revokes || (says == "") != (c.says == "") || !strings.Contains(says+"$", c.says) {
				t.Errorf("%d revokes, want %d; says %q, want %q", revokes, c.revokes, says, c.says)
			}
			failed := int64(0)
			if c.refuse && c.does != calendarSignIn {
				failed = 1
			}
			if n := e.scalar(`SELECT count(*) FROM audit_log WHERE action='drive.google_revoke_failed'`); n != failed {
				t.Errorf("%v failed revokes audited, want %d", n, failed)
			}
		})
	}
}

// Another account taking a connection over ends the old one's access at Google, unless the other
// connection uses it. Sign-ins here are by org-sub.
func TestAReplacedGoogleAccountLosesItsAccess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, c := range map[string]struct {
		old, other string // the accounts connected before, for what is signed in to and for the other connection
		setup      string
		refuse     bool
		revokes    int
		says       string // the end of the return address
	}{
		"another account":               {old: "old-sub", other: "third-sub", revokes: 1, says: "=connected"},
		"the other connection's":        {old: "old-sub", other: "org-sub", revokes: 1, says: "=connected"},
		"the same account":              {old: "org-sub", other: "third-sub", says: "=connected"},
		"old one still used":            {old: "old-sub", other: "old-sub", says: "=connected_shared"},
		"Google refuses":                {old: "old-sub", other: "third-sub", refuse: true, revokes: 1, says: "=connected_kept"},
		"old one disconnected":          {old: "old-sub", other: "third-sub", setup: `UPDATE org_google_account SET sealed_refresh=''; UPDATE drive_google_account SET sealed_refresh=''`, says: "=connected"},
		"the new one can't be recorded": {old: "old-sub", other: "third-sub", setup: `CREATE TRIGGER no_audit BEFORE INSERT ON audit_log WHEN NEW.action LIKE '%google_connected' BEGIN SELECT RAISE(ABORT,'no'); END`},
	} {
		for _, does := range []string{"org", "drive"} {
			t.Run(does+", "+name, func(t *testing.T) {
				e, f := orgGoogleEnv(t)
				f.refuseRevoke = c.refuse
				org, drive := c.old, c.other
				if does == "drive" {
					org, drive = c.other, c.old
				}
				if err := e.db.Write(ctx, func(q *store.Queries) error {
					sealed := e.srv.sealer().Seal(does + "-old-refresh")
					return errors.Join(
						q.ConnectDriveGoogle(ctx, store.DriveGoogleAccount{Subject: drive, Email: "x@example.org", SealedRefresh: sealed, SealedAccess: "x"}),
						q.Exec(ctx, `UPDATE org_google_account SET subject=?,sealed_refresh=?`, org, sealed),
						q.Exec(ctx, c.setup))
				}); err != nil {
					t.Fatal(err)
				}
				who := e.owner()
				r := e.get("/api/settings/"+map[string]string{"drive": "drive", "org": "org-google"}[does]+"/connect", who)
				u, _ := url.Parse(r.Header.Get("Location"))
				who.cookies = (&http.Response{Header: r.Header}).Cookies()
				r = e.get("/auth/"+does+"-google/callback?state="+url.QueryEscape(u.Query().Get("state"))+"&code=code", who)
				e.srv.WaitBackground()
				if says := r.Header.Get("Location"); (says == "") != (c.says == "") || !strings.HasSuffix(says, c.says) {
					t.Errorf("returned to %q, want %q", says, c.says)
				}
				if n := f.revokes(); n != c.revokes || n > 0 && f.revokedToken != does+"-old-refresh" {
					t.Errorf("%d revokes, want %d; the last of %q", n, c.revokes, f.revokedToken)
				}
				want := "org-sub"
				if c.says == "" {
					want = c.old
				}
				if got := e.scalar(`SELECT subject FROM ` + does + `_google_account`); got != want {
					t.Errorf("connected as %v, want %s", got, want)
				}
			})
		}
	}
}

// Only the account being replaced can stop its live-update channels.
func TestAReplacedCalendarAccountStopsItsChannels(t *testing.T) {
	t.Parallel()
	e, f := orgGoogleEnv(t)
	f.watched = map[string]orgWatch{"chan": {}}
	e.exec(`UPDATE org_google_account SET subject='old-sub'`)
	e.exec(`INSERT INTO org_cal_channels(calendar_ref,channel_id,resource_id,token_hash,address,expires_at,created_at) VALUES('internal','chan','res','x','x',9999999999999,0)`)
	reconnectOrg(t, e)
	if !slices.Equal(f.stopped, []string{"chan"}) {
		t.Errorf("stopped %v, want the old account's channel", f.stopped)
	}
}

// Connecting the same account after a disconnect goes on with its calendars; another gets new ones.
func TestOrgGoogleDisconnectThenConnectReusesTheCalendars(t *testing.T) {
	t.Parallel()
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
