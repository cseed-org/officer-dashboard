import { expect, test, type Page, type Route } from '@playwright/test';
import { devLoginSkipTour, overflow, pastEdge, question, settle, THEMES, useTheme } from './helpers';

/**
 * Invite a group on the Officers page, and where its link lands (/join). The test server has no Cloudflare
 * Access, so the group answers are made here; the rules are in server/internal/api/invite_groups_test.go.
 */
test.use({ contextOptions: { reducedMotion: 'reduce' } });

const LINK = 'https://officers.example.org/join?invite=sample-link';
const team = { id: 'team-events', name: 'Events' };
const day = 864e5;
const waits = (id: string, name: string, email: string, state = 'adding') => ({ id, name, email, joinedAt: null, userId: null, access: { email, state } });
const joined = (id: string, name: string) => ({ id, name, email: null, joinedAt: new Date(Date.now() - day).toISOString(), userId: 'user-priya' });
type Person = ReturnType<typeof waits> | ReturnType<typeof joined>;
const makeGroup = (people: Person[], over: { status?: string; endedAt?: string; neverJoined?: number } = {}) => ({
  id: 'g1', status: 'open', subteams: [team], createdBy: { id: 'user-leadership', name: 'Ava Chen', avatarUrl: null }, createdAt: new Date().toISOString(),
  expiresAt: new Date(Date.now() + 7 * day).toISOString(), endedAt: null as string | null, people, neverJoined: 0, ...over,
});
type Group = ReturnType<typeof makeGroup>;

interface Fake { groups: Group[]; available: boolean; missing: string[]; accessSync: boolean; sent: { method: string; path: string; body: any }[]; answer: (r: Fake['sent'][number]) => { status?: number; json: unknown } }
const changed = (group: Group | null, over: Record<string, unknown> = {}) => ({ group, link: null, skipped: [], access: null, ...over });

async function fake(page: Page, over: Partial<Fake> = {}): Promise<Fake> {
  const f: Fake = { groups: [], available: true, missing: [], accessSync: true, sent: [], answer: () => ({ json: changed(null) }), ...over };
  await page.route(/\/api\/invite-groups(\/|$|\?)/, async (route: Route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname.replace('/api/invite-groups', '');
    if (req.method() === 'GET') return route.fulfill({ json: path.endsWith('/link') ? { link: LINK } : { groups: f.groups, available: f.available, missing: f.missing, accessSync: f.accessSync } });
    const sent = { method: req.method(), path, body: req.postDataJSON() };
    f.sent.push(sent);
    const a = f.answer(sent);
    await route.fulfill({ status: a.status ?? 200, json: a.json });
  });
  return f;
}
const open = async (page: Page, path: string) => {
  await devLoginSkipTour(page, 'coordinator');
  await page.goto(path);
  await settle(page);
};
const form = (page: Page) => page.locator('[data-group-form]');
const drawer = (page: Page) => page.locator('#invite-group-details');
const row = (page: Page, n: number) => page.getByRole('group', { name: `Person ${n}`, exact: true });
async function fillRow(page: Page, n: number, name: string, email: string) {
  await row(page, n).getByLabel(/^Full name/).fill(name);
  await row(page, n).getByLabel(/^School email/).fill(email);
}

