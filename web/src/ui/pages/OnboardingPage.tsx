import { markGreetingSignedOut } from '../views/home/browserGreeting';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import type { CalendarSettings, OnboardingState, ProfileResponse, WidgetPlacement, CurrentUser } from '../../lib/contracts';
import { clearCachedRole } from '../../lib/session';
import { applyChoices, choiceOf, layoutForChoices, onboardingChoices } from '../widgets/catalog';
import { ProfileForm, type ProfileFormHandle, type ProfileSection } from '../views/ProfileForm';
import { StepHead, StepSection, Stepper, type StepItem } from '../components/SetupShell';
import { teamNames } from '../components/TeamPicker';
import { signInUsesText } from '../../lib/accessEmail';
import { CalendarPanel } from '../views/CalendarPanel';
import { WelcomeIntro, type HelloMedia } from '../onboarding/WelcomeIntro';
import { LogoImages, ShellLogo } from '../onboarding/LogoMark';
import { OFF_CLASS, rememberIntro, seenIntro } from '../onboarding/introEarly';

/**
 * First sign-in (and, once, for accounts from before V0.9): the welcome intro, then the intake
 * in five saved stages and a review. Stages 1 to 3 are the profile (your details, about
 * you, your role), 4 and 5 are the optional calendar and Home widgets, and Review lists
 * everything with an Edit action per section before finishing. Each stage saves when you
 * leave it and the place is saved too (stages 1 to 5; Review resumes at stage 5), so the flow
 * resumes where it stopped, from any browser, however long ago the invitation was. The intro
 * ends on the header logo, which stays put while the stages appear.
 */
const STEPS: StepItem[] = [
  { key: 'required', name: 'Details' },
  { key: 'about', name: 'About you' },
  { key: 'role', name: 'Your role' },
  { key: 'calendar', name: 'Calendar' },
  { key: 'widgets', name: 'Widgets' },
  { key: 'review', name: 'Review' },
];
/** The stages the server saves a place for. */
const TOTAL = 5;
/** The review, after the last saved stage. */
const REVIEW = 6;
const SECTIONS: Record<number, ProfileSection> = { 1: 'basics', 2: 'about', 3: 'role' };
const WIDGET_SUB: Record<string, string> = {
  kpis: 'Events, check-ins and spending at a glance',
  'my-action': 'Requests waiting on you',
  'recent-events': 'Upcoming events and the most recent ones',
  budget: 'Budget against actual spending',
  activity: 'Recent changes across the organization',
};
const MONTH_NAMES = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
/** "03-14" → "March 14". */
const birthdayText = (v: string | null | undefined) => {
  const [m, d] = (v ?? '').split('-');
  return m && d && MONTH_NAMES[+m - 1] ? `${MONTH_NAMES[+m - 1]} ${+d}` : '';
};

type Loaded = { user: CurrentUser; onboarding: OnboardingState };
/** An inline, persistent error with one action (Retry, Leave without saving). */
type StepError = { text: string; action?: { label: string; run: () => void } };


/** Moves focus to the screen's heading once, so screen readers start there. */
function useFocusOnMount() {
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => ref.current?.focus(), []);
  return ref;
}

