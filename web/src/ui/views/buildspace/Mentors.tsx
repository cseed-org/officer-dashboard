/**
 * The mentor roster (Mentors tab, table layout), the mentor's record pop-up and the Auto-assign
 * mentors dialog (docs/launchpad-cohorts.md). Availability, caps, portal invites and auto-assign
 * need Manage Launchpad. Auto-assign previews a random, even spread and applies exactly the pairs
 * shown, all or none.
 */
import { useEffect, useRef, useState } from "preact/hooks";
import type { BuildspaceData, BuildspaceProject, LaunchpadMentor } from "../../../lib/contracts";
import { api, ApiCallError, type ResponseOf } from "../../../lib/api/client";
import { useAsk } from "../../components/ask";
import { Drawer } from "../../components/Drawer";
import { DataTable, Field, type Column } from "../../components/kit";
import { PeopleChip, PersonCell } from "../../components/PeopleTable";
import { RowMenu } from "../../components/people";
import { PersonDrawer, PersonFacts, PersonSection } from "../../components/PersonDrawer";
import { Empty, errorMessage, Loading, Notice } from "../../components/states";
import { currentParams } from "../../../lib/nav";
import { NameLinks } from "./Cards";
import { closeAll, pushEntry } from "./history";
import { accessItems } from "./Invites";
import { copyText } from "../../../lib/clipboard";
import { ACCOUNT_HUE, accountLabel } from "./launchpad";
import { trackShort } from "./model";

type Preview = ResponseOf<"launchpadAutoAssignPreview">;

const projectsOf = (m: LaunchpadMentor, b: BuildspaceData) => b.projects.filter((p) => p.mentorIds.includes(m.id) && !p.archivedAt);
const atCap = (m: LaunchpadMentor) => m.maxProjects !== null && m.load >= m.maxProjects;

interface Actions {
  canManageLaunchpad: boolean;
  readOnly: boolean;
  reload: () => void;
  setNotice: (s: string) => void;
}

