/**
 * Member admin on the Members page: Remove (undoable for 30 days), Undo, Delete and the potential
 * alum mark. useMemberAdmin gives the page the menu items, the dialog and the result notice; the
 * server decides who may do what, and every refusal is shown in its words.
 */
import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError, fieldErrors, type ResponseOf } from '../../../lib/api/client';
import type { AttendanceKept, CurrentUser, ErasedVisit, Member, MemberAccount, MemberAlum, MemberRemoval, PastRemoval } from '../../../lib/contracts';
import { fmtDate, fmtDateTime } from '../../../lib/format';
import { can } from '../../../lib/session';
import { DrawerBody, DrawerFoot, useHeldOpen } from '../../components/Drawer';
import { Fold, Folds } from '../../components/Fold';
import { describe, Field } from '../../components/kit';
import { RowMenu, type MenuItem } from '../../components/people';
import { PersonFacts, PersonSection } from '../../components/PersonDrawer';
import { isOff, leftOffLine, undoAccountsLine, type Restored } from './accountsOff';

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
  if (isOff(a)) return `${a.name}’s officer account (${a.email}) is already off.`;
  return `${a.name}’s officer account (${a.email}) is turned off${a.access ? ' and its Cloudflare access is revoked' : ''}.`;
}

// ─── when the answer is lost ───

const UNSURE = 'We couldn’t confirm it. Reload to check.';
/** The request or its answer was lost on the way, so the change may have been made. */
const isLost = (e: unknown) => e instanceof ApiCallError && e.status === 0;

/** A member as the server has them now: in the directory or removed, past their 30 days, or gone. */
async function readMember(id: string) {
  let detail: ResponseOf<'memberDetail'> | null = null;
  try {
    detail = await api('memberDetail', { params: { id } });
  } catch (e) {
    if (!(e instanceof ApiCallError) || e.status !== 404) throw e;
  }
  const past = detail ? undefined : (await api('membersList', { query: { removed: 'yes', limit: 1 } })).pastRemovals.find((r) => r.personId === id);
  return { detail, past };
}

/**
 * Does a write. When its answer is lost, `done` looks at the member as they are now and says what
 * the answer would have been, or undefined when that can't be told: the server may still be busy.
 */
