import { markGreetingSignedOut } from '../home/browserGreeting';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../../lib/api/client';
import type { CalendarSettings, OnboardingState, ProfileResponse, WidgetPlacement, CurrentUser } from '../../../lib/contracts';
import { forgetDrafts } from '../../../lib/drafts';
import { postSignOut } from '../../../lib/session';
import { applyChoices, choiceOf, layoutForChoices } from '../../widgets/catalog';
import { ProfileForm, type ProfileFormHandle } from '../ProfileForm';
import { StepFoot, StepHead, StepNotice, StepSection, Stepper, type StepError } from '../../components/SetupShell';
import { ShellLogo } from '../../onboarding/LogoMark';
import { rememberIntro } from '../../onboarding/introEarly';
import { STEPS, TOTAL, REVIEW, SECTIONS, stepHead } from './steps';
import { LoadError, Unavailable } from './Unavailable';
import { WidgetsStep } from './WidgetsStep';
import { ReviewStep } from './ReviewStep';

type Loaded = { user: CurrentUser; onboarding: OnboardingState };

/**
 * First sign-in: the welcome intro, then the intake
 * in four saved stages and a review. Stages 1 to 3 are the profile (your details, about
 * you, your role), 4 is the optional Calendar and widgets, and Review lists everything with an Edit
 * action per section before finishing. Calendar delivery is chosen alongside widgets (and can change later in Settings). Each stage saves when you leave it
 * and the place is saved too (stages 1 to 4; Review resumes at stage 4), so the flow
 * resumes where it stopped, from any browser, however long ago the invitation was. The intro
 * ends on the header logo, which stays put while the stages appear.
 */
export function OnboardingFlow({ intro, hideLogo, onIntroStart }: { intro: boolean; hideLogo: boolean; onIntroStart: (on: boolean, userId?: string) => void }) {
  const [calendarChoice,setCalendarChoice] = useState<CalendarSettings|null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [data, setData] = useState<Loaded | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [step, setStep] = useState(1);
  /** The furthest stage opened so far (1 to 5): the stepper links back to these. */
  const [reached, setReached] = useState(1);
  /** Editing a section from Review: the stage's main action returns there. */
  const [fromReview, setFromReview] = useState(false);
  const [busy, setBusy] = useState(false);
  const [stepError, setStepError] = useState<StepError | null>(null);
  const [profile, setProfile] = useState<ProfileResponse | null>(null);
  const [orgName, setOrgName] = useState('');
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
        // Resume at the saved step, never past the basics until they're saved.
        const cap = me.onboarding.hasProfile ? TOTAL : 1;
        const s = Math.min(me.onboarding.step, cap);
        setStep(s);
        setReached(s);
        history.replaceState({ step: s }, '', location.pathname);
        // The intro is the first thing a person sees, not something to sit through again on resume.
        onIntroStart(s === 1, me.user.id);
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
      return; // nobody is signed in, so a request here would go to sign-in instead of saying why
    }
    void api('calendarGet').then(setCalendarChoice, () => {});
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
      requestAnimationFrame(() => {
        // Not from a field already in use: what is typed next would be lost.
        if (!document.activeElement?.closest('[data-onb-profile]')) document.getElementById('step-title')?.focus({ preventScroll: true });
      });
    }
  }, [intro]);
  useLayoutEffect(() => {
    if (focusNext.current && !intro) {
      focusNext.current = false;
      titleRef.current?.focus();
    }
  }, [step, intro]);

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
    forgetDrafts(data.user.id);
    postSignOut();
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

  const nextLabel = step === REVIEW ? 'Finish setup' : fromReview ? 'Save and return to review' : 'Continue';

  const team = orgName || 'your organization';

  let body: preact.ComponentChildren = null;
  if (step === 4) body = <WidgetsStep picked={picked} onPick={setPicked} onCalendar={setCalendarChoice} />;
  if (step === REVIEW) body = <ReviewStep onboarding={ob} profile={profile} picked={picked} calendar={calendarChoice} orgName={orgName} busy={busy} onEdit={(to) => void goTo(to, true)} />;

  const section = SECTIONS[step];
  const h = stepHead(step, { returning, profile, team, isOwner: data.user.isOwner });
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
                <ProfileForm data={profile} handle={profileRef} onSaved={setProfile} section={section ?? 'basics'} onSection={(to) => void goTo(to === 'basics' ? 1 : to === 'about' ? 2 : 3)} />
                {step === 3 && (
                  <p class="field-hint" data-start-term>
                    Start term: {ob.startTerm}. It is set automatically when you join; someone who can edit officers can change it later.
                  </p>
                )}
              </StepSection>
            </div>
            {body}
            <StepNotice error={stepError} busy={busy} />
          </section>
          <StepFoot
            busy={busy}
            back={back}
            backLabel={fromReview ? 'Back to review' : 'Back'}
            noBack={step === 1}
            next={() => void next()}
            nextLabel={nextLabel}
            note={
              <p class="onb-foot-note" data-finish-later-note>
                Save and finish later saves this step and signs you out. Your setup resumes at this step the next time you sign in, on any device, including after your invitation link has
                expired.
              </p>
            }
          >
            <button class="linkish" type="button" onClick={() => void finishLater()} disabled={busy} data-finish-later>
              Save and finish later
            </button>
          </StepFoot>
        </div>
      </div>
    </div>
  );
}
