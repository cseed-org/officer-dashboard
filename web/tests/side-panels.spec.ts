import { expect, test, type Page } from '@playwright/test';
import { devLogin, devSignIn, officer, openDialog, popupsAtSide, question, settle, watchErrors } from './helpers';

/**
 * Notion-style side panels: every right-hand panel resizes from its left edge
 * (drag or arrow keys, 380px to 85% of the window, remembered per panel), and a panel with a
 * record opens as a full page at the record's own link: the header button, Ctrl/Cmd+Enter, or
 * a drag past 85%. Back returns to the list with the panel open; the link loads directly.
 * Record pop-ups (Events) open in the centre unless the side was chosen: record-popup.spec.ts.
 */

const desktop = () => test.skip(test.info().project.name !== 'desktop', 'Drag and keyboard resizing are desktop checks.');
const handle = (page: Page) => openDialog(page).locator('.drawer-resize');
const width = async (page: Page) => Math.round((await openDialog(page).boundingBox())!.width);
/** The seed has no membership rows: an officer's address on Members shows their officer summary after this 404. */
const expected = (errors: string[]) => errors.filter((e) => !/\/api\/(members|people)\/user-priya → 404$/.test(e));
/** The record's dialog shown in the page (non-modal), with the list hidden. */
const pageDialog = (page: Page) => page.locator('dialog.drawer--page[open]');
const isModal = (page: Page) => openDialog(page).first().evaluate((d) => d.matches(':modal'));
/** What the page still draws outside the open record. */
const drawnBehind = (page: Page) => page.locator('.main').evaluate((main) => [...main.querySelectorAll('*')]
  .filter((e) => e.getClientRects().length > 0 && !e.closest('dialog[open]') && !e.querySelector('dialog[open]'))
  .map((e) => `${e.tagName.toLowerCase()}.${e.getAttribute('class') ?? ''}`));
/** The panel's own heading (the content has h2 sections too). */
const heading = (page: Page) => openDialog(page).locator('h2[id$="-title"]');

