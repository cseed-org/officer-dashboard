import { expect, test, type Page } from '@playwright/test';
import { devLogin, isPhone, markTourSeen, overflow, settle, THEMES, useTheme, watchErrors } from './helpers';

// V0.6: Buildspace + Launchpad motion parity and the configurable check-in due day.
const SHOTS = 'tmp/verify/launchpad';

/** Record every FLIP (Element.animate on a data-flip item) before page scripts run. */
async function recordFlips(page: Page) {
  await page.addInitScript(() => {
    (window as any).flips = [];
    const animate = Element.prototype.animate;
    Element.prototype.animate = function (...args: Parameters<Element['animate']>) {
      const key = (this as HTMLElement).dataset?.flip;
      if (key) (window as any).flips.push(key);
      return animate.apply(this, args);
    };
  });
}
/** Watch the next crossfade overlay in the page itself: it only lives for 180ms. */
const watchCrossfade = (page: Page) => page.evaluate(() => {
  const view = document.querySelector('.bs-view')!;
  (window as any).crossfade = new Promise((resolve) => {
    const seen: any = {};
    new MutationObserver((_, obs) => {
      const o = view.querySelector<HTMLElement>('.bs-view-out .async-outgoing');
      if (o && !seen.added) Object.assign(seen, { added: true, hidden: o.getAttribute('aria-hidden'), inert: o.inert, position: getComputedStyle(o).position, ids: o.querySelectorAll('[id]').length, height: view.getBoundingClientRect().height });
      if (!o && seen.added) { obs.disconnect(); resolve({ ...seen, heightAfter: view.getBoundingClientRect().height }); }
    }).observe(view, { childList: true, subtree: true });
  });
});
const crossfade = (page: Page) => page.evaluate(() => (window as any).crossfade) as Promise<Record<string, unknown>>;
const flips = (page: Page) => page.evaluate(() => (window as any).flips as string[]);
const clearFlips = (page: Page) => page.evaluate(() => { (window as any).flips = []; });

async function open(page: Page, path = '/buildspace-launchpad') {
  await page.goto(path);
  await settle(page);
  await expect(page.locator('.tt, .bs-board, .bs-groups').first()).toBeVisible();
}

test.beforeEach(async ({ page }) => {
  await markTourSeen(page).catch(() => undefined);
});

test('tabs slide one indicator and views crossfade without resizing the page', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'shared motion contract');
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await open(page);
  const tabs = page.getByRole('tablist', { name: 'Buildspace + Launchpad directory' });
  await expect(tabs.getByRole('tab')).toHaveCount(5); // People, Projects, Mentors, Programs, Invites
  await expect(tabs.getByRole('tab', { name: /People/ })).toHaveAttribute('aria-selected', 'true');
  const bar = page.locator('.buildspace > .tabs .tab-indicator');
  const before = await bar.evaluate((el) => getComputedStyle(el).transform);
  await watchCrossfade(page);
  await tabs.getByRole('tab', { name: /Projects/ }).click();
  // The outgoing view is an inert, aria-hidden overlay; the incoming view owns layout,
  // so removing the overlay does not resize the panel.
  const fade = await crossfade(page);
  expect(fade).toMatchObject({ hidden: 'true', inert: true, position: 'absolute', ids: 0 });
  expect(fade.heightAfter).toBe(fade.height);
  await expect.poll(() => bar.evaluate((el) => getComputedStyle(el).transform)).not.toBe(before);
  expect(await bar.evaluate((el) => getComputedStyle(el).transitionProperty)).toBe('transform');
  await expect(page).toHaveURL(/tab=projects/);
  await expect(page.getByRole('tabpanel')).toHaveAttribute('aria-labelledby', 'bs-tab-projects');
  // Keyboard: arrows move between tabs.
  await tabs.getByRole('tab', { name: /Projects/ }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page).toHaveURL(/tab=mentors/);
  // Layout switch crossfades too.
  await watchCrossfade(page);
  await page.getByRole('button', { name: 'Cards' }).click();
  expect(await crossfade(page)).toMatchObject({ added: true, hidden: 'true' });
  await expect(page.locator('.bs-cards.motion-list').first()).toBeVisible();
  expect(errors).toEqual([]);
});

test('arrow keys keep focus on the tab strip across the Programs tab', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'keyboard contract');
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=mentors');
  // Programs renders without the cohort register; the tab strip is one instance for every tab
  // (review N-1), so focus follows the arrow keys onto and off it.
  await page.locator('#bs-tab-mentors').focus();
  await page.keyboard.press('ArrowRight');
  await expect(page).toHaveURL(/tab=programs/);
  await expect(page.locator('#bs-tab-programs')).toBeFocused();
  await expect(page.locator('[data-programs-panel]')).toBeVisible();
  await page.keyboard.press('ArrowRight');
  await expect(page).toHaveURL(/tab=invites/);
  await expect(page.locator('#bs-tab-invites')).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  await expect(page.locator('#bs-tab-programs')).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  await expect(page).toHaveURL(/tab=mentors/);
  await expect(page.locator('#bs-tab-mentors')).toBeFocused();
  // The summary tiles stay above the tab strip on the register tabs.
  const tiles = await page.locator('.stat-tiles').first().boundingBox();
  const strip = await page.locator('.buildspace > .tabs').boundingBox();
  expect(tiles!.y).toBeLessThan(strip!.y);
  expect(errors).toEqual([]);
});

