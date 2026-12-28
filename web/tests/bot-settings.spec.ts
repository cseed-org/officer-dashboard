import { join } from 'node:path';
import { expect, test, type Page } from '@playwright/test';
import { changes, practiceGoesOff, readForm, toForm, fateOf, overdue, warnings } from '../src/lib/botSettings';
import type { BotCurrent, BotValues } from '../src/lib/contracts';
import { mockAdvanced } from './advanced-fixtures';
import { answer, overflow, question } from './helpers';
import { settingsDialog, settingsPanel } from './settings-helpers';
import { shotsDir } from './shots';

/** Settings > Discord bot, against a made-up server. */
const id = (n: number) => `1000000000000000${String(n).padStart(2, '0')}`;
const SAVED = { revision: 4, settings: { memberRoleId: id(1), mentionChannelIds: [], practiceMode: true }, updatedAt: '2026-12-27T18:00:00.000Z', updatedBy: 'Sample officer', current: null };
const SETUP: BotValues = { memberRoleId: id(21), builderRoleId: id(22), mentorRoleId: null, officerRoleId: id(24), officerChannelId: id(25), officerChannelViewerIds: [], mentionChannelIds: [id(27)], practiceMode: false };
/** The bot uses revision 4, which is SAVED. */
const NOW: BotCurrent = { appliedRevision: 4, refused: null, settings: { ...SETUP, memberRoleId: id(1), mentionChannelIds: [], practiceMode: true }, setupSettings: SETUP, reportedAt: '2026-12-27T18:03:00.000Z' };
const LEFT_TO_SETUP = 'This can turn practice mode off, if the bot’s setup says so. The bot then sends messages and changes roles.';
const NEVER = { revision: 0, settings: {}, updatedAt: null, updatedBy: null, current: null };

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

