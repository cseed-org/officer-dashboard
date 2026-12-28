// Run with the binaries and verified package prepared by release-rehearsal.yml.
import { randomBytes } from 'node:crypto';
import { mkdtempSync, readdirSync, rmSync } from 'node:fs';
import { resolve } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { afterUpgrade, compare, coverage, snapshot } from './tests/release-rehearsal/compare.mjs';
import { run, serve } from './tests/release-rehearsal/program.mjs';

const bin = resolve(process.argv[2]);
const migrations = root => readdirSync(resolve(root, 'server/internal/store/migrations')).filter(name => name.endsWith('.sql')).sort();
const published = migrations(resolve(bin, 'published'));
const candidate = migrations(resolve(import.meta.dirname, '..'));
const work = mkdtempSync(resolve(process.env.PANE_SCRATCH_DIR || bin, 'release-rehearsal-'));
const env = { DB_PATH: resolve(work, 'dashboard.db'), ADDR: '127.0.0.1:8090' };
const options = { cwd: work, env };
const owner = '--transaction=' + randomBytes(16).toString('hex');

function read(names) {
  const db = new DatabaseSync(env.DB_PATH, { readOnly: true });
  try {
    return snapshot(db, names);
  } finally {
    db.close();
  }
}

async function start(program, names) {
  await serve(resolve(bin, program), options);
  return read(names);
}

try {
  run(resolve(bin, 'seed'), [], options);
  const before = await start('old', published);
  console.log(coverage(before));
  const [settings] = before.luma_settings.rows;
  if (settings?.plan !== 'none' || !settings.updated_at) throw Error('luma_settings must explicitly disable Luma');
  const long = before.events.rows.filter(event => event.description?.length === 5000);
  const managed = event => before.luma_links.rows.some(link => link.event_id === event.id && link.luma_event_id);
  if (!long.some(managed) || !long.some(event => !managed(event) && !event.luma_id)) throw Error('events missing long linked or local sample');
  console.log(`Release healthy, ${published.length} migrations. Saving checkpoint.`);
  run(resolve(bin, 'dashboard-backup'), ['checkpoint', owner], options);
  const updated = await start('new', candidate);
  compare(afterUpgrade(before, updated), updated);
  console.log(`Candidate healthy, ${candidate.length} migrations. All sampled rows match.`);
  compare(updated, await start('new', candidate));
  console.log('Second start healthy and unchanged.');
  run(resolve(bin, 'dashboard-backup'), ['rollback', owner], options);
  compare(before, read(published));
  compare(before, await start('old', published));
  console.log('Restored release healthy and unchanged.');
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
} finally {
  rmSync(work, { recursive: true, force: true });
}
