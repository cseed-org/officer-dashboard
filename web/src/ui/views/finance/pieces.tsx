/** What every Requests & Finance tab shares: the money table, headings, filters and labels. */
import { createContext, type ComponentChildren } from 'preact';
import { createPortal } from 'preact/compat';
import { useContext } from 'preact/hooks';
import type { FinanceSummaryResponse, LookupsResponse } from '../../../lib/contracts';
import type { PurchaseStatus } from '../../../lib/domain';
import { STATUS_HUE, usageHue } from '../../../lib/colors';
import { dollars, formatCents, pct, STATUS_LABEL, STATUS_TONE } from '../../../lib/format';
import type { Loadable } from '../../../lib/api/useApi';
import { setParams } from '../../../lib/nav';
import { columnWidths } from '../../components/kit';
import { StatRow } from '../../components/StatRow';

export type Q = { fiscalYear: number; fundId?: string };

/** "budget vs actual" → "Budget vs actual": labels shared with other pages start with a capital here. */
export const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

const STATUS_HERE: Partial<Record<PurchaseStatus, string>> = { reimbursed: 'Awaiting payment' };
/** The whole story, where there is room for it: the payout was approved. */
export const statusText = (status: PurchaseStatus) => (status === 'reimbursed' ? 'Approved for payout, awaiting payment' : cap(STATUS_LABEL[status]));
/** Where a request is now, or with `full` all of `statusText`. */
export function Status({ status, full }: { status: PurchaseStatus; full?: boolean }) {
  return (
    <span class={`badge badge--${STATUS_TONE[status]}`} data-hue={STATUS_HUE[status] ?? undefined} data-status={status}>
      {(!full && STATUS_HERE[status]) || statusText(status)}
    </span>
  );
}

/** An amount, with a negative one in brackets. */
export function Signed({ cents: raw }: { cents: number }) {
  const cents = raw === 0 ? 0 : raw; // no "-$0.00"
  return <span class={cents < 0 ? 'check-bad' : undefined}>{cents < 0 ? `(${formatCents(-cents)})` : formatCents(cents)}</span>;
}
export const money = (cents: number) => <Signed cents={cents} />;

/** A heading over a table, with a note and one action at the right. */
export function Head({ id, title, note, children }: { id: string; title: ComponentChildren; note?: ComponentChildren; children?: ComponentChildren }) {
  return (
    <div class="fin-head">
      <h2 class="tidy-h" id={id}>
        {title}
      </h2>
      {note && <span class="tidy-note">{note}</span>}
      {children && <div class="fin-head-do">{children}</div>}
    </div>
  );
}

export interface MoneyColumn<T> {
  key: string;
  label: string;
  /** A shorter label for phones. */
  short?: string;
  render: (row: T) => ComponentChildren;
  /** Not a figure: aligned at the left. */
  text?: boolean;
  /** On phones it has a line of its own, without its label: say nothing a label is needed for. */
  line?: boolean;
  width?: string;
}
export interface MoneyTotal {
  key: string;
  label: ComponentChildren;
  /** One per column; null leaves the cell empty. */
  cells: ComponentChildren[];
  strong?: boolean;
  line?: string;
}

/**
 * A compact table of amounts: 38px rows, figures at the right, totals at the foot. With little
 * room a row is its name and main figure, over the other figures in even columns, each under its
 * label, so no amount is ever left out. A table of one or two figures stays a table.
 */
