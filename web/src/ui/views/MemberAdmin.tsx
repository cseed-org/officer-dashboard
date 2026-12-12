/**
 * Member admin on the Members page: Remove (undoable for 30 days), Undo, Delete and the potential
 * alum mark. useMemberAdmin gives the page the menu items, the dialog and the result notice; the
 * server decides who may do what, and every refusal is shown in its words.
 */
import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, fieldErrors } from '../../lib/api/client';
import type { AttendanceKept, CurrentUser, ErasedVisit, Member, MemberAccount, MemberAlum, MemberRemoval, PastRemoval } from '../../lib/contracts';
import { fmtDate, fmtDateTime } from '../../lib/format';
import { can } from '../../lib/session';
import { describe, Field } from '../components/kit';
import { RowMenu, type MenuItem } from '../components/people';
import { PersonFacts, PersonSection } from '../components/PersonDrawer';

export interface AdminTarget {
  member: Member;
  removal: MemberRemoval | null;
  alum: boolean;
}

/** Who a dialog is about. After 30 days only an ID is left, and for a potential alum the name. */
interface Subject {
  id: string;
  name: string;
  member?: Member;
}

const nameOf = (m: Member) => `${m.first_name} ${m.last_name}`.trim();
const subjectOf = (m: Member): Subject => ({ id: m.person_id, name: nameOf(m), member: m });
const pastName = (r: PastRemoval) => r.name || r.personId;
const day = (s: string) => s.slice(0, 10);

/** One line under a removed member's name. */
export const removalLine = (r: MemberRemoval | undefined) =>
  r &&
  [
    r.registeredAgainOn && `Registered again on ${day(r.registeredAgainOn)}`,
    r.mismatch === 'back' && 'Cloudflare has them again',
    r.state === 'removed' ? `Undo until ${fmtDate(r.undoUntil)}` : r.state === 'removing' ? 'Removal not confirmed by Cloudflare' : 'Undo not finished',
  ]
    .filter(Boolean)
    .join(' · ');

/** What happens, or happened, to an officer account with one of the member's emails. */
function accountLine(a: MemberAccount) {
  if (a.state === 'shared') return `${a.name}’s officer account (${a.email}) stays on: another member record uses the same email.`;
  if (a.state === 'off') return `${a.name}’s officer account (${a.email}) is already off.`;
  return `${a.name}’s officer account (${a.email}) is turned off and its Cloudflare access is revoked.`;
}

export function RemovalFacts({ removal: r }: { removal: MemberRemoval }) {
  return (
    <PersonSection title="Removal">
      {r.state === 'removing' && (
        <p class="notice notice--attention">Cloudflare never confirmed this removal, so it may be unfinished and an officer account may still be on. Remove them again to finish it, or undo it.</p>
      )}
      {r.mismatch === 'back' && (
        <p class="notice notice--attention">Cloudflare has their record again, all or part of it: an earlier Undo may not have finished. Undo the removal to bring them back here too. To keep them removed, undo it and then remove them again.</p>
      )}
      {r.mismatch === 'gone' && (
        <p class="notice notice--attention">This removal was undone, but Cloudflare no longer has all of their record: an earlier delete ran late. Undo it again to put back what is missing.</p>
      )}
      {r.registeredAgainOn && (
        <p class="notice notice--attention">They registered again on {day(r.registeredAgainOn)}. Undo, Remove and Delete ask what happens to the new registration.</p>
      )}
      <PersonFacts
        facts={[
          [r.state === 'removed' ? 'Removed' : 'Started', fmtDateTime(r.removedAt)],
          ['By', r.removedBy || 'Unknown'],
          ...(r.state === 'removed' ? [['Undo until', fmtDateTime(r.undoUntil)] as [string, string]] : []),
          ['Officer account', r.accounts.map((a) => `${a.name}: ${a.state === 'off' ? 'turned off' : 'on'}`).join(', ') || 'None'],
          ['Sign-in access', r.access.message],
        ]}
      />
    </PersonSection>
  );
}

