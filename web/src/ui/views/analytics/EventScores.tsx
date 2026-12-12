import type { AnalyticsEvent, AnalyticsEventsResponse, AnalyticsList, AnalyticsShare } from '../../../lib/contracts';
import { fmtDate, fmtShort, pct, plural } from '../../../lib/format';
import { navigate, setParams } from '../../../lib/nav';
import { href } from '../../../lib/routes';
import { Icon } from '../../components/Icon';
import { DataTable, type Column } from '../../components/kit';
import { nextSort, sortBy, type Sort } from '../../components/PeopleTable';
import { Empty } from '../../components/states';
import { Card, Figures, Legend, Num, Points } from './charts';
import { lastMonths, listHref, shareText } from './lists';

/** The trend shows this many events, so that each has room; its table has every one. */
const eventsShown = () => (matchMedia('(max-width: 767px)').matches ? 14 : 30);

const SORTS = { name: 'Event', date: 'Date', registered: "RSVP'd", attended: 'Came', showUp: 'Show-up', first: 'First-timers', members: 'Members', reflected: 'Reflected', hosts: 'Hosts' } as const;
type SortKey = keyof typeof SORTS;
/** In the address as `showUp`, or `-showUp` for the largest first. */
function readSort(v: string | null): Sort<SortKey> | null {
  const key = v?.replace(/^-/, '') as SortKey | undefined;
  return key && key in SORTS ? { key, dir: v!.startsWith('-') ? 'desc' : 'asc' } : null;
}
const writeSort = (s: Sort<SortKey> | null) => setParams({ sort: s && `${s.dir === 'desc' ? '-' : ''}${s.key}` }, { replace: true });
const part = (s: AnalyticsShare | null) => (s?.of ? s.n / s.of : null);
const valueOf = (e: AnalyticsEvent, k: SortKey) =>
  ({ name: e.name, date: Date.parse(e.startsAt), registered: e.registered, attended: e.attended || null, showUp: part(e.showUp), first: e.attended ? e.firstTimers : null, members: part(e.members), reflected: part(e.reflected), hosts: e.hosts.map((h) => h.name).join(', ') || null })[k];

const Unknown = () => (
  <span class="tt-quiet" title="No check-ins recorded">
    –<span class="visually-hidden"> not known</span>
  </span>
);

