import type { BuildspaceData, BuildspaceProject } from "../../../lib/contracts";
import { Badge, type Column } from "../../components/kit";
import { Icon } from "../../components/Icon";
import { NameLinks, openRequestsText } from "./Cards";
import { pushEntry } from "./history";
import { StageBadge } from "./badges";
import { ACCOUNT_HUE, accountLabel } from "./launchpad";
import { PeopleChip, PersonCell } from "../../components/PeopleTable";
import { absenceThisWeek, missed, openActivity, projectActivities, projectById, projectMentors, projectPeople, trackShort } from "./model";

export function registerColumns(b: BuildspaceData, onPerson: (id: string) => void) {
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
  const mentorNames = (p: BuildspaceProject) =>
    projectMentors(p, b)
      .map((m) => m.name)
      .join(", ") || "No mentor assigned";
  const activityCounts = (projectId: string, personId: string) => {
    const activity = projectActivities(projectId, b, personId);
    const counts = [
      {
        icon: "message" as const,
        label: "open requests",
        singular: "open request",
        count: activity.filter((a) => a.kind === "request" && openActivity(a)).length,
      },
      {
        icon: "wallet" as const,
        label: "open purchases",
        singular: "open purchase",
        count: activity.filter((a) => a.kind === "purchase" && openActivity(a)).length,
      },
      {
        icon: "calendar" as const,
        label: "absences this week",
        singular: "absence this week",
        count: activity.filter((a) => a.kind === "absence" && a.date >= b.weekStart && a.date <= b.today).length,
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
      width: "14.5%",
      title: (p) => p.name,
      render: (p) => (
        <PersonCell id={p.id} name={p.name} sub={[p.archivedAt !== null && "Archived", project(p.projectId).name, absenceThisWeek(p, b) ? "Absence logged" : p.designation].filter(Boolean).join(" · ")} onOpen={() => onPerson(p.id)} />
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
          items={partnersOf(p).map((x) => ({ id: x.id, name: x.name, label: `Open partner ${x.name}`, open: () => onPerson(x.id) }))}
          none={<span class="muted">Solo builder</span>}
        />
      ),
    },
    { key: "mentors", label: "Mentors", width: "13%", hideUnder: 760, title: (p) => mentorNames(project(p.projectId)), render: (p) => mentorsCell(project(p.projectId)) },
    { key: "stage", label: "Stage", width: "10%", hideUnder: 620, render: (p) => <StageBadge stage={project(p.projectId).stage} /> },
    {
      key: "week",
      label: "This week",
      width: "132px",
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
          <span class="muted">No account</span>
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
          <StageBadge stage={p.stage} />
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
    const todo = [!p.mentorIds.length && "No mentor assigned", n > 0 && openRequestsText(n)].filter(Boolean);
    return (
      <>
        {buildersOf(p)}
        {todo.length > 0 && <span class="bs-line-todo tt-warn">{todo.join(" · ")}</span>}
      </>
    );
  };
  return { peopleColumns, projectColumns, projectLine, rowData };
}