/** Removals past their 30 days, under the Show removed table: only Delete is left. */
export function PastRemovals({ items, menu }: { items: PastRemoval[]; menu: (r: PastRemoval) => MenuItem[] }) {
  if (!items.length) return null;
  return (
    <section class="members-past" aria-labelledby="members-past-head">
      <h2 id="members-past-head">Removed more than 30 days ago</h2>
      <p class="muted small">
        Their saved copy is erased and can’t be undone. Their ID stays here so you can still delete what past events and the audit log say about them. On a guest list imported since then, Delete finds them only if
        the same email was already on an event when the 30 days ended.
      </p>
      <ul>
        {items.map((r) => (
          <li key={r.personId} data-past-removal={r.personId}>
            <span>
              <strong>{r.name || 'Name erased'}</strong>
              <span class="muted small">
                {[r.potentialAlum && 'Potential alum', `ID ${r.personId}`, `Undo ended ${fmtDate(r.undoEndedAt)}`].filter(Boolean).join(' · ')}
              </span>
            </span>
            {menu(r).length > 0 && <RowMenu label={`Actions for ${pastName(r)}`} floating items={menu(r)} />}
          </li>
        ))}
      </ul>
    </section>
  );
}

interface Outcome {
  text: string;
  failed?: boolean;
  /** The member this removed, for an Undo button. */
  undo?: Member;
}

type Asking =
  | { action: 'remove'; who: Subject & { member: Member } }
  | { action: 'undo'; who: Subject & { member: Member }; again: string }
  | { action: 'delete'; who: Subject };

export function useMemberAdmin(
  me: CurrentUser,
  on: { onChanged: () => void; onMarked: (id: string, mark: MemberAlum | null) => void; onOutcome: () => void },
) {
  const canEdit = can(me, 'edit_officers');
  const isAdmin = can(me, 'admin');
  const [asking, setAsking] = useState<Asking | null>(null);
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
      await api('memberRestore', { params: { id: member.person_id }, body: {} });
      finish({ text: `${nameOf(member)} is a member again.` });
    } catch (e) {
      finish({ text: (e as Error).message, failed: true });
    } finally {
      setBusy(false);
    }
  }

  async function mark(id: string, marked: boolean) {
    if (busy) return;
    setBusy(true);
    const params = { id };
    try {
      const r = marked ? await api('memberAlumClear', { params }) : await api('memberAlumMark', { params, body: {} });
      on.onMarked(id, r.potentialAlum);
      on.onChanged();
    } catch (e) {
      finish({ text: (e as Error).message, failed: true });
    } finally {
      setBusy(false);
    }
  }

  const items = ({ member, removal, alum }: AdminTarget): MenuItem[] => {
    const who = { ...subjectOf(member), member };
    const again = removal?.registeredAgainOn;
    return [
      ...(isAdmin ? [{ label: alum ? 'Clear potential alum' : 'Mark as potential alum', onSelect: () => void mark(who.id, alum) }] : []),
      ...(canEdit
        ? [
            ...(removal
              ? [
                  again
                    ? { label: 'Undo removal…', onSelect: () => setAsking({ action: 'undo', who, again }) }
                    : { label: 'Undo removal', onSelect: () => void undo(member) },
                ]
              : []),
            ...(removal?.state === 'removed' ? [] : [{ label: removal ? 'Remove again…' : 'Remove…', onSelect: () => setAsking({ action: 'remove', who }) }]),
            { label: 'Delete permanently…', danger: true, onSelect: () => setAsking({ action: 'delete', who }) },
          ]
        : []),
    ];
  };

  const pastItems = (r: PastRemoval): MenuItem[] => [
    ...(isAdmin && r.potentialAlum ? [{ label: 'Clear potential alum', onSelect: () => void mark(r.personId, true) }] : []),
    ...(canEdit ? [{ label: 'Delete permanently…', danger: true, onSelect: () => setAsking({ action: 'delete', who: { id: r.personId, name: pastName(r) } }) }] : []),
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

  const close = () => setAsking(null);
  const wentOff = (accounts: MemberAccount[]) => accounts.filter((a) => a.state === 'off').map((a) => `${a.name}’s officer account is off. `).join('');
  const left = (kept: AttendanceKept[]) =>
    kept
      .map((k) => ` ${k.rows} past event ${k.rows === 1 ? 'row' : 'rows'} under ${k.email} ${k.rows === 1 ? 'was' : 'were'} left: ${KEPT_WHY[k.reason]}`)
      .join('');
  let dialog: ComponentChildren = null;
  if (asking?.action === 'remove') {
    const { member } = asking.who;
    dialog = (
      <RemoveDialog
        who={asking.who}
        onClose={close}
        onDone={(r) => finish({ text: `${nameOf(member)} is removed. ${wentOff(r.accounts)}${r.access.message} You can undo this until ${fmtDate(r.undoUntil)}.`, undo: member })}
      />
    );
  } else if (asking?.action === 'undo') {
    dialog = <UndoDialog who={asking.who} again={asking.again} onClose={close} onDone={() => finish({ text: `${asking.who.name} is a member again, with the details from their new registration.` })} />;
  } else if (asking) {
    dialog = (
      <DeleteDialog who={asking.who} onClose={close} onDone={(r) => finish({ text: `${asking.who.name} is permanently deleted. ${wentOff(r.accounts)}${r.access.message}${left(r.attendanceKept ?? [])}` })} />
    );
  }

  return { enabled: canEdit || isAdmin, items, pastItems, notice, dialog };
}

