# Roles and permissions

What a person can do comes from the **teams** they are on. Each team holds a set of permissions; a person
holds every permission of every team they belong to. **Owners** hold every permission, always. There are no
ranks: the `users.role` column grants nothing.

## Dashboard ownership and recovery

Set `BOOTSTRAP_OWNER_DISCORD_ID` and `BOOTSTRAP_OWNER_NAME` in the deployment environment (see
`server/deploy/dashboard.env.example`). At startup, if no owner exists, the server creates or updates that
Discord account as an active owner and records an audit entry. Provisioning is idempotent. Once an owner
exists, configuration no longer changes ownership or names; a different configured ID logs a warning. An
ownership transfer therefore survives restarts even with the old env values. It also brings back an account that
is off, a [former officer's](api.md#former-officers) included; that one has no team until somebody gives it one.

Owners can add co-owners, remove owner access, or transfer their own ownership from Settings → Accounts,
using each person's actions menu. Only an owner acts on an owner: editing, deactivating or removing one
needs the owner flag, whatever permissions the caller holds. Every owner must be active, and the last owner
cannot be removed. Transfer makes the successor an owner and removes the caller's owner flag; the caller's
teams then decide what they can do. Other co-owners keep their access.

To explicitly recover an active account as an owner, run
`dashboard provision-leadership --owner --db /path/dashboard.db --discord-id 123456789012345678`. `--owner`
is required. The operation is idempotent, ends the target's sessions when it changes them, and writes an
audit entry (`user.provision_owner`). Seed data includes a fictional owner; no real deployment identity is
checked in.

This works even when owners already exist, so anyone with shell or database access can add an owner. Discord
login never grants a permission or ownership; it creates an officer account only for a pending, unexpired
invite, or for someone waiting in an open [group invite](api.md#group-invites) whose email Cloudflare verified.

## Setup before access

Everyone who joins through an invite, and every account added from Settings → Accounts, finishes the setup
(welcome intro, four steps and a review) before the rest of the dashboard opens. Until then every API call
answers 403 `onboarding_required`, whatever permissions their teams carry, except their own account
(`/api/me*`), the Launchpad portal's own routes, health, and reading the club settings and welcome pictures.
Accounts with no invite record (seeded, bootstrap owner) are not locked out of the API.

On a new install, the owner first completes [organization setup](api.md#organization-setup-and-teams)
(`/org-setup`). Until it is finished nobody can be invited or added, owners are sent there after sign-in,
and **Settings** opens only the panels setup needs (Sign-in list, Connections, Google accounts, Backups,
Install steps). A new install has no teams; the owner creates them.

A person may be on several teams. The inviter picks an invitee's teams; someone with **Edit officers**
changes anyone's later. Owners choose their own teams. Nobody else changes their own teams after they are
set, and nobody, themselves included, is put on a team that carries a permission the person doing it does
not hold (see [No escalation](#no-escalation)).

**Onboarding version.** `users.onboarding_version` records the newest first-login flow a person finished.
While it is lower than the server's `OnboardingVersion`, `/api/me` carries `onboarding` and the person sees
the flow once, with their saved profile filled in. Bump the constant to show everyone a changed flow.

## Permissions

The list is fixed in `server/internal/auth/permissions.go` and mirrored as `Permission` in
`src/core/contracts.ts`. Every signed-in, active officer can read the dashboard and do the everyday work
(events, contacts, programs, Launchpad register, design requests, their own purchase requests, profile and
calendar); the permissions add the rest. Everyday work includes approving and declining the guests of a Luma
Plus event; Luma emails each of them.

No permission opens someone else's [meeting notes](meeting-notes.md): a draft is only for the officer who wrote or
recorded it, and private notes are for them and the people who were there. Admins and owners get no exception.

| Key | Name | Allows |
| --- | --- | --- |
| `invite_officers` | Invite and add officers | Invitations (list, send, fix, revoke), [group invites](api.md#group-invites) with their link, and adding an officer directly |
| `edit_officers` | Edit officers | Another person's teams, title, start term, emails and sign-in choice; member records (edit, export, the membership sync, Remove, Undo and Delete, and [merging two records](members.md); all four also need **Deactivate accounts** when the member has an officer account); private officer contact details |
| `deactivate_accounts` | Deactivate accounts | Deactivate and reactivate accounts. With **Edit officers**: make someone a former officer, or an officer again |
| `manage_teams` | Manage teams | Create, rename and remove teams |
| `organization_settings` | Organization settings | Organization name, location and time zone, program tracks, the Launchpad schedule, and changing an event's host |
| `approve_purchases` | Approve purchases | Approve, deny and settle purchase requests; budgets, fiscal periods, the chart of accounts and every finance report; other officers' purchase drafts and receipts |
| `manage_launchpad` | Manage Launchpad | Cohorts, builder and mentor invites, mentor settings, auto-assign, portal accounts (resend, disable, enable, revoke), deleting projects and builders |
| `audit_log_and_tokens` | Audit log and tokens | The audit history and service tokens |
| `manage_connections` | Manage connections | **Settings**: Connections, Google accounts, Officer calendars, Backups, Install steps and Luma, organization setup, Discord message settings, the Drive and organization Google accounts. Pasted keys stay owner-only |
| `approve_sign_in_changes` | Approve sign-in changes | The Cloudflare access sync: see it, start it, approve held changes, pause, resume, Restore access; the list of people with no usable sign-in email |
| `admin` | Admin: grant permissions | Change which permissions each team has; mark members as potential alums |
| `handles_design` | Handles design requests | Design-desk work: assign and move design requests, add review and final files, mark an event as not needing design. |

What stays with **owners** only, whatever the teams: adding, removing and transferring ownership; acting on
an owner's account (removing their member record included); keys pasted in **Settings** → **Connections**,
and the Luma key in **Settings** → **Luma**; changing your own sign-in address; taking over and releasing
Cloudflare emails the dashboard has no record of; settling a purchase above the approved estimate plus the
agent tolerance; and a design delivery override.

Resource rules still apply on top: nobody approves or settles their own purchase request (no self-payout),
only the requester approves a design version in review, purchase drafts stay private to the requester and to
**Approve purchases** (in search too), and receipts open for the uploader, the requester and **Approve
purchases**. Holders of **Approve purchases** settle up to the approved estimate plus the agent tolerance;
larger amounts need an owner. A service token cannot buy or settle its creator's own requests, and whoever
created a token doesn't approve, settle or close the requests filed through it. See [API
reference](api.md) for endpoint-specific behavior and [Route authorization](security/route-authorization.md)
for every route. Source: `server/internal/auth/permissions.go`, `server/internal/api/permissions.go`,
`server/internal/store/permissions.go`.

### Granting permissions

In the dashboard: **Settings** → **Teams**, for those with **Admin** or **Manage teams**; each team's row
summarizes its permissions ("No permissions granted" when none), and opening **<team> permissions** shows
all twelve, each with what it allows and a switch (**Granted** or **Off**). A switch you may not change is
disabled and says why: "Requires Admin." without **Admin**, "You must hold this permission to change it."
for a permission you lack. Adding, renaming and removing teams appear only with **Manage teams**. The same
panel is the Teams step of organization setup.

Permissions are stored per team in `team_permissions`. Granting or removing one is `PUT` or
`DELETE /api/subteams/:id/permissions/:permission`, and needs **Admin** plus the permission itself. Each
change is audited (`subteam.permissions_updated`). `GET /api/subteams` lists each team's `permissions`, and
`GET /api/me` returns the caller's own as `permissions`.

### No escalation

- You grant or remove a permission on a team only if you hold **Admin** and that permission.
- You put someone, yourself included, on a team (invite, add officer, officer edit, first team choice) only
  if you hold every permission that team has. Teams the person is already on are not rechecked.
- A group invite's teams are checked again whenever someone adds people, fixes a person or changes when the link
  ends. Removing someone and turning the link off only need **Invite and add officers**.
- Removing a team that is in use moves its people to `reassignTo`, which follows the same rule.
- In the dashboard, every team picker (invite, **add officer**, the officer drawer's Manage tab, a person's
  own profile, and the team to move people to when removing one) disables a team you may not assign and says
  why (for example "Requires permissions you do not hold (Approve purchases)."). Teams the person is already
  on stay selectable.
- Turning a team's `handlesDesign` field on or off needs **Admin** and **Handles design requests**, like any
  grant.

## Permission changes apply at once

The server reads the signed-in user's owner flag, active status, onboarding state, teams and their teams'
permissions from the database on every request; nothing caches them. Privileged writes read them again
inside the write transaction. Service tokens recheck their creator on every call. So a change applies on the
person's very next request.

- **Deactivation** ends all of the person's sessions (and revokes their service tokens): the next request
  answers 401 and the tab goes to sign-in.
- **Former officers.** Making someone a former officer, by hand or by taking their last team away, does the same
  and also removes their teams. Only **Make officer again** on the Officers page brings them back, with at least
  one team ([rules](api.md#former-officers)). The former officer mark on a member gives and takes no access.
- **Owner, team and team-permission changes** keep the person signed in. Their open tab follows on its next
  API request, any 403, or when the tab regains focus: every signed-in response carries `X-Perm-Version`, a
  hash of the owner flag, the person's teams and every team's permissions, and when it no longer matches,
  the client refetches `/api/me`, updates the navigation and user chip, remounts the page for the new
  permissions (a tab they may no longer open falls back to an allowed one) and shows "Your permissions
  changed". A refused action says so in the same words. With unsaved edits, the page re-renders instead of
  remounting and offers a reload, so no draft is lost.
- **Service tokens** act as their creator. A token works only while its creator is active and holds **Audit
  log and tokens**, plus the permission its scope needs (`agent:jobs`: **Approve purchases**;
  `ingest:buildspace` and `bot:launchpad-roles`: **Manage Launchpad**; `bot:settings`: **Manage connections**; `dobby:write` and `dobby:requests`: **Admin**). Losing one makes
  the token answer 401 or 403; deactivation revokes it. [Dobby](integrations.md#dobby)'s token names an officer
  in each request, and gets only what that officer may do too.
- **MCP agents** ([MCP agents](mcp.md)) act as the officer who connected them. Each tool requires the same
  permission as its route, read again on every call, so these rules apply to them unchanged; deactivation
  also disconnects every agent the person connected.

## Launchpad portal accounts (builders and mentors)

Builders and mentors sign in to `/launchpad` with Discord, but they are **not users**: their accounts live
in `buildspace_launchpad_accounts`, with their own session table and cookie. A portal session gets 401 on
every officer endpoint, and an officer session gets 401 on the portal's. They never see Finance data,
officer-only entries, member records or contact notes. One Discord account can hold an officer account and
one portal account; it cannot be a builder and a mentor at once. Invites and what each may see are in
[Launchpad cohorts](launchpad-cohorts.md).

## Sign-in emails

Someone with **Edit officers** sets or changes another person's school email, personal email, or "Use
personal email for sign-in"; an owner's needs an owner. Everyone may change their own school or personal
email in their profile, except the one that decides their sign-in address (with no sign-in address yet, the
school email stays locked). Only owners change their own sign-in address, and while the server enforces
Cloudflare verification only to the address they are signed in with. The rules are in [Sign-in
emails](api.md#sign-in-emails).

## Where it is in the dashboard

**Officers** has the Directory, for all officers, and Invites, which needs **Invite and add officers**. The
rest is in **Settings**, under Admin:

| Panel | Needs |
| --- | --- |
| Accounts | **Edit officers** or **Deactivate accounts** (or **Invite and add officers**, for **Add officer**) |
| Service tokens, Bots, Audit log | **Audit log and tokens** |
| Sign-in list | **Approve sign-in changes**; taking over and releasing emails stays with owners |

A person's drawer has a **What this person can do** section: each permission they hold with the teams that
grant it, "No team permissions" when none, or "Owner: every permission".