test('first frame is paintable and only the first eight rows stagger', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'shared CSS contract');
  await devLogin(page, 'coordinator');
  await open(page);
  await page.addStyleTag({ content: '.tt tbody tr {animation-play-state:paused!important;animation-delay:0s!important;}' });
  const r = await page.evaluate(() => {
    const body = document.querySelector('.tt tbody')!;
    const rows = [...body.children] as HTMLElement[];
    rows.forEach((row) => { row.style.animation = 'none'; });
    void (body as HTMLElement).offsetWidth;
    rows.forEach((row) => { row.style.animation = ''; });
    return { n: rows.length, opacity: rows.slice(0, 8).map((row) => Number(getComputedStyle(row).opacity)), beyond: rows.slice(8).map((row) => getComputedStyle(row).animationName) };
  });
  expect(r.n).toBeGreaterThan(8);
  expect(r.opacity.every((o) => o > 0 && o < 1)).toBe(true);
  expect(r.beyond.every((a) => a === 'none')).toBe(true);
});

test('filters reflow with FLIP and board stage moves glide between lanes', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough');
  await recordFlips(page);
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=projects');
  await clearFlips(page);
  await page.getByLabel('Track').selectOption('Hardware');
  await expect(page.locator('.tt tbody tr')).toHaveCount(1);
  await expect.poll(() => flips(page)).toContain('bs-sprout');

  // Board: change a project's stage in the drawer; its card moves lanes with a FLIP.
  await page.getByLabel('Track').selectOption('');
  await page.getByRole('button', { name: 'Board' }).click();
  const lane = (stage: string) => page.locator('.bs-lane').filter({ has: page.getByRole('heading', { name: new RegExp(`^${stage}`) }) });
  await expect(lane('Building').getByRole('button', { name: 'Moss', exact: true })).toBeVisible();
  await lane('Building').getByRole('button', { name: 'Moss', exact: true }).click();
  await expect(page.locator('.drawer[open]')).toBeVisible();
  expect(await page.locator('.drawer[open]').evaluate((el) => getComputedStyle(el).animationName)).toBe('popup-in');
  await page.getByRole('button', { name: 'Edit project' }).click();
  await page.getByLabel('Stage', { exact: true }).selectOption('Demo-ready');
  await clearFlips(page);
  await page.getByRole('button', { name: /Save/ }).click();
  await expect(page.locator('.drawer[open]')).toHaveCount(0);
  await expect(lane('Demo-ready').getByRole('button', { name: 'Moss', exact: true })).toBeVisible();
  await expect.poll(() => flips(page)).toContain('bs-moss');
  // Put it back for other tests.
  await lane('Demo-ready').getByRole('button', { name: 'Moss', exact: true }).click();
  await page.getByRole('button', { name: 'Edit project' }).click();
  await page.getByLabel('Stage', { exact: true }).selectOption('Building');
  await page.getByRole('button', { name: /Save/ }).click();
  await expect(lane('Building').getByRole('button', { name: 'Moss', exact: true })).toBeVisible();
});

test('reduced motion: no crossfade overlay, FLIP or entry animations', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await recordFlips(page);
  await devLogin(page, 'coordinator');
  await open(page);
  await page.getByRole('tab', { name: /Projects/ }).click();
  await expect(page.locator('.bs-view-out .async-outgoing')).toHaveCount(0);
  await page.getByLabel('Track').selectOption('Hardware');
  await expect(page.locator('.tt tbody tr')).toHaveCount(1);
  expect(await flips(page)).toEqual([]);
  const names = await page.evaluate(() => ['.tt tbody tr', '.page-enter', '.async-content'].map((s) => getComputedStyle(document.querySelector(s)!).animationName));
  expect(names.every((n) => n === 'none')).toBe(true);
});

test('manual entry form fields enter with the shared stagger and conditional fields animate in', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough');
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?project=bs-moss');
  await page.getByRole('tab', { name: 'Add entry' }).click();
  const form = page.locator('.drawer[open] form.bs-form');
  await expect(form).toHaveClass(/motion-list/);
  expect(await form.locator('> .field').first().evaluate((el) => getComputedStyle(el).animationName)).toBe('item-enter');
  await page.getByLabel('Entry type').selectOption('mentor');
  const mentor = form.getByLabel('Mentor');
  await expect(mentor).toBeVisible();
  expect(await mentor.evaluate((el) => getComputedStyle(el.closest('.field')!).animationName)).toBe('item-enter');
  await page.keyboard.press('Escape');
  await expect(page.locator('.drawer[open]')).toHaveCount(0);
});

test('the coordinator sets the due day and an officer without the permission can read it', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough');
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  await open(page);
  await page.getByText('Check-in schedule', { exact: true }).click();
  await expect(page.getByText('People with the Organization settings permission can change the due day.')).toBeVisible();
  await expect(page.getByLabel('Due day')).toHaveCount(0);
  await page.keyboard.press('Escape');

  await devLogin(page, 'coordinator');
  await open(page);
  // Start from no pending change (an interrupted earlier run may have left one).
  let original = await page.request.get('/api/buildspace-launchpad').then((r) => r.json());
  if (original.schedule.pending) {
    const { dueWeekday, dueTime } = original.schedule.current;
    expect((await page.request.put('/api/buildspace-launchpad/schedule', { data: { dueWeekday, dueTime } })).ok()).toBe(true);
    await open(page);
    original = await page.request.get('/api/buildspace-launchpad').then((r) => r.json());
  }
  const summary = page.getByText('Check-in schedule', { exact: true });
  await summary.click();
  const panel = page.locator('.bs-schedule-panel');
  expect(await panel.evaluate((el) => getComputedStyle(el).animationName)).toBe('pop-in');
  const next = (original.schedule.current.dueWeekday + 3) % 7;
  const names = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
  await page.getByLabel('Due day').selectOption(String(next));
  await page.getByLabel('Due time').fill('18:00');
  await page.getByRole('button', { name: 'Save schedule' }).click();
  await expect(page.getByText('Check-in schedule saved.')).toBeVisible();
  // The current week keeps its deadline; the change is pending (checked in the panel below).
  const saved = await page.request.get('/api/buildspace-launchpad').then((r) => r.json());
  expect(saved.weekDue).toBe(original.weekDue);
  expect(saved.schedule.pending).toMatchObject({ dueWeekday: next, dueTime: '18:00' });
  await summary.click();
  await expect(panel.locator('.bs-schedule-pending')).toContainText(`${names[next]}s, 6:00 PM`);
  // Choosing the current setting again cancels the pending change.
  await page.getByLabel('Due day').selectOption(String(original.schedule.current.dueWeekday));
  await page.getByLabel('Due time').fill(original.schedule.current.dueTime ?? '');
  await page.getByRole('button', { name: 'Save schedule' }).click();
  await expect.poll(() => page.request.get('/api/buildspace-launchpad').then((r) => r.json()).then((b) => b.schedule.pending)).toBeNull();
  expect(errors).toEqual([]);
});

