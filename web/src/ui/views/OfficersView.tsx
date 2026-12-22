import type { ComponentChildren } from 'preact';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { api, ApiCallError, fieldErrors } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { Contact, DMResult, Invite, InviteResponse, Officer, OfficerActivityResponse, ProfileResponse, SignInAttention, Team } from '../../lib/contracts';
import {
  PERSONAL_EMAIL_HELP,
  PERSONAL_EMAIL_LABEL,
  SCHOOL_EMAIL_HELP,
  SCHOOL_EMAIL_LABEL,
  SCHOOL_EMAIL_REQUIRED,
  USE_PERSONAL_HELP,
  USE_PERSONAL_LABEL,
  accessEmailHint,
  inviteCodeNotice,
  normalizeAccessEmail,
  signInStatus,
  signInUsesText,
} from '../../lib/accessEmail';
import { AccessChip, AccessSyncAttentionLine } from './AccessSyncPanel';
import { copyText } from '../../lib/clipboard';
import type { Hue } from '../../lib/colors';
import { can, type CurrentUser } from '../../lib/session';
import { TEAM_PERMISSIONS, TEAM_PERMISSION_KEYS, teamAssignmentReason } from '../../lib/teamPermissions';
import { currentParams, setParams, useSearch } from '../../lib/nav';
import { ActivityList, PersonDrawer, PersonFacts, PersonSection, useCopied, usePersonParam, type PersonTab } from '../components/PersonDrawer';
import { ContactLinks, PeopleChip, PersonCell, nextSort, sortBy, type Sort } from '../components/PeopleTable';
import { fmtDate, fmtDateTime, fmtShort, safeUrl } from '../../lib/format';
import { isEmail } from '../../lib/profileRules';
import { EmailInUse } from '../components/EmailInUse';
import { Fold, Folds } from '../components/Fold';
import { FootError, SaveNote } from '../components/FormNote';
import { RowMenu } from '../components/people';
import { Icon } from '../components/Icon';
import { DataTable, PageActions, type Column } from '../components/kit';
import { Toolbar, ToolbarSearch, ToolbarSelect } from '../components/Toolbar';
import { Drawer, DrawerBody, DrawerFoot, useDrawerForm } from '../components/Drawer';
import { ErrorState, Loading } from '../components/states';
import { CalendarInvitesPanel } from './CalendarInvitesPanel';
import { ProfileForm } from './ProfileForm';
import { focusTeamPicker, sameTeamIds, teamNames, TeamPicker } from '../components/TeamPicker';

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const birthday = (md: string | null) => {
  if (!md) return '—';
  const [m, d] = md.split('-');
  return `${MONTHS[+m! - 1]} ${+d!}`;
};
const errText = (e: unknown, fallback: string) => (e instanceof ApiCallError || e instanceof Error ? e.message : fallback);

const statusOf = (o: Officer): [string, Hue | null] =>
  !o.active ? ['Deactivated', null] : o.onboarding === 'pending' ? ['Setting up', 'amber'] : !o.profileComplete ? ['Profile incomplete', 'amber'] : ['Active', 'green'];

const displayName = (o: Officer) => (o.preferredName && o.preferredName !== o.name.split(' ')[0] ? `${o.name} (${o.preferredName})` : o.name);

type OfficerSort = 'name' | 'since';
/** "Fall 2026" → 2026.75 so terms sort in calendar order; anything else sorts as text. */
const termValue = (t: string | null) => {
  const m = /^(winter|spring|summer|fall|autumn)\s+(\d{4})$/i.exec(t?.trim() ?? '');
  if (!m) return t ?? null;
  return Number(m[2]) + ({ winter: 0, spring: 0.25, summer: 0.5, fall: 0.75, autumn: 0.75 } as Record<string, number>)[m[1]!.toLowerCase()]!;
};
const sortOfficers = (rows: Officer[], sort: Sort<OfficerSort> | null) =>
  sortBy(rows, sort, (o, k) => (k === 'name' ? o.name : termValue(o.startTerm)));

const officerEmail = (o: Officer) => o.schoolEmail || o.personalEmail;
const officerSummary = (o: Officer) => [o.title, teamNames(o.subteams), o.active && !o.profileComplete ? statusOf(o)[0] : null].filter(Boolean).join(' · ');
const needsAccessChip = (o: Officer) => o.access && !['has_access', 'none', 'sync_off', 'no_email'].includes(o.access.state);

function DirectorySignIn({ o }: { o: Officer }) {
  const status = signInStatus(o.access, !!o.accessEmail);
  return (
    <span data-cell="sign-in" data-sign-in={status.kind} title={status.text}>
      {needsAccessChip(o) ? <AccessChip access={o.access} /> :
        !o.active ? <span class="muted">Access ended</span> :
        !o.accessEmail ? <PeopleChip hue="amber">No sign-in email</PeopleChip> :
        <span class="muted">{status.kind === 'on' ? 'Can sign in' : 'Managed by hand'}</span>}
    </span>
  );
}

/**
 * Active people whose sign-in email needs someone. "blocked" ones get no code at all: there is
 * no address to send it to, or Cloudflare no longer lets that address in. The rest may well be
 * signing in (a conflict is often found because they did), so the notice must not say they can't.
 */
type SignInIssue = SignInAttention | { kind: 'removed'; userId: string; name: string };
const SIGN_IN_GROUPS: { key: 'blocked' | 'check'; title: (n: number) => string; reasons: [SignInIssue['kind'], string][] }[] = [
  {
    key: 'blocked',
    title: (n) => `${n} ${n === 1 ? 'officer' : 'officers'} can't get a sign-in code.`,
    reasons: [['missing', 'No sign-in email'], ['removed', 'Removed in Cloudflare']],
  },
  {
    key: 'check',
    title: (n) => (n === 1 ? "1 officer's sign-in email needs a look." : `${n} officers' sign-in emails need a look.`),
    reasons: [['conflict', 'Email conflict'], ['unconfirmed', 'Not confirmed yet']],
  },
];

/** What is wrong, who else has the address, and what to do about it. */
function signInIssueText(issue: SignInIssue): { problem: string; fix: string } {
  if (issue.kind === 'missing') return { problem: 'No sign-in email, so they get no sign-in code.', fix: 'Add their school email under Manage.' };
  if (issue.kind === 'removed') return { problem: 'Someone removed this person’s sign-in email in Cloudflare by hand, so they get no sign-in code.', fix: 'Restore access under Manage.' };
  if (issue.kind === 'unconfirmed')
    return { problem: `Typed ${issue.email} themself and has no sign-in email yet. It’s confirmed when they sign in with it.`, fix: 'Or confirm it under Manage.' };
  const holder = issue.heldBy && `already the sign-in email ${issue.heldBy === 'invite' ? 'on the open invite for' : 'of'} ${issue.heldByName}`;
  const problem = issue.source === 'migration'
    ? `Their school email, ${issue.email}, is ${holder || 'not their sign-in email'}.`
    : `Signed in to Cloudflare as ${issue.email}, ${holder || 'which is not their sign-in email'}.`;
  return { problem, fix: holder ? 'Give one of them a different address under Manage.' : 'If it’s right, set it under Manage.' };
}

function SignInAttentionList({ items, onOpen }: { items: SignInIssue[]; onOpen: (id: string) => void }) {
  if (!items.length) return null;
  return (
    <div class="notice notice--attention officer-sign-in-notice" role="status" data-sign-in-attention>
      <Icon name="flag" size={16} />
      <div>
        {SIGN_IN_GROUPS.map(({ key, title, reasons }) => {
          const count = items.filter((item) => reasons.some(([kind]) => kind === item.kind)).length;
          return count > 0 && (
            <p key={key} data-sign-in-group={key}>
              <strong>{title(count)}</strong>
              {reasons.map(([kind, reason]) => {
                const people = items.filter((item) => item.kind === kind);
                return people.length > 0 && (
                  <span key={kind} data-sign-in-attention-item={kind}>
                    {' '}{reason}{': '}
                    {people.map((person, index) => (
                      <span key={person.userId}>
                        {index > 0 && ', '}
                        <button type="button" class="linkish" title={signInIssueText(person).problem} onClick={() => onOpen(person.userId)}>{person.name}</button>
                      </span>
                    ))}.
                  </span>
                );
              })}
            </p>
          );
        })}
      </div>
    </div>
  );
}

