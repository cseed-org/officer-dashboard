import { expect, test, type Page, type Route } from '@playwright/test';

// Shared parts in a real browser, without a server: each test answers the calls it needs.
const mount = (page: Page, name: string, props: Record<string, unknown> = {}) =>
  page.evaluate(async ({ name, props }) => {
    const path = '/tests/parts.fixture.tsx';
    (await import(/* @vite-ignore */ path)).mount(name, props);
  }, { name, props });
const open = async (page: Page, name: string, props: Record<string, unknown> = {}) => {
  await page.goto('/__parts');
  await mount(page, name, props);
};
const me = { user: { id: 'u', name: 'Ada Example', role: 'coordinator', isOwner: true, active: true }, permissions: { edit_officers: true } };
const refuse = (r: Route) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server said no.' } } });

test.beforeEach(async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop' && !info.tags.includes('@size'), 'one viewport is enough');
  await page.route(/^https?:\/\/[^/]+\/api\//, (r) => (new URL(r.request().url()).pathname === '/api/me' ? r.fulfill({ json: me }) : refuse(r)));
  await page.route('**/__parts*', (r) => r.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><head><meta name="viewport" content="width=device-width"></head><body><div id="fixture"></div></body></html>' }));
});

test('a menu takes arrows, Home and End, and items that cannot be used say why', async ({ page }) => {
  await open(page, 'Menu');
  const item = (name: string) => page.getByRole('menuitem', { name });
  await page.getByRole('button', { name: 'More' }).click();
  await expect(item('First')).toBeFocused();
  for (const [key, name] of [['ArrowDown', 'Only designers can move it'], ['End', 'Last'], ['ArrowDown', 'First'], ['ArrowUp', 'Last'], ['Home', 'First']] as const) {
    await page.keyboard.press(key);
    await expect(item(name)).toBeFocused();
  }
  // The focused item has a ring, not only the hover background.
  expect(await item('First').evaluate((el) => getComputedStyle(el).outlineStyle)).toBe('solid');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('button', { name: 'More' })).toBeFocused();
  await mount(page, 'Menu', { allOff: true });
  await page.keyboard.press('Enter');
  await expect(item('Only designers can move it')).toBeFocused();
});

