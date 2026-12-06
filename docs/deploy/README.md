# Deployment guides

> [!TIP]
> **New server or Raspberry Pi? Start at [Fresh install](fresh-install.md).** It
> leads with `scripts/setup`, one tool that does most of the steps: a short list
> of things to do by hand first, then
> [steps A to H](fresh-install.md#install-with-scriptssetup). The other guides on
> this page are for later, or for looking something up.

To update a running server, use [Update the dashboard](updating.md). For recovery, use
[Updates and recovery](upgrade-existing.md).

## Install

| Guide | When to use it |
| --- | --- |
| [Fresh install](fresh-install.md) | Install with `scripts/setup`, or by hand: sign-in, backups, start, verify |
| [What setup has been tested against](setup-testing.md) | How far `scripts/setup` has been tested, and what to check by hand |
| [Real-world tests](real-world-tests.md) | The checklist for trying `scripts/setup` on a real account |

## After the install

| Guide | When to use it |
| --- | --- |
| [Update the dashboard](updating.md) | Get a newer version onto a running install: see the version, approve, update now, automatic updates, failures |
| [Updates and recovery](upgrade-existing.md) | How the updater works in detail, recover from failure, test restores, run setup on an existing install, move to another machine |
| [Google setup](google.md) | Connect org and personal calendars, Drive and Shared Drive backups |
| [Troubleshooting](troubleshooting.md) | Diagnose image, startup, login, or backup problems |

## Reference and other setups

| Guide | When to use it |
| --- | --- |
| [Cloudflare setup](cloudflare.md) | The manual reference for the tunnel, browser access, and agent or bot access |
| [Other setups](other-setups.md) | Build your own image or run directly under systemd |
| [Deployment reference](../deployment.md) | Understand image verification, backup capacity, and Drive storage |
| [Configuration](../configuration.md) | Look up settings and secret-file requirements |

For a local trial with sample data, use [Development](../development.md).