// ─────────────────────────── confirm ───────────────────────────

interface Confirm {
  title: string;
  body: string;
  go: string;
  danger?: boolean;
  run: () => Promise<void>;
}

const confirmRestore = (email: string, run: () => Promise<void>): Confirm => ({ title: 'Restore Cloudflare access?', go: 'Restore access', run,
  body: `Someone removed ${email} from the Cloudflare Access group by hand, on purpose. Check with them first: restoring puts it back on the next pass and alerts owners.` });

function ConfirmDialog({ c, onClose }: { c: Confirm | null; onClose: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => setError(null), [c]);
  return (
    <Drawer open={!!c} onClose={onClose} id="confirm" kind="dialog" dismissible={!busy} title={c?.title ?? 'Confirm change'}>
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
            <button class="btn" disabled={busy} onClick={onClose}>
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
      <span class="invite-status-text">{dm.message ?? 'Discord couldn’t deliver the invite.'} Copy the link below instead.</span>
    </div>
  );
}

function InviteLink({ link }: { link: string }) {
  const [copied, setCopied] = useState<boolean | null>(null);
  return (
    <div class="invite-link" data-invite-link>
      <code>{link}</code>
      <button type="button" class="btn" onClick={async () => setCopied(await copyText(link))}>
        Copy link
      </button>
      {copied === true && <span class="invite-copied">Link copied ✓</span>}
      {copied === false && <span class="small muted">Select the link to copy it.</span>}
    </div>
  );
}

interface InvitePrefill {
  id: string;
  name: string;
  discordId: string;
  subteamIds: string[];
  schoolEmail: string | null;
  personalEmail: string | null;
}

export function InviteDialog({
  open,
  onClose,
  subteams,
  dmConfigured,
  prefill,
  onSent,
  me,
  officers = [],
}: {
  open: boolean;
  onClose: () => void;
  me: CurrentUser;
  subteams: Team[];
  dmConfigured: boolean | null;
  prefill: InvitePrefill | null;
  onSent: () => void;
  /** To say when someone already has the address typed here. */
  officers?: Officer[];
}) {
  const [name, setName] = useState('');
  const [discordId, setDiscordId] = useState('');
  const [subteamIds, setSubteamIds] = useState<string[]>([]);
  const [schoolEmail, setSchoolEmail] = useState('');
  const [personalEmail, setPersonalEmail] = useState('');
  const [dm, setDm] = useState(!!dmConfigured);
  const [link, setLink] = useState(true);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<InviteResponse | null>(null);
  /** The form as it opened: anything else is unsaved. */
  const [start, setStart] = useState('');
  const now = JSON.stringify([name, discordId, [...subteamIds].sort(), schoolEmail, personalEmail, dm, link]);

  useEffect(() => {
    if (!open) return;
    setName(prefill?.name ?? '');
    setDiscordId(prefill?.discordId ?? '');
    const assignable = subteams.filter((team) => !teamAssignmentReason(me, team));
    const defaults = prefill?.subteamIds ?? (subteams.length === 1 ? [subteams[0]!.id] : []);
    const teams = defaults.filter((id) => assignable.some((team) => team.id === id));
    setSubteamIds(teams);
    setSchoolEmail(prefill?.schoolEmail ?? '');
    setPersonalEmail(prefill?.personalEmail ?? '');
    setDm(!!dmConfigured);
    setLink(true);
    setErrors({});
    setError(null);
    setResult(null);
    setStart(JSON.stringify([prefill?.name ?? '', prefill?.discordId ?? '', [...teams].sort(), prefill?.schoolEmail ?? '', prefill?.personalEmail ?? '', !!dmConfigured, true]));
  }, [open]);

  const dirty = open && !result && !!start && now !== start;
  const method = dm && link ? 'both' : dm ? 'dm' : 'link';

  const send = async (e: Event) => {
    e.preventDefault();
    if (busy || result) return;
    const errs: Record<string, string> = {};
    if (!name.trim()) errs.name = 'Enter their full name';
    if (!/^\d{17,20}$/.test(discordId.trim())) errs.discordId = 'Enter the Discord user ID: a number of 17 to 20 digits';
    if (!subteamIds.length) errs.subteamIds = 'Choose at least one team';
    else if (subteams.some((team) => subteamIds.includes(team.id) && teamAssignmentReason(me, team))) errs.subteamIds = 'Choose teams whose permissions you hold.';
    if (schoolEmail.trim() && !isEmail(schoolEmail.trim())) errs.schoolEmail = 'That isn’t an email address';
    // Everyone has a school email (a re-invite keeps the one the invite already has).
    else if (!schoolEmail.trim() && !prefill?.schoolEmail) errs.schoolEmail = SCHOOL_EMAIL_REQUIRED;
    if (personalEmail.trim() && !isEmail(personalEmail.trim())) errs.personalEmail = 'That isn’t an email address';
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
      if (Object.keys(fe).length) {
        setErrors(fe);
        setError(showRefused(fe, { name: 'inv-name', discordId: 'inv-discord', schoolEmail: 'inv-school', personalEmail: 'inv-personal' }, 'inv-team'));
      } else setError(errText(err, 'The invite could not be created.'));
    } finally {
      setBusy(false);
    }
  };

  const same = (email: string) => (result ? [] : officersWithEmail(officers, email, discordId));
  const showLink = result && (result.invite.method !== 'dm' || result.dm.status !== 'sent');
  const d = (id: string) => ({ 'aria-invalid': errors[id] ? true : undefined, 'aria-describedby': errors[id] ? `inv-${id}-error` : undefined });
  const fe = (id: string) =>
    errors[id] ? (
      <p class="field-error" id={`inv-${id}-error`}>
        {errors[id]}
      </p>
    ) : null;

  return (
    <Drawer open={open} onClose={onClose} id="invite" popup flush dismissible={!busy} title={prefill ? 'Resend invitation' : 'Invite an officer'}>
      <form class="drawer-form" onSubmit={send} noValidate data-invite-form>
        <DrawerBody inert={busy}>
          <div class="fields">
            <div class="fields-2">
              <div class="field">
                <label class="field-label" for="inv-name">
                  Full name
                </label>
                <input class="input" id="inv-name" value={name} autocomplete="off" required aria-required="true" disabled={!!result} onInput={(e) => setName((e.target as HTMLInputElement).value)} {...d('name')} />
                {fe('name')}
              </div>
              <div class="field">
                <label class="field-label" for="inv-discord">
                  Discord user ID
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
                  17 to 20 digits.
                </p>
                {fe('discordId')}
              </div>
              <div class="field">
                <label class="field-label" for="inv-school">
                  {SCHOOL_EMAIL_LABEL}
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
                  aria-describedby={`inv-school-hint${errors.schoolEmail ? ' inv-schoolEmail-error' : ''}${same(schoolEmail).length ? ' inv-school-same' : ''}`}
                  data-invite-school-email
                />
                <p class="field-hint" id="inv-school-hint">
                  {SCHOOL_EMAIL_HELP}
                </p>
                <EmailInUse id="inv-school-same" people={same(schoolEmail)} />
                {fe('schoolEmail')}
              </div>
              <div class="field">
                <label class="field-label" for="inv-personal">
                  {PERSONAL_EMAIL_LABEL}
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
                  aria-describedby={`inv-personal-hint${errors.personalEmail ? ' inv-personalEmail-error' : ''}${same(personalEmail).length ? ' inv-personal-same' : ''}`}
                  data-invite-personal-email
                />
                <p class="field-hint" id="inv-personal-hint">
                  {PERSONAL_EMAIL_HELP}
                </p>
                <EmailInUse id="inv-personal-same" people={same(personalEmail)} />
                {fe('personalEmail')}
              </div>
            </div>
            <TeamPicker
              chips
              id="inv-team"
              label="Teams"
              teams={subteams}
              value={subteamIds}
              disabled={!!result}
              blockedReason={(team) => teamAssignmentReason(me, team)}
              error={errors.subteamIds ?? errors.subteamId}
              onChange={setSubteamIds}
            />
            <fieldset class="fieldset" disabled={!!result} aria-describedby="inv-method-hint">
              <legend class="field-label">How to send</legend>
              <div class="invite-delivery">
                <label class="choice">
                  <input type="checkbox" checked={dm} disabled={!dmConfigured} onChange={(e) => setDm((e.target as HTMLInputElement).checked)} data-invite-dm />
                  <span class="choice-title">Discord message</span>
                  <span class="choice-sub">{dmConfigured === null ? 'Couldn’t check the Discord bot.' : dmConfigured ? 'The Discord bot sends the invitation link as a direct message.' : 'Not available: no Discord bot token is saved.'}</span>
                </label>
                <label class="choice">
                  <input type="checkbox" checked={link} onChange={(e) => setLink((e.target as HTMLInputElement).checked)} data-invite-copy />
                  <span class="choice-title">Copy link</span>
                  <span class="choice-sub">You receive the invitation link and send it yourself.</span>
                </label>
              </div>
              <p class="field-hint" id="inv-method-hint">
                {dmConfigured === null
                  ? 'Couldn’t check the Discord bot, so invitations are copy-link only. Reload to check again.'
                  : dmConfigured
                    ? 'Select one or both. The invitation is valid for 7 days and can be used by this Discord account only.'
                    : 'Discord messages aren’t set up, so invitations are copy-link only. The invitation is valid for 7 days and can be used by this Discord account only.'}
              </p>
              {fe('method')}
            </fieldset>
            <Folds>
              <Fold id="invite-discord-help" title="Where to find a Discord user ID" summary="">
                <p class="small muted">In Discord, open Settings, then Advanced, and turn on Developer Mode. Right-click the person and choose Copy User ID.</p>
              </Fold>
            </Folds>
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
          </div>
        </DrawerBody>
        <InviteFooter dirty={dirty} busy={busy} submitted={!!result} error={error}>
          {!result && <button class="btn btn--primary" type="submit" disabled={busy} data-send-invite>{busy ? 'Sending…' : 'Send invitation'}</button>}
        </InviteFooter>
      </form>
    </Drawer>
  );
}

