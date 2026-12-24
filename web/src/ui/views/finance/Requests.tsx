import { useEffect, useRef, useState } from 'preact/hooks';
import type { PurchaseRequestListItem, PurchaseRequestsListQuery } from '../../../lib/contracts';
import type { PurchaseStatus } from '../../../core/constants';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { DEADLINE_OPEN, dueState } from '../../../lib/deadline';
import { cap, fmtDate, fmtShort, formatCents, plural, STATUS_LABEL } from '../../../lib/format';
import { setParams, useSearch } from '../../../lib/nav';
import { href } from '../../../lib/routes';
import { type Column, CategoryDot, DataTable, StatusBadge, statusText } from '../../components/kit';
import { StatRow } from '../../components/StatRow';
import { Async, Empty, ErrorState, Loading } from '../../components/states';
import { Toolbar, ToolbarSearch } from '../../components/Toolbar';
import { AboveTabs } from './pieces';

type Scope = 'mine' | 'all';
type StatusFilter = NonNullable<PurchaseRequestsListQuery['status']> | 'any';

/** Filter chips, in lifecycle order. `pending` = submitted, awaiting approval. */
const FILTERS: { key: StatusFilter; label: string; statuses: PurchaseStatus[] }[] = [
  { key: 'any', label: 'Any status', statuses: [] },
  { key: 'pending', label: 'Pending', statuses: ['submitted'] },
  { key: 'draft', label: 'Drafts', statuses: ['draft'] },
  { key: 'approved', label: 'Approved', statuses: ['approved'] },
  { key: 'fulfilling', label: cap(STATUS_LABEL.fulfilling), statuses: ['fulfilling'] },
  { key: 'fulfilled', label: cap(STATUS_LABEL.fulfilled), statuses: ['fulfilled'] },
  { key: 'reimbursed', label: 'Awaiting payment', statuses: ['reimbursed'] },
  { key: 'denied', label: 'Denied', statuses: ['denied'] },
  { key: 'closed', label: 'Closed', statuses: ['closed'] },
  { key: 'cancelled', label: 'Cancelled', statuses: ['cancelled'] },
];

type Counts = Partial<Record<PurchaseStatus, number>>;
/** Everyone's, like the figure it is on: without the scope an officer would land on only their own. */
const PENDING = href.requests({ scope: 'all', status: 'pending' });
/** The figures count every request the person may see, whatever the list below shows. `retry`: they could not be loaded. */
type StatCounts = { counts: Counts | null; retry?: () => void; canApprove: boolean; onPending: () => void };
const countOf = (counts: Counts, ...statuses: PurchaseStatus[]) => statuses.reduce((sum, s) => sum + (counts[s] ?? 0), 0);
type Totals = { budgetCents: number; spentCents: number; committedCents: number };
/** The budget tile: figures, a skeleton, or "unavailable" with a retry. */
type Budget = { kind: 'ready'; totals: Totals } | { kind: 'loading' } | { kind: 'error'; retry: () => void };

/** Budget figures come from the finance summary; `tick` refetches them after a request changes. */
function BudgetTile({ fy, tick, ...c }: StatCounts & { fy: number; tick: number }) {
  const summary = useApi('financeSummary', { query: { fiscalYear: fy } }, { fiscalYear: fy, tick });
  const budget: Budget = summary.status === 'ready' ? { kind: 'ready', totals: summary.data.totals } : summary.status === 'error' ? { kind: 'error', retry: summary.reload } : { kind: 'loading' };
  return <StatRowFor {...c} budget={budget} />;
}

function RequestStats({ fy, tick, fyFailed, onRetryFy, ...c }: StatCounts & { fy: number | null; tick: number; fyFailed: boolean; onRetryFy: () => void }) {
  if (fy) return <BudgetTile fy={fy} tick={tick} {...c} />;
  return <StatRowFor {...c} budget={fyFailed ? { kind: 'error', retry: onRetryFy } : { kind: 'loading' }} />;
}

function Unavailable({ retry }: { retry: () => void }) {
  return <>Unavailable · <button type="button" class="linkish" onClick={retry}>Retry</button></>;
}

