/**
 * The meeting drawer's pure parts: the draft it edits, how an org calendar item becomes one,
 * validation, and the API body it sends (tests/unit.spec.ts covers meetingBody).
 */
import { addDays, diffDays, fromLocalInput, pacificParts, weekdayIndex } from '../../../lib/calendar';
import type { OrgCalendarEvent, OrgEventWriteRequest, OrgInvitee } from '../../../lib/contracts';
import { pacificIso } from '../../../lib/format';
import { buildRepeat, parseRepeat, prefill, type Repeat } from '../../../lib/orgcal';

export type Key = 'internal' | 'external';
export type Reminder = { method: 'email' | 'popup'; minutes: number };
/** A meeting, or a deadline: a task due on one all-day date. */
export type ItemKind = 'meeting' | 'deadline';
export interface Draft {
  kind: ItemKind;
  calendarKey: Key;
  title: string;
  mode: 'fixed' | 'tentative';
  allDay: boolean;
  date: string;
  endDate: string;
  start: string;
  end: string;
  /** Days from `date` to a timed meeting's end when the form shows an end date; null: the times say it (endDay). */
  endDays: number | null;
  tentFrom: string;
  tentTo: string;
  repeat: Repeat;
  until: string;
  reminders: Reminder[];
  invitees: OrgInvitee[];
  sendInvites: boolean;
  location: string;
  description: string;
}

const pad = (n: number) => String(n).padStart(2, '0');
const clockOf = (iso: string) => {
  const m = pacificParts(iso).minutes;
  return `${pad(Math.floor(m / 60))}:${pad(m % 60)}`;
};
export const isDate = (s: string) => /^\d{4}-\d{2}-\d{2}$/.test(s);
const isTime = (s: string) => /^([01]\d|2[0-3]):[0-5]\d$/.test(s);

export function draftOf(event: OrgCalendarEvent | null, newParam: string, defaultKey: Key, kind: ItemKind = 'meeting'): Draft {
  if (!event) {
    const p = prefill(newParam);
    const deadline = kind === 'deadline';
    return {
      kind,
      calendarKey: defaultKey,
      title: '',
      mode: 'fixed',
      allDay: deadline,
      date: p.date,
      endDate: p.date,
      start: p.start,
      end: p.end,
      endDays: null,
      tentFrom: p.date,
      tentTo: addDays(p.date, 6),
      repeat: 'none',
      until: '',
      // A deadline is a date on the calendar: no reminder, and nobody is emailed unless asked.
      reminders: deadline ? [] : [{ method: 'popup', minutes: 10 }],
      invitees: [],
      sendInvites: !deadline,
      location: '',
      description: '',
    };
  }
  // A listed occurrence of a repeating meeting carries its own start; the drawer edits the
  // series, so its date and times come from the master (seriesStartsAt/seriesEndsAt).
  const { startsAt, endsAt } = seriesTimes(event);
  const { repeat, until } = parseRepeat(event.rrule, startsAt);
  const tentative = startsAt === null;
  const allDay = !tentative && (event.allDay || isDate(startsAt!));
  const date = tentative ? (event.tentativeFrom ?? '') : allDay ? startsAt! : pacificParts(startsAt!).date;
  const start = !tentative && !allDay ? clockOf(startsAt!) : '10:00';
  const end = !tentative && !allDay && endsAt ? clockOf(endsAt) : '11:00';
  const days = !tentative && !allDay && endsAt ? diffDays(date, pacificParts(endsAt).date) : 0;
  const endDays = days === (end < start ? 1 : 0) ? null : days;
  const endDate = allDay && endsAt && isDate(endsAt) ? addDays(endsAt, -1) : addDays(date, endDays ?? 0);
  return {
    kind: event.kind === 'deadline' ? 'deadline' : 'meeting',
    calendarKey: event.calendarKey === 'external' ? 'external' : 'internal',
    title: event.title,
    mode: tentative ? 'tentative' : 'fixed',
    allDay,
    date: tentative ? (event.tentativeFrom ?? '') : date,
    endDate,
    start,
    end,
    endDays,
    tentFrom: event.tentativeFrom ?? date,
    tentTo: event.tentativeTo ?? event.tentativeFrom ?? date,
    repeat,
    until,
    reminders: event.reminders.map((r) => ({ ...r })),
    invitees: event.invitees.map((i) => ({ ...i })),
    sendInvites: event.sendInvites,
    location: event.location,
    description: event.description,
  };
}

/** The day a timed meeting ends: the end date picked, else the next day when it ends earlier than it starts. */
export const endDay = (d: Draft) => addDays(d.date, d.endDays ?? (d.end < d.start ? 1 : 0));

/** The times the drawer edits: the series' for a repeating meeting, else the item's own. */
export function seriesTimes(e: OrgCalendarEvent): { startsAt: string | null; endsAt: string | null } {
  return e.rrule && e.seriesStartsAt ? { startsAt: e.seriesStartsAt, endsAt: e.seriesEndsAt } : { startsAt: e.startsAt, endsAt: e.endsAt };
}

export type PatchBody = Partial<OrgEventWriteRequest> & { moveSeriesStart?: boolean };

