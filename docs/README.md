# Documentation

> [!TIP]
> **Installing the dashboard on a server or a Raspberry Pi? Start at
> [Fresh install](deploy/fresh-install.md).** The normal route is one tool,
> `scripts/setup`: a short list of things to do by hand first, then
> [steps A to H](deploy/fresh-install.md#install-with-scriptssetup).

## Get started

| Task | Guide |
| --- | --- |
| **Install on a new server or Raspberry Pi** | **[Fresh install](deploy/fresh-install.md)** |
| Run locally with sample data, edit the app, or run checks | [Development](development.md) |
| **Update a running server to a newer version** | **[Update the dashboard](deploy/updating.md)** |
| Recover from an interrupted update, or move to another machine | [Updates and recovery](deploy/upgrade-existing.md) |
| **The server is lost, or its database must be replaced** | [Put a restored database on the host](deploy/backups.md#put-a-restored-database-on-the-host) |
| Restore a backup, or test one | [Backups](deploy/backups.md#monthly-restore-drill) |
| Fix a deployment problem | [Troubleshooting](deploy/troubleshooting.md) |
| Contribute a change | [Contributing](../CONTRIBUTING.md) |

## Configure and operate

- [Configuration](configuration.md): settings, defaults, secret files, saved keys, and Discord messages.
- [`scripts/setup` reference](deploy/setup.md): what each command reads, writes, and refuses.
- [Backups](deploy/backups.md): schedule, retention, the Drive copy, restore drill, and the backup Worker.
- [Google setup](deploy/google.md): the OAuth client, org calendar, and Drive.
- [Cloudflare setup](deploy/cloudflare.md): the manual reference for the tunnel, browser access, and agent or bot access.
- [Other setups](deploy/other-setups.md): build your own image or run directly under systemd.
- [Roles and permissions](roles-and-permissions.md): account access, ownership, and recovery.
- [Route authorization](security/route-authorization.md): server access controls.
- [Integrations](integrations.md): Discord, Cloudflare, Luma imports, Google Drive, and Calendar.
- [MCP agents](mcp.md): connect an AI agent with your dashboard permissions.
- [Notion integration](notion-integration.md): current placeholder behavior and limitations.

## Use and understand features

- [Organization calendar](org-calendar.md) and [Home calendar widget](calendar-widget.md).
- [Weekly programs](programs.md): recurring sessions and schedule exceptions.
- [Buildspace + Launchpad](buildspace.md): projects, builders, activity, and Discord ingestion.
- [Launchpad cohorts](launchpad-cohorts.md): invitations, builder and mentor portals, and assignments.
- [Purchase deadlines](purchase-deadlines.md): needed-by dates and calendar visibility.
- [Accounting](accounting.md): purchases, ledger entries, and financial reports.

## Technical reference

- [Architecture](architecture.md): Go packages, SQLite, authentication, and data flow.
- [Frontend](frontend.md): routes, preferences, development proxy, and UI layout.
- [API](api.md): endpoints and payloads.
- [Rich text and live typing](live-typing.md): the Markdown editor and the live typing channel.
- [Releases and dependency updates](releases.md): releasing, image checks, dependency updates, and repository setup.

[Project overview](../README.md) · [Support](../SUPPORT.md) · [Security](../SECURITY.md)