export function MoneyTable<T>({ caption, name, columns, rows, rowKey, totals = [], lead }: {
  caption: string;
  /** The first column. `width` is what is left over unless given. */
  name: { label: string; render: (row: T) => ComponentChildren; title?: (row: T) => string };
  columns: MoneyColumn<T>[];
  rows: T[];
  rowKey: (row: T) => string;
  totals?: MoneyTotal[];
  /** The column that stays beside the name on phones (the last one by default). */
  lead?: string;
}) {
  const main = lead ?? columns[columns.length - 1]!.key;
  const cell = (c: MoneyColumn<T>) => [c.text ? '' : 'num', c.key === main ? 'is-lead' : '', c.line ? 'is-line' : ''].filter(Boolean).join(' ') || undefined;
  const figures = columns.filter((c) => !c.text).length;
  const under = columns.filter((c) => c.key !== main && !c.line).length;
  const widths = columnWidths([{}, ...columns]);
  return (
    <div class={`fin-wrap${figures <= 2 && columns.length === figures ? ' is-narrow' : ' is-rows'}${columns.length > 5 ? ' is-wide' : ''}`} data-under={under}>
      <table class="fin-table" style={widths.table}>
        <caption class="visually-hidden">{caption}</caption>
        <thead>
          <tr>
            <th scope="col" style={{ '--w': widths.column({}) }}>{name.label}</th>
            {columns.map((c) => (
              <th scope="col" key={c.key} class={cell(c)} style={{ '--w': widths.column(c) }}>
                {c.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={rowKey(r)}>
              <td class="fin-name" title={name.title?.(r)}>
                {name.render(r)}
              </td>
              {columns.map((c) => (
                <td key={c.key} class={cell(c)} data-label={c.short ?? c.label}>
                  {c.render(r)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
        {totals.length > 0 && (
          <tfoot>
            {totals.map((t) => (
              <tr key={t.key} class={t.strong ? 'is-strong' : undefined} data-990-line={t.line}>
                <td class="fin-name">{t.label}</td>
                {columns.map((c, i) => (
                  <td key={c.key} class={cell(c)} data-label={c.short ?? c.label}>
                    {t.cells[i]}
                  </td>
                ))}
              </tr>
            ))}
          </tfoot>
        )}
      </table>
    </div>
  );
}

/** FinanceView's place for the open tab's figures. */
export const AboveTabsSlot = createContext<HTMLElement | null>(null);
export function AboveTabs({ children }: { children: ComponentChildren }) {
  const slot = useContext(AboveTabsSlot);
  return slot && createPortal(children, slot);
}

/** The year's budget in four figures: the same row on Budgets and Reports. */
export function BudgetFigures({ state }: { state: Loadable<FinanceSummaryResponse> }) {
  if (state.status === 'error') return null;
  const d = state.status === 'ready' ? state.data : null;
  const t = d?.totals;
  const used = t?.budgetCents ? (t.spentCents + t.committedCents) / t.budgetCents : null;
  const loading = !t;
  return (
    <AboveTabs>
      <StatRow
        label="Budget summary"
        tiles={[
          { label: 'Budget', icon: 'ledger', hue: 'blue', value: dollars(t?.budgetCents ?? 0), sub: d ? `FY${d.fiscalYear}, all year` : undefined, loading },
          { label: 'Spent', icon: 'wallet', hue: 'teal', value: dollars(t?.spentCents ?? 0), sub: 'Posted to the ledger', loading },
          { label: 'Committed', icon: 'file', hue: 'violet', value: dollars(t?.committedCents ?? 0), sub: 'Approved, not yet paid', loading },
          { label: 'Remaining', icon: 'check', hue: usageHue(used), value: dollars(t?.remainingCents ?? 0), alert: (t?.remainingCents ?? 0) < 0, sub: t?.budgetCents ? `${pct(Math.max(0, 1 - (used ?? 0)))} left` : 'No budget yet', loading },
        ]}
      />
    </AboveTabs>
  );
}

/** Under a table that one fund is chosen for, when all-funds budget lines stand in it. */
export const AllFundsNote = () => <p class="tidy-note">All funds: a budget every fund shares, with what every fund spent. This fund’s totals leave it out.</p>;

/** A toolbar's fiscal year and fund, for its `filters`. */
export const yearFund = (lookups: LookupsResponse | null, query: Q) => {
  const on = Number(!!lookups && query.fiscalYear !== lookups.currentFiscalYear) + Number(!!query.fundId);
  return {
    id: 'fin-filters',
    on,
    clear: on ? () => setParams({ fy: null, fund: null }, { replace: true }) : undefined,
    controls: <YearFund lookups={lookups} fy={query.fiscalYear} fundId={query.fundId ?? ''} />,
  };
};
function YearFund({ lookups, fy, fundId }: { lookups: LookupsResponse | null; fy: number | null; fundId: string }) {
  const current = lookups?.currentFiscalYear;
  return (
    <>
      <label class="visually-hidden" for="fin-fy">
        Fiscal year
      </label>
      <select id="fin-fy" class="select tools-pick" value={fy ?? ''} onChange={(e) => setParams({ fy: Number(e.currentTarget.value) === current ? null : e.currentTarget.value }, { replace: true })}>
        {current &&
          [current + 1, current, current - 1].map((y) => (
            <option value={y} key={y}>
              FY{y} (Jul {y - 1} – Jun {y})
            </option>
          ))}
      </select>
      <label class="visually-hidden" for="fin-fund">
        Fund
      </label>
      <select id="fin-fund" class="select tools-pick" value={fundId} data-filter-set={fundId ? '' : undefined} onChange={(e) => setParams({ fund: e.currentTarget.value || null }, { replace: true })}>
        <option value="">All funds</option>
        {lookups?.funds.map((f) => (
          <option value={f.id} key={f.id}>
            {f.name}
          </option>
        ))}
      </select>
    </>
  );
}
