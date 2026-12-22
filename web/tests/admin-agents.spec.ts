import { createHash, randomBytes } from 'node:crypto';
import { mkdirSync } from 'node:fs';
import { test, expect, request } from '@playwright/test';
import { openSettings } from './settings-helpers';
import { devSignIn, overflow, useTheme, ownerLoginAvailable } from './helpers';
import { shotsDir } from './shots';

async function connect(baseURL: string, name: string) {
  const browser = await request.newContext({ baseURL });
  try {
    await browser.post('/auth/dev', { form: { as: 'officer' }, maxRedirects: 0 });
    const redirect = 'http://127.0.0.1:9/callback';
    const registered = await browser.post('/oauth/register', { data: { client_name: name, redirect_uris: [redirect] } });
    expect(registered.status()).toBe(201);
    const { client_id } = await registered.json();
    const verifier = randomBytes(32).toString('base64url');
    const allowed = await browser.post('/oauth/authorize', { form: {
      client_id, redirect_uri: redirect, response_type: 'code', decision: 'allow',
      code_challenge: createHash('sha256').update(verifier).digest('base64url'), code_challenge_method: 'S256',
    }, maxRedirects: 0 });
    expect(allowed.status()).toBe(302);
    const code = new URL(allowed.headers().location!).searchParams.get('code')!;
    const exchanged = await browser.post('/oauth/token', { form: { grant_type: 'authorization_code', client_id, code, code_verifier: verifier, redirect_uri: redirect } });
    expect(exchanged.ok()).toBe(true);
  } finally {
    await browser.dispose();
  }
}

for (const theme of ['light', 'dark'] as const) {
  test(`admin agent connections: permissions, confirm and revoke (${theme})`, async ({ page, baseURL }) => {
    test.skip(!ownerLoginAvailable || test.info().project.name === 'tablet', 'local owner, desktop and phone');
    await useTheme(page, theme);
    const name = `Claude Code ${Date.now()}`;
    await connect(baseURL!, name);
    await devSignIn(page, { as: 'officer' }, '/settings#agents');
    await expect(page.getByRole('heading', { name: 'Your agents', exact: true })).toBeVisible();
    await expect(page.locator('[data-agents-list]')).toContainText(name);
    await expect(page.locator('[data-admin-agents], .st-list [data-panel="connections"]')).toHaveCount(0);

    await devSignIn(page, { as: 'owner' }, '/settings#connections');
    const all = page.locator('[data-admin-agents]');
    await expect(all.getByRole('heading', { name: 'Agents officers connected' })).toBeVisible();
    const row = all.getByRole('listitem').filter({ hasText: name });
    await expect(row).toContainText('Priya Shah');
    await expect(row).toContainText('dashboard');
    expect(await overflow(page)).toEqual([]);
    const shots = shotsDir('admin-agents');
    if (shots) {
      mkdirSync(shots, { recursive: true });
      await page.screenshot({ path: `${shots}/agents-${test.info().project.name}-${theme}.png`, fullPage: true });
    }

    page.once('dialog', async (d) => { expect(d.message()).toContain('Priya Shah'); await d.dismiss(); });
    await row.getByRole('button', { name: /Revoke/ }).click();
    await expect(row).toHaveCount(1);

    // A failed revoke keeps the row and exposes a retryable error.
    await page.route('**/api/admin/agents/*', (r) => r.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: { code: 'internal', message: 'Try revoking again' } }) }));
    page.once('dialog', (d) => d.accept());
    await row.getByRole('button', { name: /Revoke/ }).click();
    await expect(all.getByRole('alert')).toContainText('Try revoking again');
    await expect(row).toHaveCount(1);
    await page.unroute('**/api/admin/agents/*');

    page.once('dialog', (d) => d.accept());
    await row.getByRole('button', { name: /Revoke/ }).click();
    await expect(row).toHaveCount(0);
    await expect(all.getByRole('status')).toContainText('was revoked');
    await openSettings(page, 'audit-log');
    const audit = page.locator('.audit-row').filter({ hasText: `revoked agent ${name} for Priya Shah` });
    await expect(audit).toHaveCount(1);
    await expect(audit).toContainText('Sam Rivera');
  });
}
