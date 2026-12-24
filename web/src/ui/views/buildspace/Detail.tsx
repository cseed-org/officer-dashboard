import { safeUrl } from "../../../lib/url";
import { LoadHistory } from "../../components/LoadHistory";
import { DueDate } from "../../components/DueDate";
import type { PurchaseStatus } from "../../../lib/domain";
import { useLayoutEffect, useState } from "preact/hooks";
import type {
  BuildspaceActivity,
  BuildspaceData,
  BuildspacePerson,
  BuildspaceProject,
} from "../../../lib/contracts";
import { api } from "../../../lib/api/client";
import { pushEntry } from "./history";
import { href } from "../../../lib/routes";
import { fmtDate } from "../../../lib/format";
import { useSending } from "../../components/forms";
import { Badge, Field, StatusBadge } from "../../components/kit";
import { DrawerTools, useDrawerForm } from "../../components/Drawer";
import { RowMenu } from "../../components/people";
import { DrawerTabs } from "../../components/PersonDrawer";
import { Empty, errorMessage, Notice } from "../../components/states";
import { usePresence } from "../../../lib/live";
import { RichText } from "../../richtext/RichText";
import { RichTextView } from "../../richtext/RichTextView";
import { plainText } from "../../richtext/plain";
import { ActivityBadge, StageBadge } from "./badges";
import type { LifecycleAction } from "./lifecycle";
import {
  kindLabel,
  VISIBILITY_LABEL,
  missed,
  openActivity,
  projectActivities,
  projectMentors,
  projectPeople,
} from "./model";
const SECTIONS = ["overview", "timeline", "requests", "purchases", "absences", "add entry"] as const;

