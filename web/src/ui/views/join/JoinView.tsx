import { useEffect, useState } from 'preact/hooks';
import { api, type ResponseOf } from '../../../lib/api/client';
import { forgetDrafts } from '../../../lib/drafts';
import { Sapling } from '../../brand/Sapling';
import { errorMessage } from '../../components/states';
import { markGreetingSignedOut } from '../home/browserGreeting';

/**
 * /join?invite=<token>, a group's invite link. The server decides with the email Cloudflare
 * confirmed for this browser; this page shows only that email, and never who is in the group. A
 * refused sign-in comes back as ?error= without the token, so the tab keeps it for another try.
 */
const KEY = 'cseed-group-invite';
function linkToken(params: URLSearchParams): string {
  const fromUrl = params.get('invite') ?? '';
  try {
    if (fromUrl) sessionStorage.setItem(KEY, fromUrl);
    else if (params.get('error')) return sessionStorage.getItem(KEY) ?? '';
  } catch {
    /* storage blocked: only the address counts */
  }
  return fromUrl;
}

/** Errors that say nothing about the link: it can be tried again. */
const RETRY: Record<string, string> = {
  own_invite: 'This Discord account already has an invite of its own. Sign in with that invite, or continue with another Discord account.',
  state: 'The sign-in took too long. Try again.',
  discord: 'Discord sign-in failed. Try again.',
};

type Me = ResponseOf<'me'>;

export default function JoinView() {
  const [params] = useState(() => new URLSearchParams(location.search));
  const [token] = useState(() => linkToken(params));
  const error = params.get('error');
  const [preview, setPreview] = useState<ResponseOf<'joinPreview'> | null>(null);
  const [failure, setFailure] = useState('');
  const [tries, setTries] = useState(0);
  const [me, setMe] = useState<Me | null>(null);
  useEffect(() => {
    api('me').then(setMe, () => setMe(null));
  }, []);
  useEffect(() => {
    if (!token) return;
    setFailure('');
    api('joinPreview', { query: { token } }).then(setPreview, (e) => setFailure(errorMessage(e)));
  }, [token, tries]);

  const refused = !token || (preview ? !preview.valid : error === 'unavailable');
  const state = me ? 'signed-in' : refused ? 'refused' : preview?.valid ? 'valid' : failure ? 'failed' : 'loading';
  const title = { 'signed-in': 'You’re signed in already', refused: 'This link can’t be used', valid: 'Join the officer team', failed: 'We couldn’t check this link', loading: 'Checking your link…' }[state];
  return (
    <section class="auth-card" aria-labelledby="join-h" data-join={state}>
      <span class="wordmark-mark" aria-hidden="true"><Sapling /></span>
      <h1 id="join-h" aria-live="polite">{title}</h1>
      {state === 'valid' && error && RETRY[error] && <p class="notice notice--negative" role="alert" data-join-error={error}>{RETRY[error]}</p>}
      {me && <SignedIn me={me} token={token} />}
      {state === 'refused' && (
        <>
          <p class="flush">Ask the person who invited you. The link may have ended, or your email may not be on it.</p>
          {preview?.email && <p class="flush muted small">You came in as <strong data-join-email>{preview.email}</strong>. If they invited another address of yours, tell them.</p>}
          <a class="btn btn--block" href="/login">Already joined? Sign in</a>
        </>
      )}
      {state === 'valid' && (
        <>
          <p class="flush muted">You were invited as <strong data-join-email>{preview!.email}</strong>. Sign in with Discord to join. The account you choose is the one you’ll sign in with from now on.</p>
          <a class="btn btn--primary btn--block" href={`/auth/login?group=${encodeURIComponent(token)}`} data-join-continue>Continue with Discord</a>
        </>
      )}
      {state === 'failed' && (
        <>
          <p class="notice notice--negative" role="alert">{failure}</p>
          <button type="button" class="btn btn--block" onClick={() => setTries(tries + 1)}>Try again</button>
        </>
      )}
    </section>
  );
}

/** Whoever is signed in here isn't joining: go on as them, or sign out and use the link. */
function SignedIn({ me, token }: { me: Me; token: string }) {
  const forget = () => {
    markGreetingSignedOut(me.user.id);
    forgetDrafts(me.user.id);
  };
  return (
    <>
      <p class="flush">This browser is signed in as <strong>{me.user.name}</strong>.</p>
      <a class="btn btn--primary btn--block" href={me.onboarding ? '/onboarding' : '/'}>{me.onboarding ? 'Finish your setup' : 'Go to the dashboard'}</a>
      {token && (
        <form method="post" action="/auth/logout" onSubmit={forget}>
          <input type="hidden" name="next" value={`/join?invite=${token}`} />
          <button type="submit" class="btn btn--block" data-join-sign-out>Sign out and use this link</button>
        </form>
      )}
    </>
  );
}
