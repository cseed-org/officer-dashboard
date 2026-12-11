import { Fragment } from 'preact';
import { useEffect, useRef } from 'preact/hooks';
import { addDays, dayNumber, longDay, pacificToday, timeRange, weekDays, weekdayShort, weekLabel } from '../../../lib/calendar';
import { rangeText } from '../../../lib/orgcal';
import { byDay, hueStyle, isSpan, type CalEntry } from '../../components/calendar/layout';
import { Icon } from '../../components/Icon';
import { entryMods, Mark } from './WeekGrid';

/**
 * Agenda: a day strip for the week (dots mark busy days; swipe or use ‹ › for another week) over
 * the week's items, day by day. Picking a day scrolls the list to it. It is the Agenda view on
 * a desktop and the phone's calendar.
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
  const listFor = (d: string) =>
    (map.get(d) ?? []).filter((e) => {
      if (!isSpan(e)) return true;
      if (seen.has(e.id)) return false;
      seen.add(e.id);
      return true;
    });
  const perDay = days.map((d) => ({ d, list: listFor(d) }));
  const list = useRef<HTMLDivElement>(null);
  const first = useRef(true);
  useEffect(() => {
    // Opening the page doesn't scroll; picking a day does.
    if (first.current) {
      first.current = false;
      return;
    }
    list.current?.querySelector(`[data-agenda-day="${day}"]`)?.scrollIntoView({ block: 'start', behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
  }, [day]);

  const swipe = useRef<{ x: number; y: number } | null>(null);
  const now = Date.now();
  return (
    <section class="oc-ag" aria-label={`Agenda for ${weekLabel(monday)}`}>
      <div
        class="oc-strip-wrap"
        onPointerDown={(e) => {
          swipe.current = { x: e.clientX, y: e.clientY };
        }}
        onPointerUp={(e) => {
          const s = swipe.current;
          swipe.current = null;
          if (!s) return;
          const dx = e.clientX - s.x;
          if (Math.abs(dx) > 48 && Math.abs(dx) > Math.abs(e.clientY - s.y) * 1.5) onStep(dx < 0 ? 1 : -1);
        }}
        onPointerCancel={() => (swipe.current = null)}
      >
        <div class="oc-strip-head">
          {/* "Dec 7 – 13": the week in a short row; swipe the strip or use the chevrons. */}
          <span class="oc-strip-label" aria-label={weekLabel(monday)}>
            {monday.slice(0, 7) === sunday.slice(0, 7) ? rangeText(monday, sunday).replace(/ – \S+ /, ' – ') : rangeText(monday, sunday)}
          </span>
          <span class="oc-strip-nav">
            <button type="button" class="oc-ibtn" aria-label="Previous week" onClick={() => onStep(-1)}>
              <Icon name="chevronLeft" size={14} />
            </button>
            <button type="button" class="oc-ibtn" aria-label="Next week" onClick={() => onStep(1)}>
              <Icon name="chevronRight" size={14} />
            </button>
          </span>
        </div>
        <div class="oc-strip" role="group" aria-label="Pick a day">
          {perDay.map(({ d }) => {
            const busy = (map.get(d) ?? []).slice(0, 3);
            return (
              <button
                type="button"
                class={`oc-sd${d === day ? ' is-on' : ''}${d === today ? ' is-today' : ''}`}
                key={d}
                data-date={d}
                aria-pressed={d === day}
                aria-label={`${longDay(d)}${busy.length ? `, ${(map.get(d) ?? []).length} on the calendar` : ''}`}
                onClick={() => onDay(d)}
              >
                <span class="oc-sd-dow">{weekdayShort(d).slice(0, 1)}</span>
                <span class="oc-sd-n">{dayNumber(d)}</span>
                <span class="oc-sd-dots" aria-hidden="true">
                  {busy.map((e) => (
                    <i key={e.id} style={hueStyle(e.hue)} />
                  ))}
                </span>
              </button>
            );
          })}
        </div>
      </div>
      <div class="oc-ag-list" ref={list} data-agenda>
        {perDay.map(({ d, list }) => {
          let nowShown = d !== today;
          return (
            <section class="oc-ag-day" key={d} data-agenda-day={d} aria-label={longDay(d)}>
              <h3 class={`oc-ag-h${d === today ? ' is-today' : ''}`}>
                <b>{weekdayShort(d)}</b> {longDay(d).replace(/^\w+, /, '')}
                {d === today && <span class="oc-ag-todaytag"> · Today</span>}
              </h3>
              {list.length === 0 && <p class="oc-ag-free">Nothing scheduled</p>}
              {list.map((e) => {
                const past = !!e.startsAt && Date.parse(e.endsAt ?? e.startsAt) < now;
                const showNow = !nowShown && !!e.startsAt && Date.parse(e.startsAt) > now;
                if (showNow) nowShown = true;
                // Under the title only the place (the dot already names the calendar); a range of
                // days without one shows its dates, and an overlay its source.
                const range = isSpan(e) && e.from !== (e.to ?? e.from) ? rangeText(e.from! < monday ? monday : e.from!, (e.to ?? e.from!) > sunday ? sunday : (e.to ?? e.from!)) : '';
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
                        {e.startsAt ? (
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
        })}
      </div>
    </section>
  );
}

/** The strip's day for a week: today when it is in the week, else the Monday. */
export function stripDay(monday: string, today = pacificToday()): string {
  return today >= monday && today <= addDays(monday, 6) ? today : monday;
}
