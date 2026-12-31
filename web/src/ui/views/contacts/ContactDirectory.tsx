import { useLayoutEffect, useState } from "preact/hooks";
import type { Contact, ContactType } from "../../../lib/contracts";
import type { useApi } from "../../../lib/api/useApi";
import { ContactLinks, PersonCell, sortBy, sortHeaders, type Sort } from "../../components/PeopleTable";
import { Dash, DataTable, Tabs, type Column } from "../../components/kit";
import { Toolbar, ToolbarSearch, ToolbarSelect } from "../../components/Toolbar";
import { setParams, useSearch } from "../../../lib/nav";
import { plural, safeUrl, fmtDate, fmtShort, eventIsPast, todayPacific } from "../../../lib/format";
import { Icon } from "../../components/Icon";
import { Async } from "../../components/states";
import type { ResponseOf } from "../../../lib/api/client";
import { outcomeLabel, label } from "./labels";
import { TypeChips, typeOfTab, typesOf, typeTab } from "./types";

export function ContactDirectory({ list, loaded, typeList, types: loadedTypes, officers, onAdd, onOpen, onType }: {
  list: ReturnType<typeof useApi<"contactsList">>;
  /** The contacts as last read: they stay while the list is read again. */
  loaded: ResponseOf<"contactsList"> | undefined;
  typeList: ReturnType<typeof useApi<"contactTypesList">>;
  /** The types as last read. */
  types: ContactType[] | undefined;
  /** Their names tell two officers with one first name apart. */
  officers: ReturnType<typeof useApi<"officersList">>;
  onAdd: () => void;
  onOpen: (id: string) => void;
  /** Edit a type, or make one. */
  onType: (type: ContactType | "new") => void;
}) {
  const [sort, setSort] = useState<Sort<"name" | "last"> | null>({ key: "name", dir: "asc" });
  const [q, setQ] = useState("");
  const [spoken, setSpoken] = useState("");
  const search = useSearch();
  const types = loadedTypes ?? [];
  const type = typeOfTab(types, search.get("tab"));
  const active = type ? typeTab(type.id) : "all";
  const speakers = type?.id === "speaker";
  const inTab = (c: Contact) => !type || c.types.includes(type.id);
  // The bar scrolls when the types don't fit: the open tab stays in view, also when counts,
  // names or the buttons beside the bar change the widths.
  useLayoutEffect(() => {
    const tab = document.getElementById(`contacts-tab-${active}`);
    const bar = tab?.parentElement;
    if (!tab || !bar) return;
    const show = () => {
      if (tab.offsetLeft < bar.scrollLeft || tab.offsetLeft + tab.offsetWidth > bar.scrollLeft + bar.clientWidth) bar.scrollLeft = tab.offsetLeft - (bar.clientWidth - tab.offsetWidth) / 2;
    };
    show();
    const sizes = new ResizeObserver(show);
    for (const el of [bar, ...bar.children]) sizes.observe(el);
    return () => sizes.disconnect();
  }, [active, types.length]);
  const [topic, setTopic] = useState("");
  const items = loaded?.items ?? [];
  const topics = [
    ...new Map(
      items.flatMap((c) => c.topics).map((t) => [t.toLocaleLowerCase(), t]),
    ).values(),
  ].sort();
  const filtered = items.filter(
    (c) =>
      (!spoken || c.hasSpokenForUs === (spoken === "true")) &&
      inTab(c) &&
      (!topic ||
        c.topics.some(
          (t) => t.toLocaleLowerCase() === topic.toLocaleLowerCase(),
        )) &&
      `${c.name} ${c.org} ${c.role} ${c.email} ${c.topics.join(" ")}`
        .toLocaleLowerCase()
        .includes(q.trim().toLocaleLowerCase()),
  );
  const sorted = sortBy(filtered, sort, (c, k) => (k === "name" ? c.name : c.lastOutreach?.date ?? null));
  const clearFilters = () => {
    setQ("");
    setSpoken("");
    setTopic("");
  };
  const hasFilters = !!(q || spoken || topic);
  const sortHeader = sortHeaders(sort, setSort);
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
    { key: "name", ...sortHeader("name", "Name"), primary: true, width: "20%", title: (c) => c.name, render: (c) => <PersonCell id={c.id} name={c.name} sub={c.org || c.role} onOpen={() => onOpen(c.id)} /> },
    { key: "organization", label: "Organization", width: speakers ? "19%" : "20%", title: organization, render: (c) => organization(c) ? <>{c.org}{c.role && <span class="muted">{c.org && " · "}{c.role}</span>}</> : <Dash /> },
    { key: "type", label: "Type", width: "190px", hideUnder: 1000, title: (c) => typesOf(c.types, types).map((t) => t.name).join(", "), render: (c) => typesOf(c.types, types).length ? <span class="contact-type-cell"><TypeChips ids={c.types} types={types} max={2} /></span> : <Dash /> },
    { key: "topics", label: "Topics", width: speakers ? "20%" : "17%", hideUnder: 620, title: (c) => c.topics.join(", "), render: (c) => c.topics.join(", ") || <Dash /> },
    { key: "events", label: speakers ? "Spoke at" : "Events with us", width: speakers ? "18%" : "13%", hideUnder: 760, title: pastEvents, render: (c) => pastEvents(c) || <span class="muted">{c.hasSpokenForUs ? "Has spoken" : "None yet"}</span> },
    { key: "last", ...sortHeader("last", "Last reached out"), width: speakers ? "19%" : "16%", phone: "status", title: lastReached, render: outreachSummary },
    { key: "contact", label: "Contact", width: "8%", render: (c) => <ContactLinks email={c.email} linkedin={safeUrl(c.linkedin)} /> },
  ];
  return (
    <>
        <div class="contact-types-bar">
          <Tabs label="Contacts" idPrefix="contacts" active={active}
            tabs={[
              { key: "all", label: "Everyone", count: loaded ? items.length : undefined },
              ...types.map((t) => ({ key: typeTab(t.id), label: t.name, count: loaded ? items.filter((c) => c.types.includes(t.id)).length : undefined })),
            ]}
            onChange={(tab) => setParams({ tab: tab === "all" ? null : tab }, { replace: true })}
          />
          {type && <button type="button" class="icon-btn" aria-label={`Edit type ${type.name}`} title={`Edit type ${type.name}`} onClick={() => onType(type)}><Icon name="pen" size={16} /></button>}
          {loadedTypes && <button type="button" class="icon-btn" aria-label="Add type" title="Add type" onClick={() => onType("new")}><Icon name="plus" size={16} /></button>}
        </div>
        <section class="tidy-card" data-people-card="contacts" id="contacts-panel" role="tabpanel" aria-labelledby={`contacts-tab-${active}`}>
          <div class="tidy-card-tools">
            <Toolbar filters={{ id: "contact-filters", on: Number(!!spoken) + Number(!!topic), clear: hasFilters ? clearFilters : undefined, controls: <>
              <ToolbarSelect wide aria-label="Speaking history" data-filter-set={spoken || undefined} value={spoken} onChange={(e) => setSpoken(e.currentTarget.value)}>
                <option value="">Spoken or not</option>
                <option value="true">Has spoken for us</option>
                <option value="false">Has not spoken yet</option>
              </ToolbarSelect>
              <ToolbarSelect wide aria-label="Topic" data-filter-set={topic || undefined} value={topic} onChange={(e) => setTopic(e.currentTarget.value)}>
                <option value="">All topics</option>
                {topics.map((t) => <option key={t} value={t}>{t}</option>)}
              </ToolbarSelect>
            </> }}>
              <ToolbarSearch id="contact-search" label="Find a contact" value={q} placeholder="Name, org or topic" onInput={setQ} />
            </Toolbar>
          </div>
          <Async state={!loadedTypes ? typeList.status === "error" ? typeList : { status: "loading" } : loaded ? { status: "ready", data: loaded } : list}>
            {() => sorted.length ? (<>
              <DataTable compact="people" caption="External Contacts directory" rows={sorted}
                columns={speakers ? columns.filter((column) => column.key !== "type") : columns}
                rowKey={(c) => c.id} rowData={(c) => ({ "data-contact-row": c.id, "data-person-row": c.id })}
                onOpen={(c) => onOpen(c.id)}
              />
              <p class="list-foot" data-contact-count>{hasFilters ? `${sorted.length} of ` : ""}{plural(items.filter(inTab).length, "contact")}</p>
            </>) : (
              <div class="state people-empty">
                <p class="state-title">{hasFilters ? "No contacts match." : items.length && type ? `No ${type.name} contacts yet` : "No contacts yet"}</p>
                {hasFilters && <button type="button" class="btn" onClick={clearFilters}>Clear filters</button>}
                {!items.length && <button type="button" class="btn btn--primary" onClick={onAdd}>Add your first contact</button>}
              </div>
            )}
          </Async>
        </section>
    </>
  );
}
