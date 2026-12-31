import { expect, test, type Page, type Route } from '@playwright/test';
import type { DesignRequestsListResponse } from '../src/lib/contracts';
import { devLogin, escapeSaved, openDialog, overflow, settle, watchErrors } from './helpers';
import { directory } from './person-fixture';

/**
 * PersonDrawer, the one side drawer every people page opens: from a row on Board
 * Members, Members and External Contacts; deep-linked with ?person=<id> (old ?id= links land
 * on it too); Esc and Back close it, Forward reopens it, focus returns to the row; edits work
 * from its Manage tab; and on phones it fills the screen.
 */

/** On phones (< 768px) the drawer covers the whole viewport. */
async function expectFullScreenOnPhone(page: Page) {
  const vw = page.viewportSize()!.width;
  // Polled: the drawer slides in, so an early box is mid-animation.
  const box = async () => {
    const b = await openDialog(page).boundingBox();
    return b ? [Math.round(b.x), Math.round(b.width)] : null;
  };
  if (vw < 768) await expect.poll(box).toEqual([0, vw]);
  else await expect.poll(async () => ((await box())?.[1] ?? vw) < vw).toBe(true);
  expect(await overflow(page)).toEqual([]);
}

test('Officers: open from the list, stats and activity, edit, Esc, Back and Forward', async ({ page }) => {
  const errors = watchErrors(page);
  // Activity lists the newest eight, so look for one Priya has just made, not a seeded one.
  const title = `Recap slides ${Date.now()}`;
  await devLogin(page, 'officer');
  const made = await page.request.post('/api/design-requests', { data: { title, type: 'slides', brief: 'Slides for the recap.' } });
  expect(made.ok(), await made.text()).toBe(true);
  await devLogin(page, 'coordinator');
  // A try that stopped halfway leaves the title it had saved.
  expect((await page.request.patch('/api/officers/user-priya', { data: { title: 'VP Events' } })).ok()).toBe(true);
  const design = await page.request.get('/api/design-requests');
  await expect(design).toBeOK();
  const { items }: DesignRequestsListResponse = await design.json();
  const openDesign = items.filter((r) => r.stage !== 'delivered' &&
    (r.requester.id === 'user-priya' || r.assignee?.id === 'user-priya')).length;
  expect(openDesign).toBeGreaterThanOrEqual(2); // Priya's two open seed requests.
  await page.goto('/officers');
  await settle(page);

  const name = page.locator('[data-section="officers"]').getByRole('button', { name: 'Priya Shah', exact: true });
  await name.click();
  await expect(page).toHaveURL(/\/officers\?person=user-priya$/);
  const d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Priya Shah' })).toBeFocused();
  await expectFullScreenOnPhone(page);
  // Check the drawer's aggregate against the design board, including any added requests.
  const stats = d.locator('[data-person-stats]');
  await expect(stats).toContainText('Open design requests');
  await expect(stats.locator('div', { hasText: 'Open design requests' }).locator('dd')).toHaveText(String(openDesign));
  await d.getByRole('tab', { name: 'Activity', exact: true }).click();
  await expect(d.locator('[data-person-activity]')).toContainText(title);

  // Esc closes, drops ?person and gives focus back to the name in the row.
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/officers$/);
  await expect(name).toBeFocused();

  // Back closes a drawer opened from the list; Forward opens it again.
  await name.click();
  await expect(openDialog(page)).toHaveCount(1);
  await page.goBack();
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/officers$/);
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => setTimeout(r)))); // the panel hears that it closed after it has
  await page.goForward();
  await expect(openDialog(page).getByRole('heading', { level: 2, name: 'Priya Shah' })).toBeVisible();

  // Edit from the Manage tab (Edit officers changes teams, title, term).
  await openDialog(page).getByRole('tab', { name: 'Manage', exact: true }).click();
  const role = openDialog(page).getByLabel('Title', { exact: true });
  await role.fill('VP Events (acting)');
  await openDialog(page).getByRole('button', { name: 'Save changes' }).click();
  await expect(openDialog(page).getByRole('status')).toContainText('Saved');
  await expect(page.locator('[data-section="officers"]')).toContainText('VP Events (acting)');
  await role.fill('VP Events');
  await openDialog(page).getByRole('button', { name: 'Save changes' }).click();
  await expect(openDialog(page).getByRole('status')).toContainText('Saved');
  expect(errors).toEqual([]);
});

