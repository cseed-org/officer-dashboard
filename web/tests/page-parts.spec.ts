import { expect, test, type Page, type Response, type Route } from '@playwright/test';
import { ENDPOINTS } from '../src/lib/contracts';
import { openFilters } from './helpers';

// Page parts in a real browser, without a server: each test answers the calls it needs.
const open = async (page: Page, name: string, props: Record<string, unknown> = {}, query = '') => {
  await page.goto('/__parts' + query);
  await page.evaluate(async ({ name, props }) => {
    const path = '/tests/page-parts.fixture.tsx';
    (await import(/* @vite-ignore */ path)).mount(name, props);
  }, { name, props });
};
const me = { id: 'u', name: 'Ada Example', avatarUrl: null, role: 'leadership', isOwner: true, active: true, discordId: '1', title: null };
const refuse = (r: Route) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server said no.' } } });
const fieldError = (r: Route, fieldErrors: Record<string, string[]>) => r.fulfill({ status: 400, json: { error: { code: 'bad_request', message: 'Validation failed', details: { fieldErrors } } } });
const gate = () => {
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  return { held, release };
};

test.beforeEach(async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop' && !info.tags.includes('@size'), 'one viewport is enough');
  await page.route(/^https?:\/\/[^/]+\/api\//, (r) => (new URL(r.request().url()).pathname === '/api/me' ? r.fulfill({ json: { user: me, onboarding: null, orgSetupRequired: false, dobbyUrl: null, permissions: [] } }) : refuse(r)));
  await page.route('**/__parts*', (r) => r.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><head><meta name="viewport" content="width=device-width"></head><body><div id="fixture"></div></body></html>' }));
});

// The page refuses an answer that breaks the contract, but only once the contract has loaded: a wrong sample would fail now and then.
const wrongSample = async (res: Response) => {
  const { pathname } = new URL(res.url());
  if (!res.ok() || !pathname.startsWith('/api/')) return;
  const spec = Object.values(ENDPOINTS).find((e) => e.method === res.request().method() && new RegExp(`^${e.path.replace(/:\w+/g, '[^/]+')}$`).test(pathname));
  if (!spec || typeof spec.response === 'string') return;
  const { error } = spec.response.safeParse(await res.json().catch(() => null));
  return error && `${pathname}: ${error.message}`;
};
let checks: Promise<string | undefined>[] = [];
test.beforeEach(({ page }) => {
  const own: typeof checks = (checks = []);
  page.on('response', (res) => own.push(wrongSample(res)));
});
test.afterEach(async () => expect((await Promise.all(checks)).filter(Boolean)).toEqual([]));

const person = { id: 'p-1', name: 'Ada Example', pronouns: '', designation: '', bio: '', joinedOn: '2026-09-28' };
const week = { start: '2026-12-21', due: '2026-12-27' };
const builder = {
  cohort: { id: 'c-1', name: 'Fall 2026', status: 'active', startsOn: '2026-09-28', endsOn: null },
  onboarded: true, readOnly: false, me: person, email: 'ada@school.example', project: null, teammates: [], mentors: [], activity: [], joinable: [], thisWeek: 'awaiting',
  schedule: { timezone: 'America/Los_Angeles', today: '2026-12-23', week, dueAt: '2026-12-28T07:59:00.000Z', pastDue: false, current: { effectiveFrom: '2026-09-28', dueWeekday: 0, dueTime: null, updatedAt: 0, updatedBy: null }, pending: null, pendingFirstWeek: null },
};
const portalMe = { account: { id: 'a-1', kind: 'builder', name: 'Ada Example', email: 'ada@school.example', status: 'active', onboarded: false }, cohort: null, officer: false };

test('a check-in cannot be changed while it is sent, and a refused one stays', async ({ page }) => {
  let reads = 0;
  await page.route('**/api/portal/builder', (r) => { reads++; return r.fulfill({ json: builder }); });
  const { held, release } = gate();
  let tries = 0;
  const sent: any[] = [];
  await page.route('**/api/portal/builder/activity', async (r) => {
    sent.push(r.request().postDataJSON());
    if (++tries === 1) {
      await held;
      return refuse(r);
    }
    return r.fulfill({ json: { ok: true, week } });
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
  await expect.poll(() => reads).toBe(2);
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
  await page.route('**/api/lookups', (r) => (works ? r.fulfill({ json: { expenseAccounts: [], funds: [], events: [], subteams: [], hosts: [{ id: 'u-2', name: 'Sam Sample', avatarUrl: null, teamIds: [] }], currentFiscalYear: 2027, lumaPlan: 'free' } }) : refuse(r)));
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

const member = (id: string, first: string) => ({ person_id: id, first_name: first, preferred_name: null, last_name: 'Example', uw_email: null, cs_email: null, personal_email: null, major: null, grad_year: null, campus: null, pronouns: null, demographics: null, join_date: '2026-09-01', agreed_to_membership_agreement: 1, has_been_cseed_officer: 0 });
const found = (...items: object[]) => ({ officers: [], officerRows: [], items, total: items.length, limit: 8, offset: 0, connected: true, lastSync: null, syncError: '', stuckMerges: [], facets: { campus: [], grad_year: [] } });

test('Enter never links a member found for the words before, nor sends the form', async ({ page }) => {
  const { held, release } = gate();
  let works = false;
  await page.route('**/api/members?*', async (r) => {
    if (new URL(r.request().url()).searchParams.get('q') === 'ada') return r.fulfill({ json: found(member('m-ada', 'Ada')) });
    await held;
    return works ? r.fulfill({ json: found(member('m-sam', 'Sam')) }) : refuse(r);
  });
  await open(page, 'Picker');
  const search = page.getByRole('combobox');
  const chosen = page.locator('input[name="memberId"]');
  await search.fill('ada');
  await expect(page.getByRole('option', { name: 'Ada Example' })).toBeVisible();
  // In one go, as fast typing does: no paint between the new words and Enter.
  await search.evaluate((el: HTMLInputElement) => {
    el.value = 'sam';
    el.dispatchEvent(new InputEvent('input', { bubbles: true }));
    el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
  });
  await search.press('Enter');
  await expect(chosen).toHaveValue('');
  await expect(page.getByText('Searching…')).toBeVisible();
  release();
  await expect(page.getByRole('alert')).toContainText('The server said no.');
  await expect(page.getByRole('option')).toHaveCount(0);
  await search.press('Enter');
  await expect(chosen).toHaveValue('');
  await expect(page.locator('form')).toHaveAttribute('data-sent', '0');
  works = true;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('option', { name: 'Sam Example' })).toBeVisible();
  await search.press('Enter');
  await expect(chosen).toHaveValue('m-sam');
});

for (const second of ['held', 'refused'] as const)
  test(`a late reply to the words before is dropped while the next search is ${second}`, async ({ page }) => {
    await open(page, 'Picker');
    // The first search ignores being cancelled, as one that had already been answered does.
    await page.evaluate(({ reply, second }) => {
      const real = window.fetch;
      window.fetch = (input, init) => {
        const url = String(input instanceof Request ? input.url : input);
        if (!url.includes('/api/members?')) return real(input, init);
        if (url.includes('q=ada')) return new Promise((done) => ((window as any).answer = () => done(new Response(JSON.stringify(reply), { headers: { 'content-type': 'application/json' } }))));
        return second === 'held' ? new Promise(() => {}) : Promise.resolve(new Response('{"error":{"code":"internal","message":"The server said no."}}', { status: 500, headers: { 'content-type': 'application/json' } }));
      };
    }, { reply: found(member('m-ada', 'Ada')), second });
    const search = page.getByRole('combobox');
    await search.fill('ada');
    await page.waitForFunction(() => 'answer' in window);
    await search.evaluate((el: HTMLInputElement) => {
      el.value = 'sam';
      el.dispatchEvent(new InputEvent('input', { bubbles: true }));
      (window as any).answer();
    });
    await expect(second === 'held' ? page.getByText('Searching…') : page.getByRole('alert')).toBeVisible();
    await page.waitForTimeout(300);
    await expect(page.getByRole('option')).toHaveCount(0);
    await search.press('Enter');
    await expect(page.locator('input[name="memberId"]')).toHaveValue('');
    await expect(search).toHaveValue('sam');
  });

/** The calendar with these feed items, no meetings, and what `/api/orgcal/events` answers a write. */
async function calendar(page: Page, query: string, items: object[], write: (r: Route) => unknown = refuse, feedWorks = () => true) {
  await page.route('**/api/calendar/feed?*', (r) => !feedWorks() ? refuse(r) : r.fulfill({ json: { items, timezone: 'America/Los_Angeles', sources: [{ id: 'buildspace-weekly', label: 'Buildspace', icon: 'check', hue: 'teal' }] } }));
  await page.route('**/api/orgcal/events*', (r) => (r.request().method() === 'GET' ? r.fulfill({ json: { events: [], timezone: 'America/Los_Angeles' } }) : write(r)));
  await open(page, 'Calendar', { me: { ...me, permissions: [] } }, query);
}
const checkIn = (i: number) => ({ id: `w-${i}`, source: 'buildspace-weekly', type: 'deadline', title: `Weekly check-in due · Project ${i}`, date: '2027-01-17', startsAt: null, endsAt: null, lumaUrl: null, location: null, href: `/buildspace-launchpad?project=p-${i}`, done: false });

test('a meeting cannot be changed or closed while it is saved, and a refused one is kept', async ({ page }) => {
  const { held, release } = gate();
  await calendar(page, '?new=2027-01-15T10:00&w=2027-01-11', [], async (r) => {
    await held;
    return refuse(r);
  });
  const editor = page.locator('dialog#orgcal-editor');
  const title = editor.getByLabel('Title');
  await title.fill('Board meeting');
  await editor.getByRole('button', { name: 'Save' }).click();
  await expect(editor.locator('.oc-ed-fields')).toHaveAttribute('inert', '');
  await expect(editor.locator('.oc-ed-head button')).toBeDisabled();
  await expect(editor.getByRole('button', { name: 'Cancel' })).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(editor).toBeVisible();
  release();
  await expect(editor.getByRole('alert')).toContainText('The server said no.');
  await expect(editor.locator('.oc-ed-fields')).not.toHaveAttribute('inert', '');
  await expect(editor.locator('.oc-ed-head button')).toBeEnabled();
  await expect(title).toHaveValue('Board meeting');
  await title.fill('Board meeting, moved');
  await expect(title).toHaveValue('Board meeting, moved');
});

test('a link to a day’s check-ins opens them while their overlay is off, and leaves it off', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('cseed-orgcal-toggles', '{"buildspace":false}'));
  await calendar(page, '?id=feed~buildspace-weekly~2027-01-17&m=2027-01&w=2027-01-11', [checkIn(1), checkIn(2)]);
  const card = page.locator('dialog#orgcal-item');
  await expect(card.getByRole('link', { name: /Project 1/ })).toBeVisible();
  await expect(card.getByRole('link', { name: /Project 2/ })).toBeVisible();
  await expect(page.locator('[data-cal-event^="feed~"]')).toHaveCount(0);
  await expect(page.locator('[data-overlay="buildspace"] input')).not.toBeChecked();
});

test('a link to a day’s check-ins says when they cannot load, with every overlay off, and trying again opens them', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('cseed-orgcal-toggles', '{"design":false,"purchase":false,"buildspace":false}'));
  let works = false;
  await calendar(page, '?id=feed~buildspace-weekly~2027-01-17&m=2027-01&w=2027-01-11', [checkIn(1), checkIn(2)], refuse, () => works);
  await expect(page.getByText('Deadlines and check-ins couldn’t load')).toBeVisible();
  await expect(page.getByText('Nothing on the calendar')).toHaveCount(0);
  works = true;
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.locator('dialog#orgcal-item').getByRole('link', { name: /Project 2/ })).toBeVisible();
  await expect(page.getByText('Deadlines and check-ins couldn’t load')).toHaveCount(0);
  await expect(page.locator('[data-overlay] input:checked')).toHaveCount(0);
});

