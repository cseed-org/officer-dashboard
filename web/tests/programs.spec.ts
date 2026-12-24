import { expect, test, type Page } from '@playwright/test';
import { answer, devLogin, moreMenu, openDialog, overflow, question, settle, THEMES, useTheme, watchErrors } from './helpers';
import { shotsDir } from './shots';

/**
 * Programs tab on Buildspace + Launchpad: weekly programs with per-session skip/move
 * exceptions. Each test creates its own program and deletes it in `finally`, so a failed step
 * never leaves one behind in the shared seeded database. Schedule ordering itself is unit-tested
 * in programs-schedule.spec.ts.
 */

/** YYYY-MM-DD n days from today (the test machine and browser run in America/Los_Angeles). */
const day = (n: number) => {
  const d = new Date();
  d.setDate(d.getDate() + n);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
};
/** The weekday two days out, so sessions fall on day(2), day(9), day(16)… */
const weekday = (new Date().getDay() + 2) % 7;

/** Delete every program with this name (ignores ones already gone). */
async function dropPrograms(page: Page, name: RegExp) {
  const list = await page.request.get('/api/programs').then((r) => r.json());
  for (const p of list.programs ?? []) if (name.test(p.name)) await page.request.delete(`/api/programs/${p.id}`);
}

test('programs: create, skip and move a session, edit, delete', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'officer');
  const name = `E2E program ${info.project.name} ${Date.now().toString(36)}`;
  try {
    await page.goto('/buildspace-launchpad?tab=programs');
    await settle(page);
    // Programs aren't cohort data: none of the cohort controls show on this tab.
    await expect(page.locator('[data-programs-panel]')).toBeVisible();
    await expect(page.getByRole('button', { name: 'New project' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Add builder' })).toHaveCount(0);
    // The tab strip draws before the register's counts arrive; the underline follows them.
    await expect(page.getByRole('tab', { name: /People\s*\d+/ })).toBeVisible();
    await expect
      .poll(() =>
        page.evaluate(() => {
          const tab = document.getElementById('bs-tab-programs');
          const bar = document.querySelector<HTMLElement>('.buildspace > .tabs .tab-indicator');
          return !!tab && !!bar && bar.style.transform.startsWith(`translateX(${tab.offsetLeft}px)`);
        }),
      )
      .toBe(true);

    // Create: the tab lists programs grouped by track.
    await page.locator('[data-new-program]').click();
    const editor = openDialog(page);
    await expect(editor.getByRole('heading', { name: 'New program' })).toBeVisible();
    await editor.getByLabel('Program name').fill(name);
    await editor.getByLabel('Track').selectOption({ label: 'buildspace' });
    await editor.getByLabel('Weekday').selectOption(String(weekday));
    await editor.getByLabel(/^Start time/).fill('18:00');
    await editor.getByLabel(/^Duration/).fill('90');
    await editor.getByLabel(/^Location/).fill('The Nest');
    await editor.getByLabel('First date').fill(day(-3));
    await editor.getByLabel('Last date').fill(day(45));
    await editor.getByLabel(/^Description/).fill('Weekly e2e program.');
    await editor.getByRole('button', { name: 'Save program' }).click();
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await expect(page.getByRole('status').filter({ hasText: 'Weekly Programs calendar' }).first()).toBeVisible();

    const row = page.locator('tr', { has: page.locator('[data-program-open]', { hasText: name }) });
    await expect(row).toContainText('The Nest');
    await expect(row).toContainText('6–7:30 PM');
    await expect(row.locator('[data-next-session]')).toHaveAttribute('data-next-session', day(2));
    expect(await overflow(page)).toEqual([]);

    // Track filter narrows the list.
    await page.getByLabel('Filter by track').selectOption({ label: 'buildHER' });
    await expect(page.locator('[data-program-open]', { hasText: name })).toHaveCount(0);
    await page.getByLabel('Filter by track').selectOption({ label: 'buildspace' });
    await expect(page.locator('[data-program-open]', { hasText: name })).toHaveCount(1);

    // Open the program; skip the first session and undo it.
    await page.locator('[data-program-open]', { hasText: name }).click();
    const detail = openDialog(page);
    await expect(detail.getByRole('heading', { name })).toBeVisible();
    const first = detail.locator(`[data-session="${day(2)}"]`);
    await expect(detail.locator('[data-session]').first()).toHaveAttribute('data-session', day(2));
    await expect(first).toHaveAttribute('data-session-state', 'scheduled');
    await first.getByRole('button', { name: /^Skip the .* session$/ }).click();
    await expect(first).toHaveAttribute('data-session-state', 'skipped');
    await expect(first.getByText('Skipped')).toBeVisible();
    await first.locator('[data-undo-exception]').click();
    await expect(first).toHaveAttribute('data-session-state', 'scheduled');

    // Move it past the following week: it is listed on its new date, after the
    // week-two session, which becomes the next session.
    await first.locator('[data-move-session]').click();
    await expect(first.locator('[data-move-session]')).toHaveAttribute('aria-expanded', 'true');
    const move = first.locator('[data-move-form]');
    await move.getByLabel('New date').fill(day(16));
    await move.getByLabel(/^Start/).fill('19:00');
    await move.getByLabel(/^End/).fill('20:30');
    await move.getByLabel(/^Location/).fill('Room 250');
    await move.getByRole('button', { name: 'Save move' }).click();
    await expect(first).toHaveAttribute('data-session-state', 'moved');
    await expect(first).toHaveAttribute('data-session-on', day(16));
    await expect(first).toContainText('Room 250');
    await expect(first).toContainText('7–8:30 PM');
    await expect(first).toContainText('was ');
    const order = await detail.locator('[data-session]').evaluateAll((els) => els.slice(0, 4).map((e) => (e as HTMLElement).dataset.session));
    expect(order).toEqual([day(9), day(16), day(2), day(23)]);
    expect(await overflow(page)).toEqual([]);

    // Back on the list (closing steps back over the drawer's entry; Back doesn't reopen it).
    await detail.getByRole('button', { name: 'Close' }).click();
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await expect(page).not.toHaveURL(/program=/);
    await expect(row.locator('[data-next-session]')).toHaveAttribute('data-next-session', day(9));

    // Undo the move.
    await page.locator('[data-program-open]', { hasText: name }).click();
    await openDialog(page).locator(`[data-session="${day(2)}"] [data-undo-exception]`).click();
    await expect(openDialog(page).locator(`[data-session="${day(2)}"]`)).toHaveAttribute('data-session-state', 'scheduled');

    // Edit: skip a session, then change the weekday: the form warns that the skip will be dropped.
    await openDialog(page).locator(`[data-session="${day(9)}"] [data-skip-session]`).click();
    await expect(openDialog(page).locator(`[data-session="${day(9)}"]`)).toHaveAttribute('data-session-state', 'skipped');
    await (await moreMenu(page, 'Edit program')).click();
    await expect(openDialog(page).locator('[data-stranded-exceptions]')).toHaveCount(0);
    await openDialog(page).getByLabel('Weekday').selectOption(String((weekday + 1) % 7));
    await expect(openDialog(page).locator('[data-stranded-exceptions="1"]')).toBeVisible();
    await openDialog(page).getByLabel('Weekday').selectOption(String(weekday));
    await expect(openDialog(page).locator('[data-stranded-exceptions]')).toHaveCount(0);
    // Cancel leaves the form without saving.
    await openDialog(page).getByRole('button', { name: 'Cancel' }).click();
    await expect(openDialog(page).locator('[data-program-detail]')).toBeVisible();
    await (await moreMenu(page, 'Edit program')).click();
    await openDialog(page).getByLabel('Program name').fill(`${name} v2`);
    await openDialog(page).getByRole('button', { name: 'Save program' }).click();
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await expect(page.locator('[data-program-open]', { hasText: `${name} v2` })).toHaveCount(1);

    // Delete asks first, and a refused one says so in the question and can be tried again.
    await page.locator('[data-program-open]', { hasText: `${name} v2` }).click();
    await (await moreMenu(page, 'Delete program')).click();
    expect(await answer(page, false)).toContain('Its sessions leave the Weekly Programs calendar.');
    await expect(page.locator('[data-program-detail]')).toBeVisible();
    await page.route('**/api/programs/*', (route) =>
      route.request().method() === 'DELETE' ? route.fulfill({ status: 409, json: { error: { code: 'conflict', message: 'Someone else changed this program.' } } }) : route.fallback(),
    );
    await (await moreMenu(page, 'Delete program')).click();
    await question(page).getByRole('button', { name: 'Delete program' }).click();
    await expect(question(page).getByRole('alert')).toContainText('Someone else changed this program.');
    // The refused DELETE, and nothing else so far.
    expect(errors.splice(0)).toEqual([`http: /api/programs/${new URL(page.url()).searchParams.get('program')} → 409`]);
    await page.unroute('**/api/programs/*');
    await answer(page);
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await expect(page.locator('[data-program-open]', { hasText: `${name} v2` })).toHaveCount(0);
    expect(errors).toEqual([]);
  } finally {
    await dropPrograms(page, new RegExp(`^${name}`));
  }
});

test('programs: a failed session write shows its error inside the drawer', async ({ page }, info) => {
  await devLogin(page, 'officer');
  const name = `E2E program errors ${info.project.name} ${Date.now().toString(36)}`;
  try {
    const created = await page.request
      .post('/api/programs', { data: { trackId: 'buildspace', name, weekday, startTime: '18:00', durationMin: 60, startsOn: day(0), endsOn: day(30) } })
      .then((r) => r.json());
    await page.goto(`/buildspace-launchpad?tab=programs&program=${created.program.id}`);
    await settle(page);
    // The server refuses the write: the drawer (a modal) shows why, next to the session.
    await page.route('**/api/programs/*/exceptions', (route) =>
      route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify({ error: { code: 'conflict', message: 'Someone else changed this program.' } }) }),
    );
    await openDialog(page).locator(`[data-session="${day(2)}"] [data-skip-session]`).click();
    await expect(openDialog(page).locator('[data-program-error]')).toContainText('Someone else changed this program.');
    await expect(openDialog(page).locator(`[data-session="${day(2)}"]`)).toHaveAttribute('data-session-state', 'scheduled');
    // The next action clears it.
    await page.unroute('**/api/programs/*/exceptions');
    await openDialog(page).locator(`[data-session="${day(2)}"] [data-skip-session]`).click();
    await expect(openDialog(page).locator(`[data-session="${day(2)}"]`)).toHaveAttribute('data-session-state', 'skipped');
    await expect(openDialog(page).locator('[data-program-error]')).toHaveCount(0);
  } finally {
    await dropPrograms(page, new RegExp(`^${name}$`));
  }
});

