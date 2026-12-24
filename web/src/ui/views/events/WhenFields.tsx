import { addDays } from '../../../lib/calendar';
import { endsNextDay, type EventWhen } from '../../../lib/eventWhen';
import { fmtShort } from '../../../lib/format';
import { effectiveTimezone, zoneName } from '../../../lib/timezone';
import { describe, Field } from '../../components/kit';
import './when-fields.css';

type Range = { tentative?: boolean; tentativeFrom?: string; tentativeTo?: string };

/**
 * When an event is: a date with a start and an end, or a range of dates while the day is not
 * decided. An end earlier than the start is read as the next day, and the form says so; an end
 * on any other day brings its own date field.
 */
export function WhenFields({
  value: w,
  tentative,
  from,
  to,
  errors,
  onWhen,
  onRange,
}: {
  value: EventWhen;
  tentative: boolean;
  from: string;
  to: string;
  errors: Record<string, string>;
  onWhen: (when: EventWhen) => void;
  onRange: (range: Range) => void;
}) {
  const set = (k: 'date' | 'starts' | 'ends' | 'endDate') => (e: { currentTarget: HTMLInputElement }) => onWhen({ ...w, [k]: e.currentTarget.value });
  const nextDay = endsNextDay(w);
  return (
    <>
      <div class="fields-when-wrap">
      {tentative ? (
        <div class="fields-when is-range" data-tentative-range-fields>
          <Field id="ev-tfrom" label="Earliest date" error={errors.tentativeFrom}>
            <input class="input" type="date" value={from} onInput={(e) => onRange({ tentativeFrom: e.currentTarget.value })} {...describe('ev-tfrom', errors.tentativeFrom)} />
          </Field>
          <Field id="ev-tto" label="Latest date" error={errors.tentativeTo}>
            <input class="input" type="date" value={to} onInput={(e) => onRange({ tentativeTo: e.currentTarget.value })} {...describe('ev-tto', errors.tentativeTo)} />
          </Field>
        </div>
      ) : (
        <div class={`fields-when${w.long ? ' is-long' : ''}`}>
          <Field id="ev-date" label="Date" error={errors.date}>
            <input class="input" type="date" value={w.date} onInput={set('date')} {...describe('ev-date', errors.date)} />
          </Field>
          <Field id="ev-starts" label="Starts" error={errors.startsAt}>
            <input class="input" type="time" value={w.starts} onInput={set('starts')} {...describe('ev-starts', errors.startsAt)} />
          </Field>
          {w.long && (
            <Field id="ev-end-date" label="End date" error={errors.endDate}>
              <input class="input" type="date" value={w.endDate} onInput={set('endDate')} {...describe('ev-end-date', errors.endDate)} />
            </Field>
          )}
          <Field id="ev-ends" label="Ends" error={errors.endsAt}>
            <input class="input" type="time" value={w.ends} onInput={set('ends')} {...describe('ev-ends', errors.endsAt)} aria-describedby={errors.endsAt ? 'ev-ends-error' : nextDay ? 'ev-next-day' : undefined} />
          </Field>
        </div>
      )}
      </div>
      <div class="fields-under" data-tentative-field>
        <label class="check">
          <input type="checkbox" id="ev-tentative" checked={tentative} onChange={(e) => onRange({ tentative: e.currentTarget.checked })} />
          <span>No set date yet</span>
        </label>
        {!tentative && (
          <label class="check">
            <input
              type="checkbox"
              id="ev-long"
              checked={w.long}
              onChange={(e) => {
                const long = e.currentTarget.checked;
                onWhen({ ...w, long, endDate: long && w.date ? addDays(w.date, 1) : '' });
              }}
            />
            <span>Ends on another day</span>
          </label>
        )}
        <span class="fields-zone">
          {nextDay && !tentative && <span id="ev-next-day">Ends the next day, {fmtShort(addDays(w.date, 1))}</span>}
          {tentative ? 'Leave the latest date empty for a single day' : <span>Times in {zoneName(effectiveTimezone())}</span>}
        </span>
      </div>
    </>
  );
}