test('what the bot does with a saved value, and when practice mode goes off', ({}, info) => {
  test.skip(info.project.name !== 'desktop', 'no page: runs once');
  const use = (over: object, now: BotCurrent | null = NOW) => {
    const saved = { ...SAVED, ...over, current: now };
    return (['memberRoleId', 'builderRoleId', 'officerChannelId', 'mentionChannelIds'] as const).map((k) => fateOf(k, saved));
  };
  const next = { revision: 5, settings: { ...SAVED.settings, builderRoleId: id(2), officerChannelId: id(5) } };
  expect(use({}), 'in use').toEqual(['', '', '', '']);
  expect(use(next, null), 'no report').toEqual(['', '', '', '']);
  expect(use(next), 'not picked up').toEqual(['', 'waiting', 'waiting', '']);
  expect(use(next, { ...NOW, refused: { revision: 5, setting: 'officerChannelId' } }), 'refused').toEqual(['', 'held', 'refused', '']);
  expect(use(next, { ...NOW, refused: { revision: 5, setting: null } }), 'refused for something unknown').toEqual(['', 'held', 'held', '']);
  expect(use(next, { ...NOW, refused: { revision: 3, setting: 'officerChannelId' } }), 'an older refusal').toEqual(['', 'waiting', 'waiting', '']);
  const practice = { revision: 5, settings: { ...next.settings, practiceMode: false } };
  const early = { ...NOW, settings: { ...NOW.settings, practiceMode: false } };
  for (const appliedRevision of [4, 5]) {
    for (const refused of [null, { revision: 5, setting: 'officerChannelId' } as const]) {
      const saved = { ...SAVED, ...practice, current: { ...early, appliedRevision, refused } };
      expect(fateOf('practiceMode', saved), 'practice mode is in use before the rest').toBe('');
      expect(fateOf('officerChannelId', saved)).toBe(refused ? 'refused' : 'waiting');
      expect(fateOf('builderRoleId', saved)).toBe(refused ? 'held' : 'waiting');
    }
  }
  expect(use({ revision: 5, settings: {} }), 'back to setup').toEqual(['waiting', '', '', 'waiting']);
  expect(use(NEVER, { ...NOW, appliedRevision: null, settings: SETUP }), 'never saved').toEqual(['', '', '', '']);

  const setupOn = { ...NOW, setupSettings: { ...SETUP, practiceMode: true } };
  expect(practiceGoesOff({ practiceMode: true }, {}, NOW)).toBe(true);
  expect(practiceGoesOff({ practiceMode: true }, {}, setupOn)).toBe(false);
  expect(practiceGoesOff({ practiceMode: true }, {}, null)).toBe(false);
  expect(practiceGoesOff({ memberRoleId: id(1) }, {}, NOW), 'nothing saved, but the bot is still on').toBe(true);
  expect(practiceGoesOff({ practiceMode: false }, { practiceMode: false, memberRoleId: id(2) }, NOW), 'saved as off, but the bot is still on').toBe(true);
  expect(practiceGoesOff({ practiceMode: false }, { practiceMode: true }, NOW)).toBe(false);
  const off = { ...NOW, settings: { ...NOW.settings, practiceMode: false } };
  expect(practiceGoesOff({ practiceMode: false }, { practiceMode: false, memberRoleId: id(2) }, off), 'off already').toBe(false);
  expect(practiceGoesOff({}, { memberRoleId: id(2) }, off), 'off already').toBe(false);
  expect(practiceGoesOff({}, { memberRoleId: id(2) }, setupOn), 'on in the setup').toBe(false);
  expect(practiceGoesOff({}, { practiceMode: false }, setupOn)).toBe(true);
  for (const now of [null, NOW, setupOn]) expect(warnings({ practiceMode: true }, {}, now)).toEqual([LEFT_TO_SETUP]);
  expect(warnings({ practiceMode: false }, {}, NOW), 'off is saved, but the bot is still on').toEqual([LEFT_TO_SETUP]);
  expect(warnings({ practiceMode: false }, {}, null)).toEqual([]);
  expect(warnings({ memberRoleId: id(1) }, {}, NOW), 'nothing saved, but the bot is still on').toEqual([LEFT_TO_SETUP]);
  expect(warnings({ practiceMode: false }, { practiceMode: false, officerRoleId: id(2) }, NOW).join()).toContain('This save can end it');
  expect(warnings({ practiceMode: false }, { practiceMode: false, officerRoleId: id(2) }, off)).toEqual([]);

  const savedAt = Date.parse(SAVED.updatedAt);
  const waiting = { ...SAVED, ...next, current: NOW };
  const [soon, late] = [savedAt + 20 * 60_000, savedAt + 21 * 60_000];
  expect(overdue(waiting, soon)).toBe('');
  expect(overdue(waiting, late)).toContain('It may be off');
  expect(overdue(waiting, late), 'practice mode is on').not.toContain('stop the bot');
  expect(overdue({ ...waiting, settings: { practiceMode: true }, current: off }, late)).toContain('stop the bot on its computer');
  expect(overdue({ ...SAVED, current: NOW }, late), 'in use').toBe('');
  expect(overdue({ ...waiting, current: null }, late), 'no report').toBe('');
  expect(overdue({ ...waiting, current: { ...NOW, refused: { revision: 5, setting: 'officerChannelId' } } }, late), 'refused').toBe('');
  expect(changes({ memberRoleId: id(1) }, {}, NOW)).toEqual([`Member role: from ${id(1)} to the value from setup (${id(21)})`]);
});

