import { PersonDrawer, usePersonParam } from "../components/PersonDrawer";
import { can } from "../../lib/session";
import { api } from "../../lib/api/client";
import { LoadHistory, mergeActivity } from "../components/LoadHistory";
import type { ComponentChildren, TargetedEvent } from "preact";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { BUILDSPACE_STAGES, BUILDSPACE_TRACKS } from "../../core/constants";
import type { BuildspaceData, BuildspaceProject } from "../../lib/contracts";
import { useApi } from "../../lib/api/useApi";
import { fmtDate, fmtShort } from "../../lib/format";
import { currentParams, setParams, useSearch } from "../../lib/nav";
import { Async, Empty, Notice } from "../components/states";
import { Badge, DataTable, PageActions, Tabs, type Column } from "../components/kit";
import { plural } from "../../lib/format";
import { StatRow } from "../components/StatRow";
import { Icon } from "../components/Icon";
import { Drawer, DrawerBody } from "../components/Drawer";
import { Toolbar, ToolbarSearch, ToolbarSelect } from "../components/Toolbar";
import { useCrossfade, useFlip } from "../components/motion";
import type { CurrentUser } from "../../lib/contracts";
import { ScheduleMenu } from "./buildspace/Schedule";
import { BuildspaceDetail } from "./buildspace/Detail";
import { ProjectForm, PersonForm } from "./buildspace/Forms";
import { CardGroup, MentorCard, NameLinks, PersonCard, ProjectCard, TRACK_HUE, STAGE_HUE, checkIn } from "./buildspace/Cards";
import { closeAll, leaveEntry, pushEntry } from "./buildspace/history";
import { CohortBar } from "./buildspace/Cohorts";
import { InvitesPanel, type InviteLinks } from "./buildspace/Invites";
import { AutoAssignDialog, MentorDrawer, MentorRoster } from "./buildspace/Mentors";
import { ProgramsPanel } from "./buildspace/Programs";
import { lifecycleActions } from "./buildspace/lifecycle";
import { ACCOUNT_HUE, accountLabel } from "./buildspace/launchpad";
import { PeopleChip, PersonCell } from "../components/PeopleTable";
import {
  absenceThisWeek,
  missed,
  openActivity,
  projectActivities,
  projectById,
  projectMentors,
  projectPeople,
  projectSearchText,
  trackShort,
} from "./buildspace/model";

/** The directory tabs. Programs aren't cohort data, so that tab has no count. */
const DIRECTORY_TABS = ["people", "projects", "mentors", "programs", "invites"] as const;
type DirectoryTab = (typeof DIRECTORY_TABS)[number];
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

/** The list's filters, each one a URL parameter (the summary tiles set `flag`). */
const FILTERS = ["track", "mentor", "stage", "flag"] as const;

/** Projects by stage. The lanes reach the bottom of the window, however few cards they hold. */
function StageBoard({ projects, card }: { projects: BuildspaceProject[]; card: (p: BuildspaceProject) => ComponentChildren }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const place = () => el.style.setProperty("--bs-board-top", `${Math.round(el.getBoundingClientRect().top + scrollY)}px`);
    place();
    // What is above the board can change height (a notice, a toolbar that wraps).
    const ro = new ResizeObserver(place);
    ro.observe(document.body);
    addEventListener("resize", place);
    return () => {
      ro.disconnect();
      removeEventListener("resize", place);
    };
  }, []);
  return (
    <div class="bs-board" ref={ref}>
      {BUILDSPACE_STAGES.map((s) => {
        const here = projects.filter((p) => p.stage === s);
        return (
          <section class="bs-lane motion-list" key={s}>
            <h3>
              {s}
              <span>{here.length}</span>
            </h3>
            {here.map((p) => card(p))}
            {!here.length && <p class="bs-muted">Nothing here yet.</p>}
          </section>
        );
      })}
    </div>
  );
}

