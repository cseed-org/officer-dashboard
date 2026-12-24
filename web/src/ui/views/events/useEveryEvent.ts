import { useCallback, useEffect, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import type { Loadable } from '../../../lib/api/useApi';
import type { EventsListItem } from '../../../lib/contracts';

/** Every event that matches `q`, from all pages of the list. Loading again keeps the events that are shown. */
export function useEveryEvent(q: string, enabled = true): Loadable<EventsListItem[]> & { reload: () => void } {
  const [found, setFound] = useState<{ q: string; state: Loadable<EventsListItem[]> }>({ q, state: { status: 'loading' } });
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    const ctrl = new AbortController();
    const set = (state: Loadable<EventsListItem[]>) => !ctrl.signal.aborted && setFound({ q, state });
    setFound((f) => (f.q === q && f.state.status === 'ready' ? f : { q, state: { status: 'loading' } }));
    void (async () => {
      const items: EventsListItem[] = [];
      let cursor: string | undefined;
      do {
        const page = await api('eventsList', { query: { when: 'all', q: q || undefined, limit: 200, cursor }, signal: ctrl.signal });
        items.push(...page.items);
        cursor = page.nextCursor ?? undefined;
      } while (cursor);
      set({ status: 'ready', data: items });
    })().catch((error) => set({ status: 'error', error }));
    return () => ctrl.abort();
  }, [q, enabled, tick]);
  const reload = useCallback(() => setTick((t) => t + 1), []);
  return { ...(enabled && found.q === q ? found.state : { status: 'loading' as const }), reload };
}
