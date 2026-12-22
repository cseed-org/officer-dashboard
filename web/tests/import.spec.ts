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
  await dialog.getByLabel('Event', { exact: true }).selectOption('__new');
  await dialog.getByLabel('Event name').fill(name);
  await dialog.getByLabel('Luma event ID').fill(`evt-e2e${stamp}`);
  await dialog.getByLabel('date').fill('2026-10-20');
  // Three registrations, two checked in.
  const csv = [
    'name,email,approval_status,created_at,checked_in_at',
    `Ada ${stamp},ada-${stamp}@example.org,approved,2026-10-10T18:00:00Z,2026-10-21T01:05:00Z`,
    `Grace ${stamp},grace-${stamp}@example.org,approved,2026-10-11T18:00:00Z,2026-10-21T01:10:00Z`,
    `Linus ${stamp},linus-${stamp}@example.org,approved,2026-10-12T18:00:00Z,`,
  ].join('\r\n');
  await dialog.getByLabel('CSV file').setInputFiles({ name: 'guests.csv', mimeType: 'text/csv', buffer: Buffer.from(csv) });

  await dialog.getByRole('button', { name: 'Check file' }).click();
  const result = dialog.locator('[data-import-result]');
  await expect(result).toContainText('Checked — nothing saved yet.');
  await expect(result).toContainText('3 registered, 2 checked in (67%)');

  await dialog.getByRole('button', { name: 'Import', exact: true }).click();
  await expect(result).toContainText(`Imported into “${name}”.`);
  await expect(result).toContainText('3 rows: 3 new, 0 updated, 0 skipped.');
  await expect(result).toContainText('3 registered, 2 checked in (67%)');

  // The new event opens with the same numbers.
  await result.getByRole('link', { name: 'Open the event' }).click();
  await expect(page).toHaveURL(/\/events\?id=/);
  await settle(page);
  const detail = openDialog(page);
  await expect(detail.getByRole('heading', { level: 2, name })).toBeVisible();
  // Exact tile label; the figure settles after the one-off count-up.
  const figure = (label: string) => detail.locator('.stat-tile').filter({ has: page.locator('.stat-tile-label', { hasText: new RegExp(`^${label}$`) }) }).locator('.stat-tile-value');
  await expect(figure('Registered')).toHaveText('3');
  await expect(figure('Checked in')).toHaveText('2');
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
    await dialog.getByLabel('Event', { exact: true }).selectOption('__new');
    await dialog.getByLabel('Event name').fill(title);
    await dialog.getByLabel('Luma event ID').fill(lumaId);
    await dialog.getByLabel('date').fill('2026-10-21');
    const csv = `name,email,approval_status\nAda ${stamp},ada-${stamp}@example.org,approved\nGrace ${stamp},grace-${stamp}@example.org,approved\n`;
    await dialog.getByLabel('CSV file').setInputFiles({ name: 'people.csv', mimeType: 'text/csv', buffer: Buffer.from(csv) });
    return { dialog, result: dialog.locator('[data-import-result]') };
  };
  const press = (dialog: ReturnType<typeof openDialog>, label: string) => dialog.getByRole('button', { name: label, exact: true }).click();

  const first = await upload(`evt-people${stamp}`, name);
  await press(first.dialog, 'Check file');
  await expect(first.result.locator('[data-import-groups]')).toContainText('2 new · 0 known');
  await press(first.dialog, 'Import');
  await expect(first.result).toContainText(`Imported into “${name}”.`);

  const again = await upload(`evt-people${stamp}`, name);
  await press(again.dialog, 'Import');
  await expect(again.result).toContainText(/Nothing changed\. Already imported into “agent-e2e people .+” on .+ by .+: 2 rows were in that import\./);
  await expect(again.result.locator('[data-import-groups]')).toHaveCount(0);

  // The same title and day under another Luma id: the preview warns, the import waits.
  const copy = await upload(`evt-peoplecopy${stamp}`, `${name.toUpperCase()}!`);
  await press(copy.dialog, 'Check file');
  await expect(copy.result.locator('[data-event-hold]')).toContainText(`“${name}” on Oct 21, 2026 already exists`);
  await expect(copy.result.getByRole('button')).toHaveCount(0);
  await press(copy.dialog, 'Import');
  await expect(copy.result).toContainText('The import waits until you choose.');

  // Another title, the same day and people: only a notice. The choice is asked twice, because
  // it holds for later imports.
  const renamed = await upload(`evt-peoplerenamed${stamp}`, `agent-e2e renamed ${stamp}`);
  await press(renamed.dialog, 'Check file');
  const similar = renamed.result.locator('[data-similar-event]');
  await expect(similar).toContainText(`2 of 2 people in this file are already at “${name}” on Oct 21, 2026.`);
  let asked = '';
  const answer = (yes: boolean) =>
    page.once('dialog', (d) => {
      asked = d.message();
      void (yes ? d.accept() : d.dismiss());
    });
  answer(false);
  await similar.getByRole('button', { name: 'Import into that event' }).click();
  expect(asked).toContain(`Import this file into “${name}”?`);
  expect(asked).toContain(`Every later import for this Luma event (“agent-e2e renamed ${stamp}”) will go into “${name}” too.`);
  await expect(similar).toBeVisible();
  answer(true);
  await similar.getByRole('button', { name: 'Import into that event' }).click();
  await expect(renamed.result).toContainText('Nothing changed.');
  await expect(renamed.result).toContainText(`The choice is saved: later imports for this Luma event go into “${name}” too.`);

  // The next file says where it goes and why, and the choice can be taken back there.
  const later = await upload(`evt-peoplerenamed${stamp}`, `agent-e2e renamed ${stamp}`);
  await press(later.dialog, 'Check file');
  const chosen = later.result.locator('[data-chosen-event]');
  await expect(chosen).toContainText(new RegExp(`Goes into “${name}”, as chosen on .+ by .+\\.`));
  answer(true);
  await chosen.getByRole('button', { name: 'Different event' }).click();
  await expect(similar).toBeVisible();
  expect(asked).toContain(`will no longer go into “${name}”`);
  await expect(chosen).toHaveCount(0);
  await expect(later.result).toContainText('2 new, 0 updated');
  const removed = later.dialog.getByText(`Choice removed. Later imports for this Luma event no longer go into “${name}”.`);
  await expect(removed).toBeVisible();
  await press(later.dialog, 'Check file');
  await expect(removed).toHaveCount(0);

  await page.goto('/members');
  const hold = page.locator('[data-needs-review] [data-event-hold]').filter({ hasText: name.toUpperCase() });
  await hold.getByRole('button', { name: 'Same event: import into it' }).click();
  await expect(hold).toHaveCount(0);
  await expect(page.locator('.toast')).toHaveText(`Imported into “${name}”: 0 new, 0 updated.`);
  // An event with no host team shows on every events page: leave none for the other specs.
  const left = await page.request.get(`/api/events?q=${encodeURIComponent(name)}`).then((r) => r.json());
  expect(left.items).toHaveLength(1);
  expect((await page.request.delete(`/api/events/${left.items[0].id}`)).ok()).toBe(true);
  expect(errors).toEqual([]);
});

