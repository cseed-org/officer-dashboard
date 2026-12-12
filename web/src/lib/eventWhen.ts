/**
 * An event's dates as the form shows them: one date, a start time and an end time. An end
 * earlier than the start is on the next day; any other day has its own end date. Everything is
 * wall-clock text in the selected time zone (lib/calendar.ts turns it into instants).
 */
import { addDays } from './calendar';

export interface EventWhen {
  date: string;
  starts: string;
  ends: string;
  /** The end is on a day of its own (`endDate`), not worked out from the times. */
  long: boolean;
  endDate: string;
}

export const blankWhen: EventWhen = { date: '', starts: '', ends: '', long: false, endDate: '' };

/** Two datetime-local values ("" when unset) → the form's fields. */
export function splitWhen(startsLocal: string, endsLocal: string): EventWhen {
  const [date = '', starts = ''] = startsLocal.split('T');
  const [endDate = '', ends = ''] = endsLocal.split('T');
  const when = { date, starts, ends, long: false, endDate: '' };
  if (!ends || endsOf(when) === endsLocal) return when;
  return { ...when, long: true, endDate };
}

/** Whether the end time falls on the day after the date, which the form says. */
export const endsNextDay = (w: EventWhen) => !w.long && !!w.date && !!w.starts && !!w.ends && w.ends < w.starts;

export const startsOf = (w: EventWhen) => (w.date && w.starts ? `${w.date}T${w.starts}` : '');

/** The end as a datetime-local value; "" without an end time. */
export function endsOf(w: EventWhen): string {
  if (!w.ends) return '';
  const day = w.long ? w.endDate : endsNextDay(w) ? addDays(w.date, 1) : w.date;
  return day ? `${day}T${w.ends}` : '';
}
