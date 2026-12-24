import { effectiveTimezone } from '../../lib/timezone';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import { useApi, useLastData } from '../../lib/api/useApi';
import { addDays, addMonths, isDate, monthGrid, monthLabel, monthOf, mondayOf, pacificToday, timeRange, weekLabel } from '../../lib/calendar';
import type { EventsListItem } from '../../lib/contracts';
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
import { Badge, DataTable, Section } from '../components/kit';
import { Async, Empty, errorMessage, ErrorState, Loading, Notice } from '../components/states';
import { requestColumns, requestLine } from './columns';
import { MonthView, WeekView } from './events/EventCalendar';
import { EventEditor } from './events/EventEditor';
import { EventList } from './events/EventList';
import { GROUP_NAME, groupEvents } from './events/groups';
import { HandoffKit } from './events/luma/HandoffKit';
import { usePresence } from '../../lib/live';
import { RichTextView } from '../richtext/RichTextView';
import { DeleteEvent } from './events/DeleteEvent';
import { HostRow } from './events/HostRow';
import { LumaSlot } from './events/luma/LumaSlot';
import { designRequestHref, EventStatusBadge, isTentative, isUpcoming, openEvent, PANELS, tentativeEnd, tentativeIn, timedIn } from './events/shared';
import { useEveryEvent } from './events/useEveryEvent';
import { focusAfterDialogs, useMovedEvent } from './events/useMovedEvent';

