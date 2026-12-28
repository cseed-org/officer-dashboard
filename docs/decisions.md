# Decisions

Why the dashboard is built the way it is, and what would reopen each choice. "(proposed)" marks a trigger that nobody has
confirmed yet. How it fits together is in [architecture](architecture.md).

## Go server on the standard library

**Chosen:** one Go binary with the JSON API, the background jobs and the static site.

- It runs on a Raspberry Pi 5 or in one container. It replaced a TypeScript app that ran on Cloudflare Workers, and kept
  that app's API.
- The standard library covers routing, SQL access, crypto, JSON and logging. Discord sign-in is about 100 lines, so it
  needs no OAuth library.
- The cost is cgo: SQLite needs a C compiler at build time.

The API contract is written in zod (`src/core/contracts.ts`) and checked against the running server in CI
(`scripts/contract-check.mjs`), not generated into Go types.

**Reopen when** (proposed) responses that drift from the contract keep reaching production in spite of that check.

## SQLite with hand-written SQL

**Chosen:** one SQLite file, through `mattn/go-sqlite3`, with SQL in `server/internal/store`.

- 15 to 40 users on one machine don't need Postgres, which would mean rewriting `internal/store`. On a Pi 5 with sample
  data, the server handled 95% of requests to the slowest endpoint measured in 2.15 ms or less, one at a time
  ([source of both numbers](https://github.com/cseed-org/officer-dashboard/blob/f65d705527ac55d3ce45eecc0af1a6f52b9bde61/server/README.md#performance)).
- Each change is a real transaction that reads the state again before writing. The earlier D1 database had no
  interactive transactions and needed guard rows for that.
- Triggers in the database enforce the accounting and audit rules.
- `mattn/go-sqlite3` follows upstream SQLite closely. The pure-Go ports were slower in published
  benchmarks and add their own bugs.

**Reopen when** (proposed) the dashboard must run on more than one server at a time.

## Astro static pages with Preact islands

**Chosen:** a static Astro build that the Go server serves, with Preact for everything interactive.

- The front end has no server code: every page is a file, and all data comes from `/api` on the same origin.
- Open tabs, filters and records live in the query string, so no single-page fallback is needed.
- Pages hold no data, so they are served without a session and the API protects everything.

Why Astro and Preact were picked over other frameworks is not recorded.

**Reopen when** (proposed) a page must be rendered on the server.

## One container behind a Cloudflare Tunnel

**Chosen:** a single dashboard container, with `cloudflared` and the backup service beside it.

- The dashboard opens no port on the host. Only the tunnel reaches it.
- Cloudflare Access adds a sign-in in front of the dashboard. Only the exact paths that agents and webhooks need
  bypass it, so agents need no special headers.
- There is one instance, because SQLite has one writer. An update therefore restarts the dashboard.
- Images are pinned by digest and approved by a person. The updater backs up first and goes back to the old image when
  the new one isn't healthy.

`dashboard.service` runs the same binary without Docker ([other setups](deploy/other-setups.md)).

**Reopen when** (proposed) a restart during an update is no longer acceptable, or the club leaves Cloudflare.

## Backups to a Worker of our own

**Chosen:** encrypted snapshots, sent to a small Worker with its own D1 database, and a second copy in Google Drive.

- Continuous replication to R2 was used first. Encrypted snapshots that fit the free plans of Workers and D1 replaced
  it.
- Snapshots are encrypted on the host with a public key. The private key stays offline, so no key on the host, at
  Cloudflare or at Google can open a backup.
- The backup service holds the Worker's credentials, and the dashboard never gets them.
- The cost is the gap between snapshots: with the daily default, up to a day of changes can be lost, and more when a
  backup fails. `hourly` and `6h` are available
  ([schedule](deploy/backups.md#schedule)).
- The Worker takes at most 24.7 MB per encrypted snapshot and 450 MB in all
  ([capacity](deploy/backups.md#capacity)).

**Reopen when** (proposed) a snapshot nears that size, or losing an hour of changes is too much.

## Calendar sync engine inside the API package

**Chosen:** the engine that keeps the club calendar in step with Google stays in `server/internal/api` (`orgcal_*.go`),
instead of moving to a package of its own.

- It is already apart. Other API handlers request sync through `kickOrgCalendar`. Startup and hourly recovery use
  `resumeOrgCalendar`.
- Moving it means passing on its locks, its state and the transactions it shares with the handlers, and changes nothing
  for officers.

**Reopen when** other code uses its state directly, or its tests still take most of the package's test time.

## People matching and erasing inside the store

**Chosen:** the rules that match people and that erase a member stay in `server/internal/store` (`people.go`,
`member_erase.go`), beside the SQL they use.

- These rules rarely change, and mistaken erasure can permanently destroy records.

**Reopen when** these rules next need a real change.

## Dobby's sign-in key derived from the token sealing key

**Chosen:** the dashboard signs officers in to [Dobby's page](integrations.md#dobbys-page) with an Ed25519 key that it
derives (HKDF-SHA256, with a label of its own) from the token sealing key.

- The token sealing key is made once by `scripts/setup`, is read from a file only, and is in the recovery kit. A
  derived key is there after a restore, with no table and nothing new to set or back up.
- A key in the database would be in every snapshot, or would need sealing with this same key.
- The signature is asymmetric, so Dobby holds nothing that could make a code.
- The cost: the two change together. After a new token sealing key, `dobby setup dashboard` has to run again.

**Reopen when** (proposed) Dobby's key must be replaced without touching the stored Google sign-ins.