test('inviting a group: rows by keyboard, one link, and who was skipped', async ({ page }) => {
  const f = await fake(page);
  f.answer = () => {
    const g = makeGroup([waits('p1', 'Alex Kim', 'alex@example.edu'), waits('p2', 'Casey Lin', 'casey@example.edu')]);
    f.groups = [g];
    return { json: changed(g, { link: LINK, access: 'approved', skipped: [{ name: 'Priya Shah', email: 'priya@example.edu', reason: 'officer' }] }) };
  };
  await open(page, '/officers');
  await page.getByRole('button', { name: 'Invite a group' }).click();
  await row(page, 1).getByLabel(/^Full name/).click();
  for (const [name, email] of [['Alex Kim', 'Alex@example.edu'], ['Casey Lin', 'casey@example.edu'], ['Priya Shah', 'priya@example.edu']]) {
    await page.keyboard.type(name!);
    await page.keyboard.press('Enter');
    await page.keyboard.type(email!);
    await page.keyboard.press('Enter');
  }
  // Enter on the last row made a fourth, empty one: it is left out.
  await expect(row(page, 4).getByLabel(/^Full name/)).toBeFocused();
  await form(page).getByRole('checkbox', { name: 'Events' }).check({ force: true });
  await form(page).getByLabel('The link works for').selectOption('14');
  await form(page).getByRole('button', { name: 'Create link' }).click();

  await expect(drawer(page).getByRole('heading', { name: 'Group for Events' })).toBeVisible();
  await expect(page.locator('dialog[open]')).toHaveCount(1);
  expect(f.sent).toEqual([{ method: 'POST', path: '', body: { people: [{ name: 'Alex Kim', email: 'alex@example.edu' }, { name: 'Casey Lin', email: 'casey@example.edu' }, { name: 'Priya Shah', email: 'priya@example.edu' }], subteamIds: ['team-events'], expiresInDays: 14 } }]);
  await expect(drawer(page).locator('[data-invite-link] code')).toHaveText(LINK);
  await expect(drawer(page).locator('[data-group-outcome]')).toContainText('2 people added. You approved their emails for sign-in.');
  await expect(drawer(page).locator('[data-skipped="officer"]')).toContainText('Already an officer');
  await expect(drawer(page).locator('[data-group-people="waiting"] li')).toHaveCount(2);
  expect(await overflow(page)).toEqual([]);

  // It is still there after the panel closes, on the Invites tab.
  await drawer(page).getByRole('button', { name: 'Done' }).click();
  await page.goto('/officers?tab=invites');
  await expect(page.locator('[data-invite-group="g1"]')).toContainText('0 of 2 joined');
});

test('mistakes are named next to their row, and the first takes the focus', async ({ page }) => {
  const f = await fake(page);
  await open(page, '/officers?group=new');
  await form(page).getByRole('button', { name: 'Create link' }).click();
  await expect(row(page, 1)).toContainText('Add at least one person');
  await expect(form(page)).toContainText('Choose at least one team');
  await fillRow(page, 1, 'Alex Kim', 'alex@example.edu');
  await fillRow(page, 2, '', 'ALEX@example.edu');
  await fillRow(page, 3, 'Casey Lin', 'casey');
  await form(page).getByRole('checkbox', { name: 'Events' }).check({ force: true });
  await form(page).getByRole('button', { name: 'Create link' }).click();
  await expect(row(page, 2)).toContainText('Enter their full name');
  await expect(row(page, 2)).toContainText('This email is already in the list');
  await expect(row(page, 3)).toContainText('That isn’t an email address');
  await expect(row(page, 2).getByLabel(/^Full name/)).toBeFocused();
  expect(f.sent).toEqual([]);

  // The server's own errors, and a list in which nobody can be invited, go to the row too. Nothing typed is lost.
  await page.getByRole('button', { name: /^Remove person 2/ }).click();
  await expect(row(page, 2).getByLabel(/^Full name/)).toBeFocused();
  await fillRow(page, 2, 'Casey Lin', 'casey@example.edu');
  f.answer = () => ({ status: 400, json: { error: { code: 'bad_request', message: 'Validation failed', details: { formErrors: [], fieldErrors: { 'people.1.email': ['Not this one'] } } } } });
  await form(page).getByRole('button', { name: 'Create link' }).click();
  await expect(row(page, 2)).toContainText('Not this one');
  f.answer = () => ({ json: changed(null, { skipped: [{ name: 'Alex Kim', email: 'alex@example.edu', reason: 'invited' }, { name: 'Casey Lin', email: 'casey@example.edu', reason: 'in_group' }] }) });
  await form(page).getByRole('button', { name: 'Create link' }).click();
  await expect(row(page, 1)).toContainText('Already has an invite of their own');
  await expect(row(page, 2)).toContainText('Already in another group');
  await expect(form(page)).toContainText('no link was made');

  // Leaving asks first.
  await page.keyboard.press('Escape');
  await expect(page.getByRole('alertdialog', { name: 'Leave without saving?' })).toBeVisible();
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await expect(row(page, 1).getByLabel(/^Full name/)).toHaveValue('Alex Kim');
});

