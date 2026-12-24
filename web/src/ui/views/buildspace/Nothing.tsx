import { Empty } from "../../components/states";
import { pushEntry } from "./history";
import type { DirectoryTab } from "./tabs";

/** A directory tab without rows: what to clear when filters hide them, else what to add first. */
export function Nothing({ tab, clear, archivedToo, canAdd, canInvite, hasProjects }: {
  tab: Exclude<DirectoryTab, "programs" | "invites">;
  /** Given while a search or filter is on. */
  clear?: () => void;
  /** Archived records are listed as well. */
  archivedToo: boolean;
  canAdd: boolean;
  canInvite: boolean;
  /** A builder needs a project to belong to. */
  hasProjects: boolean;
}) {
  if (clear)
    return (
      <Empty title="No matches" action={<button type="button" class="btn" onClick={clear}>Clear filters</button>}>
        Try a different search or filter.
      </Empty>
    );
  if (tab === "mentors")
    return (
      <Empty title="No mentors yet" action={<a class="btn" href="/contacts?tab=mentors">Open External Contacts</a>}>
        Mentors come from External Contacts.
      </Empty>
    );
  const title = `No ${archivedToo ? "" : "active "}${tab === "people" ? "builders" : "projects"}${archivedToo ? " yet" : ""}`;
  if (!canAdd) return <Empty title={title} />;
  const builder = tab === "people" && hasProjects;
  return (
    <Empty
      title={title}
      action={<button type="button" class="btn" onClick={() => pushEntry({ new: builder ? "person" : "project" })}>{builder ? "Add builder" : "New project"}</button>}
    >
      {builder ? `Add a builder to a project${canInvite ? ", or invite builders from the Invites tab" : ""}.` : tab === "people" ? "Add a project first, then its builders." : "Add the first project, then its builders and mentors."}
    </Empty>
  );
}
