# Integrations

What the dashboard exchanges with other services, and the rules for it. The variables and the
[keys an owner can paste in Settings](configuration.md#keys-saved-in-the-dashboard) are in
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

**Which member an officer is** follows from the same addresses, and one rule gives the answer to the directory,
profiles, event hosts and Analytics (`server/internal/store/officer_match.go`, and the view `officer_member`
for SQL). When the account's emails, on a record or confirmed, are all one member's, the officer is that member.
When they are different members', the officer is neither until somebody corrects an email. One member can have
several accounts. What Remove and Delete turn off doesn't follow this rule but the emails on the member's own
record ([removing members](api.md#removing-and-deleting-members)).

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
  survey for it replaces the one waiting. When the event it resembled is gone or cancelled, *Different event*
  imports the file as an event of its own. To put it into another event, discard it and import it there.
- The ingest API is never held. The event it makes is listed under **Needs review** with those it resembles, until
  an officer answers *Different event* or one of them is deleted or cancelled.
- When only the people match (half of the file's emails at another event that day), the preview offers *Import
  into that event* (`similarEvent`). The choice is remembered for later imports of that Luma event.
  *Different event* takes it back, and what was imported stays. That is refused (409) while the event is
  linked to the Luma event: *Unlink* a pasted page in the handoff kit first (choosing No Luma keeps the link),
  or choose No Luma on Luma Plus.
- **On Luma Plus, choose No Luma before you unlink** a published event that has only a pasted link. *Unlink*
  alone publishes a new Luma event.
- An ingest for a Luma event the dashboard knows overwrites the event's name, time, place and link with what it
  sends, also a newer edit made here. Into an event an officer chose for it, it adds guests only.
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

Undo gives the guest back with their visits and any later events under that address, and the pair is not asked about
again. Only a guest and a member can be merged: two guests who are one person stay two.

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
and approval, never the name, time or place. This is unofficial: when the page can't be read, the event says "Luma status unavailable" with
the last good values. Pages are read one at a time, at least 5 seconds apart, every 30 minutes until the event
ends and then daily for 30 days. A cancelled event isn't read on a schedule until it is reopened.
**Refresh** reads any event at once, once a minute at most.
Changing the link clears the old figures. Attendance comes from CSV import.

**Luma Plus** needs an API key, saved by an owner and not included in backups; without one it runs as Luma Free.

- Publishing an event creates it on Luma (name, time, place, Luma description, cover), and later changes of these, of
  the capacity, the status or No Luma update it. Saving anything else, such as the notes, sends nothing,
  unless Luma refused the event, or never got it and it isn't over. A draft, cancelled or undated event is never published.
- **The Luma description** (`lumaDescription`, Markdown, 5,000 characters) is the public text. Its field shows beside the
  event's notes only while Luma Plus is in force and the event isn't No Luma; otherwise the text is kept, unseen. An event
  nobody ever wrote one for sends none, so a text on Luma stays; clearing one here clears it on Luma too. The update
  that brought this field filled it only for events Luma Plus already managed.
- **The notes** (`description`) are for officers: they never go to Luma, Luma never changes them, and the handoff kit
  doesn't offer them.
- Cancelling here does not cancel on Luma: the event stays up there, and its page here says to cancel it there
  too.
- Clearing the capacity here removes the limit on Luma, unless this event never had that limit here since its
  link last changed. A place can't be removed through Luma's API, so it
  stays there. A name or description from Luma beyond 200 or 5,000 characters is saved cut, and a cut
  description isn't sent back.
- **Changes of name, time, place or Luma description and cancellations made on Luma arrive only through the registered webhook.** The
  scheduled check reads the status and the guests. An update applies unless an edit here is newer or still waits to be
  sent; a cancellation, unless an edit here is newer.
- The event page lists the guests, with approve and decline. They are copied into the event's attendance. A
  check-in taken back on Luma is taken back here, unless a CSV gave it another time since.
- Changing from Free to Plus adopts upcoming published events by their link, without changing them. Their text on
  Luma arrives here with the next change made there. A link
  Luma can't resolve shows an error until an officer fixes it. A new Luma event is made only for an event with
  no link.
- A failed send is repeated every 10 minutes, unless Luma refused it for good; then it waits for the next save of
  the event, a new key or a change on Luma. **If Luma's answer to a new event never arrives, the next try makes a second
  one: check the Luma calendar.**
- **Register webhook** makes Luma post changes to `/api/hooks/luma`, which must bypass Cloudflare Access
  ([Cloudflare setup](deploy/cloudflare.md)). Deliveries are signed, checked for repeats for 7 days, refused
  when older than 5 minutes, and ignored off Plus.

Half full, sold out and waitlist opened each post once per event to the Discord channel, never for a cancelled
event. `dashboard luma-check --live [-event evt-…] [-page https://lu.ma/…]` reads the key, an event and a page
without changing anything. Tests use the mock in `server/internal/lumasync/lumamock`.

### Notion

Only a stub exists (`server/internal/notion`; search for `TODO(notion)`). Creating an event stores a placeholder
link in `events.notion_url`, and `GET /api/events/:id` marks it `placeholder: true`. No page shows it and no
Notion key is read. A real client must create the event first and call Notion outside the database transaction,
so a Notion failure never loses an event; it must also replace the stored placeholders.

## Service tokens and purchasing agents

People with **Audit log and tokens** create service tokens. A token is shown once; only its SHA-256 hash is
stored.

- A token acts with its creator's permissions, read on every call. It answers 401 while the creator is inactive
  or lacks **Audit log and tokens**, and 403 while they lack what the scope needs: **Approve purchases** for
  `agent:jobs`, **Manage Launchpad** for `ingest:buildspace` and `bot:launchpad-roles`, **Manage connections**
  for `bot:settings`, **Admin** for `dobby:write` and `dobby:requests`. `ingest:luma`, `calendar:read`, `calendar:write` and `dobby:read` need nothing more.
- Revoking a token stops it at once. Deactivating its creator revokes all of theirs
  (`token.revoked_with_user`).
- `agent:jobs` lists, claims and completes purchase jobs. Only the token that claimed a job may complete it. A
  failed job is queued again until its third attempt, then waits for an approver.
- `bot:launchpad-roles` only reads who is a Launchpad builder or mentor
  ([Discord roles](launchpad-cohorts.md#discord-roles)).
- Dobby's reads, the role list and [the sign of life](#bots) update **Used** on their token in Settings, at most every five
  minutes. Other reads don't.
- A bot's token holds only that bot's scopes, because the token tells which bot is calling: creating one that mixes
  `dobby:*` with `bot:*`, or either with anything else, is refused. Older mixed tokens keep working where they did.
- `bot:settings` reads [the Discord bot's settings](#discord-bot-settings) and reports which ones it uses. One token may hold it together with
  `bot:launchpad-roles`; its creator then needs both permissions.

**Behind Cloudflare Access**, `/api/ingest/*`, `/api/bot/*` and `/api/agent/*` need an Access service token
as well as the dashboard token. [Cloudflare setup, step 5](deploy/cloudflare.md#5-create-a-service-token-for-bots) has
the headers and what each bot's maintainer sets. A 401 or redirect without a JSON `error` came from Access.

### Bots

The club runs two Discord bots of its own that use the dashboard: [Dobby](#dobby) for the officers (scopes `dobby:*`), and the
bot in the club's Discord server (scopes `bot:*`). They always call the dashboard; the dashboard never calls them.

**Settings → Bots**, for people with **Audit log and tokens**, shows for each whether it is running, when it was last seen,
its version, practice mode, what it says works, and its tokens with what to do about them.

**Sign of life.** Each bot sends `POST /api/bot/status` after it starts and then every 60 seconds, with its own service token.
Any of its scopes will do. A token with other scopes is a 403.

```json
{"version": "1.0.0", "startedAt": "2026-12-27T18:00:00Z", "practiceMode": false,
 "checks": [{"name": "discord", "ok": true}, {"name": "model", "ok": false}]}
```

- `version` has 1 to 50 characters, `startedAt` is an ISO time with an offset or `Z`, `practiceMode` may be `null` or left
  out, and `checks` has at most 10 entries. A name matches `^[a-z][a-z0-9_-]{0,31}$`.
- Names with a label in Settings: `discord`, `database`, `feed` (the bot's reading of the dashboard), `model`, `speech`,
  `website`, `email`, `officer-channel` and `roles`. Another name is shown as it is. A name left out means "not known yet",
  never "fine".
- Unknown fields are ignored and never stored, so a newer bot works with an older dashboard. There is no field for free text.
- 10 calls a minute for each token, then 429 with `Retry-After`. The body may have 16 KiB. https only.

```json
{"apiVersion": 1, "features": ["launchpad-roles", "dobby", "settings", "officers-check", "meeting-guests", "meeting-notes"],
 "clubTimezone": "America/Los_Angeles",
 "now": "2026-12-27T18:01:00.000Z", "key": {"expiresAt": null}}
```

- `features` has a word for each thing this dashboard has for bots: `launchpad-roles` is `GET /api/bot/launchpad-roles`,
  `dobby` covers [Dobby's basic routes](#dobby), and `settings` is [`GET /api/bot/settings`](#discord-bot-settings).
  Dobby checks for `officers-check` before checking officer addresses, `meeting-guests` before adding or removing
  meeting guests, and `meeting-notes` before using the [meeting notes routes](#meeting-notes).
- `key.expiresAt` is the end of the token it called with, `null` for never.
- **A 404 means that the dashboard is older than this route.** The bot goes on without it. Versions before 1.5.0 answer
  every `/api/bot/*` call with 401 instead, as they do for a wrong key.

**Bot routes only grow.** This holds for `/api/bot/*` and `/api/agent/dobby/*`:

- The dashboard only adds fields, and bots ignore what they don't know. Removing a field or changing its meaning takes a new
  route, and `apiVersion` goes up only if something breaks.
- A PR that adds something for bots adds its word to `botFeatures` (`server/internal/api/bot_status.go`) and to the list above.
  The one exception is `POST /api/bot/settings/current`: it has no word, and a 404 tells the bot that it isn't there.
- Update the dashboard first, then the bots. To go back, the other way round.
- A new kind in the Launchpad role list comes only in addition to `builder` and `mentor`, never instead of them:
  the bot would take those people for gone.

**When a bot is silent.** Settings says **Offline** after 5 minutes. After 15 the Discord channel gets one message, and
one when the bot is back. After a restart the dashboard waits 5 minutes before showing a bot as offline and
15 minutes before sending a new offline message. A bot that never called is never reported.
Turn off [**Bot offline and back**](configuration.md#discord-messages) on a restored copy that the bots won't call.

**When the person who made a bot's token leaves,** the token stops at once, like all their tokens, and the bot goes silent. So
make the new token before the handover, by someone who stays. Settings → Bots says whose account each token depends on and
why one stopped. **Make former officer**, **Deactivate officer** and **Deactivate** in Settings → Accounts
name the affected bots before you confirm if you have both **Edit officers** and **Deactivate accounts**.

**Replace a bot's token** without a break: create a new one with the same scopes, put it on the bot's computer, then restart
the bot (both bots read it only when they start), wait until Settings → Bots shows the new one **In use**, then revoke the
old one. If the old one may have leaked, revoke it first. Never run two copies of a bot.

### Discord bot settings

The bot in the club's Discord server gets all its values during its own setup and works without the dashboard.
Afterwards an owner can change some of them in **Settings** → **Discord bot**: the member, builder, mentor and
officer roles, the officer channel and who else may see it, the channels where the bot answers an @mention, and
practice mode. The server and the bot's keys are never here.

`GET /api/bot/settings` gives the bot what was changed. It needs a service token with `bot:settings`:

```json
{"revision": 7, "settings": {"memberRoleId": "123456789012345678", "mentionChannelIds": [], "practiceMode": true}}
```

- A missing field means the value from the bot's setup. An empty list means none.
- `"settings": {}` means that all values come from the setup. `"settings": null` or no `settings` is unclear: the
  dashboard never sends that, and the bot then changes nothing.
- `revision` is 0 until the first save and goes up with every save, also when an owner goes back to the values from
  setup (`"settings": {}`). A restored backup can lower it, so the bot should take any other number as a change.
- The dashboard checks only the form: IDs of 17 to 20 digits, four different roles, and at most 20 different IDs in a
  list. The bot checks the rest in Discord, and its report says which setting it refused.
- Every save is in the audit log with the old and new values. If someone else saved first, a save is refused (409).

With `POST /api/bot/settings/current` and the same token the bot says what it uses, after a start and after each
revision that it applied or refused. The page then shows the value in use and the value from setup at each setting,
and whether a saved change is in use, not picked up yet or refused. Until the first report it shows neither.
If a saved change is still not picked up after more than 20 minutes, the page says that the bot may be off.

```json
{"appliedRevision": 7, "refused": {"revision": 8, "setting": "officerChannelId"}, "settings": {"memberRoleId": "123456789012345678", "builderRoleId": null, "mentorRoleId": null, "officerRoleId": null, "officerChannelId": null, "officerChannelViewerIds": [], "mentionChannelIds": [], "practiceMode": true}, "setupSettings": {"…": "the same eight"}}
```

- `settings` is what the bot uses now, `setupSettings` what its setup says. Both have all eight settings, with the same
  limits as above: an ID that isn't set is `null`, an empty list is `[]`.
- `appliedRevision` is `null` while the bot uses nothing from the dashboard. `refused` is `null` or the refused
  revision with the setting that was the reason.
- The dashboard keeps only the last report and when it came. It never changes what was saved. Unknown fields are
  ignored. The answer is `{"ok": true}`, or 429 after 10 reports in a minute.
- After a restored backup the page shows an old report or none. Restart the bot: it then reports again.
- The report has IDs only: roles, channels, and the people or roles that may also see the officer channel.

### Dobby

[Dobby](https://github.com/cseed-org/dobby) is the officers' Discord bot. It uses `/api/agent/dobby/*` and the [sign of life](#bots), and nothing
else, with one service token that holds three scopes. [Its page](#dobbys-page) is separate:

| Scope | Dobby can |
| --- | --- |
| `dobby:read` | Read events with what they still need (design, purchases, RSVPs, hosts), programs, projects, the club calendar with who is invited, and officers' names, teams and Discord IDs; ask whether an email address signs an active officer in |
| `dobby:write` | Change an event's name, dates, place, capacity and hosts, a project's name, description, track and stage, and single meetings with their guests; read and set the officer's own address for calendar invitations. Create and fill the officer's own [meeting notes](#meeting-notes) |
| `dobby:requests` | Create, submit and follow the officer's own purchase and design requests, and attach receipts |

No scope reaches the ledger, budgets, members, contacts, accounts, tokens or settings, and none can approve, deny
or settle. The only email addresses in the answers are the officer's own, from `calendar-email`. The [endpoint table](api.md#endpoints) has every route.

**Set it up.** Someone with **Audit log and tokens** and **Admin** creates the token in **Settings** → **Service
tokens**, with **Expires: Never**, and saves it in Dobby's setup. Choose someone who doesn't usually approve
purchases and isn't the club's only owner: requests filed through the token need [another
approver](api.md#purchase-requests), and if an owner created it, a purchase that costs well over its approved
estimate needs another owner.
Behind Cloudflare Access, Dobby also sends the two headers of the `officer-dashboard services` token
([step 5](deploy/cloudflare.md#5-create-a-service-token-for-bots)); `/api/agent` is on that application already.

**Who it acts for.** `X-Dobby-Officer` holds the Discord ID of the officer who asked. The dashboard finds that
officer and does what both the scope and the officer's own permissions allow, so Dobby must take the ID from
Discord's own event, never from what a message says. An unknown or inactive officer is a 403, and one who
hasn't finished setup is a 403 `onboarding_required`. Only `dobby:read` routes work without the header, for
digests and countdowns: they show what every officer sees. `officers/check` always needs it. Requests belong to the officer. The audit log names
the officer and the token. Reads aren't in it: they update **Used** on the token in Settings, at most every five
minutes.

**Writes.**

- Each takes an `Idempotency-Key` of 8 to 128 letters, digits or `. _ : -`. Use a new one for each thing an
  officer confirms, and the same one to retry. A repeat within 30 days changes nothing and answers with the
  record as it is now. The same key with a different request is a 409.
- Changing or deleting takes `expectedUpdatedAt`, the `updatedAt` that Dobby showed the officer. If the record
  changed since, the answer is 409: read it again and ask again.
- A meeting's `updatedAt` also changes when a guest answers in Google Calendar, so a 409 is common just after
  invites go out. Nothing was saved: show the officer the meeting as it is now, and ask again with a new key.
- Meetings email their guests only with `sendInvites: true`. **Adding or removing one officer with `true` emails
  all guests of the meeting**, addresses outside the club included. If the meeting was silent so far, this is
  their first invitation. With `false` the meeting stops emailing altogether, also about later changes and a
  cancellation. Tell the officer which of the two happens before they confirm.
- Repeating meetings, deadlines and invitations from outside have `editable: false` and are changed in the
  dashboard.
- `addInvitees` and `removeInvitees` on a meeting are lists of `{kind, id}`, with `kind` `user` or `subteam`. Only
  someone invited by name can be removed: an officer who is invited through a team is a 400. Guests invited by
  email, and an invitation to everyone, can't be changed. A meeting's `guests` names officers and teams and has
  only the number of guests by email.
- Publishing or cancelling an event stays in the dashboard.
- `PUT /api/agent/dobby/calendar-email` takes `calendarEmail`, or `null` for the account email, by [the same
  rules](api.md#calendar-invitations) as in Settings. Reading it takes `dobby:write` too.

**Is this an officer's address?** `POST /api/agent/dobby/officers/check` takes `emails`, 1 to 10 of them, and answers
`{"active": [true, false]}` in the same order. Only the address an active officer signs in with is a yes. Their
account, calendar or other email is a no, because officers set some of those themselves. Upper and lower case are
the same; dots and `+` parts are not left out, and an address with letters outside ASCII is a no. It needs
`dobby:read` and no `Idempotency-Key`, and it isn't in the audit log.

#### Meeting notes

Dobby puts what it heard in a draft of the [meeting notes](meeting-notes.md) of the officer in `X-Dobby-Officer`.
Notes that anyone else wrote are a 404. All four routes need `dobby:write`, and none lists, shares, hides or deletes
notes, or gives back a summary or items.

1. `POST /api/agent/dobby/meeting-notes` starts a draft with `recording` or `processing`. `restricted` says
   whether the notes come from a channel that not every officer can read. It is required: without it, or with anything
   but `true` or `false`, the answer is a 400. Dobby sends `false` only when every officer role and every active officer
   with a linked Discord account can read the channel. Officers without a link don't count. A private thread, and
   anything Dobby can't check, is `true`.
2. `PUT …/{id}/state` says how far it is. `failed` needs a `reason`, which the officer sees. After 28 hours without
   a word, the dashboard shows it as failed.
3. `PUT …/{id}/result` gives the summary, items and gaps. The first result is always accepted while the notes are a
   draft: what the officer wrote stays, Dobby's items go below, and its summary is used if theirs is empty. A later
   result replaces the one before. Times and attendees that the officer set are kept; the start of
   an in-person draft made without an end or text doesn't count as set. Web addresses are taken out of
   an item's text, owner and due.

`GET …/{id}` answers with the title, times, event and attendees of a draft, and only its status once it isn't one.
IDs of events, projects or officers that no longer exist are left out without an error.

A 409 has `details.reason`: `edited` (the officer changed the text after a result), `not_draft` (shared or made
private) or `done` (a state after the result). After the first two, Dobby stops and keeps nothing.

**What changed.** `GET /api/agent/dobby/changes` without a cursor gives the current `cursor`. Dobby sends it back every
5 minutes to get the type and ID of what changed since: read those again, and take a 404 as deleted. An
event is listed when its requests change too. `more: true`
means ask again at once, and `reset: true` means the cursor is unknown, so read everything again.

The feed doesn't have these changes, so also read on a timer:

| Not in the feed | Read again |
| --- | --- |
| Meetings made, changed, cancelled or answered in Google Calendar | `calendar`, every 5 minutes (the dashboard can itself be 5 minutes behind Google), and just before announcing one |
| RSVP and check-in counts | upcoming `events`, every 15 minutes |
| A cohort archived, restored, renamed or deleted, which changes the `projects` listed and their `cohort` | `projects`, every hour |
| A track renamed, which changes a program's `track` | `programs`, every hour |
| A receipt added, which changes a request's `attachments` | that request, when an officer asks |

A calendar item with a `sourceKind` of `event` or `program` is listed as that event or program, not as a meeting.

**Limits.** Each token has 120 reads, 20 writes and 30 checked addresses a minute, and each officer 10 writes a minute. Over one, the
answer is 429 `rate_limited` with the seconds to wait in `Retry-After`; nothing was saved, so retry with the same
`Idempotency-Key`. A repeat of a write that was made, and a write refused before it is tried, count as reads. One
that is tried and fails counts as a write. Receipts also count toward the [upload limit](api.md#rate-limits).

### Dobby's page

Dobby has a page of its own, with its status for every officer and its settings for admins. Set `DOBBY_URL` to its
address in [`dashboard.env`](configuration.md#optional-features) and restart the dashboard. **Dobby** then appears in
the menu of every officer and shows that page in a frame. Without `DOBBY_URL` there is no link, page or route.

Officers with **Admin** also find Dobby's settings in the dashboard, under **Settings** → **Dobby**. It is the same
page of Dobby's in a frame: what they save there is saved in Dobby, and the dashboard keeps no copy. It can't see
into the frame either, so it doesn't ask about unsaved text there: save before you leave the tab.

1. Give Dobby an address on the **same domain** as the dashboard, such as `dobby.example.org` beside
   `dashboard.example.org`. On another domain the browser doesn't send the dashboard's cookie from the frame, and
   people look signed out after 10 minutes. The dashboard warns about that in its log when it starts.
   [Cloudflare](deploy/cloudflare.md#dobbys-page) has what to do about Access.
2. Set `DOBBY_URL=https://dobby.example.org` and recreate the dashboard container. It needs the [token sealing
   key](configuration.md#token-sealing-key), which `scripts/setup` has made already.
3. On Dobby's server, run `dobby setup dashboard`. It fetches the key that checks sign-ins.

**Signing in** takes no password and no click. Dobby sends the browser to `GET /api/dobby/sign-in?state=…`, and the
dashboard sends it back to `DOBBY_URL` with a signed code that says who the officer is and whether they have
**Admin**. Both are read from the database for each code. A code lasts 60 seconds, works once, and is not in any log.
Dobby asks again after an hour, and after 10 minutes for admin pages. So someone who stops being an officer can see
Dobby's status page for up to an hour, and someone who loses **Admin** can change its settings for up to 10 minutes.

| Dobby gets | When |
| --- | --- |
| `code` | An active officer with a Discord ID is signed in |
| `error=signed_out` | Nobody is signed in, or the account was deactivated |
| `error=not_officer` | The officer hasn't finished onboarding |
| `error=no_discord` | The account has no Discord ID |

A `state` that isn't 43 characters of base64url gets a 400, and more than 30 sign-ins a minute from one IP address a
429. Those two are not redirects, and no page can frame them. An API token or a connected agent gets no code.

**The key** is Ed25519, derived from the token sealing key, so there is nothing more to make or back up. Dobby's
token reads the public half at `GET /api/agent/dobby/sign-in-key` (`dobby:read`). It can check codes but not make
them. After the token sealing key changes, run `dobby setup dashboard` again.

**Signing out of the dashboard doesn't sign you out of Dobby.** On a shared computer, also press **Sign out of
Dobby** at the bottom of its page. Its recorder needs the microphone, which the dashboard gives to no page or frame,
so it opens in a tab of its own.

The exact format of the state and the code is in Dobby's `docs/architecture.md`. Change both sides together.

### Agent settlement tolerance

An agent may settle up to the larger of the estimate + 10% and the estimate + $25
(`AGENT_SETTLEMENT_TOLERANCE_PERCENT`, `_CENTS`). Above that it gets 409 and the job becomes `held`: no later
agent call can complete, fail or claim it, so nothing is bought twice. A `request.held` notification goes out and
the request shows both amounts (`settlementHold`).

An owner other than the requester settles it with `POST /api/requests/:id/transition` (`to: "fulfilled"`).
Sending it back to `approved` cancels the held job. Approvers have the same ceiling as the agent; only an owner
can settle above it.

## Files in a Google Shared Drive

Receipts and design files live in one Shared Drive, which the dashboard reaches as a member Google account.
[Google setup, step 4](deploy/google.md#4-drive-and-shared-drive-backups) has the roles, the connection, the root folder
and the service account that can replace the connected one. Which storage an upload uses is in
[Configuration](configuration.md#optional-features). Backups are [set up apart](deploy/backups.md#the-google-drive-copy).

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
  with **Manage connections** reconnects. When it happens every week, the OAuth consent screen is still in
  [Testing](deploy/google.md#1-cloud-console-checklist).

A file is uploaded before its row is written, and trashed again if that write fails. There is no virus scan.

### Access to the drive

The connection is refused without the full `drive` scope, and never asks for calendar access. Its tokens are sealed
with the [token sealing key](configuration.md#token-sealing-key) and never appear in a response, log or audit entry.

Disconnecting, replacing the account, or a sign-in without the Drive scope revokes the old grant at Google, unless the
club calendar uses the same account or that can't be read. When the access stays, or Google doesn't confirm, the
panel says so: [remove it at Google](deploy/google.md#org-calendar-invitations).

A service account's key reaches everything shared with it. Keep it in the secret mount, never in the repository, CI or
chat, and rotate it if it leaks.

## Discord

Which messages exist, what sends them, and their switches: [Discord messages](configuration.md#discord-messages).

- Channel messages are best effort: a failure never undoes the purchase. Without a webhook they are only logged. Only
  alerts are tried again, for about five minutes, and the same alert goes out at most once an hour.
- Discord delivers direct messages only to people who share a server with the bot and allow messages from it.
- [Two commands](architecture.md#testing-discord-delivery) test the delivery.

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
  reading; edits go to D1. The members' Discord accounts are copied along, if the database has the table
  `Member_discord` ([Members](members.md#the-discord-account)).
- Both are read at startup and daily. A failed run is tried again after 5 minutes, 15 minutes, an hour, then every 6
  hours, and one widget's failure doesn't stop the others.
- Traffic & security needs **Zone → Analytics → Read**. Security events appear only on plans with
  `firewallEventsAdaptiveGroups`; otherwise the widget names the plan as the reason. When only the security part
  fails, it says "Security events unavailable right now" and the traffic figures are still saved.

## Calendar invitations and email

Meetings, Weekly Programs and Events reach officers as Google Calendar invitations from the club's account
([Organization calendar](org-calendar.md)). Officers connect nothing. SMTP is used only for
[Launchpad invites](launchpad-cohorts.md#portal-accounts-and-invites).