const still = (page: Page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== 'running'));

for (const theme of THEMES) {
  test(`screenshots and layout: ${theme}`, async ({ page }, info) => {
    test.skip(info.project.name === 'tablet', 'desktop and phone evidence');
    const width = info.project.name === 'phone' ? 390 : 1440;
    await useTheme(page, theme);
    await devLogin(page, 'coordinator');
    for (const [name, path] of [['people', '/buildspace-launchpad'], ['board', '/buildspace-launchpad?tab=projects&view=board'], ['drawer', '/buildspace-launchpad?person=bs-person-01']] as const) {
      await open(page, path);
      await still(page);
      expect(await overflow(page)).toEqual([]);
      await page.screenshot({ path: `../${SHOTS}/${name}-${width}-${theme}.png`, fullPage: name !== 'drawer' });
    }
    await open(page);
    await page.getByText('Check-in schedule', { exact: true }).click();
    await still(page);
    expect(await overflow(page)).toEqual([]);
    const box = await page.locator('.bs-schedule-panel').boundingBox();
    expect(box!.x).toBeGreaterThanOrEqual(0);
    expect(box!.x + box!.width).toBeLessThanOrEqual(width);
    await page.screenshot({ path: `../${SHOTS}/schedule-${width}-${theme}.png` });
  });
}

test('legacy Buildspace links preserve the selected person', async ({ page }) => {
  test.skip(!process.env.WEB_ORIGIN, 'the /buildspace 301 lives in the Go server; astro dev has no redirect');
  await devLogin(page, 'coordinator');
  await page.goto('/buildspace?person=bs-person-01');
  await expect(page).toHaveURL(/\/buildspace-launchpad\?person=bs-person-01/);
  expect(await overflow(page)).toEqual([]);
  await expect(page.getByRole('heading', { name: 'Buildspace + Launchpad', exact: true })).toBeVisible();
});

test('builder opens the shared person drawer without navigating and keeps edit actions', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await open(page);
  await page.evaluate(() => { (window as any).drawerDocument = 'same-document'; });
  await page.locator('.tt').getByRole('button', { name: 'Alex Kim', exact: true }).click();
  await expect(page).toHaveURL(/person=bs-person-01/);
  const drawer = page.locator('#buildspace-person');
  await expect(drawer).toBeVisible();
  await expect(drawer.locator('.person-hero')).toContainText('Alex Kim');
  await expect(drawer.getByRole('button', { name: 'Edit builder', exact: true })).toBeVisible();
  expect(await page.evaluate(() => (window as any).drawerDocument)).toBe('same-document');
  await page.goBack();
  await expect(drawer).not.toBeVisible();
  await page.goForward();
  await expect(drawer).toBeVisible();
  await page.reload();
  await expect(drawer.locator('.person-hero')).toContainText('Alex Kim');
  await drawer.getByRole('button', { name: 'Edit builder', exact: true }).click();
  await expect(page.locator('#buildspace-detail')).toBeVisible();
  await expect(page).toHaveURL(/edit=person/);
});


test('project check-in authors open the person drawer in place', async ({ page }) => {
  await devLogin(page, 'coordinator');
  // Entries can't be deleted, so every viewport and run shares one.
  const body = 'Drawer check-in fixture';
  const { activity } = await (await page.request.get('/api/buildspace-launchpad')).json();
  if (!activity.some((a: { body: string }) => a.body === body)) {
    const added = await page.request.post('/api/buildspace-launchpad/activity', { data: { projectId: 'bs-moss', personId: 'bs-person-01', kind: 'weekly', date: '2026-11-13', body, status: 'on-track' } });
    expect(added.ok()).toBe(true);
  }
  await open(page, '/buildspace-launchpad?project=bs-moss');
  const project = page.locator('#buildspace-detail');
  await project.getByRole('tab', { name: 'Timeline', exact: true }).click();
  await project.getByRole('button', { name: 'Alex Kim', exact: true }).first().click();
  await expect(page.locator('#buildspace-person .person-hero')).toContainText('Alex Kim');
  await expect(page).toHaveURL(/person=bs-person-01/);
  await expect(project).not.toBeVisible();
});

test('switching partners preserves the drawer history entry', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/events');
  await open(page);
  await page.locator('.tt').getByRole('button', { name: 'Alex Kim', exact: true }).click();
  const drawer = page.locator('#buildspace-person');
  await drawer.locator('.bs-person-list button').first().click();
  await expect(page).not.toHaveURL(/person=bs-person-01/);
  await page.keyboard.press('Escape');
  await expect(drawer).not.toBeVisible();
  await expect(page).toHaveURL(/\/buildspace-launchpad$/);
  await page.goBack();
  await expect(page).toHaveURL(/\/events$/);
});

