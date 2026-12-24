import type { BuildspaceData, BuildspaceProject } from "../../../lib/contracts";
import { attention } from "./tabs";
import { missed, openActivity, projectActivities, projectById, projectPeople, projectSearchText } from "./model";

/** The list's filters, each one a URL parameter (the summary tiles set `flag`). */
export const FILTERS = ["track", "mentor", "stage", "flag"] as const;

/** What the URL's search and filters leave of the register. */
export function registerFilters(qs: URLSearchParams, b: BuildspaceData) {
  const project = (id: string) => projectById(id, b)!;
  const search = (qs.get("q") || "").toLowerCase();
  const flag = attention(qs);
  const on = (key: (typeof FILTERS)[number]) => (key === "flag" ? flag : qs.get(key) || "");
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
  const filtered = !!search || FILTERS.some(on);
  return { on, projects, people, mentors, filtered };
}
export type RegisterFilters = ReturnType<typeof registerFilters>;
