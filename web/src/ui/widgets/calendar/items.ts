import type { CalendarFeedItem, CalendarFeedSource, OrgCalendarEvent } from '../../../lib/contracts';
import { mondayOf, monthOf, pacificParts } from '../../../lib/calendar';
import { FALLBACK_CALENDARS, OVERLAY_SOURCES, itemTitle, orgEntry, overlayGroups, overlayId, overlayTitle } from '../../../lib/orgcal';

/** `group`: the check-ins or deadlines of one source on one day that show as this one item, as on Calendar. */
export type HomeItem = CalendarFeedItem & { lastDate?: string; group?: CalendarFeedItem[] };
/** How many there are, a group's own counted one by one. */
export const countItems = (items: HomeItem[]) => items.reduce((n, item) => n + (item.group?.length ?? 1), 0);

const calendarLink = (id: string, date: string, at?: string) => '/calendar?' + new URLSearchParams({ id, ...(at ? { at } : {}), m: monthOf(date), w: mondayOf(date) });

function groupOverlays(feed: CalendarFeedItem[]): HomeItem[] {
  return overlayGroups(feed).flatMap((group): HomeItem[] => {
    const first = group[0]!;
    if (group.length === 1) return group;
    return [{ ...first, id: overlayId(group), title: overlayTitle(group), done: group.every((i) => i.done), location: null, detail: null, lumaUrl: null, href: calendarLink(overlayId(group), first.date), group }];
  });
}

export const meetingSources: CalendarFeedSource[] = FALLBACK_CALENDARS.map((c) => ({
  id: 'org-' + c.key, label: c.name, hue: c.hue, icon: 'calendar',
}));

/** Keep feed details (including Luma) and suppress projections even when the original was cancelled. */
export function homeItems(feed: CalendarFeedItem[], mine: OrgCalendarEvent[]): HomeItem[] {
  const events = new Set(feed.filter((i) => i.source === 'events').map((i) => i.id));
  const deadlines = new Set(feed.filter((i) => i.source === 'org-deadlines').map((i) => i.id));
  const overlay = (i: CalendarFeedItem) => OVERLAY_SOURCES.includes(i.source);
  const shown = feed.filter((i) => i.type !== 'cancelled');
  const items: HomeItem[] = [...shown.filter((i) => !overlay(i)), ...groupOverlays(shown.filter(overlay))];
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
    items.push({
      id: entry.id, source: source.id, type: e.kind, title: itemTitle({ ...e, done: false }), done: e.done,
      date, lastDate: entry.to, startsAt: entry.startsAt ?? null, endsAt: entry.endsAt ?? null,
      location: e.location || null, lumaUrl: null, href: calendarLink(e.id, date, entry.id),
      detail: entry.tentative ? entry.agendaWhen : null,
    });
  }
  return items;
}