test('the last of a day’s grouped check-ins is reached by scrolling and by keyboard', async ({ page }) => {
  const group = Array.from({ length: 12 }, (_, i) => checkIn(i + 1));
  await open(page, 'Chip', { item: { ...checkIn(1), id: 'g', title: 'Weekly check-in due (12)', href: '/calendar', group } });
  const chip = page.getByRole('link', { name: /Weekly check-in due \(12\)/ });
  const list = page.locator('.cw-popover-group');
  const last = list.getByRole('link', { name: /Project 12$/ });
  await chip.hover();
  await list.hover();
  await page.mouse.wheel(0, 2000);
  await expect.poll(() => list.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
  await expect(last).toBeInViewport();
  await page.mouse.move(700, 500);
  await expect(list).toHaveCount(0);
  await chip.focus();
  for (let i = 0; i < 12; i++) await page.keyboard.press('Tab');
  await expect(last).toBeFocused();
  await expect(last).toBeInViewport();
  await page.evaluate(() => window.scrollBy(0, 100));
  await expect(list).toHaveCount(0);
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await chip.blur();
  await chip.focus();
  await expect(list).toBeVisible();
  await page.setViewportSize({ width: 900, height: 800 });
  await expect(list).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('the card of a chip in a widget that lifts under the pointer stays when a list scrolls', async ({ page }) => {
  const group = Array.from({ length: 12 }, (_, i) => checkIn(i + 1));
  await open(page, 'Chip', { item: { ...checkIn(1), id: 'g', title: 'Weekly check-in due (12)', href: '/calendar', group } });
  await page.addStyleTag({ content: '#fixture:hover {transform:translateY(-2px);} #other {position:fixed;right:0;bottom:0;height:50px;overflow:auto;}' });
  const chip = page.getByRole('link', { name: /Weekly check-in due \(12\)/ });
  const list = page.locator('.cw-popover-group');
  const top = () => chip.evaluate((el) => el.getBoundingClientRect().top);
  const settled = await top();
  await chip.hover();
  await expect(list).toBeVisible();
  expect(await top()).toBe(settled - 2);
  await list.hover();
  await expect.poll(top).toBe(settled);
  await page.mouse.wheel(0, 2000);
  await expect.poll(() => list.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
  await expect(list.getByRole('link', { name: /Project 12$/ })).toBeInViewport();
  // Another list on the page.
  await page.evaluate(() => new Promise<void>((done) => {
    const other = Object.assign(document.createElement('div'), { id: 'other', innerHTML: '<p style="height:500px">Other</p>' });
    document.body.append(other);
    other.addEventListener('scroll', () => requestAnimationFrame(() => requestAnimationFrame(() => done())));
    other.scrollTop = 100;
  }));
  await expect(list).toBeVisible();
});

test('focusing a chip below the fold scrolls to it and keeps its card open', async ({ page }) => {
  await open(page, 'Chip', { item: { ...checkIn(1), href: '/calendar' } });
  await page.addStyleTag({ content: '#fixture {padding-top:1500px;}' });
  const chip = page.getByRole('link', { name: /Project 1$/ });
  await chip.evaluate((el: HTMLElement) => new Promise<void>((done) => {
    addEventListener('scroll', () => requestAnimationFrame(() => requestAnimationFrame(() => done())), { once: true });
    el.focus();
  }));
  expect(await page.evaluate(() => scrollY)).toBeGreaterThan(0);
  await expect(page.locator('.cw-item-popover')).toBeVisible();
  await expect(chip).toBeInViewport();
});

test('an empty People tab offers inviting only to those who can', async ({ page }) => {
  for (const canInvite of [true, false]) {
    await open(page, 'Nothing', { tab: 'people', archivedToo: false, canAdd: true, canInvite, hasProjects: true });
    await expect(page.getByRole('button', { name: 'Add builder' })).toBeVisible();
    await expect(page.getByText(/Invites tab/)).toHaveCount(canInvite ? 1 : 0);
  }
});

test('Launchpad setup marks what is required, and gives the focus back when finishing fails', async ({ page }) => {
  await page.route('**/api/portal/builder', (r) => r.fulfill({ json: { ...builder, onboarded: false, me: null } }));
  await page.route('**/api/portal/builder/onboarding', refuse);
  await open(page, 'Builder', { me: portalMe });
  const next = page.locator('[data-onboarding-next]');
  const required = page.locator('.portal-form .field-label', { hasText: '(required)' });
  await expect(required).toHaveText('Your name (required)');
  await expect(required.locator('.field-req')).toHaveCSS('font-weight', '400');
  await next.click();
  await expect(required).toHaveText('Project name (required)');
  await page.getByLabel('Project name').fill('Rocket');
  await next.click();
  await next.click();
  await expect(page.getByRole('alert')).toContainText('The server said no.');
  await expect(next).toBeFocused();
});
