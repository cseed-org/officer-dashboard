# Home calendar

The Calendar widget shows your invitations from [Calendar](org-calendar.md#calendar-page-web),
club events, calendar deadlines, design and purchase deadlines,
and Buildspace weekly and mentor check-ins. It appears in the default Home layout and can be added
to existing layouts through **Edit home → Add widget**. The default keeps Links,
Recent events and every other dashboard widget. Calendar starts at 4×2 between
the stat tiles and Recent events/Budget, adding two full-width rows so the desktop
grid stays a complete 4×7 rectangle. Widgets added from the gallery start at 2×2.
Drag a resize grip or use Shift+arrow keys to move between Calendar’s 2×1, 2×2
and 4×2 sizes.

## Views and options

| Size | Automatic view |
| --- | --- |
| 2×1 | Compact current week, Monday–Sunday |
| 2×2 | Expanded current week, Monday–Sunday |
| 4×2 | Six-week month grid |

The current widget has a fixed display for each size: there are no view, source, colour,
weekend, subscribe or add-event controls. Phone month cells use dots instead of item chips.
Each day shows as many chips as fit. Select **+n** or a dotted phone date to open
a scrollable list of every item that day. Select an item to open its details. Hover or
focus a chip to see its time, location or deadline, optional detail, source, detail link and
Luma link; Escape closes the details card. Timed chips include a compact start time (for
example, **6p Hack Night**). Event, design, purchase and Buildspace links open their existing
detail pages. Existing ICS email delivery and Google Calendar settings remain under Settings;
they are invitation delivery rather than a public ICS subscription URL, and no such feed exists.

Home uses Calendar’s **My meetings only** filter for organization items, including
invitations you haven’t answered and deadlines without invitees. Shared feed items
remain visible. A club event or deadline in both sources appears once, with its
original feed link. Recurring meetings link to the selected occurrence.

Date-only deadlines stay on their calendar date. Events follow the effective time
zone in Settings, including events spanning midnight and daylight-saving changes.
The widget hides cancelled events. Draft events stay on it, marked **Draft** before the
title, but not in its count or "next:".

## API

- `GET /api/calendar/feed?start=2026-11-01&end=2026-12-01&sources=events,design`
  returns items tagged by source and type, their local detail href and optional
  location/Luma URL, plus the effective time zone and source registry metadata.
  The end date is exclusive; the range must be 1–93 calendar days.
  Every officer gets events, calendar deadlines, design and purchase deadlines, and Buildspace weekly and mentor check-ins by default. Absences stay off. An empty sources value (or `none`) selects none. The current Home widget omits `sources`, and neither it nor this default selection applies the saved options below.
- `GET /api/orgcal/events?from=2026-11-01&to=2026-12-01&mine=1` supplies personal
  calendar items. Home requests the six displayed weeks plus one day on each side
  for Pacific time boundaries, then clips each span to the visible dates.
- `GET /api/me/calendar-widget` returns the user's saved options for API clients.
- `PUT /api/me/calendar-widget` replaces options with
  `{view, colourBy, showWeekends, sources: string[]}`. The original
  `events`/`design` boolean request format remains accepted for older clients.
  Writes are audited and do not replace Home layout preferences.

SQLite filters before returning data. Expression and date indexes support the range
queries. The widget caches a bounded set of ranges for 60 seconds, keyed by range and time zone
for each viewer and purchase approval permission level. If one source fails, the other stays visible
and Retry reloads both.

## Adding a feed source

The server extension point is `store.CalendarSources` in
`server/internal/store/calendar_feed.go`. Add one `CalendarSource` entry with a
stable ID, label, icon, hue, and loader:

```go
{ID: "future-source", Label: "Future dates", Icon: "check", Hue: "teal",
 Load: loadFutureCalendarDates}
```

The loader receives a context, queries, and `CalendarRange` containing UTC Start/End,
local FirstDate/EndDate (exclusive), and the signed-in UserID. Filter in SQL before
returning, and respect the source’s access policy for personal information. Return `CalendarItem`
values with stable ID, type, title, local detail Href, and either Date (a date-only
deadline) or StartsAt/EndsAt (ISO instants). Location and LumaURL are optional.
The dispatcher assigns Source; the API normalizes timed items' Date and sorts
the merged result. Loaders are called only for selected sources.

Registry metadata is returned even when every source is hidden. It drives source
validation, item colours/icons and popover source labels. Current icon hints are calendar,
pen, wallet, user and check; other values use a calendar fallback. Hues use the existing
blue/amber/teal/coral/violet/green tokens. Default feeds include entries without
`DisabledByDefault`. Saved options do not change the current Home widget's
feed; API clients opt into other sources with `sources=`. Optional `Detail` text on an item
appears in the popover (for example an amount and status).
Register entries once during startup; do not mutate the registry while serving
requests.

The **Calendar deadlines** source (`org-deadlines`) links each deadline to its item on Calendar.
Calendar loads these through the organization calendar, so they appear once.
Completed calendar deadlines, delivered design requests and completed check-ins stay visible
with a **Done ·** label. Open a calendar deadline to mark it done or reopen it.

**Purchase deadlines** (`purchase-deadlines`, wallet icon, green) shows requests with a
`needed by` date. Only the requester and purchase approvers see drafts. Denied and
cancelled requests stay hidden. Bought, reimbursed and closed requests show **Done**.
Each item shows the title, request number, amount and status and links to the request
detail. See [Purchase deadlines](purchase-deadlines.md). Buildspace absences require an explicit `sources=` request. See [Buildspace calendar policy](buildspace.md#home-calendar-sources) for dates, visibility and note redaction.

Calendar settings and date indexes use migration **0016_calendar_widget.sql**,
after dashboard-ux’s **0015_dashboard.sql**. The purchase-deadline index is
**0018_purchase_deadline.sql**.

## Current limits

General officer availability has no data model. Buildspace absences are separate cohort records. Existing Google/ICS integration sends club events out and does not read
personal subscriptions. Those sources need separate data support before they can
appear here. No external calendar credentials or network calls are introduced.
