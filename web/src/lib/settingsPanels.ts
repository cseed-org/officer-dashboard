/**
 * The Settings pop-up's panels, in one list: what each is called, who has it, what the search
 * finds in it, and which addresses lead to it. `id` is also the panel's address
 * (`/settings#club-links`), so the addresses in old emails, Discord messages and docs still work.
 *
 * `can` says who is offered a panel. The server decides what they may read or change, whatever
 * this list says (docs/security/route-authorization.md).
 */
import type { IconName } from '../ui/components/Icon';
import type { Permission } from './contracts';
import { can, type CurrentUser } from './session';
import { TEAM_PERMISSIONS } from './teamPermissions';

export type PanelId =
  | 'profile' | 'time-zone' | 'agents' | 'tour' | 'appearance' | 'calendar'
  | 'organization' | 'teams' | 'club-links' | 'welcome-pictures' | 'discord' | 'bot-settings' | 'dobby' | 'luma' | 'officer-calendars'
  | 'accounts' | 'sign-in-list' | 'service-tokens' | 'bots' | 'audit-log' | 'connections' | 'google-accounts' | 'backups' | 'install-steps';
export type GroupId = 'me' | 'look' | 'bell' | 'org' | 'admin';

/**
 * What the search finds in a panel: a label there (a setting, a button, a permission in a team's
 * closed section), or other words for one and then that label, or `#id` for a place without one.
 * `null` in its place: the words name something done in a menu, a list or a form, so the panel
 * opens and nothing in it is marked. `needs`: offered only to someone who may do that as well.
 */
type Word = string | readonly [says: string, label: string | null, needs?: Permission | 'owner'];
export interface SettingsPanel {
  id: PanelId;
  group: GroupId;
  name: string;
  icon: IconName;
  /** One line under the title: why someone opens it. */
  about?: string;
  words: readonly Word[];
  /** Any one of these opens it, and an owner has them all; none listed means everyone has it. */
  needs?: readonly (Permission | 'owner')[];
}

export const GROUPS: readonly (readonly [GroupId, string])[] = [
  ['me', 'My account'],
  ['look', 'Appearance'],
  ['bell', 'Notifications'],
  ['org', 'Organization'],
  ['admin', 'Admin'],
];

