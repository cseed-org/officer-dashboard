# Documentation

> [!TIP]
> **Installing the dashboard on a server or a Raspberry Pi? Start at [Fresh install](deploy/fresh-install.md).** The
> normal route is one tool, `scripts/setup`: a short list of things to do by hand first, then
> [steps A to H](deploy/fresh-install.md#install-with-scriptssetup).

## Install and operate

| Task | Guide |
| --- | --- |
| **Install on a server or Raspberry Pi** | **[Fresh install](deploy/fresh-install.md)** |
| **Update a running server** | **[Update the dashboard](deploy/updating.md)** |
| Recover from an interrupted update, or move to another machine | [Updates and recovery](deploy/upgrade-existing.md) |
| **The server is lost, or its database must be replaced** | [Put a restored database on the host](deploy/backups.md#put-a-restored-database-on-the-host) |
| Restore a backup, test one, or change the schedule | [Backups](deploy/backups.md) |
| Fix a deployment problem | [Troubleshooting](deploy/troubleshooting.md) |
| Look up a setting, secret file, saved key or Discord message | [Configuration](configuration.md) |
| See what a `scripts/setup` command reads, writes and refuses | [`scripts/setup` reference](deploy/setup.md) |
| Set up Google: callbacks, calendars, Drive | [Google setup](deploy/google.md) |
| Set up Cloudflare by hand: tunnel, Access, agents | [Cloudflare setup](deploy/cloudflare.md) |
| Build your own image, or run under systemd | [Other setups](deploy/other-setups.md) |

## Features

- [Organization calendar](org-calendar.md): meetings, invitations and Google sync.
- [Home calendar](calendar-widget.md): the widget and its feed.
- [Meeting notes](meeting-notes.md): drafts, sharing, and what lands in an event's notes.
- [Weekly programs](programs.md): recurring sessions and their exceptions.
- [Buildspace + Launchpad](launchpad-cohorts.md): cohorts, projects, builders, mentors, the portal and the Discord bot.
- [Accounting](accounting.md): the ledger, purchases and reports.
- [Members](members.md): the Discord account on a member's page, merging two records of one member, and undoing it.
- [Integrations](integrations.md): CSV import, Luma, Google Drive, Discord, Cloudflare and service tokens.
- [MCP agents](mcp.md): connect an AI agent with your own permissions.
- [Rich text and live typing](live-typing.md): the Markdown editor and its live channel.

## Develop

- [Development](development.md): run it locally with sample data.
- [Contributing](../CONTRIBUTING.md): branches, pull requests and checks.
- [Architecture](architecture.md): the Go packages, the database and its rules.
- [Decisions](decisions.md): why this stack, and what would change it.
- [Front end](frontend.md): routes, preferences and the dev proxy.
- [API](api.md): endpoints and payloads.
- [Roles and permissions](roles-and-permissions.md) and the [route authorization matrix](security/route-authorization.md).
- [Operations tooling map](deploy/tooling-map.md): the tool, tests and dependencies of each setup, update, backup and restore job.
- [Releases and dependency updates](releases.md): releasing, checking an image, dependency updates and repository setup.

[Project overview](../README.md) · [Support](../SUPPORT.md) · [Security](../SECURITY.md)
