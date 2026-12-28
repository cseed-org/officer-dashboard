# Configuration

Every setting the dashboard and its backup service read, the secret files, the keys an owner saves in
the dashboard, and the Discord messages. To install, start with [Fresh install](deploy/fresh-install.md),
which says what to set and when. Other references: [`scripts/setup`](deploy/setup.md),
[backups](deploy/backups.md), [Google setup](deploy/google.md).

**Where settings go**

| File in `server/deploy/` | Holds | Template |
| --- | --- | --- |
| `.env` | what Compose reads | [`.env.example`](../server/deploy/.env.example) |
| `dashboard.env` | the dashboard's settings. Under systemd: `/etc/officer-dashboard/env` | [`dashboard.env.example`](../server/deploy/dashboard.env.example) |
| `backup.env` | the backup service's settings | [`backup.env.example`](../server/deploy/backup.env.example) |
| `prod-image.env` | the image pin, `DASHBOARD_IMAGE` | – |

Pass both `.env` and `prod-image.env` to every production Compose command. A command-line flag, where
shown, wins over its variable. Secrets go in [files](#container-secret-files-and-isolation), not in env
files.

## Compose settings (`server/deploy/.env`)

Read by `compose.cloudflare.yml`, not by the dashboard.

| Variable | Needed? | Default | Meaning |
| --- | --- | --- | --- |
| `APP_URL` | **required** | – | the public `https` address, no slash at the end. Passed to the dashboard; wins over `dashboard.env` |
| `TUNNEL_TOKEN_FILE` | **required** | – | host file with the Cloudflare Tunnel's token ([Cloudflare step 1](deploy/cloudflare.md#1-create-the-tunnel)) |
| `DASHBOARD_IMAGE` | **required** | empty | the approved image as `image@sha256:<digest>`, in `prod-image.env`. A moving tag is refused. The updater writes it after a new version is healthy |
| `COMPOSE_PROJECT_NAME` | optional | `officer-dashboard` | Compose project, which selects the data volume. Two installs on one host need different values here and in `TUNNEL_NET` |
| `TUNNEL_NET` | optional | `10.250.89` | first three numbers of the private network: subnet `.0/28`, containers `.8/29` (also `TRUSTED_PROXIES`), gateway `.1`. Change it if Compose says the pool overlaps |
| `CLOUDFLARE_SETUP_TOKEN_FILE` | optional | – | not read by Compose: the file `scripts/setup` takes its Cloudflare API token from ([preview](deploy/setup.md#preview)). Delete that file after setup |

Compose sets the dashboard's `APP_URL`, `ADDR` (`:8090`) and `TRUSTED_PROXIES` itself and ignores
values for them in `dashboard.env`. It also sets `BACKUP_REQUIRED=1`: the app then refuses to start
without a database instead of creating an empty one.

## Dashboard settings

### Core

| Variable (flag) | Needed? | Default | Meaning |
| --- | --- | --- | --- |
| `APP_URL` (`-app-url`) | **required** in production | `http://localhost:<port>` | public origin for OAuth redirects, links and cookies. Must be `https` (plain `http` only for localhost). The server refuses to start without it when it listens beyond loopback |
| `DISCORD_CLIENT_ID`, `DISCORD_CLIENT_SECRET` | **required** to sign in | – | the Discord app; redirect URI `${APP_URL}/auth/callback`. Without them the server starts but nobody can sign in |
| `BOOTSTRAP_OWNER_DISCORD_ID` | **required** on first start | – | the first owner's Discord user ID, 17 to 20 digits (anything else stops startup). Applied only while the dashboard has no owner |
| `BOOTSTRAP_OWNER_NAME` | optional | “Dashboard owner” | the first owner's display name |
| `ADDR` (`-addr`) | set for you | `127.0.0.1:8090` | listen address. `:8090` in the container |
| `DB_PATH` (`-db`) | set for you | `./data/dashboard.db` | the SQLite file. `/data/dashboard.db` in the container, `/var/lib/officer-dashboard/dashboard.db` under systemd |
| `TRUSTED_PROXIES` | set for you in Compose | loopback (`127.0.0.0/8`, `::1`) | comma-separated addresses or ranges of proxies whose `X-Forwarded-For` names the visitor, for rate limits, and whose `X-Forwarded-Proto: http` makes agent and service-token requests a 400. Set it when your proxy is not on the same machine's loopback. A malformed entry stops startup. A request a trusted proxy forwards with another host than `APP_URL`'s is logged once |
| `SETUP_DOCS_URL` | optional | this page | the documentation link in Settings → Install steps, for a fork |
| `CLOUDFLARE_ACCESS_TEAM_DOMAIN`, `CLOUDFLARE_ACCESS_AUD`, `CLOUDFLARE_ACCESS_SERVICE_AUD` | all three or none; [`scripts/setup apply`](deploy/setup.md#sign-in-sync-and-access-verification) writes them | unset | turn on verification of the assertion Cloudflare Access adds to each request. The team domain is a bare hostname (`team.cloudflareaccess.com`). `CLOUDFLARE_ACCESS_SERVICE_AUD` is the services application's audience, for `/api/ingest`, `/api/bot`, `/api/agent` and what is below them; other protected paths use `CLOUDFLARE_ACCESS_AUD`. OAuth discovery, registration, token and MCP paths and `/api/health` are exempt. Dashboard sessions and tokens are still required |
| `CLOUDFLARE_ACCESS_MODE` | optional | `enforce` | what happens to a request whose assertion does not verify: `enforce` refuses it (401), `report` logs it and lets it through, `off` ignores the three settings above. Any other value stops startup. See [Re-enable Access verification](deploy/updating.md#re-enable-access-verification) |

### Optional features

Each is off until set, unless its default says otherwise.

| Variable | Default | Meaning |
| --- | --- | --- |
| `GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET` | – | the Google client for the [org calendar](org-calendar.md) (callback `${APP_URL}/auth/org-google/callback`) and [Drive](integrations.md#files-in-a-google-shared-drive) (callback `${APP_URL}/auth/drive-google/callback`). Setup: [Google setup](deploy/google.md) |
| `TOKEN_SEALING_KEY` | – | seals stored Google tokens. Only as `TOKEN_SEALING_KEY_FILE`; a direct value stops startup. See [Token sealing key](#token-sealing-key) |
| `ORG_CALENDAR_PUSH` | on | `off` stops [live updates from Google](org-calendar.md#live-updates-from-google); changes then arrive with the five-minute pull. Also off when `APP_URL` isn't a public `https` address |
| `ORG_CALENDAR_PERSONAL_MODE` | off | `1` offers officers the [CSEED calendar](org-calendar.md#officer-delivery-modes) delivery mode. Leave it off until the [live check](org-calendar.md#operator-live-check-before-enabling) passes |
| `LIVE_TYPING` | on | `off` turns off [live typing](live-typing.md#live-typing); the editor works without it |
| `MEMBER_MERGING` | on | `off` stops officers from [merging two member records](members.md). Merges that were made can still be undone. One that is part of the way is still finished, so its other record can still be deleted after the restart. Any other value than `on` or `off` stops startup |
| `DOBBY_URL` | – | the address of [Dobby's page](integrations.md#dobbys-page), such as `https://dobby.example.org`: `https`, on the same domain as `APP_URL`, without a path. It adds **Dobby** to the menu. Needs the [token sealing key](#token-sealing-key). A wrong address, or none of that key, stops startup; an address on another domain is a warning in the log |
| `DRIVE_ROOT_FOLDER_ID` | – | the Shared Drive folder everything is filed under. Usually chosen in Settings → Google accounts → Google Drive; set here, it wins and Settings shows it read-only |
| `DRIVE_QUOTA_BYTES` | `100e9` (100 GB) | the storage the daily Drive check measures against; it alerts at 70 % |
| `GOOGLE_SERVICE_ACCOUNT_JSON` | – | a Google service-account key, used while no Google account is connected for Drive. Only as `GOOGLE_SERVICE_ACCOUNT_JSON_FILE`; a direct value stops startup. Needs `DRIVE_ROOT_FOLDER_ID` |
| `RECEIPTS_DIR` | – | receipts and design files on local disk instead of Drive, for a single machine. Not in a container: the files would be lost. Back the folder up yourself |
| `DISCORD_WEBHOOK_URL` | – | purchase notifications and operations alerts to a Discord channel; without it they only go to the log. See [Discord messages](#discord-messages) |
| `DISCORD_BOT_TOKEN` | – | officer invitations and the optional direct messages; without it, invites are links you copy |
| `LUMA_API_KEY`, `LUMA_WEBHOOK_SECRET` | – | Luma Plus. Normally saved in Settings → Luma ([keys saved in the dashboard](#keys-saved-in-the-dashboard)) |
| `SMTP_HOST`, `SMTP_FROM` | – | email delivery of Launchpad invites. Both are needed; without them invites are links you copy |
| `SMTP_PORT` | `587` | SMTP port (STARTTLS) |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | – | SMTP sign-in |
| `CLOUDFLARE_API_TOKEN`, `CLOUDFLARE_ACCOUNT_ID` | – | the membership mirror and member changes, and the analytics widgets. Backups don't use this token. **A token with D1 Edit reaches every D1 database in its account, the encrypted backups included:** its holder can change or delete them, though not read them. Keep the backup database and Worker in a Cloudflare account of their own; `scripts/setup verify` warns while the token reaches them |
| `CLOUDFLARE_ZONE_ID` | – | the domain the Traffic & security widget shows; without it that widget stays off. The other widgets cover the account |
| `D1_DATABASE_ID` | – | the existing membership D1 database, separate from backups; the dashboard does not create it. The mirror reads it. Editing, removing and deleting a member write to it and need a token with D1 Edit |
| `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_GROUP_ID` | – | the [sign-in sync](deploy/cloudflare.md#11-optional-let-the-dashboard-manage-officers), which keeps an Access group in step with officers' sign-in emails. Needs both plus `CLOUDFLARE_ACCOUNT_ID`; only some of them stops startup. The token is accepted only as a file and must not be `CLOUDFLARE_API_TOKEN` |
| `AGENT_SETTLEMENT_TOLERANCE_PERCENT`, `AGENT_SETTLEMENT_TOLERANCE_CENTS` | `10`, `2500` | the purchasing agent's hold ceiling: the larger of estimate × 1.10 and estimate + $25 |
| `STATIC_DIR` (`-static`) | the built-in front end | serve the front end from this folder. Only release builds (`embedweb`) have one built in |
| `STATIC_FALLBACK` (`-static-fallback`), `STATIC_FALLBACK_STATUS` (`-static-fallback-status`) | `404.html`, `404` | page and status for unknown non-API paths |

**File storage** (receipts and design files) is chosen on every upload, in this order:

1. the Google account connected in Settings → Google accounts → Google Drive, once a root folder is
   chosen;
2. the service account, with `DRIVE_ROOT_FOLDER_ID`;
3. `RECEIPTS_DIR`;
4. in a development build with `DEV_AUTH=1`, a `receipts/` folder beside the database.

Otherwise uploads answer 503 `not_configured`. A full or throttling Drive answers 507 `storage_quota`.
A file is always downloaded from the backend its row records. If that backend is no longer set up, the
download answers 503.

### Backups (encrypted D1 snapshots)

Read from `backup.env` by the backup container only; the dashboard never sees them. Schedule,
retention and restore: [Backups](deploy/backups.md).

| Variable | Default | Meaning |
| --- | --- | --- |
| `BACKUP_SINK_URL` | empty | `https` address of the backup Worker. Empty: the database is only in the local data volume |
| `BACKUP_BEARER_SECRET` | empty | the Worker's bearer secret, at least 32 bytes |
| `BACKUP_ACCESS_CLIENT_ID`, `BACKUP_ACCESS_CLIENT_SECRET` | empty | Access service token for the backup hostname, separate from the bots' one |
| `BACKUP_AGE_RECIPIENT` | empty | public age recipient. It decrypts nothing ([the private key](deploy/backups.md#the-private-key)) |
| `BACKUP_MEMBERSHIP_ACCOUNT_ID`, `BACKUP_MEMBERSHIP_DATABASE_ID` | empty | account and membership D1 database for the weekly SQL export |
| `BACKUP_MEMBERSHIP_API_TOKEN` | empty | account-scoped D1 Edit token. It can modify every D1 database in the account; never give it to the Worker |
| `DB_PATH` | `/data/dashboard.db` | the database to back up |
| `DISCORD_WEBHOOK_URL` | empty | backup alerts. Set separately from the dashboard's |
| `BACKUP_D1_SCHEDULE` | `daily` | first-run D1 schedule: `hourly`, `6h` or `daily` |
| `BACKUP_D1_UTC_HOUR` | `3` | first-run UTC hour (0 to 23) of the daily backup |
| `BACKUP_DRIVE_SCHEDULE` | `monthly` | first-run Drive schedule: `off`, `weekly` or `monthly` |

The last three only fill the saved schedule once. Change it later in Settings → Backups
([schedule](deploy/backups.md#schedule)).

### Backups (systemd)

Read by `scripts/backup` and its timer.

| Variable | Default | Meaning |
| --- | --- | --- |
| `BACKUP_DIR` | required absolute path | where backups are written. The unit sets `/var/lib/officer-dashboard/backups` |
| `DB_PATH` | `./data/dashboard.db` | SQLite source; set by the unit |
| `BACKUP_AGE_RECIPIENT` | required | public age recipient |
| `KEEP` | `30` | how many backups to keep |
| `BACKUP_REMOTE` | – | an executable that receives the encrypted `.age` path as its only argument |

### For callers of the dashboard

`CF_ACCESS_CLIENT_ID` and `CF_ACCESS_CLIENT_SECRET` are a Cloudflare Access service token
([Cloudflare step 5](deploy/cloudflare.md#5-create-a-service-token-for-bots)) for programs that *call*
the dashboard: the Discord bot adapter and `dashboard mcp-check`. Set both or neither. The server never
reads them, so they don't belong in `dashboard.env`.

### Development and test deployments

| Variable | Default | Meaning |
| --- | --- | --- |
| `DEV_AUTH` | – | `1` turns on the developer sign-in `/auth/dev`, in a `-tags dev` build only |
| `DEV_AUTH_KEY` | – | the key every developer sign-in then needs (`-tags dev` builds only). **Required, at least 16 characters, when `APP_URL` or the listen address is not loopback. Test deployments only**: it signs anyone in as any active non-owner account. See [development](development.md#developer-mode-on-a-test-deployment) |
| `CLOUDFLARE_API_URL` | – | `-tags dev` builds only: sends Cloudflare API calls to another address, such as the browser tests' stand-in |
| `API_ORIGIN` | `http://localhost:8090` | the web dev server's API backend. Must match the Go server's `APP_URL` exactly |
| `WEB_PORT` | `4340` | Playwright's dev-server port |
| `WEB_ORIGIN` | `http://localhost:${WEB_PORT}` | an existing UI for Playwright; setting it skips starting a dev server |
| `DOCKER_DEV_AUTH_KEY` | `local-docker-development-only` | Compose's value for `DEV_AUTH_KEY` and `E2E_DEV_AUTH_KEY` |
| `E2E_DEV_AUTH_KEY` | empty | Playwright's key for a keyed test deployment |
| `DEV_ALLOWED_HOSTS` | empty | comma-separated extra hostnames for the web dev server |
| `SHOTS` | – | screenshot capture in the browser tests ([frontend](frontend.md#check-and-test)) |
| `BENCH_LATENCY` | – | turns on the Go latency-report test |

`GO` and `VERSION` are Make overrides (defaults `go` and `git describe --always --dirty`). SQLite needs
`CGO_ENABLED=1`.

## Container secret files and isolation

| Directory on the host | Read by | Owner |
| --- | --- | --- |
| `secrets/app` | dashboard, read-only | 10001 |
| `secrets/app-managed` | dashboard, the only one it can write ([saved keys](#keys-saved-in-the-dashboard)) | 10001 |
| `secrets/backup` | backup service, read-only | 10001 |
| the file in `TUNNEL_TOKEN_FILE` | cloudflared, read-only | 65532 |

Files have mode 0400 and the three directories 0700. All are excluded from Git and the Docker build
context.

Put the file's container path in the env file as `<KEY>_FILE`, never the secret itself:

- **Dashboard:** `DISCORD_CLIENT_SECRET_FILE`, `DISCORD_WEBHOOK_URL_FILE`, `DISCORD_BOT_TOKEN_FILE`,
  `SMTP_USERNAME_FILE`, `SMTP_PASSWORD_FILE`, `GOOGLE_OAUTH_CLIENT_SECRET_FILE`,
  `TOKEN_SEALING_KEY_FILE`, `GOOGLE_SERVICE_ACCOUNT_JSON_FILE`, `CLOUDFLARE_API_TOKEN_FILE`,
  `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `LUMA_API_KEY_FILE`, `LUMA_WEBHOOK_SECRET_FILE` and
  `DEV_AUTH_KEY_FILE`.
- **Backup service:** `BACKUP_BEARER_SECRET_FILE`, `BACKUP_ACCESS_CLIENT_ID_FILE`,
  `BACKUP_ACCESS_CLIENT_SECRET_FILE`, `BACKUP_MEMBERSHIP_API_TOKEN_FILE` and
  `DISCORD_WEBHOOK_URL_FILE`. An off-box restore accepts the bearer and Access ones too.

A missing, empty or unreadable file stops startup, and so does a value given both directly and as
`_FILE`. For the two Luma keys it is only a warning. `TOKEN_SEALING_KEY`, `GOOGLE_SERVICE_ACCOUNT_JSON`
and `CLOUDFLARE_ACCESS_SYNC_TOKEN` are refused as direct values.

The containers' root filesystems are read-only, with `/data` and a small `/tmp` writable. Limits: dashboard
512 MB and 128 PIDs, backup 256 MB and 64 PIDs, cloudflared 128 MB and 64 PIDs. A kernel without the
memory cgroup (Raspberry Pi OS unless `cgroup_enable=memory` is set) ignores the memory limits.

The cloudflared image is pinned by tag and digest in `compose.cloudflare.yml`: change both together.

## Keys saved in the dashboard

An owner can paste these in **Settings** → **Connections** (the Luma key in **Settings** → **Luma**)
instead of editing host files:

| Connection | Replaces | File in `secrets/app-managed` |
| --- | --- | --- |
| Discord bot | `DISCORD_BOT_TOKEN_FILE` | `discord-bot-token` |
| Discord notifications | `DISCORD_WEBHOOK_URL_FILE` | `discord-webhook-url` |
| Google OAuth client | `GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET_FILE` | `google-oauth-client-id`, `google-oauth-client-secret` |
| Google service account | `GOOGLE_SERVICE_ACCOUNT_JSON_FILE`, `DRIVE_ROOT_FOLDER_ID` | `google-service-account-json`, `drive-root-folder-id` |
| Luma Plus | `LUMA_API_KEY_FILE` | `luma-api-key`, and `luma-webhook-secret` once the webhook is registered |

Settings takes only these five connections. The Discord sign-in secret, Cloudflare tokens, SMTP, backup
and tunnel keys are set on the host.

- **Storage.** Each value is one file, mode 0400, in the directory `MANAGED_SECRETS_DIR` names. Nothing
  is in the database, so **database backups do not contain these keys**. `scripts/setup export` carries
  them; after a restore without them, paste them again.
- **Precedence.** A saved file wins over the host's value, at once and at startup. **Remove** deletes it
  and the host value is used again. A saved file that cannot be read is reported at startup and ignored.
- **Tests.** Saving first tests the bot token, the webhook (posting nothing) and the service account
  key. An owner can **Save anyway** after a failed test, but not after a failed format check. The Google
  OAuth client is checked for format only; reconnect a Google account to confirm it.
- **Google client ID.** Google accepts a grant only from the client that issued it. A change of client
  ID is refused with the number of accounts it affects until the owner confirms; those accounts must
  then reconnect. The client secret can change without that, given a
  [token sealing key](#token-sealing-key).
- **The webhook on the host.** The backup service and `scripts/update` keep using the host's webhook
  files. Change those with [`scripts/setup`](deploy/setup.md#host-files).
- **Audit.** Each change is logged as `connection.updated` or `connection.cleared`, never with the value.

If the section is read-only, `secrets/app-managed` is missing or not writable. If only the Google OAuth client
cannot be changed, the [token sealing key](#token-sealing-key) is missing. For both, as root on the host:

```sh
<install-dir>/scripts/setup host --yes
cd <install-dir>/server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate dashboard
```

Run `host --yes` first: Docker refuses to start the dashboard while a directory it mounts is missing.

Without Docker, create a directory the service user owns with mode 0700, set `MANAGED_SECRETS_DIR` to it,
allow the unit to write it (`ReadWritePaths=`), and restart.

### Token sealing key

Stored Google tokens are sealed (AES-256-GCM) with a key derived from `secrets/app/token-sealing-key`: 32
random bytes in hex. `scripts/setup host --yes` generates the file once and never replaces it. **Keep it
with the [recovery kit](deploy/backups.md#what-to-keep-and-where) and never replace it yourself:** a
database restored without it keeps its Google sign-ins only until each is connected again.

The links of open [group invites](api.md#group-invites) are sealed with it too, so that they can be copied again.
Without the original key such a link still works for whoever has it, but the dashboard can't show it.

**Without the key,** tokens are sealed with the Google client secret instead. The dashboard then refuses
to change the Google OAuth client, and a client secret changed by hand leaves the tokens unreadable. At
the first start with the key, the dashboard moves every token it can open to it.

**When the key does not match the database,** for example after a restore on a machine where `host` made a
new one, the dashboard changes nothing. Settings → Connections shows the error, and Google connections,
changes of the client and `drive-backup` stop. Put the original key back, from `server/deploy`:

1. `mv secrets/app/token-sealing-key secrets/app/token-sealing-key.replaced`
2. Run `../../scripts/setup host --yes --secret token-sealing-key=FILE`, with the original value in
   `FILE`.
3. Recreate the dashboard container.

If the original key is lost, `docker compose … exec dashboard /app/dashboard accept-sealing-key` says how
many stored sign-ins the current key cannot open. Run it again with `--yes` to accept the current key,
recreate the container, and connect those accounts again.

**The key that signs officers in to [Dobby's page](integrations.md#dobbys-page) is derived from this one,** so it
is backed up and restored with it. With another token sealing key, Dobby refuses every sign-in until someone
runs `dobby setup dashboard` on Dobby's server.

## Discord messages

Settings → **Discord messages** (for people with **Manage connections**) lists every message the
dashboard and the host services send, each with a switch. Changes take effect at once and are audited as
`discord_message.updated`. Turning off a sensitive alert asks for confirmation.

| Group | Sent through | Default |
| --- | --- | --- |
| Dashboard channel: purchase updates and operations alerts | the dashboard's `DISCORD_WEBHOOK_URL` | on |
| Direct messages | `DISCORD_BOT_TOKEN` | officer invitations on, the other five off |
| Backup service, updater and backup Worker | their own webhooks on the host | on |

- **Send test** posts a labeled sample of a dashboard channel message, also of one that is off. The other groups have no such
  button; [two commands](architecture.md#testing-discord-delivery) test the senders. When a message is missing, see
  [Troubleshooting](deploy/troubleshooting.md#a-discord-message-is-missing).
- Nobody gets a direct message about a change they made. A muted alert is still logged, with
  `muted=true`.
- **Bot offline and back** is sent once when one of the [club's own bots](integrations.md#bots) has been silent for 15
  minutes, and once when it is back.
- If a setting cannot be read, the message's default applies, so alerts are still sent.
- The backup service and the updater read the settings without the dashboard running. The backup service
  passes the Worker's to it every minute, with a lease of 150 seconds, so a change takes up to a minute
  and an expired lease sends alerts again.
- One alert has no switch: the Worker always says when it removes [an unusual number of older
  snapshots](deploy/backups.md#alerts-from-the-backup-worker).

## Sessions and security headers

- A session ends 30 days after sign-in, however active the person is. Signing in again replaces the
  browser's previous session. Session cookies and service tokens are stored only as SHA-256 hashes.
- A write with a session cookie and a foreign `Origin` is refused (403), on top of `SameSite=Lax`.
- HTML pages get a `Content-Security-Policy` that allows this origin's scripts, the page's own inline
  scripts by hash, avatars from `cdn.discordapp.com`, and form posts to this origin, Discord and Google.
  Framing is refused. Only [Dobby's page](integrations.md#dobbys-page) and `/settings` may hold a frame, of
  `DOBBY_URL` and this origin, and only with `DOBBY_URL` set. Every other response gets `default-src 'none'`.
- Static files are served without a session outside `/api/` and `/auth/`: the pages are shells, and the
  API protects the data.

## Club location and time zones

These are in the database, not in environment variables. Officers with **Organization settings** set the
club's location and default time zone (initially Seattle, `America/Los_Angeles`) and the club links in
Settings. Each officer chooses the club default, their device's zone (Automatic), or a fixed zone.

Instants are stored in UTC and shown in the person's zone; a change of zone never moves an event. Date-only
deadlines and accounting dates keep their date. CSV imports read times without an offset in the club's
zone.
