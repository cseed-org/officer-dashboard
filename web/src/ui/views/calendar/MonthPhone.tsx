import { monthGrid, monthLabel, pacificToday } from '../../../lib/calendar';
import { byDay, type CalEntry } from '../../components/calendar/layout';
import { AgendaDay, DayButton, useSwipe } from './AgendaView';

const DOW = ['M', 'T', 'W', 'T', 'F', 'S', 'S'];

/**
 * Month on a phone: seven columns are too narrow for titles, so each day shows its number over a
 * dot per item (up to three) and the picked day's items are listed under the grid. Swipe the
 * grid, or use the toolbar's ‹ ›, for another month.
 */
export function MonthPhone({
  month,
  entries,
  onOpen,
  onStep,
  day,
  onDay,
  selected,
}: {
  month: string;
  entries: CalEntry[];
  onOpen: (e: CalEntry) => void;
  /** Another month: -1 or 1. */
  onStep: (n: number) => void;
  /** The picked day, in this month. */
  day: string;
  onDay: (d: string) => void;
  selected: string | null;
}) {
  const today = pacificToday();
  const days = byDay(entries);
  const swipe = useSwipe(onStep);
  return (
    <section class="oc-mp" aria-label={monthLabel(month)}>
      <div class="oc-mp-dows" aria-hidden="true">
        {DOW.map((d, i) => (
          <span key={i}>{d}</span>
        ))}
      </div>
      <div class="oc-mp-grid" role="group" aria-label="Pick a day" {...swipe}>
        {monthGrid(month).map(({ date, outside }) => (
          <DayButton key={date} d={date} entries={days.get(date) ?? []} on={date === day} today={date === today} outside={outside} onPick={onDay} />
        ))}
      </div>
      <div class="oc-ag-list" data-agenda>
        <AgendaDay d={day} list={days.get(day) ?? []} onOpen={onOpen} selected={selected} />
      </div>
    </section>
  );
}
