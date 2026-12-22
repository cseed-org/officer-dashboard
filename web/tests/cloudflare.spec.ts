import { expect, test, type Page } from '@playwright/test';
import { join } from 'node:path';
import { shotsDir } from './shots';
import { CloudflareWidget } from '../src/lib/contracts';

test('the contract validates security status while preserving legacy and other widget data', ({}, info) => {
  test.skip(info.project.name !== 'desktop', 'no page: runs once');
  const widget = { id: 'traffic-security', connected: true, lastSync: 123, error: '' };
  for (const data of [null, { members: 12 }, { viewer: {} }, ...['available', 'unavailable', 'error'].map(securityEvents => ({ securityEvents, viewer: {} }))]) {
    expect(CloudflareWidget.parse({ ...widget, data }).data).toEqual(data);
  }
  expect(CloudflareWidget.safeParse({ ...widget, data: { securityEvents: 'unknown' } }).success).toBe(false);
});

async function openFixture(page: Page) {
  await page.route('**/__cloudflare', (route) => route.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><head><meta name="viewport" content="width=device-width, initial-scale=1"></head><body style="margin:0;padding:24px"><main id="fixture" style="max-width:640px;min-height:240px"></main></body></html>' }));
  await page.goto('/__cloudflare');
}

const shots = shotsDir('cloudflare');
for (const theme of ['light', 'dark']) {
  test(`traffic survives unavailable security events (${theme})`, async ({ page }) => {
    await openFixture(page);
    await page.evaluate(async (theme) => {
      document.documentElement.dataset.theme = theme;
      const path = '/tests/cloudflare.fixture.tsx';
      (await import(/* @vite-ignore */ path)).mount();
    }, theme);
    const widget = page.locator('[data-block="traffic-security"]');
    await expect(widget).toContainText('1,200');
    await expect(widget).toContainText('75%');
    await expect(widget).toContainText('2.5 MB');
    await expect(widget.getByText('Security events need a paid Cloudflare plan')).toBeVisible();
    await expect(widget).not.toContainText('Sync unavailable');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    if (shots) {
      await page.screenshot({ path: join(shots, `traffic-${page.viewportSize()!.width}-${theme}.png`), animations: 'disabled' });
    }
    await page.evaluate(async () => {
      const path = '/tests/cloudflare.fixture.tsx';
      (await import(/* @vite-ignore */ path)).mount('2x2', 'error');
    });
    await expect(widget.getByText('Security events unavailable right now')).toBeVisible();
    await expect(widget).not.toContainText('paid');
    if (shots) {
      await page.screenshot({ path: join(shots, `security-error-${page.viewportSize()!.width}-${theme}.png`), animations: 'disabled' });
    }
  });
}

test('security counts, compact unavailable state, and real failures stay distinct', async ({ page }) => {
  await openFixture(page);
  const mount = (size: string, security: string, error = '', empty = false) => page.evaluate(async (args) => {
    const path = '/tests/cloudflare.fixture.tsx';
    (await import(/* @vite-ignore */ path)).mount(...args);
  }, [size, security, error, empty] as const);
  const widget = page.locator('[data-block="traffic-security"]');
  await mount('2x2', 'available');
  await expect(widget).toContainText('Security events');
  await expect(widget.locator('.metric', { hasText: 'Security events' })).toContainText('7');
  await expect(widget).not.toContainText('paid Cloudflare plan');
  await mount('1x1', 'available');
  await expect(widget.locator('.stat-value')).toHaveText('1,200');
  await expect(widget.locator('.stat-sub')).toHaveText('requests · 7 security events');
  await mount('1x1', 'unavailable');
  await expect(widget.getByText('requests · security events need a paid plan')).toBeVisible();
  expect(await widget.locator('.stat-sub').evaluate((el) => el.scrollHeight <= el.clientHeight + 1)).toBe(true);
  await mount('2x2', 'error');
  await expect(widget.getByText('Security events unavailable right now')).toBeVisible();
  await expect(widget).not.toContainText('paid');
  await expect(widget).not.toContainText('Latest sync failed');
  await expect(widget).toContainText('1,200');
  await expect(widget).toContainText('75%');
  await expect(widget).toContainText('2.5 MB');
  await mount('1x1', 'error');
  await expect(widget.getByText('requests · security events unavailable')).toBeVisible();
  expect(await widget.locator('.stat-sub').evaluate((el) => el.scrollHeight <= el.clientHeight + 1)).toBe(true);
  await mount('2x2', 'unavailable', 'Temporary failure', true);
  await expect(widget).toContainText('Sync unavailable');
  await expect(widget).not.toContainText('paid Cloudflare plan');
  await mount('2x2', 'unavailable', '', true);
  await expect(widget).toContainText('Waiting for first sync');
});

test('Performance at 1×1 never shows another vital as LCP', async ({ page }) => {
  await openFixture(page);
  await page.evaluate(async () => {
    const path = '/tests/cloudflare.fixture.tsx';
    (await import(/* @vite-ignore */ path)).mount('1x1', '', '', false, 'performance');
  });
  const widget = page.locator('[data-block="performance"]');
  await expect(widget).toContainText('No data for this period');
  await expect(widget).not.toContainText('150 ms');
});
