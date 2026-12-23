import { useState } from 'preact/hooks';
import type { BudgetLine, BudgetsResponse, FinanceSummaryResponse, LookupsResponse } from '../../../lib/contracts';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { usageHue } from '../../../lib/colors';
import { dollarsToCents, fmtDate, formatCents, FUND_KIND_LABEL, pct, plural, RESTRICTION_LABEL } from '../../../lib/format';
import { plainClick, setParams } from '../../../lib/nav';
import { href } from '../../../lib/routes';
import { useAsk } from '../../components/ask';
import { DrawerBody, DrawerFoot, useDrawerForm } from '../../components/Drawer';
import { Icon } from '../../components/Icon';
import { CategoryDot } from '../../components/kit';
import { Async, Empty, errorMessage, ErrorState, Loading, Notice } from '../../components/states';
import { Toolbar } from '../../components/Toolbar';
import { AllFundsNote, BudgetFigures, cap, Head, money, MoneyTable, type Q, yearFund } from './pieces';

type Category = FinanceSummaryResponse['byCategory'][number];

const Account = ({ code, name }: { code: string; name: string }) => (
  <span class="fin-cat">
    <CategoryDot code={code} /> <span class="mono muted">{code}</span> {name}
  </span>
);

/** How much of a category is spent (solid) and committed (hatched). The figures stand beside it. */
function Used({ c }: { c: Category }) {
  const used = c.spentCents + c.committedCents;
  const rate = c.budgetCents ? used / c.budgetCents : null;
  const share = (cents: number) => ({ width: `${(Math.max(0, cents) / Math.max(c.budgetCents, used, 1)) * 100}%` });
  const over = used > c.budgetCents;
  return (
    <span class="fin-used" title={`${formatCents(c.spentCents)} spent and ${formatCents(c.committedCents)} committed of ${formatCents(c.budgetCents)}`}>
      <span class="budget-track" data-hue={usageHue(rate ?? (used > 0 ? 2 : 0))} aria-hidden="true">
        <span class="budget-spent" style={share(c.spentCents)} />
        <span class="budget-committed" style={share(c.committedCents)} />
      </span>
      <span class={over ? 'check-bad' : undefined}>
        {rate === null && used > 0 ? 'No budget' : pct(rate)}
        {over && <span class="visually-hidden"> (over budget)</span>}
      </span>
    </span>
  );
}

const Legend = () => (
  <span class="legend" aria-hidden="true">
    <span class="legend-item">
      <span class="swatch swatch--spent" /> Spent
    </span>
    <span class="legend-item">
      <span class="swatch swatch--committed" /> Committed
    </span>
  </span>
);