// A list still loading when a test ends must not fail it.
test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

/** Priya's Manage tab. Her values live in `server`: the list reads them, a save changes them. */
async function managePriya(page: Page, stored: object = {}) {
  const server: Record<string, unknown> = { title: 'VP Events', startTerm: 'Fall 2025', schoolEmail: 'priya@school.example', personalEmail: 'priya@mail.example', ...stored };
  const sent: object[] = [];
  let gate = Promise.resolve();
  await devLogin(page, 'coordinator');
  const { officer } = await (await page.request.get('/api/officers/user-priya')).json();
  const { users } = await (await page.request.get('/api/admin/users')).json();
  const user = users.find((u: { id: string }) => u.id === 'user-priya');
  await page.route('**/api/officers', async (route) => {
    await gate;
    const response = await route.fetch();
    const json = await response.json();
    Object.assign(json.officers.find((o: { id: string }) => o.id === 'user-priya'), server);
    await route.fulfill({ response, json });
  });
  for (const url of ['**/api/officers/user-priya', '**/api/admin/users/user-priya'])
    await page.route(url, async (route) => {
      if (route.request().method() !== 'PATCH') return route.fallback();
      sent.push(route.request().postDataJSON());
      Object.assign(server, sent.at(-1));
      await route.fulfill({ json: url.includes('admin') ? { user } : { officer } });
    });
  await page.goto('/officers?person=user-priya');
  const panel = openDialog(page);
  await panel.getByRole('tab', { name: 'Manage', exact: true }).click();
  const field = (name: string) => panel.getByLabel(name, { exact: true });
  await expect(field('Title')).toHaveValue('VP Events');
  return {
    server, sent, panel, field,
    role: panel.locator('[data-officer-edit]'), signIn: panel.locator('[data-access-email]'),
    row: page.locator('[data-officer="user-priya"]'),
    /** Keeps the next list back until the returned function is called. */
    hold: () => {
      let release = () => {};
      gate = new Promise((done) => (release = done));
      return release;
    },
  };
}

test('Manage: what is typed after a save stays when the list comes again', async ({ page }) => {
  const { sent, server, panel, field, role, signIn, row, hold } = await managePriya(page);
  const saveRole = role.getByRole('button', { name: 'Save changes' });
  let release = hold();
  await field('Title').fill('VP Events (acting)');
  await saveRole.click();
  await expect(role.getByRole('status')).toHaveText('Saved ✓');
  await field('Title').fill('VP Events');
  release();
  await expect(row).toContainText('VP Events (acting)');
  await saveRole.click();
  await expect.poll(() => sent).toEqual([{ title: 'VP Events (acting)' }, { title: 'VP Events' }]);
  await expect(row).not.toContainText('(acting)');

  release = hold();
  await field('Personal email').fill('first@mail.example');
  await signIn.getByRole('button', { name: 'Save sign-in' }).click();
  await expect(signIn.getByRole('status')).toContainText('Saved ✓');
  await field('Personal email').fill('second@mail.example');
  server.title = 'Set meanwhile';
  release();
  await expect(field('Title')).toHaveValue('Set meanwhile');
  await signIn.getByRole('button', { name: 'Save sign-in' }).click();
  await expect.poll(() => sent.slice(2)).toEqual([{ personalEmail: 'first@mail.example' }, { personalEmail: 'second@mail.example' }]);

  // A save is not unsaved work.
  await expect(signIn.getByRole('status')).toContainText('Saved ✓');
  await panel.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(openDialog(page)).toHaveCount(0);
});

