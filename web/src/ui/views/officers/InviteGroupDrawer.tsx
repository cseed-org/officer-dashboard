import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, fieldErrors } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { normalizeAccessEmail } from '../../../lib/accessEmail';
import { copyText } from '../../../lib/clipboard';
import type { InviteGroup, InviteGroupPerson } from '../../../lib/contracts';
import { fmtDateTime, plural } from '../../../lib/format';
import { isEmail } from '../../../lib/profileRules';
import { can, type CurrentUser } from '../../../lib/session';
import { AccessChip } from '../../settings/panels/AccessSyncPanel';
import type { Ask } from '../../components/ask';
import { Drawer, DrawerBody, DrawerFoot, useDrawerForm } from '../../components/Drawer';
import { FootError } from '../../components/FormNote';
import { useFirstMistake } from '../../components/forms';
import { describe, Field } from '../../components/kit';
import { RowMenu } from '../../components/people';
import { errorMessage } from '../../components/states';
import { teamNames } from '../../components/TeamPicker';
import { errText } from './errors';
import { ExpiryField, newRow, PersonRows, type PersonRow, readRows, rowErrors, typed } from './GroupFields';
import { accessNotice, addedNote, type Expiry, GROUP_MAX, type GroupOutcome, groupUntil, joinedOf, readExpiry, savedNote, SKIP_REASON, WEEK_EXPIRY, waitingEmails, waitingOf } from './groups';
import { InviteLink } from './InviteDialog';

type Mode = 'view' | 'add' | 'expiry' | { edit: InviteGroupPerson };

/** A group invite: its link, who joined, who waits, and every change to it. */
export function InviteGroupDrawer({ me, group, syncOn, outcome, setOutcome, ask, onClose, onChanged }: {
  me: CurrentUser;
  group: InviteGroup | null;
  /** The dashboard keeps the Cloudflare sign-in list itself. Without that, someone does it by hand. */
  syncOn: boolean;
  outcome: GroupOutcome | null;
  setOutcome: (o: GroupOutcome | null) => void;
  ask: Ask;
  onClose: () => void;
  onChanged: () => void;
}) {
  const [mode, setMode] = useState<Mode>('view');
  useEffect(() => setMode('view'), [group?.id]);
  const teams = group ? teamNames(group.subteams, 'No team') : '';
  const back = (o?: GroupOutcome) => {
    if (o) {
      setOutcome(o);
      onChanged();
    }
    setMode('view');
  };
  const open = group?.status === 'open';
  const title = !group ? 'Group invite'
    : open && mode === 'add' ? 'Add people'
    : open && mode === 'expiry' ? 'Change when the link ends'
    : open && typeof mode === 'object' ? 'Edit person'
    : `Group for ${teams}`;
  return (
    <Drawer open={!!group} onClose={onClose} id="invite-group-details" popup flush title={title}>
      {!group ? null
        : open && mode === 'add' ? <AddPeople group={group} onBack={back} />
        : open && mode === 'expiry' ? <ChangeExpiry group={group} onBack={back} />
        : open && typeof mode === 'object' ? <EditPerson group={group} person={mode.edit} syncOn={syncOn} onBack={back} />
        : <GroupView me={me} group={group} syncOn={syncOn} outcome={outcome} setOutcome={setOutcome} setMode={setMode} ask={ask} onChanged={onChanged} />}
    </Drawer>
  );
}