export function Budgets({ query, canApprove, lookups, tick }: { query: Q; canApprove: boolean; lookups: LookupsResponse | null; tick: number }) {
  const summary = useApi('financeSummary', { query }, tick);
  const lines = useApi('budgetsGet', { query: { fiscalYear: query.fiscalYear } }, tick);
  return (
    <div class="tidy">
      <BudgetFigures state={summary} />
      <Toolbar filters={yearFund(lookups, query)} note={summary.status === 'ready' ? `As of ${fmtDate(summary.data.asOf)}` : undefined} />
      <div class="fin-split">
        <Async state={summary} loading={<Loading rows={6} label="Loading the budget" />}>
          {(d) => (
            <div class="tidy">
              <section class="fin-section" aria-labelledby="by-category">
                <Head id="by-category" title="By category" note={d.byCategory.length + d.allFunds.length > 0 && <Legend />}>
                  <a class="data-link" href={href.finance('reports', { report: 'budget-vs-actual' })} onClick={(e) => openReport(e, 'budget-vs-actual')}>
                    Full report
                  </a>
                </Head>
                {d.byCategory.length + d.allFunds.length === 0 ? (
                  <Empty title="No budget set">Spending will appear against the annual budget once it is set.</Empty>
                ) : (
                  <MoneyTable
                    caption="Budget by category"
                    rows={[...d.byCategory.map((c) => ({ ...c, all: false })), ...d.allFunds.map((c) => ({ ...c, all: true }))]}
                    rowKey={(c) => `${c.account.id}${c.all ? '-all' : ''}`}
                    name={{
                      label: 'Category',
                      title: (c) => `${c.account.code} ${c.account.name}${c.all ? ', all funds' : ''}`,
                      render: (c) => (
                        <>
                          <Account {...c.account} />
                          {c.all && <span class="fin-kind"> All funds</span>}
                        </>
                      ),
                    }}
                    columns={[
                      { key: 'u', label: 'Used', text: true, width: '20%', render: (c) => <Used c={c} /> },
                      { key: 'b', label: 'Budget', width: '12%', render: (c) => formatCents(c.budgetCents) },
                      { key: 's', label: 'Spent', width: '12%', render: (c) => money(c.spentCents) },
                      { key: 'c', label: 'Committed', width: '12%', render: (c) => formatCents(c.committedCents) },
                      { key: 'r', label: 'Remaining', width: '12%', render: (c) => money(c.remainingCents) },
                    ]}
                  />
                )}
                {d.allFunds.length > 0 && <AllFundsNote />}
              </section>
              <section class="fin-section" aria-labelledby="funds">
                <Head id="funds" title="Funds">
                  <a class="data-link" href={href.finance('reports', { report: 'fund-balances' })} onClick={(e) => openReport(e, 'fund-balances')}>
                    Fund balances
                  </a>
                </Head>
                {d.funds.length === 0 ? (
                  <Empty title="No funds">Funds appear once they are set up.</Empty>
                ) : (
                  <MoneyTable
                    caption="Fund balances"
                    rows={d.funds}
                    rowKey={(f) => f.id}
                    name={{ label: 'Fund', title: (f) => f.name, render: (f) => <span class="cell-title">{f.name}</span> }}
                    columns={[
                      { key: 'k', label: 'Kind', text: true, line: true, width: '22%', render: (f) => `${cap(FUND_KIND_LABEL[f.kind])}, ${RESTRICTION_LABEL[f.restriction]}` },
                      { key: 'e', label: 'Ends', text: true, width: '16%', render: (f) => (f.endDate ? fmtDate(f.endDate) : <span class="muted">—</span>) },
                      { key: 'aw', label: 'Awarded', width: '12%', render: (f) => (f.awardedCents === null ? <span class="muted">—</span> : formatCents(f.awardedCents)) },
                      { key: 'b', label: 'Balance', width: '12%', render: (f) => money(f.balanceCents) },
                    ]}
                  />
                )}
              </section>
            </div>
          )}
        </Async>
        <section class="fin-section" id="budget-lines" aria-labelledby="budget-lines-h">
          <Head id="budget-lines-h" title="Budget lines" note={`FY${query.fiscalYear}, every fund`}>
            {canApprove && (
              <a
                class="btn btn--small"
                href={href.finance('budgets', { edit: 'budget' })}
                onClick={(e) => {
                  if (!plainClick(e)) return;
                  e.preventDefault();
                  setParams({ edit: 'budget', id: null, new: null, eventId: null });
                }}
              >
                Edit budget
              </a>
            )}
          </Head>
          <Async state={lines} loading={<Loading rows={5} label="Loading budget lines" />}>
            {(d) =>
              d.lines.length === 0 ? (
                <Empty title="No budget set">{canApprove ? 'Add a line per category to set the year’s budget.' : 'Setting the annual budget requires Approve purchases.'}</Empty>
              ) : (
                <MoneyTable
                  caption="Budget lines"
                  rows={d.lines}
                  rowKey={(l) => l.id}
                  name={{ label: 'Category', title: (l) => `${l.account.code} ${l.account.name}`, render: (l) => <Account {...l.account} /> }}
                  columns={[
                    { key: 'f', label: 'Fund', text: true, line: true, width: '35%', render: (l) => <span title={l.fund?.name}>{l.fund?.name ?? 'All funds'}</span> },
                    { key: 'n', label: 'Notes', text: true, line: true, width: '25%', render: (l) => l.notes && <span title={l.notes}>{l.notes}</span> },
                    { key: 'm', label: 'Amount', width: '15%', render: (l) => formatCents(l.amountCents) },
                  ]}
                  totals={[{ key: 't', label: 'Total', strong: true, cells: [null, null, formatCents(d.lines.reduce((s, l) => s + l.amountCents, 0))] }]}
                />
              )
            }
          </Async>
        </section>
      </div>
    </div>
  );
}

/** Keep the year and fund that are chosen here. */
function openReport(e: MouseEvent, report: string) {
  if (!plainClick(e)) return;
  e.preventDefault();
  setParams({ tab: 'reports', report });
}

