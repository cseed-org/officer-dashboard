import type { PurchaseRequestListItem } from '../../lib/contracts';
import { fmtShort, formatCents, TYPE_LABEL } from '../../lib/format';
import { href } from '../../lib/routes';
import type { Column } from '../components/kit';
import { Status } from './finance/pieces';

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
