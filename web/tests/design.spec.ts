import { expect, test, type Page } from '@playwright/test';
import { create, lane, remove } from './design-helpers';
import { devSignIn, openDialog, openFilters, openFold, overflow, railMore, railRow, settle, THEMES, useTheme, watchErrors } from './helpers';

/**
 * Design requests against the seeded Go server (DEV_AUTH=1): Priya (officer) requests,
 * Riley (on Design, the team that handles design requests) takes it and moves it to review, only Priya approves it.
 */
async function signIn(page: Page, user: 'user-priya' | 'user-riley' | 'user-director') {
  const res = await devSignIn(page, { user }, '/design');
  expect(res?.ok(), 'dev login failed; is the Go server running with DEV_AUTH=1 and the dev build?').toBe(true);
  await settle(page);
}

const card = (page: Page, title: string) => page.locator('.kanban-card', { hasText: title });

test('a stage chosen as soon as the panel shows stays chosen', async ({ page }) => {
  await signIn(page, 'user-riley');
  const id = await create(page, `E2E early stage ${Date.now()}`);
  try {
    // Before the panel's first paint: a real choice can come that soon, but not every time.
    await page.evaluate(() => new MutationObserver((_, watch) => {
      const stage = document.querySelector<HTMLSelectElement>('dialog[open] #dr-stage');
      if (!stage) return;
      watch.disconnect();
      stage.value = 'accepted';
      stage.dispatchEvent(new Event('change', { bubbles: true }));
      document.body.dataset.chosen = 'yes';
    }).observe(document.body, { childList: true, subtree: true }));
    await page.evaluate((href) => {
      const a = document.createElement('a');
      a.href = href;
      document.body.append(a);
      a.click();
      a.remove();
    }, `/design?id=${id}`);
    await expect(page.locator('body[data-chosen]')).toHaveCount(1);
    const actions = page.locator('dialog[open] [data-designer-actions]');
    await expect(actions.getByRole('button', { name: 'Update request' })).toBeVisible();
    await expect(actions.getByLabel('Stage')).toHaveValue('accepted');
  } finally {
    await remove(page, id);
  }
});

