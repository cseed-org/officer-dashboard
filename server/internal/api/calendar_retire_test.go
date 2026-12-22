package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

// The personal Google Calendar sync is retired: stored grants are revoked and deleted,
// with no deletes or cancellations on anyone's calendar, and the officer sees a notice.

func retireEnv(t *testing.T) *connEnv {
	t.Helper()
	ce := newConnEnv(t, nil)
	ce.mustOK(ce.put("google-oauth", map[string]any{"clientId": connClientID, "clientSecret": connSecret}))
	id := connClientID
	sealTokens(t, ce, keyOnly(), &id)
	return ce
}

func (ce *connEnv) personalGrant() bool {
	ce.t.Helper()
	_, err := ce.db.Read().GoogleTokenFor(context.Background(), "user-priya")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		ce.t.Fatal(err)
	}
	return err == nil
}

func TestPersonalGoogleGrantsAreRevokedAndDeleted(t *testing.T) {
	ce := retireEnv(t)
	before := ce.fake.count("POST oauth2.googleapis.com/revoke")
	ce.srv.retirePersonalGoogle(context.Background())
	if ce.fake.count("POST oauth2.googleapis.com/revoke") != before+1 {
		t.Fatal("not revoked at Google")
	}
	if ce.personalGrant() {
		t.Fatal("the grant is still stored")
	}
	if n := ce.fake.count("POST www.googleapis.com/calendar") + ce.fake.count("DELETE www.googleapis.com/calendar") + ce.fake.count("PATCH www.googleapis.com/calendar"); n != 0 {
		t.Fatal("touched the officer's calendar", n)
	}
	r := ce.mustOK(ce.get("/api/me/calendar", ce.officer()))
	if r.at("retiredGoogle") == nil || r.str("retiredGoogle", "retiredAt") == "" {
		t.Fatal(string(r.Raw))
	}
	if got := ce.scalar(`SELECT json_extract(after_json,'$.revoked') FROM audit_log WHERE action='calendar.google_retired' AND entity_id='user-priya'`); got != int64(1) {
		t.Fatal("audit", got)
	}
	// Someone else sees no notice.
	if r := ce.mustOK(ce.get("/api/me/calendar", ce.director())); r.at("retiredGoogle") != nil {
		t.Fatal(string(r.Raw))
	}
	// An already-dead token (400 invalid_token) counts as revoked.
	id := connClientID
	sealTokens(t, ce, keyOnly(), &id)
	ce.fake.mu.Lock()
	ce.fake.revokeStatus = 400
	ce.fake.mu.Unlock()
	ce.srv.retirePersonalGoogle(context.Background())
	if ce.personalGrant() {
		t.Fatal("a dead token was kept")
	}
}

// A revoke ends every grant of the account: the club calendar and Drive keep theirs.
func TestPersonalGoogleGrantOfAnAccountInUseIsOnlyDeleted(t *testing.T) {
	for name, c := range map[string]struct {
		setup         string
		revokes, kept int64
	}{
		"the club calendar's account": {setup: `UPDATE org_google_account SET subject='user-sub'`, kept: 1},
		"Drive's account":             {setup: `UPDATE drive_google_account SET subject='user-sub'`, kept: 1},
		"a refused Drive's account":   {setup: `UPDATE drive_google_account SET subject='user-sub',sealed_refresh='',revoked_at=1`, revokes: 1},
		"an unknown account":          {setup: `UPDATE google_calendar_tokens SET account_sub=NULL`, kept: 1},
		"another account":             {setup: `UPDATE google_calendar_tokens SET account_sub='other-sub'`, revokes: 1},
	} {
		t.Run(name, func(t *testing.T) {
			ce := retireEnv(t)
			ctx := context.Background()
			if err := ce.db.Write(ctx, func(q *store.Queries) error {
				if err := q.ConnectDriveGoogle(ctx, store.DriveGoogleAccount{Subject: "drive-sub", Email: "x@example.org", SealedRefresh: "x", SealedAccess: "x"}); err != nil {
					return err
				}
				return q.Exec(ctx, c.setup)
			}); err != nil {
				t.Fatal(err)
			}
			before := ce.fake.count("POST oauth2.googleapis.com/revoke")
			ce.srv.retirePersonalGoogle(ctx)
			if n := ce.fake.count("POST oauth2.googleapis.com/revoke") - before; int64(n) != c.revokes {
				t.Errorf("%d revokes, want %d", n, c.revokes)
			}
			if ce.personalGrant() {
				t.Error("the grant is still stored")
			}
			if n := ce.scalar(`SELECT count(*) FROM audit_log WHERE action='calendar.google_retired' AND entity_id='user-priya' AND json_extract(after_json,'$.accessKept')=1 AND json_extract(after_json,'$.revoked')=0`); n != c.kept {
				t.Errorf("%v audited as kept, want %d", n, c.kept)
			}
		})
	}
}

