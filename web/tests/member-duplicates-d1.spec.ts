import { expect, test, type Page } from '@playwright/test';
import { devLogin, devLoginOwner, overflow } from './helpers';
import type { fakeD1 } from './fake-d1';
import { noDuplicates } from './person-fixture';

/**
 * Members → Needs review → Possible duplicates, against the real server. Only Cloudflare D1 is a
 * stand-in, with a made-up pair of each kind. Runs with compose.e2e-d1.yaml, and skips itself anywhere else.
 */
const port = Number(process.env.E2E_FAKE_D1);
test.skip(!port, 'needs the server from compose.e2e-d1.yaml');

let d1: Awaited<ReturnType<typeof fakeD1>>;
test.beforeEach(async () => {
  d1 = await (await import('./fake-d1')).fakeD1(port);
});
test.afterEach(() => d1?.close());

/** Reads D1. The stand-in has no analytics, so the answer is 502 although D1 was read. */
const sync = (page: Page) => page.evaluate(async () => void (await fetch('/api/cloudflare/sync', { method: 'POST' })));

/** A pair of each kind, the strongest first, and somebody who is nobody's double. Returns the IDs' stamp. */
function pairs(project: string) {
  const s = `${project}${Date.now().toString(36)}`;
  const add = (id: string, first_name: string, last_name: string, join_date: string, more: Record<string, string>) => d1.save(`${id}-${s}`, { first_name, last_name, join_date, ...more });
  add('rowan-1', 'Rowan', 'Sampleton', '2025-10-03', { uw_email: 'rowan-sample@uw.edu', cs_email: 'rowan@cs.example.com' });
  add('rowan-2', 'Rowan', 'Sampleton-Reyes', '2026-11-20', { uw_email: 'Rowan-Sample@u.washington.edu' });
  add('dev-1', 'Devraj', 'Placeholder', '2025-10-09', { uw_email: 'devraj-sample@uw.edu', personal_email: 'dev.placeholder@example.com' });
  add('dev-2', 'Dev', 'Placeholder', '2026-03-30', { personal_email: 'dev.placeholder@example.com' });
  add('imogen-1', 'Imogen', 'Testerly', '2024-10-01', { uw_email: 'imogen-sample@uw.edu' });
  add('imogen-2', 'Imogen', 'Testerly', '2026-11-14', { personal_email: 'i.testerly@example.com' });
  add('theo-1', 'Theodora', 'Fakeworth', '2026-01-08', { preferred_name: 'Theo', uw_email: 'theo-sample@uw.edu' });
  add('theo-2', 'Theo', 'Fakeworth', '2026-10-06', { personal_email: 'theo.f@example.com' });
  add('casey-1', 'Casey', 'Examplesen', '2026-01-09', { uw_email: 'casey-sample@uw.edu' });
  return s;
}

const review = (page: Page) => page.locator('[data-needs-review]');
const rows = (page: Page) => page.locator('[data-duplicates] .guest-review-row');
const toast = (page: Page) => page.locator('.toast');
const not = (page: Page, names: string) => page.getByRole('button', { name: `Not the same person: ${names}` });

test('any officer sees a pair of each kind, the strongest first, and can only open the profiles', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = pairs(info.project.name);
  await sync(page);
  await devLogin(page, 'officer');
  await page.goto('/members');
  await expect(review(page).getByRole('heading', { name: 'Needs review (4)' })).toBeVisible();
  await expect(rows(page).locator('.badge')).toHaveText(['Same UW email', 'Same personal email', 'Same name, different emails', 'Same name, by the name they go by']);
  await expect(rows(page).nth(0).getByRole('listitem')).toHaveText([
    'Member Rowan Sampleton · rowan-sample@uw.edu · joined Oct 3, 2025',
    'Member Rowan Sampleton-Reyes · Rowan-Sample@u.washington.edu · joined Nov 20, 2026',
  ]);
  await expect(rows(page).nth(1).getByRole('listitem').first()).toHaveText('Member Devraj Placeholder · dev.placeholder@example.com · joined Oct 9, 2025');
  await expect(rows(page).nth(3).getByRole('listitem').first()).toHaveText('Member Theodora Fakeworth, goes by Theo · theo-sample@uw.edu · joined Jan 8, 2026');
  await expect(rows(page).nth(0).getByRole('link')).toHaveCount(2);
  await expect(rows(page).nth(0).getByRole('link', { name: 'Rowan Sampleton-Reyes' })).toHaveAttribute('href', `/members/rowan-2-${s}`);
  await expect(review(page).getByRole('button')).toHaveCount(0);
  await expect(review(page)).toContainText('Answering that they are different people needs the Edit officers permission.');
  await expect(review(page)).not.toContainText(/merg|Casey/i);
  expect(await overflow(page)).toEqual([]);
  await page.screenshot({ path: info.outputPath('duplicates-officer.png'), animations: 'disabled' });
  await rows(page).nth(0).getByRole('link', { name: 'Rowan Sampleton-Reyes' }).click();
  await expect(page.getByRole('heading', { name: 'Rowan Sampleton-Reyes' }).first()).toBeVisible();
});

