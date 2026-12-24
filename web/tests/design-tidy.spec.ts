import { expect, test, type Page } from '@playwright/test';
import { create, lane, remove, type Lane } from './design-helpers';
import { answer, devSignIn, isPhone, openDialog, openFilters, openFold, overflow, settle, watchErrors } from './helpers';

/**
 * The Tidy Design page (web/design/spec.md § Design board): search and filters, compact cards, the
 * request form in the record pop-up, and the panel's next step. Moving cards is covered in
 * design-actions.spec.ts, design-drag.spec.ts and design-done.spec.ts.
 */
const form = (page: Page) => openDialog(page).locator('[data-design-form]');
const leaving = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' });

async function open(page: Page, user: string, path = '/design') {
  await devSignIn(page, { user }, path);
  await settle(page);
}

test('search, type and designer narrow the requests, and Clear filters brings them back', async ({ page }) => {
  const errors = watchErrors(page);
  await open(page, 'user-riley');
  const stamp = `Tidy ${Date.now()}`;
  const ids = [await create(page, `${stamp} poster`), await create(page, `${stamp} reel`, { type: 'video', program: 'Mentorship' })];
  try {
    await page.goto('/design?view=list');
    await settle(page);
    const rows = page.getByRole('table', { name: 'Design requests' }).locator('tbody tr');
    const all = await rows.count();
    await page.getByRole('searchbox', { name: 'Search requests' }).fill(stamp);
    await expect(rows).toHaveCount(2);
    await openFilters(page);
    await page.getByLabel('Type', { exact: true }).selectOption('video');
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toContainText('reel');
    await page.getByLabel('Designer', { exact: true }).selectOption({ label: 'Riley Park' });
    await expect(page.getByText('No requests match.')).toBeVisible();
    await page.getByRole('button', { name: 'Clear filters' }).first().click();
    await expect(rows).toHaveCount(all);
    await expect(page.getByRole('searchbox', { name: 'Search requests' })).toHaveValue('');
    await page.getByLabel('Designer', { exact: true }).selectOption({ label: 'Nobody yet' });
    await expect(rows.filter({ hasText: 'Riley Park' })).toHaveCount(0);
    await expect(rows.filter({ hasText: stamp })).toHaveCount(2);
    expect(await overflow(page)).toEqual([]);
    expect(errors).toEqual([]);
  } finally {
    for (const id of ids) await remove(page, id).catch(() => {});
  }
});

test('"Waiting on me" opens the requests it counts', async ({ page }) => {
  await open(page, 'user-priya');
  const id = await create(page, `Tidy mine ${Date.now()}`); // mine, but waiting on a designer
  try {
    await page.goto('/design?view=list');
    await settle(page);
    const tile = page.locator('[data-stat="waiting-on-me"]');
    const items = (await (await page.request.get('/api/design-requests')).json()).items as { stage: string; assignee: { id: string } | null; requester: { id: string } }[];
    const mine = items.filter((i) => (i.assignee?.id === 'user-priya' && i.stage !== 'delivered') || (i.requester.id === 'user-priya' && i.stage === 'in-review'));
    await expect(tile.locator('.stat-tile-value')).toHaveText(String(mine.length));
    await tile.click();
    await expect(tile).toHaveAttribute('aria-current', 'true');
    await expect(page.locator(`.kanban-card[data-request="${id}"]`)).toHaveCount(0);
    await expect(page.locator('[data-request]')).toHaveCount(mine.length);
  } finally {
    await remove(page, id);
  }
});