test('Manage: what is typed stays when the list fails to load again', async ({ page }) => {
  const { server, panel, field, role, signIn, row, hold } = await managePriya(page);
  let status = 503;
  const refuse = async (route: Route) => {
    await gate;
    await route.fulfill({ status, json: { error: { code: 'internal', message: 'Officers are out.' } } });
  };
  let answer = () => {};
  let gate = new Promise<void>((r) => { answer = r; });
  await page.route('**/api/officers', refuse);
  const failed = page.getByText('Officers are out.');
  await field('Title').fill('VP Events (acting)');
  await role.getByRole('button', { name: 'Save changes' }).click();
  await expect(role.getByRole('status')).toHaveText('Saved ✓');
  await field('Personal email').fill('typed@mail.example');
  answer();
  await expect(failed).toBeVisible();
  await expect(page.locator('[data-officers]')).toContainText('may be out of date');
  await expect(field('Personal email')).toHaveValue('typed@mail.example');
  // Nor does another save, or the read after it, take the panel away or call the old list new.
  gate = new Promise<void>((r) => { answer = r; });
  await signIn.getByRole('button', { name: 'Save sign-in' }).click();
  await expect(signIn.getByRole('status')).toContainText('Saved ✓');
  await field('Start term').fill('Winter 2026');
  answer();
  await expect(failed).toBeVisible();
  await expect(field('Start term')).toHaveValue('Winter 2026');

  await field('Start term').fill('Fall 2025');
  await panel.getByRole('button', { name: 'Close', exact: true }).click();
  await page.unroute('**/api/officers', refuse);
  server.title = 'As the server has it';
  const release = hold();
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(row).toBeVisible();
  release();
  await expect(row).toContainText('As the server has it');
  await expect(failed).toHaveCount(0);

  // Without access any more, nothing of the list stays.
  await row.getByRole('button', { name: 'Priya Shah' }).click();
  await panel.getByRole('tab', { name: 'Manage', exact: true }).click();
  status = 403;
  await page.route('**/api/officers', refuse);
  await field('Title').fill('Last');
  await role.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('Not allowed')).toBeVisible();
  await expect(row).toHaveCount(0);
});

test('Manage: another admin’s change fills only the fields not typed in', async ({ page }) => {
  const [events, build, design] = [{ id: 'team-events', name: 'Events' }, { id: 'team-build', name: 'Build' }, { id: 'team-design', name: 'Design' }];
  const { sent, server, panel, field, role, signIn, row } = await managePriya(page, { subteams: [events, build] });
  /** Another admin sets the title; saving the sign-in half reads the list again. */
  const meanwhile = async (title: string, email: string) => {
    server.title = title;
    await field('Personal email').fill(email);
    await signIn.getByRole('button', { name: 'Save sign-in' }).click();
    await expect(row).toContainText(title);
  };
  // Teams are saved as one list: it holds their change and the one made here.
  const team = (name: string) => role.getByRole('checkbox', { name, exact: true });
  await team('Events').uncheck();
  await team('Operations').check();
  server.subteams = [events, design];
  await meanwhile('Set with the teams', 'teams@mail.example');
  await expect(team('Design')).toBeChecked();
  await expect(team('Operations')).toBeChecked();
  await expect(team('Events')).not.toBeChecked();
  await expect(team('Build')).not.toBeChecked();
  await role.getByRole('button', { name: 'Save changes' }).click();
  await expect.poll(() => sent.at(-1)).toEqual({ subteamIds: ['team-design', 'team-operations'] });
  await expect(role.getByRole('status')).toHaveText('Saved ✓');

  await field('Start term').fill('Winter 2026');
  await meanwhile('Set by another admin', 'first@mail.example');
  await expect(field('Title')).toHaveValue('Set by another admin');
  await expect(field('Start term')).toHaveValue('Winter 2026');
  await role.getByRole('button', { name: 'Save changes' }).click();
  await expect.poll(() => sent.at(-1)).toEqual({ startTerm: 'Winter 2026' });
  await expect(role.getByRole('status')).toHaveText('Saved ✓');

  await field('Title').fill('Typed here');
  await meanwhile('Set again', 'second@mail.example');
  await role.getByRole('button', { name: 'Save changes' }).click();
  await expect.poll(() => sent.at(-1)).toEqual({ title: 'Typed here' });
  await expect(row).toContainText('Typed here');

  // Someone else opened: the fields are theirs.
  await field('Title').fill('Not saved');
  await panel.getByRole('button', { name: 'Close', exact: true }).click();
  await page.getByRole('button', { name: 'Discard changes' }).click();
  await page.locator('[data-officer="user-riley"]').getByRole('button', { name: 'Riley Park' }).click();
  await openDialog(page).getByRole('tab', { name: 'Manage', exact: true }).click();
  await expect(field('Title')).not.toHaveValue(/Not saved|Typed here/);
  await expect(field('Personal email')).not.toHaveValue('second@mail.example');
});

