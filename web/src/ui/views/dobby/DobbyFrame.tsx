import { useEffect, useState } from 'preact/hooks';
import './dobby.css';

/** How long Dobby may take before the page says that it isn't answering. */
const PATIENCE_MS = 10_000;

/**
 * One page of Dobby's own site in a frame. Dobby signs people in through GET /api/dobby/sign-in, without a click.
 * The browser doesn't tell this page whether a site of another origin loaded or failed: a refused
 * connection fires `load` too. So a line under the frame always says what to do when it stays empty.
 * The sandbox keeps the frame from moving the whole window. It allows what Dobby uses: its cookie
 * (same-origin), its forms, and the recorder in a tab without a sandbox. Chromium and Firefox follow Dobby's
 * Refresh header, which brings an admin back after they are confirmed again, without allow-scripts too: it
 * is kept in case Safari needs it.
 */
const SANDBOX = 'allow-forms allow-same-origin allow-scripts allow-popups allow-popups-to-escape-sandbox';

export function DobbyFrame({ src }: { src: string }) {
  const [attempt, setAttempt] = useState(0);
  const [state, setState] = useState<'loading' | 'loaded' | 'late'>('loading');
  useEffect(() => {
    if (state !== 'loading') return;
    const timer = setTimeout(() => setState('late'), PATIENCE_MS);
    return () => clearTimeout(timer);
  }, [state, attempt]);
  const again = () => {
    setState('loading');
    setAttempt((n) => n + 1);
  };
  const retry = <button type="button" class="btn btn--small" onClick={again}>Try again</button>;
  return (
    <div class="dobby">
      {state === 'late' && (
        <div class="notice notice--negative dobby-late" role="alert">
          <span>Dobby isn't answering. It may be offline or restarting. The rest of the dashboard works as usual.</span>
          {retry}
        </div>
      )}
      <div class="dobby-frame">
        {state === 'loading' && <p class="dobby-wait" role="status">Opening Dobby…</p>}
        <iframe key={attempt} src={src} title="Dobby" sandbox={SANDBOX} onLoad={() => setState('loaded')} />
      </div>
      {state === 'loaded' && (
        <p class="dobby-help">
          <span>If Dobby doesn't show up here, it may be offline.</span>
          <button type="button" class="btn btn--text btn--small" onClick={again}>Try again</button>
        </p>
      )}
    </div>
  );
}