/** What officers can change about a mentor, the same in the roster and in the mentor's pop-up. */
function useMentor({ canManageLaunchpad, readOnly, reload, setNotice }: Actions, mentors: (LaunchpadMentor | undefined)[]) {
  // One message, and whose it is: an answer may come once another mentor is open.
  const [said, setSaid] = useState<{ id: string; tone: "positive" | "negative"; text: string } | null>(null);
  const [inviting, setInviting] = useState<LaunchpadMentor | null>(null);
  const ask = useAsk((of) => {
    const m = mentors.find((x) => x?.account?.id === of);
    return [canManageLaunchpad, m?.name, m?.account?.status];
  });
  const start = () => {
    setSaid(null);
    setNotice("");
  };
  const done = (m: LaunchpadMentor, text: string) => {
    reload();
    setSaid({ id: m.id, tone: "positive", text });
    setNotice(text);
  };
  const fail = (m: LaunchpadMentor, text: string) => setSaid({ id: m.id, tone: "negative", text });
  const act = async (m: LaunchpadMentor, fn: () => Promise<unknown>, text: string) => {
    start();
    try {
      await fn();
      done(m, text);
    } catch (e) {
      fail(m, errorMessage(e));
    }
  };
  const save = (m: LaunchpadMentor, patch: Partial<{ available: boolean; maxProjects: number | null }>) =>
    act(
      m,
      () =>
        api("launchpadMentorSettings", {
          params: { contactId: m.id },
          body: { available: patch.available ?? m.available, maxProjects: patch.maxProjects !== undefined ? patch.maxProjects : m.maxProjects },
        }),
      `${m.name} updated.`,
    );
  const resend = async (m: LaunchpadMentor) => {
    if (!m.account) return;
    start();
    try {
      const res = await api("launchpadAccountResend", { params: { id: m.account.id } });
      const { url } = res.link!;
      const ok = await copyText(url);
      done(m, `New portal invite link for ${m.name}${ok ? " copied to your clipboard" : `: ${url}`}.${res.emailConfigured ? " It is being emailed too." : ""}`);
    } catch (e) {
      fail(m, errorMessage(e));
    }
  };
  return {
    said,
    /** The pop-up of this mentor closes: what it said goes with it. */
    forget: (id: string) => setSaid((s) => (s?.id === id ? null : s)),
    account: (m: LaunchpadMentor) => (
      <span class="lp-portal">
        {m.account ? (
          <PeopleChip hue={m.account.status === "invited" && m.account.inviteExpired ? "coral" : ACCOUNT_HUE[m.account.status]}>{accountLabel(m.account)}</PeopleChip>
        ) : (
          <span class="muted">No account</span>
        )}
        {canManageLaunchpad && !readOnly && (!m.account || m.account.status === "invited") && (
          <button type="button" class="linkish" data-mentor-invite onClick={() => (m.account ? void resend(m) : setInviting(m))}>
            {m.account ? "Resend" : "Invite"}
          </button>
        )}
        {canManageLaunchpad && m.account && <RowMenu floating label={`Portal access for ${m.name}`} items={accessItems(m.account, m.name, (fn, text) => act(m, fn, text), ask)} />}
      </span>
    ),
    available: (m: LaunchpadMentor) => (
      <label class="lp-switch">
        <input
          type="checkbox"
          role="switch"
          checked={m.available}
          disabled={readOnly || !canManageLaunchpad}
          aria-label={`${m.name} available for new projects`}
          onChange={(e) => void save(m, { available: e.currentTarget.checked })}
        />
        <span>{m.available ? "Yes" : "No"}</span>
      </label>
    ),
    cap: (m: LaunchpadMentor) => (
      <CapBox
        key={m.id}
        m={m}
        disabled={readOnly || !canManageLaunchpad}
        change={(v) => {
          start();
          const n = v === "" ? null : Math.round(Number(v));
          if (n !== null && (!Number.isFinite(n) || n < 1 || n > 50)) fail(m, "A cap is a whole number from 1 to 50, or blank for none.");
          else if (n !== m.maxProjects) void save(m, { maxProjects: n });
        }}
      />
    ),
    load: (m: LaunchpadMentor) => (
      <span class={atCap(m) ? "bs-alert" : undefined}>
        {m.load}
        {m.maxProjects !== null && ` / ${m.maxProjects}`}
        {atCap(m) && " · at cap"}
      </span>
    ),
    dialog: (id: string) => (
      <Drawer open={!!inviting} onClose={() => setInviting(null)} id={id} kind="dialog" title={inviting ? `Invite ${inviting.name} to the mentor portal` : "Invite mentor"} eyebrow="Buildspace + Launchpad">
        {inviting && (
          <MentorInviteForm
            m={inviting}
            done={(message) => {
              setInviting(null);
              done(inviting, message);
            }}
          />
        )}
      </Drawer>
    ),
  };
}

/** The cap follows the saved one in place: drawn anew, the box would lose the keyboard on every save. */
function CapBox({ m, disabled, change }: { m: LaunchpadMentor; disabled: boolean; change: (value: string) => void }) {
  const box = useRef<HTMLInputElement>(null);
  const value = m.maxProjects === null ? "" : String(m.maxProjects);
  useEffect(() => {
    box.current!.value = value;
  }, [value]);
  return (
    <input
      ref={box}
      class="input lp-cap"
      type="number"
      min={1}
      max={50}
      inputMode="numeric"
      placeholder="None"
      disabled={disabled}
      aria-label={`${m.name} maximum projects`}
      defaultValue={value}
      onChange={(e) => change(e.currentTarget.value.trim())}
    />
  );
}

