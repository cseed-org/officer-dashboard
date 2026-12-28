import assert from 'node:assert/strict';
import { DatabaseSync } from 'node:sqlite';
import test from 'node:test';
import { afterUpgrade, compare, snapshot } from './tests/release-rehearsal/compare.mjs';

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
  ['dropped row', 'DELETE FROM tokens WHERE id > 2', /tokens row 2 missing/],
  ['changed value', "UPDATE tokens SET value='sensitive' WHERE id=2", /tokens row 1 changed column value/],
  ['missing migration with unchanged count', "UPDATE schema_migrations SET name='wrong.sql'", /missing row for old.sql/],
  ['wrong count', "INSERT INTO schema_migrations VALUES('extra.sql',2)", /expected 1 unique rows, got 2/],
  ['duplicate migration', "INSERT INTO schema_migrations VALUES('old.sql',2)", /2 rows \(1 unique\)/],
  ['rewritten migration time', 'UPDATE schema_migrations SET applied_at=2', /schema_migrations row 1 changed column applied_at/],
  ['new column', 'ALTER TABLE tokens ADD COLUMN extra TEXT', /tokens columns changed/],
  ['lost precision', 'UPDATE tokens SET id=id-1 WHERE id>2', /tokens row 2 changed column id/],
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
  assert.throws(() => compare(afterUpgrade(before, bad), bad), /events row 2 changed column luma_description/);
  assert.throws(() => compare(updated, bad), /events row 2/);
});
