package api

import (
	"strings"
	"testing"
	"time"
)

const rolesPath = "/api/bot/launchpad-roles"

// The whole answer for the sample data: its only active accounts are one builder and one mentor.
const seededRoles = `{"roles":[{"discordId":"100000000000000001","kind":"builder"},{"discordId":"200000000000000001","kind":"mentor"}]}`

func rolesToken(e *testEnv) (id string, bot actor) {
	e.t.Helper()
	r := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Discord roles", "scopes": []string{"bot:launchpad-roles"}, "expiresInDays": 30}, e.director()))
	return r.str("token", "id"), bearer(r.str("plaintext"))
}

func (e *testEnv) wantRoles(when, want string, bot actor) {
	e.t.Helper()
	if got := strings.TrimSpace(string(e.mustOK(e.get(rolesPath, bot)).Raw)); got != want {
		e.t.Errorf("%s: got %s, want %s", when, got, want)
	}
}

func TestLaunchpadRolesAnswer(t *testing.T) {
	t.Parallel()
	const mentorOnly = `{"roles":[{"discordId":"200000000000000001","kind":"mentor"}]}`
	for _, tc := range []struct{ name, change, want string }{
		{"as seeded, pending invites left out", "", seededRoles},
		{"an invited account that already has a Discord ID", `UPDATE buildspace_launchpad_accounts SET discord_id='300000000000000001' WHERE id='lp-invite-sky'`, seededRoles},
		{"a builder who has not finished onboarding", `UPDATE buildspace_launchpad_accounts SET person_id=NULL,onboarded_at=NULL WHERE id='lp-account-alex'`, seededRoles},
		{"a disabled builder", `UPDATE buildspace_launchpad_accounts SET status='disabled' WHERE id='lp-account-alex'`, mentorOnly},
		{"an archived cohort", `UPDATE buildspace_launchpad_cohorts SET status='archived' WHERE id='cohort-fall-2026'`, mentorOnly},
		{"an archived builder", `UPDATE buildspace_launchpad_people SET archived_at=1 WHERE id='bs-person-01'`, mentorOnly},
		{"an archived project", `UPDATE buildspace_launchpad_projects SET archived_at=1 WHERE id=(SELECT project_id FROM buildspace_launchpad_people WHERE id='bs-person-01')`, mentorOnly},
		{"a disabled mentor", `UPDATE buildspace_launchpad_accounts SET status='disabled' WHERE id='lp-account-maya'`, `{"roles":[{"discordId":"100000000000000001","kind":"builder"}]}`},
		{"nobody", `UPDATE buildspace_launchpad_accounts SET status='disabled'`, `{"roles":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			_, bot := rolesToken(e)
			if tc.change != "" {
				e.exec(tc.change)
			}
			e.wantRoles(tc.name, tc.want, bot)
		})
	}
}

// Archiving through the officers' own routes takes the builder off the list, and restoring puts them back.
func TestLaunchpadRolesFollowArchiving(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := rolesToken(e)
	const project = "/api/buildspace-launchpad/projects/bs-moss"
	e.mustOK(e.post(project+"/archive", nil, e.officer()))
	e.wantRoles("archived", `{"roles":[{"discordId":"200000000000000001","kind":"mentor"}]}`, bot)
	e.mustOK(e.post(project+"/restore", nil, e.officer()))
	e.wantRoles("restored", seededRoles, bot)
}

// An account without a record of its own yet follows the record an officer made for it, found by
// Discord ID, and only in its own cohort.
func TestLaunchpadRolesArchivedBeforeOnboarding(t *testing.T) {
	t.Parallel()
	const id = "300000000000000001"
	const without, with = seededRoles, `{"roles":[{"discordId":"100000000000000001","kind":"builder"},{"discordId":"200000000000000001","kind":"mentor"},{"discordId":"300000000000000001","kind":"builder"}]}`
	const person = "/api/buildspace-launchpad/people/early-builder"
	t.Run("same cohort", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		_, bot := rolesToken(e)
		e.mustOK(e.do("PUT", person, map[string]any{"name": "Early builder", "projectId": "bs-moss", "joinedOn": "2026-10-05", "discordId": id}, e.officer()))
		e.activate("lp-invite-sky", id)
		e.wantRoles("before", with, bot)
		e.mustOK(e.post(person+"/archive", nil, e.officer()))
		e.wantRoles("archived", without, bot)
		e.mustOK(e.post(person+"/restore", nil, e.officer()))
		e.wantRoles("restored", with, bot)
	})
	for _, status := range []string{"active", "archived"} {
		t.Run("archived in another cohort that is "+status, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			_, bot := rolesToken(e)
			e.exec(`UPDATE buildspace_launchpad_people SET discord_id=?, archived_at=1 WHERE id='bs-person-13'`, id)
			e.exec(`UPDATE buildspace_launchpad_cohorts SET status=? WHERE id='cohort-spring-2026'`, status)
			e.activate("lp-invite-sky", id)
			e.wantRoles("invited to the fall cohort", with, bot)
		})
	}
}

// A builder's own record decides once their account has one, even if an archived record holds their Discord ID.
func TestLaunchpadRolesOwnRecordDecides(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := rolesToken(e)
	e.exec(`UPDATE buildspace_launchpad_people SET discord_id=NULL WHERE id='bs-person-01'`)
	e.exec(`UPDATE buildspace_launchpad_people SET discord_id='100000000000000001', archived_at=1 WHERE id='bs-person-04'`)
	if n := e.scalar(`SELECT count(*) FROM buildspace_launchpad_people WHERE discord_id='100000000000000001' AND archived_at=1 AND cohort_id='cohort-fall-2026'`); n != int64(1) {
		t.Fatalf("%v archived records in the cohort hold the Discord ID, want 1", n)
	}
	e.wantRoles("their own record is live", seededRoles, bot)
}

// The bot must never take a failure for "nobody has a role".
func TestLaunchpadRolesDatabaseError(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := rolesToken(e)
	e.exec(`ALTER TABLE buildspace_launchpad_projects RENAME COLUMN archived_at TO gone`)
	r := e.get(rolesPath, bot)
	expectStatus(t, "broken query", r, 500)
	if _, ok := r.Body["roles"]; ok || r.Body["error"] == nil {
		t.Errorf("a database error answered %s", r.Raw)
	}
}

// A read writes nothing but the token's last use, at most every five minutes.
func TestLaunchpadRolesStampsItsToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id, bot := rolesToken(e)
	audits := e.scalar(`SELECT count(*) FROM audit_log`)
	first := e.clock.UnixMilli()
	for _, step := range []struct {
		wait time.Duration
		want int64
	}{{0, first}, {tokenUsedEvery - time.Second, first}, {time.Second, first + tokenUsedEvery.Milliseconds()}} {
		e.clock = e.clock.Add(step.wait)
		e.wantRoles("read", seededRoles, bot)
		e.srv.WaitBackground()
		if used := e.scalar(`SELECT last_used_at FROM service_tokens WHERE id=?`, id); used != step.want {
			t.Errorf("last_used_at is %v, want %d", used, step.want)
		}
	}
	if n := e.scalar(`SELECT count(*) FROM audit_log`); n != audits {
		t.Errorf("the read left an audit entry: %v, was %v", n, audits)
	}
}

func TestLaunchpadRolesRefusals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, bot := rolesToken(e)
	for _, scope := range serviceScopes {
		if scope == "bot:launchpad-roles" {
			continue
		}
		other := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": scope, "scopes": []string{scope}}, e.owner()))
		expectStatus(t, "a token for "+scope, e.get(rolesPath, bearer(other.str("plaintext"))), 403)
	}
	_, agent := connectAgent(t, e, "user-leadership", "Claude")
	expectStatus(t, "no token", e.get(rolesPath, anon), 401)
	expectStatus(t, "an unknown token", e.get(rolesPath, bearer("cseed_unknown")), 401)
	expectStatus(t, "an officer's session", e.get(rolesPath, e.director()), 401)
	expectStatus(t, "an owner's session", e.get(rolesPath, e.owner()), 401)
	expectStatus(t, "a builder's portal session", e.get(rolesPath, e.portalLogin("lp-account-alex")), 401)
	expectStatus(t, "a connected agent", e.get(rolesPath, bearer(agent.str("access_token"))), 401)
	expectStatus(t, "the role token elsewhere", e.post("/api/ingest/buildspace-launchpad", map[string]any{}, bot), 403)

	const permission = "/api/subteams/team-coordination/permissions/manage_launchpad"
	expectStatus(t, "take Manage Launchpad away", e.do("DELETE", permission, nil, e.owner()), 204)
	expectStatus(t, "creator without Manage Launchpad", e.get(rolesPath, bot), 403)
	expectStatus(t, "creating the token without it", e.post("/api/admin/tokens", map[string]any{"name": "again", "scopes": []string{"bot:launchpad-roles"}}, e.director()), 403)
	e.mustOK(e.do("PUT", permission, nil, e.owner()))
	e.wantRoles("permission back", seededRoles, bot)

	id, revoked := rolesToken(e)
	e.mustOK(e.do("DELETE", "/api/admin/tokens/"+id, nil, e.director()))
	expectStatus(t, "a revoked token", e.get(rolesPath, revoked), 401)
	e.clock = e.clock.Add(30*24*time.Hour + time.Second)
	expectStatus(t, "an expired token", e.get(rolesPath, bot), 401)
}
