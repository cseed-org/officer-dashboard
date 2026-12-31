import { createHash } from 'node:crypto';
import { isDeepStrictEqual } from 'node:util';

const quote = (name) => '"' + name.replaceAll('"', '""') + '"';

// Tables the published sample and our fixtures populate. Extend this set
// together with seed.sql once a release ships the new table.
const sampledTables = new Set(`
access_sync_members access_sync_revocations access_sync_state accounts approvals
attachments attendees audit_log backup_settings bot_status budgets
buildspace_launchpad_accounts buildspace_launchpad_activity buildspace_launchpad_cohorts
buildspace_launchpad_mentor_settings buildspace_launchpad_mentors
buildspace_launchpad_people buildspace_launchpad_projects buildspace_launchpad_sessions
buildspace_launchpad_week_rules calendar_deliveries calendar_emails calendar_outbox
calendar_widget_settings cloudflare_snapshots cloudflare_sync_state club_link_icons
club_settings contact_events contact_outreach contacts contributions
design_request_comments design_request_files design_requests discord_bot_report
discord_bot_settings discord_message_settings dobby_requests donors drive_export_state
drive_google_account duplicate_dismissals erased_guests erased_hosts event_calendar_history
event_covers event_guest_addresses event_guests event_hold_candidates event_holds
event_host_officers event_host_teams event_luma_hosts events fiscal_periods former_officers
fulfillment_jobs funds google_calendar_tokens guests_apart import_batches
invite_group_people invite_group_subteams invite_groups invite_subteams invites
journal_entries journal_lines local_receipt_files luma_guests luma_links luma_milestones
luma_settings luma_status luma_webhook_events match_reviews meeting_note_attendees
meeting_note_item_events meeting_note_item_projects meeting_note_items meeting_note_parts
meeting_notes member_discord member_emails member_flags member_merges member_status
members_generation members_mirror members_submissions_mirror merged_members oauth_clients
oauth_codes oauth_grants oauth_refresh_history officer_calendars officer_link_changes
officer_links officer_links_check officer_profiles officer_subteams org_cal_acl_state
org_cal_channels org_cal_copies org_cal_events org_cal_guest_changes org_cal_inbox_state
org_cal_invite_state org_cal_invitees org_cal_old_channels org_cal_outbox org_cal_overrides
org_cal_sync_state org_calendars org_google_account owner_access_emails program_exceptions
program_tracks programs purchase_request_token_creators purchase_requests reflections
request_counters schema_migrations service_tokens sessions subteams team_permissions
token_sealing_key_check user_prefs users welcome_pictures
`.trim().split(/\s+/));

