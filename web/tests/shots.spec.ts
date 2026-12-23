import { expect, test, type Browser, type Page } from '@playwright/test';
import { ACCESS_SYNC, INTEGRATIONS, mockAdvanced, STEPS } from './advanced-fixtures';
import { devLogin, devSignIn, openDialog, popupsAtSide, settle, THEMES, useTheme, type Theme } from './helpers';
import { openSettings } from './settings-helpers';
import { shotsDir } from './shots';

/**
 * Review screenshots only: what these pages do is tested elsewhere. From web/:
 *   SHOTS=1 npx playwright test tests/shots.spec.ts --project=desktop --project=phone
 *   SHOTS=admin …   one set: pages, admin, rich-text, side-panels or settings-panels
 * Pictures go to tmp/shots/<set>/ (shots.ts).
 */
const SETS = {
  pages: [
    { name: 'home', route: '/' },
    { name: 'events', route: '/events' },
    { name: 'event-detail', route: '/events?id=event-hack-night' },
    { name: 'finance', route: '/finance' },
    { name: 'request-detail', route: '/finance?id=req-0005' },
    { name: 'finance-budgets', route: '/finance?tab=budgets' },
    { name: 'finance-reports', route: '/finance?tab=reports' },
    { name: 'settings', route: '/settings' },
  ],
  admin: [
    { name: 'accounts', route: '/settings#accounts' },
    { name: 'account-add', route: '/settings?new=1#accounts' },
    { name: 'tokens', route: '/settings#service-tokens' },
    { name: 'token-new', route: '/settings?new=1#service-tokens' },
    { name: 'audit', route: '/settings#audit-log' },
    { name: 'account-menu', route: '/settings#accounts' },
  ],
};

for (const [set, views] of Object.entries(SETS)) {
  test.describe(set, () => {
    const dir = shotsDir(set);
    test.skip(!dir, `set SHOTS=1 or SHOTS=${set}`);
    for (const theme of THEMES) {
      test(`${set} screenshots (${theme})`, async ({ page }, info) => {
        await useTheme(page, theme);
        await devLogin(page, 'coordinator');
        for (const { name, route } of views) {
          await page.goto(route);
          await settle(page);
          if (name === 'account-menu') await page.locator('.row-menu-btn').first().click();
          await page.waitForTimeout(900); // entry motion: count-up ≤600ms, bars 560ms
          const dialog = await openDialog(page).count();
          await page.screenshot({ path: `${dir}/${info.project.name}-${theme}-${name}.png`, fullPage: !dialog });
        }
      });
    }
  });
}

