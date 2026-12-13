/**
 * People > Analytics: attendance and retention, growth, and events, over the last months. The
 * definitions are the server's (docs/api.md, People analytics). The part, the period, the officers
 * switch and the open list are all in the address. Every number is a link to its people.
 */
import { createPortal } from 'preact/compat';
import { useState } from 'preact/hooks';
import { useApi } from '../../lib/api/useApi';
import type { AnalyticsAttendanceResponse, AnalyticsEventsResponse, AnalyticsGrowthResponse, AnalyticsScope } from '../../lib/contracts';
import { fmtDate, pct, plural } from '../../lib/format';
import { setParams, useSearch } from '../../lib/nav';
import type { CurrentUser } from '../../lib/session';
import { Icon } from '../components/Icon';
import { Tabs } from '../components/kit';
import { Async, Loading } from '../components/states';
import { StatRow, type StatTileData } from '../components/StatRow';
import { Attendance } from './analytics/Attendance';
import { EventScores } from './analytics/EventScores';
import { Growth } from './analytics/Growth';
import { dates, DEFAULT_MONTHS, lastMonths, listHref, MAX_MONTHS, monthsOf, readList, shareText, termShort } from './analytics/lists';
import { PeopleList, type Marks } from './analytics/People';
import { PersonPanel } from './analytics/PersonPanel';

const PARTS = ['attendance', 'growth', 'events'] as const;
type Part = (typeof PARTS)[number];

export default function AnalyticsView({ me }: { me: CurrentUser }) {
  const search = useSearch();
  const part: Part = PARTS.find((p) => p === search.get('tab')) ?? 'attendance';
  const months = monthsOf(search);
  const officers = search.get('officers') === 'out' ? ('out' as const) : undefined;
  const query = { months, officers };
  const attendance = useApi('analyticsAttendance', { query });
  const growth = useApi('analyticsGrowth', { query });
  const events = useApi('analyticsEvents', { query });
  const ready = <T,>(s: { status: string; data?: T }) => (s.status === 'ready' ? s.data! : null);
  const a = ready<AnalyticsAttendanceResponse>(attendance);
  const g = ready<AnalyticsGrowthResponse>(growth);
  const e = ready<AnalyticsEventsResponse>(events);

  const scope = a?.scope ?? g?.scope ?? e?.scope ?? null;

  const [known, setKnown] = useState<Marks['known']>({});
  const marks: Marks = { known, set: (id, marked) => setKnown((k) => ({ ...k, [id]: marked })) };

  const slot = typeof document === 'undefined' ? null : document.getElementById('analytics-page-actions');
  const controls = <Controls scope={scope} months={months} officers={officers} />;
  const state = { attendance, growth, events }[part];
  const loading = <Loading rows={6} label="Loading analytics" />;
  return (
    <div class="tidy ana" data-analytics={part}>
      {slot ? createPortal(controls, slot) : controls}
      <StatRow compact label="Summary" tiles={tiles(search, a, g, e, { a: attendance.status, g: growth.status, e: events.status })} />
      <Tabs
        label="Analytics"
        idPrefix="ana"
        active={part}
        onChange={(k) => setParams({ tab: k === 'attendance' ? null : k }, { replace: true })}
        tabs={[
          { key: 'attendance', label: <span>Attendance<span class="ana-wide"> & retention</span></span> },
          { key: 'growth', label: 'Growth' },
          { key: 'events', label: 'Events' },
        ]}
      />
      <div class="tab-panel" role="tabpanel" id="ana-panel" aria-labelledby={`ana-tab-${part}`} key={part}>
        {part === 'attendance' && <Async state={attendance} loading={loading}>{(d) => <Attendance d={d} me={me} search={search} marks={marks} />}</Async>}
        {part === 'growth' && <Async state={growth} loading={loading}>{(d) => <Growth d={d} search={search} />}</Async>}
        {part === 'events' && <Async state={events} loading={loading}>{(d) => <EventScores d={d} search={search} />}</Async>}
        {state.status === 'ready' && scope && <Unknown scope={state.data.scope} growth={part === 'growth' ? g : null} />}
      </div>
      <PeopleList me={me} query={readList(search)} scope={scope} months={months} officers={officers} events={e} marks={marks} />
      <PersonPanel />
    </div>
  );
}

/** The period, a month at a time, and the officers switch. */
function Controls({ scope, months, officers }: { scope: AnalyticsScope | null; months: number; officers: 'out' | undefined }) {
  const pick = (n: number) => setParams({ months: n === DEFAULT_MONTHS ? null : String(n) }, { replace: true });
  return (
    <div class="tools ana-controls">
      {scope && <span class="ana-dates">{dates(scope.from, scope.to)}</span>}
      <div class="ana-period" role="group" aria-label="Period">
        <button type="button" class="icon-btn" aria-label="One month shorter" disabled={months <= 1} onClick={() => pick(months - 1)}>
          <Icon name="minus" size={14} />
        </button>
        <select class="select" aria-label="Period" value={String(months)} onChange={(e) => pick(Number(e.currentTarget.value))}>
          {Array.from({ length: MAX_MONTHS }, (_, i) => (
            <option value={String(i + 1)} key={i}>{i ? `Last ${i + 1} months` : 'Last month'}</option>
          ))}
        </select>
        <button type="button" class="icon-btn" aria-label="One month longer" disabled={months >= MAX_MONTHS} onClick={() => pick(months + 1)}>
          <Icon name="plus" size={14} />
        </button>
      </div>
      <button type="button" class="btn ana-switch" role="switch" aria-checked={!!officers} onClick={() => setParams({ officers: officers ? null : 'out' }, { replace: true })}>
        <span class="ana-switch-dot" aria-hidden="true">{officers && <Icon name="check" size={12} stroke={2.5} />}</span>
        Leave out officers
      </button>
    </div>
  );
}

