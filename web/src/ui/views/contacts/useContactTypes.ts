import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { api } from "../../../lib/api/client";
import { useApi, useLastData } from "../../../lib/api/useApi";

/**
 * The contact types, read again when a contact has one that this page doesn't know: another officer
 * may have made it since. `held` is every type id on the page. `gone` are the ids of those that a
 * later list no longer had, so they were deleted; an id that is only unknown is not among them.
 */
export function useContactTypes(held: string[]) {
  const list = useApi("contactTypesList");
  const types = useLastData(list)?.items;
  const [gone, setGone] = useState<string[]>([]);
  const heldNow = useRef(held);
  heldNow.current = held;
  const { set } = list;
  const refresh = useCallback(async () => {
    // Known before the list was asked for, so one that is missing from the answer was deleted.
    const asked = heldNow.current;
    try {
      const fresh = await api("contactTypesList");
      set(fresh);
      const lost = asked.filter((id) => !fresh.items.some((t) => t.id === id));
      if (lost.length) setGone((ids) => [...new Set([...ids, ...lost])]);
    } catch {
      /* the last list stays, and unknown ids are kept */
    }
  }, [set]);
  const unknown = types ? [...new Set(held)].filter((id) => !gone.includes(id) && !types.some((t) => t.id === id)).sort().join() : "";
  useEffect(() => {
    if (unknown) void refresh();
  }, [unknown, refresh]);
  return { list, types, gone, refresh };
}

/** What the officer added to and took off `before`, done to the types the contact has `now`: a tag from someone else stays. */
export const mergeTypes = (now: string[], before: string[], wanted: string[]) => [
  ...now.filter((id) => !before.includes(id) || wanted.includes(id)),
  ...wanted.filter((id) => !before.includes(id) && !now.includes(id)),
];
