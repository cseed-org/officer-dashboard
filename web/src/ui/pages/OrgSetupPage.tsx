import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { api, ApiCallError, fieldErrors } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { ClubSettings, CurrentUser, Invite, OrgSetupStep, SignInEmailResponse, Team } from '../../lib/contracts';
import { fmtDate } from '../../lib/format';
import { signInUsesText } from '../../lib/accessEmail';
import { isEmail } from '../../lib/profileRules';
import { clearCachedSession } from '../../lib/session';
import { browserTimezone, timezoneOptions } from '../../lib/timezone';
import { Field, describe } from '../components/kit';
import { StepHead, StepSection, Stepper, type StepItem } from '../components/SetupShell';
import { teamNames } from '../components/TeamPicker';
import { LogoImages } from '../onboarding/LogoMark';
import { markGreetingSignedOut } from '../views/home/browserGreeting';
import { InviteDialog, inviteStatus } from '../views/OfficersView';
import { SignInListSetup } from '../views/AccessSyncPanel';
import { ConnectionsPanel, ManagedOnServer } from '../views/ConnectionsPanel';
import { TeamsPanel } from '../views/TeamsPanel';
import { InstallSteps } from '../views/InstallSteps';

/**
 * Organization setup: the one-time setup of a new install, for the owner. Five named steps:
 * Organization, Teams, Connections (optional), Review, then Invite officers. Finishing happens
 * at the end of Review, because the server refuses invitations until then.
 *
 * Nobody is locked out by leaving. The furthest step reached is kept on the server
 * (GET/PUT /api/org-setup/progress), so signing out, closing the tab or opening another
 * device resumes there with everything saved so far. The step shown is also in the URL
 * (/org-setup?step=teams), so reload and the browser's Back behave. Back works on every
 * step, including Invite officers after Finish, which returns to a read-only Review.
 */
const STEPS: (StepItem & { key: Exclude<OrgSetupStep, 'done'> })[] = [
  { key: 'organization', name: 'Organization' },
  { key: 'teams', name: 'Teams' },
  { key: 'connections', name: 'Connections' },
  { key: 'review', name: 'Review' },
  { key: 'invite', name: 'Invite officers' },
];
type StepKey = (typeof STEPS)[number]['key'];
const indexOf = (key: string) => STEPS.findIndex((s) => s.key === key);
const REVIEW = indexOf('review');
const INVITE = indexOf('invite');
const ORG_NAME_MAX = 80;

type Loaded = { user: CurrentUser; onboarding: boolean; club: ClubSettings; signIn: SignInEmailResponse };
/** An inline, persistent error with one action (Try again, Leave without saving). */
type StepError = { text: string; action?: { label: string; run: () => void } };

/** The time zone step 1 starts from: a new install has no name yet and only a placeholder zone, so this device's. */
const startZone = (club: ClubSettings) => (!club.orgName && browserTimezone()) || club.clubTimezone;

/** The step named in the URL, when there is one. */
function urlStep(): { step: number; back: boolean } {
  const q = new URLSearchParams(location.search);
  return { step: indexOf(q.get('step') ?? ''), back: q.get('return') === 'review' };
}
const stepUrl = (i: number, back: boolean) => `${location.pathname}?step=${STEPS[i]!.key}${back ? '&return=review' : ''}`;

/** The saved Discord and Google keys, as the review lists them. Owners only (the API refuses anyone else). */
function ConnectionsSummary() {
  const st = useApi('connectionsList');
  if (st.status === 'loading') return <p class="onb-sec-note">Loading connections…</p>;
  if (st.status === 'error') return <p class="onb-sec-note">The connections could not be loaded. They are listed on the Connections step.</p>;
  return (
    <dl class="review-list" data-org-summary-connections>
      {st.data.connections.map((c) => (
        <div key={c.name} style={{ display: 'contents' }}>
          <dt>{c.label}</dt>
          <dd>
            <span class={`badge ${c.state === 'active' ? 'badge--positive' : c.state === 'incomplete' ? 'badge--attention' : 'badge--off'}`}>
              {c.state === 'active' ? 'Active' : c.state === 'incomplete' ? 'Incomplete' : 'Not set'}
            </span>
          </dd>
        </div>
      ))}
    </dl>
  );
}