test('Manage: an address the server would refuse is not sent', async ({ page }) => {
  const { sent, field, signIn } = await managePriya(page);
  await field('School email').fill('priya@school..example');
  await signIn.getByRole('button', { name: 'Save sign-in' }).click();
  await expect(signIn.getByRole('alert')).toHaveText('That isn’t an email address.');
  expect(sent).toEqual([]);
});

test('Manage: a stored address that breaks the rule does not stop another change', async ({ page }) => {
  const { sent, field, signIn } = await managePriya(page, { schoolEmail: 'a&b@school.example' });
  await field('Personal email').fill('new@mail.example');
  await signIn.getByRole('button', { name: 'Save sign-in' }).click();
  await expect(signIn.getByRole('status')).toContainText('Saved ✓');
  expect(sent).toEqual([{ personalEmail: 'new@mail.example' }]);
});

test('Officers: a deep link opens the drawer and closing keeps you on the page', async ({ page }) => {
  await devLogin(page, 'officer');
  await page.goto('/officers?person=user-riley');
  const d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Riley Park' })).toBeVisible();
  // Officers see no Manage tab and no phone numbers.
  await expect(d.getByRole('tab', { name: 'Manage' })).toHaveCount(0);
  await expect(d).toContainText('Visible to people with the “Edit officers” permission');
  await d.getByRole('button', { name: 'Close' }).click();
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/officers$/);
});

test('Members: a row opens the drawer and old ?id= links land on ?person=', async ({ page }) => {
  const member = {
    person_id: 'person-7', first_name: 'Rowan', last_name: 'Ito', preferred_name: 'Ro', uw_email: 'rowan@uw.example', cs_email: null, personal_email: null,
    major: 'Design', grad_year: '2028', campus: 'Seattle', pronouns: 'they/them', demographics: null, join_date: '2026-09-30', agreed_to_membership_agreement: 1, has_been_cseed_officer: 0,
  };
  await directory(page, [member]);
  await devLogin(page, 'officer');
  await page.goto('/members');
  await settle(page);
  // A click on the row outside the name (here the avatar) opens it too.
  await page.locator('[data-person-row="person-7"] .avatar').click();
  await expect(page).toHaveURL(/\/members\?person=person-7$/);
  const d = openDialog(page);
  await expect(d.getByRole('heading', { level: 2, name: 'Rowan Ito' })).toBeVisible();
  await expect(d).toContainText('Goes by Ro');
  await expectFullScreenOnPhone(page);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(/\/members$/);

  await page.goto('/members?id=person-7');
  await expect(page).toHaveURL(/\/members\?person=person-7$/);
  await expect(openDialog(page).getByRole('heading', { level: 2, name: 'Rowan Ito' })).toBeVisible();
});