export const PANELS: readonly SettingsPanel[] = [
  { id: 'profile', group: 'me', name: 'Profile', icon: 'user',
    words: ['Phone', 'Birthday', 'Preferred name', 'Pronouns', 'School email', 'Personal email', 'Title', 'Graduation date', 'LinkedIn', 'Teams', ['Role', '#profile-teams'], 'Start term', 'Discord ID', ['Events hosted', '#hosting-stats'], ['Last hosted', '#hosting-stats'], ['Sign-in email', 'School email']] },
  { id: 'time-zone', group: 'me', name: 'Time zone', icon: 'clock', about: 'Times across the dashboard use this.',
    words: ['Automatic', ['Timezone', 'Automatic'], 'Club default', ['Choose one', 'Choose one'], ['Manual time zone', 'Choose one'], ['Show times in', 'Automatic']] },
  { id: 'agents', group: 'me', name: 'Connected agents', icon: 'sparkle',
    about: 'Your own AI agent can work here for you. It can do what you can do and nothing more, and the audit log shows what it changed.',
    words: ['MCP server URL', 'Claude Code', 'Your agents', ['Cursor', 'MCP server URL'], ['ChatGPT', 'MCP server URL'], ['Disconnect agent', 'Your agents']] },
  { id: 'tour', group: 'me', name: 'Tour and intro', icon: 'play', about: 'These only play again. Your account and setup stay as they are.',
    words: ['Dashboard tour', 'Welcome intro', ['Replay dashboard tour', 'Dashboard tour'], ['Replay welcome intro', 'Welcome intro']] },
  { id: 'appearance', group: 'look', name: 'Theme and spacing', icon: 'sun', about: 'Saved in this browser.',
    words: ['Theme', 'Light', 'Dark', ['System', 'Same as this device'], ['Dark mode', 'Dark'], 'Spacing', ['Density', 'Spacing'], 'Comfortable', 'Compact', ['Appearance', 'Theme']] },
  { id: 'calendar', group: 'bell', name: 'Calendar invitations', icon: 'calendar', about: 'How club meetings and events reach your calendar.',
    words: [['Send invitations to', '#invitation-address'], ['Email invitations', '#invitation-address'], ['Notifications', '#invitation-address'], ['Your own calendar', 'Your own'], ['Meetings', '#invitation-address'], ['RSVP', '#invitation-address']] },

  { id: 'organization', group: 'org', name: 'Club details', icon: 'home', needs: ['organization_settings'],
    words: ['Organization name', ['Club name', 'Organization name'], 'Club location', 'Club time zone', ['Club default time zone', 'Club time zone']] },
  { id: 'teams', group: 'org', name: 'Teams', icon: 'users', about: 'What each team is called and what its members may do.', needs: ['manage_teams', 'admin'],
    words: [['Add team', 'Team name', 'manage_teams'], ['Rename team', null, 'manage_teams'], ['Remove team', null, 'manage_teams'], ...Object.values(TEAM_PERMISSIONS).map(([label]) => label)] },
  { id: 'club-links', group: 'org', name: 'Club links', icon: 'link', about: 'The Links card on Home. Without a link, Notion and Google Drive show only to people who can add one.', needs: ['organization_settings'],
    words: ['Club website', 'Notion', 'Google Drive', ['Link icons', '#link-websiteUrl']] },
  { id: 'welcome-pictures', group: 'org', name: 'Welcome pictures', icon: 'image', about: 'Shown behind the words on the hello screen new officers see first. They change every three languages.', needs: ['organization_settings'],
    words: ['Add pictures', ['Hello screen', 'Add pictures'], ['Onboarding pictures', 'Add pictures']] },
  { id: 'discord', group: 'org', name: 'Discord messages', icon: 'message', about: 'What the club bot sends, and where. Changes save right away.', needs: ['manage_connections'],
    words: ['Channel', 'Direct messages', 'Server alerts', ['Send test', 'Channel']] },
  { id: 'bot-settings', group: 'org', name: 'Discord bot', icon: 'message', about: 'Roles, channels and practice mode of the bot in the club’s Discord server.', needs: ['owner'],
    words: ['Member role', 'Builder role', 'Mentor role', 'Officer role', ['Officer channel', 'Officer channel ID'], '@mention channels', 'Practice mode'] },
  // Dobby's own page in a frame: the settings are Dobby's, and only their names are here.
  { id: 'dobby', group: 'org', name: 'Dobby', icon: 'message', about: 'Changes apply at once in Dobby; keys and addresses are set on Dobby’s machine. Save in Dobby before you leave this page.', needs: ['admin'],
    words: [['Who may use Dobby', null], ['Approvals', null], ['Channels Dobby remembers', null], ['Weekly digest', null], ['Late events', null],
      ['Instagram messages', null], ['Welcome for new officers', null], ['Notes in Notion', null], ['Time zone', null]] },
  { id: 'luma', group: 'org', name: 'Luma', icon: 'ticket', about: 'The club has one Luma calendar. An event can still skip Luma.', needs: ['manage_connections'],
    words: ['Plan', 'No Luma', 'Luma Free', 'Luma Plus', ['API key', 'Luma Plus'], ['Webhook', 'Luma Plus']] },
  { id: 'officer-calendars', group: 'org', name: 'Officer calendars', icon: 'calendarDays', needs: ['manage_connections'],
    about: 'How each officer gets meetings: by email, or in a calendar the club keeps for them. After someone leaves, their calendar is deleted in 30 days.',
    words: [['Repair calendar', 'Repair'], ['Delivery', null], ['Calendar state', null]] },

  { id: 'accounts', group: 'admin', name: 'Accounts', icon: 'badge', about: 'Who has an account, and when they last signed in.', needs: ['edit_officers', 'deactivate_accounts', 'invite_officers'],
    words: [['Add officer', 'Add officer', 'invite_officers'], ['Officer access', null], ['Deactivate', null, 'deactivate_accounts'], ['Reactivate', null, 'deactivate_accounts'], ['Make co-owner', null, 'owner'], ['Transfer ownership', null, 'owner'], ['Last sign-in', null], ['Copy Discord ID', null]] },
  { id: 'sign-in-list', group: 'admin', name: 'Sign-in list', icon: 'lock', about: 'Who Cloudflare lets reach the sign-in page.', needs: ['approve_sign_in_changes'],
    words: ['Cloudflare access', ['Cloudflare Access sync', 'Cloudflare access'], ['Pause sync', 'Cloudflare access'], ['Resume sync', 'Cloudflare access'], ['Held for review', 'Held for review'], ['Approve changes', 'Held for review'], ['Restore access', null], ['Take over', 'In the group, not managed here', 'owner']] },
  { id: 'service-tokens', group: 'admin', name: 'Service tokens', icon: 'key', about: 'Let a script or bot use the dashboard.', needs: ['audit_log_and_tokens'],
    words: ['Create token', ['Revoke token', null], ['Token permissions', null], ['Token expiry', null]] },
  { id: 'bots', group: 'admin', name: 'Bots', icon: 'server', about: 'Whether the club’s two Discord bots are running, and the keys they use the dashboard with.', needs: ['audit_log_and_tokens'],
    words: ['Dobby', 'Discord bot', ['Bot offline', null], ['Bot keys', null], ['Replace a bot’s key', 'Replace a key'], ['Rotate key', 'Replace a key']] },
  { id: 'audit-log', group: 'admin', name: 'Audit log', icon: 'textLines', about: 'Every change, who made it and when.', needs: ['audit_log_and_tokens'],
    words: [['History', null], ['Who', '#audit-actor'], ['Action', '#audit-action'], ['Since', '#audit-since']] },
  { id: 'connections', group: 'admin', name: 'Connections', icon: 'blocks', about: 'What the dashboard is connected to, and where each one is changed.', needs: ['manage_connections'],
    words: ['Refresh status', 'Discord bot', 'Discord notifications', 'Discord login', 'Bootstrap owner', 'Google OAuth client', 'Google service account', 'Token sealing key',
      'Cloudflare API token', 'D1 backups', 'Access sign-in sync', 'Access verification', 'Cloudflare service tokens', 'SMTP email', 'Agents officers connected', ['All agent connections', 'Agents officers connected'], ['Revoke agent', 'Agents officers connected']] },
  { id: 'google-accounts', group: 'admin', name: 'Google accounts', icon: 'folder', about: 'Where files are stored, and the calendar that sends invitations.', needs: ['manage_connections'],
    words: ['Google Drive', 'Shared drive folder', 'Club calendar', ['Org Google Calendar', 'Club calendar'], ['Storage', 'Google Drive'], ['Setup details', 'Setup details'], ['Redirect addresses', 'Redirect addresses to add to the client'], ['Redirect URI', 'Redirect addresses to add to the client'], ['Live updates', 'Club calendar']] },
  { id: 'backups', group: 'admin', name: 'Backups', icon: 'database', about: 'Encrypted copies of the dashboard’s database.', needs: ['manage_connections'],
    words: ['Last backup', 'Cloudflare D1 backups', 'Google Drive copies', ['Backup schedule', 'Cloudflare D1 backups'], ['Hourly', 'Cloudflare D1 backups'], ['Daily', 'Cloudflare D1 backups'], ['Weekly', 'Google Drive copies'], ['Monthly', 'Google Drive copies']] },
  { id: 'install-steps', group: 'admin', name: 'Install steps', icon: 'server', about: 'What the dashboard can check by itself. Commands run on the server.', needs: ['manage_connections'],
    words: ['Host settings and Discord sign-in', 'Bootstrap owner', ['First owner', 'Bootstrap owner'], 'Discord notifications', 'D1 backups', ['Backups', 'D1 backups'], 'Cloudflare service tokens', ['Service token expiry', 'Cloudflare service tokens'], 'Access sign-in sync', ['Access sync', 'Access sign-in sync'], 'Check everything', ['scripts/setup verify', 'Check everything'], ['Setup', 'Check everything']] },
];

