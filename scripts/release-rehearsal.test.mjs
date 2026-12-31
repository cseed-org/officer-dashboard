import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { DatabaseSync } from 'node:sqlite';
import test from 'node:test';
import { afterUpgrade, compare, coverage, snapshot } from './tests/release-rehearsal/compare.mjs';
import { run, serve } from './tests/release-rehearsal/program.mjs';

function fixture(t) {
  const db = new DatabaseSync(':memory:');
  t.after(() => db.close());
  db.exec(`
    CREATE TABLE schema_migrations(name TEXT, applied_at INTEGER);
    INSERT INTO schema_migrations VALUES('old.sql', 1);
    CREATE TABLE tokens(owner TEXT, id INTEGER, value BLOB, PRIMARY KEY(owner,id)) WITHOUT ROWID;
    INSERT INTO tokens VALUES('private', 9007199254740993, X'FF'), ('private', 2, NULL);
  `);
  return db;
}

for (const [name, sql, error] of [
  ['dropped row', 'DELETE FROM tokens WHERE id > 2', /tokens row 2 .*owner,id.* missing/],
  ['changed value', "UPDATE tokens SET value='sensitive' WHERE id=2", /tokens row 1 .* changed column value/],
  ['missing migration with unchanged count', "UPDATE schema_migrations SET name='wrong.sql'", /missing row for old.sql/],
  ['wrong count', "INSERT INTO schema_migrations VALUES('extra.sql',2)", /expected 1 unique rows, got 2/],
  ['duplicate migration', "INSERT INTO schema_migrations VALUES('old.sql',2)", /2 rows \(1 unique\)/],
  ['rewritten migration time', 'UPDATE schema_migrations SET applied_at=2', /schema_migrations row 1 .* changed column applied_at/],
  ['new column', 'ALTER TABLE tokens ADD COLUMN extra TEXT', /tokens columns changed: added extra.*afterUpgrade.*compare.mjs/],
  ['removed column', 'ALTER TABLE tokens DROP COLUMN value', /tokens columns changed: removed value.*afterUpgrade.*compare.mjs/],
  ['lost precision', 'UPDATE tokens SET id=id-1 WHERE id>2', /tokens row 2 .* missing/],
]) {
  test(`rejects ${name} without disclosing values`, t => {
    const db = fixture(t);
    const before = snapshot(db, ['old.sql']);
    db.exec(sql);
    assert.throws(() => {
      const actual = snapshot(db, ['old.sql']);
      compare(afterUpgrade(before, actual), actual);
    }, err => error.test(err.message) && !/private|sensitive/.test(err.message));
  });
}

test('reports a missing middle row by its original rowid', t => {
  const db = fixture(t);
  db.exec("CREATE TABLE guests(id TEXT); INSERT INTO guests VALUES('a'),('b'),('c'); UPDATE guests SET rowid=rowid+100");
  const before = snapshot(db, ['old.sql']);
  db.exec('DELETE FROM guests WHERE rowid=102');
  assert.throws(() => compare(before, snapshot(db, ['old.sql'])), /guests row 2 \(rowid=102\) missing.*afterUpgrade/);
});

test('warns for new empty release tables but fails if a sampled table loses its rows', t => {
  const db = fixture(t);
  db.exec(`
    ALTER TABLE tokens RENAME TO service_tokens;
    CREATE TABLE mutation_guards(id INTEGER PRIMARY KEY AUTOINCREMENT);
    CREATE TABLE future_table(id INTEGER PRIMARY KEY);
  `);
  const warnings = [];
  const check = () => coverage(snapshot(db, ['old.sql']), message => warnings.push(message));
  assert.match(check(), /2 of 4 .*Empty tables: future_table, mutation_guards/);
  assert.equal(warnings.length, 1);
  assert.match(warnings[0], /::warning::.*future_table.*seed\.sql.*sampledTables/);
  assert.doesNotMatch(warnings[0], /mutation_guards/);
  db.exec('DELETE FROM service_tokens');
  assert.throws(check, /1 of 4 .*service_tokens.*seed\.sql/);
});

test('command and server failures keep the final migration error and bound log output', async () => {
  const args = ['-e', `console.error('discard this'); console.error('x'.repeat(10000));
    for (let i=0; i<8; i++) console.error(i);
    console.error('migration example.sql: no such table'); process.exitCode=1;`];
  const options = { cwd: process.cwd() };
  const tail = err => err.message.endsWith('migration example.sql: no such table') &&
    !err.message.includes('discard this') && err.message.length < 600;
  assert.throws(() => run(process.execPath, args, options), tail);
  await assert.rejects(serve(process.execPath, options, args), err => err.message.includes('failed to become healthy') && tail(err));
});

test('only the managed event inherits public text, only on upgrade', t => {
  const db = fixture(t);
  db.exec(`
    CREATE TABLE events(id TEXT, description TEXT);
    INSERT INTO events VALUES('linked','public'),('local','internal');
    CREATE TABLE luma_links(event_id TEXT, luma_event_id TEXT);
    INSERT INTO luma_links VALUES('linked','remote'), ('local',NULL);
    CREATE TABLE luma_settings(plan TEXT);
    INSERT INTO luma_settings VALUES('plus');
  `);
  const before = snapshot(db, ['old.sql']);
  const names = ['old.sql', '0073_event_luma_description.sql'];
  db.exec(`
    INSERT INTO schema_migrations VALUES('0073_event_luma_description.sql',2);
    ALTER TABLE events ADD COLUMN luma_description TEXT;
    UPDATE events SET luma_description='public' WHERE id='linked';
    ALTER TABLE luma_links ADD COLUMN edited_at INTEGER;
    ALTER TABLE luma_links ADD COLUMN notes_at INTEGER;
    ALTER TABLE luma_settings ADD COLUMN plan_in_use TEXT;
    UPDATE luma_settings SET plan='none', plan_in_use='plus';
  `);
  const updated = snapshot(db, names);
  compare(afterUpgrade(before, updated), updated);
  db.exec('UPDATE events SET luma_description=description');
  const bad = snapshot(db, names);
  assert.throws(() => compare(afterUpgrade(before, bad), bad), /events row 2 .* changed column luma_description/);
  assert.throws(() => compare(updated, bad), /events row 2/);
});

test('contacts keep their old type and club support as links, only on upgrade', t => {
  const db = fixture(t);
  db.exec(`
    CREATE TABLE contacts(id TEXT PRIMARY KEY, name TEXT, type TEXT NOT NULL CHECK(type IN ('speaker','mentor','both')),
      club_support INTEGER NOT NULL DEFAULT 0 CHECK(club_support IN (0,1)));
    INSERT INTO contacts VALUES('s','S','speaker',0),('m','M','mentor',1),('b','B','both',1);
  `);
  const before = snapshot(db, ['old.sql']);
  const name = '0078_contact_types.sql';
  db.exec(readFileSync(new URL('../server/internal/store/migrations/' + name, import.meta.url), 'utf8'));
  db.exec(`INSERT INTO schema_migrations VALUES('${name}',2)`);
  const updated = snapshot(db, ['old.sql', name]);
  compare(afterUpgrade(before, updated), updated);
  db.exec("DELETE FROM contact_type_links WHERE contact_id='b' AND type_id='mentor'");
  const bad = snapshot(db, ['old.sql', name]);
  assert.throws(() => compare(afterUpgrade(before, bad), bad), /contact_type_links row \d .* missing/);
});