async function drag(page: Page, toX: number) {
  // The panel slides in: measure the handle once it has settled.
  await expect.poll(() => openDialog(page).evaluate((d) => d.getAnimations().length)).toBe(0);
  const box = (await handle(page).boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(toX, box.y + box.height / 2, { steps: 8 });
  return async () => page.mouse.up();
}

async function firstId(page: Page, path: string, key: string) {
  const r = await page.request.get(path);
  expect(r.ok(), `${path} → ${r.status()}`).toBe(true);
  const rows = (await r.json())[key] as { id: string }[];
  expect(rows.length, `${path} has no ${key}`).toBeGreaterThan(0);
  return rows[0]!.id;
}

test('drag the left edge to resize; the width is remembered per panel; the arrow keys resize too', async ({ page }) => {
  desktop();
  const errors = watchErrors(page);
  await popupsAtSide(page);
  await devLogin(page, 'coordinator');
  await page.goto('/events?id=event-hack-night');
  await settle(page);
  await expect(heading(page)).toBeFocused();
  const start = await width(page);
  expect(start).toBe(760); // drawer--lg default

  // The hover affordance: a col-resize handle whose line shows on hover.
  await expect(handle(page)).toHaveCSS('cursor', 'col-resize');
  await handle(page).hover();
  await expect.poll(() => handle(page).evaluate((el) => getComputedStyle(el, '::after').backgroundColor)).not.toBe('rgba(0, 0, 0, 0)');

  const box = (await openDialog(page).boundingBox())!;
  const up = await drag(page, box.x - 200);
  await up();
  await expect.poll(() => width(page)).toBe(960);
  // Charts reflow at their own height instead of zooming with the panel.
  const chart = openDialog(page).locator('.line-chart svg').first();
  await expect.poll(async () => Math.round((await chart.boundingBox())!.height)).toBe(220);
  expect(await page.evaluate(() => localStorage.getItem('cseed-drawer-w:event-panel'))).toBe('960');

  // Clamped: never under 380px.
  await (await drag(page, 1440 - 100))();
  await expect.poll(() => width(page)).toBe(380);
  await (await drag(page, 1440 - 900))();
  await expect.poll(() => width(page)).toBe(900);

  // Remembered after a reload, for this kind of panel only.
  await page.reload();
  await settle(page);
  await expect.poll(() => width(page)).toBe(900);
  await page.goto('/finance?id=req-0005');
  await settle(page);
  await expect.poll(() => width(page)).toBe(760);

  // Keyboard: the handle is focusable; Left widens, Right narrows, Shift for bigger steps, Home/End.
  await handle(page).focus();
  await expect(handle(page)).toHaveAttribute('role', 'separator');
  await page.keyboard.press('ArrowLeft');
  await expect.poll(() => width(page)).toBe(776);
  await page.keyboard.press('Shift+ArrowRight');
  await expect.poll(() => width(page)).toBe(712);
  await expect(handle(page)).toHaveAttribute('aria-valuenow', '712');
  await page.keyboard.press('Home');
  await expect.poll(() => width(page)).toBe(380);
  await page.keyboard.press('End');
  await expect.poll(() => width(page)).toBe(Math.round(1440 * 0.85));
  expect(await page.evaluate(() => localStorage.getItem('cseed-drawer-w:request-panel'))).toBe(String(Math.round(1440 * 0.85)));
  // Double-click goes back to the default width.
  await handle(page).dblclick();
  await expect.poll(() => width(page)).toBe(760);
  // A width saved in a wider window: the handle reports the width the panel really has.
  await page.keyboard.press('End');
  await page.setViewportSize({ width: 1000, height: 900 });
  await expect(handle(page)).toHaveAttribute('aria-valuemax', '850');
  await expect(handle(page)).toHaveAttribute('aria-valuenow', '850');
  await page.setViewportSize({ width: 1440, height: 900 });
  expect(expected(errors)).toEqual([]);
});

test('a panel that loads open has its saved width at once', async ({ page }) => {
  desktop();
  await popupsAtSide(page);
  await devLogin(page, 'coordinator');
  await page.evaluate(() => localStorage.setItem('cseed-drawer-w:handoff', '900'));
  await page.goto('/events?kit=event-hack-night');
  await expect(handle(page)).toHaveAttribute('aria-valuenow', '900');
  expect(await width(page)).toBe(900);
});

test('dragging past 85% opens the full page; Back returns to the list with the panel open', async ({ page }) => {
  desktop();
  const errors = watchErrors(page);
  await popupsAtSide(page);
  await devLogin(page, 'coordinator');
  await page.goto('/events?q=hack+night');
  await settle(page);
  await page.locator('[data-event-link="event-hack-night"]').first().click();
  await expect(page).toHaveURL(/\/events\?q=hack\+night&id=event-hack-night$/);
  const up = await drag(page, 60);
  await expect(openDialog(page)).toHaveClass(/is-snap/);
  await expect(openDialog(page)).toContainText('Release to open as a page');
  await up();

  await expect(page).toHaveURL(/\/events\/event-hack-night\?q=hack\+night$/);
  await expect(pageDialog(page)).toBeVisible();
  await expect.poll(() => isModal(page)).toBe(false);
  await expect(page.locator('.page-header')).toBeHidden();
  await expect(page.locator('[data-event-link="event-hack-night"]').first()).toBeHidden();
  await expect(page).toHaveTitle(/· CSEED officers$/);
  // The page scrolls (no modal scroll lock).
  await page.mouse.move(800, 500);
  await page.mouse.wheel(0, 600);
  await expect.poll(() => page.evaluate(() => scrollY)).toBeGreaterThan(0);
  expect(await page.evaluate(() => localStorage.getItem('cseed-drawer-w:event-panel'))).toBeNull();

  await page.goBack();
  await expect(page).toHaveURL(/\/events\?q=hack\+night&id=event-hack-night$/);
  await expect(openDialog(page)).toBeVisible();
  await expect.poll(() => isModal(page)).toBe(true);
  await expect(page.locator('.page-header')).toBeVisible();
  await page.goForward();
  await expect(pageDialog(page)).toBeVisible();
  expect(expected(errors)).toEqual([]);
});

test('the header button and Ctrl/Cmd+Enter open the full page; copy link and back to the side panel', async ({ page, context }) => {
  desktop();
  const errors = watchErrors(page);
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await devLogin(page, 'coordinator');
  await page.goto('/finance?id=req-0005');
  await settle(page);
  await openDialog(page).getByRole('button', { name: 'Open as full page' }).click();
  await expect(page).toHaveURL(/\/requests\/req-0005$/);
  await expect(heading(page)).toBeFocused();

  await pageDialog(page).getByRole('button', { name: 'Copy link' }).click();
  await expect(pageDialog(page).getByRole('button', { name: 'Link copied' })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toMatch(/^https?:\/\/[^/]+\/requests\/req-0005$/);

  await pageDialog(page).getByRole('button', { name: 'Open in side panel' }).click();
  await expect(page).toHaveURL(/\/finance\?id=req-0005$/);
  await expect.poll(() => isModal(page)).toBe(true);

  // The shortcut, from anywhere in the panel.
  await page.keyboard.press('Control+Enter');
  await expect(page).toHaveURL(/\/requests\/req-0005$/);
  await expect(pageDialog(page)).toBeVisible();

  // One page header: Back to the list, labelled buttons, no close button.
  await expect(pageDialog(page).getByRole('button', { name: 'Close' })).toHaveCount(0);
  await expect(pageDialog(page).locator('[data-drawer-collapse]')).toContainText('Open in side panel');
  await pageDialog(page).getByRole('link', { name: 'Back to Requests & Finance' }).click();
  await expect(page).toHaveURL(/\/finance$/);
  await expect(openDialog(page)).toHaveCount(0);
  await expect(page.locator('.page-header')).toBeVisible();
  expect(expected(errors)).toEqual([]);
});

test('every record link loads directly as a page; panels without a record have no full page', async ({ page }) => {
  desktop();
  const errors = watchErrors(page);
  await popupsAtSide(page);
  await devLogin(page, 'coordinator');
  const contact = await firstId(page, '/api/contacts', 'items');
  // The seed may have no programs: their link is checked when one exists.
  const program = ((await (await page.request.get('/api/programs')).json()).programs as { id: string }[])[0]?.id;
  for (const [path, name] of [
    ['/events/event-hack-night', /./],
    ['/requests/req-0005', /./],
    ['/design/design-kickoff-recap', /./],
    ['/members/user-priya', 'Priya Shah'],
    ['/officers/user-priya', 'Priya Shah'],
    [`/contacts/${contact}`, /./],
    ['/buildspace/bs-person-01', /./],
    ['/buildspace/projects/bs-moss', /./],
    ...(program ? [[`/buildspace/programs/${program}`, /./] as const] : []),
  ] as const) {
    await page.goto(path);
    await settle(page);
    await expect(pageDialog(page), path).toBeVisible();
    await expect(heading(page), path).toHaveText(name);
    await expect(page.locator('.page-header'), path).toBeHidden();
    expect(await drawnBehind(page), path).toEqual([]);
    await expect.poll(() => isModal(page), path).toBe(false);
    expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflow === 'hidden'), path).toBe(false);
  }
  // A no-record panel resizes but has no full page.
  await page.goto('/events?new=1');
  await settle(page);
  await expect(handle(page)).toBeVisible();
  await expect(openDialog(page).getByRole('button', { name: 'Open as full page' })).toHaveCount(0);
  await page.keyboard.press('Control+Enter');
  await expect(page).toHaveURL(/\/events\?new=1$/);
  expect(expected(errors)).toEqual([]);
});

