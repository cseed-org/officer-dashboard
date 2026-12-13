import { expect, test, type Page } from '@playwright/test';
import { openFilters, overflow, railMore, railRow, settle, THEMES, useTheme, watchErrors, devSignIn, ownerLoginAvailable } from './helpers';

async function login(page: Page, account: string) {
  test.skip(account === 'owner' && !ownerLoginAvailable, 'Requires local owner sign-in');
  await devSignIn(page, account === 'owner' ? { as: 'owner' } : { user: account }, '/design');
  await settle(page);
}
async function create(page: Page, title: string) {
  const response = await page.request.post('/api/design-requests', { data: { title, type: 'poster', brief: 'A clear brief for the design team.' } });
  expect(response.ok()).toBe(true);
  return (await response.json()).request.id as string;
}

const lane = (page: Page, l: 'todo' | 'doing' | 'review' | 'done') => page.locator(`.lane[data-lane="${l}"]`);
/** On phones only the chosen lane shows: open its tab first. */
async function showLane(page: Page, l: 'todo' | 'doing' | 'review' | 'done') {
  const tab = page.locator(`.board-tab[data-lane="${l}"]`);
  if (await tab.isVisible()) await tab.click();
}

for (const account of ['owner', 'user-riley']) {
  test(`${account} moves unassigned requests by menu, keyboard and pointer`, async ({ page }, info) => {
    await login(page, account);
    const title = `${account} moves ${info.project.name} ${Date.now()}`;
    const id = await create(page, title);
    try {
      await page.goto('/design?view=board');
      await settle(page);
      const card = page.locator(`[data-request="${id}"]`);
      // New sits in To do with the "New" mark; accepting it keeps it in To do.
      await expect(card.locator('.approval-chip')).toHaveText('New, needs approval');
      await card.getByRole('button', { name: `Actions for ${title}` }).click();
      await page.getByRole('menuitem', { name: 'Move to Accepted', exact: true }).click();
      await expect(page.locator('.design-toast')).toContainText(`“${title}” moved to Accepted`);
      await expect(lane(page, 'todo')).toContainText(title);
      await expect(card.locator('.approval-chip')).toHaveCount(0);
      await expect(page.locator('[data-board]')).toHaveAttribute('aria-busy', 'false');
      // Keyboard: Space picks up, arrows choose an allowed lane, Space drops.
      await card.focus();
      await page.keyboard.press('Space');
      await expect(lane(page, 'done')).toHaveAttribute('data-drop-allowed', String(account === 'owner'));
      await expect(lane(page, 'doing')).toHaveAttribute('data-drop-allowed', 'true');
      if (account !== 'owner') await expect(lane(page, 'done')).toHaveClass(/is-unavailable/);
      await page.keyboard.press('ArrowRight'); // Doing
      const keyboardMove = page.waitForResponse(r => r.url().endsWith(`/api/design-requests/${id}/move`) && r.request().method() === 'POST');
      await page.keyboard.press('Space');
      expect((await keyboardMove).ok()).toBe(true);
      await expect(lane(page, 'doing')).toContainText(title);
      // Undo puts it back in To do.
      await expect(page.locator('.design-toast')).toContainText('moved to Doing');
      await page.locator('.design-toast').getByRole('button', { name: 'Undo' }).click();
      await expect(lane(page, 'todo')).toContainText(title);
      await expect(page.locator('[data-board]')).toHaveAttribute('aria-busy', 'false');
      // Pointer capture on the grip supports touch too (and drops on a phone's lane tab).
      // On a phone the message about the last move covers the third card until it goes.
      await expect(page.locator('.design-toast')).toHaveCount(0);
      await showLane(page, 'todo');
      const grip = card.getByRole('button', { name: `Drag ${title}`, exact: true });
      await expect(grip).toBeEnabled();
      await grip.scrollIntoViewIfNeeded();
      const handle = (await grip.boundingBox())!;
      await page.mouse.move(handle.x + handle.width / 2, handle.y + handle.height / 2);
      await page.mouse.down();
      const tab = page.locator('.board-tab[data-lane="review"]');
      const target = (await tab.isVisible()) ? tab : lane(page, 'review');
      await target.scrollIntoViewIfNeeded();
      const box = (await target.boundingBox())!;
      await page.mouse.move(box.x + box.width / 2, box.y + Math.min(35, box.height / 2), { steps: 12 });
      await page.mouse.up();
      await expect(lane(page, 'review')).toContainText(title);
      if (account === 'owner') {
        await showLane(page, 'review');
        await card.getByRole('button', { name: `Actions for ${title}` }).click();
        page.once('dialog', (dialog) => dialog.dismiss());
        await page.getByRole('menuitem', { name: 'Move to Delivered', exact: true }).click();
        await expect(lane(page, 'review')).toContainText(title);
        await card.getByRole('button', { name: `Actions for ${title}` }).click();
        page.once('dialog', (dialog) => dialog.accept());
        await page.getByRole('menuitem', { name: 'Move to Delivered', exact: true }).click();
        await expect(lane(page, 'done')).toContainText(title);
        // The Done moment: a burst on the lane (motion allowed) and a toast.
        await expect(page.locator('[data-confetti]').first()).toBeAttached();
        await expect(page.locator('.design-toast')).toContainText('delivered');
      }
      if (info.project.name === 'desktop' && account === 'user-riley') {
        const nativeMove = page.waitForResponse(r => r.url().endsWith(`/api/design-requests/${id}/move`) && r.request().method() === 'POST');
        await expect(page.locator('[data-board]')).toHaveAttribute('aria-busy', 'false');
        await card.dragTo(lane(page, 'todo'), { targetPosition: { x: 60, y: 25 } });
        expect((await nativeMove).ok()).toBe(true);
        // Dropping in To do from later work sets Accepted.
        await expect.poll(async () => (await (await page.request.get(`/api/design-requests/${id}`)).json()).request.stage).toBe('accepted');
      }
    } finally {
      const path = `/api/design-requests/${id}`;
      if (account === 'user-riley' && (await (await page.request.get(path)).json()).request.stage !== 'new') {
        expect((await page.request.post(path + '/move', { data: { stage: 'new' } })).ok()).toBe(true);
      }
      expect((await page.request.delete(path)).ok()).toBe(true);
    }
  });
}

