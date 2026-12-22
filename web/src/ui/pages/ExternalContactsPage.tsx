import type { ComponentChildren } from "preact";
import { fromLocalInput, toLocalInput } from '../../lib/calendar';
import { effectiveTimezone } from '../../lib/timezone';
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Contact, CurrentUser, EventListItem } from "../../lib/contracts";
import { api, fieldErrors, type BodyOf } from "../../lib/api/client";
import { useApi } from "../../lib/api/useApi";
import { usePersonParam, PersonDrawer, PersonFacts, PersonSection, type PersonTab } from "../components/PersonDrawer";
import { ContactLinks, PeopleChip, PersonCell, nextSort, sortBy, type Sort } from "../components/PeopleTable";
import { DataTable, PageActions, Tabs, type Column } from "../components/kit";
import { EmailInUse } from "../components/EmailInUse";
import { Icon } from "../components/Icon";
import { Toolbar, ToolbarSearch, ToolbarSelect } from "../components/Toolbar";
import { contactDraftKey } from "../../lib/session";
import { holdHistory, navigate, setParams, useSearch } from "../../lib/nav";
import type { Hue } from "../../lib/colors";
import { safeUrl, fmtDate, fmtShort, fmtDateTime, fmtEventDate, eventIsPast, todayPacific } from "../../lib/format";
import { Fold, Folds } from "../components/Fold";
import { Drawer, DrawerBody, DrawerFoot, useDrawerForm } from "../components/Drawer";
import { FootError } from "../components/FormNote";
import { Async, ErrorState, errorMessage } from "../components/states";
import { Gate } from "../shell/Gate";
import { usePeers, usePresence } from "../../lib/live";
import { RichText } from "../richtext/RichText";
import { RichTextView } from "../richtext/RichTextView";

/** As drawn: "Awaiting reply", "Follow up". */
const outcomeLabel = (s: string) => s.charAt(0).toUpperCase() + s.slice(1).replaceAll("_", " ");
const label = (s: string) =>
  s === "linkedin" ? "LinkedIn" : s
    .split("_")
    .map((w) => w[0]!.toUpperCase() + w.slice(1))
    .join(" ");
const formError = (error: unknown) => {
  const fields = Object.entries(fieldErrors(error));
  return fields.length ? fields.map(([key, message]) => `${key === 'linkedin' ? 'LinkedIn' : key === 'eventIds' ? 'Linked events' : label(key)}: ${message}`).join(' · ') : errorMessage(error);
};
const blank = {
  hasSpokenForUs: false,
  clubSupport: false,
  name: "",
  org: "",
  role: "",
  type: "speaker" as Contact["type"],
  topics: "",
  email: "",
  linkedin: "",
  notes: "",
  eventIds: [] as string[],
};
type Draft = typeof blank;
const draftOf = (c: Contact): Draft => ({
  hasSpokenForUs: c.hasSpokenForUs,
  clubSupport: c.clubSupport,
  name: c.name,
  org: c.org,
  role: c.role,
  type: c.type,
  topics: c.topics.join(", "),
  email: c.email,
  linkedin: c.linkedin,
  notes: c.notes,
  eventIds: c.events.map((e) => e.id),
});

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** A new contact set aside with Keep draft: in this tab only, per person, as design requests do. */
const readDraft = (userId: string): Draft | null => {
  try {
    const raw = sessionStorage.getItem(contactDraftKey(userId));
    return raw ? { ...blank, ...(JSON.parse(raw) as Partial<Draft>) } : null;
  } catch {
    return null;
  }
};
const writeDraft = (userId: string, draft: Draft | null) => {
  try {
    if (draft) sessionStorage.setItem(contactDraftKey(userId), JSON.stringify(draft));
    else sessionStorage.removeItem(contactDraftKey(userId));
  } catch {
    /* storage blocked: the draft lasts until this page is left */
  }
};

