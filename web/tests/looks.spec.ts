import { existsSync, writeFileSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';
import type { DesignRequestsListResponse } from '../src/lib/contracts';
import { mockAdvanced } from './advanced-fixtures';
import { devLoginSkipTour, devSession, devSignIn, discordId, isPhone, makeEvent, openDialog, settle } from './helpers';
import { Answers, capture, type Difference } from './looks';
import { OWNER_EMAIL, restoreInstall } from './org-setup-helpers';
import { directory, maya, person, profiles } from './person-fixture';
import { looksDirs } from './shots';

/**
 * Every page and its main states, as pictures and computed styles. From web/:
 *   SHOTS=looks-before npx playwright test tests/looks.spec.ts                          saves tmp/shots/looks-before/
 *   SHOTS=looks-after AGAINST=looks-before npx playwright test tests/looks.spec.ts      saves again, and lists what differs
 * `-g finance` takes one page. The first run needs the Go server, unkeyed, with disposable data. The second
 * gets the first one's answers, so any server of the built site will do and --workers may be raised.
 * Keep the address: Connected agents shows it.
 */
const { dir: DIR, base: BASE } = looksDirs();
/** A Wednesday. The sample records are in the weeks after it. */
const NOW = new Date('2027-01-06T10:00:00-08:00');

type State = [name: string, url: string | null, act?: (page: Page) => Promise<unknown>];
interface Pages {
  /** Sign in and change what the server holds. Not run when its answers are replayed. */
  before?: (page: Page) => Promise<unknown>;
  /** Made-up answers, in both runs. */
  mock?: (page: Page) => Promise<unknown>;
  states: State[];
  after?: (page: Page) => Promise<unknown>;
}

const button = (name: string | RegExp, scope = 'body') => (page: Page) => page.locator(scope).getByRole('button', { name }).filter({ visible: true }).first().click();
const dialogTab = (name: string) => (page: Page) => openDialog(page).getByRole('tab', { name, exact: true }).click();
const editorReady = (page: Page) => expect(openDialog(page).locator('.rt-doc').first()).toHaveAttribute('contenteditable', 'true');

/** Seed data has no contacts, programs or meetings, and nothing after November 2026. */
async function sampleRecords(page: Page) {
  const has = async (url: string, name: string) => JSON.stringify(await (await page.request.get(url)).json()).includes(name);
  const post = async (url: string, data: object) => {
    const r = await page.request.post(url, { data });
    expect(r.ok(), `POST ${url} → ${r.status()} ${await r.text()}`).toBe(true);
  };
  if (!(await has('/api/events?when=all', 'Founder stories')))
    await makeEvent(page, { name: 'Founder stories', startsAt: '2027-01-14T18:00:00-08:00', endsAt: '2027-01-14T20:00:00-08:00', location: 'The Nest · Room 250', description: '## What to expect\n\nThree founders on their first year.\n\n- Doors at 5:45\n- Talk at 6' });
  if (!(await has('/api/orgcal/events?from=2027-01-01&to=2027-01-31', 'Planning meeting')))
    await post('/api/orgcal/events', { calendarKey: 'internal', title: 'Planning meeting', startsAt: '2027-01-13T10:00:00-08:00', endsAt: '2027-01-13T11:00:00-08:00' });
  if (!(await has('/api/programs', 'Robotics drop-in')))
    await post('/api/programs', { trackId: 'buildspace', name: 'Robotics drop-in', weekday: 3, startTime: '18:00', durationMin: 90, location: 'The Nest', startsOn: '2027-01-06', endsOn: '2027-03-10', description: 'Open shop time for robot teams.' });
  if (!(await has('/api/contacts', 'Jordan Lee')))
    await post('/api/contacts', { name: 'Jordan Lee', org: 'Northwind Ventures', role: 'Partner', type: 'speaker', notes: 'Prefers mornings.' });
}

const coordinator = async (page: Page) => {
  await devLoginSkipTour(page, 'coordinator');
  await sampleRecords(page);
};
const settingsPanels = (ids: string[]): State[] => ids.map((id) => [id, `/settings#${id}`, (page) => expect(page.locator(`[data-settings-panel="${id}"]`)).toBeVisible()]);
/** Steps of onboarding and organization setup: fill what the step needs, then go on. */
const nextStep = async (page: Page) => {
  const was = await page.locator('#step-title').textContent();
  await page.locator('[data-onb-next]').click();
  await expect(page.locator('#step-title')).not.toHaveText(was!);
};

const PAGES: Record<string, Pages> = {
  home: {
    before: coordinator,
    states: [
      ['home', '/'],
      ['edit', null, button('Edit home')],
      ['gallery', null, button(/Add widget/)],
      ['search', '/', async (page) => { await page.keyboard.press('ControlOrMeta+k'); await expect(page.getByRole('dialog', { name: 'Search' })).toBeVisible(); }],
      ['menu', '/', async (page) => { if (isPhone(page)) await page.locator('[data-nav-toggle]').click(); }],
      ['tour', '/?tutorial=1', (page) => expect(page.locator('[data-tour-dialog]')).toBeVisible()],
    ],
  },
  calendar: {
    before: coordinator,
    states: [
      ['month', '/calendar?view=month&m=2027-01'],
      ['agenda', '/calendar?view=agenda&w=2027-01-11'],
      ['week', '/calendar?view=week&w=2027-01-11'],
      ['item', null, (page) => page.locator('main').getByText('Planning meeting').filter({ visible: true }).first().click()],
      ['form', '/calendar?view=week&w=2027-01-11&new=2027-01-15T10:00-11:00'],
    ],
  },
  events: {
    before: coordinator,
    states: [
      ['list', '/events'],
      ['month', '/events?view=month&m=2026-11'],
      ['week', '/events?view=week&w=2026-11-09'],
      ['record', '/events?id=event-hack-night'],
      ['record-page', '/events/event-hack-night'],
      ['form', '/events?edit=event-hack-night', editorReady],
      ['import', '/events?import=1'],
      ['luma-kit', '/events?kit=event-hack-night'],
    ],
  },
  finance: {
    before: coordinator,
    states: [
      ['requests', '/finance'],
      ['budgets', '/finance?tab=budgets'],
      ['budget-form', '/finance?tab=budgets&edit=budget'],
      ['reports', '/finance?tab=reports'],
      ['report-form-990', '/finance?tab=reports&report=form-990'],
      ['periods', '/finance?tab=periods'],
      ['request', '/finance?id=req-0005'],
      ['request-page', '/requests/req-0005'],
      ['form', '/finance?new=1'],
    ],
  },
  design: {
    before: coordinator,
    states: [
      ['board', '/design'],
      ['list', '/design?view=list'],
      ['mine', '/design?view=mine'],
      ['record', '/design?id=design-hack-poster'],
      ['record-page', '/design/design-hack-poster'],
      ['form', '/design?new=1'],
    ],
  },
  'design-empty': {
    before: coordinator,
    mock: (page) => page.route(/\/api\/design-requests(\?|$)/, (route) => route.fulfill({ json: {
      deliveredNextCursor: null, deliveredTotal: 0, items: [], designers: [{ id: 'user-riley', name: 'Riley Park', avatarUrl: null }],
      viewer: { isDesigner: false, canAssign: true }, upcomingEvents: [],
    } satisfies DesignRequestsListResponse })),
    states: [['board', '/design', (page) => expect(page.locator('.state--brand')).toBeVisible()]],
  },
  officers: {
    before: coordinator,
    states: [
      ['list', '/officers'],
      ['officer', '/officers?person=user-priya'],
      ['officer-manage', null, dialogTab('Manage')],
      ['officer-page', '/officers/user-priya'],
      ['invites', '/officers?tab=invites'],
      ['invite', '/officers?invite=new'],
      ['my-profile', '/officers?profile=me'],
    ],
  },
  members: {
    before: coordinator,
    mock: async (page) => {
      await directory(page, ['Maya', 'Noor', 'Theo', 'Lena', 'Sam'].map((name) => person(`m-${name.toLowerCase()}`, name)), { lastSync: NOW.getTime() });
      await profiles(page, { 'm-maya': maya() });
    },
    states: [
      ['list', '/members'],
      ['person', '/members?person=m-maya'],
      ['profile', '/members/m-maya'],
    ],
  },
  contacts: {
    before: coordinator,
    states: [
      ['list', '/contacts'],
      ['person', null, button('Jordan Lee', 'main')],
      ['person-edit', null, async (page) => { await dialogTab('Edit')(page); await editorReady(page); }],
      ['person-page', '/contacts', async (page) => {
        await button('Jordan Lee', 'main')(page);
        await openDialog(page).locator('[data-drawer-expand]').click();
        await page.waitForURL(/\/contacts\/[^/?]+$/);
        await settle(page);
      }],
      ['form', '/contacts?new=1'],
    ],
  },
  buildspace: {
    before: coordinator,
    states: [
      ['people', '/buildspace-launchpad'],
      ['people-cards', '/buildspace-launchpad?view=cards'],
      ['person', '/buildspace-launchpad?person=bs-person-01'],
      ['person-page', '/buildspace/bs-person-01'],
      ['person-form', '/buildspace-launchpad?new=person'],
      ['projects', '/buildspace-launchpad?tab=projects'],
      ['projects-cards', '/buildspace-launchpad?tab=projects&view=cards'],
      ['projects-board', '/buildspace-launchpad?tab=projects&view=board'],
      ['project', '/buildspace-launchpad?tab=projects&project=bs-moss'],
      ['project-page', '/buildspace/projects/bs-moss'],
      ['project-form', '/buildspace-launchpad?new=project'],
      ['mentors', '/buildspace-launchpad?tab=mentors'],
      ['invites', '/buildspace-launchpad?tab=invites'],
      ['programs', '/buildspace-launchpad?tab=programs'],
      ['program', null, button('Robotics drop-in', 'main')],
      ['program-form', '/buildspace-launchpad?tab=programs&pnew=1'],
    ],
  },
  analytics: {
    before: coordinator,
    states: [
      ['attendance', '/analytics?months=12'],
      ['growth', '/analytics?tab=growth&months=12'],
      ['events', '/analytics?tab=events&months=12'],
    ],
  },
  settings: {
    before: (page) => devLoginSkipTour(page, 'owner'),
    states: [['list', '/settings'], ...settingsPanels(['profile', 'time-zone', 'agents', 'tour', 'appearance', 'calendar', 'organization', 'teams', 'club-links', 'welcome-pictures', 'discord', 'luma', 'officer-calendars', 'accounts', 'service-tokens', 'audit-log'])],
  },
  'settings-server': {
    mock: (page) => mockAdvanced(page, 'owner'),
    states: settingsPanels(['sign-in-list', 'connections', 'google-accounts', 'backups', 'install-steps']),
  },
  'signed-out': {
    states: [
      ['login', '/login'],
      ['login-error', '/login?error=state'],
      ['not-found', '/404.html'],
      ['launchpad-login', '/launchpad/login'],
      ['launchpad-join', '/launchpad/join?token=unknown'],
    ],
  },
  'portal-builder': {
    before: (page) => devSession(page, 'builder'),
    states: [['builder', '/launchpad/']],
  },
  'portal-mentor': {
    before: (page) => devSession(page, 'mentor'),
    states: [
      ['mentor', '/launchpad/'],
      ['mentor-project', null, button('Open project')],
    ],
  },
  onboarding: {
    before: async (page) => {
      await devLoginSkipTour(page, 'coordinator');
      const id = discordId();
      const r = await page.request.post('/api/invites', { data: { name: 'Quinn Intake', discordId: id, subteamIds: ['team-events'], method: 'link', schoolEmail: `invitee.${id}@school.example` } });
      expect(r.ok(), `POST /api/invites → ${r.status()}`).toBe(true);
      await page.goto('about:blank');
      await page.context().clearCookies();
      await devSignIn(page, { discord: id });
    },
    states: [
      ['hello', '/onboarding', (page) => expect(page.locator('.wi')).toBeVisible()],
      ['1-details', null, async (page) => {
        await page.keyboard.press('Escape');
        await expect(page.locator('.wi')).toHaveCount(0);
        await page.fill('#pf-phone', '+1 206 555 0142');
        await page.selectOption('#pf-month', '04');
        await page.selectOption('#pf-day', '21');
      }],
      ['2-about', null, nextStep],
      ['3-role', null, nextStep],
      ['4-calendar', null, nextStep],
      ['5-review', null, nextStep],
    ],
  },
  'organization-setup': {
    before: (page) => devSignIn(page, { as: 'owner', orgsetup: 'reset' }),
    states: [
      ['1-organization', '/org-setup', async (page) => {
        await page.fill('#org-orgName', 'CSEED');
        await page.fill('#org-location', 'Seattle, WA');
        await page.fill('#org-signInEmail', OWNER_EMAIL);
      }],
      ['2-teams', null, nextStep],
      ['3-connections', null, nextStep],
      ['4-review', null, nextStep],
      ['5-invite', null, nextStep],
    ],
    after: (page) => restoreInstall(page.request, { orgName: 'CSEED', location: 'Seattle, WA', clubTimezone: 'America/Los_Angeles' }),
  },
};

test.describe.configure({ mode: 'parallel' });
test.use({ contextOptions: { reducedMotion: 'reduce' }, colorScheme: 'light', trace: 'off' });

/** One line for each change, with how many states and elements it is in. The whole list is in a file. */
function summary(found: (Difference & { state: string })[], file: string) {
  // An origin is a point in the box, so it moves with every change of size.
  const resized = new Set(found.filter((d) => /^(width|height)$/.test(d.property)).map((d) => `${d.state} ${d.element}`));
  const told = found.filter((d) => !(/^(transform|perspective)-origin$/.test(d.property) && resized.has(`${d.state} ${d.element}`)));
  const changes = Map.groupBy(told, (d) => `${d.property}: ${d.before} → ${d.after}`);
  const lines = [...changes].map(([change, all]) => `${all[0]!.state}  ${all[0]!.element}\n    ${change.slice(0, 300)}${all.length > 1 ? `   (and ${all.length - 1} more like it)` : ''}`);
  return [`${found.length} differences, ${changes.size} kinds. All of them: web/${file}`, ...lines.slice(0, 12), ...(lines.length > 12 ? [`… ${lines.length - 12} more kinds`] : [])].join('\n');
}

for (const [name, { before, mock, states, after }] of Object.entries(PAGES)) {
  test(name, async ({ page, context, baseURL }, info) => {
    test.skip(!DIR, 'set SHOTS=looks-<name>');
    const dir = `${DIR}/${info.project.name}/${name}`;
    const base = BASE && `${BASE}/${info.project.name}/${name}`;
    const saved = base && `${base}/answers.json.gz`;
    if (saved && !existsSync(saved)) throw new Error(`Nothing in web/${base}: run with SHOTS=${process.env.AGAINST} first, without AGAINST.`);

    if (!base) await before?.(page);
    try {
      if (!base && before) await page.goto('about:blank');
      await page.clock.setFixedTime(NOW);
      await page.addInitScript(() => {
        let seed = 1;
        Math.random = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
        let id = 0;
        crypto.randomUUID = () => `00000000-0000-4000-8000-${String(++id).padStart(12, '0')}`;
      });
      const answers = new Answers(page, saved);
      await answers.start(context, new URL(baseURL!).origin);
      await mock?.(page);

      const found: (Difference & { state: string })[] = [];
      for (const [state, url, act] of states) {
        await test.step(state, async () => {
          answers.state = state;
          if (url) {
            // A new address with only another query or #fragment has to load too.
            await page.goto('about:blank');
            await page.goto(url);
            await settle(page);
            await answers.quiet();
          }
          await act?.(page);
          await page.mouse.move(0, 0);
          await answers.quiet();
          await expect(page.locator(':is(main, dialog[open]) [aria-busy="true"]:visible, [data-scrolling]')).toHaveCount(0);
          for (const d of await capture(page, `${dir}/${state}`, base && `${base}/${state}`)) found.push({ state, ...d });
        });
      }
      if (!base) return answers.write(`${dir}/answers.json.gz`);
      const file = `${dir}/differences.txt`;
      writeFileSync(file, found.map((d) => `${name}/${d.state}\t${d.element}\t${d.property}\t${d.before}\t${d.after}\n`).join(''));
      expect([...answers.missing], `This build asks the server for something ${process.env.AGAINST} has no answer to. Save that one again.`).toEqual([]);
      if (found.length) throw new Error(summary(found, file));
    } finally {
      if (!base) await after?.(page);
    }
  });
}