function InviteFooter({ dirty, busy, submitted, error, children }: { dirty: boolean; busy: boolean; submitted: boolean; error: string | null; children: ComponentChildren }) {
  const { close } = useDrawerForm(dirty, busy);
  return <DrawerFoot>
    {error ? <FootError>{error}</FootError> : <p class="drawer-foot-note">The link works for 7 days.</p>}
    <button class="btn" type="button" disabled={busy} onClick={close}>{submitted ? 'Done' : 'Cancel'}</button>
    {children}
  </DrawerFoot>;
}

function InviteEditFooter({ dirty, busy, error }: { dirty: boolean; busy: boolean; error: string | null }) {
  const { close } = useDrawerForm(dirty, busy);
  return <DrawerFoot>
    {error ? <FootError>{error}</FootError> : <span class="drawer-foot-note" />}
    <button class="btn" type="button" disabled={busy} onClick={close}>Cancel</button>
    <button class="btn btn--primary" type="submit" disabled={busy} data-invite-edit-save>{busy ? 'Saving…' : 'Save details'}</button>
  </DrawerFoot>;
}

/**
 * Moves to the first field the server refused, so a failed save is never out of view. Returns
 * what to say in the footer when the form has no field for it.
 */
function showRefused(errs: Record<string, string>, fields: Record<string, string>, teamPicker: string): string | null {
  const first = Object.keys(fields).find((key) => errs[key]);
  // After the form takes input again: while it saves, nothing in it can have the focus.
  if (first) requestAnimationFrame(() => document.getElementById(fields[first]!)?.focus());
  else if (errs.subteamIds || errs.subteamId) requestAnimationFrame(() => focusTeamPicker(teamPicker));
  else return Object.values(errs).join(' ');
  return null;
}

/** Officers, other than this Discord account, whose record already has the address. */
function officersWithEmail(officers: Officer[], email: string, discordId: string) {
  const typed = normalizeAccessEmail(email);
  if (!typed) return [];
  return officers.flatMap((o) => {
    const as = normalizeAccessEmail(o.schoolEmail ?? '') === typed ? 'their school email' : normalizeAccessEmail(o.personalEmail ?? '') === typed ? 'their personal email' : null;
    return as && o.discordId !== discordId.trim() ? [{ id: o.id, name: o.name, href: `/officers?person=${encodeURIComponent(o.id)}`, as }] : [];
  });
}

