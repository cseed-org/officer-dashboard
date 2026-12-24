/**
 * Cohort switcher, "New cohort" and the cohort settings menu (docs/launchpad-cohorts.md).
 * Everyone reads every cohort; cohort changes follow the viewer's permissions.
 */
import { useEffect, useState } from "preact/hooks";
import type { LaunchpadCohort } from "../../../lib/contracts";
import { api, fieldErrors } from "../../../lib/api/client";
import { pacificToday } from "../../../lib/calendar";
import { fmtShort } from "../../../lib/format";
import { setParams } from "../../../lib/nav";
import { useAsk } from "../../components/ask";
import { Drawer, DrawerBody, DrawerFoot } from "../../components/Drawer";
import { FootError } from "../../components/FormNote";
import { describe, Field } from "../../components/kit";
import { RowMenu } from "../../components/people";
import { errorMessage, Notice } from "../../components/states";
import { useTyped } from "./typed";

export function CohortBar({
  cohorts,
  cohortId,
  canManage,
  changed,
}: {
  cohorts: LaunchpadCohort[];
  cohortId: string | null;
  canManage: boolean;
  /** After a create/update/delete: the message to show and the cohort to select (undefined keeps it). */
  changed: (message: string, select?: string | null) => void;
}) {
  const [dialog, setDialog] = useState<null | "new" | "edit">(null);
  /** What went wrong, and the cohort it is about: an answer can come after another one is chosen. */
  const [failed, setFailed] = useState<{ cohort: string | null; text: string } | null>(null);
  useEffect(() => setFailed(null), [cohortId]);
  const current = cohorts.find((c) => c.id === cohortId) ?? null;
  const ask = useAsk([current?.id, current?.name, current?.status, current?.counts]);
  const run = async (fn: () => Promise<unknown>, message: string, select?: string | null) => {
    setFailed(null);
    try {
      await fn();
      changed(message, select);
    } catch (e) {
      setFailed({ cohort: cohortId, text: errorMessage(e) });
    }
  };
  const empty = current && !current.counts.projects && !current.counts.builders && !current.counts.invited;
  return (
    <div class="lp-cohort-bar" data-cohort-bar>
      {cohorts.length > 0 && (
        <label class="lp-cohort-select">
          <span class="visually-hidden">Cohort</span>
          <select
            class="select"
            aria-label="Cohort"
            data-cohort-select
            value={cohortId ?? ""}
            onChange={(e) => setParams({ cohort: e.currentTarget.value, person: null, project: null })}
          >
            {cohorts.map((c) => (
              <option value={c.id} key={c.id}>
                {c.name}
                {c.status === "archived" ? " (archived)" : ""}
              </option>
            ))}
          </select>
        </label>
      )}
      {current && (
        <span class="bs-muted lp-cohort-dates">
          {fmtShort(current.startsOn)}
          {current.endsOn ? ` – ${fmtShort(current.endsOn)}` : " onward"}
        </span>
      )}
      {canManage && current && (
        <RowMenu
          label={`${current.name} settings`}
          items={[
            { label: "Rename or change dates", onSelect: () => setDialog("edit") },
            current.status === "active"
              ? {
                  label: "Archive cohort",
                  onSelect: async () => {
                    if (!(await ask({ title: `Archive ${current.name}?`, body: "It becomes read-only: builder portals stop accepting updates and its builders drop out of weekly follow-ups. You can restore it later.", confirm: "Archive cohort" }))) return;
                    void run(() => api("launchpadCohortUpdate", { params: { id: current.id }, body: { status: "archived" } }), `${current.name} archived.`);
                  },
                }
              : {
                  label: "Restore cohort",
                  onSelect: () => void run(() => api("launchpadCohortUpdate", { params: { id: current.id }, body: { status: "active" } }), `${current.name} restored.`),
                },
            {
              label: empty ? "Delete cohort" : "Delete cohort (only when empty)",
              danger: true,
              disabled: !empty,
              onSelect: async () => {
                if (!(await ask({ title: `Delete ${current.name}?`, body: "This can’t be undone.", confirm: "Delete cohort", danger: true }))) return;
                void run(() => api("launchpadCohortDelete", { params: { id: current.id } }), `${current.name} deleted.`, null);
              },
            },
          ]}
        />
      )}
      {canManage && (
        <button type="button" class="btn" data-new-cohort onClick={() => setDialog("new")}>
          New cohort
        </button>
      )}
      {failed?.cohort === cohortId && <Notice tone="negative">{failed.text}</Notice>}
      <Drawer open={!!dialog} onClose={() => setDialog(null)} id="lp-cohort-dialog" kind="dialog" flush title={dialog === "edit" ? "Edit cohort" : "New cohort"} eyebrow="Buildspace + Launchpad">
        {dialog && (
          <CohortForm
            cohort={dialog === "edit" ? current ?? undefined : undefined}
            saved={(c, message) => {
              setDialog(null);
              setFailed(null);
              changed(message, c.id);
            }}
          />
        )}
      </Drawer>
    </div>
  );
}

function CohortForm({ cohort, saved }: { cohort?: LaunchpadCohort; saved: (c: LaunchpadCohort, message: string) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [fields, setFields] = useState<Record<string, string>>({});
  const typed = useTyped(busy);
  return (
    <form
      ref={typed.form}
      class="drawer-form"
      data-cohort-form
      onSubmit={async (e) => {
        e.preventDefault();
        if (busy) return;
        const f = new FormData(e.currentTarget);
        const body = {
          name: String(f.get("name")),
          startsOn: String(f.get("startsOn")),
          endsOn: String(f.get("endsOn") || "") || null,
        };
        setBusy(true);
        setError("");
        setFields({});
        try {
          const res = cohort
            ? await api("launchpadCohortUpdate", { params: { id: cohort.id }, body })
            : await api("launchpadCohortCreate", { body });
          typed.saved();
          saved(res.cohort, cohort ? "Cohort saved." : `${res.cohort.name} created. Invite builders from the Invites tab.`);
        } catch (err) {
          setFields(fieldErrors(err));
          setError(errorMessage(err));
        } finally {
          setBusy(false);
        }
      }}
    >
      <DrawerBody inert={busy}>
        <div class="fields motion-list">
          <Field id="lp-cohort-name" label="Cohort name" error={fields.name}>
            <input class="input" name="name" required maxLength={100} placeholder="Winter 2027" defaultValue={cohort?.name} {...describe("lp-cohort-name", fields.name)} />
          </Field>
          <div class="fields-2">
            <Field id="lp-cohort-starts" label="Starts on" error={fields.startsOn}>
              <input class="input" type="date" name="startsOn" required defaultValue={cohort?.startsOn ?? pacificToday()} {...describe("lp-cohort-starts", fields.startsOn)} />
            </Field>
            <Field id="lp-cohort-ends" label="Ends on" error={fields.endsOn}>
              <input class="input" type="date" name="endsOn" defaultValue={cohort?.endsOn ?? ""} {...describe("lp-cohort-ends", fields.endsOn)} />
            </Field>
          </div>
        </div>
      </DrawerBody>
      <DrawerFoot>
        {error ? <FootError>{error}</FootError> : <span class="drawer-foot-note" />}
        <button type="button" class="btn" disabled={busy} onClick={typed.close}>
          Cancel
        </button>
        <button class="btn btn--primary" disabled={busy}>
          {busy ? "Saving…" : cohort ? "Save cohort" : "Create cohort"}
        </button>
      </DrawerFoot>
    </form>
  );
}
