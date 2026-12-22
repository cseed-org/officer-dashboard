# Organization calendar

Four calendars belong to one dedicated organization Google account: Internal Meetings,
External Meetings, Weekly Programs, and Events. Officers can edit any Internal/External
meeting. Programs and Events are locked; `sourceHref` links to their source workflows.
These locks apply to service tokens and MCP. Officers get everything as Google Calendar
invitations from the org account, at their account email or the address they set in
**Settings → Calendar** (not another active officer's account or calendar email: `409`); the personal Google sync and `.ics` delivery were retired in 0.21
([below](#retired-personal-sync)). The Home calendar feed is separate.

Someone with **Manage connections**, in the browser, navigates to `GET /api/settings/org-google/connect` to connect the org account.
This reuses the existing Google OAuth credentials, PKCE and AES-GCM token sealer, with
separate user-bound state cookies and the full Calendar scope. Register
`APP_URL/auth/org-google/callback` as an additional Google redirect URI. Status and
disconnect (**Manage connections** only) retain local data, calendar IDs and Google's ID of the account (not its email or tokens). Reconnecting the same account reuses
its calendars, except those deleted in Google, which it creates again; changing accounts creates four new calendars without deleting the old ones, stops the old account's
live updates and revokes its grant at Google, unless Drive uses that account.
The status response adds `needsReconnect` (the org refresh token was revoked: connect again)
and `lastSyncError` (the last pass failed, a calendar is missing in Google, or a meeting is waiting to be sent again; null when healthy). Connect and disconnect
cancel a running sync pass instead of waiting for it.

`GET /api/orgcal/calendars` gives every officer (and calendar:read/write tokens) two booleans,
because calendar IDs stay set after a disconnect and so cannot show whether sync is live:
`googleConnected` is true while an org account is connected and Google has not revoked it;
`syncProblem` is true when it needs reconnecting, the last sync pass recorded an error, or a
meeting is waiting to be sent again after a failure.
The account email and error text stay on the status endpoint (**Manage connections**). While
`googleConnected` is false, meetings save locally and no invites go out until someone
connects again. The error flags are kept in memory, so after a restart the next pass sets them again.

The calendars are not shared with officers: people see what invites them on their own
calendar. Reader access the dashboard granted before 0.21 is removed (with no email) on the
first pass after the upgrade and on the daily reconcile; owner access is preserved. ACL sync
is best effort with its own backoff: an address Google rejects is logged and skipped, and
delivery and pulls continue.

Meetings support title, description, location, start/end, all-day, recurrence, reminders,
invitees and send-invites. Invitees use `{kind,ref}` with kind user/subteam/email; an email
that is not of the form `name@example.org` is a 400. User and
subteam references expand against active officer emails when sent. For people, both calendars default to sending invitations.
The flag controls Google sendUpdates all/none,
including cancellation. Requests from a calendar:write service token or an MCP agent default
to sendInvites:false on create, and an agent update that omits sendInvites turns it off
unless it changes only `done`. On Events and Weekly Programs an agent that sends `invitees` must send
`sendInvites` too while invitation emails are on (else `400`): `true` emails the guests it adds or
removes, `false` turns the item's invitation emails off, which also silences later changes and
cancellations until somebody turns it on (its card says so). Set `sendInvites:true` explicitly to email guests. Turning it on
for a meeting already in Google emails its guests the invitation once, unless they were already
told everything. Events created directly in Google import with
sendInvites:false, and as "(No title)" when they have none. Their text may be over the
dashboard's limits: only text an edit changes has to keep them. No Meet link is created.

Pulls merge Google's attendees into the local invitees: a subteam/user row stays while all of
its addresses still attend, Google-side additions become email rows and removed addresses are
dropped, so RSVP-only changes leave invitees unchanged. The last pulled responseStatus per
attendee is sent back on push, so a dashboard edit keeps guests' RSVPs.

A tentative meeting cannot recur: `rrule` with a tentative range is a 400 on POST and PATCH;
send `rrule:null` to make a recurring meeting tentative. A typed title starting with
`[Tentative] ` is a 400: in Google that prefix marks a tentative range. A repeating Google
event with such a title is imported as a normal series and keeps its title.

Locked items link to their source: `/events?id=<id>` for Events and
`/buildspace-launchpad?tab=programs&program=<id>` for programs.

New manual recurrence is one `rrule` line: `RRULE:FREQ=DAILY|WEEKLY|MONTHLY`, optional
`INTERVAL=1..52`, optional `BYDAY` (weekly only, e.g. `MO,WE`; the start must fall on one of
those days) and at most one of `UNTIL=YYYYMMDD[THHMMSSZ]` or `COUNT=1..500`. Biweekly is
`FREQ=WEEKLY;INTERVAL=2`. Monthly repeats on the start's day of month; like Google, months
without that day (for example the 31st) are skipped. Occurrences keep their local time across
DST in the meeting timezone (America/Los_Angeles). Other parts return 400. The rule is pushed
to Google unchanged. Pulled Google daily/weekly/monthly/yearly rules (including WKST),
exclusions, added dates (`RDATE`) and instance overrides are retained and expanded locally.
Added and removed dates (`EXDATE`) stay when the dashboard changes how a series repeats. When it
moves the series, they move by the days the regular dates move (Tuesday to Wednesday: one), in
local time. When there is no one such shift of up to two weeks (monthly from the 28th to the 2nd,
weekly to monthly), they stay on their day: a removed meeting can then be on again, but no other
meeting is cancelled. The new first date stays on, unless it or the old first date was removed.
Taking the rule away (`rrule:null`) drops them; an event that repeats by added dates alone keeps
them.
An event can also repeat by added dates alone: `rrule` is then null, `seriesStartsAt` is set.
Nobody is invited because of an added date: once the last regular date is over, a roster change
sends nothing, and an officer adds a new team member by hand.

Listed occurrences of a recurring meeting share the series id and carry their own
`startsAt`/`endsAt` plus the master's `seriesStartsAt`/`seriesEndsAt` (null when not
recurring); edit against the series times. A PATCH that changes a recurring master's
`startsAt`/`endsAt` keeps the series on its original date and applies the new times of day and
duration there, so editing from a later occurrence never drops earlier ones (locally or in
Google). For a series lasting 24 hours or more, `endsAt` alone is the end of its first occurrence. Send `"moveSeriesStart": true` to move the series' first date deliberately.

Tentative meetings use `startsAt:null` plus inclusive `tentativeFrom`/`tentativeTo` dates.
Google receives an all-day `[Tentative]` entry, ending the day after tentativeTo. Setting a
fixed start/end clears the range and replaces the same Google event. Fixed all-day meetings
use date strings and an exclusive endsAt. Dashboard drafts carry `[Draft]`; cancelled or
deleted source events are removed. See [programs](programs.md) for recurring source sessions.
Changing a fixed source event back to tentative keeps it on the Events calendar as an all-day
`[Tentative]` entry without guests; setting a fixed date again invites them again.

Each manual item has a `kind`: `meeting` (the default) or `deadline`, a task due on one day.
A deadline is a single all-day date (`startsAt` YYYY-MM-DD, `endsAt` the next day, never a
tentative range and never an `rrule`); anything else is a 400. Google receives it as an ordinary
all-day event. If someone moves its Google copy to a time or across several days, or makes it
repeat, the next pull makes it a meeting.

Choose **Mark as done** or **Mark as not done** on the deadline card. A completed deadline
stays on its date with **Done ·** before its title on Calendar and Home. Send `done` alone in a
PATCH. Combining it with other fields returns 400. Completion preserves `sendInvites` and
leaves pending Google updates in place. Other edits and Google pulls preserve completion
until the item becomes a meeting.

Writes save their projection and outbox in one SQLite transaction. Failures retain jobs with
exponential backoff from one minute to one hour. When Google or the dashboard refuses one
meeting (too many guests, an address Google rejects), only that meeting waits, and the pass goes
on to the other meetings, the pulls, the officer copies and the push channels. Other failures
still end the pass and back off the whole sync: the token, the network (an answer cut off
halfway included), reading or saving the queue, or a calendar that can't be read (except a 404, below) or cleared. Startup/hourly retry resumes jobs;
deterministic Google IDs prevent duplicate inserts, and a push after an unconfirmed insert or
move first looks for the copy on all four calendars. ID/etag metadata identifies later
patches. Revision checks preserve edits committed during an in-flight send. A save that sends
nothing (filing an invitation) moves a waiting push to the new revision and keeps its retry time.

Every five minutes, paginated incremental pulls use stored sync tokens. HTTP 410 performs
a full resync. On a 404 for one of the four calendars (deleted in Google), the pass goes on with
the others, `lastSyncError` names it, and the calendars are read every minute until it is back. A 404 can be temporary, so only a
person has it created again: after **Reconnect** with the same account, the callback checks the four
calendars and creates those still missing, with their meetings. Guests of meetings that send
invites are invited again, unless the meeting (a series: its last regular or added occurrence) is over. Changes made
in Google to single occurrences are lost. Internal/External edits/deletes update local records; pending dashboard
writes win. A queued guest list refresh isn't one: an edit or deletion made in Google meanwhile
is kept, and the refresh emails nobody about it. Locked calendars never import source changes:
drift queues a re-push (a push that already failed keeps its retry time) and extra Google events
are removed. Pulls leave the Google copy of a waiting push to that push, whichever calendar it is
on. The loop uses TryLock, backoff and the server shutdown context.
Disconnected or unconfigured servers make no Google calls.

## Invitations sent to the org account

When a partner invites the org Gmail to their meeting, it lands on the org account's own
calendar (once **Add invitations to my calendar** is **From everyone**, see
[Google setup](deploy/google.md#org-calendar-invitations)). The sync loop reads that calendar
with the others and imports each ordinary event someone else organizes, with the org account
a guest, as an External meeting with `origin: "inbound"`, the `organizerEmail`, and
`sendInvites: false`. The org account's own entries are never imported. Guests the dashboard
knows (by account, calendar, school, personal or sign-in email) become officer invitees, so
the meeting is theirs; everyone else is an email invitee. Their answers are stored like any
other meeting's, and an officer's shows whichever of their addresses the organizer invited.

The organizer owns it. Their changes (time, place, description, guests) overwrite the row (while
a guest add waits to be sent, they arrive after it);
cancelling it, or taking the org account off the guest list, removes it, with any guest add
still waiting to be sent. On the dashboard,
`PATCH /api/orgcal/events/{id}` accepts only `calendarKey` (`internal` or `external`: filed
there locally, nothing changes in Google), `invitees` that add people, and `sendInvites`. Adding officers
adds them to the organizer's event the way a guest does in Google (a PATCH of the guest list
only, with `If-Match` and `sendUpdates=all`; only people who aren't on it yet are added), when the organizer lets guests invite others
(`guestsCanInvite`). If they don't, the PATCH is `409`; if Google refuses later, the row
records it and goes back to the organizer's guest list (a usage limit isn't a refusal: the
add is retried). A service token or MCP agent that adds people must send `sendInvites: true` too,
or the PATCH is `400` (`sendInvites: false` with new people is `400` for anyone). The flag isn't
stored. Removing someone is `400`, any other
field `403`, and `DELETE` is `403`: decline it in Google, or ask the organizer.

## Live updates from Google

Google tells the dashboard when one of the org calendars changes, so an answer or an edit
made in Google shows up within seconds instead of at the next five-minute pull. The sync loop
opens one push channel (`events.watch`) per calendar, each with its own random token, and
stores only the token's SHA-256. Channels last seven days; the loop renews one with less than
a day left, accepts both old and new for five minutes, then stops the old one at Google. A
change of `APP_URL` opens new channels at the new address. Disconnecting, or connecting another account, stops every channel
first (only the account that opened a channel can stop it).

`POST /api/hooks/google-calendar` receives the messages. It is public (no session; it skips
Cloudflare Access by exact path, see [Cloudflare step 4](deploy/cloudflare.md#4-let-ai-agents-through-on-their-own-paths)),
has its own rate limit (120 a minute per IP) and reads no body. It checks
`X-Goog-Channel-ID`, `X-Goog-Resource-ID` and `X-Goog-Channel-Token` against a current or
replaced channel, with constant-time comparisons. A `sync` message confirms the channel; an
`exists` message marks the calendar dirty, and the loop pulls it three seconds later (messages
in between share the pull). Any request that names a channel gets `204`, verified or not; one
without `X-Goog-Channel-ID` gets `400` and other methods `405`. The handler never calls Google
and changes nothing but two timestamps on a verified channel, so a forged message does
nothing. `GET /robots.txt` lets Google's sender (`APIs-Google`) reach the hook and asks every
other crawler to stay out.

Push is on when `APP_URL` is a public `https` origin and `ORG_CALENDAR_PUSH` isn't `off`.
Otherwise (a local or private address, or turned off) the five-minute pull carries on alone,
which is also the fallback for any message Google drops. The status endpoint reports
`push: {enabled, reason, channels: [{calendar, expiresAt, confirmed, lastMessageAt}]}`, where
`reason` is `off`, `local`, `failing` (Google refused the channel; retried with backoff) or
`unverified_domain` (Google answered "Unauthorized WebHook callback channel": see
[Google setup](deploy/google.md#live-updates)). It also reports `quotaLimitedUntil` while
Google's calendar usage limits hold writes back (any of them: every queued change waits an hour,
its emails too), and `inbox.lastImportAt`.

## Listing

`GET /api/orgcal/events?from=YYYY-MM-DD&to=YYYY-MM-DD&cal=internal,external,programs,events`
returns `{events,timezone}`. To is exclusive; ranges are at most 366 days. Org timezone is
America/Los_Angeles. Responses retain master IDs for editing; key displayed occurrences by
ID plus start time. Org createdAt/updatedAt timestamps are epoch milliseconds.

Each item carries `attendees` (everyone it invites, expanded from officers, teams, everyone
and addresses: `{email, userId, name, status}`, where `status` is the last answer Google
reported: `needsAction`, `accepted`, `tentative` or `declined`), `myStatus` (the caller's own
answer, or null when the meeting doesn't invite them), `origin` (`dashboard`, or `inbound`
for an invitation someone else sent) and `organizerEmail` (inbound only). **My meetings only** (`mine=1`) lists
items that invite the caller and deadlines without invitees. Those deadlines are for everyone.

## Moving a meeting between Internal and External

`PATCH /api/orgcal/events/{id}` with `calendarKey` moves a meeting between Internal and
External. The drain moves the Google event with `events.move` (`sendUpdates=none`, so guests
keep their invitation and get no email for the move itself), then patches it on the new
calendar with the new prefix; a time or place change in the same edit emails guests as any
edit does. If the move's answer is lost, the next try finds the event on the destination
and carries on; Google's cancelled stub on the source calendar is ignored. Moving to Events
or Weekly Programs is `403`.

MCP tools: orgcal_list, orgcal_create, orgcal_update, orgcal_delete, programs_list.
Service tokens call orgcal endpoints using calendar:read or calendar:write (includes read),
with normal token/user audit attribution. They cannot configure OAuth or modify programs.
Integration tests fake Google. Live OAuth, sharing and invitation receipt need the org
account's sign-in during integration QA.

## Calendar page (web)

`/calendar` (sidebar **Calendar**, under Events) shows all four calendars in one view, in the
viewer's time zone (Settings), weeks starting on Monday.

The look is "Ink and Paper": hairline grid lines, quiet headers, no frame around the grid, and
items as a soft tint of their calendar's hue with a coloured dot and dark text.

- **Top bar:** the month as the title, Today, ‹ ›, the **Week / Month / Agenda** pill
  and **Create**. Week is the default (Agenda on phones). The last view chosen is kept
  in this browser (`localStorage` `cseed-orgcal-view`); a `?view=` link still wins. The period
  lives in the URL (`?view=week&w=2027-03-08`, `?view=month&m=2027-03`), so links and Back work.
  A link to one item (`?id=`, as in Google event descriptions) moves to that item's week or month.
- **Left panel:** a floating card with a small month to jump to a date, **My meetings only**,
  one check circle per calendar (filled when shown, an empty ring when hidden; Weekly Programs
  and Events carry a lock) and three dashboard overlays from
  `/api/calendar/feed`: design deadlines, purchase deadlines and Buildspace check-ins. All are on
  by default; the choice is kept in this browser (`cseed-orgcal-toggles`). Overlays stay on this
  page and are never sent to Google; their circles are rings with a coloured check, and their
  items draw outlined in amber, green or neutral ink. Same-day
  overlay items from one source collapse into one entry ("Weekly check-in due (10)"). The Google
  sync state is a line at the foot of the panel.
- **Folding the panel:** its collapse button folds it to a thin floating rail. The rail keeps a
  button to open it again, a date picker, **My meetings only** and one colour circle per calendar, so what shows can still change. The state is kept in this browser
  (`cseed-orgcal-rail`). The rail runs to the bottom of the window. Below 1100px wide the panel starts folded.
- **Week:** the whole day, 0:00 to 24:00, in a pane that shows about twelve hours and scrolls
  under sticky date headers and the all-day band (all-day meetings and tentative ranges, dashed,
  "Tentative ·"). Each header is a small weekday over a big number; today's is in a disc. The
  zone ("PT") sits above the hour column. It opens, and **Today** returns, with the now-line a
  third of the way down; a week without today opens at its earliest start, or 8 AM. Overlapping
  meetings **cascade**: each later one steps right of the one still running and sits on top, with
  a page-coloured edge, so every title stays readable. **Month:** up to three items a day, then
  "n more" (opens that week; the remembered view stays). A range of several days is one bar
  across each week row. **Agenda:** a day strip with dots on busy days over the week's
  items, day by day (start and end on the left, the place under the title); picking a day
  scrolls to it.
  A timed item that crosses midnight is on every day it touches: the week draws each day's part,
  later days say "Until 2 AM" or "All day" in place of the start time.
- **Phone:** two header rows: the month, Today and **+**, then the view pill, ‹ › and the
  **Calendars** button, which opens the panel as a bottom sheet. It opens on the **Agenda**; swipe
  the day strip for another week. **Week** shows three days at a time beside fixed hours, opens on
  the picked day (or today) and scrolls sideways. **Month** (`MonthPhone`) shows a dot per item,
  up to three a day, and lists the picked day's items under the grid; swipe it for another month,
  and **+** starts on the picked day.
- **Create:** click an empty week slot for an hour, drag down a day for any length (30-minute
  steps), click a month day, or press **Create** and pick **Event**. Each opens the same small draft card beside the
  draft block: a large title, then rows of chips for date and time, repeat and all day, the
  calendar, guests (**Add guests or a subteam**: subteams, officers from `/api/lookups` and typed
  emails), the place, notes (the rich text description) and **Email invitations** (on by default). **More options**
  holds **No set date yet** and reminders. The editor closes only from Close, Cancel or Save, so
  Esc or a stray click never loses what was typed. Slot
  clicks and drags are pointer only; keyboard users press **Create** or a month day's number (a
  button named "New meeting on <date>"). `?new=` carries the draft (`2027-03-10T14:00-15:30`).
  An end earlier than the start is on the next day, as on the Events page, and the form says so;
  a meeting that ends on any other day shows its own **End date**.
- **Create** starts on today within the displayed week or month, otherwise on its first day.
  The phone month uses the selected day.
- **Deadline / task:** **Create** → **Deadline / task** (`?new=YYYY-MM-DD&kind=deadline`) opens a smaller
  card: what is due, one **Due** date, the calendar and notes, with reminders under **More
  options**. Add officers, subteams or email addresses when creating or editing a deadline.
  Invitations default on for new deadlines with guests. Edits keep the saved setting.
  A deadline without guests sends no invitations. It shows on its day with a flag in place of the dot, reads
  "Due" in the agenda and its card, and has no answer buttons.
- **Open an item:** a compact card beside it (Google Calendar style), or a bottom sheet on a
  phone. No side drawer. It shows the title, time and repeat, calendar, location, the start of the
  description, the guests with their answers, and icon buttons: Edit and Delete (Internal and
  External meetings), Copy link, Open in Google Calendar (when synced; not on outside invitations) and Close. Esc, Close or a
  click outside closes it and focus returns to the item. Edit turns it into the editor in place.
  Invited officers answer **Going / Maybe / Not going** from the card ([officer delivery modes](#officer-delivery-modes)
  has the rules); on a phone the three are one segmented pill. Invitations from outside the club
  are answered in Google.
- **Editing:** a repeating meeting is edited as a series from any occurrence: the editor shows the
  series' own date and times (`seriesStartsAt`/`seriesEndsAt`) and says when it starts. Only
  changed fields are sent; a new time applies to every occurrence on the series' original date.
  The date field is locked; **Move series start** unlocks it, warns that earlier occurrences are
  removed, and only then is `moveSeriesStart` sent. Weekly Programs and Events items are
  read-only and link to their source ("Open program" / "Open event"); `?edit=` on a locked item
  does not open the editor. Delete asks first.
- **States:** loading and error use the shared states; an empty period (counting only the days
  on screen) offers Create. Every role sees the sync line from the calendars response's
  `googleConnected`/`syncProblem` flags: not connected or revoked (meetings save here, but
  nothing reaches Google and no invites go out), or connected with a failed last sync.
  With **Manage connections** it links to the card in Settings → Google accounts; everyone else reads
  "Ask someone with Manage connections to connect Google Calendar" (or "tell someone with
  Manage connections" for a failing sync).

### Settings → Google accounts → Club calendar (Manage connections)

Someone with **Manage connections** connects the dedicated org Gmail once, from a row in
**Settings** → **Google accounts** (`/settings#org-calendar`, `ui/views/OrgGooglePanel.tsx`; other officers don't see it). It reads
`GET /api/settings/org-google/status` and shows one of:

- **Not configured** (`configured:false`): the row sends them to Connections for the Google OAuth
  client, and there is no Connect button. **Setup details** below has the rest: set `GOOGLE_OAUTH_CLIENT_ID` and
  `GOOGLE_OAUTH_CLIENT_SECRET` and register `APP_URL/auth/org-google/callback` as a redirect
  URI ([configuration](configuration.md)).
- **Not connected:** **Connect**, a plain link (navigation, not a fetch) to
  `GET /api/settings/org-google/connect`. Google consent returns to
  `/settings?orgGoogle=connected|failed|scope_required|not_configured`, which opens this
  panel, and it says once what happened. A grant without the calendar scope is revoked at Google,
  unless the connected calendar or Drive uses the same account, or that can't be read
  (`scope_required_shared`); `scope_required_kept` means Google didn't confirm it. When another account was replaced, its grant follows
  the same rule, and `connected_shared` or `connected_kept` says that it stays.
- **Connected:** the account email and **Disconnect**, behind a confirmation dialog
  (`DELETE /api/settings/org-google`; local meetings and the Google calendars are kept). The
  grant is revoked at Google, best effort, unless Drive uses the same account;
  `grantKept: true` in the answer means it may remain, and the panel says where to check.
- **Needs attention** (`needsReconnect` or `lastSyncError`): a warning with the error text and
  **Reconnect** (the same consent link), with Disconnect still available. Reconnect also creates
  a calendar deleted in Google again.

Tests: `web/tests/settings-org-google.spec.ts` mocks the status for each state (a dev server has
no org account) and checks the real status loads. Screenshots (`settings-org-google-*.png`):
[org-calendar at v1.1.1](https://github.com/cseed-org/officer-dashboard/tree/v1.1.1/docs/evidence/org-calendar).

Code: `web/src/pages/calendar.astro` → `ui/pages/CalendarPage.tsx` → `ui/views/calendar/*`
(`CalendarView`, `CalendarPanel`, `WeekGrid`, `MonthGrid`, `MonthPhone`, `AgendaView`, `ItemCard`, `MeetingForm`,
`MiniMonth`), the card shell `ui/components/calendar/AnchoredCard.tsx`, styles in
`styles/org-calendar.css`, and pure helpers in `lib/orgcal.ts` and `ui/components/calendar/layout.ts`
(`cascade`, span clipping, bucketing). The Events page keeps its own `MonthView`/`WeekView` and
`styles/calendar.css`. Tests: `web/tests/calendar.spec.ts` (phone, tablet, desktop) and the "org
calendar" cases in `tests/unit.spec.ts`. Screenshots at v1.1.1:
[org-calendar](https://github.com/cseed-org/officer-dashboard/tree/v1.1.1/docs/evidence/org-calendar),
[calendar-redesign](https://github.com/cseed-org/officer-dashboard/tree/v1.1.1/docs/evidence/calendar-redesign) and
[calendar-polish](https://github.com/cseed-org/officer-dashboard/tree/v1.1.1/docs/evidence/calendar-polish).

## Retired personal sync

Before 0.21 each officer could connect their own Google Calendar, or get `.ics` emails, and
the dashboard copied every club Event into it. 0.21 replaces both with invitations from the
org account. At startup and hourly the server revokes each stored personal grant at Google,
deletes it and audits `calendar.google_retired` (`{accountEmail, revoked}`). When the club
calendar or Drive uses the same Google account, or the grant's account is unknown, it is only
deleted (`accessKept: true`): a revoke would end their access too. A revoke that
fails is retried hourly and the grant is deleted anyway after a week. Nothing is deleted from
anyone's calendar and no cancellations are sent, so **people who used the old sync may see
upcoming Events twice until those dates pass** (the old copy, and the invitation). They can
delete the old copies. Settings shows them a one-time notice saying so.

The table of those grants, `google_calendar_tokens`, stays until no install can still hold an
unrevoked one: an install can skip versions, and a grant dropped before it is revoked stays alive
at Google. The other retired tables, `calendar_deliveries`, `calendar_outbox` and
`calendar_emails`, are kept with it and go in the same later migration. Only older migrations
still read them.


## Officer delivery modes

Invites is the default. CSEED calendar is off unless the server sets
`ORG_CALENDAR_PERSONAL_MODE=1`. While it is off, Settings and onboarding offer only
invites, the Officer calendars section is hidden, `PUT /api/me/calendar` refuses
`mode: calendar` with 409 (switching back to invites still works) and the sync loop
skips officer calendars and copies. `GET /api/me/calendar` reports it as `calendarModeAvailable`.

When it is on, during onboarding (the Calendar and widgets stage) and in Settings >
Calendar, officers choose **Email invites** (Invites) or **Your own CSEED calendar** (CSEED calendar). Invites uses their calendar email
(or account email) as a guest. CSEED calendar uses an org-owned secondary calendar named
`CSEED – First Last`, shared to that address with **See all event details** (`reader`).
It appears under Other calendars; no invitation or sharing emails go to the officer.

Google refuses a secondary calendar as an event guest, so calendar-mode officers are not
on the org event. Their answers are stored under a dashboard-only address
(`<user id>@officer-calendar.invalid`) that never reaches Google. Instead the sync loop
imports a copy of every club meeting, program and Event they are invited to onto their
CSEED calendar (`org_cal_copies` maps event, moved occurrence, officer and copy). Import
by `iCalUID` makes a private copy: nobody is notified and nothing is added to
guests' calendars. The destination CSEED calendar organizes the copy, which keeps the
org event's guests and their answers. Its description lists who is
going (External meetings included, since only the officer sees the copy). A recurring
series is one copy; each occurrence moved in Google or by a program exception gets its own
copy and is excluded from the series, and cancelled ones are excluded. Dates added in Google
(`RDATE`) are in it, and it is updated until the last of them is over. Copies are written
only when their content or answers change, at most 60 writes a pass, and never during a
quota holdback. They are deleted when the officer is uninvited, the event is deleted or
the officer switches back to invites; offboarding leaves them until the calendar is
deleted. If Google answers 400 to a copy and accepts it without guests, that copy alone is
written without guests and its description block lists the answers (logged); other copies
keep theirs. The dashboard-only address is never shown: the API and generated guest lists
use the officer's name or email. Copies of past meetings are kept.
Meetings organized outside the club still invite the officer's email. Until the calendar
is ready the officer gets no copy, and never an email instead.

Settings shows Creating, Ready or Problem. Manage connections also grants an Officer
calendars section in Settings listing delivery modes and health, with Repair and Refresh.
Repair schedules a reconcile; it cannot bypass Google's quota holdback. The sync loop
reconciles changes each minute and checks calendar existence, name and reader access daily.
It recovers ambiguous creates by a calendar description marker (audited as
`calendar.recovered`), repairs missing ACLs or calendars, renames on name changes, and
removes the previous share before re-sharing an address change. Failed work keeps durable exponential retry state (one minute to one hour).
The connected account's subject binds ownership, so a replacement account never mutates
calendars created by a previous account.

Switching modes queues attendee swaps on upcoming org-owned meetings (including recurring
series and Events/program projections): the email guest is removed or added, and the
latest answer is carried over. These changes use `sendUpdates=none`, including on retry; ordinary email-guest
invitation policy remains unchanged: an edit guests should hear about that is sent together
with an answer or a switch still emails them. Past meetings are left alone.

Invited officers can choose Going, Not going or Maybe on an org-owned meeting's detail card.
The chosen button shows as pressed once the server has saved it ("Saving…" until then), and the
request is sent with `keepalive`, so leaving or reloading the page right away keeps the answer.
`POST /api/orgcal/events/{id}/rsvp` accepts `accepted`, `declined` or `tentative`; the
current officer alone can answer, and only if invited. Answers travel through the durable
org outbox, preserve other guests and use conditional writes. A calendar-mode officer's
answer updates the org event's guest list block, then their copy, in the same sync pass.
Generated descriptions link to `/calendar?id=...`. Outside-organized inbound meetings
continue to be answered in Google Calendar.

Offboarding schedules unsharing on the next sync pass, then deletion 30 days after the
recorded offboarding time. Google's availability and quota may delay either operation.
The daily reconcile deletes due calendars; `calendar.unshared` and `calendar.deleted` audit
both steps. Other actions include `calendar.created`, `calendar.shared`, `calendar.renamed`,
`calendar.mode_changed`, `calendar.repair_requested` and
`orgcal.rsvp_changed` (address changes retain `calendar.email_changed`). Reactivation
before deletion cancels the deadline and restores access when calendar mode is selected.

### Operator live check before enabling

Copies need a live Google check. Keep `ORG_CALENDAR_PERSONAL_MODE` unset until it
passes. (The first design invited the secondary calendar as a guest; its check failed
with HTTP 400, which led to copies.)

On an operator-controlled host with the connected org account's database, OAuth settings
and token sealing key configured, build a dev binary and run:

```sh
cd server
go build -tags dev -o ../calendar-check ./cmd/dashboard
../calendar-check calendar-copy-check
```

Use the same DB_PATH and secret-file settings as the connected instance. The command
creates a temporary calendar, imports a copy through the same code as the sync with two
guests (the org account and `copy-check@example.com`) and their answers, reads the answers
back (or the description fallback if Google refuses guests), updates one and reads it
again, checks for 15 seconds that the copy did not reach the org account's own calendar,
then deletes the copy and calendar. It prints plain PASS/FAIL lines and exits nonzero on
failure, including cleanup failure. Google errors include the message, reason and field when available. It invites no officer. The production binary refuses
the command. Tests run it against fake Google only; startup and
the sync loop never run it. If it fails, keep officers on Invites and investigate
before rollout. Verify the shared calendar appears under Other calendars during operator QA.
