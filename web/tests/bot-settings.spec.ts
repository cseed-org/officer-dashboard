import { join } from 'node:path';
import { expect, test, type Page } from '@playwright/test';
import { changes, readForm, toForm, warnings } from '../src/lib/botSettings';
import { mockAdvanced } from './advanced-fixtures';
import { answer, overflow, question } from './helpers';
import { settingsDialog, settingsPanel } from './settings-helpers';
import { shotsDir } from './shots';

/** Settings > Discord bot, against a made-up server. */
const id = (n: number) => `1000000000000000${String(n).padStart(2, '0')}`;
const SAVED = { revision: 4, settings: { memberRoleId: id(1), mentionChannelIds: [], practiceMode: true }, updatedAt: '2026-12-27T18:00:00.000Z', updatedBy: 'Sample officer' };
const NEVER = { revision: 0, settings: {}, updatedAt: null, updatedBy: null };

test('the form keeps apart “from setup”, “none” and a list, and finds what is wrong', ({}, info) => {
  test.skip(info.project.name !== 'desktop', 'no page: runs once');
  for (const settings of [{}, SAVED.settings, { practiceMode: false, officerChannelViewerIds: [id(1), id(2)] }]) {
    expect(readForm(toForm(settings))).toEqual({ settings, errors: {} });
  }
  const form = (over: object) => readForm({ ...toForm({}), ...over }).errors;
  expect(form({ memberRoleId: '18446744073709551615' })).toEqual({});
  for (const bad of ['123', '0'.repeat(17), '18446744073709551616', 'general', '1'.repeat(21)]) expect(Object.keys(form({ memberRoleId: bad })), bad).toEqual(['memberRoleId']);
  expect(Object.keys(form({ memberRoleId: id(1), officerRoleId: id(1) }))).toEqual(['officerRoleId']);
  expect(form({ officerRoleId: id(1), officerChannelId: id(1) })).toEqual({});
  const list = (text: string) => form({ mentionChannelIds: { choice: 'list', text } }).mentionChannelIds;
  expect(list(`${id(1)}, ${id(2)}\n${id(3)}`)).toBeUndefined();
  expect(list(' ')).toContain('Add at least one');
  expect(list(`${id(1)} ${id(1)}`)).toContain('twice');
  expect(list('#general')).toContain('not a Discord ID');
  expect(list(Array.from({ length: 21 }, (_, i) => id(i)).join(' '))).toContain('At most 20');

  expect(changes({}, {})).toEqual([]);
  expect(changes(SAVED.settings, { memberRoleId: id(2) })).toEqual([
    `Member role: from ${id(1)} to ${id(2)}`, '@mention channels: from none to the value from setup', 'Practice mode: from on to the value from setup']);
  expect(warnings({}, { practiceMode: false })).toHaveLength(1);
  expect(warnings({ practiceMode: true }, {})).toHaveLength(1);
  expect(warnings({ practiceMode: false }, { practiceMode: true })).toEqual([]);
  expect(warnings({}, { mentionChannelIds: [id(1)] })[0]).toContain('publicly');
  for (const [role, who] of [['memberRoleId', 'everyone who verifies'], ['builderRoleId', 'every builder in Launchpad'], ['mentorRoleId', 'every mentor in Launchpad']] as const) {
    expect(warnings({ [role]: id(1) }, { [role]: id(2) }).join(), role).toContain(`gives this role to ${who}. They get into every channel that is open to it.`);
    expect(warnings({ [role]: id(1) }, { [role]: id(1) }), role).toEqual([]);
  }
  expect(warnings({}, { officerRoleId: id(1), officerChannelId: id(2) })).toEqual([]);
});

async function open(page: Page, saved: object, put?: (body: { revision: number; settings: object }) => { status?: number; json: object }) {
  const sent: { revision: number; settings: object }[] = [];
  await mockAdvanced(page, 'owner', { overrides: { '/api/settings/discord-bot': saved } });
  await page.route('**/api/settings/discord-bot', async (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    const body = route.request().postDataJSON();
    sent.push(body);
    await route.fulfill(put ? put(body) : { json: { revision: body.revision + 1, settings: body.settings, updatedAt: SAVED.updatedAt, updatedBy: SAVED.updatedBy } });
  });
  await page.goto('/settings#bot-settings');
  const panel = settingsPanel(page, 'bot-settings');
  await expect(panel.getByLabel('Member role ID')).toBeVisible();
  return { panel, sent, save: settingsDialog(page).locator('[data-settings-bar]').getByRole('button', { name: 'Save' }) };
}

test('nothing saved yet: every field is empty, and the page says what that means', async ({ page }) => {
  const { panel } = await open(page, NEVER);
  await expect(panel).toContainText('which this page can’t show');
  await expect(panel).toContainText('within about 5 minutes');
  await expect(panel).toContainText('tells the officers in their Discord channel');
  await expect(panel).toContainText('doesn’t show whether the bot refused a change');
  await expect(panel.getByLabel('Member role ID')).toHaveValue('');
  await expect(panel.getByLabel('Practice mode')).toHaveValue('setup');
  await expect(panel.getByRole('button', { name: 'Go back to the values from setup' })).toHaveCount(0);
  expect(await overflow(page)).toEqual([]);
});

