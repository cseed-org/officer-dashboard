import { can } from "../../../lib/session";
import { api } from "../../../lib/api/client";
import { LoadHistory, mergeActivity } from "../../components/LoadHistory";
import { useEffect, useState } from "preact/hooks";
import type { BuildspaceData, CurrentUser } from "../../../lib/contracts";
import { useApi } from "../../../lib/api/useApi";
import { setParams, useSearch } from "../../../lib/nav";
import { Async, Empty, Notice } from "../../components/states";
import { PageActions, Tabs } from "../../components/kit";
import { ScheduleMenu } from "./Schedule";
import { useHeldRegister } from "./held";
import { pushEntry } from "./history";
import { CohortBar } from "./Cohorts";
import { CohortSummary } from "./Summary";
import { DIRECTORY_TABS, directoryTab, type DirectoryTab } from "./tabs";
import type { InviteLinks } from "./Invites";
import { ProgramsPanel } from "./Programs";
import { Register } from "./Register";
import "./buildspace.css";
import "./cohorts.css";

function DirectoryTabs({ active, b }: { active: DirectoryTab; b: BuildspaceData | null }) {
  const count = (t: DirectoryTab) =>
    !b || b.cohortId === null || t === "programs"
      ? undefined
      : t === "invites"
        ? b.accounts.length
        : t === "people"
          ? b.people.filter((p) => p.archivedAt === null).length
          : t === "projects"
            ? b.projects.filter((p) => p.archivedAt === null).length
            : b.mentors.length;
  return (
    <Tabs
      label="Buildspace + Launchpad directory"
      idPrefix="bs"
      active={active}
      onChange={(t) => setParams({ tab: t, program: null, pnew: null })}
      tabs={DIRECTORY_TABS.map((t) => ({ key: t, label: t[0]!.toUpperCase() + t.slice(1), count: count(t) }))}
    />
  );
}

export default function BuildspaceView({ me }: { me: CurrentUser }) {
  const params = useSearch();
  // Programs (weekly sessions, any track) aren't cohort data: that tab never waits for the
  // register or needs a cohort, and shows none of the cohort controls.
  const tab = directoryTab(params);
  const onPrograms = tab === "programs";
  // The register is one cohort at a time (default: the newest active one); archived projects and
  // builders load only when asked for (docs/launchpad-cohorts.md).
  const query = {
    cohort: params.get("cohort") || undefined,
    archived: params.get("archived") === "1" ? ("1" as const) : undefined,
  };
  const { state, held } = useHeldRegister(useApi("buildspaceList", { query }), params.get("project"));
  // Kept here because "Show archived" reloads the list, and the toolbar with it.
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [notice, setNotice] = useState("");
  const [links, setLinks] = useState<InviteLinks>({});
  const [autoAssign, setAutoAssign] = useState(false);
  // Another cohort is another list of mentors: the dialog never carries over.
  useEffect(() => setAutoAssign(false), [query.cohort]);
  const canManageLaunchpad = can(me, 'manage_launchpad');
  const data = state.status === "ready" ? state.data : null;
  const cohort = data?.cohorts.find((c) => c.id === data.cohortId) ?? null;
  const readOnly = cohort?.status === "archived";
  const canAdd = !!data && !!data.cohortId && !readOnly;
  const loadOlder = async (signal: AbortSignal) => {
    if (state.status !== "ready" || !state.data.activityNextCursor) return;
    const previous = state.data;
    const more = await api("buildspaceList", {query: {...query, activityCursor: previous.activityNextCursor!}, signal});
    state.set({...more, activity: mergeActivity(previous.activity, more.activity)});
  };
  // The actions need no register data, so they paint as soon as sign-in resolves instead of
  // waiting for /api/buildspace-launchpad.
  return (
    <div class="tidy tidy-people buildspace">
      {!onPrograms && <PageActions>
        <ScheduleMenu
          schedule={state.status === "ready" ? state.data.schedule : null}
          canEdit={can(me, 'organization_settings')}
          saved={() => {
            state.reload();
            setNotice("Check-in schedule saved.");
          }}
        />
        {canManageLaunchpad && (tab === "projects" || tab === "mentors") && (
          <button type="button" class="btn" data-auto-assign-open disabled={!canAdd} onClick={() => setAutoAssign(true)}>
            Auto-assign mentors
          </button>
        )}
        <button class="btn" disabled={!canAdd} onClick={() => pushEntry({ new: "person" })}>
          Add builder
        </button>
        <button
          class={tab === "invites" && canManageLaunchpad && canAdd ? "btn" : "btn btn--primary"}
          disabled={!canAdd}
          onClick={() => pushEntry({ new: "project" })}
        >
          New project
        </button>
      </PageActions>}
      {!onPrograms && <div class="bs-intro">
        {data && (
          <CohortBar
            cohorts={data.cohorts}
            cohortId={data.cohortId}
            canManage={canManageLaunchpad}
            changed={(message, select) => {
              setNotice(message);
              if (select !== undefined && select !== (params.get("cohort") || null)) setParams({ cohort: select, person: null, project: null });
              else state.reload();
            }}
          />
        )}
      </div>}
      {!onPrograms && (!data || data.cohortId !== null) && <CohortSummary b={data} />}
      {!onPrograms && readOnly && (
        <Notice tone="attention">
          {cohort?.name ?? "This cohort"} is archived, so it is read-only. Builders can still sign in and read their portal.
        </Notice>
      )}
      {!onPrograms && notice && <Notice tone="positive">{notice}</Notice>}
      {/* One tab strip for every tab, above both branches: it stays mounted, so arrow-key focus
          survives moving onto or off Programs, which renders without the cohort register. */}
      <DirectoryTabs active={tab} b={data} />
      {onPrograms ? (
        <div id="bs-panel" role="tabpanel" aria-labelledby="bs-tab-programs" class="tab-panel">
          <ProgramsPanel me={me} />
        </div>
      ) : <Async state={state}>
        {(b) => (
          b.cohortId === null ? (
            <Empty title="No cohort yet">
              {canManageLaunchpad
                ? "Create the first cohort with New cohort above, then invite builders to it."
                : "Creating a cohort requires Manage Launchpad."}
            </Empty>
          ) : (
            <Register
              filtersFold={{ open: filtersOpen, set: setFiltersOpen }}
              key={b.cohortId}
              b={b}
              held={held}
              reload={state.reload}
              loadOlder={loadOlder}
              setNotice={setNotice}
              autoAssign={autoAssign}
              setAutoAssign={setAutoAssign}
              canManageLaunchpad={canManageLaunchpad}
              readOnly={b.cohorts.find((c) => c.id === b.cohortId)?.status === "archived"}
              links={links}
              addLinks={(l) => setLinks((old) => ({ ...old, ...l }))}
            />
          )
        )}
      </Async>}
      {!onPrograms && state.status === "ready" && state.data.activityNextCursor && <LoadHistory key={`${state.data.cohortId}|${state.data.activityNextCursor}`} load={loadOlder} />}
    </div>
  );
}
