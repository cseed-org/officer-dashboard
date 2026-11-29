# Deployment guides

For a new production server, follow [Fresh install](fresh-install.md): it leads
with `scripts/setup`, one tool that does most of the steps. For a running server,
use [Updates and recovery](upgrade-existing.md).

| Guide | When to use it |
| --- | --- |
| [Fresh install](fresh-install.md) | Install with `scripts/setup`, or by hand: sign-in, backups, start, verify |
| [What setup has been tested against](setup-testing.md) | How far `scripts/setup` has been tested, and what to check by hand |
| [Real-world tests](real-world-tests.md) | The checklist for trying `scripts/setup` on a real account |
| [Updates and recovery](upgrade-existing.md) | Apply approved updates, recover from failure, test restores, run setup on an existing install, move to another machine |
| [Cloudflare setup](cloudflare.md) | The manual reference for the tunnel, browser access, and agent or bot access |
| [Google Calendar setup](google-calendar.md) | Connect the organization's shared calendars |
| [Troubleshooting](troubleshooting.md) | Diagnose image, startup, login, or backup problems |
| [Other setups](other-setups.md) | Build your own image or run directly under systemd |
| [Deployment reference](../deployment.md) | Understand image verification, backup capacity, and Drive storage |
| [Configuration](../configuration.md) | Look up settings and secret-file requirements |

For a local trial with sample data, use [Development](../development.md).