function StatRowFor({ counts, retry, canApprove, onPending, budget }: StatCounts & { budget: Budget }) {
  const count = (sub: string, ...statuses: PurchaseStatus[]) =>
    counts ? { value: countOf(counts, ...statuses), sub } : retry ? { value: '—', sub: <Unavailable retry={retry} /> } : { value: 0, sub, loading: true };
  const t = budget.kind === 'ready' ? budget.totals : null;
  const used = t && t.budgetCents ? (t.spentCents + t.committedCents) / t.budgetCents : null;
  const spend =
    budget.kind === 'error'
      ? { value: '—', sub: <Unavailable retry={budget.retry} /> }
      : t
        ? { value: t.budgetCents ? `${Math.round((used ?? 0) * 100)}%` : '—', sub: t.budgetCents ? `${formatCents(t.spentCents + t.committedCents)} of ${formatCents(t.budgetCents)}` : 'No budget set' }
        : { value: 0, sub: undefined };
  return (
    <AboveTabs>
      <StatRow
        label="Requests summary"
        tiles={[
          { label: 'Pending', icon: 'inbox', hue: 'amber', ...count('Awaiting approval', 'submitted'), alert: canApprove && !!counts?.submitted, href: retry ? undefined : PENDING, onFollow: onPending },
          { label: 'Approved or bought', icon: 'check', hue: 'green', ...count('Being bought or delivered', 'approved', 'fulfilling', 'fulfilled') },
          { label: 'Awaiting payment', icon: 'wallet', hue: 'teal', ...count('Reimbursement due', 'reimbursed') },
          { label: 'Spend vs budget', icon: 'pie', hue: 'green', ...spend, alert: used !== null && used > 1, loading: budget.kind === 'loading' },
        ]}
      />
    </AboveTabs>
  );
}

/** "Dec 16 in 7 days"; a request that is bought, denied or closed shows only its date. */
function Needed({ r }: { r: PurchaseRequestListItem }) {
  if (!r.neededBy) return <span class="muted">—</span>;
  const date = <time dateTime={r.neededBy}>{fmtShort(r.neededBy)}</time>;
  if (!DEADLINE_OPEN.includes(r.status)) return date;
  const due = dueState(r.neededBy);
  return (
    <span class={`fin-due due--${due.tone}`} data-due={due.tone}>
      {date}{' '}
      <span class="fin-due-in">
        {due.tone === 'overdue' ? (
          <>
            overdue<span class="visually-hidden">{due.label.replace('overdue', '')}</span>
          </>
        ) : (
          due.label.replace(/^due /, '')
        )}
      </span>
    </span>
  );
}

const neededTitle = (r: PurchaseRequestListItem) => (r.neededBy ? `${fmtDate(r.neededBy)}${DEADLINE_OPEN.includes(r.status) ? `, ${dueState(r.neededBy).label}` : ''}` : undefined);
const fundOf = (r: PurchaseRequestListItem) => `${r.expenseAccount.name} · ${r.fund.code}`;

const columns = (showRequester: boolean): Column<PurchaseRequestListItem>[] => [
  {
    key: 'title',
    label: 'Request',
    primary: true,
    title: (r) => `${r.title}, #${r.number}${r.type === 'reimbursement' ? ', reimbursement' : ''}`,
    render: (r) => (
      <span class="fin-title">
        <a class="cell-title" href={href.request(r.id)} data-request-link={r.number}>
          {r.title}
        </a>
        <span class="visually-hidden"> #{r.number}</span>
        {r.type === 'reimbursement' && <span class="fin-kind">Reimbursement</span>}
      </span>
    ),
  },
  { key: 'vendor', label: 'Vendor', width: '9%', hideUnder: 1000, title: (r) => r.vendor, render: (r) => r.vendor },
  ...(showRequester ? [{ key: 'who', label: 'Requester', width: '104px', hideUnder: 620 as const, title: (r: PurchaseRequestListItem) => r.requester.name, render: (r: PurchaseRequestListItem) => r.requester.name }] : []),
  {
    key: 'cat',
    label: 'Category · fund',
    width: '22%',
    hideUnder: 760,
    title: fundOf,
    render: (r) => (
      <span class="fin-cat">
        <CategoryDot code={r.expenseAccount.code} /> {fundOf(r)}
      </span>
    ),
  },
  { key: 'status', label: 'Status', width: '138px', phone: 'status', title: (r) => statusText(r.status), render: (r) => <StatusBadge status={r.status} /> },
  { key: 'due', label: 'Needed by', width: '138px', title: neededTitle, render: (r) => <Needed r={r} /> },
  { key: 'total', label: 'Total', width: '100px', num: true, phone: 'figure', render: (r) => formatCents(r.totalCents) },
];