async function open(page: Page, saved: object, put?: (body: { revision: number; settings: object }) => { status?: number; json: object }) {
  const sent: { revision: number; settings: object }[] = [];
  await mockAdvanced(page, 'owner', { overrides: { '/api/settings/discord-bot': saved } });
  await page.route('**/api/settings/discord-bot', async (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    const body = route.request().postDataJSON();
    sent.push(body);
    await route.fulfill(put ? put(body) : { json: { ...saved, revision: body.revision + 1, settings: body.settings, updatedAt: SAVED.updatedAt, updatedBy: SAVED.updatedBy } });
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
  await expect(panel).toContainText('refuses the change and keeps the settings it had');
  await expect(panel).not.toContainText('tells the officers');
  await expect(panel).toContainText('doesn’t show whether the bot refused a change');
  await expect(panel.getByLabel('Member role ID')).toHaveValue('');
  await expect(panel.getByLabel('Practice mode')).toHaveValue('setup');
  await expect(panel.getByText('or once gave out, can’t be used here')).toHaveCount(2);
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

test('leaving practice mode to the setup says that it can go off', async ({ page }) => {
  const { panel, sent, save } = await open(page, SAVED);
  await panel.getByLabel('Practice mode').selectOption('setup');
  await save.click();
  expect(await answer(page, false)).toContain(LEFT_TO_SETUP);
  expect(sent).toEqual([]);
});

test('going back to setup is a save of its own', async ({ page }) => {
  const { panel, sent } = await open(page, SAVED);
  await panel.getByRole('button', { name: 'Go back to the values from setup' }).click();
  expect(await answer(page)).toContain(LEFT_TO_SETUP);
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

test('each setting shows what the bot uses, and a saved change until the bot has it', async ({ page }) => {
  const { panel, save } = await open(page, { ...SAVED, current: NOW });
  const at = (key: string) => panel.locator(`[data-in-use="${key}"]`);
  await expect(at('memberRoleId')).toHaveText(`In use at the last report: ${id(1)}.`);
  await expect(at('builderRoleId')).toHaveText(`In use at the last report: ${id(22)}. From setup: ${id(22)}.`);
  await expect(at('mentorRoleId')).toHaveText('In use at the last report: not set. From setup: not set.');
  await expect(at('mentionChannelIds')).toHaveText('In use at the last report: none.');
  await expect(at('practiceMode')).toHaveText('In use at the last report: on.');
  await expect(panel).toContainText('The bot’s last report came');
  await expect(panel).not.toContainText('can’t show');
  await expect(panel).not.toContainText('doesn’t show');
  await expect(panel.getByLabel('Builder role ID')).toHaveAccessibleDescription(/In use at the last report/);
  await panel.getByLabel('Builder role ID').fill(id(2));
  await save.click();
  await expect(question(page)).toContainText(`Builder role: from the value from setup (${id(22)}) to ${id(2)}`);
  await answer(page);
  await expect(at('builderRoleId')).toHaveText(`In use at the last report: ${id(22)}. Not picked up yet`);
  await expect(at('memberRoleId')).toHaveText(`In use at the last report: ${id(1)}.`);
  expect(await overflow(page)).toEqual([]);
});

test('a refused change is marked at its setting', async ({ page }) => {
  const saved = { ...SAVED, settings: { ...SAVED.settings, officerChannelId: id(5), builderRoleId: id(2) }, revision: 5 };
  const { panel } = await open(page, { ...saved, current: { ...NOW, refused: { revision: 5, setting: 'officerChannelId' } } });
  await expect(panel.getByText('refused the last change because of “Officer channel”')).toBeVisible();
  await expect(panel.locator('[data-in-use="officerChannelId"] .badge')).toHaveText('Refused');
  await expect(panel.locator('[data-in-use="builderRoleId"] .badge')).toHaveText('Not in use');
  await expect(panel.locator('[data-in-use] .badge')).toHaveCount(2);
});

test('going back to setup says that practice mode goes off by it', async ({ page }) => {
  const { panel, sent } = await open(page, { ...SAVED, current: NOW });
  await panel.getByRole('button', { name: 'Go back to the values from setup' }).click();
  const text = await answer(page);
  expect(text).toContain('Practice mode: from on to the value from setup (off)');
  expect(text).toContain(LEFT_TO_SETUP);
  await expect.poll(() => sent).toEqual([{ revision: 4, settings: {} }]);
  await expect(panel.locator('[data-in-use="practiceMode"]')).toHaveText('In use at the last report: on. From setup: off. Not picked up yet');
});

test('a save that lets the bot out of practice mode says so, also when practice mode is saved as off', async ({ page }) => {
  const saved = { ...SAVED, revision: 5, settings: { officerRoleId: id(5), practiceMode: false } };
  const { panel, sent, save } = await open(page, { ...saved, current: { ...NOW, refused: { revision: 5, setting: 'officerRoleId' } } });
  await panel.getByLabel('Officer role ID').fill(id(6));
  await save.click();
  await expect(question(page)).toContainText('Turn off practice mode');
  expect(await answer(page, false)).toContain('This save can end it');
  expect(sent).toEqual([]);
});

test('an open page follows the bot, and keeps what was typed', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-12-27T18:10:00Z') });
  const waiting = { ...SAVED, revision: 5, settings: { ...SAVED.settings, builderRoleId: id(2) }, current: NOW };
  const { panel } = await open(page, waiting);
  const builder = panel.locator('[data-in-use="builderRoleId"]');
  let served: object = waiting;
  let asked = 0;
  await page.route('**/api/settings/discord-bot', (route) => { asked++; return route.fulfill({ json: served }); });
  /** A minute passes, and the page has its answer. */
  const minute = async () => {
    const before = asked;
    await page.clock.fastForward('01:00');
    await expect.poll(() => asked).toBeGreaterThan(before);
  };
  await expect(builder).toContainText('Not picked up yet');
  await expect(panel).not.toContainText('It may be off');
  await page.clock.fastForward('15:00');
  await expect(panel.getByText('more than 20 minutes. It may be off')).toBeVisible();

  await panel.getByLabel('Mentor role ID').fill(id(9));
  served = { ...waiting, current: { ...NOW, appliedRevision: 5, settings: { ...NOW.settings, builderRoleId: id(2) } } };
  await minute();
  await expect(builder).toHaveText(`In use at the last report: ${id(2)}.`);
  await expect(panel).not.toContainText('It may be off');
  await expect(panel.getByLabel('Mentor role ID')).toHaveValue(id(9));

  // Someone else saves: not over what was typed here, but as soon as it is gone.
  served = { ...waiting, revision: 6, settings: { memberRoleId: id(8) } };
  await minute();
  await expect(panel.getByLabel('Mentor role ID')).toHaveValue(id(9));
  await expect(panel.getByLabel('Member role ID')).toHaveValue(id(1));
  await panel.getByLabel('Mentor role ID').fill('');
  await minute();
  await expect(panel.getByLabel('Member role ID')).toHaveValue(id(8));

  // Not while a question is open: its save has to be refused where the person can see it.
  served = { ...waiting, revision: 7, settings: { memberRoleId: id(7) } };
  await panel.getByRole('button', { name: 'Go back to the values from setup' }).click();
  await expect(question(page)).toBeVisible();
  const during = asked;
  await page.clock.fastForward('02:00');
  expect(asked).toBe(during);
  await answer(page, false);
  await expect(panel.getByLabel('Member role ID')).toHaveValue(id(8));

  // One request that fails changes nothing.
  await page.route('**/api/settings/discord-bot', (route) => { asked++; return route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'No' } } }); });
  await minute();
  await expect(panel.getByLabel('Member role ID')).toHaveValue(id(8));
});