type Draft = { key: string; accountId: string; fundId: string; amount: string; notes: string };
const toDraft = (l: BudgetLine, i: number): Draft => ({ key: `${l.id}-${i}`, accountId: l.account.id, fundId: l.fund?.id ?? '', amount: (l.amountCents / 100).toFixed(2), notes: l.notes ?? '' });
const said = (rows: Draft[]) => JSON.stringify(rows.map(({ key: _k, ...r }) => r));

/** Edit the year's budget, in the pop-up at `?edit=budget`. */
export function BudgetForm({ fiscalYear, lookups, onSaved }: { fiscalYear: number; lookups: LookupsResponse; onSaved: () => void }) {
  const state = useApi('budgetsGet', { query: { fiscalYear } });
  if (state.status === 'ready') return <BudgetEditor data={state.data} lookups={lookups} onSaved={onSaved} />;
  return <DrawerBody>{state.status === 'error' ? <ErrorState error={state.error} onRetry={state.reload} /> : <Loading rows={8} label="Loading budget lines" />}</DrawerBody>;
}

/** What is wrong with each line, by its key. */
function check(rows: Draft[]): Record<string, string> {
  const e: Record<string, string> = {};
  for (const r of rows) {
    const c = dollarsToCents(r.amount);
    if (!r.accountId) e[r.key] = 'Pick a category.';
    else if (c === null || Number.isNaN(c)) e[r.key] = 'Enter an amount, like 500.00.';
    else if (rows.some((other) => other !== r && other.accountId === r.accountId && (other.fundId === r.fundId || !other.fundId || !r.fundId))) e[r.key] = "An all-funds line can't sit next to a fund-specific line for the same category, or duplicate its category and fund.";
  }
  return e;
}

