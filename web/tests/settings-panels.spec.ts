import { expect, test } from '@playwright/test';
import { advancedAttention } from '../src/lib/advancedAttention';
import type { Permission, SetupStatus } from '../src/lib/contracts';
import { normalizeHref } from '../src/lib/routes';
import type { CurrentUser } from '../src/lib/session';
import { PANELS, resolveSettings, searchSettings, settingsTarget, visiblePanels, type PanelId } from '../src/lib/settingsPanels';
import { INTEGRATIONS, STEPS } from './advanced-fixtures';

/** The Settings pop-up's panels: who sees which, what the search finds, and where old addresses lead. No browser. */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'unit tests run once'));

const person = (permissions: Permission[] = [], over: Partial<CurrentUser> = {}): CurrentUser =>
  ({ id: 'u', name: 'Sample', role: 'officer', isOwner: false, avatarUrl: null, discordId: '1', title: null, permissions, ...over }) as CurrentUser;
const ids = (me: CurrentUser, calendars = true) => visiblePanels(me, { officerCalendars: calendars }).map((p) => p.id);
const OWN: PanelId[] = ['profile', 'time-zone', 'agents', 'tour', 'appearance', 'calendar'];

test('an officer with no permissions sees their own panels only', () => {
  expect(ids(person())).toEqual(OWN);
});

test('each permission adds the panels it can use, and no others', () => {
  const added = (permission: Permission, calendars = true) => ids(person([permission]), calendars).filter((id) => !OWN.includes(id));
  expect(added('organization_settings')).toEqual(['organization', 'club-links', 'welcome-pictures']);
  // Admin decides what a team may do, so it opens Teams too (the server lets it change the permissions, not the teams).
  for (const p of ['manage_teams', 'admin'] as const) expect(added(p), p).toEqual(['teams']);
  expect(added('manage_connections')).toEqual(['discord', 'luma', 'officer-calendars', 'connections', 'google-accounts', 'backups', 'install-steps']);
  expect(added('manage_connections', false)).not.toContain('officer-calendars');
  for (const p of ['edit_officers', 'deactivate_accounts', 'invite_officers'] as const) expect(added(p), p).toEqual(['accounts']);
  expect(added('approve_sign_in_changes')).toEqual(['sign-in-list']);
  expect(added('audit_log_and_tokens')).toEqual(['service-tokens', 'bots', 'audit-log']);
  for (const p of ['approve_purchases', 'manage_launchpad', 'handles_design'] as const) expect(added(p), p).toEqual([]);
});

test('an owner sees every panel; while organization setup is unfinished, only the connections and install ones', () => {
  expect(ids(person([], { isOwner: true, dobbyUrl: 'https://dobby.example.org' }))).toEqual(PANELS.map((p) => p.id));
  expect(ids(person([], { isOwner: true, orgSetupRequired: true }))).toEqual(['sign-in-list', 'connections', 'google-accounts', 'backups', 'install-steps']);
});

test('Dobby is there for an admin, once the server has its address, and the search knows its settings', () => {
  const dobbyUrl = 'https://dobby.example.org';
  expect(ids(person(['admin'], { dobbyUrl }))).toContain('dobby');
  for (const me of [person([], { dobbyUrl }), person(['manage_connections', 'organization_settings'], { dobbyUrl }), person(['admin']), person([], { isOwner: true, dobbyUrl: null })]) expect(ids(me)).not.toContain('dobby');
  const found = (me: CurrentUser) => searchSettings(visiblePanels(me, { officerCalendars: true }), 'weekly digest').map((h) => [h.panel.id, h.word, h.label]);
  expect(found(person(['admin'], { dobbyUrl }))).toEqual([['dobby', 'Weekly digest', undefined]]);
  expect(found(person([], { dobbyUrl }))).toEqual([]);
});