test('profile tabs, missing builder and edit cancellation use shared drawer behavior', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?person=bs-person-01');
  const drawer = page.locator('#buildspace-person');
  await expect(drawer.locator('[data-person-stats]')).toContainText('Joined');
  await drawer.getByRole('tab', { name: 'Timeline', exact: true }).click();
  await expect(drawer.getByRole('button', { name: 'Alex Kim', exact: true })).toHaveCount(0);
  await drawer.getByRole('button', { name: 'Edit builder', exact: true }).click();
  await expect(page.locator('#buildspace-detail')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(drawer).toBeVisible();
  await expect(page).not.toHaveURL(/edit=/);
  await page.goto('/buildspace-launchpad?person=nope');
  await expect(drawer).toContainText('This record could not be found');
  await expect(drawer.locator('.person-hero')).not.toContainText('Record not found');
});

test('Back after closing the Edit builder form does not reopen the form (R-4)', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/events');
  await open(page);
  await page.locator('.tt').getByRole('button', { name: 'Alex Kim', exact: true }).click();
  const drawer = page.locator('#buildspace-person');
  const form = page.locator('#buildspace-detail');
  await expect(drawer).toBeVisible();
  await drawer.getByRole('button', { name: 'Edit builder', exact: true }).click();
  await expect(form).toBeVisible();
  await expect(page).toHaveURL(/edit=person/);
  await page.keyboard.press('Escape');
  await expect(drawer).toBeVisible();
  await expect(page).not.toHaveURL(/edit=/);
  await page.keyboard.press('Escape');
  await expect(drawer).not.toBeVisible();
  await expect(page).toHaveURL(/\/buildspace-launchpad$/);
  await page.goBack();
  await expect(page).toHaveURL(/\/events$/);
  await expect(page.locator('dialog[open]')).toHaveCount(0);

  // A new-builder form closed with Esc doesn't come back either.
  await open(page);
  await page.getByRole('button', { name: 'Add builder' }).click();
  await expect(form).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(form).not.toBeVisible();
  await expect(page).toHaveURL(/\/buildspace-launchpad$/);
  await page.goBack();
  await expect(page).toHaveURL(/\/events$/);
});

test('drawer shows Joined as a formatted date and the check-in chip carries its due date (R-5, R-6)', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const data = await page.request.get('/api/buildspace-launchpad').then((r) => r.json());
  await open(page, '/buildspace-launchpad?person=bs-person-01');
  const drawer = page.locator('#buildspace-person');
  const joined = drawer.locator('[data-person-stats] div', { hasText: 'Joined' }).locator('dd');
  await expect(joined).not.toHaveText(/\d{4}-\d{2}-\d{2}/);
  await expect(joined).toHaveText(/^[A-Z][a-z]{2} \d{1,2}, \d{4}$/);
  const alex = data.people.find((p: any) => p.id === 'bs-person-01');
  await expect(joined.locator('time')).toHaveAttribute('datetime', alex.joinedOn);
  const chip = drawer.locator('[data-checkin]');
  await expect(chip).toHaveCount(1);
  if ((await chip.getAttribute('data-checkin')) === 'missed') {
    const due = new Date(`${data.weekDue}T12:00:00`).toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
    await expect(chip).toContainText(due);
  } else {
    await expect(chip).toHaveText('Checked in');
  }
});

test('Log check-in jumps to the Add entry tab, primary while the check-in is missing', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  await open(page, '/buildspace-launchpad?person=bs-person-01');
  const drawer = page.locator('#buildspace-person');
  const log = drawer.locator('[data-person-action="log-checkin"]');
  await expect(log).toHaveText('Log check-in');
  const missed = (await drawer.locator('[data-checkin]').getAttribute('data-checkin')) === 'missed';
  await expect(log).toHaveClass(missed ? /btn--primary/ : /^(?!.*btn--primary)/);
  await log.click();
  const tab = drawer.getByRole('tab', { name: 'Add entry' });
  await expect(tab).toHaveAttribute('aria-selected', 'true');
  await expect(tab).toBeInViewport();
  await expect(drawer.getByLabel('Entry type')).toHaveValue('weekly');
  expect(errors).toEqual([]);
});

test('cards use the officer card style in every grouping, open the drawer, and fit the page', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  for (const group of ['track', 'mentor', 'project']) {
    await open(page, `/buildspace-launchpad?view=cards&group=${group}`);
    const cards = page.locator('.bs-groups [data-person-card]');
    expect(await cards.count()).toBeGreaterThan(0);
    const first = cards.first();
    await expect(first).toHaveCSS('border-radius', '12px');
    await expect(first.locator('.avatar')).toBeVisible();
    await expect(first.locator('.people-chip').first()).toBeVisible();
    await expect(first.locator('[data-signal="mentor"], [data-signal="requests"], [data-signal="activity"]')).toHaveCount(3);
    // Group headings carry a count and collapse.
    const head = page.locator('.bs-group-head').first();
    await expect(head.locator('.people-count')).toHaveText(/\d+/);
    await head.locator('.people-collapse').click();
    await expect(page.locator('.bs-group').first().locator('.bs-cards')).toBeHidden();
    await head.locator('.people-collapse').click();
    expect(await overflow(page)).toEqual([]);
  }
  // Clicking the card body (not only the name) opens the builder's drawer.
  const alex = page.locator('.bs-groups [data-person-card="bs-person-01"]').first();
  await alex.locator('[data-signal="activity"]').click();
  await expect(page).toHaveURL(/person=bs-person-01/);
  await expect(page.locator('#buildspace-person .person-hero')).toContainText('Alex Kim');
  await page.keyboard.press('Escape');
  // The card menu opens the edit form directly.
  await alex.hover();
  await alex.getByRole('button', { name: 'Actions for Alex Kim' }).click();
  await page.getByRole('menuitem', { name: 'Edit builder' }).click();
  await expect(page.locator('#buildspace-detail')).toBeVisible();
  await page.keyboard.press('Escape');
  // Closing pops history asynchronously; let it land before the next navigation.
  await expect(page).not.toHaveURL(/edit=person/);
  // Projects and mentors render the same card family; board lanes reuse the project card.
  await open(page, '/buildspace-launchpad?tab=projects&view=cards');
  await expect(page.locator('.bs-groups [data-project-card]').first().locator('.bs-mark')).toBeVisible();
  await open(page, '/buildspace-launchpad?tab=mentors&view=cards');
  await expect(page.locator('.bs-groups [data-mentor-card]').first().locator('.avatar')).toBeVisible();
  await open(page, '/buildspace-launchpad?tab=projects&view=board');
  await expect(page.locator('.bs-lane [data-project-card]').first()).toBeVisible();
  expect(await overflow(page)).toEqual([]);
  expect(errors).toEqual([]);
});