test('Members: an officer with no membership record opens in the drawer, not on another page', async ({ page }) => {
  const officer = { id: 'user-solo', name: 'Sol Okafor', title: 'VP Outreach', subteams: ['Outreach'], email: 'sol@uw.example', memberId: null };
  await directory(page, [], { officers: [officer], officerRows: [officer], total: 1 });
  let memberLookups = 0;
  await page.route('**/api/members/user-solo', (route) => {
    memberLookups++;
    return route.fulfill({ status: 404, json: { error: { code: 'not_found', message: 'Not found' } } });
  });
  await page.route('**/api/officers/user-solo/activity', (route) =>
    route.fulfill({ json: { stats: { eventsHosted: 3, openDesign: 1, openPurchases: 0 }, items: [] } }),
  );
  await devLogin(page, 'officer');
  await page.goto('/members');
  await settle(page);
  await page.getByLabel('Search members').fill('Sol');
  const row = page.locator('[data-officer-row="user-solo"]');
  // Both the name and the rest of the row open the drawer on Members.
  for (const [target, close] of [
    [row.getByRole('button', { name: 'Sol Okafor', exact: true }), 'escape'],
    [row.locator('.avatar'), 'back'],
  ] as const) {
    await target.click();
    await expect(page).toHaveURL(/\/members\?person=user-solo$/);
    const d = openDialog(page);
    await expect(d.getByRole('heading', { level: 2, name: 'Sol Okafor' })).toBeVisible();
    await expect(d.locator('[data-person-stats]').locator('div', { hasText: 'Events hosted' }).locator('dd')).toHaveText('3');
    await expect(d.getByRole('link', { name: 'Officer profile' })).toHaveAttribute('href', '/officers?person=user-solo');
    await expectFullScreenOnPhone(page);
    if (close === 'back') await page.goBack();
    else await page.keyboard.press('Escape');
    await expect(openDialog(page)).toHaveCount(0);
    // Still on Members with the search kept.
    await expect(page).toHaveURL(/\/members$/);
    await expect(page.getByLabel('Search members')).toHaveValue('Sol');
  }
  // A deep link resolves the officer too, without asking for a member record.
  await page.goto('/members?person=user-solo');
  await expect(openDialog(page).getByRole('heading', { level: 2, name: 'Sol Okafor' })).toBeVisible();
  expect(memberLookups).toBe(0);
});