test('the search finds panel names and the settings inside them, only among the panels the person has', () => {
  const owner = visiblePanels(person([], { isOwner: true }), { officerCalendars: true });
  const found = (q: string, panels = owner) => searchSettings(panels, q).map((h) => [h.panel.id, h.word]);
  expect(found('birthday')).toContainEqual(['profile', 'Birthday']);
  expect(found('SMTP')).toEqual([['connections', 'SMTP email']]);
  expect(found('teams')).toContainEqual(['teams', 'Teams']);
  // The setting called Theme, not the panel whose name starts with it.
  expect(searchSettings(owner, 'theme')[0]).toMatchObject({ panel: { id: 'appearance' }, label: 'Theme' });
  expect(found('   ')).toEqual([]);
  expect(found('zzz')).toEqual([]);
  const own = visiblePanels(person(), { officerCalendars: true });
  expect(found('SMTP', own)).toEqual([]);
  // With Admin alone nobody adds, renames or removes a team, so those words aren't offered.
  const admin = visiblePanels(person(['admin']), { officerCalendars: true });
  for (const q of ['add team', 'rename team', 'remove team']) {
    expect(found(q, admin), q).toEqual([]);
    expect(found(q).map(([id]) => id), q).toContain('teams');
  }
  expect(found('approve purchases', admin)).toEqual([['teams', 'Approve purchases']]);
  // What the server lists (the Discord messages) is searched too.
  expect(searchSettings(owner, 'waitlist', { discord: ['Luma waitlist opened'] }).map((h) => [h.panel.id, h.word])).toEqual([['discord', 'Luma waitlist opened']]);
});

test('the search knows everyday words, and puts what starts with them first', () => {
  const owner = visiblePanels(person([], { isOwner: true }), { officerCalendars: true });
  const own = visiblePanels(person(), { officerCalendars: true });
  const first = (q: string, panels = own) => searchSettings(panels, q)[0]?.panel.id;
  expect(first('notifications')).toBe('calendar');
  expect(searchSettings(owner, 'notifications').map((h) => h.panel.id)).toContain('calendar');
  expect(first('dark mode')).toBe('appearance');
  expect(first('timezone')).toBe('time-zone');
  expect(first('club name', owner)).toBe('organization');
  expect(searchSettings(owner, 'club name')[0]?.label).toBe('Organization name');
  expect(first('add officer', owner)).toBe('accounts');
});

test('every address Settings has ever had opens the panel that holds it now', () => {
  const owner = ids(person([], { isOwner: true }));
  const at = (target: string) => {
    const r = resolveSettings(target, owner);
    return [r.panel, r.anchor ?? null];
  };
  const cases: Record<string, [PanelId, string | null]> = {
    '': ['profile', null], profile: ['profile', null], appearance: ['appearance', null], 'time-zone': ['time-zone', null],
    organization: ['organization', null], 'club-location': ['organization', null], teams: ['teams', null], 'club-links': ['club-links', null],
    calendar: ['calendar', null], 'officer-calendars': ['officer-calendars', null], discord: ['discord', null], luma: ['luma', null], agents: ['agents', null],
    session: ['profile', null], dashboard: ['tour', null], advanced: ['connections', null], integrations: ['connections', null],
    connections: ['connections', null], 'managed-on-server': ['connections', null],
    'discord-connectors': ['connections', 'discord-connectors'], 'google-connectors': ['connections', 'google-connectors'], 'cloudflare-connectors': ['connections', 'cloudflare-connectors'],
    'discord-bot': ['connections', 'connection-discord-bot'], 'discord-webhook': ['connections', 'connection-discord-webhook'],
    'connection-google-oauth': ['connections', 'connection-google-oauth'], 'discord-login': ['connections', 'discord-login'], 'bootstrap-owner': ['connections', 'bootstrap-owner'],
    'sealing-key': ['connections', 'sealing-key'], smtp: ['connections', 'smtp'], cloudflare: ['connections', 'cloudflare'], 'd1-backups': ['connections', 'd1-backups'],
    'cloudflare-access-sync': ['connections', 'cloudflare-access-sync'], 'access-verification': ['connections', 'access-verification'], 'cloudflare-tokens': ['connections', 'cloudflare-tokens'],
    drive: ['google-accounts', 'drive'], 'org-calendar': ['google-accounts', 'org-calendar'], 'org-google': ['google-accounts', 'org-calendar'],
    backups: ['backups', null], 'sign-in-list': ['sign-in-list', null], 'install-steps': ['install-steps', null], 'step-owner': ['install-steps', 'step-owner'],
    accounts: ['accounts', null], 'service-tokens': ['service-tokens', null], bots: ['bots', null], 'audit-log': ['audit-log', null],
    'bot-settings': ['bot-settings', null],
    nonsense: ['profile', null], 
  };
  for (const [target, want] of Object.entries(cases)) expect(at(target), target || '(none)').toEqual(want);
  // Words every object answers to are no address.
  for (const target of ['constructor', 'toString', '__proto__']) expect(at(target), target).toEqual(['profile', null]);
});

