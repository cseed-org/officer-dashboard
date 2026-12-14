package api

import (
	"context"
	"testing"

	"officerdashboard/internal/store"
)

// Disconnecting the club calendar revokes its grant at Google, except where that would, or
// might, end another connection of the same Google account. The answer then says it remains.
func TestOrgGoogleDisconnectRevokesOnlyAnUnsharedGrant(t *testing.T) {
	ctx := context.Background()
	drive := func(sub string) func(*store.Queries) error {
		return func(q *store.Queries) error {
			return q.ConnectDriveGoogle(ctx, store.DriveGoogleAccount{Subject: sub, Email: "x@example.org", SealedRefresh: "x", SealedAccess: "x"})
		}
	}
	personal := func(sub *string) func(*store.Queries) error {
		return func(q *store.Queries) error {
			return q.SaveGoogleToken(ctx, store.GoogleToken{UserID: "user-priya", AccountSub: sub, SealedRefresh: "x", ConnectedAt: 1})
		}
	}
	for name, c := range map[string]struct {
		setup   func(*store.Queries) error
		refuse  bool
		revokes int
		kept    bool
	}{
		"only connection":          {revokes: 1},
		"other accounts":           {setup: func(q *store.Queries) error { _ = drive("drive-sub")(q); return personal(strp("priya-sub"))(q) }, revokes: 1},
		"Drive uses it":            {setup: drive("org-sub"), kept: true},
		"a personal one uses it":   {setup: personal(strp("org-sub")), kept: true},
		"a personal one may":       {setup: personal(nil), kept: true},
		"Drive cannot be read":     {setup: func(q *store.Queries) error { return q.Exec(ctx, `DROP TABLE drive_google_account`) }, kept: true},
		"personal cannot be read":  {setup: func(q *store.Queries) error { return q.Exec(ctx, `DROP TABLE google_calendar_tokens`) }, kept: true},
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
