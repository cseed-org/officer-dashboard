# Configuration

Every setting the dashboard reads, with whether you need it and its default. To deploy, start with
[Fresh install](deploy/fresh-install.md); it tells you which of these to set and
when. Configure the required core and backup settings first. Google services,
notifications, analytics, and membership sync are enabled separately as needed.

**Where settings go.** With Docker, the dashboard's settings go in `server/deploy/dashboard.env`
(copy [`dashboard.env.example`](../server/deploy/dashboard.env.example)), and compose's own
settings in `server/deploy/.env` (copy [`.env.example`](../server/deploy/.env.example)).
Backup-only settings belong in `backup.env` (copy
[`backup.env.example`](../server/deploy/backup.env.example)); the image pin belongs
in `prod-image.env`. Pass both `.env` and `prod-image.env` to production Compose commands. Under
systemd, the dashboard's settings go in `/etc/officer-dashboard/env`. Command-line flags, where
shown, override the variable.

## Compose settings (`server/deploy/.env`)

Read by `compose.cloudflare.yml`, not by the dashboard.

| Variable | Needed? | Default | Meaning |
| --- | --- | --- | --- |
| `APP_URL` | **required** | – | the public `https` address, no slash at the end. Passed to the dashboard; wins over `dashboard.env` |
| `TUNNEL_TOKEN_FILE` | **required** | – | host file containing the Cloudflare Tunnel's token ([Cloudflare step 1](deploy/cloudflare.md#1-create-the-tunnel)) |
| `DASHBOARD_IMAGE` | **required** | empty | approved immutable image reference in `prod-image.env`; local tags belong in the separate development stack |
| `COMPOSE_PROJECT_NAME` | optional | `officer-dashboard` | Compose resource namespace; use a distinct name and a distinct `TUNNEL_NET` for each install sharing a host |
| `TUNNEL_NET` | optional | `10.250.89` | first three numbers of the private network between the two containers: subnet `.0/28`, containers `.8/29` (also the dashboard's `TRUSTED_PROXIES`), gateway `.1`. Change it if compose says the pool overlaps |

Compose also sets the dashboard's `APP_URL`, `ADDR` (`:8090`) and `TRUSTED_PROXIES`
(`${TUNNEL_NET}.8/29`) itself; values for them in `dashboard.env` are ignored.

## Dashboard settings

### Core

| Variable (flag) | Needed? | Default | Meaning |
| --- | --- | --- | --- |
| `APP_URL` (`-app-url`) | **required** in production | `http://localhost:<port>` | public origin, used for OAuth redirects, links and cookies. Must be `https` (plain `http` only for localhost), or the server refuses to start. Listening beyond loopback without it also refuses to start |
| `DISCORD_CLIENT_ID`, `DISCORD_CLIENT_SECRET` | **required** to sign in | – | the Discord app; redirect URI `${APP_URL}/auth/callback`. Without them the server starts but nobody can sign in |
| `BOOTSTRAP_OWNER_DISCORD_ID` | **required** on first start | – | the first owner's Discord user ID, 17 to 20 digits (anything else stops startup). Applied only while the dashboard has no owner |
| `BOOTSTRAP_OWNER_NAME` | optional | “Dashboard owner” | the first owner's display name; an existing name is kept if blank |
| `BOOTSTRAP_DIRECTOR_DISCORD_ID` | deprecated | – | old name for `BOOTSTRAP_OWNER_DISCORD_ID`, which wins |
| `ADDR` (`-addr`) | set for you | `127.0.0.1:8090` | listen address. The container sets `:8090`, the systemd unit `127.0.0.1:8090` |
| `SETUP_DOCS_URL` | optional | CSEED repository configuration guide | Settings → Install steps documentation link; override for your own documentation |
| `DB_PATH` (`-db`) | set for you | `./data/dashboard.db` | the SQLite file (its folder is created); resolved to an absolute path and logged at server startup. The container sets `/data/dashboard.db`, the systemd unit `/var/lib/officer-dashboard/dashboard.db` |
| `TRUSTED_PROXIES` | set for you in compose | loopback (`127.0.0.0/8`, `::1`) | comma-separated addresses or ranges of reverse proxies whose `X-Forwarded-For` names the visitor, for per-visitor rate limits. Read right to left, skipping trusted hops, so a visitor can't fake it. A malformed entry stops startup. Set it when your proxy is not on the same machine's loopback (a Docker network, for example `172.16.0.0/12`). A request a trusted proxy forwards with a host other than `APP_URL`'s is logged once as a warning |
| `CLOUDFLARE_ACCESS_TEAM_DOMAIN`, `CLOUDFLARE_ACCESS_AUD`, `CLOUDFLARE_ACCESS_SERVICE_AUD` | written by `scripts/setup apply`; set all three together | unset | enables Cloudflare Access RS256 assertion verification on browser/API paths. [`scripts/setup apply`](#setup-apply-scriptssetup-apply) writes all three once the Officer Dashboard application and its services application exist (team domain from the Zero Trust organization, audiences from the two applications), and keeps values that are already set. Use the bare team hostname (`team.cloudflareaccess.com`) and the browser application audience in `CLOUDFLARE_ACCESS_AUD`. Set `CLOUDFLARE_ACCESS_SERVICE_AUD` to the separate service application audience for `/api/ingest`, `/api/agent` and their descendants; other protected paths use the browser audience. Missing, invalid, expired or wrong-audience assertions return 401 in `enforce` mode (see `CLOUDFLARE_ACCESS_MODE`). Team HTTPS signing keys are cached; redirects and token-provided key URLs are refused. OAuth discovery, registration, token and MCP paths retain their own authentication; `/api/health` stays open for probes. Dashboard sessions and service/OAuth tokens remain required. Assertions for one application cannot authorize the other route group. Existing installations enabling verification must add the service audience before restarting; partial configuration refuses startup. Live ingress and Access policy were not verified |
| `CLOUDFLARE_ACCESS_MODE` | optional; `scripts/setup apply` writes `report` when it turns verification on | `enforce` | what the dashboard does with an assertion that does not verify, once the three settings above are set. `enforce` refuses the request (401). `report` verifies and logs every refusal as `enforce` would, with `mode=report`, but lets the request through; sign-in emails are still captured from assertions that do verify. `off` ignores the three settings even when they are set, so `scripts/setup apply` writing them back cannot turn verification on. Any other value stops startup. Setup never changes a mode that is set, and `scripts/setup verify` reports it. The startup log states the mode. To turn verification on safely, see [Re-enable Access verification](deploy/updating.md#re-enable-access-verification) |

### Optional features

Each is off until set; the log says "not configured" at startup for each one that is off.

| Variable | Default | Meaning |
| --- | --- | --- |
| `GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET` | – | Google sign-in for the org calendar (callback `${APP_URL}/auth/org-google/callback`), set up in [Google setup](deploy/google.md); and the Google account the dashboard stores files as (callback `${APP_URL}/auth/drive-google/callback`, connected by an owner in Settings → Google accounts → Google Drive; see [Integrations](integrations.md#files-in-a-google-shared-drive)). On an install without `TOKEN_SEALING_KEY` the secret also seals stored Google tokens, so it cannot be changed without every Google connection being made again |
| `LIVE_TYPING` | on | `off` turns off [live typing](live-typing.md#live-typing): `/api/live` answers 404 and the rich text editor works without it |
| `ORG_CALENDAR_PUSH` | on | `off` stops the org calendar's [live updates from Google](org-calendar.md#live-updates-from-google): no push channels are opened, and changes made in Google arrive with the five-minute pull. They are also off whenever `APP_URL` isn't a public `https` address |
| `ORG_CALENDAR_PERSONAL_MODE` | off | `1` offers officers the [CSEED calendar](org-calendar.md#officer-delivery-modes) delivery mode. Leave it off until the [live check](org-calendar.md#operator-live-check-before-enabling) passes |
| `TOKEN_SEALING_KEY` | – | the key stored Google tokens are sealed with: 32 random bytes in hex, as a file (`TOKEN_SEALING_KEY_FILE=/run/secrets/app/token-sealing-key`). `scripts/setup host` generates it once and never replaces it; see [Token sealing key](#token-sealing-key). Without it the Google OAuth client cannot be changed in Settings → Connections |
| `DRIVE_ROOT_FOLDER_ID` | – | the Shared Drive folder the dashboard files everything under. Usually chosen in Settings → Google accounts → Google Drive (`/settings#drive`) instead; when set here it wins and Settings shows it read-only |
| `DRIVE_QUOTA_BYTES` | `100e9` (100 GB) | the storage the daily Drive check measures usage against; owners get a Discord alert (through `DISCORD_WEBHOOK_URL`, else the log) at 70 %. A plain byte count or `e` notation |
| `GOOGLE_SERVICE_ACCOUNT_JSON` | – | the alternative to a connected account: a Google service-account key, accepted **only** as `GOOGLE_SERVICE_ACCOUNT_JSON_FILE` (a path to the key file). A direct value stops startup. It needs `DRIVE_ROOT_FOLDER_ID`, and is used only while no account is connected in Settings → Google accounts → Google Drive (`/settings#drive`) |
| `GOOGLE_DRIVE_FOLDER_ID` | – | old name for `DRIVE_ROOT_FOLDER_ID`, which wins |
| `RECEIPTS_DIR` | – | receipts and design files on local disk instead of Drive, for a single machine (not in a container: the files would be lost). Back the folder up yourself. With no file storage, uploads answer 503 |
| `DISCORD_WEBHOOK_URL` | – | purchase and other notifications to a Discord channel; without it they only go to the log. People with **Manage connections** choose which channel messages are sent in Settings → Discord messages; turning off sensitive alerts asks for confirmation. See [Discord messages](#discord-messages) |
| `DISCORD_BOT_TOKEN` | – | officer invitation DMs, plus the optional DMs turned on in Settings → Discord messages (all off by default); without it, invites are links you copy |
| `SMTP_HOST`, `SMTP_FROM` | – | email delivery of Launchpad invites. Both are needed; without them invites are copyable links. The org calendar doesn't need SMTP: Google sends its invites |
| `SMTP_PORT` | `587` | SMTP port (STARTTLS) |
| `SMTP_USERNAME`, `SMTP_PASSWORD` | – | SMTP sign-in |
| `CLOUDFLARE_API_TOKEN`, `CLOUDFLARE_ACCOUNT_ID` | – | the membership mirror and analytics widgets, from Cloudflare's API. Only for these widgets: backups don't use them. A token with D1 Edit reaches **every** D1 database in its account, the encrypted backups included: whoever holds it can change or delete them, though not read them. The fix is to keep the backup database and Worker in a Cloudflare account of their own; `scripts/setup verify` warns while this token reaches the backup database |
| `CLOUDFLARE_ZONE_ID` | – | limits analytics to one domain |
| `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_GROUP_ID` | – | the officer Cloudflare Access sync: the dashboard keeps its own Access group (by ID) in step with officers' Cloudflare sign-in emails ([setup](deploy/cloudflare.md#11-optional-let-the-dashboard-manage-officers)). `scripts/setup apply --access-sync-token-file FILE` creates the group, installs the token as `secrets/app/cloudflare-access-sync-token` and writes both with `CLOUDFLARE_ACCOUNT_ID`, all three together. Needs both plus `CLOUDFLARE_ACCOUNT_ID`; setting only some of them stops startup, and `CLOUDFLARE_ACCOUNT_ID` alone never turns it on. The token (Access: Groups Edit, plus a permission that can revoke sessions if you want them ended) is accepted **only** as a file, never shared with `CLOUDFLARE_API_TOKEN`, never logged, and not in backups (they hold the database only) |
| `D1_DATABASE_ID` | – | the existing membership D1 database, separate from backups. Sync reads it; member edits by officers with **Edit officers** update its `People` rows, and removing a member deletes their `People` and `Membership_submissions` rows. The dashboard does not create this database. Use a token with D1 Edit permission when enabling member edits |
| `AGENT_SETTLEMENT_TOLERANCE_PERCENT`, `AGENT_SETTLEMENT_TOLERANCE_CENTS` | `10`, `2500` | the purchasing agent's hold ceiling: the larger of estimate × 1.10 and estimate + $25 |
| `STATIC_DIR` (`-static`) | the built-in front end | serve the front end from this folder instead. Only release builds (`embedweb`, as in the image) have one built in |
| `STATIC_FALLBACK` (`-static-fallback`), `STATIC_FALLBACK_STATUS` (`-static-fallback-status`) | `404.html`, `404` | page for unknown non-API paths. An alternative single-page front end can set `200.html`, `200` |

File storage (receipts and design files) is chosen on every upload, in this order:

1. the Google account connected in Settings → Google accounts → Google Drive (`/settings#drive`, **Manage
   connections**), once a root folder is chosen (there, or `DRIVE_ROOT_FOLDER_ID`);
2. the service account (`GOOGLE_SERVICE_ACCOUNT_JSON_FILE` plus `DRIVE_ROOT_FOLDER_ID`);
3. `RECEIPTS_DIR`;
4. in a development build with `DEV_AUTH=1`, a `receipts/` folder beside the database.

Otherwise uploads answer 503 `not_configured` ("Google Drive is not connected"), and after
Google revokes the connected account's access, 503 asking someone with **Manage connections**
to reconnect it. Downloads of Drive files say the same. A full or
throttling Drive answers 507 `storage_quota`. A file is always downloaded from the backend
its row records, also after new files go to another one; if that backend is no longer set up,
the download answers 503 rather than being looked up in the wrong place, and
404 when a Drive that is still set up doesn't have the file.

### Backups (encrypted D1 snapshots)

Read by the separate backup container and the static `dashboard-backup` command, from `backup.env`. The app does not receive these credentials. `backup.py` is an off-box restore client only. Without `BACKUP_SINK_URL`, only the
local data volume stores the database. Set all backup credentials before enabling.

| Variable | Default | Meaning |
| --- | --- | --- |
| `BACKUP_SINK_URL` | empty | HTTPS URL of the dedicated D1 backup Worker; enables scheduled encrypted backups |
| `BACKUP_BEARER_SECRET` | empty | same bearer secret configured on the sink Worker; at least 32 bytes |
| `BACKUP_ACCESS_CLIENT_ID`, `BACKUP_ACCESS_CLIENT_SECRET` | empty | Access service token for the backup hostname, separate from dashboard callers |
| `BACKUP_AGE_RECIPIENT` | empty | public age recipient; private identity remains offline |
| `BACKUP_MEMBERSHIP_ACCOUNT_ID`, `BACKUP_MEMBERSHIP_DATABASE_ID` | empty | account and membership D1 database for weekly SQL export |
| `BACKUP_MEMBERSHIP_API_TOKEN` | empty | account-scoped D1 Edit token; can modify all account D1 databases, never given to the sink |
| `DB_PATH` | `/data/dashboard.db` | database read by the backup helper; Compose gives app and backup the same path and volume |
| `DISCORD_WEBHOOK_URL` | empty | backup failure alerts; configure separately in `backup.env` (normally via `_FILE`) |
| `BACKUP_D1_SCHEDULE` | `daily` | first-run Cloudflare D1 schedule: `hourly`, `6h` or `daily` (see below) |
| `BACKUP_D1_UTC_HOUR` | `3` | first-run UTC hour (0 to 23) of the daily D1 backup; only used by `daily` |
| `BACKUP_DRIVE_SCHEDULE` | `monthly` | first-run Google Drive schedule: `off`, `weekly` or `monthly` |

#### Backup schedule

By default the backup service backs up to Cloudflare D1 once a day at 03:00 UTC and
publishes a Google Drive copy once a month. `hourly` backs up at the start of every
UTC hour and `6h` at 00:00, 06:00, 12:00 and 18:00 UTC; `BACKUP_D1_UTC_HOUR` moves
the daily run. `weekly` publishes the Drive copy once per ISO week, and `off` stops
new Drive copies. A failed backup is retried at the start of the next hour, whatever
the schedule. When the backup is stored but the work after it fails (the daily promotion
or the weekly membership export), only that work is retried, every hour until the next
backup. A restart in between drops that retry and leaves the work to the next scheduled
backup. A change from `hourly` or `6h` to `daily` in between drops the daily promotion for
good: that UTC day can end without a daily snapshot, and its hourly ones are deleted after
48 hours. A backup service that starts (or is recreated) after missing its current slot
backs up at once.

The schedule lives in the dashboard database (table `backup_settings`, created empty
by migration 0049). The three variables above only **seed** it: the first time the
backup service finds the table empty it fills it from `backup.env`, using the
defaults for any variable that is unset. After that the variables are ignored, and
only `PUT /api/settings/backups` ([API](api.md#backup-schedules)) changes the
schedule; the dashboard's Settings page will offer the same choice. So an install
that backed up hourly before 0.19.0 backs up daily after it, unless
`BACKUP_D1_SCHEDULE=hourly` is in `backup.env` before the update
([the 0.19.0 steps](deploy/updating.md#one-time-steps-after-updating-to-0190)). An
invalid value stops the backup service with an error that names the variable.

`scripts/setup verify` asks the running backup service for its schedule and allows
the **last backup** to be one interval plus two hours old: 3 hours for `hourly`, 8
hours for `6h`, 26 hours for `daily`. When the backup service is not running, or runs
an image from before 0.19.0, it cannot report a schedule, and **last backup** is
`could not check`, as it is when `docker compose ps` fails. Only when verify is given
no schedule and no error for it (`dashboard setup verify` run by itself, or a
`scripts/setup` from before 0.19.0) does it use the seed values in `backup.env` instead.

#### Retention in the backup Worker

From revision 5 the Worker keeps, per kind of snapshot:

- **daily:** the newest 30, plus the first snapshot of each of the 12 most recent
  calendar months (UTC), so about a year of monthly recovery points. With the
  `hourly` or `6h` schedule, the first snapshot of each UTC day is promoted from
  hourly to daily.
- **hourly:** with the `hourly` or `6h` schedule, the newest 48 (24 under storage
  pressure, with an alert). With the `daily` schedule, hourly snapshots are only the
  ones taken outside the schedule, such as the updater's pre-update snapshot and a
  hand-run `backup`; each is deleted once it is older than 48 hours, unless it is the
  newest hourly snapshot and no daily snapshot is newer.
- **d1-weekly** (the membership export): the newest 4.

A Worker older than revision 5 still accepts uploads, but keeps only the newest 30
daily snapshots (no monthly points) and does not expire old hourly ones by age.

Each scheduled run also asks the Worker its revision (`GET /version`, given at most 10
seconds). When the Worker reports a revision below the one the backup service needs,
it alerts through `DISCORD_WEBHOOK_URL`, once for each pair of revisions (recorded in
`.sink-revision-alert` beside the database). Its own row, **Backup Worker needs
redeploy** in [Discord messages](#discord-messages), controls this alert, so muting
**Backup operation failed** does not hide it. From 0.19.0 that is revision 5, so a
Worker deployed before 0.19.0 alerts once after the update, and `scripts/setup verify`
keeps reporting it until the Worker is redeployed
([the 0.19.0 steps](deploy/updating.md#one-time-steps-after-updating-to-0190)). A
Worker from before the endpoint (which answers 404) counts as revision 1, so it alerts
once too. The check never stops a backup.

From revision 3 the backup Worker sends its own Discord alerts, when it holds the
`DISCORD_WEBHOOK_URL` secret (`scripts/setup apply` sets it from
`secrets/backup/discord-webhook-url`; without it the Worker sends none):

- **A snapshot is read:** "Backup snapshot read", with the snapshot ID, kind and
  creation time, each time the first chunk of a committed snapshot is downloaded. A
  restore drill therefore sends one.
- **A request reaches the Worker with a missing or wrong bearer:** at most one alert
  per five minutes, with a count of such requests.
- **A prune deletes more than three snapshots:** ordinary pruning moves the hourly,
  daily, monthly and membership-export windows on by at most one each, and rarely all
  four at once (which alerts). More means a bulk deletion, or a growing database pushing old copies out
  of the storage budget.

Each alert gives the time and the caller's country and network number (ASN), never a
full IP address, header or URL. Nothing else alerts: listing snapshots, `/usage`,
`/version` and uploads are silent. A request without the backup service token is
stopped by Cloudflare Access before it reaches the Worker, so it never alerts; it shows
only in Cloudflare's Access authentication logs in Zero Trust.

The same ciphertext also goes to Google Drive, on the Drive schedule: with the first
backup of each month (or ISO week) the sidecar publishes `dashboard-<YYYY-MM>.db.gz.age`
(or `dashboard-<YYYY>-W<ww>.db.gz.age`) plus a sha256 manifest to `drive-outbox/` beside
the database, and the dashboard uploads it to `Backups/monthly` (or `Backups/weekly`)
using the app's Drive connection, keeping the newest 12 copies in that folder and alerting
on failed uploads. `drive-backup-stuck` fires only for snapshots older than 36 hours
that remain queued because Drive is disconnected or the current pass's upload failed.
An old snapshot that uploads successfully does not trigger it, even if retention fails
and the pair stays in the outbox for retry; retention failures have their own alert.
A snapshot damaged in the outbox is alerted and set aside as `.rejected`, rather than
reported as stuck; the next scheduled backup publishes a replacement, once per month (or week).
Retention looks only at the folder of the current schedule:
copies in `Backups/daily` (written before 0.19.0) and in the folder of a schedule no
longer chosen are never deleted; remove them by hand in Drive when you no longer want
them. `dashboard drive-backup list` and `dashboard drive-backup restore` (both take
`--kind daily|weekly|monthly`, by default the saved schedule) fetch a verified copy back,
still ciphertext; `backup.py restore --input <file>` decrypts it offline with the age
identity. The uploader reuses the Drive sign-in and `DB_PATH`.

The image uses BusyBox musl with static dashboard and backup binaries. SQLite, gzip and age encryption are compiled into `dashboard-backup`; Python, an age executable and Debian packages are not shipped. The off-box restore workstation still needs Python 3 and age.
See [fresh install](deploy/fresh-install.md) and [upgrade/restore](deploy/upgrade-existing.md).
Missing DB with backups enabled stops startup after downloading ciphertext for off-box recovery.
`DB_PATH` defaults to `/data/dashboard.db`; `backup.py restore` and `backup.py download` do not
use it. Restore refuses to overwrite an existing output.
Compose requires `DASHBOARD_IMAGE` pinned to an approved digest in `prod-image.env`; the host
updater writes that pin after health succeeds. `DASHBOARD_TAG` is no longer consumed.
### Backups (systemd)

Read by `scripts/backup` and its timer.

| Variable | Default | Meaning |
| --- | --- | --- |
| `BACKUP_DIR` | required absolute path | where backups are written (the unit sets `/var/lib/officer-dashboard/backups`) |
| `DB_PATH` | `./data/dashboard.db` | SQLite source; the unit sets `/var/lib/officer-dashboard/dashboard.db` |
| `BACKUP_AGE_RECIPIENT` | required | public age recipient used to encrypt each backup; keep the private identity off-host |
| `KEEP` | `30` | how many backups to keep |
| `BACKUP_REMOTE` | – | an executable hook receiving the encrypted `.age` path as its single argument |

### For callers of the dashboard

`CF_ACCESS_CLIENT_ID` and `CF_ACCESS_CLIENT_SECRET` are a Cloudflare Access service token
([Cloudflare step 5](deploy/cloudflare.md#5-create-a-service-token-for-bots)) for programs that
*call* the dashboard: the Discord bot adapter, and `dashboard mcp-check`, which then also checks
that service calls pass Access. Set both or neither. The dashboard server never reads them, so they
don't belong in `dashboard.env`.

### Development and test deployments

| Variable | Default | Meaning |
| --- | --- | --- |
| `DEV_AUTH` | – | `1` turns on the developer sign-in `/auth/dev`, in a `-tags dev` build only (a release build logs that it ignores it) |
| `CLOUDFLARE_API_URL` | – | `-tags dev` builds only (a release build ignores it). Sends Cloudflare API calls to another address, such as the stand-in for D1 in the browser tests |
| `DEV_AUTH_KEY` | – | `-tags dev` builds only. When set, every developer sign-in (`POST /auth/dev`), its confirmation page and the login page's Developer mode panel need `key=<DEV_AUTH_KEY>`; a wrong or missing key gets the site's 404. Shareable link: `https://<host>/auth/dev?as=coordinator\|officer\|builder\|mentor&key=<KEY>[&next=/events]` (or `user=<id>` for any active non-owner account) (`builder` and `mentor` open the Launchpad portal). **Required, at least 16 characters, whenever `APP_URL` or the listen address is not loopback**: the server refuses to start otherwise. **Test deployments only**: the key signs anyone in as any active non-owner account, whatever its permissions. `as=owner` works only without a key on a loopback-only local server. Use `openssl rand -hex 24`; see [development](development.md#developer-mode-on-a-test-deployment) |
| `API_ORIGIN` | `http://localhost:8090` | the web dev server's API backend; must match the Go server's `APP_URL`, including scheme, hostname and port |
| `WEB_PORT` | `4340` | Playwright's dev-server port |
| `WEB_ORIGIN` | `http://localhost:${WEB_PORT}` | an existing UI for Playwright; setting it skips starting a dev server |
| `DOCKER_DEV_AUTH_KEY` | `local-docker-development-only` | Compose-only override for the app's `DEV_AUTH_KEY` and the test runner's `E2E_DEV_AUTH_KEY` |
| `E2E_DEV_AUTH_KEY` | empty | Playwright's developer-login key for a keyed test deployment |
| `DEV_ALLOWED_HOSTS` | empty | comma-separated extra hostnames for Astro/Vite's dev server; Compose sets `dashboard` |
| `SHOTS` | – | screenshot capture in the browser tests: `1` for every set, or one set's name ([frontend](frontend.md#check-and-test)) |
| `BENCH_LATENCY` | – | turns on the Go latency-report test |

`GO` and `VERSION` are Make overrides (defaults `go` and `git describe --always --dirty`);
`CGO_ENABLED=1` is required to build SQLite support.

## Sessions and security headers

Sessions live in the database (`sessions`, keyed by sha256 of the cookie token). Every session
ends 30 days after sign-in however active the person is: the cookie and stored expiry never pass
`created_at` + 30 days, and the server refuses (and deletes) any older session. Signing in again replaces the browser's previous session. Service
tokens are stored as sha256 hashes. Writes that arrive with a session cookie and a foreign
`Origin` header are refused (403), on top of `SameSite=Lax`.

Every response carries `X-Content-Type-Options: nosniff`, a `Content-Type`, `Permissions-Policy`
and a `Content-Security-Policy`. HTML pages get a policy that allows same-origin scripts plus
the page's own inline scripts by sha256 (computed from the built files when served, so a
rebuild needs no configuration), inline styles, images from this origin, `data:`/`blob:` and
`cdn.discordapp.com` (avatars), and form posts to this origin, Discord and Google; framing,
plugins and `<base>` are refused. Every other response (JSON, files, redirects) gets
`default-src 'none'`.

**Token sealing:** stored Google tokens are sealed with `TOKEN_SEALING_KEY` (see
[Token sealing key](#token-sealing-key)), separate from `GOOGLE_OAUTH_CLIENT_SECRET`, so
once the dashboard has started with the key, rotating the OAuth secret does not orphan
stored tokens, and one leaked secret does not expose both. An install that has not re-run
`scripts/setup host` since the key was added still seals with a key derived from the
client secret.

Static files are served for every path outside `/api/` and `/auth/`, **without** a session:
the pages are shells and the data behind them is API-protected. The frontend redirects unauthenticated users after `GET /api/me`.

## Club location and time zones

In Settings, officers with **Organization settings** set the club location label and IANA default time zone. These live in SQLite (`club_settings`, migration 0012), not environment variables. The initial location is University of Washington, Seattle and the zone is `America/Los_Angeles`. Officers without that permission see the values read-only; every club change is audited.

Each officer can choose Club default (initial preference), Automatic, or a manual IANA zone in Settings. Automatic reads the browser’s device zone on page load/focus/visibility return and saves it for server emails; if detection is unavailable, the club zone applies. Manual preferences remain fixed when travelling. The current time preview shows the saved effective zone. Club changes affect everyone using Club default immediately on their next page load or focus.

Event times, calendar/editor inputs, outreach, audit logs and widgets share the effective zone. Date-only deadlines and accounting dates retain their original date. Instants remain stored in UTC; changing a preference never moves an event. Fiscal accounting boundaries retain the established Washington rules. ICS invitations contain UTC instants and display-zone metadata; calendar applications control their own display preferences. Go embeds IANA tzdata so minimal containers can resolve saved zones without system zoneinfo.

Automatic zone changes are saved immediately. If a form has unsaved edits
or Home is being arranged, a notice appears and display times update after the form is saved or
closed, or the arranging ends. Guest and reflection
CSV imports interpret offset-less timestamps in the club default zone, with a Pacific
fallback; personal display preferences do not affect imports.

## Organization Google calendars

The org calendar reuses `GOOGLE_OAUTH_CLIENT_ID` and `GOOGLE_OAUTH_CLIENT_SECRET` and needs no
other settings. Setup: [Google setup](deploy/google.md). How it syncs:
[Organization calendar](org-calendar.md).

Cloudflared and build base images are pinned to multi-platform manifest digests in Compose and the Dockerfiles. Update the tag and digest together; `CLOUDFLARED_VERSION` is no longer an override. Application release selection remains separate.

Notion and Google Drive links default to empty. Officers with **Organization settings** configure them in Settings → Club links; these values are stored in `club_settings`. Clearing either removes the link. The public club website retains its default. Each link can also have an icon there, from the list or uploaded; without one it looks as it always did. The pictures behind the words on the hello screen are under Settings → Welcome pictures.

## Container secret files and isolation

Keep app credentials in `server/deploy/secrets/app`, backup credentials in `secrets/backup`,
and the tunnel token in the host file selected by `TUNNEL_TOKEN_FILE`. These are read-only
mounts in different containers. The dashboard has one more mount, `secrets/app-managed`, which
is the only one it can write: see [Keys saved in the dashboard](#keys-saved-in-the-dashboard). They are excluded from Git and the Docker build context.
Files must be readable by the consumer UID: 10001 for app/backup, 65532 for cloudflared.
Use mode 0400 on files and 0700 on their host directories with the corresponding owner.
The read-only filesystem still permits SQLite and temporary snapshot work in `/data`,
and bounded scratch work in tmpfs `/tmp`. Limits: app 512 MB/128 PIDs, backup 256 MB/64
PIDs, cloudflared 128 MB/64 PIDs. A kernel without the memory cgroup (Raspberry Pi OS
unless `cgroup_enable=memory` is set) ignores the memory limits. Adjust deliberately if
workload measurements justify it.

Use file paths in env files, not secret values. The binary resolves app file credentials
in memory under both systemd and Docker,
without exporting their contents. Supported app entrypoint keys are
`DISCORD_CLIENT_SECRET_FILE`, `DISCORD_WEBHOOK_URL_FILE`, `DISCORD_BOT_TOKEN_FILE`,
`SMTP_USERNAME_FILE`, `SMTP_PASSWORD_FILE`, `GOOGLE_OAUTH_CLIENT_SECRET_FILE`,
`GOOGLE_SERVICE_ACCOUNT_JSON_FILE`, `CLOUDFLARE_API_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`,
`LUMA_API_KEY_FILE`, `LUMA_WEBHOOK_SECRET_FILE` and `DEV_AUTH_KEY_FILE`.
`GOOGLE_SERVICE_ACCOUNT_JSON` and `CLOUDFLARE_ACCESS_SYNC_TOKEN` are file-only: a private key or
a token that edits who gets past Cloudflare, pasted into the environment, leaks through process
listings and compose files, so a direct value stops startup.
The app reads its own values at startup; backup values and their paths are stripped before
app execution. The backup helper reads `BACKUP_BEARER_SECRET_FILE`,
`BACKUP_ACCESS_CLIENT_ID_FILE`, `BACKUP_ACCESS_CLIENT_SECRET_FILE`,
`BACKUP_MEMBERSHIP_API_TOKEN_FILE` and `DISCORD_WEBHOOK_URL_FILE` into process memory,
without exporting their values. Off-box restore accepts the same sink `_FILE` keys.
A missing/empty/unreadable file, or a direct credential plus `_FILE`, fails closed. For the two
Luma keys it is only a warning at startup: the file is ignored and the direct value, if any, is used.
Direct values remain compatible for isolated tests and non-container configurations;
the production templates use files. Every `dashboard` subcommand resolves app `_FILE` keys
itself; the image ships no shell-side resolver.

Compose sets `BACKUP_REQUIRED=1`: the app refuses to create a missing production DB.
The backup service stages its encrypted recovery snapshot for off-box decryption.
Compose also sets `DEPLOY_IMAGE` for both processes; startup and the host updater reject
moving tags and require `image@sha256:<64 lowercase hex characters>`. Bootstrap with a
reviewed immutable digest, and use the protected production promotion workflow afterward.

Cloudflared uses its documented [`TUNNEL_TOKEN_FILE`](https://developers.cloudflare.com/tunnel/reference/run-parameters/#token-file) support. Runtime restrictions use the [Compose service controls](https://docs.docker.com/reference/compose-file/services/).

## Keys saved in the dashboard

An owner can paste these connections into **Settings** → **Connections** (the
Luma key into **Settings** → **Luma**) instead of editing host files:

| Connection | Replaces | File in `secrets/app-managed` |
|---|---|---|
| Discord bot | `DISCORD_BOT_TOKEN_FILE` | `discord-bot-token` |
| Discord notifications | `DISCORD_WEBHOOK_URL_FILE` | `discord-webhook-url` |
| Google OAuth client | `GOOGLE_OAUTH_CLIENT_ID`, `GOOGLE_OAUTH_CLIENT_SECRET_FILE` | `google-oauth-client-id`, `google-oauth-client-secret` |
| Google service account | `GOOGLE_SERVICE_ACCOUNT_JSON_FILE`, `DRIVE_ROOT_FOLDER_ID` | `google-service-account-json`, `drive-root-folder-id` |
| Luma Plus | `LUMA_API_KEY_FILE` | `luma-api-key`, and `luma-webhook-secret` once the webhook is registered |

Nothing is stored in the database. Each value is one file in `server/deploy/secrets/app-managed`
(owner 10001, mode 0700), which `compose.cloudflare.yml` mounts read-write at
`/run/secrets/app-managed` and names in `MANAGED_SECRETS_DIR`. The dashboard writes only the
file names above, each through a temporary file that is flushed and renamed into place, mode
0400. `secrets/app` stays read-only, so the dashboard cannot replace the Discord sign-in
secret, a Cloudflare token or any other host secret. Those, with SMTP, backup and tunnel
keys, are still set on the host only.

- **Precedence.** A saved file wins over the host's `<KEY>_FILE` or environment value, at
  startup and immediately when it is saved. **Remove** deletes the file and the host value is
  used again (or the connection is off when the host has none). A saved file that cannot be
  read is reported at startup and ignored; it never stops the server.
- **Tests.** Saving tests the value first: the bot token with `GET /users/@me`, the webhook
  with a `GET` that posts nothing, the service account key with one token exchange. The
  Google OAuth client is checked for format only; reconnect a Google account to confirm it.
  A failed test refuses the save unless the owner chooses **Save anyway**. Format checks
  cannot be skipped: a webhook must be on Discord's host and a key must be a service-account
  key whose token address is Google's.
- **Google client secret.** Stored Google tokens are sealed with the install's token
  sealing key (below), not with the client secret, so replacing or removing the secret in
  the dashboard is a plain file change and connected accounts stay connected. Without the
  key the dashboard refuses to change the Google OAuth client at all and names the commands
  that add it.
- **Google client ID.** Google accepts a grant only from the OAuth client that issued it,
  whatever the dashboard does with its tokens. A save (or a removal that falls back to the
  host's client) that changes the client ID is refused with the number of connected
  Google accounts it affects; the owner can confirm, and those accounts then show that they
  must reconnect. A consent that began under the old client is refused when it returns.
- **The webhook on the host.** The backup service (`backup.env`) and `scripts/update` read
  the host's webhook files and keep doing so. `scripts/setup discord connect` sets them when
  there is none; `scripts/setup host --yes --rotate discord-webhook-url --rotate
  backup-discord-webhook-url --secret discord-webhook-url=FILE --secret
  backup-discord-webhook-url=FILE` replaces them.
- **Backups and moves.** The files are on the host, so database backups do not contain them.
  `scripts/setup export` carries them with everything else under `secrets/`, and
  `scripts/setup kit` lists the directory. After a restore without them, paste the keys again.
- **Audit.** Every change is in the audit log as `connection.updated` or
  `connection.cleared` with who made it; the value is never recorded.

### Turn it on for an existing install

An install made before this directory existed starts normally and shows the Connections
section read-only, with these commands. On the host, as root:

```sh
cd <install-dir> && git pull --ff-only
scripts/setup host --yes
cd server/deploy && docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d dashboard
```

`scripts/setup host --yes` creates `secrets/app-managed` and changes nothing else. Run it
before recreating the container: Docker refuses to start the dashboard while the directory
it mounts is missing. `scripts/update` creates the directory itself when it is missing, so
an automatic update after `git pull` cannot stop on it; `scripts/setup check` reports a
missing or misowned directory.

Without Docker (systemd), create a directory the service user owns with mode 0700, set
`MANAGED_SECRETS_DIR` to it in the service's environment file, allow the unit to write it
(`ReadWritePaths=`), and restart.

## `scripts/setup` at a glance

`scripts/setup` runs on the Linux host, as root, from any directory; each phase runs
`dashboard setup` from the pinned image. Every subcommand has the same shape: what it
writes, what it never changes, and its exit codes. The sections below give the
details. None of them deletes anything or starts or restarts a service, except
`install-units`, which turns on the update timer only if you ask (and the timer then runs the
updater, which restarts the stack).

| Subcommand | Writes | Never changes | Exit codes |
| --- | --- | --- | --- |
| `check` | nothing | anything | 0 the host is ready; 1 a prerequisite is missing (the message says which) |
| [`host`](#host-files-scriptssetup) | with `--yes`: `.env`, `dashboard.env`, `backup.env` from their templates, the `secrets/` directories and files, the backup bearer, and `prod-image.env` once | a value or secret file that exists (only `--rotate <name>` replaces a secret), an image pin, the Compose project name and tunnel subnet of an existing install, `BACKUP_AGE_RECIPIENT` | 0 done (`missing` and `conflict` lines may remain); 1 failed; 2 usage |
| [`preview`](#setup-preview-dashboard-setup---dry-run) | nothing, locally or in Cloudflare | anything | 0 read (drift lines included); 1 the token is refused or the read failed; 2 usage |
| [`apply`](#setup-apply-scriptssetup-apply) | in Cloudflare, only the missing pieces, after you confirm, and the sign-in group added to the Officer Dashboard allow policy of an existing install; on the host, the secrets Cloudflare hands out (`secrets/tunnel-token`, `secrets/admin/`, `secrets/backup/`), `BACKUP_SINK_URL` and the backup `*_FILE` keys, the Access verification and sign-in sync settings in `dashboard.env`, the sync's token given with `--access-sync-token-file` (`secrets/app/cloudflare-access-sync-token`), and `setup-state.json` | anything else in Cloudflare that exists (it never removes an include from a policy); the global session length and Bot Fight Mode unless you pass `--allow-org-session-write` or `--allow-bot-fight-mode-off`; a host value that is set | 0 you may start the stack; 1 stopped or not confirmed; 2 usage; 3 a line that decides who can reach the hostname is left, or a local tunnel route must be checked by hand |
| [`discord`](#discord-setup-scriptssetup-discord) | with `--yes`: `DISCORD_CLIENT_ID`, `secrets/app/discord-client-secret` and the optional bot token; `connect`: `BOOTSTRAP_OWNER_DISCORD_ID` and the two webhook files | a value that is set (reported as a conflict); the Discord application itself | 0 done; 1 failed or refused by Discord; 2 usage |
| [`kit`](#recovery-kit-scriptssetup-kit) | `BACKUP_AGE_RECIPIENT` only, and only while it is unset | a recipient that is set, in any spelling | 0 done; 1 refused or failed (nothing written); 2 usage; 130 interrupted |
| [`export`](#move-to-another-machine-scriptssetup-export-and-import) | one new encrypted bundle file, mode 0600 | the install (it only reads); a file already at the bundle's path | 0 done; 1 refused or failed (no bundle kept); 2 usage |
| [`import`](#move-to-another-machine-scriptssetup-export-and-import) | the bundle's files into this deploy directory, after the old-host check | any file that exists (a difference is a conflict, and nothing is written); it never runs `migrate` | 0 done or nothing to do; 1 refused or failed; 2 usage |
| [`verify`](#check-the-install-scriptssetup-verify) | nothing | anything | 0 no problem (every check ok, pending or for information); 1 a problem; 2 usage; 3 no problem, but something could not be checked |
| `install-units` | the two updater units under `/etc/systemd/system`, and the timer turned on only if you say yes | a unit that differs from the one it would write (reported) | 0 done; 1 refused |

## Setup preview (`dashboard setup --dry-run`)

`dashboard setup --dry-run` reads your Cloudflare account and lists, for each piece
of [Cloudflare setup](deploy/cloudflare.md) and the backup Worker, whether it is
`ok`, would be created (`create`), differs from the docs (`drift`), cannot be read
(`unknowable`, for example a secret Cloudflare never returns), or needs a person
(`manual`). It sends only `GET` requests and writes no files. To create what it
lists, see [Setup apply](#setup-apply-scriptssetup-apply).

| Variable | Needed? | Default | Meaning |
| --- | --- | --- | --- |
| `CLOUDFLARE_SETUP_TOKEN_FILE` | optional | – | file holding a Cloudflare API token for setup. Unset: setup asks for the token without echo. Never a flag, never logged. Separate from `CLOUDFLARE_API_TOKEN` |
| `APP_URL` | **required** | – | the dashboard origin to check, also `--app-url` |
| `BACKUP_SINK_URL` | optional | `backups.<parent domain>` | its host is the backup Worker hostname, also `--backup-hostname`. Setup says when it falls back to the default |
| `TUNNEL_TOKEN_FILE` | optional | – | if readable, setup takes only the tunnel ID from it to find the tunnel, also `--tunnel-token-file` or `--tunnel-id` |

Setup finds the tunnel by the ID from the host's tunnel token, then by the tunnel the
dashboard hostname's DNS record points at, then by the name `officer-dashboard`, and
reports any of these that disagree.

Other flags: `--officers-group` and `--launchpad-group` (empty for no Launchpad
group), `--name-prefix` and `--json`. `--name-prefix` prefixes every resource
name, for a staging install beside the real one. A staging install also needs its
own `APP_URL`: on the real install's hostname, setup finds the real install's
applications, rules and tunnel, marks them as drift and prints a warning.

It exits 0 when it printed the plan, whatever the plan says; 1 when it could not
read the account (a bad token, two resources matching one name, a network failure,
or a Cloudflare error other than the two below); and 2 for a usage error. A missing permission (401 or 403) or a Cloudflare
server error (5xx or 429, after retries) on one resource makes only that line
`unknowable`.

Create a token for it under **Manage account** → **Account API tokens**, limited to
the dashboard's account and its one zone, with a short expiry and these read
permissions:

- Account: Cloudflare Tunnel, Access: Apps, Access: Policies, Access: Groups,
  Access: Identity Providers, Access: Organizations, Access: Service Tokens, D1,
  Workers Scripts.
- Zone: Zone, DNS, Zone WAF, Cache Rules, Config Rules, Bot Management.

A missing permission shows as `unknowable` on the lines it affects. Delete the
token and its file when you are done.

On the host, from `server/deploy`, Compose passes `APP_URL` and gives a terminal
for the token prompt. The `dashboard` service sees neither `backup.env` nor the
tunnel token file, so pass the backup hostname (the host in `BACKUP_SINK_URL`)
yourself. Without a tunnel ID, setup finds the tunnel through the hostname's DNS
record; add `--tunnel-id <id>` (Zero Trust → Networking → Tunnels) to match by ID.

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  run --rm --no-deps --entrypoint /app/dashboard dashboard \
  setup --dry-run --backup-hostname backups.example.org
```

## Setup apply (`scripts/setup apply`)

`dashboard setup` without `--dry-run` creates what the preview lists as `create`
for the tunnel, its route, the DNS record, the One-time PIN login, the two Access
groups you fill by hand, the sign-in group the dashboard fills
(`Officer Dashboard sign-in emails`), the `officer-dashboard services` service token, the three Access
applications, the three zone rules, and the off-site backup: its D1 database and
tables, the backup Worker, the `dashboard-backups-host` service token, the backup
hostname's Access application and the Worker's custom domain (see
[The backup Worker](#the-backup-worker)). It never deletes anything, never changes
what exists (`drift` is only reported), and never starts or restarts a service.

There is one exception to "never changes what exists". On an install whose
`Officer Dashboard` application was made before setup managed the sign-in group, the
allow policy lacks that group, and `apply` adds it: one more include, beside the
groups already there. It does that only when the policy is exactly the one the guide
describes (Allow, including Officers and Launchpad and nothing else), sends every
other field back as it read it, and compares the policy before and after. It saves
the old values to a `cloudflare-restore-*.json` record in the deploy directory before
the write, and removes it when nothing else changed. If the write could not be
checked, the next run compares the record with Cloudflare: it goes on when nothing
else changed, and stops with the record's path otherwise. It never removes an include. A reusable
policy that other Access applications also use is not edited (the group would be let
into those too): the plan prints the step to do by hand instead. Any other policy
shows as `drift` with what to add yourself.

Run it through the launcher, after `scripts/setup host --yes`:

```sh
<install-dir>/scripts/setup preview --token-file <values-dir>/cloudflare-token
<install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token \
  --access-sync-token-file <values-dir>/cloudflare-access-sync-token \
  --officers-email you@example.org --launchpad-email mentor@example.org
```

Replace `<values-dir>` with the absolute path of the folder you saved the token
files in.

How it runs:

- **Order.** `host --yes` comes first: it pins the image and writes the env files
  and the `secrets/` directories with their owners. `apply` refuses to start
  without them, and without `TUNNEL_TOKEN_FILE=./secrets/tunnel-token` in `.env`.
  Start the stack only after `apply` reports that every step read back `ok`: it
  creates the Access applications before anything that publishes the hostname,
  but cloudflared must not run before they exist.
- **Old settings.** The tunnel route is added by replacing the tunnel's whole
  configuration, so `apply` saves the old one to a `cloudflare-restore-*.json` record
  first, in the same way as for the allow policy above. If another route or setting
  changed, it prints the old values and later runs stop while anything is still
  wrong. A later run that finds the configuration in order removes the record.
  Only one `apply` runs at a time in a deploy directory: a second one stops
  before it reads or changes anything.
- **Confirmation.** It reads the account, prints the plan and the numbered
  steps, and asks you to type the dashboard hostname. `--yes` skips the question
  (the plan is still printed). Without a terminal and without `--yes` it changes
  nothing and exits 1. Just before the first write it reads the account again;
  if the plan, the steps or the warnings are not the ones you were shown, it
  stops without writing.
- **Container.** It runs as root with only `CHOWN`, `DAC_OVERRIDE` and `FOWNER`,
  with network, and with the deploy directory mounted read-write: the secrets
  Cloudflare hands out are written there before the next request. The token file
  is mounted read-only; the token is never in a command line, the environment or
  the output. Without a token file it is asked for in the terminal. A relative
  `--token-file` is relative to the current directory, and
  `CLOUDFLARE_SETUP_TOKEN_FILE` in `.env` to the deploy directory. A symbolic link
  is refused, and a file other users can read gets a warning. The launcher stops
  on rootless Docker, `userns-remap` and SELinux enforcing, as `host` does.
- **Options.** `--officers-email` and `--launchpad-email` (repeatable) are the
  members a group is created with; existing groups are never changed. The sign-in
  group needs none: it is created with one placeholder,
  `nobody@officer-dashboard.invalid`, an address that cannot receive mail.
  `--signin-group NAME` adopts a sync group you made by hand under another name
  (never Officers or Launchpad).
  `--access-sync-token-file FILE` is the dashboard's own Cloudflare token (below).
  `--name-prefix` works as in the preview, and refuses to apply on another
  install's hostname. Two zone- and account-wide settings stay manual unless you
  allow them: `--allow-bot-fight-mode-off` and `--allow-org-session-write`.

Where the secrets go (mode 0400; an existing file is never replaced):

| Secret | Host file | Owner |
| --- | --- | --- |
| tunnel token | `secrets/tunnel-token` | 65532 |
| services token client ID | `secrets/admin/services-access-client-id` | root |
| services token client secret | `secrets/admin/services-access-client-secret` | root |
| backup token client ID | `secrets/backup/access-client-id` | 10001 |
| backup token client secret | `secrets/backup/access-client-secret` | 10001 |

The backup bearer (`secrets/backup/bearer`) is `scripts/setup host`'s: `apply`
only reads it, never writes or regenerates it, and stops pointing at
`scripts/setup host --yes` when it is missing.

**The sign-in sync and Access verification.** After the Cloudflare steps, `apply`
writes two sets of three settings into `dashboard.env` and prints a line for each.
Each set is written whole or not at all, because the dashboard does not start on a
partial set, and a setting that already holds another value is reported as a
`conflict` and kept (then nothing of its set is written):

| Set | Settings | Written when |
| --- | --- | --- |
| Access verification | `CLOUDFLARE_ACCESS_TEAM_DOMAIN`, `CLOUDFLARE_ACCESS_AUD`, `CLOUDFLARE_ACCESS_SERVICE_AUD`, and `CLOUDFLARE_ACCESS_MODE=report` when this run turns verification on and no mode is set | the Officer Dashboard application and its services application read back, with a team domain and two different audience tags. A mode that is set (`off`, `report` or `enforce`) is never changed |
| Sign-in sync | `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_GROUP_ID`, `CLOUDFLARE_ACCOUNT_ID` | the sign-in group exists, an allow policy of the Officer Dashboard application includes it, and the sync's token file is on the host with owner 10001 and mode 0400 |

The sync's token is one you create, with only **Account** → **Access: Groups** →
**Edit** ([Cloudflare setup, step 11](deploy/cloudflare.md#create-its-token)). Setup
does not create it: a token that can create tokens could create one with any
permission you hold, so setup's token is never given that. Pass its file with
`--access-sync-token-file`; the launcher mounts it read-only, and setup installs it
as `secrets/app/cloudflare-access-sync-token` (owner 10001, mode 0400). It is never
printed, never an argument value and never in the environment. Setup refuses, before
it reads Cloudflare, a file holding the setup token itself or the analytics token
(`CLOUDFLARE_API_TOKEN` or its `_FILE` form), and never replaces a token file that exists. Without
the flag everything else is still done, the output says
`missing  secrets/app/cloudflare-access-sync-token`, and none of the sync's settings
is written. `setup-state.json` records the sign-in group's ID. Restart the dashboard
to load new settings; the sync's first pass is a preview an owner starts in the
dashboard.

The services token is for the Discord bot, the Luma import and the purchasing
agent; no container reads it. It does not expire (setup creates it with the
longest duration, `forever`), so rotating it is your job: Zero Trust → Access
controls → Service credentials → Service Tokens → `officer-dashboard services` →
Rotate, then give the bots the new secret.

Setup writes a secret file only when it creates or fetches the secret, so a new
value is always the one Cloudflare now holds for that tunnel or service token. If
its file already exists, the existing file is older: setup leaves it as it was,
saves the new value beside it as `secrets/admin/<name>.<UTC time>`, and stops,
because the install still reads the old file. The message names the tunnel or
token the new value belongs to and gives the command that puts it in place, for
example `mv secrets/admin/tunnel-token.<time> secrets/tunnel-token && chown
65532:65532 secrets/tunnel-token`. Every later run refuses to start, with the
same explanation, until the new file is in place.

If a service token's client secret is on the host but its client ID file
(`secrets/admin/services-access-client-id`, or `secrets/backup/access-client-id`
for the backup token) is not, every run lists it as `missing`, with where to copy
the client ID from, and exits 1 until the file is there.

At the end it prints what it created, with IDs; where each secret is (paths
only); a reminder to check the cache rule (it must say **Bypass cache**) and Bot
Fight Mode in the Cloudflare dashboard; and, just before the closing line, a
**Needs your attention** section listing every item you can act on: each
`blocker`, `manual`, `drift` and `missing` item, and each `unknowable` one that
has something to do. A plan line whose own manual step is listed appears once.
Each item says what setup found, what it expected, why setup will not change it,
and ends with **What to do:** and the ways forward, the one that changes least
first. Every Wrangler command says where to run it and what to set first (the
`database_id` placeholder in `server/deploy/backup-sink/wrangler.toml`). A step
that deletes or rebinds something says it is permanent, how to check first what
would be lost, and what stops working meanwhile; it is never the first way
forward. `--name-prefix` is offered only as a separate install, which does not
fix this one's backups. Lines that need nothing (a secret Cloudflare never
returns, a revision only a label shows) follow, one line each, under **For
information**. A complete, healthy install prints no Needs your attention
section. The preview prints the same lists before it asks for confirmation, and
`--dry-run` prints them before its summary line. It says to start the
stack only when no `drift` or `unknowable` line decides who can reach the
hostname: whether the Access applications exist, their destinations and policies,
and the tunnel, route and DNS record. A setting it reports but that may stay as it
is (the global or an application's session length, instant authentication, the
login methods, the 401 setting) does not hold the stack. Its exit codes:

- **0**: every step was created and read back `ok` (or there was nothing to
  create), no secret file is missing, and you may start the stack (its last line
  is "Next: … then start the stack");
- **1**: it stopped, was not confirmed, or a secret file is missing. It also stops when
  the last check of the whole account fails: the zone cannot be read, a line that a step
  made is no longer `ok`, or a line that was `ok` before now reads `create`. The steps are
  done then, but the Access and backup settings are not written on the host until you run
  `apply` again;
- **2**: a usage error (including `--json`, which is for `--dry-run` only);
- **3**: every step read back `ok`, but a line it leaves decides who can reach the
  hostname ("Do not start the stack yet": resolve it, then run `apply` again), or
  the tunnel runs from a local cloudflared `config.yml` that setup cannot read
  ("Before you start the stack, … check by hand": once its ingress rules send the
  hostname to `http://dashboard:8090`, you may start the stack). A stopped run is safe to
start again: it reads the account first and creates no second copy.

The apply token needs Edit permissions. Cloudflare has renamed several of them, and
the token form needs one Account policy and one Zone policy: the names that worked on
a real token are in
[Fresh install, step C](deploy/fresh-install.md#c-preview-cloudflare-preview).
`dashboard setup -h` still prints the older names:

- Account: Cloudflare Tunnel Edit, Access: Apps Edit, Access: Policies Edit,
  Access: Groups Edit, Access: Identity Providers Edit, Access: Service Tokens
  Edit, Access: Organizations Read (Edit only with `--allow-org-session-write`),
  D1 Edit, Workers Scripts Edit.
- Zone: Zone Read, DNS Edit, Zone WAF Edit, Cache Rules Edit, Config Rules Edit,
  Bot Management Read (Edit only with `--allow-bot-fight-mode-off`).

When a permission is missing, Cloudflare answers 401 with code 1001; setup stops,
names the permission and prints the list. Limit the token to the dashboard's
account and zone, give it a short expiry, and delete it when setup is done.

### The backup Worker

The image carries the Worker from `server/deploy/backup-sink`, bundled at build
time, so the host needs no Node. Its version is a revision number (5 in this
release), which the Worker reports on `GET /version` (with the bearer, like every
other path) and which setup also uploads as the plain-text binding
`SINK_REVISION`, so the preview can read it.

- **Order.** The D1 database, then its tables, then the Worker, with the other
  creates before the tunnel; the custom domain last, only after the backup
  hostname's Access application and its service token read back `ok`, so the
  backup hostname is never public without Access.
- **D1.** `dashboard-backups` (with `--name-prefix`, prefixed) is created when
  absent. Its tables are applied only to a database that has none: setup lists
  them with a read-only query first (the D1 list's table count is deprecated), and
  records the migration in `d1_migrations` as Wrangler does, so `wrangler d1
  migrations apply` later finds nothing to do. A database that has tables is never
  altered: `ok` only when every table and the `reserve` trigger are there with the
  migration's own definitions (the `sql` column of `sqlite_master`, compared with
  case, spacing, identifier quotes and comments ignored outside string literals,
  which must match exactly) and `d1_migrations` records the migration; `drift`
  otherwise, naming what is missing or which table has another shape, with the
  steps to finish or replace it. A row D1 returns without its definition makes the
  line `unknowable`, not `drift`. Either way the first step leaves the database
  alone: if its tables are the Worker's, deploy the Worker yourself
  ([fresh-install step 4](deploy/fresh-install.md#4-prepare-encrypted-backups),
  items 5 and 6) and run setup again, which adopts it and continues. A table the
  Worker does not use is a note. A dry run cannot send that query, so it shows the line as
  `unknowable`; the apply's preview decides it.
- **The Worker** is uploaded only when no Worker of that name exists, bound to the
  database, with the bearer from `secrets/backup/bearer` as `BACKUP_BEARER_SECRET`
  (the only request that ever carries it), and its workers.dev URL and preview
  URLs are turned off in the next request. An existing Worker is never uploaded
  again, because an upload replaces its whole script, bindings and secrets. Setup
  compares it with what it would upload: the `BACKUPS` binding and the database it
  points at, the compatibility date and flags, and that it is an ES module Worker;
  each difference is `drift`, naming the value found and the one expected. A
  setting the scripts list does not show is not compared. Its revision is `ok`,
  `drift` (older or newer, with the upgrade step) or `unknowable` (deployed with
  Wrangler, which uploads no revision label). An existing Worker without the
  bearer is a `manual` step. Upgrading an existing Worker is by hand in this
  release ([Update the dashboard](deploy/updating.md#2-redeploy-the-backup-worker-at-revision-5)).
  The one write setup makes to an existing Worker is to add its `DISCORD_WEBHOOK_URL`
  secret, from `secrets/backup/discord-webhook-url`, when that file exists and the
  Worker has no secret of that name; an existing one is kept. Before uploading, setup asks for the Worker's settings and uploads
  only when Cloudflare answers 404 with code 10007 (Worker not found); any other
  answer stops the run. It turns the workers.dev and preview URLs off only on a
  Worker it uploaded itself, which carries the plain-text binding
  `DASHBOARD_SETUP_UPLOAD`; on any other Worker they are `drift` with the
  dashboard path.
- **Custom domain.** Cloudflare refuses one on a hostname with a CNAME record, and
  setup never removes a record: any record on the backup hostname stops the run
  before the first write, with the step.
- **Limits.** Before any write it counts the account's D1 databases and Workers
  against the Workers Free plan (10 and 100) and stops at the limit.
- **`backup.env`.** Once the custom domain reads back `ok`, setup writes
  `BACKUP_SINK_URL` and the three `*_FILE` keys under the adopt rule (an existing
  value is reported and kept). It never writes `BACKUP_AGE_RECIPIENT`, and says
  that backups stay off until it is set.

## Host files (`scripts/setup`)

`scripts/setup` runs on the Linux host, as root, from any directory. It checks the
host, pins the image, and runs `dashboard setup` from that image with
`server/deploy` mounted. It needs only Python 3.11 and Docker on the host.

| Command | What it does |
| --- | --- |
| `scripts/setup check [--image IMAGE]` | checks the host: Linux, root, Docker with the Compose plugin, the deploy directory and the image pin. Stops on rootless Docker, `userns-remap` and SELinux enforcing, which break the UID 10001 and 65532 file owners the containers need |
| `scripts/setup host --dry-run` | prints what `host --yes` would write. The deploy directory is mounted read-only, and the container keeps only the read capability it needs to compare the secret files |
| `scripts/setup host --yes [--secret NAME=FILE]…` | writes `prod-image.env` when it is missing, then the env files and secret files listed below. Only this phase can write: it runs as root in the container with just `CHOWN`, `DAC_OVERRIDE` and `FOWNER`, and no network |
| `scripts/setup preview [--token-file FILE]` | the read-only [Cloudflare preview](#setup-preview-dashboard-setup---dry-run). It runs as cloudflared's UID 65532 with no capabilities, and sees only `APP_URL`, `BACKUP_SINK_URL` and the tunnel token file (read-only, for the tunnel ID); neither the deploy directory nor `secrets/` is mounted. The API token goes to it on standard input. Without a token file, setup asks for the token in a terminal |
| `scripts/setup apply [--yes] [--token-file FILE] [--access-sync-token-file FILE]` | the [Cloudflare apply](#setup-apply-scriptssetup-apply): prints the plan, then creates the missing Cloudflare pieces once you confirm. Runs as root with the `host --yes` capabilities and network, the deploy directory mounted read-write, and the token file read-only. Needs `host --yes` first |
| `scripts/setup discord [--dry-run \| --yes]`, `scripts/setup discord connect` | the [Discord setup](#discord-setup-scriptssetup-discord): checks the client ID, secret and bot token with Discord and stores them, then sets the first owner and the notification webhook from one Discord consent. Runs as root with network; the deploy directory is writable only with `--yes` and for `connect`. Needs `host --yes` first |
| `scripts/setup kit [--age-recipient age1… \| --only-list]` | the [recovery kit](#recovery-kit-scriptssetup-kit): writes `BACKUP_AGE_RECIPIENT` once the key is checked, never over an existing one, and shows what a restore needs. Runs as root with the `host --yes` capabilities (read-only with `--only-list`), no network and no Docker log, with a terminal only when both input and output are one |
| `scripts/setup install-units [--enable-updates]` | installs the updater service, rendered for this checkout's path, and its timer. It does not turn on automatic updates unless you pass `--enable-updates` or answer yes |
| `scripts/setup export [--out FILE] [--to-recipient age1…]` | writes the install's host files into one encrypted bundle, to [move to another machine](#move-to-another-machine-scriptssetup-export-and-import). The deploy directory is mounted read-only, with only `DAC_READ_SEARCH` and no network |
| `scripts/setup import FILE [--dry-run]` | checks a bundle and writes it into a fresh checkout's deploy directory. It runs with the `host --yes` capabilities and no network; `--dry-run` mounts read-only |

`host` takes the values for the env files as flags: `--app-url`,
`--backup-hostname`, `--discord-client-id`, `--owner-discord-id`, `--owner-name`
and `--age-recipient`. It writes the existing keys `APP_URL`, `TUNNEL_TOKEN_FILE`,
`DISCORD_CLIENT_ID`, `BOOTSTRAP_OWNER_DISCORD_ID`, `BOOTSTRAP_OWNER_NAME`,
`BACKUP_SINK_URL`, `BACKUP_AGE_RECIPIENT` and the `*_FILE` paths. Each env file
is created from its `*.example` template when it is missing, with mode 0600; an
existing file keeps its mode and owner. A symlinked env file, secret file or
secret directory is reported and left alone.

Setup never chooses `COMPOSE_PROJECT_NAME` or `TUNNEL_NET`: the project name
selects the install's data volume. It writes them only when you pass
`--compose-project-name` and `--tunnel-net` for a new install (no `.env`, no
`prod-image.env`, nothing in Docker yet). On an existing install an unset key
means the Compose default, and a different value is reported as a conflict. If
Docker already uses the values in effect for something setup cannot prove is
this install (every container of the project started from this deploy
directory), setup stops before writing anything, lists what uses them, and asks
for both values.

Secrets are never flags. `--secret NAME=FILE` reads a file on the host, and
`--secret NAME=-` asks without echo. The values go to the container on standard
input.

| Name | Host file | Owner |
| --- | --- | --- |
| `discord-client-secret` | `secrets/app/discord-client-secret` | 10001 |
| `discord-webhook-url` (optional) | `secrets/app/discord-webhook-url` | 10001 |
| `discord-bot-token` (optional) | `secrets/app/discord-bot-token` | 10001 |
| `tunnel-token` | `secrets/tunnel-token` | 65532 |
| `backup-discord-webhook-url` (optional) | `secrets/backup/discord-webhook-url` | 10001 |
| `backup-bearer` | `secrets/backup/bearer` (generated: 32 random bytes, hex) | 10001 |
| `backup-access-client-id` | `secrets/backup/access-client-id` | 10001 |
| `backup-access-client-secret` | `secrets/backup/access-client-secret` | 10001 |

One more secret file is not on this list, because `host` never writes it or its env
key: `secrets/app/cloudflare-access-sync-token` (owner 10001), the dashboard's own
Cloudflare token, which [`apply`](#setup-apply-scriptssetup-apply) installs. When the
file is there, `host` lists it and reports a wrong owner or mode like any other
secret's.

Secret files get mode 0400. `secrets/` gets 0711 and is owned by root.
`secrets/app` and `secrets/backup` get 0700 and are owned by 10001, and so does
`secrets/app-managed`, which `host` creates empty for
[keys saved in the dashboard](#keys-saved-in-the-dashboard). An optional
secret also enables its `*_FILE` line in its env file (`dashboard.env`, or
`backup.env` for the backup copy of the webhook). A secret that no
container reads goes to `secrets/admin/` (root only), for you to pass on. The
token that bots and agents use is an example.

Setup never changes what you already have. A key with another value, or any
existing secret file, shows as `conflict` or `exists` and is left alone. Each
missing input is listed as `missing`, with the flag that supplies it. Run against
a complete install, `host` prints `nothing to do` and changes no file. Pass
`--rotate NAME` to replace one secret on purpose. It does not create the backup
age key: pass the public recipient from `age-keygen -pq=false` (plain `age-keygen`
on age 1.3 or older) on the recovery workstation as `--age-recipient`. A post-quantum
`age1pq1…` recipient is refused.

## Discord setup (`scripts/setup discord`)

Two Discord steps stay manual, because Discord has no API for them: creating the
application, and registering its redirect `<APP_URL>/auth/callback` under
**OAuth2** → **Redirects**. `scripts/setup discord` prints that exact redirect.

| Command | What it does |
| --- | --- |
| `scripts/setup discord --dry-run` | checks the values with Discord and prints the plan. The deploy directory is mounted read-only |
| `scripts/setup discord [--yes]` | the same checks, then, with `--yes`, writes `DISCORD_CLIENT_ID`, `DISCORD_CLIENT_SECRET_FILE` and `DISCORD_BOT_TOKEN_FILE` (only with a bot token) to `dashboard.env`, and the two secret files. Without `--yes` it writes nothing |
| `scripts/setup discord connect [--dry-run]` | once the dashboard runs: prints one Discord link and reads back the setup code the dashboard shows. Then writes `BOOTSTRAP_OWNER_DISCORD_ID`, `BOOTSTRAP_OWNER_NAME` (when unset, and only a name an env file can hold) and the webhook. `--dry-run` only says what it would ask for |

**Values.** The client ID, client secret and bot token come from
`--client-id-file`, `--client-secret-file` and `--bot-token-file`, which are files on
the host, mounted read-only into the container. A value without a file is typed at
the terminal, hidden. Values are never flags, and the launcher refuses any flag it
does not know. A value already in the host files counts as given. Run against a
complete install, `discord` checks the stored values again and changes no file.

**Checks, before anything is written.** The client ID and secret must pass a
client credentials grant at Discord's token endpoint. The bot token must open
`GET /applications/@me`, and that application must have the client ID. A refusal
stops the run with nothing written. With a bot token, setup also reads the app's
`redirect_uris` and says whether the redirect is registered. The bot invite link
asks for no permissions (`permissions=0`). The bot only opens direct messages,
which needs a shared server but no server permission.

**Adopt.** An existing client ID, secret file or bot token file with another value
is reported as `conflict` and left alone. To replace a secret on purpose, use
`scripts/setup host --yes --rotate discord-client-secret --secret discord-client-secret=FILE`.

**Connect.** The link asks for `identify` (your Discord user ID, for
`BOOTSTRAP_OWNER_DISCORD_ID`) and `webhook.incoming` (a webhook in a channel you
pick). It asks only for what is still missing, and does nothing when both are set.
It uses PKCE, and its state is signed: `setup.` followed by an expiry, a random
nonce and an HMAC-SHA256 under a key derived from the Discord client secret. A link
works for 10 minutes; if you take longer, setup prints a new one.

When Discord sends the browser back to `/auth/callback` with a state the dashboard
verifies with its own client secret, it only shows the code: it signs nobody in,
sets and clears no cookie, writes nothing, and does not call Discord. The page is
`no-store`, `no-referrer`, allows no script, and cannot be framed. Any other
`setup.` state, whether made up, expired or signed with another secret, gets the
normal sign-in error, and so does every callback when no client secret is
configured. The page shows each link's code once, and says not to reload it; a
second visit gets the sign-in error, and `connect` prints a new link when needed. A
restart of the dashboard ends every setup link made before it, including the
restart `connect` asks for at the end. If you see the sign-in error before you used
the link yourself, someone else may have opened it: tell the dashboard owner. The page stays behind
Cloudflare Access like the rest of `/auth/`. Two installs that share one Discord
application also share the client secret, so a setup link from one works on the
other for its 10 minutes: use one Discord application per install, staging
included.

**The code is a credential.** Whoever has it, together with a sign-in started on
the dashboard, could sign in as the person who approved the link. Paste it only
into the terminal that printed the link, and never send it to anyone. The page says
so. Because only `connect` can make a state the dashboard accepts, a link someone
else made never shows a code.

Paste the line the page shows, or the page's whole address. A code from another
link, a code already tried and a code Discord refuses are each turned down, and
setup asks again, up to three times. Setup then shows the Discord account that
approved the link (ID, name and username) and asks you to type `yes` before
writing it as the first owner. It first discards anything already waiting on the
terminal, so a line pasted together with the code cannot answer for you. Any
other answer, or no terminal, writes no owner.
What one consent gives is written before setup asks for more. If Discord leaves
the webhook out of the answer to the combined consent, setup prints a second link
for `webhook.incoming` alone.

Each approved webhook link makes a new webhook in Discord. Setup prints its name
and channel. To delete one you did not mean to make, open that channel's settings
and choose **Integrations** → **Webhooks**. The webhook URL goes to
`secrets/app/discord-webhook-url` and `secrets/backup/discord-webhook-url`, with
`DISCORD_WEBHOOK_URL_FILE` in `dashboard.env` and `backup.env`. When the app
already has a webhook file but the backup service has none, `connect` copies the
app's file without asking Discord. A `DISCORD_WEBHOOK_URL_FILE` that already
points at another file is left alone.

`connect` writes the webhook without `--yes`, since a code works only once. The
owner needs the typed `yes` above. It restarts nothing, and prints the command that
recreates the services whose files changed
(`docker compose … up -d --force-recreate dashboard backup`). At start, the
dashboard makes that Discord account the owner while it has no owner
(`BOOTSTRAP_OWNER_DISCORD_ID`; see
[ownership and recovery](roles-and-permissions.md#dashboard-ownership-and-recovery)).

### Discord messages

Settings → **Discord messages** (for people with **Manage connections**) lists every
message the dashboard and the host services send to Discord, in three groups.
Each change is audited as `discord_message.updated`, with the message's name. Every row can be turned off
and back on. Switch tracks are red when off and green when on, with a written state.
Turning off a sensitive security, tamper or operator-action alert asks for confirmation
and explains the risk; turning it on takes effect immediately.

- **Dashboard channel** (through `DISCORD_WEBHOOK_URL`). Purchase updates and
  operations alerts are on by default, including sign-in tampering and Drive backup
  failures. **Send test** explicitly posts a labeled sample even for a muted row.
- **Direct messages** (through `DISCORD_BOT_TOKEN`). Invitation DMs default on;
  muting them leaves copy-link delivery available on the Officers page. The other
  five DMs default off. Nobody gets a team or purchase DM about a change they made.
- **Host and backup storage.** Backup, updater and Worker messages use their own
  webhooks. The backup service reads the existing shared SQLite database read-only
  before sending. The updater asks that same service's `discord-setting <id>`
  command before posting (eight-second timeout). Neither requires the dashboard
  process to be running. Missing settings or read errors preserve delivery.

The backup loop relays host settings to the Worker every minute using its existing
backup bearer and Access credentials, via authenticated `PUT /discord-settings`.
The Worker stores them in D1 with a 150-second lease and checks before each post.
Missing, expired or unreadable settings send alerts normally. This avoids adding
new credentials or opening a network route into the dashboard. Allow up to one
minute for Worker switches to propagate; if the sidecar cannot refresh them,
Worker alerts resume when the lease expires. Upgrade the Worker to revision 6
and apply `0003.sql` for this feature; older Workers continue sending alerts.
The relay adds up to 1,440 small D1 writes daily, outside the snapshot write budget.
Delivery-check rows also respect their switches and a muted check counts as skipped.

If the dashboard cannot read a setting, it uses that message's default: default-on
alerts still send and optional DMs stay off. A muted alert is still logged, with
`muted=true`.

## Move to another machine (`scripts/setup export` and `import`)

For the steps in order, see [Move to another machine](deploy/upgrade-existing.md#move-to-another-machine).

**What a bundle holds.** It holds `.env`, `dashboard.env`, `backup.env`,
`prod-image.env`, `setup-state.json`, and every file and directory under `secrets/`.
That includes `secrets/admin/`, set-aside copies and their notes. A manifest records
each one's path, size, SHA-256, mode and owner, with the dashboard version and the
source `APP_URL`. A file under `secrets/` that setup's layout does not know is
carried and flagged, both in the manifest and in the output. A `*_FILE` setting that
names a file outside `secrets/` gets a warning to copy that file by hand. An
absolute path in `.env` counts as inside the deploy directory only when it starts
with the deploy directory's own path on the host, which the launcher passes as
`--host-deploy-dir`; a path that merely ends the same way is outside. A
`TUNNEL_TOKEN_FILE` given that way is carried, with a warning to point it at
`./secrets/…` if the new install lives elsewhere.

The token sealing key (`TOKEN_SEALING_KEY_FILE`) seals the Google tokens the
dashboard stores, and on an install that has not run `scripts/setup host` since the key
was added the Google client secret (`GOOGLE_OAUTH_CLIENT_SECRET_FILE`) still does. A
bundle therefore always carries both, and export stops if either setting names a file it
cannot carry.

**What it never holds:**
- the backup age private key. Export stops if a file under the deploy directory looks
  like an age identity: an `AGE-SECRET-KEY-1…`, post-quantum or plugin identity in
  clear text, or a `.agekey` file. Every file it carries is checked, including under
  `secrets/.git` and `secrets/node_modules`; elsewhere those two names are skipped.
  It cannot recognise an identity that is itself encrypted or compressed, which is not
  usable without its own passphrase.
- the database, which moves by backup and restore.
- registry credentials.
- the Cloudflare setup token: the file `CLOUDFLARE_SETUP_TOKEN_FILE` names when it
  is in the deploy directory, under any name, given relative or absolute (the launcher
  resolves it on the host, symlinks included, and passes it as `--exclude`), and any
  file named `cloudflare-setup-token…`, and any hard link to one of those. Each is
  listed as left out, and export's last lines say whether one was found. A plain copy
  under another name cannot be recognised, so keep the setup token outside the deploy
  directory (for example `<values-dir>/cloudflare-token`, in a folder you choose) and delete it after setup.
- the updater's lock and state files.
- temporary files an interrupted write left in `secrets/` (`.<name>.tmp-<digits>`,
  or the dashboard's own `.tmp-<digits>`), listed as left out. Import lists any it finds in the deploy directory as `leftover`,
  quoted, without stopping, and prints no command: look at each one, and delete it
  once you are sure nothing uses it.

**Encryption.** A bundle is one age file. By default it is encrypted to a passphrase
that export generates: 28 characters of Crockford base32, which is 140 bits. Export
shows it once, on the terminal, and never saves it. A passphrase you choose is not
accepted. Typing it back, case, spaces and dashes do not matter. With
`--to-recipient age1…`, the bundle is encrypted to that public key instead, such as
the club's offline backup key, and no passphrase is shown. Import then reads the
identity from `--identity FILE`, which must not be in the deploy directory, or asks
for it hidden.

The bundle file is created new with mode 0600; an existing file is never replaced,
and a path inside the deploy directory is refused. Without `--out`, it goes to your
home directory. The launcher creates the file and hands it to the container as
standard output, so the ciphertext never passes through the launcher. The
passphrase goes from the container to your terminal, also without passing through
the launcher.

Every setup container runs with `--log-driver none`. Docker otherwise records an
attached container's output through its logging driver: under `/var/lib/docker`, in
the journal, or to a remote log service. A terminal recorder still captures the
passphrase, so run export in a plain terminal: `script`, tmux or screen logging,
and SSH session recording all keep a copy.

**Plaintext stays in memory.** The plaintext archive is built in the setup
process's memory, encrypted from there, and zeroed afterwards. The zeroing is best
effort: Go's runtime may keep copies the code cannot reach, and the passphrase is a
string that cannot be zeroed. The archive is never written to a file, a temporary
file or a pipe. The container has a read-only root filesystem and no tmpfs. The
launcher runs it with `--memory 1g --memory-swap 1g`, which turns swap off for the
container, so its memory is not swapped to disk. A kernel without swap accounting
ignores that limit, and Docker warns. On import, the only files written are the
destination files themselves, each created with its final mode before any byte is
written.

**Import** checks everything before it writes anything:
- the bundle must decrypt;
- the manifest must be valid;
- every archive entry must be a regular file at a clean relative path inside the
  layout (the files above, or under `secrets/`) and at most 1 MiB;
- every entry must match its manifest size and SHA-256, and no listed file may be
  missing.

It refuses path traversal, absolute paths, symlinks, hard links, devices, set-ID or
world-writable modes, an age identity inside the bundle, bytes after the manifest or
the archive, a manifest whose version or date is not plain text, and an scrypt work
factor above 2^19, one step above what export writes. Import prints the bundle file's
SHA-256 and the image it pins, before it writes anything. Compare the SHA-256 with
the one export printed: the encryption proves the bundle was not changed, not who
made it.

It then applies the adopt rule. A missing file or directory is created with the
recorded owner and mode, through the same atomic, never-replacing writes as
`scripts/setup host`. An identical file is left alone, with its bytes, mode, owner
and mtime unchanged. If anything here differs, nothing is written, not even the
missing files. That covers different content, a setting that differs (only its name
is shown), a symlink or another type in the way, or another dashboard's `.env`. Files
here that the bundle does not list are not checked. Run over an install that already
holds the bundle, import prints that there is nothing to do. The writes are not one
transaction: if one fails part way, those already made are complete and correct, and
running import again writes the rest. Directories are created before files, whatever
the manifest's order. Before each write, import checks again that every directory
above the file is the one it planned against (same directory, same owner, not a
symlink), and stops if one changed. The check and the write are still two separate
path lookups, so a process that can write to those directories could swap one in
between. An env setting counts as the same only when it is written the same way:
quoting can change how Compose expands it. A destination that is not a regular file,
or is larger than 1 MiB, is a conflict and is never opened.

**The two-hosts guard.** The bundle holds the tunnel token. Before import writes it,
it needs your confirmation that the old host is stopped. It recognises the token by
content as well as by path: the layout's `secrets/tunnel-token`, the file
`TUNNEL_TOKEN_FILE` names, and any carried file that decodes as a tunnel token (base64
JSON with a 32-hex-digit account tag, a tunnel UUID and a secret of at least 32
bytes). Rotation advice names only the token `.env` uses, with its recorded owner and
mode when the bundle carries it. A
token copied by hand from outside `secrets/` bypasses the guard; export says so and
prints the two checks. Import prints the tunnel's ID
and the two checks: the tunnel in the Cloudflare dashboard, and `docker compose ps`
on the old host. You confirm by typing `stopped <hostname>` at the terminal. Without
a terminal, pass `--old-host-stopped <hostname>`; without either, import writes
nothing. Import never runs `migrate`, never starts or restarts a service, and has no
network. It ends with the remaining steps, in order: keep the old host's update timer
off, restore the database, start the stack, check it, rotate the tunnel token (by
hand; setup does not rotate it) in the file and with the owner it wrote, and delete
the bundle.

**Output** shows paths, sizes, modes, owners and counts, never a secret value or a
file's content. The one exception is the passphrase, shown once by export.

## Check the install (`scripts/setup verify`)

`scripts/setup verify` checks a finished install and changes nothing. It asks for no
Cloudflare token. The launcher reads the stack's state (`docker compose ps`) and the
access sync's saved state (`dashboard access-sync status`, run in the dashboard
container: the database, read-only) and hands both to `dashboard setup verify`, which
runs with the deploy directory mounted read-only.

- **Writes:** nothing. It sends GET requests to the dashboard and the backup store, one to
  Cloudflare with the dashboard's own token when `CLOUDFLARE_API_TOKEN` is set (to list D1
  databases),
  plus the four requests `mcp-check` sends that the dashboard refuses (a call to
  `/mcp` without a token, its preflight, a token request with a bad code, and a
  service call without a dashboard token).
- **Checks:** the host files (owners, modes, lines setup cannot read), the services,
  the dashboard through its hostname with Access in front, the backup store and when
  the last backup succeeded, `BACKUP_AGE_RECIPIENT`, whether `CLOUDFLARE_API_TOKEN`
  reaches the backup database (a warning, `pending`, never a problem), the service tokens' expiry
  dates in `setup-state.json`, the Discord credentials and first-owner setting, the
  two sets of Access settings in `dashboard.env` (each whole or absent; the sync's
  token file present, not the analytics token, with its owner and mode in the host
  section), and
  the access sync when it is configured (paused, held, failing, a group changed by
  hand, or its token; the token's expiry date is shown on the Officers page).
  Whether the sign-in group and its place in the allow policy still exist in
  Cloudflare is what `scripts/setup preview` shows: verify has no token that can read them.
- **Never changes:** anything, on the host, in Cloudflare or in Discord.
- **Exit codes:** 0 no problem (every check ok, pending or for information); 1 a
  problem; 2 usage; 3 no problem, but something could not be checked. Each item under
  "Needs your attention" says what was found, what was expected and what to do. A
  `pending` item (Access report mode, until it is switched to enforce) is a step still to
  take, and items under "For information" need nothing now; neither changes the exit code.

## Recovery kit (`scripts/setup kit`)

The recovery kit is everything a restore on a new machine needs, with where each
item lives. Run it last, in a terminal on the host, after `scripts/setup apply`:

| Command | What it does |
| --- | --- |
| `scripts/setup kit --age-recipient age1…` | **Recommended.** You made the age key on the recovery workstation (`age-keygen -pq=false -o dashboard.agekey`; plain `age-keygen` on age 1.3 or older, as a post-quantum `age1pq1…` key is refused), so this host never sees the private key. The kit prints a short encrypted block. On that workstation, run `age -d -i <your key file>`, paste the block, and end the input (Ctrl-D on Linux and macOS; Ctrl-Z, then Enter, on Windows). age prints a code only that key opens. The kit writes `BACKUP_AGE_RECIPIENT` once you type the code back. A wrong code writes nothing |
| `scripts/setup kit` | Makes the age key in memory and shows the private key once, alone on its line, after you confirm the screen is private. You save that line as a file, press Enter (the screen is cleared), and paste the whole key back **from the file you saved**, hidden. Setup reads what you pasted with age's own parser: it must be the exact line an age key file holds (capital letters, nothing before or after it, not wrapped), and it must open what is encrypted to the recipient. Only then is `BACKUP_AGE_RECIPIENT` written. A copy that fails is refused with what is wrong with it, and you can fix the saved file and paste again, three tries in all. After the third, the kit writes nothing and discards the key: destroy the copy you saved, then run the kit again for a new key. No terminal, or Ctrl-C, writes nothing too |
| `scripts/setup kit --only-list` | Prints what the kit holds and where each item lives, without any value. Writes nothing and makes no key |

When `BACKUP_AGE_RECIPIENT` is already set, the kit never changes it and never
makes a key, whatever the flags. It shows the recipient and the rest of the kit.
Setup has no way to replace the recipient: backups made before a new one would
open only with the old key. Only an empty value and the template's `age1...` count
as unset; a `backup.env.example` you edited never does. If any line of
`backup.env`, commented out or not, names `BACKUP_AGE_RECIPIENT` next to something
else in a form setup cannot read as one plain `KEY=value` setting (`KEY: value`, a
commented-out recipient, two lines), the kit names the line and stops before it
makes a key: fix it by hand. `scripts/setup host --age-recipient` reads it the same
way. Before it makes a key, the kit also checks that the write would succeed.

**If the private key is lost, every backup is lost with it.** Whoever holds it
can read every backup. Keep it offline, with a second offline copy.

Secret values are printed only when both standard input and standard output are
a terminal, and only after you type `yes` to confirm that no one else can see the
screen. They are never printed to a pipe or a file, and never appear in an error.
The kit's container has no network, and Docker keeps no log of it
(`--log-driver none`). The deploy directory is writable only when the kit may
write `BACKUP_AGE_RECIPIENT`. A private key is never accepted as an argument, an
environment value or a file. If one is typed where a recipient belongs, the kit
refuses it without repeating it. Treat that key as exposed.

What setup does for a key it makes, and what it cannot do:

- The key exists only in the memory of the `dashboard setup kit` process, from the
  moment it is made until that process exits at the end of the run. Go cannot
  wipe a string, so it stays in that memory until the process ends.
- The process is marked not dumpable before the key is made, and its core size
  limit is set to zero. So a crash writes no core file, and processes without
  `CAP_SYS_PTRACE` cannot read its memory. Root on the host still can.
- On its way to your screen the key also passes through the host's `docker`
  command and Docker's own processes (`dockerd`, `containerd-shim`, which relay the
  terminal). Their buffers are not protected the same way.
- Setup cannot keep the kernel from writing that memory to swap. It warns when
  the host has swap on. Use `--age-recipient`, or a host with encrypted swap or none.
- The private key is shown on your terminal once. Setup then clears the screen and
  asks the terminal to drop its scrollback (`ESC[3J`). A terminal that ignores
  that, `tmux` or `screen` history, an SSH client's log or a session recorder may
  keep a copy. Setup cannot reach those. It says so on screen before the key
  appears, and names tmux or screen when `scripts/setup` runs inside one, so you
  can stop and use `--age-recipient` instead.
- The key you paste back is read hidden, so it does not stay on the screen.
- Setup checks that the copy you saved works. It cannot check that you pasted it
  from a file and not from the screen, so paste it from the file.

Setup restarts nothing. The backup service reads `backup.env` only when its
container is created. It then backs up at once (a new recipient counts as a missed
backup), and then on its schedule ([backup schedule](#backup-schedule)). So the first
backup encrypted to the new recipient happens at the first of these:

1. any `docker compose … up -d` from `server/deploy`, which recreates a service whose
   env file changed, for example
   `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate backup`;
2. the stack starts for the first time ([fresh install](deploy/fresh-install.md) step 6);
3. the updater, if you turned it on, installs a new image (it takes a backup first).

Until then, a backup container that is already running fails at each scheduled
backup, and retries every hour, because it has no recipient. A run that is declined or interrupted leaves backups off.

What the kit holds is listed in
[What to keep, and where](deploy/upgrade-existing.md#what-to-keep-and-where).
`scripts/setup apply` records the service tokens' names and expiry dates, and the
name prefix, in `server/deploy/setup-state.json` (no secrets; mode 0600, owner root;
ignored by git). The kit shows them from there. Before any apply has recorded them,
it says where Cloudflare shows them instead.

## Owner integration setup

Owners and officers with **Manage connections** open **Settings** → **Google accounts** to connect Google Drive and
the org Google Calendar and check the Drive root folder and quota, and **Settings** → **Connections** to see which host
integrations are configured. Pasting, replacing and removing keys there is for owners only.
The old `/setup` address and `/settings#advanced` open Connections. Other officers do not see these panels
and cannot read `GET /api/setup/status` (403). Status responses are not cached and contain no
credentials, webhook URLs or secret-file paths.

For Discord login, set `DISCORD_CLIENT_ID` and `DISCORD_CLIENT_SECRET_FILE`.
For invite DMs set `DISCORD_BOT_TOKEN_FILE`; for notifications set
`DISCORD_WEBHOOK_URL_FILE`; or paste either in Settings → Connections
([Keys saved in the dashboard](#keys-saved-in-the-dashboard)), as with the Google keys. SMTP needs `SMTP_HOST` and `SMTP_FROM`, with
`SMTP_USERNAME_FILE` and `SMTP_PASSWORD_FILE` for authentication. Cloudflare
uses `CLOUDFLARE_API_TOKEN_FILE` plus its account/resource IDs. Those secret
values stay in host files; Setup takes only the four connections listed above.

### Token sealing key

Stored Google tokens (officers' calendars, the organization calendar, Drive) are
sealed with AES-256-GCM under a key derived from `secrets/app/token-sealing-key`
(`TOKEN_SEALING_KEY_FILE` in `dashboard.env`), 32 random bytes in hex. `scripts/setup
host --yes` generates it once, on a new install and on a re-run for an existing one, in
the read-only `secrets/app` (owner 10001, mode 0400); it is never rotated or generated
inside the container. `scripts/setup check` and `verify` report it when missing,
`scripts/setup export` always carries it, and the recovery kit lists it: a database
restored without it keeps its Google grants only until they are reconnected.

Tokens stored before the key existed were sealed with a key derived from the Google
OAuth client secret. At every start with both the key and a client secret, before it
serves, the dashboard moves every such token to the sealing key in one durable
transaction (and any it reads in between). After the first start with the key, the
client secret can therefore be changed in the dashboard or in the host file without
disconnecting anyone. Tokens that open with neither key are left as they are and
counted in the log; their accounts must reconnect.

The database records a fingerprint of the key (an HMAC of a fixed text, not the key)
at the first start that finds Google tokens stored; a database without Google tokens
records none, and a fingerprint left in one is forgotten, since nothing depends on it. If
a later start finds another key, for example after a database restore on a new machine
where `scripts/setup host` made a new one, or cannot complete the check, the dashboard
rewrites nothing: Settings → Connections shows the error, Google connections and changes of the Google
OAuth client are paused, and the log says what to do. The `drive-backup` command makes
the same check and stops before reading or writing a token. Put the
original key back: move the current file aside (`mv secrets/app/token-sealing-key
secrets/app/token-sealing-key.replaced`), run `scripts/setup host --yes --secrets-stdin`
with `{"token-sealing-key": "<original value>"}`, and recreate the dashboard container.
Running `setup host` with the same value as the file already holds does nothing. If the
original key is lost, `docker compose exec dashboard /app/dashboard accept-sealing-key`
says how many stored Google grants the current key cannot open; run it again with
`--yes` to record the current key instead (the audit log records it, actor "host CLI"),
then recreate the container. Those accounts must be connected again.

Without the sealing key, tokens stay sealed with the client secret: the dashboard then
refuses to change the Google OAuth client, and a secret changed in the host file by hand
leaves them unreadable.
`BOOTSTRAP_OWNER_DISCORD_ID` and `BOOTSTRAP_OWNER_NAME` provision the initial
owner only; absence does not remove an existing owner.

Export status is read when the optional `drive_export_state` table exists.
The backup container owns `BACKUP_*` configuration; the app cannot inspect it.
Backup uploads and outbox age show "not installed" until the backup integration
publishes dashboard-readable status. A configured indicator confirms the
application has configuration, not that delivery or provider authentication
has succeeded. Use the last-run times and provider checks for operational proof.