test('a failed optimistic move rolls back with a visible error', async ({ page }) => {
  await login(page, 'user-riley');
  const id = await create(page, `Rollback ${Date.now()}`);
  await page.goto('/design?view=board');
  await settle(page);
  await page.route(`**/api/design-requests/${id}/move`, route => route.fulfill({ status: 403, contentType: 'application/json', body: JSON.stringify({ error: { code: 'forbidden', message: 'Permission changed' } }) }));
  await page.locator(`[data-request="${id}"]`).getByRole('button', { name: /^Actions for / }).click();
  await page.getByRole('menuitem', { name: 'Move to Accepted', exact: true }).click();
  await expect(page.locator('.toast')).toContainText('Permission changed');
  await expect(page.locator(`.lane[data-lane="todo"] [data-request="${id}"]`)).toContainText('Rollback');
  await page.request.delete(`/api/design-requests/${id}`);
});

for (const theme of THEMES) {
  for (const who of ['owner', 'user-director', 'user-ava', 'user-riley', 'user-priya']) {
    test(`design flows ${who} ${theme}`, async ({ page }, info) => {
      const errors = watchErrors(page);
      await useTheme(page, theme);
      await login(page, who);
      const title = `QA ${who} ${theme} ${info.project.name} ${Date.now()}`;
      await page.goto('/design?new=1');
      await settle(page);
      const form = page.locator('[data-design-form]');
      const heights = await form.locator('#dr-title, #dr-link, #dr-due, #dr-formats').evaluateAll(els => els.map(el => el.getBoundingClientRect().height));
      expect(Math.max(...heights) - Math.min(...heights)).toBeLessThan(1);
      await form.getByLabel('Title', { exact: true }).fill(title);
      await form.getByLabel('Brief', { exact: true }).fill('Include date, place and RSVP.');
      await page.screenshot({ path: `test-results/design-form-${who}-${info.project.name}-${theme}.png`, fullPage: true });
      await form.getByRole('button', { name: 'Send request' }).click();
      const detail = page.locator('[data-design-detail]');
      await expect(detail).toBeVisible();
      const id = await detail.getAttribute('data-design-detail');
      expect(id).toBeTruthy();
      await detail.getByRole('button', { name: 'Edit request', exact: true }).click();
      await form.getByLabel('Sizes').fill('A3 PDF');
      await form.getByRole('button', { name: 'Save changes' }).click();
      await expect(detail).toContainText('A3 PDF');
      await detail.getByLabel('Add a comment').fill('Please use our logo.');
      await detail.getByRole('button', { name: 'Post comment' }).click();
      await expect(detail.locator('.timeline')).toContainText('Please use our logo.');
      const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=', 'base64');
      if (await detail.locator('#dr-upload-kind').count()) await detail.locator('#dr-upload-kind').selectOption('reference');
      await detail.locator('#dr-upload-file').setInputFiles({ name: 'logo.png', mimeType: 'image/png', buffer: png });
      await expect(detail.getByRole('link', { name: 'logo.png' })).toBeVisible();
      if (who === 'user-ava' || who === 'user-priya') await expect(detail).toContainText('Only designers and owners can move requests');
      if (who === 'owner' || who === 'user-riley') {
        const actions = detail.locator('[data-designer-actions]');
        if (who === 'owner') {
          await actions.getByLabel('Stage', { exact: true }).selectOption('accepted');
          await actions.getByRole('button', { name: 'Update request' }).click();
          await expect(detail).toHaveAttribute('data-stage', 'accepted');
          await expect(actions.getByLabel('Designer', { exact: true })).toHaveValue('');
          await actions.getByLabel('Stage', { exact: true }).selectOption('new');
          await actions.getByRole('button', { name: 'Update request' }).click();
          await expect(detail).toHaveAttribute('data-stage', 'new');
        }
        await actions.getByLabel('Designer', { exact: true }).selectOption('user-riley');
        await actions.getByRole('button', { name: 'Update request' }).click();
        await expect(detail).toContainText('Riley Park');
        await actions.getByLabel('Stage', { exact: true }).selectOption('in-review');
        await actions.getByRole('button', { name: 'Update request' }).click();
        await expect(detail).toHaveAttribute('data-stage', 'in-review');
        await detail.locator('#dr-upload-kind').selectOption('review');
        await detail.locator('#dr-upload-file').setInputFiles({ name: 'review.png', mimeType: 'image/png', buffer: png });
        await expect(detail.getByRole('link', { name: 'review.png' })).toBeVisible();
        await detail.getByRole('button', { name: 'Request changes', exact: true }).click();
        await expect(detail).toHaveAttribute('data-stage', 'in-progress');
        await actions.getByLabel('Stage', { exact: true }).selectOption('in-review');
        await actions.getByRole('button', { name: 'Update request' }).click();
        await detail.getByRole('button', { name: 'Approve this version', exact: true }).click();
        await expect(detail).toHaveAttribute('data-stage', 'delivered');
        await detail.locator('#dr-upload-file').setInputFiles({ name: 'final.png', mimeType: 'image/png', buffer: png });
        await expect(detail.getByRole('link', { name: 'final.png' })).toBeVisible();
        await actions.getByLabel('Stage', { exact: true }).selectOption('in-progress');
        await actions.getByRole('button', { name: 'Update request' }).click();
        await actions.getByLabel('Stage', { exact: true }).selectOption('new');
        await actions.getByRole('button', { name: 'Update request' }).click();
        await expect(detail).toHaveAttribute('data-stage', 'new');
      }
      await page.screenshot({ path: `test-results/design-detail-${who}-${info.project.name}-${theme}.png`, fullPage: true });
      page.once('dialog', d => d.accept());
      await detail.getByRole('button', { name: 'Withdraw request' }).click();
      await expect(detail).toHaveCount(0);
      const meId = ((await (await page.request.get('/api/me')).json()) as { user: { id: string } }).user.id;
      const eventResponse = await page.request.post('/api/events', { data: { name: `${title} event`, hostTeamIds: ['team-events'], startsAt: new Date(Date.now() + 9 * 86400000).toISOString(), hostUserId: meId } });
      expect(eventResponse.ok()).toBe(true);
      const eventId = (await eventResponse.json()).event.id;
      await page.goto('/design?view=board');
      await settle(page);
      const tile = railRow(page, eventId);
      await railMore(page, tile, 'Mark not needed');
      await expect(tile.locator('[data-indicator]')).toHaveText('Not needed');
      await tile.getByRole('button', { name: 'Needs design' }).click();
      await tile.getByRole('button', { name: 'Request design' }).click();
      await expect(form.getByLabel('Title', { exact: true })).toHaveValue(`${title} event promo`);
      await form.getByRole('button', { name: 'Send request' }).click();
      await expect(detail).toBeVisible();
      const linkedId = await detail.getAttribute('data-design-detail');
      await page.keyboard.press('Escape');
      await railMore(page, tile, 'Request another');
      await expect(form.getByLabel('Event or program')).toHaveValue(eventId);
      await page.keyboard.press('Escape');
      await page.request.delete(`/api/design-requests/${linkedId}`);
      await page.request.delete(`/api/events/${eventId}`);
      if (who === 'user-ava') {
        await page.locator('.kanban-card:visible').first().getByRole('button', { name: /^Actions for / }).click();
        await expect(page.getByRole('menuitem', { name: 'Only designers and owners can move requests' })).toHaveAttribute('aria-disabled', 'true');
        await page.keyboard.press('Escape');
      }
      await openFilters(page);
      for (const filter of ['mine', 'unassigned', 'due', 'all']) {
        await page.locator(`[data-filter="${filter}"]`).click();
        await expect(page.locator(`[data-filter="${filter}"]`)).toHaveAttribute('aria-pressed', 'true');
      }
      await page.locator('[data-type-filter]').selectOption('social');
      await page.locator('[data-type-filter]').selectOption('');
      for (const view of ['board', 'list', 'mine']) {
        await page.locator(`[data-view="${view}"]`).click();
        expect(await overflow(page)).toEqual([]);
        await page.screenshot({ path: `test-results/design-${view}-${who}-${info.project.name}-${theme}.png`, fullPage: true });
      }
      expect(errors).toEqual([]);
    });
  }
}
