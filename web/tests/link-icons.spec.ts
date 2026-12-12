import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';
import { LINK_ICONS } from '../src/core/constants';
import { findLinkIcons, linkIconColors } from '../src/lib/linkIcons';
import { pictureProblem } from '../src/lib/pictures';
import { devLoginSkipTour, THEMES } from './helpers';
import { picture } from './picture-files';
import { openSettings, settingsDialog, settingsPanel } from './settings-helpers';

/** The icons of the club links: Settings > Club links (LinkIconPicker.tsx) and the Links card on Home. */
const button = (page: Page, link: string) => page.locator(`[data-icon-picker="${link}"]`);
const pop = (page: Page) => page.locator('[data-icon-picker-pop]');
const save = (page: Page) => settingsDialog(page).locator('[data-settings-bar]').getByRole('button', { name: 'Save' });
const card = (page: Page) => page.locator('li[data-widget="links"]');
const PLAIN = ['link', 'website', 'folder', 'document', 'form', 'calendar', 'event', 'people', 'video'];
const rgb = (hex: string) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
const css = (hex: string) => `rgb(${rgb(hex).join(', ')})`;
/** WCAG contrast of two #rrggbb colours. */
const contrast = (a: string, b: string) => {
  const [x, y] = [a, b].map((hex) => {
    const [r, g, bl] = rgb(hex).map((v) => (v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r! + 0.7152 * g! + 0.0722 * bl! + 0.05;
  }) as [number, number];
  return Math.max(x, y) / Math.min(x, y);
};
const clear = async (page: Page) => {
  const { location, clubTimezone } = await (await page.request.get('/api/club/settings')).json();
  expect((await page.request.put('/api/club/settings', { data: { location, clubTimezone, websiteIcon: '', notionIcon: '', driveIcon: '' } })).ok()).toBe(true);
};

test.describe('without a browser', () => {
  test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'unit tests run once'));
  test('every built-in icon has a file, and no file is left over', () => {
    const dir = existsSync('public/link-icons') ? 'public/link-icons' : 'web/public/link-icons';
    expect(readdirSync(dir).filter((f) => f.endsWith('.svg')).sort()).toEqual(LINK_ICONS.map((n) => `${n}.svg`).sort());
    for (const n of LINK_ICONS) expect(readFileSync(`${dir}/${n}.svg`, 'utf8'), n).toMatch(/^<svg xmlns="http:\/\/www\.w3\.org\/2000\/svg" viewBox="0 0 \d+ \d+"[^>]*>(<path [^>]*\/>)+<\/svg>\r?\n$/);
  });
  test('every icon has 3:1 in light and dark, on the card and under the pointer', () => {
    const dir = existsSync('src/styles') ? 'src/styles' : 'web/src/styles';
    const tokens = readFileSync(`${dir}/tokens.css`, 'utf8');
    const blocks = { light: /^:root \{([^}]*)\}/m, dark: /^:root\[data-theme="dark"\] \{([^}]*)\}/m };
    for (const theme of THEMES) {
      const token = (name: string) => tokens.match(blocks[theme])![1]!.match(new RegExp(`--${name}: (#[0-9a-f]{6});`))![1]!;
      for (const n of LINK_ICONS) for (const under of ['surface', 'hover']) {
        expect(contrast(linkIconColors(n)[theme] ?? token('text'), token(under)), `${n} on --${under}, ${theme}`).toBeGreaterThanOrEqual(3);
      }
    }
  });
  test('brand icons have a colour, plain ones the text’s, and the Google files four different ones', () => {
    expect(LINK_ICONS.filter((n) => !linkIconColors(n).light)).toEqual(PLAIN);
    expect(LINK_ICONS.filter((n) => !linkIconColors(n).dark && !PLAIN.includes(n))).toEqual(['notion', 'github']);
    const files = ['google-docs', 'google-sheets', 'google-slides', 'google-forms'] as const;
    for (const theme of THEMES) expect(new Set(files.map((n) => linkIconColors(n)[theme])).size, theme).toBe(4);
  });
  test('the search finds an icon by its name or another word for it', () => {
    expect(findLinkIcons('')).toEqual([...LINK_ICONS]);
    expect(findLinkIcons('google').length).toBe(5);
    expect(findLinkIcons(' SLACK ')).toEqual(['slack']);
    expect(findLinkIcons('luma')).toEqual(['event']);
    expect(findLinkIcons('form')[0]).toBe('form');
    expect(findLinkIcons('zzz')).toEqual([]);
  });
  test('a file the server would refuse is refused before it is sent', () => {
    const svg = ['image/png', 'image/svg+xml'];
    expect(pictureProblem({ name: 'a.png', type: 'image/png', size: 10 })).toBe('');
    expect(pictureProblem({ name: 'a.svg', type: 'image/svg+xml', size: 10 })).toContain('PNG, JPG or WebP');
    expect(pictureProblem({ name: 'a.svg', type: 'image/svg+xml', size: 10 }, svg)).toBe('');
    expect(pictureProblem({ name: 'a.svg', type: 'image/svg+xml', size: 300 * 1024 }, svg)).toContain('200 KB');
    expect(pictureProblem({ name: 'a.png', type: 'image/png', size: 6 * 1024 * 1024 })).toContain('5 MB');
  });
});

