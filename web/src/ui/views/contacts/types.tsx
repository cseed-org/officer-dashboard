import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { ContactType } from "../../../lib/contracts";
import { PeopleChip } from "../../components/PeopleTable";

/** The built-in types keep the tab addresses they had before officers could add their own. */
const BUILTIN_TAB: Record<string, string> = { speaker: "speakers", mentor: "mentors", club_support: "support" };
export const typeTab = (id: string) => BUILTIN_TAB[id] ?? id;
/** The type a `?tab=` names, by its tab or its id. A deleted one is none. */
export const typeOfTab = (types: ContactType[], tab: string | null) => types.find((t) => typeTab(t.id) === tab || t.id === tab);

/** The types with these ids, in the order of the types. */
export const typesOf = (ids: string[], types: ContactType[]) => types.filter((t) => ids.includes(t.id));

/** A contact's types as chips. */
export const TypeChips = ({ ids, types }: { ids: string[]; types: ContactType[] }) => (
  <span class="people-chips">
    {typesOf(ids, types).map((t) => <PeopleChip key={t.id} hue={t.hue}><span>{t.name}</span></PeopleChip>)}
  </span>
);

const GAP = 6;
/** Room for "+N". */
const restWidth = (n: number) => (n ? GAP + 9 + 8 * String(n).length : 0);
/** How many chips fit whole beside the number of the rest. The first always shows, cut short when it is too long alone. */
function chipsThatFit(widths: number[], room: number): number {
  for (let n = widths.length; n > 1; n--) {
    const used = widths.slice(0, n).reduce((sum, w) => sum + w, 0) + GAP * (n - 1) + restWidth(widths.length - n);
    if (used <= room) return n;
  }
  return Math.min(1, widths.length);
}

/** The chips on one line of a table cell: those that fit, and the number of the others. */
export function TypeChipsLine({ ids, types }: { ids: string[]; types: ContactType[] }) {
  const all = typesOf(ids, types);
  const line = useRef<HTMLSpanElement>(null);
  const [fit, setFit] = useState(all.length);
  const names = all.map((t) => t.name).join();
  useLayoutEffect(() => {
    const el = line.current;
    if (!el) return;
    const place = () => {
      if (!el.clientWidth) return; // the column is hidden at this width
      const widths = [...el.querySelectorAll<HTMLElement>(".people-chip")].map((chip) => {
        const name = chip.lastElementChild!;
        return chip.getBoundingClientRect().width + name.scrollWidth - name.clientWidth; // whole, also while cut short
      });
      setFit(chipsThatFit(widths, el.clientWidth));
    };
    place();
    const size = new ResizeObserver(place);
    size.observe(el);
    return () => size.disconnect();
  }, [names]);
  const rest = all.slice(fit);
  return (
    <span class="contact-type-line" ref={line}>
      {all.map((t, i) => <PeopleChip key={t.id} hue={t.hue} data={i >= fit ? { "data-over": "" } : undefined}><span>{t.name}</span></PeopleChip>)}
      {!!rest.length && (
        <span class="muted small" data-type-rest>
          <span aria-hidden="true">+{rest.length}</span>
          <span class="visually-hidden">{rest.map((t) => t.name).join(", ")}</span>
        </span>
      )}
    </span>
  );
}