/** The owner's install checklist and server-managed services, read from GET /api/setup/status. */
function OwnerInstall({ part }: { part: 'steps' | 'managed' }) {
  const st = useApi('setupStatus');
  if (st.status === 'loading') return <p class="onb-sec-note">Loading the install status…</p>;
  if (st.status === 'error') return <p class="onb-sec-note">The install status could not be loaded. It is also in Settings.</p>;
  return part === 'steps' ? <InstallSteps steps={st.data.steps} /> : <ManagedOnServer integrations={st.data.integrations.filter((i) => i.key !== 'drive' && i.key !== 'org-calendar')} />;
}

export default function OrgSetupPage() {
  const [data, setData] = useState<Loaded | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [step, setStep] = useState(0);
  /** Index of the furthest step reached, from the server. */
  const [reached, setReached] = useState(0);
  const [completed, setCompleted] = useState(false);
  /** Editing a section from Review: the step's main action returns there. */
  const [returning, setReturning] = useState(false);
  const [busy, setBusy] = useState(false);
  const [stepError, setStepError] = useState<StepError | null>(null);
  const [errors, setErrors] = useState<Record<string, string>>({});
  // Step 1.
  const [orgName, setOrgName] = useState('');
  const [place, setPlace] = useState('');
  const [zone, setZone] = useState('');
  const [signInEmail, setSignInEmail] = useState('');
  const zones = useMemo(timezoneOptions, []);
  // Step 2.
  const [teams, setTeams] = useState<Team[]>([]);
  // Step 5.
  const [inviting, setInviting] = useState(false);
  const [dmConfigured, setDmConfigured] = useState<boolean | null>(null);
  const [invited, setInvited] = useState<Invite[]>([]);
  const titleRef = useRef<HTMLHeadingElement>(null);
  /** The step whose heading takes focus once it is on screen (null: leave focus alone). */
  const focusStep = useRef<number | null>(null);
  // The popstate listener is installed once, so it reads the live values through refs.
  const live = useRef({ step, reached, completed, returning });
  live.current = { step, reached, completed, returning };
  const saveEditsRef = useRef<() => Promise<boolean>>(async () => true);

  /** The invitations sent since setup was finished: the ones this step sent. */
  const loadInvites = () =>
    Promise.all([api('invitesList'), api('orgSetupProgress')]).then(
      ([list, progress]) => {
        setDmConfigured(list.dmConfigured);
        const since = progress.completedAt ? Date.parse(progress.completedAt) : 0;
        setInvited(list.invites.filter((i) => Date.parse(i.createdAt) >= since));
      },
      () => setDmConfigured(null),
    );

  const load = () => {
    setLoadError(null);
    Promise.all([api('me'), api('clubSettingsGet')]).then(async ([me, club]) => {
      // The dashboard owner completes first-time setup.
      if (!me.user.isOwner) {
        location.replace('/');
        return;
      }
      const [progress, signIn, list] = await Promise.all([api('orgSetupProgress'), api('orgSetupSignInEmail'), api('subteamsList')]);
      // Setup is finished and the wizard was left: this page is Home from now on.
      if (progress.completed && progress.step !== 'invite') {
        location.replace('/');
        return;
      }
      setSignInEmail(signIn.email ?? '');
      setTeams(list.subteams);
      setData({ user: me.user, onboarding: !!me.onboarding, club, signIn });
      // A new install has no name yet, and its location and time zone are placeholders: start
      // those from this device instead of asking the owner to correct someone else's.
      const fresh = !club.orgName;
      setOrgName(club.orgName);
      setPlace(fresh ? '' : club.location);
      setZone(startZone(club));
      // Resume at the furthest step reached, never past what is actually saved: a step is
      // only open once the ones before it hold what finishing needs.
      let furthest = progress.completed ? INVITE : Math.max(0, Math.min(indexOf(progress.step), REVIEW));
      if (!progress.completed) {
        if (fresh || !signIn.email) furthest = 0;
        else if (!list.subteams.length) furthest = Math.min(furthest, 1);
      }
      const asked = urlStep();
      const allowed = (i: number) => i >= 0 && i <= furthest && (!progress.completed || i >= REVIEW);
      const start = allowed(asked.step) ? asked.step : furthest;
      const back = !progress.completed && asked.back && start < REVIEW && furthest >= REVIEW;
      setCompleted(progress.completed);
      setReached(furthest);
      setReturning(back);
      setStep(start);
      history.replaceState({ step: start, back }, '', stepUrl(start, back));
      if (progress.completed) void loadInvites();
    }, setLoadError);
  };
  useEffect(() => {
    load();
    // The browser's Back and Forward move between the steps already reached.
    const onPop = async () => {
      const left = live.current;
      if (urlStep().step !== left.step && !(await saveEditsRef.current())) {
        history.pushState({ step: left.step, back: left.returning }, '', stepUrl(left.step, left.returning));
        return;
      }
      const { reached: r, completed: c, step: from } = live.current;
      const asked = urlStep();
      const ok = asked.step >= 0 && asked.step <= r && (!c || asked.step >= REVIEW);
      const to = ok ? asked.step : from;
      if (!ok) history.replaceState({ step: to }, '', stepUrl(to, false));
      setStepError(null);
      setErrors({});
      setReturning(ok && asked.back && !c && to < REVIEW && r >= REVIEW);
      focusStep.current = to;
      setStep(to);
    };
    addEventListener('popstate', onPop);
    return () => removeEventListener('popstate', onPop);
  }, []);

  // Focus moves to the step's heading on every navigation.
  useLayoutEffect(() => {
    // Only once that step is the one rendered: a save's own re-render must not take the focus early.
    if (focusStep.current !== step) return;
    focusStep.current = null;
    titleRef.current?.focus();
    document.querySelector('.onb-main')?.scrollTo({ top: 0 });
  }, [step, data]);

  /** Shows a step and puts it in the URL. `back`: the step was opened from Review's Edit. */
  const show = (to: number, back = false) => {
    setStepError(null);
    setErrors({});
    setReturning(back);
    focusStep.current = to;
    history.pushState({ step: to, back }, '', stepUrl(to, back));
    setStep(to);
  };

  /** Records a step as reached on the server, then shows it. A failed save keeps you here with a retry. */
  const advance = async (to: number): Promise<boolean> => {
    if (to > reached && !completed) {
      setBusy(true);
      try {
        await api('orgSetupProgressPut', { body: { step: STEPS[to]!.key } });
        setReached(to);
      } catch (e) {
        setStepError({ text: e instanceof ApiCallError ? e.message : 'Your place could not be saved. Check your connection and try again.', action: { label: 'Try again', run: () => void advance(to) } });
        return false;
      } finally {
        setBusy(false);
      }
    }
    show(to);
    return true;
  };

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
      // The server names the field schoolEmail (or accessEmail, its older name); here it is "Your school email".
      const school = raw.schoolEmail ?? raw.accessEmail;
      const fe: Record<string, string> = school ? { ...raw, signInEmail: school } : raw;
      setErrors(fe);
      const bad = ['orgName', 'location', 'clubTimezone', 'signInEmail'].find((k) => fe[k]);
      if (bad) document.getElementById(`org-${bad}`)?.focus();
      else setStepError({ text: e instanceof Error ? e.message : 'These details could not be saved. Try again.' });
      return false;
    } finally {
      setBusy(false);
    }
  };

  /** Saves step 1's edits before the stepper or the browser leaves it. False: they are not saved, so stay. */
  const saveEdits = async () => STEPS[step]!.key !== 'organization' || !organizationDirty() || saveOrganization();
  saveEditsRef.current = saveEdits;

  const finish = async () => {
    setBusy(true);
    setStepError(null);
    try {
      await api('orgSetupComplete');
      setCompleted(true);
      setReached(INVITE);
      await loadInvites();
      show(INVITE);
    } catch (e) {
      const missing = e instanceof ApiCallError && e.code === 'org_setup_incomplete' ? ((e.details as { missing?: string[] } | undefined)?.missing ?? []) : null;
      if (missing?.includes('schoolEmail') || missing?.includes('signInEmail') || missing?.includes('orgName')) {
        show(0, true);
        setStepError({ text: missing.includes('orgName') ? 'Enter the organization’s name before finishing.' : 'Enter your school email before finishing.' });
      } else if (missing?.includes('teams')) {
        show(1, true);
        setStepError({ text: 'Add at least one team before finishing.' });
      } else setStepError({ text: e instanceof Error ? e.message : 'Setup could not be finished. Try again.', action: { label: 'Try again', run: () => void finish() } });
    } finally {
      setBusy(false);
    }
  };

  /** Leaves the wizard for good once setup is finished: the owner's own profile is next, or Home. */
  const leave = async () => {
    setBusy(true);
    // Only an owner closes setup for everyone.
    if (data?.user.isOwner) {
      try {
        await api('orgSetupProgressPut', { body: { step: 'done' } });
      } catch {
        /* The page still leaves: /org-setup would show this step once more, nothing else. */
      }
    }
    location.assign(data?.onboarding ? '/onboarding' : '/');
  };

  const next = async () => {
    const key = STEPS[step]!.key;
    if (key === 'organization') {
      if (!(await saveOrganization())) return;
      return void (returning ? show(REVIEW) : advance(1));
    }
    if (key === 'teams') {
      if (!teams.length) return setStepError({ text: 'Add at least one team to continue.' });
      return void (returning ? show(REVIEW) : advance(2));
    }
    if (key === 'connections') return void (returning ? show(REVIEW) : advance(REVIEW));
    if (key === 'review') return void (completed ? show(INVITE) : finish());
    return void leave();
  };

  /** Step 1's fields as saved: an Edit left by Back to review shows them again, not the abandoned entries. */
  const resetOrganization = () => {
    if (!data) return;
    setOrgName(data.club.orgName);
    setPlace(data.club.orgName ? data.club.location : '');
    setZone(startZone(data.club));
    setSignInEmail(data.signIn.email ?? '');
  };

  const back = () => {
    if (returning) {
      if (STEPS[step]!.key === 'organization') resetOrganization();
      return show(REVIEW);
    }
    show(step - 1);
  };

  const signOut = () => {
    if (data) markGreetingSignedOut(data.user.id);
    clearCachedSession();
    const f = document.createElement('form');
    f.method = 'post';
    f.action = '/auth/logout';
    document.body.append(f);
    f.submit();
  };

  /** "Save and finish later": saves what this step holds, then signs out. Nothing saved is lost. */
  const finishLater = async (discard = false) => {
    setStepError(null);
    if (!discard && STEPS[step]!.key === 'organization' && organizationDirty() && !(await saveOrganization())) {
      // saveOrganization has already said why when no field is marked (the server could not be reached, for example).
      setStepError((e) => ({ text: e?.text ?? 'These entries are not saved yet. Correct the marked fields to keep them, or leave without them.', action: { label: 'Leave without saving', run: () => void finishLater(true) } }));
      return;
    }
    signOut();
  };

  const bar = (
    <header class="onb-top">
      <span class="onb-brand">
        <span class="orgsetup-logo">
          <LogoImages />
        </span>
        <span class="onb-brand-sub">Organization setup</span>
      </span>
      {data && (
        <span class="onb-user">
          <span class="onb-user-name">Signed in as {data.signIn.email ?? data.user.name}</span>
          <button class="linkish" type="button" onClick={signOut} disabled={busy} data-org-sign-out>
            Sign out
          </button>
        </span>
      )}
    </header>
  );

  if (loadError || !data)
    return (
      <div class="onb orgsetup">
        {bar}
        <div class="onb-main">
          <div class="onb-col">
            <section class="onb-step" aria-busy={!loadError || undefined}>
              {loadError ? (
                <>
                  <header class="onb-head">
                    <h1>Organization setup could not be loaded</h1>
                  </header>
                  <p class="notice notice--negative" role="alert">
                    {loadError instanceof Error ? loadError.message : 'Check your connection and try again.'}
                  </p>
                  <div class="action-row">
                    <button class="btn" type="button" onClick={load}>
                      Try again
                    </button>
                    <a class="btn btn--text" href="/login">
                      Return to sign in
                    </a>
                  </div>
                </>
              ) : (
                <p role="status">Loading organization setup…</p>
              )}
            </section>
          </div>
        </div>
      </div>
    );

  const { club, user } = data;
  const key: StepKey = STEPS[step]!.key;
  const subteams = teams;
  const orgLabel = club.orgName || 'The organization';
  const head: Record<StepKey, { title: string; lede: string; required: string }> = {
    organization: {
      title: 'Organization',
      lede: 'These details identify your organization across the dashboard. The name appears on invitations, and the time zone is used for every date and time. All of them can be changed later in Settings.',
      required: 'organization name, location, time zone and your school email.',
    },
    teams: {
      title: 'Teams',
      lede: 'Teams are the groups that officers belong to. Each officer is assigned to one or more teams when they are invited. Teams can be renamed or removed later in Settings.',
      required: 'at least one team.',
    },
    connections: {
      title: 'Connections',
      lede: 'The dashboard sends Discord messages and uses Google services once their keys are saved. Each connection can be added now or later in Settings.',
      required: 'nothing on this step. Setup can be finished without any connection.',
    },
    review: completed
      ? {
          title: 'Review',
          lede: 'Setup is finished. These are the details it was finished with. They can be changed in Settings.',
          required: 'nothing. This step is now read-only.',
        }
      : {
          title: 'Review',
          lede: 'Check the details below before finishing. Select Edit to change a section; you return here afterwards. Officers can be invited once setup is finished.',
          required: 'an organization name, at least one team and your school email. The install checklist does not prevent finishing.',
        },
    invite: {
      title: 'Invite officers',
      lede: `${orgLabel} is set up. Each invitation is a sign-in link for one Discord account and is valid for 7 days. Invitations can also be sent later from the Officers page.`,
      required: 'nothing on this step. It can be skipped.',
    },
  };

  const editAction = (to: number, label: string) =>
    completed ? null : (
      <button class="linkish" type="button" onClick={() => show(to, true)} disabled={busy} aria-label={`Edit ${label}`} data-org-edit={STEPS[to]!.key}>
        Edit
      </button>
    );
  // Settings opens only after the owner's own profile is complete, so the read-only review says so.
  const settingsLink = (href: string, label: string) =>
    !completed ? null : data.onboarding ? null : (
      <a href={href} data-org-settings-link>
        {label}
      </a>
    );

  let body: preact.ComponentChildren = null;
  if (key === 'organization')
    body = (
      <StepSection title="Organization details">
        <form class="onb-form" noValidate onSubmit={(e) => { e.preventDefault(); void next(); }} data-org-form>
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
          {data.signIn.verified && data.signIn.email ? (
            <Field
              id="org-signInEmail"
              label="Your school email"
              hint={`This is the address you signed in with, and your sign-in email: you will receive a one-time code at this address each time you sign in. ${
                user.isOwner ? 'As an owner you can change it, or sign in with a personal email instead, on your own record on the Officers page.' : 'An owner can change it later on the Officers page.'
              }`}
            >
              <input id="org-signInEmail" aria-describedby="org-signInEmail-hint" class="input" type="email" value={data.signIn.email} readOnly data-org-sign-in-email="verified" />
            </Field>
          ) : (
            <Field
              id="org-signInEmail"
              label={<>Your school email <span class="field-req">(required)</span></>}
              error={errors.signInEmail}
              hint={
                data.signIn.verified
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
  if (key === 'teams') body = <TeamsPanel me={user} ruled keepLast={false} onChange={(list) => { setTeams(list); if (list.length) setStepError(null); }} />;
  if (key === 'connections')
    body = user.isOwner ? (
      <>
        <StepSection title="Connections">
          <ConnectionsPanel />
        </StepSection>
        <StepSection title="Managed on the server">
          <OwnerInstall part="managed" />
        </StepSection>
      </>
    ) : (
      <StepSection title="Connections">
        <p class="onb-sec-note" data-org-connections-owner-only>
          Only the owner of this dashboard can add or replace its Discord and Google keys. There is nothing to do on this step.
        </p>
      </StepSection>
    );
  if (key === 'review')
    body = (
      <>
        <StepSection title="Organization" action={editAction(0, 'organization details') ?? settingsLink('/settings#organization', 'Change in Settings')} data-org-summary="organization">
          <dl class="review-list">
            <dt>Organization name</dt>
            <dd>{club.orgName || <span class="review-empty">Not set</span>}</dd>
            <dt>Location</dt>
            <dd>{club.orgName ? club.location : <span class="review-empty">Not set</span>}</dd>
            <dt>Time zone</dt>
            <dd>{club.clubTimezone}</dd>
            <dt>Your school email</dt>
            <dd data-org-summary-sign-in>{data.signIn.email ?? <span class="review-empty">Not set</span>}</dd>
          </dl>
        </StepSection>
        <StepSection title={<>Teams <span class="onb-count">({teams.length})</span></>} action={editAction(1, 'teams') ?? settingsLink('/settings#teams', 'Change in Settings')} data-org-summary="teams">
          {teams.length ? (
            <dl class="review-list">
              {teams.map((t) => (
                <div key={t.id} style={{ display: 'contents' }}>
                  <dt>{t.name}</dt>
                  <dd>{t.handlesDesign ? 'Handles design requests' : 'Does not handle design requests'}</dd>
                </div>
              ))}
            </dl>
          ) : (
            <p class="onb-sec-note">No teams yet. At least one is required.</p>
          )}
        </StepSection>
        <StepSection title="Connections" action={editAction(2, 'connections') ?? (user.isOwner ? settingsLink('/settings#connections', 'Change in Settings') : null)} data-org-summary="connections">
          {user.isOwner ? <ConnectionsSummary /> : <p class="onb-sec-note">Managed by the owner of this dashboard.</p>}
        </StepSection>
        {user.isOwner ? (
          <StepSection
            title="Install checklist"
            note={
              <>
                This reports on the server installation. Nothing here has to be done before finishing. The same checklist, the Google accounts and the keys are also in{' '}
                <a href="/settings#install-steps" data-org-setup-link>
                  Settings
                </a>
                , which you can open at any time.
              </>
            }
            data-org-install
          >
            <OwnerInstall part="steps" />
          </StepSection>
        ) : (
          <StepSection title="Install checklist">
            <p class="onb-sec-note">The install checklist (Google accounts, backups, server configuration) is in the owner’s Settings.</p>
          </StepSection>
        )}
        <div class="onb-sec" data-org-sign-in-sync>
          <SignInListSetup isOwner={data.user.isOwner} />
        </div>
        {completed && data.onboarding && (
          <p class="notice notice--info" role="status" data-org-settings-later>
            Settings opens after your own profile is complete, which follows the next step.
          </p>
        )}
      </>
    );
  if (key === 'invite') {
    const count = invited.length;
    body = (
      <>
        <StepSection
          title="Invite an officer"
          note="Enter the officer’s name, Discord user ID, school email and teams. The same form is on the Officers page."
          action={
            <button class="btn btn--primary" type="button" onClick={() => setInviting(true)} disabled={busy} data-org-invite>
              Invite an officer
            </button>
          }
        />
        <StepSection title={<>Invitations sent <span class="onb-count">({count})</span></>}>
          {count ? (
            <table class="dt dt--ledger" data-org-invites>
              <caption class="visually-hidden">Invitations sent so far</caption>
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Teams</th>
                  <th scope="col">Emails</th>
                  <th scope="col">Status</th>
                  <th scope="col">Valid until</th>
                </tr>
              </thead>
              <tbody>
                {invited.map((i) => (
                  <tr key={i.id} data-org-invite-row={i.discordId}>
                    <th scope="row">
                      <span class="cell-title">{i.name}</span>
                      <span class="cell-sub mono">{i.discordId}</span>
                    </th>
                    <td data-label="Teams">
                      <span>{teamNames(i.subteams, 'None')}</span>
                    </td>
                    <td data-label="Emails">
                      <span style={{ overflowWrap: 'anywhere' }}>{i.schoolEmail ?? 'No school email'}</span>
                      {i.personalEmail && <span class="cell-sub" style={{ overflowWrap: 'anywhere' }}>{i.personalEmail}</span>}
                      <span class="cell-sub">{signInUsesText(i.usePersonalEmail ? 'personal' : i.schoolEmail ? 'school' : '')}</span>
                    </td>
                    <td data-label="Status">{inviteStatus(i)}</td>
                    <td data-label="Valid until">
                      <span class="nowrap">{i.expiresAt ? fmtDate(i.expiresAt) : 'No expiry'}</span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          ) : (
            <p class="teams-empty" data-org-invites-empty>
              No invitations have been sent yet.
            </p>
          )}
          <p class="field-hint" role="status" data-org-invited>
            {count ? `${count} invitation${count === 1 ? '' : 's'} sent. Invite another officer, or continue.` : ''}
          </p>
        </StepSection>
        <InviteDialog me={user} open={inviting} onClose={() => setInviting(false)} subteams={subteams} dmConfigured={dmConfigured} prefill={null} onSent={() => void loadInvites()} />
      </>
    );
  }

  const primary =
    key === 'invite'
      ? invited.length
        ? data.onboarding
          ? 'Continue to your profile'
          : 'Go to dashboard'
        : 'Skip for now'
      : key === 'review'
        ? completed
          ? 'Continue'
          : 'Finish setup'
        : returning
          ? 'Save and return to review'
          : 'Continue';
  const h = head[key];

  return (
    <div class="onb orgsetup" data-step={step + 1} data-step-key={key} data-org-setup>
      <a class="skip-link" href="#step-title">
        Skip to setup
      </a>
      {bar}
      <div class="onb-main">
        <div class="onb-col">
          <Stepper steps={STEPS} current={step} reached={reached} label="Organization setup" disabled={busy} onGo={async (i) => { if (await saveEdits()) show(i); }} canGo={(i) => !completed || i >= REVIEW} />
          <section class="onb-step is-entering" key={key} aria-busy={busy || undefined} aria-labelledby="step-title">
            <StepHead index={step} total={STEPS.length} title={h.title} lede={h.lede} required={h.required} titleRef={titleRef} />
            {body}
            {stepError && (
              <div class="notice notice--negative" role="alert" data-step-error>
                {stepError.text}{' '}
                {stepError.action && (
                  <button class="btn btn--small" type="button" onClick={stepError.action.run} disabled={busy}>
                    {stepError.action.label}
                  </button>
                )}
              </div>
            )}
          </section>
          <footer class="onb-foot">
            {/* After Finish the steps before Review are closed (they live in Settings), so Back stops at Review. */}
            <button class="btn" type="button" onClick={back} disabled={(step === 0 && !returning) || busy || (completed && step <= REVIEW)} data-onb-back>
              {returning ? 'Back to review' : 'Back'}
            </button>
            <span class="onb-foot-spacer" />
            {!completed && (
              <button class="linkish" type="button" onClick={() => void finishLater()} disabled={busy} data-org-finish-later>
                Save and finish later
              </button>
            )}
            <button class="btn btn--primary" type="button" onClick={() => void next()} disabled={busy} data-onb-next>
              {busy ? 'Saving…' : primary}
            </button>
            {!completed && (
              <p class="onb-foot-note" data-org-finish-later-note>
                Save and finish later signs you out. Everything saved so far is kept, and setup resumes at {reached > step ? STEPS[reached]!.name : 'this step'} the next time you sign in, on
                any device.
              </p>
            )}
          </footer>
        </div>
      </div>
    </div>
  );
}