// "Different event" is refused while the event has that Luma event's page as its link. The refusal
// says how to take the link out, and this follows it on the screen. Plus needs a Luma key, so the
// page is told the plan is Plus; the server answers for real.
for (const [plan, noLuma] of [['free', false], ['plus', true]] as const) {
  test(`events: what the refusal of "Different event" says can be done on Luma ${plan === 'plus' ? 'Plus, with No Luma on' : 'Free'}`, async ({ page }) => {
    const stamp = Date.now().toString(36);
    const [name, lumaId] = [`agent-e2e unlink ${plan} ${stamp}`, `evt-unlink${plan}${stamp}`];
    await devLogin(page, 'coordinator');
    await page.route('**/api/lookups', async (route) => {
      const r = await route.fetch();
      await route.fulfill({ response: r, json: { ...(await r.json()), lumaPlan: plan } });
    });
    await page.route(/\/api\/events\/[^/?]+$/, async (route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      const r = await route.fetch();
      const body = await r.json();
      if (body.event?.luma) body.event.luma.plan = plan;
      await route.fulfill({ response: r, json: body });
    });
    const made = await page.request.post('/api/events', { data: { name, hostTeamIds: ['team-events'], startsAt: '2026-10-22T18:00:00-07:00', endsAt: '2026-10-22T20:00:00-07:00', noLuma: true } });
    expect(made.ok(), await made.text()).toBe(true);
    const id = (await made.json()).event.id as string;
    const check = async (into?: string) => {
      await page.goto('/events?import=1');
      await settle(page);
      const dialog = openDialog(page);
      await dialog.getByLabel('Event', { exact: true }).selectOption('__new');
      await dialog.getByLabel('Event name').fill(into ?? `agent-e2e other ${stamp}`);
      await dialog.getByLabel('Luma event ID').fill(lumaId);
      await dialog.getByLabel('date').fill('2026-10-22');
      await dialog.getByLabel('CSV file').setInputFiles({ name: 'people.csv', mimeType: 'text/csv', buffer: Buffer.from(`name,email,approval_status\nAda ${stamp},ada-${stamp}@example.org,approved\n`) });
      await dialog.getByRole('button', { name: 'Check file', exact: true }).click();
      return dialog;
    };
    page.on('dialog', (d) => void d.accept());
    try {
      // The choice, as an officer makes it: the same title and day, then "Same event".
      const held = await check(name);
      await expect(held.locator('[data-event-hold]')).toContainText(`“${name}”`);
      await held.getByRole('button', { name: 'Import', exact: true }).click();
      await held.locator('[data-event-hold]').getByRole('button', { name: /^Same event/ }).click();
      await expect(held).toContainText(/Imported into|The choice is saved/);
      // Then somebody pasted that Luma event's page.
      const linked = await page.request.patch(`/api/events/${id}`, { data: { lumaUrl: `https://lu.ma/event/${lumaId}`, noLuma } });
      expect(linked.ok(), await linked.text()).toBe(true);

      let dialog = await check();
      const different = () => dialog.locator('[data-chosen-event]').getByRole('button', { name: 'Different event' }).click();
      await different();
      await expect(dialog.locator('[data-chosen-event]')).toContainText(`“${name}” is linked to this event on Luma, so its imports still go there. First open its handoff kit and choose Unlink.`);

      // Both menus have the kit: the editor's and the event's own.
      await page.goto(`/events?edit=${id}`);
      await settle(page);
      if (plan === 'plus') await expect(openDialog(page).getByLabel('Luma link')).toHaveCount(0);
      await openDialog(page).getByRole('button', { name: 'More actions' }).click();
      await expect(page.getByRole('menuitem', { name: 'Open handoff kit' })).toBeVisible();
      await page.goto(`/events?id=${id}`);
      await settle(page);
      await openDialog(page).getByRole('button', { name: 'More actions' }).click();
      await page.getByRole('menuitem', { name: 'Open handoff kit' }).click();
      const kit = page.locator('dialog#handoff');
      await kit.getByRole('button', { name: 'Unlink', exact: true }).click();
      await expect(kit.locator('#link-state')).toContainText('Unlinked.');

      dialog = await check();
      await different();
      await expect(dialog).toContainText(`Choice removed. Later imports for this Luma event no longer go into “${name}”.`);
      // Without a link, a No Luma event on Plus has nothing to hand off.
      if (plan === 'plus') {
        await page.goto(`/events?id=${id}`);
        await settle(page);
        await openDialog(page).getByRole('button', { name: 'More actions' }).click();
        await expect(page.getByRole('menuitem', { name: 'Delete event' })).toBeVisible();
        await expect(page.getByRole('menuitem', { name: 'Open handoff kit' })).toHaveCount(0);
      }
    } finally {
      await page.request.delete(`/api/events/${id}`);
    }
  });
}