// Tracks can't be deleted, so each viewport reuses one fixed track: the first run on a database
// adds it through the form; later runs check that a duplicate key is refused in the dialog.
test('programs: the coordinator adds a track and edits its name and colour', async ({ page }, info) => {
  const errors = watchErrors(page);
  await devLogin(page, 'coordinator');
  const key = `e2e-track-${info.project.name}`;
  const trackName = `E2E track ${info.project.name}`;
  const exists = (await page.request.get('/api/program-tracks').then((r) => r.json())).tracks.find((t: { key: string }) => t.key === key);
  // As a run that stopped halfway may have left it.
  if (exists) expect((await page.request.patch(`/api/program-tracks/${exists.id}`, { data: { name: trackName, hue: 'teal' } })).status()).toBe(200);
  await page.goto('/buildspace-launchpad?tab=programs');
  await settle(page);
  await page.locator('[data-manage-tracks]').click();
  const dialog = openDialog(page);
  // A save's answer goes into the list: nothing is loaded again.
  const reads: string[] = [];
  page.on('request', (r) => { if (r.method() === 'GET' && r.url().endsWith('/api/program-tracks')) reads.push(r.url()); });
  await dialog.getByLabel('New track name').fill(trackName);
  await dialog.getByLabel('Key').fill(key);
  await dialog.getByLabel('Colour').selectOption('teal');
  await dialog.getByRole('button', { name: 'Add track' }).click();
  if (!exists) {
    // Added: a confirmation, no error, and the form is cleared for the next one.
    await expect(dialog.getByRole('status').filter({ hasText: `${trackName} added.` })).toBeVisible();
    await expect(dialog.locator('.notice--negative')).toHaveCount(0);
    await expect(dialog.getByLabel('New track name')).toHaveValue('');
    await expect(dialog.getByLabel('Key')).toHaveValue('');
  } else {
    await expect(dialog.locator('.notice--negative')).toBeVisible();
    errors.length = 0; // the refused POST is the expected failure here
  }
  await expect(dialog.locator('.pg-tracks li', { hasText: key })).toHaveCount(1);
  const option = (name: string) => page.getByLabel('Filter by track').locator('option').filter({ hasText: new RegExp(`^${name}$`) });
  await expect(option(trackName)).toHaveCount(1);

  const row = dialog.locator('.pg-tracks li', { hasText: key });
  const form = row.locator('[data-edit-track]');
  const editButton = row.getByRole('button', { name: /^Edit the .* track$/ });
  const edit = async () => {
    await editButton.click();
    await expect(form.getByLabel('Track name')).toBeFocused();
  };
  const save = async (name: string, hue: string) => {
    await form.getByLabel('Track name').fill(name);
    await form.getByLabel('Colour').selectOption(hue);
    await form.getByRole('button', { name: 'Save track' }).click();
    await expect(dialog.getByRole('status').filter({ hasText: `${name} saved.` })).toBeVisible();
    await expect(form).toHaveCount(0);
    await expect(editButton).toBeFocused();
  };
  await edit();
  await expect(form.getByLabel('Track name')).toHaveValue(trackName);
  await expect(form.getByLabel('Colour')).toHaveValue('teal');
  expect(await overflow(page)).toEqual([]);
  for (const theme of THEMES) {
    await page.evaluate((t) => { document.documentElement.dataset.theme = t; }, theme);
    await info.attach(`track-edit-${info.project.name}-${theme}`, { body: await page.screenshot(), contentType: 'image/png' });
  }
  await save(`${trackName} renamed`, 'coral');
  await expect(row.locator('[data-hue="coral"]')).toHaveText(`${trackName} renamed`);
  await expect(option(`${trackName} renamed`)).toHaveCount(1);

  // Another officer renames it while the form is open: a change of only the colour keeps their name.
  await edit();
  const { id } = (await page.request.get('/api/program-tracks').then((r) => r.json())).tracks.find((t: { key: string }) => t.key === key);
  const theirs = `${trackName} by someone else`;
  expect((await page.request.patch(`/api/program-tracks/${id}`, { data: { name: theirs } })).status()).toBe(200);
  await form.getByLabel('Colour').selectOption('violet');
  await form.getByRole('button', { name: 'Save track' }).click();
  await expect(dialog.getByRole('status').filter({ hasText: `${theirs} saved.` })).toBeVisible();
  await expect(row.locator('[data-hue="violet"]')).toHaveText(theirs);
  await edit();
  await save(trackName, 'teal'); // as it was, for the next run
  await expect(option(trackName)).toHaveCount(1);
  const names = (await page.request.get('/api/program-tracks').then((r) => r.json())).tracks.map((t: { name: string }) => t.name);
  await expect(dialog.locator('.pg-tracks .people-chip')).toHaveText(names);
  expect(reads).toEqual([]);
  expect(errors).toEqual([]);
});

