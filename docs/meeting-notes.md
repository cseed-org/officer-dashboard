# Meeting notes

**Meeting Notes** in the sidebar has two lists. **Meetings** are the notes themselves. **Events** shows, for each event
that shared notes talk about, the latest updates, the last decision and the open tasks. It is a query over shared notes,
made when the page opens. No model writes it, and nothing from drafts or private notes is in it.

Notes have a title, times, who was there, a summary, and items: decisions, updates and tasks. An item can be about any
number of events. Tasks are only listed: nobody is told about them.

## Who reads them

| Status | Who reads | Who edits |
| --- | --- | --- |
| Draft | only the officer who wrote or recorded it | the same |
| Shared | every active officer | the same |
| Private | that officer, and the officers marked as there | the same, but only that officer changes who was there |

- Admins and owners get no exception. Someone who may not read notes gets the same answer as for notes that don't exist.
- While the writer's account is active, only the writer can share notes, make them private or delete them.
- While the writer's account is off, private notes are read-only and an owner can delete any of the writer's notes
  (including drafts) from **Notes of former officers** using just the date, writer and status, with no extra reading rights.
- A draft that isn't shared or made private is deleted 30 days after it was made. The tab warns from 7 days before.
- Search and live typing follow the same rules. Agents, builders, mentors, public pages, Discord posts and the readable
  Drive export get none of it.
- What Share added to an event is part of that event's notes, and whoever reads those reads it too, agents included. Only
  the Drive export leaves it out.
- The audit log says who shared, hid, changed or deleted notes and who changed the readers of private ones, never the
  title or text. For drafts it records only an owner's deletion, including who wrote the draft.
  An event's own entries hold its notes without what a meeting added.
- The encrypted database backups hold everything, drafts and private notes too.

## What Share does

Before anything is shared, the officer sees what each event gets. Share adds exactly that to the event's notes:

```
## Updates

### Dec 26 · [Weekly officer meeting](https://dashboard.example.org/meeting-notes?id=…)

- Moved to Friday 6 pm (decided)

---

The notes that were there before.
```

- `## Updates` goes on top the first time. In it, the newest meeting comes first.
- All events are written in one transaction, each once per meeting. If the notes, an event or its text changed since the
  officer looked, nothing is written and they look again.
- An officer who is typing in the event's notes keeps their text and is told about the change
  ([live typing](live-typing.md)).
- The event's Luma description is never touched, and Luma never gets the notes.
- The event's entry in the club's Google calendar carries its notes, with what Share added.
  [Organization calendar](org-calendar.md#an-events-notes-on-the-calendar) says who sees them there.
- If an event's notes are full (20,000 characters), nothing is shared, and the officer is told which event it is.
- Changing shared notes doesn't change what they added. If an item gets another event later, **Add to events** adds
  that part. The form of shared notes says so.

Making shared notes private, or deleting them, takes their parts out of the events again. If somebody edited a part, the
writer first chooses whether it stays. A part is found by the link in its heading, and every copy with that link goes. If
somebody took the link out, the part can't be found: the writer is told which event to check by hand. Text that somebody
already copied elsewhere can't be taken back.

Any officer can change who was there while notes are shared. So before they turn private, the officer sees the names of
everyone who will still read them.

## Recording with Dobby

When the server has Dobby's address, **Record** is beside **Write notes**. It makes an in-person draft named after the
day and opens Dobby's recorder for it in a new tab. The recorder runs on Dobby's own page, and the dashboard never gets
the sound. If the browser blocks the new tab, the draft has the link: **Open Dobby's recorder** is on each of the
officer's own in-person drafts until a recording starts.

## Notes from Dobby

Dobby, the club's Discord bot, puts its notes in a draft for the officer who asked for them. The routes are in
[Integrations](integrations.md#meeting-notes). While Dobby works, the notes say so, and Share and private wait or go on
without it. What the officer writes meanwhile stays. If some officers can't read the Discord channel, or Dobby couldn't check
it, the notes say so and offer **Mark private** first. Every private thread counts as such a channel. Officers who
haven't linked their Discord account aren't checked.
