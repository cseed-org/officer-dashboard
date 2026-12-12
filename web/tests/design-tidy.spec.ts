import { expect, test, type Page } from '@playwright/test';
import { devSignIn, openDialog, openFold, overflow, settle, watchErrors } from './helpers';

/**
 * The Tidy Design page (web/design/tidy-spec.md § 14): search and filters, compact cards, the
 * request form in the record pop-up, and the panel's next step. Moving cards is covered in
 * design-actions.spec.ts, design-drag.spec.ts and design-done.spec.ts.
 */
type Lane = 'todo' | 'doing' | 'review' | 'done';
const phone = () => test.info().project.name === 'phone';
const lane = (page: Page, l: Lane) => page.locator(`.lane[data-lane="${l}"]`);
const form = (page: Page) => openDialog(page).locator('[data-design-form]');
const leaving = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' });

async function open(page: Page, user: string, path = '/design') {
  await devSignIn(page, { user }, path);
  await settle(page);
}
async function create(page: Page, title: string, data: Record<string, unknown> = {}) {
  const res = await page.request.post('/api/design-requests', { data: { title, type: 'poster', brief: 'Tidy page brief.', ...data } });
  expect(res.ok(), await res.text()).toBe(true);
  return (await res.json()).request.id as string;
}
const remove = (page: Page, id: string) => page.request.delete(`/api/design-requests/${id}`).catch(() => {});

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
    for (const id of ids) await remove(page, id);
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
    if (!phone()) expect((await card.boundingBox())!.height).toBeLessThanOrEqual(100);
    // Anywhere on the card opens it, and closing it keeps the view it was opened from.
    await card.locator('.kanban-card-foot').click({ position: { x: 4, y: 4 } });
    await expect(openDialog(page).locator(`[data-design-detail="${id}"]`)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(openDialog(page)).toHaveCount(0);
    await expect(card).toBeVisible();
  } finally {
    await remove(page, id);
  }
});

test('on a phone the lane switch stays under the top bar while the board scrolls', async ({ page }) => {
  test.skip(!phone(), 'Only phones show one lane at a time.');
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
  } finally {
    for (const id of ids) await remove(page, id);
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
    await remove(page, id);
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
  await remove(page, (await detail.getAttribute('data-design-detail'))!);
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
    await remove(page, id);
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
    await remove(page, id);
  }
});
