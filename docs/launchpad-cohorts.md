# Buildspace + Launchpad

The register of cohorts, projects, builders and mentors at `/buildspace-launchpad`, and the separate portal
at `/launchpad` where builders and mentors sign in. API paths below without a prefix are under
`/api/buildspace-launchpad`; [the API guide](api.md) lists every endpoint.

## Who may do what

| Action | Needs |
| --- | --- |
| Read the register; add and edit projects, their notes and builders; archive and restore them; add and resolve entries | any officer |
| Cohorts, invites, portal accounts, mentor settings, auto-assign, and deleting a project or builder | **Manage Launchpad** |
| The check-in schedule | **Organization settings** |

Every change is audited as `buildspace_launchpad.*`. Older audit rows use `buildspace.*` actions and
`buildspace_*` entities, so a search over the whole history needs both prefixes.

## The register

- It shows one cohort at a time, the newest active one by default. `cohort=<id>` picks another and
  `archived=1` adds archived rows. Its activity is paged by `activityCursor`.
- A builder belongs to one project, and its cohort. A project has one track (Software, Hardware, Creative or
  Extended Virtual Reality), up to 10 http(s) links and 0–2 mentors; one without a mentor is flagged. Mentors
  are [External Contacts](api.md#external-contacts) of type mentor or both. Being assigned gives them no officer access.
- Officers keep [notes](api.md#notes) on a project, on its Overview tab. Builders and mentors never see them.
- A project never changes cohort. A builder can't move to another cohort, nor to another project once they
  have activity (409).
- `PUT /projects/:id` and `PUT /people/:id` create or replace the whole form, and the last write wins. A new
  project without `cohortId` joins the newest active cohort. A person save that omits `designation`,
  `pronouns`, `bio` or `email` keeps them.
- A builder's Discord user ID is unique. A record in an archived cohort gives its ID up to the new record; one
  in an active cohort is a 409.

## Start a cohort

1. **New cohort** at the top of the page.
2. For each mentor, a contact in **External Contacts** with type **Mentor** or **Speaker and mentor**.
3. [Behind Cloudflare Access](#portal-accounts-and-invites), every builder's and mentor's email in the Launchpad group.
4. **Invites** tab: **Invite builders**. **Mentors** tab: **Invite** beside each mentor.
5. When builders have made their projects: **Auto-assign mentors**, on the Projects or Mentors tab.

To archive a project, open its menu and choose **Archive project**.

## Activity

Entries are weekly check-ins, mentor notes, requests, purchase needs and absences, on a project or on one of
its builders. A weekly entry needs a builder, and a mentor note needs a mentor assigned to the project.

- Entries are append-only. The one change is resolving an open request or purchase need that is not linked to
  Finance.
- Requests and purchase needs are `open` or `resolved`; the other kinds are `on-track`, `needs-help` or
  `resolved`.
- A linked purchase shows its live title and status to officers. Finance owns that status. A portal shows the
  entry as open until Finance finishes or denies the purchase, then as resolved, and never shows the purchase.

| Author | Default visibility | Choices |
| --- | --- | --- |
| Builder (portal) | `team` | `team` |
| Mentor (portal) | `mentors` | `team`, `mentors` |
| Officer | `officers` | `team`, `mentors`, `officers` |
| Discord bot | `team` | `team` |

Builders read `team` entries on their own project. Mentors read `team` and `mentors` entries on projects they
are assigned to. Officers read everything.

## Check-in weeks

**Check-in schedule** sets a due weekday and an optional due time (none means the end of the day). The default
is Sunday, end of day. Dates and the due moment use the club time zone; a due time that daylight saving skips
moves forward, and a repeated one means its first occurrence.

- A week is the dates up to and including its due date. A dated weekly entry counts for the week that
  holds its date, so one dated on the due day is in time whatever the due time.
- "Awaiting this week" lists builders who have joined and have no weekly entry between the start of the week
  and today. After the due moment it reads "Past due" until the next week. An absence doesn't clear it. It is
  a follow-up signal: no reminder is sent.
- A new schedule starts the day after the current due date, so it never moves the current deadline or a past
  week. Its first week lasts 7–13 days. Example: on Tuesday Nov 3, changing Sunday to Wednesday keeps
  Nov 2–8, then gives Nov 9–18, then Thursday–Wednesday weeks.
- Saving again before then replaces the pending change; choosing the current rule cancels it.

## Lifecycle rules

- **Archiving a cohort** makes it read-only: officer writes are 409, the bot's check-ins are 400, and its
  builders can read their portal but not write. Its builders leave the weekly due items and the awaiting
  counts. It can be restored. It can be deleted only when it has no projects, people or accounts.
- **Archiving a project** also archives its builders and ends their portal sessions. Restoring it brings back
  exactly those builders. An archived project leaves mentor load, auto-assign, mentor portals and calendars.
- **Archiving a builder** ends their portal sessions and pauses sign-in (403 `archived` for everything but
  sign-out). The account's status stays, so restoring brings access back. A builder whose project is archived
  can't be restored alone (409).
- **Deleting a project** needs no builders, archived ones included, and no activity. **Deleting a builder**
  needs no activity, and also deletes their portal account.
- Writes to anything archived are 409, except restoring, deleting an archived project or builder of an active
  cohort, and disabling, enabling or revoking an account: access can still be ended in an archived cohort.

## Portal accounts and invites

Portal accounts are not dashboard users. They have their own tables and their own cookie (`cseed_launchpad`),
which officer endpoints never read, so a portal session can't reach officer data. One person may hold both
sessions. A Discord account has one portal account: a builder's or a mentor's.

> **Behind Cloudflare Access, add the email to the Launchpad group before you send the invite**: Zero Trust →
> **Access controls** → **Policies** → **Rule groups** → `Launchpad` → **Emails** → **Save**. Otherwise the
> invite link stops at the Access sign-in and no PIN arrives. See
> [Cloudflare setup, step 2](deploy/cloudflare.md#2-turn-on-one-time-pin-and-create-the-groups).

1. An officer invites 1–200 builders to a cohort, or a mentor from the roster. The invite holds a random token
   that works once and for 14 days. Only its hash is stored.
2. It goes out through the SMTP mailer. The link is returned for copying when `method` is `link` or `both`, or
   when there is no mailer. It can't be shown again: **Resend** makes a new one, which ends the old, and
   returns its link. An agent's invites go by email only, are refused without a mailer (409), and never
   return a link.
3. In a builder invite, duplicates and accounts that are active or disabled are skipped with a reason. A mentor
   invite uses the contact's email unless another is given, and is 409 when the account is active or disabled.
   Inviting a pending account again issues a new token.
4. The recipient opens `/launchpad/join` and continues with Discord. That binds their Discord ID to the
   account and starts a session. A Discord ID bound to another account is refused, except when that account is
   a builder's in an archived cohort and this is a builder invite: the old account is detached and disabled
   for good, and keeps its history. An officer's Discord ID is fine.
5. A failed join returns `invalid`, `expired`, `used`, `disabled` (or an archived cohort), `discord_taken` or
   `failed`. A failed sign-in at `/launchpad/login` returns `not_found`, `disabled`, `archived` or `failed`.
   The officers' `/login` also opens the portal for someone who has only a portal account.

Resending and revoking work on pending invites only; revoking deletes the account. Disabling and enabling both
end its sessions. An account that never accepted becomes a pending invite when enabled; one that was detached,
or whose builder moved to a newer cohort, can't be enabled (409). A session ends 30 days after sign-in.

## The portal

- **Onboarding** asks a builder for their profile and a project, new or joined, and saves it in one
  transaction. The builder record gets the account's email and Discord ID, so the bot works at once, and is
  linked to a member when exactly one has that UW email.
- If an officer already added a builder with that Discord ID to the same cohort, and the record has no
  account, onboarding links to it. It answers 409 when that record has updates on a different project, and
  for any other match outside an archived cohort.
- **A builder** sees their cohort, project, team, mentors and `team` entries. They edit their own profile and
  project (not its mentors), and add check-ins, absences and requests for themselves.
- **A mentor** sees their assigned projects that aren't archived, and adds mentor notes there. Mentors never
  see Finance data, officer-only entries, member records, contact notes or other mentors' emails.
- Every query is limited on the server to the session's own account. IDs in a request are checked against it.

## Mentor roster and auto-assign

Each mentor has an **Available** switch and an optional cap of 1–50 projects. Without settings a mentor is
available and has no cap. Load counts unarchived projects in active cohorts.

**Auto-assign** gives one mentor to each project of the cohort that has none and isn't archived or Shipped. In
random order, each goes to the available mentor below their cap with the lowest load; a tie goes to one whose
topics name the track, then at random. Projects beyond the capacity stay unassigned. The preview flags mentors
without a portal account, which isn't required. **Apply** sends the exact pairs, at most 500, and the server
checks each again: all are assigned, or none (409 when one is stale). A second mentor is always chosen by hand.

## Discord bot handoff

The bot is not part of this repository. `scripts/buildspace-discord-stub.mjs` is the adapter it can use.

1. Save each builder's Discord **user ID**, not their display name.
2. An officer with **both** **Audit log and tokens** and **Manage Launchpad** creates an expiring service token
   with only `ingest:buildspace` (Settings → Service tokens). The bot gets it as `BUILDSPACE_INGEST_TOKEN`,
   with the dashboard's HTTPS origin as `DASHBOARD_URL`. The token can write for any registered builder, so
   keep it out of client code. Revoking it stops the bot at once.
3. Behind Cloudflare Access, also set `CF_ACCESS_CLIENT_ID` and `CF_ACCESS_CLIENT_SECRET`
   ([Cloudflare setup, step 5](deploy/cloudflare.md#5-create-a-service-token-for-bots)). Without them the
   adapter throws "Check-in stopped at Cloudflare Access".
4. Take the author and message ID from Discord's own event, never from typed text, and the date in the club
   time zone. Send this to `POST /api/ingest/buildspace-launchpad`:

```json
{
  "discordId": "123456789012345678",
  "externalId": "discord-message-unique-id",
  "kind": "weekly",
  "date": "2026-11-03",
  "body": "Tested our prototype with three students. Next: simplify onboarding.",
  "status": "on-track"
}
```

The server finds the builder and project from `discordId`; an unknown one is 400. Only `weekly` is accepted.
The answer's `week` says which week it counted for. An identical retry succeeds without a second entry; the
same `externalId` with other content is 409, so an edited message can't rewrite history. Retry network errors
and 5xx with backoff, and show 400, 401, 403 and 409 to the operator. Scheduling and saved retries are the
bot's job.

## Discord roles

`GET /api/bot/launchpad-roles` tells the Discord bot who gets the builder and mentor roles. It needs a service
token with `bot:launchpad-roles`, created by an officer with **both** **Audit log and tokens** and **Manage
Launchpad**; give the bot a token of its own with only this scope. Behind Cloudflare Access the path must first be
[added to the services application](deploy/cloudflare.md#5-create-a-service-token-for-bots).

```json
{"roles": [{"discordId": "123456789012345678", "kind": "builder"}]}
```

- It lists accounts that are **active** and linked to Discord. Builders must be in an active cohort, and archived
  builders and projects are left out. Mentors are listed whether or not they have a project.
- There are no names, emails, internal IDs or cohorts in it, and reading it changes nothing.
- The list can be empty. The bot decides what a missing person means; an error is never an empty list.

## Home calendar sources

- `buildspace-weekly`: one item per builder on each due date, **Done** once that week has their entry. It
  leaves out builders who haven't joined yet, projects marked Shipped, and archived projects, builders and
  cohorts.
- `buildspace-mentor`: mentor notes on their date.
- `buildspace-absences`: off unless a request names it in `sources=`.

More than 20 items of one source in a cohort on one day become one summary item.

Titles name the kind, project and builder, never the note or the reason for an absence. Every officer may read
the register, so these items show nothing more. The feed itself is in [Home calendar](calendar-widget.md).

## Sample data

`dashboard seed` adds an active Fall 2026 and an archived Spring 2026 cohort with projects, builders, mentors
and invites. In the dev build `/auth/dev?as=builder` and `/auth/dev?as=mentor` sign in to the portal (add
`user=<account id>` for another active account), and `/launchpad/join?token=demo-launchpad-invite-sky` opens a
pending invite. `web/tests/features/README.md` explains the Gherkin scenarios for the portal.