export default function ExternalContactsPage() {
  return <Gate label="external contacts">{(me) => <ExternalContacts me={me} />}</Gate>;
}
type OutreachDraft = Omit<BodyOf<"contactOutreachCreate">, "note"> & { note: string };
const blankOutreach: OutreachDraft = { date: "", channel: "email", outcome: "awaiting_reply", note: "" };

const CONTACT_TABS = [
  { key: "all", label: "Everyone" },
  { key: "speakers", label: "Speakers" },
  { key: "mentors", label: "Mentors" },
  { key: "support", label: "Club support" },
] as const;
type ContactTab = typeof CONTACT_TABS[number]["key"];

function belongsTo(c: Contact, tab: ContactTab) {
  if (tab === "all") return true;
  if (tab === "support") return c.clubSupport;
  return c.type === "both" || c.type === (tab === "speakers" ? "speaker" : "mentor");
}

/** The editor-only event picker; reading a contact never fetches the 100-event directory. */
function LinkedEvents({ draft, contact, onChange }: { draft: Draft; contact: Contact | null; onChange: (draft: Draft) => void }) {
  const [eventCursor, setEventCursor] = useState<string | undefined>();
  const events = useApi("eventsList", { query: { limit: 100, when: "all", cursor: eventCursor } });
  const [eventOptions, setEventOptions] = useState<EventListItem[]>([]);
  useEffect(() => {
    if (events.status === "ready")
      setEventOptions((prev) => [...new Map([...prev, ...events.data.items].map((e) => [e.id, e])).values()]);
  }, [events.status === "ready" ? events.data : null]);
  const next = events.status === "ready" ? events.data.nextCursor ?? undefined : eventCursor;
  const toggle = (id: string, checked: boolean) => onChange({
    ...draft,
    eventIds: checked ? [...draft.eventIds, id] : draft.eventIds.filter((eventId) => eventId !== id),
  });
  return <fieldset class="speakers-fieldset stack">
    <legend class="field-label">Linked events</legend>
    {eventOptions.length > 0 && <>
      {eventOptions.map((ev) => <label class="choice" key={ev.id}>
        <input type="checkbox" checked={draft.eventIds.includes(ev.id)} onChange={(e) => toggle(ev.id, e.currentTarget.checked)} />
        <span>{ev.name} · {fmtEventDate(ev)}</span>
      </label>)}
      {contact?.events.filter((ev) => !eventOptions.some((e) => e.id === ev.id)).map((ev) => <label class="choice" key={ev.id}>
        <input type="checkbox" checked={draft.eventIds.includes(ev.id)} onChange={(e) => toggle(ev.id, e.currentTarget.checked)} />
        <span>{ev.name}</span>
      </label>)}
    </>}
    {next && events.status !== "error" && <button type="button" class="btn" onClick={() => setEventCursor(next)}>Load more events</button>}
    {events.status === "error" ? <ErrorState error={events.error} onRetry={events.reload} /> : events.status === "loading" && <p>Loading events…</p>}
  </fieldset>;
}

