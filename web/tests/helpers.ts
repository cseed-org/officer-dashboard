import { type APIRequestContext, type Browser, expect, type Locator, type Page, test } from '@playwright/test';

export type Theme = 'light' | 'dark';
export const THEMES: Theme[] = ['light', 'dark'];

/** Save a theme preference before any page script runs (as the Settings page would). */
export async function useTheme(page: Page, theme: Theme) {
  await page.addInitScript((t) => {
    try {
      if (!sessionStorage.getItem('e2e-theme-set')) {
        localStorage.setItem('cseed-theme', t);
        sessionStorage.setItem('e2e-theme-set', '1');
      }
    } catch {
      /* about:blank */
    }
  }, theme);
}

/** A test deployment's DEV_AUTH_KEY, when the server under test requires one. */
export const devKeyParam = process.env.E2E_DEV_AUTH_KEY ? `&key=${encodeURIComponent(process.env.E2E_DEV_AUTH_KEY)}` : '';

/** Post the dev login form, with the key when the server needs one. */
export const postDevLogin = (request: APIRequestContext, fields: Record<string, string>) =>
  request.post('/auth/dev', { form: { ...fields, ...(process.env.E2E_DEV_AUTH_KEY ? { key: process.env.E2E_DEV_AUTH_KEY } : {}) }, maxRedirects: 0 });

/** Sign in without opening a page. A refused account answers 302. */
export async function devSession(page: Page, as: string) {
  expect((await postDevLogin(page.request, { as })).status(), `dev login as ${as}`).toBe(303);
}

/**
 * Sign in through the dev login form (POST /auth/dev; a GET only shows a confirmation page)
 * with `as`/`user` or `discord`, then open where the server redirected.
 */
export async function devSignIn(page: Page, fields: { as?: string; user?: string; discord?: string; onboarding?: 'reset'; orgsetup?: 'reset' }, next = '/') {
  // Session rotation invalidates the previous page's in-flight API calls. Dispose that
  // document first so a late 401 cannot redirect the newly authenticated page.
  if (page.url() !== 'about:blank') await page.goto('about:blank');
  const res = await postDevLogin(page.request, { ...fields, next });
  // 303 after a sign-in; 302 to /login?error=… when the account is refused.
  expect([302, 303], `dev login ${JSON.stringify(fields)} failed; is the API (API_ORIGIN) running with DEV_AUTH?`).toContain(res.status());
  return page.goto(res.headers()['location'] ?? '/');
}

/**
 * Sign in as the dashboard owner (owner controls). Dev login hands out ownership only on a
 * local server without DEV_AUTH_KEY, so tests that need it skip on keyed test deployments.
 */
export const ownerLoginAvailable = !process.env.E2E_DEV_AUTH_KEY;
export async function devLoginOwner(page: Page) {
  await devSignIn(page, { as: 'owner' });
  await expect(page).toHaveURL(/\/$/);
}

export async function devLogin(page: Page, as: 'coordinator' | 'officer' | 'owner') {
  await devSignIn(page, { as });
  await expect(page).toHaveURL(/\/$/);
}

export const isPhone = (page: Page) => page.viewportSize()!.width < 768;

/** A fresh 18-digit Discord user id. */
export const discordId = () => `9${String(Date.now()).padStart(13, '0')}${Math.floor(Math.random() * 1e4).toString().padStart(4, '0')}`;

/** The dashboard tour won't start for whoever is signed in. */
export const markTourSeen = (page: Page) => page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });

/** Another officer in a browser context of their own. */
export async function officer(browser: Browser, as: 'coordinator' | 'officer') {
  const ctx = await browser.newContext({ baseURL: test.info().project.use.baseURL, locale: 'en-US', timezoneId: 'America/Los_Angeles' });
  const page = await ctx.newPage();
  await devSignIn(page, { as });
  await markTourSeen(page);
  return { ctx, page };
}

/**
 * devLogin, with the dashboard tour marked seen. It starts by itself on Home and covers the
 * page, so tests that use Home, the menu or the search button sign in with this.
 */
export async function devLoginSkipTour(page: Page, as: 'coordinator' | 'officer' | 'owner') {
  await devLogin(page, as);
  const r = await markTourSeen(page);
  expect(r.ok(), `PUT /api/me/prefs → ${r.status()}`).toBe(true);
  await page.reload();
}

/**
 * Expected HTTP failures: /login probes /api/me while signed out, and /login probes
 * /auth/dev/info, which only dev builds with DEV_AUTH=1 answer.
 */
const EXPECTED_FAILURES = [/\/api\/me → 401$/, /\/auth\/dev\/info\b.*→ 404$/];