test('External Contacts: open, stats, edit in a record pop-up, Back closes', async ({ page }) => {
  await devLogin(page, 'officer');
  const name = `Drawer ${Date.now().toString(36)}`;
  const made = await page.request.post('/api/contacts', { data: { name, org: 'Drawer Labs', types: ['mentor'], email: 'drawer@example.org' } });
  const id = (await made.json()).contact.id as string;
  try {
    await page.goto('/contacts');
    await settle(page);
    await page.locator(`[data-person-row="${id}"]`).getByRole('button', { name, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/contacts\\?person=${id}$`));
    const d = openDialog(page);
    await expect(d.getByRole('heading', { level: 2, name })).toBeFocused();
    await expect(d.locator('[data-person-stats]')).toContainText('Outreach logged');
    await expect(d.getByRole('link', { name: 'Email' })).toHaveAttribute('href', 'mailto:drawer@example.org');
    await expectFullScreenOnPhone(page);
    await d.getByRole('button', { name: 'Edit', exact: true }).click();
    await d.getByLabel('Role').fill('Mentor lead');
    await d.getByRole('button', { name: 'Save contact' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Contact saved.' })).toBeAttached();
    await escapeSaved(page, '#contact-edit');
    await expect(d).toContainText('Mentor lead · Drawer Labs');
    await page.goBack();
    await expect(openDialog(page)).toHaveCount(0);
    await expect(page).toHaveURL(/\/contacts$/);
  } finally {
    await page.request.delete(`/api/contacts/${id}`);
  }
});

test('Buildspace builder: every drawer tab is reachable, with a visible cue when the strip is clipped', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('/buildspace-launchpad?person=bs-person-01');
  await settle(page);
  const d = openDialog(page);
  const wrap = d.locator('.person-tabs');
  const strip = wrap.locator('.tabs');
  const tabs = strip.getByRole('tab');
  await expect(tabs).toHaveCount(6);
  const clipped = await strip.evaluate((el) => el.scrollWidth > el.clientWidth + 1);
  if (clipped) {
    // At the start the end is cut: it fades and shows an arrow; the start shows neither.
    await expect(wrap).toHaveAttribute('data-scroll-end', 'true');
    await expect(wrap).not.toHaveAttribute('data-scroll-start', /.*/);
    await expect(wrap.locator('.person-tabs-arrow.is-end')).toBeVisible();
    await expect(wrap.locator('.person-tabs-arrow.is-start')).toBeHidden();
    expect(await strip.evaluate((el) => getComputedStyle(el).maskImage || (getComputedStyle(el) as any).webkitMaskImage)).toContain('gradient');
    // The arrow pages the strip; then the start is cut instead.
    await wrap.locator('.person-tabs-arrow.is-end').click();
    await expect(wrap).toHaveAttribute('data-scroll-start', 'true');
    await expect(wrap.locator('.person-tabs-arrow.is-start')).toBeVisible();
    await wrap.locator('.person-tabs-arrow.is-start').click();
    await expect.poll(() => strip.evaluate((el) => el.scrollLeft)).toBe(0);
  }
  // Keyboard: End selects the last tab and scrolls it fully into the strip.
  await tabs.first().focus();
  await page.keyboard.press('End');
  const last = strip.getByRole('tab', { name: 'Add entry', exact: true });
  await expect(last).toHaveAttribute('aria-selected', 'true');
  const inView = () => last.evaluate((t) => {
    const s = t.closest('.tabs')!.getBoundingClientRect(), r = t.getBoundingClientRect();
    return r.left >= s.left - 1 && r.right <= s.right + 1;
  });
  await expect.poll(inView).toBe(true);
  // Every tab can be clicked (each scrolls into view first).
  for (const name of ['Overview', 'Timeline', 'Requests', 'Purchases', 'Absences', 'Add entry']) {
    await strip.getByRole('tab', { name, exact: true }).click();
    await expect(strip.getByRole('tab', { name, exact: true })).toHaveAttribute('aria-selected', 'true');
  }
  expect(await overflow(page)).toEqual([]);
  expect(errors).toEqual([]);
});

test('Members: an officer summary says when the activity cannot be loaded', async ({ page }) => {
  const officer = { id: 'user-solo', name: 'Sol Okafor', title: 'VP Outreach', subteams: ['Outreach'], email: 'sol@uw.example', memberId: null };
  await directory(page, [], { officers: [officer], officerRows: [officer], total: 1 });
  let fail = true;
  await page.route('**/api/officers/user-solo/activity', (route) =>
    route.fulfill(fail ? { status: 500, json: { error: { code: 'internal', message: 'The activity failed.' } } } : { json: { stats: { eventsHosted: 4, openDesign: 0, openPurchases: 0 }, items: [] } }));
  await devLogin(page, 'officer');
  await page.goto('/members?person=user-solo');
  const d = openDialog(page);
  await expect(d.locator('[data-person-stats]').locator('div', { hasText: 'Events hosted' }).locator('dd')).toHaveText('—');
  await d.getByRole('tab', { name: 'Activity' }).click();
  await expect(d.getByRole('alert')).toContainText('The activity failed.');
  fail = false;
  await d.getByRole('button', { name: 'Try again' }).click();
  await expect(d.getByRole('alert')).toHaveCount(0);
  await d.getByRole('tab', { name: 'Overview' }).click();
  await expect(d.locator('[data-person-stats]').locator('div', { hasText: 'Events hosted' }).locator('dd')).toHaveText('4');
});
