import { useEffect, useImperativeHandle, useRef, useState } from 'preact/hooks';
import type { ComponentChildren, Ref } from 'preact';
import { api, ApiCallError, fieldErrors } from '../../lib/api/client';
import type { MyProfile, Permission, ProfileResponse, ProfileUpsertRequest, SubteamOption } from '../../lib/contracts';
import { useApi } from '../../lib/api/useApi';
import { pad } from '../../lib/calendar';
import { isEmail, isGradMonth, isLinkedIn, PROFILE_MAX } from '../../lib/profileRules';
import { OWN_SIGN_IN_EMAIL_NOTE, OWN_SIGN_IN_EMAIL_UNSET, OWNER_SIGN_IN_EMAIL_NOTE, OWNER_SIGN_IN_EMAIL_UNSET } from '../../lib/accessEmail';
import { useMe } from '../../lib/session';
import { teamAssignmentReason } from '../../lib/teamPermissions';
import { useSettingsForm } from '../settings/form';
import { DrawerBody, DrawerFoot, useDrawerForm } from '../components/Drawer';
import { FootError } from '../components/FormNote';
import { sameTeamIds, teamNames, TeamPicker, focusTeamPicker } from '../components/TeamPicker';

const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
const DAYS_IN = [31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];

type Values = Record<
  'phone' | 'month' | 'day' | 'preferredName' | 'pronouns' | 'personalEmail' | 'schoolEmail' | 'gradDate' | 'title' | 'linkedin',
  string
>;

/**
 * The emails live on the account, so they are known before the first save: an invite
 * carries them, and onboarding shows them instead of asking again.
 */
function initial(p: MyProfile | null, emails?: ProfileResponse['emails']): Values {
  const [m, d] = (p?.birthday ?? '').split('-');
  return {
    phone: p?.phone ?? '',
    month: m ?? '',
    day: d ?? '',
    preferredName: p?.preferredName ?? '',
    pronouns: p?.pronouns ?? '',
    personalEmail: emails?.personalEmail ?? p?.personalEmail ?? '',
    schoolEmail: emails?.schoolEmail ?? p?.schoolEmail ?? '',
    gradDate: p?.gradDate ?? '',
    title: p?.title ?? '',
    linkedin: p?.linkedin ?? '',
  };
}

const OPTIONAL = ['preferredName', 'pronouns', 'personalEmail', 'schoolEmail', 'gradDate', 'title', 'linkedin'] as const;

/** The intake form shows the profile in three stages; Settings shows all of it (no section). */
export type ProfileSection = 'basics' | 'about' | 'role';
const SECTION_FIELDS: Record<ProfileSection, string[]> = {
  basics: ['phone', 'birthday', 'subteamIds'],
  about: ['preferredName', 'pronouns', 'personalEmail', 'schoolEmail'],
  role: ['title', 'gradDate', 'linkedin'],
};

/** Where an error of another stage is corrected, in the words on the screen. */
const SECTION_NAME: Record<ProfileSection, string> = { basics: 'Details', about: 'About you', role: 'Your role' };
const FIELD_NAME: Record<string, string> = {
  phone: 'Phone',
  birthday: 'Birthday',
  subteamIds: 'Teams',
  preferredName: 'Preferred name',
  pronouns: 'Pronouns',
  personalEmail: 'Personal email',
  schoolEmail: 'School email',
  title: 'Title',
  gradDate: 'Graduation date',
  linkedin: 'LinkedIn',
};

const MAX: Partial<Record<keyof Values, number>> = PROFILE_MAX;

/** Client checks with the same copy as the server, so errors read the same either way. */
function check(v: Values, teamIds: string[], needsSubteam: boolean, section?: ProfileSection): Record<string, string> {
  const e: Record<string, string> = {};
  const digits = v.phone.replace(/\D/g, '').length;
  if (!v.phone.trim()) e.phone = 'Enter your phone number';
  else if (!/^[+0-9 ().-]+$/.test(v.phone.trim()) || digits < 7 || digits > 15) e.phone = 'Enter a phone number with at least 7 digits';
  if (!v.month || !v.day) e.birthday = 'Choose the month and day of your birthday';
  else if (+v.day > DAYS_IN[+v.month - 1]!) e.birthday = `${MONTHS[+v.month - 1]} has only ${DAYS_IN[+v.month - 1]} days`;
  if (v.personalEmail && !isEmail(v.personalEmail.trim())) e.personalEmail = 'Enter a valid email, like you@example.org';
  if (v.schoolEmail && !isEmail(v.schoolEmail.trim())) e.schoolEmail = 'Enter a valid email, like you@school.edu';
  if (v.gradDate.trim() && !isGradMonth(v.gradDate.trim())) e.gradDate = 'Enter a month, like 2028-05';
  if (v.linkedin.trim() && !isLinkedIn(v.linkedin.trim())) e.linkedin = 'Use your https://linkedin.com/in/… address';
  if (needsSubteam && teamIds.length === 0) e.subteamIds = 'Choose at least one team';
  if (!section) return e;
  // A stage only reports its own fields; earlier stages were saved when they were left.
  return Object.fromEntries(Object.entries(e).filter(([k]) => SECTION_FIELDS[section].includes(k)));
}

