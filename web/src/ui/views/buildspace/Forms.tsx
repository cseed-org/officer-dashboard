import { useEffect, useRef, useState } from "preact/hooks";
import { BUILDSPACE_STAGES, BUILDSPACE_TRACKS } from "../../../core/constants";
import type {
  BuildspaceData,
  BuildspacePerson,
  BuildspaceProject,
} from "../../../lib/contracts";
import { api, fieldErrors } from "../../../lib/api/client";
import type { Member } from "../../../lib/contracts";
import { DrawerBody, DrawerFoot } from "../../components/Drawer";
import { FootError } from "../../components/FormNote";
import { describe, Field } from "../../components/kit";
import { errorMessage } from "../../components/states";
import { usePresence } from "../../../lib/live";
import { RichText } from "../../richtext/RichText";
import { useTyped } from "./typed";
/** The server takes no more for one project. */
const MENTORS_MAX = 2;

export function ProjectForm({
  b,
  project,
  saved,
  readOnly = false,
}: {
  b: BuildspaceData;
  project?: BuildspaceProject;
  saved: () => void;
  readOnly?: boolean;
}) {
  const newId = useRef(project?.id || crypto.randomUUID()).current;
  const descLive = usePresence(project ? `project:${project.id}` : null, "description", { within: project?.cohortId });
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const typed = useTyped(busy);
  const [track, setTrack] = useState(project?.track || "Software");
  const [stage, setStage] = useState(project?.stage || "Ideating");
  const [picked, setPicked] = useState(() => b.mentors.filter((m) => project?.mentorIds.includes(m.id)).map((m) => m.id));
  const full = picked.length >= MENTORS_MAX;
  return (
    <form
      ref={typed.form}
      class="drawer-form"
      onSubmit={async (e) => {
        e.preventDefault();
        if (busy || readOnly) return;
        const f = new FormData(e.currentTarget);
        setBusy(true);
        setError("");
        try {
          await api("buildspaceProjectSave", {
            params: { id: newId },
            body: {
              name: String(f.get("name")),
              description: String(f.get("description")),
              track: String(f.get("track")) as BuildspaceProject["track"],
              stage: String(f.get("stage")) as BuildspaceProject["stage"],
              links: String(f.get("links"))
                .split("\n")
                .map((s) => s.trim())
                .filter(Boolean),
              mentorIds: f.getAll("mentors").map(String),
              // A project's cohort is fixed at creation; the server ignores it on update.
              ...(project ? {} : { cohortId: b.cohortId ?? undefined }),
            },
          });
          descLive?.saved(String(f.get("description")));
          typed.saved();
          saved();
        } catch (err) {
          setError(errorMessage(err));
        } finally {
          setBusy(false);
        }
      }}
    >
      <DrawerBody inert={busy}>
        <div class="fields motion-list">
          <Field id="bs-project-name" label="Project name">
            <input class="input" name="name" required maxLength={200} defaultValue={project?.name} {...describe("bs-project-name")} />
          </Field>
          <Field id="bs-project-description" label="Description">
            <RichText
              name="description"
              maxLength={10000}
              defaultValue={project?.description ?? ""}
              disabled={readOnly}
              presence={descLive}
              {...describe("bs-project-description")}
            />
          </Field>
          <div class="fields-2">
            <Field id="bs-project-track" label="Track">
              <select
                class="select"
                name="track"
                value={track}
                onInput={(e) => setTrack(e.currentTarget.value as typeof track)}
                {...describe("bs-project-track")}
              >
                {BUILDSPACE_TRACKS.map((t) => (
                  <option>{t}</option>
                ))}
              </select>
            </Field>
            <Field id="bs-project-stage" label="Stage">
              <select
                class="select"
                name="stage"
                value={stage}
                onInput={(e) => setStage(e.currentTarget.value as typeof stage)}
                {...describe("bs-project-stage")}
              >
                {BUILDSPACE_STAGES.map((t) => (
                  <option>{t}</option>
                ))}
              </select>
            </Field>
          </div>
          <fieldset class="field bs-mentor-pick" aria-describedby="bs-mentors-hint">
            <legend class="field-label">Mentors, up to two</legend>
            {b.mentors.length ? (
              b.mentors.map((m) => (
                <label class="check">
                  <input
                    type="checkbox"
                    name="mentors"
                    value={m.id}
                    checked={picked.includes(m.id)}
                    disabled={full && !picked.includes(m.id)}
                    onInput={(e) => {
                      const on = e.currentTarget.checked;
                      setPicked((ids) => (on ? [...ids, m.id] : ids.filter((id) => id !== m.id)));
                    }}
                  />
                  <span>
                    {[m.name, m.org].filter(Boolean).join(" · ")}
                    {!m.available && <span class="muted"> · unavailable</span>}
                    {m.maxProjects !== null && <span class="muted"> · {m.load}/{m.maxProjects} projects</span>}
                  </span>
                </label>
              ))
            ) : (
              <p class="flush">
                Add a mentor in <a href="/contacts">External Contacts</a> first.
              </p>
            )}
            {full && b.mentors.length > MENTORS_MAX && (
              <p class="field-hint" id="bs-mentors-hint" role="status">
                Two are chosen. Untick one to choose another.
              </p>
            )}
          </fieldset>
          <Field id="bs-project-links" label="Links" hint="One per line.">
            <textarea
              class="textarea"
              name="links"
              rows={3}
              defaultValue={project?.links.join("\n")}
              placeholder="https://github.com/your-team/project"
              {...describe("bs-project-links", undefined, true)}
            />
          </Field>
        </div>
      </DrawerBody>
      <DrawerFoot>
        {error ? <FootError>{error}</FootError> : <span class="drawer-foot-note" />}
        <button type="button" class="btn" disabled={busy} onClick={typed.close}>
          Cancel
        </button>
        <button class="btn btn--primary" disabled={busy || readOnly}>
          {busy ? "Saving…" : "Save project"}
        </button>
      </DrawerFoot>
    </form>
  );
}
export function PersonForm({
  b,
  person,
  saved,
  readOnly = false,
}: {
  b: BuildspaceData;
  person?: BuildspacePerson;
  saved: () => void;
  readOnly?: boolean;
}) {
  const newId = useRef(person?.id || crypto.randomUUID()).current;
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const typed = useTyped(busy);
  const [projectId, setProjectId] = useState(person?.projectId || "");
  const [fields, setFields] = useState<Record<string, string>>({});
  const projects = b.projects.filter((p) => !p.archivedAt || p.id === person?.projectId);
  return (
    <form
      ref={typed.form}
      class="drawer-form"
      onSubmit={async (e) => {
        e.preventDefault();
        if (busy || readOnly) return;
        const f = new FormData(e.currentTarget);
        setBusy(true);
        setError("");
        try {
          setFields({});
          await api("buildspacePersonSave", {
            params: { id: newId },
            body: {
              name: String(f.get("name")),
              projectId: String(f.get("projectId")),
              joinedOn: String(f.get("joinedOn")),
              memberId: String(f.get("memberId") || "") || null,
              discordId: String(f.get("discordId")) || null,
              designation: String(f.get("designation") || ""),
              pronouns: String(f.get("pronouns") || ""),
              bio: String(f.get("bio") || ""),
              email: String(f.get("email") || "").trim() || null,
            },
          });
          typed.saved();
          saved();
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
          <Field id="bs-person-name" label="Builder name" error={fields.name}>
            <input class="input" name="name" required maxLength={200} defaultValue={person?.name} {...describe("bs-person-name", fields.name)} />
          </Field>
          <div class="fields-2">
            <Field id="bs-person-project" label="Project" error={fields.projectId}>
              <select
                class="select"
                name="projectId"
                required
                value={projectId}
                onInput={(e) => setProjectId(e.currentTarget.value)}
                {...describe("bs-person-project", fields.projectId)}
              >
                <option value="" disabled>
                  Choose a project
                </option>
                {projects.map((p) => (
                  <option value={p.id}>{p.name}</option>
                ))}
              </select>
            </Field>
            <Field id="bs-person-joined" label="Joined on" error={fields.joinedOn}>
              <input class="input" type="date" required name="joinedOn" defaultValue={person?.joinedOn || b.today} {...describe("bs-person-joined", fields.joinedOn)} />
            </Field>
          </div>
          <div class="fields-2">
            <Field id="bs-person-role" label="Designation" error={fields.designation}>
              <input
                class="input"
                name="designation"
                maxLength={80}
                placeholder="Hardware lead, Designer, Founder…"
                defaultValue={person?.designation || ""}
                {...describe("bs-person-role", fields.designation)}
              />
            </Field>
            <Field id="bs-person-pronouns" label="Pronouns" error={fields.pronouns}>
              <input class="input" name="pronouns" maxLength={40} defaultValue={person?.pronouns || ""} {...describe("bs-person-pronouns", fields.pronouns)} />
            </Field>
          </div>
          <div class="fields-2">
            <Field id="bs-person-email" label="Email" error={fields.email}>
              <input class="input" type="email" name="email" maxLength={254} defaultValue={person?.email || ""} {...describe("bs-person-email", fields.email)} />
            </Field>
            <Field id="bs-person-discord" label="Discord user ID" error={fields.discordId}>
              <input class="input" name="discordId" inputMode="numeric" pattern="[0-9]{17,20}" defaultValue={person?.discordId || ""} {...describe("bs-person-discord", fields.discordId)} />
            </Field>
          </div>
          <MemberPicker initial={person?.memberId ?? null} />
          <Field id="bs-person-bio" label="Short bio" error={fields.bio}>
            <textarea class="textarea" name="bio" rows={3} maxLength={500} defaultValue={person?.bio || ""} {...describe("bs-person-bio", fields.bio)} />
          </Field>
        </div>
      </DrawerBody>
      <DrawerFoot>
        {error ? <FootError>{error}</FootError> : <span class="drawer-foot-note" />}
        <button type="button" class="btn" disabled={busy} onClick={typed.close}>
          Cancel
        </button>
        <button class="btn btn--primary" disabled={busy || readOnly || !projects.length}>
          {busy ? "Saving…" : "Save builder"}
        </button>
      </DrawerFoot>
    </form>
  );
}

const memberName = (m: Member) => `${m.preferred_name || m.first_name} ${m.last_name}`.trim();

/**
 * Links a builder to their Members record by searching the mirror (name or email) instead of
 * typing an ID. Builders who onboard through the portal are linked by email automatically.
 * Submits as the `memberId` form field; Clear unlinks.
 */
export function MemberPicker({ initial }: { initial: string | null }) {
  const [id, setId] = useState<string | null>(initial);
  const [label, setLabel] = useState<string>(initial ? "Linked member record" : "");
  const [q, setQ] = useState("");
  /** The answer to `q` as it is now; null while there is none. */
  const [results, setResults] = useState<Member[] | null>(null);
  const [error, setError] = useState("");
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [active, setActive] = useState(0);
  /** Escape closed the list; the next words open it again. */
  const [dismissed, setDismissed] = useState(false);
  /** The words in the field now, before any render: an answer to other words is dropped. */
  const words = useRef("");
  const listId = useRef(`member-picker-${Math.random().toString(36).slice(2)}`).current;
  useEffect(() => {
    if (!initial) return;
    const ctrl = new AbortController();
    api("memberDetail", { params: { id: initial }, signal: ctrl.signal })
      .then((r) => setLabel(`${memberName(r.member)}${r.member.uw_email ? ` · ${r.member.uw_email}` : ""}`))
      .catch(() => setLabel(`Member ${initial}`));
    return () => ctrl.abort();
  }, [initial]);
  const term = q.trim();
  const shown = dismissed ? null : results;
  const search = (text: string) => {
    setQ(text);
    if (text.trim() === words.current) return;
    words.current = text.trim();
    setDismissed(false);
    setResults(null);
    setError("");
    setFailed(false);
  };
  useEffect(() => {
    if (term.length < 2) return;
    const ctrl = new AbortController();
    const t = setTimeout(() => {
      api("membersList", { query: { q: term, limit: 8 }, signal: ctrl.signal })
        .then((r) => {
          if (ctrl.signal.aborted || words.current !== term) return;
          setResults(r.items);
          setActive(0);
          setError(r.connected ? "" : "The Members mirror isn't connected, so there is nothing to search yet.");
        })
        .catch((e) => {
          if (ctrl.signal.aborted || words.current !== term) return;
          setError(errorMessage(e));
          setFailed(true);
        });
    }, 200);
    return () => {
      clearTimeout(t);
      ctrl.abort();
    };
  }, [term, attempt]);
  const pick = (m: Member) => {
    setId(m.person_id);
    setLabel(`${memberName(m)}${m.uw_email ? ` · ${m.uw_email}` : ""}`);
    search("");
  };
  return (
    <div class="lp-member-picker" data-member-picker>
      <input type="hidden" name="memberId" value={id ?? ""} />
      {id ? (
        <div class="lp-picked">
          <span>
            <span class="field-label">Member record</span>
            <strong>{label}</strong>
          </span>
          <button type="button" class="btn btn--small" onClick={() => { setId(null); setLabel(""); }}>
            Clear
          </button>
        </div>
      ) : (
        <label class="field">
          <span class="field-label">
            Member record
          </span>
          <input
            class="input"
            type="search"
            role="combobox"
            list={undefined}
            aria-expanded={!!shown?.length}
            aria-controls={listId}
            aria-autocomplete="list"
            aria-activedescendant={shown?.length ? `${listId}-${active}` : undefined}
            placeholder="Search members by name or email"
            value={q}
            onInput={(e) => search(e.currentTarget.value)}
            onKeyDown={(e) => {
              // Enter chooses a match. It never saves the form while the search has words in it.
              if (e.key === "Enter" && term) e.preventDefault();
              // Only the list closes, not the form around it.
              if (e.key === "Escape" && shown) { e.preventDefault(); setDismissed(true); }
              if (!shown?.length || words.current !== term) return;
              if (e.key === "ArrowDown") { e.preventDefault(); setActive((a) => Math.min(a + 1, shown.length - 1)); }
              else if (e.key === "ArrowUp") { e.preventDefault(); setActive((a) => Math.max(a - 1, 0)); }
              else if (e.key === "Enter") { pick(shown[active]!); }
            }}
          />
        </label>
      )}
      {!id && shown && (
        <ul class="lp-picker-list" role="listbox" id={listId}>
          {shown.length ? (
            shown.map((m, i) => (
              <li
                key={m.person_id}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={i === active}
                onMouseDown={(e) => { e.preventDefault(); pick(m); }}
              >
                <strong>{memberName(m)}</strong>
                <span class="muted small">{[m.uw_email, m.major, m.grad_year].filter(Boolean).join(" · ")}</span>
              </li>
            ))
          ) : (
            <li class="muted small" role="option" aria-disabled="true" aria-selected={false}>No members match.</li>
          )}
        </ul>
      )}
      {!id && term.length >= 2 && !results && !error && <p class="field-hint" role="status">Searching…</p>}
      {error && (
        <p class={failed ? "field-error" : "field-hint"} role={failed ? "alert" : "status"}>
          {error}{" "}
          {failed && (
            <button type="button" class="linkish" onClick={() => { setError(""); setFailed(false); setAttempt((n) => n + 1); }}>
              Try again
            </button>
          )}
        </p>
      )}
    </div>
  );
}
