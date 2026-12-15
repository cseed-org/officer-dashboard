/** The finance reports: one at a time, each with its own table, totals and CSV. */
import type { ComponentChildren } from 'preact';
import type { FinanceReportResponse, LookupsResponse } from '../../../lib/contracts';
import { FINANCE_REPORTS, OFFICER_FINANCE_REPORTS, type FinanceReport } from '../../../core/constants';
import { endpointUrl } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { fmtDate, fmtDateTime, formatCents, pct, REPORT_LABEL, RESTRICTION_LABEL } from '../../../lib/format';
import { setParams } from '../../../lib/nav';
import { CategoryDot } from '../../components/kit';
import { Async, Empty, Loading } from '../../components/states';
import { Toolbar, ToolbarSelect } from '../../components/Toolbar';
import { AllFundsNote, BudgetFigures, cap, Head, money, type MoneyColumn, MoneyTable, type MoneyTotal, type Q, yearFund } from './pieces';

const ORDER: FinanceReport[] = ['budget-vs-actual', 'fund-balances', 'statement-of-activities', 'statement-of-financial-position', 'statement-of-functional-expenses', 'form-990', 'trial-balance'];

export function Reports({ query, canApprove, active, lookups }: { query: Q; canApprove: boolean; active: string | null; lookups: LookupsResponse | null }) {
  const allowed: FinanceReport[] = canApprove ? [...FINANCE_REPORTS].sort((a, b) => ORDER.indexOf(a) - ORDER.indexOf(b)) : [...OFFICER_FINANCE_REPORTS];
  const report: FinanceReport = active && (allowed as string[]).includes(active) ? (active as FinanceReport) : allowed[0]!;
  const summary = useApi('financeSummary', { query });
  return (
    <div class="tidy">
      <BudgetFigures state={summary} />
      <div class="tidy-list">
        <Toolbar filters={yearFund(lookups, query)}>
          {/* Phones pick the report here; wider screens have a button for each. */}
          <div class="fin-report">
            <ToolbarSelect aria-label="Report" value={report} onChange={(e) => setParams({ report: e.currentTarget.value }, { replace: true })}>
              {allowed.map((r) => (
                <option value={r} key={r}>
                  {cap(REPORT_LABEL[r])}
                </option>
              ))}
            </ToolbarSelect>
          </div>
        </Toolbar>
        <div class="chips fin-chips fin-reports" role="group" aria-label="Report">
          {allowed.map((r) => (
            <button type="button" class="chip" key={r} aria-pressed={report === r} onClick={() => setParams({ report: r }, { replace: true })}>
              {cap(REPORT_LABEL[r])}
            </button>
          ))}
        </div>
      </div>
      <Report name={report} query={query} key={report} />
    </div>
  );
}

const TITLE: Record<FinanceReport, string> = {
  'form-990': 'Form 990 lines (draft)',
  'budget-vs-actual': 'Budget vs actual',
  'fund-balances': 'Fund balances',
  'trial-balance': 'Trial balance',
  'statement-of-activities': 'Statement of activities',
  'statement-of-financial-position': 'Statement of financial position',
  'statement-of-functional-expenses': 'Statement of functional expenses',
};

export function Report({ name, query }: { name: FinanceReport; query: Q }) {
  const state = useApi('financeReport', { params: { report: name }, query });
  const csvHref = endpointUrl('financeReport', { params: { report: name }, query: { ...query, format: 'csv' } });
  return (
    <Async state={state} loading={<Loading rows={8} label={`Loading ${REPORT_LABEL[name]}`} />}>
      {(r: FinanceReportResponse) => (
        <section class="fin-section" aria-labelledby="report-h">
          <Head id="report-h" title={TITLE[name]} note={`${fmtDate(r.from)} – ${fmtDate(r.asOf)}${r.fundId ? ', one fund only' : ''}. Generated ${fmtDateTime(r.generatedAt)}.`}>
            <a class="btn btn--small" href={csvHref} download={`cseed-${name}-FY${query.fiscalYear}.csv`}>
              Export CSV
            </a>
          </Head>
          <ReportBody r={r} />
        </section>
      )}
    </Async>
  );
}

