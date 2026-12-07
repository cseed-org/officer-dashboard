import { expect, test, type Browser, type Page } from '@playwright/test';
import { devSignIn, openDialog, THEMES, useTheme, type Theme } from './helpers';

/**
 * PR screenshots for the rich text editor and live typing (SHOTS=1): an event page and a
 * contact's notes, editing and read-only, at 1440 and 390, light and dark, written to
 * docs/evidence/notion-editor/. One officer edits while another reads, so presence shows.
 */
test.beforeEach(({}, info) => test.skip(!process.env.SHOTS || !['desktop', 'phone'].includes(info.project.name), 'SHOTS=1, desktop and phone'));

const DIR = '../docs/evidence/notion-editor';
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
  await page.screenshot({ path: `${DIR}/${name}-${test.info().project.use.viewport?.width}-${theme}.png` });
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

      // Contact notes: B edits on Manage while A reads Overview.
      await a.page.goto(`/contacts?person=${c.id}`);
      await b.page.goto(`/contacts?person=${c.id}`);
      await openDialog(b.page).getByRole('tab', { name: 'Manage', exact: true }).click();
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