export function MentorRoster({ b, mentors, ...actions }: { b: BuildspaceData; mentors: LaunchpadMentor[] } & Actions) {
  const { said, account, available, cap, load, dialog } = useMentor(actions, mentors);
  const open = (m: LaunchpadMentor) => pushEntry({ contact: m.id });
  const columns: Column<LaunchpadMentor>[] = [
    {
      key: "name",
      label: "Mentor",
      primary: true,
      width: "15%",
      title: (m) => [m.name, m.org, m.email].filter(Boolean).join(" · "),
      render: (m) => <PersonCell id={m.id} name={m.name} sub={m.org || "Mentor"} onOpen={() => open(m)} />,
    },
    { key: "org", label: "Organization", width: "12%", hideUnder: 1000, title: (m) => m.org || undefined, render: (m) => m.org || <span class="muted">—</span> },
    { key: "focus", label: "Focus", width: "11%", hideUnder: 1000, title: (m) => m.topics.join(" · ") || undefined, render: (m) => m.topics.join(" · ") || <span class="muted">—</span> },
    { key: "portal", label: "Portal", width: "224px", phone: "status", render: account },
    { key: "available", label: "Available", width: "8%", hideUnder: 620, render: available },
    { key: "cap", label: "Cap", width: "92px", hideUnder: 620, render: cap },
    { key: "load", label: "Load", width: "104px", hideUnder: 760, render: load },
    {
      key: "projects",
      label: "Projects this cohort",
      width: "17%",
      hideUnder: 760,
      title: (m) => projectsOf(m, b).map((p) => p.name).join(", ") || undefined,
      render: (m) => <NameLinks items={projectsOf(m, b).map((p) => ({ id: p.id, name: p.name, open: () => pushEntry({ project: p.id }) }))} none={<span class="muted">None</span>} />,
    },
  ];
  return (
    <div data-mentor-roster>
      {said?.tone === "negative" && <Notice tone="negative">{said.text}</Notice>}
      <DataTable
        compact="people"
        caption="Mentor roster"
        rows={mentors}
        columns={columns}
        rowKey={(m) => m.id}
        rowData={(m) => ({ "data-flip": m.id, "data-mentor": m.id, ...(!m.available && { class: "lp-muted-row" }) })}
        onOpen={open}
      />
      {dialog("lp-mentor-invite")}
    </div>
  );
}

/** A mentor's record: what the roster shows, whole, with the same controls. Phones reach them here. */
export function MentorDrawer({ b, id, open, ...actions }: { b: BuildspaceData; id: string; open: boolean } & Actions) {
  const m = b.mentors.find((x) => x.id === id);
  const { said, forget, account, available, cap, load, dialog } = useMentor(actions, [m]);
  useEffect(() => () => forget(id), [id, open]);
  const projects = m ? projectsOf(m, b) : [];
  return (
    <>
      <PersonDrawer
        compact
        popup
        open={open}
        onClose={() => {
          if (currentParams().has("contact")) closeAll();
        }}
        id="buildspace-mentor"
        record="contact"
        personKey={id}
        name={m?.name ?? "Mentor"}
        status={!m ? <Empty title="This record could not be found" /> : undefined}
        eyebrow={m ? "Buildspace + Launchpad mentor" : undefined}
        subtitle={m?.org || undefined}
        actions={m ? [{ label: "Contact record", icon: "user" as const, href: `/contacts?person=${encodeURIComponent(m.id)}` }] : []}
        chips={m?.topics.length ? m.topics.map((t) => <PeopleChip key={t}>{t}</PeopleChip>) : undefined}
        tabs={[
          {
            key: "overview",
            label: "Overview",
            render: () => m && (
              <>
                {/* The page's own notice is behind this pop-up. */}
                {said?.id === id && <Notice tone={said.tone}>{said.text}</Notice>}
                <PersonFacts
                  facts={[
                    ["Email", m.email && <a href={`mailto:${m.email}`}>{m.email}</a>],
                    ["Mentor portal", account(m)],
                    ["Available for new projects", available(m)],
                    ["Most projects at once", cap(m)],
                    ["Projects now", load(m)],
                  ]}
                />
              </>
            ),
          },
          {
            key: "projects",
            label: "Projects",
            count: projects.length,
            render: () => (
              <PersonSection title="Projects this cohort">
                {projects.length ? (
                  <div class="bs-person-list motion-list">
                    {projects.map((p) => (
                      <button type="button" key={p.id} onClick={() => pushEntry({ contact: null, project: p.id })}>
                        <span>{p.name}</span>
                        <span class="muted">{trackShort(p.track)} · {p.stage}</span>
                      </button>
                    ))}
                  </div>
                ) : (
                  <p class="muted flush">No projects this cohort.</p>
                )}
              </PersonSection>
            ),
          },
        ]}
      />
      {dialog("buildspace-mentor-invite")}
    </>
  );
}

