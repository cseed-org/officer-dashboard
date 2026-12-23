import { useState } from 'preact/hooks';
import type { FinancePeriod } from '../../../lib/contracts';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { cap, fmtDate } from '../../../lib/format';
import { orgDateOf } from '../../../lib/orgcal';
import { useAsk } from '../../components/ask';
import { Badge, DataTable } from '../../components/kit';
import { Failed } from '../../components/panel';
import { StatRow } from '../../components/StatRow';
import { Async, Empty, errorMessage, Loading, Notice } from '../../components/states';
import { AboveTabs, Head } from './pieces';

const TONE = { open: 'positive', closed: 'neutral', locked: 'attention' } as const;

/** Create a fiscal year's monthly periods and close or lock them. */
export function Periods({ fiscalYear }: { fiscalYear: number }) {
  const state = useApi('periods');
  // The server ends a period by the Pacific date, whatever the viewer's time zone.
  const today = orgDateOf(new Date().toISOString());
  const [busy, setBusy] = useState<string | null>(null);
  // One period, or a fiscal year that gets its periods.
  const ask = useAsk((of) => state.data?.periods.filter((p) => p.id === of || String(p.fiscalYear) === of).map((p) => [p.id, p.status]));
  const [notice, setNotice] = useState<string | null>(null);
  /** Why it failed, said in the year it was asked for (`create-<year>`: by that button). */
  const [failed, setFailed] = useState<{ key: string; text: string } | null>(null);
  const run = async (key: string, fn: () => Promise<{ periods: FinancePeriod[] }>, done: string) => {
    setBusy(key);
    setNotice(null);
    setFailed(null);
    try {
      state.set(await fn());
      setNotice(done);
    } catch (e) {
      setFailed({ key, text: errorMessage(e) });
    } finally {
      setBusy(null);
    }
  };

  const action = (p: FinancePeriod) => {
    if (p.status === 'locked') return <span class="muted">Final</span>;
    if (p.endDate >= today) return <span class="muted">{p.startDate > today ? 'Not started' : 'In progress'}</span>;
    return (
      <button
        type="button"
        class="btn btn--small"
        disabled={busy !== null}
        data-period-action={p.status === 'open' ? 'close' : 'lock'}
        aria-label={`${p.status === 'open' ? 'Close' : 'Lock'} ${p.name}`}
        onClick={async () => {
          const to = p.status === 'open' ? 'closed' : 'locked';
          const verb = to === 'closed' ? 'Close' : 'Lock';
          if (!(await ask({ of: p.id, title: `${verb} ${p.name}?`, body: to === 'closed' ? 'No new entries can post to it, and it can’t reopen.' : 'This is final.', confirm: `${verb} ${p.name}` }))) return;
          void run(p.id, () => api('periodClose', { params: { id: p.id }, body: { to } }), `${p.name} is ${to}.`);
        }}
      >
        {busy === p.id ? 'Saving…' : p.status === 'open' ? 'Close' : 'Lock'}
      </button>
    );
  };

  const all = state.status === 'ready' ? state.data.periods : [];
  const loading = state.status === 'loading';
  const now = all.find((p) => p.startDate <= today && today <= p.endDate);
  const count = (s: FinancePeriod['status']) => all.filter((p) => p.status === s).length;
  return (
    <div class="tidy">
      {state.status !== 'error' && (
        <AboveTabs>
          <StatRow
            label="Fiscal periods summary"
            tiles={[
              { label: 'This month', icon: 'calendar', hue: 'blue', value: now?.name.split(' ')[0] ?? '—', plain: true, sub: now ? `${now.name}, ${now.status}` : 'No period yet', alert: !!now && now.status !== 'open', loading },
              { label: 'Open', icon: 'pen', hue: 'green', value: count('open'), sub: 'Take new entries', loading },
              { label: 'Closed', icon: 'check', hue: 'amber', value: count('closed'), sub: 'No new entries', loading },
              { label: 'Locked', icon: 'lock', hue: 'violet', value: count('locked'), sub: 'Final', loading },
            ]}
          />
        </AboveTabs>
      )}
      {notice && <Notice tone="positive">{notice}</Notice>}
      <Async state={state} loading={<Loading rows={6} label="Loading fiscal periods" />}>
        {(d) => {
          const years = d.periods.map((p) => p.fiscalYear);
          const next = years.length ? Math.max(...years) + 1 : fiscalYear;
          const fys = [...new Set([fiscalYear, ...years])].sort((a, b) => b - a);
          const create = (fy: number) => (
            <button
              type="button"
              class="btn btn--small"
              disabled={busy !== null}
              data-create-periods={fy}
              onClick={async () => {
                if (!(await ask({ of: String(fy), title: `Create the 12 monthly periods for FY${fy} (Jul ${fy - 1} – Jun ${fy})?`, confirm: 'Create periods' }))) return;
                void run(`create-${fy}`, () => api('periodsCreate', { body: { fiscalYear: fy } }), `FY${fy} periods created.`);
              }}
            >
              {busy === `create-${fy}` ? 'Creating…' : `Create FY${fy} periods`}
            </button>
          );
          return (
            <div class="tidy">
              <div class="fin-head">
                <p class="tidy-note">Entries post only into open periods. Closing a month stops new entries; locking makes it final. Neither can be undone.</p>
                <div class="fin-head-do">{create(next)}</div>
              </div>
              {failed?.key === `create-${next}` && <Failed>{failed.text}</Failed>}
              <div class="fin-split">
                {fys.map((fy) => {
                  const rows = d.periods.filter((p) => p.fiscalYear === fy);
                  return (
                    <section class="fin-section" key={fy} aria-labelledby={`fy-${fy}`}>
                      <Head id={`fy-${fy}`} title={`FY${fy}`} note={`Jul ${fy - 1} – Jun ${fy}`} />
                      {failed && (rows.some((p) => p.id === failed.key) || (fy !== next && failed.key === `create-${fy}`)) && <Failed>{failed.text}</Failed>}
                      {rows.length === 0 ? (
                        <Empty title={`No periods for FY${fy}`} action={fy !== next && create(fy)}>Nothing can post to this year until its periods exist.</Empty>
                      ) : (
                        <DataTable
                          compact
                          caption={`FY${fy} periods`}
                          rows={rows}
                          rowKey={(p) => p.id}
                          phoneLine={(p) => `${cap(p.status)} · ${fmtDate(p.startDate)} – ${fmtDate(p.endDate)}`}
                          columns={[
                            { key: 'n', label: 'Period', primary: true, width: '24%', render: (p) => <span class="cell-title">{p.name}</span> },
                            { key: 'd', label: 'Dates', width: '36%', render: (p) => `${fmtDate(p.startDate)} – ${fmtDate(p.endDate)}` },
                            { key: 's', label: 'Status', width: '20%', render: (p) => <Badge tone={TONE[p.status]}>{cap(p.status)}</Badge> },
                            { key: 'a', label: 'Action', width: '20%', phone: 'figure', render: action },
                          ]}
                        />
                      )}
                    </section>
                  );
                })}
              </div>
            </div>
          );
        }}
      </Async>
    </div>
  );
}
