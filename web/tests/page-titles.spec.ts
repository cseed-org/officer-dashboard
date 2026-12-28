import { expect, test, type Locator } from '@playwright/test';
import { devSignIn, pastEdge, settle } from './helpers';

/** Every page with the shared header (AppLayout), and Buildspace's tab with other buttons. */
const PAGES = ['/', '/events', '/finance', '/design', '/officers', '/members', '/contacts', '/meeting-notes', '/analytics', '/buildspace-launchpad', '/buildspace-launchpad?tab=programs', '/settings'];
const WIDTHS: Record<string, number[]> = { phone: [360, 390], tablet: [768, 820], desktop: [1100, 1440] };

const look = (title: Locator) => title.evaluate((el) => {
  const { fontSize, fontWeight, lineHeight, letterSpacing } = getComputedStyle(el);
  const { top, height } = el.getBoundingClientRect();
  const { paddingTop, paddingBottom } = getComputedStyle(el);
  return { type: { fontSize, fontWeight, lineHeight, letterSpacing }, top: top + scrollY + parseFloat(paddingTop), height: height - parseFloat(paddingTop) - parseFloat(paddingBottom) };
});

for (const path of PAGES) test(`${path}: the title has the size and place of the Calendar's month, its buttons on the same line`, async ({ page }, info) => {
  const sidebars = info.project.name === 'phone' ? [0] : [64, 232];
  const shapes = WIDTHS[info.project.name]!.flatMap((width) => sidebars.map((sidebar) => ({ width, sidebar })));
  const shape = async ({ width, sidebar }: (typeof shapes)[number]) => {
    await page.setViewportSize({ width, height: 900 });
    if (!sidebar) return;
    await page.evaluate((px) => {
      document.documentElement.dataset.sidebar = px <= 64 ? 'rail' : 'wide';
      document.documentElement.style.setProperty('--sidebar', `${px}px`);
      window.dispatchEvent(new Event('cseed-sidebar'));
    }, sidebar);
    await expect.poll(async () => Math.round((await page.locator('#sidebar').boundingBox())!.width)).toBe(sidebar);
  };

  await devSignIn(page, { as: 'coordinator' }, '/calendar');
  await settle(page);
  const months = new Map<number, Awaited<ReturnType<typeof look>>>();
  for (const s of shapes) {
    await shape(s);
    if (!months.has(s.width)) months.set(s.width, await look(page.locator('.orgcal-period')));
  }

  await page.goto(path);
  await settle(page);
  if (path === '/') {
    // The first visit greets.
    await page.reload();
    await settle(page);
  }
  const title = page.locator('.page-header > h1');
  for (const s of shapes) {
    const at = `${path} at ${s.width}, sidebar ${s.sidebar}px`;
    await shape(s);
    const month = months.get(s.width)!;
    const own = await look(title);
    expect(own.type, at).toEqual(month.type);
    const header = await page.locator('.page-header').evaluate((el) => {
      const h1 = el.querySelector('h1')!;
      const range = document.createRange();
      range.selectNodeContents(h1);
      const text = range.getBoundingClientRect();
      const box = el.querySelector('.page-actions')!.getBoundingClientRect();
      return {
        left: text.left - el.getBoundingClientRect().left,
        textRight: text.right,
        middle: (h1.getBoundingClientRect().top + h1.getBoundingClientRect().bottom) / 2,
        room: el.clientWidth - text.width - parseFloat(getComputedStyle(el).columnGap),
        past: el.scrollWidth - el.clientWidth,
        buttons: box.width ? { left: box.left, top: box.top, width: box.width, middle: (box.top + box.bottom) / 2 } : null,
      };
    });
    expect(own.height, `${at}: one line`).toBeCloseTo(month.height, 0);
    expect(Math.abs(own.top - month.top), `${at}: top`).toBeLessThanOrEqual(1);
    expect(Math.abs(header.left), `${at}: left edge`).toBeLessThanOrEqual(1);
    expect(header.past, `${at}: header`).toBeLessThanOrEqual(0);
    if (header.buttons) {
      const beside = header.buttons.top < header.middle;
      if (beside) {
        expect(Math.abs(header.buttons.middle - header.middle), `${at}: middle line`).toBeLessThanOrEqual(1);
        expect(header.buttons.left, `${at}: overlap`).toBeGreaterThanOrEqual(header.textRight);
      } else expect(header.buttons.width, `${at}: buttons below although they fit beside`).toBeGreaterThan(header.room);
    }
    // Home's tiles are still gliding to their new width.
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), `${at}: sideways scroll`).toBeLessThanOrEqual(0);
    expect(await pastEdge(page), `${at}: past the right edge`).toEqual([]);
  }
});