test('an own end is at most 30 days away', async ({ page }) => {
  const f = await fake(page);
  await open(page, '/officers?group=new');
  await fillRow(page, 1, 'Alex Kim', 'alex@example.edu');
  await form(page).getByRole('checkbox', { name: 'Events' }).check({ force: true });
  await form(page).getByLabel('The link works for').selectOption('own');
  const at = (days: number) => new Date(Date.now() + days * day).toISOString().slice(0, 16);
  const until = form(page).getByLabel('Until', { exact: true });
  const create = form(page).getByRole('button', { name: 'Create link' });
  await create.click();
  await expect(form(page)).toContainText('Choose a date and time');
  await until.fill(at(40));
  await create.click();
  await expect(form(page)).toContainText('at most 30 days');
  await until.fill(at(-3));
  await create.click();
  await expect(form(page)).toContainText('Choose a time in the future');
  await until.fill(at(10));
  await create.click();
  await expect.poll(() => f.sent.length).toBe(1);
  expect(Math.abs(Date.parse(f.sent[0]!.body.expiresAt) - Date.now() - 10 * day)).toBeLessThan(day);
});

test('a working link: add people, fix one, remove one, change the end, turn it off', async ({ page }) => {
  let g = makeGroup([joined('p0', 'Priya Shah'), waits('p1', 'Alex Kim', 'alex@example.edu', 'has_access'), waits('p2', 'Casey Lin', 'casey@example.edu', 'has_access')]);
  const f = await fake(page, { groups: [g] });
  const set = (next: Group) => { g = next; f.groups = [next]; };
  await open(page, '/officers?tab=invites');
  await page.locator('[data-invite-group="g1"]').getByRole('button', { name: 'Events', exact: true }).click();
  await expect(drawer(page).locator('[data-group-people="joined"]')).toContainText('Priya Shah');

  f.answer = () => { set({ ...g, people: [...g.people, waits('p3', 'Dana Wu', 'dana@example.edu', 'held')] }); return { json: changed(g, { access: 'held' }) }; };
  await drawer(page).getByRole('button', { name: 'Add people' }).click();
  await fillRow(page, 1, 'Dana Wu', 'dana@example.edu');
  await drawer(page).getByRole('button', { name: 'Add people' }).click();
  await expect(drawer(page).locator('[data-group-access="held"]')).toContainText('look through what is waiting');
  await expect(drawer(page).getByRole('link', { name: 'Open the sign-in list' })).toHaveAttribute('href', '/settings#sign-in-list');
  await expect(drawer(page).locator('[data-group-outcome]')).not.toContainText('You approved');
  await expect(drawer(page).locator('[data-group-people="waiting"] li')).toHaveCount(3);

  f.answer = () => { set({ ...g, people: g.people.map((p) => (p.id === 'p1' ? waits('p1', 'Alex Kim', 'alexk@example.edu') : p)) }); return { json: changed(g, { access: 'approved' }) }; };
  await drawer(page).getByRole('button', { name: 'More for Alex Kim' }).click();
  await page.getByRole('menuitem', { name: 'Edit name or email' }).click();
  await drawer(page).getByLabel('School email').fill('alexk@example.edu');
  // Back asks, since it was changed.
  await drawer(page).getByRole('button', { name: 'Back' }).click();
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await drawer(page).getByRole('button', { name: 'Save' }).click();
  await expect(drawer(page).locator('[data-group-people="waiting"]')).toContainText('alexk@example.edu');
  expect(f.sent.at(-1)).toEqual({ method: 'PATCH', path: '/g1/people/p1', body: { email: 'alexk@example.edu' } });
  await expect(drawer(page).locator('[data-group-outcome]')).toContainText('Alex Kim saved. You approved their email for sign-in.');

  // Fixed while others wait: nothing was approved, and the screen says so.
  f.answer = () => ({ json: changed(g, { access: 'held' }) });
  await drawer(page).getByRole('button', { name: 'More for Alex Kim' }).click();
  await page.getByRole('menuitem', { name: 'Edit name or email' }).click();
  await drawer(page).getByLabel('School email').fill('alex.kim@example.edu');
  await drawer(page).getByRole('button', { name: 'Save' }).click();
  await expect(drawer(page).locator('[data-group-access="held"]')).toContainText('no sign-in code yet');
  await expect(drawer(page).locator('[data-group-outcome]')).not.toContainText('You approved');

  f.answer = () => { set({ ...g, people: g.people.filter((p) => p.id !== 'p2') }); return { json: changed(g) }; };
  await drawer(page).getByRole('button', { name: 'More for Casey Lin' }).click();
  await page.getByRole('menuitem', { name: 'Remove' }).click();
  await question(page).getByRole('button', { name: 'Remove' }).click();
  await expect(drawer(page).locator('[data-group-outcome]')).toContainText('Casey Lin removed.');

  f.answer = () => { set({ ...g, expiresAt: new Date(Date.now() + 30 * day).toISOString() }); return { json: changed(g) }; };
  await drawer(page).getByRole('button', { name: 'Change end' }).click();
  await drawer(page).getByLabel('The link works for').selectOption('30');
  await drawer(page).getByRole('button', { name: 'Save' }).click();
  await expect(drawer(page).locator('[data-group-outcome]')).toContainText('The link now works until');
  await expect(drawer(page).locator('[data-invite-link] code')).toHaveText(LINK);

  f.answer = () => { set({ ...g, status: 'turned_off', endedAt: new Date().toISOString(), people: g.people.filter((p) => p.joinedAt), neverJoined: 2 }); return { json: changed(g) }; };
  await drawer(page).getByRole('button', { name: 'Turn off' }).click();
  await expect(question(page)).toContainText('2 people who haven’t joined will be removed');
  await question(page).getByRole('button', { name: 'Turn off' }).click();
  await expect(drawer(page).locator('[data-group-never-joined]')).toContainText('2 people never joined and were removed.');
  await expect(drawer(page).locator('[data-invite-link]')).toHaveCount(0);
  await expect(drawer(page).locator('[data-group-people="joined"]')).toContainText('Priya Shah');
});

