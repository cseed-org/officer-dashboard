/**
 * The signed-in user, loaded once per page from GET /api/me and shared by every island.
 * 401 sends the browser to /login?next=<here>.
 *
 * It stays current while the tab is open: when any API response shows the user's permissions
 * changed (X-Perm-Version, lib/api/client.ts), on a 403, on focus and periodically while visible,
 * /api/me is fetched again. A change updates every island and bumps `epoch`, which the page
 * Gate uses to remount the page for the new permissions.
 */
import { useEffect, useState } from 'preact/hooks';
import { api, ApiCallError, permissions, PERMISSIONS_EVENT, redirectToLogin } from './api/client';
import type { CurrentUser as ApiUser, Permission } from './contracts';
import { initTimezone } from './timezone';

export type CurrentUser = ApiUser & { orgSetupRequired?: boolean; permissions?: readonly Permission[] };

export function can(me: CurrentUser | null | undefined, permission: Permission): boolean {
  return !!me && (me.isOwner || (me.permissions?.includes(permission) ?? false));
}

let mePromise: Promise<CurrentUser> | null = null;
let current: CurrentUser | null = null;
/** Bumped each time the signed-in user's permissions change while the page is open. */
let epoch = 0;
const listeners = new Set<() => void>();

const ORG_SETUP = '/org-setup';
const SETUP = '/setup';
const SETTINGS = '/settings';
const ONBOARDING = '/onboarding';
const here = () => location.pathname.replace(/\/+$/, '') || '/';
/**
 * Where a signed-in user must be instead of this page, or null. The owner of a new install
 * sets the organization up first (the owner may also open Settings meanwhile, so an
 * unfinished setup never cuts them off from it); then anyone with the intro and intake ahead goes to
 * onboarding. Onboarding leaves /org-setup alone: its last step (inviting officers) shows
 * after setup is finished, before the owner's own onboarding.
 */
function setupRedirect({ user, onboarding, orgSetupRequired }: { user: ApiUser; onboarding: unknown; orgSetupRequired: boolean }): string | null {
  const path = here();
  if (orgSetupRequired && user.isOwner) {
    // The owner can still open Settings (Google accounts, install steps): it lists only what
    // setup needs then (settingsPanels.ts), and it links back. Any /settings URL is allowed, with or without
    // a fragment: the Drive and org Google sign-ins return to /settings?drive=… or ?orgGoogle=…,
    // and their panels then drop the query.
    if (path === ORG_SETUP || path === SETUP || path === SETTINGS) return null;
    return ORG_SETUP;
  }
  if (onboarding && path !== ONBOARDING && path !== ORG_SETUP) return ONBOARDING;
  return null;
}

export function loadMe(): Promise<CurrentUser> {
  mePromise ??= api('me')
    .then(async (me) => {
      const user: CurrentUser = { ...me.user, orgSetupRequired: me.orgSetupRequired, permissions: me.permissions };
      await initTimezone();
      current = user;
      permissions.accept(me);
      document.documentElement.dataset.manageConnections = String(can(user, 'manage_connections'));
      // Earlier versions cached the account's rank for a pre-paint nav gate; nothing reads it now.
      try {
        localStorage.removeItem('cseed-role');
      } catch {
        /* storage unavailable */
      }
      watchPermissions();
      // Organization setup, then the person's own setup, come before anything else.
      const to = setupRedirect(me);
      if (to) {
        location.replace(to);
        return new Promise<CurrentUser>(() => {});
      }
      return user;
    })
    .catch((err) => {
      if (err instanceof ApiCallError && err.status === 401) {
        clearCachedSession();
        redirectToLogin();
        return new Promise<CurrentUser>(() => {}); // the page is going away
      }
      mePromise = null;
      throw err;
    });
  return mePromise;
}

let refreshing: Promise<void> | null = null;
let again = false;
/**
 * Fetch /api/me again and apply it if anything changed. A request already in flight is reused,
 * and one more follows it when another change was noticed meanwhile (its answer may predate it).
 */
