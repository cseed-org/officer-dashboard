/**
 * Shared calendar views: the entry shape both the Events page and the org Calendar page
 * render, plus the pure bucketing and placement helpers (unit-tested in tests/unit.spec.ts).
 *
 * An entry is either timed (`startsAt`/`endsAt` ISO instants, shown on the selected wall
 * clock) or a date span (`from`/`to`, inclusive YYYY-MM-DD): all-day meetings and
 * tentative ranges. Times use the helpers in lib/calendar.ts.
 */
import { addDays, diffDays, pacificParts, timeRange, weekSlot } from '../../../lib/calendar';
import type { Hue } from '../../../lib/colors';

export interface CalEntry {
  id: string;
  title: string;
  /** Timed instance (ISO instant). Absent for date spans. */
  startsAt?: string;
  endsAt?: string | null;
  /** Inclusive date span (all-day or tentative range), YYYY-MM-DD. */
  from?: string;
  to?: string;
  /** Tentative range: dashed "Tentative" styling. */
  tentative?: boolean;
  /** Per-calendar colour (a tokens.css hue name); unset keeps the default blue. */
  hue?: Hue | string;
  /** Outlined draft styling (Events drafts). */
  draft?: boolean;
  /** Shown before the title on a month chip, whose end may be cut off. */
  tag?: string;
  /** Extra suffix after the title (" · Draft"); screen-reader only on month chips. */
  note?: string;
  /** Preformatted "when" line for the phone agenda. */
  agendaWhen?: string;
  /** Visible suffix inside the agenda button. */
  agendaSuffix?: string;
  /** Where it happens (timed org meetings): shown under the title on a tall block. */
  location?: string;
  /** Locked item: opens a read-only panel instead of an editor. */
  locked?: boolean;
  /** Dashboard overlay (deadline, check-in): an outlined chip, never a calendar's fill. */
  overlay?: boolean;
  /** A deadline or task on the org calendar: a flag marks it instead of the dot. */
  deadline?: boolean;
}

export const isSpan = (e: CalEntry) => !e.startsAt;

/** Inline colour for an entry: a tokens.css hue, or neutral ink for `ink`. */
export const hueStyle = (hue: string | undefined) => (hue ? ({ '--hue': hue === 'ink' ? 'var(--muted)' : `var(--c-${hue})` } as Record<string, string>) : undefined);

/** Modifier classes shared by chips, blocks and spans. */
export const entryClass = (e: CalEntry) => `${e.draft ? ' is-draft' : ''}${e.tentative ? ' is-tentative' : ''}${e.overlay ? ' is-overlay' : ''}`;

/** Placement of a timed entry in 30-minute rows (see weekSlot in lib/calendar). */
export interface TimedSlot {
  entry: CalEntry;
  /** First 30-minute row. */
  start: number;
  /** Rows spanned. */
  len: number;
}

/**
 * Side-by-side columns for overlapping timed entries. Entries are clustered by transitive
 * overlap; each gets a `lane` (0-based column) and the cluster's width in `lanes`. With no
 * overlaps every entry is `{lane: 0, lanes: 1}`, a full-width block as before.
 */
export function overlapLanes(slots: { start: number; len: number }[]): { lane: number; lanes: number }[] {
  const order = slots.map((s, i) => ({ s, i })).sort((a, b) => a.s.start - b.s.start || b.s.len - a.s.len);
  const out: { lane: number; lanes: number }[] = slots.map(() => ({ lane: 0, lanes: 1 }));
  let active: { end: number; lane: number }[] = [];
  let cluster: number[] = [];
  let width = 0;
  const close = () => {
    for (const i of cluster) out[i]!.lanes = Math.max(1, width);
    cluster = [];
    width = 0;
  };
  for (const { s, i } of order) {
    const end = s.start + s.len;
    active = active.filter((a) => a.end > s.start);
    if (active.length === 0 && cluster.length > 0) close();
    const used = new Set(active.map((a) => a.lane));
    let lane = 0;
    while (used.has(lane)) lane++;
    active.push({ end, lane });
    cluster.push(i);
    width = Math.max(width, active.length);
    out[i] = { lane, lanes: 1 };
  }
  if (cluster.length > 0) close();
  return out;
}

/**
 * Overlapping timed entries as cascading layers (the org Calendar's week): each entry steps
 * `depth` to the right of the deepest one still running when it starts, and later starts sit on
 * top (`z`), so every title stays readable instead of splitting the day into thin lanes.
 */
