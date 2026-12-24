import { useMemo, useState, type Dispatch, type StateUpdater } from 'preact/hooks';
import { api, fieldErrors } from '../../../lib/api/client';
import type { ClubSettings, SignInEmailResponse } from '../../../lib/contracts';
import { isEmail } from '../../../lib/profileRules';
import { timezoneOptions } from '../../../lib/timezone';
import { Field, describe } from '../../components/kit';
import { StepSection, type StepError } from '../../components/SetupShell';
import { type Loaded, startZone } from './steps';

const ORG_NAME_MAX = 80;

/** Step 1's fields: what is typed, what is wrong with it, and saving it. */
export function useOrganization({ data, setData, setBusy, setStepError }: {
  data: Loaded | null;
  setData: Dispatch<StateUpdater<Loaded | null>>;
  setBusy: (busy: boolean) => void;
  setStepError: (error: StepError | null) => void;
}) {
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [orgName, setOrgName] = useState('');
  const [place, setPlace] = useState('');
  const [zone, setZone] = useState('');
  const [signInEmail, setSignInEmail] = useState('');
  const zones = useMemo(timezoneOptions, []);

  /** A field's error goes away as soon as it is edited. */
  const edit = (field: string, set: (v: string) => void) => (e: { currentTarget: HTMLInputElement }) => {
    set(e.currentTarget.value);
    setErrors((cur) => (cur[field] ? { ...cur, [field]: '' } : cur));
  };

  // With verified Cloudflare sign-ins the address is already known; without, it is typed.
  const typeEmail = !!data && !(data.signIn.verified && data.signIn.email);
  const organizationDirty = () =>
    !!data && (orgName.trim() !== data.club.orgName || place.trim() !== (data.club.orgName ? data.club.location : '') || zone.trim() !== startZone(data.club) || (typeEmail && signInEmail.trim().toLowerCase() !== (data.signIn.email ?? '')));

  /** Validates and saves step 1. Resolves true once everything is saved. */
  const saveOrganization = async (): Promise<boolean> => {
    const errs: Record<string, string> = {};
    if (!orgName.trim()) errs.orgName = 'Enter the organization’s name.';
    if (!place.trim()) errs.location = 'Enter where the organization is based.';
    if (!zone.trim()) errs.clubTimezone = 'Choose a time zone.';
    if (typeEmail && !signInEmail.trim()) errs.signInEmail = 'Enter your school email: it is where your one-time code goes.';
    else if (typeEmail && !isEmail(signInEmail.trim())) errs.signInEmail = 'That isn’t an email address.';
    setErrors(errs);
    const first = ['orgName', 'location', 'clubTimezone', 'signInEmail'].find((k) => errs[k]);
    if (first) {
      document.getElementById(`org-${first}`)?.focus();
      return false;
    }
    setBusy(true);
    setStepError(null);
    try {
      // Links are left as they are: the server keeps any field this save leaves out.
      const club = await api('clubSettingsPut', { body: { orgName: orgName.trim(), location: place.trim(), clubTimezone: zone.trim() } });
      setData((d) => (d ? { ...d, club } : d));
      if (typeEmail && signInEmail.trim().toLowerCase() !== (data?.signIn.email ?? '')) {
        const signIn = await api('orgSetupSignInEmailPut', { body: { schoolEmail: signInEmail.trim().toLowerCase() } });
        setData((d) => (d ? { ...d, signIn } : d));
      }
      return true;
    } catch (e) {
      const raw = fieldErrors(e);
      // The server names the field schoolEmail; here it is "Your school email".
      const fe: Record<string, string> = raw.schoolEmail ? { ...raw, signInEmail: raw.schoolEmail } : raw;
      setErrors(fe);
      const bad = ['orgName', 'location', 'clubTimezone', 'signInEmail'].find((k) => fe[k]);
      if (bad) document.getElementById(`org-${bad}`)?.focus();
      else setStepError({ text: e instanceof Error ? e.message : 'These details could not be saved. Try again.' });
      return false;
    } finally {
      setBusy(false);
    }
  };

  /** The fields as saved: an Edit left by Back to review shows them again, not the abandoned entries. */
  const fill = (club: ClubSettings, signIn: SignInEmailResponse) => {
    setOrgName(club.orgName);
    setPlace(club.orgName ? club.location : '');
    setZone(startZone(club));
    setSignInEmail(signIn.email ?? '');
  };
  return { orgName, setOrgName, place, setPlace, zone, setZone, zones, signInEmail, setSignInEmail, errors, setErrors, edit, organizationDirty, saveOrganization, fill };
}

