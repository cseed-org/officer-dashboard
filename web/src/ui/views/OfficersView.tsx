import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { api, ApiCallError, fieldErrors } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { Contact, CurrentUser, DMResult, Invite, InviteResponse, Officer, OfficerActivityResponse, ProfileResponse, SignInAttention, SubteamOption } from '../../lib/contracts';
import {
  PERSONAL_EMAIL_HELP,
  PERSONAL_EMAIL_LABEL,
  SCHOOL_EMAIL_HELP,
  SCHOOL_EMAIL_LABEL,
  SCHOOL_EMAIL_REQUIRED,
  USE_PERSONAL_HELP,
  USE_PERSONAL_LABEL,
  accessEmailHint,
  canSetAccessEmail,
  inviteCodeNotice,
  normalizeAccessEmail,
  signInStatus,
  signInUsesText,
} from '../../lib/accessEmail';
import { AccessChip, AccessSyncBanner, AccessSyncPanel } from './AccessSyncPanel';
import { ROLE_HUE, type Hue } from '../../lib/colors';
import { setParams } from '../../lib/nav';
import { ActivityList, PersonDrawer, PersonFacts, PersonSection, useCopied, usePersonParam, type PersonTab } from '../components/PersonDrawer';
import { ContactLinks, PeopleCard, PeopleChip, PeopleGroup, PeoplePills, PeopleSearch, PersonCell, PersonRow, sortBy, type Column, type Sort } from '../components/PeopleTable';
import { fmtDate, fmtDateTime, fmtShort, safeUrl } from '../../lib/format';
import { Drawer } from '../components/Drawer';
import { ErrorState, Loading } from '../components/states';
import { CalendarPanel } from './CalendarPanel';
import { ProfileForm } from './ProfileForm';
import { focusTeamPicker, sameTeamIds, teamNames, TeamPicker } from '../components/TeamPicker';

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const birthday = (md: string | null) => {
  if (!md) return '—';
  const [m, d] = md.split('-');
  return `${MONTHS[+m! - 1]} ${+d!}`;
};
const cap = (s: string) => s[0]!.toUpperCase() + s.slice(1);
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
const errText = (e: unknown, fallback: string) => (e instanceof ApiCallError || e instanceof Error ? e.message : fallback);

const ROLE_LABEL = { leadership: 'Leadership', director: 'Director', officer: 'Officer' } as const;

function RoleChip({ o }: { o: Pick<Officer, 'role' | 'isOwner'> }) {
  return (
    <span class="people-chips">
      <PeopleChip hue={ROLE_HUE[o.role]} data={{ 'data-role': o.role }}>
        {ROLE_LABEL[o.role]}
      </PeopleChip>
      {o.isOwner && <PeopleChip ghost>Owner</PeopleChip>}
    </span>
  );
}

const statusOf = (o: Officer): [string, Hue | null] =>
  !o.active ? ['Deactivated', null] : o.onboarding === 'pending' ? ['Setting up', 'amber'] : !o.profileComplete ? ['Profile incomplete', 'amber'] : ['Active', 'green'];

const displayName = (o: Officer) => (o.preferredName && o.preferredName !== o.name.split(' ')[0] ? `${o.name} (${o.preferredName})` : o.name);

const OFFICER_COLUMNS: Column<OfficerSort>[] = [
  { label: 'Name', sort: 'name', width: '34%' },
  { label: 'Teams', width: '16%' },
  { label: 'Role', width: '20%' },
  { label: 'Since', sort: 'since', width: '14%' },
  { label: 'Contact', width: '16%' },
];
/** Directors and leadership also see each person's emails, which one they sign in with, and where it stands. */
const OFFICER_COLUMNS_MANAGE: Column<OfficerSort>[] = [
  { label: 'Name', sort: 'name', width: '27%' },
  { label: 'Teams', width: '13%' },
  { label: 'Role', width: '17%' },
  { label: 'Emails and sign-in', width: '22%' },
  { label: 'Since', sort: 'since', width: '9%' },
  { label: 'Contact', width: '12%' },
];
type OfficerSort = 'name' | 'since';
/** "Fall 2026" → 2026.75 so terms sort in calendar order; anything else sorts as text. */
const termValue = (t: string | null) => {
  const m = /^(winter|spring|summer|fall|autumn)\s+(\d{4})$/i.exec(t?.trim() ?? '');
  if (!m) return t ?? null;
  return Number(m[2]) + ({ winter: 0, spring: 0.25, summer: 0.5, fall: 0.75, autumn: 0.75 } as Record<string, number>)[m[1]!.toLowerCase()]!;
};
const sortOfficers = (rows: Officer[], sort: Sort<OfficerSort> | null) =>
  sortBy(rows, sort, (o, k) => (k === 'name' ? o.name : termValue(o.startTerm)));

/** One directory row: avatar and name (opens the drawer), teams, role, start term, contact. */
function OfficerRow({ o, onOpen, manage }: { o: Officer; onOpen: () => void; manage: boolean }) {
  const [status] = statusOf(o);
  const signIn = signInStatus(o.access, !!o.accessEmail);
  const sub = [o.title, o.active && status !== 'Active' ? status : null].filter(Boolean).join(' · ');
  return (
    <PersonRow onOpen={onOpen} data={{ 'data-officer': o.id, 'data-person-row': o.id }}>
      <td>
        <PersonCell id={o.id} name={displayName(o)} avatarUrl={o.avatarUrl} sub={sub || '—'} onOpen={onOpen} />
      </td>
      <td class="team-cell" data-cell="teams">{teamNames(o.subteams) || <span class="muted">—</span>}</td>
      <td data-cell="chip">
        <RoleChip o={o} />
        {o.access && !['has_access', 'none', 'sync_off', 'no_email'].includes(o.access.state) && (
          <>
            {' '}
            <AccessChip access={o.access} />
          </>
        )}
      </td>
      {manage && (
        <td data-cell="sign-in" data-sign-in={signIn.kind}>
          <span class="people-cell">
            <span data-school-email>
              {SCHOOL_EMAIL_LABEL}: {o.schoolEmail ?? <span class="muted">none</span>}
            </span>
            {o.personalEmail && <span class="cell-sub" data-personal-email>{PERSONAL_EMAIL_LABEL}: {o.personalEmail}</span>}
            <span class="cell-sub" data-sign-in-uses={o.signInUses ?? ''}>
              {signInUsesText(o.signInUses)}
            </span>
            <span class="cell-sub" data-sign-in-status>
              {signIn.text}
            </span>
          </span>
        </td>
      )}
      <td class="muted">{o.startTerm ?? '—'}</td>
      <td>
        <ContactLinks email={o.schoolEmail || o.personalEmail} discordId={o.discordId} linkedin={safeUrl(o.linkedin)} />
      </td>
    </PersonRow>
  );
}

/**
 * Leadership's short list of active people who cannot be sent a sign-in code: no sign-in
 * email, or one that clashed when they signed in. Each name opens the person to fix it.
 */
