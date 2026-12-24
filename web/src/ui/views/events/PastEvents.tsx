import { useRef } from 'preact/hooks';
import type { EventsListItem } from '../../../lib/contracts';
import { monthLabel } from '../../../lib/calendar';
import { pct } from '../../../lib/format';
import { Fold, Folds } from '../../components/Fold';
import { type Column, DataTable } from '../../components/kit';
import { byMonth, type EventGroups, firstDay } from './groups';
import { EventLink, hostLabel, openEvent, whenText } from './shared';
import { GROUP_HEADING } from './useMovedEvent';
import type { useOpenGroups } from './useOpenGroups';

const dash = <span class="muted">—</span>;
const noGuests = (e: EventsListItem) => e.guestData === 'notNeeded' && e.metrics.registered === 0;

const COLUMNS: Column<EventsListItem>[] = [
  { key: 'name', label: 'Event', primary: true, width: '29%', title: (e) => e.name, render: (e) => <EventLink e={e} class="cell-title" /> },
  { key: 'when', label: 'When', width: '20%', title: whenText, render: whenText },
  { key: 'place', label: 'Place', width: '17%', hideUnder: 760, title: (e) => e.location ?? undefined, render: (e) => e.location ?? dash },
  { key: 'host', label: 'Host', width: '20%', hideUnder: 760, title: (e) => hostLabel(e) ?? undefined, render: (e) => hostLabel(e) ?? dash },
  { key: 'registered', label: 'Registered', width: '96px', num: true, render: (e) => (noGuests(e) ? dash : e.metrics.registered) },
  {
    key: 'checked-in',
    label: 'Checked in',
    width: '112px',
    num: true,
    phone: 'figure',
    render: (e) =>
      noGuests(e) ? (
        <span class="muted">No Luma</span>
      ) : (
        <>
          {e.metrics.checkedIn}
          <span class="ev-pct">{pct(e.metrics.checkInRate)}</span>
        </>
      ),
  },
];
const phoneLine = (e: EventsListItem) => [whenText(e), e.location].filter(Boolean).join(' · ');

/** One vote per event. One where nobody was checked in says nothing about turnout. */
function averageCheckIn(events: EventsListItem[]) {
  const rates = events.filter((e) => e.metrics.checkedIn > 0).flatMap((e) => e.metrics.checkInRate ?? []);
  return rates.length ? `${pct(rates.reduce((a, b) => a + b, 0) / rates.length)} checked in on average` : null;
}

/** The groups that start folded: what is done, and what was called off. */
export function PastEvents({ groups, folds, searching }: { groups: EventGroups; folds: ReturnType<typeof useOpenGroups>; searching: boolean }) {
  const { completed, cancelled } = groups;
  // Years of rows wait until their group is first opened; closing it then folds them away as they are.
  const opened = useRef(false);
  opened.current ||= folds.isOpen('completed');
  if (!completed.length && !cancelled.length) return null;
  return (
    <div class="ev-folds">
      <Folds>
        {completed.length > 0 && (
          <Fold
            id="events-completed"
            buttonId={GROUP_HEADING.completed}
            level={2}
            title="Completed"
            count={completed.length}
            summary={searching ? null : averageCheckIn(completed)}
            open={folds.isOpen('completed')}
            onToggle={() => folds.toggle('completed')}
          >
            {opened.current && (
              <DataTable
                compact
                caption="Completed events"
                rows={[]}
                groups={byMonth(completed, firstDay).map((m) => ({ id: m.month, label: monthLabel(m.month), rows: m.rows }))}
                plainGroups
                columns={COLUMNS}
                rowKey={(e) => e.id}
                phoneLine={phoneLine}
                onOpen={openEvent}
              />
            )}
          </Fold>
        )}
        {cancelled.length > 0 && (
          <Fold
            id="events-cancelled"
            buttonId={GROUP_HEADING.cancelled}
            level={2}
            title="Cancelled"
            count={cancelled.length}
            summary={cancelled.map((e) => e.name).join(', ')}
            open={folds.isOpen('cancelled')}
            onToggle={() => folds.toggle('cancelled')}
          >
            <ul class="ev-off">
              {cancelled.map((e) => (
                <li key={e.id}>
                  <EventLink e={e} />
                  <span class="muted">{phoneLine(e)}</span>
                </li>
              ))}
            </ul>
          </Fold>
        )}
      </Folds>
    </div>
  );
}
