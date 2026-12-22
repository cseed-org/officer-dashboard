import { can } from '../../lib/session';
import { useEffect, useState } from 'preact/hooks';
import type { CurrentUser } from '../../lib/contracts';
import { useApi } from '../../lib/api/useApi';
import { setParams, useSearch } from '../../lib/nav';
import type { FinanceTab } from '../../lib/routes';
import { Drawer, DrawerBody } from '../components/Drawer';
import { Tabs } from '../components/kit';
import { ErrorState, Loading } from '../components/states';
import { BudgetForm, Budgets } from './finance/Budgets';
import { Periods } from './finance/Periods';
import { AboveTabs, AboveTabsSlot, type Q } from './finance/pieces';
import { Reports } from './finance/Reports';
import { Requests } from './finance/Requests';
import RequestDetail, { type Flash } from './RequestDetail';
import RequestFormView from './RequestForm';

const TAB_LABEL: Record<FinanceTab, string> = { requests: 'Requests', budgets: 'Budgets', reports: 'Reports', periods: 'Fiscal periods' };
/** The parameters that open a panel: one at a time. */
const PANELS = { id: null, new: null, eventId: null, edit: null };

export default function FinanceView({ me }: { me: CurrentUser }) {
  const canApprove = can(me, 'approve_purchases');
  const search = useSearch();
  const tabs: FinanceTab[] = ['requests', 'budgets', 'reports', ...(canApprove ? (['periods'] as const) : [])];
  const t = search.get('tab') as FinanceTab | null;
  const tab: FinanceTab = t && tabs.includes(t) ? t : 'requests';

  const lookups = useApi('lookups');
  const known = lookups.status === 'ready' ? lookups.data : null;
  const fyParam = Number(search.get('fy'));
  const fy = Number.isInteger(fyParam) && fyParam > 2000 && fyParam <= 2100 ? fyParam : (known?.currentFiscalYear ?? null);
  const fundId = search.get('fund') ?? '';
  const query: Q | null = fy ? { fiscalYear: fy, ...(fundId ? { fundId } : {}) } : null;

  // Pop-ups: ?new=1 a new request and ?id= a request (from any tab), ?edit=budget the year's budget.
  const creating = search.get('new') === '1';
  const openId = creating ? null : search.get('id');
  const budgeting = !creating && !openId && tab === 'budgets' && canApprove && search.get('edit') === 'budget';
  /** Where the open tab's figures go: above the tabs, as on every page (AboveTabs, finance/pieces.tsx). */
  const [above, setAbove] = useState<HTMLElement | null>(null);
  const [flash, setFlash] = useState<Flash>({});
  const [title, setTitle] = useState('Request');
  const [listTick, setListTick] = useState(0);
  const [budgetTick, setBudgetTick] = useState(0);
  useEffect(() => setTitle('Request'), [openId]);
  // The header is the page's own markup (finance.astro): its button keeps the tab and filters.
  useEffect(() => {
    const button = document.querySelector<HTMLAnchorElement>('[data-new-request]');
    const onNew = (e: MouseEvent) => {
      if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      setParams({ ...PANELS, new: 1 });
    };
    button?.addEventListener('click', onNew);
    return () => button?.removeEventListener('click', onNew);
  }, []);

  return (
    <div class="tidy finance-page">
      <div class="fin-figures" ref={setAbove} />
      <Tabs label="Finance" idPrefix="fin" active={tab} onChange={(k) => setParams({ tab: k === 'requests' ? null : k, report: null, edit: null }, { replace: true })} tabs={tabs.map((k) => ({ key: k, label: TAB_LABEL[k] }))} />

      <AboveTabsSlot.Provider value={above}>
        <div key={tab} id="fin-panel" role="tabpanel" aria-labelledby={`fin-tab-${tab}`} class="tab-panel">
          {tab === 'requests' ? (
            <Requests canApprove={canApprove} tick={listTick} fy={fy} fyFailed={lookups.status === 'error'} onRetryFy={lookups.reload} />
          ) : lookups.status === 'error' && !query ? (
            // Without lookups there is no current fiscal year to report on: say so and offer a retry.
            <ErrorState error={lookups.error} onRetry={lookups.reload} title="Couldn't load the fiscal year" />
          ) : !query ? (
            <>
              <AboveTabs><Loading tiles={4} rows={0} label="Loading the figures" /></AboveTabs>
              <Loading rows={6} label="Loading" />
            </>
          ) : tab === 'budgets' ? (
            <Budgets query={query} canApprove={canApprove} lookups={known} tick={budgetTick} />
          ) : tab === 'reports' ? (
            <Reports query={query} canApprove={canApprove} active={search.get('report')} lookups={known} />
          ) : (
            <Periods fiscalYear={query.fiscalYear} />
          )}
        </div>
      </AboveTabsSlot.Provider>

      <Drawer
        id="request-panel"
        popup
        record="id"
        open={!!openId}
        onClose={() => {
          setFlash({});
          if (openId) setParams({ id: null });
        }}
        title={title}
        size="lg"
      >
        {openId && (
          <RequestDetail
            key={openId}
            id={openId}
            meId={me.id}
            canApprove={canApprove}
            flash={flash}
            onTitle={setTitle}
            onChanged={() => setListTick((n) => n + 1)}
            onDeleted={() => {
              setListTick((n) => n + 1);
              setParams({ id: null });
            }}
          />
        )}
      </Drawer>

      <Drawer id="new-request" popup flush open={creating} onClose={() => creating && setParams({ new: null, eventId: null })} title="New purchase request">
        {creating && (
          <RequestFormView
            initialEventId={search.get('eventId') ?? undefined}
            onCreated={(id, f) => {
              setFlash(f);
              setListTick((n) => n + 1);
              // Close the form and open the new request in one history step.
              setParams({ ...PANELS, tab: null, id }, { replace: true });
            }}
          />
        )}
      </Drawer>

      <Drawer id="budget-form" popup flush open={budgeting} onClose={() => budgeting && setParams({ edit: null })} title={fy ? `Edit the FY${fy} budget` : 'Edit the budget'} size="lg">
        {budgeting &&
          (known && fy ? (
            <BudgetForm key={fy} fiscalYear={fy} lookups={known} onSaved={() => setBudgetTick((n) => n + 1)} />
          ) : (
            <DrawerBody>{lookups.status === 'error' ? <ErrorState error={lookups.error} onRetry={lookups.reload} /> : <Loading rows={8} label="Loading the budget" />}</DrawerBody>
          ))}
      </Drawer>
    </div>
  );
}