test.describe('in Settings and on Home', () => {
  test.beforeEach(async ({ page }) => {
    await devLoginSkipTour(page, 'coordinator');
    await clear(page);
  });
  test.afterEach(async ({ page }) => clear(page));

  test('an icon is found by typing, picked with the keyboard, saved, and shows on Home', async ({ page }) => {
    await page.goto('/');
    // As it has always been: the sapling and two letters.
    await expect(card(page).locator('.link-chip').first().locator('.sapling')).toBeVisible();
    await expect(card(page).locator('.link-chip').nth(1)).toHaveText('N');
    await expect(card(page).locator('[data-link-icon]')).toHaveCount(0);

    await openSettings(page, 'club-links');
    await expect(button(page, 'drive')).toHaveAccessibleName('Icon for Google Drive: Default');
    await button(page, 'drive').click();
    await expect(pop(page).getByRole('combobox', { name: 'Search icons' })).toBeFocused();
    await page.keyboard.type('google dr');
    await expect(pop(page).getByRole('option')).toHaveCount(1);
    // Escape closes the list and nothing else.
    await page.keyboard.press('Escape');
    await expect(pop(page)).toHaveCount(0);
    await expect(settingsDialog(page)).toBeVisible();
    await expect(button(page, 'drive')).toBeFocused();

    await button(page, 'drive').press('Enter');
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('Enter');
    await expect(button(page, 'drive')).toHaveAccessibleName('Icon for Google Drive: Google Drive');
    await expect(button(page, 'drive')).toBeFocused();
    await save(page).click();
    await expect(settingsDialog(page).locator('[data-settings-bar]')).toHaveCount(0);
    await settingsDialog(page).getByRole('button', { name: 'Close settings' }).filter({ visible: true }).click();
    await expect(settingsDialog(page)).toHaveCount(0);
    // Home under the pop-up shows it without a reload.
    await expect(card(page).locator('[data-link-icon="google-drive"]')).toBeVisible();
    await expect(card(page).locator('.link-chip').nth(1)).toHaveText('N');
  });

  test('a brand icon has its colour in the list, on the button and on Home, in light and dark', async ({ page }) => {
    const { location, clubTimezone, websiteUrl, notionUrl, driveUrl } = await (await page.request.get('/api/club/settings')).json();
    const keep = { location, clubTimezone, websiteUrl, notionUrl };
    const put = (data: object) => page.request.put('/api/club/settings', { data: { ...keep, ...data } });
    expect((await put({ driveUrl: 'https://drive.example/sheets', driveIcon: 'google-sheets', websiteIcon: 'calendar' })).ok()).toBe(true);
    const color = (theme: 'light' | 'dark', n: (typeof LINK_ICONS)[number], text: string) => { const c = linkIconColors(n)[theme]; return c ? css(c) : text; };
    const text = { light: css('#202320'), dark: css('#eeefeb') };
    for (const theme of THEMES) {
      await page.goto('/');
      await page.evaluate((t) => localStorage.setItem('cseed-theme', t), theme);
      await page.goto('/');
      await expect(card(page).locator('[data-link-icon="google-sheets"]')).toHaveCSS('background-color', color(theme, 'google-sheets', text[theme]));
      await expect(card(page).locator('[data-link-icon="calendar"]')).toHaveCSS('background-color', text[theme]);
      await openSettings(page, 'club-links');
      await expect(button(page, 'drive').locator('[data-link-icon]')).toHaveCSS('background-color', color(theme, 'google-sheets', text[theme]));
      await button(page, 'drive').click();
      for (const n of LINK_ICONS) await expect(pop(page).locator(`[data-link-icon="${n}"]`), `${n}, ${theme}`).toHaveCSS('background-color', color(theme, n, text[theme]));
    }
    // A link with no address is grey, as it was.
    expect((await put({ driveUrl: '' })).ok()).toBe(true);
    await page.goto('/');
    await expect(card(page).locator('.link-unset [data-link-icon="google-sheets"]')).toHaveCSS('background-color', css('#a8aea5'));
    await put({ driveUrl });
  });

  test('a picture of your own: a wrong file is said, a failed save keeps it, and the next one works', async ({ page }) => {
    await page.goto('/');
    await openSettings(page, 'club-links');
    await button(page, 'notion').click();
    const file = pop(page).locator('[data-icon-upload]');
    await file.setInputFiles({ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('hello') });
    await expect(pop(page).getByRole('alert')).toContainText('notes.txt can’t be used');
    // One that only has the name of a picture is refused as soon as it can't be shown, and the icon from before stays.
    await file.setInputFiles({ name: 'fake.png', mimeType: 'image/png', buffer: Buffer.from('hello') });
    await expect(settingsPanel(page, 'club-links').getByRole('alert')).toHaveText('fake.png can’t be opened as a picture. Choose another one.');
    await expect(button(page, 'notion')).toHaveAccessibleName('Icon for Notion: Default');
    await expect(settingsDialog(page).locator('[data-settings-bar]')).toHaveCount(0);
    await button(page, 'notion').click();
    await file.setInputFiles(picture('crest.png', [200, 30, 60], 300, 150));
    await expect(pop(page)).toHaveCount(0);
    await expect(button(page, 'notion')).toHaveAccessibleName('Icon for Notion: crest.png, not saved yet');
    await expect(settingsPanel(page, 'club-links').getByRole('alert')).toHaveCount(0);
    expect(await button(page, 'notion').locator('img').evaluate(async (i: HTMLImageElement) => { await i.decode(); return i.naturalWidth; })).toBe(300);

    const url = settingsPanel(page, 'club-links').getByLabel('Notion', { exact: true });
    await url.fill('https://notion.example/icons');
    await page.route('**/api/club/link-icons/notion', (r) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Operation failed' } } }), { times: 1 });
    await save(page).click();
    const alert = settingsPanel(page, 'club-links').getByRole('alert');
    await expect(alert).toContainText('The icon for Notion wasn’t saved.');
    await expect(alert).toBeInViewport();
    await expect(url).toHaveValue('https://notion.example/icons');
    await expect(button(page, 'notion')).toHaveAccessibleName(/crest\.png, not saved yet/);

    await save(page).click();
    await expect(settingsDialog(page).locator('[data-settings-bar]')).toHaveCount(0);
    await expect(button(page, 'notion')).toHaveAccessibleName('Icon for Notion: Your own picture');
    await page.goto('/');
    const shown = card(page).locator('img[data-link-icon="upload"]');
    await expect(shown).toBeVisible();
    expect(await shown.evaluate((i: HTMLImageElement) => [i.naturalWidth, i.naturalHeight])).toEqual([128, 64]);

    // Back to how it was.
    await openSettings(page, 'club-links');
    await button(page, 'notion').click();
    await pop(page).getByRole('option', { name: 'Default' }).click();
    await save(page).click();
    await expect(settingsDialog(page).locator('[data-settings-bar]')).toHaveCount(0);
    await page.goto('/');
    await expect(card(page).locator('.link-chip').nth(1)).toHaveText('N');
    const { location, clubTimezone, websiteUrl, driveUrl } = await (await page.request.get('/api/club/settings')).json();
    await page.request.put('/api/club/settings', { data: { location, clubTimezone, websiteUrl, driveUrl, notionUrl: '' } });
  });

  test('the list stays inside the window, and Tab leaves it', async ({ page }) => {
    await page.goto('/');
    await openSettings(page, 'club-links');
    await button(page, 'drive').click();
    // On a phone it slides up first.
    await pop(page).evaluate((e) => Promise.all(e.getAnimations().map((a) => a.finished)));
    const box = (await pop(page).boundingBox())!;
    const { width, height } = page.viewportSize()!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(width);
    expect(box.y + box.height).toBeLessThanOrEqual(height + 1);
    await page.keyboard.press('Tab');
    await expect(pop(page).locator('[data-icon-upload]')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(button(page, 'drive')).toBeFocused();
  });
});
