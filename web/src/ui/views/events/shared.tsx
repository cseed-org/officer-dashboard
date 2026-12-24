import type { EventListItem } from '../../../lib/contracts';
import { whenShort } from '../../../lib/calendar';
import { eventIsPast, eventMillis, fmtShort, todayPacific, type Tone } from '../../../lib/format';
import { plainClick } from '../../../lib/nav';
import { entryDays } from '../../components/calendar/layout';
import { Badge } from '../../components/kit';

export type ShownStatus = 'draft' | 'published' | 'completed' | 'cancelled';

/** An event planned as a date range instead of a fixed start ("No set date yet"). */
export const isTentative = (e: Pick<EventListItem, 'tentativeFrom'>) => !!e.tentativeFrom;

/** The last day of a tentative range (a range with no end is one day). */
export const tentativeEnd = (e: Pick<EventListItem, 'tentativeFrom' | 'tentativeTo'>) => (e.tentativeTo ?? e.tentativeFrom)!;

/** Still ahead: a fixed event that hasn't started, or a tentative one whose range hasn't ended. */
export function isUpcoming(e: Pick<EventListItem, 'startsAt' | 'tentativeFrom' | 'tentativeTo'>, now = Date.now()): boolean {
  return !eventIsPast(e, now);
}

/** Whether a timed event is on any of the inclusive days from–to: one that runs past midnight is on each day it touches. */
export const timedIn = (e: Pick<EventListItem, 'id' | 'name' | 'startsAt' | 'endsAt'>, from: string, to: string) => {
  if (!e.startsAt) return false;
  const days = entryDays({ id: e.id, title: e.name, startsAt: e.startsAt, endsAt: e.endsAt });
  return days[0]! <= to && days.at(-1)! >= from;
};

/** Tentative events whose range overlaps the inclusive days from–to (cancelled ones are left out). */
export const tentativeIn = (items: EventListItem[], from: string, to: string) =>
  items.filter((e) => isTentative(e) && e.status !== 'cancelled' && e.tentativeFrom! <= to && tentativeEnd(e) >= from);

/** A published event whose end (or start, or tentative range) has passed reads as completed. */
export function shownStatus(e: Pick<EventListItem, 'status' | 'startsAt' | 'endsAt' | 'tentativeFrom' | 'tentativeTo'>, now = Date.now()): ShownStatus {
  if (e.status === 'published') {
    if (isTentative(e)) {
      if (tentativeEnd(e) < todayPacific(new Date(now))) return 'completed';
    } else if (new Date(e.endsAt ?? e.startsAt).getTime() < now) return 'completed';
  }
  return e.status;
}

const LABEL: Record<ShownStatus, string> = { draft: 'Draft', published: 'Published', completed: 'Completed', cancelled: 'Cancelled' };
const TONE: Record<ShownStatus, Tone> = { draft: 'neutral', published: 'positive', completed: 'positive', cancelled: 'negative' };

export function EventStatusBadge({ event, now }: { event: Pick<EventListItem, 'status' | 'startsAt' | 'endsAt' | 'tentativeFrom' | 'tentativeTo'>; now?: number }) {
  return <ShownStatusBadge status={shownStatus(event, now)} />;
}

export const ShownStatusBadge = ({ status: s }: { status: ShownStatus }) => (
  <Badge tone={TONE[s]}>
    <span data-event-status={s}>{LABEL[s]}</span>
  </Badge>
);

export const statusLabel = (s: ShownStatus) => LABEL[s];

/** Query-string panels on /events. Drafts open in the editor; everything else in its detail panel. */
export const openPatch = (e: Pick<EventListItem, 'id' | 'status'>) => (e.status === 'draft' ? { edit: e.id } : { id: e.id });

export const hostLabel = (e: Pick<EventListItem, 'host' | 'hostSubteam' | 'hostTeams'>) =>
  [e.hostTeams.length ? e.hostTeams.map((t) => t.name).join(', ') : e.hostSubteam?.name, e.host?.name].filter(Boolean).join(' · ') || null;

/** Does something that leaves the form, asking first when there are unsaved changes (Drawer). */
export type Leave = (go: () => void) => void;
/** A link inside the form: a plain click asks first; a new tab or window leaves the form alone. */
export const followLeaving = (leave: Leave) => (e: { currentTarget: HTMLAnchorElement } & MouseEvent) => {
  if (!plainClick(e)) return;
  e.preventDefault();
  const to = e.currentTarget.href;
  leave(() => location.assign(to));
};

/** "Dec 1 – Dec 12", or the one day it could be. */
export const tentativeRange = (e: Pick<EventListItem, 'tentativeFrom' | 'tentativeTo'>) =>
  e.tentativeFrom === tentativeEnd(e) ? fmtShort(e.tentativeFrom!) : `${fmtShort(e.tentativeFrom!)} – ${fmtShort(tentativeEnd(e))}`;

/** The list's When cell: a fixed start/end, or the tentative range with its badge. */
export function EventWhen({ e }: { e: Pick<EventListItem, 'startsAt' | 'endsAt' | 'tentativeFrom' | 'tentativeTo'> }) {
  if (isTentative(e)) {
    return (
      <span data-tentative-range>
        {tentativeRange(e)} <Badge tone="attention">Tentative</Badge>
      </span>
    );
  }
  return <span>{whenShort(e.startsAt, e.endsAt)}</span>;
}

/** Sort for the list: upcoming soonest first, then past most recent first. A tentative event is upcoming until its range ends. */
export function listOrder(items: EventListItem[], now = Date.now()): EventListItem[] {
  const up = items.filter((e) => isUpcoming(e, now)).sort((a, b) => eventMillis(a) - eventMillis(b));
  const past = items.filter((e) => !isUpcoming(e, now)).sort((a, b) => eventMillis(b) - eventMillis(a));
  return [...up, ...past];
}

/**
 * "Request design": the Design board's new-request form, prefilled from the event by the
 * board itself (design-requests Pane, `GET /api/events/:id/design-request-draft`).
 */
export const designRequestHref = (eventId: string) => `/design?new=1&eventId=${encodeURIComponent(eventId)}`;
