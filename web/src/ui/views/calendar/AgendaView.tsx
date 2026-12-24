import { Fragment } from 'preact';
import { useEffect, useRef } from 'preact/hooks';
import { addDays, dayNumber, longDay, pacificToday, timeRange, weekDays, weekdayShort, weekLabel } from '../../../lib/calendar';
import { rangeText } from '../../../lib/orgcal';
import { byDay, dayTime, hueStyle, isSpan, startsOn, type CalEntry } from '../../components/calendar/layout';
import { reducedMotion } from '../../components/motion';
import { entryMods, Mark } from './WeekGrid';

/**
 * Agenda: a day strip for the week (dots mark busy days; swipe it or use the toolbar's ‹ › for
 * another week) over the week's items, day by day. Picking a day scrolls the list to it. Phones
 * open on this view.
 */
export function AgendaView({
  monday,
  entries,
  onOpen,
  onStep,
  day,
  onDay,
  selected,
}: {
  monday: string;
  entries: CalEntry[];
  onOpen: (e: CalEntry) => void;
  /** Another week: -1 or 1. */
  onStep: (n: number) => void;
  /** The day picked in the strip. */
  day: string;
  onDay: (d: string) => void;
  selected: string | null;
}) {
  const today = pacificToday();
  const days = weekDays(monday);
  const sunday = addDays(monday, 6);
  const map = byDay(entries);
  // A multi-day item is listed once, on its first day in this week.
  const seen = new Set<string>();
  const perDay = days.map((d) => {
    const all = map.get(d) ?? [];
    const running = all.filter((e) => isSpan(e) && seen.has(e.id));
    for (const e of all) if (isSpan(e)) seen.add(e.id);
    return { d, list: all.filter((e) => !running.includes(e)), running };
  });
  const list = useRef<HTMLDivElement>(null);
  const first = useRef(true);
  useEffect(() => {
    // Opening the page doesn't scroll; picking a day does.
    if (first.current) {
      first.current = false;
      return;
    }
    list.current?.querySelector(`[data-agenda-day="${day}"]`)?.scrollIntoView({ block: 'start', behavior: reducedMotion() ? 'auto' : 'smooth' });
  }, [day]);

  const swipe = useSwipe(onStep);
  return (
    <section class="oc-ag" aria-label={`Agenda for ${weekLabel(monday)}`}>
      <div class="oc-strip-wrap" {...swipe}>
        <div class="oc-strip" role="group" aria-label="Pick a day">
          {perDay.map(({ d }) => (
            <DayButton key={d} d={d} entries={map.get(d) ?? []} on={d === day} today={d === today} weekday onPick={onDay} />
          ))}
        </div>
      </div>
      <div class="oc-ag-list" ref={list} data-agenda>
        {perDay.map(({ d, list, running }) => (
          <AgendaDay key={d} d={d} list={list} running={running} within={[monday, sunday]} onOpen={onOpen} selected={selected} />
        ))}
      </div>
    </section>
  );
}

/** Swipe sideways for the next or previous period; spread it on the part that takes the swipe. */
export function useSwipe(onStep: (n: number) => void) {
  const from = useRef<{ x: number; y: number } | null>(null);
  return {
    onPointerDown: (e: PointerEvent) => {
      from.current = { x: e.clientX, y: e.clientY };
    },
    onPointerUp: (e: PointerEvent) => {
      const s = from.current;
      from.current = null;
      if (!s) return;
      const dx = e.clientX - s.x;
      if (Math.abs(dx) > 48 && Math.abs(dx) > Math.abs(e.clientY - s.y) * 1.5) onStep(dx < 0 ? 1 : -1);
    },
    onPointerCancel: () => {
      from.current = null;
    },
  };
}