for (const theme of THEMES) test(`a design request moves across the board (${theme})`, async ({ page }, info) => {
  await useTheme(page, theme);
  const errors = watchErrors(page);
  const title = `E2E poster ${info.project.name} ${Date.now()}`;
  const phone = info.project.name === 'phone';

  // Request from an event: the form arrives prefilled.
  await signIn(page, 'user-priya');
  await page.goto('/design?new=1&eventId=event-hack-night');
  await settle(page);
  const form = page.locator('dialog[open] [data-design-form]');
  await expect(form.getByLabel('Title')).toHaveValue('Hack Night promo');
  // Due a week before Hack Night (Nov 13, 2026, 6 PM Pacific), never before today, and none once
  // it has started. On the event day itself, before 6 PM, the due date is today.
  const today = new Intl.DateTimeFormat('en-CA', { timeZone: 'America/Los_Angeles' }).format(new Date());
  const started = Date.now() >= Date.parse('2026-11-13T18:00:00-08:00');
  await expect(form.getByLabel('Needed by')).toHaveValue(started ? '' : today > '2026-11-06' ? today : '2026-11-06');
  await form.getByLabel('Title').fill(title);
  await form.getByRole('radio', { name: 'Poster' }).check({ force: true });
  await form.getByLabel('Sizes').fill('A3 PDF');
  await form.getByRole('button', { name: 'Send request' }).click();
  const detail = page.locator('dialog[open] [data-design-detail]');
  await expect(detail).toHaveAttribute('data-stage', 'new');
  await expect(detail.getByText('Nobody yet')).toBeVisible();
  // Officers outside the design team get no designer actions.
  await expect(detail.locator('[data-designer-actions]')).toHaveCount(0);

  // The designer takes it and moves it to review (the ⋯ menu path on the board).
  await signIn(page, 'user-riley');
  await page.goto('/design?view=board');
  await settle(page);
  await card(page, title).getByRole('button', { name: `Actions for ${title}` }).click();
  await page.getByRole('menuitem', { name: 'Move to Accepted' }).click();
  // Accepted stays in To do, without the "Needs approval" chip, now with Riley as designer.
  await expect(lane(page, 'todo').locator('.kanban-card', { hasText: title })).toBeVisible();
  await expect(card(page, title).locator('.approval-chip')).toHaveCount(0);
  await expect(card(page, title)).toContainText('Riley Park');
  // Then via the drawer's Designer actions (the keyboard/touch path).
  await card(page, title).getByRole('link', { name: title }).click();
  const actions = page.locator('dialog[open] [data-designer-actions]');
  await actions.getByLabel('Stage').selectOption('in-review');
  await actions.getByRole('button', { name: 'Update request' }).click();
  await expect(page.locator('dialog[open] [data-design-detail]')).toHaveAttribute('data-stage', 'in-review');
  await expect(page.locator('dialog[open] [data-approval]')).toContainText('Waiting for Priya');
  await page.getByLabel('Add a comment').fill('Ready for your review.');
  await page.getByRole('button', { name: 'Post comment' }).click();
  await expect(page.locator('dialog[open] .timeline')).toContainText('Ready for your review.');

  // Only the requester approves: other permissions are no shortcut.
  await signIn(page, 'user-director');
  await page.goto('/design?view=list'); // every request in one table, whatever lane a phone shows
  await settle(page);
  await page.getByRole('link', { name: title }).first().click();
  await expect(page.locator('dialog[open] [data-design-detail]')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Approve this version' })).toHaveCount(0);

  // The requester asks for changes; the designer returns a revised version to review.
  await signIn(page, 'user-priya');
  await page.goto('/design?view=list'); // every request in one table, whatever lane a phone shows
  await settle(page);
  await page.getByRole('link', { name: title }).first().click();
  await page.getByRole('button', { name: 'Request changes' }).click();
  await expect(page.locator('dialog[open] [data-design-detail]')).toHaveAttribute('data-stage', 'in-progress');
  await signIn(page, 'user-riley');
  await page.goto('/design?view=board&lane=doing'); // phones show the Doing tab
  await settle(page);
  await card(page, title).getByRole('button', { name: `Actions for ${title}` }).click();
  await page.getByRole('menuitem', { name: 'Move to In review', exact: true }).click();
  await expect(lane(page, 'review')).toContainText(title);
  // The requester approves the revision; that delivers it.
  await signIn(page, 'user-priya');
  await page.goto('/design?view=list'); // every request in one table, whatever lane a phone shows
  await settle(page);
  await page.getByRole('link', { name: title }).first().click();
  await page.getByRole('button', { name: 'Approve this version' }).click();
  await expect(page.locator('dialog[open] [data-design-detail]')).toHaveAttribute('data-stage', 'delivered');
  await page.keyboard.press('Escape');
  await page.goto('/design?view=board');
  await settle(page);
  await expect(lane(page, 'done')).toContainText(title);

  if (phone) {
    // Phones open on the board, one lane at a time behind stage tabs.
    await page.goto('/design');
    await settle(page);
    await expect(page.getByRole('tab', { name: /To do/ })).toHaveAttribute('aria-selected', 'true');
    await page.getByRole('tab', { name: /Done/ }).click();
    await expect(lane(page, 'done').locator('.kanban-card', { hasText: title })).toBeVisible();
    await expect(lane(page, 'todo')).toBeHidden();
  }
  expect(errors).toEqual([]);
});

for (const theme of THEMES) {
  test(`design board renders without overflow (${theme})`, async ({ page }, info) => {
    await useTheme(page, theme);
    const errors = watchErrors(page);
    await signIn(page, 'user-riley');
    for (const view of ['board', 'list', 'mine']) {
      await page.goto(`/design?view=${view}`);
      await settle(page);
      expect(await overflow(page)).toEqual([]);
      await page.screenshot({ path: `test-results/design-${view}-${info.project.name}-${theme}.png`, fullPage: true });
    }
    await page.goto('/design?id=design-kickoff-recap');
    await settle(page);
    await expect(page.locator('dialog[open] [data-design-detail]')).toBeVisible();
    expect(errors).toEqual([]);
  });
}

/** An ISO start `days` from now at 6 PM Pacific-ish (an offset string; the server keeps it as given). */
const inDays = (days: number) => {
  const d = new Date(Date.now() + days * 86_400_000);
  return `${d.toISOString().slice(0, 10)}T18:00:00-08:00`;
};

test('upcoming events show their design needs on the Design page', async ({ page }, info) => {
  const errors = watchErrors(page);
  const name = `E2E rail ${info.project.name} ${Date.now()}`;
  await signIn(page, 'user-priya');
  const made = await page.request.post('/api/events', {
    data: { name, startsAt: inDays(9), hostUserId: 'user-priya', hostTeamIds: ['team-events'] },
  });
  expect(made.ok()).toBe(true);
  const eventId = (await made.json()).event.id as string;
  try {
    await page.goto('/design');
    await settle(page);
    const rail = page.locator('[data-rail]');
    await expect(rail.getByRole('heading', { name: /Upcoming events/ })).toBeVisible();
    // Hack Night (seeded) already has an open poster request.
    const hack = railRow(page, 'event-hack-night');
    if (await hack.count()) await expect(hack.locator('[data-indicator]')).toHaveAttribute('data-indicator', 'requested');

    // Priya hosts the new draft, so she may rule it out; then bring it back.
    const tile = railRow(page, eventId);
    await expect(tile.locator('[data-indicator]')).toHaveText('Needs design');
    await railMore(page, tile, 'Mark not needed');
    await expect(tile.locator('[data-indicator]')).toHaveText('Not needed');
    await tile.getByRole('button', { name: 'Needs design' }).click();
    await expect(tile.locator('[data-indicator]')).toHaveText('Needs design');

    // One click opens the request prefilled from the event.
    await tile.getByRole('button', { name: 'Request design' }).click();
    const form = page.locator('dialog[open] [data-design-form]');
    await expect(form.getByLabel('Title')).toHaveValue(`${name} promo`);
    await form.getByRole('button', { name: 'Send request' }).click();
    const createdDetail = page.locator('[data-design-detail]');
    await expect(createdDetail).toBeVisible();
    const requestId = await createdDetail.getAttribute('data-design-detail');
    await page.keyboard.press('Escape');
    await expect(tile.locator('[data-indicator]')).toHaveAttribute('data-indicator', 'requested');
    await railMore(page, tile, 'Request another');
    await expect(form.getByLabel('Title')).toHaveValue(`${name} promo`);
    await expect(form.getByLabel('Event or program')).toHaveValue(eventId);
    await page.keyboard.press('Escape');
    await remove(page, requestId!);

    // The editor carries the same switch.
    await page.goto(`/events?edit=${eventId}`);
    await settle(page);
    await openFold(openDialog(page), /^Design request/);
    const toggle = page.locator('[data-design-need]').getByLabel('Needs design');
    await expect(toggle).toBeChecked();
    await expect(toggle).toBeEnabled();
  } finally {
    await page.request.delete(`/api/events/${eventId}`);
  }
  expect(errors).toEqual([]);
});

test('board filters, My work and an actions menu that is not clipped', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page, 'user-riley');
  await page.goto('/design?view=board');
  await settle(page);
  const all = await page.locator('[data-board] .kanban-card:visible').count();
  await openFilters(page);
  await page.locator('[data-filter="unassigned"]').click();
  await expect(page).toHaveURL(/filter=unassigned/);
  await expect(page.locator('[data-filter="unassigned"]')).toHaveAttribute('aria-pressed', 'true');
  const unassigned = await page.locator('[data-board] .kanban-card:visible, [data-state="filtered"]').count();
  expect(unassigned).toBeLessThanOrEqual(all);
  for (const c of await page.locator('[data-board] .kanban-card:visible').all()) await expect(c.locator('.kanban-card-foot .avatar-empty')).toBeVisible();
  await page.locator('[data-filter="all"]').click();

  // The ⋯ actions menu floats above the board instead of being cut off by its scroller.
  const first = page.locator('[data-board] .kanban-card:visible').first();
  await first.getByRole('button', { name: /^Actions for / }).click();
  const menu = page.getByRole('menu');
  await expect(menu).toBeVisible();
  const box = (await menu.boundingBox())!;
  const vp = page.viewportSize()!;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(vp.width);
  await page.keyboard.press('Escape');

  await page.locator('[data-view="mine"]').click();
  await expect(page.locator('[data-mywork]')).toBeVisible();
  await expect(page.locator('[data-mywork-section="assigned"]')).toBeVisible();
  await expect(page.locator('[data-mywork-section="unassigned"]')).toBeVisible();
  expect(await overflow(page)).toEqual([]);
  expect(errors).toEqual([]);
});