// On Luma Plus, Unlink alone makes a published event publish a new Luma event, so the kit asks.
test('events: Unlink asks first when Luma Plus would publish a new Luma event', async ({ page }) => {
  const stamp = Date.now().toString(36);
  await devLogin(page, 'coordinator');
  let noLuma = false;
  await page.route(/\/api\/events\/[^/?]+$/, async (route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    const r = await route.fetch();
    const body = await r.json();
    if (body.event?.luma) Object.assign(body.event.luma, { plan: 'plus', noLuma });
    await route.fulfill({ response: r, json: body });
  });
  const lumaUrl = `https://lu.ma/event/evt-ask${stamp}`;
  const made = await page.request.post('/api/events', { data: { name: `agent-e2e ask ${stamp}`, hostTeamIds: ['team-events'], startsAt: '2026-10-23T18:00:00-07:00', endsAt: '2026-10-23T20:00:00-07:00', status: 'published', lumaUrl } });
  expect(made.ok(), await made.text()).toBe(true);
  const id = (await made.json()).event.id as string;
  const asked: string[] = [];
  let accept = false;
  page.on('dialog', (d) => {
    asked.push(d.message());
    void (accept ? d.accept() : d.dismiss());
  });
  const kit = page.locator('dialog#handoff');
  const unlink = kit.getByRole('button', { name: 'Unlink', exact: true });
  const open = async () => {
    await page.goto(`/events?kit=${id}`);
    await settle(page);
    await expect(unlink).toBeVisible();
  };
  try {
    await open();
    await unlink.click();
    expect(asked).toEqual(['This will publish a new Luma event. Choose No Luma first to avoid that.']);
    expect((await (await page.request.get(`/api/events/${id}`)).json()).event.lumaUrl).toBe(lumaUrl);
    accept = true;
    await unlink.click();
    await expect(kit.locator('#link-state')).toContainText('Unlinked.');
    expect(asked).toHaveLength(2);
    // With No Luma on nothing is published, so nothing is asked.
    expect((await page.request.patch(`/api/events/${id}`, { data: { lumaUrl } })).ok()).toBe(true);
    noLuma = true;
    await open();
    await unlink.click();
    await expect(kit.locator('#link-state')).toContainText('Unlinked.');
    expect(asked).toHaveLength(2);
  } finally {
    await page.request.delete(`/api/events/${id}`);
  }
});

