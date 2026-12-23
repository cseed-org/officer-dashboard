# `scripts/setup` reference

What each command of `scripts/setup` reads, writes and refuses. To install, follow
[Fresh install](fresh-install.md#install-with-scriptssetup), which runs them in order. For an
install that already exists, see
[Updates and recovery](upgrade-existing.md#run-scriptssetup-on-an-install-that-already-exists).

`scripts/setup` runs on the Linux host, as root, from any directory. It needs Python 3.11 and
Docker, checks the host, and runs `dashboard setup` from the pinned image. It never deletes
anything, never replaces a value or file that exists, and never starts or restarts a service. The
one exception is `install-units --enable-updates`: the timer it turns on runs the updater, which
restarts the stack.

## Commands

| Command | Writes | Never changes | Exit codes |
| --- | --- | --- | --- |
| `check [--image IMAGE]` | nothing | anything | 0 ready; 1 a prerequisite is missing |
| [`host --dry-run`, `host --yes`](#host-files) | with `--yes`: `.env`, `dashboard.env` and `backup.env` from their templates, the `secrets/` directories and files, the backup bearer, the token sealing key, and `prod-image.env` when it is missing | a value or secret file that exists (only `--rotate NAME` replaces a secret), an image pin, the Compose project name and tunnel subnet of an existing install, `BACKUP_AGE_RECIPIENT` | 0 done (`missing` and `conflict` lines may remain); 1 failed; 2 usage |
| [`preview [--token-file FILE]`](#preview) | nothing, on the host or in Cloudflare | anything | 0 read, whatever the plan says; 1 the token is refused or the read failed; 2 usage |
| [`apply [--yes] [--token-file FILE] [--access-sync-token-file FILE]`](#apply) | in Cloudflare, only what is missing, after you confirm; on the host, the secrets Cloudflare hands out, the backup and Access settings, and `setup-state.json` | anything else that exists | [0 to 3](#exit-codes) |
| [`discord [--dry-run \| --yes]`](#discord) | with `--yes`: `DISCORD_CLIENT_ID`, the client secret and the optional bot token | a value that is set (`conflict`); the Discord application | 0 done; 1 failed or refused by Discord; 2 usage |
| [`discord connect [--dry-run]`](#discord) | the first owner and the notification webhook files | the same | the same |
| [`kit [--age-recipient age1… \| --only-list]`](#recovery-kit) | `BACKUP_AGE_RECIPIENT`, only while it is unset | a recipient that is set | 0 done; 1 refused or failed (nothing written); 2 usage; 130 interrupted |
| [`export [--out FILE] [--to-recipient age1…]`](#export-and-import) | one new encrypted bundle, mode 0600 | the install; a file at the bundle's path | 0 done; 1 refused or failed (no bundle kept); 2 usage |
| [`import FILE [--dry-run]`](#export-and-import) | the bundle's files, into this deploy directory | any file that exists: a difference is a conflict, and nothing is written | 0 done or nothing to do; 1 refused or failed; 2 usage |
| [`verify`](#verify) | nothing | anything | 0 no problem; 1 a problem; 2 usage; 3 no problem, but something could not be checked |
| `install-units [--enable-updates \| --no-enable-updates]` | the two updater units in `/etc/systemd/system`; turns the timer on only when you say yes | a unit that differs from the one it would write (`conflict`) | 0 done; 1 refused |

`check` stops on rootless Docker, `userns-remap` and SELinux enforcing, which break the owners
(UID 10001 and 65532) the containers need. It only prints a `Note:` for a missing or misowned
`secrets/app-managed` or a missing token sealing key.

Every container setup starts has a read-only root filesystem, no logging by Docker and only the
capabilities and mounts its command needs. `host`, `kit`, `export` and `import` have no network.

## Host files

`host` takes these values as flags: `--app-url`, `--backup-hostname`, `--discord-client-id`,
`--owner-discord-id`, `--owner-name` and `--age-recipient`. A missing env file is created from its
`*.example` template with mode 0600; an existing one keeps its mode and owner. A symlinked env
file, secret file or secret directory is reported and left alone. Each missing input is listed as
`missing`, with the flag or step that supplies it. On a complete install `host` prints
`nothing to do`.

**Project name and subnet.** The Compose project name selects the data volume, so setup never
chooses `COMPOSE_PROJECT_NAME` or `TUNNEL_NET`. Pass `--compose-project-name` and `--tunnel-net`
for a new install that shares its host with another. If Docker already uses the values in effect
for something setup cannot prove is this install, it stops before writing, lists what uses them
and asks for both.

**Secrets** are never flags. `--secret NAME=FILE` reads a file on the host and `--secret NAME=-`
asks without echo.

| Name | Host file | Owner |
| --- | --- | --- |
| `discord-client-secret` | `secrets/app/discord-client-secret` | 10001 |
| `discord-webhook-url` (optional) | `secrets/app/discord-webhook-url` | 10001 |
| `discord-bot-token` (optional) | `secrets/app/discord-bot-token` | 10001 |
| `token-sealing-key` | `secrets/app/token-sealing-key` (generated once: 32 random bytes, hex; see [Token sealing key](../configuration.md#token-sealing-key)) | 10001 |
| `tunnel-token` | `secrets/tunnel-token` | 65532 |
| `backup-discord-webhook-url` (optional) | `secrets/backup/discord-webhook-url` | 10001 |
| `backup-bearer` | `secrets/backup/bearer` (generated: 32 random bytes, hex) | 10001 |
| `backup-access-client-id` | `secrets/backup/access-client-id` | 10001 |
| `backup-access-client-secret` | `secrets/backup/access-client-secret` | 10001 |

- Secret files get mode 0400. `secrets/` is root's, mode 0711. `secrets/app`, `secrets/backup` and
  `secrets/app-managed` ([keys saved in the dashboard](../configuration.md#keys-saved-in-the-dashboard))
  belong to 10001, mode 0700. Secrets no container reads go to `secrets/admin/`, root only.
- An optional secret also enables its `*_FILE` line in `dashboard.env` or `backup.env`.
- `host` never writes `secrets/app/cloudflare-access-sync-token` or its setting, which
  [`apply`](#sign-in-sync-and-access-verification) installs. It does report a wrong owner or mode.
- To replace a secret on purpose: `host --yes --rotate NAME --secret NAME=FILE`. For the
  notification webhook, rotate `discord-webhook-url` and `backup-discord-webhook-url` together.

## Discord

Creating the Discord application and registering its redirect `<APP_URL>/auth/callback` (**OAuth2**
→ **Redirects**) stay manual: Discord has no API for them. `scripts/setup discord` prints the exact
redirect.

**`discord`** reads the client ID, client secret and bot token from `--client-id-file`,
`--client-secret-file` and `--bot-token-file`, from the host files when they are already stored, or
typed hidden. `--no-bot-token` skips the bot token. It checks the values with Discord first, and a
refusal stops the run with nothing written. With a bot token it also says whether the redirect is
registered. The bot's invite link asks for no permissions: it only opens direct messages, which
needs a shared server.

**`discord connect`** runs once the dashboard is up. It prints one Discord link that asks for your
user ID (`identify`) and a webhook in a channel you pick (`webhook.incoming`), or only for what is
still missing.

- The link works for 10 minutes, and its code is shown once. A restart of the dashboard ends every
  link made before it. `connect` prints a new link when needed.
- **The code is a credential.** Paste it only into the terminal that printed the link and never
  send it to anyone. If you see the sign-in error before you used the link yourself, someone else
  may have opened it: tell the dashboard owner.
- Setup shows the Discord account that approved and writes it as the first owner only after you
  type `yes`. The dashboard makes that account the owner at its next start, while it has no owner
  ([ownership and recovery](../roles-and-permissions.md#dashboard-ownership-and-recovery)).
- The webhook goes to `secrets/app/discord-webhook-url` and `secrets/backup/discord-webhook-url`.
  Each approved link makes a new webhook in Discord. Delete an extra one in that channel's
  settings, under **Integrations** → **Webhooks**.
- It restarts nothing. Run the command it prints, which recreates the services whose files changed.

Use one Discord application for each install, staging included: installs that share one accept each
other's setup links.

## Preview

`preview` reads your Cloudflare account with `GET` requests only and lists each piece of
[Cloudflare setup](cloudflare.md) and the backup Worker as `ok`, `create`, `drift` (differs from
the docs), `unknowable` (cannot be read) or `manual` (needs a person). A missing permission or a
Cloudflare server error makes only the lines it affects `unknowable`.

| Setting | Meaning |
| --- | --- |
| `CLOUDFLARE_SETUP_TOKEN_FILE` in `.env`, or `--token-file FILE` | file holding setup's Cloudflare API token. Without either, setup asks for it without echo. The setting is relative to the deploy directory, the flag to the current one. Never the same token as `CLOUDFLARE_API_TOKEN` |
| `APP_URL` (`--app-url`) | the dashboard origin to check |
| `BACKUP_SINK_URL` (`--backup-hostname`) | its host is the backup Worker's hostname. Default: `backups.<parent domain>` |
| `TUNNEL_TOKEN_FILE` (`--tunnel-id`) | only the tunnel ID is taken from the token. Setup finds the tunnel by that ID, then by the hostname's DNS record, then by the name `officer-dashboard`, and reports any that disagree |

Other flags: `--officers-group`, `--launchpad-group` (empty for none), `--signin-group`, `--json`,
and `--name-prefix`, which prefixes every resource name for a staging install. A staging install
also needs its own `APP_URL`: on the real install's hostname, setup finds the real install's
resources and marks them as drift.

`preview` works with a token that has only read permissions. Without the launcher, from
`server/deploy`:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  run --rm --no-deps --entrypoint /app/dashboard dashboard \
  setup --dry-run --backup-hostname backups.example.org
```

The `dashboard` service sees neither `backup.env` nor the tunnel token file, so pass the backup
hostname, and `--tunnel-id` to match the tunnel by ID.

## Apply

`apply` creates what the preview lists as `create`: the tunnel, its route and DNS record, the
One-time PIN login, the Access groups, applications and service tokens, the three zone rules, and
the backup database and Worker. The token's permissions are in
[Fresh install, step C](fresh-install.md#c-preview-cloudflare-preview); `dashboard setup -h` prints
older names for some of them. When one is missing, setup stops, names it and prints the list.

```sh
<install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token \
  --access-sync-token-file <values-dir>/cloudflare-access-sync-token \
  --officers-email you@example.org --launchpad-email mentor@example.org
```

- **Order.** `host --yes` comes first; `apply` refuses to start without its files, and without
  `TUNNEL_TOKEN_FILE=./secrets/tunnel-token` in `.env`. Start the stack only after `apply` says you
  may: cloudflared must not run before the Access applications exist.
- **Confirmation.** It prints the plan and asks you to type the dashboard hostname. `--yes` skips
  the question. Without a terminal and without `--yes` it changes nothing and exits 1. It reads the
  account again just before the first write and stops if the plan changed.
- **One at a time.** A second `apply` in the same deploy directory stops before it reads anything.
- **Safe to repeat.** A stopped run can be started again: it reads the account first and creates no
  second copy.
- **Options.** `--officers-email` and `--launchpad-email` (repeatable) are the first members of a
  group setup creates; the members of an existing group are never changed. `--signin-group NAME`
  adopts a sync group made by hand under another name. Two account- or zone-wide settings stay
  manual unless you pass `--allow-org-session-write` or `--allow-bot-fight-mode-off`.

**What it changes in something that exists.** Only these:

- One more include in the `Officer Dashboard` allow policy, for the sign-in group, and only when the
  policy is exactly the one the guide describes. A reusable policy that other applications share is
  not edited; the plan prints the step to do by hand.
- A new route in an existing tunnel. Cloudflare replaces the tunnel's whole configuration for this.
- The `DISCORD_WEBHOOK_URL` secret of an existing backup Worker that has none, when
  `secrets/backup/discord-webhook-url` exists.

Before the first two it saves the old values to a `cloudflare-restore-*.json` record in the deploy
directory, and removes the record once a check shows nothing else changed. If another value did
change, it prints the old ones, and later runs stop with the record's path while that is unresolved.

### Secrets Cloudflare hands out

Each goes straight into its file, mode 0400, and is never printed:

| Secret | Host file | Owner |
| --- | --- | --- |
| tunnel token | `secrets/tunnel-token` | 65532 |
| services token client ID and secret | `secrets/admin/services-access-client-id`, `secrets/admin/services-access-client-secret` | root |
| backup token client ID and secret | `secrets/backup/access-client-id`, `secrets/backup/access-client-secret` | 10001 |

If a file already exists, setup leaves it, saves the new value as
`secrets/admin/<name>.<UTC time>` and stops, because the install still reads the old one. The
message gives the `mv` and `chown` command that puts the new value in place, and every later run
refuses to start until you ran it. If a client secret is on the host without its client ID, every
run lists the ID as `missing`, with where to copy it from, and exits 1.

The services token is for the Discord bot, the Luma import and the purchasing agent; no container
reads it. It does not expire, so rotating it is your job: Zero Trust → **Access controls** →
**Service credentials** → **Service Tokens** → `officer-dashboard services` → **Rotate**, then give
the bots the new secret.

### Sign-in sync and Access verification

After the Cloudflare steps, `apply` writes two sets of settings into `dashboard.env`. Each set is
written whole or not at all, because the dashboard does not start on a partial one. A setting that
holds another value is a `conflict`: it is kept, and nothing of its set is written. A setting that
is commented out counts as missing and is written again.

| Set | Settings | Written when |
| --- | --- | --- |
| Access verification | `CLOUDFLARE_ACCESS_TEAM_DOMAIN`, `CLOUDFLARE_ACCESS_AUD`, `CLOUDFLARE_ACCESS_SERVICE_AUD`, and `CLOUDFLARE_ACCESS_MODE=report` when this run turns verification on and no mode is set | the Officer Dashboard application and its services application read back, with a team domain and two different audience tags. A mode that is set is never changed |
| Sign-in sync | `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_GROUP_ID`, `CLOUDFLARE_ACCOUNT_ID` | the sign-in group exists, the allow policy includes it, and the sync's token file is on the host with owner 10001 and mode 0400 |

You create the sync's token yourself ([Cloudflare setup, step 11](cloudflare.md#create-its-token))
and pass its file with `--access-sync-token-file`. Setup installs it as
`secrets/app/cloudflare-access-sync-token` and never replaces one that exists. It refuses the setup
token or the analytics token (`CLOUDFLARE_API_TOKEN`) in its place. Without the flag everything
else is still done and the sync stays off. Restart the dashboard to load new settings.

### What it reports

At the end `apply` lists what it created and where each secret is. **Needs your attention** has
every item you can act on, each with what was found, what was expected and what to do, the way that
changes least first. **For information** lines need nothing.

### Exit codes

- **0:** every step read back `ok`, or there was nothing to create. You may start the stack.
- **1:** it stopped, was not confirmed, or a secret file is missing. Also when the last check of the
  whole account fails: the steps are done then, but the Access and backup settings are not written
  until you run `apply` again.
- **2:** a usage error.
- **3:** every step read back `ok`, but do not start the stack yet: a line that decides who can
  reach the hostname is unresolved, or the tunnel runs from a local cloudflared `config.yml` that
  setup cannot read. Resolve the first and run `apply` again. For the second, check by hand that
  its ingress sends the hostname to `http://dashboard:8090`.

### The backup Worker

The image carries the Worker from `server/deploy/backup-sink`, so the host needs no Node.

- **Order.** The D1 database, its tables, then the Worker. The custom domain comes last, after the
  backup hostname's Access application and service token read back `ok`, so the hostname is never
  public without Access.
- **Database.** Tables are created only in a database that has none. A database with tables is never
  altered: it is `ok` when they match the Worker's migrations and `drift` otherwise, with the steps
  to finish by hand. A preview cannot check this and shows `unknowable`.
- **Worker.** Setup uploads one only when no Worker of that name exists. It never uploads over an
  existing one, because that replaces its script, bindings and secrets: to move one to the image's
  revision, [redeploy it](backups.md#redeploy-the-backup-worker). A difference in the database
  binding, compatibility settings or revision is `drift`. A Worker deployed without the revision
  label shows `unknowable`. One without the bearer secret is a `manual` step.
- **Custom domain.** Any DNS record on the backup hostname stops the run before the first write:
  setup never removes a record.
- **Limits.** It stops before writing when the account is at the Workers Free limit of 10 D1
  databases or 100 Workers.
- **`backup.env`.** Setup writes `BACKUP_SINK_URL` and the three `*_FILE` keys once the domain reads
  back `ok`. It never writes `BACKUP_AGE_RECIPIENT`; backups fail until that is set.

## Recovery kit

The kit is everything a restore on a new machine needs ([the list](backups.md#what-to-keep-and-where)).
Run it last, in a terminal on the host, after `apply`.

- **`kit --age-recipient age1…` (recommended).** You made the key on the recovery workstation, so
  the host never sees the private one. The kit prints a short encrypted block. On the workstation
  run `age -d -i <your key file>`, paste the block and end the input (Ctrl-D; on Windows Ctrl-Z,
  then Enter). Type the code age prints back into the kit, which then writes
  `BACKUP_AGE_RECIPIENT`. A wrong code writes nothing.
- **`kit`.** Makes the key in memory and shows the private key once. Save it, press Enter, then
  paste the whole key back **from the file you saved**. Only a copy that works gets
  `BACKUP_AGE_RECIPIENT` written. After three failed tries nothing is written and the key is
  discarded: destroy the copy you saved and start again.
- **`kit --only-list`.** Lists what the kit holds and where, without values.

Make the key with `age-keygen -pq=false -o dashboard.agekey`. On age 1.3 or older, plain
`age-keygen -o dashboard.agekey` makes the same kind. A post-quantum `age1pq1…` key is refused.

**If the private key is lost, every backup is lost with it.** Whoever holds it can read every
backup. Keep it offline, with a second offline copy.

- Setup never replaces a recipient that is set: earlier backups open only with their own key. A
  `BACKUP_AGE_RECIPIENT` line it cannot read as one plain `KEY=value` stops the kit; fix it by hand.
- Secrets are printed only to a terminal, after you type `yes`. Never give the private key as an
  argument; if you do, treat it as exposed.
- A key the host makes can still leave traces: root can read the process's memory, the kernel may
  swap it out, and tmux, `screen`, an SSH client's log or a session recorder may keep the screen.
  Setup warns about swap, tmux and screen. `--age-recipient` avoids all of this.
- Setup restarts nothing. Until the backup container is recreated it keeps its old settings and a
  scheduled backup without a recipient fails. Recreate it, and it backs up at once:

  ```sh
  docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate backup
  ```

`apply` records the service tokens' names and expiry dates and the name prefix in
`server/deploy/setup-state.json` (no secrets, mode 0600). The kit and `verify` read them there.

## Export and import

For the steps in order, see [Move to another machine](upgrade-existing.md#move-to-another-machine).

**A bundle holds** `.env`, `dashboard.env`, `backup.env`, `prod-image.env`, `setup-state.json` and
everything under `secrets/`, with each file's size, SHA-256, mode and owner. A `*_FILE` setting that
names a file outside `secrets/` gets a warning: copy that file by hand. An absolute path in
`TUNNEL_TOKEN_FILE` gets one too: point it at `./secrets/…` if the new install lives elsewhere.
Export stops if it cannot carry the token sealing key or the Google client secret.

**It never holds:**

- the database, which moves by backup and restore;
- the backup age private key. Export stops if a file in the deploy directory looks like
  one, but cannot recognise a key that is itself encrypted or compressed;
- registry credentials;
- the Cloudflare setup token, when `CLOUDFLARE_SETUP_TOKEN_FILE` names it or its file is named
  `cloudflare-setup-token…`. A copy under another name is not recognised, so keep that token outside
  the deploy directory;
- the updater's lock and state files.

**Encryption.** A bundle is one age file. Export generates a passphrase and shows it once, on the
terminal; you cannot choose your own. With `--to-recipient age1…` it encrypts to that key instead,
and import reads the identity from `--identity FILE` (outside the deploy directory) or asks for it.
The plaintext stays in the container's memory, with swap off. A terminal recorder still captures
the passphrase, so run export in a plain terminal.

**Import** checks the whole bundle before it writes: it must decrypt, and every entry must be a
regular file at an allowed path that matches the manifest. It prints the bundle's SHA-256 and the
image it pins. Compare the SHA-256 with the one export printed: the encryption shows that the
bundle was not changed, not who made it.

- If any file here differs from the bundle, nothing is written, not even the missing files. Files
  the bundle does not list are not checked. An env setting counts as the same only when it is
  written the same way.
- If a write fails part way, the files already written are complete; run import again.
- A `leftover` line names a temporary file of an interrupted write in `secrets/`. Look at it and
  delete it once you are sure nothing uses it.
- Before it writes a tunnel token it needs your confirmation that the old host is stopped: type
  `stopped <hostname>`, or pass `--old-host-stopped <hostname>` without a terminal.
- It never runs `migrate`, starts a service or rotates the tunnel token. It ends with the steps
  that remain.

## Verify

`verify` tests a finished install and asks for no Cloudflare token. It checks:

- the host files: owners, modes and lines setup cannot read;
- the services, and the dashboard through its hostname with Access in front;
- the backup store, the Worker's revision, the last backup and `BACKUP_AGE_RECIPIENT`. The last
  backup may be one interval plus two hours old: 3 hours for `hourly`, 8 for `6h`, 26 for `daily`.
  It is `could not check` while the backup service is not running;
- whether `CLOUDFLARE_API_TOKEN` reaches the backup database (a `pending` warning);
- the service tokens' expiry dates, from 30 days before;
- the Discord credentials and the first-owner setting;
- the two sets of Access settings and the state of the sign-in sync.

Whether the sign-in group and its place in the allow policy still exist is what `preview` shows:
`verify` has no token that can read them.

`pending` is a step still to take, such as Access report mode; **For information** needs nothing.
Neither changes the exit code. A run repeated within a minute can report "could not check", because
its requests count against the dashboard's rate limits.
