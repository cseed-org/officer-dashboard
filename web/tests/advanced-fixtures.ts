import type { Page } from '@playwright/test';

/**
 * Everything Settings' server panels read, in the page, for the mocked tests and screenshots: all ten
 * integrations and six install steps a real server reports (server/internal/api/setup.go),
 * the four dashboard-held connections and a configured sign-in list sync.
 */
export type Access = 'owner' | 'manager' | 'officer' | 'approver';

const docs = 'https://example.org/docs/configuration.md';
const integration = (key: string, label: string, state: string, detail: string, action = 'env') => ({ key, label, state, detail, action, docs });

export const INTEGRATIONS = [
  integration('drive', 'Google Drive', 'missing', 'Connect a Google account and choose a shared drive folder. ; Last export: no export yet', 'connect'),
  integration('org-calendar', 'Org Google Calendar', 'connected', 'Connected as club@example.org', 'connect'),
  integration('discord-login', 'Discord login', 'configured', 'Set DISCORD_CLIENT_ID and DISCORD_CLIENT_SECRET_FILE in host configuration.'),
  integration('discord-bot', 'Discord bot', 'configured', 'Add the bot token in Settings > Advanced > Discord connectors.'),
  integration('discord-webhook', 'Discord notifications', 'missing', 'Add the webhook URL in Settings > Advanced > Discord connectors.'),
  integration('smtp', 'SMTP email', 'missing', 'Set SMTP_HOST and SMTP_FROM; use SMTP_USERNAME_FILE and SMTP_PASSWORD_FILE in host secrets.'),
  integration('cloudflare', 'Cloudflare sync', 'configured', 'Set CLOUDFLARE_API_TOKEN_FILE in host secrets and the account/resource IDs. Last sync: 2026-12-03T10:00:00Z'),
  integration('d1-backups', 'D1 backups', 'configured', 'Managed by the backup container. Last D1 upload: unavailable in dashboard status.', 'none'),
  integration('bootstrap-owner', 'Bootstrap owner', 'configured', 'Set BOOTSTRAP_OWNER_DISCORD_ID and BOOTSTRAP_OWNER_NAME in host configuration. Existing ownership survives restarts.'),
  integration('sealing-key', 'Token sealing key', 'configured', 'Run scripts/setup host --yes on the host, then recreate the dashboard container.'),
];

export const STEPS = [
  { key: 'settings', label: 'Host settings and Discord sign-in', state: 'done', detail: 'DISCORD_CLIENT_ID and its client secret are set.', command: 'scripts/setup discord --yes' },
  { key: 'owner', label: 'First owner', state: 'todo', detail: 'No owner yet.', command: 'scripts/setup discord connect' },
  { key: 'notifications', label: 'Discord notifications', state: 'todo', detail: 'No notification webhook, so alerts reach nobody.', command: 'scripts/setup discord connect' },
  { key: 'backups', label: 'Backups', state: 'done', detail: 'The last backup succeeded 2026-12-02 03:00 UTC.', command: 'scripts/setup verify' },
  { key: 'tokens', label: 'Service token expiry', state: 'unknown', detail: 'Only root can read the expiry dates, so the dashboard can’t check them. The command warns 30 days before a token expires.', command: 'scripts/setup verify' },
  { key: 'access-sync', label: 'Access sync', state: 'off', detail: 'The dashboard is not managing the Cloudflare sign-in list on this server.',
    command: 'scripts/setup apply --token-file <values-dir>/cloudflare-token --access-sync-token-file <values-dir>/cloudflare-access-sync-token (docs/deploy/updating.md, the one-time sign-in emails step)' },
];

const field = (name: string, label: string, secret: boolean, set: boolean, value: string | null = null) => ({ name, label, secret, set, value });
const connection = (name: string, label: string, purpose: string, state: string, source: string, fields: unknown[], note = '') => ({
  name, label, purpose, note, testNote: 'The test checks the value. Nothing is sent.', state, source,
  updatedAt: source === 'dashboard' ? '2026-12-01T18:00:00.000Z' : null, updatedBy: source === 'dashboard' ? 'Sample owner' : null, fields,
});

