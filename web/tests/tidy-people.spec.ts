import { expect, test } from '@playwright/test';
import { devLogin, openDialog, settle } from './helpers';

test('Contacts has a Speakers view and keeps both-type contacts in Mentors', async ({ page }) => {
  await devLogin(page, 'officer');
  const made = await page.request.post('/api/contacts', { data: { name: 'Tidy directory example', type: 'both' } });
  expect(made.ok()).toBe(true);
  const { contact } = await made.json();
  try {
    await page.goto(`/speakers?id=${contact.id}`);
    await expect(openDialog(page).getByRole('heading', { name: contact.name })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('tab', { name: /^Speakers/ })).toHaveAttribute('aria-selected', 'true');
    const directory = page.getByRole('table');
    if ((page.viewportSize()?.width ?? 0) >= 768) {
      await expect(directory.locator('th').filter({ hasText: 'Spoke at' })).toBeAttached();
      await expect(directory.getByRole('columnheader', { name: 'Type' })).toHaveCount(0);
    }
    await page.getByRole('tab', { name: /^Mentors/ }).click();
    await expect(directory.getByRole('button', { name: contact.name })).toBeVisible();
  } finally {
    await page.request.delete(`/api/contacts/${contact.id}`);
  }
});

test('Officers opens and closes whole groups from one directory table', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  const table = page.getByRole('table', { name: 'Board Members directory' });
  await expect(table).toHaveCount(1);
  const officers = table.getByRole('button', { name: /^Officers/ });
  const person = table.getByRole('button', { name: 'Jordan Lee', exact: true });
  await expect(person).toBeVisible();
  const row = table.getByRole('row').filter({ has: page.getByRole('button', { name: 'Jordan Lee', exact: true }) });
  const height = (await row.boundingBox())!.height;
  if (page.viewportSize()!.width < 768) expect(height).toBeGreaterThanOrEqual(60);
  else expect(height).toBe(42);
  await officers.focus();
  await page.keyboard.press('Enter');
  await expect(officers).toHaveAttribute('aria-expanded', 'false');
  await expect(person).toBeHidden();
  await page.keyboard.press('Space');
  await expect(person).toBeVisible();
});

test('Contacts reveals toolbar filters on a phone and Escape restores focus', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone');
  await devLogin(page, 'officer');
  await page.goto('/contacts');
  const filters = page.getByRole('button', { name: 'Filters' });
  const topics = page.getByLabel('Topic', { exact: true });
  await expect(topics).toBeHidden();
  await filters.click();
  await expect(filters).toHaveAttribute('aria-expanded', 'true');
  await expect(topics).toBeVisible();
  await topics.focus();
  await page.keyboard.press('Escape');
  await expect(topics).toBeHidden();
  await expect(filters).toBeFocused();
});