test('"Not the same person" is remembered, until there is a stronger reason', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = pairs(info.project.name);
  await sync(page);
  await page.goto('/members');
  await expect(rows(page)).toHaveCount(4);
  await expect(rows(page).getByRole('button', { name: /^Compare and merge: / })).toHaveCount(4);
  expect(await overflow(page)).toEqual([]);
  await page.screenshot({ path: info.outputPath('duplicates.png'), animations: 'disabled' });

  const imogen = 'Imogen Testerly and Imogen Testerly';
  // Two equal names are told apart for a screen reader.
  const told = 'Imogen Testerly, imogen-sample@uw.edu and Imogen Testerly, i.testerly@example.com';
  await expect(rows(page).nth(2).getByRole('link', { name: 'Imogen Testerly, i.testerly@example.com' })).toHaveAttribute('href', `/members/imogen-2-${s}`);
  await not(page, told).press('Enter');
  await expect(rows(page)).toHaveCount(3);
  await expect(toast(page)).toHaveText(`${imogen} stay two members. They are listed again only for a stronger reason. Undo`);
  expect(await overflow(page)).toEqual([]);
  await page.screenshot({ path: info.outputPath('duplicates-undo.png'), animations: 'disabled' });
  await expect(review(page).getByRole('heading', { name: 'Needs review (3)' })).toBeVisible();
  await expect(not(page, 'Theodora Fakeworth and Theo Fakeworth')).toBeFocused();
  await sync(page);
  await page.reload();
  await expect(rows(page)).toHaveCount(3);
  await expect(review(page)).not.toContainText('Imogen');

  // One of them changes to the other's address at Cloudflare.
  d1.save(`imogen-2-${s}`, { personal_email: 'imogen-sample@washington.edu' });
  await sync(page);
  await page.reload();
  await expect(rows(page)).toHaveCount(4);
  await expect(rows(page).filter({ hasText: imogen }).locator('.badge')).toHaveText('Same UW email');
});

test('a pair that changed since the officer saw it is not answered, but shown again', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = pairs(info.project.name);
  await sync(page);
  await page.goto('/members');
  await expect(rows(page)).toHaveCount(4);
  d1.save(`theo-2-${s}`, { personal_email: 'another.theo@example.com' });
  await sync(page);
  const names = 'Theodora Fakeworth and Theo Fakeworth';
  await not(page, names).click();
  await expect(toast(page)).toContainText('One of these records changed since you saw it.');
  await expect(rows(page).filter({ hasText: names })).toContainText('another.theo@example.com');
  await expect(not(page, names)).toBeFocused();
  await not(page, names).click();
  await expect(rows(page)).toHaveCount(3);
  await expect(toast(page)).not.toContainText('changed since');
});

test('Undo brings back that pair, and only that one', async ({ page }, info) => {
  await devLoginOwner(page);
  pairs(info.project.name);
  await sync(page);
  await page.goto('/members');
  const rowan = 'Rowan Sampleton and Rowan Sampleton-Reyes';
  await not(page, 'Devraj Placeholder and Dev Placeholder').click();
  await expect(rows(page)).toHaveCount(3);
  await not(page, rowan).click();
  await expect(rows(page)).toHaveCount(2);
  await toast(page).getByRole('button', { name: 'Undo' }).press('Enter');
  await expect(toast(page)).toHaveText(`Answer undone for ${rowan}.`);
  await expect(rows(page)).toHaveCount(3);
  await expect(review(page)).not.toContainText('Devraj');
  await expect(not(page, rowan)).toBeFocused();
});