export function BuildspaceDetail({
  b,
  person,
  project,
  reload,
  loadOlder,
  onPerson,
  section,
  onSending,
  lifecycle = [],
  lifecycleError,
  readOnly = false,
}: {
  b: BuildspaceData;
  person?: BuildspacePerson;
  project: BuildspaceProject;
  reload: () => void;
  loadOlder?: (signal: AbortSignal) => Promise<void>;
  onPerson: (id: string) => void;
  section?: string;
  /** An entry is being sent: with `section`, the tabs are the caller's and have to wait. */
  onSending?: (sending: boolean) => void;
  /** Archive / restore for this project, and delete, which is in the pop-up's More menu. */
  lifecycle?: LifecycleAction[];
  /** Shown in here: the record is a modal over the page. */
  lifecycleError?: string;
  /** The cohort is archived: no edits, no new entries. */
  readOnly?: boolean;
}) {
  const [localTab, setTab] = useState("overview"),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [message, setMessage] = useState("");
  const { form, busy: sending, send } = useSending(undefined, true);
  // Leaving the form drops what was typed, which a refused entry still needs.
  useDrawerForm(false, sending);
  useLayoutEffect(() => {
    onSending?.(sending);
    return () => onSending?.(false);
  }, [sending, onSending]);
  // Both writes report in the same place, so one waits for the other.
  const writing = busy || sending;
  const tab = section ?? localTab;
  const activities = projectActivities(project.id, b, person?.id);
  const mentors = projectMentors(project, b),
    people = projectPeople(project, b);
  const timeline = activities.filter((a) =>
    ["weekly", "mentor"].includes(a.kind),
  );
  const items =
    tab === "timeline"
      ? timeline
      : tab === "requests"
        ? activities.filter((a) => a.kind === "request")
        : tab === "purchases"
          ? activities.filter((a) => a.kind === "purchase")
          : activities.filter((a) => a.kind === "absence");
  const [kind, setKind] = useState<BuildspaceActivity["kind"]>("weekly");
  const descLive = usePresence(`project:${project.id}`, "description", { within: project.cohortId });
  const bodyLive = usePresence(`project:${project.id}`, "activity", { overwrites: false });
  const [builderId, setBuilderId] = useState(person?.id || "");
  // The server refuses entries and resolves on an archived project, and entries for an archived builder.
  const locked = readOnly || project.archivedAt !== null;
  const builderArchived = people.some((p) => p.id === builderId && p.archivedAt !== null);
  const [entryStatus, setEntryStatus] =
    useState<BuildspaceActivity["status"]>("on-track");
  const [visibility, setVisibility] =
    useState<BuildspaceActivity["visibility"]>("officers");
  const resolve = async (a: BuildspaceActivity) => {
    setBusy(true);
    setError("");
    try {
      await api("buildspaceActivityResolve", { params: { id: a.id } });
      reload();
      setMessage("Request marked resolved.");
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="bs-detail">
      <DrawerTools>
        <RowMenu label="More actions" items={lifecycle.filter((l) => l.danger).map((l) => ({ label: l.label, danger: true, disabled: sending || !!l.disabled, onSelect: l.run }))} />
      </DrawerTools>
      {lifecycleError && <Notice tone="negative">{lifecycleError}</Notice>}
      {!section && <div class="bs-detail-meta">
        <span class="bs-track" data-track={project.track}>
          {project.track}
        </span>
        <StageBadge stage={project.stage} />
        {project.archivedAt !== null && (
          <Badge tone="neutral">Archived</Badge>
        )}
        <span class="action-row" inert={sending}>
          {!locked && (
            <button
              type="button"
              class="btn btn--small"
              onClick={() => pushEntry({ edit: "project" })}
            >
              Edit project
            </button>
          )}
          {lifecycle.filter((l) => !l.danger).map((l) => (
            <button key={l.data} type="button" class="btn btn--small" data-lifecycle={l.data} onClick={l.run}>
              {l.label}
            </button>
          ))}
        </span>
      </div>}
      {!section && lifecycle.some((l) => l.disabled && l.reason) && (
        <p class="bs-muted small">{lifecycle.find((l) => l.disabled && l.reason)!.reason}</p>
      )}
      {!mentors.length && !locked && (
        <Notice tone="attention">
          No mentor assigned.{!section && " Edit this project to assign one or two mentors."}
        </Notice>
      )}
      {!section && (
        <DrawerTabs
          id="bs-record"
          name={project.name}
          active={tab}
          onChange={(t) => !sending && setTab(t)}
          tabs={SECTIONS.map((t) => ({ key: t as string, label: t[0]!.toUpperCase() + t.slice(1) }))}
        />
      )}
      {error && <Notice tone="negative">{error}</Notice>}
      {message && <Notice tone="positive">{message}</Notice>}
      <div
        class="bs-detail-panel tab-panel"
        key={tab}
        {...(!section && { id: "bs-record-t-panel", role: "tabpanel", "aria-labelledby": `bs-record-t-tab-${tab}` })}
      >
        {tab === "overview" ? (
          <>
            <section>
              <h3>The project</h3>
              <RichTextView value={project.description} presence={descLive} empty={<p>No description yet.</p>} />
              {project.links.map((l) => (
                <p>
                  <a href={safeUrl(l) ?? undefined} target="_blank" rel="noreferrer">
                    {l}
                  </a>
                </p>
              ))}
            </section>
            <section>
              <h3>
                {person ? "Partners" : "Builders"}{" "}
                <span class="bs-count">
                  {people.filter((p) => p.id !== person?.id).length}
                </span>
              </h3>
              <div class="bs-person-list motion-list">
                {people
                  .filter((p) => p.id !== person?.id)
                  .map((p) => (
                    <button
                      key={p.id}
                      onClick={() => onPerson(p.id)}
                    >
                      <span>{p.name}</span>
                      <span class={missed(p, b) ? "bs-alert" : "bs-muted"}>
                        {missed(p, b) ? "Awaiting check-in" : "Checked in"}
                      </span>
                    </button>
                  ))}
              </div>
            </section>
            <section>
              <h3>Mentors</h3>
              {!mentors.length && <p class="bs-muted">No mentor assigned.</p>}
              {mentors.map((m) => (
                <p>
                  <button type="button" class="bs-link" onClick={() => pushEntry({ person: null, project: null, contact: m.id })}>
                    {m.name}
                  </button>
                  <span class="bs-sub">{[m.org, m.topics.join(", ")].filter(Boolean).join(" · ")}</span>
                </p>
              ))}
            </section>
            <section>
              <h3>Latest check-in</h3>
              {timeline[0] ? (
                <p>
                  {plainText(timeline[0].body)}
                  <span class="bs-sub">
                    <time dateTime={timeline[0].date}>{fmtDate(timeline[0].date)}</time> · {kindLabel[timeline[0].kind]}
                  </span>
                </p>
              ) : (
                <p class="bs-muted">No check-ins yet.{!locked && " Add the first entry."}</p>
              )}
            </section>
          </>
        ) : tab === "add entry" ? (
          <form class="bs-form motion-list" ref={form} inert={sending} onSubmit={(e) => {
              e.preventDefault();
              setError("");
              setMessage("");
              const el = e.currentTarget;
              const f = new FormData(el);
              void send(async () => {
                try {
                  await api("buildspaceActivityCreate", {
                    body: {
                      projectId: project.id,
                      personId: String(f.get("personId") || "") || null,
                      mentorId: String(f.get("mentorId") || "") || null,
                      kind,
                      date: String(f.get("date")),
                      body: String(f.get("body")),
                      status: String(f.get("status")) as BuildspaceActivity["status"],
                      purchaseId: String(f.get("purchaseId") || "") || null,
                      visibility,
                    },
                  });
                  el.reset();
                  reload();
                  setMessage("Entry added.");
                  setTab(
                    kind === "weekly" || kind === "mentor"
                      ? "timeline"
                      : kind === "request"
                        ? "requests"
                        : kind === "purchase"
                          ? "purchases"
                          : "absences",
                  );
                } catch (err) {
                  setError(errorMessage(err));
                }
              });
            }}
          >
            <Field id="entry-kind" label="Entry type">
              <select
                id="entry-kind"
                class="select"
                value={kind}
                onChange={(e) => {
                  const next = e.currentTarget.value as typeof kind;
                  setKind(next);
                  setEntryStatus(next === "request" || next === "purchase" ? "open" : "on-track");
                }}
              >
                {Object.entries(kindLabel).map(([v, l]) => (
                  <option value={v}>{l}</option>
                ))}
              </select>
            </Field>
            <Field id="entry-builder" label="Builder">
              <select
                id="entry-builder"
                class="select"
                name="personId"
                required={kind === "weekly"}
                value={builderId}
                onChange={(e) => setBuilderId(e.currentTarget.value)}
              >
                <option value="">
                  {kind === "weekly" ? "Choose builder" : "Whole project"}
                </option>
                {people.map((p) => (
                  <option value={p.id}>{p.name}</option>
                ))}
              </select>
            </Field>
            {kind === "mentor" && (
              <Field id="entry-mentor" label="Mentor">
                <select id="entry-mentor" class="select" name="mentorId" required>
                  <option value="">Choose mentor</option>
                  {mentors.map((m) => (
                    <option value={m.id}>{m.name}</option>
                  ))}
                </select>
              </Field>
            )}
            <Field id="entry-date" label="Date">
              <input
                id="entry-date"
                class="input"
                type="date"
                name="date"
                required
                defaultValue={b.today}
              />
            </Field>
            <Field id="entry-body" label={kind === "absence" ? "Reason / context" : "Update / notes"}>
              <RichText id="entry-body" name="body" required maxLength={10000} size="short" presence={bodyLive} />
            </Field>
            <Field id="entry-status" label="Status">
              <select
                id="entry-status"
                class="select"
                name="status"
                key={kind}
                value={entryStatus}
                onChange={(e) => setEntryStatus(e.currentTarget.value as typeof entryStatus)}
              >
                {kind === "request" || kind === "purchase" ? (
                  <option value="open">Open</option>
                ) : (
                  <>
                    <option value="on-track">On track</option>
                    <option value="needs-help">Needs help</option>
                  </>
                )}
                <option value="resolved">Resolved</option>
              </select>
            </Field>
            <Field id="entry-visibility" label="Who can see this">
              <select
                id="entry-visibility"
                class="select"
                name="visibility"
                data-visibility
                value={visibility}
                onChange={(e) => setVisibility(e.currentTarget.value as typeof visibility)}
              >
                <option value="officers">{VISIBILITY_LABEL.officers}</option>
                <option value="mentors">{VISIBILITY_LABEL.mentors}</option>
                <option value="team">{VISIBILITY_LABEL.team}</option>
              </select>
            </Field>
            {kind === "purchase" && (
              <>
                <Field id="entry-purchase" label="Finance request ID">
                  <input id="entry-purchase" class="input" name="purchaseId" maxLength={64} />
                </Field>
                <p class="bs-muted">
                  Copy the ID from a{" "}
                  <a href={href.finance()}>Finance request</a> URL to keep its
                  live status linked. Leave blank to record a purchase need
                  before submission.
                </p>
              </>
            )}
            <button class="btn btn--primary" disabled={writing || locked || builderArchived}>
              {sending ? "Saving…" : "Add entry"}
            </button>
          </form>
        ) : items.length ? (
          <ol class="bs-timeline motion-list">
            {items.map((a) => (
              <li key={a.id}>
                <div class="bs-timeline-head">
                  <span>{kindLabel[a.kind]}</span>
                  <time dateTime={a.date}>{fmtDate(a.date)}</time>
                </div>
                <RichTextView value={a.body} />
                <div class="bs-activity-meta">
                  {a.purchaseStatus ? <StatusBadge status={a.purchaseStatus as PurchaseStatus} /> : <ActivityBadge status={a.status} />}
                  {a.purchaseNeededBy && (
                    <span class="bs-due">
                      needed by{" "}
                      <DueDate
                        date={a.purchaseNeededBy}
                        status={(a.purchaseStatus ?? "closed") as PurchaseStatus}
                        short
                      />
                    </span>
                  )}
                  <span>
                    {a.personId && a.personId !== person?.id && b.people.some((p) => p.id === a.personId)
                      ? <button class="bs-title" onClick={() => onPerson(a.personId!)}>{b.people.find((p) => p.id === a.personId)?.name || "Former builder"}</button>
                      : a.personId ? (b.people.find((p) => p.id === a.personId)?.name || "Former builder") : "Whole project"}
                    {a.mentorId &&
                      ` · ${mentors.find((m) => m.id === a.mentorId)?.name || "Former mentor"}`}{" "}
                    · {a.source === "discord" ? "Discord" : a.authorName ? `by ${a.authorName}` : "Manual"}
                  </span>
                  <span class="lp-visibility" data-visibility={a.visibility} title="Who can see this entry outside the officer dashboard">
                    {VISIBILITY_LABEL[a.visibility]}
                  </span>
                </div>
                {a.purchaseId ? (
                  <a href={href.request(a.purchaseId)}>
                    Open finance request: {a.purchaseTitle}
                  </a>
                ) : (
                  !locked && openActivity(a) && (
                    <button
                      class="btn"
                      disabled={writing}
                      onClick={() => resolve(a)}
                    >
                      Mark resolved
                    </button>
                  )
                )}
              </li>
            ))}
          </ol>
        ) : (
          <Empty title={`No ${tab} yet`}>
            {!locked && "Add an entry to keep the project’s history together."}
          </Empty>
        )}
      </div>
      {tab !== "add entry" && b.activityNextCursor && loadOlder && <LoadHistory key={b.activityNextCursor} load={loadOlder} />}
    </div>
  );
}
