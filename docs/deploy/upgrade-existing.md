# Updates and recovery

Use this for the current Docker deployment. Complete [Fresh install](fresh-install.md)
and verify an off-host restore before enabling automatic updates. Host Compose commands
run from `server/deploy`; every production Compose command needs
`--env-file .env --env-file prod-image.env -f compose.cloudflare.yml`.

## Run `scripts/setup` on an install that already exists

An install made by hand, or by an earlier version of setup, can use `scripts/setup`
too: to check it, to fill a gap, or to get the recovery kit. Setup was built for
this: it **adopts** what exists and changes none of it. Its Cloudflare and Discord
steps have so far run only against simulations
([What setup has and has not been tested against](setup-testing.md)), so on a live
install go one read-only step at a time.

**Read first, in this order.** None of these writes anything:

```sh
<install-dir>/scripts/setup host --dry-run
<install-dir>/scripts/setup preview --token-file /root/setup/cloudflare-token
<install-dir>/scripts/setup kit --only-list
<install-dir>/scripts/setup verify
```

`preview` needs a Cloudflare API token; a read-only one is enough for it
([Fresh install, step C](fresh-install.md#c-preview-cloudflare-preview) lists the
permissions an apply needs). `verify` needs none.

**What "adopt" means.** Setup finds each piece the docs describe, by what
identifies it: the zone by `APP_URL`; the tunnel by the ID in the host's tunnel
token, then the hostname's DNS record, then its name; Access applications by
hostname and paths, then name; rules by phase and description, then expression;
the backup database and Worker by name. A piece it finds is `ok` and is used as it
is, or `drift` when it differs from the docs, with what was found, what was
expected and what to do. Two pieces that both match stop the run, naming both.
Only `create` lines are ever written, and only by `scripts/setup apply` after you
confirm.

**What setup never changes**, on any install:

- anything in Cloudflare that exists: Access applications and their policies, the
  members of a group, rules, DNS records, tunnel routes, the backup Worker (it is
  never uploaded again) and what is in the backup database;
- the global session length, unless it is unset and you pass
  `--allow-org-session-write`, and Bot Fight Mode, unless you pass
  `--allow-bot-fight-mode-off`;
- any value already in `.env`, `dashboard.env` or `backup.env`, any secret file
  (only `--rotate <name>` replaces one, on purpose), the image pin in
  `prod-image.env`, the Compose project name and the tunnel subnet;
- `BACKUP_AGE_RECIPIENT`, in any spelling: the kit shows it and makes no new key.

Setup never deletes, and never starts or restarts a service.

### Putting Access in front of a live install

An install that people already sign in to without Cloudflare Access (only the
dashboard's Discord sign-in in front) is the one case where `apply` changes who gets
in. It creates the Officers and Launchpad groups with **only** the emails you pass,
and puts the site behind them; it also puts `/api/ingest` and `/api/agent` behind
the services token. `preview` and `apply` say so on such an install, and `apply`
says how many emails each group will hold. Before you run `apply`:

1. **List everyone who signs in today.** Pass `--officers-email` for **every**
   officer, and `--launchpad-email` for every builder and mentor, each once
   (repeatable). Anyone left out gets no email code at the sign-in, so cannot reach
   the dashboard. You can add people later in Zero Trust → Access controls →
   Policies → Rule groups ([Cloudflare setup, step 2](cloudflare.md#2-turn-on-one-time-pin-and-create-the-groups)).
2. **Prepare the bots and agents.** Right after `apply`, give each program that
   calls `/api/ingest` or `/api/agent` (the check-in bot, the Luma import, the
   purchasing agent) the services token from `secrets/admin/` as the
   `CF-Access-Client-Id` and `CF-Access-Client-Secret` headers
   ([Cloudflare setup, step 5](cloudflare.md#5-create-a-service-token-for-bots)).
   Until then they are refused.
3. **Tell the officers.** From then on, the first visit in a browser asks for their
   email and a code sent to it, about once a month, before the Discord sign-in.

`apply` creates the Access pieces before anything that publishes the hostname, and
exits 3 ("Do not start the stack yet") if a line that decides who can reach the hostname is
left. Run `scripts/setup verify` afterwards: it checks that a request without
sign-in is stopped and that the services token gets through.

**Then, only if a line needs it:** `scripts/setup host --yes` to add a missing file
or setting, `scripts/setup apply` to create a missing Cloudflare piece (it prints
the plan again and waits for you to type the hostname), and `scripts/setup kit`
to see the recovery kit's values. Fix a `drift` or `conflict` line by hand as it
says; setup leaves it to you. Run `scripts/setup verify` again at the end.

## Approved updates and rollback

Every five minutes `scripts/update` compares `:prod` to `prod-image.env`. On change it
pulls the candidate by digest, stops the app and backup service to freeze writes, and requires a fresh
encrypted D1 snapshot plus download verification. Snapshot failure restarts the old app.
It keeps a temporary local SQLite checkpoint, applies candidate migrations to a second
copy, starts the candidate, and checks the real `/api/health` via `dashboard healthcheck`.
The backup service starts on the candidate only after app health succeeds, then the persistent image pin changes. Neither the tunnel nor
cloudflared is replaced by this command.

If startup or health fails after migrations could run, it stops the candidate, removes
the stopped database's WAL/SHM, restores the pre-update local checkpoint, starts the
previous digest and checks health. Keeping the decryption key off-host prevents decrypting a D1
snapshot automatically on the host, so immediate rollback uses the stopped local
checkpoint. A host/disk loss still requires the off-box restore. The checkpoint and
migration copy have the data volume's existing access controls and are removed after
success; these are temporary local working databases, not unencrypted remote backups.

Discord receives success, rollback or rollback-failed status without credentials or
subprocess logs. After successful rollback the rejected digest is recorded; the timer
skips it until `:prod` changes, protecting hourly backups from repeated failed-update
snapshots. Use `scripts/update --retry` only after resolving the cause. A failed rollback
retains the checkpoint for operator recovery. A host
crash halfway through an update needs operator inspection before restarting the timer:
keep the original pin and `.update-before.db`, compare the running digest, then restore
or complete the operation. The updater takes an exclusive host lock to prevent overlap.

Rehearse updates in an isolated compose project first. Approve A, then a good B, then a
deliberately unhealthy C. B must become healthy; C must return to B with the pre-C data
and pin intact. Never push a deliberately broken image to production's `:prod` tag.

## What to keep, and where

Keep these together in offline recovery storage, with a second offline copy.
`scripts/setup kit` shows each one at the end of setup, and
`scripts/setup kit --only-list` lists them later without values. A restore on a
new machine needs the first four rows.

| Item | Where it lives | What it is for |
| --- | --- | --- |
| Age private key (`AGE-SECRET-KEY-1…`) | Only where you saved it, never on the host | Decrypts every backup. **If it is lost, every backup is lost with it.** Whoever holds it can read them all |
| Backup sink URL | `backup.env`, `BACKUP_SINK_URL` | Where backups are uploaded and downloaded |
| Backup bearer | `secrets/backup/bearer` | The Worker's `BACKUP_BEARER_SECRET`, sent with every backup request |
| Backup Access client ID and secret (`dashboard-backups-host`) | `secrets/backup/access-client-id`, `secrets/backup/access-client-secret` | Get the backup service and a restore past Cloudflare Access on the backup hostname |
| Age public recipient (`age1…`) | `backup.env`, `BACKUP_AGE_RECIPIENT` | The backup service encrypts to it. It decrypts nothing |
| Services token client ID and secret (`officer-dashboard services`) | `secrets/admin/services-access-client-id`, `secrets/admin/services-access-client-secret` | Let bots and agents past Cloudflare Access. No container reads them, so these files are the only copy on the host |
| Service token expiry dates | Zero Trust → Access controls → Service credentials → Service Tokens | An expired backup token stops every backup |

On a new machine, restore with the [restore drill](#monthly-restore-drill)
command, using the items above. To move a working install instead, use
`scripts/setup export` and `scripts/setup import`. They never carry the age
private key.

## Monthly restore drill

On an isolated recovery workstation, check out this repository and start at its
root. Install Python 3 and the age CLI. Configure `BACKUP_SINK_URL` and the sink's
Access/bearer credentials using `BACKUP_ACCESS_CLIENT_ID_FILE`,
`BACKUP_ACCESS_CLIENT_SECRET_FILE`, and `BACKUP_BEARER_SECRET_FILE`. These paths
must point to protected files on the recovery workstation, not the container paths
from production `backup.env`. Obtain the offline age identity. Run:

```sh
DB_PATH=./drill-lock.db scripts/restore-from-d1 --snapshot latest \
  --identity /offline/dashboard.agekey --output ./restored.db
```

The command refuses to overwrite, verifies ciphertext SHA-256 and length before age
decryption, gunzips, and requires `PRAGMA integrity_check = ok` before installing the file.
Use an isolated dashboard instance with no production integrations to check representative
records. Record snapshot ID/date, hash/integrity result and elapsed recovery time; delete
the drill's plaintext copy and unmount the offline identity. Separately decrypt a weekly
membership SQL export and import it into a local D1 database, never into the live mirror.

The alternative systemd backup script now requires an absolute `BACKUP_DIR`, a public
`BACKUP_AGE_RECIPIENT` and the age CLI. It sets umask 0077, verifies a private temporary
SQLite snapshot, and keeps/transmits only `.db.gz.age` artifacts. `BACKUP_REMOTE` is an
executable hook receiving the ciphertext filename as one argument. Migrate pre-existing
plaintext backups off-box; the script neither sends nor silently deletes them. See [systemd setup](other-setups.md#pi-under-systemd-without-docker)
for that alternative deployment.

## Interrupted update recovery

`scripts/update` durably writes `update-recovery-required.json` before attempting a stop.
If the host or rollback fails, every later poll refuses to update, including `--retry`.
Keep this marker and `/data/.update-before.db`; checkpoint refuses to overwrite an
existing checkpoint and rollback preserves it until successful recovery or commit.

Disable the update timer and stop both dashboard and backup services. Read the marker's
previous/candidate pins and the actual `prod-image.env`. If the candidate pin was committed,
verify its DB and health before deciding to retain it. Otherwise restore the original
checkpoint using the previous image's `dashboard-backup rollback` with both services
stopped, or restore the verified D1 ciphertext off-box if the checkpoint is unavailable.
Start the chosen pinned services, check health and data, and persist the matching
`prod-image.env`. Only after recovery is verified, run `dashboard-backup cleanup` against
the stopped maintenance files, remove `update-recovery-required.json`, then re-enable
the timer. Never delete the marker just to make another poll proceed. A pre-swap sink
outage that recovers normally is retried automatically; candidate migration/startup
failures are rejected after successful rollback.

Complete the [live Free-plan CPU and usage rehearsal](../deployment.md#live-free-plan-rehearsal)
before enabling unattended backups and updates.
