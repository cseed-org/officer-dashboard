import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';
import { devLoginSkipTour, settle } from './helpers';

/** What every page shares: its header, the order of what is on it, and the small pieces drawn one way. */

test('every token a stylesheet reads is defined somewhere', ({}, info) => {
  test.skip(info.project.name !== 'desktop', 'reads files, so once is enough');
  const root = process.cwd().endsWith('web') ? 'src' : 'web/src';
  const files = readdirSync(root, { recursive: true, encoding: 'utf8' }).filter((f) => /\.(css|tsx?|astro)$/.test(f)).map((f) => ({ f, text: readFileSync(join(root, f), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '') }));
  // A stylesheet sets `--x:`; a component sets '--x' in a style object or with setProperty.
  const defined = new Set(files.flatMap(({ f, text }) => [...text.matchAll(f.endsWith('.css') ? /(--[\w-]+)\s*:/g : /(--[\w-]+)/g)].map((m) => m[1])));
  const missing = files.filter(({ f }) => f.endsWith('.css')).flatMap(({ f, text }) => [...text.matchAll(/var\(\s*(--[\w-]+)\s*\)/g)].filter((m) => !defined.has(m[1])).map((m) => `${f}: ${m[1]}`));
  expect(missing).toEqual([]);
});

const PAGES = [
  { path: '/events', title: 'Events' },
  { path: '/finance', title: 'Requests & Finance' },
  { path: '/design', title: 'Design' },
  { path: '/analytics', title: 'Analytics' },
  { path: '/members', title: 'Members' },
  { path: '/officers', title: 'Officers' },
  { path: '/contacts', title: 'External Contacts' },
  { path: '/meeting-notes', title: 'Meeting Notes' },
  { path: '/buildspace-launchpad', title: 'Buildspace + Launchpad' },
];

test('a page has its title before sign-in answers, and the title stays where it is', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  for (const { path, title } of PAGES) {
    let answer!: () => void;
    const held = new Promise<void>((done) => { answer = done; });
    await page.route('**/api/me', async (route) => { await held; await route.continue(); });
    await page.goto(path);
    const h1 = page.locator('#main h1');
    await expect(h1, path).toHaveText(title);
    await expect(h1, path).toHaveCount(1);
    const before = (await h1.boundingBox())!;
    answer();
    await settle(page);
    const after = (await h1.boundingBox())!;
    expect(Math.abs(after.y - before.y), path).toBeLessThanOrEqual(1);
    expect(after.x, path).toBe(before.x);
    await page.unrouteAll({ behavior: 'wait' });
  }
});

test('info boxes come before the tabs, on every tab of Requests & Finance too', async ({ page }) => {
  await devLoginSkipTour(page, 'coordinator');
  for (const path of ['/buildspace-launchpad', '/analytics', '/finance', '/finance?tab=budgets', '/finance?tab=reports', '/finance?tab=periods']) {
    await page.goto(path);
    await settle(page);
    const boxes = (await page.locator('[data-stat-row]').first().boundingBox())!;
    const tabs = (await page.getByRole('tablist').first().boundingBox())!;
    expect(tabs.y, path).toBeGreaterThanOrEqual(boxes.y + boxes.height);
    await expect(page.locator('[data-stat-row]'), path).toHaveCount(1);
  }
});

test('your picture in the sidebar is one size, with or without info boxes on the page', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'the sidebar is closed on phones');
  await devLoginSkipTour(page, 'coordinator');
  for (const path of ['/', '/officers', '/events', '/calendar']) {
    await page.goto(path);
    await settle(page);
    await expect(page.locator('.sidebar .avatar'), path).toHaveCSS('width', '28px');
  }
});

test('a resize handle shows the focus ring, and a switch that is off is not red', async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'there is nothing to resize on a phone');
  await devLoginSkipTour(page, 'coordinator');
  await page.goto('/events');
  await settle(page);
  const handle = page.locator('.sidebar-resizer');
  for (let i = 0; i < 40 && !(await handle.evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press('Tab');
  await expect(handle).toBeFocused();
  await expect(handle).toHaveCSS('outline-style', 'solid');
  await expect(handle).toHaveCSS('outline-color', 'rgb(32, 35, 32)');

  const off = await page.evaluate(() => {
    document.body.insertAdjacentHTML('beforeend', '<label class="switch"><input type="checkbox" role="switch"><span class="switch-track"></span></label>');
    const track = document.body.lastElementChild!.querySelector('.switch-track')!;
    const probe = document.createElement('i');
    probe.style.color = 'var(--negative)';
    document.body.append(probe);
    return { track: getComputedStyle(track).backgroundColor, red: getComputedStyle(probe).color };
  });
  expect(off.track).not.toBe(off.red);
});
