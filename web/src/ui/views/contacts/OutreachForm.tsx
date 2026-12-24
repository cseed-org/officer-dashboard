import { effectiveTimezone, zoneName } from "../../../lib/timezone";
import { useLayoutEffect, type Dispatch, type StateUpdater } from "preact/hooks";
import type { Contact } from "../../../lib/contracts";
import type { BodyOf } from "../../../lib/api/client";
import { holdHistory } from "../../../lib/nav";
import { DrawerBody, DrawerFoot, useDrawerForm } from "../../components/Drawer";
import { FootError } from "../../components/FormNote";
import type { usePresence } from "../../../lib/live";
import { RichText } from "../../richtext/RichText";
import type { FormProps } from "./ContactEditor";
import { outcomeLabel, label } from "./labels";

export type OutreachDraft = Omit<BodyOf<"contactOutreachCreate">, "note"> & { note: string };
export const blankOutreach: OutreachDraft = { date: "", channel: "email", outcome: "awaiting_reply", note: "" };

export function OutreachForm({ contact, draft: outDraft, onDraft: setOutDraft, presence, dirty, busy, onSubmit, note, error }: Omit<FormProps, "children"> & {
  contact: Contact | null;
  draft: OutreachDraft;
  onDraft: Dispatch<StateUpdater<OutreachDraft>>;
  presence: ReturnType<typeof usePresence>;
}) {
  const { close } = useDrawerForm(dirty, busy);
  return (
    <form class="drawer-form" onSubmit={onSubmit}>
      <DrawerBody inert={busy}>
        <fieldset class="speakers-fieldset fields" disabled={busy}>
          <p>
            <strong>{contact?.name}</strong>
          </p>
          <label class="field">
            <span class="field-label">When · {zoneName(effectiveTimezone())}</span>
            <input
              class="input"
              type="datetime-local"
              required
              value={outDraft.date}
              onInput={(e) =>
                setOutDraft({ ...outDraft, date: e.currentTarget.value })
              }
            />
          </label>
          <label class="field">
            <span class="field-label">Channel</span>
            <select
              class="select"
              aria-label="Channel"
              value={outDraft.channel}
              onChange={(e) =>
                setOutDraft({
                  ...outDraft,
                  channel: e.currentTarget.value as typeof outDraft.channel,
                })
              }
            >
              {["email", "linkedin", "discord", "phone", "in_person"].map(
                (x) => (
                  <option key={x} value={x}>{label(x)}</option>
                ),
              )}
            </select>
          </label>
          <label class="field">
            <span class="field-label">Outcome</span>
            <select
              class="select"
              aria-label="Outcome"
              value={outDraft.outcome}
              onChange={(e) =>
                setOutDraft({
                  ...outDraft,
                  outcome: e.currentTarget.value as typeof outDraft.outcome,
                })
              }
            >
              {[
                "awaiting_reply",
                "interested",
                "confirmed",
                "declined",
                "follow_up",
              ].map((x) => (
                <option key={x} value={x}>{outcomeLabel(x)}</option>
              ))}
            </select>
          </label>
          <label class="field">
            <span class="field-label">Notes</span>
            <RichText
              maxLength={10000}
              value={outDraft.note}
              onChange={(note) => setOutDraft((d) => ({ ...d, note }))}
              presence={presence}
            />
          </label>
          <p class="small muted">
            Latest dated entry updates “Last reached out by”. Contact notes
            stay separate.
          </p>
        </fieldset>
      </DrawerBody>
      <DrawerFoot>
        {error ? <FootError>{error}</FootError> : note}
        <button type="button" class="btn" disabled={busy} onClick={close}>Cancel</button>
        <button class="btn btn--primary" type="submit" disabled={busy}>{busy ? "Saving…" : "Save outreach"}</button>
      </DrawerFoot>
    </form>
  );
}

/**
 * Logging outreach from the edit form puts that form away, unsaved changes and all. Leaving
 * goes back to it, and it asks; typed outreach is asked about first, by its own form.
 */
export function useEditBehindOutreach(outreach: boolean, editDirty: boolean, setOutreach: (open: boolean) => void, setLeaveTo: (href: string) => void) {
  useLayoutEffect(() => {
    if (!outreach || !editDirty) return;
    const here = location.href;
    const onUnload = (e: BeforeUnloadEvent) => e.preventDefault();
    const release = holdHistory(
      () => {
        if (location.href === here) return false;
        history.pushState(null, "", here);
        setOutreach(false);
        return true;
      },
      (to) => {
        setLeaveTo(to.href);
        setOutreach(false);
        return true;
      },
    );
    addEventListener("beforeunload", onUnload);
    return () => {
      release();
      removeEventListener("beforeunload", onUnload);
    };
  }, [outreach, editDirty, setOutreach, setLeaveTo]);
}