function MentorInviteForm({ m, done }: { m: LaunchpadMentor; done: (message: string) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [method, setMethod] = useState<"email" | "link" | "both">("email");
  const [link, setLink] = useState<string | null>(null);
  if (link)
    return (
      <div class="stack" data-mentor-invite-result>
        <Notice tone="positive">Invite ready. Share this link with {m.name}; it works once, for 14 days.</Notice>
        {error && <Notice tone="negative">{error}</Notice>}
        <code class="lp-link">{link}</code>
        <div class="action-row">
          <button type="button" class="btn btn--primary" onClick={() => void copyText(link).then((ok) => ok ? done(`Portal invite link for ${m.name} copied.`) : setError("Couldn’t copy the link. Select and copy it below."))}>
            Copy link and close
          </button>
        </div>
      </div>
    );
  return (
    <form
      class="bs-form"
      onSubmit={async (e) => {
        e.preventDefault();
        const f = new FormData(e.currentTarget);
        const email = String(f.get("email") || "").trim();
        setBusy(true);
        setError("");
        try {
          const res = await api("launchpadMentorInvite", { params: { contactId: m.id }, body: { method, ...(email ? { email } : {}) } });
          if (res.link) setLink(res.link.url);
          else done(`Portal invite emailed to ${res.account.email}.`);
        } catch (err) {
          setError(errorMessage(err));
        } finally {
          setBusy(false);
        }
      }}
    >
      <p class="flush">
        Mentors see only the projects they are assigned to: the builders, their team updates and notes shared with mentors. Never Finance, member records or officer-only notes.
      </p>
      <Field id="mentor-invite-email" label="Email">
        <input class="input" type="email" id="mentor-invite-email" name="email" required={!m.email} defaultValue={m.email} maxLength={254} />
      </Field>
      <fieldset>
        <legend>How to send</legend>
        {(
          [
            ["email", "Email the link"],
            ["link", "Just give me the link"],
            ["both", "Both"],
          ] as const
        ).map(([v, l]) => (
          <label class="bs-check" key={v}>
            <input type="radio" name="method" checked={method === v} onChange={() => setMethod(v)} />
            {l}
          </label>
        ))}
      </fieldset>
      {error && <Notice tone="negative">{error}</Notice>}
      <button class="btn btn--primary" disabled={busy}>
        {busy ? "Sending…" : "Send invite"}
      </button>
    </form>
  );
}

/** "Auto-assign mentors": preview → shuffle → apply exactly the shown pairs. */
export function AutoAssignDialog({
  b,
  open,
  onClose,
  applied,
}: {
  b: BuildspaceData;
  open: boolean;
  onClose: () => void;
  applied: (message: string) => void;
}) {
  const [preview, setPreview] = useState<Preview | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [stale, setStale] = useState("");
  const [busy, setBusy] = useState(false);
  const load = async () => {
    if (!b.cohortId) return;
    setLoading(true);
    setError("");
    try {
      setPreview(await api("launchpadAutoAssignPreview", { params: { id: b.cohortId } }));
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => {
    if (open) {
      setStale("");
      void load();
    } else setPreview(null);
  }, [open]);
  const project = (id: string): BuildspaceProject | undefined => b.projects.find((p) => p.id === id);
  const mentor = (id: string) => b.mentors.find((m) => m.id === id);
  const stats = (id: string) => preview?.mentors.find((m) => m.id === id);
  const projectName = (a: Preview["assignments"][number]) => project(a.projectId)?.name ?? a.projectId;
  const mentorOf = (a: Preview["assignments"][number]) => {
    const s = stats(a.mentorId);
    return (
      <>
        {mentor(a.mentorId)?.name ?? a.mentorId}
        {s && !s.hasAccount && <span class="tt-warn"> · no portal account yet</span>}
      </>
    );
  };
  const assignmentColumns: Column<Preview["assignments"][number]>[] = [
    { key: "project", label: "Project", primary: true, width: "27%", title: projectName, render: (a) => <span class="cell-title">{projectName(a)}</span> },
    {
      key: "track",
      label: "Track",
      width: "15%",
      render: (a) => {
        const p = project(a.projectId);
        return p && <span class="bs-track" data-track={p.track}>{trackShort(p.track)}</span>;
      },
    },
    { key: "mentor", label: "Mentor", width: "41%", render: mentorOf },
    {
      key: "load",
      label: "Their projects",
      width: "17%",
      phone: "status",
      render: (a) => {
        const s = stats(a.mentorId);
        return s ? `${s.loadBefore} → ${s.loadAfter}` : "";
      },
    },
  ];
  return (
    <Drawer open={open} onClose={onClose} id="lp-auto-assign" kind="dialog" size="lg" title="Auto-assign mentors" eyebrow={b.cohorts.find((c) => c.id === b.cohortId)?.name ?? "Buildspace + Launchpad"}>
      <div class="stack" data-auto-assign>
        <p class="flush">
          Every active project in this cohort without a mentor gets one available mentor, spreading projects evenly: the mentor with the fewest projects goes first, a mentor whose focus matches the track wins a tie, and caps are respected. Nothing changes until you apply.
        </p>
        {stale && <Notice tone="attention">{stale}</Notice>}
        {error && <Notice tone="negative">{error}</Notice>}
        {loading && !preview ? (
          <Loading rows={3} label="Planning assignments" />
        ) : preview && !preview.assignments.length ? (
          <Empty title={preview.unassigned.length ? "No mentor has room" : "Every project has a mentor"}>
            {preview.unassigned.length
              ? "Mark more mentors available or raise their caps in the Mentors tab, then try again."
              : "Projects that are archived or Shipped are left alone."}
          </Empty>
        ) : (
          preview && (
            <>
              <div data-auto-assign-table>
                <DataTable
                  compact
                  caption="Proposed assignments"
                  rows={preview.assignments}
                  columns={assignmentColumns}
                  rowKey={(a) => a.projectId}
                  phoneLine={mentorOf}
                  rowData={(a) => ({ "data-assignment": a.projectId })}
                />
              </div>
              {preview.unassigned.length > 0 && (
                <Notice tone="attention">
                  No mentor had room for {preview.unassigned.map((id) => project(id)?.name ?? id).join(", ")}. Raise a cap or mark another mentor available.
                </Notice>
              )}
            </>
          )
        )}
        <div class="action-row">
          <button
            type="button"
            class="btn btn--primary"
            data-auto-assign-apply
            disabled={busy || loading || !preview?.assignments.length}
            onClick={async () => {
              if (!preview || !b.cohortId) return;
              setBusy(true);
              setError("");
              try {
                const res = await api("launchpadAutoAssign", { params: { id: b.cohortId }, body: { assignments: preview.assignments } });
                applied(`${res.assigned} ${res.assigned === 1 ? "project" : "projects"} assigned a mentor.`);
                onClose();
              } catch (e) {
                if (e instanceof ApiCallError && e.status === 409) {
                  setStale("Someone changed mentors or projects since this plan was made. Here is a fresh plan; check it and apply again.");
                  void load();
                } else setError(errorMessage(e));
              } finally {
                setBusy(false);
              }
            }}
          >
            {busy ? "Assigning…" : `Apply ${preview?.assignments.length ?? ""} ${preview?.assignments.length === 1 ? "assignment" : "assignments"}`}
          </button>
          <button type="button" class="btn" data-auto-assign-shuffle disabled={loading || busy} onClick={() => void load()}>
            {loading && preview ? "Shuffling…" : "Shuffle"}
          </button>
          <button type="button" class="btn btn--text" onClick={onClose}>
            Cancel
          </button>
        </div>
      </div>
    </Drawer>
  );
}
