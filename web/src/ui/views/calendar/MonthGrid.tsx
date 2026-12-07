import { addDays, dayNumber, longDay, monthGrid, monthLabel, mondayOf, pacificToday, timeRange } from '../../../lib/calendar';
import { byDay, clipSpan, entryDays, hueStyle, type CalEntry } from '../../components/calendar/layout';
import { entryMods } from './WeekGrid';

const DOW = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
const PER_DAY = 3;

/** Several days with no set time: drawn as one bar per week row rather than a chip a day. */
const isBar = (e: CalEntry) => !e.startsAt && entryDays(e).length > 1;

/** A week row's bars, each in the first lane free across its days. */
export function weekBars(entries: CalEntry[], monday: string): { e: CalEntry; start: number; len: number; lane: number; before: boolean; after: boolean }[] {
  const ends: number[] = [];
  return entries
    .filter(isBar)
    .map((e) => ({ e, days: entryDays(e), clip: clipSpan(e.from!, e.to ?? e.from!, monday) }))
    .filter((x) => x.clip)
    .sort((a, b) => a.clip!.start - b.clip!.start || b.clip!.len - a.clip!.len)
    .map(({ e, days, clip }) => {
      let lane = ends.findIndex((end) => end < clip!.start);
      if (lane < 0) lane = ends.length;
      ends[lane] = clip!.start + clip!.len - 1;
      return { e, start: clip!.start, len: clip!.len, lane, before: days[0]! < monday, after: days[days.length - 1]! > addDays(monday, 6) };
    });
}

/**
 * Month (Ink and Paper): no frame, hairlines between days, rows that share the page's height.
 * Up to three items a day, then "n more", which opens that day's week. Ranges of several days
 * draw as one bar across each week row they cross. Clicking a day's
 * number or an empty part of it starts a meeting on it.
 */
export function MonthGrid({
  month,
  entries,
  onOpen,
  onWeek,
  onCreate,
  draftDate,
  selected,
}: {
  month: string;
  entries: CalEntry[];
  onOpen: (e: CalEntry) => void;
  onWeek: (monday: string) => void;
  onCreate: (date: string) => void;
  /** The day a new meeting's card is open for. */
  draftDate: string | null;
  selected: string | null;
}) {
  const today = pacificToday();
  const days = byDay(entries);
  const grid = monthGrid(month);
  return (
    <section class="oc-mo" aria-label={monthLabel(month)} style={{ '--weeks': grid.length / 7 } as Record<string, number>}>
      <div class="oc-mo-dows" aria-hidden="true">
        {DOW.map((d) => (
          <span key={d}>{d}</span>
        ))}
      </div>
      <div class="oc-mo-grid">
        {Array.from({ length: grid.length / 7 }, (_, w) => {
          const week = grid.slice(w * 7, w * 7 + 7);
          const bars = weekBars(entries, week[0]!.date);
          // Each day keeps room only for the bars that cross it, so a day after a bar ends has no gap.
          const lanesOn = (col: number) => bars.reduce((n, b) => (col >= b.start && col < b.start + b.len ? Math.max(n, b.lane + 1) : n), 0);
          return [
            ...week.map(({ date, outside }, col) => {
              const list = (days.get(date) ?? []).filter((e) => !isBar(e));
              const lanes = lanesOn(col);
              const room = Math.max(1, PER_DAY - lanes);
              return (
                <div
                  class={`oc-md${col === 0 ? ' is-mon' : ''}${outside ? ' is-outside' : ''}${date === today ? ' is-today' : ''}${draftDate === date ? ' is-draft' : ''}`}
                  key={date}
                  data-date={date}
                  style={{ gridRow: w + 1, gridColumn: col + 1, '--lanes': lanes } as Record<string, string | number>}
                  onClick={(e) => {
                    if (!(e.target as Element).closest('button')) onCreate(date);
                  }}
                >
                  <button type="button" class="oc-md-n" onClick={() => onCreate(date)} aria-label={`New meeting on ${longDay(date)}`} aria-current={date === today ? 'date' : undefined}>
                    {dayNumber(date)}
                  </button>
                  {list.slice(0, room).map((e) => (
                    <button
                      type="button"
                      class={`oc-mi${entryMods(e)}${e.startsAt ? '' : ' is-allday'}${selected === e.id ? ' is-selected' : ''}`}
                      key={`${e.id}@${date}`}
                      style={hueStyle(e.hue)}
                      data-cal-event={e.id}
                      data-tentative-range={e.tentative || undefined}
                      data-locked={e.locked || undefined}
                      onClick={() => onOpen(e)}
                    >
                      <i class="oc-dot" aria-hidden="true" />
                      {e.startsAt && <span class="oc-mi-time">{timeRange(e.startsAt)}</span>}
                      <span class="oc-mi-t">
                        {e.tentative ? 'Tentative · ' : ''}
                        {e.title}
                      </span>
                      <span class="visually-hidden">
                        {e.note ?? ''}
                        {e.locked ? ' (read-only)' : ''}
                      </span>
                    </button>
                  ))}
                  {list.length > room && (
                    <button type="button" class="oc-more" onClick={() => onWeek(mondayOf(date))}>
                      {list.length - room} more
                    </button>
                  )}
                </div>
              );
            }),
            ...bars.map(({ e, start, len, lane, before, after }) => (
              <button
                type="button"
                class={`oc-mi oc-mbar${entryMods(e)} is-allday${before ? ' is-before' : ''}${after ? ' is-after' : ''}${selected === e.id ? ' is-selected' : ''}`}
                key={`${e.id}@w${w}`}
                style={{ ...hueStyle(e.hue), gridRow: w + 1, gridColumn: `${start + 1} / span ${len}`, '--lane': lane } as Record<string, string | number>}
                data-cal-event={e.id}
                data-tentative-range={e.tentative || undefined}
                data-locked={e.locked || undefined}
                onClick={() => onOpen(e)}
              >
                <i class="oc-dot" aria-hidden="true" />
                <span class="oc-mi-t">
                  {e.tentative ? 'Tentative · ' : ''}
                  {e.title}
                </span>
                <span class="visually-hidden">
                  {e.note ?? ''}
                  {e.locked ? ' (read-only)' : ''}
                </span>
              </button>
            )),
          ];
        })}
      </div>
    </section>
  );
}