test('phones fold the filters and what is due, so a card shows without scrolling', async ({ page }) => {
  test.skip(!isPhone(page), 'Wider screens show them all.');
  await open(page, 'user-riley');
  const card = page.locator('[data-board] .kanban-card:visible').first();
  expect((await card.boundingBox())!.y).toBeLessThan(page.viewportSize()!.height * 0.65);

  const filters = page.getByRole('button', { name: /^Filters/ });
  await expect(page.getByLabel('Type', { exact: true })).toBeHidden();
  await filters.click();
  await page.getByLabel('Type', { exact: true }).selectOption('poster');
  await page.locator('[data-filter="due"]').click();
  await expect(filters).toHaveAccessibleName('Filters 2 on');
  // Escape folds them, and the button still says what is on.
  await page.keyboard.press('Escape');
  await expect(page.getByLabel('Type', { exact: true })).toBeHidden();
  await expect(filters).toBeFocused();
  await expect(filters).toHaveAccessibleName('Filters 2 on');
  await filters.click();
  await page.locator('#design-filters').getByRole('button', { name: 'Clear filters' }).click();
  await expect(filters).toHaveAccessibleName('Filters');
  await expect(page.locator('#design-filters').getByRole('button', { name: 'Clear filters' })).toHaveCount(0);
  await page.keyboard.press('Escape');

  // Needs attention is one line; opened, every request is as wide as the page and none is cut off.
  const week = page.locator('[data-this-week]');
  const due = week.getByRole('link');
  await expect(due.first()).toBeHidden();
  const toggle = week.getByRole('button', { name: /^Needs attention/ });
  await toggle.click();
  await expect(toggle).toHaveAccessibleName(`Needs attention ${await due.count()}`);
  const width = page.viewportSize()!.width;
  for (const link of await due.all()) {
    const box = (await link.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(width);
  }
  expect(await overflow(page)).toEqual([]);
});

test('four overdue requests keep their titles beside either sidebar', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'sets its own width');
  await page.route('**/api/design-requests', async (route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    const body = await (await route.fetch()).json();
    const one = { ...body.items[0], stage: 'new', dueDate: '2026-01-14' };
    await route.fulfill({ json: { ...body, items: ['Hack Night poster', 'Mentor coffee social', 'Fall Kickoff recap', 'Winter showcase reel'].map((title, i) => ({ ...one, id: `overdue-${i}`, title })) } });
  });
  await open(page, 'user-riley');
  await page.setViewportSize({ width: 768, height: 1000 });
  const chips = page.locator('[data-this-week]').getByRole('link');
  await expect(chips).toHaveCount(4);
  for (const sidebar of [64, 232]) {
    await page.evaluate((w) => { document.documentElement.dataset.sidebar = w === 64 ? 'rail' : 'wide'; document.documentElement.style.setProperty('--sidebar', `${w}px`); }, sidebar);
    for (const chip of await chips.all()) {
      const box = (await chip.boundingBox())!;
      const due = (await chip.locator('.design-due').boundingBox())!;
      const [room, own] = await chip.locator('.thisweek-title').evaluate((e) => [e.clientWidth, e.scrollWidth]);
      expect(room, `a title beside a ${sidebar}px sidebar`).toBeGreaterThanOrEqual(Math.min(own!, 80));
      expect(due.x + due.width).toBeLessThanOrEqual(box.x + box.width);
    }
    expect(await overflow(page)).toEqual([]);
  }
});