const shots = shotsDir('bot-settings');
for (const theme of ['light', 'dark'] as const) {
  const refused = { ...SAVED, revision: 5, settings: { ...SAVED.settings, officerChannelId: id(5), builderRoleId: id(2) }, current: { ...NOW, refused: { revision: 5, setting: 'officerChannelId' } } };
  const states = { refused, waiting: { ...refused, current: NOW }, silent: SAVED };
  for (const [name, saved] of Object.entries(states)) {
    test(`pictures of the page and its question (${name}, ${theme})`, async ({ page }) => {
      test.skip(!shots, 'only with SHOTS=bot-settings');
      await page.addInitScript((t) => localStorage.setItem('cseed-theme', t), theme);
      const { panel, save } = await open(page, saved);
      const shot = (part: string) => page.screenshot({ path: join(shots, `${name}-${part}-${page.viewportSize()!.width}-${theme}.png`), animations: 'disabled' });
      await shot('page');
      const back = panel.getByRole('button', { name: 'Go back to the values from setup' });
      await back.evaluate((el) => el.scrollIntoView({ block: 'center' }));
      await shot('end');
      await back.click();
      await expect(question(page)).toBeVisible();
      await shot('back');
      await answer(page, false);
      await panel.getByLabel('Practice mode').selectOption('off');
      await save.click();
      await expect(question(page)).toBeVisible();
      await shot('off');
    });
  }
}