export function OrganizationStep({ org, signIn, busy, onNext }: { org: ReturnType<typeof useOrganization>; signIn: SignInEmailResponse; busy: boolean; onNext: () => void }) {
  const { orgName, setOrgName, place, setPlace, zone, setZone, zones, signInEmail, setSignInEmail, errors, edit } = org;
  return (
    <StepSection title="Organization details">
      <form class="onb-form" noValidate onSubmit={(e) => { e.preventDefault(); onNext(); }} data-org-form>
        <datalist id="iana-timezones">
          {zones.map((z) => (
            <option key={z} value={z} />
          ))}
        </datalist>
        <Field id="org-orgName" label={<>Organization name <span class="field-req">(required)</span></>} error={errors.orgName} hint="The name of your club or chapter, as it should appear on invitations.">
          <input {...describe('org-orgName', errors.orgName, true)} class="input" value={orgName} maxLength={ORG_NAME_MAX} autocomplete="organization" required aria-required="true" disabled={busy} onInput={edit('orgName', setOrgName)} />
        </Field>
        <div class="grid-fields">
          <Field id="org-location" label={<>Location <span class="field-req">(required)</span></>} error={errors.location} hint="The campus or city, as officers would write it.">
            <input {...describe('org-location', errors.location, true)} class="input" value={place} maxLength={200} autocomplete="off" required aria-required="true" disabled={busy} onInput={edit('location', setPlace)} />
          </Field>
          <Field id="org-clubTimezone" label={<>Time zone <span class="field-req">(required)</span></>} error={errors.clubTimezone} hint="Search by region or city, for example America/Chicago. Each officer can still choose their own.">
            <input {...describe('org-clubTimezone', errors.clubTimezone, true)} class="input" list="iana-timezones" value={zone} autocomplete="off" required aria-required="true" disabled={busy} onInput={edit('clubTimezone', setZone)} />
          </Field>
        </div>
        {signIn.verified && signIn.email ? (
          <Field
            id="org-signInEmail"
            label="Your school email"
            hint="This is the address you signed in with, and your sign-in email: you will receive a one-time code at this address each time you sign in. As an owner you can change it, or sign in with a personal email instead, on your own record on the Officers page."
          >
            <input id="org-signInEmail" aria-describedby="org-signInEmail-hint" class="input" type="email" value={signIn.email} readOnly data-org-sign-in-email="verified" />
          </Field>
        ) : (
          <Field
            id="org-signInEmail"
            label={<>Your school email <span class="field-req">(required)</span></>}
            error={errors.signInEmail}
            hint={
              signIn.verified
                ? 'The dashboard could not take this from your Cloudflare sign-in. Enter the school address you signed in with: it is your sign-in email, and you will receive a one-time code there each time you sign in.'
                : 'Your school email is your sign-in email: you will receive a one-time code at this address each time you sign in. Enter the address Cloudflare sent your code to.'
            }
          >
            <input {...describe('org-signInEmail', errors.signInEmail, true)} class="input" type="email" required aria-required="true" value={signInEmail} maxLength={254} autocomplete="email" disabled={busy} onInput={edit('signInEmail', setSignInEmail)} data-org-sign-in-email="typed" />
          </Field>
        )}
        {/* Enter in a field continues, like the button below. */}
        <button type="submit" class="visually-hidden" tabIndex={-1} aria-hidden="true">
          Continue
        </button>
      </form>
    </StepSection>
  );
}
