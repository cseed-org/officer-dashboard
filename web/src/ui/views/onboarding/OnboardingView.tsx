import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { WelcomeIntro, type HelloMedia } from '../../onboarding/WelcomeIntro';
import { OFF_CLASS, rememberIntro, seenIntro } from '../../onboarding/introEarly';
import { OnboardingFlow } from './OnboardingFlow';

/**
 * The welcome intro is the first step of the flow; it hands over to the intake without a cut. It is
 * server-rendered (`pending`), so it shows from the very first paint instead of after the loading
 * state. Once the account is loaded the flow confirms it (`on`) or, for a resumed setup, lets
 * it fade away (`leaving`).
 */
type IntroState = 'pending' | 'on' | 'late' | 'leaving' | 'held' | 'off';
export default function OnboardingView({ media }: { media?: HelloMedia }) {
  const [intro, setIntro] = useState<IntroState>('pending');
  const user = useRef<string | undefined>(undefined);
  // The inline script hid the overlay before the first paint (the unavailable page,
  // or this browser has seen the intro before): hold it until the account says whether it is wanted.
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
