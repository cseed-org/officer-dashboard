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

for(const theme of ['light','dark'] as const) {
  test(`calendar mode hidden while off (${theme})`,async({page},info)=>{
    await useTheme(page,theme);await devLogin(page,'officer');
    test.skip(await modeAvailable(page),'This server sets ORG_CALENDAR_PERSONAL_MODE=1.');
    await page.goto('/settings#calendar');await settle(page);
    const panel=page.locator('[data-calendar-invites]');
    await expect(panel).toBeVisible();
    await expect(panel.getByRole('radio')).toHaveCount(0);
    await expect(page.locator('#officer-calendars')).toHaveCount(0);
    expect((await page.request.put('/api/me/calendar',{data:{mode:'calendar'}})).status()).toBe(409);
    await panel.scrollIntoViewIfNeeded();
    await shot(page,'settings-off',info.project.use.viewport!.width,theme);
  });

  test(`calendar delivery settings and RSVP (${theme})`,async({page},info)=>{
    await useTheme(page,theme);await devLogin(page,'officer');
    // The mode switch needs ORG_CALENDAR_PERSONAL_MODE=1; RSVP works either way.
    if(await modeAvailable(page)) {
      await page.goto('/settings#calendar');await settle(page);
      const panel=page.locator('[data-calendar-invites]');
      await expect(panel).toBeVisible();
      await panel.getByRole('radio',{name:/^CSEED calendar/}).check();
      await expect(panel).toContainText('Creating');
      await expect.poll(async()=>(await (await page.request.get('/api/me/calendar')).json()).mode).toBe('calendar');
      await panel.scrollIntoViewIfNeeded();
      await shot(page,'settings',info.project.use.viewport!.width,theme);
      // Return to email delivery: this local server has no Google connection.
      await panel.getByRole('radio',{name:/^Invites /}).check();
      await expect(panel.getByRole('radio',{name:/^Invites /})).toBeChecked();
    }
    const r=await page.request.post('/api/orgcal/events',{data:{calendarKey:'internal',title:'CSEED planning',startsAt:'2027-03-10T18:00:00Z',endsAt:'2027-03-10T19:00:00Z',invitees:[{kind:'user',ref:'user-priya'}]}});
    expect(r.ok()).toBe(true);const {event}=await r.json();
    try {
      await page.goto(`/calendar?m=2027-03&id=${event.id}`);await settle(page);
      const buttons=page.locator('[data-rsvp-buttons]');await expect(buttons).toBeVisible();
      await buttons.getByRole('button',{name:'Going',exact:true}).click();
      await expect(buttons.getByRole('button',{name:'Going',exact:true})).toHaveAttribute('aria-pressed','true');
      await shot(page,'rsvp',info.project.use.viewport!.width,theme);
      await page.reload();await settle(page);
      await expect(page.locator('[data-rsvp-buttons]').getByRole('button',{name:'Going',exact:true})).toHaveAttribute('aria-pressed','true');
    } finally {await page.request.delete(`/api/orgcal/events/${event.id}`);}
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
    await panel.getByRole('radio',{name:/^CSEED calendar/}).check();await expect(panel).toContainText('Creating');
    await page.locator('#step-title').scrollIntoViewIfNeeded();
    await expect(page.locator('#step-title')).toBeInViewport();
    await shot(page,'onboarding',info.project.use.viewport!.width,theme);
    await panel.getByRole('radio',{name:/^Invites /}).check();
    await page.request.post('/api/me/onboarding/complete');
  });

  test(`officer calendars administration (${theme})`,async({page},info)=>{
    await useTheme(page,theme);await devLogin(page,'coordinator');
    const access=await page.request.get('/api/settings/officer-calendars');
    test.skip(access.status()===403,'Needs Manage connections on the local test coordinator.');
    test.skip(!await modeAvailable(page),'Needs ORG_CALENDAR_PERSONAL_MODE=1.');
    expect(access.ok()).toBe(true);
    // Provisioning is deliberately disconnected; the table shows Creating until connected.
    await page.request.put('/api/me/calendar',{data:{mode:'calendar'}});
    try {
      await page.goto('/settings#officer-calendars');await settle(page);
      const list=page.locator('[data-officer-calendars]');await expect(list).toBeVisible();
      await expect(list).toContainText('CSEED calendar');
      await list.scrollIntoViewIfNeeded();await shot(page,'admin',info.project.use.viewport!.width,theme);
      await list.getByRole('button',{name:'Repair calendar for Jordan Lee'}).click();
      await expect(list.getByRole('button',{name:'Repair calendar for Jordan Lee'})).toBeEnabled();
    } finally {await page.request.put('/api/me/calendar',{data:{mode:'invites'}});}
  });
}
