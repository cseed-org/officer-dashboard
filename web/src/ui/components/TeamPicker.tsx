import type { ComponentChildren } from 'preact';

/** A team as the picker lists it. `handlesDesign` teams carry design-desk powers. */
export interface TeamOption {
  id: string;
  name: string;
  handlesDesign?: boolean;
}

/** "Build, Events", or the fallback when there are none. */
export const teamNames = (teams: { name: string }[] | null | undefined, none = ''): string => (teams && teams.length ? teams.map((t) => t.name).join(', ') : none);

/** Whether two id lists hold the same teams, in any order. */
export const sameTeamIds = (a: string[], b: string[]): boolean => a.length === b.length && a.every((id) => b.includes(id));

/**
 * Choose one or more teams: a fieldset of checkboxes, so keyboard and screen-reader behavior
 * is the browser's. All teams are equal; there is no primary. With `blockDesign`, teams that
 * handle design requests are shown but can't be ticked (someone picking their own teams
 * without leadership), unless already chosen.
 */
export function TeamPicker({
  id,
  label = 'Teams',
  teams,
  value,
  onChange,
  error,
  hint,
  disabled,
  blockDesign,
}: {
  id: string;
  label?: ComponentChildren;
  teams: TeamOption[];
  value: string[];
  onChange: (ids: string[]) => void;
  error?: string;
  hint?: ComponentChildren;
  disabled?: boolean;
  blockDesign?: boolean;
}) {
  const describedBy = error ? `${id}-error` : hint ? `${id}-hint` : undefined;
  return (
    <fieldset class={`fieldset team-picker${error ? ' field--error' : ''}`} id={id} aria-describedby={describedBy} data-team-picker>
      <legend class="field-label">{label}</legend>
      {teams.length === 0 && <p class="field-hint">No teams yet.</p>}
      {teams.map((t) => {
        const checked = value.includes(t.id);
        const blocked = !!blockDesign && !!t.handlesDesign && !checked;
        return (
          <label class="check" key={t.id}>
            <input
              type="checkbox"
              checked={checked}
              disabled={disabled || blocked}
              aria-invalid={error ? true : undefined}
              onChange={(e) => onChange(e.currentTarget.checked ? [...value, t.id] : value.filter((x) => x !== t.id))}
              data-team-option={t.name}
            />
            <span>
              {t.name}
              {blocked && <span class="muted small check-sub">Handles design requests: an owner adds you, or someone with Edit officers who holds this team’s permissions.</span>}
            </span>
          </label>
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