function LoadError({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const ref = useFocusOnMount();
  return (
    <div class="onb">
      <header class="onb-top">
        <span class="orgsetup-logo">
          <LogoImages />
        </span>
      </header>
      <div class="onb-main">
        <div class="onb-col">
          <section class="onb-step">
            <header class="onb-head">
              <h1 id="step-title" tabIndex={-1} ref={ref}>
                Your account setup could not be loaded
              </h1>
            </header>
            <p class="notice notice--negative" role="alert">
              {error instanceof Error ? error.message : 'Check your connection and try again.'}
            </p>
            <div class="action-row">
              <button class="btn" onClick={onRetry}>
                Try again
              </button>
            </div>
          </section>
        </div>
      </div>
    </div>
  );
}

function Unavailable() {
  const ref = useFocusOnMount();
  return (
    <div class="onb">
      <header class="onb-top">
        {/* Nobody is signed in here, so the organization's name isn't known: the product logo stands in. */}
        <span class="orgsetup-logo">
          <LogoImages />
        </span>
      </header>
      <div class="onb-main">
        <div class="onb-col">
          <section class="onb-step">
            <header class="onb-head">
              <span class="eyebrow">Invitation</span>
              <h1 id="step-title" tabIndex={-1} ref={ref}>
                This invitation cannot be used
              </h1>
              <p class="onb-lede">The invitation has expired, has been replaced by a newer one, or was sent to a different Discord account. No account was created and no profile information was submitted.</p>
            </header>
            <StepSection title="What to do">
              <p>Ask the person who invited you for a new link. An invitation only works with the Discord account it was sent to: if you have more than one, sign out of Discord and try the other.</p>
              <p>If you have already signed in to the dashboard once, you do not need an invitation: return to sign in and your setup resumes where you stopped.</p>
              <div class="action-row">
                <a class="btn" href="/login">
                  Return to sign in
                </a>
              </div>
            </StepSection>
          </section>
        </div>
      </div>
    </div>
  );
}

function OnboardingFlow({ intro, hideLogo, onIntroStart }: { intro: boolean; hideLogo: boolean; onIntroStart: (on: boolean, userId?: string) => void }) {
  const [unavailable, setUnavailable] = useState(false);
  const [data, setData] = useState<Loaded | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [step, setStep] = useState(1);
  /** The furthest stage opened so far (1 to 6): the stepper links back to these. */
  const [reached, setReached] = useState(1);
  /** Editing a section from Review: the stage's main action returns there. */
  const [fromReview, setFromReview] = useState(false);
  const [busy, setBusy] = useState(false);
  const [stepError, setStepError] = useState<StepError | null>(null);
  const [profile, setProfile] = useState<ProfileResponse | null>(null);
  const [orgName, setOrgName] = useState('');
  const [cal, setCal] = useState<CalendarSettings | null>(null);
  const [picked, setPicked] = useState<Set<string> | null>(null);
  const initial = useRef<{ layout: WidgetPlacement[]; picked: Set<string> } | null>(null); // Home as it was when the flow opened
  const profileRef = useRef<ProfileFormHandle>(null);
  const titleRef = useRef<HTMLHeadingElement>(null);
  const focusNext = useRef(false);
  // The popstate listener is installed once, so it reads the live values through refs.
  const stepRef = useRef(step);
  stepRef.current = step;
  const hasProfileRef = useRef(false);
  const done = useRef(false);
  const saves = useRef<Promise<unknown>>(Promise.resolve());

  /** Saves the step to resume at. Saves run one after another, in the order asked. */
  const saveStep = (s: number) => {
    const p = saves.current.catch(() => {}).then(() => api('onboardingSave', { body: { step: Math.min(Math.max(s, 1), TOTAL) } }));
    saves.current = p;
    return p;
  };

  const show = (s: number, back = false) => {
    setStepError(null);
    setFromReview(back);
    setReached((r) => Math.max(r, s));
    focusNext.current = true;
    setStep(s);
  };

  const markProfileSaved = () => {
    hasProfileRef.current = true;
    setData((d) => (d ? { ...d, onboarding: { ...d.onboarding, hasProfile: true } } : d));
  };

  /** Saves the profile stage being left. Resolves false when the entries don't validate. */
  const saveProfileStage = async (): Promise<boolean> => {
    if (!SECTIONS[stepRef.current] || !profileRef.current) return true;
    setBusy(true);
    const ok = await profileRef.current.submit();
    setBusy(false);
    if (ok) markProfileSaved();
    return ok;
  };

  const load = () => {
    setLoadError(null);
    // The organization's name only words a headline: setup goes on without it.
    Promise.all([api('me'), api('profileGet'), api('prefsGet'), api('clubSettingsGet').catch(() => null)]).then(
      ([me, p, prefs, club]) => {
        setOrgName(club?.orgName.trim() ?? '');
        if (!me.onboarding) {
          // Already set up: next time this browser opens /onboarding, the hello screen doesn't flash first.
          rememberIntro(me.user.id);
          location.replace('/');
          return;
        }
        setData({ user: me.user, onboarding: me.onboarding });
        hasProfileRef.current = me.onboarding.hasProfile;
        setProfile(p);
        const choices = new Set(prefs.widgetLayout.map((w) => choiceOf(w.id)).filter((id): id is string => !!id));
        initial.current = { layout: prefs.widgetLayout, picked: choices };
        setPicked(new Set(choices));
        // Resume at the saved step, never past the basics until they're saved. Google consent
        // returns to the calendar stage.
        const back = new URLSearchParams(location.search).get('google');
        const cap = me.onboarding.hasProfile ? TOTAL : 1;
        const s = Math.min(back ? 4 : me.onboarding.step, cap);
        setStep(s);
        setReached(me.onboarding.hasProfile ? Math.max(s, Math.min(me.onboarding.step, TOTAL)) : 1);
        history.replaceState({ step: s }, '', back && s === 4 ? location.pathname + location.search : location.pathname);
        // The intro is the first thing a person sees, not something to sit through again on resume.
        onIntroStart(s === 1 && !back, me.user.id);
      },
      (e) => {
        setLoadError(e);
        onIntroStart(false);
      },
    );
  };
  useEffect(() => {
    // Read the URL after hydration: the static HTML is the loading state.
    if (new URLSearchParams(location.search).has('unavailable')) {
      setUnavailable(true);
      onIntroStart(false);
      return;
    }
    load();
    const onPop = (e: PopStateEvent) => {
      // After setup is done, Back leaves for Home instead of replaying the steps.
      if (done.current) {
        location.replace('/?tutorial=onboarding');
        return;
      }
      const raw = (e.state as { step?: number } | null)?.step;
      if (!raw || raw < 1 || raw > REVIEW) return;
      const from = stepRef.current;
      // Entries typed so far stay in the form, so moving between stages loses nothing.
      const to = hasProfileRef.current ? raw : 1;
      if (to !== raw) history.replaceState({ step: to }, '', location.pathname);
      if (to !== from) show(to);
      saveStep(to).catch(() =>
        setStepError({ text: 'We couldn’t save your place. If you leave now, setup resumes at an earlier step.', action: { label: 'Try again', run: () => void saveStep(to).then(() => setStepError(null), () => {}) } }),
      );
    };
    addEventListener('popstate', onPop);
    return () => removeEventListener('popstate', onPop);
  }, []);

  // Once the intro (and its inert background) is gone, focus lands on the stage heading.
  const wasIntro = useRef(false);
  useEffect(() => {
    if (intro) wasIntro.current = true;
    else if (wasIntro.current) {
      wasIntro.current = false;
      requestAnimationFrame(() => document.getElementById('step-title')?.focus({ preventScroll: true }));
    }
  }, [intro]);
  useEffect(() => {
    if (focusNext.current && !intro) {
      focusNext.current = false;
      requestAnimationFrame(() => titleRef.current?.focus());
    }
  }, [step, intro]);

  // The calendar is read for the review when its stage was not opened in this visit.
  const reviewCal = step === REVIEW && !cal;
  useEffect(() => {
    if (reviewCal) api('calendarGet').then(setCal, () => {});
  }, [reviewCal]);

  if (unavailable) return <Unavailable />;
  if (loadError) return <LoadError error={loadError} onRetry={load} />;
  if (!data || !profile || !picked)
    return (
      <div class={`onb${hideLogo ? ' onb--intro' : ''}`} aria-busy="true">
        {/* The logo is here from the start, so the intro (server-rendered over this) can measure where it lands. */}
        <header class="onb-top">
          <span class="onb-logo-slot">
            <ShellLogo />
          </span>
        </header>
        <div class="onb-main">
          <div class="onb-col">
            <section class="onb-step">
              <header class="onb-head">
                <h1>Account setup</h1>
              </header>
              <p role="status">Loading your account setup…</p>
              <div class="skel skel--row" aria-hidden="true" />
            </section>
          </div>
        </div>
      </div>
    );

  const { onboarding: ob } = data;
  const returning = ob.returning;

  /** Saves the new step, then shows it. A failed save keeps you here with a Retry. `edit`: opened from Review. */
  const goTo = async (s: number, edit = false) => {
    const from = stepRef.current;
    setStepError(null);
    setBusy(true);
    try {
      await saveStep(s);
    } catch (e) {
      setStepError({ text: e instanceof ApiCallError ? e.message : 'Your progress could not be saved. Check your connection and try again.', action: { label: 'Try again', run: () => void goTo(s, edit) } });
      return;
    } finally {
      setBusy(false);
    }
    show(s, edit);
    if (s > from) history.pushState({ step: s }, '', location.pathname);
    else history.replaceState({ step: s }, '', location.pathname);
  };

  const back = () => {
    // Always the step before this one (or the review an Edit came from), wherever the stepper has been.
    void goTo(fromReview ? REVIEW : step - 1);
  };

  /** Saves the place (and any profile edits) before signing out; a failed save keeps you signed in. */
  const finishLater = async (discardProfile = false) => {
    setStepError(null);
    if (!discardProfile && SECTIONS[step] && profileRef.current?.dirty() && !(await saveProfileStage())) {
      setStepError({ text: 'These entries are not saved yet. Correct the marked fields to keep them, or leave without them.', action: { label: 'Leave without saving', run: () => void finishLater(true) } });
      return;
    }
    setBusy(true);
    try {
      await saveStep(hasProfileRef.current ? step : 1);
    } catch {
      setBusy(false);
      setStepError({ text: 'Your place could not be saved, so you are still signed in. Check your connection and try again.', action: { label: 'Try again', run: () => void finishLater(discardProfile) } });
      return;
    }
    markGreetingSignedOut(data.user.id);
    clearCachedRole();
    const f = document.createElement('form');
    f.method = 'post';
    f.action = '/auth/logout';
    document.body.append(f);
    f.submit();
  };

  const finish = async () => {
    setBusy(true);
    try {
      // An existing officer's Home keeps its order and sizes unless they changed the widgets here;
      // a new officer's Home is built from their picks.
      const start = initial.current;
      const unchanged = !!start && start.picked.size === picked.size && [...picked].every((id) => start.picked.has(id));
      const body: { dashboardTutorialSeen: boolean; widgetLayout?: WidgetPlacement[] } = { dashboardTutorialSeen: false }; // the tour follows, once
      if (!returning) body.widgetLayout = layoutForChoices(picked);
      else if (!unchanged) body.widgetLayout = applyChoices(start?.layout ?? [], picked);
      await api('prefsPut', { body });
      await api('onboardingComplete');
      done.current = true;
      // Setup is finished: the steps' history entries now lead Home (see onPop).
      history.replaceState({ done: true }, '', location.pathname);
      location.replace('/?tutorial=onboarding');
    } catch (e) {
      setStepError({ text: e instanceof ApiCallError ? e.message : 'Setup could not be finished. Your entries are still here. Try again.', action: { label: 'Try again', run: () => void finish() } });
    } finally {
      setBusy(false);
    }
  };

  /** The stepper: a profile stage being left is saved first, as Continue would. */
  const jump = async (to: number) => {
    setStepError(null);
    if (SECTIONS[step] && profileRef.current?.dirty() && !(await saveProfileStage())) return;
    return goTo(to);
  };

  const next = async () => {
    setStepError(null);
    if (step === REVIEW) return finish();
    if (SECTIONS[step] && !(await saveProfileStage())) return;
    return goTo(fromReview ? REVIEW : step + 1);
  };

  const googlePending = step === 4 && cal?.mode === 'google' && !cal.google.connected;
  const nextLabel = step === REVIEW ? 'Finish setup' : fromReview ? 'Save and return to review' : step === 4 && (googlePending || !cal?.activeEmail) ? 'Set up later' : 'Continue';

  const team = orgName || 'your organization';
  const heads: { title: string; lede: string; required: string }[] = [
    {
      title: 'Your details',
      lede: returning
        ? `Some details have been added to officer profiles since you joined ${team}. Check what is recorded for you and complete what is missing.`
        : `These details let the other officers of ${team} reach you. They are saved to your profile and can be changed later in Settings.`,
      required: profile.subteamLocked ? 'a phone number and your birthday (month and day).' : 'a phone number, your birthday (month and day) and at least one team.',
    },
    {
      title: 'About you',
      lede: 'How you prefer to be addressed and other ways to reach you. Other officers see these on your profile.',
      // One of the two emails decides the sign-in address, so it is read-only here. An owner
      // changes their own on their record on the Officers page; anyone else asks an admin.
      required: !profile.emails
        ? 'nothing on this step. Every field is optional.'
        : data.user.isOwner
          ? 'nothing on this step. The email that decides your sign-in is read-only here: change it on your own record on the Officers page.'
          : 'nothing on this step. The email that decides your sign-in is shown read-only: only an admin can change it.',
    },
    { title: 'Your role', lede: 'Your title in the organization, when you expect to graduate and your LinkedIn. Your teams come from your invitation; an administrator can correct these later.', required: 'nothing on this step. Every field is optional.' },
    { title: 'Calendar', lede: 'Choose where invitations to organization events are sent, so they appear in your own calendar. This can be changed later in Settings.', required: 'nothing on this step. Calendar setup can be completed later in Settings.' },
    { title: 'Home widgets', lede: 'Choose what your Home page shows first. Widgets can be added, removed and resized on Home at any time.', required: 'nothing on this step.' },
    { title: 'Review', lede: 'Check your details before finishing. Select Edit to change a section; you return here afterwards. Finishing opens the dashboard.', required: 'the required details in the first section. Everything else can be left as it is.' },
  ];

  const p = profile.profile;
  const fact = (v: string | null | undefined) => (v && v.trim() ? v : <span class="review-empty">Not provided</span>);
  const editAction = (to: number, label: string) => (
    <button class="linkish" type="button" onClick={() => void goTo(to, true)} disabled={busy} aria-label={`Edit ${label}`} data-onb-edit={to}>
      Edit
    </button>
  );

  let body: preact.ComponentChildren = null;
  if (step === 4)
    body = (
      <StepSection title="Calendar invitations">
        <div class="onb-form">
          <CalendarPanel next="/onboarding" onState={setCal} />
        </div>
      </StepSection>
    );
  if (step === 5)
    body = (
      <StepSection title="Widgets on your Home page">
        <div class="onb-form">
          <fieldset class="fieldset">
            <legend class="visually-hidden">Widgets for your Home page</legend>
            <div class="choice-row">
              {onboardingChoices.map((w) => (
                <label class="choice" key={w.id}>
                  <input
                    type="checkbox"
                    value={w.id}
                    checked={picked.has(w.id)}
                    onChange={(e) => {
                      const s = new Set(picked);
                      (e.target as HTMLInputElement).checked ? s.add(w.id) : s.delete(w.id);
                      setPicked(s);
                    }}
                  />
                  <span class="choice-title">{w.title}</span>
                  <span class="choice-sub">{WIDGET_SUB[w.id] ?? 'Available on Home'}</span>
                </label>
              ))}
            </div>
          </fieldset>
          <p class="field-hint" aria-live="polite" data-widget-count>
            {picked.size ? `${picked.size} widget${picked.size === 1 ? '' : 's'} selected. The layout is saved to your account and is the same on every device.` : 'No widgets selected. Home starts empty, and widgets can be added there later.'}
          </p>
        </div>
      </StepSection>
    );
  if (step === REVIEW)
    body = (
      <>
        <StepSection title="Your details" action={editAction(1, 'your details')} data-onb-summary="required">
          <dl class="review-list">
            <dt>Name</dt>
            <dd>{ob.name}</dd>
            <dt>Phone</dt>
            <dd>{fact(p?.phone)}</dd>
            <dt>Birthday</dt>
            <dd>{fact(birthdayText(p?.birthday))}</dd>
            <dt>Teams</dt>
            <dd>{fact(teamNames(p?.subteams.length ? p.subteams : ob.subteams))}</dd>
          </dl>
        </StepSection>
        <StepSection title="About you" action={editAction(2, 'about you')} data-onb-summary="about">
          <dl class="review-list">
            <dt>Preferred name</dt>
            <dd>{fact(p?.preferredName)}</dd>
            <dt>Pronouns</dt>
            <dd>{fact(p?.pronouns)}</dd>
            <dt>School email</dt>
            <dd>{fact(profile.emails?.schoolEmail ?? p?.schoolEmail)}</dd>
            <dt>Personal email</dt>
            <dd>{fact(profile.emails?.personalEmail ?? p?.personalEmail)}</dd>
            <dt>Sign-in</dt>
            <dd data-onb-summary-sign-in>{signInUsesText(profile.emails?.signInUses)}</dd>
          </dl>
        </StepSection>
        <StepSection title="Your role" action={editAction(3, 'your role')} data-onb-summary="role">
          <dl class="review-list">
            <dt>Title</dt>
            <dd>{fact(p?.title)}</dd>
            <dt>Graduation date</dt>
            <dd>{fact(p?.gradDate)}</dd>
            <dt>LinkedIn</dt>
            <dd>{fact(p?.linkedin)}</dd>
            <dt>Start term</dt>
            <dd>{p?.startTerm ?? ob.startTerm}</dd>
          </dl>
        </StepSection>
        <StepSection title="Calendar" action={editAction(4, 'calendar')} data-onb-summary="calendar">
          <dl class="review-list">
            <dt>Calendar email</dt>
            <dd>{cal ? (cal.activeEmail ?? <span class="review-empty">Not set. It can be added later in Settings.</span>) : <span class="review-empty">Loading…</span>}</dd>
            <dt>Delivery</dt>
            <dd>{cal ? (cal.mode === 'google' ? (cal.google.connected ? 'Google Calendar sync' : 'Google Calendar sync, not connected yet') : '.ics email invitations') : <span class="review-empty">Loading…</span>}</dd>
          </dl>
        </StepSection>
        <StepSection title={<>Home widgets <span class="onb-count">({picked.size})</span></>} action={editAction(5, 'home widgets')} data-onb-summary="widgets">
          <p class="onb-sec-note" style={{ color: 'var(--text)' }}>
            {picked.size ? onboardingChoices.filter((w) => picked.has(w.id)).map((w) => w.title).join(', ') : <span class="review-empty">None selected</span>}
          </p>
        </StepSection>
      </>
    );

  const section = SECTIONS[step];
  const h = heads[step - 1]!;
  return (
    <div class={`onb${hideLogo ? ' onb--intro' : ''}`} data-step={step} data-intro={intro ? 'on' : 'off'}>
      <a class="skip-link" href="#step-title">
        Skip to setup
      </a>
      <header class="onb-top">
        <span class="onb-logo-slot">
          <ShellLogo />
        </span>
        <span class="onb-user">
          <span class="onb-user-name" data-onb-user>
            Signed in as {ob.name}
          </span>
        </span>
      </header>
      <div class="onb-main">
        <div class="onb-col">
          <Stepper steps={STEPS} current={step - 1} reached={reached - 1} label="Account setup" disabled={busy} onGo={(i) => void jump(i + 1)} canGo={() => hasProfileRef.current} />
          <section class="onb-step" aria-busy={busy || undefined} aria-labelledby="step-title">
            <StepHead index={step - 1} total={STEPS.length} title={h.title} lede={h.lede} required={h.required} titleRef={titleRef} />
            {/* The three profile stages share one mounted form, so nothing typed is lost between them. */}
            <div hidden={!section} data-onb-profile>
              <StepSection title={section === 'about' ? 'Name and contact' : section === 'role' ? 'Role' : 'Contact and teams'}>
                <ProfileForm data={profile} brand showSave={false} handle={profileRef} onSaved={setProfile} section={section ?? 'basics'} canPickDesign={data.user.isOwner || data.user.role === 'leadership'} />
                {step === 3 && (
                  <p class="field-hint" data-start-term>
                    Start term: {ob.startTerm}. It is set automatically when you join; an administrator can change it later.
                  </p>
                )}
              </StepSection>
            </div>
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
            <button class="btn" type="button" onClick={back} disabled={step === 1 || busy} data-onb-back>
              {fromReview ? 'Back to review' : 'Back'}
            </button>
            <span class="onb-foot-spacer" />
            <button class="linkish" type="button" onClick={() => void finishLater()} disabled={busy} data-finish-later>
              Save and finish later
            </button>
            <button class="btn btn--primary" type="button" onClick={() => void next()} disabled={busy} data-onb-next>
              {busy ? 'Saving…' : nextLabel}
            </button>
            <p class="onb-foot-note" data-finish-later-note>
              Save and finish later saves this step and signs you out. Your setup resumes at this step the next time you sign in, on any device, including after your invitation link has
              expired.
            </p>
          </footer>
        </div>
      </div>
    </div>
  );
}

/**
 * The welcome intro is the first step of the flow; it hands over to the intake without a cut. It is
 * server-rendered (`pending`), so it shows from the very first paint instead of after the loading
 * state (B-8). Once the account is loaded the flow confirms it (`on`) or, for a resumed setup, lets
 * it fade away (`leaving`).
 */
type IntroState = 'pending' | 'on' | 'late' | 'leaving' | 'held' | 'off';
export default function OnboardingPage({ media }: { media?: HelloMedia }) {
  const [intro, setIntro] = useState<IntroState>('pending');
  const user = useRef<string | undefined>(undefined);
  // The inline script hid the overlay before the first paint (a Google return, the unavailable page,
  // or this browser has seen the intro before, R-4): hold it until the account says whether it is wanted.
  useLayoutEffect(() => {
    if (document.documentElement.classList.contains(OFF_CLASS)) setIntro('held');
  }, []);
  const finished = useRef(false);
  const decide = (on: boolean, userId?: string) => {
    user.current = userId;
    // It already played (a press before the account had loaded): remember it for this account now.
    if (finished.current && on && userId) rememberIntro(userId);
    const wanted = on && !(userId && seenIntro().includes(userId));
    // A resumed setup (or one that started on another device) counts as having seen it.
    if (!on && userId) rememberIntro(userId);
    setIntro((cur) => {
      if (cur === 'off') return 'off';
      if (cur === 'held') {
        if (!wanted) return 'off';
        // Someone else saw it in this browser; this invitee still gets it, faded in over the loading state.
        document.documentElement.classList.remove(OFF_CLASS);
        return 'late';
      }
      return wanted ? 'on' : 'leaving';
    });
  };
  const done = () => {
    finished.current = intro !== 'leaving';
    if (user.current && intro !== 'leaving') rememberIntro(user.current);
    setIntro('off');
  };
  const shown = intro === 'pending' || intro === 'on' || intro === 'late' || intro === 'leaving';
  return (
    <>
      {/* The intro owns the logo until it unmounts, including a late account decision during playback. */}
      <OnboardingFlow intro={shown} hideLogo={shown} onIntroStart={decide} />
      {shown && <WelcomeIntro onDone={done} leaving={intro === 'leaving'} late={intro === 'late'} media={media} />}
    </>
  );
}