test('events: files with nothing to import are refused, and a held one can be discarded', async ({ page }) => {
  const stamp = Date.now().toString(36);
  const name = `agent-e2e refuse ${stamp}`;
  await devLogin(page, 'coordinator');
  await page.goto('/events?import=1');
  await settle(page);
  const dialog = openDialog(page);
  await dialog.getByLabel('Event', { exact: true }).selectOption('__new');
  await dialog.getByLabel('Event name').fill(name);
  await dialog.getByLabel('Luma event ID').fill(`evt-refuse${stamp}`);
  await dialog.getByLabel('date').fill('2026-10-22');
  const send = async (body: Buffer) => {
    await dialog.getByLabel('CSV file').setInputFiles({ name: 'people.csv', mimeType: 'text/csv', buffer: body });
    await dialog.getByRole('button', { name: 'Import', exact: true }).click();
  };
  const events = () => page.request.get(`/api/events?q=${encodeURIComponent(name)}`).then(async (r) => (await r.json()).items as { id: string }[]);
  await send(Buffer.from('name,email\n'));
  await expect(dialog).toContainText('nothing under it, so nothing was saved');
  await send(Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x22]));
  await expect(dialog).toContainText("This isn't a readable CSV file.");
  await send(Buffer.from('name,email\nZo\xeb,zoe@example.org\n', 'latin1'));
  await expect(dialog).toContainText("This file isn't saved as UTF-8");
  expect(await events()).toHaveLength(0);

  // A row that can't be read is no failure: the result has no red edge.
  await send(Buffer.from(`name,email\nZoë,zoe-${stamp}@example.org\nBad,not-an-email\n`));
  const result = dialog.locator('[data-import-result]');
  await expect(result).toContainText('2 rows: 1 new, 0 updated, 1 skipped.');
  await expect(result).toHaveClass(/notice--info/);

  await dialog.getByLabel('Luma event ID').fill(`evt-refusecopy${stamp}`);
  await send(Buffer.from(`name,email\nAda,ada-${stamp}@example.org\n`));
  await expect(result).toContainText('The import waits until you choose.');
  page.once('dialog', (d) => {
    expect(d.message()).toBe("Discard people.csv? Its 1 row won't be imported.");
    void d.accept();
  });
  await result.getByRole('button', { name: 'Discard file' }).click();
  await expect(result).toContainText('Discarded. Nothing was imported');
  const left = await events();
  expect(left).toHaveLength(1);
  expect((await page.request.delete(`/api/events/${left[0]!.id}`)).ok()).toBe(true);
});

