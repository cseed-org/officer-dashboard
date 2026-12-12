import { useEffect, useRef, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import type { AnalyticsEventsResponse, AnalyticsPeopleResponse, AnalyticsPerson, AnalyticsScope } from '../../../lib/contracts';
import { fmtDate, plural } from '../../../lib/format';
import { setParams } from '../../../lib/nav';
import { href } from '../../../lib/routes';
import { can, type CurrentUser } from '../../../lib/session';
import { Drawer, DrawerBody } from '../../components/Drawer';
import { DataTable, type Column } from '../../components/kit';
import { Avatar, RowMenu } from '../../components/people';
import { PeopleChip } from '../../components/PeopleTable';
import { Async, Empty, Loading } from '../../components/states';
import { dates, day, lastMonths, NO_LIST, shareText, termBefore, termLabel, type ListParams } from './lists';

const PAGE = 50;

/** What was marked on this page, by member, so that every list shows it. */
export interface Marks {
  known: Record<string, boolean>;
  set: (id: string, marked: boolean) => void;
}

/**
 * The potential alum mark from a row's menu, for Admin. The outcome takes the focus, so it is
 * seen on a phone too, wherever the list was scrolled to.
 */
export function useAlumMarks(me: CurrentUser, marks: Marks) {
  const admin = can(me, 'admin');
  const busy = useRef(false);
  const ref = useRef<HTMLDivElement>(null);
  const [outcome, setOutcome] = useState<{ text: string; failed: boolean } | null>(null);
  useEffect(() => {
    if (!outcome) return;
    const t = setTimeout(() => ref.current?.focus(), 0);
    return () => clearTimeout(t);
  }, [outcome]);
  const marked = (p: AnalyticsPerson) => marks.known[p.id] ?? p.potentialAlum ?? false;

  async function toggle(p: AnalyticsPerson) {
    if (busy.current) return;
    busy.current = true;
    const was = marked(p);
    setOutcome(null);
    try {
      const params = { id: p.id };
      const r = was ? await api('memberAlumClear', { params }) : await api('memberAlumMark', { params, body: {} });
      marks.set(p.id, !!r.potentialAlum);
      setOutcome({ text: was ? `${p.name} is no longer marked as a potential alum.` : `${p.name} is marked as a potential alum.`, failed: false });
    } catch (e) {
      setOutcome({ text: `Couldn't change ${p.name}. ${(e as Error).message}`, failed: true });
    } finally {
      busy.current = false;
    }
  }

  const menu = (p: AnalyticsPerson) => {
    const page = href.person(p.kind, p.id);
    const items = [
      ...(page ? [{ label: 'Open profile', onSelect: () => location.assign(page) }] : []),
      ...(admin && p.potentialAlum !== null ? [{ label: marked(p) ? 'Clear potential alum' : 'Mark as potential alum', onSelect: () => void toggle(p) }] : []),
    ];
    return items.length > 0 && <RowMenu label={`Actions for ${p.name}`} floating items={items} />;
  };
  const notice = outcome && (
    <div ref={ref} tabIndex={-1} role={outcome.failed ? 'alert' : 'status'} class={`notice notice--${outcome.failed ? 'negative' : 'positive'} ana-outcome`}>
      <span>{outcome.text}</span>
      <button type="button" class="btn btn--small" onClick={() => setOutcome(null)}>
        Dismiss
      </button>
    </div>
  );
  return { marked, menu, notice };
}

export function PersonName({ p, marked }: { p: AnalyticsPerson; marked: boolean }) {
  const page = href.person(p.kind, p.id);
  return (
    <span class="ana-person">
      <Avatar name={p.name} id={p.id} size="sm" />
      {page ? <a class="cell-title" href={page}>{p.name}</a> : <span class="cell-title">{p.name}</span>}
      {p.kind === 'attendee' && <PeopleChip hue="amber">{p.mayBeMember ? 'May be a member' : 'Attendee'}</PeopleChip>}
      {marked && <PeopleChip hue="violet">Potential alum</PeopleChip>}
    </span>
  );
}

/** On a phone, where the list's own count has no column: "9 visits, 13 ever · last Sep 5". */
const seenThen = (p: AnalyticsPerson) => (p.visits > p.visitsThen ? `${plural(p.visitsThen, 'visit')}, ${p.visits} ever · last ${day(p.lastVisit!)}` : seen(p));
export const seen = (p: AnalyticsPerson) => (p.lastVisit ? `${plural(p.visits, 'visit')} · last ${day(p.lastVisit)}` : 'No check-ins');

const VISITS = { '1': '1 check-in', '2': '2 check-ins', '3-5': '3 to 5 check-ins', '6+': '6 or more check-ins' } as const;

function titleOf(q: ListParams, scope: AnalyticsScope): string {
  const term = q.in ?? scope.currentTerm;
  const then = q.in ? `in ${termLabel(q.in)}` : lastMonths(scope.months);
  const joined = q.from && q.to ? dates(q.from, q.to) : q.to ? `by ${fmtDate(q.to)}` : q.from ? `since ${fmtDate(q.from)}` : lastMonths(scope.months);
  switch (q.list) {
    case 'active':
      return `Came ${then}`;
    case 'returned':
    case 'not-returned':
      return `From ${termLabel(termBefore(term))} to ${termLabel(term)}`;
    case 'visits':
      return `${VISITS[q.visits!]} ${then}`;
    case 'lapsed':
      return 'Lapsed regulars';
    case 'joined':
      return q.from || q.to ? `New members, ${joined}` : `New members ${joined}`;
    case 'members':
      return q.to ? `Members ${joined}` : 'Members today';
    case 'never-came':
      return q.joined ? 'Never came, join date not known' : q.from || q.to ? `Joined ${joined}, never came` : 'Members who never came';
    default:
      return 'Event';
  }
}

/** What a list is, where its title leaves a question. */
function aboutOf(q: ListParams): string | null {
  if (q.list === 'lapsed') return '3 or more check-ins ever, none in the last 60 days. The longest away come first.';
  if (q.list === 'never-came') return 'Current members without a check-in.';
  if (q.in && q.kind) return `${q.kind === 'member' ? 'Members' : 'Attendees'} are counted by what they were ${q.list.endsWith('returned') ? `at the end of ${termLabel(termBefore(q.in))}` : 'at the end of the term'}.`;
  return null;
}

type Choice = { label: string; on: boolean; to: Record<string, string | null> };

/** The lists beside this one, to switch between. */
function siblings(q: ListParams): Choice[] {
  const among = (lists: [ListParams['list'], string][]) => lists.map(([list, label]) => ({ label, on: q.list === list, to: { list } }));
  if (q.list === 'returned' || q.list === 'not-returned') return among([['returned', 'Came back'], ['not-returned', 'Did not']]);
  if (q.event) return among([['event-registered', "RSVP'd"], ['event-attended', 'Came'], ['event-no-show', 'No-shows'], ['event-first-timers', 'First-timers'], ['event-reflected', 'Reflected']]);
  return [];
}

function Segments({ label, items }: { label: string; items: Choice[] }) {
  return (
    <div class="segmented" role="group" aria-label={label}>
      {items.map((s) => (
        <button type="button" class="segment" key={s.label} aria-pressed={s.on} onClick={() => setParams(s.to, { replace: true })}>
          {s.label}
        </button>
      ))}
    </div>
  );
}

interface ListProps {
  me: CurrentUser;
  months: number;
  officers: 'out' | undefined;
  events: AnalyticsEventsResponse | null;
  marks: Marks;
}

/** The people behind a number, in the record pop-up. */
export function PeopleList({ query, scope, ...rest }: ListProps & { query: ListParams | null; scope: AnalyticsScope | null }) {
  const [named, setNamed] = useState<{ id: string; name: string } | null>(null);
  const event = query?.event;
  const known = event ? rest.events?.events.find((e) => e.id === event)?.name ?? (named?.id === event ? named.name : undefined) : undefined;
  const title = !query || !scope ? 'People' : event ? known ?? 'Event' : titleOf(query, scope);
  return (
    <Drawer popup flush open={!!query} id="analytics-people" title={title} onClose={() => setParams(NO_LIST)}>
      <DrawerBody>
        {query && (scope ? <Listed key={JSON.stringify([query, rest.months, rest.officers])} {...rest} query={query} onEvent={setNamed} /> : <Loading />)}
      </DrawerBody>
    </Drawer>
  );
}

function Listed({ me, query: q, months, officers, events, marks, onEvent }: ListProps & { query: ListParams; onEvent: (e: { id: string; name: string }) => void }) {
  const [offset, setOffset] = useState(0);
  const { in: term, ...list } = q;
  const state = useApi('analyticsPeople', { query: { ...list, term, months, officers, limit: PAGE, offset } });
  const alum = useAlumMarks(me, marks);
  const event = state.status === 'ready' ? state.data.event : null;
  useEffect(() => {
    if (event) onEvent(event);
  }, [event?.name]);

  const growth = ['joined', 'members', 'never-came'].includes(q.list);
  const counted = ['active', 'returned', 'visits'].includes(q.list);
  const beside = siblings(q);
  const score = q.event ? events?.events.find((e) => e.id === q.event) : undefined;
  const columns: Column<AnalyticsPerson>[] = [
    { key: 'name', label: 'Name', primary: true, width: '48%', title: (p) => p.name, render: (p) => <PersonName p={p} marked={alum.marked(p)} /> },
    ...(counted ? [{ key: 'then', label: q.in || q.list === 'returned' ? 'In the term' : 'In the period', num: true, hideUnder: 620 as const, render: (p: AnalyticsPerson) => p.visitsThen }] : []),
    { key: 'visits', label: counted ? 'Ever' : 'Visits', num: true, width: '84px', render: (p) => p.visits },
    growth
      ? { key: 'joined', label: 'Joined', render: (p) => (p.joinedOn ? fmtDate(p.joinedOn) : <span class="tt-quiet">Not known</span>) }
      : { key: 'last', label: 'Last visit', render: (p) => (p.lastVisit ? fmtDate(p.lastVisit) : <span class="tt-quiet">None</span>) },
    { key: 'menu', label: <span class="visually-hidden">Actions</span>, phone: 'figure', width: '52px', render: (p) => alum.menu(p) },
  ];
  const about = score
    ? [
        fmtDate(score.startsAt),
        score.showUp ? `${shareText(score.showUp)} showed up` : 'show-up rate not known',
        score.members && `${shareText(score.members)} check-ins by members`,
        score.reflected && `${shareText(score.reflected)} reflected`,
        score.hosts.length > 0 && `hosted by ${score.hosts.map((h) => h.name).join(', ')}`,
      ].filter(Boolean).join(' · ')
    : aboutOf(q);
  return (
    <div class="ana-list">
      {about && <p class="tidy-note">{about}</p>}
      {(beside.length > 0 || !growth) && (
        <div class="tools ana-switches">
          {beside.length > 0 && <Segments label="List" items={beside} />}
          {!growth && <Segments label="Who" items={([[null, 'All'], ['member', 'Members'], ['attendee', 'Attendees']] as const).map(([kind, label]) => ({ label, on: (q.kind ?? null) === kind, to: { kind } }))} />}
        </div>
      )}
      {alum.notice}
      <Async state={state}>
        {(d) => (
          <>
            {d.items.length > 0 ? (
              <DataTable
                compact="people"
                caption="People"
                rows={d.items}
                columns={columns}
                rowKey={(p) => `${p.kind}:${p.id}`}
                phoneLine={(p) => (growth ? (p.joinedOn ? `Joined ${fmtDate(p.joinedOn)}` : 'Join date not known') : counted ? seenThen(p) : seen(p))}
              />
            ) : (
              <Empty title={d.total ? 'Nobody here can be named' : 'Nobody here'} />
            )}
            <Foot d={d} onPage={setOffset} />
          </>
        )}
      </Async>
    </div>
  );
}

function Foot({ d, onPage }: { d: AnalyticsPeopleResponse; onPage: (offset: number) => void }) {
  const unnamed = [d.removed > 0 && plural(d.removed, 'removed member'), d.erased > 0 && plural(d.erased, 'deleted person', 'deleted people')].filter(Boolean).join(' and ');
  const paged = d.named > d.limit;
  return (
    <div class="list-foot">
      <span data-people-total={d.total}>
        {paged && `${d.offset + 1} to ${d.offset + d.items.length} of `}
        {plural(d.total, 'person', 'people')}
        {unnamed && `, with ${unnamed} who can't be named`}
      </span>
      {paged && (
        <span class="action-row">
          <button type="button" class="btn btn--small" disabled={d.offset === 0} onClick={() => onPage(Math.max(0, d.offset - d.limit))}>
            Previous
          </button>
          <button type="button" class="btn btn--small" disabled={d.offset + d.items.length >= d.named} onClick={() => onPage(d.offset + d.limit)}>
            Next
          </button>
        </span>
      )}
    </div>
  );
}
