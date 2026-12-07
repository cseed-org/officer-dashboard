import { useState } from 'preact/hooks';
import type { LookupsResponse } from '../../../lib/contracts';

type Host = LookupsResponse['hosts'][number];

/**
 * Host officers: checkboxes for the officers on the chosen host teams, or everyone when no
 * team is chosen or "Show all officers" is on. Officers already picked always show. The
 * lead is always a host, so their box stays checked.
 */
export function OfficerPicker({
  hosts,
  teamIds,
  value,
  lead,
  onChange,
  error,
}: {
  hosts: Host[];
  teamIds: string[];
  value: string[];
  lead: string;
  onChange: (ids: string[]) => void;
  error?: string;
}) {
  const [showAll, setShowAll] = useState(false);
  const filtered = teamIds.length > 0 && !showAll;
  const shown = hosts.filter((h) => !filtered || h.id === lead || value.includes(h.id) || h.teamIds.some((t) => teamIds.includes(t)));
  const id = 'ev-hosts';
  return (
    <fieldset class={`fieldset team-picker${error ? ' field--error' : ''}`} id={id} aria-describedby={`${id}-hint`} data-officer-picker>
      <legend class="field-label">Host officers</legend>
      <div class="check-grid">
        {shown.map((h) => {
          const isLead = h.id === lead;
          return (
            <label class="check" key={h.id}>
              <input
                type="checkbox"
                checked={isLead || value.includes(h.id)}
                disabled={isLead}
                onChange={(e) => onChange(e.currentTarget.checked ? [...value, h.id] : value.filter((x) => x !== h.id))}
                data-host-option={h.name}
              />
              <span>
                {h.name}
                {isLead && <span class="muted small"> · lead</span>}
              </span>
            </label>
          );
        })}
      </div>
      <p class="field-hint" id={`${id}-hint`}>
        {filtered ? 'Officers on the host teams. ' : 'Only the officers you pick are hosts. '}
        {teamIds.length > 0 && (
          <button type="button" class="linkish" aria-pressed={showAll} onClick={() => setShowAll(!showAll)} data-show-all-officers>
            {showAll ? 'Show host team officers' : 'Show all officers'}
          </button>
        )}
      </p>
      {error && (
        <p class="field-error" id={`${id}-error`}>
          {error}
        </p>
      )}
    </fieldset>
  );
}
