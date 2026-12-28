// Run with the binaries and verified package prepared by release-rehearsal.yml.
import { spawn, spawnSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { mkdtempSync, readdirSync, rmSync } from 'node:fs';
import { resolve } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { setTimeout as delay } from 'node:timers/promises';
import { afterUpgrade, compare, snapshot } from './tests/release-rehearsal/compare.mjs';

const bin = resolve(process.argv[2]);
const migrations = root => readdirSync(resolve(root, 'server/internal/store/migrations')).filter(name => name.endsWith('.sql')).sort();
const published = migrations(resolve(bin, 'published'));
const candidate = migrations(resolve(import.meta.dirname, '..'));
const work = mkdtempSync(resolve(process.env.PANE_SCRATCH_DIR || bin, 'release-rehearsal-'));
const env = { DB_PATH: resolve(work, 'dashboard.db'), ADDR: '127.0.0.1:8090' };
const options = { cwd: work, env, stdio: 'ignore' };
const owner = '--transaction=' + randomBytes(16).toString('hex');

function run(program, ...args) {
  const result = spawnSync(resolve(bin, program), args, { ...options, timeout: 30000 });
  if (result.status !== 0) throw Error(`${program} ${args[0] ?? ''} failed`);
}

function read(names) {
  const db = new DatabaseSync(env.DB_PATH, { readOnly: true });
  try {
    return snapshot(db, names);
  } finally {
    db.close();
  }
}

async function start(program, names) {
  const exe = resolve(bin, program);
  const child = spawn(exe, ['serve'], options);
  const stopped = once(child, 'exit');
  try {
    for (let i = 0; ; i++) {
      await delay(100);
      if (child.exitCode !== null || child.signalCode || i >= 100) throw Error(`${program} failed to become healthy`);
      if (spawnSync(exe, ['healthcheck'], options).status === 0) break;
    }
  } finally {
    child.kill('SIGTERM');
    const [code] = await stopped;
    if (code !== 0) throw Error(`${program} did not exit cleanly`);
  }
  return read(names);
}

try {
  run('seed');
  const before = await start('old', published);
  const [settings] = before.luma_settings.rows;
  if (settings?.plan !== 'none' || !settings.updated_at) throw Error('luma_settings must explicitly disable Luma');
  for (const name of ['users', 'invites', 'purchase_requests', 'service_tokens', 'audit_log', 'club_settings', 'event_guests', 'org_cal_invitees']) {
    if (!before[name].rows.length) throw Error(`${name} missing sample rows`);
  }
  const long = before.events.rows.filter(event => event.description?.length === 5000);
  const managed = event => before.luma_links.rows.some(link => link.event_id === event.id && link.luma_event_id);
  if (!long.some(managed) || !long.some(event => !managed(event) && !event.luma_id)) throw Error('events missing long linked or local sample');
  console.log(`Release healthy, ${published.length} migrations. Saving checkpoint.`);
  run('dashboard-backup', 'checkpoint', owner);
  const updated = await start('new', candidate);
  compare(afterUpgrade(before, updated), updated);
  console.log(`Candidate healthy, ${candidate.length} migrations. Verified ${Object.keys(before).length} tables.`);
  compare(updated, await start('new', candidate));
  console.log('Second start healthy and unchanged.');
  run('dashboard-backup', 'rollback', owner);
  compare(before, read(published));
  compare(before, await start('old', published));
  console.log('Restored release healthy and unchanged.');
} finally {
  rmSync(work, { recursive: true, force: true });
}
