import { expect, test } from '@playwright/test';
import { devLogin, devSignIn, isPhone, openDialog, settle } from './helpers';

test('Contacts has a Speakers view and keeps a contact with both types in Mentor', async ({ page }) => {
  await devLogin(page, 'officer');
  const made = await page.request.post('/api/contacts', { data: { name: 'Tidy directory example', types: ['speaker', 'mentor'] } });
  expect(made.ok()).toBe(true);
  const { contact } = await made.json();
  try {
    await page.goto(`/speakers?id=${contact.id}`);
    // The old detail link lands on the person drawer.
    await expect(page).toHaveURL(`/contacts?tab=speakers&person=${contact.id}`);
    await expect(page.getByRole('heading', { level: 1, name: 'External Contacts' })).toBeVisible();
    await expect(openDialog(page).getByRole('heading', { name: contact.name })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('tab', { name: /^Speaker/ })).toHaveAttribute('aria-selected', 'true');
    const directory = page.getByRole('table');
    if ((page.viewportSize()?.width ?? 0) >= 768) {
      await expect(directory.locator('th').filter({ hasText: 'Spoke at' })).toBeAttached();
      await expect(directory.getByRole('columnheader', { name: 'Type' })).toHaveCount(0);
    }
    await page.getByRole('tab', { name: /^Mentor/ }).click();
    await expect(directory.getByRole('button', { name: contact.name })).toBeVisible();
  } finally {
    await page.request.delete(`/api/contacts/${contact.id}`);
  }
});

test('Contacts names the past events someone came to, and says who has spoken without one', async ({ page }) => {
  await devLogin(page, 'coordinator');
  const stamp = Date.now().toString(36);
  const event = async (name: string, startsAt: string) => {
    const r = await page.request.post('/api/events', { data: { name: `${name} ${stamp}`, hostTeamIds: ['team-events'], startsAt } });
    expect(r.ok()).toBe(true);
    return (await r.json()).event as { id: string; name: string };
  };
  const contact = async (name: string, data: object) => {
    const r = await page.request.post('/api/contacts', { data: { name: `${name} ${stamp}`, types: ['speaker'], ...data } });
    expect(r.ok()).toBe(true);
    return (await r.json()).contact as { id: string };
  };
  const past = [await event('First talk', '2025-02-03T18:00:00-08:00'), await event('Second talk', '2025-03-03T18:00:00-08:00')];
  const ahead = await event('Coming talk', '2031-03-03T18:00:00-08:00');
  const came = await contact('Came', { eventIds: [...past, ahead].map((e) => e.id) });
  const spoke = await contact('Spoke', { hasSpokenForUs: true, eventIds: [ahead.id] });
  const neither = await contact('Neither', { hasSpokenForUs: false, eventIds: [ahead.id] });
  try {
    for (const tab of ['', '?tab=speakers']) {
      await page.goto(`/contacts${tab}`);
      await settle(page);
      const heading = page.locator('thead th', { hasText: tab ? 'Spoke at' : 'Events with us' });
      const column = await heading.evaluate((th) => (th as HTMLTableCellElement).cellIndex);
      // Phones hide the column, but the cells are the same ones.
      const cell = (id: string) => page.locator(`[data-contact-row="${id}"] > *`).nth(column);
      for (const e of past) await expect(cell(came.id)).toContainText(e.name);
      await expect(cell(came.id)).not.toContainText(ahead.name);
      await expect(cell(spoke.id)).toHaveText('Has spoken');
      await expect(cell(neither.id)).toHaveText('None yet');
    }
  } finally {
    for (const c of [came, spoke, neither]) await page.request.delete(`/api/contacts/${c.id}`);
    for (const e of [...past, ahead]) await page.request.delete(`/api/events/${e.id}`);
  }
});

test('on a phone, a contact nobody has reached says what has not happened', async ({ page }, info) => {
  await devLogin(page, 'officer');
  const made = await page.request.post('/api/contacts', { data: { name: `Unreached ${Date.now()}`, types: ['mentor'] } });
  const { contact } = await made.json();
  try {
    await page.goto('/contacts');
    await settle(page);
    const row = page.locator(`[data-contact-row="${contact.id}"]`);
    const words = row.locator('.contact-phone-words');
    await expect(row).toContainText('Not reached out yet');
    if (info.project.name === 'phone') await expect(words).toBeVisible();
    else await expect(words).toBeHidden(); // the column's heading says it
  } finally {
    await page.request.delete(`/api/contacts/${contact.id}`);
  }
});

test('the sign-in chip says which email is missing, and fits', async ({ page }) => {
  await page.route('**/api/officers', async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    for (const o of json.officers) if (o.access) {
      delete o.accessEmail;
      o.access = { email: null, state: 'sync_off' };
    }
    await route.fulfill({ response, json });
  });
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  const chip = page.locator('[data-cell="sign-in"] .people-chip').first();
  await expect(chip).toHaveText('No sign-in email');
  expect(await chip.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
});

test('Officers opens and closes whole groups from one directory table', async ({ page }) => {
  await devLogin(page, 'coordinator');
  await page.goto('/officers');
  await settle(page);
  const table = page.getByRole('table', { name: 'Officers directory' });
  await expect(table).toHaveCount(1);
  const officers = table.getByRole('button', { name: /^Officers/ });
  const person = table.getByRole('button', { name: 'Jordan Lee', exact: true });
  await expect(person).toBeVisible();
  const row = table.getByRole('row').filter({ has: page.getByRole('button', { name: 'Jordan Lee', exact: true }) });
  const height = (await row.boundingBox())!.height;
  if (page.viewportSize()!.width < 768) expect(Math.round(height)).toBeGreaterThanOrEqual(64);
  else expect(height).toBeCloseTo(48, 3); // measured as 48.00003 once
  const avatar = (await row.locator('.avatar').boundingBox())!;
  expect(Math.round(avatar.width)).toBe(page.viewportSize()!.width < 768 ? 36 : 32);
  await expect(row.locator('.person-name')).toHaveCSS('font-size', '14px');
  await officers.focus();
  await page.keyboard.press('Enter');
  await expect(officers).toHaveAttribute('aria-expanded', 'false');
  await expect(person).toBeHidden();
  await page.keyboard.press('Space');
  await expect(person).toBeVisible();
});

