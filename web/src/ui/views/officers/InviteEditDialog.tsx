import { useEffect, useState } from 'preact/hooks';
import { api, fieldErrors } from '../../../lib/api/client';
import type { Invite, Officer, Team } from '../../../lib/contracts';
import { PERSONAL_EMAIL_LABEL, SCHOOL_EMAIL_LABEL, SCHOOL_EMAIL_REQUIRED, USE_PERSONAL_HELP, USE_PERSONAL_LABEL, normalizeAccessEmail } from '../../../lib/accessEmail';
import type { CurrentUser } from '../../../lib/session';
import { teamAssignmentReason } from '../../../lib/teamPermissions';
import { isEmail } from '../../../lib/profileRules';
import { EmailInUse } from '../../components/EmailInUse';
import { FootError } from '../../components/FormNote';
import { Drawer, DrawerBody, DrawerFoot, useDrawerForm } from '../../components/Drawer';
import { sameTeamIds, TeamPicker } from '../../components/TeamPicker';
import { errText, showRefused } from './errors';
import { officersWithEmail } from './InviteDialog';

/** Fix the name or teams of an invite before setup is finished (an invitee's correction). */
export function InviteEditDialog({ me, invite, subteams, officers, onClose, onSaved }: { me: CurrentUser; invite: Invite | null; subteams: Team[]; officers: Officer[]; onClose: () => void; onSaved: (i: Invite) => void }) {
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
            <TeamPicker chips id="inv-edit-team" teams={subteams} blockedReason={(team) => invite?.subteams.some(({ id }) => id === team.id) ? undefined : teamAssignmentReason(me, team)} value={subteamIds} error={errors.subteamIds} onChange={setSubteamIds} />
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

function InviteEditFooter({ dirty, busy, error }: { dirty: boolean; busy: boolean; error: string | null }) {
  const { close } = useDrawerForm(dirty, busy);
  return <DrawerFoot>
    {error ? <FootError>{error}</FootError> : <span class="drawer-foot-note" />}
    <button class="btn" type="button" disabled={busy} onClick={close}>Cancel</button>
    <button class="btn btn--primary" type="submit" disabled={busy} data-invite-edit-save>{busy ? 'Saving…' : 'Save details'}</button>
  </DrawerFoot>;
}
