import { useState } from "preact/hooks";
import { PersonDrawer, type usePersonParam } from "../../components/PersonDrawer";
import type { BuildspaceData, BuildspaceProject } from "../../../lib/contracts";
import { fmtDate } from "../../../lib/format";
import { currentParams } from "../../../lib/nav";
import { Empty } from "../../components/states";
import { Drawer, DrawerBody } from "../../components/Drawer";
import { BuildspaceDetail } from "./Detail";
import { ProjectForm, PersonForm } from "./Forms";
import { TRACK_HUE, checkIn } from "./Cards";
import { closeAll, leaveEntry, pushEntry } from "./history";
import { StageChip } from "./badges";
import { PeopleChip } from "../../components/PeopleTable";
import { projectById } from "./model";
import { lifecycleActions } from "./lifecycle";

interface DrawerProps {
  qs: URLSearchParams;
  b: BuildspaceData;
  person: BuildspaceData["people"][number] | undefined;
  lifecycle: { opts: Parameters<typeof lifecycleActions>[1]; error: string };
  reload: () => void;
  loadOlder: (signal: AbortSignal) => Promise<void>;
}

export function BuilderDrawer({ qs, b, person: detailPerson, drawer: personDrawer, lifecycle: { opts: lifecycleOpts, error: lifecycleError }, reload, loadOlder }: DrawerProps & {
  drawer: ReturnType<typeof usePersonParam>;
}) {
  const project = (id: string) => projectById(id, b)!;
  const { readOnly, fail } = lifecycleOpts;
  const lifecycle = detailPerson ? lifecycleActions({ kind: "person", record: detailPerson }, lifecycleOpts) : [];
  const form = qs.get("new") || qs.get("edit");
  const [sending, setSending] = useState(false);
  return (
    <PersonDrawer
      held={sending}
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
        ...lifecycle.filter((l) => !l.danger).map((l) => ({ label: l.label, data: `lifecycle-${l.data}`, onClick: l.run })),
      ] : []}
      // Off, it still answers with the reason: the panel has no other place for it.
      more={lifecycle.filter((l) => l.danger).map((l) => ({ label: l.label, danger: true, onSelect: l.disabled ? () => fail(l.reason ?? "Not available.") : l.run }))}
      stats={detailPerson ? [{ label: "Joined", value: <time dateTime={detailPerson.joinedOn}>{fmtDate(detailPerson.joinedOn)}</time> }] : []}
      chips={detailPerson ? (() => {
        const pr = project(detailPerson.projectId), week = checkIn(detailPerson, b);
        return <>
          <PeopleChip hue={TRACK_HUE[pr.track]}>{pr.track}</PeopleChip>
          <StageChip stage={pr.stage} />
          <PeopleChip hue={week.hue} data={{ "data-checkin": week.missed ? "missed" : "done" }}>{week.label}</PeopleChip>
        </>;
      })() : undefined}
      tabs={["overview", "timeline", "requests", "purchases", "absences", "add entry"].map((section) => ({
        key: section, label: section[0]!.toUpperCase() + section.slice(1), render: () => detailPerson ? (
          <BuildspaceDetail
            key={detailPerson.id}
            b={b}
            person={detailPerson}
            project={project(detailPerson.projectId)}
            reload={reload}
            loadOlder={loadOlder}
            onPerson={personDrawer.open}
            section={section}
            onSending={setSending}
            lifecycleError={lifecycleError}
            readOnly={readOnly}
          />
        ) : null,
      }))}
    />
  );
}

/** The open project, or the form for a builder or project. */
export function RecordDrawer({ qs, b, person: detailPerson, project: detailProject, lifecycle: { opts: lifecycleOpts, error: lifecycleError }, saved, onPerson, reload, loadOlder }: DrawerProps & {
  project: BuildspaceProject | undefined;
  saved: () => void;
  onPerson: (id: string) => void;
}) {
  const { readOnly } = lifecycleOpts;
  const edit = qs.get("edit");
  const editingPerson = edit === "person" ? detailPerson : undefined;
  const editingProject = edit === "project" ? detailProject : undefined;
  const form = qs.get("new") || edit;
  return (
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
        // (project, project edit, new record) closes back to the list.
        if (current.has("edit") && current.has("person")) leaveEntry({ edit: null });
        else closeAll();
      }}
      id="buildspace-detail"
      popup
      flush
      record={form ? undefined : "project"}
      size="lg"
      title={
        form
          ? form === "person" ? `${edit ? "Edit" : "Add"} builder` : `${edit ? "Edit" : "New"} project`
          : detailPerson?.name || detailProject?.name || "Record not found"
      }
    >
      {form === "project" ? (
        <ProjectForm key={editingProject?.id ?? "new-project"} readOnly={readOnly} b={b} project={editingProject} saved={saved} />
      ) : form === "person" ? (
        <PersonForm key={editingPerson?.id ?? "new-person"} readOnly={readOnly} b={b} person={editingPerson} saved={saved} />
      ) : detailProject && !qs.get("person") ? (
        <DrawerBody>
        <BuildspaceDetail
          key={detailProject.id}
          b={b}
          project={detailProject}
          reload={reload}
          loadOlder={loadOlder}
          onPerson={onPerson}
          readOnly={readOnly}
          lifecycleError={lifecycleError}
          lifecycle={lifecycleActions({ kind: "project", record: detailProject }, lifecycleOpts)}
        />
        </DrawerBody>
      ) : (
        <DrawerBody><Empty title="This record could not be found" /></DrawerBody>
      )}
    </Drawer>
  );
}