function GroupView({ me, group, syncOn, outcome, setOutcome, setMode, ask, onChanged }: {
  me: CurrentUser;
  group: InviteGroup;
  syncOn: boolean;
  outcome: GroupOutcome | null;
  setOutcome: (o: GroupOutcome) => void;
  setMode: (m: Mode) => void;
  ask: Ask;
  onChanged: () => void;
}) {
  const { close } = useDrawerForm(false);
  const open = group.status === 'open';
  const link = useApi('inviteGroupLink', { params: { id: group.id } }, null, open);
  const joined = joinedOf(group);
  const waiting = waitingOf(group);
  const full = group.people.length >= GROUP_MAX;
  const done = (note: string, removed: string[]) => {
    setOutcome({ note, skipped: [], access: null, removed: syncOn ? [] : removed });
    onChanged();
  };
  const remove = (p: InviteGroupPerson) => ask({
    title: `Remove ${p.name}?`,
    body: `The link stops working for ${p.email}. You can add them again while the link works.`,
    confirm: 'Remove',
    danger: true,
    audited: true,
    run: async () => {
      await api('inviteGroupPersonRemove', { params: { id: group.id, personId: p.id } });
      done(`${p.name} removed.`, p.email ? [p.email] : []);
    },
  });
  const turnOff = () => ask({
    title: 'Turn off this link?',
    body: `${waiting.length ? `${plural(waiting.length, 'person', 'people')} who haven’t joined will be removed. ` : ''}Officers who joined stay. The link can’t be turned on again.`,
    confirm: 'Turn off',
    danger: true,
    audited: true,
    run: async () => {
      const emails = waitingEmails(group);
      await api('inviteGroupEnd', { params: { id: group.id } });
      done('The link is off.', emails);
    },
  });
  return (
    <div class="drawer-form" data-group-view={group.id}>
      <DrawerBody>
        <div class="stack group-view">
          {outcome && <Outcome outcome={outcome} canApprove={can(me, 'approve_sign_in_changes')} />}
          {open && (link.status === 'ready' ? <InviteLink link={link.data.link} />
            : link.status === 'error' ? <p class="notice notice--attention" role="status" data-group-link-error>{errorMessage(link.error)}</p>
            : <p class="muted small">Loading the link…</p>)}
          <p class="flush muted small" data-group-until>
            {groupUntil(group)}.{group.createdBy ? ` Made by ${group.createdBy.name}, ${fmtDateTime(group.createdAt)}.` : ''}
          </p>
          <PeopleList title="Joined" people={joined} empty={open ? 'Nobody yet.' : 'Nobody joined.'} />
          {open && (
            <PeopleList title="Waiting" people={waiting} empty="Nobody is waiting." actions={(p) => (
              <RowMenu floating label={`More for ${p.name}`} items={[
                { label: 'Edit name or email', onSelect: () => setMode({ edit: p }) },
                { label: 'Remove', danger: true, onSelect: () => void remove(p) },
              ]} />
            )} />
          )}
          {!open && group.neverJoined > 0 && (
            <p class="flush" data-group-never-joined>
              {plural(group.neverJoined, 'person', 'people')} never joined and {group.neverJoined === 1 ? 'was' : 'were'} removed.
              {!syncOn && !outcome?.removed?.length && ' Also take their emails out of the Officers group in Cloudflare; the audit log names them.'}
            </p>
          )}
          {open && !syncOn && waiting.length > 0 && (
            <EmailsByHand emails={waitingEmails(group)} data="add">
              Add these emails to the Officers group in Cloudflare by hand. Until then these people get no sign-in code.
            </EmailsByHand>
          )}
        </div>
      </DrawerBody>
      <DrawerFoot>
        {open ? (
          <div class="group-actions">
            <button type="button" class="btn" disabled={full} title={full ? `A group can have at most ${GROUP_MAX} people` : undefined} onClick={() => setMode('add')} data-group-add>Add people</button>
            <button type="button" class="btn" onClick={() => setMode('expiry')} data-group-change-expiry>Change end</button>
            <button type="button" class="btn btn--danger" onClick={() => void turnOff()} data-group-turn-off>Turn off</button>
          </div>
        ) : <span class="drawer-foot-note" />}
        <button type="button" class="btn" onClick={close}>Done</button>
      </DrawerFoot>
    </div>
  );
}

function Outcome({ outcome, canApprove }: { outcome: GroupOutcome; canApprove: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => ref.current?.scrollIntoView({ block: 'nearest' }), [outcome]);
  const waits = accessNotice(outcome.access);
  return (
    <div class="stack" ref={ref} data-group-outcome>
      <p class="notice notice--positive" role="status">{outcome.note}</p>
      {waits && (
        <p class="notice notice--attention" role="status" data-group-access={outcome.access}>
          {waits}{canApprove && outcome.access !== 'unknown' && <>{' '}<a href="/settings#sign-in-list">Open the sign-in list</a></>}
        </p>
      )}
      {outcome.skipped.length > 0 && (
        <section class="group-people" aria-labelledby="group-skipped-h" data-group-skipped>
          <h3 id="group-skipped-h">Not added <span class="tab-count">{outcome.skipped.length}</span></h3>
          <ul>
            {outcome.skipped.map((s, i) => (
              <li key={i} data-skipped={s.reason}>
                <span class="group-person"><strong>{s.name}</strong><span class="muted">{s.email}</span></span>
                <span class="group-person-side">{SKIP_REASON[s.reason]}</span>
              </li>
            ))}
          </ul>
        </section>
      )}
      {!!outcome.removed?.length && (
        <EmailsByHand emails={outcome.removed} data="remove">Take {outcome.removed.length === 1 ? 'this email' : 'these emails'} out of the Officers group in Cloudflare by hand.</EmailsByHand>
      )}
    </div>
  );
}

