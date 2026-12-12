import type { ComponentChildren } from 'preact';
import type { DesignRequestItem, DesignStage, DesignType } from '../../../lib/contracts';
import { pacificParts } from '../../../lib/calendar';
import { dueState, dueText, STAGE_HUE, STAGE_LABEL, TYPE_HUE, TYPE_LABEL } from '../../../lib/design';
import { fmtShort } from '../../../lib/format';
import { href } from '../../../lib/routes';
import { Icon, type IconName } from '../../components/Icon';
import { Badge } from '../../components/kit';
import { Avatar } from '../../components/people';

/** What the board, the tables and the panel all say about a request. */

const TYPE_ICON: Record<DesignType, IconName> = { poster: 'image', social: 'social', slides: 'slides', merch: 'shirt', video: 'video', other: 'sparkle' };

export function TypeChip({ type }: { type: DesignType }) {
  return (
    <span class="type-chip" data-hue={TYPE_HUE[type]} title={TYPE_LABEL[type]}>
      <Icon name={TYPE_ICON[type]} size={14} />
      <span class="visually-hidden">{TYPE_LABEL[type]}</span>
    </span>
  );
}

export function StageBadge({ stage }: { stage: DesignStage }) {
  return (
    <Badge tone="neutral" hue={STAGE_HUE[stage]}>
      <span data-stage={stage}>{STAGE_LABEL[stage]}</span>
    </Badge>
  );
}

/** "Nov 4, in 2 days", in the colour of how soon it is; the words say it too. */
export function Due({ item, children }: { item: Pick<DesignRequestItem, 'dueDate' | 'stage'>; children?: ComponentChildren }) {
  const s = dueState(item);
  const tone = s === 'overdue' ? ' is-overdue' : s === 'soon' ? ' is-soon' : s === 'none' || item.stage === 'delivered' ? ' is-quiet' : '';
  return (
    <span class={`design-due${tone}`} data-due={s}>
      {children ?? dueText(item)}
    </span>
  );
}

export const High = () => (
  <span class="design-high" title="High urgency: the date cannot move">
    High
  </span>
);

/** A linked event's short date; a tentative (undated) event says so. */
export const eventDay = (e: { startsAt: string }) => (e.startsAt ? fmtShort(e.startsAt) : 'date not set');

/** What a request is for, in plain text: the event or the program. */
export const forText = (i: Pick<DesignRequestItem, 'event' | 'program'>) => i.event?.name ?? i.program ?? '';

/** Things that went wrong around the date: the event was cancelled, or now comes before the due date. */
export function trouble(i: Pick<DesignRequestItem, 'event' | 'dueDate'>): string | null {
  if (i.event?.status === 'cancelled') return 'Event cancelled';
  return i.dueDate && i.event?.startsAt && i.dueDate > pacificParts(i.event.startsAt).date ? 'Due after the event' : null;
}

/** The designer's picture, or a dashed "?"; the name is in the tooltip and for screen readers. */
export function DesignerMark({ item, meId }: { item: DesignRequestItem; meId: string }) {
  const a = item.assignee;
  const name = a ? `Designer: ${a.name}${a.id === meId ? ' (you)' : ''}` : 'No designer yet';
  return (
    <span class="design-who" title={name}>
      {a ? <Avatar name={a.name} id={a.id} src={a.avatarUrl} size="sm" /> : <span class="avatar-empty" aria-hidden="true">?</span>}
      <span class="visually-hidden">{name}</span>
    </span>
  );
}

/** A link to a request that opens its panel over the current view (a new tab keeps the plain address). */
export function requestLink(id: string, onOpen: (id: string) => void) {
  return {
    href: href.designRequest(id),
    onClick: (e: MouseEvent) => {
      if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      onOpen(id);
    },
  };
}