function ExternalContacts({ me }: { me: CurrentUser }) {
  const person = usePersonParam("id");
  const openId = person.personId;
  const [sort, setSort] = useState<Sort<"name" | "last"> | null>({ key: "name", dir: "asc" });
  const list = useApi("contactsList");
  const officers = useApi("officersList");
  const [q, setQ] = useState("");
  const [spoken, setSpoken] = useState("");
  const search = useSearch();
  const active = CONTACT_TABS.find(({ key }) => key === search.get("tab"))?.key ?? "all";
  const [topic, setTopic] = useState("");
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
  const [detailError, setDetailError] = useState<unknown>(null);
  const [detailTry, setDetailTry] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [outreach, setOutreach] = useState(false);
  const [outDraft, setOutDraft] = useState<OutreachDraft>(blankOutreach);
  const [outStart, setOutStart] = useState<OutreachDraft>(blankOutreach);
  /** Where a link was going when it met an unsaved edit under the outreach form. */
  const [leaveTo, setLeaveTo] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const returnToLog = useRef(false);
  const notesLive = usePresence(!adding && contact ? `contact:${contact.id}` : null, "notes");
  const outreachLive = usePresence(contact ? `contact:${contact.id}` : null, "outreach", { overwrites: false });
  // An empty Notes section still appears while someone writes the first notes.
  const notesBeingWritten = usePeers(notesLive).some((p) => p.editing);
  useEffect(() => {
    setError("");
    setConfirmDelete(false);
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
        if (document.activeElement?.closest('#contact') && document.activeElement?.getAttribute('data-person-action') === 'log-outreach') return;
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
    setNotice("Draft kept. Add contact opens it again.");
  }
  function closeContact() {
    if (busy) return;
    person.close();
    setError("");
  }
  const add = () => setParams({ new: 1, person: null });
  function edit() {
    setError("");
    setValidation({});
    setSaved(false);
    setConfirmDelete(false);
    setEditing(true);
  }
  const editDirty = editing && !!contact && !same(openDraft, draftOf(contact));
  const outDirty = outreach && !same(outDraft, outStart);
  // Logging outreach from the edit form puts that form away, unsaved changes and all. Leaving
  // goes back to it, and it asks; typed outreach is asked about first, by its own form.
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
  }, [outreach, editDirty]);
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
    const body = { ...draft, topics: draft.topics.split(",").map((t) => t.trim()).filter(Boolean) };
    // An edit sends only what changed: another officer may have saved the rest since it was loaded. Notes go too when they differ from what a save that crossed left there.
    const before = contact && draftOf(contact);
    const changed = Object.fromEntries(Object.entries(body).filter(([key]) => !same(draft[key as keyof Draft], before?.[key as keyof Draft]) || (key === "notes" && ((notesLive?.ownSave()?.asks ?? notesLive?.ownSave())?.text ?? draft.notes) !== draft.notes))) as Partial<typeof body>;
    try {
      const d = adding
        ? await api("contactCreate", { body })
        : await api("contactUpdate", { params: { id: openId! }, body: changed });
      list.reload();
      if (adding) {
        setNotice("Contact added.");
        setParams({ new: null, person: d.contact.id }, { replace: true });
      } else {
        setContact(d.contact);
        setOpenDraft(draftOf(d.contact));
        notesLive?.saved(d.contact.notes ?? "");
        setSaved(true);
      }
    } catch (e) {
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
  async function remove() {
    if (!confirmDelete) {
      setConfirmDelete(true);
      return;
    }
    setBusy(true);
    setError("");
    try {
      await api("contactDelete", { params: { id: openId! } });
      list.reload();
      setNotice("Contact deleted.");
      // Nothing left to ask about: the form is clean before the address moves on.
      if (contact) setOpenDraft(draftOf(contact));
      person.close();
    } catch (e) {
      setError(formError(e));
    } finally {
      setBusy(false);
    }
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
      setNotice("Outreach logged.");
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
  const items = list.status === "ready" ? list.data.items : [];
  const topics = [
    ...new Map(
      items.flatMap((c) => c.topics).map((t) => [t.toLocaleLowerCase(), t]),
    ).values(),
  ].sort();
  const filtered = items.filter(
    (c) =>
      (!spoken || c.hasSpokenForUs === (spoken === "true")) &&
      belongsTo(c, active) &&
      (!topic ||
        c.topics.some(
          (t) => t.toLocaleLowerCase() === topic.toLocaleLowerCase(),
        )) &&
      `${c.name} ${c.org} ${c.role} ${c.email} ${c.topics.join(" ")}`
        .toLocaleLowerCase()
        .includes(q.trim().toLocaleLowerCase()),
  );
  const fields = (
    <fieldset disabled={busy} class="speakers-fieldset fields">
      {field("name", "Name")}
      <div class="fields-2">{field("org", "Organization")}{field("role", "Role")}</div>
      <div class="fields-2">
        <div class="field">
          <label class="field-label" for={editorId + "-type"}>Type</label>
          <select id={editorId + "-type"} class="select" name="type" value={draft.type} onChange={(e) => setDraft({ ...draft, type: e.currentTarget.value as Contact["type"] })}>
            <option value="speaker">Speaker</option><option value="mentor">Mentor</option><option value="both">Speaker and mentor</option>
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
            <LinkedEvents draft={draft} contact={adding ? null : contact} onChange={setDraft} />
          </div>
        </Fold>
      </Folds>
      <label class="field">
        <span class="field-label">General notes</span>
        <RichText handle="menu" maxLength={10000} value={draft.notes} base={contact?.notes} onChange={(notes) => setDraft((d) => ({ ...d, notes }))} onAdopt={(notes) => setContact((c) => c && { ...c, notes })} presence={notesLive} />
      </label>
      {!adding && contact && (
        <div class="danger-zone action-row" data-contact-manage>
          <button type="button" class="btn" onClick={remove}>
            {confirmDelete ? "Confirm delete contact and outreach history" : "Delete contact"}
          </button>
          {confirmDelete && <button type="button" class="btn" onClick={() => setConfirmDelete(false)}>Keep contact</button>}
          {confirmDelete && <p class="field-hint" role="status">If this contact has a Launchpad portal account, it is deleted too. That needs the Manage Launchpad permission.</p>}
        </div>
      )}
    </fieldset>
  );
  const openLog = () => {
    setError("");
    const start = { ...blankOutreach, date: toLocalInput(new Date().toISOString()) };
    setOutStart(start);
    setOutDraft(start);
    returnToLog.current = true;
    setOutreach(true);
  };
  const sorted = sortBy(filtered, sort, (c, k) => (k === "name" ? c.name : c.lastOutreach?.date ?? null));
  const linkedin = contact ? safeUrl(contact.linkedin) : null;
  const pastCount = contact ? contact.events.filter((e) => eventIsPast(e)).length : 0;
  type Tab = "overview" | "activity" | "manage";
  const tabs: PersonTab<Tab>[] = contact
    ? [
        {
          key: "overview",
          label: "Overview",
          render: () => (
            <>
              <PersonSection title="Contact">
                <PersonFacts
                  facts={[
                    ["Email", contact.email && <a href={`mailto:${contact.email}`}>{contact.email}</a>],
                    ["LinkedIn", linkedin && <a href={linkedin} target="_blank" rel="noopener noreferrer">{linkedin.replace(/^https:\/\/(www\.)?/, "")}</a>],
                    ["Organization", contact.org],
                    ["Role", contact.role],
                    ["Type", <><PeopleChip hue={TYPE_HUE[contact.type]}>{label(contact.type)}</PeopleChip>{contact.clubSupport && <> <PeopleChip hue="green">Club support</PeopleChip></>}</>],
                    ["Has spoken for us", contact.hasSpokenForUs ? "Yes" : "Not yet"],
                    ["Topics", contact.topics.join(" · ")],
                    ["Last reached out by", contact.lastOutreach && `${contact.lastOutreach.officerName} · ${fmtDate(contact.lastOutreach.date)}`],
                  ]}
                />
              </PersonSection>
              {(contact.notes || notesBeingWritten) && (
                <PersonSection title="Notes">
                  <RichTextView value={contact.notes} presence={notesLive} />
                </PersonSection>
              )}
              <PersonSection title={contact.type === "mentor" ? "Events with us" : "Spoke at"}>
                <span class="stack-tight"><Past c={contact} /></span>
              </PersonSection>
            </>
          ),
        },
        {
          key: "activity",
          label: "Outreach",
          count: contact.outreach.length,
          render: () => (
            <PersonSection title="Outreach log" data="outreach">
              {contact.outreach.length ? (
                <ol class="timeline">
                  {contact.outreach.map((o) => (
                    <li key={o.id}>
                      <strong>
                        {o.officerName} · {fmtDateTime(o.date)}
                      </strong>
                      <p>
                        {label(o.channel)} · {outcomeLabel(o.outcome)}
                      </p>
                      <RichTextView value={o.note} />
                    </li>
                  ))}
                </ol>
              ) : (
                <p class="muted">No outreach yet.</p>
              )}
            </PersonSection>
          ),
        },
        {
          key: "manage",
          label: "Edit",
          onSelect: edit,
          render: () => null,
        },
      ]
    : [];
  const clearFilters = () => {
    setQ("");
    setSpoken("");
    setTopic("");
  };
  const hasFilters = !!(q || spoken || topic);
  const sortHeader = (key: "name" | "last", title: string) => ({
    sortDirection: sort?.key === key ? (sort.dir === "asc" ? "ascending" as const : "descending" as const) : "none" as const,
    label: <button type="button" class="people-sort" data-dir={sort?.key === key ? sort.dir : undefined} onClick={() => setSort(nextSort(sort, key))}>
      {title}<Icon name={sort?.key === key ? "chevron-down" : "chevrons-up-down"} size={12} />
    </button>,
  });
  const pastEvents = (c: Contact) => c.events.filter((e) => eventIsPast(e)).map((event) => event.name).join(", ");
  const organization = (c: Contact) => [c.org, c.role].filter(Boolean).join(" · ");
  const namesByFirst = new Map<string, Set<string>>();
  for (const name of [
    ...(officers.status === "ready" ? officers.data.officers.map((o) => o.name) : []),
    ...items.flatMap((c) => c.lastOutreach ? [c.lastOutreach.officerName] : []),
  ]) {
    const first = name.trim().split(/\s+/)[0]!.toLowerCase();
    const names = namesByFirst.get(first) ?? new Set<string>();
    names.add(name.trim().toLowerCase());
    namesByFirst.set(first, names);
  }
  const year = todayPacific().slice(0, 4);
  const outreachSummary = (c: Contact) => {
    const outreach = c.lastOutreach;
    if (!outreach) return <span class="muted">Not <span class="contact-phone-words">reached out </span>yet</span>;
    const [first, ...rest] = outreach.officerName.trim().split(/\s+/);
    const initial = rest.at(-1)?.[0];
    const name = initial && (namesByFirst.get(first!.toLowerCase())?.size ?? 0) > 1 ? first + " " + initial + "." : first;
    const date = todayPacific(new Date(outreach.date)).slice(0, 4) === year ? fmtShort(outreach.date) : fmtDate(outreach.date);
    return <span class="contact-last-outreach"><span>{name}, {date}</span>{' '}<span class="muted">· {outcomeLabel(outreach.outcome)}</span></span>;
  };
  const lastReached = (c: Contact) => c.lastOutreach ? [c.lastOutreach.officerName, fmtDate(c.lastOutreach.date), label(c.lastOutreach.channel), outcomeLabel(c.lastOutreach.outcome)].join(" · ") : undefined;
  const columns: Column<Contact>[] = [
    { key: "name", ...sortHeader("name", "Name"), primary: true, width: "20%", title: (c) => c.name, render: (c) => <PersonCell id={c.id} name={c.name} sub={c.org || c.role} onOpen={() => person.open(c.id)} /> },
    { key: "organization", label: "Organization", width: active === "speakers" ? "19%" : "18%", title: organization, render: (c) => <>{c.org} {c.role && <span class="muted">{c.role}</span>}</> },
    { key: "type", label: "Type", width: "11%", hideUnder: 1000, render: (c) => <PeopleChip hue={TYPE_HUE[c.type]}>{label(c.type)}</PeopleChip> },
    { key: "topics", label: "Topics", width: active === "speakers" ? "20%" : "17%", hideUnder: 620, title: (c) => c.topics.join(", "), render: (c) => c.topics.join(", ") },
    { key: "events", label: active === "speakers" ? "Spoke at" : "Events with us", width: active === "speakers" ? "18%" : "13%", hideUnder: 760, title: pastEvents, render: (c) => pastEvents(c) || <span class="muted">{c.hasSpokenForUs ? "Has spoken" : "None yet"}</span> },
    { key: "last", ...sortHeader("last", "Last reached out"), width: active === "speakers" ? "19%" : "18%", phone: "status", title: lastReached, render: outreachSummary },
    { key: "contact", label: "Contact", width: "8%", render: (c) => <ContactLinks email={c.email} linkedin={safeUrl(c.linkedin)} /> },
  ];
  return (
    <>
      <PageActions>
        <button type="button" class="btn btn--primary" onClick={add}><Icon name="plus" size={16} /><span>Add contact</span></button>
      </PageActions>
      <div class="tidy speakers-page tidy-people">
        <p role="status" class="visually-hidden">{notice}</p>
        <Tabs label="Contacts" idPrefix="contacts" active={active}
          tabs={CONTACT_TABS.map((tab) => ({ ...tab, count: list.status === "ready" ? items.filter((c) => belongsTo(c, tab.key)).length : undefined }))}
          onChange={(tab) => setParams({ tab: tab === "all" ? null : tab }, { replace: true })}
        />
        <section class="tidy-people-card" data-people-card="contacts" id="contacts-panel" role="tabpanel" aria-labelledby={`contacts-tab-${active}`}>
          <div class="tidy-people-tools">
            <Toolbar filters={{ id: "contact-filters", clear: hasFilters ? clearFilters : undefined, controls: <>
              <ToolbarSelect aria-label="Speaking history" data-filter-set={spoken || undefined} value={spoken} onChange={(e) => setSpoken(e.currentTarget.value)}>
                <option value="">Spoken or not</option>
                <option value="true">Has spoken for us</option>
                <option value="false">Has not spoken yet</option>
              </ToolbarSelect>
              <ToolbarSelect aria-label="Topic" data-filter-set={topic || undefined} value={topic} onChange={(e) => setTopic(e.currentTarget.value)}>
                <option value="">All topics</option>
                {topics.map((t) => <option key={t} value={t}>{t}</option>)}
              </ToolbarSelect>
            </> }}>
              <ToolbarSearch id="contact-search" label="Find a contact" value={q} placeholder="Name, org or topic" onInput={setQ} />
            </Toolbar>
          </div>
          <Async state={list}>
            {() => sorted.length ? (
              <DataTable compact="people" caption="External Contacts directory" rows={sorted}
                columns={active === "speakers" ? columns.filter((column) => column.key !== "type") : columns}
                rowKey={(c) => c.id} rowData={(c) => ({ "data-contact-row": c.id, "data-person-row": c.id })}
                onOpen={(c) => person.open(c.id)}
              />
            ) : (
              <div class="state people-empty">
                <p class="state-title">{hasFilters ? "No matching contacts" : items.length ? active === "support" ? "No club support contacts yet" : `No ${active} yet` : "No contacts yet"}</p>
                {hasFilters && <button type="button" class="btn" onClick={clearFilters}>Clear filters</button>}
                {!items.length && <button type="button" class="btn btn--primary" onClick={add}>Add your first contact</button>}
              </div>
            )}
          </Async>
        </section>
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
        }}
      >
        <ContactEditor dirty={editDirty} busy={busy} onSubmit={save} submit="Save contact" error={error} leaveTo={leaveTo} onAsked={() => setLeaveTo(null)}
          start={<button type="button" class="btn" data-person-action="log-outreach" disabled={busy} onClick={openLog}>Log outreach</button>}
          note={<p class="drawer-foot-note" role="status">{saved && !editDirty ? "Contact saved." : ""}</p>}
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
        name={contact?.name ?? "Contact"}
        eyebrow="external contact"
        subtitle={contact ? [contact.role, contact.org].filter(Boolean).join(" · ") || undefined : undefined}
        actions={
          contact
            ? [
                { label: "Log outreach", icon: "plus" as const, onClick: openLog, primary: true, data: "log-outreach" },
                ...(contact.email ? [{ label: "Email", icon: "mail" as const, href: `mailto:${contact.email}` }] : []),
                ...(linkedin ? [{ label: "LinkedIn", icon: "link" as const, href: linkedin, external: true }] : []),
              ]
            : []
        }
        stats={
          contact
            ? [
                { label: "Past events", value: pastCount },
                { label: "Outreach logged", value: contact.outreach.length },
                { label: "Last reached out", value: contact.lastOutreach ? fmtDate(contact.lastOutreach.date) : "—" },
              ]
            : []
        }
        status={detailError ? <div class="person-body"><ErrorState error={detailError} onRetry={() => setDetailTry((n) => n + 1)} /></div> : !contact ? <div class="person-body"><p role="status">Loading contact…</p></div> : undefined}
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
        <OutreachForm dirty={outDirty} busy={busy} error={error} onSubmit={log} note={<p class="drawer-foot-note">Reached out by {me.name} (you)</p>}>
            <fieldset class="speakers-fieldset fields" disabled={busy}>
              <p>
                <strong>{contact?.name}</strong>
              </p>
              <label class="field">
                <span class="field-label">When · {effectiveTimezone()}</span>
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
                  presence={outreachLive}
                />
              </label>
              <p class="small muted">
                Latest dated entry updates “Last reached out by”. Contact notes
                stay separate.
              </p>
            </fieldset>
        </OutreachForm>
      </Drawer>
      </div>
    </>
  );
}
interface FormProps {
  dirty: boolean;
  busy: boolean;
  onSubmit: (event: SubmitEvent) => void;
  /** The left of the footer, until a save fails: what went wrong takes its place, always in view. */
  note: ComponentChildren;
  error: string;
  children: ComponentChildren;
}

