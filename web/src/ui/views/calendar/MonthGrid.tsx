import { dayNumber, longDay, monthGrid, monthLabel, mondayOf, pacificToday, timeRange } from '../../../lib/calendar';
import { byDay, hueStyle, type CalEntry } from '../../components/calendar/layout';
import { entryMods } from './WeekGrid';

const DOW = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
const PER_DAY = 3;

/**
 * Month (Ink and Paper): no frame, hairlines between days, rows that share the page's height.
 * Up to three items a day, then "n more", which opens that day's week. Clicking a day's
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
        {grid.map(({ date, outside }) => {
          const list = days.get(date) ?? [];
          return (
            <div
              class={`oc-md${outside ? ' is-outside' : ''}${date === today ? ' is-today' : ''}${draftDate === date ? ' is-draft' : ''}`}
              key={date}
              data-date={date}
              onClick={(e) => {
                if (!(e.target as Element).closest('button')) onCreate(date);
              }}
            >
              <button type="button" class="oc-md-n" onClick={() => onCreate(date)} aria-label={`New meeting on ${longDay(date)}`} aria-current={date === today ? 'date' : undefined}>
                {dayNumber(date)}
              </button>
              {list.slice(0, PER_DAY).map((e) => (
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
              {list.length > PER_DAY && (
                <button type="button" class="oc-more" onClick={() => onWeek(mondayOf(date))}>
                  {list.length - PER_DAY} more
                </button>
              )}
            </div>
          );
        })}
      </div>
    </section>
  );
}