test('an answer that another tab took back can be given again after the Undo here is refused', async ({ page, context }, info) => {
  await devLoginOwner(page);
  pairs(info.project.name);
  await sync(page);
  await page.goto('/members');
  const other = await context.newPage();
  await other.goto('/members');
  const rowan = 'Rowan Sampleton and Rowan Sampleton-Reyes';
  const answered = page.waitForResponse((r) => r.url().endsWith('/duplicates/dismiss'));
  // The list doesn't load again after the answer, so this page still goes by what it remembers.
  await page.route('**/api/people/duplicates?*', (route) => route.abort());
  await not(page, rowan).click();
  const answer = await (await answered).text();
  await expect(review(page)).toContainText('Two different people');
  const undone = await other.evaluate(async (body) => (await fetch('/api/people/duplicates/undo', { method: 'POST', headers: { 'content-type': 'application/json' }, body })).status, answer);
  expect(undone).toBe(200);
  await page.unroute('**/api/people/duplicates?*');
  await toast(page).getByRole('button', { name: 'Undo' }).click();
  await expect(toast(page)).toContainText("This answer can't be undone");
  await expect(rows(page)).toHaveCount(4);
  await expect(review(page)).not.toContainText('Two different people');
  await expect(not(page, rowan)).toBeFocused();
});

test('Undo of an answer about a member who was removed since promises no pair', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = pairs(info.project.name);
  await sync(page);
  await page.goto('/members');
  const rowan = 'Rowan Sampleton and Rowan Sampleton-Reyes';
  await not(page, rowan).click();
  await expect(rows(page)).toHaveCount(3);
  const removed = await page.evaluate(async (id) => (await fetch(`/api/members/${id}/remove`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: '{}' })).status, `rowan-2-${s}`);
  expect(removed).toBe(200);
  const again = page.waitForResponse((r) => r.url().includes('/api/people/duplicates?'));
  await toast(page).getByRole('button', { name: 'Undo' }).click();
  await again;
  await expect(toast(page)).toHaveText(`Answer undone for ${rowan}.`);
  await expect(rows(page)).toHaveCount(3);
  await expect(rows(page).locator('.dup-people').filter({ hasText: 'Rowan' })).toHaveCount(0);
});

test('Undo is one Tab away, is announced, and waits while the pointer or the focus is on it', async ({ page }, info) => {
  await page.clock.install();
  await devLoginOwner(page);
  pairs(info.project.name);
  await sync(page);
  await page.goto('/members');
  const live = page.locator('[data-review-live]');
  await expect(live).toHaveCount(2); // there before there is anything to say
  await expect(live.first()).toBeEmpty();
  const undo = toast(page).getByRole('button', { name: 'Undo' });
  await not(page, 'Devraj Placeholder and Dev Placeholder').press('Enter');
  await expect(rows(page)).toHaveCount(3);
  await page.clock.runFor(100); // the frames the focus waits for
  await expect(not(page, 'Imogen Testerly, imogen-sample@uw.edu and Imogen Testerly, i.testerly@example.com')).toBeFocused();
  await expect(live.first()).toContainText('Devraj Placeholder and Dev Placeholder stay two members.');
  await expect(toast(page)).toBeInViewport({ ratio: 1 });
  await page.keyboard.press('Tab');
  await expect(undo).toBeFocused();
  await toast(page).hover();
  await page.mouse.move(0, 0); // the focus still holds it
  await page.clock.runFor(30_000);
  await expect(undo).toBeFocused();
  await toast(page).hover();
  await page.keyboard.press('Shift+Tab'); // and now the pointer does
  await page.clock.runFor(30_000);
  await expect(undo).toBeVisible();
  await page.mouse.move(0, 0);
  await page.clock.runFor(21_000);
  await expect(toast(page)).toHaveCount(0);
  await expect(live.first()).toBeEmpty();
});

