# Roles and permissions

## Dashboard ownership and recovery

Set `BOOTSTRAP_OWNER_DISCORD_ID` and `BOOTSTRAP_OWNER_NAME` in the deployment
environment (see `server/deploy/dashboard.env.example`). At startup, if no owner exists,
the server creates or updates that Discord account as active leadership with owner
access and records an audit entry. Provisioning is idempotent. Once an owner exists,
configuration no longer changes ownership or names; a different configured ID logs a
warning. An ownership transfer therefore survives restarts even with the old env values.
The deprecated `BOOTSTRAP_DIRECTOR_DISCORD_ID` remains an alias for the ID.

Owners can add co-owners, remove owner access, or transfer their own ownership from
Officers → Access, using each person’s actions menu. Non-owner leadership cannot manage ownership or demote/deactivate an owner.
Every owner must be active leadership, and the last owner cannot be removed. Transfer
keeps the caller active leadership and keeps any other co-owners.

Existing roles are preserved by migration. To explicitly recover an active account
as an owner, run `dashboard provision-leadership --owner --db /path/dashboard.db
--discord-id 123456789012345678`. Without `--owner`, the command grants leadership
only. Both operations are idempotent, end the target's sessions when changed, and write
an audit entry. Seed data includes a fictional leadership owner; no real deployment
identity is checked in.

The bootstrap environment cannot reclaim ownership after transfer. Explicit operator
recovery with `provision-leadership --owner` remains available even when owners already
exist: shell/database administrators can intentionally add an owner, and this action
is audited. Discord login never grants leadership or ownership; it creates an officer account
only for a pending, unexpired invite.

## Setup before access

Everyone who joins through an invite, and every account added from Officers → Access,
finishes the setup (welcome intro, then a five-stage intake) before the rest of the dashboard opens. Until then the server
refuses every API call except their own account (`/api/me*`: profile, preferences,
calendar, setup), the club time zone and health, with 403 `onboarding_required`, whatever
their role. Leadership or director accounts created from Access go through the same
setup. Accounts with no invite record (seeded, bootstrap owner, created before V0.4) are not
locked out of the API, but see the same flow once (below).

On a new install, leadership first completes **organization setup** (`/org-setup`): the
organization's name, location and time zone, their own school email (their sign-in email), and its teams. Until it is finished nobody can
be invited or added, and leadership is sent there after sign-in. Setup can be left at any step:
the furthest step reached is kept on the server, so it resumes there after signing out or on
another device, and while it is unfinished the owner can still sign out and open the Setup page. An install that was already
in use is never sent through it. The same settings stay editable in Settings afterwards.
A new install has no teams; leadership creates them all. A person may be on several teams.
The inviter picks an invitee's teams; directors (and leadership) change anyone's, except that
only leadership changes a leadership member's; leadership and owners choose their own.
Design-desk powers follow a switch on the team, **Handles design requests**, which leadership
may turn on for any team: nobody without leadership adds themselves to such a team.

### Onboarding version (V0.9)

`users.onboarding_version` records the newest first-login flow a person finished; the server's
`OnboardingVersion` (9) is the current one. `/api/me` carries `onboarding` whenever the version
is lower (or an invite is unfinished), so **every account, existing officers included, gets the
intro and intake once**, with the profile they already filled in pre-populated, then the Home
tour. `POST /api/me/onboarding/complete` sets the version. A future flow bumps the constant.

The **start term** is set automatically (e.g. `Fall 2026`) when a profile is first saved and
officers cannot change it (the profile endpoint ignores it); directors and leadership edit it
from the officer profile (`PATCH /api/officers/:id`, `startTerm`). The intake also collects an
officer **team/committee** (`profile.team`), chosen from the list in `web/src/lib/officerTeams.ts`.

## Permission changes apply at once

The server reads the signed-in user's role, owner flag, active status, onboarding state and
teams (and whether any of them handles design requests) from the database on every request; nothing caches them. Service
tokens recheck their creator's active director access on every call. So a change made in
Officers → Access applies on the person's very next request.

- **Deactivation** ends all of the person's sessions (and revokes their service tokens): the next
  request answers 401 and the tab goes to sign-in.
- **Role, owner, team and design-switch changes** keep the person signed in (since V0.7; before, a role
  change signed them out). Their open tab follows on its next API request, any 403, or when the
  tab regains focus: every signed-in response carries `X-Perm-Version`, and when it no longer
  matches, the client refetches `/api/me`, updates the navigation and user chip, remounts the
  page for the new permissions (a tab they may no longer open falls back to an allowed one) and
  shows "Your permissions changed". A refused action says so in the same words. With unsaved
  edits, the page re-renders instead of remounting and offers a reload, so no draft is lost.
- Losing director access still revokes the person's service tokens.
- MCP agents (docs/mcp.md) act as the officer who connected them, so these rules apply to them
  unchanged; deactivation also disconnects every agent the person connected.

## Launchpad portal accounts (builders and mentors)