test('a record link signed out goes through sign-in and lands on the page', async ({ page }) => {
  desktop();
  await page.goto('/members/user-priya');
  await expect(page).toHaveURL(/\/login\?next=%2Fmembers%2Fuser-priya/);
  await devSignIn(page, { as: 'coordinator' }, '/members/user-priya');
  await expect(page).toHaveURL(/\/members\/user-priya$/);
  await settle(page);
  await expect(pageDialog(page)).toBeVisible();
});

test('phones keep the full-screen sheet with no handle, and its full-page button opens the page', async ({ page }) => {
  test.skip(test.info().project.name !== 'phone', 'Phone sheet.');
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('/events?id=event-hack-night');
  await settle(page);
  const vw = page.viewportSize()!.width;
  await expect.poll(async () => Math.round((await openDialog(page).boundingBox())?.width ?? 0)).toBe(vw);
  await expect(handle(page)).toBeHidden();
  await openDialog(page).getByRole('button', { name: 'Open as full page' }).click();
  await expect(page).toHaveURL(/\/events\/event-hack-night$/);
  await expect(pageDialog(page)).toBeVisible();
  // People sheets have it too, beside their close button.
  await page.goto('/members?person=user-priya');
  await settle(page);
  await openDialog(page).getByRole('button', { name: 'Open as full page' }).click();
  await expect(page).toHaveURL(/\/members\/user-priya$/);
  await expect(pageDialog(page)).toBeVisible();
  expect(expected(errors)).toEqual([]);
});