test('Undo stays the next Tab stop when another tab answered the neighbouring pair', async ({ page, context }, info) => {
  await devLoginOwner(page);
  pairs(info.project.name);
  await sync(page);
  await page.goto('/members');
  const other = await context.newPage();
  const [rowan, devraj] = ['Rowan Sampleton and Rowan Sampleton-Reyes', 'Devraj Placeholder and Dev Placeholder'];
  const imogen = 'Imogen Testerly, imogen-sample@uw.edu and Imogen Testerly, i.testerly@example.com';
  const theo = 'Theodora Fakeworth and Theo Fakeworth';
  // The other tab answers `neighbour` after the focus went there, and before the list here is read again.
  const answer = async (names: string, neighbour: string, next: string, left: number) => {
    await other.goto('/members');
    let refresh = () => {};
    const held = new Promise<void>((done) => (refresh = done));
    await page.route('**/api/people/duplicates?*', async (route) => {
      await held;
      await route.continue();
    });
    await not(page, names).press('Enter');
    await expect(not(page, neighbour)).toBeFocused();
    await not(other, neighbour).click();
    await expect(toast(other)).toContainText('stay two members');
    refresh();
    await expect(rows(page)).toHaveCount(left);
    await page.unroute('**/api/people/duplicates?*');
    await expect(not(page, next)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(toast(page).getByRole('button', { name: 'Undo' })).toBeFocused();
  };
  await answer(rowan, devraj, imogen, 2);
  await toast(page).getByRole('button', { name: 'Undo' }).press('Enter');
  await expect(rows(page)).toHaveCount(3);
  // The last two of the list: the focus and Undo go to its start.
  await answer(imogen, theo, rowan, 1);
});

test('two records that only their IDs tell apart are listed', async ({ page }, info) => {
  await devLoginOwner(page);
  const s = `${info.project.name}${Date.now().toString(36)}`;
  for (const id of [`twin-${s}`, `TWIN-${s}`]) d1.save(id, { first_name: 'Wren', last_name: 'Doubleton', join_date: '2026-01-02', personal_email: 'wren@example.com' });
  await sync(page);
  await page.goto('/members');
  await expect(rows(page)).toHaveCount(1);
  for (const id of [`twin-${s}`, `TWIN-${s}`]) await expect(rows(page).getByRole('link', { name: `Wren Doubleton, ID ${id}`, exact: true })).toHaveAttribute('href', `/members/${id}`);
  // The last answer: the message has the focus, so Undo is next.
  await rows(page).getByRole('button', { name: 'Not the same person' }).press('Enter');
  await expect(review(page)).toHaveCount(0);
  await expect(toast(page)).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(toast(page).getByRole('button', { name: 'Undo' })).toBeFocused();
});

test('Undo pressed before the focus has moved on still brings the focus back to that pair', async ({ page }, info) => {
  // Frames so slow that the list is read again, and Undo pressed, before the answer moves the focus.
  await page.addInitScript(() => {
    window.requestAnimationFrame = (draw) => window.setTimeout(() => draw(performance.now()), 400);
  });
  await devLoginOwner(page);
  pairs(info.project.name);
  await sync(page);
  await page.goto('/members');
  const rowan = 'Rowan Sampleton and Rowan Sampleton-Reyes';
  await page.route('**/api/people/duplicates/undo', async (route) => {
    await new Promise((done) => setTimeout(done, 1500));
    await route.continue();
  });
  await not(page, rowan).press('Enter');
  await toast(page).getByRole('button', { name: 'Undo' }).press('Enter');
  await expect(toast(page)).toHaveText(`Answer undone for ${rowan}.`);
  await expect(not(page, rowan)).toBeFocused();
});

test('two officers answer the last pair: the second one is told, and keeps their place', async ({ page, context }, info) => {
  await devLoginOwner(page);
  const s = `${info.project.name}${Date.now().toString(36)}`;
  // No names, as D1 can have them: the email stands in, and the join dates tell the two apart.
  for (const [id, join_date] of [['blank-1', '2025-10-03'], ['blank-2', '2026-11-20']] as const) d1.save(`${id}-${s}`, { first_name: '', last_name: '', join_date, personal_email: 'nameless@example.com' });
  await sync(page);
  await page.goto('/members');
  const other = await context.newPage();
  await other.goto('/members');
  const names = 'nameless@example.com, joined Oct 3, 2025 and nameless@example.com, joined Nov 20, 2026';
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).getByRole('link', { name: 'nameless@example.com, joined Nov 20, 2026' })).toHaveAttribute('href', `/members/blank-2-${s}`);
  await not(other, names).click();
  await expect(review(other)).toHaveCount(0);
  await not(page, names).press('Enter');
  await expect(review(page)).toHaveCount(0);
  await expect(toast(page)).toContainText('This pair is no longer on the list: somebody answered it');
  await expect(toast(page)).toBeFocused();
  await page.waitForTimeout(7000); // longer than other messages stay
  await toast(page).getByRole('button', { name: 'Dismiss' }).click();
  await expect(toast(page)).toHaveCount(0);
});

