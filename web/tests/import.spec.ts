import { expect, test } from '@playwright/test';
import { devLogin, openDialog, settle, watchErrors } from './helpers';

/** CSV import from the Events dialog into a new event: dry run, then import, then the counts. */
test.beforeEach(({}, info) => test.skip(info.project.name !== 'desktop', 'creates an event; one viewport is enough'));

test('events: a Luma guest CSV creates a new event with the right guest counts', async ({ page }) => {
  const errors = watchErrors(page);
  const stamp = Date.now().toString(36);
  const name = `agent-e2e import ${stamp}`;
  await devLogin(page, 'coordinator');
  await page.goto('/events?import=1');
  await settle(page);
  const dialog = openDialog(page);
  await expect(dialog.getByRole('heading', { name: 'Import event data' })).toBeVisible();
  await dialog.getByLabel('event', { exact: true }).selectOption('__new');
  await dialog.getByLabel('event name').fill(name);
  await dialog.getByLabel('Luma event id').fill(`evt-e2e${stamp}`);
  await dialog.getByLabel('date').fill('2026-10-20');
  // Three registrations, two checked in.
  const csv = [
    'name,email,approval_status,created_at,checked_in_at',
    `Ada ${stamp},ada-${stamp}@example.org,approved,2026-10-10T18:00:00Z,2026-10-21T01:05:00Z`,
    `Grace ${stamp},grace-${stamp}@example.org,approved,2026-10-11T18:00:00Z,2026-10-21T01:10:00Z`,
    `Linus ${stamp},linus-${stamp}@example.org,approved,2026-10-12T18:00:00Z,`,
  ].join('\r\n');
  await dialog.getByLabel('CSV file').setInputFiles({ name: 'guests.csv', mimeType: 'text/csv', buffer: Buffer.from(csv) });

  await dialog.getByRole('button', { name: 'check file' }).click();
  const result = dialog.locator('[data-import-result]');
  await expect(result).toContainText('Checked — nothing saved yet.');
  await expect(result).toContainText('3 registered, 2 checked in (67%)');

  await dialog.getByRole('button', { name: 'import', exact: true }).click();
  await expect(result).toContainText('Imported.');
  await expect(result).toContainText('3 rows: 3 new, 0 updated, 0 skipped.');
  await expect(result).toContainText('3 registered, 2 checked in (67%)');

  // The new event opens with the same numbers.
  await result.getByRole('link', { name: 'open the event →' }).click();
  await expect(page).toHaveURL(/\/events\?id=/);
  await settle(page);
  const detail = openDialog(page);
  await expect(detail.getByRole('heading', { level: 2, name })).toBeVisible();
  // Exact tile label; the figure settles after the one-off count-up.
  const figure = (label: string) => detail.locator('.kpi').filter({ has: page.locator('.kpi-label', { hasText: new RegExp(`^${label}$`) }) }).locator('.kpi-value');
  await expect(figure('registered')).toHaveText('3');
  await expect(figure('checked in')).toHaveText('2');
  expect(errors).toEqual([]);
});

test('events: an import says who each guest is, a repeat changes nothing and a copy waits for an answer', async ({ page }) => {
  const errors = watchErrors(page);
  const stamp = Date.now().toString(36);
  const name = `agent-e2e people ${stamp}`;
  await devLogin(page, 'coordinator');
  const upload = async (lumaId: string, title: string) => {
    await page.goto('/events?import=1');
    await settle(page);
    const dialog = openDialog(page);
    await dialog.getByLabel('event', { exact: true }).selectOption('__new');
    await dialog.getByLabel('event name').fill(title);
    await dialog.getByLabel('Luma event id').fill(lumaId);
    await dialog.getByLabel('date').fill('2026-10-21');
    const csv = `name,email,approval_status\nAda ${stamp},ada-${stamp}@example.org,approved\nGrace ${stamp},grace-${stamp}@example.org,approved\n`;
    await dialog.getByLabel('CSV file').setInputFiles({ name: 'people.csv', mimeType: 'text/csv', buffer: Buffer.from(csv) });
    return { dialog, result: dialog.locator('[data-import-result]') };
  };
  const press = (dialog: ReturnType<typeof openDialog>, label: string) => dialog.getByRole('button', { name: label, exact: true }).click();

  const first = await upload(`evt-people${stamp}`, name);
  await press(first.dialog, 'check file');
  await expect(first.result.locator('[data-import-groups]')).toContainText('2 new · 0 known');
  await press(first.dialog, 'import');
  await expect(first.result).toContainText('Imported.');

  const again = await upload(`evt-people${stamp}`, name);
  await press(again.dialog, 'import');
  await expect(again.result).toContainText(/Nothing changed\. Already imported on .+ by /);

  // The same title and day under another Luma id: the preview warns, the import waits.
  const copy = await upload(`evt-peoplecopy${stamp}`, `${name.toUpperCase()}!`);
  await press(copy.dialog, 'check file');
  await expect(copy.result.locator('[data-event-hold]')).toContainText(`“${name}” on Oct 21, 2026 already exists`);
  await expect(copy.result.getByRole('button')).toHaveCount(0);
  await press(copy.dialog, 'import');
  await expect(copy.result).toContainText('The import waits until you choose.');

  await page.goto('/members');
  const hold = page.locator('[data-needs-review] [data-event-hold]').filter({ hasText: name.toUpperCase() });
  await hold.getByRole('button', { name: 'Same event: import into it' }).click();
  await expect(hold).toHaveCount(0);
  // An event with no host team shows on every events page: leave none for the other specs.
  const left = await page.request.get(`/api/events?q=${encodeURIComponent(name)}`).then((r) => r.json());
  expect(left.items).toHaveLength(1);
  expect((await page.request.delete(`/api/events/${left.items[0].id}`)).ok()).toBe(true);
  expect(errors).toEqual([]);
});

test('members: a name match waits under Needs review until an officer answers', async ({ page }) => {
  // The seed has no members (no D1), so the list is answered here.
  let waiting = true;
  const sent: unknown[] = [];
  await page.route('**/api/people/reviews', (route) =>
    route.fulfill({
      json: {
        matches: waiting
          ? [{ id: 'review-1', email: 'jlee.dev@mail.example', guestName: 'Jordan Lee', events: 2, member: { id: 'm-1', name: 'Jordan Lee', email: 'jordan@uw.example', joinDate: '2025-10-01' } }]
          : [],
        holds: [],
      },
    }),
  );
  await page.route('**/api/people/reviews/review-1', (route) => {
    sent.push(route.request().postDataJSON());
    waiting = false;
    return route.fulfill({ json: { ok: true } });
  });
  await devLogin(page, 'coordinator');
  await page.goto('/members');
  const review = page.locator('[data-needs-review]');
  await expect(review).toContainText('Needs review (1)');
  await expect(review).toContainText('Is this Jordan Lee, member since Oct 1, 2025 · jordan@uw.example?');
  await review.getByRole('button', { name: "It's them" }).click();
  await expect(review).toHaveCount(0);
  expect(sent).toEqual([{ decision: 'confirm' }]);
});
