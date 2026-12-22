# Integrations

## CSV import rules

CSV imports accept UTF-8 (optional BOM), quoted commas/newlines, and CRLF or LF. Header
matching ignores case, spaces, underscores and punctuation. Guest files need `email`;
optional headers are `name` / `full name`, `guest id` / `api id`, `approval status` /
`registration status`, `registered at` / `registration time`, and `checked in at` /
`check-in time`. Reflection files need `email` / `email address` and `timestamp` /
`submitted at`. Timestamps with an offset are preferred. Offset-less ISO dates/times or
`MM/DD/YYYY HH:mm:ss [AM|PM]` are interpreted in the club default time zone (`club_settings.club_timezone`), falling
back to America/Los_Angeles when unset; nonexistent spring
DST times are rejected and ambiguous autumn times choose the earlier instant.

Emails are trimmed/lowercased; duplicate event/email rows upsert. Blank/missing CSV fields and omitted JSON fields preserve existing values, including
check-ins; explicit JSON null clears a nullable guest field.
Pending approval, invited, waitlisted, declined and cancelled guests do not count as
registrations unless they checked in. Reflection rates count distinct respondents
matched to checked-in guests. Bad rows are reported by physical source row and skipped;
`dryRun=true` previews the merged metrics without writes, including for a new event.
Files are limited to 5 MB and 5,000 rows; JSON ingest is limited to 5,000 guests by contract.
A file that is not valid UTF-8 (Excel's plain *CSV*, or *Unicode Text*) is refused, since its
accented names would be stored wrong: save it as *CSV UTF-8 (Comma delimited)*. A file with no
row to import, or that is not a CSV at all, is refused and saves nothing.

### Who each guest is

Every guest row belongs to a member or an **attendee** (a non-member with their own event
history). CSV import, `/api/ingest/luma` and Luma Plus share one matcher
(`server/internal/store/people.go`):

1. The email is one member's in D1, or an address an officer confirmed (`member_emails`): the
   row is the member's. When several members list an address, a UW email beats a CS one and a
   CS one a personal one; two equal claims make it nobody's, and the guest stays an attendee
   until the member records are corrected or an officer confirms the address. The view
   `member_email` is the one place this rule lives. D1 wins over a confirmed address, which
   says nothing while its member is not in D1.
2. No email match, but the full name is exactly one member's (case, accents and punctuation
   ignored): the guest counts as an attendee and the pair waits in **Members** → **Needs
   review**. *It's them* records the address and moves the history, so it needs the **Edit
   officers** permission, like adding an email to a member; *Not them* is open to every officer
   and is never asked again. A question closes by itself when the guest's name changes or a
   second member has the same name.
3. Anyone else is an attendee.

When an attendee's email becomes a member's (member sync, a member edit, or *It's them*),
their rows move to the member and the attendee is deleted in the same transaction, with an
`attendee.merged` audit entry. When an address kept under one member becomes another's (a
corrected record, or a person who registered again under a new id), its visits move too
(`attendance.moved`), and a confirmed address that D1 contradicts is dropped
(`member_email.removed`). Both run after every member sync and edit. An address that becomes
nobody's leaves its visits where they are: a member who drops an old address keeps their
history. So taking a mistyped address out of a record does not give its events back, and the
edit's answer says how many stay (`eventsKept`), and which new address another member's record
has too (`emailsShared`).

When a guest changes their address on Luma (the same guest ID under another email), a member's
visit stays with them, also when no member has the new address. Only when it is another
member's does the visit move, with an `attendance.moved` entry. When one guest list
shows that an address went from one guest to another, each keeps their own check-in. In any other
case an address that comes with another guest ID is treated as the same person, and the check-in
stays: a second Luma event for the same evening gives everyone a new ID. Guests stored before
1.0.0 were sorted once, by the newest address only: one who had already changed from a member's
address to nobody's became an attendee, and an officer is asked when the name is that member's. Nobody is asked when it
differs ("Annie" for Ann Lee): add the address to the member's record, and the visit moves.