type Status = 'loading' | 'ready' | 'error';
/** The four figures of the period; coming back is from one term to the next. One that couldn't load shows a dash: its part says why. */
function tiles(search: URLSearchParams, a: AnalyticsAttendanceResponse | null, g: AnalyticsGrowthResponse | null, e: AnalyticsEventsResponse | null, s: Record<'a' | 'g' | 'e', Status>): StatTileData[] {
  const at = a?.terms.at(-1);
  const active = a ? a.active.members + a.active.attendees : 0;
  const came = at ? at.members + at.attendees : 0;
  const before = at ? termShort(at.from) : '';
  const joined = g ? g.months.reduce((s, m) => s + m.newMembers, 0) : 0;
  const failed = (status: Status) => (status === 'error' ? { value: '–', sub: "couldn't load" } : { value: '' });
  return [
    {
      label: 'Active people', icon: 'users', hue: 'blue', loading: s.a === 'loading',
      ...(a ? { value: active || '–', sub: active ? `${plural(a.active.members, 'member')} · ${plural(a.active.attendees, 'attendee')}` : 'no check-ins in the period', href: active ? listHref(search, { list: 'active' }) : undefined } : failed(s.a)),
    },
    {
      label: 'Came back', icon: 'repeat', hue: 'teal', loading: s.a === 'loading',
      ...(a
        ? {
            value: at && came ? shareText(at.returned.everyone) : '–',
            sub: !at?.returned.everyone.of ? `nobody came in ${before}` : `from ${before}${came && at.returned.members.rate !== null ? ` · members ${pct(at.returned.members.rate)}` : ''}`,
            href: at?.returned.everyone.of && came ? listHref(search, { list: 'returned' }) : undefined,
          }
        : failed(s.a)),
    },
    {
      label: 'Show-up rate', icon: 'ticket', hue: 'amber', loading: s.e === 'loading',
      ...(e
        ? {
            value: e.showUp.rate !== null ? pct(e.showUp.rate) : e.showUp.registered ? `${e.showUp.attended} of ${e.showUp.registered}` : '–',
            sub: e.showUp.events ? `${plural(e.showUp.events, 'event')}, came ÷ RSVP'd` : 'no check-ins in the period',
            href: e.showUp.events ? `/analytics?${new URLSearchParams([...[...search].filter(([k]) => k !== 'tab'), ['tab', 'events']])}` : undefined,
          }
        : failed(s.e)),
    },
    {
      label: 'New members', icon: 'user', hue: 'violet', loading: s.g === 'loading',
      ...(g
        ? {
            value: g.members ? joined : '–',
            sub: g.members ? `of ${plural(g.members, 'member')}` : 'no members yet',
            href: joined ? listHref(search, { list: 'joined' }) : undefined,
          }
        : failed(s.g)),
    },
  ];
}

/** What the figures above can't know, in small print, and the guests an officer still has to match. */
function Unknown({ scope, growth }: { scope: AnalyticsScope; growth: AnalyticsGrowthResponse | null }) {
  const missing = scope.events - scope.checkedIn;
  const notes = [
    scope.firstCheckInOn && `The first check-in on record is from ${fmtDate(scope.firstCheckInOn)}. Earlier visits aren't known.`,
    missing > 0 && `${plural(missing, 'event')} ${lastMonths(scope.months)} ${missing === 1 ? 'has' : 'have'} no check-ins recorded, so ${missing === 1 ? 'it counts' : 'they count'} in no rate.`,
    scope.undatedCheckIns > 0 && `${plural(scope.undatedCheckIns, 'check-in')} at events without a date ${scope.undatedCheckIns === 1 ? 'is' : 'are'} in no period.`,
    scope.erasedCheckIns > 0 && `${plural(scope.erasedCheckIns, 'visit')} by deleted people ${scope.erasedCheckIns === 1 ? 'counts' : 'count'} only in event totals.`,
    growth && growth.noJoinDate > 0 && `${plural(growth.noJoinDate, 'member')} without a readable join date ${growth.noJoinDate === 1 ? 'is' : 'are'} in no month.`,
    scope.officersLeftOut !== null && `${plural(scope.officersLeftOut, 'person', 'people')} with an active officer account left out.`,
    'Somebody counts as a member from their join date on, and as an attendee before it.',
    `A percentage needs at least ${scope.minPeople} people. Smaller groups show the count.`,
  ].filter(Boolean);
  return (
    <footer class="ana-notes">
      {growth?.syncFailed && <p class="notice notice--attention">The last member sync failed, so members may be out of date.</p>}
      {scope.pendingMatches > 0 && (
        <p class="notice notice--info" data-pending-matches>
          {plural(scope.pendingMatches, 'guest')} may be {scope.pendingMatches === 1 ? 'a member' : 'members'}. They count as attendees until an officer decides. <a href="/members">Review in Members</a>
        </p>
      )}
      <ul class="tidy-note">
        {notes.map((n) => <li key={String(n)}>{n}</li>)}
      </ul>
    </footer>
  );
}
