import { useMemo } from "preact/hooks";
import type { BuildspaceData } from "../../../lib/contracts";
import { plural } from "../../../lib/format";
import { useSearch } from "../../../lib/nav";
import { StatRow } from "../../components/StatRow";
import { missed, openActivity, projectActivities, projectById } from "./model";
import { attention, directoryTab } from "./tabs";

/** The cohort summary tiles; loading tiles hold their place until the register arrives. */
export function CohortSummary({ b }: { b: BuildspaceData | null }) {
  const qs = useSearch();
  const tab = directoryTab(qs);
  const flag = attention(qs);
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
  /** The figure filters the list it is above. Invites has no such filter, and Mentors not all of them: there it opens People. */
  const filter = (f: string) => {
    const here = tab !== "invites" && !(tab === "mentors" && f === "unmentored");
    const cohort = qs.get("cohort");
    const u = new URLSearchParams(here ? qs : cohort ? { cohort } : {});
    if (here && flag === f) u.delete("flag");
    else u.set("flag", f);
    const q = u.toString();
    return { href: `/buildspace-launchpad${q ? `?${q}` : ""}`, pressed: here && flag === f };
  };
  const loading = !sums;
  return (
    <StatRow
      label="Buildspace + Launchpad summary"
      tiles={[
        { label: "Builders", icon: "users", hue: "violet", value: sums?.live.length ?? 0, sub: plural(sums?.liveProjects.length ?? 0, "project"), loading },
        { label: "Awaiting this week", icon: "clock", hue: "amber", value: sums?.awaiting ?? 0, sub: "no check-in yet", alert: (sums?.awaiting ?? 0) > 0, ...filter("missed"), loading },
        { label: "Open requests", icon: "inbox", hue: "teal", value: sums?.openRequestBuilders ?? 0, sub: "builders with a request", ...filter("requests"), loading },
        { label: "Unmentored", icon: "flag", hue: "coral", value: sums?.unmentored ?? 0, sub: "builders without a mentor", alert: (sums?.unmentored ?? 0) > 0, ...filter("unmentored"), loading },
      ]}
    />
  );
}
