# Integrations

What the dashboard exchanges with other services, and the rules for it. The keys and variables are in
[configuration](configuration.md), the endpoints in [api.md](api.md).

## CSV import rules

- Files are UTF-8 (a BOM is fine) with quoted commas and newlines, at most 5 MB and 5,000 rows. Other
  encodings are refused, because accented names would be stored wrong: save as *CSV UTF-8 (Comma delimited)*.
  A file that is not a CSV or has no row to import saves nothing.
- Header names ignore case, spaces, underscores and punctuation. Guest files need `email`, and may have
  `name` / `full name`, `guest id` / `api id`, `approval status` / `registration status`, `registered at` /
  `registration time` and `checked in at` / `check-in time`. Reflection files need `email` / `email address`
  and `timestamp` / `submitted at`.
- A time without an offset (ISO, or `MM/DD/YYYY HH:mm:ss [AM|PM]`) is in the club time zone, Pacific when none
  is set. One that daylight saving skips is refused; a repeated one is the earlier. `/api/ingest/luma` takes
  JSON with offsets only, at most 5,000 guests. Accounting dates stay Pacific.
- One event and email is one row. A blank or missing CSV field, or an omitted JSON field, keeps the saved
  value, check-ins included; an explicit JSON `null` clears it.
- Guests who are pending, invited, waitlisted, declined or cancelled don't count as registered unless they
  checked in. The reflection rate counts distinct respondents among checked-in guests.
- A bad row is skipped and reported by its row in the file. `dryRun=true` previews the result, also for a new
  event, and writes nothing.

### Who each guest is

Every guest is a member or an **attendee** (a non-member with their own event history). CSV import,
`/api/ingest/luma` and Luma Plus share one matcher (`server/internal/store/people.go`):

1. The email is one member's, in D1 or confirmed by an officer (`member_emails`): the row is the member's. When
   several members list an address, a UW email beats a CS one and a CS one a personal one; two equal claims make
   it nobody's, unless an officer confirmed it for one. D1 beats a confirmed address, which counts for nothing
   while its member isn't in D1. The view `member_email` is the one place for this rule.
2. The email matches nobody, but the full name is exactly one member's (case, accents and punctuation
   ignored): the guest stays an attendee and the pair waits in **Members → Needs review**. *It's them* saves
   the address and moves the history; it needs **Edit officers**. Any officer may answer *Not them*, and it is
   not asked again. A question closes by itself when the guest's name changes, the member leaves, or a second
   member has the name. When two members share the name, nobody is asked and the guest is listed in `sharedNames`.
3. Anyone else is an attendee. When the name differs too ("Annie" for Ann Lee), add the address to the
   member's record and the visits move.

A guest whose name isn't the member's stays an attendee when the address is also a removed member's who can still
come back, or when Delete left that guest behind because the address was shared.

What happens when addresses change, checked after every member sync and edit:

- An attendee's email becomes a member's: their visits move to the member and the attendee is deleted
  (`attendee.merged`).