function ContactEditor({ dirty, busy, onSubmit, note, error, start, children, submit, onKeepDraft, leaveTo, onAsked }: FormProps & {
  submit: string;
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
        <button type="button" class="btn" disabled={busy} onClick={close}>Cancel</button>
        <button type="submit" class="btn btn--primary" disabled={busy}>{busy ? "Saving…" : submit}</button>
      </DrawerFoot>
    </form>
  );
}

function OutreachForm({ dirty, busy, onSubmit, note, error, children }: FormProps) {
  const { close } = useDrawerForm(dirty, busy);
  return (
    <form class="drawer-form" onSubmit={onSubmit}>
      <DrawerBody inert={busy}>{children}</DrawerBody>
      <DrawerFoot>
        {error ? <FootError>{error}</FootError> : note}
        <button type="button" class="btn" disabled={busy} onClick={close}>Cancel</button>
        <button class="btn btn--primary" type="submit" disabled={busy}>{busy ? "Saving…" : "Save outreach"}</button>
      </DrawerFoot>
    </form>
  );
}

function Past({ c }: { c: Contact }) {
  const past = c.events.filter((e) => eventIsPast(e));
  return past.length ? (
    <>
      <span class="cell-sub">Has done an event with us</span>
      {past.map((ev) => (
        <span class="cell-sub" key={ev.id}>
          <a href={`/events?id=${encodeURIComponent(ev.id)}`}>{ev.name}</a>
          {!ev.startsAt && ev.tentativeFrom && <> · {fmtEventDate(ev)}</>}
        </span>
      ))}
    </>
  ) : (
    <span class="muted">No past events yet</span>
  );
}

const TYPE_HUE: Record<Contact["type"], Hue> = { speaker: "blue", mentor: "teal", both: "violet" };
