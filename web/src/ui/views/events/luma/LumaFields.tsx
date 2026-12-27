import type { LumaPlan } from '../../../../lib/contracts';
import { describe, Field } from '../../../components/kit';
import { LUMA_CREATE_URL } from './HandoffKit';

export type LumaDraft = { lumaUrl: string; noLuma: boolean };

/**
 * The editor's Luma template: Free asks for the link to the event made on lu.ma; Plus
 * creates the Luma event when the event is published. Every plan can choose No Luma.
 */
export function LumaFields({ plan, value, onChange, error }: { plan: LumaPlan; value: LumaDraft; onChange: (next: LumaDraft) => void; error?: string }) {
  if (plan === 'none') return null;
  return (
    <fieldset class="fieldset luma-fields" data-luma-template={plan}>
      <legend>Luma · {plan === 'free' ? 'Free' : 'Plus'}</legend>
      {/* Same markup as "Needs design", so the hint sits the same distance from its box. */}
      <div class="field">
        <label class="check">
          <input type="checkbox" id="ev-no-luma" checked={value.noLuma} aria-describedby="ev-no-luma-hint" onChange={(e) => onChange({ ...value, noLuma: e.currentTarget.checked })} />
          <span>No Luma for this event</span>
        </label>
        <p class="field-hint check-sub" id="ev-no-luma-hint">
          {value.noLuma ? 'No Luma page, no status and no guest list for this event.' : 'For events without registration, such as a closed meeting.'}
        </p>
      </div>
      {!value.noLuma &&
        (plan === 'free' ? (
          <Field
            id="ev-luma-url"
            label={
              <>
                Luma link <span class="field-req">(required)</span>
              </>
            }
            error={error} hint="Make the event on Luma, then paste its link. The dashboard reads registrations from the public page.">
            <input
              class="input"
              type="url"
              inputMode="url"
              placeholder="https://lu.ma/your-event"
              value={value.lumaUrl}
              onInput={(e) => onChange({ ...value, lumaUrl: e.currentTarget.value })}
              {...describe('ev-luma-url', error, true)}
            />
          </Field>
        ) : (
          <p class="field-hint" data-luma-plus-note>
            Publishing creates the Luma event on the club calendar with the Luma description, and later edits update it. The notes stay here. Changes made on Luma come back here.
          </p>
        ))}
      {plan === 'free' && !value.noLuma && (
        <p class="field-hint">
          <a href={LUMA_CREATE_URL} target="_blank" rel="noopener noreferrer">
            Open Luma create ↗<span class="visually-hidden"> (opens in a new tab)</span>
          </a>
        </p>
      )}
    </fieldset>
  );
}
