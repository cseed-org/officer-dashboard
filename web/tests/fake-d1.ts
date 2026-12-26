import { readdirSync, readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { DatabaseSync } from 'node:sqlite';

/**
 * A stand-in for Cloudflare D1's query API, with the two membership tables and made-up ones around
 * them, for a dev build started with CLOUDFLARE_API_URL. It is SQLite, so it enforces foreign keys
 * and runs triggers as D1 does. The Go tests use the same idea (newFakeD1 in member_admin_test.go,
 * linkTables in member_linked_test.go). With `site` it has the membership site's real tables instead,
 * from the Go tests' copy of its migrations.
 */
export async function fakeD1(port: number, { site = false } = {}) {
  const db = new DatabaseSync(':memory:');
  if (site) {
    db.exec('CREATE TABLE d1_migrations(id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT UNIQUE, applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP NOT NULL)');
    const from = new URL('../../server/internal/api/testdata/membership-site/', import.meta.url);
    for (const file of readdirSync(from).filter((f) => f.endsWith('.sql')).sort()) {
      db.exec(readFileSync(new URL(file, from), 'utf8'));
      db.prepare('INSERT INTO d1_migrations(name) VALUES(?)').run(file);
    }
  } else
    db.exec(`
    CREATE TABLE People(person_id TEXT PRIMARY KEY, uw_email TEXT UNIQUE, first_name TEXT NOT NULL, last_name TEXT NOT NULL, preferred_name TEXT, major TEXT, grad_year TEXT, pronouns TEXT, demographics TEXT, cs_email TEXT, join_date TEXT NOT NULL, campus TEXT, personal_email TEXT, agreed_to_membership_agreement INTEGER NOT NULL, has_been_cseed_officer INTEGER NOT NULL DEFAULT 0, duplicate_person TEXT REFERENCES People(person_id));
    CREATE TABLE Membership_submissions(submission_id TEXT PRIMARY KEY, person_id TEXT NOT NULL REFERENCES People(person_id), payload_json TEXT NOT NULL, received_at TEXT NOT NULL);
    CREATE TABLE Alt_contacts(contact TEXT PRIMARY KEY NOT NULL, person_id TEXT NOT NULL REFERENCES People(person_id));
    CREATE TABLE Badge_counter(one INTEGER PRIMARY KEY CHECK(one = 1), wanted INTEGER NOT NULL DEFAULT 0);
    INSERT INTO Badge_counter DEFAULT VALUES;
    CREATE TRIGGER badge_insert AFTER INSERT ON People BEGIN UPDATE Badge_counter SET wanted = wanted + 1 WHERE one = 1; END;
    CREATE TRIGGER badge_delete AFTER DELETE ON People BEGIN UPDATE Badge_counter SET wanted = wanted + 1 WHERE one = 1; END;`);
  /** Statements containing this text are refused, as D1 does. */
  const state = { refuse: '', deletes: 0, /** Runs a statement with this text and never answers, nor anything after it, until this is empty again. */ silent: '', /** Seconds that D1's clock is ahead. */ ahead: 0 };
  db.function('unixepoch', { varargs: true }, () => Math.floor(Date.now() / 1000) + state.ahead);
  let deaf = false;
  const server = createServer((req, res) => {
    let raw = '';
    req.on('data', (part) => (raw += part));
    req.on('end', () => {
      const answer = (status: number, body: object) => res.writeHead(status, { 'content-type': 'application/json' }).end(JSON.stringify(body));
      if (!req.url?.includes('/d1/database/')) return answer(404, { success: false, result: null, errors: [{ code: 7003, message: 'No route' }] });
      if (!state.silent) deaf = false;
      if (deaf) return req.socket.destroy();
      deaf = !!state.silent && raw.includes(state.silent);
      try {
        const body = JSON.parse(raw) as { sql: string; params?: string[]; batch?: { sql: string; params?: string[] }[] };
        const result = (body.batch ?? [body]).map(({ sql, params = [] }) => {
          if (state.refuse && sql.includes(state.refuse)) throw new Error('D1 is read-only');
          if (/^\s*DELETE/i.test(sql)) state.deletes++;
          return { success: true, results: db.prepare(sql).all(...params) };
        });
        if (deaf) return req.socket.destroy();
        answer(200, { success: true, result, errors: [] });
      } catch (e) {
        answer(400, { success: false, result: null, errors: [{ code: 7500, message: (e as Error).message }] });
      }
    });
  });
  await new Promise<void>((ready, failed) => server.once('error', failed).listen(port, '127.0.0.1', ready));
  return {
    state,
    port: (server.address() as AddressInfo).port,
    add(id: string, first: string, last: string, email: string) {
      db.prepare(`INSERT INTO People(person_id, uw_email, first_name, last_name, join_date, agreed_to_membership_agreement) VALUES(?,?,?,?,'2026-01-02',1)`).run(id, email, first, last);
      db.prepare(`INSERT INTO Membership_submissions VALUES(?,?,'{}','2026-01-02')`).run(`s-${id}`, id);
    },
    exec: (sql: string) => db.exec(sql),
    /** Only with `site`: a sign-up with the site's own statements (backend/src/index.js). */
    signUp(id: string, at: string, p: Record<string, string>) {
      const fields = ['uw_email', 'first_name', 'last_name', 'preferred_name', 'major', 'grad_year', 'pronouns', 'demographics', 'cs_email', 'campus'];
      const emails = [p.uw_email, p.cs_email].flatMap((e) => (e ? [e.toLowerCase()] : []));
      if (emails.some((e) => db.prepare('SELECT 1 AS found FROM Member_identities WHERE email IN (?)').get(e))) return;
      db.prepare(
        `INSERT INTO People (person_id, ${fields.join(', ')}, join_date, agreed_to_membership_agreement, has_been_cseed_officer)
         VALUES (?, ${fields.map(() => '?').join(', ')}, ?, 1, 0) ON CONFLICT(person_id) DO NOTHING`,
      ).run(id, ...fields.map((f) => p[f] ?? null), at);
      db.prepare('INSERT INTO Membership_submissions (submission_id, person_id, payload_json, received_at) VALUES (?, ?, ?, ?) ON CONFLICT(submission_id) DO NOTHING').run(id, id, JSON.stringify(p), at);
      for (const e of emails) db.prepare('INSERT INTO Member_identities (email, person_id) VALUES (?, ?)').run(e, id);
    },
    /** Only with `site`: every row of these people. */
    all: (...ids: string[]) =>
      ['People', 'Membership_submissions', 'Member_identities', 'Graduation_email_submissions'].flatMap((table) =>
        db.prepare(`SELECT * FROM ${table} WHERE person_id IN (SELECT value FROM json_each(?))`).all(JSON.stringify(ids)).map((r) => `${table} ${JSON.stringify(r)}`)).sort(),
    /** Adds or changes a record: any columns of People. */
    save(id: string, columns: Record<string, string | null>) {
      const all = Object.entries({ first_name: 'Made', last_name: 'Up', join_date: '2026-01-02', ...columns });
      db.prepare(
        `INSERT INTO People(person_id, agreed_to_membership_agreement, ${all.map(([c]) => c).join(', ')}) VALUES(?, 1, ${all.map(() => '?').join(', ')})
         ON CONFLICT(person_id) DO UPDATE SET ${Object.keys(columns).map((c) => `${c} = excluded.${c}`).join(', ')}`,
      ).run(id, ...all.map(([, v]) => v));
    },
    /** Gives a person a sign-up form. */
    form: (id: string, form: string) => void db.prepare(`INSERT INTO Membership_submissions VALUES(?,?,'{}','2026-01-02')`).run(form, id),
    /** A column of a record, undefined when there is none. */
    value: (id: string, column: string) => db.prepare(`SELECT ${column} AS v FROM People WHERE person_id = ?`).get(id)?.v,
    /** Gives a person another email, in a table of its own. */
    contact: (id: string, email: string) => void db.prepare(`INSERT INTO Alt_contacts VALUES(?,?)`).run(email, id),
    contacts: (id: string) => db.prepare(`SELECT contact FROM Alt_contacts WHERE person_id = ? ORDER BY contact`).all(id).map((r) => String(r.contact)),
    /** Marks a person as a duplicate of another. */
    duplicate: (id: string, of: string) => void db.prepare(`UPDATE People SET duplicate_person = ? WHERE person_id = ?`).run(of, id),
    /** How many rows D1 has of a person in the two membership tables. */
    rows: (id: string) =>
      Number(db.prepare(`SELECT (SELECT count(*) FROM People WHERE person_id = ?1) + (SELECT count(*) FROM Membership_submissions WHERE person_id = ?1) AS n`).get(id)!.n),
    async close() {
      server.closeAllConnections();
      await new Promise((done) => server.close(done));
      db.close();
    },
  };
}
