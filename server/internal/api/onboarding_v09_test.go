package api

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/store"
)

func TestCurrentTerm(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"2026-01-10": "Spring 2026", "2026-05-31": "Spring 2026", "2026-06-01": "Summer 2026", "2026-08-31": "Summer 2026", "2026-09-01": "Fall 2026", "2026-12-31": "Fall 2026"} {
		d, _ := time.Parse("2006-01-02", in)
		if got := currentTerm(d); got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
	}
}

// An account below the current onboarding version sees the flow once, with its profile
// pre-filled; the start term stays as it was and only Edit officers changes it.
func TestOnboardingVersionRollout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	if err := e.db.Write(ctx, func(q *store.Queries) error { return q.SetOnboardingVersion(ctx, "user-priya", 0) }); err != nil {
		t.Fatal(err)
	}
	officer := e.officer()
	me := e.mustOK(e.get("/api/me", officer))
	if me.at("onboarding") == nil || me.at("onboarding", "returning") != true || me.num("onboarding", "step") != 1 || me.at("onboarding", "startTerm") == nil {
		t.Fatalf("existing officer %s", me.Raw)
	}
	before := e.scalar(`SELECT coalesce(start_term,'') FROM officer_profiles WHERE user_id='user-priya'`)
	// Saving the profile again (even with a startTerm in the body) never changes the start term.
	p := e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0111", "birthday": "03-04", "team": "Marketing", "startTerm": "Spring 1999"}, officer))
	if p.str("profile", "team") != "Marketing" || e.scalar(`SELECT coalesce(start_term,'') FROM officer_profiles WHERE user_id='user-priya'`) != before {
		t.Fatalf("profile %s", p.Raw)
	}
	e.mustOK(e.do("PUT", "/api/me/onboarding", map[string]any{"step": 3}, officer))
	if me := e.mustOK(e.get("/api/me", officer)); me.num("onboarding", "step") != 3 {
		t.Fatalf("resume %s", me.Raw)
	}
	expectStatus(t, "step 6", e.do("PUT", "/api/me/onboarding", map[string]any{"step": 6}, officer), 400)
	e.mustOK(e.post("/api/me/onboarding/complete", nil, officer))
	if me := e.mustOK(e.get("/api/me", officer)); me.at("onboarding") != nil {
		t.Fatalf("still onboarding %s", me.Raw)
	}
	expectStatus(t, "save after done", e.do("PUT", "/api/me/onboarding", map[string]any{"step": 2}, officer), 409)

	// Start term: editing it needs Edit officers.
	expectStatus(t, "officer edits term", e.do("PATCH", "/api/officers/user-priya", map[string]any{"startTerm": "Fall 2024"}, officer), 403)
	r := e.mustOK(e.do("PATCH", "/api/officers/user-priya", map[string]any{"startTerm": "Fall 2024"}, e.director()))
	if r.str("officer", "startTerm") != "Fall 2024" {
		t.Fatalf("admin edit %s", r.Raw)
	}
}

func TestNewProfileGetsCurrentTerm(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.exec(`DELETE FROM officer_profiles WHERE user_id='user-priya'`)
	p := e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0111", "birthday": "03-04", "subteamIds": []string{"team-events"}, "startTerm": "Spring 1999"}, e.officer()))
	want := e.srv.clubTerm(context.Background(), e.db.Read())
	if p.str("profile", "startTerm") != want {
		t.Fatalf("startTerm = %s, want %s", p.str("profile", "startTerm"), want)
	}
}

// A profile saved before V0.9 with no term gets the one the intake showed.
func TestExistingProfileWithoutTermGetsOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	if err := e.db.Write(ctx, func(q *store.Queries) error {
		return q.Exec(ctx, `UPDATE officer_profiles SET start_term=NULL WHERE user_id='user-priya'`)
	}); err != nil {
		t.Fatal(err)
	}
	p := e.mustOK(e.do("PUT", "/api/me/profile", map[string]any{"phone": "+1 206 555 0111", "birthday": "03-04"}, e.officer()))
	if p.str("profile", "startTerm") != e.srv.clubTerm(ctx, e.db.Read()) {
		t.Fatalf("profile %s", p.Raw)
	}
}

// A database error is answered as one: never as a missing profile, and never by finishing
// setup around an invite that could not be read.
func TestOnboardingAnswersDatabaseErrorsAsErrors(t *testing.T) {
	t.Parallel()
	e, alex, inviteID := newInvitee(t, nil)
	expectStatus(t, "no profile yet", e.post("/api/me/onboarding/complete", nil, alex), 409)
	e.mustOK(e.do("PUT", "/api/me/profile", validProfile, alex))
	state := func() string {
		return fmt.Sprint(e.scalar(`SELECT u.onboarding_version||'/'||coalesce(i.onboarded_at,'open') FROM users u JOIN invites i ON i.user_id=u.id WHERE i.id=?`, inviteID))
	}
	before := state()
	for _, table := range []string{"invites", "officer_profiles"} {
		e.exec(`ALTER TABLE ` + table + ` RENAME TO unavailable`)
		expectStatus(t, "finish without "+table, e.post("/api/me/onboarding/complete", nil, alex), 500)
		expectStatus(t, "state without "+table, e.get("/api/me", alex), 500)
		e.exec(`ALTER TABLE unavailable RENAME TO ` + table)
		if got := state(); got != before {
			t.Errorf("without %s setup went from %s to %s", table, before, got)
		}
	}
	e.mustOK(e.post("/api/me/onboarding/complete", nil, alex))
	done := state()
	if done == before || strings.HasSuffix(done, "/open") {
		t.Fatalf("finished as %s", done)
	}
	e.clock = e.clock.Add(time.Minute)
	e.mustOK(e.post("/api/me/onboarding/complete", nil, alex))
	if again := state(); again != done {
		t.Errorf("finishing twice went from %s to %s", done, again)
	}
}

// A sign-in whose onboarding cannot be read is logged, and the person still gets in.
func TestSignInGoesOnWhenOnboardingCannotBeRead(t *testing.T) {
	t.Parallel()
	var logs syncBuffer
	e := newEnv(t, func(c *Config) { c.Log = slog.New(slog.NewTextHandler(&logs, nil)) })
	e.exec(`ALTER TABLE invites RENAME TO unavailable`)
	if got := e.srv.landing(context.Background(), "user-priya", "/events"); got != "/events" {
		t.Errorf("lands on %s", got)
	}
	if !strings.Contains(logs.String(), "read onboarding at sign-in failed") {
		t.Errorf("log: %s", logs.String())
	}
}