test('members: a name match and duplicate events wait under Needs review until an officer answers', async ({ page }) => {
  // The seed has no members (no D1), so the list is answered here.
  const match = { id: 'review-1', email: 'jlee.dev@mail.example', guestName: 'Jordan Lee', attendeeId: 'a-jordan', events: 2, member: { id: 'm-1', name: 'Jordan Lee', email: 'jordan@uw.example', joinDate: '2025-10-01' } };
  const hold = {
    id: 'hold-1', kind: 'luma_guests', fileName: '', rows: 0, name: 'Workshop', startsAt: '2026-10-20T18:00:00-07:00', eventId: 'ev-made',
    candidates: [{ id: 'ev-1', name: 'Workshop', startsAt: '2026-10-20T10:00:00-07:00' }, { id: 'ev-2', name: 'Workshop!', startsAt: '2026-10-20T14:00:00-07:00' }],
    createdBy: null, createdAt: '2026-10-21T00:00:00.000Z',
  };
  const file = { ...hold, id: 'hold-2', kind: 'reflections', fileName: 'survey.csv', rows: 3, eventId: null };
  let waiting = true;
  const sent: unknown[] = [];
  await page.route('**/api/people/reviews', (route) => route.fulfill({ json: { matches: waiting ? [match] : [], holds: waiting ? [hold, file] : [] } }));
  await page.route('**/api/people/reviews/review-1', (route) => {
    sent.push(route.request().postDataJSON());
    waiting = false;
    return route.fulfill({ json: { ok: true } });
  });
  const review = page.locator('[data-needs-review]');

  // An officer without Edit officers can say no, not yes.
  await devLogin(page, 'officer');
  await page.goto('/members');
  await expect(review.getByRole('button', { name: 'Not them' })).toBeVisible();
  await expect(review).toContainText('Linking a guest to a member needs the Edit officers permission.');
  await expect(review.getByRole('button', { name: "It's them" })).toHaveCount(0);

  await devLogin(page, 'coordinator');
  await page.goto('/members');
  await expect(review).toContainText('Needs review (3)');
  const events = review.locator('.guest-review-section').filter({ hasText: 'Is it the same event?' });
  await expect(events.locator('[data-event-hold]')).toHaveCount(2);
  await expect(events).not.toContainText("a member's name");
  // Imported automatically: nothing waits, so only "different" is offered.
  await expect(events.locator('[data-event-hold]').first().getByRole('button')).toHaveText(['Different event']);
  await expect(events.locator('[data-event-hold]').nth(1).getByRole('button')).toHaveCount(4);

  await expect(review).toContainText('Is this Jordan Lee, member since Oct 1, 2025 · jordan@uw.example?');
  let asked = '';
  const answer = (yes: boolean) =>
    page.once('dialog', (d) => {
      asked = d.message();
      void (yes ? d.accept() : d.dismiss());
    });
  answer(false);
  await review.getByRole('button', { name: "It's them" }).click();
  expect(asked).toContain('Guest: Jordan Lee, jlee.dev@mail.example\nMember: Jordan Lee, jordan@uw.example');
  expect(asked).toContain('2 events will move to Jordan Lee');
  expect(asked).toContain("You can undo this on Jordan Lee's profile.");
  await expect(review.getByRole('link', { name: 'Jordan Lee', exact: true })).toHaveAttribute('href', '/members/a-jordan');
  expect(sent).toEqual([]);
  answer(true);
  await review.getByRole('button', { name: "It's them" }).click();
  await expect(review).toHaveCount(0);
  await expect(page.locator('.toast')).toHaveText('Linked to Jordan Lee. 2 events moved.');
  expect(sent).toEqual([{ decision: 'confirm' }]);
});

