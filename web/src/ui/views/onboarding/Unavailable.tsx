import { useEffect, useRef } from 'preact/hooks';
import { postSignOut } from '../../../lib/session';
import { StepSection } from '../../components/SetupShell';
import { LogoImages } from '../../onboarding/LogoMark';

/** Moves focus to the screen's heading once, so screen readers start there. */
function useFocusOnMount() {
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => ref.current?.focus(), []);
  return ref;
}

export function LoadError({ error, onRetry }: { error: unknown; onRetry: () => void }) {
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
              <button class="btn btn--text" onClick={postSignOut}>
                Sign out
              </button>
            </div>
          </section>
        </div>
      </div>
    </div>
  );
}

export function Unavailable() {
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
