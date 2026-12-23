# Weekly programs

A program is a weekly session on a track, such as buildspace or buildHER. Programs are managed on the **Programs** tab
of Buildspace + Launchpad (`/buildspace-launchpad?tab=programs&program=<id>`) and go to the locked Weekly Programs
Google calendar ([Organization calendar](org-calendar.md)). They don't belong to a cohort.

Any officer can add, edit and delete programs and change sessions. **Organization settings** is needed to add and edit
tracks.

## Programs

```json
{"trackId":"buildspace","name":"Weekly build session","weekday":2,"startTime":"18:00","durationMin":90,"startsOn":"2026-11-01","endsOn":"2026-12-15","location":"Club room","description":"Bring your project"}
```

- Times are America/Los_Angeles. Weekdays run from Sunday=0 to Saturday=6. A session lasts 1–1440 minutes.
- Both dates are included. The range is at most five years and must contain the weekday.
- A PATCH takes any of the fields. **Changing the weekday or the range removes skips and moves of sessions that are no
  longer on the schedule**; the form says how many first.
- Deleting a program withdraws the whole series from Google.

## Skipping and moving a session

`POST /api/programs/:id/exceptions` replaces the exception of one scheduled session, and `DELETE` with
`?onDate=YYYY-MM-DD` restores its original time and place.

```json
{"onDate":"2026-11-24","kind":"skip"}
```

```json
{"onDate":"2026-11-24","kind":"move","newStartsAt":"2026-11-25T18:00:00-08:00","newEndsAt":"2026-11-25T19:30:00-08:00","newLocation":"Other room"}
```

A moved session lasts at most 24 hours. The tab lists the next 12 sessions by the date they really happen; skipped and
moved ones stay listed with **Undo**.

## Tracks

A track has a key (1–64 lowercase letters, digits or dashes), a name of at most 200 characters and a colour: blue, amber,
teal, coral, violet or green. The key never changes and a track can't be deleted. An edit sends only what changed, so two
people can change the name and the colour at once.

## Tentative Events

An Event can have **No set date yet**: `startsAt: null` with an inclusive `tentativeFrom` and `tentativeTo`. Setting a
start clears the range. Tentative Events show their range with a **Tentative** badge, sort by its first day, and count as
past once it ends.