test('events: the import form says when the events did not load, and tries again', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.route('**/api/lookups', (route) => route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The server had a problem.' } } }));
  await page.goto('/events?import=1');
  const form = openDialog(page).locator('form');
  await expect(form.getByRole('alert')).toContainText('Couldn’t load the events');
  await page.unroute('**/api/lookups');
  await form.getByRole('button', { name: 'Try again' }).click();
  await expect(form.getByRole('alert')).toHaveCount(0);
  await form.getByLabel('Event', { exact: true }).selectOption({ index: 1 });
});

test('events: a result goes when the form changes or the next try fails', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const metrics = { registered: 2, checkedIn: 0, reflections: 0, matchedReflections: 0, unmatchedReflections: 0, checkInRate: 0, reflectionRate: 0 };
  let answer: object = { eventId: null, event: null, chosen: null, kind: 'luma_guests', dryRun: true, status: 'previewed', rows: 2, created: 2, updated: 0, skipped: 0, errors: [], metrics, people: null, nameMatches: [], sharedNames: [], similarEvent: { id: 'ev-x', name: 'Event X', startsAt: '2026-10-21T18:00:00-07:00', shared: 2, people: 2 }, hold: null, previousImport: null };
  let fail = false;
  let release = () => {};
  let held = Promise.resolve();
  await page.route('**/api/events/import', async (route) => {
    await held;
    return fail ? route.fulfill({ status: 500, json: { error: { code: 'internal', message: 'The import failed.' } } }) : route.fulfill({ json: answer });
  });
  await page.goto('/events?import=1');
  await settle(page);
  const dialog = openDialog(page);
  const event = dialog.getByLabel('Event', { exact: true });
  const result = dialog.locator('[data-import-result]');
  const check = dialog.getByRole('button', { name: 'Check file' });
  await event.selectOption('__new');
  await dialog.getByLabel('Event name').fill('Copy of X');
  await dialog.getByLabel('Luma event ID').fill('evt-copy');
  await dialog.getByLabel('date').fill('2026-10-21');
  await dialog.getByLabel('CSV file').setInputFiles({ name: 'guests.csv', mimeType: 'text/csv', buffer: Buffer.from('name,email\nAda,ada@example.org\n') });
  const changes: (() => Promise<unknown>)[] = [
    () => dialog.getByLabel('Event name').fill('Copy of X again'),
    () => dialog.getByLabel('Luma event ID').fill('evt-copy2'),
    () => dialog.getByLabel('date').fill('2026-10-22'),
    () => dialog.getByRole('radio', { name: 'Reflection survey' }).check(),
    () => event.selectOption({ index: 1 }),
  ];
  for (const change of changes) {
    await check.click();
    await expect(result.getByRole('button', { name: 'Import into that event' })).toBeVisible();
    await change();
    await expect(result).toHaveCount(0);
  }

  // The form can't change under a request.
  held = new Promise((resolve) => (release = resolve));
  await check.click();
  await expect(event).toBeDisabled();
  release();
  await expect(result).toBeVisible();
  await expect(event).toBeEnabled();

  // Nor under "Different event", which ends with another check.
  answer = { ...answer, event: { id: 'ev-x', name: 'Event X', startsAt: '2026-10-21T18:00:00-07:00' }, chosen: { id: 'hold-1', at: '2026-10-22T18:00:00.000Z', by: null }, similarEvent: null };
  await check.click();
  held = new Promise((resolve) => (release = resolve));
  await page.route('**/api/people/holds/hold-1', async (route) => {
    await held;
    return route.fulfill({ json: answer });
  });
  page.once('dialog', (d) => void d.accept());
  await result.getByRole('button', { name: 'Different event' }).click();
  await expect(event).toBeDisabled();
  release();
  await expect(dialog.getByText('Choice removed.')).toBeVisible();
  await expect(event).toBeEnabled();

  fail = true;
  await check.click();
  await expect(dialog.getByRole('alert')).toHaveText('The import failed.');
  await expect(result).toHaveCount(0);
});