/** The rich text editor and live typing: one officer edits while another reads, so presence shows. */
test.describe('rich-text', () => {
  const dir = shotsDir('rich-text');
  test.beforeEach(({}, info) => test.skip(!dir || info.project.name === 'tablet', 'set SHOTS=1 or SHOTS=rich-text; desktop and phone'));

  const DESCRIPTION = [
    '## What to expect',
    'Three founders on their first year, then questions from the room.',
    '- Doors at 5:45, talk at 6\n- Pizza after',
    '* [x] Book the room\n* [ ] Order pizza',
    '> Bring a question you would ask an investor.',
  ].join('\n\n');

  async function officer(browser: Browser, as: 'coordinator' | 'officer', theme: Theme) {
    const u = test.info().project.use;
    const ctx = await browser.newContext({ baseURL: u.baseURL, viewport: u.viewport, deviceScaleFactor: u.deviceScaleFactor, isMobile: u.isMobile, hasTouch: u.hasTouch, locale: 'en-US', timezoneId: 'America/Los_Angeles' });
    const page = await ctx.newPage();
    await useTheme(page, theme);
    await devSignIn(page, { as });
    await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
    return { ctx, page };
  }

  const shot = async (page: Page, name: string, theme: Theme) => {
    await page.waitForTimeout(500);
    await page.screenshot({ path: `${dir}/${name}-${test.info().project.use.viewport?.width}-${theme}.png` });
  };

  for (const theme of THEMES) {
    test(`event description and contact notes, editing and read-only (${theme})`, async ({ browser }) => {
      const a = await officer(browser, 'coordinator', theme);
      const b = await officer(browser, 'officer', theme);
      const ev = (await (await a.page.request.post('/api/events', { data: { name: 'Founder stories', hostTeamIds: ['team-events'], startsAt: '2027-03-11T18:00:00-08:00', endsAt: '2027-03-11T20:00:00-08:00', location: 'The Nest · Room 250', description: DESCRIPTION } })).json()).event;
      const c = (await (await a.page.request.post('/api/contacts', { data: { name: 'Jordan Lee', org: 'Northwind Ventures', role: 'Partner', type: 'speaker', notes: '## Talk ideas\n\n- First hires\n- Fundraising in a downturn\n\nPrefers mornings. Site: https://example.com' } })).json()).contact;
      try {
        // Event: A edits the description while B reads the event page.
        await b.page.goto(`/events?id=${ev.id}`);
        await a.page.goto(`/events?edit=${ev.id}`);
        const desc = openDialog(a.page).getByRole('textbox', { name: /^Description/ });
        await expect(desc).toHaveAttribute('contenteditable', 'true');
        await desc.click();
        await a.page.keyboard.press('ControlOrMeta+End');
        await a.page.keyboard.press('Enter');
        await a.page.keyboard.press('Enter');
        await a.page.keyboard.type('Hosted with the ');
        await expect(b.page.locator('[data-event-description] [data-rt-peers]')).toBeVisible();
        await desc.scrollIntoViewIfNeeded();
        await shot(a.page, 'event-editing', theme);
        await b.page.locator('[data-event-description]').scrollIntoViewIfNeeded();
        await shot(b.page, 'event-read-only', theme);
        await a.page.mouse.move(0, 0); // so the pointer does not hover an item and pick it
        await a.page.keyboard.type('/');
        await expect(a.page.getByRole('listbox')).toBeVisible();
        await shot(a.page, 'event-slash-menu', theme);
        await a.page.keyboard.press('Escape');

        // Contact notes: B edits while A reads Overview.
        await a.page.goto(`/contacts?person=${c.id}`);
        await b.page.goto(`/contacts?person=${c.id}`);
        await openDialog(b.page).getByRole('button', { name: 'Edit', exact: true }).click();
        const notes = openDialog(b.page).getByRole('textbox', { name: 'General notes' });
        await expect(notes).toHaveAttribute('contenteditable', 'true');
        await notes.click();
        await b.page.keyboard.press('ControlOrMeta+End');
        await b.page.keyboard.press('Enter');
        await b.page.keyboard.type('[] Send the date');
        await expect(openDialog(a.page).locator('[data-rt-peers]')).toBeVisible();
        await notes.scrollIntoViewIfNeeded();
        await shot(b.page, 'contact-notes-editing', theme);
        // The read-only notes sit below the fold at 390: bring them and who is typing into view.
        await openDialog(a.page).locator('[data-rich-text-view]').filter({ hasText: 'Send the date' }).scrollIntoViewIfNeeded();
        await shot(a.page, 'contact-notes-read-only', theme);
      } finally {
        await a.page.request.delete(`/api/events/${ev.id}`);
        await a.page.request.delete(`/api/contacts/${c.id}`);
        await a.ctx.close();
        await b.ctx.close();
      }
    });
  }
});

