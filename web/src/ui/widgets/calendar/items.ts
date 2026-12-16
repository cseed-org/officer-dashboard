import type { CalendarFeedItem, CalendarFeedSource, OrgCalendarEvent } from '../../../lib/contracts';
import { mondayOf, monthOf, pacificParts } from '../../../lib/calendar';
import { FALLBACK_CALENDARS, orgEntry } from '../../../lib/orgcal';

export type HomeItem = CalendarFeedItem & { lastDate?: string };
export const meetingSources: CalendarFeedSource[] = FALLBACK_CALENDARS.map((c) => ({
  id: 'org-' + c.key, label: c.name, hue: c.hue, icon: 'calendar',
}));

/** Keep feed details (including Luma) and suppress projections even when the original was cancelled. */
export function homeItems(feed: CalendarFeedItem[], mine: OrgCalendarEvent[]): HomeItem[] {
  const events = new Set(feed.filter((i) => i.source === 'events').map((i) => i.id));
  const deadlines = new Set(feed.filter((i) => i.source === 'org-deadlines').map((i) => i.id));
  const items: HomeItem[] = feed.filter((i) => i.type !== 'cancelled');
  const seen = new Set<string>();
  for (const e of mine) {
    if (e.myStatus == null && !(e.kind === 'deadline' && e.invitees.length === 0)) continue;
    if (e.sourceKind === 'event' && e.sourceId && events.has(e.sourceId)) continue;
    if (e.kind === 'deadline' && deadlines.has(e.id)) continue;
    const source = meetingSources.find((s) => s.id === 'org-' + e.calendarKey)!;
    const entry = orgEntry(e, source.hue, source.label);
    if (seen.has(entry.id)) continue;
    seen.add(entry.id);
    const date = entry.startsAt ? pacificParts(entry.startsAt).date : entry.from;
    if (!date) continue;
    const query = new URLSearchParams({ id: e.id, at: entry.id, m: monthOf(date), w: mondayOf(date) });
    items.push({
      id: entry.id, source: source.id, type: e.kind, title: e.title, done: e.done,
      date, lastDate: entry.to, startsAt: entry.startsAt ?? null, endsAt: entry.endsAt ?? null,
      location: e.location || null, lumaUrl: null, href: '/calendar?' + query,
      detail: entry.tentative ? entry.agendaWhen : null,
    });
  }
  return items;
}