/** Why Delete leaves a past event row that may be somebody else's. */
const KEPT_WHY: Record<AttendanceKept['reason'], string> = {
  in_use: 'someone else has that email now.',
  earlier_removal: 'another removed member has that email. If that is the same person, delete that one too.',
  other_name: 'another person’s name is on that email.',
  unanswered: 'a guest with the same name, and nobody has said if it is them.',
};
const VISIT_KIND: Record<ErasedVisit['kind'], string> = { guest: '', survey: 'Survey answer', host: 'Host on Luma', file: 'In a file that waits for an answer' };

/** What Delete erases on past events, read when the dialog opens. */
function useErased(id: string) {
  const [state, setState] = useState<{ erased: ErasedVisit[]; kept: AttendanceKept[] } | null>(null);
  const [error, setError] = useState('');
  const [tries, setTries] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setError('');
    api('memberDeletePreview', { params: { id }, signal: controller.signal }).then(setState, (e) => e.name !== 'AbortError' && setError((e as Error).message));
    return () => controller.abort();
  }, [id, tries]);
  return { state, error, retry: () => setTries(tries + 1) };
}

/** The list an officer checks first: a row can be filed under the wrong person, and Delete is for good. */
function ErasedVisits({ list: { state, error, retry }, busy }: { list: ReturnType<typeof useErased>; busy: boolean }) {
  if (error)
    return (
      <div class="notice notice--negative members-erased-error" role="alert">
        <span>{error}</span>
        <button type="button" class="btn btn--small" disabled={busy} onClick={retry}>
          Try again
        </button>
      </div>
    );
  if (!state) return <p role="status">Looking up their past events…</p>;
  const { erased, kept } = state;
  return (
    <section class="members-erased" aria-labelledby="member-erased-head" data-erased-visits>
      <h4 id="member-erased-head">Erased from past events ({erased.length})</h4>
      {erased.length ? (
        <>
          <p class="muted small">Check the names. If a row is someone else’s, cancel.</p>
          <ul tabIndex={0} aria-labelledby="member-erased-head">
            {erased.map((v, i) => (
              <li key={i}>
                <span>
                  <strong>{v.eventName || 'Unnamed event'}</strong>
                  <span class="muted small"> {[v.startsAt && fmtDate(v.startsAt), VISIT_KIND[v.kind]].filter(Boolean).join(' · ')}</span>
                </span>
                <span class="small">
                  {[v.names.join(', ') || 'No name', v.emails.join(', ')].filter(Boolean).join(' · ')}
                  {v.otherName && <span class="badge badge--attention">Different name</span>}
                </span>
              </li>
            ))}
          </ul>
        </>
      ) : (
        <p class="muted small">Nothing on past events is surely theirs.</p>
      )}
      {kept.length > 0 && (
        <>
          <h4>Left as they are</h4>
          <ul class="members-kept">
            {kept.map((k) => (
              <li key={`${k.email} ${k.reason}`} class="small">
                {k.email} ({k.rows} {k.rows === 1 ? 'row' : 'rows'}): {KEPT_WHY[k.reason]}
                {k.reason === 'unanswered' && ' If it is, cancel and answer Yes under Needs review first.'}
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

/** The officer accounts and the removal as they are now, read when a dialog opens. */
function useFresh(who: Subject) {
  const [state, setState] = useState<{ accounts: MemberAccount[]; again: string | null } | null>(who.member ? null : { accounts: [], again: null });
  const [error, setError] = useState('');
  useEffect(() => {
    if (!who.member) return;
    const controller = new AbortController();
    api('memberDetail', { params: { id: who.id }, signal: controller.signal }).then(
      (d) => setState({ accounts: d.accounts, again: d.removal?.registeredAgainOn ?? null }),
      (e) => e.name !== 'AbortError' && setError((e as Error).message),
    );
    return () => controller.abort();
  }, [who.id]);
  return { state, error };
}

/** Which record this is: two members can have the same name. */
function Who({ who }: { who: Subject }) {
  const m = who.member;
  return (
    <p class="members-who" data-member-who>
      {m ? (
        <>
          <span>{m.uw_email || m.personal_email || m.cs_email || 'No email'}</span>
          <span class="muted small">
            Joined {day(m.join_date)} · ID {who.id}
          </span>
        </>
      ) : (
        <span class="muted small">ID {who.id}</span>
      )}
    </p>
  );
}

function AccountLines({ state }: { state: { accounts: MemberAccount[] } | null }) {
  if (!state) return <li role="status">Checking for an officer account…</li>;
  if (!state.accounts.length) return <li>No officer account uses their emails.</li>;
  return (
    <>
      {state.accounts.map((a) => (
        <li key={a.id} data-account={a.state}>
          {accountLine(a)}
        </li>
      ))}
    </>
  );
}

function Failure({ children }: { children: string }) {
  return children ? (
    <p class="notice notice--negative" role="alert">
      {children}
    </p>
  ) : null;
}

function RemoveDialog({ who, onClose, onDone }: { who: Subject; onClose: () => void; onDone: (r: MemberRemoval) => void }) {
  const fresh = useFresh(who);
  const again = fresh.state?.again;
  const [both, setBoth] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function go() {
    setBusy(true);
    setError('');
    try {
      onDone((await api('memberRemove', { params: { id: who.id }, body: again ? { registeredAgain: true } : {} })).removal);
    } catch (e) {
      setError((e as Error).message);
      setBusy(false);
    }
  }
  return (
    <ConfirmDialog label={`Remove ${who.name}`} busy={busy} onClose={onClose}>
      <div class="stack">
        <h3 tabIndex={-1}>Remove {who.name}?</h3>
        <Who who={who} />
        <ul class="members-consequences">
          <li>Their membership record is deleted from Cloudflare D1 now.</li>
          <AccountLines state={fresh.state} />
          <li>You can undo this for 30 days. After that the saved copy is erased.</li>
        </ul>
        {again && (
          <label class="members-again">
            <input type="checkbox" checked={both} disabled={busy} onChange={(e) => setBoth(e.currentTarget.checked)} />
            <span>They registered again on {day(again)}. Remove that new registration too. Undo brings back the earlier details, not the new ones.</span>
          </label>
        )}
        <Failure>{error || fresh.error}</Failure>
        <div class="action-row">
          <button type="button" class="btn btn--primary" disabled={busy || !fresh.state || (!!again && !both)} onClick={go}>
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

/** Undo when they registered again under the same ID: the newer details win, and that is said first. */
function UndoDialog({ who, again, onClose, onDone }: { who: Subject; again: string; onClose: () => void; onDone: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function go() {
    setBusy(true);
    setError('');
    try {
      await api('memberRestore', { params: { id: who.id }, body: { registeredAgain: true } });
      onDone();
    } catch (e) {
      setError((e as Error).message);
      setBusy(false);
    }
  }
  return (
    <ConfirmDialog label={`Undo removing ${who.name}`} busy={busy} onClose={onClose}>
      <div class="stack">
        <h3 tabIndex={-1}>Undo removing {who.name}?</h3>
        <Who who={who} />
        <p>They registered again on {day(again)}, so Cloudflare already has a newer record for them.</p>
        <ul class="members-consequences">
          <li>The details from their new registration are kept.</li>
          <li>Their earlier form answers are put back, and so is an officer account this removal turned off.</li>
          <li>The earlier details saved here, such as the email above, are erased. Copy anything you need first.</li>
        </ul>
        <Failure>{error}</Failure>
        <div class="action-row">
          <button type="button" class="btn btn--primary" disabled={busy} onClick={go}>
            {busy ? 'Undoing…' : 'Undo and keep the new details'}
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

function DeleteDialog({ who, onClose, onDone }: { who: Subject; onClose: () => void; onDone: (r: { accounts: MemberAccount[]; access: { message: string }; attendanceKept?: AttendanceKept[] }) => void }) {
  const fresh = useFresh(who);
  const visits = useErased(who.id);
  const again = fresh.state?.again;
  const [both, setBoth] = useState(false);
  const [typed, setTyped] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [issue, setIssue] = useState('');
  const name = squash(who.name);
  const ready = squash(typed) === name && !!fresh.state && !!visits.state && !visits.error && (!again || both);
  async function go() {
    if (!ready || busy) return;
    setBusy(true);
    setError('');
    setIssue('');
    try {
      onDone(await api('memberDelete', { params: { id: who.id }, body: { confirmName: typed, ...(again ? { registeredAgain: true } : {}) } }));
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
        <Who who={who} />
        <ul class="members-consequences">
          {who.member && <li>Their membership record and form answers are erased from Cloudflare D1 and from this dashboard.</li>}
          <li>Past event attendance stays in the totals, without their name or email.</li>
          {who.member && <AccountLines state={fresh.state} />}
          <li>What stays: an officer account and its history, backups until they expire, and any external contact, donor or Launchpad account with the same email.</li>
          <li>Reading the same event from Luma again doesn’t bring them back. Importing an old guest list, a second Luma listing of an event or a survey can add them again.</li>
        </ul>
        <ErasedVisits list={visits} busy={busy} />
        <p class="notice notice--attention">This can’t be undone.{who.member && ' To keep 30 days to change your mind, use Remove instead.'}</p>
        {again && (
          <label class="members-again">
            <input type="checkbox" checked={both} disabled={busy} onChange={(e) => setBoth(e.currentTarget.checked)} />
            <span>They registered again on {day(again)}. Delete that new registration too.</span>
          </label>
        )}
        <Field id="member-delete-name" label={<>Type “{name}” to confirm</>} error={issue}>
          <input class="input" {...describe('member-delete-name', issue)} value={typed} autocomplete="off" spellcheck={false} disabled={busy} onInput={(e) => setTyped(e.currentTarget.value)} />
        </Field>
        <Failure>{error || fresh.error}</Failure>
        <div class="action-row">
          <button type="submit" class="btn btn--danger" disabled={busy || !ready}>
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