async function confirmed<T>(id: string, write: () => Promise<T>, done: (now: Awaited<ReturnType<typeof readMember>>) => T | undefined): Promise<T> {
  try {
    return await write();
  } catch (e) {
    if (!isLost(e)) throw e;
    const result = await readMember(id).then(done, () => undefined);
    if (result === undefined) throw new Error(UNSURE);
    return result;
  }
}
const restored = (now: Awaited<ReturnType<typeof readMember>>) => (now.detail && !now.detail.removal ? { accountsLeftOff: null } : undefined);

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
          ['Officer account', r.accounts.map((a) => `${a.name}: ${isOff(a) ? 'turned off' : 'on'}`).join(', ') || 'None'],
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
        the same email was already on an event when the 30 days ended, and the guest has their name or none.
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
  | { action: 'undo'; who: Subject & { member: Member }; again: string; accounts: MemberAccount[] }
  | { action: 'delete'; who: Subject }
  | { action: 'alum'; who: Subject };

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
      const r = await confirmed<Restored>(member.person_id, () => api('memberRestore', { params: { id: member.person_id }, body: {} }), restored);
      finish({ text: `${nameOf(member)} is a member again. ${leftOffLine(r.accountsLeftOff)}`.trim() });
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
      const r = await confirmed<{ potentialAlum: MemberAlum | null }>(
        id,
        () => (marked ? api('memberAlumClear', { params }) : api('memberAlumMark', { params, body: {} })),
        ({ detail }) => (detail && !!detail.potentialAlum !== marked ? detail : undefined),
      );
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
                    ? { label: 'Undo removal…', onSelect: () => setAsking({ action: 'undo', who, again, accounts: removal.accounts }) }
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
    ...(isAdmin && r.potentialAlum ? [{ label: 'Clear potential alum…', onSelect: () => setAsking({ action: 'alum', who: { id: r.personId, name: pastName(r) } }) }] : []),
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
  const wentOff = (accounts: MemberAccount[]) => accounts.filter(isOff).map((a) => `${a.name}’s officer account is off. `).join('');
  const left = (kept: AttendanceKept[]) =>
    kept
      .map((k) => ` ${counted(k, 'past event ')}${k.email && ` under ${k.email}`} ${k.rows === 1 ? 'was' : 'were'} left: ${KEPT_WHY[k.reason]}`)
      .join('');
  let dialog: ComponentChildren = null;
  if (asking?.action === 'remove') {
    const { member } = asking.who;
    dialog = (
      <RemoveDialog
        who={asking.who}
        onClose={close}
        onUnsure={on.onChanged}
        onDone={(r) => finish({ text: `${nameOf(member)} is removed. ${wentOff(r.accounts)}${r.access.message} You can undo this until ${fmtDate(r.undoUntil)}.`, undo: member })}
      />
    );
  } else if (asking?.action === 'undo') {
    dialog = <UndoDialog who={asking.who} again={asking.again} accounts={asking.accounts} onClose={close} onUnsure={on.onChanged} onDone={(r) => finish({ text: `${asking.who.name} is a member again, with the details from their new registration. ${leftOffLine(r.accountsLeftOff)}`.trim() })} />;
  } else if (asking?.action === 'alum') {
    dialog = (
      <AlumDialog
        who={asking.who}
        onClose={close}
        onDone={() => {
          close();
          on.onChanged();
        }}
      />
    );
  } else if (asking) {
    dialog = (
      <DeleteDialog
        who={asking.who}
        onClose={close}
        onUnsure={on.onChanged}
        onDone={(r) =>
          finish({
            text: `${asking.who.name} is permanently deleted. ${r === LOST ? 'The connection dropped before the details came back: check Officers for an account that is still on.' : `${wentOff(r.accounts)}${r.access.message}${left(r.attendanceKept ?? [])}`}`,
          })
        }
      />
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
  same_name: 'their name, under an email the dashboard doesn’t know is theirs.',
  audit_log: 'their name, in an entry about someone else.',
};
/** What to do first when it is theirs after all. */
const KEPT_DO: Partial<Record<AttendanceKept['reason'], string>> = {
  unanswered: " If it is, cancel and answer “It's them” under Needs review first.",
  same_name: ' If it is, cancel and put that email on their record first.',
};
const counted = (k: AttendanceKept, what = '') => (k.reason === 'audit_log' ? `${k.rows} audit log ${k.rows === 1 ? 'entry' : 'entries'}` : `${k.rows} ${what}${k.rows === 1 ? 'row' : 'rows'}`);
const VISIT_KIND: Record<ErasedVisit['kind'], string> = { guest: '', survey: 'Survey answer', host: 'Host on Luma', file: 'In a file that waits for an answer' };

/** Something a dialog reads when it opens, and again when asked to. */
interface Read<T> {
  state: T | null;
  error: string;
  retry: () => void;
}
function useRead<T>(id: string, load: (signal: AbortSignal) => Promise<T>): Read<T> {
  const [state, setState] = useState<T | null>(null);
  const [error, setError] = useState('');
  const [tries, setTries] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setState(null);
    setError('');
    load(controller.signal).then(setState, (e) => e.name !== 'AbortError' && setError((e as Error).message));
    return () => controller.abort();
  }, [id, tries]);
  return { state, error, retry: () => setTries((n) => n + 1) };
}

/** What Delete erases on past events. */
const useErased = (id: string) => useRead(id, (signal) => api('memberDeletePreview', { params: { id }, signal }));

/** What couldn't be read, with one button that reads all of it again. */
function ReadFailures({ reads, busy }: { reads: Read<unknown>[]; busy: boolean }) {
  const failed = reads.filter((r) => r.error);
  if (!failed.length) return null;
  return (
    <div class="notice notice--negative members-erased-error" role="alert">
      <span>{[...new Set(failed.map((r) => r.error))].join(' ')}</span>
      <button type="button" class="btn btn--small" disabled={busy} onClick={() => failed.forEach((r) => r.retry())}>
        Try again
      </button>
    </div>
  );
}