export function refreshMe(): Promise<void> {
  if (!current) return Promise.resolve();
  if (refreshing) {
    again = true;
    return refreshing;
  }
  again = false;
  lastCheck = Date.now();
  refreshing = api('me')
    .then((me) => {
      const user: CurrentUser = { ...me.user, orgSetupRequired: me.orgSetupRequired, permissions: me.permissions };
      // The version also moves when a team the viewer is on changes without changing what the
      // viewer may do (an owner editing their own team): only a real change remounts the page.
      const changed = permissions.accept(me) && !sameAccess(user, current);
      const to = setupRedirect(me);
      if (to) {
        location.replace(to);
        return;
      }
      if (!changed && JSON.stringify(user) === JSON.stringify(current)) return;
      current = user;
      mePromise = Promise.resolve(user);
      document.documentElement.dataset.manageConnections = String(can(user, 'manage_connections'));
      if (changed) epoch++;
      for (const l of listeners) l();
    })
    .catch(() => {
      /* 401 already went to /login; anything else is retried on the next signal */
    })
    .finally(() => {
      refreshing = null;
      if (again) void refreshMe();
    });
  return refreshing;
}

/** Same owner flag and the same permissions, in any order. */
function sameAccess(a: CurrentUser, b: CurrentUser | null): boolean {
  if (!b || a.isOwner !== b.isOwner) return false;
  const key = (u: CurrentUser) => [...(u.permissions ?? [])].sort().join(',');
  return key(a) === key(b);
}

if (typeof window !== 'undefined') {
  // Back to a page the browser kept whole: whoever was signed in may have signed out since.
  window.addEventListener('pageshow', (e) => {
    if (!e.persisted) return;
    document.documentElement.hidden = true;
    location.reload();
  });
}

let lastCheck = 0;
let watching = false;
/** Listen for permission signals once per page. */
function watchPermissions() {
  if (watching || typeof window === 'undefined') return;
  watching = true;
  window.addEventListener(PERMISSIONS_EVENT, () => void refreshMe());
  // Coming back to the tab: a light check, at most every 10 seconds.
  const onReturn = () => {
    if (document.visibilityState === 'visible' && Date.now() - lastCheck > 10_000) void refreshMe();
  };
  window.addEventListener('focus', onReturn);
  // Keep visible pages current even when they make no other API calls.
  window.setInterval(onReturn, 30_000);
  document.addEventListener('visibilitychange', onReturn);
}

export type MeState =
  | { status: 'loading' }
  | { status: 'ready'; user: CurrentUser; epoch: number }
  | { status: 'error'; error: unknown; retry: () => void };

export function useMe(): MeState {
  // Always start as 'loading' so the first client render matches the static HTML (hydration
  // keeps server attributes it doesn't expect to change); a cached user resolves next tick.
  const [state, setState] = useState<MeState>({ status: 'loading' });
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    const sync = () => live && current && setState({ status: 'ready', user: current, epoch });
    listeners.add(sync);
    if (current) sync();
    else
      loadMe().then(
        () => sync(),
        (error) => live && setState({ status: 'error', error, retry: () => setTick((t) => t + 1) }),
      );
    return () => {
      live = false;
      listeners.delete(sync);
    };
  }, [tick]);
  return state;
}

export function clearCachedSession() {
  delete document.documentElement.dataset.manageConnections;
}

/** Signs out from a page that has no sign-out form of its own. */
export function postSignOut() {
  clearCachedSession();
  const f = document.createElement('form');
  f.method = 'post';
  f.action = '/auth/logout';
  document.body.append(f);
  f.submit();
}

/** Where External Contacts keeps a new contact set aside with Keep draft, in this tab only. */
export const contactDraftKey = (userId: string) => `cseed-contact-draft:${userId}`;
/** On sign-out: the tab may be someone else's next. */
export function forgetContactDraft(userId: string) {
  try {
    sessionStorage.removeItem(contactDraftKey(userId));
  } catch {
    /* storage blocked: nothing was kept */
  }
}

export const initials = (name: string) =>
  name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0]!.toUpperCase())
    .join('') || '?';