test('an empty tab is the card itself: no box inside it, and no blank band under it', async ({ page }) => {
  await page.route('**/api/contacts', async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    await route.fulfill({ response, json: { ...json, items: json.items.map((c: object) => ({ ...c, types: ['mentor'], topics: ['A very long topic name that nobody would ever pick '.repeat(3).trim()] })) } });
  });
  await devLogin(page, 'officer');
  await page.goto('/contacts?tab=speakers');
  await settle(page);
  const empty = page.locator('.people-empty');
  await expect(empty).toContainText('No Speaker contacts yet');
  await expect(empty).toHaveCSS('border-top-width', '0px');
  const gap = () => page.evaluate(() => document.querySelector('[data-people-card="contacts"]')!.getBoundingClientRect().bottom - document.querySelector('.people-empty')!.getBoundingClientRect().bottom);
  await expect.poll(gap).toBeLessThan(4);
  // One long topic does not stretch its filter.
  const topic = page.getByLabel('Topic', { exact: true });
  if (await topic.isVisible()) expect((await topic.boundingBox())!.width).toBeLessThanOrEqual(200);
  // The whole placeholder shows.
  const search = page.getByLabel('Find a contact');
  expect(await search.evaluate((el: HTMLInputElement) => {
    const c = document.createElement('canvas').getContext('2d')!;
    const s = getComputedStyle(el);
    c.font = s.font;
    return c.measureText(el.placeholder).width <= el.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight);
  })).toBe(true);
});

test('a phone reaches every tab of External Contacts, with Add type always in view', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone');
  await devLogin(page, 'officer');
  await page.goto('/contacts');
  const tabs = page.getByRole('tablist', { name: 'Contacts' }).getByRole('tab');
  await expect(tabs.filter({ hasText: /^(Everyone|Speaker|Mentor|Club Support)\s*\d/ })).toHaveCount(4);
  const add = (await page.getByRole('button', { name: 'Add type' }).boundingBox())!;
  expect(add.x + add.width).toBeLessThanOrEqual(page.viewportSize()!.width);
  for (const tab of await tabs.all()) {
    await tab.click();
    await expect(tab).toHaveAttribute('aria-selected', 'true');
    await expect.poll(async () => { const box = (await tab.boundingBox())!; return box.x >= 0 && box.x + box.width <= page.viewportSize()!.width; }).toBe(true);
  }
});

test('the tabs on Officers and Contacts run from edge to edge on a phone', async ({ page }) => {
  test.skip(!isPhone(page), 'phones only');
  await devSignIn(page, { as: 'owner' });
  for (const path of ['/officers', '/contacts']) {
    await page.goto(path);
    // On Contacts the bar also holds the buttons for the types.
    const tabs = path === '/contacts' ? page.locator('.contact-types-bar') : page.getByRole('main').getByRole('tablist').first();
    await expect(tabs).toBeVisible();
    await expect.poll(async () => { const b = (await tabs.boundingBox())!; return [b.x, b.width]; }).toEqual([0, page.viewportSize()!.width]);
  }
  // On the narrowest phones the last count still fits.
  await page.setViewportSize({ width: 360, height: 740 });
  for (const path of ['/buildspace-launchpad']) {
    await page.goto(path);
    const last = page.getByRole('main').getByRole('tab').last();
    await expect(last).toBeVisible();
    await expect.poll(() => last.evaluate((t) => t.getBoundingClientRect().right), path).toBeLessThanOrEqual(360);
  }
});

test('Contacts reveals toolbar filters on a phone and Escape restores focus', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone');
  await devLogin(page, 'officer');
  await page.goto('/contacts');
  const filters = page.getByRole('button', { name: /^Filters/ });
  const topics = page.getByLabel('Topic', { exact: true });
  await expect(topics).toBeHidden();
  await filters.click();
  await expect(filters).toHaveAttribute('aria-expanded', 'true');
  await expect(topics).toBeVisible();
  await topics.focus();
  await page.keyboard.press('Escape');
  await expect(topics).toBeHidden();
  await expect(filters).toBeFocused();
  // The folded filters say how many are on.
  await filters.click();
  await page.getByLabel('Speaking history').selectOption('true');
  await page.keyboard.press('Escape');
  await expect(filters).toHaveAccessibleName('Filters 1 on');
});

test('Members and Officers say how many of their folded filters are on', async ({ page }, info) => {
  test.skip(info.project.name !== 'phone');
  await devLogin(page, 'officer');
  const filters = page.getByRole('button', { name: /^Filters/ });
  for (const [path, label] of [['/members', 'Has been officer'], ['/officers', 'Team']] as const) {
    await page.goto(path);
    await filters.click();
    await page.getByLabel(label, { exact: true }).selectOption({ index: 1 });
    await expect(filters).toHaveAccessibleName('Filters 1 on');
    await page.locator('.tools').getByRole('button', { name: 'Clear filters' }).click();
    await expect(filters).toHaveAccessibleName('Filters');
    await expect(filters).toBeFocused();
  }
});