/** The list an officer checks first: a row can be filed under the wrong person, and Delete is for good. */
function ErasedVisits({ list: { state, error }, past }: { list: ReturnType<typeof useErased>; past: boolean }) {
  if (error) return null;
  if (!state) return <p role="status">Looking up their past events…</p>;
  const { erased, kept } = state;
  return (
    <section class="members-erased" aria-labelledby="member-erased-head" data-erased-visits>
      <h3 id="member-erased-head">Erased from past events ({erased.length})</h3>
      {erased.length ? (
        <>
          <p class="muted small">Check the names. If a row is someone else’s, cancel, take that email off this member’s record, then come back.</p>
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
        <p class="muted small">No past events are listed under their name or email.</p>
      )}
      {kept.length > 0 && (
        <>
          <h3>Left as they are</h3>
          <ul class="members-kept">
            {kept.map((k) => (
              <li key={`${k.email} ${k.reason}`} class="small">
                {k.names.join(', ') || 'No name'} · {k.email || 'No email'} ({counted(k)}): {KEPT_WHY[k.reason]}
                {KEPT_DO[k.reason]}
              </li>
            ))}
          </ul>
        </>
      )}
      {past && <p class="muted small members-unknown">Their name and emails are already erased here, so a guest, survey answer, host, waiting file or audit log entry that isn’t filed under them can’t be found or listed.</p>}
    </section>
  );
}

/** The officer accounts and the removal as they are now. A past removal has neither. */
const useFresh = (who: Subject) =>
  useRead<{ accounts: MemberAccount[]; again: string | null }>(who.id, async (signal) => {
    if (!who.member) return { accounts: [], again: null };
    const d = await api('memberDetail', { params: { id: who.id }, signal });
    return { accounts: d.accounts, again: d.removal?.registeredAgainOn ?? null };
  });

/** Which record this is: two members can have the same name. */
function Who({ who }: { who: Subject }) {
  const m = who.member;
  return (
    <p class="members-who small" data-member-who>
      {m && `${m.uw_email || m.personal_email || m.cs_email || 'No email'} · Joined ${day(m.join_date)} · `}ID {who.id}
    </p>
  );
}

