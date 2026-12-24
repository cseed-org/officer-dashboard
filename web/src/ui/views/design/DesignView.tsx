import { useEffect, useRef, useState } from 'preact/hooks';
import { api, STORAGE_UNAVAILABLE_MESSAGE } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { can } from '../../../lib/session';
import { DESIGN_TYPES, type CurrentUser, type DesignNeed, type DesignRequestItem, type DesignRequestsListResponse, type DesignStage, type DesignType, type DesignUpcomingEvent } from '../../../lib/contracts';
import {
  DELIVERY_QUESTION,
  skipsApproval,
  DESIGN_FILTERS,
  DESIGN_LANES,
  designMoveTargets,
  designStats,
  dueState,
  dueThisWeek,
  FILTER_LABEL,
  LANE_LABEL,
  placeLabel,
  laneOf,
  matchesFilter,
  matchesSearch,
  STAGE_LABEL,
  thisWeek,
  TYPE_LABEL,
  withHistory,
  type DesignFilter,
  type DesignLane,
} from '../../../lib/design';
import { shortDay } from '../../../lib/calendar';
import { plural, todayPacific } from '../../../lib/format';
import { plainClick, setParams, useSearch } from '../../../lib/nav';
import { recordAt } from '../../../lib/records';
import { useAsk } from '../../components/ask';
import { Drawer } from '../../components/Drawer';
import { Icon } from '../../components/Icon';
import type { MenuItem } from '../../components/people';
import { StatRow } from '../../components/StatRow';
import { Async, errorMessage, Loading } from '../../components/states';
import { Toolbar, ToolbarSearch } from '../../components/Toolbar';
import { Board, type Menu, type Viewer } from './Board';
import { Due, forText, requestLink, TypeChip } from './parts';
import { List, MyWork, UpcomingEvents } from './Tables';
import DesignRequestDetail, { type Flash } from './DesignRequestDetail';
import DesignRequestForm, { type Created, dropDraft } from './DesignRequestForm';

type View = 'board' | 'list' | 'mine';
const VIEW_LABEL: Record<View, string> = {
  board: 'Board',
  list: 'List',
  mine: 'My work',
};
type Toast = { text: string; undo?: () => void };
/** The "All designers" filter's value for requests nobody has taken. */
const NOBODY = 'none';
/** Every panel the page can show; opening one closes the others. */
const PANELS = { id: null, edit: null, new: null, eventId: null } as const;
const open = (id: string) => setParams({ ...PANELS, id });

