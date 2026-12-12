/**
 * Asking for the Settings pop-up. The gear, the profile name, the command palette and links to
 * `/settings…` all go through here; SettingsHost (one per page) listens. A request made before
 * the host has loaded is kept for it.
 */
import { normalizeHref } from './routes';
import { settingsTarget } from './settingsPanels';

export interface SettingsRequest {
  /** The address after `#`; none reopens the last panel (on a phone, the list). */
  target?: string;
  /** `?new=1`: start with the panel's form open (Add officer, Create token). */
  create?: boolean;
  /** An element in the panel to focus, when coming back to it. */
  focus?: string;
}

export const OPEN_SETTINGS = 'cseed:open-settings';
let waiting: SettingsRequest | null = null;

export function openSettings(request: SettingsRequest = {}): void {
  waiting = request;
  window.dispatchEvent(new Event(OPEN_SETTINGS));
}

export function takeSettingsRequest(): SettingsRequest | null {
  const r = waiting;
  waiting = null;
  return r;
}

type Leave = (go: () => void) => void;
let leave: Leave | null = null;
/** The open pop-up's own way out, which holds at the bar while something isn't saved. Returns the release. */
export function onLeaveSettings(f: Leave): () => void {
  leave = f;
  return () => {
    if (leave === f) leave = null;
  };
}
/** Go somewhere on the page behind: the pop-up closes first when it is open. */
export const leaveSettings: Leave = (go) => (leave ? leave(go) : go());

/** What a link asks for when it leads to Settings (`/settings#teams`, an old `/officers?tab=audit`), or null. */
export function settingsRequest(link: string | URL): SettingsRequest | null {
  const from = new URL(link, location.href);
  if (from.origin !== location.origin) return null;
  const url = new URL(normalizeHref(from.pathname + from.search + from.hash), location.href);
  if (url.pathname.replace(/\/+$/, '') !== '/settings') return null;
  return { target: settingsTarget(url) || undefined, create: url.searchParams.get('new') === '1' || undefined };
}
