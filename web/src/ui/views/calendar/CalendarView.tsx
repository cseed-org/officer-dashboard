import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { addDays, monthLabel, monthOf, mondayOf, pacificParts, pacificToday, weekLabel } from '../../../lib/calendar';
import type { OrgCalendarEvent, OrgCalendarKey } from '../../../lib/contracts';
import { setParams, useSearch } from '../../../lib/nav';
import { can, type CurrentUser } from '../../../lib/session';
import {
  CAL_KEYS,
  FALLBACK_CALENDARS,
  OVERLAYS,
  OVERLAY_SOURCES,
  VIEWS,
  itemTitle,
  loadRailFolded,
  loadToggles,
  loadView,
  occurrenceKey,
  orgEntry,
  overlayEntry,
  overlayGroups,
  periodFromParams,
  periodParams,
  pickView,
  prefill,
  saveRailFolded,
  saveToggles,
  saveView,
  stepView,
  viewRange,
  zoneName,
  type Toggles,
  type View,
} from '../../../lib/orgcal';
import { effectiveTimezone } from '../../../lib/timezone';
import { AnchoredCard, useNarrow } from '../../components/calendar/AnchoredCard';
import { entryDays, type CalEntry } from '../../components/calendar/layout';
import { Drawer } from '../../components/Drawer';
import { Icon } from '../../components/Icon';
import { ErrorState, errorMessage, Loading, Notice } from '../../components/states';
import { AgendaView, stripDay } from './AgendaView';
import { CalendarPanel } from './CalendarPanel';
import { CreateMenu } from './CreateMenu';
import { ItemCard, type Item } from './ItemCard';
import { MeetingForm } from './MeetingForm';
import type { ItemKind } from './meeting';
import { MonthGrid } from './MonthGrid';
import { MonthPhone } from './MonthPhone';
import { ViewSwitch } from './ViewSwitch';
import { clockParam, WeekGrid, type DraftSlot } from './WeekGrid';

/** Every card parameter; opening one closes the others. */
const PANELS = { id: null, at: null, edit: null, new: null, kind: null, delete: null } as const;
const VIEW_LABEL: Record<View, string> = { week: 'Week', month: 'Month', agenda: 'Agenda' };
/** Below this width the panel starts folded to its rail. */
const NARROW_PANEL = '(max-width: 1099px)';
/** The calendar's scrolling panes: thin scrollbars that show on hover or while scrolling. */
const SCROLLERS = '.oc-wk-scroll, .oc-wk-ad, .oc-mo-grid, .oc-ag-list, .oc-panel-body';

const toMinutes = (hhmm: string) => Number(hhmm.slice(0, 2)) * 60 + Number(hhmm.slice(3, 5));
const byAttr = (name: string, value: string | null | undefined) => (value ? document.querySelector<HTMLElement>(`[${name}="${CSS.escape(value)}"]`) : null);

