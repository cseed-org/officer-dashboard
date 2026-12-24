import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { api, fieldErrors } from '../../../lib/api/client';
import type { DMResult, InviteResponse, Officer, Team } from '../../../lib/contracts';
import { PERSONAL_EMAIL_HELP, PERSONAL_EMAIL_LABEL, SCHOOL_EMAIL_HELP, SCHOOL_EMAIL_LABEL, SCHOOL_EMAIL_REQUIRED, inviteCodeNotice, normalizeAccessEmail } from '../../../lib/accessEmail';
import { copyText } from '../../../lib/clipboard';
import type { CurrentUser } from '../../../lib/session';
import { teamAssignmentReason } from '../../../lib/teamPermissions';
import { fmtDate, fmtDateTime } from '../../../lib/format';
import { isEmail } from '../../../lib/profileRules';
import { EmailInUse } from '../../components/EmailInUse';
import { Fold, Folds } from '../../components/Fold';
import { FootError } from '../../components/FormNote';
import { Drawer, DrawerBody, DrawerFoot, useDrawerForm } from '../../components/Drawer';
import { focusTeamPicker, TeamPicker } from '../../components/TeamPicker';
import { errText, showRefused } from './errors';
import './invite-dialog.css';

function DMStatus({ dm }: { dm: DMResult }) {
  if (dm.status === 'sent')
    return (
      <div class="invite-status invite-status--sent" role="status" data-dm-status="sent">
        <span class="invite-status-text">DM sent ✓</span>
        <time dateTime={dm.sentAt ?? undefined}>{fmtDateTime(dm.sentAt)}</time>
      </div>
    );
  if (dm.status === 'skipped') return null;
  return (
    <div class={`invite-status${dm.status === 'failed' ? ' invite-status--failed' : ''}`} role={dm.status === 'failed' ? 'alert' : 'status'} data-dm-status={dm.status}>
      <span class="invite-status-text">{dm.message ?? 'Discord couldn’t deliver the invite.'} Copy the link below instead.</span>
    </div>
  );
}

export function InviteLink({ link }: { link: string }) {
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

export interface InvitePrefill {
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
              error={errors.subteamIds}
              onChange={setSubteamIds}
            />
            <fieldset class="fieldset" disabled={!!result} aria-describedby="inv-method-hint">
              <legend class="field-label">How to send</legend>
              <div class="invite-delivery">
                <label class="choice">
                  <input type="checkbox" checked={dm} disabled={!dmConfigured} onChange={(e) => setDm((e.target as HTMLInputElement).checked)} data-invite-dm />
                  <span class="choice-title">Discord message</span>
                  <span class="choice-sub">{dmConfigured === null ? 'Couldn’t check the Discord bot. Reload to check again.' : dmConfigured ? 'The Discord bot sends the invitation link as a direct message.' : 'Not available: no Discord bot token is saved.'}</span>
                </label>
                <label class="choice">
                  <input type="checkbox" checked={link} onChange={(e) => setLink((e.target as HTMLInputElement).checked)} data-invite-copy />
                  <span class="choice-title">Copy link</span>
                  <span class="choice-sub">You receive the invitation link and send it yourself.</span>
                </label>
              </div>
              <p class="field-hint" id="inv-method-hint">
                {dmConfigured && 'Select one or both. '}Only this Discord account can use the invitation.{error && ` ${LINK_DAYS}`}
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
          {!result && <button class="btn btn--primary" type="submit" disabled={busy} data-send-invite>{dm ? (busy ? 'Sending…' : 'Send invitation') : busy ? 'Creating…' : 'Create link'}</button>}
        </InviteFooter>
      </form>
    </Drawer>
  );
}

const LINK_DAYS = 'The link works for 7 days.';

function InviteFooter({ dirty, busy, submitted, error, children }: { dirty: boolean; busy: boolean; submitted: boolean; error: string | null; children: ComponentChildren }) {
  const { close } = useDrawerForm(dirty, busy);
  return <DrawerFoot>
    {error ? <FootError>{error}</FootError> : <p class="drawer-foot-note">{LINK_DAYS}</p>}
    <button class="btn" type="button" disabled={busy} onClick={close}>{submitted ? 'Done' : 'Cancel'}</button>
    {children}
  </DrawerFoot>;
}

/** Officers, other than this Discord account, whose record already has the address. */
export function officersWithEmail(officers: Officer[], email: string, discordId: string) {
  const typed = normalizeAccessEmail(email);
  if (!typed) return [];
  return officers.flatMap((o) => {
    const as = normalizeAccessEmail(o.schoolEmail ?? '') === typed ? 'their school email' : normalizeAccessEmail(o.personalEmail ?? '') === typed ? 'their personal email' : null;
    return as && o.discordId !== discordId.trim() ? [{ id: o.id, name: o.name, href: `/officers?person=${encodeURIComponent(o.id)}`, as }] : [];
  });
}
