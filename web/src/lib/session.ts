/**
 * The signed-in user, loaded once per page from GET /api/me and shared by every island.
 * 401 sends the browser to /login?next=<here>.
 *
 * It stays current while the tab is open: when any API response shows the user's permissions
 * changed (X-Perm-Version, lib/api/client.ts), on any 403, and when the tab regains focus,
 * /api/me is fetched again; a change updates every island and bumps `epoch`, which the page
 * Gate uses to remount the page for the new permissions.
 */
import { useEffect, useState } from 'preact/hooks';
import { api, ApiCallError, permissions, PERMISSIONS_EVENT, redirectToLogin } from './api/client';
import type { CurrentUser as ApiUser, Permission } from './contracts';

export type CurrentUser = ApiUser & { permissions?: readonly Permission[] };

export function can(me: CurrentUser | null | undefined, permission: Permission): boolean {
  return !!me && (me.isOwner || (me.permissions?.includes(permission) ?? false));
}

import { initTimezone } from './timezone';

const ROLE_KEY = 'cseed-role';
let mePromise: Promise<CurrentUser> | null = null;
let current: CurrentUser | null = null;
/** Bumped each time the signed-in user's permissions change while the page is open. */
let epoch = 0;
const listeners = new Set<() => void>();

function applyRole(role: string | null) {
  try {
    if (role) localStorage.setItem(ROLE_KEY, role);
    else localStorage.removeItem(ROLE_KEY);
  } catch {
    /* storage blocked */
  }
  if (role) document.documentElement.dataset.role = role;
  else delete document.documentElement.dataset.role;
}

const ORG_SETUP = '/org-setup';
const SETUP = '/setup';
const ONBOARDING = '/onboarding';
const here = () => location.pathname.replace(/\/+$/, '') || '/';
/**
 * Where a signed-in user must be instead of this page, or null. Leadership of a new install
 * sets the organization up first (the owner may also open the Setup page meanwhile, so an
 * unfinished setup never cuts them off from it); then anyone with the intro and intake ahead goes to
 * onboarding. Onboarding leaves /org-setup alone: its last step (inviting officers) shows
 * after setup is finished, before the owner's own onboarding.
 */
function setupRedirect({ user, onboarding, orgSetupRequired }: { user: ApiUser; onboarding: unknown; orgSetupRequired: boolean }): string | null {
  const path = here();
  if (orgSetupRequired && user.isOwner) {
    // The owner can still open the Setup page (Google accounts, install steps): it links back.
    if (path === ORG_SETUP || path === SETUP) return null;
    return ORG_SETUP;
  }
  if (onboarding && path !== ONBOARDING && path !== ORG_SETUP) return ONBOARDING;
  return null;
}

export function loadMe(): Promise<CurrentUser> {
  mePromise ??= api('me')
    .then(async (me) => {
      const user: CurrentUser = { ...me.user, permissions: me.permissions };
      await initTimezone();
      current = user;
      permissions.accept();
      applyRole(user.role);
      document.documentElement.dataset.owner = String(user.isOwner);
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
        applyRole(null);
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
      const user: CurrentUser = { ...me.user, permissions: me.permissions };
      const changed = permissions.changed();
      permissions.accept();
      const to = setupRedirect(me);
      if (to) {
        location.replace(to);
        return;
      }
      if (!changed && JSON.stringify(user) === JSON.stringify(current)) return;
      current = user;
      mePromise = Promise.resolve(user);
      applyRole(user.role);
      document.documentElement.dataset.owner = String(user.isOwner);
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

/** Forget the role cached for the pre-paint script (sign-out). */
export function clearCachedRole() {
  applyRole(null);
  delete document.documentElement.dataset.owner;
}

export const isDirector = (u: CurrentUser | null | undefined) => !!u && u.role !== 'officer';

export const initials = (name: string) =>
  name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0]!.toUpperCase())
    .join('') || '?';