test('mentor cards count the builders on the projects they list, per group and filter (F-1)', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const data = await page.request.get('/api/buildspace-launchpad').then((r) => r.json());
  const builders = (names: string[]) =>
    data.people.filter((x: any) => data.projects.some((p: any) => names.includes(p.name) && p.id === x.projectId)).length;
  const check = async () => {
    const cards = page.locator('.bs-groups [data-mentor-card]');
    const n = await cards.count();
    expect(n).toBeGreaterThan(0);
    for (let i = 0; i < n; i++) {
      const card = cards.nth(i);
      const listed = await card.locator('[data-signal="projects"] button').allTextContents();
      const want = builders(listed);
      await expect(card.locator('[data-signal="builders"] dd')).toHaveText(want === 1 ? '1 builder' : `${want} builders`);
    }
  };
  await open(page, '/buildspace-launchpad?tab=mentors&view=cards&group=track');
  await check();
  // A mentor on projects in two tracks shows a smaller count in each group than in total.
  const split = data.mentors.find((m: any) => new Set(data.projects.filter((p: any) => p.mentorIds.includes(m.id)).map((p: any) => p.track)).size > 1);
  if (split) expect(await page.locator(`.bs-groups [data-mentor-card="${split.id}"]`).count()).toBeGreaterThan(1);
  await open(page, '/buildspace-launchpad?tab=mentors&view=cards&group=track&track=Software');
  await check();
});

test('closing drawers and saving forms leave no dead history entry (F-2)', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const backToEvents = async () => {
    await page.goBack();
    await expect(page).toHaveURL(/\/events$/);
    await expect(page.locator('dialog[open]')).toHaveCount(0);
  };
  const start = async (path: string) => {
    await page.goto('/events');
    await settle(page);
    await open(page, path);
  };
  const detail = page.locator('#buildspace-detail');
  const person = page.locator('#buildspace-person');

  // 1. A project opened from its card, closed with Esc: one Back leaves the page.
  await start('/buildspace-launchpad?tab=projects&view=cards');
  await page.locator('.bs-groups [data-project-card="bs-moss"]').getByRole('button', { name: 'Moss', exact: true }).click();
  await expect(detail).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(detail).not.toBeVisible();
  await expect(page).toHaveURL(/\/buildspace-launchpad\?tab=projects&view=cards$/);
  await backToEvents();

  // 2. Project → Edit project → Esc closes to the list; one Back leaves the page.
  await start('/buildspace-launchpad?tab=projects&view=cards');
  await page.locator('.bs-groups [data-project-card="bs-moss"]').getByRole('button', { name: 'Moss', exact: true }).click();
  await detail.getByRole('button', { name: 'Edit project' }).click();
  await expect(page).toHaveURL(/edit=project/);
  await page.keyboard.press('Escape');
  await expect(detail).not.toBeVisible();
  await expect(page).toHaveURL(/\/buildspace-launchpad\?tab=projects&view=cards$/);
  await backToEvents();

  // 3. Saving a builder edit opened from the profile closes both; one Back leaves the page.
  await start('/buildspace-launchpad');
  await page.locator('.tt').getByRole('button', { name: 'Alex Kim', exact: true }).click();
  await person.getByRole('button', { name: 'Edit builder', exact: true }).click();
  await detail.getByRole('button', { name: 'Save builder' }).click();
  await expect(page.getByText('Saved to Buildspace + Launchpad.')).toBeVisible();
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  await expect(page).toHaveURL(/\/buildspace-launchpad$/);
  await backToEvents();

  // 4. Saving an edit opened straight from a card menu.
  await start('/buildspace-launchpad?view=cards');
  const alex = page.locator('.bs-groups [data-person-card="bs-person-01"]').first();
  await alex.hover();
  await alex.getByRole('button', { name: 'Actions for Alex Kim' }).click();
  await page.getByRole('menuitem', { name: 'Edit builder' }).click();
  await detail.getByRole('button', { name: 'Save builder' }).click();
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  await expect(page).toHaveURL(/\/buildspace-launchpad\?view=cards$/);
  await backToEvents();

  // 5. Deep links have nothing to step back over: closing drops the parameters in place.
  await start('/buildspace-launchpad?project=bs-moss');
  await expect(detail).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(/\/buildspace-launchpad$/);
  await backToEvents();
  await start('/buildspace-launchpad?project=bs-moss');
  await detail.getByRole('button', { name: 'Edit project' }).click();
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL(/\/buildspace-launchpad$/);
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  await page.goBack();
  await expect(page).toHaveURL(/\/events$/);
});

