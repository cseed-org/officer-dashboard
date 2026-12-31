import { fromLocalInput, toLocalInput } from "../../../lib/calendar";
import { useEffect, useRef, useState } from "preact/hooks";
import type { Contact, ContactType, CurrentUser } from "../../../lib/contracts";
import { api, fieldErrors } from "../../../lib/api/client";
import { useApi, useLastData } from "../../../lib/api/useApi";
import { usePersonParam, PersonDrawer, type PersonTab } from "../../components/PersonDrawer";
import { useAsk } from "../../components/ask";
import { PageActions } from "../../components/kit";
import { Icon } from "../../components/Icon";
import { setParams, useSearch } from "../../../lib/nav";
import { safeUrl, fmtDate, eventIsPast } from "../../../lib/format";
import { Drawer } from "../../components/Drawer";
import { ErrorState, errorMessage, Loading, Notice } from "../../components/states";
import { usePeers, usePresence } from "../../../lib/live";
import { ContactDirectory } from "./ContactDirectory";
import { ContactEditor, ContactFields } from "./ContactEditor";
import { blank, type Draft, draftOf, same, readDraft, writeDraft } from "./draft";
import { label } from "./labels";
import { ContactOverview, OutreachLog } from "./ContactDetails";
import { TypeEditor } from "./TypeEditor";
import { typeTab } from "./types";
import { mergeTypes, useContactTypes } from "./useContactTypes";
import { type OutreachDraft, blankOutreach, OutreachForm, useEditBehindOutreach } from "./OutreachForm";
import "./contacts.css";

const formError = (error: unknown) => {
  const fields = Object.entries(fieldErrors(error));
  return fields.length ? fields.map(([key, message]) => `${key === 'linkedin' ? 'LinkedIn' : key === 'eventIds' ? 'Linked events' : label(key)}: ${message}`).join(' · ') : errorMessage(error);
};

