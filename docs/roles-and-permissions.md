# Roles and permissions

What a person can do comes from the **teams** they are on. Each team holds a set of
permissions; a person holds every permission of every team they belong to. **Owners**
hold every permission, always. There are no ranks: the old officer, director and
leadership roles grant nothing since 0.18.0.

## Dashboard ownership and recovery

Set `BOOTSTRAP_OWNER_DISCORD_ID` and `BOOTSTRAP_OWNER_NAME` in the deployment
environment (see `server/deploy/dashboard.env.example`). At startup, if no owner exists,
the server creates or updates that Discord account as an active owner and records an
audit entry. Provisioning is idempotent. Once an owner exists,
configuration no longer changes ownership or names; a different configured ID logs a
warning. An ownership transfer therefore survives restarts even with the old env values.
The deprecated `BOOTSTRAP_DIRECTOR_DISCORD_ID` remains an alias for the ID.

Owners can add co-owners, remove owner access, or transfer their own ownership from
Settings → Accounts, using each person's actions menu. Only an owner acts on an owner:
editing, deactivating or removing one needs the owner flag, whatever permissions the
caller holds. Every owner must be active, and the last owner cannot be removed.
Transfer makes the successor an owner and removes the caller's owner flag; the caller's
teams then decide what they can do. Other co-owners keep their access.

To explicitly recover an active account as an owner, run `dashboard provision-leadership
--owner --db /path/dashboard.db --discord-id 123456789012345678`. `--owner` is required.
The operation is idempotent, ends the target's sessions when it changes them, and writes
an audit entry (`user.provision_owner`). Seed data includes a fictional owner; no real
deployment identity is checked in.

The bootstrap environment cannot reclaim ownership after transfer. Explicit operator
recovery with `provision-leadership --owner` remains available even when owners already
exist: shell/database administrators can intentionally add an owner, and this action
is audited. Discord login never grants a permission or ownership; it creates an officer
account only for a pending, unexpired invite.

## Setup before access

Everyone who joins through an invite, and every account added from Settings → Accounts,
finishes the setup (welcome intro, then a five-stage intake) before the rest of the dashboard opens. Until then the server
refuses every API call except their own account (`/api/me*`: profile, preferences,
calendar, setup), the club time zone and health, with 403 `onboarding_required`, whatever
permissions their teams carry. Accounts with no invite record (seeded, bootstrap owner, created before V0.4) are not
locked out of the API, but see the same flow once (below).

