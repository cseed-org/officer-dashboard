import type { JSX } from 'preact';
import type { EventListItem, LumaPlan } from '../../../lib/contracts';
import { whenShort } from '../../../lib/calendar';
import { eventIsPast, fmtShort, todayPacific, type Tone } from '../../../lib/format';
import { plainClick, setParams } from '../../../lib/nav';
import { href } from '../../../lib/routes';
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
const openPatch = (e: Pick<EventListItem, 'id' | 'status'>) => (e.status === 'draft' ? { edit: e.id } : { id: e.id });

/** Every panel the page can show; opening one closes the others (except stacked editor → design/delete). */
export const PANELS = { id: null, edit: null, new: null, kit: null, delete: null, import: null } as const;

export function openEvent(e: Pick<EventListItem, 'id' | 'status'>) {
  setParams({ ...PANELS, ...openPatch(e) });
}

/** A link to a panel of this page. A plain click keeps the search, which the address itself doesn't carry. */
export const PanelLink = ({ panel, ...link }: { panel: Partial<Record<keyof typeof PANELS, string>> } & JSX.IntrinsicElements['a']) => (
  <a
    {...link}
    onClick={(click) => {
      if (!plainClick(click)) return;
      click.preventDefault();
      setParams({ ...PANELS, ...panel });
    }}
  />
);

/** An event's name in the list. */
export function EventLink({ e, class: name = 'ev-title' }: { e: Pick<EventListItem, 'id' | 'name' | 'status'>; class?: string }) {
  const draft = e.status === 'draft';
  return (
    <PanelLink
      class={name}
      panel={openPatch(e)}
      href={draft ? href.eventEdit(e.id) : href.event(e.id)}
      data-event-edit={draft ? e.id : undefined}
      data-event-link={draft ? undefined : e.id}
    >
      {e.name}
    </PanelLink>
  );
}

/** Whether the Luma handoff kit is of use: to copy an event that isn't on Luma yet, or to change its link. */
export const usesKit = (e: Pick<EventListItem, 'lumaUrl' | 'lumaId' | 'metrics'>, plan: LumaPlan, noLuma: boolean) => !!e.lumaUrl || (plan !== 'plus' && !noLuma) || !(e.lumaId || e.metrics.registered > 0);

export const NEEDS_TEAM = 'Needs a host team';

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

/** "Dec 18 · 6–9 PM", or the range of a tentative event. */
export const whenText = (e: Pick<EventListItem, 'startsAt' | 'endsAt' | 'tentativeFrom' | 'tentativeTo'>) => (isTentative(e) ? tentativeRange(e) : whenShort(e.startsAt, e.endsAt));

/**
 * "Request design": the Design board's new-request form, prefilled from the event by the
 * board itself (design-requests Pane, `GET /api/events/:id/design-request-draft`).
 */
export const designRequestHref = (eventId: string) => `/design?new=1&eventId=${encodeURIComponent(eventId)}`;