export default function ContactsView({ me }: { me: CurrentUser }) {
  const person = usePersonParam("id");
  const openId = person.personId;
  const list = useApi("contactsList");
  const officers = useApi("officersList");
  const [editingType, setEditingType] = useState<ContactType | "new" | null>(null);
  const search = useSearch();
  // In the address, so a search result, a link or Back asks before it takes the form away.
  const adding = search.get("new") === "1";
  const [editing, setEditing] = useState(false);
  const [validation, setValidation] = useState<Record<string, string>>({});
  // A new contact and the open one never share a draft: opening a contact loads only its own.
  const [newDraft, setNewDraft] = useState<Draft>(() => readDraft(me.id) ?? { ...blank });
  const [openDraft, setOpenDraft] = useState<Draft>({ ...blank });
  const draft = adding ? newDraft : openDraft;
  const setDraft = adding ? setNewDraft : setOpenDraft;
  const [saved, setSaved] = useState(false);
  const [contact, setContact] = useState<Contact | null>(null);
  const loaded = useLastData(list);
  const { list: typeList, types, gone, refresh: refreshTypes } = useContactTypes([...draft.types, ...(contact?.types ?? []), ...(loaded?.items ?? []).flatMap((c) => c.types)]);
  const [detailError, setDetailError] = useState<unknown>(null);
  const [detailTry, setDetailTry] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  /** What just happened, and the surface that says it: a contact's panel by its id, or the page. */
  const [notice, setNotice] = useState<{ on: string; text: string; tone?: "attention" } | null>(null);
  const place = adding ? "new" : openId ?? "page";
  const said = notice?.on === place ? notice.text : "";
  useEffect(() => setNotice((n) => (n?.on === place ? n : null)), [place]);
  const [outreach, setOutreach] = useState(false);
  const [outDraft, setOutDraft] = useState<OutreachDraft>(blankOutreach);
  const [outStart, setOutStart] = useState<OutreachDraft>(blankOutreach);
  /** Where a link was going when it met an unsaved edit under the outreach form. */
  const [leaveTo, setLeaveTo] = useState<string | null>(null);
  const ask = useAsk(openId);
  const returnToLog = useRef(false);
  const notesLive = usePresence(!adding && contact ? `contact:${contact.id}` : null, "notes");
  const outreachLive = usePresence(contact ? `contact:${contact.id}` : null, "outreach", { overwrites: false });
  // An empty Notes section still appears while someone writes the first notes.
  const notesBeingWritten = usePeers(notesLive).some((p) => p.editing);
  useEffect(() => {
    setError("");
    setEditing(false);
    setOutreach(false);
    returnToLog.current = false;
    setContact(null);
    setDetailError(null);
    if (!openId) return;
    const ctrl = new AbortController();
    api("contactDetail", { params: { id: openId }, signal: ctrl.signal })
      .then((d) => {
        if (!ctrl.signal.aborted) {
          setContact(d.contact);
          setOpenDraft(draftOf(d.contact));
        }
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) setDetailError(e);
      });
    return () => ctrl.abort();
  }, [openId, detailTry]);
  useEffect(() => {
    if (!outreach && returnToLog.current) {
      returnToLog.current = false;
      const panel = editing ? '#contact-edit' : '#contact';
      // Drawer focuses its heading as it reopens. Restore the action after that.
      requestAnimationFrame(() => requestAnimationFrame(() => {
        document.querySelector<HTMLElement>(panel + '[open] [data-person-action="log-outreach"]')?.focus();
      }));
    }
  }, [outreach, editing]);
  useEffect(() => {
    if (!adding && !editing && openId && contact?.id && !outreach) {
      requestAnimationFrame(() => {
        if (document.activeElement?.closest('#contact')) return;
        document.getElementById('contact-title')?.focus();
      });
    }
  }, [adding, editing, contact?.id]);
  // Opening the form starts clean or from the kept draft; leaving it any way but Keep draft
  // (saved, cancelled, discarded on the way to a link) ends what was typed.
  const keeping = useRef(false);
  useEffect(() => {
    if (!adding) return;
    setError("");
    setValidation({});
    return () => {
      if (!keeping.current) {
        writeDraft(me.id, null);
        setNewDraft({ ...blank });
      }
      keeping.current = false;
    };
  }, [adding]);
  const addingNow = useRef(adding);
  addingNow.current = adding;
  /** Also runs when the form closes because the address moved on: then there is nothing to do. */
  function closeAdd() {
    if (!busy && addingNow.current) setParams({ new: null }, { replace: true });
  }
  function keepAddDraft() {
    keeping.current = true;
    writeDraft(me.id, newDraft);
    closeAdd();
    setNotice({ on: "page", text: "Draft kept. Add contact opens it again." });
  }
  function closeContact() {
    if (busy) return;
    person.close();
    setError("");
  }
  const add = () => setParams({ new: 1, person: null });
  function edit() {
    setError("");
    setNotice(null);
    setValidation({});
    setSaved(false);
    setEditing(true);
  }
  const editDirty = editing && !!contact && !same(openDraft, draftOf(contact));
  const outDirty = outreach && !same(outDraft, outStart);
  useEditBehindOutreach(outreach, editDirty, setOutreach, setLeaveTo);
  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (busy) return;
    const form = e.currentTarget as HTMLFormElement;
    const errors: Record<string, string> = {};
    if (!draft.name.trim()) errors.name = "Enter a name.";
    for (const key of ["email", "linkedin"]) {
      const input = form.elements.namedItem(key) as HTMLInputElement;
      if (!input.validity.valid) errors[key] = key === "email" ? "Enter a valid email address." : "Enter a valid URL.";
    }
    const invalid = Object.keys(errors)[0];
    setValidation(errors);
    setError("");
    if (invalid) {
      requestAnimationFrame(() => (form.elements.namedItem(invalid) as HTMLElement)?.focus());
      return;
    }
    setBusy(true);
    // A type deleted while the form was open is no longer sent. One this page doesn't know is.
    const body = { ...draft, types: draft.types.filter((id) => !gone.includes(id)), topics: draft.topics.split(",").map((t) => t.trim()).filter(Boolean) };
    // An edit sends only what changed: another officer may have saved the rest since it was loaded. Notes go too when they differ from what a save that crossed left there.
    const before = contact && draftOf(contact);
    const changed = Object.fromEntries(Object.entries(body).filter(([key]) => !same(draft[key as keyof Draft], before?.[key as keyof Draft]) || (key === "notes" && ((notesLive?.ownSave()?.asks ?? notesLive?.ownSave())?.text ?? draft.notes) !== draft.notes))) as Partial<typeof body>;
    try {
      if (!adding && changed.types && before) {
        // A save replaces all the types, and another officer may have changed them since.
        const now = await api("contactDetail", { params: { id: openId! } });
        changed.types = mergeTypes(now.contact.types, before.types, changed.types);
      }
      const d = adding
        ? await api("contactCreate", { body })
        : await api("contactUpdate", { params: { id: openId! }, body: changed });
      list.reload();
      if (adding) {
        setNotice({ on: d.contact.id, text: "Contact added." });
        setParams({ new: null, person: d.contact.id }, { replace: true });
      } else {
        setContact(d.contact);
        setOpenDraft(draftOf(d.contact));
        notesLive?.saved(d.contact.notes ?? "");
        setSaved(true);
        setNotice(null);
      }
    } catch (e) {
      void refreshTypes(); // one of them may be gone
      const fields = fieldErrors(e);
      const first = Object.keys(fields).find((key) => form.elements.namedItem(key));
      if (first) {
        setValidation(fields);
        requestAnimationFrame(() => (form.elements.namedItem(first) as HTMLElement)?.focus());
      } else setError(formError(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove(id: string) {
    if (!(await ask({
      title: "Delete contact and outreach history?",
      body: "If this contact has a Launchpad portal account, it is deleted too. That needs the Manage Launchpad permission.",
      confirm: "Confirm delete contact and outreach history",
      cancel: "Keep contact",
      danger: true,
      run: () => api("contactDelete", { params: { id } }),
    }))) return;
    list.reload();
    setNotice({ on: "page", text: "Contact deleted." });
    person.close();
  }
  function typeSaved(type: ContactType, created: boolean) {
    typeList.set(({ items }) => ({ items: created ? [...items, type] : items.map((t) => (t.id === type.id ? type : t)) }));
    void refreshTypes();
    setEditingType(null);
    if (adding || editing) setDraft((d) => ({ ...d, types: [...d.types, type.id] }));
    else {
      setNotice({ on: "page", text: created ? "Contact type added." : "Contact type saved." });
      if (created) setParams({ tab: typeTab(type.id) }, { replace: true });
    }
  }
  function typeDeleted(type: ContactType, byOther = false) {
    typeList.set(({ items }) => ({ items: items.filter((t) => t.id !== type.id) }));
    void refreshTypes();
    list.reload();
    setEditingType(null);
    setNotice(byOther ? { on: "page", tone: "attention", text: `Someone else already deleted the type ${type.name}.` } : { on: "page", text: "Contact type deleted." });
    setParams({ tab: null }, { replace: true });
    // The button that opened the editor went with the type.
    requestAnimationFrame(() => requestAnimationFrame(() => document.getElementById("contacts-tab-all")?.focus()));
  }
  async function log(e: SubmitEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const date = fromLocalInput(outDraft.date);
      if (!date) throw new Error('Choose a valid time in the selected time zone (outside the daylight-saving gap).');
      const d = await api("contactOutreachCreate", {
        params: { id: openId! },
        body: { ...outDraft, date },
      });
      setContact((c) => c && { ...c, outreach: d.contact.outreach, lastOutreach: d.contact.lastOutreach }); // the rest as loaded: save() compares with it
      list.reload();
      setNotice({ on: openId!, text: "Outreach logged." });
      setOutreach(false);
    } catch (e) {
      setError(formError(e));
    } finally {
      setBusy(false);
    }
  }
  const editorId = adding ? "contact-new" : "contact-edit";
  const typedEmail = draft.email.trim().toLowerCase();
  const emailInUse = !typedEmail || list.status !== "ready" ? [] : list.data.items
    .filter((c) => c.email.trim().toLowerCase() === typedEmail && (adding || c.id !== openId))
    .map((c) => ({ id: c.id, name: c.name, href: `/contacts?person=${encodeURIComponent(c.id)}`, as: "their email" }));
  const fields = (
    <ContactFields form={{ id: editorId, adding, draft, setDraft, validation, setValidation }} contact={contact} types={{ list: typeList, types, onCreate: () => setEditingType("new") }} emailInUse={emailInUse} busy={busy} presence={notesLive} onAdopt={(notes) => setContact((c) => c && { ...c, notes })} />
  );
  const openLog = () => {
    setError("");
    const start = { ...blankOutreach, date: toLocalInput(new Date().toISOString()) };
    setOutStart(start);
    setOutDraft(start);
    returnToLog.current = true;
    setOutreach(true);
  };
  const linkedin = contact ? safeUrl(contact.linkedin) : null;
  const pastCount = contact ? contact.events.filter((e) => eventIsPast(e)).length : 0;
  type Tab = "overview" | "activity";
  const tabs: PersonTab<Tab>[] = contact
    ? [
        {
          key: "overview",
          label: "Overview",
          render: () => <ContactOverview contact={contact} types={types ?? []} presence={notesLive} showNotes={notesBeingWritten} />,
        },
        {
          key: "activity",
          label: "Outreach",
          count: contact.outreach.length,
          render: () => <OutreachLog contact={contact} />,
        },
      ]
    : [];
  return (
    <>
      <PageActions>
        <button type="button" class="btn btn--primary" onClick={add}><Icon name="plus" size={16} /><span>Add contact</span></button>
      </PageActions>
      <div class="tidy speakers-page tidy-people">
        {said && !openId && <Notice tone={notice?.tone ?? "positive"}>{said}</Notice>}
        {loaded && list.status === "error" && (
          <Notice tone="negative">
            The contacts could not be loaded again, so this list may be out of date: {errorMessage(list.error)}{" "}
            <button type="button" class="btn btn--small" onClick={list.reload}>Try again</button>
          </Notice>
        )}
        <ContactDirectory list={list} loaded={loaded} typeList={typeList} types={types} officers={officers} onAdd={add} onOpen={person.open} onType={setEditingType} />
      <TypeEditor editing={editingType} types={types ?? []} onClose={() => setEditingType(null)} onSaved={typeSaved} onDeleted={typeDeleted} onGone={(type) => typeDeleted(type, true)} />
      <Drawer popup flush dismissible={!busy} id="contact-new" open={adding} title="Add contact" onClose={closeAdd}>
        <ContactEditor dirty={!same(newDraft, blank)} busy={busy} onSubmit={save} submit="Add contact" error={error} onKeepDraft={keepAddDraft}
          note={<p class="drawer-foot-note">Everyone on the board can see contacts.</p>}
        >{fields}</ContactEditor>
      </Drawer>
      <Drawer
        popup flush dismissible={!busy}
        id="contact-edit"
        open={!adding && editing && !outreach}
        title="Edit contact"
        onClose={() => {
          if (outreach || busy) return;
          if (contact) setOpenDraft(draftOf(contact));
          setEditing(false);
          setError("");
          setNotice(null);
        }}
      >
        <ContactEditor dirty={editDirty} busy={busy} onSubmit={save} submit="Save contact" error={error} leaveTo={leaveTo} onAsked={() => setLeaveTo(null)} done={saved && !editDirty}
          start={<button type="button" class="btn" data-person-action="log-outreach" disabled={busy} onClick={openLog}>Log outreach</button>}
          note={<p class="drawer-foot-note" role="status">{said || (saved && !editDirty ? "Contact saved." : "")}</p>}
        >{fields}</ContactEditor>
      </Drawer>
      <PersonDrawer
        dismissible={!busy}
        id="contact"
        compact
        open={!adding && !editing && !!openId && !outreach}
        onClose={() => {
          if (!outreach && !editing) closeContact();
        }}
        personKey={openId ?? ""}
        notice={editing ? undefined : said}
        name={contact?.name ?? "Contact"}
        eyebrow="external contact"
        subtitle={contact ? [contact.role, contact.org].filter(Boolean).join(" · ") || undefined : undefined}
        actions={
          contact
            ? [
                { label: "Log outreach", icon: "plus" as const, onClick: openLog, primary: true, data: "log-outreach" },
                { label: "Edit", icon: "pen" as const, onClick: edit, data: "edit-contact" },
                ...(contact.email ? [{ label: "Email", icon: "mail" as const, href: `mailto:${contact.email}` }] : []),
                ...(linkedin ? [{ label: "LinkedIn", icon: "link" as const, href: linkedin, external: true }] : []),
              ]
            : []
        }
        more={contact ? [{ label: "Delete contact", danger: true, onSelect: () => void remove(contact.id) }] : []}
        stats={
          contact
            ? [
                { label: "Past events", value: pastCount },
                { label: "Outreach logged", value: contact.outreach.length },
                { label: "Last reached out", value: contact.lastOutreach ? fmtDate(contact.lastOutreach.date) : "—" },
              ]
            : []
        }
        status={detailError ? <div class="person-body"><ErrorState error={detailError} onRetry={() => setDetailTry((n) => n + 1)} /></div> : !contact ? <div class="person-body"><Loading rows={6} label="Loading contact" /></div> : undefined}
        tabs={tabs}
      />
      <Drawer
        dismissible={!busy}
        id="outreach"
        popup flush
        open={outreach}
        title="Log outreach"
        onClose={() => {
          if (!busy) {
            setOutreach(false);
            setError("");
          }
        }}
      >
        <OutreachForm contact={contact} draft={outDraft} onDraft={setOutDraft} presence={outreachLive} dirty={outDirty} busy={busy} error={error} onSubmit={log} note={<p class="drawer-foot-note">Reached out by {me.name} (you)</p>} />
      </Drawer>
      </div>
    </>
  );
}