export default function DesignView({ me }: { me: CurrentUser }) {
  const search = useSearch();
  const v = search.get('view');
  const view: View = v === 'board' || v === 'list' || v === 'mine' ? v : 'board';
  const f = search.get('filter');
  const filter: DesignFilter = (DESIGN_FILTERS as readonly string[]).includes(f ?? '') ? (f as DesignFilter) : 'all';
  const t = search.get('type');
  const type: DesignType | null = (DESIGN_TYPES as readonly string[]).includes(t ?? '') ? (t as DesignType) : null;
  const l = search.get('lane');
  // Phones show one lane at a time (stage tabs); wider screens show all four.
  const lane: DesignLane = (DESIGN_LANES as readonly string[]).includes(l ?? '') ? (l as DesignLane) : 'todo';
  const openId = search.get('id');
  const editId = search.get('edit');
  const creating = search.get('new') === '1' && !editId;
  const designer = search.get('designer') ?? '';
  const [q, setQ] = useState('');
  const eventId = search.get('eventId') ?? undefined;

  const list = useApi('designRequestsList');
  /** Delivered work once more was loaded: a reload answers with the first page only. */
  const [history, setHistory] = useState<Pick<DesignRequestsListResponse, 'items' | 'deliveredNextCursor'> | null>(null);
  const state = history && list.status === 'ready' ? { ...list, data: withHistory(list.data, history) } : list;
  const latest = useRef(state);
  latest.current = state;
  const [historyBusy, setHistoryBusy] = useState(false);
  const historyRequest = useRef<AbortController | null>(null);
  useEffect(() => () => {
    historyRequest.current?.abort();
    historyRequest.current = null;
  }, []);
  const loadHistory = async () => {
    const before = latest.current;
    if (before.status !== 'ready' || !before.data.deliveredNextCursor || historyRequest.current) return;
    const ctrl = new AbortController();
    historyRequest.current = ctrl;
    setHistoryBusy(true);
    try {
      const more = await api('designRequestsList', { query: { deliveredOnly: 'true', deliveredCursor: before.data.deliveredNextCursor }, signal: ctrl.signal });
      const current = latest.current;
      if (ctrl.signal.aborted || current.status !== 'ready') return;
      setHistory({ items: [...current.data.items.filter((i) => i.stage === 'delivered'), ...more.items], deliveredNextCursor: more.deliveredNextCursor });
    } catch (error) {
      if (!ctrl.signal.aborted) setToast({ text: errorMessage(error) });
    } finally {
      if (historyRequest.current === ctrl) historyRequest.current = null;
      if (!ctrl.signal.aborted) setHistoryBusy(false);
    }
  };
  const [loaded, setLoaded] = useState<DesignRequestItem | null>(null);
  const shownRequest = loaded?.id === openId ? loaded : null;
  /** What the form that just closed has to say in the request's panel. */
  const [flash, setFlash] = useState<(Flash & { id: string }) | null>(null);
  const [toast, setToast] = useState<Toast | null>(null);
  const [live, setLive] = useState('');
  /** Bumped when something lands in Done: the lane plays its short celebration. */
  const [party, setParty] = useState(0);
  useEffect(() => {
    if (flash && openId !== flash.id) setFlash(null);
  }, [openId]);
  // A request opened as a full page names the browser tab.
  const tab = shownRequest && recordAt(location.pathname) ? shownRequest.title : null;
  useEffect(() => {
    if (!tab) return;
    const before = document.title;
    document.title = `${tab} · CSEED officers`;
    return () => {
      document.title = before;
    };
  }, [tab]);
  // The header is the page's own markup (design.astro): its button keeps the view and filters.
  useEffect(() => {
    const button = document.querySelector<HTMLAnchorElement>('[data-new-design]');
    const onNew = (e: MouseEvent) => {
      if (!plainClick(e)) return;
      e.preventDefault();
      setParams({ ...PANELS, new: 1 });
    };
    button?.addEventListener('click', onNew);
    return () => button?.removeEventListener('click', onNew);
  }, []);
  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(() => setToast(null), toast.undo ? 8000 : 6000);
    return () => clearTimeout(t);
  }, [toast]);
  useEffect(() => {
    if (!party) return;
    const t = setTimeout(() => setParty(0), 1400);
    return () => clearTimeout(t);
  }, [party]);

  const viewer = (d: DesignRequestsListResponse): Viewer => ({
    id: me.id,
    isDesigner: d.viewer.isDesigner,
    isWorker: d.viewer.canAssign,
    isLeadership: me.isOwner,
  });

  const ask = useAsk();
  const moving = useRef(false);
  const [movePending, setMovePending] = useState(false);
  // Toast callbacks (Undo) and delivered history read the latest list through this ref, never
  // a snapshot from the render that created them.
  const move = async (item: DesignRequestItem, to: DesignStage, opts: { undoing?: boolean } = {}) => {
    if (skipsApproval(item.stage, to)) {
      if (!(await ask(DELIVERY_QUESTION))) return;
      const now = latest.current;
      const card = now.status === 'ready' && now.data.items.find((i) => i.id === item.id);
      if (!card || card.stage !== item.stage || !designMoveTargets(card, viewer(now.data)).includes(to)) return setToast({ text: `“${item.title}” changed while you were deciding. Look again before you deliver it.` });
    }
    const state = latest.current;
    if (state.status !== 'ready' || moving.current) return;
    moving.current = true;
    setMovePending(true);
    const restoreFocus = document.activeElement?.closest('[data-request]')?.getAttribute('data-request') === item.id;
    const focusCard = () => { if (restoreFocus) requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-request="${item.id}"]`)?.focus()); };
    const before = state.data;
    // Undo starts from the card as the list shows it now.
    const current = before.items.find((i) => i.id === item.id);
    if (current) item = current;
    const v = viewer(before);
    state.set({ ...before, items: before.items.map((i) => (i.id === item.id ? { ...i, stage: to } : i)) });
    focusCard();
    try {
      await api('designRequestMove', {
        params: { id: item.id },
        body: { stage: to, confirmDeliveryOverride: to === 'delivered' },
      });
      const place = placeLabel(to);
      setLive(`${item.title} moved to ${LANE_LABEL[laneOf(to)]} (${STAGE_LABEL[to]}).`);
      if (to === 'delivered') setParty(Date.now());
      // Undo puts it back where it was, when the same rules allow that move (Review → Done → Review included).
      const back = !opts.undoing && designMoveTargets({ ...item, stage: to }, v).includes(item.stage);
      setToast({
        text: to === 'delivered' ? `“${item.title}” delivered` : opts.undoing ? `“${item.title}” moved back to ${place}` : `“${item.title}” moved to ${place}`,
        undo: back ? () => void move({ ...item, stage: to }, item.stage, { undoing: true }) : undefined,
      });
      state.reload();
    } catch (err) {
      // Show the last known list at once, then the server's truth (a failed Undo must not
      // leave the card in a lane the server never agreed to).
      state.set(before);
      state.reload();
      setToast({ text: `Couldn't ${opts.undoing ? 'undo the move of' : 'move'} “${item.title}”: ${errorMessage(err)}` });
    } finally {
      moving.current = false;
      setMovePending(false);
      focusCard();
    }
  };

  // Requests that reach Done some other way (the requester approves in the detail) celebrate too.
  const stages = useRef<Map<string, DesignStage> | null>(null);
  const items = state.status === 'ready' ? state.data.items : null;
  useEffect(() => {
    if (!items) return;
    const prev = stages.current;
    stages.current = new Map(items.map((i) => [i.id, i.stage]));
    if (!prev || moving.current) return;
    if (items.some((i) => i.stage === 'delivered' && prev.has(i.id) && prev.get(i.id) !== 'delivered')) setParty(Date.now());
  }, [items]);

  const assignMe = async (item: DesignRequestItem) => {
    try {
      await api('designRequestAssign', {
        params: { id: item.id },
        body: { assigneeId: me.id },
      });
      setLive(`${item.title} assigned to you.`);
      state.reload();
    } catch (err) {
      setToast({ text: `Couldn't assign “${item.title}”: ${errorMessage(err)}` });
    }
  };
  const setNeed = async (e: DesignUpcomingEvent, need: DesignNeed) => {
    try {
      await api('eventDesignNeed', {
        params: { id: e.id },
        body: { designNeed: need },
      });
      setLive(need === 'not_needed' ? `${e.name} marked as not needing design.` : `${e.name} needs design.`);
      state.reload();
    } catch (err) {
      setToast({ text: `Couldn't update “${e.name}”: ${errorMessage(err)}` });
    }
  };

  const menu: Menu = (item, d) => {
    const items: MenuItem[] = [{ label: 'Open request', onSelect: () => open(item.id) }];
    if (d.viewer.isDesigner && item.stage !== 'delivered' && item.assignee?.id !== me.id)
      items.push({
        label: 'Assign to me',
        onSelect: () => void assignMe(item),
      });
    // The requester decides in the drawer, next to the version: approve or request changes.
    if (item.stage === 'in-review' && item.requester.id === me.id)
      items.push({
        label: 'Review and approve',
        onSelect: () => open(item.id),
      });
    if (!d.viewer.canAssign) {
      items.push({ label: 'Only designers and owners can move requests', disabled: true, onSelect: () => {} });
      return items;
    }
    for (const s of designMoveTargets(item, viewer(d)))
      items.push({
        label: `Move to ${STAGE_LABEL[s]}`,
        disabled: movePending,
        onSelect: () => void move(item, s),
      });
    return items;
  };

  const onSaved = ({ request, uploadFailed, storageOff }: Created) => {
    state.reload();
    const files = storageOff ? STORAGE_UNAVAILABLE_MESSAGE : `Saved, but ${plural(uploadFailed, 'file')} didn't upload. Add ${uploadFailed === 1 ? 'it' : 'them'} below.`;
    setFlash({ id: request.id, ...(uploadFailed ? { tone: 'negative' as const, text: files } : { tone: 'positive' as const, text: editId ? 'Changes saved.' : 'Sent. The design team can see it now.' }) });
    // The form's own address is done with: Back goes to where it was opened from.
    setParams({ ...PANELS, id: request.id }, { replace: true });
  };
  // Closing the form drops its text, after asking. Only here: the form can also leave the page
  // with nobody closing it (a reload, an error page), and then the draft must still be there.
  const drafting = useRef(false);
  const closeForm = () => {
    if (drafting.current) dropDraft(me.id);
    drafting.current = false;
    if (editId) setParams({ ...PANELS, id: editId }, { replace: true });
    else if (creating) setParams({ new: null, eventId: null });
  };

  const stats = state.status === 'ready' && designStats(state.data.items, me.id);
  const narrowed = filter !== 'all' || type !== null || !!designer;
  const clear = () => {
    setQ('');
    setParams({ filter: null, type: null, designer: null }, { replace: true });
  };
  return (
    <div class="tidy design-page">
      {state.status !== 'error' && (
        <StatRow
          label="Design requests summary"
          tiles={[
            { label: 'Open', icon: 'inbox', hue: 'blue', value: stats ? stats.open : 0, sub: 'Not delivered yet', loading: !stats },
            { label: 'In progress', icon: 'pen', hue: 'amber', value: stats ? stats.inProgress : 0, sub: 'Being designed now', loading: !stats },
            { label: 'Waiting on me', icon: 'user', hue: 'violet', value: stats ? stats.mine : 0, sub: 'To design or approve', alert: !!stats && stats.mine > 0, loading: !stats, href: '/design?filter=waiting', pressed: filter === 'waiting' },
            { label: 'Due soon', icon: 'clock', hue: 'coral', value: stats ? stats.due : 0, sub: stats && stats.overdue ? `${stats.overdue} overdue` : 'In the next 3 days', alert: !!stats && stats.overdue > 0, loading: !stats, href: '/design?filter=due', pressed: filter === 'due' },
          ]}
        />
      )}

      <Async state={state} loading={<Loading rows={6} label="Loading design requests" />}>
        {(d) => {
          const today = todayPacific();
          const found = d.items.filter((i) => matchesSearch(i, q));
          const shown = found.filter((i) => matchesFilter(i, filter, me.id, today) && (!type || i.type === type) && (!designer || (i.assignee?.id ?? NOBODY) === designer));
          // Whoever has a request stays in the list, also after leaving the design team.
          const people = new Map([...d.designers, ...d.items.flatMap((i) => (i.assignee ? [i.assignee] : []))].map((u) => [u.id, u.name]));
          return (
            <div class="tidy">
              {d.items.length > 0 && <ThisWeek items={thisWeek(d.items, me.id, today)} today={today} />}
              <div class="tidy-list">
                {d.designers.length === 0 && <NoDesignTeam canManageTeams={can(me, 'manage_teams')} />}
                {d.items.length === 0 ? (
                  <div class="state state--brand" data-state="empty">
                    <p class="state-title">No design requests yet</p>
                    <p class="state-body">Your next event deserves a good first impression. Give the design team a clear brief.</p>
                    <div class="state-action">
                      <button type="button" class="btn" onClick={() => setParams({ ...PANELS, new: 1 })}>
                        Request your first design
                      </button>
                    </div>
                  </div>
                ) : (
                  <>
                    <Toolbar
                      filters={view === 'mine' ? undefined : { id: 'design-filters', on: Number(filter !== 'all') + Number(!!type) + Number(!!designer), clear: narrowed || q ? clear : undefined, controls: (
                        <>
                          <div class="segmented" role="group" aria-label="Show">
                            {DESIGN_FILTERS.map((k) => (
                              <button type="button" class="segment" key={k} aria-pressed={filter === k} data-filter={k} onClick={() => setParams({ filter: k === 'all' ? null : k }, { replace: true })}>
                                {FILTER_LABEL[k]}
                              </button>
                            ))}
                          </div>
                          <select class="select tools-pick" aria-label="Type" value={type ?? ''} data-filter-set={type ? '' : undefined} data-type-filter onChange={(e) => setParams({ type: e.currentTarget.value || null }, { replace: true })}>
                            <option value="">All types</option>
                            {DESIGN_TYPES.map((k) => (
                              <option value={k} key={k}>
                                {TYPE_LABEL[k]}
                              </option>
                            ))}
                          </select>
                          <select class="select tools-pick" aria-label="Designer" value={designer} data-filter-set={designer ? '' : undefined} onChange={(e) => setParams({ designer: e.currentTarget.value || null }, { replace: true })}>
                            <option value="">All designers</option>
                            {[...people].map(([id, name]) => (
                              <option value={id} key={id}>
                                {name}
                              </option>
                            ))}
                            <option value={NOBODY}>Nobody yet</option>
                          </select>
                        </>
                      ) }}
                      end={
                        <div class="segmented tools-views design-views" role="group" aria-label="View">
                          {(['board', 'list', 'mine'] as const).map((k) => (
                            <button type="button" class="segment" key={k} aria-pressed={view === k} data-view={k} onClick={() => setParams({ view: k }, { replace: true })}>
                              {VIEW_LABEL[k]}
                            </button>
                          ))}
                        </div>
                      }
                    >
                      <ToolbarSearch id="design-search" label="Search requests" placeholder="Title, event or program" value={q} onInput={setQ} />
                      {view === 'mine' && q.trim() && (
                        <button type="button" class="linkish tools-clear" onClick={() => setQ('')}>
                          Clear search
                        </button>
                      )}
                    </Toolbar>
                    {view === 'mine' ? (
                      <MyWork data={d} items={found} searching={!!q.trim()} me={me} menu={menu} onOpen={open} />
                    ) : shown.length === 0 ? (
                      <div class="design-none" data-state="filtered">
                        <p>No requests match.</p>
                        <button type="button" class="btn btn--small" onClick={clear}>
                          Clear filters
                        </button>
                      </div>
                    ) : view === 'board' ? (
                      <Board
                        pending={movePending}
                        data={d}
                        items={shown}
                        me={me}
                        viewer={viewer(d)}
                        menu={menu}
                        onMove={move}
                        lane={lane}
                        onLane={(k) => setParams({ lane: k === 'todo' ? null : k }, { replace: true })}
                        scope={`${filter}|${type ?? ''}|${designer}|${q}`}
                        filtered={narrowed || !!q.trim()}
                        party={party}
                        onOpen={open}
                      />
                    ) : (
                      <List data={d} items={shown} menu={menu} onOpen={open} />
                    )}
                    {d.deliveredNextCursor && (
                      <button type="button" class="linkish lane-more" disabled={historyBusy} onClick={() => void loadHistory()}>
                        {historyBusy ? 'Loading delivered work…' : 'Load more delivered work'}
                      </button>
                    )}
                  </>
                )}
              </div>
              <UpcomingEvents events={d.upcomingEvents} onRequest={(e) => setParams({ ...PANELS, new: 1, eventId: e.id })} onOpen={open} onSetNeed={setNeed} />
            </div>
          );
        }}
      </Async>
      <p class="visually-hidden" aria-live="polite">
        {live}
      </p>

      <Drawer id="design-form" popup flush open={creating || !!editId} onClose={closeForm} title={editId ? 'Edit design request' : 'New design request'}>
        {(creating || editId) && <DesignRequestForm key={editId ?? 'new'} userId={me.id} eventId={editId ? undefined : eventId} editId={editId} onDraft={() => (drafting.current = true)} onDone={onSaved} />}
      </Drawer>

      <Drawer
        id="design-detail"
        popup
        record="id"
        open={!!openId && !creating && !editId}
        onClose={() => openId && !creating && !editId && setParams({ id: null })}
        title={
          shownRequest ? (
            <span class="design-title">
              <TypeChip type={shownRequest.type} />
              <span>
                {shownRequest.title}
                <span class="design-title-sub">
                  {TYPE_LABEL[shownRequest.type]}
                  {forText(shownRequest) && ` for ${forText(shownRequest)}`}
                </span>
              </span>
            </span>
          ) : (
            'Design request'
          )
        }
        size="lg"
      >
        {openId && !creating && !editId && (
          <DesignRequestDetail
            key={openId}
            id={openId}
            me={me}
            flash={flash?.id === openId ? flash : null}
            onShown={(r) => {
              setLoaded(r);
              setHistory((h) => h && { ...h, items: h.items.map((i) => (i.id === r.id ? r : i)) });
            }}
            onEdit={() => setParams({ ...PANELS, edit: openId })}
            onChanged={state.reload}
            onDeleted={(t) => {
              setParams({ id: null });
              setHistory((h) => h && { ...h, items: h.items.filter((i) => i.id !== openId) });
              state.reload();
              setToast({ text: `“${t}” was removed.` });
            }}
          />
        )}
      </Drawer>

      {toast && (
        <p class="toast design-toast" role="status">
          {party > 0 && <Icon name="check" size={16} />}
          <span>{toast.text}</span>
          {toast.undo && (
            <button
              type="button"
              class="linkish design-undo"
              onClick={() => {
                const undo = toast.undo!;
                setToast(null);
                undo();
              }}
            >
              Undo
            </button>
          )}
        </p>
      )}
    </div>
  );
}

