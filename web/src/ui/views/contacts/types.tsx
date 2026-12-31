import type { ContactType } from "../../../lib/contracts";
import { PeopleChip } from "../../components/PeopleTable";

/** The built-in types keep the tab addresses they had before officers could add their own. */
const BUILTIN_TAB: Record<string, string> = { speaker: "speakers", mentor: "mentors", club_support: "support" };
export const typeTab = (id: string) => BUILTIN_TAB[id] ?? id;
/** The type a `?tab=` names, by its tab or its id. A deleted one is none. */
export const typeOfTab = (types: ContactType[], tab: string | null) => types.find((t) => typeTab(t.id) === tab || t.id === tab);

/** The types with these ids, in the order of the types. */
export const typesOf = (ids: string[], types: ContactType[]) => types.filter((t) => ids.includes(t.id));

/** A contact's types as chips. With `max`, the rest are a number. */
export function TypeChips({ ids, types, max = Infinity }: { ids: string[]; types: ContactType[]; max?: number }) {
  const all = typesOf(ids, types);
  const rest = all.slice(max);
  return (
    <span class="people-chips">
      {all.slice(0, max).map((t) => <PeopleChip key={t.id} hue={t.hue}><span>{t.name}</span></PeopleChip>)}
      {!!rest.length && (
        <span class="muted small">
          <span aria-hidden="true">+{rest.length}</span>
          <span class="visually-hidden">{rest.map((t) => t.name).join(", ")}</span>
        </span>
      )}
    </span>
  );
}
