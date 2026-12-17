import { expect, test, type Page } from '@playwright/test';
import { devLoginSkipTour } from './helpers';
import { front, openIntro, overlay, pressAnywhere } from './intro-helpers';
import { picture } from './picture-files';
import { openSettings, settingsDialog, settingsPanel } from './settings-helpers';

/** The club's pictures behind the words on the hello screen: Settings > Welcome pictures, and WelcomePictures.tsx. */
const PATH = '/api/club/welcome-pictures';
const BLUE = [30, 70, 180] as const;
const GOLD = [240, 200, 60] as const;
const WHITE = [255, 255, 255] as const;
const stored = async (page: Page) => (await (await page.request.get(PATH)).json()).pictures as { id: string; alt: string }[];
const clear = async (page: Page) => {
  const base = await stored(page);
  const removed = base.map((p) => p.id);
  if (removed.length) expect((await page.request.put(PATH, { data: { base, pictures: [], removed } })).ok()).toBe(true);
};
const add = async (page: Page, alt: string, colour: readonly [number, number, number]) =>
  expect((await page.request.post(PATH, { multipart: { alt, file: picture(`${alt}.png`, colour, 1600, 1000) } })).ok()).toBe(true);
const bar = (page: Page) => settingsDialog(page).locator('[data-settings-bar]');
const rows = (page: Page) => page.locator('[data-picture]');
const alts = (page: Page) => rows(page).locator('.input').evaluateAll((els) => els.map((e) => (e as HTMLInputElement).value));
const top = (page: Page) => overlay(page).locator('.wi-picture').last();

/** Each spec leaves the set empty, so every other one sees the screen as it always was. */
test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  await devLoginSkipTour(page, 'coordinator');
  await clear(page);
});

