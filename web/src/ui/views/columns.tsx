import type { EventListItem, PurchaseRequestListItem } from '../../lib/contracts';
import { fmtDate, fmtShort, fmtWeekday, formatCents, pct, TYPE_LABEL } from '../../lib/format';
import { href } from '../../lib/routes';
import type { Hue } from '../../lib/colors';
import { type Column, Meter } from '../components/kit';
import { Status } from './finance/pieces';

const upcoming = (e: EventListItem, now: number) => new Date(e.startsAt).getTime() > now;

export function RateCell({ rate, label, hue }: { rate: number | null; label: string; hue?: Hue }) {
  return (
    <span class="rate-cell">
      <span class="num">{pct(rate)}</span>
      <Meter value={rate} label={label} hue={hue} />
    </span>
  );
}

export function eventColumns(now = Date.now(), opts: { compact?: boolean } = {}): Column<EventListItem>[] {
  return [
    {
      key: 'name',
      label: 'event',
      primary: true,
      render: (e) => (
        <>
          <a class="cell-title" href={href.event(e.id)} data-event-link={e.id}>
            {e.name}
          </a>
          <span class="cell-sub">
            {fmtWeekday(e.startsAt)} {fmtDate(e.startsAt)}
            {e.location ? ` · ${e.location}` : ''}
            {upcoming(e, now) ? ' · upcoming' : ''}
          </span>
        </>
      ),
    },
    ...(opts.compact ? [] : [{ key: 'host', label: 'host', hideOnPhone: true, render: (e: EventListItem) => e.host?.name ?? <span class="muted">—</span> }]),
    { key: 'reg', label: 'registered', num: true, render: (e) => e.metrics.registered },
    {
      key: 'checkin',
      label: 'checked in',
      render: (e) => (upcoming(e, now) ? <span class="muted small">not yet</span> : <RateCell rate={e.metrics.checkInRate} label={`${e.name} check-in rate`} hue="teal" />),
    },
    {
      key: 'refl',
      label: 'reflected',
      render: (e) =>
        upcoming(e, now) ? (
          <span class="muted small">not yet</span>
        ) : (
          <span>
            <RateCell rate={e.metrics.reflectionRate} label={`${e.name} reflection rate`} hue="violet" />
            {e.metrics.unmatchedReflections > 0 && (
              <span class="flag" title="Reflections from emails that never checked in">
                ⚠ {e.metrics.unmatchedReflections} unmatched
              </span>
            )}
          </span>
        ),
    },
  ];
}

/** An event's purchase requests: one compact row each. */
export const requestColumns: Column<PurchaseRequestListItem>[] = [
  {
    key: 'title',
    label: 'Request',
    primary: true,
    title: (r) => `${r.title}, #${r.number}, ${TYPE_LABEL[r.type]}`,
    render: (r) => (
      <a class="cell-title" href={href.request(r.id)} data-request-link={r.number}>
        {r.title}
      </a>
    ),
  },
  { key: 'vendor', label: 'Vendor', width: '18%', hideUnder: 620, title: (r) => r.vendor, render: (r) => r.vendor },
  { key: 'who', label: 'Requester', width: '18%', title: (r) => r.requester.name, render: (r) => r.requester.name },
  { key: 'status', label: 'Status', width: '142px', phone: 'status', render: (r) => <Status status={r.status} /> },
  { key: 'total', label: 'Total', width: '100px', num: true, phone: 'figure', render: (r) => formatCents(r.totalCents) },
];
/** A row's second line on phones. */
export const requestLine = (r: PurchaseRequestListItem) => [r.vendor, r.requester.name, r.neededBy && `by ${fmtShort(r.neededBy)}`].filter(Boolean).join(' · ');