test('without the sync, the emails to add and take out by hand are listed', async ({ page }) => {
  const f = await fake(page, { accessSync: false, groups: [makeGroup([waits('p1', 'Alex Kim', 'alex@example.edu', 'sync_off'), waits('p2', 'Casey Lin', 'casey@example.edu', 'sync_off')])] });
  await open(page, '/officers?tab=invites&group=g1');
  await expect(drawer(page).locator('[data-group-by-hand="add"] li')).toHaveText(['alex@example.edu', 'casey@example.edu']);
  f.answer = () => { f.groups = [makeGroup([], { status: 'turned_off', endedAt: new Date().toISOString(), neverJoined: 2 })]; return { json: changed(f.groups[0]!) }; };
  await drawer(page).getByRole('button', { name: 'Turn off' }).click();
  await question(page).getByRole('button', { name: 'Turn off' }).click();
  await expect(drawer(page).locator('[data-group-by-hand="remove"] li')).toHaveText(['alex@example.edu', 'casey@example.edu']);
});

test('a server that is not set up says what is missing instead of the form', async ({ page }) => {
  await fake(page, { available: false, missing: ['verification', 'sealing_key'] });
  await open(page, '/officers');
  await page.getByRole('button', { name: 'Invite a group' }).click();
  const box = page.locator('[data-group-unavailable]');
  await expect(box.locator('[data-group-missing]')).toHaveCount(2);
  await expect(box).toContainText('Check the Cloudflare sign-in');
  await expect(form(page)).toHaveCount(0);
});