test.describe('Settings', () => {
  test.beforeEach(async ({ page }) => {
    await devLoginSkipTour(page, 'coordinator');
    await clear(page);
    await page.goto('/');
    await openSettings(page, 'welcome-pictures');
  });
  const choose = (page: Page, ...files: Parameters<ReturnType<Page['locator']>['setInputFiles']>[0][]) => settingsPanel(page, 'welcome-pictures').locator('input[type=file]').setInputFiles(files.flat() as ReturnType<typeof picture>[]);

  test('welcome pictures accept exactly 10 MiB and flag the extra byte before saving', async ({ page }) => {
    const panel = settingsPanel(page, 'welcome-pictures');
    await expect(panel).toContainText('up to 10 MB each');
    const file = picture('exact.png', BLUE);
    const padded = Buffer.alloc((10 << 20) + 1);
    file.buffer.copy(padded);
    await choose(page, { ...file, buffer: padded.subarray(0, -1) }, { ...file, name: 'large.png', buffer: padded });
    await expect(panel.getByRole('alert')).toContainText('large.png is over 10 MB');
    await expect(rows(page)).toHaveCount(1);
    await rows(page).locator('.input').fill('At the limit');
    await bar(page).getByRole('button', { name: 'Save' }).click();
    await expect(bar(page)).toHaveCount(0);
    expect((await stored(page)).map((p) => p.alt)).toEqual(['At the limit']);
  });

  test('add, describe, reorder and remove, all in one save', async ({ page }) => {
    const panel = settingsPanel(page, 'welcome-pictures');
    await expect(panel).toContainText('The hello screen shows its usual background.');
    await choose(page, picture('a.png', BLUE), picture('b.png', GOLD), picture('c.png', WHITE));
    await expect(rows(page)).toHaveCount(3);
    await expect(rows(page).nth(0).locator('.input')).toBeFocused();
    // Nothing is sent without saying what each one shows.
    await bar(page).getByRole('button', { name: 'Save' }).click();
    expect(await stored(page)).toEqual([]);
    for (const [i, alt] of ['One', 'Two', 'Three'].entries()) await rows(page).nth(i).locator('.input').fill(alt);
    // The button keeps the focus as its row moves; at the end of the list the other one has it.
    await panel.getByRole('button', { name: 'Move picture 3 up' }).focus();
    await page.keyboard.press('Enter');
    await expect(panel.getByRole('button', { name: 'Move picture 2 up' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(panel.getByRole('button', { name: 'Move picture 1 down' })).toBeFocused();
    expect(await alts(page)).toEqual(['Three', 'One', 'Two']);
    await bar(page).getByRole('button', { name: 'Save' }).click();
    await expect(bar(page)).toHaveCount(0);
    expect((await stored(page)).map((p) => p.alt)).toEqual(['Three', 'One', 'Two']);

    await panel.getByRole('button', { name: 'Remove picture 2' }).click();
    await expect(panel.getByRole('button', { name: 'Remove picture 2' })).toBeFocused();
    await rows(page).nth(0).locator('.input').fill('First');
    // Discard puts them back; then the same again, saved.
    await bar(page).getByRole('button', { name: 'Discard' }).click();
    await expect(rows(page)).toHaveCount(3);
    expect(await alts(page)).toEqual(['Three', 'One', 'Two']);
    await panel.getByRole('button', { name: 'Remove picture 2' }).click();
    await rows(page).nth(0).locator('.input').fill('First');
    await bar(page).getByRole('button', { name: 'Save' }).click();
    await expect(bar(page)).toHaveCount(0);
    expect((await stored(page)).map((p) => p.alt)).toEqual(['First', 'Two']);
  });

  test('a save that fails half way says so, keeps every word, and goes on from there', async ({ page }) => {
    const panel = settingsPanel(page, 'welcome-pictures');
    await choose(page, picture('a.png', BLUE), picture('b.png', GOLD));
    await rows(page).nth(0).locator('.input').fill('One');
    await rows(page).nth(1).locator('.input').fill('Two');
    let sent = 0;
    await page.route(`**${PATH}`, (r) => (r.request().method() === 'POST' && ++sent === 2 ? r.abort() : r.continue()));
    await bar(page).getByRole('button', { name: 'Save' }).click();
    await expect(panel.getByRole('alert')).toContainText('b.png wasn’t saved.');
    await expect(panel.getByRole('alert')).toBeInViewport();
    expect(await alts(page)).toEqual(['One', 'Two']);
    await bar(page).getByRole('button', { name: 'Save' }).click();
    await expect(bar(page)).toHaveCount(0);
    expect((await stored(page)).map((p) => p.alt)).toEqual(['One', 'Two']);
  });

  test.describe('while someone else changes the pictures', () => {
    const names = async (page: Page) => (await stored(page)).map((p) => p.alt);
    const save = (page: Page) => bar(page).getByRole('button', { name: 'Save' }).click();
    const refused = (page: Page) => expect(settingsPanel(page, 'welcome-pictures').getByRole('alert')).toContainText('Someone else changed the pictures');
    test.beforeEach(async ({ page }) => {
      await add(page, 'One', BLUE);
      await add(page, 'Two', BLUE);
      await page.goto('/');
      await openSettings(page, 'welcome-pictures');
      await expect(rows(page)).toHaveCount(2);
    });

    test('conflicting words stay in the field until discarded', async ({ page }) => {
      await rows(page).first().locator('.input').fill('Mine');
      const base = await stored(page);
      const pictures = base.map((p, i) => i === 0 ? { ...p, alt: 'Theirs' } : p);
      expect((await page.request.put(PATH, { data: { base, pictures } })).ok()).toBe(true);
      await save(page);
      await refused(page);
      expect(await alts(page)).toEqual(['Mine', 'Two']);
      expect(await names(page)).toEqual(['Theirs', 'Two']);
    });

    test('merged words survive a failed upload and retry', async ({ page }) => {
      await rows(page).first().locator('.input').fill('Mine');
      await choose(page, picture('later.png', GOLD));
      await rows(page).nth(2).locator('.input').fill('Later');
      const base = await stored(page);
      const pictures = base.map((p, i) => i === 1 ? { ...p, alt: 'Theirs' } : p);
      expect((await page.request.put(PATH, { data: { base, pictures } })).ok()).toBe(true);
      let sent = 0;
      await page.route(`**${PATH}`, (r) => (r.request().method() === 'POST' && ++sent === 1 ? r.abort() : r.continue()));
      await save(page);
      await expect(settingsPanel(page, 'welcome-pictures').getByRole('alert')).toContainText('later.png wasn’t saved.');
      expect(await alts(page)).toEqual(['Mine', 'Theirs', 'Later']);
      await save(page);
      await expect(bar(page)).toHaveCount(0);
      expect(await names(page)).toEqual(['Mine', 'Theirs', 'Later']);
    });

    test('theirs stays when a picture is added here, also after a save that failed half way', async ({ page }) => {
      await choose(page, picture('mine.png', GOLD), picture('later.png', GOLD));
      await rows(page).nth(2).locator('.input').fill('Mine');
      await rows(page).nth(3).locator('.input').fill('Later');
      await add(page, 'Theirs', WHITE);
      let sent = 0;
      await page.route(`**${PATH}`, (r) => (r.request().method() === 'POST' && ++sent === 2 ? r.abort() : r.continue()));
      await save(page);
      await expect(settingsPanel(page, 'welcome-pictures').getByRole('alert')).toContainText('later.png wasn’t saved.');
      await save(page);
      await expect(bar(page)).toHaveCount(0);
      expect(await names(page)).toEqual(['One', 'Two', 'Theirs', 'Mine', 'Later']);
    });

    test('a new picture moved up is refused, theirs stays, and trying again adds nothing twice', async ({ page }) => {
      const panel = settingsPanel(page, 'welcome-pictures');
      await choose(page, picture('mine.png', GOLD));
      await rows(page).nth(2).locator('.input').fill('Mine');
      await panel.getByRole('button', { name: 'Move picture 3 up' }).click();
      await add(page, 'Theirs', WHITE);
      await save(page);
      await refused(page);
      const again = page.waitForResponse((r) => r.url().endsWith(PATH));
      await save(page);
      expect((await again).status()).toBe(409);
      await refused(page);
      expect(await names(page)).toEqual(['One', 'Two', 'Theirs', 'Mine']);
      expect(await alts(page)).toEqual(['One', 'Mine', 'Two']);
      await bar(page).getByRole('button', { name: 'Discard' }).click();
      await expect(rows(page)).toHaveCount(4);
    });
  });

  test('a file that can’t be used is named, and the good ones are still added', async ({ page }) => {
    await choose(page, { name: 'logo.svg', mimeType: 'image/svg+xml', buffer: Buffer.from('<svg/>') } as ReturnType<typeof picture>, picture('a.png', BLUE));
    const alert = settingsPanel(page, 'welcome-pictures').getByRole('alert');
    await expect(alert).toContainText('logo.svg can’t be used. Choose a PNG, JPG or WebP file.');
    await expect(rows(page)).toHaveCount(1);
    await rows(page).locator('.input').fill('One');
    // One that only has the name of a picture goes as soon as it can't be shown.
    await choose(page, { ...picture('fake.png', BLUE), buffer: Buffer.from('hello') }, picture('b.png', GOLD));
    await expect(alert).toHaveText('fake.png can’t be opened as a picture. Choose another one.');
    await expect(alert).toBeInViewport();
    expect(await alts(page)).toEqual(['One', '']);
    await expect(rows(page).nth(1).locator('.input')).toBeFocused();
  });
});

test.describe('the hello screen', () => {
  const withPictures = async (page: Page, ...pictures: [string, readonly [number, number, number]][]) => {
    await devLoginSkipTour(page, 'coordinator');
    await clear(page);
    for (const [alt, colour] of pictures) await add(page, alt, colour);
  };

  const expectRefraction = async (page: Page) => {
    const url = await top(page).evaluate((img: HTMLImageElement) => img.src);
    for (const selector of ['.wi-glass', '.wi-face .wi-cs']) {
      expect(await front(page).locator(selector).evaluate((el) => getComputedStyle(el).backgroundImage)).toContain(url);
    }
  };

  for (const reduced of [false, true]) {
    test(`a picture shows behind the words and the next comes after three languages${reduced ? ' (reduced motion)' : ''}`, async ({ page }) => {
      await withPictures(page, ['Demo night', BLUE], ['Build day', GOLD]);
      // Every in-between opacity the first picture is drawn with: it fades in, also with reduced motion.
      await page.addInitScript(() => {
        const seen = ((window as unknown as { __fade: number[] }).__fade = []) as number[];
        // The first greeting can finish while the picture loads and fades in.
        const langs = ((window as unknown as { __langs: string[] }).__langs = []) as string[];
        let previous = '';
        const tick = () => {
          const lang = document.querySelector<HTMLElement>('.wi-slot[data-front]')?.dataset.lang;
          if (lang && lang !== previous) {
            if (previous) langs.push(previous);
            previous = lang;
          }
          const layer = document.querySelector('.wi-pictures:not([data-settled])');
          if (layer) seen.push(+getComputedStyle(layer).opacity);
          requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
      });
      await openIntro(page, { reduced });
      await expect(top(page)).toHaveAttribute('alt', 'Demo night');
      await expect(overlay(page).getByRole('img', { name: 'Demo night' })).toBeVisible();
      await expect(page.locator('.wi-pictures')).toHaveAttribute('data-settled', '');
      await expectRefraction(page);
      expect((await page.evaluate(() => (window as unknown as { __fade: number[] }).__fade)).filter((o) => o > 0.05 && o < 0.95).length).toBeGreaterThan(5);
      // It fills the screen and moves nothing: the words are where they always are.
      const { width, height } = page.viewportSize()!;
      expect(await top(page).boundingBox()).toEqual({ x: 0, y: 0, width, height });
      const words = await front(page).evaluate((e) => { const b = e.parentElement!.getBoundingClientRect(); return b.top + b.height / 2; });
      expect(Math.abs(words - height / 2)).toBeLessThan(1);
      let langs: string[] = [];
      while ((await top(page).getAttribute('alt')) === 'Demo night' && langs.length < 5) {
        const lang = (await front(page).getAttribute('data-lang'))!;
        await expect(front(page)).not.toHaveAttribute('data-lang', lang, { timeout: 6000 });
        await page.waitForTimeout(300);
        langs = await page.evaluate(() => (window as unknown as { __langs: string[] }).__langs);
      }
      expect(langs).toHaveLength(3);
      await expect(top(page)).toHaveAttribute('alt', 'Build day');
      // Once it has faded in it is all there is to draw: what was under it cost frames when the screen leaves.
      await expect(page.locator('.wi-pictures')).toHaveAttribute('data-settled', '');
      await expectRefraction(page);
      await expect(page.locator('.wi-picture')).toHaveCount(1);
      await expect(page.locator('[data-wi-standin]')).toBeHidden();
      // Only the one on top is described, and only opacity changes.
      await expect(overlay(page).getByRole('img')).toHaveCount(1);
      await expect(top(page)).toHaveCSS('transform', 'none');
      await page.keyboard.press('Enter');
      await expect(overlay(page)).toHaveCount(0, { timeout: 15_000 });
    });
  }

  test('a press fades the picture away with the rest', async ({ page }, info) => {
    await withPictures(page, ['Demo night', WHITE]);
    await openIntro(page);
    await expect(top(page)).toBeVisible();
    await pressAnywhere(page, info);
    // The lowest opacity the picture's layer reaches before the screen goes.
    const least = await page.evaluate(() => new Promise<number>((done) => {
      let low = 1;
      const tick = () => {
        const layer = document.querySelector('.wi-pictures')?.closest('[data-wi-backdrop]');
        if (!layer) return done(low);
        low = Math.min(low, +getComputedStyle(layer).opacity);
        requestAnimationFrame(tick);
      };
      tick();
    }));
    expect(least).toBe(0);
    await expect(overlay(page)).toHaveCount(0);
  });

  test('with none, or when they can’t be read, the screen is as it always was', async ({ page }) => {
    await withPictures(page);
    await openIntro(page);
    await page.waitForLoadState('networkidle');
    await expect(overlay(page).locator('.wi-pictures')).toHaveCount(0);
    await withPictures(page, ['Demo night', BLUE]);
    await openIntro(page, { before: (p) => p.route(`**${PATH}/*`, (r) => r.abort()) });
    await page.waitForTimeout(1500);
    await expect(overlay(page).locator('.wi-pictures')).toHaveCount(0);
    await expect(front(page)).toBeVisible();
  });
});