test('a card says its type, what it is for, who asked, the date, the stage and the designer, and opens on a click', async ({ page }) => {
  await open(page, 'user-riley');
  const title = `Tidy card ${Date.now()}`;
  const id = await create(page, title, { program: 'Mentorship', dueDate: '2027-06-01', urgency: 'high' });
  try {
    await page.request.post(`/api/design-requests/${id}/comments`, { data: { body: 'A first comment.' } });
    await page.goto('/design');
    await settle(page);
    const card = page.locator(`[data-request="${id}"]`);
    for (const said of ['Poster', title, 'Mentorship', 'from Riley', 'Jun 1', 'High', 'New', 'No designer yet', '1 comment']) await expect(card).toContainText(said);
    if (!isPhone(page)) expect((await card.boundingBox())!.height).toBeLessThanOrEqual(100);
    // Anywhere on the card opens it, and closing it keeps the view it was opened from.
    await card.locator('.kanban-card-foot').click({ position: { x: 4, y: 4 } });
    await expect(openDialog(page).locator(`[data-design-detail="${id}"]`)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(openDialog(page)).toHaveCount(0);
    await expect(card).toBeVisible();
  } finally {
    await remove(page, id).catch(() => {});
  }
});

test('on a phone the lane switch stays under the top bar while the board scrolls', async ({ page }) => {
  test.skip(!isPhone(page), 'Only phones show one lane at a time.');
  await open(page, 'user-riley');
  const stamp = Date.now();
  const ids: string[] = [];
  for (let i = 0; i < 6; i++) ids.push(await create(page, `Scroll ${i} ${stamp}`));
  try {
    await page.goto('/design');
    await settle(page);
    await page.locator(`[data-request="${ids[5]}"]`).scrollIntoViewIfNeeded();
    await page.locator('.lane[data-lane="todo"] .kanban-card').last().evaluate((c) => c.scrollIntoView({ block: 'center' }));
    for (const l of ['todo', 'doing', 'review', 'done'] as Lane[]) {
      const reachable = await page.locator(`.board-tab[data-lane="${l}"]`).evaluate((t) => {
        const r = t.getBoundingClientRect();
        return t.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
      });
      expect(reachable, `the ${l} tab is not covered`).toBe(true);
    }
    // One stop for the Tab key; the arrows choose the lane.
    const tab = (l: Lane) => page.locator(`.board-tab[data-lane="${l}"]`);
    await tab('todo').focus();
    for (const [key, l] of [['ArrowRight', 'doing'], ['End', 'done'], ['ArrowRight', 'todo'], ['ArrowLeft', 'done'], ['Home', 'todo']] as [string, Lane][]) {
      await page.keyboard.press(key);
      await expect(tab(l)).toBeFocused();
      await expect(tab(l)).toHaveAttribute('aria-selected', 'true');
      await expect(page.locator('.board-tab[tabindex="0"]')).toHaveCount(1);
      await expect(page.getByRole('tabpanel')).toHaveAttribute('data-lane', l);
    }
  } finally {
    for (const id of ids) await remove(page, id).catch(() => {});
  }
});

test('My work keeps its four groups, and each folds away', async ({ page }) => {
  await open(page, 'user-riley', '/design?view=mine');
  for (const name of ['Assigned to you', 'Waiting on your approval', 'Your open requests', 'Up for grabs']) await expect(page.getByRole('button', { name: new RegExp(`^${name}`) })).toHaveAttribute('aria-expanded', 'true');
  const grabs = page.locator('[data-mywork-section="unassigned"]');
  await expect(grabs.getByRole('link', { name: 'Hack Night poster' })).toBeVisible();
  await grabs.getByRole('button', { name: /^Up for grabs/ }).click();
  await expect(grabs.getByRole('link', { name: 'Hack Night poster' })).toHaveCount(0);
});

test('a new request opens in the pop-up, names what is missing, and never loses typed text unasked', async ({ page }) => {
  const errors = watchErrors(page);
  await open(page, 'user-priya', '/design?view=list');
  await page.locator('[data-new-design]').click();
  await expect(page).toHaveURL(/new=1/);
  await expect(form(page)).toBeVisible();

  // Nothing typed: Escape just closes it, back where it was opened.
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/design\?view=list$/);

  await page.locator('[data-new-design]').click();
  await form(page).getByRole('button', { name: 'Send request' }).click();
  await expect(form(page).getByText('Give the request a short title.')).toBeVisible();
  await expect(form(page).getByLabel('Title')).toBeFocused();

  const title = `Tidy form ${Date.now()}`;
  await form(page).getByLabel('Title').fill(title);
  await page.keyboard.press('Escape');
  await expect(leaving(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(leaving(page)).toHaveCount(0);
  await expect(form(page).getByLabel('Title')).toHaveValue(title);
  await page.goBack();
  await expect(leaving(page)).toBeVisible();
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await expect(page).toHaveURL(/new=1/);

  // Leaving drops the text: the next new request starts empty.
  await form(page).getByRole('button', { name: 'Cancel' }).click();
  await leaving(page).getByRole('button', { name: 'Discard changes' }).click();
  await expect(openDialog(page)).toHaveCount(0);
  await page.locator('[data-new-design]').click();
  await expect(form(page).getByLabel('Title')).toHaveValue('');

  await form(page).getByLabel('Title').fill(title);
  await form(page).getByRole('radio', { name: 'Social' }).check({ force: true });
  await form(page).getByLabel('Event or program').selectOption({ label: 'A program (not an event)…' });
  await form(page).getByLabel('Program name').fill('Mentorship');
  await form(page).getByLabel('High urgency: the date cannot move').check();
  await form(page).getByLabel('Brief', { exact: true }).fill('One clear line of text.');
  await openFold(form(page), /^References and files/);
  await form(page).getByLabel('References', { exact: true }).fill('Last year’s card.');
  await form(page).getByRole('button', { name: 'Send request' }).click();
  const detail = openDialog(page).locator('[data-design-detail]');
  await expect(detail).toBeVisible();
  const id = (await detail.getAttribute('data-design-detail'))!;
  try {
    await expect(openDialog(page)).toContainText('Social for Mentorship');
    for (const said of ['High', 'One clear line of text.', 'Last year’s card.']) await expect(detail).toContainText(said);
    expect(errors).toEqual([]);
  } finally {
    await remove(page, id).catch(() => {});
  }
});

test('while a new request is being sent, the form stays open and takes no typing', async ({ page }) => {
  await open(page, 'user-priya', '/design?new=1');
  const title = `Tidy sending ${Date.now()}`;
  await form(page).getByLabel('Title').fill(title);
  await form(page).getByLabel('Brief', { exact: true }).fill('A brief.');
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route('**/api/design-requests', async (route) => {
    if (route.request().method() === 'POST') await held;
    await route.continue();
  });
  await form(page).getByRole('button', { name: 'Send request' }).click();
  await expect(form(page).getByRole('button', { name: 'Sending…' })).toBeDisabled();
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  await expect(form(page)).toBeVisible();
  await expect(leaving(page)).toHaveCount(0);
  release();
  const detail = openDialog(page).locator('[data-design-detail]');
  await expect(detail).toBeVisible();
  await remove(page, (await detail.getAttribute('data-design-detail'))!).catch(() => {});
});

test('editing a request has its own address, so Back asks before dropping a change', async ({ page }) => {
  await open(page, 'user-priya');
  const title = `Tidy edit ${Date.now()}`;
  const id = await create(page, title);
  try {
    await page.goto(`/design?id=${id}`);
    await settle(page);
    await openDialog(page).getByRole('button', { name: 'Edit request' }).click();
    await expect(page).toHaveURL(new RegExp(`edit=${id}`));
    await form(page).getByLabel('Sizes').fill('A3 print PDF');
    await page.goBack();
    await expect(leaving(page)).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await form(page).getByRole('button', { name: 'Save changes' }).click();
    const detail = openDialog(page).locator(`[data-design-detail="${id}"]`);
    await expect(detail).toContainText('A3 print PDF');
    await expect(detail).toContainText('Changes saved.');
    // The same form opens from its address.
    await page.goto(`/design?edit=${id}`);
    await settle(page);
    await expect(form(page).getByLabel('Sizes')).toHaveValue('A3 print PDF');
    await page.keyboard.press('Escape');
    await expect(form(page)).toHaveCount(0);
  } finally {
    await remove(page, id).catch(() => {});
  }
});

test('the panel puts the next step first and takes a new due date with the designer', async ({ page }) => {
  await open(page, 'user-riley');
  const title = `Tidy panel ${Date.now()}`;
  const id = await create(page, title);
  try {
    await page.goto(`/design?id=${id}`);
    await settle(page);
    const detail = openDialog(page).locator('[data-design-detail]');
    await expect(detail.getByRole('button').first()).toHaveText('Accept request');
    await detail.getByRole('button', { name: 'Accept request' }).click();
    await expect(detail).toHaveAttribute('data-stage', 'accepted');
    await expect(detail.getByRole('button').first()).toHaveText('Start designing');
    const actions = detail.locator('[data-designer-actions]');
    // Nothing changed, nothing to update.
    await expect(actions.getByRole('button', { name: 'Update request' })).toHaveCount(0);
    await actions.getByLabel('Due', { exact: true }).fill('2027-06-02');
    await actions.getByRole('button', { name: 'Update request' }).click();
    await expect(detail.locator('.design-facts')).toContainText('Jun 2, 2027');
    const saved = (await (await page.request.get(`/api/design-requests/${id}`)).json()).request;
    expect([saved.dueDate, saved.stage]).toEqual(['2027-06-02', 'accepted']);
    expect(await lane(page, 'todo').count()).toBe(1);
  } finally {
    await page.request.post(`/api/design-requests/${id}/move`, { data: { stage: 'new' } });
    await remove(page, id).catch(() => {});
  }
});

test('an edit saves only what it changed', async ({ page }) => {
  await open(page, 'user-priya');
  const title = `Tidy partial ${Date.now()}`;
  const id = await create(page, title, { eventId: 'event-hack-night', program: 'Mentorship', dueDate: '2027-06-01' });
  const saved = async () => {
    const r = (await (await page.request.get(`/api/design-requests/${id}`)).json()).request;
    return [r.title, r.dueDate, r.event?.id ?? null, r.program];
  };
  try {
    await page.goto(`/design?edit=${id}`);
    await settle(page);
    await expect(form(page).getByLabel('Needed by')).toHaveValue('2027-06-01');
    // Somebody else moves the date while the form is open.
    expect((await page.request.patch(`/api/design-requests/${id}`, { data: { dueDate: '2027-06-09' } })).ok()).toBe(true);
    await form(page).getByLabel('Title').fill(`${title} v2`);
    await form(page).getByRole('button', { name: 'Save changes' }).click();
    await expect(openDialog(page).locator(`[data-design-detail="${id}"]`)).toContainText('Changes saved.');
    expect(await saved()).toEqual([`${title} v2`, '2027-06-09', 'event-hack-night', 'Mentorship']);
    // A changed link replaces both.
    await page.goto(`/design?edit=${id}`);
    await settle(page);
    await form(page).getByLabel('Event or program').selectOption('');
    await form(page).getByRole('button', { name: 'Save changes' }).click();
    await expect(openDialog(page).locator(`[data-design-detail="${id}"]`)).toContainText('Changes saved.');
    expect(await saved()).toEqual([`${title} v2`, '2027-06-09', null, null]);
  } finally {
    await remove(page, id);
  }
});

test('"Keep yours" keeps the text the form opened with over a colleague\'s', async ({ page, browser }) => {
  await open(page, 'user-priya');
  const id = await create(page, `Tidy keep ${Date.now()}`);
  const other = await browser.newPage({ baseURL: test.info().project.use.baseURL! });
  try {
    await page.goto(`/design?edit=${id}`);
    const brief = form(page).getByLabel('Brief', { exact: true });
    await brief.fill('Mine.');
    await devSignIn(other, { as: 'owner' }, `/design?edit=${id}`);
    await form(other).getByLabel('Brief', { exact: true }).fill('Theirs.');
    await form(other).getByRole('button', { name: 'Save changes' }).click();
    await expect(form(page)).toContainText('saved a newer version while you were editing');
    await brief.fill('A clear brief for the design team.');
    await form(page).getByRole('button', { name: 'Save changes' }).click();
    await page.getByRole('button', { name: 'Keep yours' }).click();
    await expect(openDialog(page).locator(`[data-design-detail="${id}"]`)).toContainText('Changes saved.');
    expect((await (await page.request.get(`/api/design-requests/${id}`)).json()).request.brief).toBe('A clear brief for the design team.');
  } finally {
    await other.close();
    await remove(page, id);
  }
});

test('delivered work loaded with "Load more" stays after a change', async ({ page }) => {
  await open(page, 'user-riley');
  const title = `Tidy history ${Date.now()}`;
  const id = await create(page, title);
  const real = await (await page.request.get('/api/design-requests')).json();
  const done = (n: number) => ({ ...real.items[0], id: `done-${n}`, title: `Delivered ${n}`, stage: 'delivered', updatedAt: `2026-01-${30 - n}T00:00:00Z` });
  let reloads = 0;
  // The server answers with the first delivered page; the rest comes with the cursor.
  await page.route(/\/api\/design-requests(\?.*)?$/, async (route) => {
    if (new URL(route.request().url()).searchParams.get('deliveredCursor')) return route.fulfill({ json: { ...real, items: [done(7), done(8)], deliveredNextCursor: null } });
    reloads++;
    const { items, ...rest } = await (await route.fetch()).json();
    const open = items.filter((i: { stage: string }) => i.stage !== 'delivered');
    await route.fulfill({ json: { ...rest, items: [...open, ...[1, 2, 3, 4, 5, 6].map(done)], deliveredNextCursor: 'next', deliveredTotal: 8 } });
  });
  try {
    await page.goto('/design?view=list');
    await settle(page);
    const rows = page.getByRole('table', { name: 'Design requests' }).locator('tbody tr');
    await page.getByRole('button', { name: 'Load more delivered work' }).click();
    await expect(rows.filter({ hasText: 'Delivered 8' })).toHaveCount(1);
    const all = await rows.count();
    const before = reloads;
    const row = rows.filter({ hasText: title });
    // From its panel: phones have no actions menu in the list.
    await row.getByRole('link').click();
    await openDialog(page).getByRole('button', { name: 'Accept request' }).click();
    await expect.poll(() => reloads).toBeGreaterThan(before);
    await page.keyboard.press('Escape');
    await expect(openDialog(page)).toHaveCount(0);
    await expect(row).toContainText('Riley'); // the reload's answer is in
    await expect(rows).toHaveCount(all);
    await expect(page.getByRole('button', { name: 'Load more delivered work' })).toHaveCount(0);
  } finally {
    await page.request.post(`/api/design-requests/${id}/move`, { data: { stage: 'new' } });
    await remove(page, id);
  }
});

/** Hold every request of `method` to `url` until the returned function is called. */
async function hold(page: Page, url: string, method: string) {
  let release!: () => void;
  const held = new Promise<void>((r) => (release = r));
  await page.route(url, async (route) => {
    if (route.request().method() === method) await held;
    await route.continue();
  });
  return release;
}
const refuse = (page: Page, url: string, method: string) =>
  page.route(url, (route) => (route.request().method() === method ? route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server said no' } } }) : route.fallback()));
const keptDraft = (page: Page) => page.evaluate(() => sessionStorage.getItem('cseed-design-draft:user-priya') ?? '');
const PNG = { mimeType: 'image/png', buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=', 'base64') };

test('while an edit is being saved, the form stays open and takes no typing', async ({ page }) => {
  await open(page, 'user-priya');
  const id = await create(page, `Tidy edit saving ${Date.now()}`);
  try {
    await page.goto(`/design?edit=${id}`);
    await settle(page);
    await form(page).getByLabel('Sizes').fill('A3 print PDF');
    const release = await hold(page, `**/api/design-requests/${id}`, 'PATCH');
    await form(page).getByRole('button', { name: 'Save changes' }).click();
    await expect(form(page).getByRole('button', { name: 'Saving…' })).toBeDisabled();
    await expect(form(page).getByRole('button', { name: 'Cancel' })).toBeDisabled();
    await expect(form(page).locator('.drawer-body')).toHaveJSProperty('inert', true);
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await expect(form(page)).toBeVisible();
    await expect(leaving(page)).toHaveCount(0);
    release();
    await expect(openDialog(page).locator('[data-design-detail]')).toContainText('A3 print PDF');
  } finally {
    await remove(page, id).catch(() => {});
  }
});

test('an unsent request is kept until it is dropped or sent, whatever else is opened', async ({ page }) => {
  page.on('dialog', (d) => void d.accept()); // the browser's own question on leaving the page
  await open(page, 'user-priya', '/design?new=1');
  const title = `Tidy kept ${Date.now()}`;
  await form(page).getByLabel('Title').fill(title);
  await expect.poll(() => keptDraft(page)).toContain(title);

  // A request started from an event has its own text; closing it leaves the other one alone.
  const events = (await (await page.request.get('/api/lookups')).json()).events as { id: string }[];
  await page.goto(`/design?new=1&eventId=${events[0]!.id}`);
  await settle(page);
  await expect(form(page).getByLabel('Event or program')).toHaveValue(events[0]!.id);
  await page.keyboard.press('Escape');
  await expect(openDialog(page)).toHaveCount(0);
  await page.locator('[data-new-design]').click();
  await expect(form(page).getByLabel('Title')).toHaveValue(title);

  // Following a link and choosing Discard drops it, as Cancel does.
  await page.keyboard.press('Control+k');
  await page.getByRole('combobox', { name: /search/i }).fill('Design');
  await page.locator('.palette [data-href="/design"]').click();
  await leaving(page).getByRole('button', { name: 'Discard changes' }).click();
  await expect(openDialog(page)).toHaveCount(0);
  await expect.poll(() => keptDraft(page)).toBe(''); // the dialog's close event comes just after it is gone
  await page.locator('[data-new-design]').click();
  await expect(form(page).getByLabel('Title')).toHaveValue('');
});

test('an unsent request is still there after the page replaces the form with an error', async ({ page }) => {
  await open(page, 'user-priya', '/design?new=1');
  const title = `Tidy replaced ${Date.now()}`;
  await form(page).getByLabel('Title').fill(title);
  await expect.poll(() => keptDraft(page)).toContain(title);
  // What the page does when a late answer doesn't fit the contract (Gate.tsx).
  await page.evaluate(() => window.dispatchEvent(new CustomEvent('cseed-contract-error', { detail: new Error('Made up for this test') })));
  await expect(form(page)).toHaveCount(0);
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => setTimeout(r, 50))));
  expect(await keptDraft(page)).toContain(title);
  await page.goto('/design?new=1');
  await expect(form(page).getByLabel('Title')).toHaveValue(title);
});

test('a reload while files upload does not bring a sent request back', async ({ page }) => {
  await open(page, 'user-priya', '/design?new=1');
  const title = `Tidy uploading ${Date.now()}`;
  await form(page).getByLabel('Title').fill(title);
  await form(page).getByLabel('Brief', { exact: true }).fill('A brief.');
  await openFold(form(page), /^References and files/);
  await form(page).locator('#dr-files').setInputFiles({ name: 'logo.png', ...PNG });
  await expect.poll(() => keptDraft(page)).toContain(title);
  const release = await hold(page, '**/api/design-requests/*/files', 'POST');
  await form(page).getByRole('button', { name: 'Send request' }).click();
  await expect(form(page).getByRole('button', { name: 'Uploading 1 of 1…' })).toBeVisible();
  expect(await keptDraft(page)).toBe('');
  release();
  const detail = openDialog(page).locator('[data-design-detail]');
  await expect(detail).toContainText('logo.png');
  await remove(page, (await detail.getAttribute('data-design-detail'))!).catch(() => {});
});

test('a date chosen in the panel is not dropped unasked', async ({ page }) => {
  await open(page, 'user-riley');
  const id = await create(page, `Tidy date ${Date.now()}`);
  try {
    await page.goto('/design');
    await settle(page);
    await page.locator(`[data-request="${id}"] .kanban-card-title a`).click();
    const due = openDialog(page).locator('[data-designer-actions]').getByLabel('Due', { exact: true });
    await due.fill('2027-06-02');
    for (const leave of [
      () => page.keyboard.press('Escape'),
      () => page.goBack(),
      () => openDialog(page).getByRole('button', { name: 'Close', exact: true }).click(),
      () => openDialog(page).getByRole('button', { name: 'Edit request' }).click(),
    ]) {
      await leave();
      await expect(leaving(page)).toBeVisible();
      await page.getByRole('button', { name: 'Keep editing' }).click();
      await expect(due).toHaveValue('2027-06-02');
    }
    // Put back, there is nothing to ask about.
    await due.fill('');
    await page.keyboard.press('Escape');
    await expect(openDialog(page)).toHaveCount(0);
  } finally {
    await remove(page, id).catch(() => {});
  }
});

test('the panel names a designer who has left the design team', async ({ page }) => {
  await open(page, 'user-riley');
  const id = await create(page, `Tidy left ${Date.now()}`);
  try {
    await page.route(`**/api/design-requests/${id}`, async (route) => {
      if (route.request().method() !== 'GET') return route.continue();
      const res = await route.fetch();
      const body = await res.json();
      body.request.assignee = { id: 'user-left', name: 'Sam Left', avatarUrl: null };
      await route.fulfill({ json: body });
    });
    await page.goto(`/design?id=${id}`);
    await settle(page);
    const designer = openDialog(page).locator('[data-designer-actions]').getByLabel('Designer', { exact: true });
    await expect(designer).toHaveValue('user-left');
    await expect(designer.locator('option:checked')).toHaveText('Sam Left');
  } finally {
    await remove(page, id).catch(() => {});
  }
});

test('a search that hides everything says so, in My work and on the board', async ({ page }) => {
  await open(page, 'user-riley', '/design?view=mine');
  const search = page.getByRole('searchbox', { name: 'Search requests' });
  await search.fill('no such request');
  const groups = page.locator('[data-mywork-section]');
  await expect(groups).toHaveCount(4);
  await expect(page.locator('.design-group-empty')).toHaveText(Array(4).fill('No matches'));
  await page.getByRole('button', { name: 'Clear search' }).click();
  await expect(search).toHaveValue('');
  await expect(page.getByRole('button', { name: 'Clear search' })).toHaveCount(0);

  // Only a To do card matches: the other lanes don't claim to be empty.
  const title = `Tidy alone ${Date.now()}`;
  const id = await create(page, title);
  try {
    await page.goto('/design');
    await settle(page);
    await search.fill(title);
    await expect(page.locator(`[data-request="${id}"]`)).toBeVisible();
    for (const l of ['doing', 'review', 'done'] as Lane[]) await expect(lane(page, l).locator('.lane-empty')).toHaveText('No matches');

    // Older delivered work that isn't loaded may match, so Done only speaks for what is here.
    await page.route('**/api/design-requests?*', async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), deliveredNextCursor: 'more' } });
    });
    await page.route('**/api/design-requests', async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), deliveredNextCursor: 'more' } });
    });
    await page.reload();
    await settle(page);
    await search.fill(title);
    await expect(lane(page, 'done').locator('.lane-empty')).toHaveText('No matches in the work loaded so far');
    await expect(lane(page, 'review').locator('.lane-empty')).toHaveText('No matches');
    await expect(page.getByRole('button', { name: 'Load more delivered work' })).toBeVisible();
  } finally {
    await page.unrouteAll({ behavior: 'ignoreErrors' });
    await remove(page, id).catch(() => {});
  }
});

