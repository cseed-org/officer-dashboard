import { mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { expect, test, type Page } from '@playwright/test';
import { devLogin, devSignIn, overflow, settle, useTheme } from './helpers';

async function shot(page:Page,name:string,width:number,theme:string) {
  expect(await overflow(page)).toEqual([]);
  if (!process.env.EVIDENCE) return;
  const dir=resolve(process.env.PANE_SCRATCH_DIR ?? '../.pane/scratch','calendar-mode-shots');
  mkdirSync(dir,{recursive:true});
  await page.screenshot({path:resolve(dir,`${name}-${width}-${theme}.png`)});
}

async function modeAvailable(page:Page) {
  return (await (await page.request.get('/api/me/calendar')).json()).calendarModeAvailable===true;
}
const savedMode=async(page:Page)=>(await (await page.request.get('/api/me/calendar')).json()).mode;

/** Picks a delivery mode in the panel, waits for the save and checks it after a reload. */
async function pickMode(page:Page,name:RegExp,mode:'invites'|'calendar') {
  const panel=page.locator('[data-calendar-invites]');
  await panel.getByRole('radio',{name}).check();
  await expect(panel).toContainText('Calendar choice saved');
  expect(await savedMode(page)).toBe(mode);
  await page.reload();await settle(page);
  await expect(page.locator('[data-calendar-invites]').getByRole('radio',{name})).toBeChecked();
}

/** Answers on the open meeting card. The answer shows as pressed only once it is saved. */
async function answer(page:Page,label:string) {
  const buttons=page.locator('[data-rsvp-buttons]');
  await buttons.getByRole('button',{name:label,exact:true}).click();
  await expect(buttons.getByRole('button',{name:label,exact:true})).toHaveAttribute('aria-pressed','true');
  for(const other of ['Going','Maybe','Not going'].filter((l)=>l!==label))
    await expect(buttons.getByRole('button',{name:other,exact:true})).toHaveAttribute('aria-pressed','false');
}

test('calendar settings use the club name', async ({page}) => {
  await devLogin(page,'officer');
  test.skip(!await modeAvailable(page), 'Personal calendars disabled');
  await page.route('**/api/club/settings', async route => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...await response.json(), orgName: 'Chess Club' } });
  });
  await page.goto('/settings#calendar');
  await expect(page.locator('[data-calendar-invites]')).toContainText('Your own Chess Club calendar');
});

