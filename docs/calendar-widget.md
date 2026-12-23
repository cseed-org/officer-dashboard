# Home calendar

The Calendar widget on Home shows the viewer's own invitations from [Calendar](org-calendar.md#calendar-page-web), with
club events, deadlines and Buildspace check-ins. The code is in `web/src/ui/widgets/calendar/`.

## Views

| Size | View |
| --- | --- |
| 2×1 | Compact current week, Monday–Sunday |
| 2×2 | Expanded current week, Monday–Sunday |
| 4×2 | Six-week month grid |

There are no view, source, colour, weekend, subscribe or add-event controls. The default Home layout has it at 4×2; from the
gallery it starts at 2×1, its smallest size.

- Items from the organization calendar follow **My meetings only**: invitations, answered or not, and deadlines without
  invitees. An event or deadline that is in both sources shows once, with its feed link.
- Date-only deadlines stay on their date in every time zone. Timed items use the viewer's time zone.
- Cancelled events are hidden. Drafts are marked **Draft** and left out of the count and "next:".
- Finished items stay, marked **Done ·**. A repeating meeting opens at the chosen occurrence.
- Chips that don't fit are behind **+n**. Phone months show dots; picking a date lists all its items.
- If one of the two sources fails, the other stays visible and **Retry** reloads both.

## The feed

`GET /api/calendar/feed?start=2026-11-01&end=2026-12-01&sources=events,design` returns the items, the time zone and the list
of sources. `end` is exclusive and the range is 1–93 days. Without `sources` it has every source that is on by default; an
empty value or `none` selects none.

| Source | Shows |
| --- | --- |
| `events`, `design`, `org-deadlines` | club events, design deadlines, calendar deadlines |
| `purchase-deadlines` | requests with a `neededBy` date, with number, amount and status. Drafts show only to their requester and to **Approve purchases**. Denied and cancelled requests are hidden; bought, reimbursed and closed ones are **Done** |
| `buildspace-weekly`, `buildspace-mentor`, `buildspace-absences` | see [Home calendar sources](launchpad-cohorts.md#home-calendar-sources); absences are off by default |

`GET` and `PUT /api/me/calendar-widget` keep options for API clients only. They change neither the widget nor the feed's
defaults. The widget keeps ranges for 60 seconds, keyed by range and time zone for each viewer and their
**Approve purchases** permission.

## Adding a feed source

Add a `CalendarSource` to `store.CalendarSources` in `server/internal/store/calendar_feed.go`:

```go
{ID: "future-source", Label: "Future dates", Icon: "check", Hue: "teal",
 Load: loadFutureCalendarDates}
```

- The loader gets a `CalendarRange`: UTC `Start` and `End`, local `FirstDate` and exclusive `EndDate`, `UserID`, and
  `Director`, which means the viewer holds **Approve purchases**. Filter in SQL, and **apply the source's own access rule there**: the feed adds none.
- Return a stable ID, type, title, local `Href`, and either `Date` or `StartsAt`/`EndsAt`. `Location`, `LumaURL` and `Detail`
  are optional. The API sets the source and sorts.
- IDs stay stable, because clients name them in `sources=`. `DisabledByDefault` leaves a source out unless it is named.
- Icons are calendar, pen, wallet, user and check. Hues are blue, amber, teal, coral, violet and green.
- Register sources at startup and never change the list while serving.
