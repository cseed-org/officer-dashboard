import { expect, test, type Page } from '@playwright/test';
import { answer, devLogin, devLoginOwner, discordId, openFilters, overflow, ownerLoginAvailable, settle, watchErrors } from './helpers';

/** Admin flows (adopted from the integration QA run). Each run adds an officer and a revoked token. */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'creates records; one viewport is enough'));
const stamp = () => Date.now().toString(36);
/** Every write to an address under `path` from here on: its method, id and body. */
function writes(page: Page, path: string) {
  const sent: unknown[] = [];
  page.on('request', (r) => {
    const at = new URL(r.url()).pathname;
    if (r.method() !== 'GET' && at.startsWith(path)) sent.push([r.method(), at.slice(path.length), r.postDataJSON()]);
  });
  return sent;
}

test('admin: add an officer in the drawer, deactivate and reactivate them', async ({ page }) => {
  const errors = watchErrors(page);
  // The owner sees the full menu (co-owner too); keyed test servers use the coordinator.
  if (ownerLoginAvailable) await devLoginOwner(page);
  else await devLogin(page, 'coordinator');
  await page.goto('/settings#accounts');
  await settle(page);
  await expect(page.locator('[data-officer-count]')).toContainText(/active officers?/);

  await page.locator('[data-admin-create]').click();
  const drawer = page.locator('#add-officer[open]');
  await expect(drawer.getByRole('heading', { name: 'add an officer' })).toBeVisible();
  const name = `agent-e2e officer ${stamp()}`;
  const id = discordId();
  // Empty submit: the first field is flagged and focused.
  await drawer.getByRole('button', { name: 'add officer' }).click();
  await expect(drawer.getByLabel('Discord user id')).toBeFocused();
  await drawer.getByLabel('Discord user id').fill(id);
  await drawer.getByLabel('Name (required)', { exact: true }).fill(name);
  // A team is required: the new account goes through setup like an invitee.
  await drawer.getByRole('button', { name: 'add officer' }).click();
  await expect(drawer.locator('#au-subteam input[type=checkbox]').first()).toBeFocused();
  await drawer.locator('#au-subteam').getByLabel('Events', { exact: true }).check();
  await drawer.getByLabel('title').fill('QA');
  await drawer.locator('#au-school').fill(`officer-${stamp()}@uw.edu`);
  // One column at the standard control height.
  const heights = await drawer.locator('.input').evaluateAll((els) => els.map((el) => Math.round(el.getBoundingClientRect().height)));
  expect(new Set(heights)).toEqual(new Set([36]));
  await drawer.getByRole('button', { name: 'add officer' }).click();
  await expect(drawer).toHaveCount(0);
  await expect(page.getByText(`${name} can now sign in with Discord.`)).toBeVisible();

  const row = page.locator(`li[data-officer="${name}"]`);
  await expect(row).toBeVisible();

  // Deactivate from the ⋯ menu (keyboard), then it is hidden until "show deactivated".
  await row.getByRole('button', { name: `Actions for ${name}` }).click();
  await expect(page.getByRole('menuitem', { name: 'Copy Discord ID' })).toBeFocused();
  await expect(page.getByRole('menuitem', { name: 'Make co-owner' })).toHaveCount(ownerLoginAvailable ? 1 : 0);
  await page.keyboard.press('ArrowUp');
  await expect(page.getByRole('menuitem', { name: 'deactivate' })).toBeFocused();
  await page.keyboard.press('Enter');
  const { users } = await (await page.request.get('/api/admin/users')).json();
  const officer = users.find((u: { discordId: string }) => u.discordId === id).id;
  const sent = writes(page, '/api/admin/users/');
  await answer(page, false);
  expect(sent).toEqual([]);
  await row.getByRole('button', { name: `Actions for ${name}` }).click();
  await page.getByRole('menuitem', { name: 'deactivate' }).click();
  await answer(page);
  await expect(page.getByText(`${name} is deactivated and signed out.`)).toBeVisible();
  expect(sent).toEqual([['PATCH', officer, { active: false }]]);
  await expect(row).toHaveCount(0);
  await page.getByLabel('show deactivated').check();
  await expect(row).toHaveClass(/is-inactive/);
  await row.getByRole('button', { name: `Actions for ${name}` }).click();
  await page.getByRole('menuitem', { name: 'reactivate' }).click();
  await answer(page, false);
  expect(sent).toHaveLength(1);
  await row.getByRole('button', { name: `Actions for ${name}` }).click();
  await page.getByRole('menuitem', { name: 'reactivate' }).click();
  await answer(page);
  await expect(page.getByText(`${name} is active again.`)).toBeVisible();
  expect(sent.slice(1)).toEqual([['PATCH', officer, { active: true }]]);
  expect(await overflow(page)).toEqual([]);
  expect(errors).toEqual([]);
});

