import { expect, type Page, test } from '@playwright/test';
import { devLogin, devLoginSkipTour, overflow, settle, THEMES, useTheme, watchErrors } from './helpers';

/** The dashboard tour: six stops on their own pages, once for everyone, again from Settings (ui/tour/). */

const tour = (page: Page) => page.locator('[data-tour-dialog]');
const card = (page: Page) => tour(page).locator('.tour-card');
const button = (page: Page, name: string) => tour(page).getByRole('button', { name, exact: true });
const phone = (page: Page) => page.viewportSize()!.width < 768;
const seen = async (page: Page) => (await (await page.request.get('/api/me/prefs')).json()).dashboardTutorialSeen as boolean;
const setSeen = async (page: Page, value: boolean) => expect((await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: value } })).ok()).toBe(true);

interface Stop { title: string; path: string; target: string }
const stops = (page: Page): Stop[] => [
  { title: 'Home', path: '/', target: '[data-tour="edit"]' },
  { title: 'Calendar', path: '/calendar', target: '#orgcal-new' },
  { title: 'Events', path: '/events', target: '[data-new-event]' },
  { title: 'People', path: '/members', target: '.tools-search' },
  { title: 'Requests & Finance', path: '/finance', target: '[data-new-request]' },
  { title: 'Settings', path: '/', target: phone(page) ? '[data-nav-toggle]' : '.nav-gear' },
];
/** The stop is up, on its page, with its control in the hole and the card beside it. */
async function atStop(page: Page, n: number) {
  const s = stops(page)[n - 1]!;
  await expect(card(page)).toHaveAttribute('data-tour-step', String(n));
  await expect(card(page)).toHaveAttribute('data-tour-ready', '');
  await expect(tour(page).getByRole('heading')).toHaveText(s.title);
  await expect.poll(() => new URL(page.url()).pathname).toBe(s.path);
  await expect(page.locator('.is-tour-target')).toHaveCount(1);
  await expect(page.locator(`${s.target}.is-tour-target`)).toBeVisible();
}
/** Signed in with the tour still ahead, on Home. */
async function openTour(page: Page, as: 'officer' | 'coordinator' = 'officer') {
  await devLoginSkipTour(page, as);
  await setSeen(page, false);
  await page.goto('/');
  await atStop(page, 1);
}
/** Long enough for a tour that was going to start to have done so. */
const stillNothing = async (page: Page) => {
  await page.waitForTimeout(1500);
  await expect(tour(page)).toHaveCount(0);
};

for (const theme of THEMES) {
  test(`six stops, each on its own page beside a real control (${theme})`, async ({ page }, info) => {
    await useTheme(page, theme);
    const errors = watchErrors(page);
    await openTour(page);
    for (let n = 1; n <= 6; n++) {
      await atStop(page, n);
      await expect(card(page)).toContainText(`${n} of 6`);
      const vp = page.viewportSize()!;
      // The hole is the control and 8px around it on all four sides, kept 4px inside the screen.
      await expect(async () => {
        const t = (await page.locator('.is-tour-target').boundingBox())!;
        const hole = await tour(page).locator('[data-tour-hole]').evaluate((e) => {
          const at = (name: string) => Number(e.getAttribute(name));
          return { left: at('x'), top: at('y'), right: at('x') + at('width'), bottom: at('y') + at('height') };
        });
        const around = { left: Math.max(4, t.x - 8), top: Math.max(4, t.y - 8), right: Math.min(vp.width - 4, t.x + t.width + 8), bottom: Math.min(vp.height - 4, t.y + t.height + 8) };
        for (const side of ['left', 'top', 'right', 'bottom'] as const) expect(Math.abs(hole[side] - around[side]), `stop ${n}: ${side} of the hole`).toBeLessThan(1.5);
      }).toPass({ timeout: 10_000 });
      const target = (await page.locator('.is-tour-target').boundingBox())!;
      const c = (await card(page).boundingBox())!;
      // The card is on the screen without covering the control.
      expect(c.x).toBeGreaterThanOrEqual(0);
      expect(c.y).toBeGreaterThanOrEqual(0);
      expect(c.x + c.width).toBeLessThanOrEqual(vp.width);
      expect(c.y + c.height).toBeLessThanOrEqual(vp.height);
      expect(c.x < target.x + target.width && target.x < c.x + c.width && c.y < target.y + target.height && target.y < c.y + c.height, `stop ${n}: the card covers its control`).toBe(false);
      expect(await overflow(page)).toEqual([]);
      await page.waitForTimeout(400);
      await page.screenshot({ path: info.outputPath(`tour-${n}-${theme}.png`) });
      if (n < 6) await button(page, 'Next').click();
    }
    // Finish is the only way out now, and Home is as it opened: at its top.
    await expect(button(page, 'Skip tour')).toHaveCount(0);
    expect(await page.evaluate(() => scrollY)).toBe(0);
    await button(page, 'Finish').click();
    await expect(tour(page)).toHaveCount(0);
    await expect(page.locator('.is-tour-target')).toHaveCount(0);
    await expect.poll(() => seen(page)).toBe(true);
    // Nothing was touched on the way: Home is not being edited.
    await expect(page.locator('.blocks.is-editing')).toHaveCount(0);
    expect(errors).toEqual([]);
  });
}