export const CONNECTIONS = {
  writable: true, readOnlyReason: null, enableCommands: [],
  connections: [
    connection('discord-bot', 'Discord bot', 'Sends invitation links to new officers as Discord direct messages.', 'active', 'host', [field('token', 'Bot token', true, true)]),
    connection('discord-webhook', 'Discord notifications', 'Posts purchase request notifications and operational alerts to a Discord channel.', 'unset', 'none', [field('url', 'Webhook URL', true, false)],
      'Backup and update notifications are sent from the host and keep using the host’s webhook file. To set it when there is none, run scripts/setup discord connect on the host.'),
    connection('google-oauth', 'Google OAuth client', 'Lets officers connect Google Calendar, and owners connect the organization calendar and Google Drive.', 'active', 'dashboard',
      [field('clientId', 'Client ID', false, true, '123456789012-sample.apps.googleusercontent.com'), field('clientSecret', 'Client secret', true, true)]),
    connection('google-service-account', 'Google service account', 'Stores uploaded files in Google Drive when no Google account is connected for Drive.', 'unset', 'none',
      [field('key', 'Key file (JSON)', true, false), field('driveRootFolderId', 'Drive root folder ID', false, false)]),
  ],
};

export const ACCESS_SYNC = {
  configured: false, groupId: null, groupName: null, started: false, paused: false, pausedReason: null, lastSuccessAt: null, lastError: null,
  failures: 0, failingSince: null, failing: false, drift: false, plan: null, plannedAt: null, held: null, revocations: [], revokeRefusedAt: null,
  token: null, noAccessEmail: 2, inviteGrants: [], canManage: true, takeOver: null,
};

export async function mockAdvanced(page: Page, access: Access, { unfinished = false, overrides = {} as Record<string, unknown> } = {}) {
  const requests: string[] = [];
  const permissions = access === 'manager' ? ['manage_connections'] : access === 'approver' ? ['manage_connections', 'approve_sign_in_changes'] : [];
  const fixtures: Record<string, unknown> = {
    '/api/me': {
      user: { id: 'test', name: 'Sample officer', role: 'officer', isOwner: access === 'owner', avatarUrl: null, discordId: '100000000000000001', title: null },
      permissions, onboarding: null, orgSetupRequired: unfinished,
    },
    '/api/me/prefs': { timezoneMode: 'club', timezone: '', effectiveTimezone: 'UTC', widgetLayout: [] },
    '/api/club/settings': { orgName: 'Sample club', clubTimezone: 'UTC', location: 'Seattle' },
    '/api/subteams': { subteams: [{ id: 'events', name: 'Events', members: 2, handlesDesign: false, permissions: [] }] },
    '/api/settings/backups': { d1Schedule: 'daily', d1UtcHour: 17, driveSchedule: 'monthly' },
    '/api/settings/discord-messages': { messages: [] },
    '/api/setup/status': { integrations: INTEGRATIONS, steps: STEPS },
    '/api/settings/connections': CONNECTIONS,
    '/api/admin/access-sync': ACCESS_SYNC,
    '/api/settings/drive/status': {
      redirectUri: 'https://officers.cseed.co/auth/drive-google/callback',
      configured: true, connected: false, email: null, needsReconnect: false, rootFolderId: '', rootFromEnv: false, rootReachable: false, rootName: null,
      sharedDrive: false, canWrite: false, storage: 'local', usage: null, error: null,
    },
    '/api/settings/org-google/status': { redirectUri: 'https://officers.cseed.co/auth/org-google/callback', configured: true, connected: true, email: 'club@example.org', needsReconnect: false, lastSyncError: null, push: { enabled: true, reason: null, channels: [] }, inbox: { lastImportAt: null }, quotaLimitedUntil: null },
    ...overrides,
  };
  // Only the API: a `**/api/**` glob would also catch the dev server's /src/lib/api/ modules.
  await page.route((url) => url.pathname.startsWith('/api/'), async (route) => {
    const path = new URL(route.request().url()).pathname;
    requests.push(path);
    await route.fulfill(fixtures[path] !== undefined ? { json: fixtures[path] } : { status: 503, json: { error: 'unavailable' } });
  });
  return requests;
}