test.describe('side-panels', () => {
  const dir = shotsDir('side-panels');
  test.beforeEach(({}, info) => test.skip(!dir || info.project.name === 'tablet', 'set SHOTS=1 or SHOTS=side-panels; desktop and phone'));

  const shot = async (page: Page, name: string, theme: Theme) => {
    await expect.poll(() => openDialog(page).first().evaluate((d) => d.getAnimations().length)).toBe(0);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${dir}/${name}-${test.info().project.use.viewport?.width}-${theme}.png` });
  };

  for (const theme of THEMES) {
    test(`side panel, handle, wide and full page (${theme})`, async ({ page }) => {
      await useTheme(page, theme);
      await popupsAtSide(page);
      await devLogin(page, 'coordinator');
      await page.request.put('/api/me/prefs', { data: { dashboardTutorialSeen: true } });
      await page.goto('/events?id=event-hack-night');
      await settle(page);
      await shot(page, 'panel-default', theme);

      if (test.info().project.name === 'desktop') {
        const handle = openDialog(page).locator('.drawer-resize');
        await handle.hover();
        await shot(page, 'panel-handle-hover', theme);
        await page.mouse.move(700, 450);
        await handle.focus();
        await page.keyboard.press('Home');
        await page.keyboard.press('Shift+ArrowLeft');
        await page.keyboard.press('Shift+ArrowRight');
        await shot(page, 'panel-narrow-focus', theme);
        await page.keyboard.press('End');
        for (let i = 0; i < 4; i++) await page.keyboard.press('Shift+ArrowRight');
        await page.mouse.move(700, 450);
        await shot(page, 'panel-wide', theme);
        // Mid-drag past 85%: the snap preview.
        const box = (await handle.boundingBox())!;
        await page.mouse.move(box.x + 4, 450);
        await page.mouse.down();
        await page.mouse.move(80, 450, { steps: 6 });
        await page.waitForTimeout(300);
        await page.screenshot({ path: `${dir}/panel-snap-1440-${theme}.png` });
        await page.keyboard.press('Escape').catch(() => {});
        await page.mouse.up();
        await page.evaluate(() => localStorage.removeItem('cseed-drawer-w:event-panel'));
      } else {
        await openDialog(page).getByRole('button', { name: 'Open as full page' }).click();
      }
      await page.goto('/events/event-hack-night');
      await settle(page);
      await shot(page, 'page-event', theme);
      await page.goto('/requests/req-0005');
      await settle(page);
      await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
      await page.locator('[data-drawer-copy-link]').click();
      await shot(page, 'page-request-copied', theme);
      await page.goto('/officers/user-priya');
      await settle(page);
      await shot(page, 'page-person', theme);
      // The panels for the same records.
      await page.goto('/finance?id=req-0005');
      await settle(page);
      await shot(page, 'panel-request', theme);
      await page.goto('/officers?person=user-priya');
      await settle(page);
      await shot(page, 'panel-person', theme);
    });
  }
});

/** Settings' server panels, well and needing attention, with the API answered in the page (advanced-fixtures.ts). */
test.describe('settings-panels', () => {
  const dir = shotsDir('settings-panels');
  test.beforeEach(({}, info) => test.skip(!dir || info.project.name !== 'desktop', 'set SHOTS=1 or SHOTS=settings-panels; one project takes both widths'));

  for (const width of [1440, 390]) for (const theme of THEMES) {
    const shot = async (page: Page, name: string) => {
      await page.waitForTimeout(500);
      await page.screenshot({ path: `${dir}/${width}-${theme}-${name}.png`, animations: 'disabled' });
    };

    test(`server panels at ${width} px (${theme})`, async ({ page }) => {
      await useTheme(page, theme);
      await page.setViewportSize({ width, height: 900 });
      await mockAdvanced(page, 'owner');
      await page.goto('/settings#connections');
      await expect(page.locator('[data-connection]').first()).toBeVisible();
      for (const id of ['connections', 'google-accounts', 'backups', 'install-steps', 'sign-in-list']) {
        await openSettings(page, id);
        await shot(page, id);
      }
    });

    // A broken Drive, overdue backups, a paused sync whose token expires soon.
    test(`Connections needing attention at ${width} px (${theme})`, async ({ page }) => {
      await useTheme(page, theme);
      await page.setViewportSize({ width, height: 900 });
      await mockAdvanced(page, 'owner', { overrides: {
        '/api/setup/status': {
          integrations: INTEGRATIONS.map((i) => (i.key === 'drive' ? { ...i, state: 'error', detail: 'Google Drive access expired or was revoked. Reconnect it in Settings > Google accounts.' } : i)),
          steps: STEPS.map((s) => (s.key === 'backups' ? { ...s, state: 'todo', detail: 'No backup has succeeded yet.' } : s.key === 'access-sync' ? { ...s, state: 'todo', detail: 'Paused after repeated failures.' } : s)),
        },
        '/api/admin/access-sync': { ...ACCESS_SYNC, configured: true, started: true, paused: true, pausedReason: 'owner', canManage: true, groupId: 'g1', groupName: 'Officers (dashboard)',
          token: { status: 'active', expiresOn: '2026-12-15T00:00:00.000Z', expiringSoon: true, error: null } },
      } });
      await page.goto('/settings#connections');
      await expect(page.locator('[data-needs-attention]')).toBeVisible();
      await shot(page, 'attention');
      await openSettings(page, 'sign-in-list');
      await shot(page, 'cloudflare');
      // Officers: the one red line that links here.
      await page.route('**/api/officers', (r) => r.fulfill({ json: { officers: [], subteams: [], canManage: true } }));
      await page.route('**/api/invites', (r) => r.fulfill({ json: { invites: [], dmConfigured: false, accessSync: true } }));
      await page.route('**/api/contacts*', (r) => r.fulfill({ json: { items: [] } }));
      await page.goto('/officers');
      await expect(page.locator('[data-access-sync-attention]')).toBeVisible();
      await shot(page, 'officers');
    });
  }
});