function SignInAttentionList({ items, onOpen }: { items: SignInAttention[]; onOpen: (id: string) => void }) {
  if (!items.length) return null;
  return (
    <div class="notice notice--attention stack" role="status" data-sign-in-attention>
      <p>
        <strong>
          {items.length === 1 ? '1 active person’s sign-in email needs' : `${items.length} active people’s sign-in emails need`} a look.
        </strong>{' '}
        Someone with no sign-in email cannot be sent a one-time code: give them a school email under Manage, or it is filled in the next time they sign in through Cloudflare. A conflict stays here until you change that person’s emails.
      </p>
      <ul class="access-sync-list">
        {items.map((a) => (
          <li key={a.userId} data-sign-in-attention-item={a.kind}>
            <button type="button" class="btn btn--text" onClick={() => onOpen(a.userId)}>
              {a.name}
            </button>
            {a.kind === 'conflict' ? (
              <span class="small">
                {' '}
                {a.source === 'migration' ? 'has the school email' : 'signed in to Cloudflare as'} <span class="mono">{a.email}</span>
                {a.heldBy
                  ? `, which is already the sign-in email ${a.heldBy === 'invite' ? `on the open invite for ${a.heldByName}` : `of ${a.heldByName}`}. Nothing was changed: give one of them a different address.`
                  : ', which is not their sign-in email. Nothing was changed: if it is the right address, set it under Manage.'}
              </span>
            ) : a.kind === 'unconfirmed' ? (
              <span class="small">
                {' '}has <span class="mono">{a.email}</span> on record, typed by themself, and no sign-in email yet. Open them and confirm it under Manage, or it is confirmed when they sign in through Cloudflare with it.
              </span>
            ) : (
              <span class="small"> has no sign-in email.</span>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

// ─────────────────────────── confirm ───────────────────────────

interface Confirm {
  title: string;
  body: string;
  go: string;
  danger?: boolean;
  run: () => Promise<void>;
}

function ConfirmDialog({ c, onClose }: { c: Confirm | null; onClose: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => setError(null), [c]);
  return (
    <Drawer open={!!c} onClose={onClose} id="confirm" kind="dialog" title={c?.title ?? 'Confirm change'}>
      {c && (
        <div class="stack">
          <p>{c.body}</p>
          <p class="field-hint">This change is recorded in the workspace audit log with your name and the time.</p>
          {error && (
            <p class="notice notice--negative" role="alert">
              {error}
            </p>
          )}
          <div class="action-row">
            <button
              class={`btn ${c.danger ? 'btn--danger' : 'btn--primary'}`}
              disabled={busy}
              data-confirm-go
              onClick={async () => {
                setBusy(true);
                try {
                  await c.run();
                  onClose();
                } catch (e) {
                  setError(errText(e, 'That change failed.'));
                } finally {
                  setBusy(false);
                }
              }}
            >
              {c.go}
            </button>
            <button class="btn" onClick={onClose}>
              Cancel
            </button>
          </div>
        </div>
      )}
    </Drawer>
  );
}

// ─────────────────────────── invite dialog ───────────────────────────

function DMStatus({ dm, at }: { dm: DMResult; at?: string | null }) {
  if (dm.status === 'sent')
    return (
      <div class="invite-status invite-status--sent" role="status" data-dm-status="sent">
        <span class="invite-status-text">DM sent ✓</span>
        <time dateTime={dm.sentAt ?? at ?? undefined}>{fmtDateTime(dm.sentAt ?? at ?? null)}</time>
      </div>
    );
  if (dm.status === 'skipped') return null;
  return (
    <div class={`invite-status${dm.status === 'failed' ? ' invite-status--failed' : ''}`} role={dm.status === 'failed' ? 'alert' : 'status'} data-dm-status={dm.status}>
      <span class="invite-status-text">{dm.message ?? 'The DM was not sent.'} Copy the link below instead.</span>
    </div>
  );
}

function InviteLink({ link }: { link: string }) {
  const [copied, setCopied] = useState<boolean | null>(null);
  return (
    <div class="invite-link" data-invite-link>
      <code>{link}</code>
      <button type="button" class="btn" onClick={async () => setCopied(await copy(link))}>
        Copy link
      </button>
      {copied === true && <span class="invite-copied">Link copied ✓</span>}
      {copied === false && <span class="small muted">Select the link to copy it.</span>}
    </div>
  );
}

/** A role an invitation can give. Invitations create officers today (POST /api/invites takes no role). */
export interface InviteRole {
  value: string;
  label: string;
}
const INVITE_ROLES: InviteRole[] = [{ value: 'officer', label: 'Officer' }];

export function InviteDialog({
  open,
  onClose,
  subteams,
  dmConfigured,
  prefill,
  onSent,
  roles = INVITE_ROLES,
}: {
  open: boolean;
  onClose: () => void;
  /** The roles an invitation can give, as data: the select lists whatever it is handed. */
  roles?: InviteRole[];
  subteams: SubteamOption[];
  dmConfigured: boolean | null;
  prefill: { name: string; discordId: string; subteamIds: string[]; schoolEmail: string | null; personalEmail: string | null } | null;
  onSent: () => void;
}) {
  const [name, setName] = useState('');
  const [discordId, setDiscordId] = useState('');
  const [subteamIds, setSubteamIds] = useState<string[]>([]);
  const [schoolEmail, setSchoolEmail] = useState('');
  const [personalEmail, setPersonalEmail] = useState('');
  const [role, setRole] = useState(roles[0]?.value ?? '');
  const [dm, setDm] = useState(!!dmConfigured);
  const [link, setLink] = useState(true);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<InviteResponse | null>(null);

  useEffect(() => {
    if (!open) return;
    setName(prefill?.name ?? '');
    setDiscordId(prefill?.discordId ?? '');
    // One team: nothing to choose. Several: the inviter picks.
    setSubteamIds(prefill?.subteamIds ?? (subteams.length === 1 ? [subteams[0]!.id] : []));
    setSchoolEmail(prefill?.schoolEmail ?? '');
    setPersonalEmail(prefill?.personalEmail ?? '');
    setDm(!!dmConfigured);
    setLink(true);
    setErrors({});
    setError(null);
    setResult(null);
  }, [open]);

  const method = dm && link ? 'both' : dm ? 'dm' : 'link';

  const send = async (e: Event) => {
    e.preventDefault();
    const errs: Record<string, string> = {};
    if (!name.trim()) errs.name = 'Enter their full name';
    if (!/^\d{17,20}$/.test(discordId.trim())) errs.discordId = 'Enter the Discord user ID: a number of 17 to 20 digits';
    if (!subteamIds.length) errs.subteamIds = 'Choose at least one team';
    if (schoolEmail.trim() && !EMAIL_RE.test(schoolEmail.trim())) errs.schoolEmail = 'That isn’t an email address';
    // Everyone has a school email (a re-invite keeps the one the invite already has).
    else if (!schoolEmail.trim() && !prefill?.schoolEmail) errs.schoolEmail = SCHOOL_EMAIL_REQUIRED;
    if (personalEmail.trim() && !EMAIL_RE.test(personalEmail.trim())) errs.personalEmail = 'That isn’t an email address';
    if (!dm && !link) errs.method = 'Choose one or both';
    setErrors(errs);
    setError(null);
    if (Object.keys(errs).length) {
      // Focus goes to the first field in error, in the order the form shows them.
      if (errs.name) document.getElementById('inv-name')?.focus();
      else if (errs.discordId) document.getElementById('inv-discord')?.focus();
      else if (errs.schoolEmail) document.getElementById('inv-school')?.focus();
      else if (errs.personalEmail) document.getElementById('inv-personal')?.focus();
      else if (errs.subteamIds) focusTeamPicker('inv-team');
      return;
    }
    setBusy(true);
    try {
      // An empty field is left out: a re-invite then keeps the email the pending invite has.
      const school = normalizeAccessEmail(schoolEmail);
      const personal = normalizeAccessEmail(personalEmail);
      const r = await api('inviteCreate', {
        body: { name: name.trim(), discordId: discordId.trim(), subteamIds, method, ...(school ? { schoolEmail: school } : {}), ...(personal ? { personalEmail: personal } : {}) },
      });
      setResult(r);
      onSent();
    } catch (err) {
      const fe = fieldErrors(err);
      if (fe.accessEmail && !fe.schoolEmail) fe.schoolEmail = fe.accessEmail;
      if (Object.keys(fe).length) setErrors(fe);
      else setError(errText(err, 'The invite could not be created.'));
    } finally {
      setBusy(false);
    }
  };

  const showLink = result && (result.invite.method !== 'dm' || result.dm.status !== 'sent');
  const d = (id: string) => ({ 'aria-invalid': errors[id] ? true : undefined, 'aria-describedby': errors[id] ? `inv-${id}-error` : undefined });
  const fe = (id: string) =>
    errors[id] ? (
      <p class="field-error" id={`inv-${id}-error`}>
        {errors[id]}
      </p>
    ) : null;

  return (
    <Drawer open={open} onClose={onClose} id="invite" kind="dialog" title={prefill ? 'Resend invitation' : 'Invite an officer'}>
      <form class="invite-form" onSubmit={send} noValidate data-invite-form>
        <p class="invite-intro">The officer receives a link to join the dashboard. Fields marked required must be completed.</p>
        <div class="grid-fields">
          <div class="field">
            <label class="field-label" for="inv-name">
              Full name <span class="field-req">(required)</span>
            </label>
            <input class="input" id="inv-name" value={name} autocomplete="off" required aria-required="true" disabled={!!result} onInput={(e) => setName((e.target as HTMLInputElement).value)} {...d('name')} />
            {fe('name')}
          </div>
          <div class="field">
            <label class="field-label" for="inv-discord">
              Discord user ID <span class="field-req">(required)</span>
            </label>
            <input
              class="input mono"
              id="inv-discord"
              inputMode="numeric"
              autocomplete="off"
              required
              aria-required="true"
              value={discordId}
              disabled={!!result}
              onInput={(e) => setDiscordId((e.target as HTMLInputElement).value)}
              aria-invalid={errors.discordId ? true : undefined}
              aria-describedby={`inv-discord-hint${errors.discordId ? ' inv-discordId-error' : ''}`}
            />
            <p class="field-hint" id="inv-discord-hint">
              A number of 17 to 20 digits, not a username. In Discord, open Settings, then Advanced, and turn on Developer Mode. Right-click the person and choose Copy User ID.
            </p>
            {fe('discordId')}
          </div>
          <div class="field">
            <label class="field-label" for="inv-school">
              {SCHOOL_EMAIL_LABEL} <span class="field-req">(required)</span>
            </label>
            <input
              class="input"
              id="inv-school"
              type="email"
              required
              aria-required="true"
              autocomplete="off"
              value={schoolEmail}
              disabled={!!result}
              onInput={(e) => setSchoolEmail((e.target as HTMLInputElement).value)}
              aria-invalid={errors.schoolEmail ? true : undefined}
              aria-describedby={`inv-school-hint${errors.schoolEmail ? ' inv-schoolEmail-error' : ''}`}
              data-invite-school-email
            />
            <p class="field-hint" id="inv-school-hint">
              {SCHOOL_EMAIL_HELP}
            </p>
            {fe('schoolEmail')}
          </div>
          <div class="field">
            <label class="field-label" for="inv-personal">
              {PERSONAL_EMAIL_LABEL} <span class="field-req">(optional)</span>
            </label>
            <input
              class="input"
              id="inv-personal"
              type="email"
              autocomplete="off"
              value={personalEmail}
              disabled={!!result}
              onInput={(e) => setPersonalEmail((e.target as HTMLInputElement).value)}
              aria-invalid={errors.personalEmail ? true : undefined}
              aria-describedby={`inv-personal-hint${errors.personalEmail ? ' inv-personalEmail-error' : ''}`}
              data-invite-personal-email
            />
            <p class="field-hint" id="inv-personal-hint">
              {PERSONAL_EMAIL_HELP}
            </p>
            {fe('personalEmail')}
          </div>
          <TeamPicker
            id="inv-team"
            label={<>Teams <span class="field-req">(required)</span></>}
            teams={subteams}
            value={subteamIds}
            disabled={!!result}
            error={errors.subteamIds ?? errors.subteamId}
            hint="Select every team this officer belongs to. At least one team is required."
            onChange={setSubteamIds}
          />
          <div class="field" data-invite-role>
            <label class="field-label" for="inv-role">
              Role
            </label>
            <select class="select" id="inv-role" value={role} disabled={!!result} aria-describedby="inv-role-hint" onChange={(e) => setRole(e.currentTarget.value)}>
              {roles.map((r) => (
                <option key={r.value} value={r.value}>
                  {r.label}
                </option>
              ))}
            </select>
            <p class="field-hint" id="inv-role-hint">
              {roles.length === 1 ? 'The role every invitation gives. It can be changed on the Officers page after the person has signed in.' : 'The role this person starts with.'}
            </p>
          </div>
        </div>
        <fieldset class="fieldset" disabled={!!result} aria-describedby="inv-method-hint">
          <legend class="field-label">How to send</legend>
          <div class="invite-delivery">
            <label class="choice">
              <input type="checkbox" checked={dm} disabled={!dmConfigured} onChange={(e) => setDm((e.target as HTMLInputElement).checked)} data-invite-dm />
              <span class="choice-title">Discord message</span>
              <span class="choice-sub">{dmConfigured === null ? 'The Discord bot’s status could not be checked.' : dmConfigured ? 'The Discord bot sends the invitation link as a direct message.' : 'Not available: no Discord bot token is saved.'}</span>
            </label>
            <label class="choice">
              <input type="checkbox" checked={link} onChange={(e) => setLink((e.target as HTMLInputElement).checked)} data-invite-copy />
              <span class="choice-title">Copy link</span>
              <span class="choice-sub">You receive the invitation link and send it yourself.</span>
            </label>
          </div>
          <p class="field-hint" id="inv-method-hint">
            {dmConfigured === null
              ? 'The Discord bot’s status could not be checked, so invitations are copy-link only for now. Reload the page to check again.'
              : dmConfigured
                ? 'Select one or both. The invitation is valid for 7 days and can be used by this Discord account only.'
                : 'Discord messages are not set up (the Discord bot token is missing), so invitations are copy-link only for now. The invitation is valid for 7 days and can be used by this Discord account only.'}
          </p>
          {fe('method')}
        </fieldset>
        {error && (
          <div class="invite-status invite-status--failed" role="alert">
            <span class="invite-status-text">{error}</span>
          </div>
        )}
        {result && (
          <>
            {result.reinvited && <p class="notice">They already had a pending invite. It now has these details and a new link; the old link stopped working.</p>}
            {result.reinvited && !schoolEmail.trim() && result.invite.schoolEmail && (
              <p class="small muted" data-invite-access-kept>
                Their school email stays {result.invite.schoolEmail}. To change it, use Edit details on the invite.
              </p>
            )}
            {inviteCodeNotice(result.invite.access) && (
              <p class="notice notice--attention" role="status" data-invite-no-code={result.invite.access?.state ?? 'sync_off'}>
                {inviteCodeNotice(result.invite.access)}
              </p>
            )}
            <DMStatus dm={result.dm} />
            {showLink && <InviteLink link={result.link} />}
            <p class="small muted">The link expires {fmtDate(result.invite.expiresAt)}. Only the Discord account {result.invite.discordId} can accept it.</p>
          </>
        )}
        <div class="invite-foot">
          {!result ? (
            <>
              <button class="btn btn--text" type="button" onClick={onClose}>
                Cancel
              </button>
              <button class="btn btn--primary" type="submit" disabled={busy} data-send-invite>
                {busy ? 'Sending…' : 'Send invitation'}
              </button>
            </>
          ) : (
            <button class="btn" type="button" onClick={onClose}>
              Done
            </button>
          )}
        </div>
      </form>
    </Drawer>
  );
}

// ─────────────────────────── edit invite details ───────────────────────────

/** Fix the name or teams of an invite before setup is finished (an invitee's correction). */
function InviteEditDialog({ invite, subteams, onClose, onSaved }: { invite: Invite | null; subteams: SubteamOption[]; onClose: () => void; onSaved: (i: Invite) => void }) {
  const [name, setName] = useState('');
  const [subteamIds, setSubteamIds] = useState<string[]>([]);
  const [schoolEmail, setSchoolEmail] = useState('');
  const [personalEmail, setPersonalEmail] = useState('');
  const [usePersonal, setUsePersonal] = useState(false);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // Once accepted, the account holds the emails: change them on the person instead.
  const emailLocked = invite?.status !== 'pending' && invite?.status !== 'expired';
  useEffect(() => {
    if (!invite) return;
    setName(invite.name);
    setSubteamIds(invite.subteams.map((t) => t.id));
    setSchoolEmail(invite.schoolEmail ?? '');
    setPersonalEmail(invite.personalEmail ?? '');
    setUsePersonal(invite.usePersonalEmail);
    setErrors({});
    setError(null);
  }, [invite?.id]);
  const save = async (e: Event) => {
    e.preventDefault();
    if (!invite) return;
    if (!name.trim()) {
      setErrors({ name: 'Enter their name' });
      document.getElementById('inv-edit-name')?.focus();
      return;
    }
    // The email can be changed, never removed. An invite from before it was required may
    // have none: then it has to be given before anything else is saved.
    if (!emailLocked && (!schoolEmail.trim() || !EMAIL_RE.test(schoolEmail.trim()))) {
      setErrors({ schoolEmail: schoolEmail.trim() ? 'That isn’t an email address' : SCHOOL_EMAIL_REQUIRED });
      document.getElementById('inv-edit-school')?.focus();
      return;
    }
    if (!emailLocked && personalEmail.trim() && !EMAIL_RE.test(personalEmail.trim())) {
      setErrors({ personalEmail: 'That isn’t an email address' });
      document.getElementById('inv-edit-personal')?.focus();
      return;
    }
    if (!emailLocked && usePersonal && !personalEmail.trim()) {
      setErrors({ personalEmail: 'Add a personal email before using it for sign-in' });
      document.getElementById('inv-edit-personal')?.focus();
      return;
    }
    setErrors({});
    setError(null);
    setBusy(true);
    try {
      // Each email is sent only when it changed, so saving a name never puts back an email
      // another director changed since this list loaded.
      const school = normalizeAccessEmail(schoolEmail);
      const personal = normalizeAccessEmail(personalEmail);
      const changes = emailLocked
        ? {}
        : {
            ...(school && school !== (invite.schoolEmail ?? null) ? { schoolEmail: school } : {}),
            ...(personal !== (invite.personalEmail ?? null) ? { personalEmail: personal } : {}),
            ...(usePersonal !== invite.usePersonalEmail ? { usePersonalEmail: usePersonal } : {}),
          };
      // Teams likewise, so a name fix never puts back a team another director removed.
      const teamsChanged = !sameTeamIds(subteamIds, invite.subteams.map((t) => t.id));
      const r = await api('inviteUpdate', { params: { id: invite.id }, body: { name: name.trim(), ...(teamsChanged ? { subteamIds } : {}), ...changes } });
      onSaved(r.invite);
    } catch (err) {
      const fe = fieldErrors(err);
      if (fe.accessEmail && !fe.schoolEmail) fe.schoolEmail = fe.accessEmail;
      if (fe.usePersonalEmail && !fe.personalEmail) fe.personalEmail = fe.usePersonalEmail;
      if (Object.keys(fe).length) setErrors(fe);
      else setError(errText(err, 'The invite could not be updated.'));
    } finally {
      setBusy(false);
    }
  };
  const d = (id: string) => ({ 'aria-invalid': errors[id] ? true : undefined, 'aria-describedby': errors[id] ? `inv-edit-${id}-error` : undefined });
  const fe = (id: string) =>
    errors[id] ? (
      <p class="field-error" id={`inv-edit-${id}-error`}>
        {errors[id]}
      </p>
    ) : null;
  return (
    <Drawer open={!!invite} onClose={onClose} id="invite-edit" kind="dialog" title="Edit invite details">
      <form class="stack" onSubmit={save} noValidate data-invite-edit-form>
        <p class="small muted">
          {invite?.status === 'accepted'
            ? 'They’re setting up now. Their Confirm step updates as soon as you save; the link and Discord ID stay the same.'
            : 'The invite link and Discord ID stay the same.'}
        </p>
        <div class="grid-fields">
          <div class="field">
            <label class="field-label" for="inv-edit-name">
              Name
            </label>
            <input class="input" id="inv-edit-name" value={name} maxLength={100} autocomplete="off" onInput={(e) => setName((e.target as HTMLInputElement).value)} {...d('name')} />
            {fe('name')}
          </div>
        </div>
        <TeamPicker id="inv-edit-team" teams={subteams} value={subteamIds} error={errors.subteamIds ?? errors.subteamId} onChange={setSubteamIds} />
        <div class="field">
          <label class="field-label" for="inv-edit-school">
            {SCHOOL_EMAIL_LABEL} {!emailLocked && <span class="muted">(required)</span>}
          </label>
          <input
            class="input"
            id="inv-edit-school"
            type="email"
            required={!emailLocked}
            aria-required={emailLocked ? undefined : 'true'}
            autocomplete="off"
            value={schoolEmail}
            disabled={emailLocked}
            onInput={(e) => setSchoolEmail((e.target as HTMLInputElement).value)}
            aria-invalid={errors.schoolEmail ? true : undefined}
            aria-describedby={`inv-edit-school-hint${errors.schoolEmail ? ' inv-edit-schoolEmail-error' : ''}`}
            data-invite-edit-school-email
          />
          <p class="field-hint" id="inv-edit-school-hint">
            {emailLocked ? 'They’ve accepted, so their emails are on their account now. Change them from their page in the directory.' : 'It can be changed, not removed.'}
          </p>
          {fe('schoolEmail')}
        </div>
        <div class="field">
          <label class="field-label" for="inv-edit-personal">
            {PERSONAL_EMAIL_LABEL} {!emailLocked && <span class="muted">(optional)</span>}
          </label>
          <input
            class="input"
            id="inv-edit-personal"
            type="email"
            autocomplete="off"
            value={personalEmail}
            disabled={emailLocked}
            onInput={(e) => setPersonalEmail((e.target as HTMLInputElement).value)}
            {...d('personalEmail')}
            data-invite-edit-personal-email
          />
          {fe('personalEmail')}
        </div>
        <fieldset class="fieldset" disabled={emailLocked}>
          <legend>Sign-in</legend>
          <label class="choice">
            <input type="checkbox" checked={usePersonal} onChange={(e) => setUsePersonal((e.target as HTMLInputElement).checked)} aria-describedby="inv-edit-use-personal-hint" data-invite-edit-use-personal />
            <span class="choice-title">{USE_PERSONAL_LABEL}</span>
          </label>
          <p class="field-hint" id="inv-edit-use-personal-hint">
            {USE_PERSONAL_HELP}
          </p>
        </fieldset>
        {error && (
          <p class="notice notice--negative" role="alert">
            {error}
          </p>
        )}
        <div class="action-row">
          <button class="btn btn--primary" type="submit" disabled={busy} data-invite-edit-save>
            {busy ? 'Saving…' : 'Save details'}
          </button>
          <button class="btn btn--text" type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Drawer>
  );
}

// ─────────────────────────── invites list ───────────────────────────

export function inviteStatus(i: Invite) {
  if (i.status === 'expired') return <span class="badge badge--neutral">Expired</span>;
  if (i.status === 'accepted') return <span class="badge badge--attention">Accepted · setting up</span>;
  if (i.status === 'onboarded') return <span class="badge badge--positive">Accepted</span>;
  if (i.dmError && i.method === 'dm') return <span class="badge badge--negative">DM failed</span>;
  return <span class="badge badge--attention">Awaiting sign-in</span>;
}

function delivery(i: Invite) {
  if (i.dmSentAt) return <span class="badge badge--positive">DM sent ✓ {fmtDateTime(i.dmSentAt)}</span>;
  if (i.dmError)
    return (
      <>
        <span class="badge badge--negative">DM failed</span>
        <span class="cell-sub">{i.dmError}</span>
      </>
    );
  return <>Link</>;
}

function InvitesSection({
  invites,
  dmConfigured,
  onChanged,
  onResend,
  confirm,
  subteams,
}: {
  invites: Invite[];
  dmConfigured: boolean;
  onChanged: () => void;
  onResend: (i: Invite) => void;
  confirm: (c: Confirm) => void;
  subteams: SubteamOption[];
}) {
  const [note, setNote] = useState<string | null>(null);
  const [editing, setEditing] = useState<Invite | null>(null);
  const pendingInvites = useRef(new Set<string>());
  const [pendingIds, setPendingIds] = useState<Set<string>>(new Set());
  const [freshLink, setFreshLink] = useState<{ id: string; link: string } | null>(null);
  const recent = invites.filter((i) => i.status !== 'onboarded' || Date.now() - Date.parse(i.onboardedAt ?? i.createdAt) < 14 * 864e5);
  const counts = { pending: 0, expired: 0, accepted: 0 };
  for (const i of recent) counts[i.status === 'pending' ? 'pending' : i.status === 'expired' ? 'expired' : 'accepted']++;

  const reissue = async (i: Invite, method: 'dm' | 'link') => {
    if (pendingInvites.current.has(i.id)) return;
    pendingInvites.current.add(i.id);
    setPendingIds(new Set(pendingInvites.current));
    setNote(null);
    try {
      // An invite from before the school email was required has none, and cannot be resent without it.
      if (!i.schoolEmail) {
        setNote(`${i.name}’s invite has no school email. Add one with Edit details, then resend.`);
        return;
      }
      // No teams: a reissue only rotates the link and keeps the teams the invite has now.
      const r = await api('inviteCreate', { body: { name: i.name, discordId: i.discordId, method } });
      if (method === 'link') {
        setFreshLink({ id: i.id, link: r.link });
        const ok = await copy(r.link);
        setNote(ok ? `New link for ${i.name} copied ✓. Earlier links for this invite stopped working.` : `New link for ${i.name} is below. Earlier links stopped working.`);
      } else setNote(r.dm.status === 'sent' ? `DM sent ✓ to ${i.name}, ${fmtDateTime(r.dm.sentAt)}.` : `${r.dm.message ?? 'The DM failed.'}`);
      onChanged();
    } catch (e) {
      setNote(errText(e, 'That didn’t work.'));
    } finally {
      pendingInvites.current.delete(i.id);
      setPendingIds(new Set(pendingInvites.current));
    }
  };

  return (
    <section class="stack" data-invites>
      <div class="section-head">
        <h2>Invites</h2>
        <span class="small muted">
          {counts.pending} pending · {counts.expired} expired · {counts.accepted} accepted
        </span>
      </div>
      {note && (
        <p class="notice" role="status" data-invite-note>
          {note}
        </p>
      )}
      {freshLink && <InviteLink link={freshLink.link} />}
      {recent.length === 0 ? (
        <p class="muted small">No invites yet.</p>
      ) : (
        <div class="table-wrap">
          <table class="dt">
            <caption class="visually-hidden">Officer invites</caption>
            <thead>
              <tr>
                <th scope="col">Invitee</th>
                <th scope="col">Sent</th>
                <th scope="col">Delivery</th>
                <th scope="col">Status</th>
                <th scope="col">Actions</th>
              </tr>
            </thead>
            <tbody>
              {recent.map((i) => (
                <tr key={i.id} data-invite={i.discordId}>
                  <td data-label="Invitee" class="dt-primary">
                    <span class="people-cell">
                      <span class="cell-title">{i.name}</span>
                      <span class="cell-sub">
                        {teamNames(i.subteams, '—')} · <span class="mono">{i.discordId}</span>
                      </span>
                      {i.schoolEmail && (
                        <span class="cell-sub" data-invite-school-email>
                          {SCHOOL_EMAIL_LABEL}: {i.schoolEmail}
                        </span>
                      )}
                      {i.personalEmail && (
                        <span class="cell-sub" data-invite-personal-email>
                          {PERSONAL_EMAIL_LABEL}: {i.personalEmail}
                        </span>
                      )}
                      {i.accessEmail && (
                        <span class="cell-sub" data-invite-sign-in-uses={i.usePersonalEmail ? 'personal' : 'school'}>
                          {signInUsesText(i.usePersonalEmail ? 'personal' : 'school')}
                        </span>
                      )}
                      {i.access && i.access.state !== 'sync_off' && (
                        <span class="cell-sub" data-invite-access-state={i.access.state}>
                          <AccessChip access={i.access} />
                          {i.access.state === 'has_access' || i.access.state === 'adding' ? <span class="muted small"> Granted by this invite, before anyone has signed in</span> : null}
                        </span>
                      )}
                    </span>
                  </td>
                  <td data-label="Sent">
                    <span class="people-cell">
                      {fmtDateTime(i.createdAt)}
                      <span class="cell-sub">
                        {i.acceptedAt
                          ? `Accepted ${fmtShort(i.acceptedAt)}`
                          : i.expiresAt
                            ? `${i.status === 'expired' ? 'Expired' : 'Expires'} ${fmtShort(i.expiresAt)}`
                            : ''}
                      </span>
                    </span>
                  </td>
                  <td data-label="Delivery">
                    <span class="people-cell">{delivery(i)}</span>
                  </td>
                  <td data-label="Status">
                    <span class="people-cell">{inviteStatus(i)}</span>
                  </td>
                  <td data-label="Actions">
                    <span class="people-cell">
                      {i.status === 'accepted' ? (
                        <span class="action-row">
                          <button class="btn btn--small" disabled={pendingIds.has(i.id)} onClick={() => setEditing(i)} data-invite-edit>
                            Edit details
                          </button>
                        </span>
                      ) : i.status === 'pending' || i.status === 'expired' ? (
                        <span class="action-row">
                          <button class="btn btn--small" disabled={pendingIds.has(i.id)} onClick={() => setEditing(i)} data-invite-edit>
                            Edit details
                          </button>
                          {i.status === 'expired' && (
                            <button class="btn btn--small" disabled={pendingIds.has(i.id)} onClick={() => onResend(i)}>
                              Resend
                            </button>
                          )}
                          {i.status === 'pending' && dmConfigured && (
                            <button class="btn btn--small" disabled={pendingIds.has(i.id)} onClick={() => reissue(i, 'dm')}>
                              {i.dmError ? 'Retry DM' : 'Resend DM'}
                            </button>
                          )}
                          {i.status === 'pending' && (
                            <button class="btn btn--small" disabled={pendingIds.has(i.id)} title="Creates a fresh link; earlier links stop working" onClick={() => reissue(i, 'link')}>
                              Copy link
                            </button>
                          )}
                          <button
                            class="btn btn--small"
                            disabled={pendingIds.has(i.id)}
                            onClick={() =>
                              confirm({
                                title: i.status === 'expired' ? 'Remove invite' : 'Revoke invite',
                                body: `${i.name}'s invite link will stop working, and their Discord account won't be able to sign up.`,
                                go: i.status === 'expired' ? 'Remove' : 'Revoke',
                                danger: true,
                                run: async () => {
                                  await api('inviteRevoke', { params: { id: i.id } });
                                  onChanged();
                                },
                              })
                            }
                          >
                            {i.status === 'expired' ? 'Remove' : 'Revoke'}
                          </button>
                        </span>
                      ) : (
                        '—'
                      )}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p class="small muted">Invites expire after 7 days. Only the matching Discord account can accept, then completes onboarding after sign-in.</p>
      <InviteEditDialog
        invite={editing}
        subteams={subteams}
        onClose={() => setEditing(null)}
        onSaved={(i) => {
          setEditing(null);
          setNote(`Saved ${i.name}’s details${i.status === 'accepted' ? '. Their setup shows the change now.' : '.'}`);
          onChanged();
        }}
      />
    </section>
  );
}

// ─────────────────────────── profile drawer ───────────────────────────

function OfficerDrawer({
  officer,
  me,
  subteams,
  canManage,
  canChangeRoles,
  onClose,
  onChanged,
  confirm,
  onEditMine,
  syncOn,
  syncPhase,
}: {
  officer: Officer | null;
  me: CurrentUser;
  subteams: SubteamOption[];
  canManage: boolean;
  canChangeRoles: boolean;
  onClose: () => void;
  onChanged: () => void;
  confirm: (c: Confirm) => void;
  onEditMine: () => void;
  syncOn: boolean;
  syncPhase: 'off' | 'paused' | 'not_started' | 'held' | 'running';
}) {
  const [role, setRole] = useState('');
  const [team, setTeam] = useState<string[]>([]);
  const [title, setTitle] = useState('');
  const [term, setTerm] = useState('');
  const [schoolEmail, setSchoolEmail] = useState('');
  const [personalEmail, setPersonalEmail] = useState('');
  const [usePersonal, setUsePersonal] = useState(false);
  const [accessNote, setAccessNote] = useState<{ ok: boolean; text: string } | null>(null);
  const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [activity, setActivity] = useState<OfficerActivityResponse | null>(null);
  const [activityError, setActivityError] = useState<unknown>(null);
  const [copied, copyText] = useCopied();
  useEffect(() => {
    setRole(officer?.role ?? '');
    setTeam(officer?.subteams.map((t) => t.id) ?? []);
    setTitle(officer?.title ?? '');
    setTerm(officer?.startTerm ?? '');
    setSchoolEmail(officer?.schoolEmail ?? '');
    setPersonalEmail(officer?.personalEmail ?? '');
    setUsePersonal(officer?.signInUses === 'personal');
  }, [officer?.id, officer?.role, officer?.subteams.map((t) => t.id).join(','), officer?.title, officer?.startTerm, officer?.schoolEmail, officer?.personalEmail, officer?.signInUses]);
  // "Saved ✓" survives the list refresh that the save triggers; a different person clears it.
  useEffect(() => {
    setNote(null);
    setAccessNote(null);
  }, [officer?.id]);
  useEffect(() => {
    setActivity(null);
    setActivityError(null);
    if (!officer) return;
    const ctrl = new AbortController();
    api('officerActivity', { params: { id: officer.id }, signal: ctrl.signal }).then(
      (r) => !ctrl.signal.aborted && setActivity(r),
      (e) => !ctrl.signal.aborted && setActivityError(e),
    );
    return () => ctrl.abort();
  }, [officer?.id]);

  const o = officer;
  const self = o?.id === me.id;
  const ownerLocked = !!o?.isOwner && !me.isOwner;
  const canEditTeam = canManage && !!o && (o.role !== 'leadership' || canChangeRoles);
  // Directors deactivate officers; only leadership deactivates directors or leadership.
  const canDeactivate = !!o && (canChangeRoles || (canManage && o.role === 'officer'));
  const canEditAccess = canManage && !!o && canSetAccessEmail(me, o);
  const hasManage = !!o && ((canEditTeam && o.profileComplete) || (canDeactivate && !self) || (me.isOwner && !self && o.active) || canEditAccess);

  const nextSchool = normalizeAccessEmail(schoolEmail);
  const nextPersonal = normalizeAccessEmail(personalEmail);
  const emailsChanged =
    !!o && (nextSchool !== (o.schoolEmail ?? null) || nextPersonal !== (o.personalEmail ?? null) || usePersonal !== (o.signInUses === 'personal'));
  const saveAccess = async () => {
    if (!o) return;
    if ((nextSchool && !EMAIL_RE.test(nextSchool)) || (nextPersonal && !EMAIL_RE.test(nextPersonal))) {
      setAccessNote({ ok: false, text: 'That isn’t an email address.' });
      return;
    }
    // An active person always has a school email: it is where their one-time code goes.
    if (!nextSchool && o.active && o.schoolEmail) {
      setAccessNote({ ok: false, text: 'A school email can be changed but not removed: it is where their one-time code goes.' });
      return;
    }
    if (usePersonal && !nextPersonal) {
      setAccessNote({ ok: false, text: 'Add a personal email before using it for sign-in.' });
      return;
    }
    setBusy(true);
    setAccessNote(null);
    try {
      // Only what changed is sent, so a save never puts back what another admin changed.
      const body = {
        ...(nextSchool !== (o.schoolEmail ?? null) ? { schoolEmail: nextSchool } : {}),
        ...(nextPersonal !== (o.personalEmail ?? null) ? { personalEmail: nextPersonal } : {}),
        ...(usePersonal !== (o.signInUses === 'personal') ? { usePersonalEmail: usePersonal } : {}),
      };
      await api('adminUserUpdate', { params: { id: o.id }, body });
      setAccessNote({
        ok: true,
        text: syncOn
          ? syncPhase === 'paused'
            ? 'Saved ✓ The Cloudflare access sync is paused: Cloudflare changes when an owner resumes it.'
            : syncPhase === 'not_started'
              ? 'Saved ✓ Cloudflare changes once an owner starts the Cloudflare access sync.'
              : syncPhase === 'held'
                ? 'Saved ✓ Cloudflare changes are held for an owner to review; the chip shows where this one stands.'
                : 'Saved ✓ Cloudflare changes when the sync next runs, usually within seconds; the chip shows where it stands.'
          : 'Saved ✓ Nothing changed in Cloudflare.',
      });
      onChanged();
    } catch (e) {
      setAccessNote({ ok: false, text: errText(e, 'Could not save.') });
    } finally {
      setBusy(false);
    }
  };

  // A school email on record that the person typed themself becomes their sign-in address
  // only when an admin confirms it (or a verified Cloudflare sign-in proves it).
  const confirmAccess = async () => {
    if (!o?.schoolEmail) return;
    setBusy(true);
    setAccessNote(null);
    try {
      await api('adminUserUpdate', { params: { id: o.id }, body: { schoolEmail: o.schoolEmail } });
      setAccessNote({ ok: true, text: 'Confirmed ✓' });
      onChanged();
    } catch (e) {
      setAccessNote({ ok: false, text: errText(e, 'Could not confirm.') });
    } finally {
      setBusy(false);
    }
  };

  const restoreAccess = () => {
    if (!o?.accessEmail) return;
    const email = o.accessEmail;
    confirm({
      title: 'Restore Cloudflare access?',
      body: `Someone removed ${email} from the dashboard’s Cloudflare Access group by hand, on purpose. Check with them first. Restoring puts it back on the next pass, and owners get an alert.`,
      go: 'Restore access',
      run: () => doRestore(email),
    });
  };
  const doRestore = async (email: string) => {
    setBusy(true);
    setAccessNote(null);
    try {
      await api('accessSyncRestore', { body: { accessEmail: email } });
      setAccessNote({ ok: true, text: 'Restoring ✓ The dashboard puts the email back in its Cloudflare group in a few seconds.' });
      onChanged();
    } catch (e) {
      setAccessNote({ ok: false, text: errText(e, 'Could not restore access.') });
    } finally {
      setBusy(false);
    }
  };

  const teamsChanged = !!o && !sameTeamIds(team, o.subteams.map((t) => t.id));
  const saveTeam = async () => {
    if (!o) return;
    setBusy(true);
    setNote(null);
    try {
      await api('officerUpdate', { params: { id: o.id }, body: { ...(teamsChanged ? { subteamIds: team } : {}), title: title.trim() || null, ...(term.trim() !== (o.startTerm ?? '') ? { startTerm: term.trim() || null } : {}) } });
      setNote({ ok: true, text: 'Saved ✓' });
      onChanged();
    } catch (e) {
      setNote({ ok: false, text: errText(e, 'Could not save.') });
    } finally {
      setBusy(false);
    }
  };

  if (!o) return <PersonDrawer open={false} onClose={onClose} personKey="" name="" tabs={[]} />;
  const email = o.schoolEmail || o.personalEmail;
  const [statusText, statusHue] = statusOf(o);
  const linkedin = safeUrl(o.linkedin);
  const num = (n: number | undefined) => (activity ? n : activityError ? '—' : '…');
  type Tab = 'overview' | 'activity' | 'manage';
  const tabs: PersonTab<Tab>[] = [
    {
      key: 'overview',
      label: 'Overview',
      render: () => (
        <div class="stack" data-officer-profile={o.id}>
          {!o.profileComplete && <p class="notice">{o.onboarding === 'pending' ? `${o.name} is still going through setup.` : `${o.name} hasn’t filled in their profile yet.`}</p>}
          <PersonSection title="Contact">
            <PersonFacts
              facts={[
                ['School email', o.schoolEmail && <a href={`mailto:${o.schoolEmail}`}>{o.schoolEmail}</a>],
                ['Personal email', o.personalEmail && <a href={`mailto:${o.personalEmail}`}>{o.personalEmail}</a>],
                ['Phone', o.phone !== undefined ? <span data-phone>{o.phone}</span> : <span class="muted">Visible to directors and leadership</span>],
                ['Discord', <span class="mono">{o.discordId}</span>],
                ['LinkedIn', linkedin && (
                  <a href={linkedin} target="_blank" rel="noopener noreferrer">
                    {linkedin.replace(/^https:\/\/(www\.)?/, '')}
                  </a>
                )],
                ['Birthday', o.birthday ? birthday(o.birthday) : null],
              ]}
            />
          </PersonSection>
          <PersonSection title="Role and team">
            <PersonFacts
              facts={[
                ['Teams', teamNames(o.subteams)],
                ['Title', o.title],
                ['Officer since', o.startTerm],
                ['Preferred name', o.preferredName],
                ['Graduation', o.gradDate],
                ...(o.lastLoginAt !== undefined ? [['Last sign-in', o.lastLoginAt ? fmtDateTime(o.lastLoginAt) : 'Never'] as [string, string]] : []),
              ]}
            />
          </PersonSection>
          <PersonSection title="Recent activity">
            {activity ? <ActivityList items={activity.items.slice(0, 3)} /> : activityError ? <ErrorState error={activityError} /> : <Loading rows={2} label="Loading activity" />}
          </PersonSection>
        </div>
      ),
    },
    {
      key: 'activity',
      label: 'Activity',
      render: () => (activity ? <ActivityList items={activity.items} /> : activityError ? <ErrorState error={activityError} /> : <Loading rows={4} label="Loading activity" />),
    },
    ...(hasManage
      ? [
          {
            key: 'manage' as const,
            label: 'Manage',
            render: () => (
              <div class="stack" data-officer-manage>
          {canEditTeam && o.profileComplete && (
            <section class="stack" data-officer-edit>
              <h3>Teams, title and start term</h3>
              <div class="grid-fields">
                <TeamPicker id="pd-team" teams={subteams} value={team} onChange={setTeam} error={team.length ? undefined : 'Choose at least one team'} />
                <div class="field">
                  <label class="field-label" for="pd-title">
                    Title
                  </label>
                  <input class="input" id="pd-title" value={title} maxLength={100} onInput={(e) => setTitle((e.target as HTMLInputElement).value)} />
                </div>
                <div class="field">
                  <label class="field-label" for="pd-term">
                    Start term
                  </label>
                  <input class="input" id="pd-term" value={term} maxLength={40} placeholder="Fall 2026" onInput={(e) => setTerm((e.target as HTMLInputElement).value)} />
                  <p class="field-hint">Set automatically at first sign-in. Only directors and leadership can change it.</p>
                </div>
              </div>
              <div class="action-row">
                <button class="btn" onClick={saveTeam} disabled={busy || team.length === 0 || (!teamsChanged && title.trim() === (o.title ?? '') && term.trim() === (o.startTerm ?? ''))}>
                  Save changes
                </button>
              </div>
            </section>
          )}

          {canEditAccess && (
            <section class="stack" data-access-email>
              <h3>Sign-in</h3>
              <p class="small" data-drawer-sign-in-uses={o.signInUses ?? ''}>
                {signInUsesText(o.signInUses)}
                {o.accessEmail ? <> (<span class="mono">{o.accessEmail}</span>)</> : null}.
              </p>
              {o.access && o.access.state !== 'sync_off' && (
                <div class="stack" data-access-drawer-state={o.access.state}>
                  <p class="small">
                    Cloudflare access: <AccessChip access={o.access} />
                  </p>
                  {o.access.detail && <p class="small muted">{o.access.detail}</p>}
                  {o.access.state === 'removed_by_hand' && (
                    <div class="action-row">
                      <button class="btn" onClick={restoreAccess} disabled={busy} data-access-restore>
                        Restore access
                      </button>
                    </div>
                  )}
                </div>
              )}
              <div class="field">
                <label class="field-label" for="pd-school">
                  {SCHOOL_EMAIL_LABEL}
                </label>
                <input
                  class="input"
                  id="pd-school"
                  type="email"
                  autocomplete="off"
                  value={schoolEmail}
                  maxLength={254}
                  aria-describedby="pd-access-hint"
                  onInput={(e) => setSchoolEmail((e.target as HTMLInputElement).value)}
                  data-drawer-school-email
                />
              </div>
              <div class="field">
                <label class="field-label" for="pd-personal">
                  {PERSONAL_EMAIL_LABEL}
                </label>
                <input
                  class="input"
                  id="pd-personal"
                  type="email"
                  autocomplete="off"
                  value={personalEmail}
                  maxLength={254}
                  onInput={(e) => setPersonalEmail((e.target as HTMLInputElement).value)}
                  data-drawer-personal-email
                />
              </div>
              <div class="field">
                <label class="choice">
                  <input
                    type="checkbox"
                    checked={usePersonal}
                    disabled={self && !me.isOwner}
                    aria-describedby="pd-use-personal-hint"
                    onChange={(e) => setUsePersonal((e.target as HTMLInputElement).checked)}
                    data-use-personal-email
                  />
                  <span class="choice-title">{USE_PERSONAL_LABEL}</span>
                </label>
                <p class="field-hint" id="pd-use-personal-hint">
                  {self && !me.isOwner ? 'You can’t change your own sign-in email. Ask another admin.' : USE_PERSONAL_HELP}
                </p>
              </div>
              <p class="field-hint" id="pd-access-hint">
                {accessEmailHint(syncOn)}
              </p>
              <div class="action-row">
                <button class="btn" onClick={saveAccess} disabled={busy || !emailsChanged} data-access-email-save>
                  Save sign-in
                </button>
                {!o.accessEmail && !!o.schoolEmail && !emailsChanged && !(self && !me.isOwner) && (
                  <button class="btn" onClick={confirmAccess} disabled={busy} data-access-email-confirm>
                    Confirm {o.schoolEmail} for sign-in
                  </button>
                )}
              </div>
              {accessNote && (
                <p class={`notice${accessNote.ok ? ' notice--positive' : ' notice--negative'}`} role={accessNote.ok ? 'status' : 'alert'}>
                  {accessNote.text}
                </p>
              )}
            </section>
          )}

          {canDeactivate && !self && (
            <section class="stack" data-access>
              <h3>Workspace access</h3>
              {ownerLocked ? (
                <p class="notice">Only an owner can change an owner’s role or deactivate them.</p>
              ) : (
                <>
                  {canChangeRoles && (
                  <div class="field">
                    <label class="field-label" for="pd-role">
                      Role
                    </label>
                    <select class="select" id="pd-role" value={role} aria-describedby="pd-role-hint" onChange={(e) => setRole((e.target as HTMLSelectElement).value)}>
                      <option value="officer">Officer</option>
                      <option value="director">Director</option>
                      <option value="leadership">Leadership</option>
                    </select>
                    <p class="field-hint" id="pd-role-hint">
                      Choose a different role to review the change.
                    </p>
                  </div>
                  )}
                  <div class="action-row">
                    {canChangeRoles && (
                    <button
                      class="btn"
                      disabled={role === o.role}
                      onClick={() =>
                        confirm({
                          title: 'Change role',
                          body: `${o.name}: ${cap(o.role)} → ${cap(role)}. They stay signed in; their open pages switch to the new access on their next action.`,
                          go: 'Change role',
                          run: async () => {
                            await api('adminUserUpdate', { params: { id: o.id }, body: { role: role as Officer['role'] } });
                            onChanged();
                          },
                        })
                      }
                    >
                      Review role change
                    </button>
                    )}
                    <button
                      class={`btn${o.active ? ' btn--danger' : ''}`}
                      onClick={() =>
                        confirm({
                          title: o.active ? 'Deactivate officer' : 'Reactivate officer',
                          body: o.active
                            ? `${o.name} is signed out and can't sign in until reactivated. Their profile and history stay.`
                            : `${o.name} can sign in again with their Discord account.`,
                          go: o.active ? 'Deactivate' : 'Reactivate',
                          danger: o.active,
                          run: async () => {
                            await api('adminUserUpdate', { params: { id: o.id }, body: { active: !o.active } });
                            onChanged();
                          },
                        })
                      }
                    >
                      {o.active ? 'Deactivate officer' : 'Reactivate officer'}
                    </button>
                  </div>
                </>
              )}
            </section>
          )}

          {me.isOwner && !self && o.active && (
            <section class="stack" data-owner-controls>
              <h3>Owner controls</h3>
              <p class="small muted">Ownership is separate from roles. Owners can add co-owners and transfer ownership. At least one owner must remain.</p>
              <div class="action-row">
                {!o.isOwner ? (
                  <>
                    <button
                      class="btn"
                      onClick={() =>
                        confirm({
                          title: 'Make co-owner',
                          body: `${o.name} becomes an owner${o.role === 'leadership' ? '' : ' and is promoted to leadership'}.`,
                          go: 'Make co-owner',
                          run: async () => {
                            await api('ownerAdd', { params: { userId: o.id } });
                            onChanged();
                          },
                        })
                      }
                    >
                      Make co-owner
                    </button>
                    <button
                      class="btn"
                      onClick={() =>
                        confirm({
                          title: 'Transfer ownership',
                          body: `${o.name} becomes an owner and you stop being one. You keep leadership.`,
                          go: 'Transfer ownership',
                          danger: true,
                          run: async () => {
                            await api('ownerTransfer', { body: { toUserId: o.id } });
                            location.reload();
                          },
                        })
                      }
                    >
                      Transfer ownership
                    </button>
                  </>
                ) : (
                  <button
                    class="btn btn--danger"
                    onClick={() =>
                      confirm({
                        title: 'Remove owner status',
                        body: `${o.name} stays leadership but is no longer an owner.`,
                        go: 'Remove owner status',
                        danger: true,
                        run: async () => {
                          await api('ownerRemove', { params: { userId: o.id } });
                          onChanged();
                        },
                      })
                    }
                  >
                    Remove owner status
                  </button>
                )}
              </div>
            </section>
          )}
                {note && (
                  <p class={`notice${note.ok ? ' notice--positive' : ' notice--negative'}`} role="status">
                    {note.text}
                  </p>
                )}
              </div>
            ),
          },
        ]
      : []),
  ];

  return (
    <PersonDrawer
      open
      onClose={onClose}
      id="profile"
      personKey={o.id}
      name={o.name}
      avatarUrl={o.avatarUrl}
      eyebrow={o.active ? 'Officer' : 'Ex-officer'}
      subtitle={[o.title, teamNames(o.subteams), o.pronouns].filter(Boolean).join(' · ') || 'No profile yet'}
      chips={
        <>
          <RoleChip o={o} />
          <PeopleChip hue={statusHue}>{statusText}</PeopleChip>
        </>
      }
      actions={[
        ...(email ? [{ label: 'Email', icon: 'mail' as const, href: `mailto:${email}`, primary: true }] : []),
        { label: copied === 'discord' ? 'Copied ✓' : 'Copy Discord ID', icon: 'message' as const, onClick: () => copyText('discord', o.discordId), data: 'copy-discord' },
        ...(linkedin ? [{ label: 'LinkedIn', icon: 'link' as const, href: linkedin, external: true }] : []),
        ...(self ? [{ label: 'Edit my profile', icon: 'pen' as const, onClick: onEditMine, data: 'edit-own' }] : []),
      ]}
      stats={[
        { label: 'Events hosted', value: num(activity?.stats.eventsHosted) },
        { label: 'Open design requests', value: num(activity?.stats.openDesign) },
        { label: 'Open purchases', value: num(activity?.stats.openPurchases) },
      ]}
      tabs={tabs}
    />
  );
}

/** A Club Support Contact opened from Board Members: read-only here, edited on Contacts. */
function SupportDrawer({ contact, onClose }: { contact: Contact | null; onClose: () => void }) {
  if (!contact) return <PersonDrawer open={false} onClose={onClose} personKey="" name="" tabs={[]} />;
  const c = contact;
  const linkedin = safeUrl(c.linkedin);
  return (
    <PersonDrawer
      open
      onClose={onClose}
      personKey={c.id}
      name={c.name}
      eyebrow="Club support contact"
      subtitle={[c.role, c.org].filter(Boolean).join(' · ') || undefined}
      chips={<PeopleChip hue="teal">{c.type === 'both' ? 'Speaker & mentor' : c.type === 'mentor' ? 'Mentor' : 'Speaker'}</PeopleChip>}
      actions={[
        ...(c.email ? [{ label: 'Email', icon: 'mail' as const, href: `mailto:${c.email}`, primary: true }] : []),
        ...(linkedin ? [{ label: 'LinkedIn', icon: 'link' as const, href: linkedin, external: true }] : []),
        { label: 'Manage in Contacts', icon: 'arrow-right' as const, href: `/contacts?person=${encodeURIComponent(c.id)}`, data: 'manage-contact' },
      ]}
      tabs={[
        {
          key: 'overview',
          label: 'Overview',
          render: () => (
            <PersonSection title="Contact">
              <PersonFacts
                facts={[
                  ['Email', c.email && <a href={`mailto:${c.email}`}>{c.email}</a>],
                  ['LinkedIn', linkedin && <a href={linkedin} target="_blank" rel="noopener noreferrer">{linkedin.replace(/^https:\/\/(www\.)?/, '')}</a>],
                  ['Organization', c.org],
                  ['Role', c.role],
                  ['Topics', c.topics.join(' · ')],
                ]}
              />
            </PersonSection>
          ),
        },
      ]}
    />
  );
}

function MyProfileDrawer({ open, onClose, onSaved, canPickDesign }: { open: boolean; onClose: () => void; onSaved: () => void; canPickDesign: boolean }) {
  const [data, setData] = useState<ProfileResponse | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!open) return;
    const ctrl = new AbortController();
    setData(null);
    setError(null);
    api('profileGet', { signal: ctrl.signal }).then((data) => !ctrl.signal.aborted && setData(data), (error) => !ctrl.signal.aborted && setError(error));
    return () => ctrl.abort();
  }, [open, attempt]);
  return (
    <Drawer open={open} onClose={onClose} id="own-profile" title="My profile" size="lg">
      <div class="stack">
        {error ? <ErrorState error={error} onRetry={() => setAttempt((n) => n + 1)} /> : !data ? <Loading rows={4} label="Loading your profile" /> : <ProfileForm data={data} onSaved={(r) => (setData(r), onSaved())} canPickDesign={canPickDesign} />}
        <section class="stack" id="calendar">
          <h3>Calendar</h3>
          <CalendarPanel next="/officers?profile=me" removable />
        </section>
      </div>
    </Drawer>
  );
}

// ─────────────────────────── page ───────────────────────────

export default function OfficersView({ me, section = 'directory' }: { me: CurrentUser; section?: 'directory' | 'invites' }) {
  const list = useApi('officersList');
  const isDirector = me.role !== 'officer';
  const invitesState = useApi('invitesList', {}, null, isDirector);
  const syncState = useApi('accessSyncStatus', {}, null, isDirector);
  const sync = syncState.status === 'ready' ? syncState.data : null;
  const syncOn = !!sync?.configured;
  const syncPhase = !sync?.configured ? 'off' : sync.paused ? 'paused' : !sync.started ? 'not_started' : sync.held ? 'held' : 'running';
  const invites = invitesState.status === 'ready' ? invitesState.data : null;
  const loadInvites = invitesState.reload;
  const [q, setQ] = useState('');
  const [team, setTeam] = useState('');
  const [sort, setSort] = useState<Sort<OfficerSort> | null>(null);
  const person = usePersonParam();
  const [inviteOpen, setInviteOpen] = useState(false);
  const [prefill, setPrefill] = useState<{ name: string; discordId: string; subteamIds: string[]; schoolEmail: string | null; personalEmail: string | null } | null>(null);
  const [mine, setMine] = useState(() => typeof location !== 'undefined' && new URLSearchParams(location.search).get('profile') === 'me');
  const [confirm, setConfirm] = useState<Confirm | null>(null);

  const supportList = useApi('contactsList', { query: { clubSupport: 'true' } });
  const officers = list.status === 'ready' ? list.data.officers : [];
  const needle = q.trim().toLowerCase();
  const filtered = useMemo(
    () =>
      officers.filter((o) => {
        if (needle && ![o.name, o.preferredName ?? '', o.title ?? '', o.schoolEmail ?? '', o.personalEmail ?? ''].some((v) => v.toLowerCase().includes(needle))) return false;
        if (team && !o.subteams.some((t) => t.id === team)) return false;
        return true;
      }),
    [officers, needle, team],
  );
  const supportAll = supportList.status === 'ready' ? supportList.data.items : [];
  const support = sortBy(
    supportAll.filter((c) => !needle || [c.name, c.org, c.role, c.email].some((v) => v.toLowerCase().includes(needle))),
    sort?.key === 'name' ? sort : null,
    (c) => c.name,
  );

  if (list.status === 'loading') return <Loading rows={8} label="Loading officers" />;
  if (list.status === 'error') return <ErrorState error={list.error} onRetry={list.reload} />;
  const { subteams, canManage, canChangeRoles, signInAttention = [] } = list.data;
  const activeRows = sortOfficers(filtered.filter((o) => o.active), sort);
  const ex = sortOfficers(filtered.filter((o) => !o.active), sort);
  const active = officers.filter((o) => o.active).length;
  const supportLoaded = supportList.status === 'ready';
  const current = officers.find((o) => o.id === person.personId) ?? null;
  const currentSupport = current ? null : (supportAll.find((c) => c.id === person.personId) ?? null);
  const filtering = !!(q || team);
  const refresh = () => {
    list.reload();
    loadInvites();
    if (isDirector) syncState.reload();
  };
  const openMine = () => setMine(true);

  return (
    <div class="stack" data-officers>
      <div class="toolbar">
        <span class="small muted" data-officer-count>
          {active} active{isDirector && officers.length > active ? ` · ${officers.length - active} ex-officers` : ''} · {subteams.length} {subteams.length === 1 ? 'team' : 'teams'}
        </span>
        <div class="toolbar-actions">
          <button class="btn" onClick={openMine} data-open-own>
            My profile
          </button>
          {canManage && (
            <button
              class="btn btn--primary"
              data-open-invite
              onClick={() => {
                setPrefill(null);
                setInviteOpen(true);
              }}
            >
              Invite officer
            </button>
          )}
        </div>
      </div>
      {section === 'directory' && <SignInAttentionList items={signInAttention} onOpen={person.open} />}
      {isDirector && section === 'directory' && <AccessSyncBanner s={sync} />}
      {isDirector && section === 'directory' && sync && <AccessSyncPanel s={sync} onChanged={refresh} />}
      {section === 'directory' && (
        <PeopleCard label="Board Members directory" data="officers">
          <div class="people-tools">
            <PeopleSearch label="Find a person" value={q} placeholder="Name, title or email" onInput={setQ} data={{ 'data-officer-search': '' }} />
            <PeoplePills label="Team" value={team} options={[{ key: '', label: 'All' }, ...subteams.map((t) => ({ key: t.id, label: t.name }))]} onChange={setTeam} />
          </div>
          <div data-directory>
            <PeopleGroup
              section="officers"
              title="Officers"
              count={activeRows.length}
              columns={canManage ? OFFICER_COLUMNS_MANAGE : OFFICER_COLUMNS}
              sort={sort}
              onSort={setSort}
              empty={
                activeRows.length === 0 ? (
                  <p class="muted small people-group-empty" role="status">
                    {filtering ? 'No officers match.' : canManage ? 'No officers yet. Invite the first officers: they get a Discord DM or a link, then set up their profile.' : 'Officers appear here once they’re invited.'}
                  </p>
                ) : undefined
              }
            >
              {activeRows.map((o) => (
                <OfficerRow key={o.id} o={o} onOpen={() => person.open(o.id)} manage={canManage} />
              ))}
            </PeopleGroup>

            <PeopleGroup
              section="club-support"
              title="Club Support Contacts"
              count={support.length}
              extra={<a href="/contacts">Manage in Contacts</a>}
              columns={[
                { label: 'Name', sort: 'name', width: '34%' },
                { label: 'Organization', width: '30%' },
                { label: 'Type', width: '20%' },
                { label: 'Contact', width: '16%' },
              ]}
              sort={sort?.key === 'name' ? sort : null}
              onSort={setSort}
              empty={
                support.length === 0 ? (
                  <div class="muted small people-group-empty" role="status">
                    {supportList.status === 'loading' ? <Loading label="Loading support contacts" /> : supportList.status === 'error' ? <ErrorState error={supportList.error} onRetry={supportList.reload} /> : supportLoaded && !needle ? 'None yet. Mark an external contact as club support on the Contacts page.' : 'No club support contacts match.'}
                  </div>
                ) : undefined
              }
            >
              {support.map((c) => (
                <PersonRow key={c.id} onOpen={() => person.open(c.id)} data={{ 'data-support': c.id, 'data-person-row': c.id }}>
                  <td>
                    <PersonCell id={c.id} name={c.name} sub={c.role || '—'} onOpen={() => person.open(c.id)} />
                  </td>
                  <td>{c.org || <span class="muted">—</span>}</td>
                  <td data-cell="chip">
                    <PeopleChip hue="teal">{c.type === 'both' ? 'Speaker & mentor' : c.type === 'mentor' ? 'Mentor' : 'Speaker'}</PeopleChip>
                  </td>
                  <td>
                    <ContactLinks email={c.email} linkedin={safeUrl(c.linkedin)} />
                  </td>
                </PersonRow>
              ))}
            </PeopleGroup>

            {ex.length > 0 && (
              <PeopleGroup section="ex-officers" title="Ex-Officers" caption="Ex-officers (access ended)" count={ex.length} columns={OFFICER_COLUMNS} sort={sort} onSort={setSort}>
                {ex.map((o) => (
                  <OfficerRow key={o.id} o={o} onOpen={() => person.open(o.id)} manage={false} />
                ))}
              </PeopleGroup>
            )}
          </div>
        </PeopleCard>
      )}

      {section === 'invites' && isDirector && invitesState.status === 'loading' && <Loading label="Loading invites" />}
      {section === 'invites' && isDirector && invitesState.status === 'error' && <ErrorState error={invitesState.error} onRetry={loadInvites} />}
      {section === 'invites' && isDirector && invites && (
        <InvitesSection
          invites={invites.invites}
          dmConfigured={invites.dmConfigured}
          onChanged={refresh}
          confirm={setConfirm}
          subteams={subteams}
          onResend={(i) => {
            setPrefill({ name: i.name, discordId: i.discordId, subteamIds: i.subteams.map((t) => t.id), schoolEmail: i.schoolEmail, personalEmail: i.personalEmail });
            setInviteOpen(true);
          }}
        />
      )}

      {currentSupport ? (
        <SupportDrawer contact={currentSupport} onClose={person.close} />
      ) : (
        <OfficerDrawer
          officer={section === 'directory' ? current : null}
          me={me}
          subteams={subteams}
          canManage={canManage}
          canChangeRoles={canChangeRoles}
          onClose={person.close}
          onChanged={refresh}
          confirm={setConfirm}
          onEditMine={openMine}
          syncOn={syncOn}
          syncPhase={syncPhase}
        />
      )}
      {canManage && (
        <InviteDialog
          open={inviteOpen}
          onClose={() => setInviteOpen(false)}
          subteams={subteams}
          dmConfigured={invites?.dmConfigured ?? null}
          prefill={prefill}
          onSent={refresh}
        />
      )}
      <MyProfileDrawer
        canPickDesign={me.isOwner || me.role === 'leadership'}
        open={mine}
        onClose={() => {
          setMine(false);
          if (new URLSearchParams(location.search).get('profile') === 'me') setParams({ profile: null }, { replace: true });
        }}
        onSaved={list.reload}
      />
      <ConfirmDialog c={confirm} onClose={() => setConfirm(null)} />
    </div>
  );
}
