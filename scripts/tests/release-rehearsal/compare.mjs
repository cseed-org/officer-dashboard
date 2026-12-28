import { isDeepStrictEqual } from 'node:util';

const quote = (name) => '"' + name.replaceAll('"', '""') + '"';

export function coverage(tables) {
  const names = Object.keys(tables).filter(name => !name.startsWith('sqlite_'));
  const empty = names.filter(name => !tables[name].rows.length).sort();
  const summary = `${names.length - empty.length} of ${names.length} release tables had rows. Empty tables: ${empty.join(', ') || 'none'}.`;
  // 0002 uses mutation_guards only within a batch, never as persistent data.
  if (empty.some(name => name !== 'mutation_guards')) {
    throw Error(summary + ' Unexpected gap in scripts/tests/release-rehearsal/seed.sql');
  }
  return summary;
}

// Read only stopped databases. Keep integers as bigint, blobs as bytes, and
// stable row numbers even for composite primary keys and tables without a key.
export function snapshot(db, migrations) {
  if (db.prepare('PRAGMA integrity_check').get().integrity_check !== 'ok') throw Error('SQLite integrity check failed');
  const fk = db.prepare('PRAGMA foreign_key_check').get();
  if (fk) throw Error(`${fk.table} row ${fk.rowid ?? 'without rowid'} violates foreign key ${fk.fkid}`);
  const tables = {};
  for (const { name, wr } of db.prepare("SELECT * FROM pragma_table_list WHERE schema='main' AND type='table'").all()) {
    // SQLite rewrites query planner statistics on PRAGMA optimize at close.
    if (name === 'sqlite_schema' || /^sqlite_stat\d+$/.test(name)) continue;
    const info = db.prepare('SELECT * FROM pragma_table_xinfo(?)').all(name);
    const keys = info.filter(c => c.pk).sort((a, b) => a.pk - b.pk).map(c => quote(c.name));
    const order = wr ? keys.join(',') : 'rowid';
    const query = db.prepare(`SELECT ${wr ? '' : 'rowid AS __rowid, '}* FROM ${quote(name)} ORDER BY ${order}`);
    query.setReadBigInts(true);
    tables[name] = { columns: query.columns().map(c => c.name), rows: query.all() };
  }
  const applied = tables.schema_migrations?.rows ?? [];
  const names = new Set(applied.map(row => row.name));
  for (const name of migrations) {
    if (!names.has(name)) throw Error(`schema_migrations missing row for ${name}`);
  }
  if (applied.length !== migrations.length || names.size !== applied.length) {
    throw Error(`schema_migrations expected ${migrations.length} unique rows, got ${applied.length} rows (${names.size} unique)`);
  }
  return tables;
}

// Only on the first upgrade. Every new table must start empty. Require
// explicit expectations even for new columns on currently empty tables.
export function afterUpgrade(before, actual) {
  const expected = structuredClone(before);
  const add = (table, column, value) => {
    const { columns, rows } = expected[table];
    columns.push(column);
    for (const row of rows) row[column] = value(row);
  };
  const history = expected.schema_migrations.rows;
  const old = new Set(history.map(row => row.name));
  for (const row of actual.schema_migrations.rows) {
    if (old.has(row.name)) continue;
    // The migration ledger appends a timestamp at application time.
    if (typeof row.applied_at !== 'bigint' || row.applied_at <= 0n) throw Error('schema_migrations invalid application time');
    history.push({ name: row.name, applied_at: row.applied_at, __rowid: BigInt(history.length + 1) });
    switch (row.name) {
      case '0071_invite_groups.sql':
        // Existing Access records have no invite group or approval.
        for (const table of ['access_sync_members', 'access_sync_revocations']) {
          add(table, 'invite_group_id', () => null);
          add(table, 'invite_person_id', () => null);
        }
        add('access_sync_members', 'group_approved', () => 0n);
        break;
      case '0073_event_luma_description.sql': {
        // Only a managed event already has public text. No edits yet.
        const linked = new Set(before.luma_links.rows.filter(l => l.luma_event_id !== null).map(l => l.event_id));
        add('events', 'luma_description', event => linked.has(event.id) ? event.description : null);
        add('luma_links', 'edited_at', () => null);
        add('luma_links', 'notes_at', () => null);
        // Retain the plan but keep older servers from publishing private notes.
        add('luma_settings', 'plan_in_use', settings => settings.plan);
        for (const settings of expected.luma_settings.rows) settings.plan = 'none';
        break;
      }
    }
  }
  for (const [table, { columns }] of Object.entries(actual)) {
    expected[table] ??= { columns, rows: [] };
  }
  return expected;
}

export function compare(expected, actual) {
  for (const name of new Set([...Object.keys(expected), ...Object.keys(actual)])) {
    const a = expected[name], b = actual[name];
    if (!a || !b) throw Error(`${name} table ${a ? 'missing' : 'unexpected'}`);
    if (!isDeepStrictEqual(a.columns, b.columns)) throw Error(`${name} columns changed`);
    for (let i = 0; i < Math.max(a.rows.length, b.rows.length); i++) {
      const label = `${name} row ${i + 1}`;
      if (!a.rows[i] || !b.rows[i]) throw Error(`${label} ${a.rows[i] ? 'missing' : 'unexpected'}`);
      for (const column of a.columns) {
        if (!isDeepStrictEqual(a.rows[i][column], b.rows[i][column])) throw Error(`${label} changed column ${column}`);
      }
    }
  }
}
