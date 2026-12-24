import type { EventsListItem } from '../../../lib/contracts';
import { monthOf, pacificParts } from '../../../lib/calendar';
import { eventMillis } from '../../../lib/format';
import { isTentative, shownStatus } from './shared';

export type EventGroup = 'upcoming' | 'wrapUp' | 'completed' | 'cancelled';
export const GROUP_NAME: Record<EventGroup, string> = { upcoming: 'Upcoming', wrapUp: 'To wrap up', completed: 'Completed', cancelled: 'Cancelled' };
/** What an event that is over still lacks. */
export type Missing = 'publishing' | 'date' | 'guests' | 'checkIns';
export interface Unfinished {
  event: EventsListItem;
  missing: Missing;
}
export interface EventGroups {
  upcoming: EventsListItem[];
  wrapUp: Unfinished[];
  completed: EventsListItem[];
  cancelled: EventsListItem[];
}

/** By its end, so an event that is running is not over. A draft is over when it would be if it were published. */
const isOver = (e: EventsListItem, now: number) => shownStatus(e.status === 'draft' ? { ...e, status: 'published' } : e, now) === 'completed';

function missing(e: EventsListItem): Missing | null {
  if (e.status === 'draft') return 'publishing';
  if (e.guestData === 'final' || e.guestData === 'notNeeded') return null;
  if (isTentative(e)) return 'date';
  return e.guestData === 'none' ? 'guests' : 'checkIns';
}

/** Puts every event in exactly one group: what is ahead soonest first, the rest newest first. An event with no date at all comes last. */
export function groupEvents(items: EventsListItem[], now: number): EventGroups {
  const at = (e: EventsListItem, none: number) => eventMillis(e) || none;
  const newest = [...items].sort((a, b) => at(b, 0) - at(a, 0));
  const groups: EventGroups = { upcoming: [], wrapUp: [], completed: [], cancelled: [] };
  for (const event of newest) {
    const lacks = missing(event);
    if (event.status === 'cancelled') groups.cancelled.push(event);
    else if (!isOver(event, now)) groups.upcoming.push(event);
    else if (lacks) groups.wrapUp.push({ event, missing: lacks });
    else groups.completed.push(event);
  }
  const far = Number.MAX_VALUE;
  groups.upcoming.sort((a, b) => (at(a, far) < at(b, far) ? -1 : at(a, far) > at(b, far) ? 1 : 0));
  return groups;
}

export function groupOf(groups: EventGroups, id: string): EventGroup | undefined {
  if (groups.wrapUp.some((u) => u.event.id === id)) return 'wrapUp';
  return (['upcoming', 'completed', 'cancelled'] as const).find((g) => groups[g].some((e) => e.id === id));
}

/** The day an event starts, or could start; '' without a date. */
export const firstDay = (e: EventsListItem) => (e.startsAt ? pacificParts(e.startsAt).date : (e.tentativeFrom ?? ''));

export function byMonth<T>(rows: T[], day: (row: T) => string): { month: string; rows: T[] }[] {
  const months: { month: string; rows: T[] }[] = [];
  for (const row of rows) {
    const month = monthOf(day(row));
    if (months.at(-1)?.month !== month) months.push({ month, rows: [] });
    months.at(-1)!.rows.push(row);
  }
  return months;
}

/** What an upcoming event still needs before it can go ahead, or null. */
export function notReady(e: EventsListItem): string | null {
  const needs = [!e.hostTeams.length && 'a host team', !e.startsAt && 'a date', !e.location && 'a place'].filter(Boolean);
  const list = needs.length > 1 ? `${needs.slice(0, -1).join(', ')} and ${needs.at(-1)}` : needs[0];
  return [e.status === 'draft' && 'Still a draft', list && `Needs ${list}`].filter(Boolean).join(' · ') || null;
}
