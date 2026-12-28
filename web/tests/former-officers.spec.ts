import { expect, test, type Page } from '@playwright/test';
import { answer, devLogin, overflow, question, settle } from './helpers';

/** Making someone a former officer, and an officer again, on the Manage tab and in Settings › Accounts. */
const MARCUS = '/api/officers/user-marcus';
type Seen = { active: boolean; title: string | null; schoolEmail: string | null; subteams: { id: string }[]; former?: unknown };
const marcus = async (page: Page) => (await (await page.request.get(MARCUS)).json()).officer as Seen;
const profile = (page: Page) => page.locator('#profile');

async function manage(page: Page) {
  await page.goto('/officers?person=user-marcus');
  await settle(page);
  await profile(page).getByRole('tab', { name: 'Manage' }).click();
}

let before: Seen;
test.beforeEach(async ({ page }) => {
  await devLogin(page, 'coordinator');
  before = await marcus(page);
  // Coming back needs a school email.
  if (!before.schoolEmail) expect((await page.request.patch('/api/admin/users/user-marcus', { data: { schoolEmail: 'marcus.former@example.org' } })).ok()).toBe(true);
});
test.afterEach(async ({ page }) => {
  if (!before) return;
  if ((await marcus(page)).former) await page.request.post(`${MARCUS}/make-officer`, { data: { subteamIds: before.subteams.map((t) => t.id) } });
  await page.request.patch(MARCUS, { data: { title: before.title, subteamIds: before.subteams.map((t) => t.id) } });
  await page.request.patch('/api/admin/users/user-marcus', { data: { schoolEmail: before.schoolEmail } });
});

test('unticking the last team offers a former officer, and Make officer again brings them back', async ({ page }) => {
  await manage(page);
  const edit = page.locator('[data-officer-edit]');
  await expect(edit.locator('[data-make-former]')).toHaveCount(0);
  await edit.getByLabel('Title').fill('Treasurer 2026');
  await edit.getByLabel('Operations', { exact: true }).uncheck();
  await expect(edit.getByRole('button', { name: 'Save changes' })).toHaveCount(0);
  await edit.locator('[data-make-former]').click();
  // The question names the counts, however fast the click was.
  await expect(question(page)).toContainText(/\d open (design request|purchase)|no open design requests or purchases/);
  expect(await overflow(page)).toEqual([]);
  const said = await answer(page);
  expect(said).toContain('They leave Operations.');
  expect(said).toContain('connected agents and service tokens stop working');

  const section = page.locator('[data-former-officer]');
  await expect(section).toContainText('They were on Operations.');
  // Nobody signs in to an account that is off.
  await expect(profile(page).locator('[data-drawer-sign-in-uses]')).toContainText('Would sign in with');
  expect(said).toContain('An officer with the right permissions can bring them back with at least one team.');
  // The typed title was neither saved nor lost.
  expect(said).toContain('What you typed in the other fields isn’t saved with this.');
  await expect(edit.getByRole('checkbox')).toHaveCount(0);
  await expect(edit.getByLabel('Title')).toHaveValue('Treasurer 2026');
  expect((await marcus(page)).title).toBe(before.title);
  await edit.getByRole('button', { name: 'Save changes' }).click();
  await expect(edit).toContainText('Saved ✓');
  await expect(profile(page).getByRole('button', { name: /activate officer/ })).toHaveCount(0);
  expect(await marcus(page)).toMatchObject({ active: false, title: 'Treasurer 2026', subteams: [] });

  // Settings can't turn the account on, and says who can.
  await page.goto('/settings#accounts');
  await settle(page);
  await page.getByLabel('Show deactivated').check();
  const row = page.locator('li[data-officer="Marcus Chen"]');
  await expect(row).toContainText('Former officer');
  await row.getByRole('button', { name: /actions|more/i }).click();
  await page.getByRole('menuitem', { name: 'Reactivate' }).click();
  await expect(page.getByText('Marcus Chen is a former officer, so their account can’t be turned on here.')).toBeVisible();
  expect((await page.request.patch('/api/admin/users/user-marcus', { data: { active: true } })).status()).toBe(409);

  await manage(page);
  await expect(section.getByLabel('Operations', { exact: true })).toBeChecked();
  await section.locator('[data-make-again]').click();
  expect(await answer(page)).toContain('Ownership, connected agents and service tokens don’t come back.');
  await expect(section).toHaveCount(0);
  await expect(edit.getByLabel('Operations', { exact: true })).toBeChecked();
  await expect(profile(page).locator('[data-drawer-sign-in-uses]')).toContainText('Signs in with');
  const back = await marcus(page);
  expect(back).toMatchObject({ active: true, subteams: before.subteams });
  expect(back.former).toBeUndefined();
});

test('the question is refused when their teams changed since it was asked', async ({ page }) => {
  await manage(page);
  await page.locator('[data-make-former]').click();
  await expect(question(page)).toBeVisible();
  expect((await page.request.patch(MARCUS, { data: { subteamIds: ['team-operations', 'team-build'] } })).ok()).toBe(true);
  await question(page).locator('[data-confirm-go]').click();
  await expect(question(page).getByRole('alert')).toContainText('changed since you looked');
  expect(await marcus(page)).toMatchObject({ active: true });
});

test('the question names the bots that stop, when they made a key a bot uses', async ({ page }) => {
  await page.route(`**${MARCUS}/activity`, async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), stopsBots: ['dobby', 'public'] } });
  });
  await manage(page);
  await page.locator('[data-make-former]').click();
  await expect(question(page)).toContainText('Dobby and the Discord bot stop working at once, because they use a key that Marcus Chen made.');
  expect(await overflow(page)).toEqual([]);
  await question(page).locator('[data-confirm-no]').click();
  await profile(page).getByRole('button', { name: 'Deactivate officer' }).click();
  await expect(question(page)).toContainText('Dobby and the Discord bot stop working at once');
  await question(page).locator('[data-confirm-no]').click();
  await page.goto('/settings#accounts');
  await settle(page);
  await page.getByRole('button', { name: 'Actions for Marcus Chen' }).click();
  await page.getByRole('menuitem', { name: 'Deactivate', exact: true }).click();
  await expect(question(page)).toContainText('Dobby and the Discord bot stop working at once');
});

test('a failed activity check is visible before turning an account off', async ({ page }) => {
  await page.route(`**${MARCUS}/activity`, (route) => route.fulfill({ status: 503 }));
  await manage(page);
  await page.locator('[data-make-former]').click();
  await expect(question(page)).toContainText("Couldn't check whether a bot uses a key of theirs.");
});

test('Accounts shows the pending bot check and explains a failed lookup', async ({ page }) => {
  await page.goto('/settings#accounts');
  await settle(page);
  let release!: () => void;
  const pending = new Promise<void>((resolve) => { release = resolve; });
  await page.route(`**${MARCUS}/activity`, async (route) => {
    await pending;
    await route.fulfill({ status: 503 });
  });
  await page.getByRole('button', { name: 'Actions for Marcus Chen' }).click();
  await page.getByRole('menuitem', { name: 'Deactivate', exact: true }).click();
  const checking = page.getByText('Checking for bots using their keys');
  try {
    await expect(checking).toBeVisible();
    await expect(question(page)).toHaveCount(0);
  } finally {
    release();
  }
  await expect(question(page)).toContainText("Couldn't check whether a bot uses a key of theirs.");
  await expect(checking).toHaveCount(0);
});
