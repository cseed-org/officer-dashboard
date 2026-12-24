import { useEffect, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import type { Loadable } from '../../../lib/api/useApi';
import type { EventsListItem } from '../../../lib/contracts';

/** Events, and the number of the load that brought them. */
export interface LoadedEvents {
  items: EventsListItem[];
  load: number;
}

/** Every event that matches `q`, from all pages of the list. A higher `load` reads them again and keeps those that are shown meanwhile. */
export function useEveryEvent(q: string, load: number, enabled = true): Loadable<LoadedEvents> {
  const [found, setFound] = useState<{ q: string; state: Loadable<LoadedEvents> }>({ q, state: { status: 'loading' } });
  useEffect(() => {
    if (!enabled) return;
    const ctrl = new AbortController();
    const set = (state: Loadable<LoadedEvents>) => !ctrl.signal.aborted && setFound({ q, state });
    setFound((f) => (f.q === q && f.state.status === 'ready' ? f : { q, state: { status: 'loading' } }));
    void (async () => {
      const items: EventsListItem[] = [];
      let cursor: string | undefined;
      do {
        const page = await api('eventsList', { query: { when: 'all', q: q || undefined, limit: 200, cursor }, signal: ctrl.signal });
        items.push(...page.items);
        cursor = page.nextCursor ?? undefined;
      } while (cursor);
      set({ status: 'ready', data: { items, load } });
    })().catch((error) => set({ status: 'error', error }));
    return () => ctrl.abort();
  }, [q, enabled, load]);
  return enabled && found.q === q ? found.state : { status: 'loading' };
}