/** Collect console errors, uncaught exceptions and unexpected failed requests. */
export function watchErrors(page: Page): string[] {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`));
  page.on('console', (m) => {
    // The browser's "Failed to load resource" line carries no URL; responses are checked below.
    if (m.type() === 'error' && !m.text().startsWith('Failed to load resource')) errors.push(`console: ${m.text()}`);
  });
  page.on('response', (r) => {
    if (r.status() < 400) return;
    const line = `${new URL(r.url()).pathname}${new URL(r.url()).search} → ${r.status()}`;
    if (!EXPECTED_FAILURES.some((re) => re.test(line))) errors.push(`http: ${line}`);
  });
  return errors;
}

/** Islands hydrated and no loading skeletons left. */
export async function settle(page: Page) {
  await page.waitForFunction(() => !document.querySelector('astro-island[ssr]'), null, { timeout: 20_000 });
  await expect(page.locator('main [aria-busy="true"]')).toHaveCount(0, { timeout: 20_000 });
}

/** Elements wider than the viewport (the page must never scroll sideways). */
export async function overflow(page: Page) {
  return page.evaluate(() => {
    const vw = document.documentElement.clientWidth;
    const out: string[] = [];
    if (document.documentElement.scrollWidth > vw + 1) out.push(`document scrollWidth ${document.documentElement.scrollWidth} > ${vw}`);
    return out;
  });
}

/** Elements in the page's own flow that stick out of the right edge (scroll containers clip their own overflow). */
export async function pastEdge(page: Page) {
  return page.evaluate(() => {
    const inner = document.documentElement.clientWidth;
    const out: string[] = [];
    const scrolls = (el: Element | null) => {
      for (; el && el !== document.body; el = el.parentElement) {
        const o = getComputedStyle(el).overflowX;
        if (o === 'auto' || o === 'scroll' || o === 'hidden' || o === 'clip') return true;
      }
      return false;
    };
    for (const el of document.querySelectorAll('main *')) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0 || r.right <= inner + 1) continue;
      const cs = getComputedStyle(el);
      if (cs.position === 'fixed' || cs.visibility === 'hidden') continue;
      if (!scrolls(el.parentElement)) out.push(`${el.tagName.toLowerCase()}.${String((el as HTMLElement).className).split(' ')[0]} right=${Math.round(r.right)}`);
    }
    return out.slice(0, 5);
  });
}

/** The panel/drawer open on top of the page, if any. */
export const openDialog = (page: Page) => page.locator('dialog[open]');

/** The app's own question before something hard to take back (components/ask.tsx). */
export const question = (page: Page) => page.locator('dialog[data-ask][open]');
/** Answers it, and returns what it said. */
export async function answer(page: Page, yes = true) {
  const text = await question(page).innerText();
  await question(page).locator(yes ? '[data-confirm-go]' : '[data-confirm-no]').click();
  // Closed, it still fades out over the page, with a button named like the one that asked.
  await expect(page.locator('dialog[data-ask]').filter({ visible: true })).toHaveCount(0);
  return text;
}

/** An item of the open record's More menu, which it opens. */
export async function moreMenu(page: Page, item: string) {
  await openDialog(page).getByRole('button', { name: /^More actions/ }).click();
  return page.getByRole('menuitem', { name: item, exact: true });
}

/** Escape out of a form that has just saved. The form ignores Escape until its save has settled. */
export async function escapeSaved(page: Page, form: string) {
  await expect(async () => {
    await page.keyboard.press('Escape');
    await expect(page.locator(`${form}[open]`)).toHaveCount(0, { timeout: 500 });
  }).toPass({ timeout: 15_000 });
}

/** Open a fold-away section (Fold.tsx) of a form, if it is closed. */
export async function openFold(scope: Locator, name: string | RegExp) {
  const button = scope.getByRole('button', { name, expanded: false });
  if (await button.count()) await button.click();
  await expect(scope.getByRole('button', { name, expanded: true })).toBeVisible();
}

/** Create an event through the API: a draft of the Events team on 11 March 2027, unless data says otherwise. */
export async function makeEvent(page: Page, data: Record<string, unknown> = {}) {
  const r = await page.request.post('/api/events', {
    data: { name: `E2E event ${Date.now().toString(36)}`, hostTeamIds: ['team-events'], startsAt: '2027-03-11T18:00:00-08:00', endsAt: '2027-03-11T20:00:00-08:00', ...data },
  });
  expect(r.ok(), `POST /api/events → ${r.status()} ${await r.text()}`).toBe(true);
  return (await r.json()).event as { id: string; name: string };
}

/** Open the event's form, its text editor ready (it loads after the form). */
export async function editEvent(page: Page, id: string) {
  await page.goto(`/events?edit=${id}`);
  await settle(page);
  const form = page.locator('dialog#editor');
  await expect(form.getByLabel('Event name')).toBeVisible();
  await expect(form.locator('.rt-doc')).toHaveAttribute('contenteditable', 'true');
}

/** The event form's date and times: one day, with an end that may fall on the next one. */
export async function fillWhen(editor: Locator, date: string, starts: string, ends?: string) {
  await editor.getByLabel('Date', { exact: true }).fill(date);
  await editor.getByLabel('Starts', { exact: true }).fill(starts);
  if (ends) await editor.getByLabel('Ends', { exact: true }).fill(ends);
}

/** Open record pop-ups at the side (the remembered choice), before any page script runs. */
export const popupsAtSide = (page: Page) => page.addInitScript(() => localStorage.setItem('cseed-record-view', 'side'));

/** A design request draft kept in this tab for the signed-in person; the result reads it back. */
export async function keepDesignDraft(page: Page) {
  const key = `cseed-design-draft:${(await (await page.request.get('/api/me')).json()).user.id}`;
  await page.evaluate((k) => sessionStorage.setItem(k, '{"title":"Kept"}'), key);
  return () => page.evaluate((k) => sessionStorage.getItem(k), key);
}

/** A row of "Upcoming events" on the Design page. */
export const railRow = (page: Page, eventId: string) => page.locator('[data-rail] tbody tr', { has: page.locator(`[data-rail-event="${eventId}"]`) });
/** Pick from that row's ⋯ menu. */
export async function railMore(page: Page, row: Locator, item: string) {
  await row.getByRole('button', { name: /^More for / }).click();
  await page.getByRole('menuitem', { name: item, exact: true }).click();
}

/** On phones a toolbar's filters fold behind one button, which also says how many are on. */
export async function openFilters(page: Page) {
  await page.locator('.tools').first().waitFor();
  const toggle = page.getByRole('button', { name: /^Filters( \d+ on)?$/, expanded: false });
  if (await toggle.isVisible()) await toggle.click();
}
