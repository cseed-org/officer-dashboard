import { plural } from "../../../lib/format";
import { useEffect, useRef, useState } from "preact/hooks";
import { api, fieldErrors, type BodyOf } from "../../../lib/api/client";
import type { Member } from "../../../lib/contracts";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { usePresence } from "../../../lib/live";
import { RichText } from "../../richtext/RichText";
import { RichTextView } from "../../richtext/RichTextView";

export const fields = [
  ["first_name", "First name"],
  ["last_name", "Last name"],
  ["preferred_name", "Preferred name"],
  ["uw_email", "UW email"],
  ["cs_email", "CS email"],
  ["personal_email", "Personal email"],
  ["major", "Major"],
  ["grad_year", "Graduation year"],
  ["campus", "Campus"],
  ["pronouns", "Pronouns"],
] as const;

/** What is typed on the Manage tab. useMemberRecord keeps it, so another tab or a failed save never loses it. */
export interface MemberEdit {
  draft: Member;
  note: string;
}
export const changedFields = (draft: Member, member: Member) => fields.filter(([key]) => (draft[key] || null) !== (member[key] || null));

export function MemberEditor({
  member,
  connected,
  actorName,
  edit: { draft, note },
  onEdit,
  onBusy,
  onSaved,
}: {
  member: Member;
  connected: boolean;
  actorName: string;
  edit: MemberEdit;
  onEdit: (e: MemberEdit) => void;
  onBusy: (busy: boolean) => void;
  onSaved: (p: Member, message: string) => void;
}) {
  const setDraft = (next: Member) => onEdit({ draft: next, note });
  const setNote = (next: string) => onEdit({ draft, note: next });
  const [review, setReview] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    // Shown here too: the drawer covers the page's own status line.
    [saved, setSaved] = useState(""),
    [issues, setIssues] = useState<Record<string, string>>({});
  // The message lands under the form, where it would start below the edge of the drawer.
  const savedRef = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (saved) savedRef.current?.scrollIntoView({ block: "center" });
  }, [saved]);
  const noteLive = usePresence(`member:${member.person_id}`, "auditNote", { overwrites: false });
  const changed = changedFields(draft, member);
  async function save() {
    setBusy(true);
    onBusy(true);
    setError("");
    setIssues({});
    const body: BodyOf<"memberUpdate"> = { auditNote: note };
    for (const [key] of changed) {
      if (key === "first_name" || key === "last_name") body[key] = draft[key];
      else body[key] = draft[key] || null;
    }
    try {
      const d = await api("memberUpdate", {
        params: { id: member.person_id },
        body,
      });
      const { first_name: name } = d.member;
      const message = [
        "Member saved to Cloudflare D1.",
        d.eventsMoved && `${plural(d.eventsMoved, "event")} moved with the email address.`,
        d.eventsKept &&
          `${plural(d.eventsKept, "event")} under the removed email ${d.eventsKept === 1 ? "stays" : "stay"} with ${name}, and will move only if that email is added to another member.`,
        ...d.emailsShared.map((s) => `${s.email} is also on ${s.member}'s record. Until only one of them has it, its events may show under the wrong member.`),
      ]
        .filter(Boolean)
        .join(" ");
      setSaved(message);
      onSaved(d.member, message);
      setReview(false);
    } catch (e) {
      setError((e as Error).message);
      const errors = fieldErrors(e);
      setIssues(errors);
      if (Object.keys(errors).length) setReview(false);
    } finally {
      setBusy(false);
      onBusy(false);
    }
  }
  return (
    <div class="stack">
        <form
          class="stack"
          onSubmit={(e) => {
            e.preventDefault();
            setSaved("");
            setReview(true);
          }}
        >
          <h3>Edit website record</h3>
          <p class="notice">
            Saving writes to Cloudflare D1, the source for the public membership
            site.
          </p>
          <fieldset
            disabled={busy || !connected || review}
            class="members-edit-fields"
          >
            {fields.map(([key, label]) => (
              <label class="field" key={key}>
                <span class="field-label">{label}</span>
                <input
                  class="input"
                  type="text"
                  inputMode={key.endsWith("email") ? "email" : "text"}
                  maxLength={254}
                  required={key === "first_name" || key === "last_name"}
                  value={draft[key] ?? ""}
                  onInput={(e) =>
                    setDraft({ ...draft, [key]: e.currentTarget.value })
                  }
                  aria-label={label}
                  aria-invalid={issues[key] ? "true" : "false"}
                  aria-describedby={
                    [key === "major" && "member-major-hint", issues[key] && "member-" + key + "-error"].filter(Boolean).join(" ") || undefined
                  }
                />
                {key === "major" && (
                  <span class="field-hint" id="member-major-hint">
                    Separate several majors with commas.
                  </span>
                )}
                {issues[key] && (
                  <span id={"member-" + key + "-error"} role="alert">
                    {issues[key]}
                  </span>
                )}
              </label>
            ))}
            <label class="field members-audit">
              <span class="field-label">Audit note</span>
              <RichText
                size="short"
                required
                maxLength={2000}
                value={note}
                onChange={setNote}
                placeholder="Why is this record changing?"
                disabled={busy || !connected || review}
                presence={noteLive}
              />
              <span class="field-hint">
                Required. Saved with your name and the changed fields.
              </span>
            </label>
          </fieldset>
          {!connected && (
            <p class="notice">
              Not connected. Editing is available after Cloudflare is
              configured.
            </p>
          )}
          {saved && (
            <p role="status" class="notice" ref={savedRef}>
              {saved}
            </p>
          )}
          {error && !review && (
            <p role="alert" class="notice">
              {error}
            </p>
          )}
          {review ? (
            <ConfirmDialog label="Confirm D1 update" busy={busy} onClose={() => setReview(false)}>
              <div class="stack">
                <h3 tabIndex={-1}>Confirm D1 update</h3>
                <p>
                  {member.first_name} {member.last_name} · {member.person_id}
                </p>
                <div class="table-wrap">
                  <table class="dt">
                    <caption class="visually-hidden">
                      Fields that will change
                    </caption>
                    <thead>
                      <tr>
                        <th scope="col">Field</th>
                        <th scope="col">Current</th>
                        <th scope="col">New</th>
                      </tr>
                    </thead>
                    <tbody>
                      {changed.map(([key, label]) => (
                        <tr key={key}>
                          <td class="dt-primary" data-label="Field">
                            {label}
                          </td>
                          <td data-label="Current">
                            {member[key] || "Not provided"}
                          </td>
                          <td data-label="New">
                            {draft[key] || "Not provided"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                <p class="field-hint">Changing this record as {actorName}.</p>
                {error && (
                  <p class="notice" role="alert">
                    {error}
                  </p>
                )}
                <div>Audit note: <RichTextView value={note} /></div>
                <div class="action-row">
                  <button
                    class="btn btn--primary"
                    type="button"
                    disabled={busy}
                    onClick={save}
                  >
                    {busy ? "Saving…" : "Confirm and write to D1"}
                  </button>
                  <button
                    class="btn"
                    type="button"
                    disabled={busy}
                    onClick={() => setReview(false)}
                  >
                    Back to edit
                  </button>
                </div>
              </div>
            </ConfirmDialog>
          ) : (
            <button
              class="btn btn--primary"
              type="submit"
              disabled={!connected || !changed.length || !note.trim()}
            >
              Review changes
            </button>
          )}
        </form>
    </div>
  );
}
