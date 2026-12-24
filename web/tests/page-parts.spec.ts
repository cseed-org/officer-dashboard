import { expect, test, type Page, type Route } from '@playwright/test';
import { openFilters } from './helpers';

// Page parts in a real browser, without a server: each test answers the calls it needs.
const open = async (page: Page, name: string, props: Record<string, unknown> = {}, query = '') => {
  await page.goto('/__parts' + query);
  await page.evaluate(async ({ name, props }) => {
    const path = '/tests/page-parts.fixture.tsx';
    (await import(/* @vite-ignore */ path)).mount(name, props);
  }, { name, props });
};
const me = { id: 'u', name: 'Ada Example', role: 'coordinator', isOwner: true, active: true };
const refuse = (r: Route) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server said no.' } } });
const fieldError = (r: Route, fieldErrors: Record<string, string[]>) => r.fulfill({ status: 400, json: { error: { code: 'bad_request', message: 'Validation failed', details: { fieldErrors } } } });
const gate = () => {
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  return { held, release };
};

test.beforeEach(async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop' && !info.tags.includes('@size'), 'one viewport is enough');
  await page.route(/^https?:\/\/[^/]+\/api\//, (r) => (new URL(r.request().url()).pathname === '/api/me' ? r.fulfill({ json: { user: me, permissions: [] } }) : refuse(r)));
  await page.route('**/__parts*', (r) => r.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><head><meta name="viewport" content="width=device-width"></head><body><div id="fixture"></div></body></html>' }));
});

const person = { id: 'p-1', name: 'Ada Example', pronouns: '', designation: '', bio: '', joinedOn: '2026-09-28' };
const week = { start: '2026-12-21', due: '2026-12-27' };
const builder = {
  cohort: { id: 'c-1', name: 'Fall 2026', status: 'active', startsOn: '2026-09-28', endsOn: null },
  onboarded: true, readOnly: false, me: person, email: 'ada@school.example', project: null, teammates: [], mentors: [], activity: [], joinable: [], thisWeek: 'awaiting',
  schedule: { today: '2026-12-23', week, current: { dueWeekday: 0, dueTime: null }, pending: null },
};
const portalMe = { account: { id: 'a-1', kind: 'builder', name: 'Ada Example', email: 'ada@school.example', status: 'active', onboarded: false }, cohort: null, officer: false };

test('a check-in cannot be changed while it is sent, and a refused one stays', async ({ page }) => {
  await page.route('**/api/portal/builder', (r) => r.fulfill({ json: builder }));
  const { held, release } = gate();
  let tries = 0;
  const sent: any[] = [];
  await page.route('**/api/portal/builder/activity', async (r) => {
    sent.push(r.request().postDataJSON());
    if (++tries === 1) {
      await held;
      return refuse(r);
    }
    return r.fulfill({ json: { entry: {} } });
  });
  await open(page, 'Builder', { me: portalMe });
  const form = page.locator('[data-entry-form="request"]');
  await expect(form.getByRole('group', { name: 'Kind' }).getByRole('button')).toHaveCount(2);
  await form.getByRole('button', { name: 'I’ll be away' }).click();
  await form.getByRole('textbox', { name: 'When and why' }).fill('Away on Friday');
  await form.getByRole('button', { name: 'Let them know' }).click();
  await expect(form).toHaveAttribute('inert', '');
  await expect(page.locator('[data-entry-form="weekly"]')).not.toHaveAttribute('inert', '');
  release();
  await expect(form.getByRole('alert')).toContainText('The server said no.');
  await expect(form).not.toHaveAttribute('inert', '');
  await expect(form.getByRole('textbox', { name: 'When and why' })).toHaveText('Away on Friday');
  await expect(form.getByRole('button', { name: 'Let them know' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(form.getByRole('textbox', { name: 'When and why' })).toHaveText('');
  expect(sent.map((s) => [s.kind, s.body])).toEqual([['absence', 'Away on Friday'], ['absence', 'Away on Friday']]);
});

test('Launchpad setup names a mistake at its field, also one the server finds at the end', { tag: '@size' }, async ({ page }) => {
  await page.route('**/api/portal/builder', (r) => r.fulfill({ json: { ...builder, onboarded: false, me: null, joinable: [{ id: 'pr-1', name: 'Sample project', track: 'Software', description: '', builders: [] }] } }));
  await page.route('**/api/portal/builder/onboarding', (r) => fieldError(r, { 'links.0': ['Use a full web link'] }));
  await open(page, 'Builder', { me: portalMe });
  const next = page.locator('[data-onboarding-next]');
  const name = page.getByLabel('Your name');
  await name.fill('');
  await next.click();
  await expect(name).toBeFocused();
  await expect(name).toHaveAccessibleDescription('Add your name.');
  await name.fill('Ada Example');
  await expect(name).not.toHaveAttribute('aria-invalid');
  await next.click();
  await next.click();
  const choice = page.getByRole('radiogroup', { name: 'Which project?' });
  await expect(choice).toBeFocused();
  await expect(choice).toHaveAccessibleDescription(/Choose the project you’re joining/);
  await page.getByRole('radio', { name: /Start a new project/ }).check();
  await page.getByLabel('Links').fill('not a link');
  await next.click();
  await expect(page.getByLabel('Project name')).toBeFocused();
  await expect(page.getByLabel('Links')).toHaveAccessibleDescription(/isn’t a full web link/);
  await page.getByLabel('Project name').fill('Rocket');
  await page.getByLabel('Links').fill('https://example.org/rocket');
  await next.click();
  await next.click();
  await expect(page.getByLabel('Links')).toBeFocused();
  await expect(page.getByLabel('Links')).toHaveAccessibleDescription('Use a full web link');
  await expect(page.getByLabel('Project name')).toHaveValue('Rocket');
});

for (const [reason, offered] of [['expired', true], ['not_found', true], ['used', true], ['disabled', false]] as const)
  test(`an invite that is ${reason} ${offered ? 'offers' : 'does not offer'} signing in`, async ({ page }) => {
    await page.route('**/api/portal/invite*', (r) => r.fulfill({ json: { valid: false, reason, kind: null, cohortName: null, emailHint: null, name: null } }));
    await open(page, 'Join', {}, '?token=sample');
    await expect(page.locator(`[data-join-error="${reason}"]`)).toBeVisible();
    await expect(page.locator('[data-join-continue]')).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'Sign in to Launchpad' })).toHaveCount(offered ? 1 : 0);
  });

test('a mistake on another setup step is named in words, with a way there', async ({ page }) => {
  const profile = { phone: '206 555 0100', birthday: '03-14', preferredName: null, pronouns: null, personalEmail: 'x@y.example', schoolEmail: null, gradDate: null, title: null, linkedin: null, subteams: [], startTerm: 'Fall 2026' };
  await page.route('**/api/me/profile', (r) => fieldError(r, { personalEmail: ['Enter a valid email'] }));
  await open(page, 'Stages', { data: { profile, subteams: [], subteamLocked: true, defaultSubteams: [] } });
  await page.locator('[data-profile-form]').evaluate((form: HTMLFormElement) => form.requestSubmit());
  await expect(page.getByRole('alert')).toContainText('Personal email: Enter a valid email.');
  await page.getByRole('button', { name: 'Go to About you' }).click();
  await expect(page.locator('[data-stage]')).toHaveText('about');
  await expect(page.getByLabel('Personal email')).toHaveValue('x@y.example');
  await expect(page.getByLabel('Personal email')).toHaveAccessibleDescription('Enter a valid email');
});

test('Growth without members leads to Members, and names Sync now to those who have it', async ({ page }) => {
  for (const [permissions, sync] of [[['edit_officers'], 1], [[], 0]] as const) {
    await open(page, 'Members', { me: { ...me, isOwner: false, permissions } });
    await expect(page.getByRole('link', { name: 'Open Members' })).toHaveAttribute('href', '/members');
    await expect(page.getByText(/Sync now/)).toHaveCount(sync);
  }
});

const entry = (id: string, name: string) => ({ id, actor: { id: name, name, avatarUrl: null }, actorTokenName: null, actorAgentName: null, action: 'event.updated', entityType: 'event', entityId: id, before: null, after: null, createdAt: '2026-12-01T18:00:00.000Z' });

test('the audit log says which kind is empty, and a failed older page belongs to its kind', { tag: '@size' }, async ({ page }) => {
  await page.route('**/api/admin/audit?*', (r) => {
    const q = new URL(r.request().url()).searchParams;
    if (q.get('cursor')) return refuse(r);
    return r.fulfill({ json: q.get('entityType') === 'contact' ? { items: [], nextCursor: null } : { items: [entry('a', 'Ada Example'), entry('b', 'Sam Sample')], nextCursor: 'more' } });
  });
  await open(page, 'Audit');
  await page.getByRole('button', { name: 'Load older entries' }).click();
  await expect(page.getByRole('alert')).toContainText('The server said no.');
  await page.getByLabel('What').selectOption('Contacts');
  await expect(page.getByText('Nothing logged for Contacts')).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
  await page.getByRole('button', { name: 'Show everything' }).click();
  await expect(page.locator('.audit-row')).toHaveCount(2);
  await openFilters(page);
  expect((await page.getByLabel('Since').boundingBox())!.width).toBeGreaterThan(100);
  await page.getByLabel('Who').selectOption('Sam Sample');
  await expect(page.locator('.audit-row')).toHaveCount(1);
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await expect(page.locator('.audit-row')).toHaveCount(2);
});

test('without an address the invitation field is open, and a refused save is an error', async ({ page }) => {
  const settings = { mode: 'invites', calendarState: 'ready', calendarModeAvailable: false, accountEmail: null, calendarEmail: null, effectiveEmail: null, retiredGoogle: null };
  await page.route('**/api/me/calendar', (r) => (r.request().method() === 'PUT' ? refuse(r) : r.fulfill({ json: settings })));
  await open(page, 'Address');
  await expect(page.locator('[data-calendar-effective]')).toContainText('no address for your invitations yet');
  const field = page.getByLabel('Send invitations to');
  await expect(field).toHaveValue('');
  await field.fill('ada@school.example');
  await page.getByRole('button', { name: 'Save address' }).click();
  await expect(page.getByRole('alert')).toContainText('The server said no.');
  await expect(field).toHaveValue('ada@school.example');
});

test('invitees stay when the names do not load, and trying again names them', async ({ page }) => {
  let works = false;
  await page.route('**/api/lookups', (r) => (works ? r.fulfill({ json: { subteams: [], hosts: [{ id: 'u-2', name: 'Sam Sample' }] } }) : refuse(r)));
  await open(page, 'Invitees');
  await expect(page.getByRole('alert')).toContainText('Couldn’t load the officers and subteams');
  await expect(page.getByRole('button', { name: /^Remove/ })).toHaveCount(1);
  works = true;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByText('Sam Sample').first()).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('the agenda says which items run on into a day', async ({ page }) => {
  await open(page, 'Agenda', { monday: '2026-12-21', day: '2026-12-21', entries: [{ id: 'trip', title: 'Retreat', hue: 'blue', from: '2026-12-22', to: '2026-12-24' }] });
  await expect(page.locator('[data-agenda-day="2026-12-23"]')).toContainText('Continues: Retreat');
  await expect(page.locator('[data-agenda-day="2026-12-22"]')).not.toContainText('Continues');
});