test('programs: an unsaved track edit asks before it is lost', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/buildspace-launchpad?tab=programs');
  await settle(page);
  await page.locator('[data-manage-tracks]').click();
  const dialog = page.locator('dialog#track-manager');
  const edits = dialog.getByRole('button', { name: /^Edit the .* track$/ });
  await expect(edits.first()).toBeVisible();
  const count = await edits.count();
  await edits.first().click();
  await expect(edits).toHaveCount(count - 1);
  for (const other of await edits.all()) await expect(other).toBeDisabled();
  const name = dialog.getByLabel('Track name', { exact: true });
  await name.fill('Typed, not saved');
  const ask = page.getByRole('alertdialog', { name: 'Leave without saving?' });
  await page.keyboard.press('Escape');
  await ask.getByRole('button', { name: 'Keep editing' }).click();
  await expect(name).toHaveValue('Typed, not saved');
  await dialog.locator('[data-edit-track]').getByRole('button', { name: 'Cancel' }).click();
  await ask.getByRole('button', { name: 'Discard changes' }).click();
  await expect(name).toHaveCount(0);
  await expect(edits.first()).toBeFocused();
});

test('programs: a track list that loads late leaves an open track edit as it is', async ({ page }, info) => {
  await devLogin(page, 'coordinator');
  const name = `E2E late tracks ${info.project.name} ${Date.now().toString(36)}`;
  try {
    const { program } = await page.request
      .post('/api/programs', { data: { trackId: 'buildspace', name, weekday, startTime: '18:00', durationMin: 60, startsOn: day(0), endsOn: day(30) } })
      .then((r) => r.json());
    const { tracks } = await page.request.get('/api/program-tracks').then((r) => r.json());
    const track = tracks.find((t: { id: string }) => t.id === 'buildspace');
    const [theirs, mine] = ['coral', 'violet', 'teal'].filter((h) => h !== track.hue);
    await page.goto(`/buildspace-launchpad?tab=programs&program=${program.id}`);
    await settle(page);
    // Deleting the program loads the tracks again; the answer waits, and brings a colleague's colour.
    let release = () => {};
    const held = new Promise<void>((r) => { release = r; });
    await page.route('**/api/program-tracks', async (route) => {
      await held;
      await route.fulfill({ json: { tracks: tracks.map((t: { id: string }) => (t.id === track.id ? { ...t, hue: theirs } : t)) } });
    });
    let sent: unknown;
    await page.route(`**/api/program-tracks/${track.id}`, (route) => {
      sent = route.request().postDataJSON();
      return route.fulfill({ json: { track: { ...track, hue: mine } } });
    });
    await (await moreMenu(page, 'Delete program')).click();
    await answer(page);
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await page.locator('[data-manage-tracks]').click();
    const row = page.locator('dialog#track-manager .pg-tracks li').filter({ has: page.locator('.people-chip', { hasText: track.name }) });
    await row.getByRole('button', { name: `Edit the ${track.name} track` }).click();
    await row.getByLabel('Colour').selectOption(mine!);
    release();
    await expect(row.locator('.people-chip')).toHaveAttribute('data-hue', theirs!);
    await expect(row.getByLabel('Colour')).toHaveValue(mine!);
    await row.getByRole('button', { name: 'Save track' }).click();
    await expect(row.locator('.people-chip')).toHaveAttribute('data-hue', mine!);
    expect(sent).toEqual({ hue: mine });
  } finally {
    await dropPrograms(page, new RegExp(`^${name}$`));
  }
});