export function EventScores({ d, search }: { d: AnalyticsEventsResponse; search: URLSearchParams }) {
  const { scope } = d;
  const period = lastMonths(scope.months);
  const to = (list: AnalyticsList, event: string) => listHref(search, { list, event });
  const sort = readSort(search.get('sort'));
  const rows = sortBy(d.events, sort, valueOf);
  const fits = eventsShown();
  const known = d.events.filter((e) => e.showUp);
  // A dot is a percentage, so a small event has none.
  const large = known.filter((e) => e.showUp!.rate !== null);
  const trend = large.slice(0, fits).reverse();

  const head = (key: SortKey) => ({
    key,
    cardLabel: SORTS[key],
    sortDirection: sort?.key === key ? (sort.dir === 'asc' ? ('ascending' as const) : ('descending' as const)) : ('none' as const),
    label: (
      <button type="button" class="people-sort" data-dir={sort?.key === key ? sort.dir : undefined} onClick={() => writeSort(nextSort(sort, key))}>
        {SORTS[key]}
        <Icon name={sort?.key === key ? 'chevron-down' : 'chevrons-up-down'} size={12} />
      </button>
    ),
  });
  const num = { num: true };
  const columns: Column<AnalyticsEvent>[] = [
    { ...head('name'), primary: true, width: '22%', title: (e) => e.name, render: (e) => <a class="cell-title" href={href.event(e.id)}>{e.name}</a> },
    { ...head('date'), width: '80px', render: (e) => fmtShort(e.startsAt) },
    { ...head('registered'), ...num, width: '9%', render: (e) => <Num n={e.registered} href={to('event-registered', e.id)} /> },
    { ...head('attended'), ...num, width: '8%', render: (e) => (e.attended ? <Num n={e.attended} href={to('event-attended', e.id)} /> : <Unknown />) },
    { ...head('showUp'), ...num, width: '10%', phone: 'figure', render: (e) => (!e.showUp ? <Unknown /> : <Num n={e.attended} text={shareText(e.showUp)} href={to(e.attended < e.registered ? 'event-no-show' : 'event-attended', e.id)} />) },
    { ...head('first'), ...num, width: '12%', render: (e) => (e.attended ? <Num n={e.firstTimers} href={to('event-first-timers', e.id)} /> : <Unknown />) },
    { ...head('members'), ...num, width: '10%', hideUnder: 620, render: (e) => (!e.members ? <Unknown /> : <a class="ana-num" href={listHref(search, { list: 'event-attended', event: e.id, kind: 'member' })}>{shareText(e.members)}</a>) },
    { ...head('reflected'), ...num, width: '11%', hideUnder: 760, render: (e) => (!e.reflected ? <span class="tt-quiet" title="No survey answers">–<span class="visually-hidden"> no survey answers</span></span> : <Num n={e.reflected.n} text={shareText(e.reflected)} href={to('event-reflected', e.id)} />) },
    { ...head('hosts'), hideUnder: 1000, title: (e) => e.hosts.map((h) => h.name).join(', ') || undefined, render: (e) => <Hosts hosts={e.hosts} /> },
  ];

  if (!d.events.length)
    return (
      <Empty title={`No past events ${period}`} action={<a class="btn" href={href.events()}>Open Events</a>}>
        An event shows here once it has taken place.
      </Empty>
    );
  return (
    <div class="ana-stack">
      <Card
        title="Show-up trend"
        note={[`Checked in ÷ RSVP'd, for each past event.`, large.length > fits && `The last ${fits} of ${large.length}.`, known.length > large.length && `Those with fewer than ${scope.minPeople} RSVPs are only in the table.`].filter(Boolean).join(' ')}
        legend={trend.length > 0 && <Legend items={[{ name: `${pct(d.showUpLine)}, typical for free events`, hue: 'ink', shape: 'ref' }]} />}
        table={
          known.length > 0 && (
            <Figures
              caption="Show-up rate of each past event"
              head={['Event', 'Date', 'Show-up', 'Came', "RSVP'd"]}
              rows={known.map((e) => ({
                key: e.id,
                cells: [e.name, fmtDate(e.startsAt), shareText(e.showUp!), <Num n={e.attended} href={to('event-attended', e.id)} />, <Num n={e.registered} href={to('event-registered', e.id)} />],
              }))}
            />
          )
        }
      >
        {trend.length === 0 ? (
          <p class="ana-none">{known.length ? 'Too few RSVPs for a percentage. The table has the counts.' : 'Not known: none of these events has check-ins recorded.'}</p>
        ) : (
          <Points
            dots
            label="Show-up rate of each past event"
            max={1}
            format={(v) => pct(v)}
            line={{ value: d.showUpLine }}
            series={[{ hue: 'teal' }]}
            points={trend.map((e) => ({
              key: e.id,
              label: fmtShort(e.startsAt),
              title: `${e.name}, ${fmtDate(e.startsAt)}`,
              detail: `${shareText(e.showUp!)} showed up, ${e.attended} of ${e.registered}`,
              values: [e.showUp!.rate],
              href: to('event-attended', e.id),
            }))}
          />
        )}
      </Card>

      <section class="tidy-list" aria-labelledby="ana-score-h">
        <div class="tools">
          <h2 class="tidy-h" id="ana-score-h">Event scorecard</h2>
          <select class="select tools-pick ana-narrow ana-sort" aria-label="Sort events by" value={sort ? `${sort.dir === 'desc' ? '-' : ''}${sort.key}` : ''} onChange={(e) => writeSort(readSort(e.currentTarget.value))}>
            <option value="">Newest first</option>
            <option value="date">Oldest first</option>
            <option value="name">Name</option>
            <option value="-registered">Most RSVP'd</option>
            <option value="-attended">Most who came</option>
            <option value="-showUp">Highest show-up</option>
            <option value="showUp">Lowest show-up</option>
            <option value="-first">Most first-timers</option>
            <option value="-members">Highest member share</option>
            <option value="-reflected">Highest reflection</option>
          </select>
        </div>
        <DataTable
          compact
          caption="Event scorecard"
          rows={rows}
          columns={columns}
          rowKey={(e) => e.id}
          phoneLine={(e) => (e.attended ? `${fmtShort(e.startsAt)} · ${e.attended} of ${e.registered} came · ${plural(e.firstTimers, 'first-timer')}` : `${fmtShort(e.startsAt)} · ${e.registered} RSVP'd, no check-ins recorded`)}
          onOpen={(e) => navigate(to(e.attended ? 'event-attended' : 'event-registered', e.id))}
        />
        <p class="list-foot">
          <span>{plural(d.events.length, 'event')} {period}</span>
        </p>
      </section>
    </div>
  );
}

function Hosts({ hosts }: { hosts: AnalyticsEvent['hosts'] }) {
  if (!hosts.length) return <span class="tt-quiet">None named</span>;
  return (
    <>
      {hosts.map((h, i) => {
        const page = h.kind && h.id ? href.person(h.kind, h.id) : null;
        return (
          <span key={`${h.id ?? ''}${h.name}`}>
            {i > 0 && ', '}
            {page ? <a class="ana-num" href={page}>{h.name}</a> : h.name}
          </span>
        );
      })}
    </>
  );
}
