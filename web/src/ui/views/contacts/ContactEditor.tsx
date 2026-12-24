import type { ComponentChildren } from "preact";
import { useEffect, type Dispatch, type StateUpdater } from "preact/hooks";
import type { Contact } from "../../../lib/contracts";
import { EmailInUse } from "../../components/EmailInUse";
import { navigate } from "../../../lib/nav";
import { CONTACT_TYPE_LABEL } from "../../../lib/format";
import { Fold, Folds } from "../../components/Fold";
import { DrawerBody, DrawerFoot, useDrawerForm } from "../../components/Drawer";
import { FootError } from "../../components/FormNote";
import { LinkedEvents } from "./LinkedEvents";
import type { usePresence } from "../../../lib/live";
import { RichText } from "../../richtext/RichText";
import type { Draft } from "./draft";

export interface FormProps {
  dirty: boolean;
  busy: boolean;
  onSubmit: (event: SubmitEvent) => void;
  /** The left of the footer, until a save fails: what went wrong takes its place, always in view. */
  note: ComponentChildren;
  error: string;
  children: ComponentChildren;
}

export function ContactEditor({ dirty, busy, onSubmit, note, error, start, children, submit, done, onKeepDraft, leaveTo, onAsked }: FormProps & {
  submit: string;
  /** Saved, with nothing changed since. */
  done?: boolean;
  /** The footer's first button. */
  start?: ComponentChildren;
  onKeepDraft?: () => void;
  /** A link followed while this form was put away: ask about it now. */
  leaveTo?: string | null;
  onAsked?: () => void;
}) {
  const { close, leave } = useDrawerForm(dirty, busy);
  useEffect(() => {
    if (!leaveTo) return;
    onAsked?.();
    leave(() => navigate(leaveTo));
  }, [leaveTo]);
  return (
    <form class="drawer-form" onSubmit={onSubmit} noValidate>
      <DrawerBody inert={busy}>{children}</DrawerBody>
      <DrawerFoot>
        {start}
        {error ? <FootError>{error}</FootError> : note}
        {onKeepDraft && dirty && <button type="button" class="btn" disabled={busy} title="Close this and go on with it later" onClick={onKeepDraft}>Keep draft</button>}
        <button type="button" class="btn" disabled={busy} onClick={close}>{done ? "Done" : "Cancel"}</button>
        <button type="submit" class="btn btn--primary" disabled={busy}>{busy ? "Saving…" : submit}</button>
      </DrawerFoot>
    </form>
  );
}

export function ContactFields({ form: { id: editorId, adding, draft, setDraft, validation, setValidation }, contact, emailInUse, busy, presence, onAdopt, children }: {
  form: {
    id: string;
    adding: boolean;
    draft: Draft;
    setDraft: Dispatch<StateUpdater<Draft>>;
    validation: Record<string, string>;
    setValidation: (problems: Record<string, string>) => void;
  };
  contact: Contact | null;
  emailInUse: Parameters<typeof EmailInUse>[0]["people"];
  busy: boolean;
  presence: ReturnType<typeof usePresence>;
  onAdopt: (notes: string) => void;
  children: ComponentChildren;
}) {
  const field = (key: "name" | "org" | "role" | "topics" | "email" | "linkedin", title: string, type: "text" | "email" | "url" = "text") => {
    const id = editorId + "-" + key;
    const problem = validation[key];
    const sameEmail = key === "email" ? emailInUse : [];
    const props = {
      id, name: key, class: "input", value: draft[key], required: key === "name",
      "aria-invalid": problem ? true : undefined,
      "aria-describedby": problem ? id + "-err" : key === "topics" ? id + "-hint" : sameEmail.length ? id + "-same" : undefined,
      maxLength: key === "email" ? 254 : key === "linkedin" ? 2000 : key === "topics" ? undefined : 200,
      onInput: (e: { currentTarget: HTMLInputElement }) => {
        setDraft({ ...draft, [key]: e.currentTarget.value });
        if (problem) setValidation({ ...validation, [key]: "" });
      },
    };
    return (
      <div class={problem ? "field field--error" : "field"}>
        <label class="field-label" for={id}>{title}</label>
        {type === "email" ? <input type="email" {...props} /> : type === "url" ? <input type="url" {...props} /> : <input type="text" {...props} />}
        {key === "topics" && <p class="field-hint" id={id + "-hint"}>Separate topics with commas.</p>}
        <EmailInUse id={id + "-same"} people={sameEmail} />
        {problem && <p class="field-error" id={id + "-err"} role="alert">{title}: {problem}</p>}
      </div>
    );
  };
  return (
    <fieldset disabled={busy} class="speakers-fieldset fields">
      {field("name", "Name")}
      <div class="fields-2">{field("org", "Organization")}{field("role", "Role")}</div>
      <div class="fields-2">
        <div class="field">
          <label class="field-label" for={editorId + "-type"}>Type</label>
          <select id={editorId + "-type"} class="select" name="type" value={draft.type} onChange={(e) => setDraft({ ...draft, type: e.currentTarget.value as Contact["type"] })}>
            {Object.entries(CONTACT_TYPE_LABEL).map(([value, name]) => <option key={value} value={value}>{name}</option>)}
          </select>
        </div>
        {field("topics", "Topics")}
      </div>
      <div class="fields-2">{field("email", "Email", "email")}{field("linkedin", "LinkedIn", "url")}</div>
      <Folds>
        <Fold id={editorId + "-history"} title="History with us"
          summary={draft.eventIds.length ? draft.eventIds.length + (draft.eventIds.length === 1 ? " event" : " events") : "None yet"}>
          <div class="fields">
            <label class="choice">
              <input type="checkbox" checked={draft.clubSupport} onChange={(e) => setDraft({ ...draft, clubSupport: e.currentTarget.checked })} data-club-support-input />
              <span>Club support contact (shown under Officers)</span>
            </label>
            <label class="choice">
              <input type="checkbox" checked={draft.hasSpokenForUs} onChange={(e) => setDraft({ ...draft, hasSpokenForUs: e.currentTarget.checked })} />
              <span>Has spoken for CSEED before</span>
            </label>
            <LinkedEvents value={draft.eventIds} contact={adding ? null : contact} onChange={(eventIds) => setDraft({ ...draft, eventIds })} />
          </div>
        </Fold>
      </Folds>
      <label class="field">
        <span class="field-label">General notes</span>
        <RichText maxLength={10000} value={draft.notes} base={contact?.notes} onChange={(notes) => setDraft((d) => ({ ...d, notes }))} onAdopt={onAdopt} presence={presence} />
      </label>
      {children}
    </fieldset>
  );
}