function PeopleList({ title, people, empty, actions }: { title: string; people: InviteGroupPerson[]; empty: string; actions?: (p: InviteGroupPerson) => ComponentChildren }) {
  const id = `group-${title.toLowerCase()}-h`;
  return (
    <section class="group-people" aria-labelledby={id} data-group-people={title.toLowerCase()}>
      <h3 id={id}>{title} <span class="tab-count">{people.length}</span></h3>
      {people.length ? (
        <ul>
          {people.map((p) => (
            <li key={p.id} data-group-person={p.id}>
              <span class="group-person">
                {p.userId ? <a href={`/officers?person=${encodeURIComponent(p.userId)}`}>{p.name}</a> : <strong>{p.name}</strong>}
                {p.email && <span class="muted">{p.email}</span>}
              </span>
              <span class="group-person-side">
                {p.joinedAt ? <span class="muted small">{fmtDateTime(p.joinedAt)}</span> : <AccessChip access={p.access} />}
                {actions?.(p)}
              </span>
            </li>
          ))}
        </ul>
      ) : <p class="flush muted small">{empty}</p>}
    </section>
  );
}

function EmailsByHand({ emails, children, data }: { emails: string[]; children: ComponentChildren; data: string }) {
  const [copied, setCopied] = useState<boolean | null>(null);
  return (
    <div class="notice notice--attention stack stack--tight" data-group-by-hand={data}>
      <p class="flush">{children}</p>
      <ul class="group-emails">{emails.map((e) => <li key={e}>{e}</li>)}</ul>
      <div class="action-row">
        <button type="button" class="btn btn--small" onClick={async () => setCopied(await copyText(emails.join('\n')))}>Copy emails</button>
        {copied !== null && <span class="small" role="status">{copied ? 'Copied ✓' : 'Select the emails to copy them.'}</span>}
      </div>
    </div>
  );
}

function FormFoot({ dirty, busy, error, note, label, onBack }: { dirty: boolean; busy: boolean; error: string | null; note?: string; label: string; onBack: () => void }) {
  const { leave } = useDrawerForm(dirty, busy);
  return (
    <DrawerFoot>
      {error ? <FootError>{error}</FootError> : <p class="drawer-foot-note">{note}</p>}
      <button type="button" class="btn" disabled={busy} onClick={() => leave(onBack)}>Back</button>
      <button type="submit" class="btn btn--primary" disabled={busy} data-group-save>{busy ? 'Saving…' : label}</button>
    </DrawerFoot>
  );
}

/** One of the drawer's forms: what is sent, and where its mistakes go. */
function useGroupForm(send: () => Promise<GroupOutcome>, onBack: (o?: GroupOutcome) => void, map: (fe: Record<string, string>) => Record<string, string> = (fe) => fe) {
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const { form, refuse } = useFirstMistake();
  const submit = (check: () => Record<string, string>) => async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    const errs = check();
    setErrors(errs);
    setError(null);
    if (Object.keys(errs).length) return refuse();
    setBusy(true);
    try {
      onBack(await send());
    } catch (err) {
      const fe = map(fieldErrors(err));
      setErrors(fe);
      if (Object.keys(fe).length) refuse();
      setError(fe.people ?? (Object.keys(fe).length ? null : errText(err, 'That could not be saved.')));
      setBusy(false);
    }
  };
  return { errors, error, busy, form, submit };
}

