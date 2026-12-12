/**
 * Every URL the UI builds. Details open in a panel on the list page and are addressed with
 * query strings; a record's full-page link (`/events/<id>`, lib/records.ts) is the same page.
 * See docs/frontend.md "Routes" for the table the Go server mirrors.
 */
const enc = encodeURIComponent;
const qs = (params: Record<string, string | number | null | undefined | false>) => {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== null && v !== '' && v !== false) p.set(k, String(v));
  const s = p.toString();
  return s ? `?${s}` : '';
};

export type FinanceTab = 'requests' | 'budgets' | 'reports' | 'periods';
export type AdminTab = 'users' | 'tokens' | 'audit';

const ADMIN_PANEL: Record<AdminTab, string> = { users: 'accounts', tokens: 'service-tokens', audit: 'audit-log' };

export const href = {
  home: '/',
  login: (next?: string) => `/login${qs({ next: next && next !== '/' ? next : null })}`,
  settings: '/settings',
  setup: '/setup',

  events: (o: { when?: 'upcoming' | 'past'; q?: string } = {}) => `/events${qs(o)}`,
  event: (id: string) => `/events?id=${enc(id)}`,
  eventImport: (eventId?: string) => `/events${qs({ import: 1, id: eventId })}`,
  eventNew: () => '/events?new=1',
  eventEdit: (id: string) => `/events?edit=${enc(id)}`,
  eventKit: (id: string) => `/events?kit=${enc(id)}`,
  eventDelete: (id: string) => `/events?delete=${enc(id)}`,

  calendar: (o: { view?: 'month' | 'week'; m?: string; w?: string } = {}) => `/calendar${qs({ ...o, view: o.view === 'month' ? null : o.view })}`,
  calendarItem: (id: string) => `/calendar?id=${enc(id)}`,
  newMeeting: (when?: string) => `/calendar${qs({ new: when ?? 1 })}`,

  finance: (tab?: FinanceTab, extra: Record<string, string | number | null | undefined> = {}) => `/finance${qs({ tab: tab === 'requests' ? null : tab, ...extra })}`,
  requests: (o: { scope?: 'mine' | 'all'; status?: string } = {}) => `/finance${qs(o)}`,
  request: (id: string) => `/finance?id=${enc(id)}`,
  newRequest: (eventId?: string) => `/finance${qs({ new: 1, eventId })}`,
  report: (report: string) => `/finance?tab=reports&report=${enc(report)}`,

  analytics: '/analytics',
  /** A person's own page; null where there is none yet (attendees), and the name is plain text. */
  person: (kind: 'member' | 'attendee', id: string): string | null => (kind === 'member' ? `/members/${enc(id)}` : null),

  design: (o: { view?: 'board' | 'list' } = {}) => `/design${qs(o)}`,
  designRequest: (id: string) => `/design?id=${enc(id)}`,
  newDesignRequest: (eventId?: string) => `/design${qs({ new: 1, eventId })}`,

  /** Accounts, service tokens and the audit log are panels of the Settings pop-up (lib/settingsPanels.ts). */
  admin: (tab?: AdminTab, o: { new?: 1 } = {}) => `/settings${qs(o)}#${ADMIN_PANEL[tab ?? 'users']}`,

  /** Programs live on a tab of the Buildspace + Launchpad page; the org calendar links here. */
  program: (id: string) => `/buildspace-launchpad${qs({ tab: 'programs', program: id })}`,
};

/**
 * Map legacy paths from old links or backends to their current homes:
 * /requests/:id → /finance?id=, /events/:id → /events?id=, /admin/tokens → /settings#service-tokens,
 * and the Officers tabs that moved to Settings (?tab=access, tokens, audit).
 * Anything else passes through. These mappings apply to in-app links, not server routes.
 */
export function normalizeHref(raw: string): string {
  let u: URL;
  try {
    u = new URL(raw, 'http://x');
  } catch {
    return raw;
  }
  if (u.host !== 'x') return raw;
  const p = u.pathname.replace(/\/+$/, '') || '/';
  let m: RegExpExecArray | null;
  if (p === '/requests/new') return href.newRequest(u.searchParams.get('eventId') ?? undefined);
  if ((m = /^\/requests\/([^/]+)$/.exec(p))) return href.request(decodeURIComponent(m[1]!));
  if (p === '/requests') return `/finance${u.search}`;
  if (p === '/events/import') return href.eventImport();
  if ((m = /^\/events\/([^/]+)$/.exec(p))) return href.event(decodeURIComponent(m[1]!));
  const creating = u.searchParams.get('new') === '1' ? { new: 1 as const } : {};
  if (p === '/admin' || /^\/admin\/(users|tokens|audit)$/.test(p)) {
    const requested = p.split('/')[2] || u.searchParams.get('tab') || u.hash.slice(1);
    return href.admin(requested === 'tokens' || requested === 'audit' ? requested : 'users', creating);
  }
  if (p === '/officers') {
    const moved = ({ access: 'users', tokens: 'tokens', audit: 'audit' } as const)[u.searchParams.get('tab') ?? ''];
    if (moved) return href.admin(moved, creating);
  }
  return `${p}${u.search}${u.hash}`;
}