Builders and mentors sign in to `/launchpad` with Discord, but they are **not users**: their
accounts live in `buildspace_launchpad_accounts`, with their own session table and cookie
(`cseed_launchpad`). Officer APIs only ever resolve `users` rows, so a portal session gets 401
on every officer endpoint, and an officer session gets 401 on `/api/portal/*`. Accounts are
created only by an officer's email invite (a single-use link that expires after 14 days) and
bind to whichever Discord account accepts it. A builder sees their own cohort, project,
teammates, mentors and team-visible entries; a mentor sees the live projects they are assigned
to, with team- and mentor-visible entries. Neither sees Finance data, officer-only entries,
member records or contact notes. One Discord account can hold an officer account and one
portal account; it cannot be a builder and a mentor at once. See
[launchpad-cohorts.md](launchpad-cohorts.md).

## Permission matrix

Roles rank `leadership > director > officer`; unknown roles are denied. Owner is an additional flag on an active leadership account. A higher role inherits lower-role permissions; resource-specific rules still apply.

| Capability | Officer | Director | Leadership | Owner |
| --- | --- | --- | --- | --- |
| Read dashboard, events, contacts, members | Yes | Yes | Yes | Yes |
| Set own automatic/manual/club time zone | Yes | Yes | Yes | Yes |
| Change the organization name, club location and default time zone | No | No | Yes | Yes |
| Create, rename and remove teams (Design is fixed) | No | No | Yes | Yes |
| Finish the one-time organization setup of a new install | No | No | Yes | Yes |
| Create/edit/delete External Contacts, set speaking history, log outreach | Yes | Yes | Yes | Yes |
| Manage own profile/calendar and submit purchases | Yes | Yes | Yes | Yes |
| Approve/settle purchases, manage budgets/periods | No | Yes | Yes | Yes |
| Officers Access, service tokens, audit history | No | Yes | Yes | Yes |
| Invite officers, fix a not-yet-onboarded invite's name/teams, manage officer teams/title | No | Yes, except leadership targets | Yes | Yes |
| Change roles / director active status / edit leadership | No | No | Yes | Yes |
| Set or change someone's school email, personal email, or "Use personal email for sign-in" (the sign-in email is the school email unless that is ticked; a school email is required and can be changed, not removed; updates Cloudflare only when the Access sync is configured) | No | Officers only | Everyone except owners | Everyone, owners included |
| Change your own sign-in address (school email, or "Use personal email for sign-in") | No | No | No | Owners only (with Cloudflare verification on: only to the address you are signed in with) |
| Change your own school or personal email in your profile | Only the one that does not decide your sign-in address (with none yet: the personal email only) | Same | Same | Same |
| See the list of active people with no usable sign-in email (none yet, or a conflict at sign-in) | No | No | Yes | Yes |
| See the Cloudflare access sync status and each person's access state; Restore access for someone removed in Cloudflare by hand | No | Yes (Restore: officers only) | Yes (Restore: everyone except owners) | Yes |
| Approve held Cloudflare access changes (and Start syncing), pause or resume the sync | No | No | No | Yes |
| Take over emails in the dashboard's Cloudflare group that it has no record of (after a restore), and release them | No | No | No | Yes, in the browser only |
| Manage ownership or demote/deactivate owners | No | No | No | Yes, with last-owner protection |
| Manage Google Drive and org Google Calendar sign-ins on Setup | No | No | No | Yes; connect, callback and disconnect enforce owner access server-side |
| Launchpad: invite builders, resend/revoke builder invites, mentor availability/caps, auto-assign, archive/restore | Yes | Yes | Yes | Yes |
| Launchpad: create/archive/delete cohorts, invite mentors, manage mentor accounts, disable/enable accounts, delete projects/builders | No | Yes | Yes | Yes |

Approval cannot be self-approval, and the requester never settles or closes their own request (no self-payout). Directors settle up to the approved estimate plus the agent tolerance; larger amounts need leadership. Receipts download (and show a link) for the uploader, the requester and director+. A director's own service token cannot buy or settle that director's requests. Service tokens stop working when their creator is deactivated or loses director access, and those changes revoke them. Member edits/export require director access; ordinary officers can read member records. Design request permissions also depend on authorship, assignment and Design subteam membership. Design members and director+ can assign and move work; only the requester can approve a version in review. Director+ can move unassigned work without becoming its designer. Leadership can explicitly confirm a delivery override, recorded separately in the audit log without recording requester approval. Directors cannot override delivery. Marking an event as not needing design is limited to director+ and the event's host; any officer can say an event needs design. See [API reference](api.md) for endpoint-specific behavior. Source: `server/internal/auth/auth.go`, `server/internal/api/{admin,officers,invites,members,design,requests}.go` and database guards.

Officers is the single people-management page. Its Directory is available to all officers;
Invites, Access (including adding officers), Service tokens and Audit log require director or
leadership access. Directors deactivate/reactivate officers only; leadership also manages
directors and leadership. Role changes require leadership; owner targets require an owner.
The old `/admin` page redirects to Officers Access; `?tab=tokens`, `?tab=audit` and
`#audit` links open the matching tab. API permissions and audit recording are unchanged.

Org Google account status remains readable by leadership through its read-only API.
Managing the shared account requires owner access, including when calling endpoints directly.