// The sizes every list page shares (web/design/spec.md, Tidy).
test('tables, toolbar, tabs and cards have the sizes of the other pages', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const phone = isPhone(page);
  const height = (selector: string) => page.locator(selector).first().evaluate((el) => Math.round(el.getBoundingClientRect().height));
  await open(page, '/buildspace-launchpad');
  if (!phone) {
    expect(await height('.tt tbody tr')).toBeGreaterThanOrEqual(48);
    expect(await height('.tt tbody tr')).toBeLessThanOrEqual(49);
    await expect(page.locator('.tt tbody td').nth(1)).toHaveCSS('font-size', '13px');
  }
  expect(await height('.tools .tools-search')).toBe(phone ? 40 : 32);
  const tab = await height('.buildspace > .tabs .tab');
  await open(page, '/buildspace-launchpad?tab=projects');
  if (!phone) {
    expect(await height('.tt tbody tr')).toBeGreaterThanOrEqual(38);
    expect(await height('.tt tbody tr')).toBeLessThanOrEqual(39);
  }
  await open(page, '/buildspace-launchpad?tab=projects&view=board');
  await expect(page.locator('.bs-lane [data-project-card]').first()).toHaveCSS('border-radius', '12px');
  await page.goto('/finance');
  await settle(page);
  expect(await height('.finance-page > .tabs .tab')).toBe(tab);
});

test('an old Board address on another tab opens that tab’s table', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=people&view=board');
  await expect(page.locator('.tt tbody tr').first()).toBeVisible();
  await expect(page.locator('.bs-lane')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Board', exact: true })).toHaveCount(0);
});

test('board lanes fill the window, however few cards they hold', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.setViewportSize({ width: 1920, height: 1600 });
  await open(page, '/buildspace-launchpad?tab=projects&view=board');
  // The count under the board and the page's own margin are all that is left below the lanes.
  await expect.poll(() => page.locator('.bs-lane').evaluateAll((lanes) => lanes.map((l) => Math.round(innerHeight - l.getBoundingClientRect().bottom)))
    .then((gaps) => gaps.length === 5 && gaps.every((g) => g > 0 && g < 140))).toBe(true);
  expect(await page.evaluate(() => document.documentElement.scrollHeight - innerHeight)).toBeLessThanOrEqual(0);
});

test('a mentor opens in the centred pop-up, from the table and from a link', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=mentors');
  await page.locator('[data-mentor-roster]').getByRole('button', { name: 'Maya Chen', exact: true }).click();
  await expect(page).toHaveURL(/contact=/);
  const panel = page.locator('#buildspace-mentor[open]');
  await expect(panel.getByRole('heading', { name: 'Maya Chen' })).toBeVisible();
  await expect(panel).toHaveClass(/is-popup/);
  await panel.getByRole('tab', { name: /Projects/ }).click();
  await panel.getByRole('button', { name: /^Moss/ }).click();
  await expect(page).toHaveURL(/project=bs-moss/);
  await expect(page).not.toHaveURL(/contact=/);
  await page.goBack();
  await expect(panel).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page).not.toHaveURL(/contact=/);
  await expect(page.locator('dialog[open]')).toHaveCount(0);
});

test('an invite says how it went out, when it ends and why it failed, on phones too', async ({ page }) => {
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    const [failed, sent] = body.accounts;
    Object.assign(failed, { status: 'invited', inviteSentAt: null, inviteError: 'The mailbox is full', acceptedAt: null });
    Object.assign(sent, { status: 'invited', inviteSentAt: null, inviteError: null, acceptedAt: null, inviteExpired: false, inviteExpiresAt: Date.UTC(2030, 4, 6, 19) });
    await route.fulfill({ response, json: body });
  });
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=invites');
  await expect(page.getByText('Email failed: The mailbox is full').filter({ visible: true })).toHaveCount(1);
  await expect(page.getByText(/^Link only, expires May 6/).filter({ visible: true })).toHaveCount(1);
});

/** Change what the register's API answers, for states the sample data doesn't have. */
async function patchRegister(page: Page, change: (body: any) => void) {
  await page.route(/\/api\/buildspace-launchpad(\?|$)/, async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    change(body);
    await route.fulfill({ response, json: body });
  });
}

test('Auto-assign mentors: no two texts of a row overlap, at any width', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one browser covers the widths');
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=projects');
  await page.getByRole('button', { name: 'Auto-assign mentors' }).click();
  const row = page.locator('[data-auto-assign-table] tbody tr').first();
  await expect(row).toContainText('→');
  for (const width of [320, 390, 600, 767, 820, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    const overlaps = () => row.evaluate((tr) => {
      const texts = [...tr.children].filter((td) => (td as HTMLElement).offsetWidth).map((td) => {
        const r = document.createRange();
        r.selectNodeContents(td);
        return { text: td.textContent, rects: [...r.getClientRects()] };
      });
      return texts.flatMap((a, i) => texts.slice(i + 1).filter((b) => a.rects.some((p) => b.rects.some((q) =>
        p.left < q.right - 1 && q.left < p.right - 1 && p.top < q.bottom - 1 && q.top < p.bottom - 1))).map((b) => `${a.text} / ${b.text}`));
    });
    await expect.poll(overlaps, `at ${width}`).toEqual([]);
    await expect(row.getByText(/^\d+ → \d+$/), `at ${width}`).toBeVisible();
  }
});

/** The cells of these table columns whose content does not fit (the table ends it in "…"). */
const cutOff = (page: Page, columns: string[]) => page.locator('#bs-panel .tt').evaluate((table, names) => {
  const heads = [...table.querySelectorAll('thead th')].map((th) => th.textContent!.trim());
  return [...table.querySelectorAll('tbody tr')].flatMap((tr) => names.map((name) => tr.children[heads.indexOf(name)] as HTMLElement)
    .filter((td) => {
      if (!td.offsetWidth) return false;
      // Each part of the cell, not what is in it: the counts hold hidden words for screen readers.
      const right = Math.max(...[...td.childNodes].map((node) => {
        if (node instanceof Element) return node.getBoundingClientRect().right;
        const text = document.createRange();
        text.selectNodeContents(node);
        return text.getBoundingClientRect().right;
      }));
      return right > td.getBoundingClientRect().right - parseFloat(getComputedStyle(td).paddingRight) + 0.5;
    }).map((td) => td.textContent));
}, columns);