- A member's address becomes another member's: its visits move too (`attendance.moved`), and a confirmed
  address that D1 contradicts is dropped (`member_email.removed`). This leaves a removed member's visits
  alone for the first 30 days ([removing members](api.md#removing-and-deleting-members)).
- An address becomes nobody's: its visits stay. So taking a mistyped address out of a record does not give its
  events back. The edit's answer says how many stay (`eventsKept`) and which new address another member's
  record also has (`emailsShared`).
- A guest changes their address on Luma (same guest ID): a member's visit stays theirs, unless the new address
  is another member's. An address that arrives with another guest ID is taken as the same person, because a
  second Luma event gives everyone new IDs. When one guest list shows that an address went from one guest to
  another, each keeps their own check-in.

Two registrations of one person at one event become one row: the earliest registration, any check-in, and
registered if either is. Each one, and any address replaced on Luma, stays in `event_guest_addresses`, so the
row can be split again. An attendee whose last event is deleted goes with it.

### Which event a file belongs to

- The same file uploaded to an event again changes nothing and says who imported it. It can be imported again
  after the club time zone is corrected.
- A CSV that would create an event with the title and day of an existing one that isn't cancelled, without a
  shared Luma ID, is **held**: nothing is imported until an officer picks the event, *Different event* or
  *Discard file*. The answer settles every file waiting for that Luma event. Until then, a newer guest list or
  survey for it replaces the one waiting.
- The ingest API is never held. The event it makes is listed under **Needs review** with those it resembles, until
  an officer answers *Different event* or one of them is deleted or cancelled.
- When only the people match (half of the file's emails at another event that day), the preview offers *Import
  into that event* (`similarEvent`). The choice is remembered for later imports of that Luma event.
  *Different event* takes it back, and what was imported stays. That is refused (409) while the event is
  linked to the Luma event: *Unlink* a pasted page in the handoff kit first (choosing No Luma keeps the link),
  or choose No Luma on Luma Plus.
- **On Luma Plus, choose No Luma before you unlink** a published event that has only a pasted link. *Unlink*
  alone publishes a new Luma event.
- An ingest into an event found this way adds guests only; it never changes the name, time or place.
- A `checkedInAt` of `null` from the event's own Luma event clears a check-in, even one that another Luma
  event brought; `null` from another Luma event doesn't. Leave the field out unless the check-in was taken back.

Two Luma events imported into one add up: checked in or approved on either counts. Known limits:

- Each address keeps one guest ID. If both events approved someone and the one imported last declines them,
  they stop counting until the other is imported again.
- A guest who cancels and registers again gets a new ID, and goes on counting as registered if that
  registration is waitlisted or declined. Check-ins are right.
- When one guest takes over another's address and Luma reports it one change at a time (webhooks), a visit can
  go to an attendee, move without an audit entry, or show a wrong check-in. A waitlisted guest can be missing
  until the next full check.
- An address twice in one CSV is one guest with the last row's name and status; a check-in on either counts.

#### What an Undo merge needs

A member's profile (`/members/<id>`, About) lists the guests merged into them, with **Undo** for people with
**Edit officers** (`UndoMerge` in `server/internal/store/person_profile.go`). It has no time limit, but
deleting a member for good blanks every entry that names them, and the Undo with it.

Each `attendee.merged` entry holds what taking it back needs: the attendee as they were in `before`, and in
`after` the `memberId`, `via`, `reviewId` and one of `rows` per event (`eventId`, `guestRow`, `was` for the
row as it came, `kept` for the member's own row when the two were combined).

- `via` is `alias` for *It's them* and `email` when the member's record had the address. Either can be undone
  only while the record doesn't have the address, or the next sync would merge it again. The member must be in
  the directory, with an event under the address or the address still confirmed. The page says why when it can't.
- Undo splits what is stored now, so check-ins that arrived since are kept, and events after the merge under
  that address move too. If the address is another member's by now, the visits go to that member.
- It removes the confirmed address, or gives it back to its earlier holder, and sets the review to `rejected`
  so nobody is asked again. Deleting that member for good later leaves this guest, with their name, email and
  check-ins, unless the address is on the member's record.
- The Undo is audited as `attendee.unmerged` with IDs only, because Delete can't blank that entry.

`attendance.moved` (visits went from one member to another) has no button. Its entry has the earlier holder in
`before.memberId`, and `memberId`, `emails`, `rows` and `cause` (`member_record`, `luma` or `merge_undone`) in
`after`. To take one back by hand, once `member_email` gives none of `emails` to the present holder, in one
transaction:

1. Find the registrations of each address in the present holder's rows, at the events in `rows` and later ones,
   and give them to the earlier holder, splitting and combining as `giveToMember` does. With `cause: "luma"`
   and the address already in `kept`, put back the values of `was` and `kept` instead.
2. If a `member_email.removed` entry has the same actor and time, insert that address into `member_emails`
   again, or its next visit starts a new attendee.
3. Set `luma_guests.member_id` to the earlier holder for those addresses, and audit the change.

#### Members deleted for good

What Delete erases and leaves is in [api.md](api.md#removing-and-deleting-members). Afterwards:

- The dashboard keeps only the Luma guest IDs of their visits (`erased_guests`) and their host IDs
  (`erased_hosts`). An import, webhook or Plus check with such an ID doesn't save their name or email; an import
  counts them in `people.erased`, and the Plus guest list keeps a row with a random address. Their attendance
  rows keep the status they had, so a check-in at an event after the deletion isn't counted.
- **No email and no hash of one is kept.** Anything without a known guest ID adds them again as an attendee: a
  guest list without `guest id`, a second Luma listing of the event, a survey with their email, or a new
  registration.

## Luma

**Settings → Luma** (**Manage connections**) sets the plan for the club's one Luma calendar. Until someone
saves a plan, the club is on Luma Free, and **Keep this plan** records that. An event can choose **No Luma** in
its editor: it keeps its link, and its guest list is closed until Luma is on again. The code is in
`server/internal/lumasync` and `web/src/ui/views/events/luma/`, with its own `luma_*` tables, so changing the
plan leaves events as they are.

**No Luma** shows no Luma status. CSV import and the ingest API still work.

**Luma Free.** An officer makes the event on Luma with the handoff kit and pastes its link, which a new event
needs unless it is No Luma. The dashboard reads the public page for registered, capacity, registration state
and approval. This is unofficial: when the page can't be read, the event says "Luma status unavailable" with
the last good values. Pages are read one at a time, at least 5 seconds apart, every 30 minutes until the event
ends and then daily for 30 days. A cancelled event isn't read on a schedule until it is reopened.
**Refresh** reads any event at once, once a minute at most.
Changing the link clears the old figures. Attendance comes from CSV import.

**Luma Plus** needs an API key, saved by an owner and not included in backups; without one it runs as Luma Free.

- Publishing an event creates it on Luma (name, time, place, description, cover), and later edits update it. A
  draft, cancelled or undated event is never published.
- Cancelling here does not cancel on Luma: the event stays up there, and its page here says to cancel it there
  too.
- Clearing the capacity here removes the limit on Luma, unless this event never had that limit here since its
  link last changed. A place can't be removed through Luma's API, so it
  stays there. A name or description from Luma beyond 200 or 5,000 characters is saved cut, and a cut
  description isn't sent back.
- An update made on Luma applies unless an edit here is newer or still waits to be sent. A cancellation on Luma
  applies unless an edit here is newer.
- The event page lists the guests, with approve and decline. They are copied into the event's attendance. A
  check-in taken back on Luma is taken back here, unless a CSV gave it another time since.
- Changing from Free to Plus adopts upcoming published events by their link, without changing them. A link
  Luma can't resolve shows an error until an officer fixes it. A new Luma event is made only for an event with
  no link.
- A failed send is repeated every 10 minutes, unless Luma refused it for good; then it waits for the next save,
  a new key or a change on Luma. **If Luma's answer to a new event never arrives, the next try makes a second
  one: check the Luma calendar.**
- **Register webhook** makes Luma post changes to `/api/hooks/luma`, which must bypass Cloudflare Access
  ([Cloudflare setup](deploy/cloudflare.md)). Deliveries are signed, checked for repeats for 7 days, refused
  when older than 5 minutes, and ignored off Plus.

Half full, sold out and waitlist opened each post once per event to the Discord channel, never for a cancelled
event. `dashboard luma-check --live [-event evt-…] [-page https://lu.ma/…]` reads the key, an event and a page
without changing anything. Tests use the mock in `server/internal/lumasync/lumamock`.

### Notion

Only a stub exists (`server/internal/notion`; search for `TODO(notion)`). Creating an event stores a placeholder
link in `events.notion_url`, `GET /api/events/:id` marks it `placeholder: true`, and the handoff kit shows Notion
as "Coming soon" with an empty field. No Notion key is read. A real client must create the event first and call
Notion outside the database transaction, so a Notion failure never loses an event; it must also replace the
stored placeholders.

## Service tokens and purchasing agents

People with **Audit log and tokens** create service tokens. A token is shown once; only its SHA-256 hash is
stored.

- A token acts with its creator's permissions, read on every call. It answers 401 while the creator is inactive
  or lacks **Audit log and tokens**, and 403 while they lack what the scope needs: **Approve purchases** for
  `agent:jobs`, **Manage Launchpad** for `ingest:buildspace`. `ingest:luma`, `calendar:read` and
  `calendar:write` need nothing more.
- Revoking a token stops it at once. Deactivating its creator revokes all of theirs
  (`token.revoked_with_user`).
- `agent:jobs` lists, claims and completes purchase jobs. Only the token that claimed a job may complete it. A
  failed job is queued again until its third attempt, then waits for an approver.

**Behind Cloudflare Access**, `/api/ingest/*` and `/api/agent/*` need an Access service token
([Cloudflare setup, step 5](deploy/cloudflare.md#5-create-a-service-token-for-bots)). The caller sends it as
`CF-Access-Client-Id` and `CF-Access-Client-Secret`, and its dashboard token as `Authorization: Bearer …`. A 401
or redirect without a JSON `error` came from Access. The Luma ingest and the purchasing agent live outside this
repository and must add both headers themselves.

### Agent settlement tolerance

An agent may settle up to the larger of the estimate + 10% and the estimate + $25
(`AGENT_SETTLEMENT_TOLERANCE_PERCENT`, `_CENTS`). Above that it gets 409 and the job becomes `held`: no later
agent call can complete, fail or claim it, so nothing is bought twice. A `request.held` notification goes out and
the request shows both amounts (`settlementHold`).

An owner other than the requester settles it with `POST /api/requests/:id/transition` (`to: "fulfilled"`).
Sending it back to `approved` cancels the held job. Approvers have the same ceiling as the agent; only an owner
can settle above it.

## Files in a Google Shared Drive

Receipts and design files live in one Shared Drive, which the dashboard reaches as a member Google account with
the **Content manager** role. Set it up with [Google setup](deploy/google.md) and the
[Drive steps](deployment.md#file-storage-the-google-shared-drive-person-only-setup). Connecting the club calendar
does not connect Drive, and connecting Drive does not enable backups.

Someone with **Manage connections** connects the account in **Settings → Google accounts → Google Drive**
(`/settings#drive`) and chooses the root folder, unless `DRIVE_ROOT_FOLDER_ID` pins it.

**Opening a file never needs a Drive link.** `GET /api/attachments/:id` (the requester, the uploader and
**Approve purchases**) and `GET /api/design-files/:id` (officers) check access, then stream the bytes as a private
download. No response carries a Drive link. The bytes are checked again on the way out (PDF, PNG, JPEG, HEIC or
WebP, up to 10 MB, matching their type), so a file changed in Drive isn't served.

### Folder tree

```text
<root folder>/
  Finance/FY<year>/<request id>/<receipt>        receipts and quotes
  Events/<YYYY-MM-DD> <event name> [<event id>]/
    Design/<design request id>/<file>            design files of an event's request
    event.json, summary.md, cover.<ext>          readable event record
  Design requests/<design request id>/<file>     design files with no event
  Programs/<track>/program.json                  readable program record
  Backups/monthly/ or Backups/weekly/            encrypted database snapshots
```

An event folder is found by its trailing `[<event id>]`, so keep that when renaming one by hand. The date is in
the club time zone (`undated` without one), and the folder is renamed in place when the event changes; one
already named with the event's Pacific date keeps it. Files
stored under an older layout stay where they are. `Backups/daily/` can hold old copies, which are never deleted.

### When Drive says no

- **Full, or still rate limited after five tries:** the upload answers 507 `storage_quota`, nothing is recorded,
  and owners get a Discord alert, at most one an hour per kind.
- **Running low:** once a day the drive is measured, trashed files included because they count until purged.
  Owners are alerted at 70 % of `DRIVE_QUOTA_BYTES` (default 100 GB).
- **Access revoked or expired:** owners are alerted once, and uploads and downloads answer 503 until someone
  with **Manage connections** reconnects. Keep the OAuth consent screen **in Production**: in Testing, Google
  expires the access after 7 days.
- **Not connected:** uploads answer 503 `not_configured`. Development uses the local disk.

A file is uploaded before its row is written, and trashed again if that write fails. There is no virus scan.

### The connected account's tokens

The connection asks for the full `drive` scope, because `drive.file` can't see a Shared Drive someone else made,
and is refused without it. It never asks for calendar access. The tokens are sealed with the
[token sealing key](configuration.md#token-sealing-key) and never appear in a response, log or audit entry.

Disconnecting, replacing the account, or a sign-in without the Drive scope revokes the old grant at Google.
Google then ends every grant that account gave this OAuth client, so it isn't asked while the club calendar uses
the same account, or when that can't be read. When the access stays or Google doesn't confirm, the panel says
so: remove it at myaccount.google.com/connections.

### Alternative: a service account

Without a connected account, `GOOGLE_SERVICE_ACCOUNT_JSON_FILE` and `DRIVE_ROOT_FOLDER_ID` work too; a connected
account wins. A direct `GOOGLE_SERVICE_ACCOUNT_JSON` value stops startup. Make the service account a Content
manager of the Shared Drive **only**, since its key reaches everything shared with it. Keep the key in the secret
mount, never in the repository, CI or chat, and rotate it if it leaks.

## Keys an owner can replace in the dashboard

An owner can paste these in Settings: the Discord bot token and webhook, the Google OAuth client, the Google
service account with its root folder, and the Luma API key. A saved key is a secret file on the host, wins over
the host's own value, works without a restart and is never shown again. See
[Keys saved in the dashboard](configuration.md#keys-saved-in-the-dashboard). Discord sign-in, Cloudflare, SMTP and
backup keys are set on the host only.

## Discord

`DISCORD_WEBHOOK_URL` carries purchase updates, the Luma posts and the alerts for owners. Without it they are only
logged. Delivery is best effort: a failure never undoes the purchase. Only alerts are tried again, for about five
minutes, and the same alert goes out at most once an hour. The backup service, the updater and the backup Worker send
with their own webhooks, also while the dashboard is down.

`DISCORD_BOT_TOKEN` sends direct messages: officer invitations, and optional ones about an officer's own purchases,
teams and accepted invitations, which are off until someone turns them on. Discord delivers them only to people who
share a server with the bot and allow messages from it.

Each message has a switch in **Settings → Discord messages**.

[Two commands](architecture.md#testing-discord-delivery) test the delivery.

### Discord sign-in and officer invitations

Sign-in uses PKCE and the callback `${APP_URL}/auth/callback`. It admits active officers who already have an
account; it never creates one or grants a permission. Accepting an officer invitation is a separate flow that
does create the account. People with **Invite and add officers** send invitation links by direct message with
the bot, or copy the link. A failed message is shown so it can be sent again. The webhook never carries an
invitation.

## Cloudflare Analytics and membership D1

- `CLOUDFLARE_API_TOKEN` and `CLOUDFLARE_ACCOUNT_ID` connect analytics. Traffic & security also needs
  `CLOUDFLARE_ZONE_ID`; the other widgets cover the account. Limit the token to that account, zone and database.
  It stays on the server.
- `D1_DATABASE_ID`, with the same token and account, adds the member database. Members are copied into SQLite for
  reading; edits go to D1.
- Both are read at startup and daily. A failed run is tried again after 5 minutes, 15 minutes, an hour, then every 6
  hours, and one widget's failure doesn't stop the others.
- Traffic & security needs **Zone → Analytics → Read**. Security events appear only on plans with
  `firewallEventsAdaptiveGroups`; otherwise the widget names the plan as the reason. When only the security part
  fails, it says "Security events unavailable right now" and the traffic figures are still saved.

## Calendar invitations and email

Meetings, Weekly Programs and Events reach officers as Google Calendar invitations from the club's account
([Organization calendar](org-calendar.md)). Officers connect nothing. SMTP is used only for
[Launchpad invites](launchpad-cohorts.md#portal-accounts-and-invites).
