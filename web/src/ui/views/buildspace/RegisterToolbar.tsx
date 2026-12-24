import type { TargetedEvent } from "preact";
import { BUILDSPACE_STAGES, BUILDSPACE_TRACKS } from "../../../core/constants";
import type { BuildspaceData } from "../../../lib/contracts";
import { setParams } from "../../../lib/nav";
import { Toolbar, ToolbarSearch, ToolbarSelect } from "../../components/Toolbar";
import { directoryLayout, layoutsOf, type DirectoryTab } from "./tabs";
import { FILTERS, type RegisterFilters } from "./filters";

export function RegisterToolbar({ qs, b, tab, filters: { on }, fold, clear }: {
  qs: URLSearchParams;
  b: BuildspaceData;
  tab: DirectoryTab;
  filters: RegisterFilters;
  fold: { open: boolean; set: (open: boolean) => void };
  /** Set while something is filtered. */
  clear: (() => void) | undefined;
}) {
  const showArchived = qs.get("archived") === "1";
  const view = directoryLayout(qs),
    group = qs.get("group") || "track";
  /** A toolbar filter kept in the URL. */
  const filter = (key: (typeof FILTERS)[number]) => ({
    value: on(key),
    "data-filter-set": on(key) ? "" : undefined,
    onChange: (e: TargetedEvent<HTMLSelectElement>) => setParams({ [key]: e.currentTarget.value }),
  });
  return (
    <Toolbar
      filters={{
        id: "bs-filters",
        fold,
        on: FILTERS.filter(on).length + (showArchived ? 1 : 0),
        clear,
        controls: (
          <>
            <ToolbarSelect wide aria-label="Filter by track" {...filter("track")}>
              <option value="">All tracks</option>
              {BUILDSPACE_TRACKS.map((t) => (
                <option>{t}</option>
              ))}
            </ToolbarSelect>
            <ToolbarSelect aria-label="Filter by mentor" {...filter("mentor")}>
              <option value="">All mentors</option>
              {b.mentors.map((m) => (
                <option value={m.id}>{m.name}</option>
              ))}
            </ToolbarSelect>
            <ToolbarSelect aria-label="Filter by stage" {...filter("stage")}>
              <option value="">All stages</option>
              {BUILDSPACE_STAGES.map((s) => (
                <option>{s}</option>
              ))}
            </ToolbarSelect>
            <ToolbarSelect wide aria-label="Filter by attention" {...filter("flag")}>
              <option value="">Any attention</option>
              <option value="requests">Open requests / purchases</option>
              <option value="purchases">Open purchases</option>
              <option value="missed">Awaiting weekly check-in</option>
              <option value="absences">Absences this week</option>
              {tab !== "mentors" && <option value="unmentored">No mentor assigned</option>}
            </ToolbarSelect>
            <label class="tools-check">
              <input type="checkbox" data-show-archived checked={showArchived} onChange={(e) => setParams({ archived: e.currentTarget.checked ? "1" : null })} />
              <span>Show archived</span>
            </label>
          </>
        ),
      }}
      end={
        <div class="bs-tools-end">
          {view === "cards" && (
            <ToolbarSelect aria-label="Group by" value={group} onChange={(e) => setParams({ group: e.currentTarget.value })}>
              <option value="track">By track</option>
              <option value="mentor">By mentor</option>
              <option value="project">By project</option>
            </ToolbarSelect>
          )}
          <div class="segmented" role="group" aria-label="Layout">
            {layoutsOf(tab).map((v) => (
              <button type="button" class="segment" key={v} aria-pressed={view === v} onClick={() => setParams({ view: v })}>
                {v[0]!.toUpperCase() + v.slice(1)}
              </button>
            ))}
          </div>
        </div>
      }
    >
      <ToolbarSearch id="bs-search" label="Search Buildspace + Launchpad" placeholder="Builder, project or mentor" value={qs.get("q") || ""} onInput={(q) => setParams({ q }, { replace: true })} />
    </Toolbar>
  );
}
