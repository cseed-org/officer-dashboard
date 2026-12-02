/**
 * The sign-in email (accessEmail in the API, read-only): where Cloudflare Access sends a
 * person's one-time code each time they sign in. Nobody types it: it is the person's school
 * email, unless an admin ticks "Use personal email for sign-in", in which case it is their
 * personal email. A school email is required wherever a person is invited or added, and it
 * can be changed but not removed. When the server has the Cloudflare Access sync configured,
 * the dashboard keeps its own sign-in list (an Access group) in step with these emails.
 * Without it the email is stored, and the UI says that someone still has to add the address
 * in Cloudflare by hand.
 */
import type { AccessState, AccessStateName } from './contracts';
import type { Hue } from './colors';

export const SCHOOL_EMAIL_LABEL = 'School email';
export const PERSONAL_EMAIL_LABEL = 'Personal email';

/** The help text under the school email in the invite and add-officer dialogs. */
export const SCHOOL_EMAIL_HELP = 'They will receive a one-time code at this address each time they sign in.';

/** The help text under the personal email in the invite and add-officer dialogs. */
export const PERSONAL_EMAIL_HELP = 'Optional. Sign-in codes go to the school email unless an admin later chooses this address instead.';

/** The error for an empty school email, matching the server's. */
export const SCHOOL_EMAIL_REQUIRED = 'Enter their school email: it is where their one-time code goes';

/** The tick box in the officer drawer, and its one line of help. */
export const USE_PERSONAL_LABEL = 'Use personal email for sign-in';
export const USE_PERSONAL_HELP = 'Cloudflare sends this person’s one-time code to their school email. Tick to send it to their personal email instead.';

/** What a person sees on their own locked email. */
export const OWN_SIGN_IN_EMAIL_NOTE = 'This is your sign-in email. Ask an admin to change it.';

/** What a person with no sign-in email yet sees on their school email, matching the server. */
export const OWN_SIGN_IN_EMAIL_UNSET = 'Your sign-in email is set by an admin. Ask one to add or confirm your school email.';

/** The same, for an owner: an install may have a single owner, so owners change their own (on the Officers page). */
export const OWNER_SIGN_IN_EMAIL_NOTE = 'This is your sign-in email. As an owner you change it on your own record on the Officers page.';
export const OWNER_SIGN_IN_EMAIL_UNSET = 'Your sign-in email is not set yet. As an owner you add your school email on your own record on the Officers page.';

/** Which of a person's emails is their sign-in email, in words. */
export function signInUsesText(uses: 'school' | 'personal' | '' | undefined | null): string {
  if (uses === 'personal') return 'Signs in with their personal email';
  if (uses === 'school') return 'Signs in with their school email';
  return 'No sign-in email yet';
}

const ALIASES = 'Aliases count as different addresses (name+club@ and name@ are two), as they do in Cloudflare.';

/** The hint while the sync is off: the address is stored, and Cloudflare is still managed by hand. */
export const ACCESS_EMAIL_HINT =
  `${SCHOOL_EMAIL_HELP} The dashboard isn’t managing the Cloudflare sign-in list on this server yet, so saving this changes nothing in Cloudflare: still add them to the Officers group there by hand. People with Edit officers can see it. ${ALIASES}`;

/** The hint while the sync is on: this address is let in, and taken out when they're turned off. */
export const ACCESS_EMAIL_HINT_SYNCED =
  `${SCHOOL_EMAIL_HELP} The dashboard adds this address to its Cloudflare sign-in list and removes it when they’re turned off or the email changes. People with Edit officers can see it. ${ALIASES}`;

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
  no_email: { label: 'No sign-in email', hue: null },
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

/**
 * A person's place on the sign-in list, in words, for the Officers table: on the list,
 * waiting for the sync, or not on it and why.
 */
export function signInStatus(access: AccessState | undefined, hasEmail: boolean): { kind: 'on' | 'waiting' | 'off'; text: string } {
  if (!hasEmail) return { kind: 'off', text: 'Not on the list: no sign-in email' };
  switch (access?.state) {
    case 'has_access':
    case 'by_hand':
      return { kind: 'on', text: 'On the sign-in list' };
    case 'adding':
      return { kind: 'waiting', text: 'Waiting for sync' };
    case 'not_started':
      return { kind: 'waiting', text: 'Waiting for sync: an owner has not approved the first sync' };
    case 'held':
      return { kind: 'waiting', text: 'Waiting for sync: the change is held for an owner to review' };
    case 'paused':
      return { kind: 'waiting', text: 'Waiting for sync: the sync is paused' };
    case 'waiting':
      return { kind: 'waiting', text: 'Waiting for sync: Cloudflare is not answering' };
    case 'not_checked':
      return { kind: 'waiting', text: 'Waiting for sync: the list has not been read since the server started' };
    case 'removed_by_hand':
      return { kind: 'off', text: 'Not on the list: removed in Cloudflare by hand' };
    case 'removing':
      return { kind: 'off', text: 'Not on the list: being removed' };
    case 'unmanaged_in_group':
      return { kind: 'on', text: 'On the sign-in list, but should not be: remove it in Cloudflare by hand' };
    case 'none':
      return { kind: 'off', text: 'Not on the list: turned off' };
    case 'no_email':
      return { kind: 'off', text: 'Not on the list: no sign-in email' };
    default:
      return { kind: 'off', text: 'Not on the list: the sync is off, so Cloudflare is managed by hand' };
  }
}

/** What to tell the inviter about a new invite's sign-in code, or null when it is on its way. */
export function inviteCodeNotice(access: AccessState | undefined): string | null {
  switch (access?.state) {
    case 'has_access':
    case 'adding':
    case 'by_hand':
      return null;
    case 'not_started':
      return 'Saved, but they will not get a sign-in code yet: an owner has to approve the first sync of the sign-in list (Officers page, Cloudflare access, or the Setup page).';
    case 'held':
      return 'Saved, but they will not get a sign-in code yet: this change is held for an owner to review on the Officers page.';
    case 'paused':
      return 'Saved, but they will not get a sign-in code yet: the sign-in list sync is paused until an owner resumes it.';
    case 'waiting':
    case 'not_checked':
      return 'Saved. They will get a sign-in code once the dashboard reaches Cloudflare; until then they cannot sign in.';
    case 'removed_by_hand':
      return 'Saved, but they will not get a sign-in code: someone removed this address in Cloudflare by hand. Someone with Approve sign-in changes can restore it on the Officers page.';
    default:
      return 'Saved, but they will not get a sign-in code yet: the dashboard isn’t managing the Cloudflare sign-in list on this server. Add this address to the Officers group in Cloudflare by hand.';
  }
}
