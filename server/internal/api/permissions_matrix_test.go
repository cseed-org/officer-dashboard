package api

import (
	"context"
	"strings"
	"testing"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// The request bodies and IDs deliberately stop many allowed calls at validation or at
// a missing record. The assertion is that the operation reaches that stage only after authorization.
func TestPermissionGatedRouteMatrix(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner, delegate, without := e.owner(), e.as("user-marcus"), e.officer()
	// This route accepts only a bot's token, even for the owner.
	t.Run("POST /api/bot/status", func(t *testing.T) {
		_, other := e.token("Calendar", "calendar:read")
		_, dobby := e.token("Dobby", "dobby:read")
		_, discord := e.token("Discord", "bot:settings")
		expectStatus(t, "owner session", e.post(botStatusPath, alive, owner), 401)
		expectStatus(t, "unrelated scope", e.post(botStatusPath, alive, other), 403)
		expectStatus(t, "Dobby", e.post(botStatusPath, alive, dobby), 200)
		expectStatus(t, "Discord", e.post(botStatusPath, alive, discord), 200)
	})
	// Every row also proves that a historical leadership value grants no access.
	// The delegate keeps the historical officer value throughout.
	e.exec(`UPDATE users SET role='leadership' WHERE id='user-priya'`)
	ctx := context.Background()
	grant := func(t *testing.T, p auth.Permission) {
		t.Helper()
		set := func(on bool) {
			t.Helper()
			if err := e.db.Write(ctx, func(q *store.Queries) error {
				return q.SetTeamPermission(ctx, "team-operations", p, on)
			}); err != nil {
				t.Fatal(err)
			}
		}
		set(true)
		t.Cleanup(func() { set(false) })
	}
	// Routes that need a second permission; route_need_test.go checks that one alone is refused.
	also := map[string]auth.Permission{
		"GET /api/members/missing/merge/found":       auth.EditOfficers,
		"POST /api/members/missing/merge/look-again": auth.EditOfficers,
	}
	for _, group := range []struct {
		permission auth.Permission
		routes     string
	}{
		{auth.InviteOfficers, `
GET /api/invites
POST /api/invites
PATCH /api/invites/missing
DELETE /api/invites/missing
GET /api/invite-groups
POST /api/invite-groups
PATCH /api/invite-groups/missing
DELETE /api/invite-groups/missing
GET /api/invite-groups/missing/link
POST /api/invite-groups/missing/people
PATCH /api/invite-groups/missing/people/nobody
DELETE /api/invite-groups/missing/people/nobody
POST /api/admin/users
`},
		{auth.EditOfficers, `
GET /api/admin/users
PATCH /api/admin/users/missing
PATCH /api/officers/missing
POST /api/officers/missing/make-former
POST /api/officers/missing/make-officer
PATCH /api/members/missing
POST /api/members/missing/merge/preview
POST /api/members/missing/merge
GET /api/members/missing/merge/undo
POST /api/members/missing/merge/undo
POST /api/members/missing/remove
POST /api/members/missing/restore
GET /api/members/missing/delete-preview
POST /api/members/missing/delete
PUT /api/members/missing/former-officer
DELETE /api/members/missing/former-officer
POST /api/people/merges/missing/undo
POST /api/people/duplicates/dismiss
POST /api/people/duplicates/undo
GET /api/people/officer-links
GET /api/people/officer-links/current
GET /api/people/officer-links/preview
POST /api/people/officer-links
POST /api/people/officer-links/unlink
GET /api/members/export
POST /api/cloudflare/sync
`},
		{auth.DeactivateAccounts, `
PATCH /api/admin/users/missing
`},
		{auth.ManageTeams, `
POST /api/subteams
PATCH /api/subteams/missing
DELETE /api/subteams/missing
`},
		{auth.OrganizationSettings, `
PUT /api/club/settings
PUT /api/club/link-icons/notion
POST /api/club/welcome-pictures
PUT /api/club/welcome-pictures
POST /api/program-tracks
PATCH /api/program-tracks/missing
PUT /api/buildspace-launchpad/schedule
`},
		{auth.ApprovePurchases, `
POST /api/requests/missing/approve
POST /api/requests/missing/deny
POST /api/requests/missing/transition
GET /api/finance/reports/trial-balance
PUT /api/finance/budgets
GET /api/finance/periods
POST /api/finance/periods
POST /api/finance/periods/missing/close
GET /api/finance/accounts
`},
		{auth.ManageLaunchpad, `
POST /api/buildspace-launchpad/cohorts
PATCH /api/buildspace-launchpad/cohorts/missing
DELETE /api/buildspace-launchpad/cohorts/missing
POST /api/buildspace-launchpad/cohorts/missing/invites
POST /api/buildspace-launchpad/cohorts/missing/auto-assign/preview
POST /api/buildspace-launchpad/cohorts/missing/auto-assign
POST /api/buildspace-launchpad/accounts/missing/resend
POST /api/buildspace-launchpad/accounts/missing/disable
POST /api/buildspace-launchpad/accounts/missing/enable
DELETE /api/buildspace-launchpad/accounts/missing
POST /api/buildspace-launchpad/mentors/missing/invite
PUT /api/buildspace-launchpad/mentors/missing/settings
DELETE /api/buildspace-launchpad/projects/missing
DELETE /api/buildspace-launchpad/people/missing
`},
		{auth.AuditLogAndTokens, `
GET /api/admin/audit
GET /api/admin/tokens
POST /api/admin/tokens
DELETE /api/admin/tokens/missing
GET /api/settings/bots
`},
		{auth.ManageConnections, `
GET /api/settings/org-google/status
GET /api/settings/org-google/connect
GET /auth/org-google/callback
DELETE /api/settings/org-google
GET /api/setup/status
GET /api/settings/backups
PUT /api/settings/backups
GET /api/settings/discord-messages
PUT /api/settings/discord-messages
POST /api/settings/discord-messages/request.submitted/test
GET /api/settings/drive/status
GET /api/settings/drive/connect
GET /auth/drive-google/callback
DELETE /api/settings/drive
PUT /api/settings/drive/root
GET /api/org-setup/progress
PUT /api/org-setup/progress
POST /api/org-setup/complete
GET /api/org-setup/sign-in-email
GET /api/settings/luma
PUT /api/settings/luma
POST /api/settings/luma/test
POST /api/settings/luma/webhook
GET /api/settings/officer-calendars
POST /api/settings/officer-calendars/missing/repair
GET /api/admin/agents
DELETE /api/admin/agents/missing
`},
		{auth.ApproveSignInChanges, `
GET /api/admin/access-sync
POST /api/admin/access-sync/approve
POST /api/admin/access-sync/drift-checked
POST /api/admin/access-sync/pause
POST /api/admin/access-sync/resume
POST /api/admin/access-sync/restore
`},
		{auth.Admin, `
PUT /api/members/missing/potential-alum
DELETE /api/members/missing/potential-alum
GET /api/members/missing/merge/found
POST /api/members/missing/merge/look-again
PUT /api/subteams/missing/permissions/admin
DELETE /api/subteams/missing/permissions/admin
`},
		{"", `
PUT /api/org-setup/sign-in-email
GET /api/meeting-notes/former
DELETE /api/meeting-notes/former/missing
GET /api/settings/connections
PUT /api/settings/connections/discord-bot
DELETE /api/settings/connections/discord-bot
GET /api/settings/discord-bot
PUT /api/settings/discord-bot
POST /api/settings/connections/discord-bot/test
PUT /api/settings/luma/key
DELETE /api/settings/luma/key
POST /api/admin/owners/missing
DELETE /api/admin/owners/missing
POST /api/admin/owners/transfer
POST /api/admin/access-sync/take-over/preview
POST /api/admin/access-sync/take-over
POST /api/admin/access-sync/release
`},
	} {
		t.Run(string(group.permission), func(t *testing.T) {
			if group.permission != "" {
				grant(t, group.permission)
			}
			for _, route := range strings.Split(strings.TrimSpace(group.routes), "\n") {
				method, path, _ := strings.Cut(route, " ")
				t.Run(route, func(t *testing.T) {
					if also[route] != "" {
						grant(t, also[route])
					}
					// Supply a JSON object on writes to reach routes that parse before looking up the resource.
					body := any(nil)
					if method == "POST" || method == "PATCH" || method == "PUT" {
						body = map[string]any{}
					}
					if group.permission == auth.DeactivateAccounts {
						body = map[string]any{"active": false}
					}
					expectStatus(t, "no permission", e.do(method, path, body, without), 403)
					allowed := func(who actor) {
						t.Helper()
						r := e.do(method, path, body, who)
						if r.Status == 401 || r.Status == 403 || r.Status >= 500 && r.Status != 503 {
							t.Errorf("authorized request failed before its operation: HTTP %d (%s)", r.Status, r.str("error", "code"))
						}
					}
					if group.permission != "" {
						allowed(delegate)
					}
					allowed(owner)
				})
			}
		})
	}
}
