/**
 * Member admin on the Members page: Remove (undoable for 30 days), Undo, Delete and the potential
 * alum mark. useMemberAdmin gives the page the menu items, the dialog and the result notice; the
 * server decides who may do what, and every refusal is shown in its words.
 */
import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, fieldErrors } from '../../lib/api/client';
import type { CurrentUser, Member, MemberAlum, MemberRemoval } from '../../lib/contracts';
import { fmtDate, fmtDateTime } from '../../lib/format';
import { can } from '../../lib/session';
import { describe, Field } from '../components/kit';
import type { MenuItem } from '../components/people';
import { PersonFacts, PersonSection } from '../components/PersonDrawer';

export interface AdminTarget {
  member: Member;
  removal: MemberRemoval | null;
  alum: boolean;
}

const nameOf = (m: Member) => `${m.first_name} ${m.last_name}`.trim();

/** One line under a removed member's name. */
export const removalLine = (r: MemberRemoval | undefined) =>
  r && (r.state === 'removed' ? `Removed ${fmtDate(r.removedAt)} · undo until ${fmtDate(r.undoUntil)}` : 'Removal not confirmed by Cloudflare');

export function RemovalFacts({ removal: r }: { removal: MemberRemoval }) {
  return (
    <PersonSection title="Removal">
      {r.state === 'removing' && (
        <p class="notice notice--attention">Cloudflare never confirmed this removal. Remove them again to finish it, or run a sync: it brings them back if Cloudflare still has them.</p>
      )}
      <PersonFacts
        facts={[
          [r.state === 'removed' ? 'Removed' : 'Started', fmtDateTime(r.removedAt)],
          ['By', r.removedBy || 'Unknown'],
          ['Undo until', fmtDateTime(r.undoUntil)],
          ['Sign-in access', r.access.message],
        ]}
      />
    </PersonSection>
  );
}

interface Outcome {
  text: string;
  failed?: boolean;
  /** The member this removed, for an Undo button. */
  undo?: Member;
}

export function useMemberAdmin(
  me: CurrentUser,
  on: { onChanged: () => void; onMarked: (id: string, mark: MemberAlum | null) => void; onOutcome: () => void },
) {
  const canEdit = can(me, 'edit_officers');
  const isAdmin = can(me, 'admin');
  const [asking, setAsking] = useState<{ action: 'remove' | 'delete'; member: Member } | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const [busy, setBusy] = useState(false);
  const noticeRef = useRef<HTMLDivElement>(null);

  // The row or button that had focus is gone by now, so the result takes it.
  useEffect(() => {
    if (!outcome) return;
    const t = setTimeout(() => noticeRef.current?.focus(), 0);
    return () => clearTimeout(t);
  }, [outcome]);

  const finish = (o: Outcome) => {
    setAsking(null);
    setOutcome(o);
    on.onOutcome();
    on.onChanged();
  };

  async function undo(member: Member) {
    if (busy) return;
    setBusy(true);
    try {
      await api('memberRestore', { params: { id: member.person_id } });
      finish({ text: `${nameOf(member)} is a member again.` });
    } catch (e) {
      finish({ text: (e as Error).message, failed: true });
    } finally {
      setBusy(false);
    }
  }

  async function mark({ member, alum }: AdminTarget) {
    if (busy) return;
    setBusy(true);
    const params = { id: member.person_id };
    try {
      const r = alum ? await api('memberAlumClear', { params }) : await api('memberAlumMark', { params, body: {} });
      on.onMarked(member.person_id, r.potentialAlum);
      on.onChanged();
    } catch (e) {
      finish({ text: (e as Error).message, failed: true });
    } finally {
      setBusy(false);
    }
  }

  const items = (t: AdminTarget): MenuItem[] => [
    ...(isAdmin ? [{ label: t.alum ? 'Clear potential alum' : 'Mark as potential alum', onSelect: () => void mark(t) }] : []),
    ...(canEdit
      ? [
          t.removal?.state === 'removed'
            ? { label: 'Undo removal', onSelect: () => void undo(t.member) }
            : { label: t.removal ? 'Remove again…' : 'Remove…', onSelect: () => setAsking({ action: 'remove', member: t.member }) },
          { label: 'Delete permanently…', danger: true, onSelect: () => setAsking({ action: 'delete', member: t.member }) },
        ]
      : []),
  ];

  const notice = outcome && (
    <div ref={noticeRef} tabIndex={-1} role={outcome.failed ? 'alert' : 'status'} class={`notice members-notice members-outcome notice--${outcome.failed ? 'negative' : 'positive'}`} data-member-outcome>
      <span>{outcome.text}</span>
      <span class="action-row">
        {outcome.undo && (
          <button type="button" class="btn btn--small" disabled={busy} onClick={() => void undo(outcome.undo!)}>
            {busy ? 'Undoing…' : 'Undo'}
          </button>
        )}
        <button type="button" class="btn btn--small" onClick={() => setOutcome(null)}>
          Dismiss
        </button>
      </span>
    </div>
  );

  const dialog =
    asking?.action === 'remove' ? (
      <RemoveDialog
        member={asking.member}
        onClose={() => setAsking(null)}
        onDone={(r) => finish({ text: `${nameOf(asking.member)} is removed. ${r.access.message} You can undo this until ${fmtDate(r.undoUntil)}.`, undo: asking.member })}
      />
    ) : asking ? (
      <DeleteDialog member={asking.member} onClose={() => setAsking(null)} onDone={(message) => finish({ text: `${nameOf(asking.member)} is permanently deleted. ${message}` })} />
    ) : null;

  return { enabled: canEdit || isAdmin, items, notice, dialog };
}