/** The directory tab in the URL (People when absent or unknown). */
function directoryTab(qs: URLSearchParams): DirectoryTab {
  const t = qs.get("tab");
  return (DIRECTORY_TABS as readonly string[]).includes(t ?? "") ? (t as DirectoryTab) : "people";
}

/** The cohort summary tiles; loading tiles hold their place until the register arrives. */
function CohortSummary({ b }: { b: BuildspaceData | null }) {
  const qs = useSearch();
  const flag = qs.get("flag") || "";
  // Summary counts depend only on the register, not search, selection or an open drawer.
  const sums = useMemo(() => {
    if (!b) return null;
    const live = b.people.filter((p) => p.archivedAt === null);
    const liveProjects = b.projects.filter((p) => p.archivedAt === null);
    const awaiting = live.filter((p) => missed(p, b)).length;
    // Tile figures count builder rows, the same rows the tile's filter shows on the People tab.
    const openRequestBuilders = live.filter((x) => projectActivities(x.projectId, b, x.id).some(openActivity)).length;
    const unmentored = live.filter((x) => !projectById(x.projectId, b)!.mentorIds.length).length;
    return { live, liveProjects, awaiting, openRequestBuilders, unmentored };
  }, [b]);
  const flagHref = (f: string) => {
    const u = new URLSearchParams(qs);
    if (flag === f) u.delete("flag");
    else u.set("flag", f);
    const q = u.toString();
    return `/buildspace-launchpad${q ? `?${q}` : ""}`;
  };
  const loading = !sums;
  return (
    <StatRow
      label="Buildspace + Launchpad summary"
      tiles={[
        { label: "Builders", icon: "users", hue: "violet", value: sums?.live.length ?? 0, sub: plural(sums?.liveProjects.length ?? 0, "project"), loading },
        { label: "Awaiting this week", icon: "clock", hue: "amber", value: sums?.awaiting ?? 0, sub: "no check-in yet", alert: (sums?.awaiting ?? 0) > 0, href: flagHref("missed"), pressed: flag === "missed", loading },
        { label: "Open requests", icon: "inbox", hue: "teal", value: sums?.openRequestBuilders ?? 0, sub: "builders with a request", href: flagHref("requests"), pressed: flag === "requests", loading },
        { label: "Unmentored", icon: "flag", hue: "coral", value: sums?.unmentored ?? 0, sub: "builders without a mentor", alert: (sums?.unmentored ?? 0) > 0, href: flagHref("unmentored"), pressed: flag === "unmentored", loading },
      ]}
    />
  );
}