export function coverage(tables, warn = console.warn) {
  const names = Object.keys(tables).filter(name => !name.startsWith('sqlite_'));
  const empty = names.filter(name => !tables[name].rows.length).sort();
  const summary = `${names.length - empty.length} of ${names.length} release tables had rows. Empty tables: ${empty.join(', ') || 'none'}.`;
  // 0002 uses mutation_guards only within a batch, never as persistent data.
  const unknown = empty.filter(name => name !== 'mutation_guards' && !sampledTables.has(name));
  if (unknown.length) {
    warn(`::warning::Empty release tables without samples: ${unknown.join(', ')}. Add rows in scripts/tests/release-rehearsal/seed.sql and list the tables in sampledTables in compare.mjs.`);
  }
  if (empty.some(name => sampledTables.has(name))) {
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
    const keys = info.filter(c => c.pk).sort((a, b) => a.pk - b.pk).map(c => c.name);
    const order = wr ? keys.map(quote).join(',') : 'rowid';
    const query = db.prepare(`SELECT ${wr ? '' : 'rowid AS __rowid, '}* FROM ${quote(name)} ORDER BY ${order}`);
    query.setReadBigInts(true);
    tables[name] = { columns: query.columns().map(c => c.name), keys: wr ? keys : ['__rowid'], rows: query.all() };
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
  const drop = (table, column) => {
    const { columns, rows } = expected[table];
    columns.splice(columns.indexOf(column), 1);
    for (const row of rows) delete row[column];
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
      case '0078_contact_types.sql': {
        // type and club_support become links to three built-in types. Each contact keeps what it was.
        const links = [];
        for (const { id, type, club_support } of expected.contacts.rows) {
          if (type !== 'mentor') links.push({ contact_id: id, type_id: 'speaker' });
          if (type !== 'speaker') links.push({ contact_id: id, type_id: 'mentor' });
          if (club_support === 1n) links.push({ contact_id: id, type_id: 'club_support' });
        }
        drop('contacts', 'type');
        drop('contacts', 'club_support');
        const types = actual.contact_types;
        for (const { created_at, updated_at } of types.rows) {
          if (typeof created_at !== 'bigint' || created_at <= 0n || updated_at !== created_at) throw Error('contact_types invalid creation time');
        }
        const at = types.rows[0]?.created_at;
        expected.contact_types = { columns: types.columns, keys: types.keys, rows: [['speaker', 'Speaker', 'blue'], ['mentor', 'Mentor', 'teal'], ['club_support', 'Club Support', 'amber']]
          .map(([id, name, hue], i) => ({ __rowid: BigInt(i + 1), id, name, hue, builtin: 1n, position: BigInt(i + 1), created_at: at, updated_at: at })) };
        expected.contact_type_links = { columns: ['contact_id', 'type_id'], keys: ['contact_id', 'type_id'], rows: links };
        break;
      }
    }
  }
  for (const [table, { columns, keys }] of Object.entries(actual)) {
    expected[table] ??= { columns, keys, rows: [] };
  }
  return expected;
}

function mismatch(reason) {
  throw Error(reason + '. If this change is intended, add it with its reason to afterUpgrade in scripts/tests/release-rehearsal/compare.mjs');
}

// A WITHOUT ROWID key can include an email or token. Match on the full typed
// key in memory and identify it in logs by column names and a fingerprint.
function indexRows({ rows, keys }) {
  const index = new Map();
  for (const [i, row] of rows.entries()) {
    const key = JSON.stringify(keys.map(k => [typeof row[k], String(row[k])]));
    const label = row.__rowid !== undefined ? `rowid=${row.__rowid}`
      : `(${keys.join(',')})#${createHash('sha256').update(key).digest('hex').slice(0, 12)}`;
    index.set(key, { row, label: `row ${i + 1} (${label})` });
  }
  return index;
}

export function compare(expected, actual) {
  for (const name of new Set([...Object.keys(expected), ...Object.keys(actual)])) {
    const a = expected[name], b = actual[name];
    if (!a || !b) mismatch(`${name} table ${a ? 'missing' : 'unexpected'}`);
    if (!isDeepStrictEqual(a.columns, b.columns)) {
      const added = b.columns.filter(c => !a.columns.includes(c));
      const removed = a.columns.filter(c => !b.columns.includes(c));
      const changes = [added.length && 'added ' + added.join(', '), removed.length && 'removed ' + removed.join(', ')];
      mismatch(`${name} columns changed: ${changes.filter(Boolean).join(', ') || 'order changed'}`);
    }
    if (!isDeepStrictEqual(a.keys, b.keys)) mismatch(`${name} row key changed`);
    const left = indexRows(a), right = indexRows(b);
    for (const [key, { row, label }] of left) {
      const match = right.get(key);
      if (!match) mismatch(`${name} ${label} missing`);
      for (const column of a.columns) {
        if (!isDeepStrictEqual(row[column], match.row[column])) mismatch(`${name} ${label} changed column ${column}`);
      }
    }
    for (const [key, { label }] of right) {
      if (!left.has(key)) mismatch(`${name} ${label} unexpected`);
    }
  }
}