test('the words fit what the viewer may do', async ({ page }) => {
  for (const as of ['officer', 'coordinator'] as const) {
    await openTour(page, as);
    const me = await (await page.request.get('/api/me')).json();
    const may = (p: string) => me.user.isOwner || me.permissions.includes(p);
    expect(may('approve_purchases') && may('organization_settings'), `the seeded ${as}`).toBe(as === 'coordinator');
    for (let n = 1; n < 5; n++) { await button(page, 'Next').click(); await atStop(page, n + 1); }
    const text = tour(page).locator('#tour-text');
    if (as === 'coordinator') await expect(text).toContainText('Purchase requests to approve');
    else { await expect(text).toContainText('Ask before you buy'); await expect(text).not.toContainText('approve'); }
    await button(page, 'Next').click();
    await atStop(page, 6);
    if (as === 'coordinator') await expect(text).toContainText('Club links, their icons and the welcome pictures');
    else await expect(text).not.toContainText('Club links');
    if (phone(page)) await expect(text).toContainText('Open the menu');
    await button(page, 'Finish').click();
    await expect.poll(() => seen(page)).toBe(true);
  }
});

test('it runs once: skipped here, it does not start on another device', async ({ page, browser }) => {
  await openTour(page);
  await button(page, 'Next').click();
  await atStop(page, 2);
  await button(page, 'Skip tour').click();
  await expect(tour(page)).toHaveCount(0);
  await expect.poll(() => seen(page)).toBe(true);
  await page.goto('/');
  await settle(page);
  await stillNothing(page);
  // Where onboarding lands: it starts the tour only for those who still have it ahead.
  await page.goto('/?tutorial=onboarding');
  await settle(page);
  await stillNothing(page);
  const other = await (await browser.newContext({ viewport: page.viewportSize() })).newPage();
  await devLogin(other, 'officer');
  await settle(other);
  await stillNothing(other);
  await other.context().close();
});

test('finished on another device, it neither goes on nor starts here', async ({ page }) => {
  await openTour(page);
  await button(page, 'Next').click();
  await atStop(page, 2);
  await setSeen(page, true); // their phone, meanwhile
  await page.reload();
  await settle(page);
  await stillNothing(page);
  // One that was waiting for a pop-up to close asks again before it starts.
  await setSeen(page, false);
  await page.addInitScript(() => addEventListener('DOMContentLoaded', () => {
    const d = document.createElement('dialog');
    d.id = 'in-the-way';
    d.textContent = 'A pop-up';
    document.body.append(d);
    d.show();
  }));
  await page.goto('/');
  await settle(page);
  await stillNothing(page);
  await setSeen(page, true);
  await page.locator('#in-the-way').evaluate((d: HTMLDialogElement) => d.close());
  await stillNothing(page);
});

test('another officer signing in, in a second tab, ends the tour here and is not marked as having had it', async ({ page }) => {
  const signIn = (as: string) => page.request.post('/auth/dev', { form: { as, ...(process.env.E2E_DEV_AUTH_KEY ? { key: process.env.E2E_DEV_AUTH_KEY } : {}) }, maxRedirects: 0 });
  await openTour(page);
  await button(page, 'Next').click();
  await atStop(page, 2);
  await signIn('coordinator');
  await setSeen(page, false);
  await page.evaluate(() => window.dispatchEvent(new Event('focus'))); // back to this tab
  await expect(tour(page)).toHaveCount(0);
  await stillNothing(page);
  expect(await seen(page)).toBe(false);
  await signIn('officer');
  expect(await seen(page)).toBe(false);
});

test('a pop-up opened while the tour’s code loads is not covered', async ({ page }) => {
  await devLoginSkipTour(page, 'officer');
  await setSeen(page, false);
  let release!: () => void;
  const held = new Promise<void>((resolve) => { release = resolve; });
  await page.route(/\/Tour(\.[\w-]+)?\.(js|tsx)(\?.*)?$/, async (route) => { await held; await route.continue(); });
  await page.goto('/');
  // Home was calm and the tour is on its way; only its code is missing.
  await expect.poll(() => page.evaluate(() => sessionStorage.getItem('cseed-tour'))).not.toBeNull();
  await page.keyboard.press('Control+k');
  await expect(page.locator('.palette[open]')).toBeVisible();
  release();
  await stillNothing(page);
  await page.keyboard.press('Escape');
  await atStop(page, 1);
});

