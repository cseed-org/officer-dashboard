# The Go server

Follow the [Go import rules](../docs/architecture.md#database).

## A handler that writes

`launchpadCohortCreate` in `server/internal/api/launchpad.go` is a plain example.

1. `c.officer()` or `c.can(permission)`, then the whole body with `c.jsonBody`.
2. One `db.Write`. In it, ask again with `c.canIn(q, permission)`, read current state through `q`,
   change it, and call `c.audit`, so the entry commits or rolls back with the change.
3. Notify after the commit. Never call a network service inside `Write`: there is one writer.

- Return the errors of `server/internal/api/errors.go`; most others become a blank 500.
- A new function may have a cognitive complexity of 40 at most (golangci-lint).
- Use `s.now()`, so tests can move the clock. `time.Now()` is for measuring elapsed time only.
- `WriteDurable` is for a commit that a step outside the database relies on, such as replacing a key
  file. `Write` can lose its last commit in a power cut.

## SQL and migrations

SQL for the dashboard SQLite database goes in `server/internal/store/`. A package that keeps its own tables, as
`server/internal/lumasync/` does, uses `Queries.Conn` and is named in
`server/internal/archtest/boundaries_test.go`. The sample data and the development sign-in are exempt.
`server/cmd/dashboard` and `server/cmd/dashboard-backup` may call `QueryRow` directly.

- Read the schema in `server/internal/store/schema.sql`.
- Separate a migration's statements with `--> statement-breakpoint`.
- A migration runs in one transaction with foreign keys off, so tables can be rebuilt. `ON DELETE` does
  nothing then: handle child rows yourself. `foreign_key_check` must be clean before the commit.
- Rebuilding a table drops its indexes and triggers. Create them again.

## Background jobs

After a request: `s.bg.Go`, with a context of its own. On a schedule: start it with
`p.start` in `startJobs` (`server/cmd/dashboard/process.go`), and return soon after the context ends. A stop
waits for both, then closes the database. Either may stop half way or run twice.

## Tests

Start a test in `server/internal/api` with `t.Parallel()`, unless it or a subtest sets an environment or
package variable (a hook, `live.Heartbeat`) or measures the whole process (allocations, goroutines).