/** The few requests that need attention this week: overdue, due within seven days, or waiting on my approval. */
function ThisWeek({ items, today }: { items: DesignRequestItem[]; today: string }) {
  const [shown, setShown] = useState(false);
  return (
    <section class="thisweek" aria-labelledby="thisweek-h" data-this-week>
      <h2 class="thisweek-head" id="thisweek-h">
        {items.length === 0 ? (
          'Needs attention'
        ) : (
          <>
            <span class="thisweek-name">Needs attention</span>
            {/* Phones: one line, and the requests under it when asked for. */}
            <button type="button" class="thisweek-toggle" aria-expanded={shown} aria-controls="thisweek-list" onClick={() => setShown(!shown)}>
              Needs attention <span class="thisweek-n">{items.length}</span>
              <Icon name="chevron-down" size={14} />
            </button>
          </>
        )}
      </h2>
      {items.length === 0 ? (
        <p class="tidy-note">Nothing is overdue, due this week or waiting for your approval.</p>
      ) : (
        <ul class="thisweek-list" id="thisweek-list" data-shown={shown}>
          {items.map((i) => (
            <li key={i.id}>
              <a class="thisweek-item" title={i.title} {...requestLink(i.id, open)}>
                <TypeChip type={i.type} />
                <span class="thisweek-title">{i.title}</span>
                {dueThisWeek(i, today) ? (
                  <Due item={i}>
                    {dueState(i) === 'overdue' && 'Overdue, '}
                    {shortDay(i.dueDate!)}
                  </Due>
                ) : (
                  <span class="design-due">To approve</span>
                )}
              </a>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/**
 * Nobody can pick up design requests: either no team has "handles design requests" on, or
 * the teams that do have no members. Show the Settings link to people who manage teams.
 */
function NoDesignTeam({ canManageTeams }: { canManageTeams: boolean }) {
  const [hasTeam, setHasTeam] = useState<boolean | null>(null);
  useEffect(() => {
    let live = true;
    api('subteamsList').then((r) => live && setHasTeam(r.subteams.some((t) => t.handlesDesign)), () => {});
    return () => {
      live = false;
    };
  }, []);
  if (hasTeam === null) return null;
  return (
    <p class="notice notice--attention" data-no-design-team>
      {hasTeam ? 'Nobody on a team handles design requests yet, so no one can pick these up.' : 'No team handles design requests yet, so no one can pick these up.'}{' '}
      {canManageTeams ? <a href="/settings#teams">Manage teams in Settings</a> : 'Ask someone who manages teams to set one up.'}
    </p>
  );
}
