import { expect, test, type Page } from '@playwright/test';
import { devLoginOwner, openFold, overflow } from './helpers';
import type { fakeD1 } from './fake-d1';

/**
 * A person's profile and the Undo for "It's them", against the real server. Only Cloudflare D1 is a
 * stand-in. Runs with compose.e2e-d1.yaml, and skips itself anywhere else.
 */
const port = Number(process.env.E2E_FAKE_D1);
test.skip(!port, 'needs the server from compose.e2e-d1.yaml');

let d1: Awaited<ReturnType<typeof fakeD1>>;
test.beforeAll(async () => {
  if (port) d1 = await (await import('./fake-d1')).fakeD1(port);
});
test.afterAll(() => d1?.close());

const HEAD = 'api_id,name,email,approval_status,checked_in_at\n';
const importGuests = (page: Page, event: string, name: string, day: string, rows: string) =>
  page.evaluate(
    async ({ event, name, day, rows }) => {
      const body = new FormData();
      for (const [k, v] of Object.entries({ kind: 'luma_guests', lumaEventId: event, eventName: name, eventStartsAt: `${day}T18:00:00-08:00` })) body.append(k, v);
      body.append('file', new File([rows], 'guests.csv', { type: 'text/csv' }));
      const res = await fetch('/api/events/import', { method: 'POST', body });
      if (!res.ok) throw new Error(`${res.status} ${await res.text()}`);
    },
    { event, name, day, rows: HEAD + rows },
  );

const figure = (page: Page, name: string) => page.locator(`.profile [data-stat="${name}"] .stat-tile-value`);

test("It's them and back: the guest's page, the member's profile, and Undo after another import", async ({ page }, info) => {
  const stamp = `${info.project.name}${Date.now().toString(36)}`;
  const [maya, last] = [`e2e-m-${stamp}`, `Quill${stamp}`];
  const mail = `maya-${stamp}@uw.example`;
  const other = `maya-${stamp}@mail.example`;
  const friend = `friend-${stamp}@mail.example`;
  d1.add(maya, 'Maya', last, mail); // joined 2026-01-02
  await devLoginOwner(page);
  // The stand-in has no analytics, so the answer is 502 although D1 was read.
  await page.evaluate(() => fetch('/api/cloudflare/sync', { method: 'POST' }));
  const day = { phone: '11', tablet: '12', desktop: '13' }[info.project.name]!;
  const [came, missed, before] = [`agent-e2e came ${stamp}`, `agent-e2e missed ${stamp}`, `agent-e2e before ${stamp}`];
  const at = (d: string) => `${d}T18:05:00Z`;
  await importGuests(page, `evt-a${stamp}`, came, `2026-02-${day}`, `g1-${stamp},Maya ${last},${mail},approved,${at(`2026-02-${day}`)}\n`);
  await importGuests(page, `evt-b${stamp}`, missed, `2026-03-${day}`, `g2-${stamp},Maya ${last},${mail},approved,\ng3-${stamp},A Friend,${friend},approved,${at(`2026-03-${day}`)}\n`);
  await importGuests(page, `evt-c${stamp}`, before, `2025-11-${day}`, `g4-${stamp},Maya ${last},${other},approved,${at(`2025-11-${day}`)}\n`);

  // The guest has their own page until somebody answers.
  await page.goto('/members');
  const question = page.locator('[data-name-matches] li', { hasText: other });
  await question.getByRole('link', { name: `Maya ${last}`, exact: true }).click();
  await expect(page).toHaveURL(/\/members\/[^/?]+$/);
  const guestPage = page.url();
  await expect(page.locator('[data-profile-chips]')).toHaveText('Attendee');
  await expect(figure(page, 'attendance-rate')).toHaveText('100%');
  await expect(page.locator('[data-profile-event]')).toHaveCount(1);
  await page.locator('[data-record-back]').click();

  let asked = '';
  page.once('dialog', (d) => {
    asked = d.message();
    void d.accept();
  });
  await question.getByRole('button', { name: /^It's them/ }).click();
  await expect(page.getByText(`Linked to Maya ${last}. 1 event moved.`)).toBeVisible();
  expect(asked).toContain(`You can undo this on Maya ${last}'s profile.`);

  // The name opens the drawer, the drawer opens the profile, and the guest's old link leads there too.
  await page.getByLabel('Search members').fill(last);
  await page.getByRole('button', { name: `Maya ${last}`, exact: true }).click();
  await page.locator('#member-detail[open]').getByRole('link', { name: 'Open profile' }).click();
  await expect(page).toHaveURL(new RegExp(`/members/${maya}$`));
  await page.goto(guestPage);
  await expect(page).toHaveURL(new RegExp(`/members/${maya}$`));
  await expect(page.getByRole('heading', { level: 1, name: `Maya ${last}` })).toBeVisible();
  await expect(page.locator('[data-profile-facts]')).toContainText('joined ');
  await expect(figure(page, 'rsvp-d')).toHaveText('3');
  await expect(figure(page, 'attended')).toHaveText('2');
  await expect(figure(page, 'attendance-rate')).toHaveText('67%');
  const events = page.locator('[data-profile-event]');
  await expect(events).toHaveCount(3);
  await expect(events.nth(0)).toContainText(missed);
  await expect(events.nth(0)).toContainText('No show');
  await expect(events.nth(2)).toContainText('as an attendee, before joining');
  await openFold(page.locator('.profile'), /^About/);
  await expect(page.getByRole('list', { name: 'Emails' })).toContainText('Confirmed by');

  // Another import for the same address goes to Maya, and Undo takes that one back too.
  const later = `agent-e2e later ${stamp}`;
  await importGuests(page, `evt-d${stamp}`, later, `2026-04-${day}`, `g5-${stamp},Maya ${last},${other},approved,${at(`2026-04-${day}`)}\n`);
  await page.reload();
  await expect(events).toHaveCount(4);
  await openFold(page.locator('.profile'), /^About/);
  // Unfolded: until then the section is clipped, and scrolling to Undo inside it moves the button mid-click.
  await expect(page.locator('#profile-about .fold-body')).toHaveCSS('overflow', 'visible');
  await page.getByRole('button', { name: /^Undo: / }).click();
  const dialog = page.getByRole('dialog', { name: "Undo It's them" });
  await expect(dialog).toContainText(`2 events under ${other} leave Maya ${last}’s timeline.`);
  await dialog.getByRole('button', { name: 'Undo', exact: true }).click();
  const said = page.locator('[data-merge-undone]');
  await expect(said).toContainText(`${other} is separate from Maya ${last} again. 2 events moved back to them.`);
  await expect(said).toBeFocused();
  await expect(events).toHaveCount(2);
  await expect(figure(page, 'attendance-rate')).toHaveText('50%');
  await expect(page.getByRole('button', { name: /^About/ })).toContainText('1 email · no officer account');
  expect(await overflow(page)).toEqual([]);

  await said.getByRole('link').click();
  await expect(page).toHaveURL(guestPage);
  await expect(page.locator('[data-profile-chips]')).toHaveText('Attendee');
  await expect(events).toHaveCount(2);
  // Nobody is asked about this pair again.
  await page.goto('/members');
  await expect(page.getByRole('region', { name: 'Member directory' })).toBeVisible();
  await expect(page.locator('[data-name-matches] li', { hasText: other })).toHaveCount(0);
});