function AccountLines({ fresh: { state, error } }: { fresh: ReturnType<typeof useFresh> }) {
  if (error) return <li>Couldn’t check for an officer account.</li>;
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

/** A dialog's buttons, always in view under the part that scrolls, with what went wrong above them. */
function Foot({ error, busy, onClose, children, action }: { error: string; busy: boolean; onClose: () => void; children?: ComponentChildren; action: ComponentChildren }) {
  return (
    <DrawerFoot>
      {children}
      {error && (
        <p class="notice notice--negative" role="alert">
          {error}
        </p>
      )}
      <button type="button" class="btn" disabled={busy} onClick={onClose}>
        Cancel
      </button>
      {action}
    </DrawerFoot>
  );
}

/** A dialog for one change to a member. onUnsure: the answer was lost and nobody can tell what happened. */
interface ActionProps<T> {
  who: Subject;
  onClose: () => void;
  onUnsure: () => void;
  onDone: (result: T) => void;
}

function RemoveDialog({ who, onClose, onUnsure, onDone }: ActionProps<MemberRemoval>) {
  const fresh = useFresh(who);
  const again = fresh.state?.again;
  const [both, setBoth] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function go() {
    setBusy(true);
    setError('');
    try {
      onDone(
        await confirmed(
          who.id,
          async () => (await api('memberRemove', { params: { id: who.id }, body: again ? { registeredAgain: true } : {} })).removal,
          ({ detail }) => (detail?.removal?.state === 'removed' && !detail.removal.registeredAgainOn && !detail.removal.mismatch ? detail.removal : undefined),
        ),
      );
    } catch (e) {
      setError((e as Error).message);
      setBusy(false);
      if ((e as Error).message === UNSURE) onUnsure();
    }
  }
  return (
    <ConfirmDialog label={`Remove ${who.name}`} title={`Remove ${who.name}?`} who={who} busy={busy} onClose={onClose}>
      <DrawerBody>
        <ul class="members-consequences">
          <li>Their membership record is deleted from Cloudflare D1 now.</li>
          <AccountLines fresh={fresh} />
          <li>Their past events and history are kept, and you find them under Show removed.</li>
          <li>You can undo this for 30 days. After that the saved copy is erased.</li>
        </ul>
        <ReadFailures reads={[fresh]} busy={busy} />
      </DrawerBody>
      <Foot
        error={error}
        busy={busy}
        onClose={onClose}
        action={
          <button type="button" class="btn btn--primary" disabled={busy || !fresh.state || (!!again && !both)} onClick={go}>
            {busy ? 'Removing…' : 'Remove'}
          </button>
        }
      >
        {again && (
          <label class="members-again">
            <input type="checkbox" checked={both} disabled={busy} onChange={(e) => setBoth(e.currentTarget.checked)} />
            <span>They registered again on {day(again)}. Remove that new registration too. Undo brings back the earlier details, not the new ones.</span>
          </label>
        )}
      </Foot>
    </ConfirmDialog>
  );
}

/** Undo when they registered again under the same ID: the newer details win, and that is said first. */
function UndoDialog({ who, again, accounts, onClose, onUnsure, onDone }: ActionProps<Restored> & { again: string; accounts: MemberAccount[] }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function go() {
    setBusy(true);
    setError('');
    try {
      onDone(await confirmed<Restored>(who.id, () => api('memberRestore', { params: { id: who.id }, body: { registeredAgain: true } }), restored));
    } catch (e) {
      setError((e as Error).message);
      setBusy(false);
      if ((e as Error).message === UNSURE) onUnsure();
    }
  }
  return (
    <ConfirmDialog label={`Undo removing ${who.name}`} title={`Undo removing ${who.name}?`} who={who} busy={busy} onClose={onClose}>
      <DrawerBody>
        <p>They registered again on {day(again)}, so Cloudflare already has a newer record for them.</p>
        <ul class="members-consequences">
          <li>The details from their new registration are kept.</li>
          <li>{undoAccountsLine(accounts)}</li>
          <li>The earlier details saved here, such as the email above, are erased. Copy anything you need first.</li>
        </ul>
      </DrawerBody>
      <Foot
        error={error}
        busy={busy}
        onClose={onClose}
        action={
          <button type="button" class="btn btn--primary" disabled={busy} onClick={go}>
            {busy ? 'Undoing…' : 'Undo and keep the new details'}
          </button>
        }
      />
    </ConfirmDialog>
  );
}

/** After 30 days the mark is the only thing that keeps the name. */
function AlumDialog({ who, onClose, onDone }: Omit<ActionProps<void>, 'onUnsure'>) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function go() {
    setBusy(true);
    setError('');
    try {
      await confirmed<unknown>(
        who.id,
        () => api('memberAlumClear', { params: { id: who.id } }),
        ({ past }) => (past && !past.potentialAlum ? true : undefined),
      );
      onDone();
    } catch (e) {
      setError((e as Error).message);
      setBusy(false);
    }
  }
  return (
    <ConfirmDialog label={`Clear potential alum for ${who.name}`} title={`Clear potential alum for ${who.name}?`} who={who} busy={busy} onClose={onClose}>
      <DrawerBody>
        <p>Their name is kept only for this mark, so clearing it erases the name for good. Their ID stays on this list.</p>
      </DrawerBody>
      <Foot
        error={error}
        busy={busy}
        onClose={onClose}
        action={
          <button type="button" class="btn btn--danger" disabled={busy} onClick={go}>
            {busy ? 'Clearing…' : 'Clear the mark and erase the name'}
          </button>
        }
      />
    </ConfirmDialog>
  );
}

/** The list on screen is another one now. A refusal because of that says so itself. */
const LIST_CHANGED = 'The list has changed. Check it, then confirm again.';
const saysChanged = (error: string) => error.includes('Check the new list');

const squash = (s: string) => s.trim().replace(/\s+/g, ' ');

/** Deleted, but the answer with the details was lost. */
const LOST = { ok: true, accounts: [], access: { state: 'none', message: '' }, attendanceKept: [] } as ResponseOf<'memberDelete'>;