test('admin: create a service token in the drawer, see the secret once, revoke it from its row', async ({ page }) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  await page.goto('/settings#service-tokens');
  await settle(page);
  await page.locator('[data-admin-create]').click();
  const drawer = page.locator('#create-token[open]');
  const name = `agent-e2e token ${stamp()}`;
  await drawer.getByLabel('Name', { exact: true }).fill(name);
  await drawer.getByRole('checkbox', { name: /ingest:luma/ }).check();
  await drawer.getByRole('button', { name: 'create token' }).click();
  await expect(drawer).toHaveCount(0);
  const secret = page.locator('[data-secret]');
  await expect(secret).toBeVisible();
  expect(((await secret.textContent()) ?? '').trim().length).toBeGreaterThan(20);
  await expect(page.getByRole('heading', { name: `copy “${name}” now` })).toBeFocused();
  const row = page.locator(`li[data-token="${name}"]`);
  await expect(row.locator('.dot-label')).toContainText('ingest:luma');
  const { tokens } = await (await page.request.get('/api/admin/tokens')).json();
  const sent = writes(page, '/api/admin/tokens/');
  await row.getByRole('button', { name: `Revoke ${name}` }).click();
  await answer(page, false);
  expect(sent).toEqual([]);
  await expect(secret).toBeVisible();
  await row.getByRole('button', { name: `Revoke ${name}` }).click();
  await answer(page);
  await expect(row.getByText('Revoked')).toBeVisible();
  expect(sent).toEqual([['DELETE', tokens.find((t: { name: string }) => t.name === name).id, null]]);
  // A revoked token's secret leaves the screen.
  await expect(page.locator('[data-secret]')).toHaveCount(0);
  expect(errors).toEqual([]);
});

test('admin: audit log rows filter by actor, action and date', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/settings#audit-log');
  await settle(page);
  const rows = page.locator('.audit-row');
  await expect(rows.first()).toBeVisible();
  const count = page.locator('[data-audit-count]');
  await expect(count).toContainText('most recent');
  const total = Number.parseInt((await count.textContent())!, 10);
  const lines = await rows.count();
  // Every entry is in a line; one that says how often holds several.
  const held = await rows.evaluateAll((els) => els.reduce((n, el) => n + Number((el as HTMLElement).dataset.auditTimes), 0));
  expect(held).toBe(total);
  // One line each: who, what in plain words and the clock time. The exact time and the server's name for the action are on hover.
  await expect(page.locator('[data-audit-day] h3').first()).toHaveText(/^(Today|Yesterday|\w{3} \d{1,2}, \d{4})$/);
  await expect(rows.first().locator('time')).toHaveText(/^\d{1,2}:\d{2}\s[AP]M$/);
  await expect(rows.first().locator('time')).toHaveAttribute('title', /\d{4}/);
  const action = (await rows.first().getAttribute('data-action'))!;
  await expect(rows.first()).toHaveAttribute('title', new RegExp(`^${action.replaceAll('.', '\\.')}`));
  await expect(rows.first()).not.toContainText(action);
  // The filter has the lines' words, and no codes.
  const choices = await page.locator('#audit-action option').allTextContents();
  for (const c of choices) expect(c).toMatch(/^[A-Z][^_]*$/);
  expect(choices.join('|')).not.toMatch(/\w\.\w/);
  await openFilters(page);
  await page.locator('#audit-action').selectOption(await page.locator('#audit-action option').nth(1).getAttribute('value'));
  await expect(count).toContainText(`of ${total} loaded`);
  await page.locator('#audit-action').selectOption('');
  const actor = (await page.locator('#audit-actor option').nth(1).textContent())!.trim();
  await page.locator('#audit-actor').selectOption(actor);
  await expect(count).toContainText(`of ${total} loaded`);
  for (const t of await rows.locator('.sl-l > b').allTextContents()) expect(t).toBe(actor);
  await page.locator('#audit-since').fill('2099-01-01');
  await expect(page.getByText('No entries match')).toBeVisible();
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await expect(rows).toHaveCount(lines);
});