type View = 'list' | 'month' | 'week';
const VIEWS: { key: View; label: string }[] = [
  { key: 'list', label: 'List' },
  { key: 'month', label: 'Month' },
  { key: 'week', label: 'Week' },
];
const isMonth = (v: string | null) => !!v && /^\d{4}-\d{2}$/.test(v);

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
  /** '1', or the id of the event to import into. */
  const importing = search.get('import');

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
  // Every event, for the list and the calendars. Neither leaves one out in silence, so they wait for the last page.
  const all = useEveryEvent('');
  const loaded = useLastData(all);
  const searching = view === 'list' && !!debounced;
  const matches = useEveryEvent(debounced, searching);
  const state = searching ? matches : all;
  const items = searching ? matches.data : loaded;
  const reload = () => {
    all.reload();
    if (searching) matches.reload();
  };

  // By the minute, so that typing in the search doesn't sort every event again.
  const now = Math.floor(Date.now() / 60_000) * 60_000;
  const groups = useMemo(() => (view === 'list' && items ? groupEvents(items, now) : null), [view, items, now]);
  const [note, setNote] = useState<{ text: string; undo?: EventsListItem } | null>(null);
  const [marked, setMarked] = useState<EventsListItem | null>(null);
  const panelOpen = !!(openId || editId || creating || kitId || deleteId || importing);
  const watch = useMovedEvent(groups, panelOpen, (id, to) => {
    const name = items!.find((e) => e.id === id)!.name;
    setNote({ text: `${name} is now under ${GROUP_NAME[to]}.`, undo: marked?.id === id ? marked : undefined });
    setMarked(null);
  });
  /** `id` was changed: say where it went, if it leaves its group. */
  const changed = (id: string) => {
    setNote(null);
    setDeleted(null);
    watch(id);
    reload();
  };
  const [saving, setSaving] = useState<string | null>(null);
  const [saveError, setSaveError] = useState<unknown>(null);
  const setNoLuma = async (e: EventsListItem, noLuma: boolean) => {
    setSaving(e.id);
    setSaveError(null);
    try {
      await api('eventUpdate', { params: { id: e.id }, body: { noLuma } });
      changed(e.id);
      setMarked(noLuma ? e : null);
    } catch (error) {
      setSaveError(error);
    } finally {
      setSaving(null);
    }
  };
  /** Month/week entries: the events on any day from–to, tentative ones drawn as "Tentative" spans. */
  const gridEvents = (from: string, to: string) => [
    ...items!.filter((e) => !isTentative(e) && timedIn(e, from, to)),
    ...tentativeIn(items!, from, to),
  ];
  const empty = loaded?.length === 0;
  const period = !items
    ? state.status === 'error' ? 'Events unavailable' : 'Loading events…'
    : view === 'month'
      ? monthLabel(month)
      : view === 'week'
        ? weekLabel(monday)
        : empty
          ? 'No events'
          : searching
            ? plural(items.length, 'matching event')
            : `${plural(items.length, 'event')} · ${groups!.upcoming.length} upcoming`;
  const showMonth = (m: string) => setParams({ m: m === monthOf(today) ? null : m }, { replace: true });
  const showWeek = (w: string) => setParams({ w: w === mondayOf(today) ? null : w }, { replace: true });
  const closeAll = () => setParams({ ...PANELS });
  return (
    <div class="tidy events-page">
      <div class="tidy-list">
      <Toolbar end={!empty && (
        <div class="segmented tools-views" role="group" aria-label="Event view">
          {VIEWS.map((x) => (
            <button
              type="button"
              class="segment"
              aria-pressed={view === x.key}
              key={x.key}
              disabled={state.status === 'error' && !items}
              onClick={() => setParams({ view: x.key === 'list' ? null : x.key }, { replace: true })}
            >
              {x.label}
            </button>
          ))}
        </div>
      )}>
        {view === 'list' && <ToolbarSearch id="event-search" label="Search events" placeholder="Name or location" value={q} onInput={setQ} />}
        {/* The list's groups count themselves; a month or week is named here. */}
        <div class={view === 'list' ? 'visually-hidden' : 'tools-period'}>
          <h2 id="period" class="tools-title" tabIndex={-1}>
            {period}
          </h2>
          {view === 'week' && <span class="tools-zone">{effectiveTimezone()}</span>}
          {!empty && items && (view === 'month' ? (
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

      {note && (
        <p class="notice notice--positive" role="status" id="moved-note">
          {note.text}
          {note.undo && (
            <>
              {' '}
              <button type="button" class="linkish" disabled={!!saving} onClick={() => void setNoLuma(note.undo!, false)}>
                Undo
              </button>
            </>
          )}
        </p>
      )}
      {saveError != null && <Notice tone="negative">{errorMessage(saveError)}</Notice>}
      {items && state.status === 'error' && (
        <Notice tone="negative">
          The events could not be loaded again, so this page may be out of date: {errorMessage(state.error)}{' '}
          <button type="button" class="linkish" onClick={reload}>
            Try again
          </button>
        </Notice>
      )}

      {!items && state.status === 'error' ? (
        <ErrorState error={state.error} onRetry={reload} title="Events couldn’t load" />
      ) : <Async state={items ? { status: 'ready', data: items } : state} loading={<Loading rows={6} label="Loading events" />}>
        {(shown) => empty ? (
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
      ) : shown.length === 0 ? (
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
        <EventList groups={groups!} now={now} search={searching ? debounced : ''} saving={saving} onNoGuestList={(e) => void setNoLuma(e, true)} />
      )}
      </Async>}
      </div>

      <Drawer id="event-panel" popup record="id" open={!!openId} onClose={() => openId && setParams({ id: null })} title={title} size="lg">
        {openId && <EventDetail key={openId} id={openId} onChanged={() => changed(openId)} onTitle={setTitle} />}
      </Drawer>

      <Drawer id="editor" open={creating || !!editId} onClose={() => (creating || editId) && setParams({ new: null, edit: null })} title={editId ? 'Edit event' : 'New event'} popup flush>
        {(creating || editId) && (
          <EventEditor
            eventId={editId}
            onSaved={(id, created) => {
              changed(id);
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
        {kitId && <HandoffKit key={kitId} eventId={kitId} onChanged={() => changed(kitId)} />}
      </Drawer>

      <Drawer id="delete" kind="dialog" open={!!deleteId} onClose={() => deleteId && setParams({ delete: null })} title="Delete event?">
        {deleteId && (
          <DeleteEvent
            key={deleteId}
            eventId={deleteId}
            onCancel={() => setParams({ delete: null })}
            onDeleted={(name, onLuma) => {
              setNote(null);
              setDeleted({ name, onLuma });
              closeAll();
              reload();
              focusAfterDialogs('period');
            }}
          />
        )}
      </Drawer>

      <Drawer id="import-dialog" kind="dialog" open={!!importing} onClose={() => importing && setParams({ import: null })} title="Import event data">
        <CsvImportForm key={importing ?? ''} choose={importing && importing !== '1' ? importing : undefined} onImported={(r) => (r.eventId ? changed(r.eventId) : reload())} />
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