/** The whole fiscal year at once (PUT replaces every line). */
function BudgetEditor({ data, lookups, onSaved }: { data: BudgetsResponse; lookups: LookupsResponse; onSaved: () => void }) {
  const [saved, setSaved] = useState<Draft[]>(() => data.lines.map(toDraft));
  const [rows, setRows] = useState<Draft[]>(saved);
  const [version, setVersion] = useState(data.version);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<{ tone: 'positive' | 'negative'; text: string } | null>(null);
  const expense = lookups.expenseAccounts.filter((a) => a.type === 'expense');
  const edit = (next: Draft[]) => {
    setRows(next);
    setNotice(null);
    // A line that was refused loses its mark once it is right or removed; new ones wait for Save.
    const now = check(next);
    setErrors((e) => Object.fromEntries(Object.keys(e).flatMap((k) => (now[k] ? [[k, now[k]]] : []))));
  };
  const set = (key: string, patch: Partial<Draft>) => edit(rows.map((r) => (r.key === key ? { ...r, ...patch } : r)));
  const total = rows.reduce((s, r) => s + (dollarsToCents(r.amount) || 0), 0);
  const dirty = said(rows) !== said(saved);
  const { close } = useDrawerForm(dirty, busy);
  const ask = useAsk(version);

  const save = async () => {
    const e = check(rows);
    setErrors(e);
    if (Object.keys(e).length) {
      const first = rows.findIndex((r) => e[r.key]);
      requestAnimationFrame(() => document.getElementById(`bl-${e[rows[first]!.key]!.startsWith('Enter') ? 'm' : 'a'}-${first}`)?.focus());
      return;
    }
    if (!(await ask({ title: `Save the FY${data.fiscalYear} budget (${formatCents(total)} across ${rows.length} line${rows.length === 1 ? '' : 's'})?`, body: 'This replaces the year’s budget.', confirm: 'Save budget' }))) return;
    setBusy(true);
    setNotice(null);
    try {
      const next = await api('budgetsPut', {
        body: {
          fiscalYear: data.fiscalYear,
          version,
          lines: rows.map((r) => ({ accountId: r.accountId, fundId: r.fundId || null, amountCents: dollarsToCents(r.amount)!, notes: r.notes.trim() || null })),
        },
      });
      const drafts = next.lines.map(toDraft);
      setSaved(drafts);
      setVersion(next.version);
      setRows(drafts);
      setNotice({ tone: 'positive', text: `FY${data.fiscalYear} budget saved.` });
      onSaved();
    } catch (err) {
      setNotice({ tone: 'negative', text: errorMessage(err) });
    } finally {
      setBusy(false);
    }
  };

  const wrong = Object.keys(errors).length;
  return (
    <form
      class="drawer-form"
      noValidate
      data-budget-editor
      aria-busy={busy || undefined}
      onSubmit={(e) => {
        e.preventDefault();
        if (!busy && dirty) void save();
      }}
    >
      <DrawerBody inert={busy}>
        {rows.length === 0 && <Empty title="No budget set">Add a line per category to set the year’s budget.</Empty>}
        {rows.length > 0 && (
          <table class="fin-edit">
            <caption class="visually-hidden">Budget lines (editable)</caption>
            <thead>
              <tr>
                <th scope="col">Category</th>
                <th scope="col">Fund</th>
                <th scope="col" class="num">
                  Amount
                </th>
                <th scope="col">Notes</th>
                <th scope="col">
                  <span class="visually-hidden">Remove</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => {
                const error = errors[r.key];
                const bad = error ? { 'aria-invalid': true, 'aria-describedby': `bl-err-${i}` } : {};
                const amountWrong = !!error?.startsWith('Enter');
                return (
                  <tr key={r.key}>
                    <td class="is-category">
                      <label class="visually-hidden" for={`bl-a-${i}`}>
                        Category, line {i + 1}
                      </label>
                      <select id={`bl-a-${i}`} class="select" value={r.accountId} onChange={(e) => set(r.key, { accountId: e.currentTarget.value })} {...(amountWrong ? {} : bad)}>
                        <option value="">Choose…</option>
                        {expense.map((a) => (
                          <option value={a.id} key={a.id}>
                            {a.code} · {a.name}
                          </option>
                        ))}
                      </select>
                      {error && (
                        <p class="field-error" id={`bl-err-${i}`}>
                          {error}
                        </p>
                      )}
                    </td>
                    <td class="is-fund">
                      <label class="visually-hidden" for={`bl-f-${i}`}>
                        Fund, line {i + 1}
                      </label>
                      <select id={`bl-f-${i}`} class="select" title={lookups.funds.find((f) => f.id === r.fundId)?.name} value={r.fundId} onChange={(e) => set(r.key, { fundId: e.currentTarget.value })}>
                        <option value="">All funds</option>
                        {lookups.funds.map((f) => (
                          <option value={f.id} key={f.id}>
                            {f.name}
                          </option>
                        ))}
                      </select>
                    </td>
                    <td class="is-amount">
                      <label class="visually-hidden" for={`bl-m-${i}`}>
                        Amount, line {i + 1}
                      </label>
                      <span class="money">
                        <input id={`bl-m-${i}`} class="input input--money" inputMode="decimal" value={r.amount} onInput={(e) => set(r.key, { amount: e.currentTarget.value })} {...(amountWrong ? bad : {})} />
                      </span>
                    </td>
                    <td class="is-notes">
                      <label class="visually-hidden" for={`bl-n-${i}`}>
                        Notes, line {i + 1}
                      </label>
                      <input id={`bl-n-${i}`} class="input" title={r.notes || undefined} value={r.notes} maxLength={500} placeholder="Notes" onInput={(e) => set(r.key, { notes: e.currentTarget.value })} />
                    </td>
                    <td class="is-remove">
                      <button type="button" class="icon-btn" aria-label={`Remove line ${i + 1}`} title="Remove" onClick={() => edit(rows.filter((x) => x.key !== r.key))}>
                        <Icon name="trash" size={14} />
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
        <button type="button" class="btn btn--small fin-add" onClick={() => edit([...rows, { key: `new-${Date.now()}`, accountId: '', fundId: '', amount: '0.00', notes: '' }])}>
          <Icon name="plus" size={14} /> Add line
        </button>
      </DrawerBody>
      <DrawerFoot>
        <div class="drawer-foot-note fin-foot">
          <span class="fin-total">
            Total <output data-budget-total>{formatCents(total)}</output>
          </span>
          {wrong > 0 ? (
            <Notice tone="negative">{wrong === 1 ? 'One line needs attention.' : `${wrong} lines need attention.`}</Notice>
          ) : notice ? (
            <Notice tone={notice.tone}>{notice.text}</Notice>
          ) : dirty && !busy ? (
            <button
              type="button"
              class="linkish"
              onClick={() => {
                edit(saved);
                setErrors({});
              }}
            >
              Undo changes
            </button>
          ) : (
            <span>{plural(rows.length, 'line')}</span>
          )}
        </div>
        <button type="button" class="btn" onClick={close} disabled={busy}>
          {dirty ? 'Cancel' : 'Close'}
        </button>
        <button type="submit" class="btn btn--primary" disabled={busy || !dirty}>
          {busy ? 'Saving…' : 'Save budget'}
        </button>
      </DrawerFoot>
    </form>
  );
}