/** One day to pick, in the agenda's strip and the phone's month: its number over up to three dots. */
export function DayButton({ d, entries, on, today, outside, weekday, onPick }: { d: string; entries: CalEntry[]; on: boolean; today: boolean; outside?: boolean; weekday?: boolean; onPick: (d: string) => void }) {
  return (
    <button
      type="button"
      class={`oc-sd${on ? ' is-on' : ''}${today ? ' is-today' : ''}${outside ? ' is-outside' : ''}`}
      data-date={d}
      aria-pressed={on}
      aria-current={today ? 'date' : undefined}
      aria-label={`${longDay(d)}${today ? ', today' : ''}${entries.length ? `, ${entries.length} on the calendar` : ''}`}
      onClick={() => onPick(d)}
    >
      {weekday && <span class="oc-sd-dow">{weekdayShort(d).slice(0, 1)}</span>}
      <span class="oc-sd-n">{dayNumber(d)}</span>
      <span class="oc-sd-dots" aria-hidden="true">
        {entries.slice(0, 3).map((e) => (
          <i key={e.id} style={hueStyle(e.hue)} />
        ))}
      </span>
    </button>
  );
}

/** A day's heading and its items, with the now line on today. `running`: ranges listed on an earlier day. `within` clips a range's dates. */
export function AgendaDay({ d, list, running = [], within, onOpen, selected }: { d: string; list: CalEntry[]; running?: CalEntry[]; within?: [string, string]; onOpen: (e: CalEntry) => void; selected: string | null }) {
  const today = pacificToday();
  const now = Date.now();
  let nowShown = d !== today;
  return (
    <section class="oc-ag-day" data-agenda-day={d} aria-label={longDay(d)}>
      <h3 class={`oc-ag-h${d === today ? ' is-today' : ''}`}>
        <b>{weekdayShort(d)}</b> {longDay(d).replace(/^\w+, /, '')}
        {d === today && <span class="oc-ag-todaytag"> · Today</span>}
      </h3>
      {list.length === 0 && running.length === 0 && <p class="oc-ag-free">Nothing scheduled</p>}
      {running.map((e) => (
        <p class="oc-ag-free" key={e.id}>
          Continues:{' '}
          <button type="button" class="linkish" data-cal-event={e.id} onClick={() => onOpen(e)}>
            {e.title}
          </button>
        </p>
      ))}
      {list.map((e) => {
        const past = !!e.startsAt && Date.parse(e.endsAt ?? e.startsAt) < now;
        const showNow = !nowShown && !!e.startsAt && Date.parse(e.startsAt) > now;
        if (showNow) nowShown = true;
        // Under the title only the place (the dot already names the calendar); a range of
        // days without one shows its dates, and an overlay its source.
        const range = isSpan(e) && e.from !== (e.to ?? e.from) ? rangeText(within && e.from! < within[0] ? within[0] : e.from!, within && (e.to ?? e.from!) > within[1] ? within[1] : (e.to ?? e.from!)) : '';
        const sub = e.location || (e.overlay ? (e.agendaSuffix ?? '').replace(/^ · /, '') : range);
        const key = e.startsAt ? `${e.id}@${d}` : e.id;
        return (
          <Fragment key={key}>
            {showNow && (
              <div class="oc-ag-now" aria-hidden="true">
                <span>Now</span>
              </div>
            )}
            <button
              type="button"
              class={`oc-ag-i${entryMods(e)}${past ? ' is-past' : ''}${selected === e.id ? ' is-selected' : ''}`}
              style={hueStyle(e.hue)}
              data-cal-event={e.id}
              data-tentative-range={e.tentative || undefined}
              data-locked={e.locked || undefined}
              onClick={() => onOpen(e)}
            >
              <span class="oc-ag-t">
                {e.startsAt && !startsOn(e, d) ? (
                  dayTime(e, d)
                ) : e.startsAt ? (
                  <>
                    {timeRange(e.startsAt)}
                    {e.endsAt && <span class="oc-ag-end">{timeRange(e.endsAt)}</span>}
                  </>
                ) : e.tentative ? (
                  'Tentative'
                ) : e.deadline ? (
                  'Due'
                ) : (
                  'All day'
                )}
              </span>
              <span class="oc-ag-c">
                <span class="oc-ag-n">
                  <Mark entry={e} />
                  {e.title}
                  {e.note && !e.tentative && !e.deadline ? e.note : ''}
                  {e.locked && <span class="visually-hidden"> (read-only)</span>}
                </span>
                {sub && <span class="oc-ag-l">{sub}</span>}
              </span>
            </button>
          </Fragment>
        );
      })}
    </section>
  );
}

/** The strip's day for a week: today when it is in the week, else the Monday. */
export function stripDay(monday: string, today = pacificToday()): string {
  return today >= monday && today <= addDays(monday, 6) ? today : monday;
}