test('a picture that does not load gives way to initials, and a new address is tried', async ({ page }) => {
  await page.route('**/broken.png', (r) => r.fulfill({ status: 404 }));
  await page.route('**/fine.svg', (r) => r.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>' }));
  await open(page, 'Avatar', { name: 'Ada Example', src: 'https://cdn.discordapp.com/broken.png' });
  await expect(page.locator('.avatar')).toHaveText('AE');
  await mount(page, 'Avatar', { name: 'Ada Example', src: 'https://cdn.discordapp.com/fine.svg' });
  await expect(page.locator('.avatar img')).toHaveCount(1);
});

test('a line chart has its days in a table, and one point has one date under it', async ({ page }) => {
  const points = [{ date: '2026-10-01', value: 3 }, { date: '2026-10-02', value: 7 }];
  await open(page, 'LineChart', { points, label: 'Registrations', valueLabel: 'registered' });
  await page.locator('.chart-days summary').click();
  await expect(page.locator('.chart-days tbody tr')).toHaveText([/Oct 1, 2026\s*3/, /Oct 2, 2026\s*7/]);
  const dates = page.locator('svg text').filter({ hasText: 'Oct' });
  await expect(dates).toHaveCount(2);
  await mount(page, 'LineChart', { points: points.slice(0, 1), label: 'Registrations', valueLabel: 'registered' });
  await expect(dates).toHaveCount(1);
});

test('pointing at a day of a line chart moves nothing under it, and the note stays inside', async ({ page }) => {
  const points = Array.from({ length: 12 }, (_, i) => ({ date: `2026-10-${String(i + 1).padStart(2, '0')}`, value: i * 3 }));
  await open(page, 'LineChart', { points, label: 'Registrations', valueLabel: 'registered' });
  const chart = page.locator('.line-chart');
  const box = (await chart.boundingBox())!;
  const table = page.locator('.chart-days');
  const under = (await table.boundingBox())!.y;
  for (const share of [0.01, 0.5, 0.99]) {
    await page.mouse.move(box.x + box.width * share, box.y + 100);
    const note = (await page.locator('.chart-tooltip').boundingBox())!;
    expect(note.x).toBeGreaterThanOrEqual(box.x);
    expect(note.x + note.width).toBeLessThanOrEqual(box.x + box.width + 1);
    expect((await table.boundingBox())!.y).toBe(under);
  }
});

test('the import form stops asking for a field once it is changed', async ({ page }) => {
  await page.route('**/api/lookups', (r) => r.fulfill({ json: { events: [], users: [], subteams: [], funds: [], budgetLines: [], periods: [] } }));
  await open(page, 'Import', { eventId: '' });
  const form = page.locator('#host form');
  const wrong = form.locator('.field-error');
  await form.getByLabel('Event', { exact: true }).selectOption('__new');
  await form.getByRole('button', { name: 'Check file' }).click();
  await expect(wrong).toHaveCount(4);
  await form.getByLabel('Event name').fill('Demo Night');
  await expect(wrong).toHaveCount(3);
  await expect(wrong.filter({ hasText: 'Name the new event.' })).toHaveCount(0);
  await form.getByLabel('CSV file').setInputFiles({ name: 'people.csv', mimeType: 'text/csv', buffer: Buffer.from('name,email') });
  await expect(wrong).toHaveCount(2);
  // The new event's fields go with their errors.
  await form.getByLabel('Event', { exact: true }).selectOption('');
  await form.getByLabel('Event', { exact: true }).selectOption('__new');
  await expect(wrong).toHaveCount(0);
});

test('a figure that changes while it counts ends on the new value', async ({ page }) => {
  await open(page, 'Entering', { value: '1,200' });
  await mount(page, 'Entering', { value: '45' });
  await expect(page.locator('.is-entering')).toHaveText('45');
  await page.waitForTimeout(700); // longer than the count: a stopped one must not write again
  await expect(page.locator('.is-entering')).toHaveText('45');
});

test('loading older activity keeps the keyboard in the list', async ({ page }) => {
  await open(page, 'History', { pages: 3 });
  const more = page.getByRole('button', { name: 'Load older activity' });
  await more.focus();
  await page.keyboard.press('Enter');
  await expect(page.getByText('Page 2')).toBeVisible();
  await expect(more).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByText('Page 3')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Activity' })).toBeFocused();
});

test('each name match is answered once, and the focus goes on to the next', async ({ page }) => {
  const match = (n: number) => ({ id: `m${n}`, attendeeId: null, guestName: `Guest ${n}`, email: `g${n}@mail.example`, events: 1, member: { id: `a${n}`, name: `Member ${n}`, email: null, joinDate: '2025-10-01' } });
  const sent: string[] = [];
  let release = () => {};
  const held = new Promise<void>((r) => (release = r));
  await page.route('**/api/people/reviews/*', async (r) => {
    sent.push(new URL(r.request().url()).pathname.split('/').at(-1)!);
    if (sent.length === 1) await held;
    await r.fulfill({ json: { ok: true } });
  });
  await open(page, 'Matches', { matches: [match(1), match(2)] });
  const no = (n: number) => page.getByRole('button', { name: `Not them: Guest ${n}` });
  await no(1).evaluate((b: HTMLButtonElement) => { b.click(); b.click(); });
  await expect(no(1)).toBeDisabled();
  await expect(no(2)).toBeEnabled();
  release();
  await expect(no(1)).toHaveCount(0);
  await expect(page.locator('[data-match="m2"] button').first()).toBeFocused();
  await no(2).click();
  await expect(page.getByRole('heading', { name: 'Needs review' })).toBeFocused();
  expect(sent).toEqual(['m1', 'm2']);
});

test('declining a second match while the first is written leaves its buttons on', async ({ page }) => {
  const match = (n: number, events = 1) => ({ id: `m${n}`, attendeeId: null, guestName: `Guest ${n}`, email: `g${n}@mail.example`, events, member: { id: `a${n}`, name: `Member ${n}`, email: null, joinDate: '2025-10-01' } });
  const sent: string[] = [];
  let release = () => {};
  const held = new Promise<void>((r) => (release = r));
  await page.route('**/api/people/reviews/*', async (r) => {
    sent.push(new URL(r.request().url()).pathname.split('/').at(-1)!);
    if (sent.length === 1) await held;
    await r.fulfill({ json: { ok: true } });
  });
  await open(page, 'Matches', { matches: [match(1), match(2)] });
  const row = page.locator('[data-match="m2"]');
  const question = page.locator('dialog[data-ask][open]');
  await page.getByRole('button', { name: 'Not them: Guest 1' }).click();
  await row.getByRole('button', { name: /^It's them/ }).click();
  release();
  await expect(page.locator('[data-match="m1"]')).toContainText('Kept as an attendee');
  await question.locator('[data-confirm-no]').click();
  for (const button of await row.getByRole('button').all()) await expect(button).toBeEnabled();
  expect(sent).toEqual(['m1']);
  // The list is read again under the question, with more events to move: that yes was for something else.
  await row.getByRole('button', { name: /^It's them/ }).click();
  await mount(page, 'Matches', { matches: [match(1), match(2, 5)] });
  await question.locator('[data-confirm-go]').click();
  await expect(page.getByText('Guest 2: this changed while you were deciding.')).toBeVisible();
  expect(sent).toEqual(['m1']);
  await row.getByRole('button', { name: /^It's them/ }).click();
  await expect(question).toContainText('5 events will move');
  await question.locator('[data-confirm-go]').click();
  await expect(row).toContainText('Linked to Member 2');
  expect(sent).toEqual(['m1', 'm2']);
});

test('an import points at its first mistake, and cannot be closed while it runs', async ({ page }) => {
  let release = () => {};
  const held = new Promise<void>((r) => (release = r));
  let calls = 0;
  await page.route(/\/api\/.*import/, async (r) => { calls++; await held; await refuse(r); });
  await open(page, 'Import');
  const go = page.getByRole('button', { name: 'Import', exact: true });
  const file = page.getByLabel('CSV file');
  await go.click();
  await expect(file).toBeFocused();
  expect(calls).toBe(0);
  await file.setInputFiles({ name: 'people.csv', mimeType: 'text/csv', buffer: Buffer.from('name,email\nAda,ada@example.org\n') });
  await go.click();
  await expect.poll(() => calls).toBe(1);
  for (let n = 0; n < 3; n++) await page.keyboard.press('Escape');
  await expect(page.locator('#host')).toHaveAttribute('open', '');
  release();
  await expect(page.locator('#host')).toContainText('The server said no.');
  await page.keyboard.press('Escape');
  await expect(page.locator('#host')).not.toHaveAttribute('open', '');
});

test('a closing pop-up keeps its content until it has faded, and lets the page scroll', async ({ page }) => {
  await open(page, 'Panel');
  const box = page.locator('#host');
  await expect(page.locator('html')).toHaveCSS('overflow', 'hidden');
  // Looked at in the frame after closing: the copy is there, and nobody can reach it.
  const seen = await box.evaluate((d: HTMLDialogElement) => new Promise((done) => {
    d.close();
    requestAnimationFrame(() => requestAnimationFrame(() => {
      const copy = d.lastElementChild as HTMLElement;
      done({ text: copy.textContent!.includes('What was in it'), inert: copy.inert, ids: copy.querySelectorAll('[id]').length });
    }));
  }));
  expect(seen).toEqual({ text: true, inert: true, ids: 0 });
  await expect(box.locator('[inert]')).toHaveCount(0);
  await expect(page.locator('html')).not.toHaveCSS('overflow', 'hidden');
  await page.getByRole('button', { name: 'Open' }).click();
  await expect(box.getByText('What was in it')).toHaveCount(1);
});

test('the page scrolls under a calendar card, and not under a modal dialog or a phone sheet @size', async ({ page }, info) => {
  const wheel = async () => {
    await page.evaluate(() => scrollTo(0, 0));
    await page.mouse.move(20, 200);
    await page.mouse.wheel(0, 100);
    await page.waitForTimeout(300);
    return page.evaluate(() => scrollY);
  };
  await open(page, 'Long', { card: true });
  const card = page.locator('#card');
  const beside = async () => (await card.boundingBox())!.y - (await page.locator('#day').boundingBox())!.y;
  if (info.project.name === 'phone') {
    expect(await wheel()).toBe(0);
    await mount(page, 'Long');
    return expect(await wheel()).toBe(100);
  }
  await card.evaluate((c) => Promise.all(c.getAnimations().map((a) => a.finished)));
  const before = await beside();
  expect(await wheel()).toBe(100);
  expect(Math.abs((await beside()) - before)).toBeLessThanOrEqual(1);
  await page.keyboard.press('Control+k');
  await expect(page.locator('.palette[open]')).toBeVisible();
  expect(await wheel()).toBe(0);
  await page.keyboard.press('Escape');
  await expect(page.locator('.palette[open]')).toHaveCount(0);
  await expect(card).toBeVisible();
  expect(await wheel()).toBe(100);
  await mount(page, 'Long', { leave: true });
  expect(await wheel()).toBe(0);
  await mount(page, 'Long');
  expect(await wheel()).toBe(100);
});

test('a question stands when another row changes, and not when its own does', async ({ page }) => {
  const account = (n: number, status = 'invited') => ({ id: `a${n}`, email: `b${n}@mail.example`, name: `Builder ${n}`, personId: null, status, inviteExpired: false, inviteError: null, inviteSentAt: null, inviteExpiresAt: null, acceptedAt: null, lastLoginAt: null, onboardedAt: null, discordLinked: false });
  const b = (one: string, two: string) => ({ canManageLaunchpad: true, b: { accounts: [account(1, one), account(2, two)], cohorts: [], cohortId: null, people: [] } });
  let revoked = 0;
  await page.route('**/api/buildspace-launchpad/accounts/a1', (r) => { revoked++; return r.fulfill({ json: { ok: true } }); });
  await open(page, 'Invites', b('invited', 'invited'));
  const question = page.locator('dialog[data-ask][open]');
  const revoke = async () => {
    await page.getByRole('button', { name: 'Actions for b1@mail.example' }).click();
    await page.getByRole('menuitem', { name: 'Revoke invite' }).click();
    await expect(question).toContainText('Revoke the invite for Builder 1?');
  };
  await revoke();
  await mount(page, 'Invites', b('active', 'invited'));
  await expect(question).toContainText('This changed while you were deciding.');
  await expect(question.locator('[data-confirm-go]')).toHaveCount(0);
  await question.locator('[data-confirm-no]').click();
  expect(revoked).toBe(0);
  await mount(page, 'Invites', b('invited', 'invited'));
  await revoke();
  await mount(page, 'Invites', b('invited', 'active'));
  await expect(page.locator('[data-account="a2"]')).toHaveAttribute('data-status', 'active');
  await question.locator('[data-confirm-go]').click();
  await expect.poll(() => revoked).toBe(1);
});

test('search keeps the chosen result when more arrive above it', async ({ page }) => {
  await page.route('**/api/search?*', async (r) => {
    await new Promise((done) => setTimeout(done, 700));
    await r.fulfill({ json: { results: [{ kind: 'event', id: 'e1', title: 'Finance night', subtitle: 'Oct 1', href: '/events?id=e1' }] } });
  });
  await open(page, 'CommandPalette');
  await page.keyboard.press('Control+k');
  await page.locator('.palette-input').fill('finance');
  const chosen = page.locator('.palette [role="option"][aria-selected="true"]');
  await expect(chosen).toHaveCount(1);
  await page.keyboard.press('ArrowDown');
  const name = await chosen.innerText();
  await expect(page.getByRole('option', { name: /Finance night/ })).toBeVisible();
  await expect(chosen).toHaveText(name, { useInnerText: true });
});

test('a month names its days and says what was cancelled, in its agenda too @size', async ({ page }, info) => {
  const event = (id: string, name: string, more: object) => ({ id, name, status: 'published', startsAt: '2026-11-10T18:00:00-08:00', endsAt: '2026-11-10T20:00:00-08:00', hostTeams: [], teams: [], hosts: [], location: null, ...more });
  await open(page, 'Month', { month: '2026-11', events: [
    event('a', 'Called off', { status: 'cancelled' }),
  ] });
  if (info.project.name === 'phone') return expect(page.locator('.cal-agenda li')).toHaveText(/Nov 10.* · Cancelled\s*Called off/);
  await expect(page.getByRole('group', { name: 'Tuesday, November 10, 2026' })).toContainText('Cancelled · Called off');
});

test('on a phone, fields are 16px and menu items a finger tall @size', async ({ page }, info) => {
  const phone = info.project.name === 'phone';
  await open(page, 'Menu');
  await page.evaluate(() => document.getElementById('main')!.insertAdjacentHTML('beforeend', '<input class="input"><select class="select"></select><textarea class="textarea"></textarea>'));
  // Under 16px iOS zooms the page into the field.
  const sizes = await page.locator('.input, .select, .textarea').evaluateAll((all) => all.map((el) => parseFloat(getComputedStyle(el).fontSize)));
  if (phone) expect(sizes).toEqual([16, 16, 16]);
  else expect(Math.max(...sizes)).toBeLessThan(16);
  await page.getByRole('button', { name: 'More' }).click();
  const height = await page.getByRole('menuitem').first().evaluate((el: HTMLElement) => el.offsetHeight); // the menu grows in
  if (phone) expect(height).toBeGreaterThanOrEqual(44);
  else expect(height).toBeLessThan(44);
});

test('on a phone, every field of the toolbar is 16px too @size', async ({ page }, info) => {
  await open(page, 'Tools');
  const fields = page.locator('.tools :is(.input, .select)');
  await expect(fields).toHaveCount(4);
  for (const field of await fields.all()) await expect(field).toHaveCSS('font-size', info.project.name === 'phone' ? '16px' : '13px');
});

test('the cohort select is 16px on a phone too @size', async ({ page }, info) => {
  const cohort = { id: 'c', name: 'Autumn', status: 'active', startsOn: '2026-09-01', endsOn: null, counts: { projects: 1, builders: 1, invited: 0 } };
  await open(page, 'CohortBar', { cohorts: [cohort], cohortId: 'c', canManage: false });
  await expect(page.locator('[data-cohort-select]')).toHaveCSS('font-size', info.project.name === 'phone' ? '16px' : '13px');
});
