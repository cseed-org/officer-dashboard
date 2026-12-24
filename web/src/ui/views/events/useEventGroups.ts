import { useEffect, useRef, useState } from 'preact/hooks';
import { addDays, pacificToday } from '../../../lib/calendar';
import type { EventsListItem } from '../../../lib/contracts';
import { pacificIso } from '../../../lib/format';
import { type EventGroups, groupEvents } from './groups';

/** When the groups are next out of date: an event ends, or a day does. Never, with nothing ahead. */
export function nextChange({ upcoming }: EventGroups, now: number): number | null {
  if (!upcoming.length) return null;
  const midnight = Date.parse(pacificIso(addDays(pacificToday(new Date(now)), 1), '00:00'));
  const ends = upcoming.map((e) => Date.parse(e.endsAt ?? e.startsAt)).filter((end) => end >= now);
  return Math.min(midnight, ...ends);
}

/** The events in their groups, and the time they were grouped at: when they change, and when one of them ends. */
export function useEventGroups(items: EventsListItem[] | null): { groups: EventGroups | null; now: number } {
  const [ended, setEnded] = useState(0);
  const last = useRef<{ items: EventsListItem[] | null; ended: number; groups: EventGroups | null; now: number }>(undefined);
  // Not at each render: typing in the search would sort every event again.
  if (!last.current || last.current.items !== items || last.current.ended !== ended) {
    const now = Date.now();
    last.current = { items, ended, groups: items && groupEvents(items, now), now };
  }
  const { groups, now } = last.current;
  useEffect(() => {
    const next = groups && nextChange(groups, now);
    if (next === null) return;
    // An event is over just after its end.
    const timer = setTimeout(() => setEnded((n) => n + 1), Math.max(next - Date.now(), 0) + 1);
    // A timer can stand still while the computer sleeps.
    const seen = () => Date.now() > next && setEnded((n) => n + 1);
    document.addEventListener('visibilitychange', seen);
    return () => {
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', seen);
    };
  }, [groups, now]);
  return { groups, now };
}
