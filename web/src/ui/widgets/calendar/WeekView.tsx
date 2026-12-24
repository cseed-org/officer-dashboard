import type { CalendarFeedSource } from '../../../lib/contracts';
import { weekdayIndex, weekdayShort, weekDays, shortDay } from '../../../lib/calendar';
import { DayHeading } from './DayHeading';
import { useBox } from '../shell/fit';
import { CalendarChip } from './CalendarChip';
import { countItems, type HomeItem } from './items';

/** Chip heights (calendar.css): two-line chip 30px (2×1); 2×2 chips wrap the title to two lines, 44px. */
const CHIP = { short: 30, tall: 44 };
const DAY_HEAD = 18;
const PAD = 8;
const GAP = 3;

/** This week, Mon–Sun: as many chips a day as the cell has room for, then "+n" in the day header. */
export function WeekView({ monday, today, tall, itemsOn, sources, label }: {
  monday: string;
  today: string;
  tall: boolean;
  itemsOn: (date: string) => HomeItem[];
  sources: Map<string, CalendarFeedSource>;
  label: string;
}) {
  const [ref, box] = useBox();
  const chip = tall ? CHIP.tall : CHIP.short;
  const fit = box.height ? Math.max(1, Math.floor((box.height - PAD - DAY_HEAD) / (chip + GAP))) : tall ? 4 : 2;
  let index = 0;
  return (
    <div class={`hcal${tall ? ' hcal--tall' : ''}`} ref={ref} role="group" aria-label={label}>
      {weekDays(monday).map((date) => {
        const list = itemsOn(date);
        const shown = list.slice(0, fit);
        const count = countItems(list);
        const more = count - countItems(shown);
        return <div key={date} class={`hcal-day${weekdayIndex(date) > 4 ? ' is-weekend' : ''}${date === today ? ' is-today' : ''}`}
          aria-label={`${weekdayShort(date)}, ${shortDay(date)}${date === today ? ', today' : ''}: ${count ? `${count} ${count === 1 ? 'item' : 'items'}` : 'nothing scheduled'}`} role="group">
          <DayHeading date={date} list={list} more={more} sources={sources} />
          {shown.map((item) => <CalendarChip key={item.source + item.id} item={item} source={sources.get(item.source)} index={index++} twoLine={!tall} />)}
        </div>;
      })}
    </div>
  );
}