func TestPersonalGoogleRetireRetriesThenGivesUpAfterAWeek(t *testing.T) {
	ce := retireEnv(t)
	ce.fake.mu.Lock()
	ce.fake.revokeStatus = 503
	ce.fake.mu.Unlock()
	ce.srv.retirePersonalGoogle(context.Background())
	ce.clock = ce.clock.Add(time.Hour)
	ce.srv.retirePersonalGoogle(context.Background())
	if !ce.personalGrant() {
		t.Fatal("a transient failure deleted the grant")
	}
	if n := ce.scalar(`SELECT count(*) FROM audit_log WHERE action='calendar.google_retire_failed'`); n != int64(1) {
		t.Fatal("failure audited", n)
	}
	if r := ce.mustOK(ce.get("/api/me/calendar", ce.officer())); r.at("retiredGoogle") != nil {
		t.Fatal("notice before retiring:", string(r.Raw))
	}
	ce.clock = ce.clock.Add(7 * 24 * time.Hour)
	ce.srv.retirePersonalGoogle(context.Background())
	if ce.personalGrant() {
		t.Fatal("still stored after a week")
	}
	if got := ce.scalar(`SELECT json_extract(after_json,'$.revoked') FROM audit_log WHERE action='calendar.google_retired'`); got != int64(0) {
		t.Fatal("audit", got)
	}
}

func TestPersonalCalendarRoutesAreGone(t *testing.T) {
	e := newEnv(t)
	cb := e.get("/auth/google/callback?state=x&code=y", e.officer())
	if cb.Status != 302 || cb.Header.Get("Location") != "/settings?google=retired" {
		t.Fatal(cb.Status, cb.Header.Get("Location"))
	}
	for _, rt := range [][2]string{{"POST", "/api/me/calendar/test"}, {"GET", "/api/me/calendar/google/connect"}, {"DELETE", "/api/me/calendar/google"}, {"GET", "/api/me/calendar-emails"}, {"POST", "/api/me/calendar-emails"}} {
		if r := e.do(rt[0], rt[1], nil, e.officer()); r.Status != 404 && r.Status != 405 {
			t.Fatal(rt, r.Status)
		}
	}
	expectStatus(t, "old mode body", e.do("PUT", "/api/me/calendar", map[string]any{"mode": "google"}, e.officer()), 400)
	r := e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"calendarEmail": "Priya.Cal@Example.org"}, e.officer()))
	if r.str("effectiveEmail") != "priya.cal@example.org" || r.at("retiredGoogle") != nil {
		t.Fatal(string(r.Raw))
	}
	r = e.mustOK(e.do("PUT", "/api/me/calendar", map[string]any{"calendarEmail": nil}, e.officer()))
	if r.at("calendarEmail") != nil || r.str("effectiveEmail") != r.str("accountEmail") {
		t.Fatal(string(r.Raw))
	}
}
