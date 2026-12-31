import type { ContactType } from "../../../lib/contracts";
import type { useApi } from "../../../lib/api/useApi";
import { Icon } from "../../components/Icon";
import { ErrorState } from "../../components/states";
import { typesOf } from "./types";

/** A contact's types: checkboxes drawn as chips, and a way to make a type that is missing. */
export function TypePicker({ id, list, types, value, onChange, onCreate }: {
  id: string;
  list: ReturnType<typeof useApi<"contactTypesList">>;
  /** The types as last read: they stay while the list is read again. */
  types: ContactType[] | undefined;
  value: string[];
  onChange: (ids: string[]) => void;
  onCreate: () => void;
}) {
  return (
    <fieldset class="fieldset" id={id} data-type-picker>
      <legend class="field-label">Type</legend>
      {types ? (
        <div class="team-chips">
          {types.map((t) => (
            <label class="team-chip contact-type-option" key={t.id} data-hue={t.hue}>
              <input type="checkbox" checked={value.includes(t.id)}
                onChange={(e) => onChange(typesOf(e.currentTarget.checked ? [...value, t.id] : value.filter((v) => v !== t.id), types).map((v) => v.id))}
              />
              <span class="cat-dot" aria-hidden="true" />
              <span>{t.name}</span>
            </label>
          ))}
          <button type="button" class="btn btn--text contact-type-create" onClick={onCreate}><Icon name="plus" size={14} /><span>Create type</span></button>
        </div>
      ) : list.status === "error" ? <ErrorState error={list.error} onRetry={list.reload} /> : <p class="field-hint">Loading types…</p>}
    </fieldset>
  );
}