Two registrations of one person at one event become one row with the earliest registration, any
check-in, and a status that counts as registered if either does. Each registration, and any
address the guest replaced on Luma, is kept in `event_guest_addresses`, so the row can be split
again and survey answers match any address the guest used. An attendee whose last event is
deleted goes with it. The view `person_events` has one row per person
and event: registered, attended, hosted (dashboard host officers and, on Plus, Luma's hosts).

`dryRun=true` sorts guests into members, name matches, attendees (new or known) and already
imported. The same file uploaded to an event twice changes nothing and says who imported it
and when; "the same file" includes what it was imported as and the club zone, so a file can be
imported again after the zone is corrected. A CSV, guests or survey, that would create an event
with the title and club-zone day of ones already here (cancelled events aside), without a shared
Luma ID, is **held**: nothing is imported until an officer picks which event it is, *Different
event*, or *Discard file*. The answer settles every file waiting for that Luma event. The ingest
API is never held: the event it makes is listed under **Needs review** with the ones it
resembles, until an officer says it is different or one of them is deleted or cancelled.

When no title matches but another event that day has at least half of the file's people (by
email), the preview only says so (`similarEvent`) and offers *Import into that event*. Sending
its `eventId` together with a `lumaEventId` nobody knows yet is remembered, like answering *same
event*: later imports of that Luma event go there too, and files waiting for an answer about it
are imported with it (`waiting` says how many, and their new guests). The preview then says where the file goes and since when (`event`,
`chosen`) and offers *Different event* (`POST /api/people/holds/:id` with `forget` and
`chosen.id`), which takes the choice back; what was imported stays. It is refused (409) while the event is linked
to that Luma event, by Luma Plus or by a pasted page, because imports would go there anyway. The
answer says what to do first: for a pasted page, open the event's handoff kit and choose *Unlink*
(choosing No Luma keeps the link); for Luma Plus, choose No Luma. On Luma Plus a published event
with only a pasted link needs No Luma first: *Unlink* alone publishes a new Luma event, so the kit
asks before it does. An event with a pasted link has
*Open handoff kit* in its menu on every plan. The ingest API only adds
guests to an event found this way: it does not change its name, time or place. A `checkedInAt`
of null from such a Luma event does not clear a check-in. From the event's own it does, also one
that only the other Luma event had: leave the field out unless the check-in was taken back.

Two Luma events imported into one add up. A guest whom one of them has checked in has come, and a
guest whom one approved stays registered when the other has them on the waitlist or declined,
until the one that approved them says otherwise. One guest ID is stored per address, which leaves
a limit: if both approved someone and the one imported last declines, they stop counting until the
other is imported again.

Other limits, for the registration count and who has a visit:

- A guest who cancels and registers again on the same Luma event gets a new guest ID, which reads
  as a second listing. If that registration is waitlisted or declined, they go on counting as
  registered. Check-ins are not affected.
- When one guest takes over another's address and Luma reports it one change at a time (webhooks,
  not a full check or a CSV), a visit can go to an attendee, or leave a member without an
  `attendance.moved` entry, and a check-in can be wrong. The visit itself is kept. A waitlisted
  guest can be missing until the next full check.
- An address twice in one CSV is one guest, with the last row's name and status. A check-in on
  either row counts.

An event keeps one Luma ID, its own or the one Luma Plus links. A guest whose name two members
have is listed in `sharedNames`: nobody is asked, and they stay an attendee.

#### What an Undo merge needs

