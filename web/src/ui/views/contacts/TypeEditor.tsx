import { useState } from "preact/hooks";
import { TAG_HUES } from "../../../core/constants";
import type { ContactType } from "../../../lib/contracts";
import { api, ApiCallError, fieldErrors } from "../../../lib/api/client";
import { freeTagHue, TAG_HUE_LABEL } from "../../../lib/colors";
import { useAsk } from "../../components/ask";
import { Drawer, DrawerBody, DrawerFoot, useDrawerForm } from "../../components/Drawer";
import { FootError } from "../../components/FormNote";
import { useFirstMistake, useSending } from "../../components/forms";
import { Icon } from "../../components/Icon";
import { describe, Field } from "../../components/kit";
import { errorMessage } from "../../components/states";

interface Outcome {
  onSaved: (type: ContactType, created: boolean) => void;
  onDeleted: (type: ContactType) => void;
  /** Another officer had deleted it before this save or delete. */
  onGone: (type: ContactType) => void;
}

/** A contact type's name and color. `editing` is the type, "new", or null while closed. */
export function TypeEditor({ editing, types, onClose, ...outcome }: Outcome & { editing: ContactType | "new" | null; types: ContactType[]; onClose: () => void }) {
  const type = editing === "new" ? null : editing;
  return (
    <Drawer id="contact-type" kind="dialog" flush open={!!editing} onClose={onClose} title={type ? "Edit contact type" : "New contact type"}>
      {editing && <TypeForm key={type?.id} type={type} types={types} {...outcome} />}
    </Drawer>
  );
}

const notFound = (e: unknown) => e instanceof ApiCallError && e.status === 404;

const counted = (n: number) =>
  n === 0 ? "No contacts have this type." : `${n === 1 ? "1 contact has" : `${n} contacts have`} this type. It is taken off ${n === 1 ? "that contact" : "them"}; no contact is deleted.`;

function TypeForm({ type, types, onSaved, onDeleted, onGone }: Outcome & { type: ContactType | null; types: ContactType[] }) {
  const [start] = useState(() => ({ name: type?.name ?? "", hue: type?.hue ?? freeTagHue(types) }));
  const [name, setName] = useState(start.name);
  const [hue, setHue] = useState(start.hue);
  const [nameError, setNameError] = useState("");
  const [error, setError] = useState("");
  const mistake = useFirstMistake();
  const { form, busy, send } = useSending(mistake.form, true);
  const { close } = useDrawerForm(name !== start.name || hue !== start.hue, busy);
  const ask = useAsk();
  const refuse = (problem: string) => {
    setNameError(problem);
    mistake.refuse();
  };
  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (busy) return;
    const wanted = name.trim();
    setError("");
    if (!wanted) return refuse("Enter a name.");
    if (types.some((t) => t.id !== type?.id && t.name.toLowerCase() === wanted.toLowerCase())) return refuse("Another type already has this name.");
    setNameError("");
    await send(async () => {
      try {
        const body = { name: wanted, hue };
        const saved = type ? await api("contactTypeUpdate", { params: { id: type.id }, body }) : await api("contactTypeCreate", { body });
        onSaved(saved.type, !type);
      } catch (e) {
        if (type && notFound(e)) return onGone(type);
        const problem = fieldErrors(e).name ?? (e instanceof ApiCallError && e.status === 409 ? errorMessage(e) : "");
        if (problem) refuse(problem);
        else setError(errorMessage(e));
      }
    });
  }
  async function remove(gone: ContactType) {
    setError("");
    let now: ContactType | undefined;
    try {
      // As it is now: another officer may have tagged more since the page loaded, or deleted it.
      now = (await api("contactTypesList")).items.find((t) => t.id === gone.id);
    } catch (e) {
      setError(errorMessage(e));
      return;
    }
    if (!now) return onGone(gone);
    let late = false;
    if (await ask({
      title: `Delete the type ${gone.name}?`,
      body: counted(now.contacts),
      confirm: "Delete type",
      cancel: "Keep type",
      danger: true,
      run: () => api("contactTypeDelete", { params: { id: gone.id } }).catch((e) => {
        if (!notFound(e)) throw e;
        late = true;
      }),
    })) (late ? onGone : onDeleted)(gone);
  }
  return (
    <form class="drawer-form" ref={form} onSubmit={save} noValidate>
      <DrawerBody inert={busy}>
        <div class="fields">
          <Field id="contact-type-name" label="Name" error={nameError}>
            <input class="input" type="text" name="name" maxLength={40} autoComplete="off" value={name} {...describe("contact-type-name", nameError)}
              onInput={(e) => {
                setName(e.currentTarget.value);
                setNameError("");
              }}
            />
          </Field>
          <fieldset class="fieldset">
            <legend class="field-label">Color</legend>
            <div class="contact-type-swatches">
              {TAG_HUES.map((h) => (
                <label class="contact-type-swatch" key={h} data-hue={h}>
                  <input type="radio" name="hue" value={h} checked={hue === h} onChange={() => setHue(h)} />
                  <span class="contact-type-swatch-dot" aria-hidden="true">{hue === h && <Icon name="check" size={14} stroke={3} />}</span>
                  <span>{TAG_HUE_LABEL[h]}</span>
                </label>
              ))}
            </div>
          </fieldset>
          {type?.builtin && <p class="field-hint">This is a built-in type: it can be renamed and recolored, but not deleted.</p>}
        </div>
      </DrawerBody>
      <DrawerFoot>
        {type && !type.builtin && <button type="button" class="btn btn--danger" disabled={busy} onClick={() => void remove(type)}>Delete</button>}
        {error ? <FootError>{error}</FootError> : <span class="drawer-foot-note" />}
        <button type="button" class="btn" disabled={busy} onClick={close}>Cancel</button>
        <button type="submit" class="btn btn--primary" disabled={busy}>{busy ? "Saving…" : type ? "Save type" : "Create type"}</button>
      </DrawerFoot>
    </form>
  );
}
