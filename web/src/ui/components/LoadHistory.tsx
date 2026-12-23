import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { nowhere } from './panel';
import { errorMessage, Notice } from './states';

/**
 * The button that loaded a page of history leaves with it (callers key this by the cursor): the
 * next one in the same list takes its focus. Set before loading, because the next one is on the
 * page before `load` returns.
 */
let followOn: Element | null = null;

/** An explicit history page, cancelled when its cohort/account view changes. */
export function LoadHistory({ load }: { load: (signal: AbortSignal) => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const button = useRef<HTMLButtonElement>(null);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  useLayoutEffect(() => {
    if (!followOn?.contains(button.current)) return;
    if (nowhere()) button.current?.focus({ preventScroll: true });
    followOn = null;
  }, []);
  return <div class="stack stack--tight">
    <button type="button" class="linkish" ref={button} disabled={busy} onClick={async () => {
      const ctrl = new AbortController(); active.current = ctrl; setBusy(true); setError('');
      const list = button.current!.closest('dialog, main');
      followOn = list;
      try {
        await load(ctrl.signal);
        if (!list?.isConnected) return;
        // After the last page there is no button.
        requestAnimationFrame(() => requestAnimationFrame(() => {
          if (nowhere()) (list?.querySelector<HTMLElement>('[tabindex="-1"]:is(h1, h2, h3)') ?? document.getElementById('main'))?.focus({ preventScroll: true });
        }));
      } catch (error) { if (!ctrl.signal.aborted) setError(errorMessage(error)); }
      finally { if (followOn === list) followOn = null; if (!ctrl.signal.aborted) setBusy(false); }
    }}>{busy ? 'Loading activity…' : 'Load older activity'}</button>
    {error && <Notice tone="negative">{error}</Notice>}
  </div>;
}

export function mergeActivity<T extends { id: string; date: string; createdAt: number }>(old: T[], more: T[]): T[] {
  const byId = new Map(old.map((a) => [a.id, a]));
  for (const a of more) byId.set(a.id, a);
  return [...byId.values()].sort((a, b) => {
    if (a.date !== b.date) return a.date < b.date ? 1 : -1;
    if (a.createdAt !== b.createdAt) return b.createdAt - a.createdAt;
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  });
}
