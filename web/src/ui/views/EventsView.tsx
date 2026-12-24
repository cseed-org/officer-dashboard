import { effectiveTimezone } from '../../lib/timezone';
import { useEffect, useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import { type Loadable, useApi } from '../../lib/api/useApi';
import { addDays, addMonths, isDate, monthGrid, monthLabel, monthOf, mondayOf, pacificParts, pacificToday, timeRange, weekLabel, whenShort } from '../../lib/calendar';
import type { EventListItem, EventsListResponse } from '../../lib/contracts';
import { dollars, fmtDate, fmtShort, fmtWeekday, lumaManageUrl, pct, plural, safeUrl } from '../../lib/format';
import { navigate, setParams, useSearch } from '../../lib/nav';
import { href } from '../../lib/routes';
import { Nav } from '../components/calendar/MonthView';
import { ColumnChart, FunnelChart, LineChart } from '../components/charts';
import { CsvImportForm } from '../components/CsvImportForm';
import { Drawer, DrawerTools } from '../components/Drawer';
import { RowMenu } from '../components/people';
import { StatRow } from '../components/StatRow';
import { Toolbar, ToolbarSearch } from '../components/Toolbar';
import { Badge, type Column, DataTable, Section } from '../components/kit';
import { Async, Empty, ErrorState, Loading, Notice } from '../components/states';
import { requestColumns, requestLine } from './columns';
import { MonthView, WeekView } from './events/EventCalendar';
import { EventEditor } from './events/EventEditor';
import { HandoffKit } from './events/luma/HandoffKit';
import { usePresence } from '../../lib/live';
import { RichTextView } from '../richtext/RichTextView';
import { DeleteEvent } from './events/DeleteEvent';
import { HostRow } from './events/HostRow';
import { LumaSlot } from './events/luma/LumaSlot';
import { designRequestHref, EventStatusBadge, EventWhen, hostLabel, isTentative, isUpcoming, listOrder, openPatch, tentativeEnd, tentativeIn, timedIn, tentativeRange } from './events/shared';

type View = 'list' | 'month' | 'week';
const VIEWS: { key: View; label: string }[] = [
  { key: 'list', label: 'List' },
  { key: 'month', label: 'Month' },
  { key: 'week', label: 'Week' },
];
/** Every panel the page can show; opening one closes the others (except stacked editor → design/delete). */
const PANELS = { id: null, edit: null, new: null, kit: null, delete: null, import: null } as const;

const NEEDS_TEAM = 'Needs a host team';
const isMonth = (v: string | null) => !!v && /^\d{4}-\d{2}$/.test(v);

function openEvent(e: EventListItem) {
  setParams({ ...PANELS, ...openPatch(e) });
}

/** "Dec 18 · 6–9 PM · Maple Commons": a row's second line on phones. */
function phoneLine(e: EventListItem) {
  const when = isTentative(e) ? `${tentativeRange(e)} · Tentative` : whenShort(e.startsAt, e.endsAt);
  return [when, e.location, e.hostTeams.length ? null : NEEDS_TEAM].filter(Boolean).join(' · ');
}

const whenTitle = (e: EventListItem) => (isTentative(e) ? `${tentativeRange(e)}, tentative` : whenShort(e.startsAt, e.endsAt));

function listColumns(now: number): Column<EventListItem>[] {
  return [
    {
      key: 'name',
      label: 'Event',
      primary: true,
      width: '27%',
      title: (e) => e.name,
      render: (e) =>
        e.status === 'draft' ? (
          <a class="cell-title" href={href.eventEdit(e.id)} data-event-edit={e.id}>
            {e.name}
          </a>
        ) : (
          <a class="cell-title" href={href.event(e.id)} data-event-link={e.id}>
            {e.name}
          </a>
        ),
    },
    { key: 'when', label: <span title={`Times in ${effectiveTimezone()}`}>When</span>, width: '20%', title: whenTitle, render: (e) => <EventWhen e={e} /> },
    { key: 'place', label: 'Place', width: '17%', hideUnder: 760, title: (e) => e.location ?? undefined, render: (e) => e.location ?? <span class="muted">—</span> },
    {
      key: 'host',
      label: 'Host',
      width: '17%',
      hideUnder: 760,
      title: (e) => hostLabel(e) ?? undefined,
      render: (e) =>
        e.hostTeams.length ? (
          hostLabel(e)
        ) : (
          <>
            {hostLabel(e) && `${hostLabel(e)} · `}
            <span class="tt-warn" data-needs-team>
              {NEEDS_TEAM}
            </span>
          </>
        ),
    },
    { key: 'status', label: 'Status', width: '108px', phone: 'status', render: (e) => <EventStatusBadge event={e} now={now} /> },
    {
      key: 'reg',
      label: 'Registered',
      width: '96px',
      num: true,
      phone: 'figure',
      title: (e) => (e.capacity ? `${e.metrics.registered} registered, room for ${e.capacity}` : undefined),
      render: (e) =>
        e.metrics.registered === 0 && e.status === 'draft' ? (
          <span class="muted">{e.capacity ? `— / ${e.capacity}` : '—'}</span>
        ) : (
          `${e.metrics.registered}${e.capacity ? ` / ${e.capacity}` : ''}`
        ),
    },
    {
      key: 'handoff',
      label: 'Handoff',
      width: '13%',
      hideUnder: 1000,
      render: (e) => {
        const imported = e.metrics.registered > 0 || e.lumaId;
        return (
          <span class="tt-quiet">
            {!safeUrl(e.lumaUrl) && imported ? (
              'CSV imported'
            ) : (
              <a href={href.eventKit(e.id)} data-handoff={e.id}>
                {safeUrl(e.lumaUrl) ? 'Luma linked' : 'Open kit'}
              </a>
            )}
          </span>
        );
      },
    },
  ];
}

// Drafts and cancelled events are not on the calendar: the tiles, the counts and the health leave them out.
const live = (e: EventListItem) => e.status !== 'draft' && e.status !== 'cancelled';

/** The most recent past event with turnout figures. */
function healthEvent(items: EventListItem[], now: number) {
  return items
    .filter((e) => live(e) && !isTentative(e) && new Date(e.startsAt).getTime() < now && e.metrics.registered > 0)
    .sort((a, b) => Date.parse(b.startsAt) - Date.parse(a.startsAt))[0];
}

function EventHealth({ e }: { e: EventListItem }) {
  const m = e.metrics;
  const noShow = Math.max(0, m.registered - m.checkedIn);
  const noReflection = Math.max(0, m.checkedIn - m.matchedReflections);
  return (
    <section class="tidy-list" aria-labelledby="health-h" id="health">
      <h2 id="health-h" class="tidy-h">
        Event health · {e.name}
      </h2>
      <StatRow
        label={`Turnout for ${e.name}`}
        tiles={[
          { label: 'Registered', icon: 'user', hue: 'blue', value: m.registered, sub: `${fmtDate(e.startsAt)} · from CSV` },
          { label: 'Checked in', icon: 'check', hue: 'teal', value: m.checkedIn, sub: `${pct(m.checkInRate)} of registrations` },
          { label: 'Reflections', icon: 'message', hue: 'violet', value: m.matchedReflections, sub: m.checkedIn ? `${pct(m.reflectionRate)} of attendees` : 'none yet' },
        ]}
      />
      {(noShow > 0 || noReflection > 0) && (
        <p class="tidy-note">
          {noShow > 0 && `${plural(noShow, 'registered guest')} did not check in. `}
          {noReflection > 0 && `${plural(noReflection, 'attendee')} ${noReflection === 1 ? 'has' : 'have'} no reflection yet.`}
        </p>
      )}
    </section>
  );
}

export default function EventsView() {
  const search = useSearch();
  const v = search.get('view');
  const view: View = v === 'month' || v === 'week' ? v : 'list';
  const today = pacificToday();
  const month = isMonth(search.get('m')) ? search.get('m')! : monthOf(today);
  const monday = isDate(search.get('w')) ? mondayOf(search.get('w')!) : mondayOf(today);
  const urlQ = search.get('q') ?? '';
  const openId = search.get('id');
  const editId = search.get('edit');
  const creating = search.get('new') === '1';
  const kitId = search.get('kit');
  const deleteId = search.get('delete');
  const importing = search.get('import') === '1';

  const [q, setQ] = useState(urlQ);
  const [debounced, setDebounced] = useState(urlQ);
  const [deleted, setDeleted] = useState<{ name: string; onLuma: boolean } | null>(null);
  useEffect(() => setQ(urlQ), [urlQ]);
  useEffect(() => {
    const t = setTimeout(() => setDebounced(q.trim()), 250);
    return () => clearTimeout(t);
  }, [q]);
  useEffect(() => {
    if (debounced !== urlQ) setParams({ q: debounced || null }, { replace: true });
  }, [debounced]);

  const [title, setTitle] = useState('event');
  useEffect(() => setTitle('event'), [openId]);

  const grid = monthGrid(month);
  const query = { when: 'all' as const, q: debounced || undefined, limit: 200 };
  // Every event (counts, event health, calendars); the unfiltered list view reuses it instead of asking twice.
  const all = useApi('eventsList', { query: { when: 'all', limit: 200 } });
  const [summary, setSummary] = useState<{ first: unknown; items: EventListItem[]; error?: unknown } | null>(null);
  const [summaryTick, setSummaryTick] = useState(0);
  const first = all.status === 'ready' ? all.data : null;
  useEffect(() => {
    if (!first) return;
    const ctrl = new AbortController();
    void (async () => {
      const items = [...first.items];
      let cursor = first.nextCursor;
      while (cursor) {
        const next = await api('eventsList', { query: { when: 'all', limit: 200, cursor }, signal: ctrl.signal });
        items.push(...next.items); cursor = next.nextCursor;
      }
      if (!ctrl.signal.aborted) setSummary({ first, items });
    })().catch((error) => { if (!ctrl.signal.aborted) setSummary({ first, items: [], error }); });
    return () => ctrl.abort();
  }, [first, summaryTick]);
  const filtered = view === 'list' && !!debounced;
  const narrow = useApi('eventsList', { query }, query, filtered);
  // A calendar waits for every page, so it never leaves an event out in silence.
  const calendar: Loadable<EventsListResponse> =
    all.status === 'error' ? all : !summary ? { status: 'loading' } : summary.error ? { status: 'error', error: summary.error } : { status: 'ready', data: { items: summary.items, nextCursor: null } };
  const state = view !== 'list' ? calendar : filtered ? narrow : all;
  const reload = () => {
    all.reload();
    if (filtered) narrow.reload();
  };

  const now = Date.now();
  const ready = state.status === 'ready' ? state.data : null;
  /** Month/week entries: the events on any day from–to, tentative ones drawn as "Tentative" spans. */
  const gridEvents = (from: string, to: string) => [
    ...ready!.items.filter((e) => !isTentative(e) && timedIn(e, from, to)),
    ...tentativeIn(ready!.items, from, to),
  ];
  const total = all.status === 'ready' ? all.data.items.length : null;
  const upcoming = all.status === 'ready' ? all.data.items.filter((e) => live(e) && isUpcoming(e, now)).length : 0;
  const period =
    state.status === 'loading'
      ? 'Loading events…'
      : state.status === 'error'
        ? 'Events unavailable'
        : view === 'month'
          ? monthLabel(month)
          : view === 'week'
            ? weekLabel(monday)
            : total === 0
              ? 'No events'
              : debounced
                ? plural(ready!.items.length, 'matching event')
                : `${plural(ready!.items.length, 'event')} · ${upcoming} upcoming`;

  const summaryReady = !!first && summary?.first === first && !summary.error;
  const items = summaryReady ? summary!.items : [];
  const stats = summaryReady && {
    upcoming: items.filter((e) => live(e) && isUpcoming(e, now)).length,
    // A tentative event counts for this month when its range touches it.
    thisMonth: items.filter((e) =>
      live(e) && (isTentative(e) ? monthOf(e.tentativeFrom!) <= monthOf(today) && monthOf(tentativeEnd(e)) >= monthOf(today) : monthOf(pacificParts(e.startsAt).date) === monthOf(today)),
    ).length,
    attendees: items.reduce((n, e) => n + e.metrics.checkedIn, 0),
    drafts: items.filter((e) => e.status === 'draft').length,
  };
  const loadingStats = all.status === 'loading' || !summaryReady;
  const health = all.status === 'ready' ? healthEvent(items, now) : undefined;
  const showMonth = (m: string) => setParams({ m: m === monthOf(today) ? null : m }, { replace: true });
  const showWeek = (w: string) => setParams({ w: w === mondayOf(today) ? null : w }, { replace: true });
  const closeAll = () => setParams({ ...PANELS });
  /** After a delete: wait until every dialog has closed (each returns focus to its opener), then focus the heading. */
  const focusPeriod = () => {
    let tries = 0;
    const step = () => {
      if (document.querySelector('dialog[open]') && tries++ < 60) return void requestAnimationFrame(step);
      requestAnimationFrame(() => document.getElementById('period')?.focus());
    };
    requestAnimationFrame(step);
  };

  return (
    <div class="tidy events-page">
      {summary?.first === first && summary?.error != null ? <ErrorState error={summary.error} onRetry={() => setSummaryTick((n) => n + 1)} /> : all.status !== 'error' && (
        <StatRow
          label="Events summary"
          tiles={[
            { label: 'Upcoming', icon: 'clock', hue: 'blue', value: stats ? stats.upcoming : 0, sub: 'on the calendar', loading: loadingStats },
            { label: 'This month', icon: 'calendar', hue: 'teal', value: stats ? stats.thisMonth : 0, sub: monthLabel(monthOf(today)), loading: loadingStats },
            { label: 'Check-ins', icon: 'users', hue: 'violet', value: stats ? stats.attendees : 0, sub: 'all events', loading: loadingStats },
            { label: 'Drafts', icon: 'pen', hue: 'amber', value: stats ? stats.drafts : 0, sub: 'not published yet', loading: loadingStats },
          ]}
        />
      )}
      <div class="tidy-list">
      <Toolbar end={total !== 0 && (
        <div class="segmented tools-views" role="group" aria-label="Event view">
          {VIEWS.map((x) => (
            <button
              type="button"
              class="segment"
              aria-pressed={view === x.key}
              key={x.key}
              disabled={state.status === 'error'}
              onClick={() => setParams({ view: x.key === 'list' ? null : x.key }, { replace: true })}
            >
              {x.label}
            </button>
          ))}
        </div>
      )}>
        {view === 'list' && <ToolbarSearch id="event-search" label="Search events" placeholder="Name or location" value={q} onInput={setQ} />}
        {/* The list's count shows under the table; a month or week is named here. */}
        <div class={view === 'list' ? 'visually-hidden' : 'tools-period'}>
          <h2 id="period" class="tools-title" tabIndex={-1}>
            {period}
          </h2>
          {view === 'week' && <span class="tools-zone">{effectiveTimezone()}</span>}
          {total !== 0 && state.status === 'ready' && (view === 'month' ? (
            <Nav label="month" onPrev={() => showMonth(addMonths(month, -1))} onToday={() => showMonth(monthOf(today))} onNext={() => showMonth(addMonths(month, 1))} />
          ) : view === 'week' && (
            <Nav label="week" onPrev={() => showWeek(addDays(monday, -7))} onToday={() => showWeek(mondayOf(today))} onNext={() => showWeek(addDays(monday, 7))} />
          ))}
        </div>
      </Toolbar>

      {deleted && (
        <p class="notice notice--positive" role="status" id="delete-note">
          {deleted.name} deleted.{deleted.onLuma && ' It is still on Luma: remove it there too.'}
        </p>
      )}

      {state.status === 'error' ? (
        <ErrorState error={state.error} onRetry={reload} title="Events couldn’t load" />
      ) : <Async state={state} loading={<Loading rows={6} label="Loading events" />}>
        {() => total === 0 ? (
        <div class="state" data-state="empty">
          <p class="state-title">No events yet</p>
          <p class="state-body">Plan your next CSEED gathering or import an existing Luma event.</p>
          <div class="state-action action-row">
            <a class="btn btn--primary" href={href.eventNew()}>
              Create first event
            </a>
            <a class="btn" href={href.eventImport()}>
              Import a Luma CSV
            </a>
          </div>
        </div>
      ) : view === 'month' ? (
        <div data-state="ready">
          <MonthView
            month={month}
            events={gridEvents(grid[0]!.date, grid[grid.length - 1]!.date)}
            onOpen={openEvent}
            onWeek={(w) => setParams({ view: 'week', w }, { replace: true })}
          />
        </div>
      ) : view === 'week' ? (
        <div data-state="ready">
          <WeekView monday={monday} events={gridEvents(monday, addDays(monday, 6))} onOpen={openEvent} />
        </div>
      ) : ready!.items.length === 0 ? (
        <Empty
          title="No matching events"
          action={
            <button
              type="button"
              class="linkish"
              onClick={() => {
                setQ('');
                setParams({ q: null }, { replace: true });
              }}
            >
              clear the search
            </button>
          }
        >
          Nothing matches “{debounced}”.
        </Empty>
      ) : (
        <section id="view-list" data-state="ready">
          <DataTable compact rows={listOrder(ready!.items, now)} columns={listColumns(now)} rowKey={(e) => e.id} caption="Events" phoneLine={phoneLine} onOpen={openEvent} />
          <p class="list-foot">
            {ready!.nextCursor ? `The first ${ready!.items.length} events. Search to find older ones. ` : `${period} · `}Times in {effectiveTimezone()}
          </p>
        </section>
      )}
      </Async>}
      </div>

      {health && state.status === 'ready' && <EventHealth e={health} />}

      <Drawer id="event-panel" popup record="id" open={!!openId} onClose={() => openId && setParams({ id: null })} title={title} size="lg">
        {openId && <EventDetail key={openId} id={openId} onChanged={reload} onTitle={setTitle} />}
      </Drawer>

      <Drawer id="editor" open={creating || !!editId} onClose={() => (creating || editId) && setParams({ new: null, edit: null })} title={editId ? 'Edit event' : 'New event'} popup flush>
        {(creating || editId) && (
          <EventEditor
            eventId={editId}
            onSaved={(id, created) => {
              reload();
              if (created) setParams({ new: null, edit: id }, { replace: true });
            }}
            onOpen={(id) => setParams({ ...PANELS, id })}
            onOpenKit={(id) => setParams({ ...PANELS, kit: id })}
            onRequestDesign={(id) => location.assign(designRequestHref(id))}
            onDelete={(id) => setParams({ delete: id })}
          />
        )}
      </Drawer>

      <Drawer id="handoff" open={!!kitId} onClose={() => kitId && setParams({ kit: null })} title="Luma handoff kit" size="lg">
        {kitId && <HandoffKit key={kitId} eventId={kitId} onChanged={reload} />}
      </Drawer>

      <Drawer id="delete" kind="dialog" open={!!deleteId} onClose={() => deleteId && setParams({ delete: null })} title="Delete event?">
        {deleteId && (
          <DeleteEvent
            key={deleteId}
            eventId={deleteId}
            onCancel={() => setParams({ delete: null })}
            onDeleted={(name, onLuma) => {
              setDeleted({ name, onLuma });
              closeAll();
              reload();
              focusPeriod();
            }}
          />
        )}
      </Drawer>

      <Drawer id="import-dialog" kind="dialog" open={importing} onClose={() => importing && setParams({ import: null })} title="Import event data">
        <CsvImportForm onImported={() => reload()} />
      </Drawer>
    </div>
  );
}

export function EventDetail({ id, onChanged, onTitle }: { id: string; onChanged?: () => void; onTitle?: (name: string) => void }) {
  const detail = useApi('eventDetail', { params: { id } });
  const descLive = usePresence(`event:${id}`, 'description');
  const loadedName = detail.status === 'ready' ? detail.data.event.name : null;
  useEffect(() => {
    if (loadedName) onTitle?.(loadedName);
  }, [loadedName]);
  const metrics = useApi('eventMetrics', { params: { id } });

  if (detail.status === 'loading') return <Loading tiles={4} rows={6} label="Loading the event" />;
  if (detail.status === 'error') return <ErrorState error={detail.error} onRetry={detail.reload} />;

  const { event: e, requests, spentCents } = detail.data;
  const m = e.metrics;
  const upcoming = isUpcoming(e);
  const onLuma = e.luma.plan !== 'none' && !e.luma.noLuma;
  const lumaCount = onLuma ? e.luma.registered : null;
  const registeredFrom = () => {
    if (lumaCount !== null) return !e.luma.unavailable ? 'on Luma' : e.luma.okAt === null ? 'last count from Luma' : `on Luma, as of ${fmtShort(new Date(e.luma.okAt).toISOString())}`;
    if (m.registered > 0) return 'imported from Luma';
    if (onLuma && e.luma.unavailable) return 'no count from Luma';
    return e.lumaId || e.luma.url || e.lumaUrl ? 'linked to Luma' : 'no Luma link';
  };
  // With a live Luma count on the tile, the attendance figures below are the imported list.
  const importedLabel = lumaCount !== null ? 'Registered (imported)' : 'Registered';
  const luma = safeUrl(e.lumaUrl) ?? safeUrl(e.url) ?? lumaManageUrl(e.lumaId);
  const sub = e.location ?? '';
  const toImport = () => {
    const heading = document.getElementById(`import-${e.id}-h`);
    heading?.scrollIntoView({ block: 'start' });
    heading?.focus({ preventScroll: true });
  };

  return (
    <div class="stack event-detail" data-state="ready" data-event-detail={e.id}>
      <DrawerTools>
        <RowMenu
          label="More actions"
          items={[
            // Luma Plus publishes by itself, and a No Luma event has nothing to hand off. But a
            // pasted link can always be taken out in the kit.
            ...(e.lumaUrl || (e.luma?.plan !== 'plus' && !e.luma?.noLuma) ? [{ label: 'Open handoff kit', onSelect: () => navigate(href.eventKit(e.id)) }] : []),
            { label: 'Request design', onSelect: () => navigate(designRequestHref(e.id)) },
            { label: 'New purchase request', onSelect: () => navigate(href.newRequest(e.id)) },
            { label: 'Import CSV', onSelect: toImport },
            { label: 'Delete event', danger: true, onSelect: () => navigate(href.eventDelete(e.id)) },
          ]}
        />
      </DrawerTools>
      <div class="detail-meta">
        <p class="page-sub">
          <EventStatusBadge event={e} /> ·{' '}
          {e.tentativeFrom ? (
            <>
              {e.tentativeFrom === tentativeEnd(e) ? fmtDate(e.tentativeFrom) : `${fmtDate(e.tentativeFrom)} – ${fmtDate(tentativeEnd(e))}`} <Badge tone="attention">Tentative</Badge>
            </>
          ) : (
            <>
              {fmtWeekday(e.startsAt)} {fmtDate(e.startsAt)}, {timeRange(e.startsAt, e.endsAt)}
            </>
          )}
          {sub ? ` · ${sub}` : ''}
        </p>
        <div class="action-row">
          <a class="btn btn--small" href={href.eventEdit(e.id)} data-edit-event>
            Edit
          </a>
          {/* With a Luma plan the status card carries the link. */}
          {luma && (!e.luma || e.luma.plan === 'none') && (
            <a class="btn btn--small" href={luma} target="_blank" rel="noopener noreferrer">
              Luma page <span aria-hidden="true">↗</span>
            </a>
          )}
        </div>
        <HostRow hosts={e.hostProfiles} needsTeam={!e.hostTeams.length} />
      </div>

      <LumaSlot where="event" event={e} onChanged={detail.reload} />

      <StatRow
        label="Turnout figures"
        tiles={[
          // With a Luma plan the tile shows the status card's figure (guests holding a spot).
          {
            label: 'Registered',
            icon: 'user',
            hue: 'blue',
            value: lumaCount ?? m.registered,
            sub: <span title={(lumaCount === null && e.lumaId) || undefined}>{registeredFrom()}</span>,
          },
          { label: 'Checked in', icon: 'check', hue: 'teal', value: upcoming && m.checkedIn === 0 ? '—' : m.checkedIn, sub: upcoming && m.checkedIn === 0 ? 'after the event' : `${pct(m.checkInRate)} of registered` },
          { label: 'Reflections', icon: 'message', hue: 'violet', value: m.matchedReflections, sub: m.checkedIn ? `${pct(m.reflectionRate)} of checked in` : 'none yet' },
          { label: 'Spent', icon: 'wallet', hue: 'green', value: dollars(spentCents), sub: plural(requests.length, 'request') },
        ]}
      />

      {m.unmatchedReflections > 0 && (
        <Notice tone="attention">
          <strong>
            {m.unmatchedReflections} reflection{m.unmatchedReflections === 1 ? '' : 's'} didn't match a checked-in guest
          </strong>{' '}
          and {m.unmatchedReflections === 1 ? "isn't" : "aren't"} counted in the rate. Usually a missed door scan or a typo'd email — fix it in Luma and re-import.
        </Notice>
      )}

      <Section title="Turnout" id={`turnout-${e.id}`}>
        <FunnelChart
          label={`Turnout for ${e.name}`}
          steps={[
            { label: importedLabel, value: m.registered, hue: 'blue' },
            { label: 'Checked in', value: m.checkedIn, rate: m.checkInRate, hue: 'teal' },
            { label: 'Reflected', value: m.matchedReflections, rate: m.reflectionRate, hue: 'violet' },
          ]}
        />
      </Section>

      <Section title="Registrations" id={`registrations-${e.id}`}>
        <Async state={metrics} loading={<Loading rows={3} label="Loading the chart" />}>
          {(md) =>
            (
              <>
                {md.registrationsByDay.length === 0 ? (
                  <Empty title="No registration history">
                    {m.registered > 0 ? 'The imported guest list has no dated registrations from before the event’s start.' : 'Import the Luma guest list to see how sign-ups built up.'}
                  </Empty>
                ) : <LineChart label={`Cumulative registrations for ${e.name}`} valueLabel="registered" points={md.registrationsByDay.map((p) => ({ date: p.date, value: p.cumulative }))} />}
                {md.reflectionsByDay.length > 0 && (
                  <>
                    <h3 class="subhead">Reflections received per day after the event</h3>
                    {m.unmatchedReflections > 0 && (
                      <p class="small muted" data-unmatched-note>
                        All responses, including {plural(m.unmatchedReflections, 'response')} that didn’t match a check-in. The reflection KPI counts only the {m.matchedReflections} matched.
                      </p>
                    )}
                    <ColumnChart label="Reflections per day" valueLabel="reflections" points={md.reflectionsByDay.map((p) => ({ date: p.date, value: p.count }))} />
                  </>
                )}
              </>
            )
          }
        </Async>
      </Section>

      <Section title="Guests" id={`guests-${e.id}`}>
        <dl class="facts">
          <div>
            <dt>{importedLabel}</dt>
            <dd>{m.registered}</dd>
          </div>
          <div>
            <dt>Checked in</dt>
            <dd>{m.checkedIn}</dd>
          </div>
          <div>
            <dt>Reflections received</dt>
            <dd>{m.reflections}</dd>
          </div>
          <div>
            <dt>Matched to a check-in</dt>
            <dd>{m.matchedReflections}</dd>
          </div>
        </dl>
      </Section>

      <Section title="Spending" id={`spending-${e.id}`} actions={<a href={href.newRequest(e.id)}>New request</a>}>
        {requests.length === 0 ? (
          <Empty title="No purchase requests">Requests linked to this event show here.</Empty>
        ) : (
          <DataTable compact rows={requests} columns={requestColumns} rowKey={(r) => r.id} phoneLine={requestLine} caption={`Requests for ${e.name}`} />
        )}
      </Section>

      <section class="section" id={`import-${e.id}`} aria-labelledby={`import-${e.id}-h`}>
        <div class="section-head">
          <h2 id={`import-${e.id}-h`} tabIndex={-1}>
            Import CSV
          </h2>
        </div>
        <CsvImportForm
          eventId={e.id}
          compact
          onImported={() => {
            detail.reload();
            metrics.reload();
            onChanged?.();
          }}
        />
      </section>

      {/* The description runs open to the bottom of the page, below the event's details. */}
      <section class="event-description" aria-labelledby={`description-${e.id}-h`} data-event-description>
        <h2 id={`description-${e.id}-h`}>Description</h2>
        <RichTextView
          value={e.description}
          presence={descLive}
          empty={
            <p class="muted">
              No description yet. <a href={href.eventEdit(e.id)}>Add one</a>
            </p>
          }
        />
      </section>
    </div>
  );
}