export const panelById = (id: PanelId) => PANELS.find((p) => p.id === id)!;

/** While organization setup is unfinished its owner may reach these, and nothing else in Settings (lib/session.ts). */
const DURING_SETUP: ReadonlySet<PanelId> = new Set(['sign-in-list', 'connections', 'google-accounts', 'backups', 'install-steps']);

const meets = (me: CurrentUser, need: Permission | 'owner') => (need === 'owner' ? me.isOwner : can(me, need));

/** The panels a person has. `officerCalendars`: the club calendar is set up, so officers can have calendars of their own. */
export function visiblePanels(me: CurrentUser, { officerCalendars }: { officerCalendars: boolean }): SettingsPanel[] {
  return PANELS.filter(
    (p) =>
      (!p.needs || p.needs.some((need) => meets(me, need))) &&
      (p.id !== 'officer-calendars' || officerCalendars) &&
      (p.id !== 'dobby' || !!me.dobbyUrl) &&
      (!(me.isOwner && me.orgSetupRequired) || DURING_SETUP.has(p.id)),
  ).map((p) => ({ ...p, words: p.words.filter((w) => typeof w === 'string' || !w[2] || meets(me, w[2])) }));
}

/** Why someone who asked for a panel doesn’t see it. */
export function missingText(id: PanelId, me: CurrentUser): string {
  const panel = panelById(id);
  if (!panel.needs || panel.needs.some((p) => meets(me, p))) return `${panel.name} isn’t available right now.`;
  const permissions = panel.needs.filter((p) => p !== 'owner');
  if (!permissions.length) return `Only an owner can open ${panel.name}.`;
  const names = permissions.map((p) => TEAM_PERMISSIONS[p][0]);
  return `${panel.name} needs the ${names.length > 1 ? `${names.slice(0, -1).join(', ')} or ${names.at(-1)}` : names[0]} permission.`;
}