test('an address whose panel the person does not have opens Profile and says which one was asked for', () => {
  const own = ids(person());
  expect(resolveSettings('install-steps', own)).toEqual({ panel: 'profile', missing: 'install-steps' });
  expect(resolveSettings('audit-log', own)).toEqual({ panel: 'profile', missing: 'audit-log' });
  // Only an owner has the bot's settings, whatever permissions someone else holds.
  expect(resolveSettings('bot-settings', ids(person(['manage_connections', 'admin'])))).toEqual({ panel: 'profile', missing: 'bot-settings' });
  // "You were added to Design" links here: the person's own teams are on their profile.
  expect(resolveSettings('teams', own)).toEqual({ panel: 'profile', anchor: 'profile-teams' });
  // Advanced always opened for everyone: the first part of it they still have.
  expect(resolveSettings('advanced', own)).toEqual({ panel: 'tour' });
  const approver = ids(person(['approve_sign_in_changes']));
  expect(resolveSettings('advanced', approver)).toEqual({ panel: 'sign-in-list' });
  // They can't open Connections, and the sync's controls are on the panel they do have.
  expect(resolveSettings('cloudflare-access-sync', approver)).toEqual({ panel: 'sign-in-list' });
  expect(resolveSettings('cloudflare-connectors', approver)).toEqual({ panel: 'sign-in-list' });
});

test('a sign-in return names its panel, and a fragment wins over it', () => {
  const at = (u: string) => settingsTarget(new URL(u, 'http://x'));
  expect(at('/settings')).toBe('');
  expect(at('/settings?drive=connected')).toBe('drive');
  expect(at('/settings?orgGoogle=failed')).toBe('org-calendar');
  expect(at('/settings?drive=connected#install-steps')).toBe('install-steps');
});

test('malformed legacy record links pass through unchanged', () => {
  expect(normalizeHref('/requests/%zz')).toBe('/requests/%zz');
  expect(normalizeHref('/events/%FF')).toBe('/events/%FF');
});

test('old Admin and Officers addresses lead to the Settings panels that replaced them', () => {
  expect(normalizeHref('/admin')).toBe('/settings#accounts');
  expect(normalizeHref('/admin#users')).toBe('/settings#accounts');
  expect(normalizeHref('/admin/audit')).toBe('/settings#audit-log');
  expect(normalizeHref('/admin?tab=tokens')).toBe('/settings#service-tokens');
  expect(normalizeHref('/officers?tab=access')).toBe('/settings#accounts');
  expect(normalizeHref('/officers?tab=access&new=1')).toBe('/settings?new=1#accounts');
  expect(normalizeHref('/officers?tab=tokens&new=1')).toBe('/settings?new=1#service-tokens');
  expect(normalizeHref('/officers?tab=audit')).toBe('/settings#audit-log');
  // The tabs that stayed are left alone.
  expect(normalizeHref('/officers?tab=invites')).toBe('/officers?tab=invites');
  expect(normalizeHref('/officers?person=u1')).toBe('/officers?person=u1');
});

test('a failing backup needs attention once, not once per place that reports it', () => {
  const detail = 'The last backup failed.';
  const status = {
    integrations: INTEGRATIONS.map((i) => (i.key === 'd1-backups' ? { ...i, state: 'error', detail } : i)),
    steps: STEPS.map((s) => (s.key === 'backups' ? { ...s, state: 'todo', detail } : s)),
  } as SetupStatus;
  expect(advancedAttention(status).items).toEqual([{ key: 'backups', label: 'Backups', text: detail, href: '#backups' }]);
});