/** Fix the name or teams of an invite before setup is finished (an invitee's correction). */
function InviteEditDialog({ me, invite, subteams, officers, onClose, onSaved }: { me: CurrentUser; invite: Invite | null; subteams: Team[]; officers: Officer[]; onClose: () => void; onSaved: (i: Invite) => void }) {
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
  const dirty = !!invite && (
    name !== invite.name || !sameTeamIds(subteamIds, invite.subteams.map((t) => t.id)) ||
    schoolEmail !== (invite.schoolEmail ?? '') || personalEmail !== (invite.personalEmail ?? '') || usePersonal !== invite.usePersonalEmail
  );
  const save = async (e: Event) => {
    e.preventDefault();
    if (!invite) return;
    if (!name.trim()) {
      setErrors({ name: 'Enter their name' });
      document.getElementById('inv-edit-name')?.focus();
      return;
    }
    // The email can be changed, never removed. An invite from before it was required may
    // have none: then it has to be given before anything else is saved. One kept as it is stands.
    const school = normalizeAccessEmail(schoolEmail);
    const personal = normalizeAccessEmail(personalEmail);
    if (!emailLocked && (!school || (school !== invite.schoolEmail && !isEmail(school)))) {
      setErrors({ schoolEmail: school ? 'That isn’t an email address' : SCHOOL_EMAIL_REQUIRED });
      document.getElementById('inv-edit-school')?.focus();
      return;
    }
    if (!emailLocked && personal && personal !== invite.personalEmail && !isEmail(personal)) {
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
      // another editor changed since this list loaded.
      const changes = emailLocked
        ? {}
        : {
            ...(school && school !== (invite.schoolEmail ?? null) ? { schoolEmail: school } : {}),
            ...(personal !== (invite.personalEmail ?? null) ? { personalEmail: personal } : {}),
            ...(usePersonal !== invite.usePersonalEmail ? { usePersonalEmail: usePersonal } : {}),
          };
      // Teams likewise, so a name fix never puts back a team another editor removed.
      const teamsChanged = !sameTeamIds(subteamIds, invite.subteams.map((t) => t.id));
      const r = await api('inviteUpdate', { params: { id: invite.id }, body: { name: name.trim(), ...(teamsChanged ? { subteamIds } : {}), ...changes } });
      onSaved(r.invite);
    } catch (err) {
      const fe = fieldErrors(err);
      if (fe.accessEmail && !fe.schoolEmail) fe.schoolEmail = fe.accessEmail;
      if (fe.usePersonalEmail && !fe.personalEmail) fe.personalEmail = fe.usePersonalEmail;
      if (Object.keys(fe).length) {
        setErrors(fe);
        setError(showRefused(fe, { name: 'inv-edit-name', schoolEmail: 'inv-edit-school', personalEmail: 'inv-edit-personal' }, 'inv-edit-team'));
      }
      else setError(errText(err, 'The invite could not be updated.'));
    } finally {
      setBusy(false);
    }
  };
  const same = (which: 'school' | 'personal') => officersWithEmail(officers, which === 'school' ? schoolEmail : personalEmail, invite?.discordId ?? '');
  const d = (id: string) => ({ 'aria-invalid': errors[id] ? true : undefined, 'aria-describedby': errors[id] ? `inv-edit-${id}-error` : undefined });
  const fe = (id: string) =>
    errors[id] ? (
      <p class="field-error" id={`inv-edit-${id}-error`}>
        {errors[id]}
      </p>
    ) : null;
  return (
    <Drawer open={!!invite} onClose={onClose} id="invite-edit" popup flush dismissible={!busy} title="Edit invite details">
      <form class="drawer-form" onSubmit={save} noValidate data-invite-edit-form>
        <DrawerBody inert={busy}>
          <div class="fields">
            <p class="small muted">
              {invite?.status === 'accepted'
                ? 'They’re setting up now. Their Confirm step updates as soon as you save; the link and Discord ID stay the same.'
                : 'The invite link and Discord ID stay the same.'}
            </p>
            <div class="field">
              <label class="field-label" for="inv-edit-name">
                Name
              </label>
              <input class="input" id="inv-edit-name" value={name} maxLength={100} autocomplete="off" onInput={(e) => setName((e.target as HTMLInputElement).value)} {...d('name')} />
              {fe('name')}
            </div>
            <TeamPicker chips id="inv-edit-team" teams={subteams} blockedReason={(team) => invite?.subteams.some(({ id }) => id === team.id) ? undefined : teamAssignmentReason(me, team)} value={subteamIds} error={errors.subteamIds ?? errors.subteamId} onChange={setSubteamIds} />
            <div class="fields-2">
              <div class="field">
                <label class="field-label" for="inv-edit-school">
                  {SCHOOL_EMAIL_LABEL}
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
                  aria-describedby={`inv-edit-school-hint${errors.schoolEmail ? ' inv-edit-schoolEmail-error' : ''}${same('school').length ? ' inv-edit-school-same' : ''}`}
                  data-invite-edit-school-email
                />
                <p class="field-hint" id="inv-edit-school-hint">
                  {emailLocked ? 'They’ve accepted, so their emails are on their account now. Change them from their page in the directory.' : 'It can be changed, not removed.'}
                </p>
                {!emailLocked && <EmailInUse id="inv-edit-school-same" people={same('school')} />}
                {fe('schoolEmail')}
              </div>
              <div class="field">
                <label class="field-label" for="inv-edit-personal">
                  {PERSONAL_EMAIL_LABEL}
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
                {!emailLocked && <EmailInUse id="inv-edit-personal-same" people={same('personal')} />}
                {fe('personalEmail')}
              </div>
            </div>
            <fieldset class="fieldset" disabled={emailLocked}>
              <legend class="field-label">Sign-in</legend>
              <label class="choice">
                <input type="checkbox" checked={usePersonal} onChange={(e) => setUsePersonal((e.target as HTMLInputElement).checked)} aria-describedby="inv-edit-use-personal-hint" data-invite-edit-use-personal />
                <span class="choice-title">{USE_PERSONAL_LABEL}</span>
              </label>
              <p class="field-hint" id="inv-edit-use-personal-hint">
                {USE_PERSONAL_HELP}
              </p>
            </fieldset>
          </div>
        </DrawerBody>
        <InviteEditFooter dirty={dirty} busy={busy} error={error} />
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

const recentInvites = (invites: Invite[]) => invites.filter((i) => i.status !== 'onboarded' || Date.now() - Date.parse(i.onboardedAt ?? i.createdAt) < 14 * 864e5);

function InvitesSection({
  invites,
  dmConfigured,
  onChanged,
  onResend,
  confirm,
  subteams,
  officers,
  me,
}: {
  invites: Invite[];
  officers: Officer[];
  dmConfigured: boolean;
  onChanged: () => void;
  onResend: (i: Invite) => void;
  confirm: (c: Confirm) => void;
  subteams: Team[];
  me: CurrentUser;
}) {
  const [note, setNote] = useState<string | null>(null);
  const [editing, setEditing] = useState<Invite | null>(null);
  const [viewing, setViewing] = useState<string | null>(null);
  const pendingInvites = useRef(new Set<string>());
  const [pendingIds, setPendingIds] = useState<Set<string>>(new Set());
  const [freshLink, setFreshLink] = useState<{ id: string; link: string } | null>(null);
  const recent = recentInvites(invites);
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
        const ok = await copyText(r.link);
        setNote(ok ? `New link for ${i.name} copied ✓. Earlier links for this invite stopped working.` : `New link for ${i.name} is below. Earlier links stopped working.`);
      } else setNote(r.dm.status === 'sent' ? `DM sent ✓ to ${i.name}, ${fmtDateTime(r.dm.sentAt)}.` : `${r.dm.message ?? 'Discord couldn’t deliver the invite.'} Use Copy link instead.`);
      onChanged();
    } catch (e) {
      setNote(errText(e, 'That didn’t work.'));
    } finally {
      pendingInvites.current.delete(i.id);
      setPendingIds(new Set(pendingInvites.current));
    }
  };

  const invite = recent.find((i) => i.id === viewing);
  const revoke = (i: Invite) => confirm({
    title: i.status === 'expired' ? 'Remove invite' : 'Revoke invite',
    body: i.name + '’s invite link will stop working, and their Discord account won’t be able to sign up.',
    go: i.status === 'expired' ? 'Remove' : 'Revoke',
    danger: true,
    run: async () => {
      await api('inviteRevoke', { params: { id: i.id } });
      onChanged();
    },
  });
  const restore = (email: string) => confirm(confirmRestore(email, () => api('accessSyncRestore', { body: { accessEmail: email } }).then(onChanged)));
  const columns: Column<Invite>[] = [
    { key: 'person', label: 'Person', primary: true, width: '24%', title: (i) => i.name, render: (i) => (
      <PersonCell id={i.id} name={i.name} sub={[teamNames(i.subteams), 'sent ' + fmtShort(i.createdAt)].filter(Boolean).join(' · ')} onOpen={() => setViewing(i.id)} />
    ) },
    { key: 'teams', label: 'Teams', width: '17%', hideUnder: 620, title: (i) => teamNames(i.subteams), render: (i) => teamNames(i.subteams, '—') },
    { key: 'sent', label: 'Sent', width: '12%', title: (i) => fmtDateTime(i.createdAt), render: (i) => fmtDate(i.createdAt) },
    { key: 'how', label: 'How', width: '14%', hideUnder: 1000, title: (i) => i.dmError || undefined, render: (i) => (
      i.dmSentAt ? 'Discord message' : i.dmError ? <span class="badge badge--negative">DM failed</span> : 'Link'
    ) },
    { key: 'status', label: 'Status', width: '17%', phone: 'status', render: (i) => <>{inviteStatus(i)} {i.expiresAt && !i.acceptedAt && <span class="muted small invite-expires">{i.status === 'expired' ? 'on' : 'until'} {fmtShort(i.expiresAt)}</span>}</> },
    {
      key: 'actions', label: 'Actions', width: '16%', phone: 'figure', render: (i) => {
        const pending = i.status === 'pending';
        const expired = i.status === 'expired';
        const disabled = pendingIds.has(i.id);
        return <div class="tidy-invite-actions">
          {pending && <button type="button" class="btn btn--small" disabled={disabled} title="Creates a fresh link" onClick={() => reissue(i, 'link')}>Copy link</button>}
          {expired && <button type="button" class="btn btn--small" disabled={disabled} onClick={() => onResend(i)}>Resend</button>}
          {i.status !== 'onboarded' && <RowMenu floating label={'More for ' + i.name} items={[
            { label: 'View details', onSelect: () => setViewing(i.id) },
            { label: 'Edit details', disabled, onSelect: () => setEditing(i) },
            ...(pending && dmConfigured ? [{ label: i.dmError ? 'Retry DM' : 'Resend DM', disabled, onSelect: () => reissue(i, 'dm') }] : []),
            ...(pending || expired ? [{ label: expired ? 'Remove' : 'Revoke', disabled, danger: true, onSelect: () => revoke(i) }] : []),
          ]} />}
        </div>;
      },
    },
  ];
  return (
    <section class="tidy-people-card" data-invites aria-label="Invites">
      {note && <p class="notice" role="status" data-invite-note>{note}</p>}
      {freshLink && <InviteLink link={freshLink.link} />}
      {recent.length ? (
        <DataTable compact="people" rows={recent} columns={columns} caption="Officer invites"
          rowKey={(i) => i.id} rowData={(i) => ({ 'data-invite': i.discordId })} onOpen={(i) => setViewing(i.id)}
        />
      ) : <p class="list-foot">No invites yet.</p>}
      <div class="list-foot">
        <span>A link works once, for 7 days, and only for that Discord account.</span>
        <span>{counts.pending} pending · {counts.expired} expired · {counts.accepted} accepted</span>
      </div>
      <Drawer open={!!invite} onClose={() => setViewing(null)} id="invite-details" title={invite?.name ?? 'Invite details'}>
        {invite && <div class="stack tidy-invite-info">
          <PersonFacts facts={[
            ['Teams', teamNames(invite.subteams)],
            ['Discord user ID', <span class="mono">{invite.discordId}</span>],
            [SCHOOL_EMAIL_LABEL, invite.schoolEmail && <span data-invite-school-email>{invite.schoolEmail}</span>],
            [PERSONAL_EMAIL_LABEL, invite.personalEmail && <span data-invite-personal-email>{invite.personalEmail}</span>],
            ['Sign-in', invite.accessEmail && <span data-invite-sign-in-uses>{signInUsesText(invite.usePersonalEmail ? 'personal' : 'school')}</span>],
            ['Cloudflare', invite.access?.state !== 'sync_off' && invite.access && <span data-invite-access-state={invite.access.state}>
              <AccessChip access={invite.access} />
              {(invite.access.state === 'has_access' || invite.access.state === 'adding') && ' Granted by this invite, before anyone has signed in'}
            </span>],
            ['Sent', fmtDateTime(invite.createdAt)],
            ['Accepted', invite.acceptedAt && fmtDateTime(invite.acceptedAt)],
            ['Expires', invite.expiresAt && fmtDateTime(invite.expiresAt)],
            ['How', delivery(invite)],
            ['Status', inviteStatus(invite)],
          ]} />
          {invite.access?.state === 'removed_by_hand' && invite.accessEmail && can(me, 'approve_sign_in_changes') && <button type="button" class="btn" data-invite-restore onClick={() => restore(invite.accessEmail!)}>Restore access</button>}
          {invite.status !== 'onboarded' && <button type="button" class="btn" data-invite-edit onClick={() => {
            setViewing(null);
            setEditing(invite);
          }}>Edit details</button>}
        </div>}
      </Drawer>
      <InviteEditDialog
        me={me}
        invite={editing}
        subteams={subteams}
        officers={officers}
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

/** What the Manage tab's fields hold for a person. */
const manageValues = (o: Officer | null) => ({
  id: o?.id,
  team: o?.subteams.map((t) => t.id) ?? [],
  title: o?.title ?? '',
  term: o?.startTerm ?? '',
  schoolEmail: o?.schoolEmail ?? '',
  personalEmail: o?.personalEmail ?? '',
  usePersonal: o?.signInUses === 'personal',
});

function OfficerDrawer({
  officer,
  me,
  subteams,
  onClose,
  onChanged,
  confirm,
  onEditMine,
  syncOn,
  syncPhase,
  issues,
}: {
  officer: Officer | null;
  /** What the sign-in notice says about this person, in full. */
  issues: SignInIssue[];
  me: CurrentUser;
  subteams: Team[];
  onClose: () => void;
  onChanged: () => void;
  confirm: (c: Confirm) => void;
  onEditMine: () => void;
  syncOn: boolean;
  syncPhase: 'off' | 'paused' | 'not_started' | 'held' | 'running';
}) {
  const [typed, setTyped] = useState(() => manageValues(null));
  const { team, title, term, schoolEmail, personalEmail, usePersonal } = typed;
  const type = (change: Partial<typeof typed>) => setTyped((v) => ({ ...v, ...change }));
  const [accessNote, setAccessNote] = useState<{ ok: boolean; text: string } | null>(null);
  const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [activity, setActivity] = useState<OfficerActivityResponse | null>(null);
  const [activityError, setActivityError] = useState<unknown>(null);
  const [copied, copyText] = useCopied();
  /** The fields as last loaded or saved: one that differs was changed here. */
  const [base, setBase] = useState(() => manageValues(null));
  // The list came again, perhaps while someone types: only fields not changed here take its values, and of the teams both changes count.
  useEffect(() => {
    const now = manageValues(officer);
    const edits = (v: typeof typed) => Object.fromEntries(Object.entries(v).filter(([k, x]) => x !== base[k as keyof typeof v]));
    setTyped((v) => (base.id !== now.id ? now : { ...now, ...edits(v), team: [...new Set([...now.team, ...v.team])].filter((id) => !base.team.includes(id) || (now.team.includes(id) && v.team.includes(id))) }));
    setBase(now);
  }, [officer]);
  // Someone without Edit officers gets nobody's phone in the list: their own comes from their profile.
  const [ownPhone, setOwnPhone] = useState<string | null>();
  const needsOwnPhone = officer && officer.id === me.id && officer.phone === undefined ? officer : null;
  useEffect(() => {
    if (!needsOwnPhone) return;
    const ctrl = new AbortController();
    api('profileGet', { signal: ctrl.signal }).then(
      (r) => !ctrl.signal.aborted && setOwnPhone(r.profile?.phone ?? null),
      () => {}, // My profile shows it, and says when it can't
    );
    return () => ctrl.abort();
  }, [needsOwnPhone]);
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
  const canEditTeam = !!o && can(me, 'edit_officers') && !ownerLocked;
  const canDeactivate = !!o && can(me, 'deactivate_accounts') && !ownerLocked;
  const canEditAccess = canEditTeam;
  const canRestoreAccess = can(me, 'approve_sign_in_changes');
  const hasManage = !!o && ((canEditTeam && o.profileComplete) || (canDeactivate && !self) || (me.isOwner && !self && o.active) || canEditAccess);

  const nextSchool = normalizeAccessEmail(schoolEmail);
  const nextPersonal = normalizeAccessEmail(personalEmail);
  const schoolChanged = nextSchool !== normalizeAccessEmail(base.schoolEmail);
  const personalChanged = nextPersonal !== normalizeAccessEmail(base.personalEmail);
  const emailsChanged = schoolChanged || personalChanged || usePersonal !== base.usePersonal;
  const saveAccess = async () => {
    if (!o) return;
    if ((schoolChanged && nextSchool && !isEmail(nextSchool)) || (personalChanged && nextPersonal && !isEmail(nextPersonal))) {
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
        ...(schoolChanged ? { schoolEmail: nextSchool } : {}),
        ...(personalChanged ? { personalEmail: nextPersonal } : {}),
        ...(usePersonal !== base.usePersonal ? { usePersonalEmail: usePersonal } : {}),
      };
      await api('adminUserUpdate', { params: { id: o.id }, body });
      setBase((b) => ({ ...b, ...(schoolChanged ? { schoolEmail } : {}), ...(personalChanged ? { personalEmail } : {}), usePersonal: body.usePersonalEmail ?? b.usePersonal }));
      setAccessNote({
        ok: true,
        text: syncOn
          ? syncPhase === 'paused'
            ? 'Saved ✓ Cloudflare changes when someone with Approve sign-in changes resumes the paused sync.'
            : syncPhase === 'not_started'
              ? 'Saved ✓ Cloudflare changes once someone with Approve sign-in changes starts the sync.'
              : syncPhase === 'held'
                ? 'Saved ✓ Cloudflare changes wait for someone with Approve sign-in changes; the chip shows where this one stands.'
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
    confirm(confirmRestore(email, () => doRestore(email)));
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

  const teamsChanged = !sameTeamIds(team, base.team);
  const titleChanged = title.trim() !== base.title.trim();
  const termChanged = term.trim() !== base.term.trim();
  const roleChanged = teamsChanged || titleChanged || termChanged;
  const dirty = base.id === o?.id && (roleChanged || emailsChanged);
  const saveTeam = async () => {
    if (!o) return;
    setBusy(true);
    setNote(null);
    try {
      await api('officerUpdate', { params: { id: o.id }, body: { ...(teamsChanged ? { subteamIds: team } : {}), ...(titleChanged ? { title: title.trim() || null } : {}), ...(termChanged ? { startTerm: term.trim() || null } : {}) } });
      setBase((b) => ({ ...b, ...(teamsChanged ? { team } : {}), ...(titleChanged ? { title } : {}), ...(termChanged ? { term } : {}) }));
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
  const issueNotice = issues.length > 0 && (
    <div class="notice notice--attention officer-sign-in-notice" data-sign-in-issue>
      <Icon name="flag" size={16} />
      <div>
        {issues.map((issue) => {
          const { problem, fix } = signInIssueText(issue);
          return <p key={issue.kind}>{problem} {canEditAccess && self && !me.isOwner ? 'Ask another admin to change it.' : canEditAccess ? fix : ownerLocked ? 'Only an owner can change it.' : 'Someone with Edit officers can change it.'}</p>;
        })}
      </div>
    </div>
  );
  const num = (n: number | undefined) => (activity ? n : activityError ? '—' : '…');
  type Tab = 'overview' | 'activity' | 'manage';
  const tabs: PersonTab<Tab>[] = [
    {
      key: 'overview',
      label: 'Overview',
      render: () => (
        <div class="stack" data-officer-profile={o.id}>
          {issueNotice}
          {!o.profileComplete && <p class="notice">{o.onboarding === 'pending' ? `${o.name} is still going through setup.` : `${o.name} hasn’t filled in their profile yet.`}</p>}
          <PersonSection title="Contact">
            <PersonFacts
              facts={[
                ['School email', <span data-school-email>{o.schoolEmail ? <a href={`mailto:${o.schoolEmail}`}>{o.schoolEmail}</a> : 'none'}</span>],
                ['Personal email', o.personalEmail && <a data-personal-email href={`mailto:${o.personalEmail}`}>{o.personalEmail}</a>],
                ['Phone', o.phone !== undefined ? <span data-phone>{o.phone}</span>
                  : !self ? <span class="muted">Visible to people with Edit officers</span>
                  : ownPhone === undefined ? <span class="muted">Shown in My profile</span>
                  : ownPhone && <span data-phone>{ownPhone}</span>],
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
          {o.access !== undefined && <PersonSection title="Sign-in">
            <PersonFacts facts={[
              ['Sign-in email', <span data-sign-in-uses={o.signInUses ?? ''}>{signInUsesText(o.signInUses)}</span>],
              ['Status', <span data-sign-in-status>{signInStatus(o.access, !!o.accessEmail).text}</span>],
            ]} />
          </PersonSection>}
          <PersonSection title="Teams and profile">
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
          <PersonSection title="What this person can do">
            {o.isOwner ? (
              <>
                <p>Owner: every permission</p>
                {ownerLocked && <p class="small muted" data-owner-locked>Only an owner can manage another owner.</p>}
              </>
            ) : (() => {
              const memberships = subteams.filter((team) => o.subteams.some(({ id }) => id === team.id));
              const facts = TEAM_PERMISSION_KEYS.flatMap((permission) => {
                const sources = memberships.filter((team) => team.permissions.includes(permission));
                return sources.length ? [[TEAM_PERMISSIONS[permission][0], teamNames(sources)] as [string, string]] : [];
              });
              return facts.length ? <PersonFacts facts={facts} /> : <p>No team permissions.</p>;
            })()}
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
              <div class="officer-manage" data-officer-manage>
                {issueNotice}
          {canEditTeam && o.profileComplete && (
            <section class="fields" data-officer-edit>
              <h3>Teams, title and start term</h3>
              <div class="fields-2">
                <div class="field">
                  <label class="field-label" for="pd-title">
                    Title
                  </label>
                  <input class="input" id="pd-title" value={title} maxLength={100} onInput={(e) => type({ title: (e.target as HTMLInputElement).value })} />
                </div>
                <div class="field">
                  <label class="field-label" for="pd-term">
                    Start term
                  </label>
                  <input class="input" id="pd-term" value={term} maxLength={40} placeholder="Fall 2026" onInput={(e) => type({ term: (e.target as HTMLInputElement).value })} />
                  <p class="field-hint">Set automatically at first sign-in. Changing it requires Edit officers.</p>
                </div>
              </div>
              <TeamPicker chips id="pd-team" teams={subteams} value={team} blockedReason={(team) => o.subteams.some(({ id }) => id === team.id) ? undefined : teamAssignmentReason(me, team)} onChange={(team) => type({ team })} error={team.length ? undefined : 'Choose at least one team'} />
              <div class="action-row">
                <button class="btn btn--primary" onClick={saveTeam} disabled={busy || team.length === 0 || !roleChanged}>
                  Save changes
                </button>
                <SaveNote note={note} />
              </div>
            </section>
          )}

          {canEditAccess && (
            <section class="fields" data-access-email>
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
                  {o.access.state === 'removed_by_hand' && canRestoreAccess && (
                    <div class="action-row">
                      <button class="btn" onClick={restoreAccess} disabled={busy} data-access-restore>
                        Restore access
                      </button>
                    </div>
                  )}
                </div>
              )}
              <div class="fields-2">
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
                    onInput={(e) => type({ schoolEmail: (e.target as HTMLInputElement).value })}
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
                    onInput={(e) => type({ personalEmail: (e.target as HTMLInputElement).value })}
                    data-drawer-personal-email
                  />
                </div>
              </div>
              <div class="field">
                <label class="choice">
                  <input
                    type="checkbox"
                    checked={usePersonal}
                    disabled={self && !me.isOwner}
                    aria-describedby="pd-use-personal-hint"
                    onChange={(e) => type({ usePersonal: (e.target as HTMLInputElement).checked })}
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
                <button class="btn btn--primary" onClick={saveAccess} disabled={busy || !emailsChanged} data-access-email-save>
                  Save sign-in
                </button>
                {!o.accessEmail && !!o.schoolEmail && schoolEmail === o.schoolEmail && !emailsChanged && !(self && !me.isOwner) && (
                  <button class="btn" onClick={confirmAccess} disabled={busy} data-access-email-confirm>
                    Confirm {o.schoolEmail} for sign-in
                  </button>
                )}
                <SaveNote note={accessNote} />
              </div>
            </section>
          )}

          {canDeactivate && !self && (
            <section class="fields" data-access>
              <h3>Workspace access</h3>
              <div class="action-row">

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
            </section>
          )}

          {me.isOwner && !self && o.active && (
            <section class="fields" data-owner-controls>
              <h3>Owner controls</h3>
              <p class="small muted">Owners can add co-owners and transfer ownership. At least one owner must remain.</p>
              <div class="action-row">
                {!o.isOwner ? (
                  <>
                    <button
                      class="btn"
                      onClick={() =>
                        confirm({
                          title: 'Make co-owner',
                          body: `${o.name} becomes an owner and receives every permission.`,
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
                          body: `${o.name} becomes an owner and you stop being one. Your teams determine your permissions.`,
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
                        body: `${o.name} loses owner access. Their teams determine their permissions.`,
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
              </div>
            ),
          },
        ]
      : []),
  ];

  return (
    <PersonDrawer
      open
      compact
      dirty={dirty}
      saving={busy}
      onClose={onClose}
      id="profile"
      personKey={o.id}
      name={o.name}
      avatarUrl={o.avatarUrl}
      eyebrow={o.active ? 'officer' : 'ex-officer'}
      subtitle={[o.title, teamNames(o.subteams), o.pronouns].filter(Boolean).join(' · ') || 'No profile yet'}
      chips={
        <>
          {o.isOwner && <PeopleChip ghost>Owner</PeopleChip>}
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

/** Beside the officers only the name and the contact links have a column; the role and organization then sit under the name. */
const supportColumns = (open: (id: string) => void): Column<Contact>[] => [
  { key: 'name', label: 'Name', primary: true, title: (c) => c.name, render: (c) => <PersonCell id={c.id} name={c.name} sub={[c.role, c.org].filter(Boolean).join(' · ')} onOpen={() => open(c.id)} /> },
  { key: 'role', label: 'Role', width: '24%', hideUnder: 620, title: (c) => c.role || undefined, render: (c) => c.role || '—' },
  { key: 'org', label: 'Organization', width: '28%', hideUnder: 620, title: (c) => c.org || undefined, render: (c) => c.org || '—' },
  { key: 'contact', label: 'Contact', width: '92px', render: (c) => <ContactLinks email={c.email} linkedin={safeUrl(c.linkedin)} /> },
];

/** A Club Support Contact opened from Board Members: read-only here, edited on Contacts. */
function SupportDrawer({ contact, onClose }: { contact: Contact | null; onClose: () => void }) {
  if (!contact) return <PersonDrawer open={false} onClose={onClose} personKey="" name="" tabs={[]} />;
  const c = contact;
  const linkedin = safeUrl(c.linkedin);
  return (
    <PersonDrawer
      open
      compact
      onClose={onClose}
      personKey={c.id}
      name={c.name}
      eyebrow="club support contact"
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

function MyProfileDrawer({ open, onClose, onSaved }: { open: boolean; onClose: () => void; onSaved: () => void }) {
  const [data, setData] = useState<ProfileResponse | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [attempt, setAttempt] = useState(0);
  const [calendarTyped, setCalendarTyped] = useState(false);
  useEffect(() => {
    if (!open) return;
    const ctrl = new AbortController();
    setData(null);
    setError(null);
    api('profileGet', { signal: ctrl.signal }).then((data) => !ctrl.signal.aborted && setData(data), (error) => !ctrl.signal.aborted && setError(error));
    return () => ctrl.abort();
  }, [open, attempt]);
  const calendar = (
    <section class="own-profile-calendar" id="calendar">
      <h3>Calendar</h3>
      <CalendarInvitesPanel onTyped={setCalendarTyped} />
    </section>
  );
  return (
    <Drawer open={open} onClose={onClose} id="own-profile" title="My profile" size="lg" flush>
      {data
        ? <ProfileForm data={data} drawer={{ below: calendar, typed: calendarTyped }} onSaved={(r) => (setData(r), onSaved())} />
        : <DrawerBody>
            {error ? <ErrorState error={error} onRetry={() => setAttempt((n) => n + 1)} /> : <Loading rows={4} label="Loading your profile" />}
            {!!error && calendar}
          </DrawerBody>}
    </Drawer>
  );
}

// ─────────────────────────── page ───────────────────────────

export default function OfficersView({ me, section = 'directory', onInviteCount }: {
  me: CurrentUser;
  section?: 'directory' | 'invites';
  /** How many invites the Invites tab lists, for the tab's count. */
  onInviteCount?: (count: number) => void;
}) {
  const list = useApi('officersList');
  const teams = useApi('subteamsList');
  const canInvite = can(me, 'invite_officers');
  const canSync = can(me, 'approve_sign_in_changes');
  const invitesState = useApi('invitesList', {}, null, canInvite);
  const syncState = useApi('accessSyncStatus', {}, null, canSync);
  const sync = syncState.status === 'ready' ? syncState.data : null;
  const invites = invitesState.status === 'ready' ? invitesState.data : null;
  const loadInvites = invitesState.reload;
  useEffect(() => {
    if (invites) onInviteCount?.(recentInvites(invites.invites).length);
  }, [invites]);
  const [q, setQ] = useState('');
  const [team, setTeam] = useState('');
  const [sort, setSort] = useState<Sort<OfficerSort> | null>({ key: 'name', dir: 'asc' });
  const person = usePersonParam();
  // `?invite=new`, or the id of an invite to send again: in the address, so a search result, a
  // link or Back asks before it takes the form away.
  const search = useSearch();
  const inviting = search.get('invite');
  const [prefill, setPrefill] = useState<InvitePrefill | null>(null);
  useEffect(() => {
    if (!inviting || inviting === 'new') return setPrefill(null);
    if (prefill?.id === inviting) return; // sending it changes the list, not the form
    const i = invites?.invites.find((invite) => invite.id === inviting);
    if (i) setPrefill({ id: i.id, name: i.name, discordId: i.discordId, subteamIds: i.subteams.map((t) => t.id), schoolEmail: i.schoolEmail, personalEmail: i.personalEmail });
  }, [inviting, invites]);
  // After a reload on the form, it waits to hear whether the Discord bot is set up: it ticks that
  // way of sending when it opens.
  const invitesAsked = useRef(false);
  if (invitesState.status !== 'loading') invitesAsked.current = true;
  const inviteOpen = inviting === 'new' ? !prefill && invitesAsked.current : !!inviting && prefill?.id === inviting;
  // My profile is in the address too (`?profile=me`), over whatever panel it was opened from.
  const mine = search.get('profile') === 'me';
  const showMine = (show: boolean) => {
    if ((currentParams().get('profile') === 'me') === show) return; // the address already moved on
    const state = history.state; // the panel under it still closes with Back
    setParams({ profile: show ? 'me' : null }, { replace: true });
    history.replaceState(state, '', location.href);
  };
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
    supportAll.filter((c) => !team && (!needle || [c.name, c.org, c.role, c.email].some((v) => v.toLowerCase().includes(needle)))),
    sort?.key === 'name' ? sort : null,
    (c) => c.name,
  );

  if (list.status === 'loading') return <Loading rows={8} label="Loading officers" />;
  if (list.status === 'error') return <ErrorState error={list.error} onRetry={list.reload} />;
  if (teams.status === 'loading') return <Loading rows={3} label="Loading team permissions" />;
  if (teams.status === 'error') return <ErrorState error={teams.error} onRetry={teams.reload} />;
  const { subteams } = teams.data;
  const { canManage, signInAttention = [] } = list.data;
  const signInIssues: SignInIssue[] = [...signInAttention];
  if (canSync) {
    for (const officer of officers) {
      if (officer.active && officer.access?.state === 'removed_by_hand') {
        signInIssues.push({ kind: 'removed', userId: officer.id, name: officer.name });
      }
    }
  }
  const activeRows = sortOfficers(filtered.filter((o) => o.active), sort);
  const ex = sortOfficers(filtered.filter((o) => !o.active), sort);
  const active = officers.filter((o) => o.active).length;
  const current = officers.find((o) => o.id === person.personId) ?? null;
  const accessState = current?.access?.state;
  const syncOn = sync?.configured ?? (!!accessState && accessState !== 'sync_off');
  const syncPhase = !syncOn ? 'off'
    : sync?.paused || accessState === 'paused' ? 'paused'
    : (sync && !sync.started) || accessState === 'not_started' ? 'not_started'
    : sync?.held || accessState === 'held' ? 'held' : 'running';
  const currentSupport = current ? null : (supportAll.find((c) => c.id === person.personId) ?? null);
  const filtering = !!(q || team);
  const refresh = () => {
    list.reload();
    if (canInvite) loadInvites();
    if (canSync) syncState.reload();
  };
  const openInvite = () => setParams({ invite: 'new' });
  const clearFilters = () => {
    setQ('');
    setTeam('');
  };
  const sortHeader = (key: OfficerSort, title: string) => ({
    sortDirection: sort?.key === key ? (sort.dir === 'asc' ? 'ascending' as const : 'descending' as const) : 'none' as const,
    label: <button type="button" class="people-sort" data-dir={sort?.key === key ? sort.dir : undefined} onClick={() => setSort(nextSort(sort, key))}>
      {title}<Icon name={sort?.key === key ? 'chevron-down' : 'chevrons-up-down'} size={12} />
    </button>,
  });
  const columns: Column<Officer>[] = [
    { key: 'name', ...sortHeader('name', 'Name'), width: '22%', primary: true, title: displayName, render: (o) => (
      <span class="tidy-person-name">
        <PersonCell id={o.id} name={displayName(o)} avatarUrl={o.avatarUrl} sub={officerSummary(o)} onOpen={() => person.open(o.id)} />
        {o.isOwner ? <span class="muted small">Owner</span> : o.id === me.id && <span class="muted small">You</span>}
      </span>
    ) },
    { key: 'title', label: 'Title', width: '13%', title: (o) => o.title ?? undefined, render: (o) => o.title || '—' },
    { key: 'teams', label: 'Teams', width: '14%', hideUnder: 760, title: (o) => teamNames(o.subteams), render: (o) => <span data-cell="teams">{teamNames(o.subteams, '—')}</span> },
    ...(canManage ? [
      { key: 'email', label: 'Email', width: '18%', hideUnder: 620 as const, title: (o: Officer) => officerEmail(o) || undefined, render: (o: Officer) => {
        const email = officerEmail(o);
        return email ? <a class="tt-email" href={'mailto:' + email}>{email}</a> : <span class="muted">No school email</span>;
      } },
      { key: 'sign-in', label: 'Sign-in', width: '146px', phone: 'status' as const, render: (o: Officer) => <DirectorySignIn o={o} /> },
    ] : []),
    { key: 'since', ...sortHeader('since', 'Since'), width: '9%', hideUnder: 1000, render: (o) => o.startTerm ?? '—' },
    { key: 'contact', label: 'Contact', width: '12%', render: (o) => <ContactLinks email={officerEmail(o)} discordId={o.discordId} linkedin={safeUrl(o.linkedin)} /> },
  ];
  const groups = [
    { id: 'officers', label: 'Officers', rows: activeRows, empty: filtering ? 'No officers match.' : 'No officers yet.' },
    ...(canManage || ex.length ? [{ id: 'ex-officers', label: 'Former officers', rows: ex, empty: filtering ? 'No former officers match.' : 'No former officers.' }] : []),
  ];

  return (
    <div class="tidy tidy-people" data-officers>
      <PageActions>
        {canInvite && (
          <button type="button" class="btn btn--primary" data-open-invite onClick={openInvite}>
            <Icon name="plus" size={16} /><span>Invite officer</span>
          </button>
        )}
      </PageActions>
      {section === 'directory' && <SignInAttentionList items={signInIssues} onOpen={person.open} />}
      {canSync && section === 'directory' && <AccessSyncAttentionLine s={sync} />}
      {section === 'directory' && (
        <div class="officers-split-wrap">
          <div class="officers-split">
            <section class="tidy-people-card" data-people-card="officers" data-directory aria-label="Directory">
              <div class="tidy-people-tools">
                <Toolbar filters={{ id: 'officer-filters', controls: <>
                  <ToolbarSelect aria-label="Team" data-filter-set={team || undefined} value={team} onChange={(e) => setTeam(e.currentTarget.value)}>
                    <option value="">All teams</option>
                    {subteams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
                  </ToolbarSelect>
                  {filtering && <button type="button" class="linkish" onClick={clearFilters}>Clear filters</button>}
                </> }}>
                  <ToolbarSearch id="officer-search" label="Find a person" value={q} placeholder="Name, title or email" onInput={setQ} data={{ 'data-officer-search': '' }} />
                </Toolbar>
              </div>
              <DataTable<Officer> compact="people" caption="Board Members directory" rows={[]} groups={groups}
                columns={columns} rowKey={(o) => o.id}
                rowData={(o) => ({ 'data-person-row': o.id, 'data-officer': o.id })}
                onOpen={(o) => person.open(o.id)}
              />
              <p class="list-foot" data-officer-count>
                <span>{active} active {active === 1 ? 'officer' : 'officers'} · {subteams.length} {subteams.length === 1 ? 'team' : 'teams'}</span>
              </p>
            </section>
            <section class="tidy-people-card" data-people-card="support" data-section="club-support" aria-labelledby="support-title">
              <div class="support-head">
                <h2 id="support-title">Club support contacts <span class="tab-count">{support.length}</span></h2>
                <a href="/contacts?tab=support">Manage in Contacts</a>
              </div>
              {support.length ? (
                <DataTable<Contact> compact="people" caption="Club support contacts" rows={support} columns={supportColumns(person.open)} rowKey={(c) => c.id}
                  rowData={(c) => ({ 'data-person-row': c.id, 'data-support': c.id })} onOpen={(c) => person.open(c.id)} />
              ) : supportList.status === 'loading' ? <Loading label="Loading support contacts" />
                : supportList.status === 'error' ? <ErrorState error={supportList.error} onRetry={supportList.reload} />
                : <p class="support-none">{filtering ? 'No club support contacts match.' : <>Mark a club support contact in <a href="/contacts?tab=support">External Contacts</a>.</>}</p>}
            </section>
          </div>
        </div>
      )}

      {section === 'invites' && canInvite && invitesState.status === 'loading' && <Loading label="Loading invites" />}
      {section === 'invites' && canInvite && invitesState.status === 'error' && <ErrorState error={invitesState.error} onRetry={loadInvites} />}
      {section === 'invites' && canInvite && invites && (
        <InvitesSection
          me={me}
          invites={invites.invites}
          dmConfigured={invites.dmConfigured}
          onChanged={refresh}
          confirm={setConfirm}
          subteams={subteams}
          officers={officers}
          onResend={(i) => setParams({ invite: i.id })}
        />
      )}

      {currentSupport ? (
        <SupportDrawer contact={currentSupport} onClose={person.close} />
      ) : (
        <OfficerDrawer
          officer={section === 'directory' ? current : null}
          issues={signInIssues.filter((issue) => issue.userId === current?.id)}
          me={me}
          subteams={subteams}
          onClose={person.close}
          onChanged={refresh}
          confirm={setConfirm}
          onEditMine={() => showMine(true)}
          syncOn={syncOn}
          syncPhase={syncPhase}
        />
      )}
      {canInvite && (
        <InviteDialog
          me={me}
          open={inviteOpen}
          onClose={() => inviting && setParams({ invite: null }, { replace: true })}
          subteams={subteams}
          dmConfigured={invites?.dmConfigured ?? null}
          prefill={prefill}
          officers={officers}
          onSent={refresh}
        />
      )}
      <MyProfileDrawer
        open={mine}
        onClose={() => showMine(false)}
        onSaved={list.reload}
      />
      <ConfirmDialog c={confirm} onClose={() => setConfirm(null)} />
    </div>
  );
}
