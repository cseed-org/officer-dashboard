/**
 * The Invites tab: the selected cohort's builder portal accounts (invites included) and the
 * "Invite builders" dialog, which takes pasted emails or `name,email` CSV and previews what
 * will happen to each row before anything is sent (docs/launchpad-cohorts.md).
 *
 * Invite links are bearer credentials that the server never shows twice, so a link is only
 * copyable right after the invite or a resend created it (kept in `links` for this page view).
 */
import { useMemo, useState } from "preact/hooks";
import type { BuildspaceData, LaunchpadAccount } from "../../../lib/contracts";
import { api } from "../../../lib/api/client";
import type { ResponseOf } from "../../../lib/api/client";
import { copyText } from "../../../lib/clipboard";
import { type Ask, useAsk } from "../../components/ask";
import { Drawer } from "../../components/Drawer";
import { Empty, errorMessage, Notice } from "../../components/states";
import { DataTable, describe, Field, type Column } from "../../components/kit";
import { PeopleChip } from "../../components/PeopleTable";
import { Avatar, RowMenu, type MenuItem } from "../../components/people";
import { Toolbar, ToolbarSearch } from "../../components/Toolbar";
import {
  ACCOUNT_HUE,
  accountLabel,
  INVITE_STATE_LABEL,
  msDate,
  parseInvites,
  sendable,
  SKIP_REASON,
} from "./launchpad";

export type InviteLinks = Record<string, string>;
type Method = "email" | "link" | "both";

/** Ending or restoring portal access, for a builder or a mentor. It works in an archived cohort too. */
export function accessItems(a: Pick<LaunchpadAccount, "id" | "status">, who: string, act: (fn: () => Promise<unknown>, message: string) => Promise<void>, ask: Ask): MenuItem[] {
  const params = { id: a.id };
  if (a.status === "disabled") return [{ label: "Enable portal access", onSelect: () => void act(() => api("launchpadAccountEnable", { params }), `${who} enabled.`) }];
  const invited = a.status === "invited";
  return [
    {
      label: invited ? "Revoke invite" : "Disable portal access",
      danger: true,
      onSelect: async () => {
        const question = invited
          ? { title: `Revoke the invite for ${who}?`, body: "Their link stops working.", confirm: "Revoke invite" }
          : { title: `Disable ${who}'s portal access?`, body: "They are signed out at once. Their record and history stay.", confirm: "Disable portal access" };
        if (!(await ask({ ...question, of: a.id, danger: true }))) return;
        void act(() => api(invited ? "launchpadAccountRevoke" : "launchpadAccountDisable", { params }), invited ? `Invite for ${who} revoked.` : `${who} disabled.`);
      },
    },
  ];
}

