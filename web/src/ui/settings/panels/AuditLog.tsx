import { useId, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { AuditLogEntry } from '../../../lib/contracts';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { fmtDate, fmtDateTime, fmtTime, pacificDate, todayPacific } from '../../../lib/format';
import { Avatar } from '../../components/people';
import { Async, Empty, errorMessage, Loading, Notice } from '../../components/states';
import { Toolbar, ToolbarSelect } from '../../components/Toolbar';
import { PanelHeading } from '../parts';
import { auditHref } from '../../widgets/activity/audit';
import { auditChange, auditKind, auditSentence, foldRepeats } from './auditSentence';
import './audit-log.css';

const ENTITY_TYPES: [string, string][] = [
  ['', 'Everything'],
  ['purchase_request,attachment,fulfillment_job', 'Requests'],
  ['event', 'Events'],
  ['org_cal_event', 'Calendar'],
  ['design_request,design_request_comment,design_request_file', 'Design requests'],
  ['member,members,attendee,match_review', 'Members'],
  ['contact', 'Contacts'],
  ['contact_type', 'Contact types'],
  ['program,program_track', 'Programs'],
  ['buildspace_launchpad_account,buildspace_launchpad_activity,buildspace_launchpad_cohort,buildspace_launchpad_person,buildspace_launchpad_project,buildspace_launchpad_schedule', 'Launchpad'],
  ['user,officer_profile,user_prefs', 'Officers'],
  ['invite,invite_group', 'Invites'],
  ['subteam', 'Teams'],
  ['access_sync', 'Sign-in list'],
  ['service_token', 'Tokens'],
  ['agent', 'AI agents'],
  ['budget', 'Budgets'],
  ['fiscal_period', 'Fiscal periods'],
  ['connection,drive_google_account,org_google_account,token_sealing_key,cloudflare,analytics', 'Connections'],
  ['club_settings,settings,backup_settings,discord_message,discord_bot_settings,welcome_picture', 'Settings'],
];

/**
 * Settings > Audit log: one line per change, by day (who, what they did as a link to it, the time; the server's
 * name for the action on hover). The same thing done again and again is one line with a count that
 * opens. "What" filters on the server; actor, action and date filter the loaded entries, and
 * "load older" pages further back.
 */
export default function AuditLog() {
  const [entityType, setEntityType] = useState('');
  const [actor, setActor] = useState('');
  const [action, setAction] = useState('');
  const [since, setSince] = useState('');
  const first = useApi('adminAudit', { query: { limit: 50, entityType: entityType || undefined } });
  const [more, setMore] = useState<{ items: AuditLogEntry[]; next: string | null; key: string } | null>(null);
  // Loading older entries, for the "What" it was asked for.
  const [older, setOlder] = useState<{ key: string; busy: boolean; error?: string } | null>(null);
  const { busy = false, error } = older?.key === entityType ? older : {};
  const shown = useRef(entityType);
  useLayoutEffect(() => { shown.current = entityType; }, [entityType]);
  const extra = more?.key === entityType ? more : null;
  const loaded = useMemo(() => (first.status === 'ready' ? [...first.data.items, ...(extra?.items ?? [])] : []), [first, extra]);
  const actorOf = (e: AuditLogEntry) => auditSentence(e).actor; // an officer's agents count as them
  const actors = useMemo(() => [...new Set(loaded.map(actorOf))].sort(), [loaded]);
  const actions = useMemo(() => [...new Set(loaded.map(auditKind))].sort(), [loaded]);
  const filtered = loaded.filter((e) => (!actor || actorOf(e) === actor) && (!action || auditKind(e) === action) && (!since || pacificDate(e.createdAt) >= since));
  const filtering = !!(actor || action || since);
  const clear = () => { setActor(''); setAction(''); setSince(''); };
  const pickType = (type: string) => { setEntityType(type); setActor(''); setAction(''); setOlder(null); };
  const today = fmtDate(new Date().toISOString());
  const yesterday = fmtDate(new Date(Date.parse(todayPacific()) - 86_400_000).toISOString().slice(0, 10));
  const days = [...filtered.reduce((m, e) => m.set(fmtDate(e.createdAt), [...(m.get(fmtDate(e.createdAt)) ?? []), e]), new Map<string, AuditLogEntry[]>())];

  return (
    <div data-audit>
      <div role="group" aria-label="Filter the audit log">
        <Toolbar
          filters={{
            id: 'audit-filters',
            on: [actor, action, since].filter(Boolean).length,
            clear: filtering ? clear : undefined,
            controls: (
              <>
                <ToolbarSelect wide id="audit-actor" aria-label="Who" value={actor} data-filter-set={actor ? '' : undefined} onChange={(e) => setActor(e.currentTarget.value)}>
                  <option value="">Anyone</option>
                  {actors.map((a) => <option value={a} key={a}>{a}</option>)}
                </ToolbarSelect>
                <ToolbarSelect wide id="audit-action" aria-label="Action" value={action} data-filter-set={action ? '' : undefined} onChange={(e) => setAction(e.currentTarget.value)}>
                  <option value="">Any action</option>
                  {actions.map((a) => <option value={a} key={a}>{a[0]!.toUpperCase() + a.slice(1)}</option>)}
                </ToolbarSelect>
                <label class="audit-since">
                  Since
                  <input id="audit-since" class="input" type="date" value={since} onInput={(e) => setSince(e.currentTarget.value)} />
                </label>
              </>
            ),
          }}
        >
          <ToolbarSelect id="audit-type" aria-label="What" value={entityType} onChange={(e) => pickType(e.currentTarget.value)}>
            {ENTITY_TYPES.map(([v, l]) => <option value={v} key={v}>{l}</option>)}
          </ToolbarSelect>
        </Toolbar>
      </div>

      <Async state={first} loading={<Loading rows={8} label="Loading the audit log" />}>
        {(d) => {
          const next = extra ? extra.next : d.nextCursor;
          if (!loaded.length && entityType)
            return (
              <Empty title={`Nothing logged for ${ENTITY_TYPES.find(([v]) => v === entityType)![1]}`} action={<button type="button" class="btn" onClick={() => pickType('')}>Show everything</button>}>
                The log has no changes of this kind yet.
              </Empty>
            );
          if (!loaded.length) return <Empty title="Nothing logged yet">Every change made through the dashboard or a service token is recorded here.</Empty>;
          return (
            <>
              <p class="snote" data-audit-count>
                {filtering ? `${filtered.length.toLocaleString('en-US')} of ${loaded.length.toLocaleString('en-US')} loaded entries` : `${loaded.length.toLocaleString('en-US')} most recent ${loaded.length === 1 ? 'entry' : 'entries'}`}
                {next ? ', older ones not loaded yet' : ''}
              </p>
              {filtered.length === 0 ? (
                <Empty title="No entries match">{next ? 'Clear a filter, or load older entries.' : 'Clear a filter to see more.'}</Empty>
              ) : (
                days.map(([day, entries]) => (
                  <section key={day} aria-label={day} data-audit-day={day}>
                    <PanelHeading>{day === today ? 'Today' : day === yesterday ? 'Yesterday' : day}</PanelHeading>
                    <ol class="sl sl--tight">
                      {foldRepeats(entries).map((same) => <Line same={same} key={same[0]!.id} />)}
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
                    const key = entityType;
                    setOlder({ key, busy: true });
                    try {
                      const page = await api('adminAudit', { query: { limit: 50, cursor: next, entityType: key || undefined } });
                      if (shown.current !== key) return;
                      setMore({ key, items: [...(extra?.items ?? []), ...page.items], next: page.nextCursor });
                      setOlder(null);
                    } catch (err) {
                      if (shown.current === key) setOlder({ key, busy: false, error: errorMessage(err) });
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

const onHover = (e: AuditLogEntry) => [e.action, e.entityId].filter(Boolean).join(' ');
const What = ({ entry, change }: { entry: AuditLogEntry; change?: string | null }) => {
  const link = auditHref(entry);
  const what = change ? change[0]!.toUpperCase() + change.slice(1) : auditSentence(entry).what;
  return link ? <a href={link} class="audit-entity">{what}</a> : <>{what}</>;
};
const Clock = ({ at }: { at: string }) => (
  <time class="sl-t" dateTime={at} title={fmtDateTime(at)}>
    {fmtTime(at)}
  </time>
);

/** One line: an entry, or the same thing several times, whose count opens what each of them changed. */
function Line({ same }: { same: AuditLogEntry[] }) {
  const [open, setOpen] = useState(false);
  const each = useId();
  const e = same[0]!;
  const s = auditSentence(e);
  const times = same.length === 2 ? 'twice' : `${same.length.toLocaleString('en-US')} times`;
  return (
    <li class="audit-row" title={same.length === 1 ? onHover(e) : e.action} data-action={e.action} data-audit-times={same.length}>
      <Avatar name={e.actor?.name ?? e.actorTokenName ?? 'system'} id={e.actor?.id ?? e.actorTokenName} size="sm" />
      <span class="sl-m">
        <span class="sl-l">
          <b>{s.who}</b>{' '}
          {same.length === 1 ? <What entry={e} /> : (
            <>
              {s.what}{' · '}
              <button type="button" class="linkish" aria-expanded={open} aria-controls={open ? each : undefined} onClick={() => setOpen(!open)}>{times}</button>
            </>
          )}
        </span>
      </span>
      <Clock at={e.createdAt} />
      {open && (
        <ol class="audit-each" id={each} aria-label={`${s.who} ${s.what}, ${times}`}>
          {same.map((x) => (
            <li key={x.id} title={onHover(x)}>
              <span><What entry={x} change={auditChange(x)} /></span>
              <Clock at={x.createdAt} />
            </li>
          ))}
        </ol>
      )}
    </li>
  );
}
