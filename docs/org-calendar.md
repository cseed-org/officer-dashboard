# Organization calendar

One Google account belongs to the club and holds four calendars: Internal Meetings, External Meetings, Weekly
Programs and Events. Officers edit Internal and External meetings at `/calendar`. Programs and Events are locked,
also for tokens and agents: they are edited at their source (`sourceHref`). Everyone is reached by Google
Calendar invitation, at their account email or the address they set in **Settings → Calendar**, which can't be
another active officer's (409). The calendars themselves are not shared with officers: at least once a day the sync
removes any officer's read access to them, also when it was given by hand. Owners and other people keep theirs.

[Google setup](deploy/google.md) connects the account. [Home calendar](calendar-widget.md) is a separate feed.

## Connecting the account

[Google setup, step 3](deploy/google.md#3-org-calendar) has the steps, and what disconnecting or changing the account
[does to the calendars and to the access](deploy/google.md#org-calendar-invitations).

- While nothing is connected, meetings are saved here and no invitation goes out.
- Reconnecting the same account also creates calendars that were deleted in Google again. After a change of account, the
  old calendars stay in Google.
- A sign-in without the calendar scope revokes that grant too. An access is also left alone when the dashboard can't
  read whether another connection uses the account.
- `GET /api/settings/org-google/status` (**Manage connections**) has the account, `needsReconnect` and
  `lastSyncError`. Every officer and calendar token gets two booleans from `GET /api/orgcal/calendars`:
  `googleConnected`, and `syncProblem` for a sync that fails, a meeting waiting to be sent again, or a revoked
  grant. A calendar ID doesn't show that sync is live, because it stays after a disconnect.

## Meetings

A meeting has a title (at most 200 characters), description (10,000), location (500), start and end, invitees (200)
and up to 5 reminders. Text imported from Google may be longer: a limit applies only to text an edit changes. No
Meet link is created. The time zone is America/Los_Angeles.

- **Invitees** are `{kind, ref}` with kind `user`, `subteam`, `email` or `all`. Everything but an email follows the
  active officers.
- **Tentative** meetings have `startsAt: null` and an inclusive `tentativeFrom`/`tentativeTo`. They can't repeat:
  send `rrule: null` with the range to make a series tentative. Google shows an all-day `[Tentative]` entry, so a
  typed title that starts with `[Tentative] ` is a 400. Setting a date replaces the same Google event.
- **All-day** meetings use dates, with an exclusive `endsAt`.
- **Deadlines** (`kind: "deadline"`) are one all-day date and never repeat. Without invitees they are everyone's.
  `done` is sent alone in a PATCH and changes neither the invitations nor waiting updates. A deadline that someone
  gives a time, several days or a repeat in Google becomes a meeting.
- **Moving** a meeting between Internal and External is a PATCH of `calendarKey`; guests get no email for the move.
  Moving to Events or Weekly Programs is 403.

### Who gets an email

`sendInvites` is stored on each item. While it is on, Google emails guests about an invitation, a cancellation, and a
change of title, time, place, repeat or guest list. A new description or reminder emails nobody.

- People default to `true`. Service tokens and agents default to `false`, and their update of a meeting or
  deadline that leaves `sendInvites` out turns it off, unless it changes only `done`.
- On Events and Weekly Programs only `invitees` and `sendInvites` can be written here. While emails are on, a
  token or agent that sends `invitees` must send `sendInvites` too (else 400). `false` also silences later changes
  and cancellations until someone turns it on.
- Turning it on for a meeting already in Google emails its guests once, unless they were told everything.
- An Event that is a draft or tentative invites nobody. One that goes back to tentative loses its guests until it
  has a date again.
- Meetings made in Google are imported with `sendInvites: false`.

**Agent tools that can email guests.** No other calendar or event tool does.

| Tool | Emails guests when |
| --- | --- |
| `orgcal_create` | it sends `sendInvites: true` |
| `orgcal_update` | it sends `sendInvites: true` and changes something guests are told about, or they were never told. This includes [adding people to an outside invitation](#invitations-sent-to-the-org-account) |
| `orgcal_delete` | the meeting's `sendInvites` is on: **every guest gets a cancellation**. To delete quietly, first send `orgcal_update` with `sendInvites: false` |
| `create_event` | it makes the event as `published` or `completed`, with a date that is not over. It invites every active officer. A draft (the default) or a cancelled event emails nobody |
| `update_event` | the event's `sendInvites` is on, as it is from the start, and the edit publishes it, changes its name, time or place, cancels it, or makes it a draft or tentative again. Reopening a cancelled event can invite every guest again |
| `delete_event` | the event's `sendInvites` is on and it isn't a draft or tentative: guests get a cancellation |
| `import_event_csv` | the file makes a new event that isn't over, or a guest list publishes a draft |

The event tools have no `sendInvites`. **To keep an event quiet**, silence its calendar item, `event-<event id>`, while it
is a draft. A draft invites nobody, and the setting stays when the event is published:

1. `create_event` without a `status`, which makes a draft.
2. `orgcal_update` for `event-<event id>` with only `sendInvites: false`.
3. Publish it with `update_event`, or import the CSV into it.

Before changing or deleting an event that is already published, do step 2 first.

A cancelled event has no calendar item (404) until it is reopened. Reopen it as a draft with `update_event`, then do steps
2 and 3. Unless it was silenced before, the reopening itself can still email its earlier guests, because it takes them off
the item; it invites nobody.

**Who the guests are.** Events invite the officers, and programs the teams someone picked. People outside the club get
these emails only as `email` invitees, on any calendar, or as guests of an outside invitation. Three more tools email
builders and mentors, through SMTP: `invite_launchpad_builders`, `invite_launchpad_mentor` and `resend_launchpad_invite`.

### Repeating meetings

- `rrule` is one line: `RRULE:FREQ=DAILY|WEEKLY|MONTHLY`, with optional `INTERVAL=1..52`, `BYDAY` (weekly only) and
  one of `UNTIL` or `COUNT=1..500`; anything else is 400. The start must fall on a `BYDAY` day, also after a move.
  Monthly skips months without that day. Local time holds across daylight saving.
- Rules pulled from Google may be richer: yearly, removed dates (`EXDATE`), added dates (`RDATE`), or added dates
  alone (`rrule` null with a `seriesStartsAt`). They are kept and shown. `rrule: null` drops both kinds of dates,
  except on an event that repeats by added dates alone.
- Occurrences share the series' `id`; tell them apart by ID and start. Edit against `seriesStartsAt` and
  `seriesEndsAt`. A changed time applies to the whole series on its original date. Only `moveSeriesStart: true`
  moves the first date, and that removes earlier occurrences. For a series whose occurrences last 24 hours or more,
  `endsAt` alone is the end of the first one.
- When a series moves, its added and removed dates move by the same days. When there is no single shift of up to
  two weeks, they stay, so a removed meeting can be on again; no other meeting is cancelled.
- An added date invites nobody by itself. Once the last regular date is over, add a new team member by hand.

### Answers

Officers answer **Going**, **Maybe** or **Not going** on the card, or in Google. Only the invited officer can
answer, from their own browser session: tokens and agents are refused. A push from here keeps every guest's
answer.

### An event's notes on the calendar

The entry of an event carries its notes, which are for officers.

- With a guest who is no active officer (an `email` invitee), the entry has no notes for anyone. Officers' own
  copies keep them. They return when that guest is removed.
- Google takes 8,192 characters. Longer notes are cut there and end with a link to the event; the dashboard keeps
  all of them, and Google's text never comes back.
- Service tokens read `/api/orgcal/events` without the notes.
- **A calendar an owner shared by hand in Google with someone outside the club shows them the notes too.** Share
  Events with officers only.

## How it syncs

- A save and its queued push commit together. The push follows, and is retried after 1 minute up to 1 hour. Event
  IDs are fixed, so a retry never makes a second copy.
- A meeting that Google refuses waits alone. A failing token, network, queue or calendar stops the pass and backs
  off the whole sync.
- Google is read every five minutes. Edits and deletions of Internal and External meetings come back here, unless
  a change here is still waiting: that one wins. A queued refresh of the guest list doesn't count as one. Locked
  calendars never import: a change made there is overwritten, and an extra event is removed.
- A guest added in Google becomes an `email` invitee. Removing one person of an invited team there replaces the team
  with the addresses that are left, which no longer follow it: new members of the team aren't invited. The same goes for
  `all`. To repair it, edit the meeting here: remove those addresses and invite the team again. That invites the removed
  person again too, and emails guests when the guest list changes and `sendInvites` is on.
- **A calendar deleted in Google** is named in `lastSyncError`; the others go on. The error can be temporary, so
  only a person can have it made again, with **Reconnect**. Its meetings are sent again and guests of upcoming
  ones that send invitations are invited again. Changes made in Google to single occurrences are lost.
- At a Google usage limit every queued change waits an hour, its emails too (`quotaLimitedUntil`).

## Invitations sent to the org account

When a partner invites the club's address, the meeting is imported as an External meeting (`origin: "inbound"`).
This needs [a setting in Google](deploy/google.md#org-calendar-invitations). Guests the dashboard knows by any of
their addresses become officer invitees.

The organizer owns it. Their changes overwrite it, and it disappears when they cancel or take the club off the
guest list. Here you can only:

- file it under Internal or External (nothing changes in Google);
- add people, when the organizer lets guests invite others (else 409). The organizer's event emails them, so a
  token or agent must send `sendInvites: true`, and `false` with new people is 400 for anyone. If Google refuses
  later, the guest list goes back to the organizer's.

Removing someone is 400. Any other field, and deleting, is 403. Answer or decline it in Google.

## Live updates from Google

Google notifies `POST /api/hooks/google-calendar` when a calendar changes, and the dashboard reads that calendar
within seconds. [Google setup](deploy/google.md#live-updates) has what it needs and how to turn it off. The
five-minute read goes on either way and catches whatever Google drops.

- The hook is public. It checks the channel's ID, resource and secret token (stored as a hash) and only marks the
  calendar for reading, so a forged message does nothing. It answers 204 whether or not the channel is known.
- Channels last seven days and are renewed in the last one. Disconnecting stops them.
- The status endpoint's `push.reason` is `off`, `local`, `failing` (retried) or `unverified_domain`.

## API and agents

`GET /api/orgcal/events` takes `from` and `to` (exclusive, at most 366 days apart), `cal`, and `mine=1` for items that
invite the caller plus deadlines without invitees. Each item has `attendees` with their answers, `myStatus`,
`origin` and `organizerEmail`. `createdAt` and `updatedAt` are epoch milliseconds.

Service tokens need `calendar:read` or `calendar:write`, which includes reading. They can't connect Google or change
programs. The agent tools are `orgcal_list`, `orgcal_create`, `orgcal_update`, `orgcal_delete` and `programs_list`.

## Calendar page (web)

`/calendar` shows the four calendars in the viewer's time zone, weeks starting on Monday, as **Week**, **Month** or
**Agenda** (the default on phones). The code is in `web/src/ui/views/calendar/`, with helpers in
`web/src/lib/orgcal.ts`.

- The URL holds the period (`?view=week&w=2027-03-08`, `?view=month&m=2027-03`) and the open item (`?id=`). `?new=`
  starts a draft (`2027-03-10T14:00-15:30`, or a date with `&kind=deadline`). The last view, the shown calendars and
  the folded panel are remembered per browser.
- The panel also overlays design deadlines, purchase deadlines and Buildspace check-ins from the Home feed. These
  are never sent to Google.
- The editor closes only by Close, Cancel or Save, so a stray click never loses typed text. It sends only changed
  fields.
- Dragging on the grid needs a pointer. By keyboard, use **Create** or a day's number in Month.
- **Move series start** unlocks a series' date and warns that earlier occurrences are removed.
- Every officer sees whether Google is connected and syncing. People with **Manage connections** get a link to
  Settings; the rest are told whom to ask.

## Officer delivery modes

**Email invites** is the default. The second mode, **Your own CSEED calendar**, exists only with
`ORG_CALENDAR_PERSONAL_MODE=1`. Without it, Settings and onboarding offer invites only, `PUT /api/me/calendar` refuses
`mode: calendar` (409), and officer calendars aren't synced.

In that mode the club account owns a calendar `CSEED – First Last`, shared read-only with the officer.

- Google can't invite a calendar, so the sync puts a private copy of each item that invites the officer on it.
  Nobody is notified. The officer is not on the org event, and their answer is kept under a dashboard-only address
  that Google never sees.
- Until the calendar is ready the officer gets no copies, and no email instead. Meetings organized outside the club
  still invite their email.
- A copy goes when the officer is uninvited, the item is deleted or they return to invites. Copies of past meetings
  stay. At most 60 are written per pass. If Google refuses a copy with guests, that copy lists the answers in its
  description instead.
- Switching modes changes the guest lists of upcoming meetings and keeps the answers, without emails. Past meetings
  aren't touched. An edit the guests should hear about still emails them, even when it is sent in the same push.
- The calendars are checked daily: a missing one, its name or its sharing is repaired. **Settings → Officer
  calendars** (**Manage connections**) shows their health and has **Repair**, which can't bypass a Google usage limit.
- When an officer is deactivated, the calendar is unshared on the next pass and **deleted 30 days later**.
  Reactivating them before that cancels it.
- Calendars made by an earlier club account are never changed.

### Operator live check before enabling

Keep `ORG_CALENDAR_PERSONAL_MODE` unset until this passes. On a host you control, with the `DB_PATH` and secret files
of the connected instance:

```sh
cd server
go build -tags dev -o ../calendar-check ./cmd/dashboard
../calendar-check calendar-copy-check
```

It makes a temporary calendar in the club account, writes, updates and reads a copy, checks that the copy doesn't
reach the account's own calendar, and deletes both. It invites no officer. It prints PASS or FAIL lines and exits
nonzero on any failure, cleanup included. The production binary refuses the command. If it fails, keep officers on
invites. Afterwards, check that a shared calendar appears under **Other calendars** in Google.

## Retired personal sync

Installs from before 0.21 may hold officers' own Google Calendar grants. At startup and hourly the server revokes
and deletes each one, and audits `calendar.google_retired`. A revoke that keeps failing is given up after a week. When
the club calendar or Drive uses the same Google account, or the grant's account is unknown, the grant is only
deleted (`accessKept: true`).

Nothing is removed from anyone's calendar, so **upcoming Events can show twice until they pass**; officers can delete
the old copies. The table `google_calendar_tokens` must stay until no install can still hold an unrevoked grant,
because a grant dropped unrevoked stays alive at Google. `calendar_deliveries`, `calendar_outbox` and
`calendar_emails` go in the same later migration.