test('admin: the same change several times in a row is one line that opens', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const at = (minute: number) => new Date(Date.UTC(2026, 10, 12, 20) - minute * 60_000).toISOString();
  const entry = (id: string, over = {}) => ({
    id, actor: { id: 'u1', name: 'Priya Shah', avatarUrl: null }, actorTokenName: null, actorAgentName: null, action: 'prefs.updated',
    entityType: 'user', entityId: 'u1', before: null, after: null, createdAt: at(Number(id)), ...over,
  });
  const message = { action: 'discord_message.updated', entityType: 'discord_message', entityId: 'request.held', after: { name: 'Purchase held', enabled: false } };
  await page.route('**/api/admin/audit?*', (r) => r.fulfill({ json: { items: [entry('1', { before: { timezone: null }, after: { timezone: 'America/New_York' } }), entry('2'), entry('3'), entry('4', message), entry('5')], nextCursor: null } }));
  await page.goto('/settings#audit-log');
  await settle(page);
  const rows = page.locator('.audit-row');
  await expect(page.locator('[data-audit-count]')).toHaveText(/^5 most recent entries/);
  await expect(rows.locator('.sl-l')).toHaveText([/^Priya Shah changed their preferences · 3 times$/, /^Priya Shah changed the Discord message “Purchase held”$/, /^Priya Shah changed their preferences$/]);
  const more = rows.first().getByRole('button', { name: '3 times' });
  await expect(more).toHaveAttribute('aria-expanded', 'false');
  await more.focus();
  await page.keyboard.press('Enter');
  await expect(more).toHaveAttribute('aria-expanded', 'true');
  const each = rows.first().getByRole('list').getByRole('listitem');
  // Each line says what changed, when the entry holds it.
  await expect(each.locator('span')).toHaveText(['Time zone', 'changed their preferences', 'changed their preferences']);
  for (const [i, e] of (await each.all()).entries()) await expect(e.locator('time')).toHaveAttribute('datetime', at(i + 1));
  // Under the sentence, not beside it. The count's own box has room to tap around it.
  const line = (await rows.first().locator('.sl-m').boundingBox())!;
  const first = (await each.first().boundingBox())!;
  expect(first.y).toBeGreaterThanOrEqual(line.y + line.height);
  expect(first.width).toBeGreaterThan((await rows.first().boundingBox())!.width * 0.8);
  await page.keyboard.press('Enter');
  await expect(each).toHaveCount(0);
});

test('accounts: the Discord ID is in the search and the row menu, not on the row', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (text: string) => { (window as any).copied = text; } } });
  });
  await devLogin(page, 'coordinator');
  const { users } = await (await page.request.get('/api/admin/users')).json();
  await page.goto('/settings#accounts');
  const list = page.locator('[data-officers]');
  await expect(list).toBeVisible();
  const shown = await list.innerText();
  expect(users.filter((u: { discordId: string }) => shown.includes(u.discordId))).toEqual([]);
  // Own row included.
  for (const u of users.filter((x: { active: boolean }) => x.active).slice(0, 3)) {
    await page.locator('#officer-search').fill(u.discordId);
    await expect(list.locator('[data-officer]')).toHaveCount(1);
    await list.getByRole('button', { name: `Actions for ${u.name}` }).click();
    await page.getByRole('menuitem', { name: 'Copy Discord ID' }).click();
    await expect.poll(() => page.evaluate(() => (window as any).copied)).toBe(u.discordId);
    await expect(page.locator('[data-accounts]').getByRole('status').filter({ hasText: `Copied ${u.name}’s Discord ID.` })).toBeVisible();
  }
});
