<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/cseed-logo-white.png">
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

[Install](docs/deploy/fresh-install.md) · [Docs](docs/README.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [Report a bug](https://github.com/cseed-org/officer-dashboard/issues/new?template=bug_report.yml)
</div>

The dashboard is where the officers of CSEED, a student club, run events, meetings, members, purchases and club money. It is one
Go server with a static Astro front end over one SQLite file, and runs on a Raspberry Pi or any 64-bit Linux host.

Officers sign in with Discord, and their teams decide what they may do. Builders and mentors of the Launchpad program sign in to
a separate portal.

## What is in it

| Page | What it is for |
| --- | --- |
| Home | A grid of widgets each officer arranges: calendar, figures, budget, own actions, club links, Cloudflare analytics |
| [Buildspace + Launchpad](docs/launchpad-cohorts.md) | Cohorts, projects, builders, mentors and weekly check-ins, [weekly programs](docs/programs.md), and the portal at `/launchpad` |
| Events | Plan events, link or publish them on [Luma](docs/integrations.md#luma) (Free or Plus), import guests, check-ins and surveys |
| [Calendar](docs/org-calendar.md) | Internal and External meetings, programs and Events, sent as Google Calendar invitations |
| Requests & Finance | Purchase requests, approvals, receipts, budgets and a [double-entry ledger](docs/accounting.md) |
| Design | Design requests on a board, with files, comments and approval |
| Analytics | Member growth, retention and attendance |
| Board/Officers | Officer profiles, teams and invitations |
| Members | Search, edit, export and sync the member database |
| External Contacts | Speakers and mentors, and the outreach to them |
| Settings | Accounts, [permissions](docs/roles-and-permissions.md), connections, tokens, backups and the audit log |
| [AI agents](docs/mcp.md) | Connect your own agent; it works as you, with your permissions |

> [!WARNING]
> Accounting reports are preparatory rollups, not tax filings. A CPA must review the setup before you keep real books in it.

## Install

Follow **[Fresh install](docs/deploy/fresh-install.md)**. It uses one tool, `scripts/setup`, on a 64-bit Linux host with Docker, and
sets up a Cloudflare Tunnel, sign-in and encrypted backups. To update a running server, see
[Update the dashboard](docs/deploy/updating.md). Don't pull an image and restart Compose by hand instead: that skips the
updater's backup and rollback.

## Develop

With Docker and Compose v2, from a clone of this repository:

```sh
docker compose -f compose.dev.yaml up -d --build --wait
```

Open <http://localhost:4340/login?key=local-docker-development-only> and choose a role. The sample data resets on every start of
the app. [Development](docs/development.md) covers the native setup, live front-end work and tests.

| Path | What |
| --- | --- |
| [server/](server/) | Go: the API, background jobs, migrations and deployment files |
| [web/](web/) | Astro pages with Preact islands, and the Playwright tests |
| [src/core/contracts.ts](src/core/contracts.ts) | The API contract, as zod schemas |
| [scripts/](scripts/) | Setup, updates, generators and checks |
| [docs/](docs/README.md) | The guides, [architecture](docs/architecture.md) and [decisions](docs/decisions.md) |

A [release](https://github.com/cseed-org/officer-dashboard/releases/latest) also carries the source as an archive without git
history. Moving to a newer version then means [downloading the newer archive](docs/releases.md#what-a-release-carries).

Read [CONTRIBUTING.md](CONTRIBUTING.md) before a pull request, and [SUPPORT.md](SUPPORT.md) for help. Report vulnerabilities
privately, as [SECURITY.md](SECURITY.md) describes.

## License

Code: Apache-2.0, see [LICENSE](LICENSE) and [NOTICE](NOTICE). The CSEED name and logo are not licensed; see
[TRADEMARKS.md](TRADEMARKS.md).