test('it starts on Home only, and waits there for an officer who came by a link', async ({ page }) => {
  await devLoginSkipTour(page, 'officer');
  await setSeen(page, false);
  await page.goto('/events');
  await settle(page);
  await stillNothing(page);
  await page.goto('/');
  await atStop(page, 1);
  // Left halfway for a page that isn't a stop: not seen, so Home offers it again from the start.
  await button(page, 'Next').click();
  await atStop(page, 2);
  await page.goto('/design');
  await settle(page);
  await stillNothing(page);
  expect(await seen(page)).toBe(false);
  await page.goto('/');
  await atStop(page, 1);
});

test('keyboard: arrows move, the focus stays in the tour and Escape gives it back', async ({ page }) => {
  await openTour(page);
  await expect(tour(page).getByRole('heading')).toBeFocused();
  await page.keyboard.press('ArrowLeft'); // nothing before the first stop
  await atStop(page, 1);
  await page.keyboard.press('ArrowRight');
  await atStop(page, 2);
  await expect(tour(page).getByRole('heading')).toBeFocused();
  for (const key of ['Tab', 'Tab', 'Tab', 'Tab', 'Tab', 'Shift+Tab', 'Shift+Tab', 'Shift+Tab', 'Shift+Tab']) {
    await page.keyboard.press(key);
    expect(await page.evaluate(() => !!document.activeElement?.closest('[data-tour-dialog]')), key).toBe(true);
  }
  // A click on the dimmed page doesn't lose the keyboard, and other shortcuts don't open over it.
  await page.mouse.click(page.viewportSize()!.width / 2, page.viewportSize()!.height / 2);
  await page.keyboard.press('Control+k');
  await page.keyboard.press('Control+,');
  await expect(page.locator('dialog[open]')).toHaveCount(1);
  await page.keyboard.press('ArrowLeft');
  await atStop(page, 1);
  await page.keyboard.press('Escape');
  await expect(tour(page)).toHaveCount(0);
  await expect(page.locator('#main')).toBeFocused();
  await expect.poll(() => seen(page)).toBe(true);
});

test('the browser’s Back goes back a stop', async ({ page }) => {
  await openTour(page);
  await button(page, 'Next').click();
  await atStop(page, 2);
  await page.goBack();
  await atStop(page, 1);
  await button(page, 'Next').click();
  await atStop(page, 2);
  await button(page, 'Skip tour').click();
  await expect(tour(page)).toHaveCount(0);
  await expect.poll(() => seen(page)).toBe(true);
  await page.goBack();
  await settle(page);
  await stillNothing(page);
});

test('it waits for pop-ups, the menu, editing and typed text', async ({ page }) => {
  await devLoginSkipTour(page, 'officer');
  await setSeen(page, false);
  // Open Settings as soon as the page can: the tour must not cover it.
  await page.addInitScript(() => addEventListener('DOMContentLoaded', () => {
    const t = document.createElement('textarea');
    t.id = 'half-written';
    t.value = 'A half-written note';
    document.getElementById('main')?.prepend(t);
  }));
  await page.goto('/');
  await settle(page);
  await stillNothing(page);
  await page.keyboard.press('Control+k');
  await expect(page.locator('.palette[open]')).toBeVisible();
  await page.locator('#half-written').evaluate((e: HTMLTextAreaElement) => { e.value = ''; });
  await stillNothing(page);
  await page.keyboard.press('Escape');
  await expect(page.locator('.palette[open]')).toHaveCount(0);
  if (phone(page)) {
    await page.locator('[data-nav-toggle]').click({ timeout: 5000 });
    await stillNothing(page);
    await page.keyboard.press('Escape');
  } else {
    await page.getByRole('button', { name: 'Edit home' }).click({ timeout: 5000 });
    await stillNothing(page);
    await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  }
  await atStop(page, 1);
});