export interface ProfileFormHandle {
  /** Validates and saves. Resolves true on success. */
  submit: () => Promise<boolean>;
  /** True when the entries differ from what was last saved. */
  dirty: () => boolean;
}

/**
 * Required: phone and birthday (month and day only). Errors are inline under each field.
 */
export function ProfileForm({
  data,
  onSaved,
  handle,
  section,
  onSection,
  drawer,
}: {
  data: ProfileResponse;
  onSaved?: (r: ProfileResponse) => void;
  handle?: Ref<ProfileFormHandle>;
  /** Intake only: show one stage of the form. The other stages stay mounted, so nothing typed is lost. */
  section?: ProfileSection;
  /** Intake only: shows another stage, where an error has to be corrected. */
  onSection?: (section: ProfileSection) => void;
  /**
   * My profile, a `flush` Drawer: the Tidy fields, the buttons in its footer, and leaving asks
   * first. `below` scrolls under the form; `typed` says something unsaved is typed there too.
   */
  drawer?: { below: ComponentChildren; typed: boolean };
}) {
  const [v, setV] = useState<Values>(() => initial(data.profile, data.emails));
  const savedValues = useRef<Values>(initial(data.profile, data.emails));
  // Whichever email is their sign-in email is shown read-only: only an admin changes it.
  // It stays read-only while they have none yet: an admin, not the person, sets it.
  const lockedEmail: 'schoolEmail' | 'personalEmail' | null = data.emails?.locked === 'personal' ? 'personalEmail' : data.emails ? 'schoolEmail' : null;
  // Owners change their own sign-in email (on their record on the Officers page); anyone else asks an admin.
  const me = useMe();
  const owner = me.status === 'ready' && me.user.isOwner;
  const lockNote = data.emails?.signInUses ? (owner ? OWNER_SIGN_IN_EMAIL_NOTE : OWN_SIGN_IN_EMAIL_NOTE) : owner ? OWNER_SIGN_IN_EMAIL_UNSET : OWN_SIGN_IN_EMAIL_UNSET;
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string | null>(null);
  const [elsewhere, setElsewhere] = useState<ProfileSection | null>(null);
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const needsSubteam = !data.subteamLocked;
  const startTeams = () => (data.profile?.subteams.length ? data.profile.subteams : data.defaultSubteams).map((t) => t.id);
  const [teamIds, setTeamIds] = useState<string[]>(startTeams);
  const savedTeams = useRef<string[]>(startTeams());
  const subteamName = teamNames(data.profile?.subteams.length ? data.profile.subteams : data.defaultSubteams) || null;
  // The server refuses a team carrying any permission the person lacks (as for invites and add
  // officer); the profile's team list names only the design switch, so read each team's permissions.
  // Until that list (and the account) has loaded, the picker is disabled: a team ticked before
  // its permissions are known could turn out to be one the server refuses.
  const teamList = useApi('subteamsList', {}, null, needsSubteam && me.status === 'ready' && !owner);
  const teamsLoading = needsSubteam && !owner && teamList.status === 'loading';
  const teamPermissions = (team: SubteamOption): readonly Permission[] =>
    (teamList.status === 'ready' ? teamList.data.subteams.find(({ id }) => id === team.id)?.permissions : undefined) ?? (team.handlesDesign ? ['handles_design'] : []);
  const teamBlocked = (team: SubteamOption): string | undefined => {
    if (teamsLoading || savedTeams.current.includes(team.id)) return undefined;
    if (!owner && teamList.status === 'error') return 'Couldn’t load this team’s permissions. Reload the page to choose it.';
    return teamAssignmentReason(me.status === 'ready' ? me.user : null, { permissions: teamPermissions(team) });
  };
  // A ticked team that turns out not to be assignable is unticked, with the reason, rather than
  // left checked behind a disabled box that every Save would send and the server refuse.
  const [teamNote, setTeamNote] = useState<string | null>(null);
  const unassignable = teamsLoading ? [] : data.subteams.filter((team) => teamIds.includes(team.id) && teamBlocked(team));
  const unassignableKey = unassignable.map((team) => team.id).join();
  useEffect(() => {
    if (!unassignable.length) return;
    const drop = unassignable.map((team) => team.id);
    setTeamIds((ids) => ids.filter((id) => !drop.includes(id)));
    setTeamNote(unassignable.map((team) => `Unticked ${team.name}: ${teamBlocked(team)}`).join(' '));
  }, [unassignableKey]);

  const dirty = () => (Object.keys(v) as (keyof Values)[]).some((k) => v[k].trim() !== savedValues.current[k].trim()) || !sameTeamIds(teamIds, savedTeams.current);
  const { bar, props: formProps } = useSettingsForm(dirty(), busy);
  const form = formProps.ref;

  const set = (k: keyof Values) => (e: Event) => {
    const val = (e.target as HTMLInputElement).value;
    setV((o) => ({ ...o, [k]: val }));
    setSaved(false);
    const ek = k === 'month' || k === 'day' ? 'birthday' : k;
    if (errors[ek]) setErrors(({ [ek]: _, ...rest }) => rest);
  };

  const focusFirst = (errs: Record<string, string>) => {
    const order = ['phone', 'birthday', 'subteamIds', ...OPTIONAL];
    const first = order.find((k) => errs[k]);
    if (!first) return;
    requestAnimationFrame(() => (first === 'subteamIds' ? focusTeamPicker('pf-subteamIds') : form.current?.querySelector<HTMLElement>(`#pf-${first === 'birthday' ? 'month' : first}`)?.focus()));
  };

  const submit = async (): Promise<boolean> => {
    const errs = check(v, teamIds, needsSubteam, section);
    setErrors(errs);
    setFormError(null);
    setElsewhere(null);
    if (Object.keys(errs).length) {
      focusFirst(errs);
      return false;
    }
    const opt = (s: string) => (s.trim() ? s.trim() : null);
    const body: ProfileUpsertRequest = {
      phone: v.phone.trim(),
      birthday: `${pad(+v.month)}-${pad(+v.day)}`,
      preferredName: opt(v.preferredName),
      pronouns: opt(v.pronouns),
      // The locked one is left out, which keeps it.
      ...(lockedEmail === 'personalEmail' ? {} : { personalEmail: opt(v.personalEmail) }),
      ...(lockedEmail === 'schoolEmail' ? {} : { schoolEmail: opt(v.schoolEmail) }),
      gradDate: opt(v.gradDate),
      title: opt(v.title),
      linkedin: opt(v.linkedin),
      ...(needsSubteam ? { subteamIds: teamIds } : {}),
    };
    setBusy(true);
    try {
      const r = await api('profilePut', { body });
      savedValues.current = v;
      savedTeams.current = teamIds;
      setSaved(true);
      onSaved?.(r);
      return true;
    } catch (e) {
      const fe = fieldErrors(e);
      if (Object.keys(fe).length) {
        setErrors(fe);
        const hidden = section && Object.keys(fe).filter((field) => !SECTION_FIELDS[section].includes(field));
        if (hidden && hidden.length) {
          setFormError(hidden.map((field) => (FIELD_NAME[field] ? `${FIELD_NAME[field]}: ${fe[field]}` : fe[field])).join('. ') + '.');
          setElsewhere((Object.keys(SECTION_FIELDS) as ProfileSection[]).find((s) => SECTION_FIELDS[s].includes(hidden[0]!)) ?? null);
        }
        focusFirst(fe);
      } else setFormError(e instanceof ApiCallError ? e.message : 'We couldn’t save your profile. Your entries are still here. Try again.');
      return false;
    } finally {
      setBusy(false);
    }
  };
  useImperativeHandle(handle as Ref<ProfileFormHandle>, () => ({ submit, dirty }), [v, teamIds, needsSubteam, section]);

  const desc = (id: string, hint = false) => {
    const ids = [hint && `pf-${id}-hint`, errors[id] && `pf-${id}-error`].filter(Boolean).join(' ');
    return { 'aria-invalid': errors[id] ? true : undefined, 'aria-describedby': ids || undefined };
  };
  const err = (id: string) =>
    errors[id] ? (
      <p class="field-error" id={`pf-${id}-error`}>
        {errors[id]}
      </p>
    ) : null;
  const text = (id: keyof Values, label: string, type = 'text', auto = 'off', cls = '') => {
    const locked = id === lockedEmail;
    return (
      <div class={`field ${cls}`}>
        <label class="field-label" for={`pf-${id}`}>
          {label}
        </label>
        <input
          class="input"
          id={`pf-${id}`}
          type={type as 'text'}
          autocomplete={auto}
          maxLength={MAX[id]}
          value={v[id]}
          readOnly={locked}
          aria-readonly={locked ? 'true' : undefined}
          onInput={set(id)}
          {...desc(id, locked)}
          {...(locked ? { 'data-sign-in-email-locked': '' } : {})}
        />
        {locked && (
          <p class="field-hint" id={`pf-${id}-hint`}>
            {lockNote}
          </p>
        )}
        {err(id)}
      </div>
    );
  };
  const errorCount = Object.keys(errors).length;
  const maxDay = v.month ? DAYS_IN[+v.month - 1]! : 31;

  const aboutFields = (
    <>
      {text('preferredName', 'Preferred name', 'text', 'nickname')}
      {text('pronouns', 'Pronouns')}
      {text('schoolEmail', 'School email', 'email', 'email')}
      {text('personalEmail', 'Personal email', 'email', 'email')}
    </>
  );
  const graduationField = (
    <div class={section || drawer ? 'field' : 'field field--sm'}>
      <label class="field-label" for="pf-gradDate">
        Graduation date
      </label>
      <input class="input" id="pf-gradDate" type="month" placeholder="2028-05" maxLength={7} value={v.gradDate} onInput={set('gradDate')} {...desc('gradDate', true)} />
      <p class="field-hint" id="pf-gradDate-hint">
        Month and year, like 2028-05.
      </p>
      {err('gradDate')}
    </div>
  );
  const roleFields = (
    <>
      {text('title', 'Title', 'text', 'organization-title')}
      {graduationField}
      {text('linkedin', 'LinkedIn', 'url', 'url')}
    </>
  );

  const startTerm = data.profile?.startTerm && (
    <p class="field-hint" data-start-term>
      Start term: {data.profile.startTerm}. Set automatically when you joined; changing it requires the “Edit officers” permission.
    </p>
  );
  const formNode = (
    <form
      {...formProps}
      id={drawer ? DRAWER_FORM : undefined}
      class={section ? 'onb-form' : drawer ? 'fields' : 'stack'}
      noValidate
      data-profile-form
      onSubmit={(e) => {
        e.preventDefault();
        submit();
      }}
    >
      {errorCount >= 2 && (
        <p class="notice notice--negative" role="alert">
          {errorCount} fields need attention.
        </p>
      )}
      <div class={section ? 'grid-fields' : drawer ? 'fields' : 'form-section'} hidden={!!section && section !== 'basics'}>
        {!section && !drawer && <h3>Contact and basics</h3>}
        <div class={section ? 'form-contents' : drawer ? 'fields-2' : 'form-row form-row--basics'}>
          <div class={section || drawer ? 'field' : 'field field--md'}>
            <label class="field-label" for="pf-phone">
              Phone <span class="field-req">(required)</span>
            </label>
            <input class="input" id="pf-phone" type="tel" autocomplete="tel" maxLength={MAX.phone} value={v.phone} onInput={set('phone')} required {...desc('phone', true)} />
            <p class="field-hint" id="pf-phone-hint">
              Visible to people with the “Edit officers” permission.
            </p>
            {err('phone')}
          </div>
          <fieldset class="field" style="border:0;padding:0;margin:0;min-width:0">
            <legend class="field-label">
              Birthday <span class="field-req">(required)</span>
            </legend>
            <div class={section || drawer ? undefined : 'form-row form-row--birthday'} style={section || drawer ? 'display:grid;grid-template-columns:minmax(0,1.4fr) minmax(0,1fr);gap:8px' : undefined}>
              <label class="visually-hidden" for="pf-month">
                Birthday month
              </label>
              <select class="select" id="pf-month" autocomplete="bday-month" value={v.month} onChange={set('month')} {...desc('birthday', true)}>
                <option value="">Month</option>
                {MONTHS.map((m, i) => (
                  <option key={m} value={pad(i + 1)}>
                    {m}
                  </option>
                ))}
              </select>
              <label class="visually-hidden" for="pf-day">
                Birthday day
              </label>
              <select class="select" id="pf-day" autocomplete="bday-day" value={v.day} onChange={set('day')} {...desc('birthday', true)}>
                <option value="">Day</option>
                {Array.from({ length: maxDay }, (_, i) => (
                  <option key={i} value={pad(i + 1)}>
                    {i + 1}
                  </option>
                ))}
              </select>
            </div>
            <p class="field-hint" id="pf-birthday-hint">
              Month and day only; the year is not collected. Visible to all officers.
            </p>
            {err('birthday')}
          </fieldset>
        </div>
        {needsSubteam && (
          <TeamPicker
            id="pf-subteamIds"
            columns={!section && !drawer}
            chips={!!drawer}
            label={<>Teams <span class="field-req">(required)</span></>}
            teams={data.subteams}
            value={teamIds}
            blockedReason={teamBlocked}
            disabled={teamsLoading}
            error={errors.subteamIds}
            hint={teamsLoading ? 'Loading teams…' : 'Select every team you belong to. At least one team is required.'}
            onChange={(ids) => {
              setTeamIds(ids);
              setTeamNote(null);
              setSaved(false);
              if (errors.subteamIds) setErrors(({ subteamIds: _, ...rest }) => rest);
            }}
          />
        )}
        {needsSubteam && teamNote && (
          <p class="small muted" role="status" data-team-note>
            {teamNote}
          </p>
        )}
      </div>
      {section ? (
        <>
          <div class="grid-fields" hidden={section !== 'about'}>
            {aboutFields}
          </div>
          <div class="grid-fields" hidden={section !== 'role'}>
            {roleFields}
          </div>
        </>
      ) : drawer ? (
        <>
          <div class="fields-2">
            {text('preferredName', 'Preferred name', 'text', 'nickname')}
            {text('pronouns', 'Pronouns')}
            {text('schoolEmail', 'School email', 'email', 'email')}
            {text('personalEmail', 'Personal email', 'email', 'email')}
            {text('title', 'Title', 'text', 'organization-title')}
            {graduationField}
          </div>
          {text('linkedin', 'LinkedIn', 'url', 'url')}
          {startTerm}
        </>
      ) : (
        <div class="form-section">
          <h3>About you</h3>
          <div class="form-row">
            {text('preferredName', 'Preferred name', 'text', 'nickname')}
            {text('pronouns', 'Pronouns')}
            {text('title', 'Title', 'text', 'organization-title')}
            {graduationField}
            {text('schoolEmail', 'School email', 'email', 'email')}
            {text('personalEmail', 'Personal email', 'email', 'email')}
            {text('linkedin', 'LinkedIn', 'url', 'url')}
          </div>
        </div>
      )}
      <p class="field-hint" hidden={(!!section && section !== 'basics') || (bar && needsSubteam)}>
        {needsSubteam || !subteamName ? 'Name and Discord come from your account.' : `Name, Discord and teams (${subteamName}) come from your invitation or an officer who can edit your profile.`}
      </p>
      {formError && !drawer && (
        <p class="notice notice--negative" role="alert">
          {formError}
          {onSection && elsewhere && elsewhere !== section && (
            <>
              {' '}
              <button
                class="btn btn--small"
                type="button"
                onClick={() => {
                  setFormError(null);
                  onSection(elsewhere);
                }}
              >
                Go to {SECTION_NAME[elsewhere]}
              </button>
            </>
          )}
        </p>
      )}
    </form>
  );
  if (!drawer) return formNode;
  return (
    <>
      <DrawerBody inert={busy}>
        {formNode}
        {drawer.below}
      </DrawerBody>
      <ProfileFoot dirty={dirty()} typedBelow={drawer.typed} busy={busy} saved={saved} error={formError} />
    </>
  );
}

const DRAWER_FORM = 'own-profile-form';

function ProfileFoot({ dirty, typedBelow, busy, saved, error }: { dirty: boolean; typedBelow: boolean; busy: boolean; saved: boolean; error: string | null }) {
  const { close } = useDrawerForm(dirty || typedBelow, busy);
  return (
    <DrawerFoot>
      {error ? <FootError>{error}</FootError> : <p class="drawer-foot-note" role="status">{saved && !dirty ? 'Saved ✓' : ''}</p>}
      <button class="btn" type="button" disabled={busy} onClick={close}>{saved && !dirty && !typedBelow ? 'Done' : 'Cancel'}</button>
      <button class="btn btn--primary" type="submit" form={DRAWER_FORM} disabled={busy}>{busy ? 'Saving…' : 'Save profile'}</button>
    </DrawerFoot>
  );
}
