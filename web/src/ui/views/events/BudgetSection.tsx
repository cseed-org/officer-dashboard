import type { EventDetailResponse } from '../../../lib/contracts';
import { formatCents, plural } from '../../../lib/format';
import { href } from '../../../lib/routes';
import { StatusBadge } from '../../components/kit';
import { followLeaving, type Leave } from './shared';

type Requests = EventDetailResponse['requests'];

/** What the event's requests add up to. A denied request is listed but costs nothing. */
const total = (requests: Requests) => requests.reduce((n, r) => (r.status === 'denied' ? n : n + r.totalCents), 0);

/** The section's line when it is closed. */
export const budgetSummary = (detail: EventDetailResponse | null) =>
  !detail ? 'After you save' : detail.requests.length ? `${plural(detail.requests.length, 'request')}, ${formatCents(total(detail.requests))}` : 'None yet';

/** The purchase requests made for this event and their total. Events have no budget figure of their own. */
export function BudgetSection({ detail, leave }: { detail: EventDetailResponse | null; leave: Leave }) {
  if (!detail) return <p class="field-hint">Save the event first. Then you can make purchase requests for it here.</p>;
  const { event, requests } = detail;
  return (
    <>
      {requests.length > 0 && (
        <ul class="fold-rows">
          {requests.map((r) => (
            <li class="fold-row" key={r.id} data-event-request={r.id}>
              <a href={href.request(r.id)} title={r.title} onClick={followLeaving(leave)}>
                {r.title}
              </a>
              <StatusBadge status={r.status} />
              <span class="num">{formatCents(r.totalCents)}</span>
            </li>
          ))}
          <li class="fold-row is-total" data-budget-total>
            <span>Total</span>
            <span class="num">{formatCents(total(requests))}</span>
          </li>
        </ul>
      )}
      <p>
        <a class="btn btn--small" href={href.newRequest(event.id)} onClick={followLeaving(leave)}>
          New request
        </a>
      </p>
    </>
  );
}