test('programs: a track list that fails to load again keeps an open track edit', async ({ page }, info) => {
  await devLogin(page, 'coordinator');
  const name = `E2E failed tracks ${info.project.name} ${Date.now().toString(36)}`;
  try {
    const { program } = await page.request
      .post('/api/programs', { data: { trackId: 'buildspace', name, weekday, startTime: '18:00', durationMin: 60, startsOn: day(0), endsOn: day(30) } })
      .then((r) => r.json());
    const { tracks } = await page.request.get('/api/program-tracks').then((r) => r.json());
    const track = tracks.find((t: { id: string }) => t.id === 'buildspace');
    await page.goto(`/buildspace-launchpad?tab=programs&program=${program.id}`);
    await settle(page);
    // Deleting the program loads the tracks again; the refusal waits until the edit is open.
    let release = () => {};
    let held = new Promise<void>((r) => { release = r; });
    let out = true;
    let reads = 0;
    await page.route('**/api/program-tracks', async (route) => {
      reads++;
      await held;
      if (out) return route.fulfill({ status: 503, json: { error: { code: 'internal', message: 'Tracks are out.' } } });
      await route.fulfill({ json: { tracks: tracks.map((t: { id: string }) => (t.id === track.id ? { ...t, name: 'As the server has it' } : t)) } });
    });
    await page.route(`**/api/program-tracks/${track.id}`, (route) => route.fulfill({ json: { track: { ...track, ...route.request().postDataJSON() } } }));
    await (await moreMenu(page, 'Delete program')).click();
    await answer(page);
    await expect(page.locator('dialog[open]')).toHaveCount(0);
    await page.locator('[data-manage-tracks]').click();
    const dialog = page.locator('dialog#track-manager');
    await dialog.getByRole('button', { name: `Edit the ${track.name} track` }).click();
    await dialog.getByLabel('Track name', { exact: true }).fill('Typed, not saved');
    release();
    const failed = page.getByText('Tracks are out.');
    await expect(failed).toBeVisible();
    await expect(dialog.getByLabel('Track name', { exact: true })).toHaveValue('Typed, not saved');
    // Saved, it shows in the list, which loads again and is said to be old again when that fails.
    await dialog.getByRole('button', { name: 'Save track' }).click();
    await expect(dialog.locator('.people-chip', { hasText: 'Typed, not saved' })).toBeVisible();
    await expect(failed).toBeVisible();
    await expect.poll(() => reads).toBe(2);
    // A save while the list loads again doesn't drop that load.
    await dialog.getByRole('button', { name: 'Close' }).click();
    out = false;
    held = new Promise<void>((r) => { release = r; });
    await page.getByRole('button', { name: 'Try again' }).click();
    await page.locator('[data-manage-tracks]').click();
    await dialog.getByRole('button', { name: 'Edit the Typed, not saved track' }).click();
    await dialog.getByLabel('Track name', { exact: true }).fill('Typed again');
    await dialog.getByRole('button', { name: 'Save track' }).click();
    await expect(dialog.locator('.people-chip', { hasText: 'Typed again' })).toBeVisible();
    release();
    await expect(dialog.locator('.people-chip', { hasText: 'As the server has it' })).toBeVisible();
    await expect(failed).toHaveCount(0);
  } finally {
    await dropPrograms(page, new RegExp(`^${name}$`));
  }
});