export default function CalendarView({ me }: { me: CurrentUser }) {
  const search = useSearch();
  const narrow = useNarrow();
  const [savedView, setSavedView] = useState(() => loadView());
  // Phones open on the agenda until the person picks another view.
  const view = pickView(search.get('view'), savedView, narrow ? 'agenda' : 'week');
  const period: 'month' | 'week' = view === 'month' ? 'month' : 'week';
  const today = pacificToday();
  const { month, monday } = periodFromParams(search.get('m'), search.get('w'), today);
  const openId = search.get('id');
  const openAt = search.get('at');
  const editId = search.get('edit');
  const newParam = search.get('new');
  const newKind: ItemKind = search.get('kind') === 'deadline' ? 'deadline' : 'meeting';
  const deleteId = search.get('delete');

  const [toggles, setToggles] = useState<Toggles>(() => loadToggles());
  const flip = (k: keyof Toggles) =>
    setToggles((t) => {
      const next = { ...t, [k]: !t[k] };
      saveToggles(next);
      return next;
    });

  // The panel: open or folded to its rail, remembered per person on this device; narrow
  // screens start folded.
  const [folded, setFolded] = useState(() => (typeof matchMedia !== 'undefined' && matchMedia(NARROW_PANEL).matches) || loadRailFolded() === true);
  useEffect(() => {
    const mq = matchMedia(NARROW_PANEL);
    const on = () => setFolded(mq.matches || loadRailFolded() === true);
    mq.addEventListener('change', on);
    return () => mq.removeEventListener('change', on);
  }, []);
  const fold = (f: boolean) => {
    setFolded(f);
    saveRailFolded(f);
    requestAnimationFrame(() => document.querySelector<HTMLElement>(`#orgcal-panel ${f ? '.oc-rail' : '.oc-panel-body'} [data-panel-toggle]`)?.focus());
  };
  const [sheet, setSheet] = useState(false);
  // A pane's scrollbar shows while it scrolls, then fades (org-calendar.css keeps it while hovered).
  useEffect(() => {
    const timers = new WeakMap<HTMLElement, number>();
    const onScroll = (ev: Event) => {
      const el = ev.target;
      if (!(el instanceof HTMLElement) || !el.matches(SCROLLERS) || !el.closest('.orgcal')) return;
      el.dataset.scrolling = 'true';
      clearTimeout(timers.get(el));
      timers.set(el, window.setTimeout(() => delete el.dataset.scrolling, 900));
    };
    document.addEventListener('scroll', onScroll, { capture: true, passive: true });
    return () => document.removeEventListener('scroll', onScroll, { capture: true });
  }, []);
  // An item is drawn on every day it touches: its card opens beside the one clicked.
  const clicked = useRef<HTMLElement | null>(null);
  const itemEl = (id: string | null) => (clicked.current?.isConnected && clicked.current.dataset.calEvent === id ? clicked.current : byAttr('data-cal-event', id));
  // Today also brings the week back to the now line.
  const [home, setHome] = useState(0);
  const [day, setDay] = useState(() => stripDay(monday, today));
  // Another week starts on today or its Monday, unless the day picked is already in it.
  useEffect(() => setDay((d) => (d >= monday && d <= addDays(monday, 6) ? d : stripDay(monday, today))), [monday]);
  // The phone's month lists one day: the one picked, else today, else the 1st.
  const monthDay = monthOf(day) === month ? day : monthOf(today) === month ? today : `${month}-01`;

  const range = viewRange(period, month, monday);
  const cals = useApi('orgCalendars');
  const events = useApi('orgEvents', { query: { from: range.from, to: range.to, ...(toggles.mine ? { mine: '1' as const } : {}) } }, range);
  const feed = useApi('calendarFeed', { query: { start: range.from, end: range.to, sources: OVERLAY_SOURCES.join(',') } }, range);

  const calendars = cals.status === 'ready' ? cals.data.calendars : FALLBACK_CALENDARS;
  const calOf = (k: OrgCalendarKey) => calendars.find((c) => c.key === k) ?? FALLBACK_CALENDARS.find((c) => c.key === k)!;
  // Every role learns whether Google sync is live (the calendars response carries booleans only;
  // the account and error text stay on the Connections page).
  const sync = cals.status === 'ready' ? { connected: cals.data.googleConnected, problem: cals.data.syncProblem } : null;

  const [flash, setFlash] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    if (!flash) return;
    const t = setTimeout(() => setFlash(null), 6000);
    return () => clearTimeout(t);
  }, [flash]);

  // Entries for the visible calendars and overlays, with a lookup back to the source item.
  const { entries, items } = useMemo(() => {
    const items = new Map<string, Item>();
    const entries: CalEntry[] = [];
    if (events.status === 'ready') {
      for (const e of events.data.events) {
        if (!toggles[e.calendarKey]) continue;
        const c = calOf(e.calendarKey);
        const entry = orgEntry(e, c.hue, c.name);
        if (items.has(entry.id)) continue;
        items.set(entry.id, { kind: 'org', event: e, calendar: c });
        entries.push(entry);
      }
    }
    if (feed.status === 'ready') {
      const sources = new Map(feed.data.sources.map((s) => [s.id, s]));
      for (const group of overlayGroups(feed.data.items)) {
        const source = sources.get(group[0]!.source);
        const entry = overlayEntry(group, source);
        if (items.has(entry.id)) continue;
        // A link opens a group whose overlay is off; the calendar itself leaves it out.
        items.set(entry.id, { kind: 'feed', items: group, source, hue: entry.hue });
        if (OVERLAYS.some((o) => toggles[o.key] && (o.sources as readonly string[]).includes(group[0]!.source))) entries.push(entry);
      }
    }
    return { entries, items };
  }, [events, feed, toggles, calendars]);

  const allEvents = events.status === 'ready' ? events.data.events : [];
  const byOccurrence = (id: string | null, at: string | null) => (id ? (allEvents.find((e) => e.id === id && (!at || occurrenceKey(e) === at)) ?? allEvents.find((e) => e.id === id) ?? null) : null);
  const [found, setFound] = useState<OrgCalendarEvent | null>(null);
  const opened: Item | null = openId?.startsWith('feed~')
    ? (items.get(openId) ?? null)
    : (() => {
        // "My meetings only" may hide a linked item from the list; the lookup below still finds it.
        const e = byOccurrence(openId, openAt) ?? (found?.id === openId ? found : null);
        return e ? { kind: 'org' as const, event: e, calendar: calOf(e.calendarKey) } : null;
      })();
  // A link to one item (Google event descriptions carry `/calendar?id=`) may point outside the
  // period on screen: look it up across a year around it once, then move to its week or month.
  const sought = useRef<string | null>(null);
  useEffect(() => {
    if (!openId || openId.startsWith('feed~') || events.status !== 'ready' || opened || sought.current === openId) return;
    sought.current = openId;
    void api('orgEvents', { query: { from: addDays(range.from, -182), to: addDays(range.from, 183) } })
      .then(({ events: list }) => {
        const all = list.filter((e) => e.id === openId);
        const day = (e: OrgCalendarEvent) => (e.startsAt ? pacificParts(e.startsAt).date : (e.tentativeFrom ?? today));
        const e = all.find((x) => occurrenceKey(x) === openAt) ?? all.find((x) => day(x) >= today) ?? all[all.length - 1];
        if (!e) return;
        setFound(e);
        const d = day(e);
        setParams({ ...periodParams({ m: monthOf(d), w: mondayOf(d) }, today), at: occurrenceKey(e) }, { replace: true });
      })
      .catch(() => undefined);
  }, [openId, openAt, events.status, !!opened]);
  // Only manual meetings open in the editor; Weekly Programs and Events items are read-only.
  const manual = (e: OrgCalendarEvent | null) => (e && e.sourceKind === 'manual' && !calOf(e.calendarKey).locked ? e : null);
  const editTarget = byOccurrence(editId, openAt) ?? (found?.id === editId ? found : null);
  const editing = manual(editTarget);
  const deleting = manual(byOccurrence(deleteId, null) ?? (found?.id === deleteId ? found : null));
  const creating = newParam !== null && !editing;
  const selectedId = openId ? (openId.startsWith('feed~') ? openId : (openAt ?? null)) : editing ? openAt : null;

  // The draft block a new meeting shows in the week.
  const draft: DraftSlot | null = useMemo(() => {
    if (!creating || newKind === 'deadline') return null;
    const p = prefill(newParam!);
    return { date: p.date, start: toMinutes(p.start), end: toMinutes(p.end) };
  }, [creating, newParam, newKind]);

  const open = (en: CalEntry) => {
    const it = items.get(en.id);
    if (!it) return;
    if (it.kind === 'feed') setParams({ ...PANELS, id: en.id });
    else setParams({ ...PANELS, id: it.event.id, at: occurrenceKey(it.event) });
  };
  const go = (p: { m: string; w: string }) => setParams(periodParams(p, today), { replace: true });
  const reload = () => events.reload();
  const pickViewTab = (v: View) => {
    // Leaving the phone's month: the other views open on the day it shows as picked.
    if (narrow && view === 'month') setDay(monthDay);
    saveView(v);
    setSavedView(v);
    setParams({ view: v }, { replace: true });
  };

  const tz = effectiveTimezone();
  const label = period === 'month' ? monthLabel(month) : weekLabel(monday);
  // The heading names the month (a week's month holds its Thursday), like a paper diary.
  const headMonth = period === 'month' ? month : monthOf(addDays(monday, 3));
  const [headName, headYear] = monthLabel(headMonth).split(' ');
  const inView = (d: string) => period === 'week' && d >= monday && d < addDays(monday, 7);
  // The days the grid draws: the month's own days, or the week. The read has a day of margin.
  const inPeriod = (d: string) => (period === 'week' ? d >= monday && d < addDays(monday, 7) : monthOf(d) === month);
  const defaultKey = toggles.internal || !toggles.external ? 'internal' : 'external';
  const create = (kind: ItemKind) => {
    const date = narrow && view === 'month' ? monthDay : inPeriod(today) ? (kind === 'deadline' ? today : 1) : period === 'week' ? monday : `${month}-01`;
    setParams({ ...PANELS, new: date, kind: kind === 'deadline' ? kind : null });
  };
  const pickDay = (d: string) => {
    go({ m: monthOf(d), w: mondayOf(d) });
    setDay(d);
  };
  // ‹ and ›. Stepping the phone's month picks today or the 1st, so the day it lists is the day picked.
  const step = (n: number) => {
    const to = stepView(period, month, monday, n);
    if (narrow && view === 'month') pickDay(to.m === monthOf(today) ? today : `${to.m}-01`);
    else go(to);
  };

  const syncLine = sync && (!sync.connected || sync.problem)
    ? {
        text: !sync.connected ? (sync.problem ? 'Google Calendar sync stopped' : 'Google Calendar isn’t connected') : 'Google Calendar isn’t fully in sync',
        emails: !sync.connected
          ? 'No email goes out until Google Calendar is connected. Your choice is kept for then.'
          : 'Google Calendar isn’t fully in sync, so emails may be late or missing.',
        node: (
          <p class="orgcal-google" role="status" data-google={!sync.connected ? (sync.problem ? 'revoked' : 'not-connected') : 'sync-problem'}>
            <i class="oc-sdot" aria-hidden="true" />
            <span>
              {!sync.connected
                ? sync.problem
                  ? 'Google Calendar sync stopped: reconnect the org account. Meetings are saved, but no invites go out until then.'
                  : 'Google Calendar isn’t connected. Meetings are saved, but no invites go out until it is.'
                : 'Google Calendar isn’t fully in sync, so recent changes may not have reached invitees.'}{' '}
              {can(me, 'manage_connections') ? (
                <a href="/settings#org-calendar" data-google-settings>
                  {sync.connected ? 'Check it in Google accounts' : 'Connect it in Google accounts'}
                </a>
              ) : sync.connected ? (
                'If it keeps happening, tell someone with Manage connections.'
              ) : (
                'Ask someone with Manage connections to connect Google Calendar.'
              )}
            </span>
          </p>
        ),
      }
    : null;

  // Overlays that are on count too: until they are here, nobody can say the period is empty. So does one a link opens.
  const feedWanted = OVERLAYS.some((o) => toggles[o.key]) || !!openId?.startsWith('feed~');
  const nothing = events.status === 'ready' && !(feedWanted && feed.status === 'loading') && !entries.some((en) => entryDays(en).some(inPeriod));

  return (
    <div
      class="orgcal"
      data-view={view}
      data-folded={folded ? 'true' : undefined}
      onClickCapture={(ev) => {
        clicked.current = (ev.target as Element).closest<HTMLElement>('[data-cal-event]') ?? clicked.current;
      }}
    >
      <h1 class="visually-hidden">Calendar</h1>
      <header class="oc-tb" inert={saving}>
        <div class="oc-tb-title">
          <h2 class="orgcal-period" id="orgcal-period" tabIndex={-1} aria-live="polite">
            {headName} <span class="oc-tb-y">{headYear}</span>
            <span class="visually-hidden">
              {period === 'week' ? `, week of ${label}` : ''}, {zoneName(tz)}
            </span>
          </h2>
        </div>
        <div class="oc-tb-nav">
          <button
            type="button"
            class="oc-tbtn"
            onClick={() => {
              pickDay(today);
              setHome((n) => n + 1);
            }}
          >
            Today
          </button>
          <button type="button" class="oc-ibtn oc-tb-step" aria-label={`Previous ${period}`} onClick={() => step(-1)}>
            <Icon name="chevronLeft" size={16} />
          </button>
          <button type="button" class="oc-ibtn oc-tb-step" aria-label={`Next ${period}`} onClick={() => step(1)}>
            <Icon name="chevronRight" size={16} />
          </button>
        </div>
        <div class="oc-tb-end">
          <ViewSwitch views={VIEWS} value={view} labels={VIEW_LABEL} onPick={pickViewTab} />
          <button type="button" class="oc-ibtn oc-sheet-btn" aria-label="Calendars" title="Calendars" aria-expanded={sheet} aria-controls="orgcal-panel-body" onClick={() => setSheet(true)}>
            <Icon name="sliders" size={18} />
          </button>
          <CreateMenu onPick={create} />
        </div>
      </header>

      <div class="oc-body" inert={saving}>
        <CalendarPanel
          month={month}
          inView={inView}
          onPick={(d) => {
            pickDay(d);
            setSheet(false);
          }}
          toggles={toggles}
          flip={flip}
          calOf={calOf}
          folded={folded}
          onFold={fold}
          sheet={sheet && narrow}
          onSheet={setSheet}
          sync={syncLine}
        />

        <div class="oc-main">
          {editId && events.status === 'ready' && !editing && (
            <Notice tone="attention">{editTarget ? 'Weekly Programs and Events items are read-only here. Change them from their source.' : `That meeting isn't in this ${period}. Open it from its date to edit it.`}</Notice>
          )}
          {feed.status === 'error' && feedWanted && (
            <Notice tone="attention">
              Deadlines and check-ins couldn’t load: {errorMessage(feed.error)}{' '}
              <button type="button" class="linkish" onClick={feed.reload}>
                Try again
              </button>
            </Notice>
          )}
          {nothing && (
            <p class="oc-empty" data-state="empty">
              {feedWanted && feed.status === 'error' ? 'No meetings, programs or events' : 'Nothing on the calendar'} for {label}.{' '}
              {CAL_KEYS.some((k) => !toggles[k]) ? 'Some calendars are hidden; turn them on in the panel to see more. ' : ''}
              <button type="button" class="linkish" onClick={() => create('meeting')}>
                Create a meeting
              </button>
            </p>
          )}
          {events.status === 'error' ? (
            <ErrorState error={events.error} onRetry={reload} />
          ) : events.status === 'loading' ? (
            <Loading label="Loading the calendar" rows={6} />
          ) : view === 'month' && narrow ? (
            <MonthPhone month={month} entries={entries} onOpen={open} onStep={step} day={monthDay} onDay={pickDay} selected={selectedId} />
          ) : view === 'month' ? (
            <MonthGrid
              month={month}
              entries={entries}
              onOpen={open}
              // "n more" looks at that week; it isn't a view choice, so the remembered view stays.
              onWeek={(w) => setParams({ view: 'week', w, m: monthOf(addDays(w, 3)) }, { replace: true })}
              onCreate={(d) => setParams({ ...PANELS, new: d })}
              draftDate={creating ? (draft?.date ?? null) : null}
              selected={selectedId}
            />
          ) : view === 'week' ? (
            <WeekGrid monday={monday} entries={entries} onOpen={open} onCreate={(d, s, e) => setParams({ ...PANELS, new: `${d}T${clockParam(s)}-${clockParam(e)}` })} draft={draft} selected={selectedId} day={day} home={home} />
          ) : (
            <AgendaView
              monday={monday}
              entries={entries}
              onOpen={open}
              onStep={(n) => go(stepView('week', month, monday, n))}
              day={day}
              onDay={setDay}
              selected={selectedId}
            />
          )}
        </div>
      </div>

      {flash && (
        <div class="oc-toast" role="status">
          {flash}
        </div>
      )}

      {openId && opened && (
        <AnchoredCard
          id="orgcal-item"
          className="oc-pop--detail"
          anchor={() => itemEl(opened.kind === 'feed' ? openId : (openAt ?? occurrenceKey(opened.event))) ?? document.querySelector<HTMLElement>(`[data-cal-event^="${CSS.escape(openId)}"]`)}
          onClose={() => setParams({ id: null, at: null })}
          watch={`${openId}~${openAt}~${events.status}`}
        >
          <ItemCard
            item={opened}
            meId={me.id}
            onEdit={(e) => setParams({ ...PANELS, edit: e.id, at: occurrenceKey(e) })}
            onDelete={(e) => setParams({ ...PANELS, delete: e.id })}
            onChanged={(e) => {
              setFound(e);
              if (e.kind === 'deadline') {
                events.set((data) => ({ ...data, events: data.events.map((item) => item.id === e.id ? e : item) }));
              }
              setFlash(e.kind === 'deadline' ? null : `“${itemTitle({ ...e, done: false })}” saved.`);
              reload();
            }}
            onAnswered={reload}
            onClose={() => setParams({ id: null, at: null })}
          />
        </AnchoredCard>
      )}

      {(creating || editing) && (
        <AnchoredCard
          id="orgcal-editor"
          className="oc-pop--editor"
          outsideClose={false}
          anchor={() => (editing ? itemEl(openAt) : (document.querySelector<HTMLElement>('[data-draft]') ?? byAttr('data-date', draft?.date)?.closest<HTMLElement>('.oc-md') ?? null)) ?? document.getElementById('orgcal-new')}
          onClose={() => setParams({ new: null, kind: null, edit: null, at: null })}
          watch={`${newParam}~${newKind}~${editId}~${events.status}`}
        >
          <div class="oc-ed-head">
            <h2 id="orgcal-editor-title" tabIndex={-1} data-pop-title>
              {editing ? (editing.kind === 'deadline' ? 'Edit deadline' : 'Edit meeting') : newKind === 'deadline' ? 'New deadline' : 'New meeting'}
            </h2>
            <button type="button" class="oc-ibtn" aria-label="Close" title="Close" disabled={saving} onClick={() => setParams({ new: null, kind: null, edit: null, at: null })}>
              <Icon name="close" size={16} />
            </button>
          </div>
          <MeetingForm
            key={editing ? `edit~${editing.id}` : `new~${newParam}~${newKind}`}
            event={editing}
            newParam={newParam ?? '1'}
            kind={newKind}
            calendars={calendars}
            defaultKey={defaultKey}
            emails={syncLine?.emails ?? null}
            onBusy={setSaving}
            onCancel={() => setParams({ new: null, kind: null, edit: null, at: null })}
            onDelete={(e) => setParams({ ...PANELS, delete: e.id })}
            onSaved={(e, created) => {
              setFound(e);
              setParams({ ...PANELS }, { replace: true });
              setFlash(created ? `“${e.title}” added to ${calOf(e.calendarKey).name}.` : `“${e.title}” saved.`);
              reload();
            }}
          />
        </AnchoredCard>
      )}

      <Drawer id="orgcal-delete" kind="dialog" open={!!deleting} onClose={() => deleteId && setParams({ delete: null })} title={deleting?.kind === 'deadline' ? 'Delete deadline?' : 'Delete meeting?'}>
        {deleting && (
          <ConfirmDelete
            event={deleting}
            inGoogle={!!sync?.connected}
            onCancel={() => setParams({ delete: null })}
            onDone={() => {
              setFound(null);
              setParams({ ...PANELS }, { replace: true });
              setFlash(`“${deleting.title}” deleted.`);
              reload();
              requestAnimationFrame(() => document.getElementById('orgcal-period')?.focus());
            }}
          />
        )}
      </Drawer>
    </div>
  );
}