On a new install, the owner first completes **organization setup** (`/org-setup`): the
organization's name, location and time zone, their own school email (their sign-in email), and its teams. Until it is finished nobody can
be invited or added, and owners are sent there after sign-in. Setup can be left at any step:
the furthest step reached is kept on the server, so it resumes there after signing out or on
another device, and while it is unfinished the owner can still sign out and open the panels of **Settings** that setup needs (Sign-in list, Connections, Google accounts, Backups, Install steps). An install that was already
in use is never sent through it. The same settings stay editable in Settings afterwards.
A new install has no teams; the owner creates them. A person may be on several teams.
The inviter picks an invitee's teams; someone with **Edit officers** changes anyone's later.
Owners choose their own teams. Nobody else changes their own teams after they are set,
and nobody, themselves included, is put on a team that carries a permission the person
doing it does not hold (see [No escalation](#no-escalation)).

### Onboarding version (V0.9)

`users.onboarding_version` records the newest first-login flow a person finished; the server's
`OnboardingVersion` (9) is the current one. `/api/me` carries `onboarding` whenever the version
is lower (or an invite is unfinished), so **every account, existing officers included, gets the
intro and intake once**, with the profile they already filled in pre-populated, then the dashboard
tour. `POST /api/me/onboarding/complete` sets the version. A future flow bumps the constant.

The **start term** is set automatically (e.g. `Fall 2026`) when a profile is first saved and
officers cannot change it (the profile endpoint ignores it); someone with **Edit officers** edits it
from the officer profile (`PATCH /api/officers/:id`, `startTerm`). The intake also collects an
officer **team/committee** (`profile.team`), chosen from the list in `web/src/lib/officerTeams.ts`.

## Permissions

The list is fixed in `server/internal/auth/permissions.go` and mirrored as `Permission`
in `src/core/contracts.ts`. Every signed-in, active officer can read the dashboard and do
the everyday work (events, contacts, programs, Launchpad register, design requests, their
own purchase requests, profile and calendar); the permissions add the rest. Everyday work
includes approving and declining the guests of a Luma Plus event; Luma emails each of them.

| Key | Name | Allows |
| --- | --- | --- |
| `invite_officers` | Invite and add officers | Invitations (list, send, fix, revoke) and adding an officer directly |
| `edit_officers` | Edit officers | Another person's teams, title, start term, emails and sign-in choice; member records (edit, export, the membership sync, and Remove, Undo and Delete, which also need **Deactivate accounts** when the member has an officer account); private officer contact details |
| `deactivate_accounts` | Deactivate accounts | Deactivate and reactivate accounts |
| `manage_teams` | Manage teams | Create, rename and remove teams |
| `organization_settings` | Organization settings | Organization name, location and time zone, program tracks, the Launchpad schedule, and changing an event's host |
| `approve_purchases` | Approve purchases | Approve, deny and settle purchase requests; budgets, fiscal periods, the chart of accounts and every finance report; other officers' purchase drafts and receipts |
| `manage_launchpad` | Manage Launchpad | Cohorts, mentor invites, portal accounts (resend, disable, enable, revoke), deleting projects and builders |
| `audit_log_and_tokens` | Audit log and tokens | The audit history and service tokens |
| `manage_connections` | Manage connections | **Settings**: Connections, Google accounts, Officer calendars, Backups, Install steps and Luma, organization setup, Discord message settings, the Drive and organization Google accounts. Pasted keys stay owner-only |
| `approve_sign_in_changes` | Approve sign-in changes | The Cloudflare access sync: see it, start it, approve held changes, pause, resume, Restore access; the list of people with no usable sign-in email |
| `admin` | Admin: grant permissions | Change which permissions each team has; mark members as potential alums |
| `handles_design` | Handles design requests | Design-desk work: assign and move design requests, add review and final files, mark an event as not needing design. Before 0.18.0 this was the team's **Handles design requests** switch |

What stays with **owners** only, whatever the teams: adding, removing and transferring
ownership; acting on an owner's account (removing their member record included); keys pasted in **Settings** → **Connections**, and the Luma key in **Settings** → **Luma**; changing
your own sign-in address; taking over and releasing Cloudflare emails the dashboard has no
record of; settling a purchase above the approved estimate plus the agent tolerance; and a
design delivery override.

Resource rules still apply on top: nobody approves or settles their own purchase request (no
self-payout), only the requester approves a design version in review, purchase drafts stay
private to the requester and to **Approve purchases** (in search too), and receipts open for the uploader, the
requester and **Approve purchases**. Holders of **Approve purchases** settle up to the approved
estimate plus the agent tolerance; larger amounts need an owner. A service token cannot buy or
settle its creator's own requests. See [API reference](api.md) for endpoint-specific behavior
and [Route authorization](security/route-authorization.md) for every route. Source:
`server/internal/auth/permissions.go`, `server/internal/api/permissions.go`,
`server/internal/store/permissions.go`.

### Granting permissions

In the dashboard: **Settings** → **Teams**, for those with **Admin** or **Manage teams**; each team's row
summarizes its permissions ("No permissions granted" when none), and opening
**<team> permissions** shows all twelve, each with what it allows and a switch
(**Granted** or **Off**). A switch you may not change is disabled and says why: "Requires
Admin." without **Admin**, "You must hold this permission to change it." for a permission
you lack. Adding, renaming and removing teams appear only with **Manage teams**. The same
panel is the Teams step of organization setup.

Permissions are stored per team in `team_permissions` (migration 0048). Granting or
removing one is `PUT` or `DELETE /api/subteams/:id/permissions/:permission`, and needs
**Admin** plus the permission itself. Each change is audited (`subteam.permissions_updated`).
`GET /api/subteams` lists each team's `permissions`, and `GET /api/me` returns the caller's
own as `permissions`.

### No escalation

- You grant or remove a permission on a team only if you hold **Admin** and that permission.
- You put someone, yourself included, on a team (invite, add officer, officer edit, first
  team choice) only if you hold every permission that team has. Teams the person is already
  on are not rechecked.
- Removing a team that is in use moves its people to `reassignTo`, which follows the same rule.
- In the dashboard, every team picker (invite, **add officer**, the officer drawer's Manage
  tab, a person's own profile, and the team to move people to when removing one) disables a
  team you may not assign and says why (for example "Requires permissions you do not hold
  (Approve purchases)."). Teams the person is already on stay selectable.
- Turning a team's legacy `handlesDesign` field on or off needs **Admin** and **Handles design
  requests**, like any grant.

### Upgrading to 0.18.0

The upgrade starts everyone at nothing. Migration 0048 copies each team's **Handles design
requests** switch into `team_permissions` and grants nothing else, so after the update **only
owners can administer**: invite, approve purchases, manage teams and the rest. An owner then
grants permissions to teams in **Settings** → **Teams** (above). The `users.role` column stays in the database but nothing
reads it for authorization.

## Permission changes apply at once

The server reads the signed-in user's owner flag, active status, onboarding state, teams and
their teams' permissions from the database on every request; nothing caches them. Privileged
writes read them again inside the write transaction. Service tokens recheck their creator on
every call. So a change applies on the person's very next request.

- **Deactivation** ends all of the person's sessions (and revokes their service tokens): the next
  request answers 401 and the tab goes to sign-in.
- **Owner, team and team-permission changes** keep the person signed in. Their open tab follows
  on its next API request, any 403, or when the tab regains focus: every signed-in response
  carries `X-Perm-Version`, a hash of the owner flag, the person's teams and every team's
  permissions, and when it no longer matches, the client refetches `/api/me`, updates the
  navigation and user chip, remounts the page for the new permissions (a tab they may no longer
  open falls back to an allowed one) and shows "Your permissions changed". A refused action says
  so in the same words. With unsaved edits, the page re-renders instead of remounting and offers
  a reload, so no draft is lost.
- **Service tokens** act as their creator. A token works only while its creator is active and
  holds **Audit log and tokens**, plus the permission its scope needs (`agent:jobs`: **Approve
  purchases**; `ingest:buildspace`: **Manage Launchpad**). Losing one makes the token answer
  401 or 403; deactivation revokes it.
- **MCP agents** (docs/mcp.md) act as the officer who connected them. Each tool requires the
  same permission as its route, read again on every call, so these rules apply to them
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

## Sign-in emails

Someone with **Edit officers** sets or changes another person's school email, personal email,
or "Use personal email for sign-in" (the sign-in email is the school email unless that is
ticked; a school email is required and can be changed, not removed; updates Cloudflare only
when the Access sync is configured). An owner's needs an owner. Everyone may change their own
school or personal email in their profile, except the one that decides their sign-in address
(with none yet: the personal email only). Only owners change their own sign-in address (with
Cloudflare verification on: only to the address they are signed in with).

## Officers page

Officers is the people page. Its Directory is available to all officers; Invites needs **Invite
and add officers**. Accounts, the sign-in list, service tokens and the audit log are in
**Settings**, under Admin: Accounts needs **Edit officers** or **Deactivate accounts** (or **Invite
and add officers**, for **Add officer**); Service tokens and Audit log need **Audit log and tokens**, and the
Sign-in list needs **Approve sign-in changes** (taking over and releasing emails
there stays with owners). Owner targets require an owner.

A person's drawer has a **What this person can do** section: each permission they hold with
the teams that grant it, "No team permissions" when none, or "Owner: every permission". Someone
who is not an owner opening an owner's drawer reads "Only an owner can manage another owner."
The old `/admin` page and `/officers?tab=access`, `?tab=tokens`, `?tab=audit` and `#audit` links
open the matching Settings panel.