test('a page that fails and a control that is missing are passed over, never under a dimmed page', async ({ page }) => {
  await openTour(page);
  // Calendar answers with an error; Events comes without its button.
  await page.route('**/calendar', (r) => r.fulfill({ status: 500, body: 'down' }));
  await page.addInitScript(() => {
    if (location.pathname !== '/events') return;
    const hide = document.createElement('style');
    hide.textContent = '[data-new-event] { display: none !important; }';
    const early = new MutationObserver(() => {
      if (!document.head) return;
      early.disconnect();
      document.head.append(hide);
    });
    early.observe(document, { childList: true, subtree: true });
  });
  await button(page, 'Next').click();
  await expect(page).toHaveURL(/\/events$/);
  // While it looks, the card says so and the page isn't dimmed.
  await expect(card(page)).toBeVisible();
  await expect(tour(page)).toContainText('Opening this page…');
  await expect(tour(page).locator('.tour-shade')).toHaveCount(0);
  await atStop(page, 4);
  // The count is of the stops they get.
  await expect(card(page)).toContainText('2 of 4');
  await expect(card(page).locator('.tour-dots li')).toHaveCount(4);
  // Back passes over both as well, without trying them again.
  await button(page, 'Back').click();
  await atStop(page, 1);
  await expect(card(page)).toContainText('1 of 4');
  // Every other page is down: the tour is over, and the officer is still on Home.
  await page.route(/\/(members|finance)$/, (r) => r.abort());
  await button(page, 'Next').click();
  await atStop(page, 6);
  await expect(card(page)).toContainText('2 of 2');
  await button(page, 'Finish').click();
  await expect(tour(page)).toHaveCount(0);
  await expect.poll(() => seen(page)).toBe(true);
});

test('a later stop waits for what is in the way, but not for ever, and nothing typed is lost', async ({ page }) => {
  await openTour(page);
  await page.addInitScript(() => addEventListener('DOMContentLoaded', () => {
    if (location.pathname !== '/calendar') return;
    const d = document.createElement('dialog');
    d.id = 'in-the-way';
    d.innerHTML = '<input aria-label="In the way">';
    document.body.append(d);
    d.show();
    d.querySelector('input')!.value = 'half a sentence';
  }));
  await button(page, 'Next').click();
  await expect(page).toHaveURL(/\/calendar$/);
  await settle(page);
  await stillNothing(page);
  await atStop(page, 2);
  await button(page, 'Skip tour').click();
  await expect(tour(page)).toHaveCount(0);
  await expect(page.getByLabel('In the way')).toHaveValue('half a sentence');
});

test('Skip works while the next page is slow to answer', async ({ page }) => {
  await openTour(page);
  await page.route('**/calendar', () => {}); // never answers
  await button(page, 'Next').click();
  await expect(button(page, 'Opening…')).toBeDisabled();
  await button(page, 'Skip tour').click();
  await expect(tour(page)).toHaveCount(0);
  await expect(page).toHaveURL(/\/$/);
  await expect.poll(() => seen(page)).toBe(true);
});

test('M-081: a failed save never traps the page, is said, and does not bring the tour back here', async ({ page }) => {
  await openTour(page);
  await page.route('**/api/me/prefs', (r) => (r.request().method() === 'PUT' ? r.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'internal', message: 'No' } }) }) : r.continue()));
  await page.keyboard.press('Escape');
  await expect(tour(page)).toHaveCount(0);
  const note = page.locator('[data-tour-unsaved]');
  await expect(note).toContainText('may show again');
  expect(await overflow(page)).toEqual([]);
  await page.goto('/');
  await expect(note).toBeVisible(); // tried again, and it failed again
  await stillNothing(page);
  await page.unroute('**/api/me/prefs');
  await note.getByRole('button', { name: 'Try again' }).click();
  await expect(note).toHaveCount(0);
  await expect.poll(() => seen(page)).toBe(true);
});

test('Settings plays it again, from its own page and over Home', async ({ page }) => {
  await devLoginSkipTour(page, 'officer');
  await page.goto('/settings#tour');
  await page.getByRole('button', { name: 'Replay dashboard tour' }).click();
  await atStop(page, 1);
  expect(new URL(page.url()).search).toBe(''); // Back won't play it once more
  await button(page, 'Next').click();
  await atStop(page, 2); // a replay goes on, though they have seen it
  await button(page, 'Skip tour').click();
  await expect(tour(page)).toHaveCount(0);
  // Over Home it starts once the pop-up has closed, and gives the focus back.
  await page.goto('/');
  await settle(page);
  await page.keyboard.press('Control+,');
  await page.locator('[data-settings] [data-panel="tour"]').click();
  await page.getByRole('button', { name: 'Replay dashboard tour' }).click();
  await expect(page.locator('[data-settings]')).toHaveCount(0);
  await atStop(page, 1);
});

test('reduced motion: nothing slides or fades', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await openTour(page);
  for (const part of ['.tour-card', '.tour-shade']) expect(await tour(page).locator(part).evaluate((e) => getComputedStyle(e).animationName)).toBe('none');
});