function DeleteDialog({ who, onClose, onUnsure, onDone }: ActionProps<ResponseOf<'memberDelete'>>) {
  const fresh = useFresh(who);
  const visits = useErased(who.id);
  // The list that the typed name confirms. Another one needs a new confirmation.
  const [seen, setSeen] = useState('');
  const [changed, setChanged] = useState(false);
  const list = visits.state?.fingerprint;
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => {
    if (!list) return;
    if (seen && seen !== list) {
      form.current?.querySelector('[data-erased-visits]')?.scrollIntoView({ block: 'start' });
      setChanged(true);
      setTyped('');
      setBoth(false);
    }
    setSeen(list);
  }, [list]);
  const again = fresh.state?.again;
  const [both, setBoth] = useState(false);
  const [typed, setTyped] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [issue, setIssue] = useState('');
  const name = squash(who.name);
  const ready = squash(typed) === name && !!fresh.state && !!list && seen === list && (!again || both);
  async function go() {
    if (!ready || !list || busy) return;
    setBusy(true);
    setChanged(false);
    setError('');
    setIssue('');
    try {
      onDone(
        await confirmed(
          who.id,
          () => api('memberDelete', { params: { id: who.id }, body: { confirmName: typed, fingerprint: list, ...(again ? { registeredAgain: true } : {}) } }),
          ({ detail, past }) => (detail || past ? undefined : LOST),
        ),
      );
    } catch (e) {
      const field = fieldErrors(e).confirmName ?? '';
      setIssue(field);
      setError(field ? '' : (e as Error).message);
      setBusy(false);
      if (field) return;
      if ((e as Error).message === UNSURE) onUnsure();
      // Whatever went wrong, part of it may be done or the list may be old: look again.
      visits.retry();
      fresh.retry();
    }
  }
  return (
    <ConfirmDialog label={`Permanently delete ${name}`} title={`Permanently delete ${name}?`} who={who} busy={busy} onClose={onClose}>
      <form
        ref={form}
        class="drawer-form"
        onSubmit={(e) => {
          e.preventDefault();
          void go();
        }}
      >
        <DrawerBody>
          <ul class="members-consequences">
            {who.member && <li>Erased: their membership record and their form answers.</li>}
            <li>Their name and email are taken off the past events listed below. The events and their totals stay.</li>
            {fresh.state?.accounts.map((a) => (
              <li key={a.id} data-account={a.state}>
                {accountLine(a)}
              </li>
            ))}
          </ul>
          <ReadFailures reads={[visits, fresh]} busy={busy} />
          <ErasedVisits list={visits} past={!who.member} />
          <Folds>
            <Fold id="member-delete-more" title="What stays, and what can add them again" summary="">
              <p>What stays: an officer account and its history, calendar invitations already sent, backups until they expire, and any external contact, donor or Launchpad account with the same email. A guest with their name under an email the dashboard doesn’t know is theirs also stays.</p>
              <p>Reading the same event from Luma again doesn’t bring them back. Importing an old guest list, a second Luma listing of an event or a survey can add them again.</p>
            </Fold>
          </Folds>
        </DrawerBody>
        <Foot
          error={[error, changed && !saysChanged(error) && LIST_CHANGED].filter(Boolean).join(' ')}
          busy={busy}
          onClose={onClose}
          action={
            <button type="submit" class="btn btn--danger" disabled={busy || !ready}>
              {busy ? 'Deleting…' : 'Delete permanently'}
            </button>
          }
        >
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
        </Foot>
      </form>
    </ConfirmDialog>
  );
}

/**
 * This modal stacks above the detail drawer. With
 * `title` it has the record pop-up's header, and the children draw DrawerBody and DrawerFoot.
 */
export function ConfirmDialog({ label, title, who, children, onClose, busy }: { label: string; title?: string; who?: Subject; busy: boolean; children: ComponentChildren; onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  const held = useHeldOpen(ref, busy);
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    const opener = document.activeElement as HTMLElement | null;
    d.showModal();
    d.querySelector<HTMLElement>('h2, h3')?.focus();
    return () => {
      d.close();
      if (opener?.isConnected) opener.focus();
    };
  }, []);
  return (
    <dialog
      ref={ref}
      class={title ? 'dialog is-popup member-dialog' : 'dialog'}
      aria-label={label}
      onCancel={(event) => {
        if (busy) event.preventDefault();
        else onClose();
      }}
      onClose={() => {
        if (!held.reopen()) onClose();
      }}
    >
      <div class="dialog-inner">
        {title ? (
          <>
            <header class="drawer-head">
              <div class="drawer-heading">
                <h2 tabIndex={-1}>{title}</h2>
                {who && <Who who={who} />}
              </div>
            </header>
            {children}
          </>
        ) : (
          <div class="dialog-body">{children}</div>
        )}
      </div>
    </dialog>
  );
}
