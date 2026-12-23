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
| Recover a server, test a restore, or move machines | [Updates and recovery](deploy/upgrade-existing.md) |
| Fix a deployment problem | [Troubleshooting](deploy/troubleshooting.md) |
| Look up a setting, default or secret file | [Configuration](configuration.md) |
| Set up Google: callbacks, calendars, Drive | [Google setup](deploy/google.md) |
| Set up Cloudflare by hand: tunnel, Access, agents | [Cloudflare setup](deploy/cloudflare.md) |
| Verify an image, size backups, set up Drive | [Deployment reference](deployment.md) |
| Build your own image, or run under systemd | [Other setups](deploy/other-setups.md) |

## Features

- [Organization calendar](org-calendar.md): meetings, invitations and Google sync.
- [Home calendar](calendar-widget.md): the widget and its feed.
- [Weekly programs](programs.md): recurring sessions and their exceptions.
- [Buildspace + Launchpad](launchpad-cohorts.md): cohorts, projects, builders, mentors, the portal and the Discord bot.
- [Accounting](accounting.md): the ledger, purchases and reports.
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
- [Releases](releases.md): for maintainers.

[Project overview](../README.md) · [Support](../SUPPORT.md) · [Security](../SECURITY.md)