type AccountRef = { code: string; name: string; form990Line: string | null };
const accountTitle = (a: AccountRef) => `${a.code} ${a.name}${a.form990Line ? `, Form 990 line ${a.form990Line}` : ''}`;
/** "5200 Food & events   990 IX 24": one line, with its Form 990 line in the quiet colour. */
const Account = ({ a, dot }: { a: AccountRef; dot?: boolean }) => (
  <span class="fin-cat">
    {dot && <CategoryDot code={a.code} />} <span class="mono muted">{a.code}</span> {a.name}
    {a.form990Line && <span class="fin-kind"> 990 {a.form990Line}</span>}
  </span>
);
/** The first column of a statement: the account. */
const account = <T extends { account: AccountRef }>(label: string, dot = false) => ({ label, title: (x: T) => accountTitle(x.account), render: (x: T) => <Account a={x.account} dot={dot} /> });
const byAccount = (x: { account: { id: string } }) => x.account.id;

const Check = ({ ok, yes, no }: { ok: boolean; yes: string; no: string }) => <p class={`fin-check ${ok ? 'check-ok' : 'check-bad'}`}>{ok ? `✓ ${yes}` : `✗ ${no}`}</p>;
/** One table of a report that has two, under its own heading. `.fin-split` puts them side by side on wide screens. */
const Part = ({ title, children }: { title: string; children: ComponentChildren }) => (
  <div class="fin-half">
    <h3 class="fin-part">{title}</h3>
    {children}
  </div>
);

type Form990 = Extract<FinanceReportResponse, { report: 'form-990' }>;
type Form990Row = Form990['rows'][number];

function Form990Body({ r }: { r: Form990 }) {
  const { rows, totals, line1gNoncashCents, unmappedAccounts } = r;
  if (!rows.length && !unmappedAccounts.length) return <Empty title="Nothing to map yet">No revenue or expenses posted for this period.</Empty>;
  const byLine = (a: Form990Row, b: Form990Row) => a.line.localeCompare(b.line, 'en', { numeric: true });
  const viii = rows.filter((x) => x.part === 'VIII').sort(byLine);
  const ix = rows.filter((x) => x.part === 'IX').sort(byLine);
  const l25 = totals.partIXLine25;
  return (
    <>
      <p class="tidy-note">Ledger totals grouped by Form 990 line, to hand to the CPA. Not a filing and not tax advice.</p>
      {unmappedAccounts.length > 0 && (
        <div class="notice notice--attention" role="status" data-990-unmapped>
          <strong>
            {unmappedAccounts.length === 1 ? '1 account has' : `${unmappedAccounts.length} accounts have`} no Form 990 line
          </strong>{' '}
          and {unmappedAccounts.length === 1 ? 'is' : 'are'} left out of the totals below:{' '}
          {unmappedAccounts.map((u, i) => (
            <span key={u.account.id}>
              {i > 0 && ', '}
              <span class="mono">{u.account.code}</span> {u.account.name} ({formatCents(u.totalCents)})
            </span>
          ))}
          . Map them in the chart of accounts.
        </div>
      )}
      <div class="fin-split">
        <Part title="Part VIII revenue">
          <MoneyTable
            caption="Part VIII revenue"
            rows={viii}
            rowKey={(x) => `VIII-${x.line}`}
            name={{ label: 'Part VIII line', render: (x) => <span class="mono">VIII {x.line}</span> }}
            columns={[{ key: 't', label: 'Total revenue', width: '140px', render: (x) => money(x.totalCents) }]}
            totals={[
              { key: '1g', line: '1g', label: <><span class="mono">VIII 1g</span> Noncash contributions <span class="muted">(memo, included in 1a–1f)</span></>, cells: [money(line1gNoncashCents)] },
              { key: '12', line: '12', strong: true, label: <><span class="mono">VIII 12</span> Total revenue</>, cells: [money(totals.partVIIILine12Cents)] },
            ]}
          />
        </Part>
        <Part title="Part IX functional expenses">
          <MoneyTable
            caption="Part IX functional expenses"
            rows={ix}
            rowKey={(x) => `IX-${x.line}`}
            lead="t"
            name={{ label: 'Part IX line', render: (x) => <span class="mono">IX {x.line}</span> }}
            columns={[
              { key: 't', label: '(A) Total', width: '15%', render: (x) => money(x.totalCents) },
              { key: 'p', label: '(B) Program', width: '15%', render: (x) => money(x.programCents) },
              { key: 'm', label: '(C) Management & general', short: '(C) Mgmt & general', width: '20%', render: (x) => money(x.mgmtGeneralCents) },
              { key: 'f', label: '(D) Fundraising', width: '15%', render: (x) => money(x.fundraisingCents) },
            ]}
            totals={[{ key: '25', line: '25', strong: true, label: <><span class="mono">IX 25</span> Total functional expenses</>, cells: [money(l25.totalCents), money(l25.programCents), money(l25.mgmtGeneralCents), money(l25.fundraisingCents)] }]}
          />
        </Part>
      </div>
    </>
  );
}

