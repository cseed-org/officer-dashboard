# Working in this repository

What the code expects of a change. Branches, pull requests and every check are in
[CONTRIBUTING.md](CONTRIBUTING.md), the packages in [docs/architecture.md](docs/architecture.md). Go
code also follows [server/AGENTS.md](server/AGENTS.md), the front end [web/AGENTS.md](web/AGENTS.md).

| Where | What |
| --- | --- |
| `server/` | Go: the JSON API, background jobs and the static site, over one SQLite file |
| `src/core/contracts.ts` | the API contract: zod schemas and `ENDPOINTS` |
| `web/` | Astro pages with Preact islands; no server code |
| `scripts/` | generators, contract check, release, setup and update tools |

## Rules

- Never edit, rename or renumber a migration that is on `main`: installed databases have run it.
- Pin Node in `.node-version` and Go in `server/go.mod`; every other pin must match.
- No source file over 800 lines (400 under `web/src/`), no Go function over 150. The older ones in
  `scripts/file-sizes.json` and `server/internal/archtest/functions.json` may only get shorter: never
  raise a number.
  Tests, `src/core/contracts.ts`, `scripts/contract-check.mjs` and `Server.routes` are exempt.
- On Windows `server/internal/managed/` does not build, nor does what imports it (the API, the
  commands). Run the Go tests and the contract check in WSL, or let CI run them. Docker only runs
  the app and the browser tests ([docs/development.md](docs/development.md)).
- On Windows, when `npm run check` or `build` stops at a missing `@astrojs/compiler-binding…` after a full
  `npm ci`, the computer may have refused the unsigned compiler: run the check in Docker
  ([docs/development.md](docs/development.md#checks-in-docker)) and leave the build to CI.

## Generated files

Commit them with their source. CI fails when one is stale.

| File | Refresh |
| --- | --- |
| `server/internal/store/schema.sql` | in `server/`: `go test ./internal/store -run TestSchemaSnapshot -update` |
| `server/internal/api/mcp_tools.json` | `npm run mcp-tools` |
| the endpoint table in `docs/api.md` | `npm run api-docs` |
| `web/src/lib/endpoints.generated.ts` | `npm run build` in `web/` |

## Add a field to a response

1. `src/core/contracts.ts`: the field in the response's schema.
2. The Go response struct and its handler, and the query in `server/internal/store/` for new data.
3. `npm run contract-check`: it fails on a missing field and on one the contract doesn't have.

Generated files change only with a migration, a request schema or an `ENDPOINTS` entry.

## Add an endpoint

1. `server/internal/api/routes.go`: its line, with what it requires (`route_need.go`). Tests compare that with
   `ENDPOINTS` and with real answers.
2. The handler, in its feature's file in `server/internal/api/`.
3. New SQL: a typed method in `server/internal/store/`, and a migration if the schema changes.
4. `src/core/contracts.ts`: the schemas and the `ENDPOINTS` entry. Scripts read the entry by line:
   keep `name: { method: 'GET', path: '/api/things/:id'` on one.
   `web/src/lib/contracts.ts` re-exports both.
5. `scripts/contract-check.mjs`: call it, refusals included.
6. Go tests: who may call it, who may not.
7. `docs/api.md` or the feature's guide, and its row in `docs/security/route-authorization.md`.
8. For agents: `scripts/gen-mcp-tools.mjs`, and the tool count in `docs/mcp.md`.
9. Refresh the generated files.