/** `word`: what matched, shown under the panel's name. `label`: the text in the panel to go to; none when the name itself matched, or the words name an action. */
export interface SettingsHit { panel: SettingsPanel; word: string; label?: string }

/** Panels whose name, or a setting inside them, contains `q`; those where something starts with it come first. `extra`: settings the server lists (the Discord messages). */
export function searchSettings(panels: readonly SettingsPanel[], q: string, extra: Partial<Record<PanelId, readonly string[]>> = {}): SettingsHit[] {
  const term = q.trim().toLowerCase();
  if (!term) return [];
  const found = panels.flatMap((panel) => {
    const words: Word[] = [[panel.name, null], ...panel.words, ...(extra[panel.id] ?? [])];
    const says = words.map((w) => (typeof w === 'string' ? w : w[0]).toLowerCase());
    // A setting called just that comes before a panel whose name only starts with it ("Theme").
    const exact = says.indexOf(term);
    const starts = exact >= 0 ? exact : says.findIndex((s) => s.startsWith(term));
    const at = starts >= 0 ? starts : says.findIndex((s) => s.includes(term));
    if (at < 0) return [];
    const w = words[at]!;
    const [word, label] = typeof w === 'string' ? [w, w] : w;
    return [{ starts: starts >= 0, hit: { panel, word, ...(label && { label }) } as SettingsHit }];
  });
  return [...found.filter((f) => f.starts), ...found.filter((f) => !f.starts)].map((f) => f.hit);
}

/** Addresses from before the pop-up whose panel has another name now; the rest are in `inConnections` or are panel ids. */
const RENAMED: Record<string, readonly [PanelId, anchor?: string]> = {
  'club-location': ['organization'],
  session: ['profile'],
  dashboard: ['tour'],
  integrations: ['connections'],
  'managed-on-server': ['connections'],
  'discord-bot': ['connections', 'connection-discord-bot'],
  'discord-webhook': ['connections', 'connection-discord-webhook'],
  drive: ['google-accounts', 'drive'],
  'org-calendar': ['google-accounts', 'org-calendar'],
  'org-google': ['google-accounts', 'org-calendar'],
};
const IN_CONNECTIONS = new Set(['discord-connectors', 'google-connectors', 'cloudflare-connectors', 'discord-login', 'bootstrap-owner', 'sealing-key', 'smtp',
  'cloudflare', 'd1-backups', 'cloudflare-access-sync', 'access-verification', 'cloudflare-tokens']);
/** The old Advanced section opened for everyone, each seeing their own part of it. */
const ADVANCED: readonly PanelId[] = ['connections', 'sign-in-list', 'tour'];
/** Cloudflare addresses that also led someone with only Approve sign-in changes to the sync's controls. */
const ALSO_SIGN_IN = new Set(['cloudflare-connectors', 'cloudflare-access-sync']);

function locate(target: string): readonly [PanelId, anchor?: string] | null {
  if (Object.hasOwn(RENAMED, target)) return RENAMED[target]!;
  if (IN_CONNECTIONS.has(target) || target.startsWith('connection-')) return ['connections', target];
  if (target.startsWith('step-')) return ['install-steps', target];
  return PANELS.some((p) => p.id === target) ? [target as PanelId] : null;
}

/** Where an address leads for someone who has the panels `has`: the panel, the part of it, and the panel they asked for but don't have. */
export interface SettingsPlace { panel: PanelId; anchor?: string; missing?: PanelId }

export function resolveSettings(target: string, has: readonly PanelId[]): SettingsPlace {
  const first = has.includes('profile') ? 'profile' : (has[0] ?? 'profile');
  if (target === 'advanced') return { panel: ADVANCED.find((id) => has.includes(id)) ?? first };
  const found = locate(target);
  if (!found) return { panel: first };
  const [panel, anchor] = found;
  if (has.includes(panel)) return anchor ? { panel, anchor } : { panel };
  if (ALSO_SIGN_IN.has(target) && has.includes('sign-in-list')) return { panel: 'sign-in-list' };
  if (panel === 'teams' && first === 'profile') return { panel: 'profile', anchor: 'profile-teams' };
  return { panel: first, missing: panel };
}

/** True for the addresses `/setup` used to have: the connections, backups, sign-in list and install steps. */
export const isSetupTarget = (target: string) => DURING_SETUP.has(locate(target)?.[0] ?? 'profile');

/**
 * The part of Settings an address names. A `#fragment` wins over a Google sign-in return
 * (`?drive=`, `?orgGoogle=`), whose query can stay in the address after the return.
 */
export function settingsTarget(url: URL = new URL(location.href)): string {
  if (url.hash.length > 1) return url.hash.slice(1);
  if (url.searchParams.has('orgGoogle')) return 'org-calendar';
  if (url.searchParams.has('drive')) return 'drive';
  return '';
}
