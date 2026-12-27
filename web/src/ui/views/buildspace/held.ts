/**
 * The register while something is being typed in an open project. "Load older" and a reload replace it, and
 * the new one may lack the project (archived, deleted or moved by a colleague), be of another cohort, or not
 * load at all. The panel would go away with the text, so the last register stays until the text is saved or left.
 */
import { useEffect, useRef, useState } from "preact/hooks";
import type { useApi } from "../../../lib/api/useApi";
import type { BuildspaceData } from "../../../lib/contracts";
import { hasUnsavedEdits } from "../../../lib/unsaved";

type State = ReturnType<typeof useApi<"buildspaceList">>;

export function useHeldRegister(state: State, projectId: string | null): { state: State; held: string } {
  const last = useRef<BuildspaceData | undefined>(undefined);
  const [, redraw] = useState(0);
  useEffect(() => {
    const on = () => redraw((n) => n + 1);
    addEventListener("cseed-unsaved", on);
    return () => removeEventListener("cseed-unsaved", on);
  }, []);
  const old = last.current;
  const has = (b?: BuildspaceData) => !!b?.projects.some((p) => p.id === projectId);
  const same = state.data && state.data.cohortId === old?.cohortId && has(state.data);
  if (old && has(old) && !same && hasUnsavedEdits()) {
    const why = state.data ? "This project is no longer in this list: someone archived, deleted or moved it." : state.error ? "The list could not be loaded again." : "";
    return { state: { ...state, status: "ready", data: old, error: undefined }, held: why && `${why} What you typed is still here: save it, or copy it before you leave.` };
  }
  last.current = state.data;
  return { state, held: "" };
}