export function cascade(slots: { start: number; len: number }[]): { depth: number; z: number; room: number }[] {
  const order = slots.map((s, i) => ({ s, i })).sort((a, b) => a.s.start - b.s.start || b.s.len - a.s.len);
  const out = slots.map((s) => ({ depth: 0, z: 1, room: s.len }));
  let active: { end: number; depth: number; i: number }[] = [];
  order.forEach(({ s, i }, k) => {
    active = active.filter((a) => a.end > s.start);
    const depth = active.length ? Math.max(...active.map((a) => a.depth)) + 1 : 0;
    // Each block still running is covered from here down: it keeps only the rows above.
    for (const a of active) out[a.i]!.room = Math.min(out[a.i]!.room, s.start - slots[a.i]!.start);
    active.push({ end: s.start + s.len, depth, i });
    out[i] = { depth, z: k + 1, room: s.len };
  });
  return out;
}

/** Whether a timed entry starts on this day, rather than running on from an earlier one. */
export const startsOn = (e: CalEntry, day: string) => !!e.startsAt && pacificParts(e.startsAt).date === day;

/** Every date an entry appears on, on the selected wall clock: each day it touches. A timed end at midnight belongs to the day before. */
export function entryDays(e: CalEntry): string[] {
  const from = e.startsAt ? pacificParts(e.startsAt).date : e.from!;
  const to = !e.startsAt ? (e.to ?? from) : e.endsAt ? pacificParts(new Date(Date.parse(e.endsAt) - 1)).date : from;
  const days = [from];
  for (let d = addDays(from, 1); d <= to; d = addDays(d, 1)) days.push(d);
  return days;
}

/** When a timed entry is on one of its days: its own times on the first, then "All day" or "Until 2 AM". */
export const dayTime = (e: CalEntry, day: string) =>
  startsOn(e, day) ? timeRange(e.startsAt!, e.endsAt) : entryDays(e).at(-1) === day ? `Until ${timeRange(e.endsAt!)}` : 'All day';

/**
 * The part of a timed entry drawn on one of its days (entryDays), in 30-minute rows from
 * `firstHour`: from midnight on a later day, to midnight when it runs on; null outside the hours.
 */
export function daySlot(e: CalEntry, day: string, firstHour: number, lastHour: number): { start: number; len: number } | null {
  if (startsOn(e, day)) return weekSlot(e.startsAt!, e.endsAt, firstHour, lastHour);
  const lo = firstHour * 60;
  const b = Math.min(entryDays(e).at(-1) === day ? pacificParts(new Date(Date.parse(e.endsAt!) - 1)).minutes + 1 : 24 * 60, lastHour * 60);
  return b <= lo ? null : { start: 0, len: Math.ceil((b - lo) / 30) };
}

/** Day → entries, spans first, then timed by start. Day keys in chronological order. */
export function byDay(entries: CalEntry[]): Map<string, CalEntry[]> {
  const sorted = [...entries].sort((a, b) => Number(!isSpan(a)) - Number(!isSpan(b)) || (a.startsAt ? Date.parse(a.startsAt) : 0) - (b.startsAt ? Date.parse(b.startsAt) : 0));
  const m = new Map<string, CalEntry[]>();
  for (const e of sorted) for (const d of entryDays(e)) m.set(d, [...(m.get(d) ?? []), e]);
  return new Map([...m.entries()].sort(([a], [b]) => (a < b ? -1 : 1)));
}

/**
 * Where the org calendar's full-day week opens: in today's week the now line, `at` a third of the
 * way down the pane; otherwise the earliest start, or 8 AM when nothing is earlier, at the top.
 */
export function weekOpensAt(days: string[], today: string, nowMinute: number, starts: number[]): { minute: number; at: number } {
  if (days.includes(today)) return { minute: nowMinute, at: 1 / 3 };
  return { minute: Math.min(8 * 60, ...starts), at: 0 };
}

/** Hours shown: 9:00–21:00, widened to fit the week's timed entries. */
export function hourRange(entries: CalEntry[]): [number, number] {
  let lo = 9;
  let hi = 21;
  for (const e of entries) {
    if (!e.startsAt) continue;
    const s = pacificParts(e.startsAt);
    if (entryDays(e).length > 1) return [0, 24];
    lo = Math.min(lo, Math.floor(s.minutes / 60));
    const end = e.endsAt ? pacificParts(e.endsAt) : null;
    const endMin = !end ? s.minutes + 60 : end.date === s.date ? end.minutes : 24 * 60;
    hi = Math.max(hi, Math.min(24, Math.ceil(endMin / 60)));
  }
  return [lo, hi];
}

/** A date span clipped to the week: 0-based start column and length in days, or null outside. */
export function clipSpan(from: string, to: string, monday: string): { start: number; len: number } | null {
  const sunday = addDays(monday, 6);
  const a = from < monday ? monday : from;
  const b = to > sunday ? sunday : to;
  if (b < a) return null;
  return { start: diffDays(monday, a), len: diffDays(a, b) + 1 };
}