export default function BuildspaceView({ me }: { me: CurrentUser }) {
  const params = useSearch();
  // Programs (weekly sessions, any track) aren't cohort data: that tab never waits for the
  // register or needs a cohort, and shows none of the cohort controls (review F-3).
  const tab = directoryTab(params);
  const onPrograms = tab === "programs";
  // The register is one cohort at a time (default: the newest active one); archived projects and
  // builders load only when asked for (docs/launchpad-cohorts.md).
  const query = {
    cohort: params.get("cohort") || undefined,
    archived: params.get("archived") === "1" ? ("1" as const) : undefined,
  };
  const state = useApi("buildspaceList", { query });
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
  // waiting for /api/buildspace.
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
          class="btn btn--primary"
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
            <BuildspaceContent
              filtersFold={{ open: filtersOpen, set: setFiltersOpen }}
              key={b.cohortId}
              b={b}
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
function BuildspaceContent({
  b,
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
  const lifecycleNotice = lifecycleError && <Notice tone="negative">{lifecycleError}</Notice>;
  useEffect(() => setLifecycleError(""), [qs.get("person"), qs.get("project")]);
  const showArchived = qs.get("archived") === "1";
  const lifecycleOpts = {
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
  const view = qs.get("view") || "table",
    group = qs.get("group") || "track";
  // Whole-view swaps (tab, layout, grouping) crossfade; changes within a view use FLIP.
  const viewKey = `${tab}|${view}|${view === "cards" ? group : ""}`;
  const viewRef = useRef<HTMLDivElement>(null),
    outRef = useRef<HTMLDivElement>(null);
  useCrossfade(viewRef, outRef, viewKey);
  useFlip(viewRef, viewKey);
  const pastDue = b.schedule.pastDue;
  const weekBadge = (p: BuildspaceData["people"][number]) => (
    <Badge tone={missed(p, b) ? "attention" : "positive"}>
      {missed(p, b)
        ? pastDue
          ? "Past due"
          : "Awaiting check-in"
        : "Checked in"}
    </Badge>
  );
  const project = (id: string) => projectById(id, b)!;
  const search = (qs.get("q") || "").toLowerCase();
  const flag = qs.get("flag") || "";
  const matches = (p: BuildspaceProject, personId?: string) => {
    // Cheap URL filters reject most rows before names or activity are touched.
    if (qs.get("track") && p.track !== qs.get("track")) return false;
    if (qs.get("mentor") && !p.mentorIds.includes(qs.get("mentor")!)) return false;
    if (qs.get("stage") && p.stage !== qs.get("stage")) return false;
    const people = projectPeople(p, b);
    if (search && !projectSearchText(p, b, personId).includes(search)) return false;
    if (!flag) return true;
    if (flag === "unmentored") return p.mentorIds.length === 0;
    if (flag === "missed") return people.some((x) => (!personId || x.id === personId) && missed(x, b));
    const activities = projectActivities(p.id, b, personId);
    if (flag === "requests") return activities.some(openActivity);
    if (flag === "purchases") return activities.some((a) => a.kind === "purchase" && openActivity(a));
    return flag === "absences" && activities.some((a) => a.kind === "absence" && a.date >= b.weekStart && a.date <= b.today);
  };
  const projects = b.projects.filter((p) => matches(p));
  const people = b.people.filter((p) => matches(project(p.projectId), p.id));
  const mentors = b.mentors.filter((m) => {
    const assigned = b.projects.filter((p) => p.mentorIds.includes(m.id));
    if (qs.get("mentor") && qs.get("mentor") !== m.id) return false;
    if (!assigned.length)
      return (
        !qs.get("track") &&
        !qs.get("stage") &&
        !flag &&
        (!search ||
          [m.name, m.org, ...m.topics].join(" ").toLowerCase().includes(search))
      );
    return assigned.some((p) => matches(p));
  });
  const detailPerson = b.people.find((p) => p.id === qs.get("person"));
  const detailProject = b.projects.find((p) => p.id === qs.get("project"));
  // Closing steps back over the entries this page pushed (or drops a deep link in place), so
  // Back never reopens a closed form and leaves no dead entry (R-4, review F-2).
  const close = closeAll;
  const saved = () => {
    reload();
    close();
    setNotice("Saved to Buildspace + Launchpad.");
  };
  const edit = qs.get("edit");
  const editingPerson = edit === "person" ? detailPerson : undefined;
  const editingProject = edit === "project" ? detailProject : undefined;
  const form = qs.get("new") || edit;
  const reset = () =>
    setParams({ q: null, track: null, mentor: null, stage: null, flag: null, archived: null });
  /** A toolbar filter kept in the URL. */
  const filter = (key: (typeof FILTERS)[number]) => ({
    value: qs.get(key) || "",
    "data-filter-set": qs.get(key) ? "" : undefined,
    onChange: (e: TargetedEvent<HTMLSelectElement>) => setParams({ [key]: e.currentTarget.value }),
  });
  const count =
    tab === "people"
      ? people.length
      : tab === "projects"
        ? projects.length
        : mentors.length;
  const stageBadge = (p: BuildspaceProject) => (
    <Badge
      tone={
        p.stage === "At risk"
          ? "attention"
          : p.stage === "Shipped"
            ? "positive"
            : "neutral"
      }
    >
      {p.stage}
    </Badge>
  );
  const mentorNames = (p: BuildspaceProject) =>
    projectMentors(p, b)
      .map((m) => m.name)
      .join(", ") || "No mentor assigned";
  const activityCounts = (projectId: string, personId: string) => {
    const activity = projectActivities(projectId, b, personId);
    const counts = [
      {
        icon: "message",
        label: "open requests",
        singular: "open request",
        count: activity.filter((a) => a.kind === "request" && openActivity(a))
          .length,
      },
      {
        icon: "wallet",
        label: "open purchases",
        singular: "open purchase",
        count: activity.filter((a) => a.kind === "purchase" && openActivity(a))
          .length,
      },
      {
        icon: "calendar",
        label: "absences this week",
        singular: "absence this week",
        count: activity.filter(
          (a) =>
            a.kind === "absence" && a.date >= b.weekStart && a.date <= b.today,
        ).length,
      },
    ];
    return (
      <span class="bs-activity-counts">
        {counts.map((c) => (
          <span
            class={c.count ? "has-activity" : ""}
            title={`${c.count} ${c.count === 1 ? c.singular : c.label}`}
          >
            <Icon name={c.icon} size={14} />
            <span aria-hidden="true">{c.count}</span>
            <span class="visually-hidden">
              {c.count} {c.count === 1 ? c.singular : c.label}
            </span>
          </span>
        ))}
      </span>
    );
  };
  const track = (p: BuildspaceProject) => (
    <span class="bs-track" data-track={p.track}>
      {trackShort(p.track)}
    </span>
  );
  const mentorsCell = (p: BuildspaceProject) => <span class={!p.mentorIds.length ? "bs-alert" : undefined}>{mentorNames(p)}</span>;
  const rowData = (r: { id: string; archivedAt: unknown }) => ({ "data-flip": r.id, ...(r.archivedAt !== null && { class: "lp-muted-row", "data-archived": "" }) });
  const partnersOf = (p: BuildspaceData["people"][number]) => projectPeople(project(p.projectId), b).filter((x) => x.id !== p.id);
  const peopleColumns: Column<BuildspaceData["people"][number]>[] = [
    {
      key: "name",
      label: "Builder",
      primary: true,
      width: "15%",
      title: (p) => p.name,
      render: (p) => (
        <PersonCell id={p.id} name={p.name} sub={[p.archivedAt !== null && "Archived", project(p.projectId).name, absenceThisWeek(p, b) ? "Absence logged" : p.designation].filter(Boolean).join(" · ")} onOpen={() => personDrawer.open(p.id)} />
      ),
    },
    {
      key: "project",
      label: "Project",
      width: "10.5%",
      hideUnder: 620,
      title: (p) => [project(p.projectId).name, p.designation].filter(Boolean).join(" · "),
      render: (p) => project(p.projectId).name,
    },
    { key: "track", label: "Track", width: "8.5%", hideUnder: 760, render: (p) => track(project(p.projectId)) },
    {
      key: "partners",
      label: "Partners",
      width: "9.5%",
      hideUnder: 1000,
      title: (p) => partnersOf(p).map((x) => x.name).join(", ") || undefined,
      render: (p) => (
        <NameLinks
          items={partnersOf(p).map((x) => ({ id: x.id, name: x.name, label: `Open partner ${x.name}`, open: () => personDrawer.open(x.id) }))}
          none={<span class="muted">Solo builder</span>}
        />
      ),
    },
    { key: "mentors", label: "Mentors", width: "12.5%", hideUnder: 760, title: (p) => mentorNames(project(p.projectId)), render: (p) => mentorsCell(project(p.projectId)) },
    { key: "stage", label: "Stage", width: "10%", hideUnder: 620, render: (p) => stageBadge(project(p.projectId)) },
    {
      key: "week",
      label: "This week",
      width: "124px",
      phone: "status",
      title: (p) => (absenceThisWeek(p, b) ? "Absence logged" : undefined),
      render: (p) => weekBadge(p),
    },
    { key: "activity", label: "Activity", width: "128px", hideUnder: 620, render: (p) => activityCounts(p.projectId, p.id) },
    {
      key: "portal",
      label: "Portal",
      width: "10.5%",
      hideUnder: 1000,
      render: (p) =>
        p.archivedAt !== null ? (
          <Badge tone="neutral">Archived</Badge>
        ) : p.accountStatus ? (
          <PeopleChip hue={ACCOUNT_HUE[p.accountStatus]} data={{ "data-account-status": p.accountStatus }}>
            {p.accountStatus === "active" ? "Portal active" : accountLabel({ status: p.accountStatus, inviteExpired: false })}
          </PeopleChip>
        ) : (
          <span class="muted">—</span>
        ),
    },
  ];
  const openRequests = (p: BuildspaceProject) => projectActivities(p.id, b).filter(openActivity).length;
  const buildersOf = (p: BuildspaceProject) => projectPeople(p, b).map((x) => x.name).join(", ") || "No builders";
  const projectColumns: Column<BuildspaceProject>[] = [
    {
      key: "name",
      label: "Project",
      primary: true,
      width: "24%",
      title: (p) => p.name,
      render: (p) => (
        <button type="button" class="cell-title" onClick={() => pushEntry({ project: p.id })}>
          {p.name}
        </button>
      ),
    },
    { key: "track", label: "Track", width: "12%", hideUnder: 620, render: track },
    { key: "builders", label: "Builders", width: "24%", title: buildersOf, render: buildersOf },
    { key: "mentors", label: "Mentors", width: "19%", hideUnder: 760, title: mentorNames, render: mentorsCell },
    {
      key: "stage",
      label: "Stage",
      width: "12%",
      phone: "status",
      render: (p) => (
        <>
          {stageBadge(p)}
          {p.archivedAt !== null && <span class="muted"> · Archived</span>}
        </>
      ),
    },
    {
      key: "requests",
      label: "Open requests",
      num: true,
      width: "118px",
      hideUnder: 760,
      render: (p) => {
        const n = openRequests(p);
        return <span class={n ? "bs-alert" : "muted"}>{n}</span>;
      },
    },
  ];
  /** Phones have no column for what needs doing, so the row says it when there is something. */
  const projectLine = (p: BuildspaceProject) => {
    const n = openRequests(p);
    const todo = [!p.mentorIds.length && "No mentor assigned", n > 0 && `${n} open ${n === 1 ? "request" : "requests"}`].filter(Boolean);
    return (
      <>
        {buildersOf(p)}
        {todo.length > 0 && <span class="bs-line-todo tt-warn">{todo.join(" · ")}</span>}
      </>
    );
  };
  const card = (p: BuildspaceProject, scope = "") => (
    <ProjectCard readOnly={readOnly} key={p.id} p={p} b={b} scope={scope} onPerson={personDrawer.open} />
  );
  const groups =
    group === "mentor"
      ? [
          ...b.mentors.map((m) => ({ id: m.id, label: m.name })),
          { id: "none", label: "No mentor assigned" },
        ]
      : group === "project"
        ? projects.map((p) => ({ id: p.id, label: p.name }))
        : BUILDSPACE_TRACKS.map((t) => ({ id: t, label: t }));
  return (
    <div class="tidy-list">
      {/* Also in each record below, which is a modal over this one. */}
      {lifecycleNotice}
      {tab === "invites" ? (
        <div id="bs-panel" role="tabpanel" aria-labelledby="bs-tab-invites" class="tab-panel">
          <InvitesPanel b={b} canManageLaunchpad={canManageLaunchpad} readOnly={readOnly} links={links} addLinks={addLinks} reload={reload} setNotice={setNotice} />
        </div>
      ) : (<>
      <Toolbar
        filters={{
          id: "bs-filters",
          fold: filtersFold,
          on: [...FILTERS, "archived"].filter((k) => qs.get(k)).length,
          clear: ["q", ...FILTERS, "archived"].some((k) => qs.get(k)) ? reset : undefined,
          controls: (
            <>
              <ToolbarSelect aria-label="Filter by track" {...filter("track")}>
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
              <ToolbarSelect aria-label="Filter by attention" {...filter("flag")}>
                <option value="">Any attention</option>
                <option value="requests">Open requests / purchases</option>
                <option value="purchases">Open purchases</option>
                <option value="missed">Awaiting weekly check-in</option>
                <option value="absences">Absences this week</option>
                <option value="unmentored">No mentor assigned</option>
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
              {["table", "cards", "board"].map((v) => (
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
      <div
        class="bs-view"
        id="bs-panel"
        role="tabpanel"
        aria-labelledby={`bs-tab-${tab}`}
      >
        <div ref={viewRef} class="bs-view-in">
          {!count ? (
            <Empty title="No matches">
              Try a different filter, or clear your filters to see everyone.
            </Empty>
          ) : view === "board" ? (
            <StageBoard projects={projects} card={card} />
          ) : view === "cards" ? (
            <div class="bs-groups">
              {groups.map((g) => {
                const belongs = (p: BuildspaceProject) =>
                  group === "mentor"
                    ? g.id === "none"
                      ? !p.mentorIds.length
                      : p.mentorIds.includes(g.id)
                    : group === "project"
                      ? p.id === g.id
                      : p.track === g.id;
                const ps = projects.filter(belongs),
                  pe = people.filter((p) => belongs(project(p.projectId))),
                  ms = mentors.filter(
                    (m) =>
                      (group !== "mentor" || g.id === m.id) &&
                      ps.some((p) => p.mentorIds.includes(m.id)),
                  );
                if (
                  !(tab === "people"
                    ? pe.length
                    : tab === "projects"
                      ? ps.length
                      : ms.length)
                )
                  return null;
                return (
                  <CardGroup
                    key={g.id}
                    id={g.id}
                    title={g.label}
                    count={tab === "people" ? pe.length : tab === "projects" ? ps.length : ms.length}
                  >
                    {tab === "projects"
                      ? ps.map((p) => card(p, g.id + ":"))
                      : tab === "people"
                        ? pe.map((p) => (
                            <PersonCard readOnly={readOnly} key={p.id} p={p} b={b} scope={g.id + ":"} onPerson={personDrawer.open} />
                          ))
                        : ms.map((m) => (
                            <MentorCard key={m.id} m={m} b={b} scope={g.id + ":"} projects={ps.filter((p) => p.mentorIds.includes(m.id))} />
                          ))}
                  </CardGroup>
                );
              })}
              {tab === "mentors" &&
                mentors.some(
                  (m) => !b.projects.some((p) => p.mentorIds.includes(m.id)),
                ) && (
                  <CardGroup key="unassigned" id="unassigned" title="No projects assigned" count={mentors.filter((m) => !b.projects.some((p) => p.mentorIds.includes(m.id))).length}>
                    {mentors
                      .filter((m) => !b.projects.some((p) => p.mentorIds.includes(m.id)))
                      .map((m) => (
                        <MentorCard key={m.id} m={m} b={b} scope="unassigned:" projects={[]} />
                      ))}
                  </CardGroup>
                )}
            </div>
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
      <PersonDrawer
        compact
        popup
        open={!!qs.get("person") && !form}
        onClose={() => {
          const current = currentParams();
          if (!current.has("edit") && !current.has("new")) personDrawer.close();
        }}
        id="buildspace-person"
        personKey={qs.get("person") || ""}
        name={detailPerson?.name || "Builder"}
        status={!detailPerson ? <Empty title="This record could not be found" /> : undefined}
        eyebrow={detailPerson ? "Buildspace + Launchpad builder" : undefined}
        subtitle={detailPerson ? <button class="bs-title" onClick={() => pushEntry({ person: null, project: detailPerson.projectId })}>{project(detailPerson.projectId).name}</button> : undefined}
        actions={detailPerson ? [
          ...(!readOnly && detailPerson.archivedAt === null ? [
            // The weekly follow-up's main action; "Add entry" is otherwise the last, often scrolled-off tab.
            { label: "Log check-in", icon: "plus" as const, tab: "add entry", primary: checkIn(detailPerson, b).missed, data: "log-checkin" },
            { label: "Edit builder", icon: "pen" as const, onClick: () => pushEntry({ edit: "person" }) },
          ] : []),
          ...(detailPerson.memberId ? [{ label: "Member record", icon: "user" as const, href: `/members?person=${encodeURIComponent(detailPerson.memberId)}` }] : []),
          ...lifecycleActions({ kind: "person", record: detailPerson }, b, lifecycleOpts).map((l) => ({
            label: l.label,
            data: `lifecycle-${l.data}`,
            onClick: l.disabled ? () => setLifecycleError(l.reason ?? "Not available.") : l.run,
          })),
        ] : []}
        stats={detailPerson ? [{ label: "Joined", value: <time dateTime={detailPerson.joinedOn}>{fmtDate(detailPerson.joinedOn)}</time> }] : []}
        chips={detailPerson ? (() => {
          const pr = project(detailPerson.projectId), week = checkIn(detailPerson, b);
          return <>
            <PeopleChip hue={TRACK_HUE[pr.track]}>{pr.track}</PeopleChip>
            <PeopleChip hue={STAGE_HUE[pr.stage]}>{pr.stage}</PeopleChip>
            <PeopleChip hue={week.hue} data={{ "data-checkin": week.missed ? "missed" : "done" }}>{week.label}</PeopleChip>
          </>;
        })() : undefined}
        tabs={["overview", "timeline", "requests", "purchases", "absences", "add entry"].map((section) => ({
          key: section, label: section[0]!.toUpperCase() + section.slice(1), render: () => detailPerson ? (
            <>
            {lifecycleNotice}
            <BuildspaceDetail
              key={detailPerson.id}
              b={b}
              person={detailPerson}
              project={project(detailPerson.projectId)}
              reload={reload}
              loadOlder={loadOlder}
              onPerson={personDrawer.open}
              section={section}
              readOnly={readOnly}
            />
            </>
          ) : null,
        }))}
      />
      <Drawer
        open={
          !!form || (!qs.get("person") && !!qs.get("project"))
        }
        onClose={() => {
          const current = currentParams();
          if (current.has("person") && !current.has("edit") && !current.has("new")) return;
          // It made way for one of its mentors.
          if (current.has("contact") && !current.has("project") && !current.has("edit") && !current.has("new")) return;
          // Leaving a builder form steps back to the profile it came from; everything else
          // (project, project edit, new record) closes back to the list (R-4, F-2).
          if (current.has("edit") && current.has("person")) leaveEntry({ edit: null });
          else close();
        }}
        id="buildspace-detail"
        popup
        flush
        record={form ? undefined : "project"}
        size="lg"
        title={
          form
            ? (edit ? "Edit " : "New ") +
              (form === "person" ? "builder" : "project")
            : detailPerson?.name || detailProject?.name || "Record not found"
        }
      >
        {form === "project" ? (
          <ProjectForm key={editingProject?.id ?? "new-project"} readOnly={readOnly} b={b} project={editingProject} saved={saved} />
        ) : form === "person" ? (
          <PersonForm key={editingPerson?.id ?? "new-person"} readOnly={readOnly} b={b} person={editingPerson} saved={saved} />
        ) : detailProject && !qs.get("person") ? (
          <DrawerBody>
          {lifecycleNotice}
          <BuildspaceDetail
            key={detailProject.id}
            b={b}
            project={detailProject}
            reload={reload}
            loadOlder={loadOlder}
            onPerson={personDrawer.open}
            readOnly={readOnly}
            lifecycle={lifecycleActions({ kind: "project", record: detailProject }, b, lifecycleOpts)}
          />
          </DrawerBody>
        ) : (
          <DrawerBody><Empty title="This record could not be found" /></DrawerBody>
        )}
      </Drawer>
    </div>
  );
}
