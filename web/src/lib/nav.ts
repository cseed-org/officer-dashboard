/**
 * Tiny same-page router: detail panels and tabs live in the query string. Links to the
 * current page update history without a reload; other links navigate normally. A record's
 * full-page path (`/events/<id>`, lib/records.ts) is the same page: its id reads back as the
 * panel's parameter, so `/events/ev-1` looks like `/events?id=ev-1` to the page.
 */
import { useEffect, useState } from 'preact/hooks';
import { listUrl, pageOf, recordAt, recordHref } from './records';

const EVT = 'cseed:locationchange';

export function navigate(url: string, opts: { replace?: boolean } = {}) {
  const next = new URL(url, location.href);
  if (pageOf(next.pathname) !== pageOf(location.pathname)) {
    location.assign(next.href);
    return;
  }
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
  navigate(route && id ? recordHref(route, id, url.searchParams) : url.pathname + url.search, opts);
}

/** Path and parameters: a record's page and its panel differ only in the path. */
const here = () => `${location.pathname}?${currentParams()}`;

/** The current query string, re-rendering on back/forward and navigate(). */
export function useSearch(): URLSearchParams {
  const [search, setSearch] = useState(() => (typeof location === 'undefined' ? '?' : here()));
  useEffect(() => {
    const on = () => setSearch(here());
    addEventListener('popstate', on);
    addEventListener(EVT, on);
    on();
    return () => {
      removeEventListener('popstate', on);
      removeEventListener(EVT, on);
    };
  }, []);
  return new URLSearchParams(search.slice(search.indexOf('?') + 1));
}

let installed = false;
/** Intercept plain clicks on links to the current page (installed once per page). */
export function interceptSamePageLinks() {
  if (installed || typeof document === 'undefined') return;
  installed = true;
  document.addEventListener('click', (e) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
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