/** The draft as an API body: the whole meeting on create; on edit only what changed. */
export function meetingBody(d: Draft, original: OrgCalendarEvent | null, base: Draft | null, moveStart = false): OrgEventWriteRequest | PatchBody {
  const when: Partial<OrgEventWriteRequest> =
    d.kind === 'deadline'
      ? { startsAt: d.date, endsAt: addDays(d.date, 1), allDay: true, tentativeFrom: null, tentativeTo: null }
      : d.mode === 'tentative'
      ? { startsAt: null, endsAt: null, tentativeFrom: d.tentFrom, tentativeTo: d.tentTo, rrule: null }
      : d.allDay
        ? { startsAt: d.date, endsAt: addDays(d.endDate, 1), allDay: true, tentativeFrom: null, tentativeTo: null }
        : { startsAt: pacificIso(d.date, d.start), endsAt: pacificIso(endDay(d), d.end), allDay: false, tentativeFrom: null, tentativeTo: null };
  const rrule = d.mode === 'tentative' || d.kind === 'deadline' ? null : buildRepeat(d.repeat, d.until, original?.rrule, d.allDay);
  const full: OrgEventWriteRequest = {
    calendarKey: d.calendarKey,
    title: d.title.trim(),
    description: d.description,
    location: d.location.trim(),
    ...when,
    rrule,
    reminders: d.reminders,
    invitees: d.invitees,
    sendInvites: d.sendInvites,
    ...(d.kind === 'deadline' ? { kind: 'deadline' as const } : {}),
  };
  if (!original || !base) return full;
  // Edits send only what changed. The draft holds the series' own date (seriesTimes), and the
  // server keeps a repeating series on its first date unless moveSeriesStart says otherwise, so
  // a new time from any occurrence moves every occurrence and drops none. Moving the series'
  // first date is a separate, explicit action ("Move series start" → moveStart).
  const out: PatchBody = {};
  const changed = <K extends keyof Draft>(...keys: K[]) => keys.some((k) => JSON.stringify(d[k]) !== JSON.stringify(base[k]));
  if (changed('calendarKey')) out.calendarKey = full.calendarKey;
  if (changed('title')) out.title = full.title;
  if (changed('description')) out.description = full.description;
  if (changed('location')) out.location = full.location;
  if (changed('mode', 'allDay', 'date', 'endDate', 'start', 'end', 'endDays', 'tentFrom', 'tentTo')) Object.assign(out, when);
  if (moveStart && original.rrule && d.mode === 'fixed' && base.mode === 'fixed' && changed('date')) out.moveSeriesStart = true;
  // Resend the rule when the series moves to another weekday (a Google-style BYDAY would keep
  // the old day) or switches all-day (UNTIL must match the start's type). Custom rules stay.
  const weekdayMoved = !!out.moveSeriesStart && weekdayIndex(d.date) !== weekdayIndex(base.date);
  const rebuild = (weekdayMoved || changed('allDay')) && d.mode === 'fixed' && d.repeat !== 'none' && d.repeat !== 'custom';
  if (changed('repeat', 'until') || (d.mode === 'tentative' && original.rrule) || rebuild) out.rrule = rrule;
  if (changed('reminders')) out.reminders = full.reminders;
  if (changed('invitees')) out.invitees = full.invitees;
  if (changed('sendInvites')) out.sendInvites = full.sendInvites;
  return out;
}

export function check(d: Draft): Record<string, string> {
  const e: Record<string, string> = {};
  if (!d.title.trim()) e.title = d.kind === 'deadline' ? 'Say what is due.' : 'Give the meeting a title.';
  if (d.kind === 'deadline') {
    if (!isDate(d.date)) e.date = 'Pick the day it is due.';
    return e;
  }
  if (d.mode === 'tentative') {
    if (!isDate(d.tentFrom)) e.tentFrom = 'Pick the first possible day.';
    if (!isDate(d.tentTo)) e.tentTo = 'Pick the last possible day.';
    else if (isDate(d.tentFrom) && d.tentTo < d.tentFrom) e.tentTo = 'The range ends before it starts.';
  } else if (d.allDay) {
    if (!isDate(d.date)) e.date = 'Pick a date.';
    if (!isDate(d.endDate)) e.endDate = 'Pick the last day.';
    else if (isDate(d.date) && d.endDate < d.date) e.endDate = 'The meeting ends before it starts.';
  } else {
    if (!isDate(d.date)) e.date = 'Pick a date.';
    if (!isTime(d.start)) e.start = 'Pick a start time.';
    if (!isTime(d.end)) e.end = 'Pick an end time.';
    // The spring-forward hour doesn't exist on the wall clock: refuse it rather than shift it.
    const from = isDate(d.date) && isTime(d.start) ? fromLocalInput(`${d.date}T${d.start}`) : '';
    const to = isDate(d.date) && isTime(d.start) && isTime(d.end) ? fromLocalInput(`${endDay(d)}T${d.end}`) : '';
    if (from && to && Date.parse(to) <= Date.parse(from)) e.end = 'The meeting ends before it starts.';
    if (from === null) e.start = "That time doesn't exist on this day (clocks spring forward). Pick another.";
    if (to === null) e.end = "That time doesn't exist on this day (clocks spring forward). Pick another.";
  }
  if (d.mode === 'fixed' && d.repeat !== 'none' && d.until && isDate(d.date) && d.until < d.date) e.until = 'Repeat until a day after the first meeting.';
  return e;
}

export const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