The member's profile page (`/members/<id>`, About) lists the guests merged into them, with **Undo**
for people with Edit officers (`POST /api/people/merges/:id/undo`, `UndoMerge` in `store/person_profile.go`).
There is no time limit: an entry can be undone until Delete blanks it. The other way attendance changes
hands, `attendance.moved`, has no button. Each audit entry holds all that
taking it back needs. `rows` is the same in both, one per event: `eventId`, `guestRow` (the row
the visit went into), `was` (the row it came from as it was, with every registration) and `kept`
(the receiving member's own row as it was, when the two were combined).

**`attendee.merged`**: an attendee became a member. `entity_id` is the attendee's id; `before` has
their `email`, `name`, `firstSeenAt` and `createdAt`; `after` has `memberId`, `via`, `reviewId`
(when an answer caused it) and `rows`.

- `via: "alias"`: an officer said *It's them*. Offer Undo.
- `via: "email"`: the member's record had the address. Offer Undo only once `member_email` no
  longer gives it to that member, so after the record is corrected. Until then the next sync
  would merge it again.

To undo one, in one transaction:

1. Insert the attendee again with the same id, or use the attendee who has that email by now. If
   the address is another member's by now, the visits are theirs: skip this step and give the
   registrations to that member.
2. For each of `rows`, find the registration of that address at that event in the member's row:
   `event_guests.email`, or `event_guest_addresses` for a combined row. Skip events where the
   member no longer has it. If it is the whole row, set `attendee_id`, `member_id` null and
   `match` `none`. If not, take it out into a row of its own and work the member's row out again
   from the rest, as `giveToMember` does. Splitting what is stored now keeps check-ins that
   arrived since; `was` and `kept` are the values to compare with or fall back to. Events after
   the merge under the same address, not in `rows`, move the same way.
3. Delete the address from `member_emails`, or give it back to the holder in the `before` of the
   `match_review.confirmed` entry.
4. Set the review (`reviewId`, if there is one) to `rejected`, or the next sync asks again.
5. Set `luma_guests.member_id` to null for the address.
6. Audit it: `attendee.unmerged`, with ids only, because Delete can't blank this entry. Visits that
   went to another member (step 1) also get an `attendance.moved` entry with the cause `merge_undone`.

The pair's `rejected` answer also holds for Delete: the guest stays, with name, email, check-ins and
survey answers, although the log still has the address under the member. Only an address that is on
the member's record now is theirs all the same (`PlanErase` in `store/member_erase.go`).

When it can't be undone, the page says why: the address is on the member's record, the member was
removed, or none of their events is under the address any more.

**`attendance.moved`**: visits went from one member to another. `entity_id` and `before.memberId`
are the member who had them; `after` has `memberId` (who has them now), `emails` (the addresses
the visits are under), `rows` and `cause`:

- `member_record`: an address of one member was another's in D1, for example because a signup or
  an officer mistyped it.
- `merge_undone`: an Undo of *It's them* found that the address is this member's by now.
- `luma`: the guest changed their address on Luma to the other member's. `was` has the address
  they had before.

Offer Undo only while `member_email` gives none of `emails` to `after.memberId`, for the same
reason as above. In one transaction:

1. For each of `emails`, find its registrations in the rows of `after.memberId`, at the events in
   `rows` and at later ones, and give them back to `before.memberId`, splitting and combining
   rows as `giveToMember` does. Going by address, not by `guestRow`, makes the order of several
   undos irrelevant and survives a row that was joined to another since. With `cause: "luma"`,
   and `kept` already holding the address, the two registrations were folded into one: put back
   the values in `was` and `kept`.
2. If the same change also took a confirmed address away, there is a `member_email.removed`
   entry for the same actor and time (`entity_id` is the earlier holder; `before` has `email`,
   `memberId`, `confirmedBy` and `confirmedAt`). Insert that row into `member_emails` again, or
   the next visit under the address starts a new attendee.
3. Set `luma_guests.member_id` to `before.memberId` for the addresses.
4. Audit it.

Permanently deleting a member blanks every one of these entries that names them, their address or
their ID, with the `match_review.*` ones. An `attendance.moved` entry is about two members, so the
other one loses that Undo too.

#### Members deleted for good

What Delete erases and leaves is in [api.md](api.md#removing-and-deleting-members). What can
arrive about them afterwards:

- The dashboard keeps the Luma guest IDs of their visits (`erased_guests`, the ID and nothing
  else), and for each event they hosted the host's ID (`erased_hosts`). A CSV import, an ingest, a
  webhook or a Plus check that has such a guest doesn't save their name and email. An import
  counts them in `people.erased`; on the Plus guest list they keep a row with a random address, so
  Luma's counts still add up. Their attendance row keeps the status and check-in it had when they
  were deleted, so a check-in at an event after that isn't counted.
- **No email and no hash of one is kept**, so anything without a known guest ID adds them again
  as an attendee: an old guest list without Luma's `guest id` column, a second Luma listing of the
  same event (it gives everyone new IDs), a survey with their email, and a new registration.

The club zone applies to both Luma guests and reflection CSV timestamps. Explicit
offsets and Z retain their instant. `/api/ingest/luma` accepts JSON with explicit
offsets only; naive timestamps are rejected. Fiscal and accounting date boundaries
remain Pacific regardless of the club or personal display zone.

## Service tokens and purchasing agents

Officers with **Audit log and tokens** issue service tokens once, store only SHA-256 hashes, and may revoke them.
`ingest:luma` permits `/api/ingest/luma`; `agent:jobs` permits jobs list/claim/complete.
A failed job returns its request to approved, clears its token claim and re-queues
automatically while fewer than three total claims have been attempted. The default
queued-job poll discovers retries. After the third failed attempt the job stays failed
for an approver to resolve manually. Only the current claiming token may complete it. Revoking a token
prevents future use. Deactivating its creator revokes every service token they created in the
same transaction (`token.revoked_with_user` in the audit log). A token acts with its creator's
permissions, read on every call: it answers 401 while the creator is inactive or lacks
**Audit log and tokens**, and 403 while they lack the scope's permission (`agent:jobs` needs
**Approve purchases**, `ingest:buildspace` **Manage Launchpad**). `ingest:luma`, `calendar:read` and
`calendar:write` need nothing more: every officer can add events, guests and meetings.

**Behind Cloudflare Access.** `/api/ingest/*` and `/api/agent/*` sit behind an Access application
with a Service Auth policy ([Cloudflare setup, step 5](deploy/cloudflare.md#5-create-a-service-token-for-bots)).
Every caller sends the Access service token as `CF-Access-Client-Id` and `CF-Access-Client-Secret`,
plus its dashboard service token as `Authorization: Bearer …`. The Discord check-in bot's
adapter (`scripts/buildspace-discord-stub.mjs`) adds them from `CF_ACCESS_CLIENT_ID` /
`CF_ACCESS_CLIENT_SECRET`. The Luma ingest and the purchasing agent live outside this repo and
must add the two headers themselves. A 401 or redirect from Cloudflare (no JSON `error` body)
means Access refused the service token. The dashboard itself never sees or needs the token.

### Agent settlement tolerance

The purchasing agent's `POST /api/agent/jobs/:id/complete`
may post an `actualTotalCents` of up to the larger of the estimate + 10% and the
estimate + $25 (set by `AGENT_SETTLEMENT_TOLERANCE_PERCENT` / `_CENTS`). Above that it
gets a 409 and the job becomes `held`: its claim is cleared, so later complete, failed or
claim calls from the agent return 409 and can never re-queue it (no second purchase).
A `request.held` notification carries the attempted vs approved amount, and
the request page shows a "Held for review" banner (`settlementHold`). An owner other
than the requester settles that amount with `POST /api/requests/:id/transition` (`to: 'fulfilled'`), which
clears the hold; sending it back to `approved` cancels the held job instead. Approvers
share the estimate-plus-tolerance settlement ceiling; only an owner can settle above it.

## Files in a Google Shared Drive

Before connecting, complete the [Drive provider setup](deployment.md#file-storage-the-google-shared-drive-person-only-setup),
including enabling the Drive API, adding the Drive OAuth callback URI and publishing the consent screen.

Receipts and design files live in one Google **Shared Drive** (made by a UW advisor). The
dashboard reaches it as a **member Google account**: an owner or an officer with **Manage connections** connects that account once in **Settings** → **Google accounts** → **Google Drive** (`/settings#drive`), and chooses the folder the dashboard files everything
under (or pins it with `DRIVE_ROOT_FOLDER_ID`). The account needs the drive's **Content
manager** role, so it can add, rename and trash files. Officers need no access to the drive.

**Opening a file never needs a Drive link.** `GET /api/attachments/:id` and
`GET /api/design-files/:id` run the dashboard's own check first (receipts: the requester,
the uploader and holders of **Approve purchases**; design files: officers), then stream the bytes from Drive with
`Content-Disposition: attachment`, `X-Content-Type-Options: nosniff` and
`Cache-Control: private, no-store`. Every API response carries only those
`/api/...` URLs; no `drive.google.com` link is stored for new uploads or sent to the
browser. A refused download never reaches Drive. The bytes are checked against the
receipt rules again on the way out (PDF, PNG, JPEG, HEIC or WebP, up to 10 MB, content
matching its type), so a file changed in Drive is not served.

### Folder tree

```text
<root folder>/                                   DRIVE_ROOT_FOLDER_ID, or chosen in Settings → Google accounts
  Finance/FY<year>/<request id>/<receipt>        receipts and quotes (this PR)
  Events/<YYYY-MM-DD> <event name> [<event id>]/
    Design/<design request id>/<file>            design files of an event's request (this PR)
    event.json, summary.md, cover.<ext>          readable event record (event export)
  Design requests/<design request id>/<file>     design files with no event (this PR)
  Programs/<track>/program.json                  readable program record (event export)
  Backups/monthly/ or Backups/weekly/            encrypted database snapshots (backups;
                                                 Backups/daily/ holds copies from before 0.19.0)
```

An event folder is named by `files.EventFolderName`: the start date in the club timezone
(`undated` for a tentative or undated event), the event name with `/\:*?"<>|` and control
characters replaced and capped at 80 characters, and the event id in brackets. The folder
is found by that trailing `[<event id>]`, so when an event is renamed or rescheduled its
folder is renamed in place and keeps its contents. A folder already named with the event's date in
Pacific time, as older versions did for every club, keeps that name. Files uploaded before this layout stay
where they are; only new uploads use it.

### How the client behaves

The Go client (`server/internal/files`) uses Drive v3 with the shared-drive flags. List
queries search the shared drive that holds the root folder (`corpora=drive` + `driveId`,
or `corpora=allDrives` when the root is not in a shared drive). When two first uploads
race to create the same folder, both re-list after creating, keep the oldest, and trash
the loser's empty duplicate. Answers of 429, 5xx and 403 `rateLimitExceeded` /
`userRateLimitExceeded` are retried up to five times with jittered exponential backoff
(1 s, 2 s, 4 s, 8 s), honouring `Retry-After` up to 32 s. A 401 fetches a new access token
once. Large files (backups) use resumable uploads in 8 MiB chunks.

### When Drive says no

- **Drive full** (403 `storageQuotaExceeded`, `teamDriveFileLimitExceeded`, ...) or still
  **rate limited** after the retries: the upload is refused with 507 `storage_quota`, nothing
  is recorded, and owners get a Discord alert (at most one an hour per kind, through
  `DISCORD_WEBHOOK_URL`, else the log; one Discord does not take is tried again for five minutes).
- **Running low:** once a day the dashboard sums the shared drive's file sizes (trashed
  files included, since they count until purged) and alerts at 70 % of
  `DRIVE_QUOTA_BYTES` (default 100 GB). **Settings** → **Google accounts** → **Google Drive** shows that figure with its time,
  and measures again only when someone with **Manage connections** presses Refresh or the
  figure is a day old, because
  each measurement lists the whole drive.
- **Access revoked or expired** (Google answers `invalid_grant`): the account is marked
  disconnected, owners are alerted once, and uploads and downloads answer 503 until someone with
  **Manage connections** reconnects. The OAuth consent screen must be **in Production**: in Testing mode
  Google expires refresh tokens after 7 days.
- **Not connected:** uploads answer 503 `not_configured`. Development uses local disk.

Uploads happen before the attachment row is written; when that write fails, the uploaded
file is trashed again. There is no virus scan or content classification.

Setup and verification for every Google connection: [Google setup](deploy/google.md).
Register all three callbacks on the shared OAuth client, including Drive; connecting calendars
does not connect Drive or enable its backups.

### The connected account's tokens

The connect flow (`/api/settings/drive/connect` → Google → `/auth/drive-google/callback`)
uses the `GOOGLE_OAUTH_CLIENT_ID` client with state and PKCE, asks for
`openid email https://www.googleapis.com/auth/drive` (Drive only, never the calendar
scopes), and refuses a grant without the Drive scope. The full `drive` scope is needed
because `drive.file` cannot see a shared drive somebody else made. The refresh and access
tokens are sealed with the token sealing key (see
[Token sealing key](configuration.md#token-sealing-key)), like the org calendar's, in
`drive_google_account`; they never appear in a response, log or audit row. Disconnecting
revokes the grant at Google. Google then ends every grant that account gave this OAuth client, so
it isn't asked while the club calendar uses the same account, or when that can't be read: the panel
says the access stays. A sign-in without the Drive scope follows the same rule, for the connected
Drive account too, and so does the old account when another one replaces it. When Google doesn't confirm, the panel says to remove the access at
myaccount.google.com/connections. Audit actions: `drive.google_connected`, `drive.root_set`,
`drive.google_disconnected`, `drive.google_revoke_failed`.

### Alternative: a service account

Without a connected account, a service-account key works too: set
`GOOGLE_SERVICE_ACCOUNT_JSON_FILE` (a path; a direct `GOOGLE_SERVICE_ACCOUNT_JSON` value
stops startup) and `DRIVE_ROOT_FOLDER_ID`, and make the service account a Content manager
of the shared drive **only**. It uses RS256 JWT exchange
([service-account protocol](https://developers.google.com/identity/protocols/oauth2/service-account))
with the same `drive` scope, so the key reaches everything shared with it: keep it in the
secret mount, never in the repo, CI or chat, and rotate it if it leaks. A connected
account wins over the service account.

## Keys an owner can replace in the dashboard

The Discord bot token, the notification webhook, the Google OAuth client and the Google
service account (with its Drive root folder ID) can be pasted in **Settings** → **Connections** by
an owner. A saved value is a secret file on the host, wins over the host's own value, takes
effect without a restart and is never shown again. Each has a test; see
[Keys saved in the dashboard](configuration.md#keys-saved-in-the-dashboard) for storage,
precedence and how to enable it on an older install. Discord sign-in, Cloudflare, SMTP and
backup keys are host-only. Notion has no key: only a stub exists.

## Purchase notifications

`DISCORD_WEBHOOK_URL` enables bounded, best-effort embeds; unset webhooks log events.
Delivery failure does not undo the committed purchase. Live Google/Discord credentials
are not needed for the local test suite; production delivery must be checked with the
organization's actual credentials.

## Discord sign-in and officer invitations

Discord OAuth uses PKCE and `${APP_URL}/auth/callback`. Ordinary login only permits existing active allowlisted users; it never creates a user or grants a permission or ownership. Officer invitation acceptance is a separate flow that creates an officer account. Officers with **Invite and add officers** can issue invitations and send their links via bot DM using `DISCORD_BOT_TOKEN`; a failed DM is surfaced so delivery can be retried. A webhook is only for purchase notifications, not invitation delivery.

## Cloudflare Analytics and membership D1

The Traffic & security widget needs **Zone → Analytics → Read** on the configured
zone. Requests, cache and bandwidth remain available when security analytics are
unavailable. Security events appear only on plans whose zone settings enable a
supported whole-period dataset (`firewallEventsAdaptiveGroups`); by-time groups
are not used because limited slices can undercount. Confirmed dataset unavailability
shows the plan explanation. Settings/security errors (including `authz`, rate limits,
server errors and network failures) save fresh traffic without security counts and
show a neutral "Security events unavailable right now" message. They are logged separately
and do not fail the traffic sync.

`CLOUDFLARE_API_TOKEN` and `CLOUDFLARE_ACCOUNT_ID` connect GraphQL analytics; `CLOUDFLARE_ZONE_ID` scopes zone analytics. Adding `D1_DATABASE_ID` enables the membership integration. Members are mirrored into local SQLite for reads; edits and synchronization use the D1 integration. The UI displays disconnected, loading, partial/error and connected widget states. Configure the token for the intended account, D1 database and analytics resources; credentials stay on the server. See `server/internal/cloudflare/`, `server/internal/cfsync/`, and [API](api.md).

## Luma

**Settings** → **Luma** (Manage connections) sets the club's plan. There is one CSEED Luma
calendar. Every event can still choose **No Luma** in its editor; the link it had is kept, and its
guest list and the decisions on guests are closed until Luma is back on. All Luma code is in
`server/internal/lumasync` and `web/src/ui/views/events/luma/`; Luma state is kept in its own
`luma_*` tables, so switching the plan or turning Luma off leaves events as they are.
Until an owner chooses a plan, the club is on Luma Free ("no plan has been chosen yet"; **Save
plan** records it). A chosen No Luma is kept. Luma Plus without an API key runs as Luma Free
("Luma Plus isn't connected yet") until a key is saved; then Plus starts with no further step.

- **No Luma.** No Luma UI or status. CSV import and the ingest bot work as before.
- **Luma Free.** Officers make the event on lu.ma with the handoff kit and paste its link; a
  new event needs the link unless it is No Luma. The dashboard reads registered, capacity,
  registration state (open, waitlist, sold out, closed), approval and phase from the public
  page's server-rendered data. This is unofficial: when the page cannot be read the event
  shows "Luma status unavailable" with the last good values and when they were checked.
  Reads are one at a time, at least 5 seconds apart, with a plain User-Agent: every 30
  minutes until the event ends, then daily for 30 days. **Refresh** reads now (once a
  minute). A cancelled event is no longer read on a schedule, until it is reopened. Changing or removing
  the link clears the figures of the old page. CSV import stays the
  source of attendance.
- **Luma Plus.** An owner pastes the API key in Settings; it is saved as the managed secret file
  `luma-api-key` (never shown again, never logged, not in backups); **Test** calls
  `GET /v1/api-keys/get-self`. Publishing an event creates the Luma event (name, time and
  zone, location, Markdown description, cover); later edits update it. A draft, cancelled or
  undated event is never published, also when an earlier try still waits to be repeated. An event
  cancelled here that is on Luma gets no more changes and stays up there; its page here says to
  cancel it in Luma too. Clearing the capacity here takes the limit off on Luma; a limit the event
  has not had here since its link last changed stays. Luma's API cannot remove a place, so one cleared
  here stays on Luma and is not copied back. A name or description from Luma over the dashboard's
  limits (200 and 5,000 characters) is saved cut, and a cut description is not sent back to Luma
  while it stands. **Register webhook**
  makes Luma post `event.updated`, `event.canceled`, `guest.registered` and `guest.updated` to
  `POST /api/hooks/luma`, signed with a secret saved as `luma-webhook-secret`; deliveries are
  verified, deduplicated by `Webhook-Id` and by signed time and content (remembered for 7 days),
  and older than 5 minutes refused; off Plus (or without a key) they change nothing. An update made on
  Luma applies unless the dashboard's edit is newer or still waits to be sent. A cancellation on
  Luma goes by its time alone: it applies unless an edit here is newer. Every case is in the
  event's history. The event page lists the guests with approve and decline; guests are
  matched to members by email and copied into the event's attendance. A check-in taken back on
  Luma is taken back there too, unless a CSV has given it another time since. Switching from Free to
  Plus adopts upcoming published events that already link to Luma, by their Luma id, without
  changing them; an edit saved while an event waits for that is sent after it. A link Luma cannot
  resolve is shown as an error on the event until an officer fixes it in the handoff kit; a new Luma event is made only for an event with no link. A
  failed send is tried again every 10 minutes, unless Luma refused the change for good (the
  event is gone there, or Luma refused its details): it then waits for the next save, a new key or a change on Luma. The new
  event's id is saved as soon as Luma answers, and later tries go to that Luma event. When the id
  is never saved (Luma's answer does not arrive, or the write fails), the next try makes another
  one: check the Luma calendar.
- **Alerts.** Half full, sold out and waitlist opened post to the dashboard Discord channel,
  once per event each, never for a cancelled event; each has its own switch in **Settings** →
  **Discord messages**.
- **Cloudflare Access.** `/api/hooks/luma` must bypass Access, like
  `/api/hooks/google-calendar` ([Cloudflare](deploy/cloudflare.md)).
- **Checking against Luma.** `dashboard luma-check --live [-event evt-…] [-page https://lu.ma/…]`
  reads the key, an event and a public page without changing anything. The tests use a mock
  built from Luma's OpenAPI spec (`internal/lumasync/lumamock`).

## Luma handoff kit and Notion

On Luma Free and No Luma, event planning generates a handoff kit for creating the Luma listing; CSV import then reconciles registrations/check-ins and survey reflections. The Notion adapter currently returns an explicit placeholder link and placeholder status; see [Notion integration](notion-integration.md). No live Notion credentials are consumed.

## Calendar invitations

Club meetings, Weekly Programs and Events reach officers as Google Calendar invitations from
the org account ([org calendar](org-calendar.md), [Google setup](deploy/google.md)). There is
nothing for officers to connect: invitations go to their account email, or to the address
they set in **Settings → Calendar** (`PUT /api/me/calendar`). They answer in their own
calendar app, and the Calendar page shows who's going. Inside Google the dashboard reads
those answers through push notifications ([live updates](org-calendar.md#live-updates-from-google)),
which need the Cloudflare Access bypass for `/api/hooks/google-calendar` and `/robots.txt`
([Cloudflare](deploy/cloudflare.md)).

The personal Google Calendar sync and `.ics` email delivery were retired in 0.21; see
[Retired personal sync](org-calendar.md#retired-personal-sync). SMTP (`SMTP_HOST`,
`SMTP_PORT` (587), `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM`) is still used for Launchpad
invitations.