test('without Invite and add officers there is no button', async ({ page }) => {
  const f = await fake(page);
  await devLoginSkipTour(page, 'officer');
  await page.goto('/officers?group=new');
  await settle(page);
  await expect(page.locator('[data-directory]')).toBeVisible();
  await expect(page.locator('[data-open-group], [data-group-form]')).toHaveCount(0);
  expect(f.sent).toEqual([]);
});

const preview = (page: Page, valid: boolean, email: string | null) => page.route(/\/api\/join(\?|$)/, (r) => r.fulfill({ json: { valid, email } }));

test('the link: the verified email, then Discord', async ({ page }) => {
  await preview(page, true, 'alex@example.edu');
  await page.goto('/join?invite=sample-link');
  await expect(page.getByRole('heading', { name: 'Join the officer team' })).toBeVisible();
  await expect(page.locator('[data-join-email]')).toHaveText('alex@example.edu');
  await expect(page.getByRole('link', { name: 'Continue with Discord' })).toHaveAttribute('href', '/auth/login?group=sample-link');
  // A sign-in that failed comes back without the token, and can be tried again.
  await page.goto('/join?error=own_invite');
  await expect(page.locator('[data-join-error]')).toContainText('already has an invite of its own');
  await expect(page.getByRole('link', { name: 'Continue with Discord' })).toHaveAttribute('href', '/auth/login?group=sample-link');
});

test('a link that can’t be used says whom to ask, and names nobody', async ({ page }) => {
  await preview(page, false, 'other@example.edu');
  for (const url of ['/join?invite=sample-link', '/join?error=unavailable', '/join']) {
    await page.goto(url);
    await expect(page.getByRole('heading', { name: 'This link can’t be used' })).toBeVisible();
    await expect(page.locator('[data-join]')).toContainText('Ask the person who invited you');
    await expect(page.locator('[data-join-continue]')).toHaveCount(0);
  }
  await expect(page).toHaveURL(/\/join$/); // nobody signed in is not sent to /login
});

test('signed in as someone else, the link offers to sign out first', async ({ page }) => {
  await devLoginSkipTour(page, 'officer');
  await preview(page, true, 'alex@example.edu');
  await page.goto('/join?invite=sample-link');
  await expect(page.getByRole('heading', { name: 'You’re signed in already' })).toBeVisible();
  await expect(page.locator('[data-join-continue]')).toHaveCount(0);
  await page.getByRole('button', { name: 'Sign out and use this link' }).click();
  await expect(page).toHaveURL(/\/join\?invite=sample-link$/);
  await expect(page.getByRole('link', { name: 'Continue with Discord' })).toBeVisible();
});

test('nothing is cut off or out of reach, in light and dark', async ({ page }) => {
  await fake(page, { groups: [makeGroup([joined('p0', 'Priya Shah'), waits('p1', 'Alexandria Montgomery-Fitzgerald', 'alexandria.montgomery-fitzgerald@students.example.edu', 'held')])] });
  await preview(page, false, 'other@example.edu');
  await devLoginSkipTour(page, 'coordinator');
  for (const theme of THEMES) {
    await useTheme(page, theme);
    for (const [url, part] of [['/officers?group=new', '#invite-group'], ['/officers?tab=invites&group=g1', '#invite-group-details'], ['/officers?tab=invites', '[data-invite-groups]']] as const) {
      await page.goto(url);
      await settle(page);
      await expect(page.locator(part)).toBeVisible();
      expect(await overflow(page), `${url} in ${theme}`).toEqual([]);
      expect(await pastEdge(page), `${url} in ${theme}`).toEqual([]);
    }
  }
});
