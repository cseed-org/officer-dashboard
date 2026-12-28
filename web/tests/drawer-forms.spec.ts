import { expect, test, type Page } from '@playwright/test';

// A panel with two forms (drawer-forms.fixture.tsx): what one of them says must not undo what the other said.
const panel = (page: Page) => page.getByRole('dialog', { name: 'Record' });
const press = (page: Page, name: string) => panel(page).getByRole('button', { name, exact: true }).click();
const closeButton = (page: Page) => panel(page).getByRole('button', { name: 'Close', exact: true });
const question = (page: Page) => page.getByText('Leave without saving?');

test.beforeEach(async ({ page }, info) => {
  test.skip(info.project.name !== 'desktop', 'one viewport is enough');
  await page.route(/^https?:\/\/[^/]+\/api\//, (r) => r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'No server here' } } }));
  await page.route('**/__forms*', (r) => r.fulfill({ contentType: 'text/html', body: '<!doctype html><html lang="en"><head><meta name="viewport" content="width=device-width"></head><body><div id="fixture"></div></body></html>' }));
  await page.goto('/__forms');
  await page.evaluate(async () => {
    const path = '/tests/drawer-forms.fixture.tsx';
    (await import(/* @vite-ignore */ path)).mount();
  });
  await expect(panel(page)).toBeVisible();
});

test('an empty form that opens, empties or goes away leaves the other one guarded', async ({ page }) => {
  await panel(page).getByLabel('First').fill('Typed');
  await press(page, 'Second form');
  await panel(page).getByLabel('Second').fill('Also typed');
  await panel(page).getByLabel('Second').fill('');
  for (const step of ['with an empty second form', 'once that is gone']) {
    await closeButton(page).click();
    await expect(question(page), step).toBeVisible();
    await page.getByRole('button', { name: 'Keep editing' }).click();
    await expect(panel(page).getByLabel('First'), step).toHaveValue('Typed');
    if (step.startsWith('with')) await press(page, 'Second form');
  }
  await panel(page).getByLabel('First').fill('');
  await closeButton(page).click();
  await expect(panel(page)).toHaveCount(0);
});

test('Close stays off until the last form has saved', async ({ page }) => {
  await press(page, 'Second form');
  await press(page, 'Save First');
  await press(page, 'Save Second');
  await expect(closeButton(page)).toBeDisabled();
  await press(page, 'Finish Second');
  await expect(closeButton(page)).toBeDisabled();
  await page.keyboard.press('Escape');
  await expect(panel(page)).toBeVisible();
  await press(page, 'Finish First');
  await expect(closeButton(page)).toBeEnabled();
  await closeButton(page).click();
  await expect(panel(page)).toHaveCount(0);
});

test('Discard changes lets go of both forms', async ({ page }) => {
  await press(page, 'Second form');
  await panel(page).getByLabel('First').fill('One');
  await panel(page).getByLabel('Second').fill('Two');
  await closeButton(page).click();
  await page.getByRole('button', { name: 'Discard changes' }).click();
  await expect(panel(page)).toHaveCount(0);
});