/** "Reimbursement · Costco · Priya Shah · by Dec 16": a row's second line on phones. Only who gives way. */
const phoneLine = (showRequester: boolean) => (r: PurchaseRequestListItem) => {
  const open = !!r.neededBy && DEADLINE_OPEN.includes(r.status);
  const tone = open ? dueState(r.neededBy!).tone : null;
  return (
    <span class="fin-line">
      {r.type === 'reimbursement' && <span>{'Reimbursement · '}</span>}
      <span class="fin-line-who">{[r.vendor, showRequester && r.requester.name].filter(Boolean).join(' · ')}</span>
      {open && (
        <span data-line-due>
          {' · '}
          <span class={tone === 'overdue' ? 'check-bad' : undefined}>{tone === 'overdue' ? `overdue, ${fmtShort(r.neededBy!)}` : `by ${fmtShort(r.neededBy!)}`}</span>
        </span>
      )}
    </span>
  );
};

export function Requests({ canApprove, tick, fy, fyFailed, onRetryFy }: { canApprove: boolean; tick: number; fy: number | null; fyFailed: boolean; onRetryFy: () => void }) {
  const search = useSearch();
  // Approvers start with all requests.
  const scope: Scope = (search.get('scope') as Scope | null) ?? (canApprove ? 'all' : 'mine');
  const s = search.get('status') as StatusFilter | null;
  const status: StatusFilter = s && FILTERS.some((f) => f.key === s) ? s : 'any';
  const sort: 'newest' | 'deadline' = search.get('sort') === 'deadline' ? 'deadline' : 'newest';
  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  useEffect(() => {
    const t = setTimeout(() => setDebounced(q.trim()), 250);
    return () => clearTimeout(t);
  }, [q]);

  const state = useApi('requestsList', { query: { scope, status: status === 'any' ? undefined : status, q: debounced || undefined, sort, limit: 100 } }, { scope, status, debounced, sort, tick });
  const pageIdentity = JSON.stringify([scope, status, debounced, sort, tick]);
  const currentPage = useRef({ identity: pageIdentity });
  // A new generation also distinguishes A -> B -> A from an old A cursor.
  if (currentPage.current.identity !== pageIdentity) currentPage.current = { identity: pageIdentity };
  const generation = currentPage.current;
  const [pagination, setPagination] = useState({ generation, busy: false, error: null as unknown });
  const moreBusy = pagination.generation === generation && pagination.busy;
  const moreError = pagination.generation === generation ? pagination.error : null;
  const pageLock = useRef<typeof generation | null>(null);
  const more = async () => {
    if (state.status !== 'ready' || !state.data.nextCursor || pageLock.current === generation) return;
    const active = () => currentPage.current === generation;
    pageLock.current = generation; setPagination({ generation, busy: true, error: null });
    try {
      const next = await api('requestsList', { query: { scope, status: status === 'any' ? undefined : status, q: debounced || undefined, sort, limit: 100, cursor: state.data.nextCursor } });
      if (!active()) return;
      state.set((current) => ({ ...next, items: [...current.items, ...next.items.filter((r) => !current.items.some((old) => old.id === r.id))] }));
    } catch (error) { if (active()) setPagination({ generation, busy: false, error }); }
    finally {
      if (active()) { pageLock.current = null; setPagination((p) => ({ ...p, busy: false })); }
    }
  };
  const counts = state.status === 'ready' ? state.data.counts : {};
  const countFor = (f: (typeof FILTERS)[number]) =>
    f.key === 'any' ? Object.values(counts).reduce((a, b) => a + (b ?? 0), 0) : f.statuses.reduce((a, st) => a + (counts[st] ?? 0), 0);
  const visibleFilters = FILTERS.filter((f) => f.key === 'any' || f.key === status || countFor(f) > 0);
  const all = useApi('requestsList', { query: { scope: 'all', limit: 1 } }, { tick });
  // The last ones stay while they load again. After a failure they may be wrong, also during the next try.
  const figures = useRef<Counts | null>(null);
  if (all.status !== 'loading') figures.current = all.data?.counts ?? null;
  const scopeSet = scope !== (canApprove ? 'all' : 'mine');
  const clearSearch = () => {
    setQ('');
    setDebounced('');
  };
  /** The order is no filter, so it stays, except where it may be why nothing matches. */
  const clearFilters = (order = false) => {
    clearSearch();
    setParams({ status: null, scope: null, ...(order && { sort: null }) }, { replace: true });
  };
  return (
    <div class="tidy">
      <RequestStats fy={fy} counts={figures.current} retry={all.status === 'error' ? all.reload : undefined} canApprove={canApprove} onPending={clearSearch} tick={tick} fyFailed={fyFailed} onRetryFy={onRetryFy} />
      <div class="tidy-card">
        <div class="tidy-card-tools">
          <Toolbar filters={{ id: 'req-filters', on: Number(scopeSet) + Number(status !== 'any'), clear: scopeSet || status !== 'any' || q ? clearFilters : undefined, controls: <>
            <div class="segmented" role="group" aria-label="Whose requests">
              {(['mine', 'all'] as const).map((k) => (
                <button type="button" class="segment" key={k} aria-pressed={scope === k} onClick={() => setParams({ scope: k }, { replace: true })}>
                  {k === 'mine' ? 'Mine' : canApprove ? 'All officers' : 'Everyone'}
                </button>
              ))}
            </div>
            <div class="fin-sort">
              <label class="visually-hidden" for="req-sort">
                Sort
              </label>
              <select id="req-sort" class="select tools-pick" value={sort} onChange={(e) => setParams({ sort: e.currentTarget.value === 'deadline' ? 'deadline' : null }, { replace: true })}>
                <option value="newest">Newest first</option>
                <option value="deadline">Needed by, soonest first</option>
              </select>
            </div>
            <div class="chips fin-chips" role="group" aria-label="Filter by status">
              {visibleFilters.map((f) => (
                <button type="button" class="chip" aria-pressed={status === f.key} onClick={() => setParams({ status: f.key === 'any' ? null : f.key }, { replace: true })} key={f.key}>
                  {f.label}
                  {state.status === 'ready' && <span class="chip-count">{countFor(f)}</span>}
                </button>
              ))}
            </div>
          </> }}>
            <ToolbarSearch id="req-search" label="Search requests" placeholder="Title, vendor or #" value={q} onInput={setQ} />
          </Toolbar>
        </div>

        <Async state={state} loading={<Loading rows={6} label="Loading requests" />}>
          {(d) =>
            d.items.length === 0 ? (
              status !== 'any' || debounced || sort === 'deadline' ? (
                <div class="fin-none" data-state="empty">
                  <p>No requests match.</p>
                  {sort === 'deadline' && <p class="tidy-note">This order lists only requests with a needed-by date.</p>}
                  <button type="button" class="btn btn--small" onClick={() => clearFilters(true)}>
                    Clear filters
                  </button>
                </div>
              ) : scope === 'mine' ? (
                <Empty title="You haven't asked for anything yet" action={<a class="btn btn--primary" href={href.newRequest()}>New request</a>}>
                  Need supplies, food or a reimbursement? Submit a request for review.
                </Empty>
              ) : (
                <Empty title="No requests yet">Purchase requests from every officer show here.</Empty>
              )
            ) : (
              <>
                <DataTable
                  compact
                  caption="Purchase requests"
                  rows={d.items}
                  columns={columns(scope === 'all')}
                  rowKey={(r) => r.id}
                  phoneLine={phoneLine(scope === 'all')}
                  onOpen={(r) => setParams({ id: r.id, new: null, eventId: null, edit: null })}
                />
                <p class="list-foot">
                  <span>
                    {/* The counts include requests without a date, which this order leaves out. */}
                    {d.nextCursor ? (sort === 'deadline' ? `First ${d.items.length} requests with a needed-by date` : `First ${d.items.length} of ${countFor(FILTERS.find((f) => f.key === status)!)} requests`) : plural(d.items.length, 'request')} · {formatCents(d.items.reduce((sum, r) => sum + r.totalCents, 0))} {d.nextCursor ? 'shown' : 'total'}
                  </span>
                  {d.nextCursor && (
                    <button type="button" class="btn btn--small" disabled={moreBusy} onClick={() => void more()}>
                      {moreBusy ? 'Loading…' : 'Show more'}
                    </button>
                  )}
                </p>
                {moreError != null && <ErrorState error={moreError} onRetry={() => void more()} />}
              </>
            )
          }
        </Async>
      </div>
    </div>
  );
}