test('the People table keeps the Activity counts: Partners and Portal make room first', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one browser covers the widths');
  await devLogin(page, 'coordinator');
  await open(page);
  const column = (name: string) => page.getByRole('columnheader', { name, exact: true });
  for (const width of [768, 820, 1100, 1280, 1320, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await expect(column('Activity'), `at ${width}`).toBeVisible();
    for (const name of ['Partners', 'Portal']) await expect(column(name), `${name} at ${width}`).toBeVisible({ visible: width >= 1440 });
    await expect.poll(() => cutOff(page, ['This week', 'Activity']), `cut off at ${width}`).toEqual([]);
  }
});

test("a mentor's error or update shows on no other mentor, and never both at once", async ({ page }) => {
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=mentors');
  const before = (await page.request.get('/api/buildspace-launchpad').then((r) => r.json())).mentors.find((m: any) => m.name === 'Amara Okafor');
  const panel = page.locator('#buildspace-mentor[open]');
  const show = async (name: string) => {
    await page.locator('[data-mentor-roster]').getByRole('button', { name, exact: true }).click();
    await expect(panel.getByRole('heading', { name })).toBeVisible();
  };
  const cap = (name: string) => panel.getByRole('spinbutton', { name: `${name} maximum projects` });
  const notices = panel.locator('.notice');
  try {
    // A refused value, then the next mentor.
    await show('Maya Chen');
    await cap('Maya Chen').fill('99');
    await page.keyboard.press('Tab');
    await expect(notices).toHaveText([/A cap is a whole number/]);
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);
    await show('Amara Okafor');
    await expect(notices).toHaveCount(0);
    // Saved, then refused: only the error is left, here and on the page behind.
    const free = before.maxProjects === 7 ? '8' : '7';
    await cap('Amara Okafor').fill(free);
    await page.keyboard.press('Tab');
    await expect(notices).toHaveText([/Amara Okafor updated/]);
    await cap('Amara Okafor').fill('99');
    await page.keyboard.press('Tab');
    await expect(notices).toHaveText([/A cap is a whole number/]);
    await expect(page.getByText('Amara Okafor updated.')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);
    // A save that fails once another mentor is open.
    let fail!: () => void;
    const held = new Promise<void>((resolve) => { fail = resolve; });
    await page.route(/\/api\/buildspace-launchpad\/mentors\//, async (route) => {
      await held;
      await route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'internal', message: 'The cap was not saved.' } }) });
    });
    await show('Maya Chen');
    await cap('Maya Chen').fill('9');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);
    await show('Amara Okafor');
    const answered = page.waitForResponse(/\/api\/buildspace-launchpad\/mentors\//);
    fail();
    await answered;
    await settle(page);
    await expect(notices).toHaveCount(0);
  } finally {
    await page.unrouteAll({ behavior: 'ignoreErrors' });
    await page.request.put(`/api/buildspace-launchpad/mentors/${before.id}`, { data: { available: before.available, maxProjects: before.maxProjects } });
  }
});

test('saving a cap keeps the keyboard in its box', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const before = (await page.request.get('/api/buildspace-launchpad').then((r) => r.json())).mentors.find((m: any) => m.name === 'Amara Okafor');
  await open(page, `/buildspace-launchpad?tab=mentors&contact=${before.id}`);
  const panel = page.locator('#buildspace-mentor[open]');
  const cap = panel.getByRole('spinbutton', { name: 'Amara Okafor maximum projects' });
  try {
    const next = before.maxProjects === 7 ? '8' : '7';
    await cap.fill(next);
    await page.keyboard.press('Enter');
    await expect(panel.getByText('Amara Okafor updated.')).toBeVisible();
    await expect(panel.getByText(new RegExp(`/ ${next}\\b`))).toBeVisible();
    await expect(cap).toBeFocused();
    await expect(cap).toHaveValue(next);
  } finally {
    await page.request.put(`/api/buildspace-launchpad/mentors/${before.id}`, { data: { available: before.available, maxProjects: before.maxProjects } });
  }
});

test('mentor rows are read whole: Resend beside an expired invite, the cap and the load', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one browser covers the widths');
  await patchRegister(page, (b) => {
    const m = b.mentors.find((x: any) => x.account);
    m.account = { ...m.account, status: 'invited', inviteExpired: true };
  });
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=mentors');
  await expect(page.locator('[data-mentor-roster]').getByRole('button', { name: 'Resend' })).toBeVisible();
  for (const width of [820, 1100, 1280, 1360, 1440, 1536, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await expect.poll(() => cutOff(page, ['Portal', 'Available', 'Cap', 'Load']), `cut off at ${width}`).toEqual([]);
  }
});

test('a mentor named in a builder or a project opens the mentor pop-up, and Back returns', async ({ page }) => {
  await devLogin(page, 'coordinator');
  for (const [path, from] of [['?tab=projects&project=bs-moss', '#buildspace-detail[open]'], ['?person=bs-person-01', '#buildspace-person[open]']] as const) {
    await open(page, `/buildspace-launchpad${path}`);
    const record = page.locator(from);
    await record.getByRole('button', { name: 'Maya Chen', exact: true }).click();
    const mentor = page.locator('#buildspace-mentor[open]');
    await expect(mentor.getByRole('heading', { name: 'Maya Chen' })).toBeVisible();
    await expect(page).toHaveURL(/\/buildspace-launchpad\?.*contact=/);
    await expect(page.locator('dialog[open]')).toHaveCount(1);
    await page.goBack();
    await expect(record).toBeVisible();
    await expect(mentor).toHaveCount(0);
  }
});