test('a failed save in the panel is said where it was pressed, in view', async ({ page }) => {
  await open(page, 'user-riley');
  const id = await create(page, `Tidy failing ${Date.now()}`, { brief: 'A long brief.\n\n'.repeat(30) });
  try {
    await page.goto(`/design?id=${id}`);
    await settle(page);
    const panel = openDialog(page);
    const failed = panel.locator('[data-failed]');
    const said = async (text = 'The server said no') => {
      await expect(failed).toHaveCount(1);
      await expect(failed).toContainText(text);
      await expect(failed).toBeInViewport({ ratio: 1 });
    };
    await refuse(page, `**/api/design-requests/${id}/move`, 'POST');
    await refuse(page, `**/api/design-requests/${id}`, 'PATCH');
    await refuse(page, `**/api/design-requests/${id}`, 'DELETE');
    await refuse(page, `**/api/design-requests/${id}/files`, 'POST');
    await refuse(page, `**/api/design-requests/${id}/comments`, 'POST');

    await panel.getByRole('button', { name: 'Accept request' }).click();
    await said();
    const due = panel.locator('[data-designer-actions]').getByLabel('Due', { exact: true });
    await due.fill('2027-06-02');
    await panel.getByRole('button', { name: 'Update request' }).click();
    await said();
    await expect(panel.locator('[data-designer-actions] [data-failed]')).toBeVisible();
    await expect(due).toHaveValue('2027-06-02');
    await expect(due).toBeFocused(); // ready for another try
    await due.fill('');
    await panel.getByRole('button', { name: 'Withdraw request' }).click();
    await answer(page);
    await said();

    // Every file that failed is named, not only the last one.
    await panel.locator('#dr-upload-file').setInputFiles([{ name: 'one.png', ...PNG }, { name: 'two.png', ...PNG }]);
    const upload = panel.locator('.design-upload [data-failed]');
    await expect(upload).toContainText('one.png');
    await expect(upload).toContainText('two.png');
    await expect(upload).toBeInViewport({ ratio: 1 });

    // A comment that didn't post stays in its box, with the reason above its button.
    await panel.getByLabel('Add a comment').fill('Please use our logo.');
    await panel.getByRole('button', { name: 'Post comment' }).click();
    await expect(panel.locator('#dr-comment-error')).toContainText('The server said no');
    await expect(panel.locator('#dr-comment-error')).toBeInViewport({ ratio: 1 });
    await expect(panel.getByLabel('Add a comment')).toContainText('Please use our logo.');
    await expect(panel.getByLabel('Add a comment')).toBeFocused();
  } finally {
    await page.unrouteAll({ behavior: 'ignoreErrors' });
    await remove(page, id).catch(() => {});
  }
});

test('while a comment posts, its box takes no typing and the panel stays', async ({ page }) => {
  await open(page, 'user-riley');
  const id = await create(page, `Tidy posting ${Date.now()}`);
  try {
    await page.goto(`/design?id=${id}`);
    await settle(page);
    const box = openDialog(page).getByLabel('Add a comment');
    await box.fill('First thought.');
    const release = await hold(page, `**/api/design-requests/${id}/comments`, 'POST');
    await openDialog(page).getByRole('button', { name: 'Post comment' }).click();
    await expect(box).toHaveAttribute('contenteditable', 'false');
    await page.keyboard.press('Escape');
    await expect(leaving(page)).toHaveCount(0);
    await expect(openDialog(page)).toHaveCount(1);
    release();
    await expect(openDialog(page).locator('.timeline')).toContainText('First thought.');
    await expect(box).toHaveAttribute('contenteditable', 'true');
    await expect(box).not.toContainText('First thought.');
  } finally {
    await remove(page, id).catch(() => {});
  }
});