function RemoveDialog({ member, onClose, onDone }: { member: Member; onClose: () => void; onDone: (r: MemberRemoval) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function go() {
    setBusy(true);
    setError('');
    try {
      onDone((await api('memberRemove', { params: { id: member.person_id } })).removal);
    } catch (e) {
      setError((e as Error).message);
      setBusy(false);
    }
  }
  return (
    <ConfirmDialog label={`Remove ${nameOf(member)}`} busy={busy} onClose={onClose}>
      <div class="stack">
        <h3 tabIndex={-1}>Remove {nameOf(member)}?</h3>
        <ul class="members-consequences">
          <li>Their membership record is deleted from Cloudflare D1 now.</li>
          <li>If they have an officer account, it is turned off and its Cloudflare access is revoked.</li>
          <li>You can undo this for 30 days. After that the saved copy is erased.</li>
        </ul>
        {error && (
          <p class="notice notice--negative" role="alert">
            {error}
          </p>
        )}
        <div class="action-row">
          <button type="button" class="btn btn--primary" disabled={busy} onClick={go}>
            {busy ? 'Removing…' : 'Remove'}
          </button>
          <button type="button" class="btn" disabled={busy} onClick={onClose}>
            Cancel
          </button>
        </div>
      </div>
    </ConfirmDialog>
  );
}

const squash = (s: string) => s.trim().replace(/\s+/g, ' ');

function DeleteDialog({ member, onClose, onDone }: { member: Member; onClose: () => void; onDone: (accessMessage: string) => void }) {
  const [typed, setTyped] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [issue, setIssue] = useState('');
  const name = squash(nameOf(member));
  const matches = squash(typed) === name;
  async function go() {
    if (!matches || busy) return;
    setBusy(true);
    setError('');
    setIssue('');
    try {
      const r = await api('memberDelete', { params: { id: member.person_id }, body: { confirmName: typed } });
      onDone(r.access.message);
    } catch (e) {
      const field = fieldErrors(e).confirmName ?? '';
      setIssue(field);
      setError(field ? '' : (e as Error).message);
      setBusy(false);
    }
  }
  return (
    <ConfirmDialog label={`Permanently delete ${name}`} busy={busy} onClose={onClose}>
      <form
        class="stack"
        onSubmit={(e) => {
          e.preventDefault();
          void go();
        }}
      >
        <h3 tabIndex={-1}>Permanently delete {name}?</h3>
        <ul class="members-consequences">
          <li>Their membership record and form answers are erased from Cloudflare D1 and from this dashboard.</li>
          <li>Past event attendance stays in the totals, without their name or email.</li>
          <li>If they have an officer account, it is turned off and its Cloudflare access is revoked.</li>
        </ul>
        <p class="notice notice--attention">This can’t be undone. To keep 30 days to change your mind, use Remove instead.</p>
        <Field id="member-delete-name" label={<>Type “{name}” to confirm</>} error={issue}>
          <input class="input" {...describe('member-delete-name', issue)} value={typed} autocomplete="off" spellcheck={false} disabled={busy} onInput={(e) => setTyped(e.currentTarget.value)} />
        </Field>
        {error && (
          <p class="notice notice--negative" role="alert">
            {error}
          </p>
        )}
        <div class="action-row">
          <button type="submit" class="btn btn--danger" disabled={busy || !matches}>
            {busy ? 'Deleting…' : 'Delete permanently'}
          </button>
          <button type="button" class="btn" disabled={busy} onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </ConfirmDialog>
  );
}

// This modal stacks above the detail drawer; the drawer continues to own scroll lock.
export function ConfirmDialog({ label, children, onClose, busy }: { label: string; busy: boolean; children: ComponentChildren; onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    const opener = document.activeElement as HTMLElement | null;
    d.showModal();
    d.querySelector<HTMLElement>('h3')?.focus();
    return () => {
      d.close();
      if (opener?.isConnected) opener.focus();
    };
  }, []);
  return (
    <dialog
      ref={ref}
      class="dialog"
      aria-label={label}
      onCancel={(event) => {
        if (busy) event.preventDefault();
        else onClose();
      }}
      onClose={onClose}
    >
      <div class="dialog-inner">
        <div class="dialog-body">{children}</div>
      </div>
    </dialog>
  );
}