/**
 * `inGoogle`: Google Calendar is connected, so the server deletes the item there too. Its
 * googleEventId can't tell: a meeting just created has none on this page until it reloads.
 */
function ConfirmDelete({ event, inGoogle, onCancel, onDone }: { event: OrgCalendarEvent; inGoogle: boolean; onCancel: () => void; onDone: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  return (
    <div class="stack">
      <p>
        “{event.title}” will be removed from the dashboard{inGoogle ? ' and from Google Calendar' : ''}
        {event.seriesStartsAt ? ', every occurrence included' : ''}.{inGoogle && event.sendInvites && event.invitees.length > 0 ? ' Invitees are told it was cancelled.' : ''}
      </p>
      {error && <Notice tone="negative">{error}</Notice>}
      <div class="action-row">
        <button
          type="button"
          class="btn btn--danger"
          disabled={busy}
          data-confirm-delete
          onClick={async () => {
            setBusy(true);
            setError(null);
            try {
              await api('orgEventDelete', { params: { id: event.id } });
              onDone();
            } catch (err) {
              setError(errorMessage(err));
              setBusy(false);
            }
          }}
        >
          {busy ? 'Deleting…' : event.kind === 'deadline' ? 'Delete deadline' : 'Delete meeting'}
        </button>
        <button type="button" class="btn" onClick={onCancel} disabled={busy}>
          Keep it
        </button>
      </div>
    </div>
  );
}