for(const theme of ['light','dark'] as const) {
  test(`calendar mode hidden while off (${theme})`,async({page},info)=>{
    await useTheme(page,theme);await devLogin(page,'officer');
    test.skip(await modeAvailable(page),'This server sets ORG_CALENDAR_PERSONAL_MODE=1.');
    await page.goto('/settings#calendar');await settle(page);
    const panel=page.locator('[data-calendar-invites]');
    await expect(panel).toBeVisible();
    await expect(panel.getByRole('radio')).toHaveCount(0);
    await expect(page.locator('[data-panel="officer-calendars"], [data-officer-calendars]')).toHaveCount(0);
    expect((await page.request.put('/api/me/calendar',{data:{mode:'calendar'}})).status()).toBe(409);
    expect((await page.request.put('/api/me/calendar',{data:{mode:'invites'}})).status()).toBe(200);
    await panel.scrollIntoViewIfNeeded();
    await shot(page,'settings-off',info.project.use.viewport!.width,theme);
  });

  test(`calendar delivery settings and RSVP (${theme})`,async({page},info)=>{
    await useTheme(page,theme);await devLogin(page,'officer');
    // The mode switch needs ORG_CALENDAR_PERSONAL_MODE=1; RSVP works either way.
    const both=await modeAvailable(page);
    if(both) {
      await page.goto('/settings#calendar');await settle(page);
      const panel=page.locator('[data-calendar-invites]');
      await expect(panel).toBeVisible();
      await expect(panel.getByRole('radio')).toHaveCount(2);
      await pickMode(page,/^Your own CSEED calendar /,'calendar');
      await expect(panel).toContainText('Creating');
      await panel.scrollIntoViewIfNeeded();
      await shot(page,'settings',info.project.use.viewport!.width,theme);
      // Return to email delivery: this local server has no Google connection.
      await pickMode(page,/^Email invites /,'invites');
    }
    const r=await page.request.post('/api/orgcal/events',{data:{calendarKey:'internal',title:'CSEED planning',startsAt:'2027-03-10T18:00:00Z',endsAt:'2027-03-10T19:00:00Z',invitees:[{kind:'user',ref:'user-priya'}]}});
    expect(r.ok()).toBe(true);const {event}=await r.json();
    try {
      // CSEED calendar first, so the test ends on Invites.
      for(const mode of both?['calendar','invites'] as const:['invites'] as const) {
        expect((await page.request.put('/api/me/calendar',{data:{mode}})).ok()).toBe(true);
        await page.goto(`/calendar?m=2027-03&id=${event.id}`);await settle(page);
        const buttons=page.locator('[data-rsvp-buttons]');await expect(buttons).toBeVisible();
        await answer(page,'Maybe');
        await page.reload();await settle(page);
        await expect(page.locator('[data-rsvp-buttons]').getByRole('button',{name:'Maybe',exact:true})).toHaveAttribute('aria-pressed','true');
        await answer(page,'Not going');
        await answer(page,'Going');
        if(mode==='calendar') await shot(page,'rsvp',info.project.use.viewport!.width,theme);
        await page.reload();await settle(page);
        await expect(page.locator('[data-rsvp-buttons]').getByRole('button',{name:'Going',exact:true})).toHaveAttribute('aria-pressed','true');
      }
    } finally {
      await page.request.delete(`/api/orgcal/events/${event.id}`);
      await page.request.put('/api/me/calendar',{data:{mode:'invites'}});
    }
  });

  test(`RSVP shows the answer once it is saved (${theme})`,async({page})=>{
    await useTheme(page,theme);await devLogin(page,'officer');
    const r=await page.request.post('/api/orgcal/events',{data:{calendarKey:'internal',title:'CSEED review',startsAt:'2027-03-11T18:00:00Z',endsAt:'2027-03-11T19:00:00Z',invitees:[{kind:'user',ref:'user-priya'}]}});
    expect(r.ok()).toBe(true);const {event}=await r.json();
    try {
      await page.goto(`/calendar?m=2027-03&id=${event.id}`);await settle(page);
      let release=()=>{};const held=new Promise<void>((done)=>(release=done));
      await page.route(`**/api/orgcal/events/${event.id}/rsvp`,async(route)=>{await held;await route.continue();});
      const going=page.locator('[data-rsvp-buttons]').getByRole('button',{name:'Going',exact:true});
      await going.click();
      // While the save is on its way, Going is busy and not yet pressed, and the label says so.
      const status=page.locator('[data-rsvp-buttons] [role="status"]');
      await expect(going).toHaveAttribute('aria-busy','true');
      await expect(going).toHaveAttribute('aria-pressed','false');
      await expect(status).toHaveText('Saving…');
      release();
      await expect(going).toHaveAttribute('aria-pressed','true');
      await expect(going).not.toHaveAttribute('aria-busy','true');
      await expect(status).toHaveText('Going?');
      await page.unroute(`**/api/orgcal/events/${event.id}/rsvp`);
      await page.reload();await settle(page);
      await expect(page.locator('[data-rsvp-buttons]').getByRole('button',{name:'Going',exact:true})).toHaveAttribute('aria-pressed','true');
    } finally {await page.request.delete(`/api/orgcal/events/${event.id}`);}
  });

  test(`an answer survives a reload right after the click (${theme})`,async({page})=>{
    await useTheme(page,theme);await devLogin(page,'officer');
    const r=await page.request.post('/api/orgcal/events',{data:{calendarKey:'internal',title:'CSEED retro',startsAt:'2027-03-12T18:00:00Z',endsAt:'2027-03-12T19:00:00Z',invitees:[{kind:'user',ref:'user-priya'}]}});
    expect(r.ok()).toBe(true);const {event}=await r.json();
    const myStatus=async()=>{
      const {events}=await (await page.request.get('/api/orgcal/events?from=2027-03-01&to=2027-04-01')).json();
      return events.find((e:{id:string})=>e.id===event.id)?.myStatus;
    };
    try {
      await page.goto(`/calendar?m=2027-03&id=${event.id}`);await settle(page);
      // Slow the save (not held) so the reload starts while it is on its way; keepalive lets it finish.
      await page.route(`**/api/orgcal/events/${event.id}/rsvp`,async(route)=>{await new Promise((done)=>setTimeout(done,800));await route.continue().catch(()=>{});});
      await page.locator('[data-rsvp-buttons]').getByRole('button',{name:'Going',exact:true}).click();
      await page.reload();
      await expect.poll(myStatus,{timeout:10_000}).toBe('accepted');
    } finally {await page.unroute(`**/api/orgcal/events/${event.id}/rsvp`);await page.request.delete(`/api/orgcal/events/${event.id}`);}
  });

  test(`calendar delivery onboarding (${theme})`,async({page},info)=>{
    await useTheme(page,theme);await devLogin(page,'officer');
    test.skip(!await modeAvailable(page),'Needs ORG_CALENDAR_PERSONAL_MODE=1.');
    await devSignIn(page,{user:'user-priya',onboarding:'reset'});
    await page.request.put('/api/me/onboarding',{data:{step:4}});
    await page.goto('/onboarding');
    await page.keyboard.press('Escape');
    await expect(page.locator('.onb[data-step="4"]')).toBeVisible();
    const panel=page.locator('[data-calendar-invites]');await expect(panel).toBeVisible();
    await expect(panel.getByRole('radio')).toHaveCount(2);
    await panel.getByRole('radio',{name:/^Your own CSEED calendar /}).check();await expect(panel).toContainText('Creating');
    await expect(panel).toContainText('Calendar choice saved');expect(await savedMode(page)).toBe('calendar');
    await page.locator('#step-title').scrollIntoViewIfNeeded();
    await expect(page.locator('#step-title')).toBeInViewport();
    await shot(page,'onboarding',info.project.use.viewport!.width,theme);
    await panel.getByRole('radio',{name:/^Email invites /}).check();
    await expect.poll(()=>savedMode(page)).toBe('invites');
    await expect(panel.getByRole('radio',{name:/^Email invites /})).toBeChecked();
    await page.request.post('/api/me/onboarding/complete');
  });

  test(`officer calendars administration (${theme})`,async({page},info)=>{
    await useTheme(page,theme);await devLogin(page,'officer');
    test.skip(!await modeAvailable(page),'Needs ORG_CALENDAR_PERSONAL_MODE=1.');
    // Priya picks her CSEED calendar; an admin with Manage connections sees it.
    expect((await page.request.put('/api/me/calendar',{data:{mode:'calendar'}})).ok()).toBe(true);
    try {
      await devLogin(page,'coordinator');
      if((await page.request.get('/api/settings/officer-calendars')).status()===403) {
        // The seeded coordinator lacks Manage connections; the owner has it (unkeyed loopback servers only).
        const form:Record<string,string>={as:'owner',next:'/'};
        if(process.env.E2E_DEV_AUTH_KEY) form.key=process.env.E2E_DEV_AUTH_KEY;
        await page.goto('about:blank'); // as devSignIn does: a late 401 would send the open page to /login
        const owner=await page.request.post('/auth/dev',{form,maxRedirects:0});
        test.skip(owner.status()!==303,'Needs Manage connections: the coordinator lacks it and owner sign-in needs an unkeyed loopback server.');
      }
      expect((await page.request.get('/api/settings/officer-calendars')).ok()).toBe(true);
      // Provisioning is deliberately disconnected; the table shows Creating until connected.
      await page.goto('/settings#officer-calendars');await settle(page);
      const list=page.locator('[data-officer-calendars]');await expect(list).toBeVisible();
      const row=list.getByRole('listitem').filter({hasText:'Priya Shah'});
      await expect(row).toContainText('CSEED calendar');
      await row.scrollIntoViewIfNeeded();await shot(page,'admin',info.project.use.viewport!.width,theme);
      await row.getByRole('button',{name:'Repair calendar for Priya Shah'}).click();
      await expect(row.getByRole('button',{name:'Repair calendar for Priya Shah'})).toBeEnabled();
    } finally {
      await devSignIn(page,{user:'user-priya'});
      await page.request.put('/api/me/calendar',{data:{mode:'invites'}});
    }
  });
}
