/**
 * Full-page record links: `/events/<id>` is the same page as `/events?id=<id>`, with the
 * panel laid out as a page. The Go server (server/internal/web) and the dev server
 * (web/integrations/records.mjs) serve the list page's HTML for these paths; lib/nav.ts reads the id
 * back into the query, so pages see the same parameters either way. No imports: that
 * integration loads this file.
 */
export interface RecordRoute {
  /** The path before the id: `/events` in `/events/<id>`. */
  prefix: string;
  /** The list page that renders the record's panel. */
  list: string;
  /** The query parameter the list page opens the panel with. */
  param: string;
  /** The list page's name, for the page's "Back to …" link (the sidebar's label). */
  label: string;
  /** Segments under `prefix` that are not ids. */
  reserved?: string[];
  /** Fixed parameters the panel also needs (its tab). */
  extra?: Record<string, string>;
}

export const RECORD_ROUTES: RecordRoute[] = [
  { prefix: '/events', list: '/events', param: 'id', label: 'Events', reserved: ['import'] },
  { prefix: '/requests', list: '/finance', param: 'id', label: 'Requests & Finance', reserved: ['new'] },
  { prefix: '/design', list: '/design', param: 'id', label: 'Design' },
  { prefix: '/meeting-notes', list: '/meeting-notes', param: 'id', label: 'Meeting Notes' },
  { prefix: '/members', list: '/members', param: 'person', label: 'Members' },
  { prefix: '/officers', list: '/officers', param: 'person', label: 'Board/Officers' },
  { prefix: '/contacts', list: '/contacts', param: 'person', label: 'External Contacts' },
  { prefix: '/buildspace', list: '/buildspace-launchpad', param: 'person', label: 'Buildspace + Launchpad', reserved: ['projects', 'programs'] },
  { prefix: '/buildspace/projects', list: '/buildspace-launchpad', param: 'project', label: 'Buildspace + Launchpad' },
  { prefix: '/buildspace/programs', list: '/buildspace-launchpad', param: 'program', label: 'Programs', extra: { tab: 'programs' } },
];

const trim = (p: string) => p.replace(/\/+$/, '') || '/';

/** The record a path addresses (`/events/ev-1` → events, `ev-1`), or null. */
export function recordAt(pathname: string): { route: RecordRoute; id: string } | null {
  const p = trim(pathname);
  const i = p.lastIndexOf('/');
  if (i <= 0) return null;
  const route = RECORD_ROUTES.find((r) => r.prefix === p.slice(0, i));
  let id: string;
  try {
    id = decodeURIComponent(p.slice(i + 1)); // checked decoded, as the Go server does
  } catch {
    return null;
  }
  if (!route || !id || id.startsWith('.') || id.includes('/') || route.reserved?.includes(id)) return null;
  return { route, id };
}

/** The page that serves a path: a record's list page, else the path itself. */
export const pageOf = (pathname: string) => recordAt(pathname)?.route.list ?? trim(pathname);

/** The record route a list page opens with `param`, if it has one. */
export const routeFor = (list: string, param: string) => RECORD_ROUTES.find((r) => r.list === trim(list) && r.param === param);

/** `/events/<id>` plus any other parameters (the route's own are dropped). */
export function recordHref(route: RecordRoute, id: string, rest?: URLSearchParams): string {
  const q = new URLSearchParams(rest);
  q.delete(route.param);
  for (const [k, v] of Object.entries(route.extra ?? {})) if (q.get(k) === v) q.delete(k);
  const s = q.toString();
  return `${route.prefix}/${encodeURIComponent(id)}${s ? `?${s}` : ''}`;
}

/** A URL in its list form: `/events/ev-1?x=1` → `/events?x=1&id=ev-1`. Others unchanged. */
export function listUrl(url: URL): URL {
  const at = recordAt(url.pathname);
  if (!at) return url;
  const out = new URL(url.href);
  out.pathname = at.route.list;
  for (const [k, v] of Object.entries(at.route.extra ?? {})) out.searchParams.set(k, v);
  out.searchParams.set(at.route.param, at.id);
  return out;
}