test('a save asks with the old and new values, and sends only what is set', async ({ page }) => {
  const { panel, sent, save } = await open(page, SAVED);
  await panel.getByLabel('Officer role ID').fill(id(1));
  await save.click();
  await expect(panel.getByText('Each role needs a different ID.')).toBeVisible();
  await expect(panel.getByLabel('Officer role ID')).toBeFocused();
  await panel.getByLabel('Officer role ID').fill(id(2));
  await panel.getByLabel('Mentor role ID').fill(id(4));
  await panel.getByLabel('@mention channels', { exact: true }).selectOption('list');
  await panel.getByLabel('@mention channels: IDs').fill(id(3));
  await save.click();
  await expect(question(page)).toContainText(`Officer role: from the value from setup to ${id(2)}`);
  await expect(question(page)).toContainText(`@mention channels: from none to ${id(3)}`);
  await expect(question(page)).toContainText('gives this role to every mentor in Launchpad');
  expect(await answer(page, false)).toContain('answers publicly');
  expect(sent).toEqual([]);
  await save.click();
  await answer(page);
  await expect(panel.getByText('The bot uses this within about 5 minutes.')).toBeVisible();
  expect(sent).toEqual([{ revision: 4, settings: { memberRoleId: id(1), mentorRoleId: id(4), officerRoleId: id(2), mentionChannelIds: [id(3)], practiceMode: true } }]);
  await expect(settingsDialog(page).locator('[data-settings-bar]')).toHaveCount(0);
});

test('turning practice mode off says what the bot then does', async ({ page }) => {
  const { panel, sent, save } = await open(page, SAVED);
  await panel.getByLabel('Practice mode').selectOption('off');
  await save.click();
  await expect(question(page)).toContainText('Turn off practice mode');
  expect(await answer(page, false)).toContain('sends messages and changes roles');
  expect(sent).toEqual([]);
  await expect(panel.getByLabel('Practice mode')).toHaveValue('off');
});

test('going back to setup is a save of its own', async ({ page }) => {
  const { panel, sent } = await open(page, SAVED);
  await panel.getByRole('button', { name: 'Go back to the values from setup' }).click();
  expect(await answer(page)).toContain('Practice mode then follows the bot’s setup');
  await expect(panel.getByText('The bot goes back to the values from its setup')).toBeVisible();
  expect(sent).toEqual([{ revision: 4, settings: {} }]);
  await expect(panel.getByLabel('Member role ID')).toHaveValue('');
});

test('someone else saved first: what was typed stays until the new settings are loaded', async ({ page }) => {
  const { panel, save } = await open(page, SAVED, () => ({ status: 409, json: { error: { code: 'conflict', message: 'These settings were changed while you were editing them.' } } }));
  await panel.getByLabel('Builder role ID').fill(id(5));
  await save.click();
  await answer(page);
  await expect(panel.getByRole('alert')).toContainText('changed while you were editing');
  await expect(panel.getByLabel('Builder role ID')).toHaveValue(id(5));
  // The message is at the end of a long page: it comes into view, above the bar with Save.
  const load = panel.getByRole('button', { name: 'Drop my changes and load the new settings' });
  await expect(load).toBeFocused();
  await expect(load).toBeInViewport({ ratio: 1 });
  await expect(panel.getByRole('alert')).toBeInViewport({ ratio: 1 });
  const [button, bar] = await Promise.all([load.boundingBox(), settingsDialog(page).locator('[data-settings-bar]').boundingBox()]);
  expect(button!.y + button!.height).toBeLessThanOrEqual(bar!.y);
  await page.route('**/api/settings/discord-bot', (route) => route.fulfill({ json: { ...SAVED, revision: 5, settings: { builderRoleId: id(6) } } }));
  await load.click();
  await expect(panel.getByLabel('Builder role ID')).toHaveValue(id(6));
});

const shots = shotsDir('bot-settings');
for (const theme of ['light', 'dark'] as const) {
  test(`pictures of the page and its question (${theme})`, async ({ page }) => {
    test.skip(!shots, 'only with SHOTS=bot-settings');
    await page.addInitScript((t) => localStorage.setItem('cseed-theme', t), theme);
    const { panel, save } = await open(page, SAVED);
    const shot = (name: string) => page.screenshot({ path: join(shots, `${name}-${page.viewportSize()!.width}-${theme}.png`), animations: 'disabled' });
    await shot('page');
    await panel.getByLabel('Practice mode').selectOption('off');
    await panel.getByRole('button', { name: 'Go back to the values from setup' }).evaluate((el) => el.scrollIntoView({ block: 'center' }));
    await shot('page-end');
    await save.click();
    await expect(question(page)).toBeVisible();
    await shot('question');
  });
}