test('the duplicates and the other questions do not hide each other, and long lists have pages', async ({ page }) => {
  const match = { id: 'review-1', email: 'jlee.dev@mail.example', guestName: 'Jordan Lee', attendeeId: 'a-jordan', events: 2, member: { id: 'm-1', name: 'Jordan Lee', email: 'jordan@uw.example', joinDate: '2025-10-01' } };
  const pair = (n: number) => ({ reason: 'name', field: null, fingerprint: `f${n}`, people: ['a', 'b'].map((h) => ({ kind: 'member', id: `m-${n}${h}`, name: `Pair ${n}`, preferredName: null, email: null, joinDate: '2026-01-02', title: null, isOwner: false })) });
  let total = 11;
  let broken = '';
  const failure = { status: 500, json: { error: { code: 'internal', message: 'The server had a problem.' } } };
  await page.route('**/api/people/reviews', (route) => route.fulfill(broken === 'reviews' ? failure : { json: { matches: [match], holds: [] } }));
  await page.route('**/api/people/duplicates?*', (route) => {
    const offset = Number(new URL(route.request().url()).searchParams.get('offset'));
    const items = Array.from({ length: total }, (_, n) => pair(n + 1)).slice(offset, offset + 10);
    return route.fulfill(broken === 'duplicates' ? failure : { json: { ...noDuplicates, items, total, offset, crowded: [{ reason: 'name', value: 'Sam Lee', members: 12 }] } });
  });
  await page.route('**/api/people/duplicates/dismiss', (route) => {
    total--;
    return route.fulfill({ json: { answerId: 'answer-1' } });
  });
  await devLoginOwner(page);
  await page.goto('/members');
  await expect(review(page).getByRole('heading', { name: 'Needs review (12)' })).toBeVisible();
  await expect(rows(page)).toHaveCount(10);
  await expect(rows(page).first().locator('.badge')).toHaveText('Same name');
  await expect(review(page)).toContainText('12 member records have the name “Sam Lee”, too many to list as pairs.');
  const pages = page.getByRole('navigation', { name: 'Possible duplicates pages' });
  await expect(pages).toContainText('1–10 of 11');
  await pages.getByRole('button', { name: 'Next' }).click();
  await expect(rows(page)).toHaveCount(1);
  // The only pair of the last page: back to the page before.
  await not(page, 'Pair 11, ID m-11a and Pair 11, ID m-11b').click();
  await expect(rows(page)).toHaveCount(10);
  await expect(pages).toHaveCount(0);

  broken = 'duplicates';
  await page.reload();
  await expect(page.getByText("Couldn't load the possible duplicates")).toBeVisible();
  await expect(review(page).getByRole('heading', { name: 'Needs review (1)' })).toBeVisible();
  await expect(review(page)).toContainText('Is this Jordan Lee');
  broken = 'reviews';
  await page.reload();
  await expect(page.getByText("Couldn't load the questions about guests and events")).toBeVisible();
  await expect(review(page).getByRole('heading', { name: 'Needs review (10)' })).toBeVisible();
  await expect(rows(page)).toHaveCount(10);
});
