/**
 * The access email: where Cloudflare Access sends a person's sign-in code. When the server
 * has the Cloudflare Access sync configured, the dashboard keeps its own Access group in step
 * with these emails. Without it the email is only stored, and the UI says so plainly.
 */
import type { AccessStateName } from './contracts';
import type { Hue } from './colors';

export const ACCESS_EMAIL_LABEL = 'Cloudflare sign-in email';

const ALIASES = 'Aliases count as different addresses (name+club@ and name@ are two), as they do in Cloudflare.';

/** The hint while the sync is off: saving changes nothing in Cloudflare. */
export const ACCESS_EMAIL_HINT =
  `Where Cloudflare will send their sign-in code once the dashboard manages Cloudflare access. That isn’t switched on yet, so saving this changes nothing in Cloudflare: still add them to the Officers group there by hand. Only directors and leadership see it. ${ALIASES}`;

/** The hint while the sync is on: this address is let in, and taken out when they're turned off. */
export const ACCESS_EMAIL_HINT_SYNCED =
  `Where Cloudflare sends their sign-in code. The dashboard adds this address to its Cloudflare Access group and removes it when they’re turned off or the email changes. Only directors and leadership see it. ${ALIASES}`;

export const accessEmailHint = (syncOn: boolean) => (syncOn ? ACCESS_EMAIL_HINT_SYNCED : ACCESS_EMAIL_HINT);

/** Trimmed and lower-cased, as the server stores it; empty means none. */
export const normalizeAccessEmail = (s: string): string | null => s.trim().toLowerCase() || null;

/** Who may change whose access email, mirroring the server: directors for officers,
 *  leadership for directors and leadership, and only an owner for an owner. */
export function canSetAccessEmail(me: { role: string; isOwner: boolean }, target: { role: string; isOwner: boolean }): boolean {
  if (target.isOwner) return me.isOwner;
  if (target.role !== 'officer') return me.role === 'leadership';
  return me.role === 'director' || me.role === 'leadership';
}

/** The chip for a person's Cloudflare access. */
export const ACCESS_STATE: Record<AccessStateName, { label: string; hue: Hue | null }> = {
  sync_off: { label: 'Sync off', hue: null },
  no_email: { label: 'No access email', hue: null },
  paused: { label: 'Sync paused', hue: 'amber' },
  not_started: { label: 'Waiting for Start syncing', hue: 'amber' },
  has_access: { label: 'Has access', hue: 'green' },
  adding: { label: 'Adding…', hue: 'blue' },
  removing: { label: 'Removing…', hue: 'blue' },
  waiting: { label: 'Waiting for Cloudflare', hue: 'amber' },
  held: { label: 'Held for owner review', hue: 'amber' },
  removed_by_hand: { label: 'Removed in Cloudflare by hand', hue: 'coral' },
  by_hand: { label: 'In the group, not recorded by the dashboard', hue: 'violet' },
  unmanaged_in_group: { label: 'Still in Cloudflare: remove by hand', hue: 'coral' },
  not_checked: { label: 'Not checked yet', hue: 'amber' },
  none: { label: 'No access', hue: null },
};

export const ACCESS_SOURCE_LABEL = { account: 'Account', invite: 'Invite', expired_invite: 'From an expired invite' } as const;