test('live typing reaches the full page: the panel and the page are the same presence room', async ({ browser }) => {
  desktop();
  const a = await officer(browser, 'coordinator');
  const b = await officer(browser, 'officer');
  const r = await a.page.request.post('/api/events', { data: { name: `Full page ${Date.now().toString(36)}`, hostTeamIds: ['team-events'], startsAt: '2027-03-11T18:00:00-08:00', endsAt: '2027-03-11T20:00:00-08:00' } });
  expect(r.ok()).toBe(true);
  const ev = (await r.json()).event as { id: string };
  try {
    await b.page.goto(`/events/${ev.id}`);
    const shown = pageDialog(b.page).locator('[data-event-description]');
    await expect(shown).toContainText('No description yet');
    await a.page.goto(`/events?edit=${ev.id}`);
    const desc = openDialog(a.page).getByRole('textbox', { name: /^Description/ });
    await expect(desc).toHaveAttribute('contenteditable', 'true');
    await desc.click();
    await a.page.keyboard.type('Doors at six');
    await expect(shown).toContainText('Doors at six');
    await expect(shown.locator('[data-rt-peers]')).toContainText(/is (typing…|editing)/);
  } finally {
    await a.page.request.delete(`/api/events/${ev.id}`);
    await a.ctx.close();
    await b.ctx.close();
  }
});

test('a dialog opened over a full page shows above it, and Cancel returns to the page', async ({ page }) => {
  desktop();
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('/officers/user-priya');
  await settle(page);
  await expect(pageDialog(page)).toBeVisible();
  await expect(pageDialog(page).getByRole('link', { name: 'Back to Board/Officers' })).toBeVisible();
  // The selected tab's underline is placed once the dialog has a size (it opens after mounting).
  await expect.poll(() => pageDialog(page).locator('.tab-indicator').evaluate((e) => e.getBoundingClientRect().width)).toBeGreaterThan(20);
  await pageDialog(page).getByRole('tab', { name: 'Manage', exact: true }).click();
  await pageDialog(page).getByRole('button', { name: 'Deactivate officer' }).click();
  const confirm = question(page);
  await expect(confirm).toBeVisible();
  await expect.poll(() => confirm.evaluate((d) => d.matches(':modal'))).toBe(true);
  await confirm.getByRole('button', { name: 'Cancel' }).click();
  await expect(confirm).toBeHidden();
  await expect(pageDialog(page)).toBeVisible();
  await expect(page).toHaveURL(/\/officers\/user-priya$/);
  // The page still takes clicks: back to the Overview tab.
  await pageDialog(page).getByRole('tab', { name: 'Overview', exact: true }).click();
  await expect(pageDialog(page).getByRole('tab', { name: 'Overview', exact: true })).toHaveAttribute('aria-selected', 'true');
  expect(expected(errors)).toEqual([]);
});
