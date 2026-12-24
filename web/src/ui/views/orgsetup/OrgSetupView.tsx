import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../../lib/api/client';
import type { Invite, Team } from '../../../lib/contracts';
import { forgetDrafts } from '../../../lib/drafts';
import { postSignOut } from '../../../lib/session';
import { StepFoot, StepHead, StepNotice, StepSection, Stepper, type StepError } from '../../components/SetupShell';
import { LogoImages } from '../../onboarding/LogoMark';
import { markGreetingSignedOut } from '../home/browserGreeting';
import { ConnectionsPanel } from '../../settings/panels/ConnectionsPanel';
import { TeamsPanel } from '../../settings/panels/TeamsPanel';
import { OwnerInstall } from './InstallSteps';
import { STEPS, type StepKey, indexOf, REVIEW, INVITE, type Loaded, urlStep, stepUrl, stepHead } from './steps';
import { useOrganization, OrganizationStep } from './OrganizationStep';
import { ReviewStep } from './ReviewStep';
import { InviteStep } from './InviteStep';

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
export default function OrgSetupView() {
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
  const org = useOrganization({ data, setData, setBusy, setStepError });
  const [teams, setTeams] = useState<Team[]>([]);
  // Invite officers.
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
      setTeams(list.subteams);
      setData({ user: me.user, onboarding: !!me.onboarding, club, signIn });
      // A new install has no name yet, and its location and time zone are placeholders: start
      // those from this device instead of asking the owner to correct someone else's.
      org.fill(club, signIn);
      // Resume at the furthest step reached, never past what is actually saved: a step is
      // only open once the ones before it hold what finishing needs.
      let furthest = progress.completed ? INVITE : Math.max(0, Math.min(indexOf(progress.step), REVIEW));
      if (!progress.completed) {
        if (!club.orgName || !signIn.email) furthest = 0;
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
      org.setErrors({});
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
    org.setErrors({});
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

  /** Saves step 1's edits before the stepper or the browser leaves it. False: they are not saved, so stay. */
  const saveEdits = async () => STEPS[step]!.key !== 'organization' || !org.organizationDirty() || org.saveOrganization();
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
      if (missing?.includes('schoolEmail') || missing?.includes('orgName')) {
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
    try {
      await api('orgSetupProgressPut', { body: { step: 'done' } });
    } catch {
      /* The page still leaves: /org-setup would show this step once more, nothing else. */
    }
    location.assign(data?.onboarding ? '/onboarding' : '/');
  };

  const next = async () => {
    const key = STEPS[step]!.key;
    if (key === 'organization') {
      if (!(await org.saveOrganization())) return;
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

  const back = () => {
    if (returning) {
      if (STEPS[step]!.key === 'organization' && data) org.fill(data.club, data.signIn);
      return show(REVIEW);
    }
    show(step - 1);
  };

  const signOut = () => {
    if (data) {
      markGreetingSignedOut(data.user.id);
      forgetDrafts(data.user.id);
    }
    postSignOut();
  };

  /** "Save and finish later": saves what this step holds, then signs out. Nothing saved is lost. */
  const finishLater = async (discard = false) => {
    setStepError(null);
    if (!discard && STEPS[step]!.key === 'organization' && org.organizationDirty() && !(await org.saveOrganization())) {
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
  const orgLabel = club.orgName || 'The organization';
  const h = stepHead(key, completed, orgLabel);

  let body: preact.ComponentChildren = null;
  if (key === 'organization') body = <OrganizationStep org={org} signIn={data.signIn} busy={busy} onNext={() => void next()} />;
  if (key === 'teams') body = <TeamsPanel me={user} ruled keepLast={false} onChange={(list) => { setTeams(list); if (list.length) setStepError(null); }} />;
  if (key === 'connections')
    body = (
      <>
        <StepSection title="Connections">
          <ConnectionsPanel />
        </StepSection>
        <StepSection title="Managed on the server">
          <OwnerInstall part="managed" />
        </StepSection>
      </>
    );
  if (key === 'review') body = <ReviewStep data={data} teams={teams} completed={completed} busy={busy} onEdit={(to) => show(to, true)} />;
  if (key === 'invite') body = <InviteStep me={user} teams={teams} invites={{ sent: invited, dmConfigured, reload: loadInvites }} inviting={inviting} onInviting={setInviting} busy={busy} />;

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
            <StepNotice error={stepError} busy={busy} />
          </section>
          <StepFoot
            busy={busy}
            back={back}
            backLabel={returning ? 'Back to review' : 'Back'}
            // After Finish the steps before Review are closed (they live in Settings), so Back stops at Review.
            noBack={(step === 0 && !returning) || (completed && step <= REVIEW)}
            next={() => void next()}
            nextLabel={primary}
            plainNext={key === 'invite' && !invited.length}
            note={
              !completed && (
                <p class="onb-foot-note" data-org-finish-later-note>
                  Save and finish later signs you out. Everything saved so far is kept, and setup resumes at {reached > step ? STEPS[reached]!.name : 'this step'} the next time you sign in, on
                  any device.
                </p>
              )
            }
          >
            {!completed && (
              <button class="linkish" type="button" onClick={() => void finishLater()} disabled={busy} data-org-finish-later>
                Save and finish later
              </button>
            )}
          </StepFoot>
        </div>
      </div>
    </div>
  );
}
