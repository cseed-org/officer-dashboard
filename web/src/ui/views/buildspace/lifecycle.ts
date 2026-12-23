/**
 * Archive / restore / delete for projects and builders (docs/launchpad-cohorts.md, "Lifecycle
 * rules"). Archive and restore are officer actions; delete is restricted to Manage Launchpad and only for
 * records nothing refers to, so history is never lost by accident. The server re-checks all of it.
 */
import type { BuildspacePerson, BuildspaceProject } from "../../../lib/contracts";
import { api } from "../../../lib/api/client";
import type { Ask } from "../../components/ask";
import { errorMessage } from "../../components/states";

export interface LifecycleAction {
  label: string;
  data: string;
  danger?: boolean;
  disabled?: boolean;
  /** Why the action is unavailable (shown as a tooltip and in the confirm text). */
  reason?: string;
  run: () => void;
}

/** What the questions below rest on. "Load older" and a reload can replace the register while one is open. */
export const lifecycleBasis = (person?: BuildspacePerson, project?: BuildspaceProject) => [
  person && [person.id, person.name, person.archivedAt, person.hasActivity],
  project && [project.id, project.name, project.archivedAt, project.builderCount, project.lastActivityDate],
];

export function lifecycleActions(
  target: { kind: "project"; record: BuildspaceProject } | { kind: "person"; record: BuildspacePerson },
  opts: { canManageLaunchpad: boolean; readOnly: boolean; ask: Ask; done: (message: string, closed?: boolean) => void; fail: (message: string) => void },
): LifecycleAction[] {
  if (opts.readOnly) return [];
  const { kind, record } = target;
  const id = record.id;
  const archived = record.archivedAt !== null;
  const run = async (fn: () => Promise<unknown>, message: string, closed = false) => {
    try {
      await fn();
      opts.done(message, closed);
    } catch (e) {
      opts.fail(errorMessage(e));
    }
  };
  const out: LifecycleAction[] = [];
  if (kind === "project") {
    const builders = record.builderCount;
    out.push(
      archived
        ? { label: "Restore project", data: "restore", run: () => void run(() => api("launchpadProjectRestore", { params: { id } }), `${record.name} restored with its builders.`) }
        : {
            label: "Archive project",
            data: "archive",
            run: async () => {
              if (!(await opts.ask({ title: `Archive ${record.name}?`, body: `${builders ? "Its builders are archived too and lose portal access. " : ""}Mentors stop seeing it. You can restore it later.`, confirm: "Archive project" }))) return;
              void run(() => api("launchpadProjectArchive", { params: { id } }), `${record.name} archived.`);
            },
          },
    );
    if (opts.canManageLaunchpad) {
      const reason = builders ? "Has builders: archive it, or delete its builders first." : record.lastActivityDate !== null ? "Has activity history: archive it instead." : undefined;
      out.push({
        label: "Delete project",
        data: "delete",
        danger: true,
        disabled: !!reason,
        reason,
        run: async () => {
          if (!(await opts.ask({ title: `Delete ${record.name}?`, body: "This can’t be undone.", confirm: "Delete project", danger: true }))) return;
          void run(() => api("launchpadProjectDelete", { params: { id } }), `${record.name} deleted.`, true);
        },
      });
    }
  } else {
    out.push(
      archived
        ? { label: "Restore builder", data: "restore", run: () => void run(() => api("launchpadPersonRestore", { params: { id } }), `${record.name} restored.`) }
        : {
            label: "Archive builder",
            data: "archive",
            run: async () => {
              if (!(await opts.ask({ title: `Archive ${record.name}?`, body: "They drop out of weekly follow-ups and lose portal access. Their history stays, and you can restore them.", confirm: "Archive builder" }))) return;
              void run(() => api("launchpadPersonArchive", { params: { id } }), `${record.name} archived.`);
            },
          },
    );
    if (opts.canManageLaunchpad) {
      const reason = record.hasActivity ? "Has activity history: archive instead." : undefined;
      out.push({
        label: "Delete builder",
        data: "delete",
        danger: true,
        disabled: !!reason,
        reason,
        run: async () => {
          if (!(await opts.ask({ title: `Delete ${record.name}?`, body: "Their portal account is removed too. This can’t be undone.", confirm: "Delete builder", danger: true }))) return;
          void run(() => api("launchpadPersonDelete", { params: { id } }), `${record.name} deleted.`, true);
        },
      });
    }
  }
  return out;
}
