import { usePersonParam } from "../../components/PersonDrawer";
import { useEffect, useRef, useState } from "preact/hooks";
import type { BuildspaceData, BuildspaceProject } from "../../../lib/contracts";
import { fmtShort } from "../../../lib/format";
import { setParams, useSearch } from "../../../lib/nav";
import { Notice } from "../../components/states";
import { DataTable } from "../../components/kit";
import { useAsk } from "../../components/ask";
import { useCrossfade, useFlip } from "../../components/motion";
import { ProjectCard } from "./Cards";
import { closeAll, pushEntry } from "./history";
import { StageBoard } from "./Board";
import { Nothing } from "./Nothing";
import { directoryLayout, directoryTab, type DirectoryTab } from "./tabs";
import { InvitesPanel, type InviteLinks } from "./Invites";
import { AutoAssignDialog, MentorDrawer, MentorRoster } from "./Mentors";
import { lifecycleBasis } from "./lifecycle";
import { registerFilters } from "./filters";
import { registerColumns } from "./columns";
import { RegisterToolbar } from "./RegisterToolbar";
import { CardGroups } from "./CardGroups";
import { BuilderDrawer, RecordDrawer } from "./Drawers";

/** One cohort's people, projects, mentors or invites, and what opens over them. */
export function Register({
  b,
  held,
  reload,
  loadOlder,
  setNotice,
  autoAssign,
  setAutoAssign,
  canManageLaunchpad,
  readOnly,
  links,
  addLinks,
  filtersFold,
}: {
  b: BuildspaceData;
  /** Why an open project shows an older register (held.ts). */
  held: string;
  reload: () => void;
  loadOlder: (signal: AbortSignal) => Promise<void>;
  setNotice: (s: string) => void;
  autoAssign: boolean;
  setAutoAssign: (open: boolean) => void;
  canManageLaunchpad: boolean;
  readOnly: boolean;
  links: InviteLinks;
  addLinks: (l: InviteLinks) => void;
  filtersFold: { open: boolean; set: (open: boolean) => void };
}) {
  const qs = useSearch();
  const personDrawer = usePersonParam();
  const [lifecycleError, setLifecycleError] = useState("");
  const showArchived = qs.get("archived") === "1";
  const detailPerson = b.people.find((p) => p.id === qs.get("person"));
  const detailProject = b.projects.find((p) => p.id === qs.get("project"));
  const ask = useAsk([canManageLaunchpad, readOnly, lifecycleBasis(detailPerson, detailProject)]);
  const lifecycleOpts = {
    ask,
    canManageLaunchpad,
    readOnly,
    done: (message: string, closed?: boolean) => {
      setLifecycleError("");
      reload();
      setNotice(message);
      if (closed) closeAll();
    },
    fail: (message: string) => setLifecycleError(message),
  };
  // Programs never reaches here: BuildspaceView renders that tab without the register.
  const tab = directoryTab(qs) as Exclude<DirectoryTab, "programs">;
  const view = directoryLayout(qs),
    group = qs.get("group") || "track";
  // Whole-view swaps (tab, layout, grouping) crossfade; changes within a view use FLIP.
  const viewKey = `${tab}|${view}|${view === "cards" ? group : ""}`;
  const viewRef = useRef<HTMLDivElement>(null),
    outRef = useRef<HTMLDivElement>(null);
  useCrossfade(viewRef, outRef, viewKey);
  useFlip(viewRef, viewKey);
  const filters = registerFilters(qs, b);
  const { projects, people, mentors, filtered } = filters;
  useEffect(() => setLifecycleError(""), [detailPerson?.id, detailProject?.id]);
  // Closing steps back over the entries this page pushed (or drops a deep link in place), so
  // Back never reopens a closed form and leaves no dead entry.
  const saved = () => {
    reload();
    closeAll();
    setNotice("Saved to Buildspace + Launchpad.");
  };
  const form = qs.get("new") || qs.get("edit");
  const reset = () =>
    setParams({ q: null, track: null, mentor: null, stage: null, flag: null, archived: null });
  const count =
    tab === "people"
      ? people.length
      : tab === "projects"
        ? projects.length
        : mentors.length;
  const { peopleColumns, projectColumns, projectLine, rowData } = registerColumns(b, personDrawer.open);
  const card = (p: BuildspaceProject, scope = "") => (
    <ProjectCard readOnly={readOnly} key={p.id} p={p} b={b} scope={scope} onPerson={personDrawer.open} />
  );
  return (
    <div class="tidy-list">
      {lifecycleError && <Notice tone="negative">{lifecycleError}</Notice>}
      {tab === "invites" ? (
        <div id="bs-panel" role="tabpanel" aria-labelledby="bs-tab-invites" class="tab-panel">
          <InvitesPanel b={b} canManageLaunchpad={canManageLaunchpad} readOnly={readOnly} links={links} addLinks={addLinks} reload={reload} setNotice={setNotice} />
        </div>
      ) : (<>
      <RegisterToolbar qs={qs} b={b} tab={tab} filters={filters} fold={filtersFold} clear={filtered || showArchived ? reset : undefined} />
      <div
        class="bs-view"
        id="bs-panel"
        role="tabpanel"
        aria-labelledby={`bs-tab-${tab}`}
      >
        <div ref={viewRef} class="bs-view-in">
          {!count ? (
            <Nothing tab={tab} clear={filtered ? reset : undefined} archivedToo={showArchived} canAdd={!readOnly} canInvite={canManageLaunchpad && !readOnly} hasProjects={b.projects.some((p) => p.archivedAt === null)} />
          ) : view === "board" ? (
            <StageBoard projects={projects} card={card} />
          ) : view === "cards" ? (
            <CardGroups b={b} tab={tab} group={group} shown={filters} readOnly={readOnly} card={card} onPerson={personDrawer.open} />
          ) : tab === "mentors" ? (
            <MentorRoster b={b} mentors={mentors} canManageLaunchpad={canManageLaunchpad} readOnly={readOnly} reload={reload} setNotice={setNotice} />
          ) : tab === "people" ? (
            <DataTable compact="people" caption="Builders" rows={people} columns={peopleColumns} rowKey={(p) => p.id} rowData={rowData} onOpen={(p) => personDrawer.open(p.id)} />
          ) : (
            <DataTable compact caption="Projects" rows={projects} columns={projectColumns} rowKey={(p) => p.id} rowData={rowData} phoneLine={projectLine} onOpen={(p) => pushEntry({ project: p.id })} />
          )}
        </div>
        <div ref={outRef} class="bs-view-out" />
      </div>
      <p class="list-foot">
        <span role="status">
          {count} {tab} · Week {fmtShort(b.weekStart)} – {fmtShort(b.weekDue)}
        </span>
      </p>
      </>)}
      <AutoAssignDialog
        b={b}
        open={autoAssign}
        onClose={() => setAutoAssign(false)}
        applied={(message) => {
          reload();
          setNotice(message);
        }}
      />
      <MentorDrawer
        b={b}
        id={qs.get("contact") || ""}
        open={!!qs.get("contact") && !qs.get("person") && !qs.get("project") && !form}
        canManageLaunchpad={canManageLaunchpad}
        readOnly={readOnly}
        reload={reload}
        setNotice={setNotice}
      />
      <BuilderDrawer qs={qs} b={b} person={detailPerson} drawer={personDrawer} lifecycle={{ opts: lifecycleOpts, error: lifecycleError }} reload={reload} loadOlder={loadOlder} />
      <RecordDrawer qs={qs} b={b} person={detailPerson} project={detailProject} saved={saved} onPerson={personDrawer.open} lifecycle={{ opts: lifecycleOpts, error: lifecycleError || held }} reload={reload} loadOlder={loadOlder} />
    </div>
  );
}