function ReportBody({ r }: { r: FinanceReportResponse }) {
  switch (r.report) {
    case 'form-990':
      return <Form990Body r={r} />;
    case 'budget-vs-actual':
      if (!r.rows.length) return <Empty title="No budget lines">There is no budget for this year or fund yet.</Empty>;
      return (
        <>
          <MoneyTable
            caption="Budget vs actual"
            rows={r.rows}
            rowKey={(x) => `${x.account.id}-${x.fund?.id ?? 'all'}`}
            lead="v"
            name={account('Category', true)}
            columns={[
              { key: 'fd', label: 'Fund', text: true, line: true, width: '29%', render: (x) => <span title={x.fund?.name}>{x.fund?.name ?? 'All funds'}</span> },
              { key: 'b', label: 'Budget', width: '9.5%', render: (x) => formatCents(x.budgetCents) },
              { key: 'ac', label: 'Actual', width: '9.5%', render: (x) => money(x.actualCents) },
              { key: 'c', label: 'Committed', width: '9.5%', render: (x) => formatCents(x.committedCents) },
              { key: 'v', label: 'Variance', width: '9.5%', render: (x) => money(x.varianceCents) },
              { key: 'u', label: 'Used', width: '7%', render: (x) => <span class={x.usedRate !== null && x.usedRate > 1 ? 'check-bad' : undefined}>{pct(x.usedRate)}</span> },
            ]}
            totals={[
              {
                key: 't',
                label: r.fundId ? 'Total, this fund' : 'Total',
                strong: true,
                cells: [null, formatCents(r.totals.budgetCents), money(r.totals.actualCents), formatCents(r.totals.committedCents), money(r.totals.varianceCents), pct(r.totals.budgetCents ? r.totals.actualCents / r.totals.budgetCents : null)],
              },
            ]}
          />
          {r.fundId && r.rows.some((x) => !x.fund) && <AllFundsNote />}
        </>
      );
    case 'fund-balances':
      if (!r.rows.length) return <Empty title="No funds">Nothing to show for this selection.</Empty>;
      return (
        <>
          <MoneyTable
            caption="Fund balances"
            rows={r.rows}
            rowKey={(x) => x.fund.id}
            lead="n"
            name={{ label: 'Fund', title: (x) => `${x.fund.name}, ${RESTRICTION_LABEL[x.fund.restriction]}`, render: (x) => <><span class="cell-title">{x.fund.name}</span> <span class="fin-kind">{cap(RESTRICTION_LABEL[x.fund.restriction])}</span></> }}
            columns={[
              { key: 'b', label: 'Beginning', width: '9.5%', render: (x) => money(x.beginningCents) },
              { key: 'a', label: 'Additions', width: '9.5%', render: (x) => money(x.additionsCents) },
              { key: 'r', label: 'Released', width: '9.5%', render: (x) => money(x.releasesCents) },
              { key: 'e', label: 'Expenses', width: '9.5%', render: (x) => money(x.expensesCents) },
              { key: 'n', label: 'Ending', width: '9.5%', render: (x) => money(x.endingCents) },
              { key: 'ur', label: 'Unrestricted', width: '10%', render: (x) => money(x.unrestrictedEndingCents) },
              { key: 'rr', label: 'Restricted', width: '10%', render: (x) => money(x.restrictedEndingCents) },
            ]}
          />
          <p class="tidy-note">
            Released = restricted money reclassified to unrestricted as it was spent on its purpose. It moves between columns and is not
            subtracted again: ending = beginning + additions − expenses. The last two columns split the ending balance.
          </p>
        </>
      );
    case 'trial-balance':
      if (!r.rows.length) return <Empty title="No postings">No journal entries are posted for this period.</Empty>;
      return (
        <>
          <Check ok={r.totals.debitCents === r.totals.creditCents} yes="Debits equal credits" no="Debits and credits differ: tell the treasurer" />
          <MoneyTable
            caption="Trial balance"
            rows={r.rows}
            rowKey={byAccount}
            name={account('Account')}
            columns={[
              { key: 'd', label: 'Debit', width: '130px', render: (x) => (x.debitCents ? formatCents(x.debitCents) : '') },
              { key: 'c', label: 'Credit', width: '130px', render: (x) => (x.creditCents ? formatCents(x.creditCents) : '') },
            ]}
            totals={[{ key: 't', label: 'Total', strong: true, cells: [formatCents(r.totals.debitCents), formatCents(r.totals.creditCents)] }]}
          />
        </>
      );
    case 'statement-of-activities': {
      type Row = (typeof r.revenue)[number];
      const columns: MoneyColumn<Row>[] = [
        { key: 'w', label: 'Without donor restrictions', short: 'Unrestricted', width: '22%', render: (x) => money(x.withoutDonorCents) },
        { key: 'r', label: 'With donor restrictions', short: 'Restricted', width: '20%', render: (x) => money(x.withDonorCents) },
        { key: 't', label: 'Total', width: '14%', render: (x) => money(x.totalCents) },
      ];
      const line = (label: string, v: { withoutDonorCents: number; withDonorCents: number; totalCents: number }): MoneyTotal => ({ key: label, label, strong: true, cells: [money(v.withoutDonorCents), money(v.withDonorCents), money(v.totalCents)] });
      if (!r.revenue.length && !r.expenses.length) return <Empty title="No activity">No revenue or expenses posted for this period.</Empty>;
      return (
        <div class="fin-split">
          <Part title="Revenue and support">
            <MoneyTable caption="Revenue and support" rows={r.revenue} rowKey={byAccount} name={account('Account')} columns={columns} />
          </Part>
          <Part title="Expenses">
            <MoneyTable
              caption="Expenses"
              rows={r.expenses}
              rowKey={byAccount}
              name={account('Account')}
              columns={columns}
              totals={[
                { key: 'released', label: 'Net assets released from restriction', cells: [money(r.releasesCents), money(-r.releasesCents), money(0)] },
                line('Change in net assets', r.changeInNetAssets),
                line('Net assets, beginning', r.netAssetsBeginning),
                line('Net assets, ending', r.netAssetsEnding),
              ]}
            />
          </Part>
        </div>
      );
    }
    case 'statement-of-financial-position': {
      const t = r.totals;
      type Row = (typeof r.assets)[number];
      const columns: MoneyColumn<Row>[] = [{ key: 'b', label: 'Balance', width: '140px', render: (x) => money(x.balanceCents) }];
      if (!r.assets.length && !r.liabilities.length) return <Empty title="Nothing posted">No balances for this period.</Empty>;
      return (
        <>
          <Check ok={t.balanced} yes="Assets = liabilities + net assets" no="Out of balance: tell the treasurer" />
          <div class="fin-split">
            <Part title="Assets">
              <MoneyTable caption="Assets" rows={r.assets} rowKey={byAccount} name={account('Account')} columns={columns} totals={[{ key: 't', label: 'Total assets', strong: true, cells: [money(t.assetsCents)] }]} />
            </Part>
            <Part title="Liabilities and net assets">
              <MoneyTable
                caption="Liabilities and net assets"
                rows={r.liabilities}
                rowKey={byAccount}
                name={account('Account')}
                columns={columns}
                totals={[
                  { key: 'l', label: 'Total liabilities', strong: true, cells: [money(t.liabilitiesCents)] },
                  { key: 'w', label: 'Net assets without donor restrictions', cells: [money(r.netAssets.withoutDonorCents)] },
                  { key: 'r', label: 'Net assets with donor restrictions', cells: [money(r.netAssets.withDonorCents)] },
                  { key: 't', label: 'Total liabilities and net assets', strong: true, cells: [money(t.liabilitiesCents + t.netAssetsCents)] },
                ]}
              />
            </Part>
          </div>
        </>
      );
    }
    case 'statement-of-functional-expenses':
      if (!r.rows.length) return <Empty title="No expenses">No expenses posted for this period.</Empty>;
      return (
        <MoneyTable
          caption="Functional expenses"
          rows={r.rows}
          rowKey={byAccount}
          name={account('Expense')}
          columns={[
            { key: 'p', label: 'Program', width: '14%', render: (x) => money(x.programCents) },
            { key: 'm', label: 'Management & general', short: 'Mgmt & general', width: '18%', render: (x) => money(x.mgmtGeneralCents) },
            { key: 'f', label: 'Fundraising', width: '14%', render: (x) => money(x.fundraisingCents) },
            { key: 't', label: 'Total', width: '14%', render: (x) => money(x.totalCents) },
          ]}
          totals={[{ key: 't', label: 'Total', strong: true, cells: [money(r.totals.programCents), money(r.totals.mgmtGeneralCents), money(r.totals.fundraisingCents), money(r.totals.totalCents)] }]}
        />
      );
  }
}