export function InvitesPanel({
  b,
  canManageLaunchpad,
  readOnly,
  links,
  addLinks,
  reload,
  setNotice,
}: {
  b: BuildspaceData;
  canManageLaunchpad: boolean;
  readOnly: boolean;
  links: InviteLinks;
  addLinks: (l: InviteLinks) => void;
  reload: () => void;
  setNotice: (s: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [error, setError] = useState("");
  const [q, setQ] = useState("");
  const ask = useAsk((of) => {
    const a = b.accounts.find((x) => x.id === of);
    return [canManageLaunchpad, a?.name, a?.email, a?.status];
  });
  const cohort = b.cohorts.find((c) => c.id === b.cohortId);
  const person = (id: string | null) => (id ? b.people.find((p) => p.id === id) : undefined);
  const rows = b.accounts.filter((a) => !q || `${a.email} ${a.name}`.toLowerCase().includes(q.toLowerCase()));
  const act = async (fn: () => Promise<unknown>, message: string) => {
    setError("");
    try {
      await fn();
      reload();
      setNotice(message);
    } catch (e) {
      setError(errorMessage(e));
    }
  };
  const resend = async (a: LaunchpadAccount) => {
    setError("");
    try {
      const res = await api("launchpadAccountResend", { params: { id: a.id } });
      reload();
      const { url } = res.link!;
      addLinks({ [a.id]: url });
      const ok = await copyText(url);
      setNotice(`New invite link for ${a.email}${ok ? " copied to your clipboard" : ""}.${res.emailConfigured ? " It is being emailed too." : ""} The old link no longer works.`);
    } catch (e) {
      setError(errorMessage(e));
    }
  };
  const counts = {
    invited: b.accounts.filter((a) => a.status === "invited").length,
    active: b.accounts.filter((a) => a.status === "active").length,
    onboarded: b.accounts.filter((a) => a.onboardedAt !== null).length,
  };
  const linkOf = (a: LaunchpadAccount) => (a.status === "invited" && !a.inviteExpired ? links[a.id] : undefined);
  const copy = (a: LaunchpadAccount) => void copyText(links[a.id]!).then((ok) => setNotice(ok ? "Invite link copied." : links[a.id]!));
  const actions = (a: LaunchpadAccount) => {
    const items: MenuItem[] = [];
    if (canManageLaunchpad && !readOnly && a.status === "invited") items.push({ label: "Resend invite (new link)", onSelect: () => void resend(a) });
    if (linkOf(a)) items.push({ label: "Copy invite link", onSelect: () => copy(a) });
    // The server refuses to enable an account whose builder moved to a newer cohort.
    const moved = a.status === "disabled" && a.acceptedAt && !a.discordLinked;
    if (canManageLaunchpad && !moved) items.push(...accessItems(a, a.name || a.email, act, ask));
    return items;
  };
  const nameOf = (a: LaunchpadAccount) => a.name || person(a.personId)?.name || a.email;
  /** How the invite went out and when it ends, in one line. */
  const inviteText = (a: LaunchpadAccount) =>
    [
      a.inviteError ? `Email failed: ${a.inviteError}` : a.inviteSentAt ? `Emailed ${msDate(a.inviteSentAt)}` : a.status === "invited" ? "Link only" : "",
      a.status === "invited" && a.inviteExpiresAt ? `${a.inviteExpired ? "expired" : "expires"} ${msDate(a.inviteExpiresAt)}` : "",
    ]
      .filter(Boolean)
      .join(", ");
  const joinedText = (a: LaunchpadAccount) => (a.acceptedAt ? [msDate(a.acceptedAt), a.lastLoginAt && `last seen ${msDate(a.lastLoginAt)}`].filter(Boolean).join(", ") : "");
  /** Phones have no columns for these, and an invite opens nothing, so the row says them all. */
  const phoneText = (a: LaunchpadAccount) =>
    [inviteText(a), a.acceptedAt && `Joined ${joinedText(a)}`, person(a.personId)?.designation ?? (a.status === "active" && "Setting up")].filter(Boolean).join(" · ");
  const dash = <span class="muted">—</span>;
  const columns: Column<LaunchpadAccount>[] = [
    {
      key: "name",
      label: "Builder",
      primary: true,
      width: "16%",
      title: nameOf,
      render: (a) => (
        <span class="person-cell">
          <Avatar name={nameOf(a)} id={a.personId ?? a.id} />
          <span class="person-cell-text">
            <strong class="lp-invite-name">{nameOf(a)}</strong>
            <span class="person-sub">{a.email}</span>
          </span>
        </span>
      ),
    },
    { key: "email", label: "Email", width: "16%", hideUnder: 760, title: (a) => a.email, render: (a) => a.email },
    {
      key: "status",
      label: "Status",
      width: "10%",
      phone: "status",
      render: (a) => <PeopleChip hue={a.status === "invited" && a.inviteExpired ? "coral" : ACCOUNT_HUE[a.status]}>{accountLabel(a)}</PeopleChip>,
    },
    { key: "invite", label: "Invite", width: "23%", hideUnder: 620, title: (a) => inviteText(a) || undefined, render: (a) => (inviteText(a) ? <span class={a.inviteError ? "tt-warn" : undefined}>{inviteText(a)}</span> : dash) },
    { key: "joined", label: "Joined", width: "11%", hideUnder: 1000, title: (a) => joinedText(a) || undefined, render: (a) => joinedText(a) || <span class="muted">Not yet</span> },
    {
      key: "record",
      label: "Builder record",
      width: "13%",
      hideUnder: 1000,
      title: (a) => [person(a.personId)?.name, person(a.personId)?.designation].filter(Boolean).join(" · ") || undefined,
      render: (a) => {
        const p = person(a.personId);
        return p ? [p.name, p.designation].filter(Boolean).join(" · ") : a.status === "active" ? <span class="muted">Setting up</span> : dash;
      },
    },
    {
      key: "actions",
      label: <span class="visually-hidden">Actions</span>,
      width: "124px",
      phone: "figure",
      render: (a) => {
        const items = actions(a);
        return (
          <span class="tidy-invite-actions">
            {linkOf(a) && (
              <button type="button" class="btn btn--small" data-copy-link onClick={() => copy(a)}>
                Copy link
              </button>
            )}
            {items.length > 0 && <RowMenu floating label={`Actions for ${a.email}`} items={items} />}
          </span>
        );
      },
    },
  ];
  const canInvite = canManageLaunchpad && !readOnly && !!cohort;
  return (
    <div class="tidy-list" data-invites-panel>
      {(b.accounts.length > 0 || canInvite) && (
        <Toolbar
          end={canInvite && (
            <button type="button" class="btn btn--primary bs-tools-end" data-invite-builders onClick={() => setOpen(true)}>
              Invite builders
            </button>
          )}
        >
          {b.accounts.length > 0 && <ToolbarSearch id="bs-invite-search" label="Search invites" placeholder="Email or name" value={q} onInput={setQ} />}
        </Toolbar>
      )}
      {error && <Notice tone="negative">{error}</Notice>}
      {!b.accounts.length ? (
        <Empty title="No one invited yet">
          {canInvite && "Paste a list of emails and each builder gets a link to sign in with Discord and set up their profile and project."}
        </Empty>
      ) : !rows.length ? (
        <Empty title="No matches">Try a different search.</Empty>
      ) : (
        <div data-invites-table>
          <DataTable compact="people" caption="Builder invites" rows={rows} columns={columns} rowKey={(a) => a.id} phoneLine={(a) => <span class={a.inviteError ? "tt-warn" : undefined}>{phoneText(a)}</span>} rowData={(a) => ({ "data-account": a.id, "data-status": a.status })} />
        </div>
      )}
      <p class="list-foot">
        <span role="status">
          {counts.invited} pending · {counts.active} joined · {counts.onboarded} onboarded
        </span>
      </p>
      <Drawer open={open} onClose={() => setOpen(false)} id="lp-invite-dialog" kind="dialog" size="lg" title={`Invite builders to ${cohort?.name ?? "this cohort"}`} eyebrow="Buildspace + Launchpad">
        {open && cohort && (
          <InviteForm
            accounts={b.accounts}
            cohortId={cohort.id}
            done={(res) => {
              // Each of these has a new link now, sent here or only by email: the old one is dead.
              const l: InviteLinks = Object.fromEntries(res.accounts.map((a) => [a.id, ""]));
              for (const x of res.links) l[x.accountId] = x.url;
              addLinks(l);
              reload();
            }}
          />
        )}
      </Drawer>
    </div>
  );
}

let lastEmailConfigured: boolean | null = null;

function InviteForm({ accounts, cohortId, done }: { accounts: LaunchpadAccount[]; cohortId: string; done: (r: ResponseOf<"launchpadInvite">) => void }) {
  const [text, setText] = useState("");
  const [method, setMethod] = useState<Method>("email");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<ResponseOf<"launchpadInvite"> | null>(null);
  const rows = useMemo(() => parseInvites(text, accounts), [text, accounts]);
  const send = sendable(rows);
  if (result) return <InviteResult result={result} method={method} />;
  return (
    <form
      class="bs-form"
      data-invite-form
      onSubmit={async (e) => {
        e.preventDefault();
        if (!send.length) return;
        setBusy(true);
        setError("");
        try {
          const res = await api("launchpadInvite", {
            params: { id: cohortId },
            body: { method, invites: send.slice(0, 200).map((r) => (r.name ? { email: r.email, name: r.name } : { email: r.email })) },
          });
          lastEmailConfigured = res.emailConfigured;
          setResult(res);
          done(res);
        } catch (err) {
          setError(errorMessage(err));
        } finally {
          setBusy(false);
        }
      }}
    >
      <Field id="lp-invite-emails" label="Emails" hint="One per line, or “name, email” rows pasted from a sheet">
        <textarea
          {...describe("lp-invite-emails", undefined, true)}
          class="textarea"
          rows={7}
          data-invite-input
          value={text}
          onInput={(e) => setText(e.currentTarget.value)}
          placeholder={"ada@uw.example\nGrace Hopper, grace@uw.example"}
        />
      </Field>
      {rows.length > 0 && (
        <div class="lp-invite-preview" data-invite-preview>
          <p class="small" role="status">
            {send.length} to send
            {rows.length - send.length > 0 && ` · ${rows.length - send.length} skipped`}
            {send.length > 200 && " · only the first 200 are sent at once"}
          </p>
          <ul class="lp-invite-rows" role="list">
            {rows.map((r, i) => (
              <li key={`${r.line}-${i}`} data-state={r.state} class={r.state === "valid" || r.state === "pending" ? "" : "is-skipped"}>
                <span class="lp-invite-email">{r.state === "invalid" ? r.raw : r.email}</span>
                {r.name && <span class="bs-muted">{r.name}</span>}
                <span class={`lp-invite-state${r.state === "invalid" || r.state === "duplicate" ? " bs-alert" : ""}`}>{INVITE_STATE_LABEL[r.state]}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
      <fieldset>
        <legend>How to send</legend>
        {(
          [
            ["email", "Email each builder their link"],
            ["link", "Just give me the links to share"],
            ["both", "Email them and give me the links"],
          ] as const
        ).map(([v, l]) => (
          <label class="bs-check" key={v}>
            <input type="radio" name="method" value={v} checked={method === v} onChange={() => setMethod(v)} />
            {l}
          </label>
        ))}
        {method !== "link" && lastEmailConfigured !== true && (
          <p class="field-hint">
            {lastEmailConfigured === false
              ? "Email isn't configured on this server (SMTP), so the links will be shown here to share yourself."
              : "If email isn't configured on the server, the links are shown here instead so you can share them."}
          </p>
        )}
        <p class="field-hint">Links work once, for 14 days, and sign the builder in with their own Discord account.</p>
      </fieldset>
      {error && <Notice tone="negative">{error}</Notice>}
      <button class="btn btn--primary" disabled={busy || !send.length} data-invite-send>
        {busy ? "Sending…" : send.length ? `Invite ${send.length} ${send.length === 1 ? "builder" : "builders"}` : "Invite builders"}
      </button>
    </form>
  );
}

function InviteResult({ result, method }: { result: ResponseOf<"launchpadInvite">; method: Method }) {
  const [copied, setCopied] = useState("");
  const all = result.links.map((l) => `${l.email}\t${l.url}`).join("\n");
  return (
    <div class="stack" data-invite-result>
      <Notice tone="positive">
        {result.accounts.length} {result.accounts.length === 1 ? "invite" : "invites"} ready.
        {method === "link" ? " Nothing was emailed, so share the links below." : result.emailConfigured ? " Emails are on their way; delivery shows in the Invites table." : " Email isn't configured, so share the links below."}
      </Notice>
      {result.links.length > 0 && (
        <section class="stack stack--tight">
          <div class="bs-result">
            <h3 class="flush">Invite links</h3>
            <button type="button" class="btn btn--small" onClick={() => void copyText(all).then((ok) => setCopied(ok ? "all" : ""))}>
              {copied === "all" ? "Copied" : "Copy all"}
            </button>
          </div>
          <p class="field-hint">Each link works once. They aren't shown again; use Resend for a new one.</p>
          <ul class="lp-invite-rows" role="list" data-invite-links>
            {result.links.map((l) => (
              <li key={l.accountId}>
                <span class="lp-invite-email">{l.email}</span>
                <code class="lp-link">{l.url}</code>
                <button type="button" class="btn btn--small" onClick={() => void copyText(l.url).then((ok) => setCopied(ok ? l.accountId : ""))}>
                  {copied === l.accountId ? "Copied" : "Copy"}
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}
      {result.skipped.length > 0 && (
        <section class="stack stack--tight">
          <h3 class="flush">Skipped</h3>
          <ul class="lp-invite-rows" role="list">
            {result.skipped.map((s) => (
              <li key={s.email} class="is-skipped">
                <span class="lp-invite-email">{s.email}</span>
                <span class="bs-muted">{SKIP_REASON[s.reason]}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}
