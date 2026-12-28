# Architecture

One Go server serves the JSON API and a static Astro site from one origin, over one SQLite file. Production is a
64-bit Linux host, usually Docker, behind a Cloudflare Tunnel. [Decisions](decisions.md) has the reasons.

Paths in the list are relative to `server/`.

```
server/
  cmd/dashboard        main: serve | seed | migrate | accept-sealing-key | provision-leadership | healthcheck | mcp-check | luma-check | drive-backup | access-sync | setup | verify-discord | version
  cmd/dashboard-backup the backup container's binary: encrypted snapshots, plus maintenance of a stopped data volume (Linux only)
  internal/api         HTTP handlers, middleware, sessions, routes
  internal/store       SQL and typed queries; embedded migrations 0000 onward; schema.sql, their result
  internal/auth        permissions, sign-in allowlist, safe redirects, Discord OAuth2 with PKCE
  internal/accounting  posting engine, journal validation, financial reports, CSV export
  internal/purchases   request lifecycle, who may make each move, settlement ceiling
  internal/fiscal      fiscal years, monthly periods, Pacific dates
  internal/money       integer-cent parsing and formatting
  internal/analytics   People analytics, worked out from sets the store reads
  internal/luma        Luma and survey CSV parsing
  internal/lumasync    the Luma plan: public-page reader (Free), API client and webhooks (Plus), mock (lumamock)
  internal/calendar    Google sign-in tokens and their sealing, and the SMTP mailer
  internal/orgcal      the Google Calendar client and recurrence; the sync is in internal/api/orgcal_*.go
  internal/cloudflare  Cloudflare D1 and GraphQL analytics client
  internal/cfsync      the member database copy and its sync jobs
  internal/accesssync  optional: keeps the dashboard's Cloudflare Access group in step with the officers
  internal/mcpcheck    the mcp-check reachability checks
  internal/setup       dashboard setup: Cloudflare plan and apply, host files, backup Worker, recovery kit, verify
  internal/files       receipts and design files: Google Drive or local disk
  internal/pictures    uploaded pictures rewritten small and without metadata, SVGs rebuilt
  internal/drivebackup uploads encrypted snapshots to Drive (weekly or monthly) and restores them
  internal/backupcadence backup schedules, UTC periods and freshness limits
  internal/backupstatus the note the backup service leaves for Settings → Backups
  internal/driveexport readable event and program files in Drive
  internal/notify      Discord webhook, bot messages, log fallback
  internal/live        live typing streams, in memory only
  internal/managed     keys an owner saves in the dashboard, as secret files
  internal/notion      stub for Notion event pages
  internal/validate    request validation with zod-shaped errors
  internal/seed        the FY2027 sample data
  internal/archtest    tests of the import, SQL and function-length rules
  internal/web         static files: from a directory (dev) or embedded (release)
  deploy/              Compose files, the backup Worker, systemd units
  scripts/backup       online SQLite backup
```

## Database

The file is opened twice: a **single writer connection**, so writes queue instead of failing as busy, and a pool of
read-only connections. It runs in WAL mode with foreign keys on. Each change is one `BEGIN IMMEDIATE` transaction
that reads the current state again before it writes. `synchronous=NORMAL` means a power cut can lose the last
commit; `WriteDurable` is for commits that a step outside the database relies on.

Triggers hold these rules whatever the code does: posted journal entries never change, posting balances, closed
periods take no entries, the audit log is append-only (only the snapshots of a permanently deleted member can be
blanked), the last owner stays, and a request has one approval and one settlement.

`internal/archtest` checks the import and SQL rules:

- SQL is in `internal/store`, and handlers call its typed methods. `internal/lumasync` keeps its own `luma_*` tables
  and runs its SQL through `Queries.Conn`, inside the caller's transaction. The sample data and the development
  sign-in use `Queries.Exec`.
- Only `cmd` and the test server `internal/setup/verify/verifytest` import `internal/api`.
- `internal/store` imports no handler or sync package. `internal/money`, `internal/fiscal` and `internal/validate`
  import nothing internal.

Search is a plain case-insensitive `LIKE`, limited to what the officer may read. There is no full-text index.

## Testing Discord delivery

- `scripts/update --verify-discord`, on an installed server, sends marked tests from the updater, the dashboard, the backup
  service and the backup Worker, then exits without updating.
- `dashboard verify-discord` tests the dashboard's own senders only.

A muted message is skipped, unless the settings can't be read: then it is tested too.

## Dependencies

The server uses the standard library for routing, SQL access, crypto, JSON, logging and Discord OAuth. The direct
modules in [go.mod](../server/go.mod):

| Module | For |
| --- | --- |
| `github.com/mattn/go-sqlite3` | SQLite through cgo, so a build needs a C compiler |
| `filippo.io/age` | encrypts backups to a key that stays offline |
| `golang.org/x/image` | reads WebP pictures |
| `golang.org/x/net` | the public suffix list, to compare the domains of `DOBBY_URL` and `APP_URL` |
| `golang.org/x/sys`, `golang.org/x/term` | Linux system calls and terminal prompts in `dashboard setup` |

## Readable Drive exports

`internal/driveexport` writes `event.json`, `summary.md` and the cover into each event's Drive folder, and
`Programs/<track>/program.json` ([folder tree](integrations.md#folder-tree)). It runs five minutes after the start
and then hourly, for ten minutes at most, and skips quietly while Drive isn't connected.

- Files are built from allow-listed fields, never from whole rows, so a new column can't leak into Drive.
- A file is uploaded only when its bytes changed. The hashes are in `drive_export_state`, per Drive root.
- One failing record doesn't stop the others. A quota or rate error ends the pass.

It also cleans up under `Events/`, and never beyond these limits:

- It touches only folders it wrote itself under the current root, known by the trailing `[<event id>]` and the saved
  state. A restored or sample database, or a folder made by hand, loses nothing.
- When an event is deleted, only `event.json`, `summary.md` and `cover.*` go to Drive's trash. An empty folder
  follows. A folder that still holds something, such as design files, is renamed `… (deleted)` and kept.
- In the folder of a live event it removes only old `cover.*` files, so don't name your own file `cover`.
- It never trashes a subfolder. `Programs/` is not cleaned up.
