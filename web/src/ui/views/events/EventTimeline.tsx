import type { EventsListItem } from '../../../lib/contracts';
import { dayNumber, monthLabel, pacificToday, timeRange, weekdayShort } from '../../../lib/calendar';
import { fmtShort } from '../../../lib/format';
import { Badge } from '../../components/kit';
import { byMonth, firstDay } from './groups';
import { EventLink, EventStatusBadge, hostLabel, isTentative, NEEDS_TEAM, tentativeEnd, tentativeRange } from './shared';

/** What is ahead, by month, soonest first. The mark for today is left out of a search. */
export function EventTimeline({ events, now, searching }: { events: EventsListItem[]; now: number; searching: boolean }) {
  const today = pacificToday(new Date(now));
  const rows: (EventsListItem | null)[] = [...events];
  if (!searching) {
    // Events that began on an earlier day and still run come before it, and those without a date after.
    const next = events.findIndex((e) => !firstDay(e) || firstDay(e) >= today);
    rows.splice(next < 0 ? rows.length : next, 0, null);
  }
  return (
    <div data-timeline>
      {byMonth(rows, (e) => (e ? firstDay(e) : today)).map(({ month, rows }) => (
        <section class="tl-section" key={month}>
          <h3 class="tl-month">{month ? monthLabel(month) : 'Date not set'}</h3>
          <ol class="tl">{rows.map((e) => (e ? <TimelineItem key={e.id} e={e} now={now} /> : <TodayMark key="today" today={today} />))}</ol>
        </section>
      ))}
    </div>
  );
}

const TodayMark = ({ today }: { today: string }) => (
  <li class="tl-now" data-today>
    <span class="tl-day">
      <span>{weekdayShort(today)}</span> <b>{dayNumber(today)}</b>
    </span>
    <span class="tl-dot" />
    <span class="tl-today">Today</span>
  </li>
);

function DayOf({ e }: { e: EventsListItem }) {
  const from = firstDay(e);
  if (!from) return <span class="tl-day" />;
  if (!isTentative(e)) {
    return (
      <span class="tl-day">
        <b>{dayNumber(from)}</b> <span>{weekdayShort(from)}</span>
      </span>
    );
  }
  const to = tentativeEnd(e);
  const [first, last] = [from, to].map((d) => fmtShort(d).split(' ')[0]!);
  return (
    <span class="tl-day" data-tentative-range>
      <span class="visually-hidden">{tentativeRange(e)}</span>
      <b aria-hidden="true">{from === to ? dayNumber(from) : `${dayNumber(from)}–${dayNumber(to)}`}</b>
      <span aria-hidden="true">{first === last ? first : `${first}–${last}`}</span>
    </span>
  );
}

function TimelineItem({ e, now }: { e: EventsListItem; now: number }) {
  const { registered } = e.metrics;
  const tentative = isTentative(e);
  const host = hostLabel(e);
  return (
    <li class={`tl-item${tentative ? ' is-tentative' : ''}${e.status === 'draft' ? ' is-draft' : ''}`} data-event-row={e.id}>
      <DayOf e={e} />
      <span class="tl-dot" />
      <div class="tl-main">
        <EventLink e={e} />
        <span class="ev-sub">
          {e.startsAt ? timeRange(e.startsAt, e.endsAt) : 'Date not set'} · {e.location ?? 'Place not set'}
        </span>
        <span class={`ev-sub${e.hostTeams.length ? ' tl-host' : ''}`}>
          {host}
          {!e.hostTeams.length && (
            <>
              {host && ' · '}
              <span class="ev-warn" data-needs-team>
                {NEEDS_TEAM}
              </span>
            </>
          )}
        </span>
      </div>
      <div class="tl-side">
        {tentative && <Badge tone="attention">Tentative</Badge>}
        {(!tentative || e.status === 'draft') && <EventStatusBadge event={e} now={now} />}
        {(registered > 0 || (e.capacity && e.status !== 'draft')) && (
          <span title={e.capacity ? `${registered} registered, room for ${e.capacity}` : undefined}>
            <b>{registered}</b> {e.capacity ? <>of {e.capacity}<span class="visually-hidden"> registered</span></> : 'registered'}
          </span>
        )}
      </div>
    </li>
  );
}
