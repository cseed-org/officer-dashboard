/**
 * Tiny same-page router: detail panels and tabs live in the query string. Links to the
 * current page update history without a reload; other links navigate normally. A record's
 * full-page path (`/events/<id>`, lib/records.ts) is the same page: its id reads back as the
 * panel's parameter, so `/events/ev-1` looks like `/events?id=ev-1` to the page.
 */
import { useEffect, useState } from 'preact/hooks';
import { listUrl, pageOf, recordAt, recordHref } from './records';

const EVT = 'cseed:locationchange';
/** Back or Forward changed the address, and nothing held the page (holdHistory). */
const MOVED = 'cseed:historymoved';
/** Back or Forward changed the address, before any form is asked. Settings cancels it to handle the move alone. */
export const MOVING = 'cseed:historymoving';

interface Hold {
  stay: () => boolean;
  link?: (to: URL, go: () => void) => boolean;
}
/** One per unsaved form, the last opened at the end: a form over another never replaces its hold. */
const holds: Hold[] = [];
/**
 * While a form has unsaved changes: `stay` runs when Back or Forward has left the form's
 * address, before the page follows. It returns true to keep the page as it is (having put the
 * address back). `link` runs before navigate() follows a link or a search result on this page;
 * it returns true when it takes over, and calls `go` if the person leaves after all. setParams()
 * does not ask: that is the page's own code, such as a form moving on once it is saved. With one
 * form over another the one on top is asked first, then the one under it. Returns the release.
 */
export function holdHistory(stay: Hold['stay'], link?: Hold['link']): () => void {
  const mine = { stay, link };
  holds.push(mine);
  return () => {
    const i = holds.indexOf(mine);
    if (i >= 0) holds.splice(i, 1);
  };
}
// One listener for the page: popstate reaches window's listeners in the order they were added,
// so a later one could not stop the earlier ones.
if (typeof window !== 'undefined') {
  window.addEventListener('popstate', (e) => {
    const moving = new Event(MOVING, { cancelable: true });
    dispatchEvent(moving);
    if (moving.defaultPrevented) return e.stopImmediatePropagation();
    if (![...holds].reverse().some((h) => h.stay())) dispatchEvent(new Event(MOVED));
  });
}

/** Follow a link. On this page a form with unsaved changes asks first (holdHistory). */
export function navigate(url: string, opts: { replace?: boolean } = {}) {
  const next = new URL(url, location.href);
  if (pageOf(next.pathname) !== pageOf(location.pathname)) return location.assign(next.href);
  const asking = [...holds];
  // Leaving the form on top goes on to the one under it, which may ask too.
  const go = () => {
    for (let h = asking.pop(); h; h = asking.pop()) if (h.link?.(next, go)) return;
    move(next, opts);
  };
  go();
}

function move(next: URL, opts: { replace?: boolean }) {
  history[opts.replace ? 'replaceState' : 'pushState'](null, '', next.pathname + next.search + next.hash);
  dispatchEvent(new Event(EVT));
}

/** The current query parameters, with a full-page record's id read back in (see above). */
export function currentParams(): URLSearchParams {
  return listUrl(new URL(location.href)).searchParams;
}

/**
 * Patch query params on the current URL (null removes one). On a full-page record the result
 * stays a full page while the record's parameter is still set, and is the list page otherwise.
 */
export function setParams(patch: Record<string, string | number | null | undefined>, opts: { replace?: boolean } = {}) {
  const url = listUrl(new URL(location.href));
  for (const [k, v] of Object.entries(patch)) {
    if (v === null || v === undefined || v === '') url.searchParams.delete(k);
    else url.searchParams.set(k, String(v));
  }
  const route = recordAt(location.pathname)?.route;
  const id = route && url.searchParams.get(route.param);
  move(new URL(route && id ? recordHref(route, id, url.searchParams) : url.pathname + url.search, location.href), opts);
}

/** Path and parameters: a record's page and its panel differ only in the path. */
const here = () => `${location.pathname}?${currentParams()}`;

/** The current query string, re-rendering on back/forward and navigate(). */
export function useSearch(): URLSearchParams {
  const [search, setSearch] = useState(() => (typeof location === 'undefined' ? '?' : here()));
  useEffect(() => {
    const on = () => setSearch(here());
    addEventListener(MOVED, on);
    addEventListener(EVT, on);
    on();
    return () => {
      removeEventListener(MOVED, on);
      removeEventListener(EVT, on);
    };
  }, []);
  return new URLSearchParams(search.slice(search.indexOf('?') + 1));
}

/** A left click with no key held: the page may take it. Any other opens a tab or window, the browser's own. */
export const plainClick = (e: MouseEvent) => e.button === 0 && !(e.metaKey || e.ctrlKey || e.shiftKey || e.altKey);

let installed = false;
/** Intercept plain clicks on links to the current page (installed once per page). */
export function interceptSamePageLinks() {
  if (installed || typeof document === 'undefined') return;
  installed = true;
  document.addEventListener('click', (e) => {
    if (e.defaultPrevented || !plainClick(e)) return;
    const a = (e.target as Element | null)?.closest?.('a');
    if (!a || !a.href || a.target || a.hasAttribute('download') || a.dataset.reload !== undefined) return;
    const url = new URL(a.href);
    if (url.origin !== location.origin) return;
    if (pageOf(url.pathname) !== pageOf(location.pathname)) return;
    if (url.search === location.search && url.hash) return; // in-page anchor
    e.preventDefault();
    navigate(url.pathname + url.search + url.hash);
  });
}
