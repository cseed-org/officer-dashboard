import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { api, ApiCallError, fieldErrors } from '../../lib/api/client';
import type { ClubSettings, CurrentUser, SignInEmailResponse, SubteamOption, Team } from '../../lib/contracts';
import { clearCachedRole } from '../../lib/session';
import { browserTimezone, timezoneOptions } from '../../lib/timezone';
import { Field, describe } from '../components/kit';
import { LogoImages } from '../onboarding/LogoMark';
import { markGreetingSignedOut } from '../views/home/browserGreeting';
import { InviteDialog } from '../views/OfficersView';
import { SignInListSetup } from '../views/AccessSyncPanel';
import { TeamsPanel } from '../views/TeamsPanel';
import { SetupChecklist } from './SetupPage';

/**
 * Organization setup: the one-time setup of a new install, for leadership. Name the
 * organization, create its teams, review the install, finish, then invite the first officers.
 * Finishing happens at the end of the review, because the server refuses invites until then;
 * after it, the invite step is shown once and the owner goes on to their own onboarding.
 * Everything here stays editable in Settings afterwards.
 */
const NAMES = ['Organization', 'Teams', 'Review', 'Invite'];
const TOTAL = NAMES.length;
const STEP_KEY = 'cseed-org-setup-step';
const ORG_NAME_MAX = 80;

type Loaded = { user: CurrentUser; onboarding: boolean; club: ClubSettings; signIn: SignInEmailResponse };
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

/** The step to resume at (a Google connection in Review leaves the page and comes back). */
function savedStep(): number {
  try {
    const s = Number(sessionStorage.getItem(STEP_KEY));
    return s >= 1 && s <= 3 ? s : 1;
  } catch {
    return 1;
  }
}
function rememberStep(step: number | null) {
  try {
    if (step && step <= 3) sessionStorage.setItem(STEP_KEY, String(step));
    else sessionStorage.removeItem(STEP_KEY);
  } catch {
    /* storage blocked: setup restarts at step 1 */
  }
}

