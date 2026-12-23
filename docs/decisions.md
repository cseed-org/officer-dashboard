# Decisions

Why the dashboard is built the way it is, and what would reopen each choice. How it fits together is in
[architecture](architecture.md).

## Go server on the standard library

**Chosen:** one Go binary with the JSON API, the background jobs and the static site.

- It runs on a Raspberry Pi 5 or in one container. It replaced a TypeScript app that ran on Cloudflare Workers, and kept
  that app's API.
- The standard library covers routing, SQL access, crypto, JSON and logging, so there are few modules to review and
  update. Discord sign-in is small enough to keep here instead of using an OAuth library.
- The cost is cgo: SQLite needs a C compiler at build time.

The API contract is written in zod (`src/core/contracts.ts`) and checked against the running server in CI
(`scripts/contract-check.mjs`), not generated into Go types.

**Reopen when** responses that drift from the contract keep reaching production in spite of that check.

## SQLite with hand-written SQL

**Chosen:** one SQLite file, through `mattn/go-sqlite3`, with SQL in `server/internal/store`.

- One club on one machine needs no database server. On a Pi 5 with sample data, the slowest page read took about
  2 ms.
- Each change is a real transaction that reads the state again before writing. The earlier D1 database had no
  interactive transactions and needed guard rows for that.
- Triggers keep the accounting and audit rules even when the code is wrong.
- `mattn/go-sqlite3` follows upstream SQLite closely. The pure-Go ports were slower in published
  benchmarks and add their own bugs.
- A query generator would have to handle the many triggers, the custom SQL functions and the dynamic filters. A schema
  snapshot (`schema.sql`) and tests are used instead.

**Reopen when** the dashboard must run on more than one server at a time, or a second database engine is needed. Either
means rewriting `internal/store`.

## Astro static pages with Preact islands

**Chosen:** a static Astro build that the Go server serves, with Preact for everything interactive.

- There is no second server to run: every page is a file, and all data comes from `/api` on the same origin.
- Each page loads its own scripts, and no router is needed. Open tabs, filters and records live in the query string.
- Pages hold no data, so they are served without a session and the API protects everything.
- A small data hook (`useApi`) replaces a query library.

**Reopen when** a page must be rendered on the server, or several parts of one page need the same data and show stale
copies of it.

## One container behind a Cloudflare Tunnel

**Chosen:** a single dashboard container, with `cloudflared` and the backup service beside it.

- The dashboard opens no port on the host. Only the tunnel reaches it, so a home server or a Pi works without a public
  address.
- Cloudflare Access adds a sign-in in front of the dashboard. Only the exact paths that agents and webhooks need
  bypass it, so agents need no special headers.
- There is one instance, because SQLite has one writer. An update therefore restarts the dashboard.
- Images are pinned by digest and approved by a person. The updater backs up first and goes back to the old image when
  the new one isn't healthy.

`dashboard.service` runs the same binary without Docker ([other setups](deploy/other-setups.md)).

**Reopen when** a restart during an update is no longer acceptable, or the club leaves Cloudflare.

## Backups to a Worker of our own

**Chosen:** encrypted snapshots, sent to a small Worker with its own D1 database, and a second copy in Google Drive.

- Continuous replication to R2 was used first. R2 needs a payment card on the account; Workers and D1 have a free
  plan.
- Snapshots are encrypted on the host with a public key. The private key stays offline, so no key on the host, at
  Cloudflare or at Google can open a backup.
- The backup service holds the Worker's credentials, and the dashboard never gets them.
- The cost is the gap between snapshots: with the daily default, up to a day of changes can be lost, and more when a
  backup fails. `hourly` and `6h` are available
  ([backup schedule](configuration.md#backup-schedule)).
- The Worker takes at most 24.7 MB per encrypted snapshot and 450 MB in all
  ([limits](deployment.md#measured-size-and-free-tier-budget)).

**Reopen when** a snapshot nears that size, or losing an hour of changes is too much.