test.describe('programs review screenshots', () => {
  const dir = shotsDir('programs');
  test.skip(!dir, 'set SHOTS=1 or SHOTS=programs to capture review screenshots');
  for (const theme of THEMES) {
    test(`programs + tentative events screenshots, ${theme}`, async ({ page }, info) => {
      await useTheme(page, theme);
      await devLogin(page, 'officer');
      // A program and a tentative event to look at, cleaned up afterwards.
      let eventId = '';
      try {
        await page.request.post('/api/programs', {
          data: { trackId: 'buildspace', name: 'Robotics drop-in', weekday: 3, startTime: '18:00', durationMin: 90, location: 'The Nest', startsOn: day(-7), endsOn: day(60), description: 'Open shop time for robot teams.' },
        });
        const ev = await page.request.post('/api/events', { data: { name: 'Winter social (date TBD)', hostTeamIds: ['team-events'], tentativeFrom: day(14), tentativeTo: day(21) } }).then((r) => r.json());
        eventId = ev.event.id;
        const shot = async (name: string) => {
          await page.waitForTimeout(500);
          await page.screenshot({ path: `${dir}/programs-${info.project.name}-${theme}-${name}.png`, fullPage: !(await page.locator('dialog[open]').count()) });
        };
        await page.goto('/buildspace-launchpad?tab=programs');
        await settle(page);
        await shot('list');
        await page.locator('[data-program-open]', { hasText: 'Robotics drop-in' }).click();
        await expect(openDialog(page).locator('[data-session]').first()).toBeVisible();
        await shot('detail');
        // Closing steps back through history (buildspace/history.ts): wait for it before navigating.
        await openDialog(page).getByRole('button', { name: 'Close' }).click();
        await expect(page).not.toHaveURL(/program=/);
        await page.locator('[data-new-program]').click();
        await shot('form');
        await openDialog(page).getByRole('button', { name: 'Close' }).click();
        await expect(page).not.toHaveURL(/pnew=/);
        await page.goto(`/events?edit=${eventId}`);
        await settle(page);
        await shot('tentative-editor');
        await page.goto('/events');
        await settle(page);
        await expect(page.locator('[data-tentative-range]').first()).toBeVisible();
        await shot('tentative-list');
      } finally {
        await dropPrograms(page, /^Robotics drop-in$/);
        if (eventId) await page.request.delete(`/api/events/${eventId}`);
      }
    });
  }
});