test('Clear filters is there when only Show archived is on, and turns it off', async ({ page }, info) => {
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=projects&archived=1');
  if (info.project.name === 'phone') await page.getByRole('button', { name: /^Filters/ }).click();
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await expect(page).not.toHaveURL(/archived/);
  await expect(page.locator('[data-show-archived]')).not.toBeChecked();
  await expect(page.locator('.tools-filter-n')).toHaveCount(0);
});

test('every control in the Invites toolbar has the toolbar height', async ({ page }, info) => {
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=invites');
  const tools = page.locator('[data-invites-panel] .tools');
  const want = info.project.name === 'phone' ? 40 : 32;
  expect(await tools.locator('input, button').evaluateAll((els) => els.filter((e) => (e as HTMLElement).offsetWidth).map((e) => e.getBoundingClientRect().height))).toEqual([want, want]);
  expect((await tools.boundingBox())!.height).toBe(want);
});

test('on phones a project without a mentor, or with open requests, says so in its row', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone', 'wider screens have columns for them');
  await devLogin(page, 'coordinator');
  await open(page, '/buildspace-launchpad?tab=projects');
  const row = (name: string) => page.locator('#bs-panel .tt tbody tr').filter({ has: page.getByRole('button', { name, exact: true }) });
  const line = row('Wayfinder XR').locator('.tt-line');
  await expect(line).toContainText('Morgan Lee');
  for (const text of ['No mentor assigned', /\b1 open request\b/]) await expect(line.getByText(text)).toBeVisible();
  expect(await line.evaluate((el) => [el, ...el.querySelectorAll('*')].some((x) => x.scrollWidth > x.clientWidth + 1 && getComputedStyle(x).display !== 'inline'))).toBe(false);
  await expect(row('Moss').locator('.tt-line')).not.toContainText(/No mentor|open request/);
  expect(await overflow(page)).toEqual([]);
});

test('the project, builder and program forms ask before they lose what was typed', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ask = page.getByRole('alertdialog', { name: 'Leave without saving?' });
  for (const [path, label] of [
    ['?tab=projects&new=project', 'Project name'],
    ['?tab=projects&project=bs-moss&edit=project', 'Project name'],
    ['?new=person', 'Builder name'],
    ['?person=bs-person-01&edit=person', 'Builder name'],
    ['?tab=programs&pnew=1', 'Program name'],
  ] as const) {
    await page.goto(`/buildspace-launchpad${path}`);
    await settle(page);
    const form = page.locator('dialog.is-popup[open]');
    const field = form.getByLabel(label, { exact: true });
    const before = await field.inputValue();
    await field.fill('Half a thought');
    await page.keyboard.press('Escape');
    await expect(ask, path).toBeVisible();
    await ask.getByRole('button', { name: 'Keep editing' }).click();
    await expect(field, path).toHaveValue('Half a thought');
    await form.getByRole('button', { name: 'Close' }).click();
    await expect(ask, path).toBeVisible();
    await ask.getByRole('button', { name: 'Keep editing' }).click();
    // Put back as it was, there is nothing to lose.
    await field.fill(before);
    await page.keyboard.press('Escape');
    await expect(field, path).toHaveCount(0);
    await expect(ask).toHaveCount(0);
    // Discard leaves.
    await page.goto(`/buildspace-launchpad${path}`);
    await settle(page);
    await field.fill('Half a thought');
    await page.keyboard.press('Escape');
    await ask.getByRole('button', { name: 'Discard changes' }).click();
    await expect(field, path).toHaveCount(0);
    await expect(ask).toHaveCount(0);
  }
});

test('the form guard sees rich text and the mentors picked, not only the plain fields', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const ask = page.getByRole('alertdialog', { name: 'Leave without saving?' });
  const form = page.locator('#buildspace-detail[open]');
  for (const change of [
    () => form.getByRole('textbox', { name: 'Description' }).pressSequentially('Typed '),
    () => form.getByRole('checkbox', { name: /Amara Okafor/ }).click(),
    // The first change to an untouched form has to stay, for a field held in state too.
    async () => {
      await form.getByLabel('Stage').selectOption('At risk');
      await expect(form.getByLabel('Stage')).toHaveValue('At risk');
    },
  ]) {
    await page.goto('/buildspace-launchpad?tab=projects&project=bs-moss&edit=project');
    await settle(page);
    await change();
    await form.getByRole('button', { name: 'Close' }).click();
    await expect(ask).toBeVisible();
    await ask.getByRole('button', { name: 'Discard changes' }).click();
    await expect(form).toHaveCount(0);
  }
});

test('Back from a changed form asks, and saving afterwards leaves no dead history entry', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/events');
  await settle(page);
  await open(page, '/buildspace-launchpad?tab=projects');
  await page.locator('#bs-panel').getByRole('button', { name: 'Moss', exact: true }).click();
  const form = page.locator('#buildspace-detail[open]');
  await form.getByRole('button', { name: 'Edit project' }).click();
  const links = form.getByLabel('Links');
  const before = await links.inputValue();
  const ask = page.getByRole('alertdialog', { name: 'Leave without saving?' });
  try {
    await links.fill('https://example.org/moss');
    await page.goBack();
    await expect(ask).toBeVisible();
    await expect(page).toHaveURL(/edit=project/);
    await ask.getByRole('button', { name: 'Keep editing' }).click();
    await form.getByRole('button', { name: 'Save project' }).click();
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await expect(page).toHaveURL(/\/buildspace-launchpad\?tab=projects$/);
    await page.goBack();
    await expect(page).toHaveURL(/\/events$/);
  } finally {
    await page.goto('/buildspace-launchpad?tab=projects&project=bs-moss&edit=project');
    await settle(page);
    await form.getByLabel('Links').fill(before);
    await form.getByRole('button', { name: 'Save project' }).click();
    await expect(form).toHaveCount(0);
  }
});
