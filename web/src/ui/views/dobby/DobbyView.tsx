import { useEffect, useState } from 'preact/hooks';
import { Icon } from '../../components/Icon';
import { PageActions } from '../../components/kit';
import { Empty } from '../../components/states';
import './dobby.css';

/** How long Dobby may take before the page says that it isn't answering. */
const PATIENCE_MS = 10_000;

/**
 * Dobby's own site in a frame. It signs people in through GET /api/dobby/sign-in, without a click.
 * The browser doesn't tell this page whether a site of another origin loaded or failed: a refused
 * connection fires `load` too. So a line under the frame always says what to do when it stays empty.
 * No `sandbox`: Dobby's forms and its recorder, which opens in a tab, need all that it would take away.
 */
export default function DobbyView({ url }: { url: string | null }) {
  const [attempt, setAttempt] = useState(0);
  const [state, setState] = useState<'loading' | 'loaded' | 'late'>('loading');
  useEffect(() => {
    if (state !== 'loading') return;
    const timer = setTimeout(() => setState('late'), PATIENCE_MS);
    return () => clearTimeout(timer);
  }, [state, attempt]);
  if (!url) return <Empty title="Dobby has no page here">This dashboard isn't connected to Dobby's page. Whoever runs the server can set its address.</Empty>;
  const again = () => {
    setState('loading');
    setAttempt((n) => n + 1);
  };
  const retry = <button type="button" class="btn btn--small" onClick={again}>Try again</button>;
  return (
    <div class="dobby">
      <PageActions>
        <a class="btn" href={url} target="_blank" rel="noopener noreferrer">
          <Icon name="external" size={16} />
          Open in a new tab
        </a>
      </PageActions>
      {state === 'late' && (
        <div class="notice notice--negative dobby-late" role="alert">
          <span>Dobby isn't answering. It may be offline or restarting. The rest of the dashboard works as usual.</span>
          {retry}
        </div>
      )}
      <div class="dobby-frame">
        {state === 'loading' && <p class="dobby-wait" role="status">Opening Dobby…</p>}
        <iframe key={attempt} src={`${url}/`} title="Dobby" onLoad={() => setState('loaded')} />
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
