import { useMemo, useState } from 'preact/hooks';
import type { AuditLogEntry } from '../../lib/contracts';
import { api } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import { fmtDate, fmtDateTime, fmtTime, pacificDate } from '../../lib/format';
import { Avatar } from '../components/people';
import { Async, Empty, errorMessage, Loading, Notice } from '../components/states';
import { PanelHeading } from '../settings/parts';
import { auditHref } from '../widgets/activity/audit';
import { auditSentence } from './auditSentence';

const ENTITY_TYPES: [string, string][] = [
  ['', 'Everything'],
  ['purchase_request', 'Requests'],
  ['event', 'Events'],
  ['user', 'Officers'],
  ['service_token', 'Tokens'],
  ['budget', 'Budgets'],
  ['fiscal_period', 'Fiscal periods'],
  ['agent', 'AI agents'],
];

/**
 * Settings > Audit log: one line per change, by day (who, what they did as a link to it, the time; the server's
 * name for the action on hover). "What" filters on the server; actor, action and date filter
 * the loaded entries, and "load older" pages further back.
 */
export default function AuditLog() {
  const [entityType, setEntityType] = useState('');
  const [actor, setActor] = useState('');
  const [action, setAction] = useState('');
  const [since, setSince] = useState('');
  const first = useApi('adminAudit', { query: { limit: 50, entityType: entityType || undefined } });
  const [more, setMore] = useState<{ items: AuditLogEntry[]; next: string | null; key: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const extra = more?.key === entityType ? more : null;
  const loaded = useMemo(() => (first.status === 'ready' ? [...first.data.items, ...(extra?.items ?? [])] : []), [first, extra]);
  const actorOf = (e: AuditLogEntry) => auditSentence(e).actor; // an officer's agents count as them
  const actors = useMemo(() => [...new Set(loaded.map(actorOf))].sort(), [loaded]);
  const actions = useMemo(() => [...new Set(loaded.map((e) => e.action))].sort(), [loaded]);
  const filtered = loaded.filter((e) => (!actor || actorOf(e) === actor) && (!action || e.action === action) && (!since || pacificDate(e.createdAt) >= since));
  const filtering = !!(actor || action || since);
  const today = fmtDate(new Date().toISOString());
  const yesterday = fmtDate(new Date(Date.now() - 86_400_000).toISOString());
  const days = [...filtered.reduce((m, e) => m.set(fmtDate(e.createdAt), [...(m.get(fmtDate(e.createdAt)) ?? []), e]), new Map<string, AuditLogEntry[]>())];

  return (
    <div data-audit>
      <div class="sfilt" role="group" aria-label="Filter the audit log">
        <div class="field">
          <label class="field-label" for="audit-type">What</label>
          <select id="audit-type" class="select" value={entityType} onChange={(e) => setEntityType(e.currentTarget.value)}>
            {ENTITY_TYPES.map(([v, l]) => <option value={v} key={v}>{l}</option>)}
          </select>
        </div>
        <div class="field">
          <label class="field-label" for="audit-actor">Who</label>
          <select id="audit-actor" class="select" value={actor} onChange={(e) => setActor(e.currentTarget.value)}>
            <option value="">Anyone</option>
            {actors.map((a) => <option value={a} key={a}>{a}</option>)}
          </select>
        </div>
        <div class="field">
          <label class="field-label" for="audit-action">Action</label>
          <select id="audit-action" class="select" value={action} onChange={(e) => setAction(e.currentTarget.value)}>
            <option value="">Any</option>
            {actions.map((a) => <option value={a} key={a}>{a}</option>)}
          </select>
        </div>
        <div class="field">
          <label class="field-label" for="audit-since">Since</label>
          <input id="audit-since" class="input" type="date" value={since} onInput={(e) => setSince(e.currentTarget.value)} />
        </div>
      </div>

      <Async state={first} loading={<Loading rows={8} label="Loading the audit log" />}>
        {(d) => {
          const next = extra ? extra.next : d.nextCursor;
          if (!loaded.length) return <Empty title="Nothing logged yet">Every change made through the dashboard or a service token is recorded here.</Empty>;
          return (
            <>
              <p class="snote" data-audit-count>
                {filtering ? `${filtered.length} of ${loaded.length} loaded entries` : `${loaded.length} most recent ${loaded.length === 1 ? 'entry' : 'entries'}`}
                {next ? ', older ones not loaded yet' : ''}{' '}
                {filtering && (
                  <button type="button" class="linkish" onClick={() => { setActor(''); setAction(''); setSince(''); }}>
                    Clear filters
                  </button>
                )}
              </p>
              {filtered.length === 0 ? (
                <Empty title="No entries match">Clear a filter, or load older entries.</Empty>
              ) : (
                days.map(([day, entries]) => (
                  <section key={day} aria-label={day} data-audit-day={day}>
                    <PanelHeading>{day === today ? 'Today' : day === yesterday ? 'Yesterday' : day}</PanelHeading>
                    <ol class="sl sl--tight">
                      {entries.map((e) => {
                        const s = auditSentence(e);
                        const link = auditHref(e);
                        return (
                          <li key={e.id} class="audit-row" title={[e.action, e.entityId].filter(Boolean).join(' ')} data-action={e.action}>
                            <Avatar name={e.actor?.name ?? e.actorTokenName ?? 'system'} id={e.actor?.id ?? e.actorTokenName} size="sm" />
                            <span class="sl-m">
                              <span class="sl-l">
                                <b>{s.who}</b> {link ? <a href={link} class="audit-entity">{s.what}</a> : s.what}
                              </span>
                            </span>
                            <time class="sl-t" dateTime={e.createdAt} title={fmtDateTime(e.createdAt)}>
                              {fmtTime(e.createdAt)}
                            </time>
                          </li>
                        );
                      })}
                    </ol>
                  </section>
                ))
              )}
              {error && <Notice tone="negative">{error}</Notice>}
              {next && (
                <button
                  type="button"
                  class="btn"
                  disabled={busy}
                  onClick={async () => {
                    setBusy(true);
                    setError(null);
                    try {
                      const page = await api('adminAudit', { query: { limit: 50, cursor: next, entityType: entityType || undefined } });
                      setMore({ key: entityType, items: [...(extra?.items ?? []), ...page.items], next: page.nextCursor });
                    } catch (err) {
                      setError(errorMessage(err));
                    } finally {
                      setBusy(false);
                    }
                  }}
                >
                  {busy ? 'Loading…' : 'Load older entries'}
                </button>
              )}
            </>
          );
        }}
      </Async>
    </div>
  );
}
