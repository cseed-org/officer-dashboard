import type { HelloMedia } from '../onboarding/WelcomeIntro';
import OnboardingView from '../views/onboarding/OnboardingView';

export default function OnboardingPage({ media }: { media?: HelloMedia }) {
  return <OnboardingView media={media} />;
}
