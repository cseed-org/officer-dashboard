import type { ComponentChildren } from 'preact';

/** A team as the picker lists it. */
export interface TeamOption {
  id: string;
  name: string;
}

/** "Build, Events", or the fallback when there are none. */
export const teamNames = (teams: { name: string }[] | null | undefined, none = ''): string => (teams && teams.length ? teams.map((t) => t.name).join(', ') : none);

/** Whether two id lists hold the same teams, in any order. */
export const sameTeamIds = (a: string[], b: string[]): boolean => a.length === b.length && a.every((id) => b.includes(id));

/**
 * Choose one or more teams: a fieldset of checkboxes, so keyboard and screen-reader behavior
 * is the browser's. All teams are equal; there is no primary.
 */
export function TeamPicker<T extends TeamOption>({
  id,
  label = 'Teams',
  teams,
  value,
  onChange,
  error,
  hint,
  disabled,
  blockedReason,
  columns = false,
  chips = false,
}: {
  id: string;
  label?: ComponentChildren;
  teams: T[];
  value: string[];
  onChange: (ids: string[]) => void;
  error?: string;
  hint?: ComponentChildren;
  disabled?: boolean;
  blockedReason?: (team: T) => string | undefined;
  /** Compact two-column list for profile and officer editing. */
  columns?: boolean;
  /** A wrapping row of toggle chips (the Tidy forms). Still checkboxes underneath. */
  chips?: boolean;
}) {
  const describedBy = error ? `${id}-error` : hint ? `${id}-hint` : undefined;
  return (
    <fieldset class={`fieldset team-picker${error ? ' field--error' : ''}`} id={id} aria-describedby={describedBy} data-team-picker>
      <legend class="field-label">{label}</legend>
      {teams.length === 0 && <p class="field-hint">No teams yet.</p>}
      <div class={chips ? 'team-chips' : columns ? 'check-grid' : 'form-contents'}>
        {teams.map((t) => {
          const checked = value.includes(t.id);
          const reason = blockedReason?.(t);
          const labelId = [id, t.id, 'label'].join('-');
          const reasonId = reason ? [id, t.id, 'blocked'].join('-') : undefined;
          return (
            <label class={chips ? 'team-chip' : 'check'} key={t.id} title={chips ? reason : undefined}>
              <input
                type="checkbox"
                checked={checked}
                disabled={disabled || !!reason}
                aria-describedby={reasonId}
                aria-labelledby={labelId}
                aria-invalid={error ? true : undefined}
                onChange={(e) => onChange(e.currentTarget.checked ? [...value, t.id] : value.filter((x) => x !== t.id))}
                data-team-option={t.name}
              />
              <span>
                <span id={labelId}>{t.name}</span>
                {reason && !chips && <span class="muted small check-sub" id={reasonId}>{reason}</span>}
              </span>
            </label>
          );
        })}
      </div>
      {/* Chips are all one height, so what stands in the way of a team is said under them. */}
      {chips && teams.map((t) => {
        const reason = blockedReason?.(t);
        return reason && (
          <p class="field-hint" key={t.id}>
            {t.name}: <span id={[id, t.id, 'blocked'].join('-')}>{reason}</span>
          </p>
        );
      })}
      {hint && !error && (
        <p class="field-hint" id={`${id}-hint`}>
          {hint}
        </p>
      )}
      {error && (
        <p class="field-error" id={`${id}-error`}>
          {error}
        </p>
      )}
    </fieldset>
  );
}

/** Move focus to the picker's first enabled checkbox (for form error focus). */
export const focusTeamPicker = (id: string) => document.getElementById(id)?.querySelector<HTMLInputElement>('input[type="checkbox"]:not(:disabled)')?.focus();
