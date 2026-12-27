import type { InviteGroup, InviteGroupAccess, InviteGroupChange, InviteGroupsResponse, InviteGroupSkipReason } from '../../../lib/contracts';
import { fmtDateTime, pacificIso, plural } from '../../../lib/format';

/** The most people one group can have, those who joined included. */
export const GROUP_MAX = 50;

export const SKIP_REASON: Record<InviteGroupSkipReason, string> = {
  officer: 'Already an officer',
  former_officer: 'A former officer: make them an officer again on their page',
  former_member: 'Marked as a former officer in Members: invite them on their own',
  account_off: 'Their account is turned off',
  invited: 'Already has an invite of their own',
  in_group: 'Already in another group',
  in_this_group: 'Already in this group',
  repeated: 'Listed twice',
};

export const joinedOf = (g: InviteGroup) => g.people.filter((p) => p.joinedAt);
export const waitingOf = (g: InviteGroup) => g.people.filter((p) => !p.joinedAt);
export const waitingEmails = (g: InviteGroup) => waitingOf(g).flatMap((p) => p.email ?? []);

/** What a change did, shown over the group until the panel closes. */
export interface GroupOutcome {
  note: string;
  skipped: InviteGroupChange['skipped'];
  access: InviteGroupAccess | null;
  /** Emails to take out in Cloudflare by hand, while the dashboard doesn't manage the sign-in list. */
  removed?: string[];
}

/** What the people just added still wait for in Cloudflare; null when nobody has to do anything. */
export function accessNotice(access: InviteGroupAccess | null): string | null {
  switch (access) {
    case 'held':
      return 'They get no sign-in code yet: someone with Approve sign-in changes has to look through what is waiting in Settings › Sign-in list and approve it.';
    case 'not_started':
      return 'They get no sign-in code until someone with Approve sign-in changes approves the first sync.';
    case 'paused':
      return 'They get no sign-in code until someone with Approve sign-in changes resumes the paused sync.';
    case 'unknown':
      return 'They can sign in once the dashboard reaches Cloudflare.';
    default:
      return null;
  }
}

export const addedNote = (n: number, access: InviteGroupAccess | null) =>
  `${plural(n, 'person', 'people')} added.${access === 'approved' ? ' You approved their emails for sign-in.' : ''}`;

export const savedNote = (name: string, access: InviteGroupAccess | null) => `${name} saved.${access === 'approved' ? ' You approved their email for sign-in.' : ''}`;

/** Why a group can't be invited on this server, and what to set up. */
export const MISSING: Record<InviteGroupsResponse['missing'][number], { title: string; text: string; guide: string }> = {
  verification: {
    title: 'Check the Cloudflare sign-in',
    text: 'People join with the email Cloudflare confirmed for them, so the dashboard has to check Cloudflare’s sign-in first. Whoever runs the server turns this on.',
    guide: 'setup.md#sign-in-sync-and-access-verification',
  },
  verified_email: {
    title: 'Open the dashboard through Cloudflare',
    text: 'The check is on, but Cloudflare confirmed no email for you on this visit. Open the dashboard at its usual address and sign in there. If you did, whoever runs the server should look at the Cloudflare settings.',
    guide: 'updating.md#re-enable-access-verification',
  },
  sealing_key: {
    title: 'Add the token sealing key',
    text: 'The link is kept encrypted so it can be copied again. The server has no key for that, or not the one it had before.',
    guide: '../configuration.md#token-sealing-key',
  },
};

export const EXPIRY_DAYS = [1, 3, 7, 14, 30] as const;
export type ExpiryChoice = `${(typeof EXPIRY_DAYS)[number]}` | 'own';
export interface Expiry {
  choice: ExpiryChoice;
  /** datetime-local, in the zone the dashboard shows. */
  at: string;
}
export const WEEK_EXPIRY: Expiry = { choice: '7', at: '' };

/** The request's expiry, or what is wrong with it. The server checks the limits again. */
export function readExpiry(e: Expiry, now = Date.now()): { value: { expiresInDays: (typeof EXPIRY_DAYS)[number] } | { expiresAt: string } } | { error: string } {
  if (e.choice !== 'own') return { value: { expiresInDays: Number(e.choice) as (typeof EXPIRY_DAYS)[number] } };
  const [date, time] = e.at.split('T');
  if (!date || !time) return { error: 'Choose a date and time' };
  const expiresAt = pacificIso(date, time.slice(0, 5));
  const at = Date.parse(expiresAt);
  if (!(at > now)) return { error: 'Choose a time in the future' };
  if (at - now > 30 * 864e5) return { error: 'A link can work for at most 30 days' };
  return { value: { expiresAt } };
}

export const groupUntil = (g: InviteGroup) =>
  g.status === 'open' ? `Works until ${fmtDateTime(g.expiresAt)}` : `${g.status === 'expired' ? 'Expired' : 'Turned off'} ${fmtDateTime(g.endedAt ?? g.expiresAt)}`;
