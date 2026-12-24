import { BUILDSPACE_TRACKS } from "../../../core/constants";
import type { BuildspaceData, BuildspaceProject } from "../../../lib/contracts";
import { CardGroup, MentorCard, PersonCard } from "./Cards";
import type { DirectoryTab } from "./tabs";
import type { ComponentChildren } from "preact";
import { projectById } from "./model";
import type { RegisterFilters } from "./filters";

/** The cards layout: a group for each track, mentor or project that has something to show. */
export function CardGroups({ b, tab, group, shown: { projects, people, mentors }, readOnly, card, onPerson }: {
  b: BuildspaceData;
  tab: DirectoryTab;
  group: string;
  shown: RegisterFilters;
  readOnly: boolean;
  card: (p: BuildspaceProject, scope: string) => ComponentChildren;
  onPerson: (id: string) => void;
}) {
  const project = (id: string) => projectById(id, b)!;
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
                    <PersonCard readOnly={readOnly} key={p.id} p={p} b={b} scope={g.id + ":"} onPerson={onPerson} />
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
  );
}
