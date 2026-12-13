import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { expect, test, type Locator, type Page } from '@playwright/test';
import { LINK_ICONS } from '../src/core/constants';
import { findLinkIcons, hasDarkIcon, isBrandIcon } from '../src/lib/linkIcons';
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
const clear = async (page: Page) => {
  const { location, clubTimezone } = await (await page.request.get('/api/club/settings')).json();
  expect((await page.request.put('/api/club/settings', { data: { location, clubTimezone, websiteIcon: '', notionIcon: '', driveIcon: '' } })).ok()).toBe(true);
};

test.describe('without a browser', () => {
  test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'unit tests run once'));
  const dir = existsSync('public/link-icons') ? 'public/link-icons' : 'web/public/link-icons';
  test('every built-in icon has a file, the black logos a second one, and no file is left over', () => {
    const files = LINK_ICONS.flatMap((n) => [`${n}.svg`, ...(hasDarkIcon(n) ? [`${n}-dark.svg`] : [])]);
    expect(readdirSync(dir).filter((f) => f.endsWith('.svg')).sort()).toEqual(files.sort());
    expect(LINK_ICONS.filter(hasDarkIcon)).toEqual(['notion', 'github']);
    expect(LINK_ICONS.filter((n) => !isBrandIcon(n))).toEqual(PLAIN);
    for (const f of files) {
      const svg = readFileSync(`${dir}/${f}`, 'utf8');
      expect(svg, f).toMatch(/^<svg [^>]*xmlns="http:\/\/www\.w3\.org\/2000\/svg"[^>]*>[\s\S]+<\/svg>\r?\n$/);
      // Drawings only: nothing that runs, and nothing fetched from elsewhere.
      expect(svg, f).not.toMatch(/<script|<foreignObject|<image|\son\w+=|href="(?!#)|url\((?!#)/i);
    }
  });
  test('the licence file says where every logo comes from', () => {
    const text = readFileSync(`${dir}/LICENSES.txt`, 'utf8');
    for (const n of LINK_ICONS) expect(text, n).toMatch(new RegExp(`(^|[\\s,])${n}([\\s,]|$)`, 'm'));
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
    const { location, clubTimezone, websiteUrl, notionUrl, driveUrl } = await (await page.request.get('/api/club/settings')).json();
    const drive = (url: string) => page.request.put('/api/club/settings', { data: { location, clubTimezone, websiteUrl, notionUrl, driveUrl: url } });
    expect((await drive('https://drive.example/files')).ok()).toBe(true);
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
    await drive(driveUrl);
  });

  test('a brand icon is its own logo in the list, on the button and on Home, in light and dark', async ({ page }) => {
    const { location, clubTimezone, websiteUrl, notionUrl, driveUrl } = await (await page.request.get('/api/club/settings')).json();
    const keep = { location, clubTimezone, websiteUrl, notionUrl };
    const put = (data: object) => page.request.put('/api/club/settings', { data: { ...keep, ...data } });
    expect((await put({ driveUrl: 'https://drive.example/sheets', driveIcon: 'google-sheets', websiteIcon: 'calendar' })).ok()).toBe(true);
    const text = { light: 'rgb(32, 35, 32)', dark: 'rgb(238, 239, 235)' };
    /** The files an icon shows: one, and it has loaded. */
    const shown = (icon: Locator) => icon.evaluate((el) => (el instanceof HTMLImageElement ? [el] : [...el.querySelectorAll('img')]).filter((i) => i.getClientRects().length && i.naturalWidth).map((i) => new URL(i.src).pathname));
    for (const theme of THEMES) {
      await page.goto('/');
      await page.evaluate((t) => localStorage.setItem('cseed-theme', t), theme);
      await page.goto('/');
      const sheets = card(page).locator('[data-link-icon="google-sheets"]');
      await expect.poll(() => shown(sheets)).toEqual(['/link-icons/google-sheets.svg']);
      await expect(sheets).toHaveCSS('filter', 'none');
      await expect(card(page).locator('[data-link-icon="calendar"]')).toHaveCSS('background-color', text[theme]);
      await openSettings(page, 'club-links');
      await expect.poll(() => shown(button(page, 'drive').locator('[data-link-icon]'))).toEqual(['/link-icons/google-sheets.svg']);
      await button(page, 'drive').click();
      for (const n of LINK_ICONS) {
        const icon = pop(page).locator(`[data-link-icon="${n}"]`);
        await icon.scrollIntoViewIfNeeded();
        if (PLAIN.includes(n)) await expect(icon, `${n}, ${theme}`).toHaveCSS('background-color', text[theme]);
        else await expect.poll(() => shown(icon), `${n}, ${theme}`).toEqual([`/link-icons/${n}${theme === 'dark' && hasDarkIcon(n) ? '-dark' : ''}.svg`]);
      }
    }
    // A link with no address has the plain link icon, in its words' grey: a brand's logo is never recoloured.
    expect((await put({ driveUrl: '', driveIcon: 'google-sheets' })).ok()).toBe(true);
    await page.goto('/');
    const unset = card(page).locator('.link-unset', { hasText: 'Google Drive' });
    await expect(unset.locator('[data-link-icon]')).toHaveAttribute('data-link-icon', 'link');
    await expect(card(page).locator('[data-link-icon="google-sheets"]')).toHaveCount(0);
    await put({ driveUrl });
  });

  test('every logo stands out in the dark theme: at least half of it has 3:1, on the list and under the pointer', async ({ page }, info) => {
    test.skip(info.project.name !== 'desktop', 'colours are the same at every size');
    await page.addInitScript(() => localStorage.setItem('cseed-theme', 'dark'));
    await page.goto('/');
    await openSettings(page, 'club-links');
    await button(page, 'drive').click();
    for (const n of LINK_ICONS.filter(isBrandIcon)) {
      const icon = pop(page).locator(`[data-link-icon="${n}"]`);
      await icon.scrollIntoViewIfNeeded();
      const share = await icon.evaluate(async (el) => {
        const img = (el instanceof HTMLImageElement ? el : [...el.querySelectorAll('img')].find((i) => i.getClientRects().length))!;
        await img.decode();
        const canvas = Object.assign(document.createElement('canvas'), { width: 72, height: 72 });
        const ctx = canvas.getContext('2d', { willReadFrequently: true })!;
        const pixels = () => ctx.getImageData(0, 0, 72, 72).data;
        const light = (d: ArrayLike<number>, i = 0) => [0.2126, 0.7152, 0.0722].reduce((sum, w, k) => {
          const v = d[i + k]! / 255;
          return sum + w * (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
        }, 0);
        const colour = (css: string) => {
          ctx.clearRect(0, 0, 72, 72);
          ctx.fillStyle = css;
          ctx.fillRect(0, 0, 72, 72);
          return pixels().slice(0, 4);
        };
        const ratio = (a: number, b: number) => (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
        const root = getComputedStyle(document.documentElement);
        const plate = colour(getComputedStyle(img).backgroundColor);
        return ['--surface', '--hover'].map((name) => {
          const under = light(colour(root.getPropertyValue(name)));
          // On a plate, the plate has to stand out from the page, and the logo from the plate.
          if (plate[3] && ratio(light(plate), under) < 3) return 0;
          const behind = plate[3] ? light(plate) : under;
          ctx.clearRect(0, 0, 72, 72);
          ctx.drawImage(img, 0, 0, 72, 72);
          const d = pixels();
          let drawn = 0, clear = 0;
          for (let i = 0; i < d.length; i += 4) {
            if (d[i + 3]! < 200) continue;
            drawn++;
            if (ratio(light(d, i), behind) >= 3) clear++;
          }
          return clear / drawn;
        });
      });
      for (const s of share) expect(s, `${n}: share of the logo with 3:1 on the card and under the pointer (${share.map((x) => x.toFixed(2))})`).toBeGreaterThanOrEqual(0.5);
    }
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
    // decode() waits for the picture, and fails if it never comes.
    expect(await shown.evaluate(async (i: HTMLImageElement) => { await i.decode(); return [i.naturalWidth, i.naturalHeight]; })).toEqual([128, 64]);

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
