<a id="top"></a>
<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="web/public/images/cseed-logo-white.png">
    <img src="web/public/images/cseed-logo.png" alt="CSEED" width="160">
  </picture>
  <h1>CSEED Officer Dashboard</h1>
  <p>Events, people, purchases, and club finances in one place.</p>

[![CI](https://img.shields.io/github/actions/workflow/status/cseed-org/officer-dashboard/ci.yml?branch=main&label=CI)](https://github.com/cseed-org/officer-dashboard/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)
[![Go](https://img.shields.io/github/go-mod/go-version/cseed-org/officer-dashboard?filename=server%2Fgo.mod)](server/go.mod)
[![Node](https://img.shields.io/github/package-json/engines/cseed-org/officer-dashboard?logo=node.js)](package.json)
[![Astro](https://img.shields.io/github/package-json/dependency-version/cseed-org/officer-dashboard/astro?filename=web%2Fpackage.json&logo=astro)](web/package.json)
[![Release](https://img.shields.io/github/v/release/cseed-org/officer-dashboard)](https://github.com/cseed-org/officer-dashboard/releases)
[![Last commit](https://img.shields.io/github/last-commit/cseed-org/officer-dashboard)](https://github.com/cseed-org/officer-dashboard/commits/main)
[![PRs welcome](https://img.shields.io/badge/PRs-welcome-brightgreen)](CONTRIBUTING.md)

[Install](docs/deploy/fresh-install.md) · [Docs](docs/README.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [Report a bug](https://github.com/cseed-org/officer-dashboard/issues/new)
</div>

## Table of contents

[Features](#features) · [Architecture](#architecture) · [Quick start](#quick-start) · [Deploy](#deploy) · [Configuration](#configuration) · [Testing and checks](#testing-and-checks) · [Project layout](#project-layout) · [Documentation](#documentation) · [Contributing](#contributing) · [Security](#security) · [License](#license)

## Features

Discord sign-in with permissions granted to teams, plus explicit owner access; Launchpad builders and mentors sign in to a separate portal.

| Page | What you can do |
| --- | --- |
| Home | A grid of blocks: drag, resize (1×1 up to 4×2) and add widgets; see the Calendar widget, club activity and Cloudflare analytics connection states. |
| Officers / onboarding | Invite via Discord DM, complete profiles, manage subteams, choose calendar delivery. |
| Members | Search the local D1 mirror, edit member records, export CSV, and sync. |
| Events | Plan events, generate a Luma handoff kit, import registrations/check-ins and reflections, track metrics. |
| Calendar | One organization calendar (month, week, phone agenda) for Internal and External meetings, Weekly Programs and Events, with design/purchase deadlines and Buildspace check-ins as overlays; create meetings with invitees, recurrence, reminders or a tentative date range. See [organization calendar](docs/org-calendar.md). |
| Finance | Submit and review purchase requests, attach receipts, track budgets, and view double-entry financial reports. |
| External Contacts | Maintain contacts, track who has spoken for CSEED, and log outreach. |
| Design | See which upcoming events still need design, and track requests on a Kanban board (filters, My work) with assignments, comments, files, and approval. |
| Buildspace + Launchpad | Cohorts, builder register, mentor roster and auto-assign; builders and mentors get their own portal at `/launchpad`. |
| Officers / Settings | Manage access, tokens, audit history, preferences, automatic/manual time zones, club location defaults, and calendar connections. |
| AI agents | Connect your own agent (Claude Code, Claude, Cursor, ChatGPT) to `/mcp`; it signs in as you and works through one tool per API endpoint with your permissions. See [MCP agents](docs/mcp.md). |

> [!NOTE]
> Notion event links are placeholders; see the [integration status](docs/notion-integration.md).

[Back to top](#top)

## Architecture

```mermaid
flowchart LR
  Browser[Browser: Astro + Preact] --> API[Go API]
  API --> SQLite[(SQLite)]
  API <--> Discord[Discord OAuth]
  API --> Bot[Discord bot DMs / webhook]
  API <--> CF[Cloudflare D1 / Analytics]
  Luma[Luma CSV / survey CSV] --> API
  API --> Calendar[Google Calendar / email invites]
  API --> Receipts[Google Drive / local receipts]
```

The Go server serves the static front end and JSON API from one origin. SQLite is the primary database; D1 supplies the membership mirror. Run on a Raspberry Pi or a single container with encrypted off-box backups. See [architecture](docs/architecture.md). To deploy, follow [Fresh install](docs/deploy/fresh-install.md).

[Back to top](#top)

## Quick start

This runs the dashboard on your own computer with sample data, to try it or to develop it. To install it for real on a server or a Raspberry Pi, follow [Fresh install](docs/deploy/fresh-install.md) instead.

Clone the repository and enter it first:

```sh
git clone https://github.com/cseed-org/officer-dashboard.git
cd officer-dashboard
```

Without git, download `officer-dashboard-<version>.tar.gz` (or `.zip`) from the
[latest release](https://github.com/cseed-org/officer-dashboard/releases/latest) instead: the same
source, scripts, tests and docs without the screenshot folders, at a fraction of the size.
Unpack it and enter `officer-dashboard-<version>`. A package has no git history, so
[moving to a newer version](docs/releases.md#what-a-release-carries) means downloading the newer package.

For the Docker dev stack, install Docker with Compose v2 and run
`docker compose -f compose.dev.yaml up -d --build --wait`. Open
<http://localhost:4340/login?key=local-docker-development-only> and choose a role in **Developer mode**.
This resets sample data on every app start; stop with
`docker compose -f compose.dev.yaml down`. See [development](docs/development.md#run-it-in-docker).

For a local build, install Go matching [server/go.mod](server/go.mod) (minimum 1.26;
its `toolchain` directive selects the build toolchain), a C compiler for SQLite/cgo,
GNU Make, a POSIX shell, and Node 26 LTS (matching [.node-version](.node-version), `package.json` and CI). Use WSL on Windows;
the commands below use POSIX environment assignments. From the repository root:

```sh
(cd web && npm ci && npm run build)
cd server
make dev
```

Open <http://localhost:8090/auth/dev?as=coordinator> or <http://localhost:8090/auth/dev?as=officer> and press Continue.

> [!IMPORTANT]
> `make dev` resets the sample database at `server/data/dev.db`. The dev login requires both a `-tags dev` build and `DEV_AUTH=1`; production builds have no `/auth/dev` route. Test deployments can share keyed links instead: see `DEV_AUTH_KEY` in [docs/development.md](docs/development.md#developer-mode-on-a-test-deployment).

See [development](docs/development.md) for live front-end development, seeding, and Playwright.

[Back to top](#top)

## Deploy

> [!TIP]
> **Installing on a server or a Raspberry Pi? Start at [Fresh install](docs/deploy/fresh-install.md).** The normal route is one tool, `scripts/setup`: a short list of things to do by hand first, then [steps A to H](docs/deploy/fresh-install.md#install-with-scriptssetup). You do not need the summary below to install.

To run the dashboard for real, follow **[Fresh install](docs/deploy/fresh-install.md)**. This operator runbook assumes a 64-bit Linux host with Docker/Compose, buildx, Python 3.11+ and deployment credentials. The GHCR image is private; follow the [read-only registry login steps](docs/deploy/fresh-install.md#sign-in-to-the-private-image-registry) before pulling it. The runbook covers the published image, a Cloudflare Tunnel and Access sign-in, encrypted backups to Cloudflare D1 and Google Drive, and links to Google setup. Release images promote the exact CI-built digest to version tags and include verifiable provenance; see [deployment](docs/deployment.md#release-images-and-verification) for image tags and verification.

### Install and update at a glance

A summary for operators who already know the setup. Its **Install** line is the by-hand route; the guide above is the easier way in.

Runs on any 64-bit Linux host with Docker + Compose and git: VPS, home server or Raspberry Pi (`linux/amd64` and `linux/arm64`). Nothing depends on the developer's machine. Allow outgoing internet, including TCP/UDP port 7844 for the Cloudflare tunnel.

**Install:** run `git clone https://github.com/cseed-org/officer-dashboard.git && cd officer-dashboard/server/deploy`, then prepare `.env`, `dashboard.env`, `backup.env`, secret files and the approved digest in `prod-image.env` using [Fresh install](docs/deploy/fresh-install.md#5-prepare-the-deployment-files). The private image requires `docker login ghcr.io` with a `read:packages` token ([registry setup](docs/deploy/fresh-install.md#sign-in-to-the-private-image-registry)). Then run the commands below; use the migration command only for a brand-new database (restore an existing installation instead):

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml pull
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml run --rm --no-deps --entrypoint /bin/sh dashboard -c 'umask 077; exec /app/dashboard migrate'
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d
```

- **Update:** step by step in [Update the dashboard](docs/deploy/updating.md). In short: merge to `main` → CI builds, tests and attests the image → a maintainer approves it in GitHub **Actions > Approve production image** (environment `production`) → the installed `officer-dashboard-update.timer` resolves `:prod`, pulls its digest and restarts safely. Production uses published images; `git pull` only refreshes the checkout's deployment/Compose files. See [approval and timer setup](docs/deploy/fresh-install.md#github-approval-gate-repository-settings-requires-approval) and [update/rollback behavior](docs/deploy/upgrade-existing.md).
- **Manual alternative:** after backing up and updating `prod-image.env` to the approved digest, run `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml pull && docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d` from `server/deploy`; this bypasses the updater's backup and rollback safeguards, so prefer `systemctl start officer-dashboard-update.service` ([Update the dashboard](docs/deploy/updating.md)).
- **Local development:** from the repository root, `git pull` followed by `docker compose -f compose.dev.yaml up -d --build` rebuilds the local app ([development](docs/development.md#run-it-in-docker)).

[Back to top](#top)

## Configuration

| Variable | Purpose / default |
| --- | --- |
| `ADDR`, `DB_PATH` | Listen on `127.0.0.1:8090` (beyond loopback needs `APP_URL`); database `./data/dashboard.db`. |
| `APP_URL` | Public origin for OAuth, cookies, and notification links. |
| `DISCORD_CLIENT_ID`, `DISCORD_CLIENT_SECRET_FILE` | Discord OAuth Client ID and path to the secret file. |
| `BOOTSTRAP_OWNER_DISCORD_ID` | Provision the initial owner while no owner exists. |
| `DISCORD_BOT_TOKEN_FILE` | Path to the bot token for officer invitation DMs. |
| `DRIVE_ROOT_FOLDER_ID`, `DRIVE_QUOTA_BYTES` | Google Shared Drive file storage: the account is connected in **Settings** → **Google accounts** (`/settings#drive`); `GOOGLE_SERVICE_ACCOUNT_JSON_FILE` is the service-account alternative. |
| `RECEIPTS_DIR` | Local receipt storage alternative. |
| `CLOUDFLARE_API_TOKEN_FILE`, `CLOUDFLARE_ACCOUNT_ID`, `D1_DATABASE_ID` | Membership sync and analytics integration. |

Production keeps application settings in `dashboard.env`, backup settings in `backup.env`,
and secret values in separate mounted files. Pass both `.env` and `prod-image.env`
to every production Compose command.

All variables, aliases, defaults, and optional calendar settings: [configuration reference](docs/configuration.md).

[Back to top](#top)

## Testing and checks

Run from the repository root:

| Check | Command |
| --- | --- |
| Go vet and tests, including dev login | `cd server && make vet && make test` |
| Root script tests and docs links | `npm ci && npm run test:scripts && node scripts/check-doc-links.mjs` |
| API contracts | `npm ci && npm run contract-check` |
| Web build and types | `cd web && npm ci && npm run build && npm run check` |
| Playwright (local, seeded backend required) | `npm ci && cd web && npm ci && npx playwright install chromium && API_ORIGIN=http://localhost:8090 npm run test:e2e` |

[CI](.github/workflows/ci.yml) runs Go, contract, web, release-smoke and Compose browser checks on PRs and pushes to `main`. Run the local suite against Astro, then against the built Go-served site for CSP and production asset checks; see [Playwright setup](CONTRIBUTING.md#ui-changes). [Docs CI](.github/workflows/docs.yml) checks Markdown links. [Test details](docs/development.md).

[Back to top](#top)

## Project layout

| Path | Purpose |
| --- | --- |
| [server/](server/) | Go API, accounting engine, embedded SQLite migrations, deployment assets. |
| [web/](web/) | Static Astro + Preact UI, design references, Playwright tests. |
| [src/core/contracts.ts](src/core/contracts.ts) | Canonical zod API schemas; enums in `src/core/domain.ts`. |
| [web/src/lib/contracts.ts](web/src/lib/contracts.ts) | Front-end contract schemas. |
| [scripts/](scripts/) | Contract checks, MCP tool generation, script tests, documentation links and release tooling. |
| [docs/](docs/README.md) | Guides and API reference. |

The design follows [cseed.co](https://cseed.co): paper and ink, Playfair Display, Poppins, and Anonymous Pro.

[Back to top](#top)

## Documentation

Start at the [docs index](docs/README.md), including [API](docs/api.md), [permissions](docs/roles-and-permissions.md), [integrations](docs/integrations.md), and [accounting](docs/accounting.md).

> [!WARNING]
> Accounting reports are preparatory rollups, not complete tax filings. CPA review is required before keeping real books or preparing filings.

[Back to top](#top)

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md). For usage help, see [SUPPORT.md](SUPPORT.md).

[Back to top](#top)

## Security

Follow [SECURITY.md](SECURITY.md) to report vulnerabilities privately. Keep deployment credentials in protected secret files; see [configuration](docs/configuration.md#container-secret-files-and-isolation).

[Back to top](#top)

## License

Code: Apache-2.0. The CSEED name and logo are not licensed — see [TRADEMARKS.md](TRADEMARKS.md).
See [LICENSE](LICENSE) and [NOTICE](NOTICE).

[Back to top](#top)