export default function OrgSetupPage() {
  const [data, setData] = useState<Loaded | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [step, setStep] = useState(1);
  const [dir, setDir] = useState<1 | -1>(1);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [errors, setErrors] = useState<Record<string, string>>({});
  // Step 1.
  const [orgName, setOrgName] = useState('');
  const [place, setPlace] = useState('');
  const [zone, setZone] = useState('');
  const [signInEmail, setSignInEmail] = useState('');
  const zones = useMemo(timezoneOptions, []);
  // Step 2.
  const [teams, setTeams] = useState<Team[]>([]);
  // Step 4.
  const [inviting, setInviting] = useState(false);
  const [invites, setInvites] = useState<{ dmConfigured: boolean | null }>({ dmConfigured: null });
  const [sent, setSent] = useState(0);
  const titleRef = useRef<HTMLHeadingElement>(null);
  const focusNext = useRef(false);

  const load = () => {
    setLoadError(null);
    Promise.all([api('me'), api('clubSettingsGet')]).then(async ([me, club]) => {
      // Only leadership sets the organization up, and only once: afterwards this page is Home.
      if (me.user.role !== 'leadership' || !me.orgSetupRequired) {
        rememberStep(null);
        location.replace('/');
        return;
      }
      // Leadership's own sign-in email: read from their Cloudflare sign-in when the server
      // verifies it, typed here otherwise.
      const signIn = await api('orgSetupSignInEmail');
      setSignInEmail(signIn.email ?? '');
      setData({ user: me.user, onboarding: !!me.onboarding, club, signIn });
      // A new install has no name yet, and its location and time zone are placeholders: start
      // those from this device instead of asking leadership to correct someone else's.
      const fresh = !club.orgName;
      setOrgName(club.orgName);
      setPlace(fresh ? '' : club.location);
      setZone(fresh ? browserTimezone() || club.clubTimezone : club.clubTimezone);
      setStep(fresh ? 1 : savedStep());
    }, setLoadError);
  };
  useEffect(load, []);

  useEffect(() => {
    if (!focusNext.current) return;
    focusNext.current = false;
    titleRef.current?.focus();
  }, [step]);

  const show = (to: number) => {
    setError('');
    setErrors({});
    setDir(to >= step ? 1 : -1);
    focusNext.current = true;
    rememberStep(to);
    setStep(to);
  };

  /** A field's error goes away as soon as it is edited. */
  const edit = (field: string, set: (v: string) => void) => (e: { currentTarget: HTMLInputElement }) => {
    set(e.currentTarget.value);
    setErrors((cur) => (cur[field] ? { ...cur, [field]: '' } : cur));
  };

  const saveOrganization = async () => {
    const errs: Record<string, string> = {};
    if (!orgName.trim()) errs.orgName = 'Enter your organization’s name.';
    if (!place.trim()) errs.location = 'Enter where your organization is based.';
    if (!zone.trim()) errs.clubTimezone = 'Choose a time zone.';
    // With verified Cloudflare sign-ins the address is already known; without, it is typed.
    const typeEmail = !!data && !(data.signIn.verified && data.signIn.email);
    if (typeEmail && !signInEmail.trim()) errs.signInEmail = 'Enter your school email: it is where your one-time code goes.';
    else if (typeEmail && !EMAIL_RE.test(signInEmail.trim())) errs.signInEmail = 'That isn’t an email address.';
    setErrors(errs);
    const first = ['orgName', 'location', 'clubTimezone', 'signInEmail'].find((k) => errs[k]);
    if (first) {
      document.getElementById(`org-${first}`)?.focus();
      return;
    }
    setBusy(true);
    setError('');
    try {
      // Links are left as they are: the server keeps any field this save leaves out.
      const club = await api('clubSettingsPut', { body: { orgName: orgName.trim(), location: place.trim(), clubTimezone: zone.trim() } });
      setData((d) => (d ? { ...d, club } : d));
      if (typeEmail && signInEmail.trim().toLowerCase() !== (data?.signIn.email ?? '')) {
        const signIn = await api('orgSetupSignInEmailPut', { body: { schoolEmail: signInEmail.trim().toLowerCase() } });
        setData((d) => (d ? { ...d, signIn } : d));
      }
      show(2);
    } catch (e) {
      const raw = fieldErrors(e);
      // The server names the field schoolEmail (or accessEmail, its older name); here it is "Your school email".
      const school = raw.schoolEmail ?? raw.accessEmail;
      const fe: Record<string, string> = school ? { ...raw, signInEmail: school } : raw;
      setErrors(fe);
      const bad = ['orgName', 'location', 'clubTimezone', 'signInEmail'].find((k) => fe[k]);
      if (bad) document.getElementById(`org-${bad}`)?.focus();
      else setError(e instanceof Error ? e.message : 'We couldn’t save that. Try again.');
    } finally {
      setBusy(false);
    }
  };

  const finish = async () => {
    setBusy(true);
    setError('');
    try {
      await api('orgSetupComplete');
      rememberStep(null);
      // Invites open up now. Whether Discord DMs are on shapes the dialog.
      const list = await api('invitesList').catch(() => null);
      setInvites({ dmConfigured: list ? list.dmConfigured : null });
      setDir(1);
      focusNext.current = true;
      setStep(4);
    } catch (e) {
      const missing = e instanceof ApiCallError && e.code === 'org_setup_incomplete' ? ((e.details as { missing?: string[] } | undefined)?.missing ?? []) : null;
      if (missing?.includes('schoolEmail')) {
        show(1);
        setError('Give your school email before finishing.');
      } else if (missing?.includes('orgName')) {
        show(1);
        setError('Name your organization before finishing.');
      } else if (missing?.includes('teams')) {
        show(2);
        setError('Add at least one team before finishing.');
      } else setError(e instanceof Error ? e.message : 'We couldn’t finish setup. Try again.');
    } finally {
      setBusy(false);
    }
  };

  const next = () => {
    if (step === 1) return void saveOrganization();
    if (step === 2) {
      if (!teams.length) return setError('Add at least one team.');
      return show(3);
    }
    if (step === 3) return void finish();
    // The owner's own intro and intake are next; anyone already through them goes Home.
    location.assign(data?.onboarding ? '/onboarding' : '/');
  };

  const signOut = () => {
    if (data) markGreetingSignedOut(data.user.id);
    clearCachedRole();
    const f = document.createElement('form');
    f.method = 'post';
    f.action = '/auth/logout';
    document.body.append(f);
    f.submit();
  };

  if (loadError || !data)
    return (
      <div class="onb orgsetup">
        <header class="onb-top">
          <span class="orgsetup-logo">
            <LogoImages />
          </span>
        </header>
        <div class="onb-main onb-main--single">
          <section class="onb-step" aria-busy={!loadError || undefined}>
            {loadError ? (
              <>
                <h1 class="display display--l onb-title">We couldn’t load setup.</h1>
                <p class="notice notice--negative" role="alert">
                  {loadError instanceof Error ? loadError.message : 'Check your connection and try again.'}
                </p>
                <div class="action-row">
                  <button class="btn" type="button" onClick={load}>
                    Try again
                  </button>
                </div>
              </>
            ) : (
              <p class="brand-lede" role="status">
                Loading organization setup…
              </p>
            )}
          </section>
        </div>
      </div>
    );

  const { club, user } = data;
  const titles = [
    <>
      first, your <span class="mark">organization.</span>
    </>,
    <>who’s on the team?</>,
    <>one last look.</>,
    <>bring in your officers.</>,
  ];
  const ledes = [
    'This dashboard is new, so start with the basics. Officers see the name on their invitations, and the time zone on every date. You can change all of it later in Settings.',
    'Teams are the groups officers belong to, like Operations or Events. Everyone is on at least one, so add at least one. Turn on “Handles design requests” for any team whose members should run the design desk.',
    'Check what you’ve set, and what the install still needs. Nothing below has to be done before you finish. Finishing lets you start inviting people.',
    `${club.orgName || 'Your organization'} is set up. Invite your first officers now, or skip this and do it from Board/Officers whenever you’re ready.`,
  ];
  const nextLabel = step === 3 ? 'Finish setup' : step === 4 ? (sent ? (data.onboarding ? 'Continue to your profile' : 'Go to dashboard') : 'Skip for now') : 'Continue';
  const subteams: SubteamOption[] = teams.map(({ id, name, handlesDesign }) => ({ id, name, handlesDesign }));

  let body: preact.ComponentChildren = null;
  if (step === 1)
    body = (
      <form class="onb-form" noValidate onSubmit={(e) => { e.preventDefault(); next(); }} data-org-form>
        <datalist id="iana-timezones">
          {zones.map((z) => (
            <option key={z} value={z} />
          ))}
        </datalist>
        <Field id="org-orgName" label="Organization name" error={errors.orgName} hint="For example, your club or chapter’s name.">
          <input {...describe('org-orgName', errors.orgName, true)} class="input" value={orgName} maxLength={ORG_NAME_MAX} autocomplete="organization" disabled={busy} onInput={edit('orgName', setOrgName)} />
        </Field>
        <Field id="org-location" label="Location" error={errors.location} hint="Your campus or city, as officers would write it.">
          <input {...describe('org-location', errors.location, true)} class="input" value={place} maxLength={200} autocomplete="off" disabled={busy} onInput={edit('location', setPlace)} />
        </Field>
        <Field id="org-clubTimezone" label="Time zone" error={errors.clubTimezone} hint="Search by region or city, for example America/Chicago. Officers can still pick their own.">
          <input {...describe('org-clubTimezone', errors.clubTimezone, true)} class="input" list="iana-timezones" value={zone} autocomplete="off" disabled={busy} onInput={edit('clubTimezone', setZone)} />
        </Field>
        {data.signIn.verified && data.signIn.email ? (
          <Field id="org-signInEmail" label="Your school email" hint="This is the address you signed in with. You will receive a one-time code at this address each time you sign in.">
            <input id="org-signInEmail" aria-describedby="org-signInEmail-hint" class="input" type="email" value={data.signIn.email} readOnly data-org-sign-in-email="verified" />
          </Field>
        ) : (
          <Field
            id="org-signInEmail"
            label="Your school email"
            error={errors.signInEmail}
            hint={
              data.signIn.verified
                ? 'The dashboard could not take this from your Cloudflare sign-in. Enter the address you signed in with: you will receive a one-time code there each time you sign in.'
                : 'You will receive a one-time code at this address each time you sign in. Enter the address Cloudflare sent your code to.'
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
    );
  if (step === 2)
    body = (
      <div class="onb-form">
        <TeamsPanel keepLast={false} onChange={(list) => { setTeams(list); if (list.length) setError(''); }} />
      </div>
    );
  if (step === 3)
    body = (
      <div class="onb-form orgsetup-review">
        <dl class="facts" data-org-summary>
          <div>
            <dt>Organization</dt>
            <dd>{club.orgName}</dd>
          </div>
          <div>
            <dt>Location</dt>
            <dd>{club.location}</dd>
          </div>
          <div>
            <dt>Time zone</dt>
            <dd>{club.clubTimezone}</dd>
          </div>
          <div>
            <dt>Teams</dt>
            <dd>{teams.map((t) => t.name).join(', ')}</dd>
          </div>
          <div>
            <dt>Your school email</dt>
            <dd data-org-summary-sign-in>{data.signIn.email ?? 'Not set'}</dd>
          </div>
        </dl>
        {user.isOwner ? (
          <details class="orgsetup-checklist" open>
            <summary>Install checklist</summary>
            <SetupChecklist />
          </details>
        ) : (
          <>
            <SignInListSetup />
            <p class="field-hint">
              The install checklist (Google accounts, backups, host configuration) is on the owner’s <a href="/setup">Setup page</a>. It opens once setup is finished.
            </p>
          </>
        )}
      </div>
    );
  if (step === 4)
    body = (
      <div class="onb-form">
        <div class="action-row">
          <button class="btn btn--primary" type="button" onClick={() => setInviting(true)} data-org-invite>
            Invite an officer
          </button>
        </div>
        <p class="field-hint" role="status" data-org-invited>
          {sent ? `${sent} invitation${sent === 1 ? '' : 's'} sent. Invite another, or continue.` : 'Each invitation is a sign-in link for one Discord account. It expires after 7 days.'}
        </p>
        <InviteDialog open={inviting} onClose={() => setInviting(false)} subteams={subteams} dmConfigured={invites.dmConfigured} prefill={null} onSent={() => setSent((n) => n + 1)} />
      </div>
    );

  return (
    <div class="onb orgsetup" data-step={step} data-org-setup>
      <a class="skip-link" href="#step-title">
        Skip to setup
      </a>
      <header class="onb-top">
        <span class="orgsetup-logo">
          <LogoImages />
        </span>
        <ol class="onb-progress" style={`--steps:${TOTAL}`} aria-label={`Organization setup, step ${step} of ${TOTAL}`}>
          {NAMES.map((n, i) => (
            <li key={n} class={`onb-seg${i + 1 < step ? ' is-done' : ''}`} aria-current={i + 1 === step ? 'step' : undefined}>
              <span class="visually-hidden">
                {n}
                {i + 1 < step ? ', completed' : ''}
              </span>
            </li>
          ))}
        </ol>
        <span class="onb-count" aria-hidden="true">
          0{step} / 0{TOTAL}
        </span>
      </header>
      <div class="onb-main onb-main--single">
        <section class={`onb-step is-entering${dir === -1 ? ' is-back' : ''}`} key={step} aria-busy={busy || undefined}>
          <p class="brand-eyebrow">
            {String(step).padStart(2, '0')} · {NAMES[step - 1]!.toLowerCase()}
          </p>
          <h1 class="display display--xl onb-title" id="step-title" tabIndex={-1} ref={titleRef}>
            {titles[step - 1]}
          </h1>
          <p class="brand-lede onb-lede">{ledes[step - 1]}</p>
          {body}
          {error && (
            <div class="notice notice--negative" role="alert" data-step-error>
              {error}
            </div>
          )}
        </section>
      </div>
      <footer class="onb-foot">
        {/* Once setup is finished there is nothing to go back to: the earlier steps live in Settings. */}
        <button class="btn btn--text" type="button" onClick={() => show(step - 1)} disabled={step === 1 || step === 4 || busy} data-onb-back>
          ← Back
        </button>
        <button class="btn btn--text onb-skip" type="button" onClick={signOut} disabled={busy} data-org-sign-out>
          Sign out
        </button>
        <button class="btn btn--primary" type="button" onClick={next} disabled={busy} data-onb-next>
          {busy ? 'Saving…' : `${nextLabel} →`}
        </button>
      </footer>
    </div>
  );
}