function AddPeople({ group, onBack }: { group: InviteGroup; onBack: (o?: GroupOutcome) => void }) {
  const [rows, setRows] = useState<PersonRow[]>(() => [newRow()]);
  const read = readRows(rows);
  const f = useGroupForm(async () => {
    const r = await api('inviteGroupPeopleAdd', { params: { id: group.id }, body: { people: read.people } });
    const added = read.people.length - r.skipped.length;
    return { note: added ? addedNote(added, r.access) : 'Nobody was added.', skipped: r.skipped, access: r.access };
  }, onBack, (fe) => rowErrors(fe, read.keys));
  return (
    <form class="drawer-form" ref={f.form} onSubmit={f.submit(() => read.errors)} noValidate data-group-add-form>
      <DrawerBody inert={f.busy}>
        <div class="fields">
          <p class="flush muted">They join with the link the group already has, and get the same teams: {teamNames(group.subteams)}.</p>
          <PersonRows rows={rows} setRows={setRows} errors={f.errors} max={GROUP_MAX - group.people.length} />
        </div>
      </DrawerBody>
      <FormFoot dirty={rows.some(typed)} busy={f.busy} error={f.error} label="Add people" onBack={() => onBack()} />
    </form>
  );
}

function ChangeExpiry({ group, onBack }: { group: InviteGroup; onBack: (o?: GroupOutcome) => void }) {
  const [expiry, setExpiry] = useState<Expiry>(WEEK_EXPIRY);
  const f = useGroupForm(async () => {
    const until = readExpiry(expiry);
    if ('error' in until) throw new Error(until.error);
    const r = await api('inviteGroupUpdate', { params: { id: group.id }, body: until.value });
    return { note: `The link now works until ${fmtDateTime(r.group?.expiresAt)}.`, skipped: [], access: null };
  }, onBack);
  const check = (): Record<string, string> => {
    const until = readExpiry(expiry);
    return 'error' in until ? { expiresAt: until.error } : {};
  };
  return (
    <form class="drawer-form" ref={f.form} onSubmit={f.submit(check)} noValidate data-group-expiry-form>
      <DrawerBody inert={f.busy}>
        <div class="fields">
          <p class="flush muted">It works until {fmtDateTime(group.expiresAt)}. The new time counts from now, and the link stays the same.</p>
          <ExpiryField id="group-new-expiry" value={expiry} onChange={setExpiry} error={f.errors.expiresAt} />
        </div>
      </DrawerBody>
      <FormFoot dirty={expiry.choice !== WEEK_EXPIRY.choice} busy={f.busy} error={f.error} label="Save" onBack={() => onBack()} />
    </form>
  );
}

function EditPerson({ group, person, syncOn, onBack }: { group: InviteGroup; person: InviteGroupPerson; syncOn: boolean; onBack: (o?: GroupOutcome) => void }) {
  const [name, setName] = useState(person.name);
  const [email, setEmail] = useState(person.email ?? '');
  const now = normalizeAccessEmail(email);
  const moved = now !== person.email;
  const f = useGroupForm(async () => {
    // Only what changed, so a name fix never puts back an email someone else corrected.
    const body = { ...(name.trim() !== person.name ? { name: name.trim() } : {}), ...(moved && now ? { email: now } : {}) };
    const r = await api('inviteGroupPersonUpdate', { params: { id: group.id, personId: person.id }, body });
    return { note: savedNote(name.trim(), r.access), skipped: [], access: r.access, removed: moved && !syncOn && person.email ? [person.email] : [] };
  }, onBack);
  const check = () => {
    const errs: Record<string, string> = {};
    if (!name.trim()) errs.name = 'Enter their full name';
    if (!now) errs.email = 'Enter their school email';
    else if (moved && !isEmail(now)) errs.email = 'That isn’t an email address';
    return errs;
  };
  return (
    <form class="drawer-form" ref={f.form} onSubmit={f.submit(check)} noValidate data-group-person-form>
      <DrawerBody inert={f.busy}>
        <div class="fields">
          <p class="flush muted">The link stays the same. They join with the email you save here.</p>
          <Field id="group-edit-name" label="Full name" error={f.errors.name}>
            <input class="input" {...describe('group-edit-name', f.errors.name)} value={name} maxLength={100} autocomplete="off" onInput={(e) => setName(e.currentTarget.value)} />
          </Field>
          <Field id="group-edit-email" label="School email" error={f.errors.email}>
            <input class="input" {...describe('group-edit-email', f.errors.email)} type="email" value={email} maxLength={254} autocomplete="off" onInput={(e) => setEmail(e.currentTarget.value)} />
          </Field>
        </div>
      </DrawerBody>
      <FormFoot dirty={name !== person.name || email !== (person.email ?? '')} busy={f.busy} error={f.error} label="Save" onBack={() => onBack()} />
    </form>
  );
}
