import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import type { EventsListItem } from '../../../lib/contracts';
import { fmtShort, fmtWeekday } from '../../../lib/format';
import { href } from '../../../lib/routes';
import { Icon } from '../../components/Icon';
import { type Missing, notReady, type Unfinished } from './groups';
import { EventLink, isTentative, PanelLink, tentativeRange } from './shared';
import { GROUP_HEADING } from './useEventChanges';

const REASON: Record<Missing, string> = { publishing: 'Never published', date: 'No date was set', guests: 'No guest list yet', checkIns: 'No check-ins yet' };
/** A box shows this many events until it is asked for all: an old club can have years of them. */
const SHOWN = 5;

function Box<T>({ id, headingId, title, note, items, all, item }: { id: string; headingId: string; title: string; note?: string; items: T[]; all: boolean; item: (row: T) => ComponentChildren }) {
  const [opened, setOpened] = useState(false);
  const shown = all || opened ? items : items.slice(0, SHOWN);
  return (
    <section class="ev-box" id={id} aria-labelledby={headingId}>
      <h2 class="tidy-h" id={headingId} tabIndex={-1}>
        {title} <span class="fold-count">· {items.length}</span>
      </h2>
      {note && <p class="tidy-note">{note}</p>}
      <ul>{shown.map(item)}</ul>
      {items.length > SHOWN && !all && (
        <button type="button" class="linkish ev-box-more" aria-expanded={opened} onClick={() => setOpened(!opened)}>
          {opened ? 'Show fewer' : `Show all ${items.length}`}
        </button>
      )}
    </section>
  );
}

const when = (e: EventsListItem) => (isTentative(e) ? tentativeRange(e) : `${fmtWeekday(e.startsAt)}, ${fmtShort(e.startsAt)}`);

/** Over, but something is missing. `saving` are the events whose "No guest list" is on its way. */
export function WrapUpBox({ items, all, saving, onNoGuestList }: { items: Unfinished[]; all: boolean; saving: string[]; onNoGuestList: (e: EventsListItem) => void }) {
  const onlyGuests = items.every((u) => u.missing === 'guests');
  return (
    <Box
      id="events-wrap-up"
      headingId={GROUP_HEADING.wrapUp}
      title="To wrap up"
      note={onlyGuests ? 'These are over, but their guest list is missing.' : 'These are over, but something is missing.'}
      items={items}
      all={all}
      item={({ event: e, missing }) => (
        <li key={e.id} data-event-row={e.id} data-missing={missing}>
          <div>
            <EventLink e={e} />
            <span class="ev-sub">{[when(e), e.hostTeams.map((t) => t.name).join(', '), !onlyGuests && REASON[missing]].filter(Boolean).join(' · ')}</span>
          </div>
          <div class="ev-box-do">
            {missing === 'publishing' || missing === 'date' ? (
              <PanelLink class="btn btn--small" href={href.eventEdit(e.id)} panel={{ edit: e.id }} aria-label={`${missing === 'date' ? 'Set the date' : 'Open draft'}: ${e.name}`}>
                {missing === 'date' ? 'Set the date' : 'Open draft'}
              </PanelLink>
            ) : (
              <PanelLink class="btn btn--small" href={href.eventImport(e.id)} panel={{ import: e.id }} aria-label={`Import Luma data for ${e.name}`} data-import-for={e.id}>
                <Icon name="upload" size={14} /> Import Luma data
              </PanelLink>
            )}
            {/* The server refuses any edit but the status until an event has a lead and a host team. */}
            {missing === 'guests' && e.host && e.hostTeams.length > 0 && (
              <button type="button" class="ev-quiet" aria-label={`No guest list for ${e.name}`} disabled={saving.includes(e.id)} onClick={() => onNoGuestList(e)} data-no-guest-list={e.id}>
                {saving.includes(e.id) ? 'Saving…' : 'No guest list'}
              </button>
            )}
          </div>
        </li>
      )}
    />
  );
}

export function NotReadyBox({ items, all }: { items: EventsListItem[]; all: boolean }) {
  return (
    <Box
      id="events-not-ready"
      headingId="events-not-ready-h"
      title="Not ready yet"
      items={items}
      all={all}
      item={(e) => (
        <li key={e.id}>
          <EventLink e={e} />
          <span class="ev-sub">{notReady(e)}</span>
        </li>
      )}
    />
  );
}
