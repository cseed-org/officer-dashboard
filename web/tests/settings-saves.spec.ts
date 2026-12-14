import { expect, test } from '@playwright/test';
import { mockAdvanced } from './advanced-fixtures';
import { settingsDialog, settingsPanel } from './settings-helpers';

const CLUB = { orgName: 'Sample club', clubTimezone: 'UTC', location: 'Seattle', websiteUrl: 'https://old.example/web', notionUrl: 'https://old.example/notion', driveUrl: 'https://old.example/drive', websiteIcon: '', notionIcon: '', driveIcon: '' };

test('saving club links sends only the link that changed', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: { '/api/club/settings': CLUB } });
  const sent: unknown[] = [];
  await page.route('**/api/club/settings', async (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    sent.push(route.request().postDataJSON());
    // Someone else has changed the website since this panel opened.
    await route.fulfill({ json: { ...CLUB, websiteUrl: 'https://new.example/web', ...route.request().postDataJSON() } });
  });
  await page.goto('/settings#club-links');
  const panel = settingsPanel(page, 'club-links');
  await panel.getByLabel('Notion', { exact: true }).fill('https://new.example/notion');
  await settingsDialog(page).locator('[data-settings-bar]').getByRole('button', { name: 'Save' }).click();
  await expect(panel.getByLabel('Club website', { exact: true })).toHaveValue('https://new.example/web');
  expect(sent).toEqual([{ notionUrl: 'https://new.example/notion' }]);
});

test('saving club details sends only the field that changed', async ({ page }) => {
  await mockAdvanced(page, 'owner', { overrides: { '/api/club/settings': CLUB } });
  const sent: unknown[] = [];
  await page.route('**/api/club/settings', async (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    sent.push(route.request().postDataJSON());
    await route.fulfill({ json: { ...CLUB, ...route.request().postDataJSON() } });
  });
  await page.goto('/settings#organization');
  const location = settingsPanel(page, 'organization').getByLabel('Club location');
  await expect(location).toHaveValue('Seattle');
  await location.fill('Tacoma');
  const bar = settingsDialog(page).locator('[data-settings-bar]');
  await bar.getByRole('button', { name: 'Save' }).click();
  await expect(bar).toHaveCount(0);
  expect(sent).toEqual([{ location: 'Tacoma' }]);
});
