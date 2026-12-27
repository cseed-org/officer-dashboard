# Backups

How the Docker install backs up its database, what it keeps, and how to restore and rehearse. The
systemd install has its own nightly script ([Other setups](other-setups.md#pi-under-systemd-without-docker)).
To set backups up, use [Fresh install](fresh-install.md); settings are in
[Configuration](../configuration.md#backups-encrypted-d1-snapshots).

The backup service takes a consistent copy of the SQLite database, compresses it, encrypts it to
the age public key and uploads it through the backup Worker to a Cloudflare D1 database of its own.
On a second schedule the dashboard also stores the same encrypted file in Google Drive. The backup
service has only the public key; [the private key](#the-private-key) opens the backups. Receipts
and design files are in Drive, not in these backups.

## Schedule

| Copy | Choices | Default |
| --- | --- | --- |
| Cloudflare D1 | `hourly`, `6h` (00:00, 06:00, 12:00, 18:00 UTC), `daily` | `daily` at 03:00 UTC |
| Google Drive | `off`, `weekly` (ISO week), `monthly` | `monthly` |

Someone with **Manage connections** changes it in **Settings** → **Backups**. The hour of the daily
backup is only shown there: change it with `d1UtcHour` in `PUT /api/settings/backups`
([API](../api.md#backup-schedules)). The backup service picks a change up within a minute.

The schedule lives in the dashboard database (`backup_settings`). `BACKUP_D1_SCHEDULE`,
`BACKUP_D1_UTC_HOUR` and `BACKUP_DRIVE_SCHEDULE` in `backup.env` only fill it the first time the
backup service finds none; after that they are ignored. An invalid value there stops the service
with an error that names the variable. To see the schedule in effect, from `server/deploy`:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  exec -T backup /app/dashboard-backup schedule
```

A failed backup is tried again at the start of the next hour. When the snapshot is stored but the
work after it fails (the daily promotion or the weekly membership export), only that work is tried
again each hour, until the next backup or a restart. A service that starts after missing its slot backs up at once.
A successful backup logs nothing: check **Settings** → **Backups** or `scripts/setup verify`, or run
one by hand, which prints the snapshot's ID:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml run --rm --no-deps backup backup
```

A backup by hand goes to D1 only. Only scheduled backups make the Drive copy.

## Retention in the backup Worker

- **Daily:** the newest 30, plus the first snapshot of each of the 12 most recent calendar months.
  On `hourly` and `6h`, the first snapshot of each UTC day becomes the daily one.
- **Hourly:** on `hourly` and `6h`, the newest 48, or 24 under storage pressure, with an alert.
  On `daily`, the only hourly snapshots are the updater's pre-update snapshot and backups run by
  hand. **Each is deleted once it is 48 hours old**, unless it is the newest hourly snapshot and no
  daily one is newer.
- **Weekly membership export** (`d1-weekly`): the newest 4.

The first copy of each hour, day and week within these limits stays, however many are uploaded after it. The
Worker sets a snapshot's time, not the uploader.

**When storage runs short, copies go early,** in this order: more than one of the same hour, day or week,
hourly ones, daily ones older than a week and weekly exports, up to four hourly ones of the last 24 hours,
monthly ones, and last the daily ones of the newest seven days. Within a group the oldest goes first. The
newest of each kind always stays.

- With snapshots over about 4 MB, `hourly` and `6h` therefore keep only a few hourly copies, beside the daily
  and monthly ones.
- Of the last 24 hours, a copy made more than five minutes after the hour stays first: the updater's, or one
  made by hand. **With snapshots over about 10 MB on `hourly` or `6h`, it can be gone after the next two
  backups.** [Download it](#monthly-restore-drill) if you may need it.

An upload that stopped half way is removed when the next backup starts. So **two hosts must not back up to one
store:** each would stop the other's uploads.

A change from `hourly` or `6h` to `daily` prunes many hourly snapshots over the next days, which
sends the "pruned" alert below. If the change comes while a daily promotion waits to be tried again,
that UTC day can end without a daily snapshot.

## Alerts from the backup Worker

With its `DISCORD_WEBHOOK_URL` secret (`scripts/setup apply` sets it from
`secrets/backup/discord-webhook-url`), the Worker itself reports:

- **a snapshot is read:** its ID, kind and creation time. A restore drill sends one;
- **requests with a missing or wrong bearer:** at most one alert in five minutes, with a count;
- **a prune deletes more than three snapshots.** Ordinary pruning rarely does: it is usually a change of
  schedule, or storage pressure on `hourly` and `6h`;
- **more daily, weekly or monthly copies than usual are removed before their time to make space:** more than
  twelve in seven days, or more than two monthly copies in four weeks. The database has grown, or someone is
  misusing the backup credentials. **This alert can't be turned off.** If the database did not grow, replace the
  bearer and the Access service token, and check the [snapshots in the store](#find-a-snapshots-id).
  Hourly copies are not counted.

**A loss below those limits looks like ordinary use of a full store.** Up to twelve daily or weekly copies in
seven days, even in one day, can go without the alert that can't be turned off. Misuse kept up for a month
that way costs about a fifth to a half of the daily and weekly copies. Look at the
[list of snapshots](#find-a-snapshots-id) now and then.

Each alert gives the time, country and network number, never an IP address, header or URL. A request
without the Access service token never reaches the Worker: it shows only in Cloudflare's Access
authentication logs.

The backup service sends its own alerts through the webhook in `backup.env`, including one when the
Worker is older than the image needs. That one is sent once per pair of revisions and stops no backup.
Each other alert can be turned off in
[Discord messages](../configuration.md#discord-messages).

## Redeploy the backup Worker

**An update of the dashboard does not update the Worker,** and `scripts/setup apply` never uploads over an
existing one. Do this when `scripts/setup verify` or Discord says that the Worker's revision is too old.
Backups continue meanwhile. Revision 7 protects older snapshots from misuse of the upload credentials: until
you deploy it, they can still be removed that way.

1. **Make a short-lived Cloudflare token** (**Manage account** → **Account API tokens** → **Create
   token** → **Create custom token**), limited to your account and expiring in a day, with
   **Account** → **Workers Scripts** → **Edit** and **Account** → **D1** → **Edit**. If the deploy
   fails with a routes or permission error, add **Zone** → **Workers Routes** → **Edit** on the
   dashboard's zone and deploy again.
2. **Get the Worker that belongs to the running version**, on a computer with Node. `<version>` is
   the release's number. For a version `…-dev+<commit>`, check out that commit instead:

   ```sh
   git clone https://github.com/cseed-org/officer-dashboard.git
   cd officer-dashboard
   git checkout v<version>
   cd server/deploy/backup-sink
   ```

3. **Edit `wrangler.toml`:**
   - `database_id`: your backup database's ID, from **Storage & databases** → **D1**.
   - The backup hostname, as in [Fresh install step 4](fresh-install.md#4-prepare-encrypted-backups),
     item 6.
   - `name` and `database_name`, only if setup ran with `--name-prefix`: the real names in
     Cloudflare. Otherwise Wrangler creates a second Worker beside yours. The prefix is
     `name_prefix` in `server/deploy/setup-state.json` on the host.
4. **Apply the migrations, then deploy.** Always run the migration line; with nothing to apply it
   changes nothing. The `read` line shows no prompt: paste the token and press Enter.

   ```sh
   npm ci
   read -rs CLOUDFLARE_API_TOKEN && export CLOUDFLARE_API_TOKEN
   export CLOUDFLARE_ACCOUNT_ID=<your account ID>
   npx wrangler d1 migrations apply BACKUPS --remote
   npx wrangler deploy --keep-vars --var "SINK_REVISION:$(sed -n 's/^const SINK_REVISION = \([0-9]*\);.*/\1/p' src/index.ts)"
   unset CLOUDFLARE_API_TOKEN
   ```

   The deploy keeps the Worker's secrets and other variables. `SINK_REVISION` is the label
   `scripts/setup preview` reads.
5. **Check:** `<install-dir>/scripts/setup verify` shows **backup Worker revision** as `ok`. Delete
   the token in Cloudflare.

## Capacity

The Worker enforces these limits itself:

| Limit | Value |
| --- | --- |
| One snapshot, encrypted | 24,700,000 bytes: 13 chunks of at most 1,900,000 |
| Snapshots stored | 100 |
| Storage | 450,000,000 bytes, by reservation and by physical size |
| Writes a day (UTC) | 40,000 reserved; each snapshot reserves `100 + 20 × chunks` |
| Uploads a day (UTC) | 200 |

A snapshot reserves `2 × (size rounded up to 4,096 + chunks × 8,192 + 16,384)` bytes. The default
schedule keeps at most 46 copies plus recent hourly ones; `hourly` and `6h` keep up to 94. An
oversized or refused upload alerts and stops. It never falls back to plaintext or another service.
The backup service warns at 350 MB stored, and at 20,000 reserved writes a day, which is 70% of the
free plan once 50,000 writes are left for other databases.

**The Worker cannot see or limit the rest of the account,** which shares the free quota. Over it,
Cloudflare refuses queries until the next UTC day.

- The limits above assume that membership and all other apps together stay below 50,000 writes, 4 million
  reads and 80,000 Worker requests a day, and 4.5 GB. Check the account's metrics before you enable
  backups and after each weekly membership export.
- The backup service also passes the Discord settings to the Worker every minute: up to 1,440 writes a day
  that the 40,000 do not count.
- Never give the Worker the account's API token to measure this.

Compare the limits with Cloudflare's current [D1 limits](https://developers.cloudflare.com/d1/platform/limits/),
[D1 pricing](https://developers.cloudflare.com/d1/platform/pricing/) and
[Workers limits](https://developers.cloudflare.com/workers/platform/limits/).

### Live Free-plan rehearsal

Workers Free allows 10 ms of CPU per request, which local Wrangler does not enforce. Before you
enable unattended backups and updates, test the real Worker on its real hostname:

1. Upload the largest snapshot you expect, up to 13 full chunks. Exercise reservation, prune, chunk
   upload, commit (which hashes every chunk), download and daily promotion.
2. In the Worker's metrics and logs, note the CPU time of each route, cold and repeated, and look
   for CPU-limit errors. Record the maximum with the snapshot size, chunk count, date and revision.
3. Keep the schedule running for 24 hours and watch the account's requests, D1 reads, writes and
   storage.

If a route does not stay below 10 ms, back up less data and test again.

## The Google Drive copy

The first scheduled backup of each month (or ISO week) is also put in `drive-outbox/` beside the
database: the same encrypted file, `dashboard-<YYYY-MM>.db.gz.age` or
`dashboard-<YYYY>-W<ww>.db.gz.age`, with a manifest. The dashboard uploads it every hour until it
succeeds, to `Backups/monthly` or `Backups/weekly` under the [Drive root folder](google.md#4-drive-and-shared-drive-backups).
It checks Drive's size and SHA-256 before it deletes the local file.

- It keeps the newest 12 copies in the current schedule's folder and never deletes from another
  one, such as `Backups/daily` or the folder of a schedule no longer used. Delete those by hand.
- When Drive already has a copy for the period, that copy stays, once it is downloaded and checked.
  If it is damaged, an alert asks you to delete it in Drive, and the next hourly pass uploads the
  waiting one.
- At most three snapshots wait; an older one is dropped, with an alert. Changing the Drive schedule
  drops those waiting under the old one.
- `drive-backup-stuck` means a snapshot has waited over 36 hours because Drive is disconnected or
  the upload fails. A failure to delete old copies has its own alert.
- A snapshot damaged in the outbox is set aside as `.rejected`, with an alert. The next scheduled
  backup replaces it, once per period.

**The two copies are not independent of the dashboard.** It holds the Drive sign-in, and a
`CLOUDFLARE_API_TOKEN` with D1 Edit in the same account can delete the D1 snapshots too. Keep the
backup database and Worker in a Cloudflare account of their own to separate them. Neither credential
can read a backup.

### Restore from Drive

While the dashboard's database exists, from `server/deploy`:

```sh
dc="docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml"
$dc run --rm --no-deps --entrypoint /app/dashboard dashboard drive-backup list
$dc run --rm --no-deps --entrypoint /app/dashboard dashboard drive-backup restore \
  --latest --output /data/drive-restore.db.gz.age
```

Neither migrates the database, but it must be writable: the command may save the Drive sign-in, when
that is refreshed, refused or sealed again under the token sealing key, and that key's check value.
When a command stops, it says why:

- **The database is another version's:** run the command with the image the dashboard last ran.
- **The database is read-only or damaged, or the first remedy doesn't help:** download the copy in a
  browser, as below.
- **The Drive sign-in is missing or refused, or the token sealing key doesn't match:** connect Google
  Drive again in Settings, or put the original key back. If the dashboard is down or the key is lost,
  download the copy in a browser.

Both look in the folder of the saved schedule (`monthly` when it is `off`). `--kind weekly`,
`monthly` or `daily` looks elsewhere, `--kind all` lists every folder, and `--name <file>` restores
one file. The restore checks the SHA-256, writes the still encrypted file and never overwrites one. The
file is now in the Docker volume. Copy it to the host's disk, then remove it from the volume:

```sh
dc="docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml"
$dc run --rm --no-deps -T --entrypoint cat dashboard /data/drive-restore.db.gz.age > /root/drive-restore.db.gz.age
$dc run --rm --no-deps --entrypoint rm dashboard /data/drive-restore.db.gz.age
```

[Copy](#copy-a-file-to-or-from-the-host) `/root/drive-restore.db.gz.age` to the recovery workstation.

**When the database is lost,** try the newest [D1 snapshot](#monthly-restore-drill) first: it is usually newer.
The commands above need the database's Drive sign-in, so skip them. On the recovery
workstation, open the shared drive in a browser and download the newest file from `Backups/monthly` or
`Backups/weekly`.

Then, on the workstation, at the root of a checkout, with Python 3 and age. `<file>` is the copied or
downloaded file:

```sh
try=restore-1
mkdir "${try:?}" && scripts/restore-from-d1 --input <file> \
  --identity /offline/dashboard.agekey --output "${try:?}/restored.db"
```

It decrypts, unpacks and checks SQLite's integrity before it places the file. If it fails, read the
`Reason:` line ([Troubleshooting](troubleshooting.md#backups-or-recovery-fail)). To use the result, see
[Put a restored database on the host](#put-a-restored-database-on-the-host).

## What to keep, and where

Keep these together in offline storage, with a second offline copy. `scripts/setup kit` shows each
one at the end of setup, except the copies of the env files; `scripts/setup kit --only-list` lists them
without values. The first four bring back the data. The next two keep Google sign-ins and pasted keys
working.

| Item | Where it lives | What it is for |
| --- | --- | --- |
| Age private key (`AGE-SECRET-KEY-1…`) | Only where you saved it: setup writes it to no file ([where it has been](#the-private-key)) | Decrypts every backup. **If it is lost, every backup is lost with it.** Whoever holds it can read them all |
| Backup address | `backup.env`, `BACKUP_SINK_URL` | Where backups are uploaded and downloaded |
| Backup bearer | `secrets/backup/bearer` | The Worker's `BACKUP_BEARER_SECRET`, sent with every request |
| Backup client ID and secret (`dashboard-backups-host`) | `secrets/backup/access-client-id`, `secrets/backup/access-client-secret` | Get the backup service and a restore past Cloudflare Access |
| Token sealing key | `secrets/app/token-sealing-key` | Opens the Google sign-ins and the links of open group invites stored in the database. Never replace it ([Token sealing key](../configuration.md#token-sealing-key)) |
| Keys saved in the dashboard | `secrets/app-managed/` | Keys an owner pasted in Settings. They are files on the host, so **no backup holds them**: bring them with `scripts/setup export` and `import`, or paste them again |
| Age public recipient (`age1…`) | `backup.env`, `BACKUP_AGE_RECIPIENT` | The backup service encrypts to it. It decrypts nothing |
| Services token client ID and secret (`officer-dashboard services`) | `secrets/admin/services-access-client-id`, `secrets/admin/services-access-client-secret` | Let bots and agents past Cloudflare Access. No container reads them: these files are the only copy on the host |
| Copies of `.env`, `dashboard.env` and `backup.env` (not in setup's list) | `server/deploy/` | Settings a new host would otherwise lack. Treat them as secret: a value may be set in them directly |
| Service token expiry dates | Zero Trust → Access controls → Service credentials → Service Tokens | An expired backup token stops every backup |

### The private key

| How you made it | Generated | Shown | Stored |
| --- | --- | --- | --- |
| `scripts/setup kit` | on the host, in the memory of setup's process | once, on the host's terminal; you paste it back there | only where you save it |
| `age-keygen` on another computer, then `kit --age-recipient` or `--age-recipient` of `host` | on that computer | never on the host | in the file `age-keygen` writes on that computer |

With plain `kit`, copies can stay in the host's swap or a terminal's history
([Recovery kit](setup.md#recovery-kit)). If the key must never reach the host, make it on another computer.
Decrypt backups on a recovery workstation, never on the host. Only one command takes the key to a host:
`import` of a bundle that was exported with `--to-recipient` to this key. Use the passphrase to avoid that.

To move a working install, use [export and import](upgrade-existing.md#move-to-another-machine).

## Monthly restore drill

On an isolated recovery workstation with Python 3 and the age CLI, check out this repository and
start at its root. Set `BACKUP_SINK_URL`, and `BACKUP_ACCESS_CLIENT_ID_FILE`,
`BACKUP_ACCESS_CLIENT_SECRET_FILE` and `BACKUP_BEARER_SECRET_FILE` to protected files on that
workstation, not to the container paths in `backup.env`. The values are in
[the kit](#what-to-keep-and-where); save each as the only line of its own file. Get the offline age
identity. Then:

```sh
export BACKUP_SINK_URL=https://backups.<your-domain>
export BACKUP_ACCESS_CLIENT_ID_FILE=<file> BACKUP_ACCESS_CLIENT_SECRET_FILE=<file> BACKUP_BEARER_SECRET_FILE=<file>
try=restore-1
mkdir "${try:?}" && scripts/restore-from-d1 --snapshot latest \
  --identity /offline/dashboard.agekey --output "${try:?}/restored.db"
```

**Another attempt, or another snapshot, starts with a new name,** `try=restore-2`, in the same terminal. The
commands that check and copy the file use the same `try`. Go on only when the restore succeeded.

The restore refuses to overwrite, checks SHA-256 and length before it decrypts, requires
`PRAGMA integrity_check = ok`, and prints the snapshot's ID, kind, date and SHA-256.

**None of this proves who made the snapshot.** Anyone who can write to the backup store and knows
the public recipient can put a valid one there, and `latest` would take it. Before you use a
restored database, compare the ID and date with what you expect, and check in the database who the
owners are and that the newest records are yours. If in doubt, restore an older snapshot [by its ID](#find-a-snapshots-id),
or the Drive copy, and compare.

`latest` is the newest snapshot of any kind but the membership export. That can be the updater's
pre-update snapshot or one made by hand. On the `daily` schedule it can be deleted
[after 48 hours](#retention-in-the-backup-worker): restore it by [ID](#find-a-snapshots-id) before that, or keep it, still
encrypted:

```sh
python3 server/deploy/backup.py download --snapshot <ID> --output ./snapshot.db.gz.age
```

Open it later with `scripts/restore-from-d1 --input ./snapshot.db.gz.age` and the same `--identity` and
`--output`.

Check representative records in an isolated dashboard without production integrations. Record the
snapshot's ID and date, the result and the time it took, then [clean up](#clean-up-after-a-restore).

**The weekly membership export** is SQL, not a SQLite file, so drill it separately. `d1-weekly` is
the newest; an [older one's ID](#find-a-snapshots-id) works too:

```sh
python3 server/deploy/backup.py download --snapshot d1-weekly --output ./membership.sql.gz.age
age -d -i /offline/dashboard.agekey -o ./membership.sql.gz ./membership.sql.gz.age
gunzip ./membership.sql.gz
```

Import `membership.sql` into a local D1 database, never into the live one, then delete the plaintext
files.

### Find a snapshot's ID

In Cloudflare, open **Storage & databases** → **D1** → the database bound to this install's backup Worker
(`dashboard-backups`, after the prefix if setup ran with `--name-prefix`) → **Console**. Run only this query.
It changes nothing; any other statement can destroy the backups:

```sql
SELECT id, kind, created_at FROM snapshots WHERE committed = 1 ORDER BY created_at DESC;
```

`created_at` is in UTC. `d1-weekly` is the membership export, not the dashboard's database. **To go back to before
an update,** take the newest one that the check below accepts. The updater takes its own snapshot after it starts
and before it changes the database, so begin with those around the update's start:
`journalctl -u officer-dashboard-update.service --utc` on the host, or, for an update started by hand, the terminal
it ran in. Then check records in the restored file. When in doubt, use an older one.

The check decides, not the clock, with one exception: after an update without a database change every snapshot
fits, so there the time matters.

### Check that a backup fits an older version

On the workstation, before you copy the file to the host. `<version>` is the commit or release tag you go back to:

```sh
git fetch origin --tags
git ls-tree --name-only <version> server/internal/store/migrations/ | python3 -c '
import os, sqlite3, sys
version = {os.path.basename(line.strip()) for line in sys.stdin}
backup = {name for name, in sqlite3.connect(sys.argv[1]).execute("SELECT name FROM schema_migrations")}
print("Newest migration. Version:", max(version), "Backup:", max(backup))
sys.exit("TOO NEW: restore an older backup" if backup - version else print("OK: the backup fits"))' "${try:?}/restored.db"
```

Only `OK` will do. The version adds any migration the backup lacks when it starts.

## Put a restored database on the host

Whatever was saved after the backup is lost. Run the host's commands as root, from `server/deploy`.

**Use the newest D1 snapshot:** the [restore drill](#monthly-restore-drill)'s first command on the recovery
workstation, unless the guide that sent you here names another one. Use the
[Drive copy](#restore-from-drive), monthly by default, only when the backup Worker or its D1 database is
gone. Either one leaves a decrypted `restored.db`.

1. **Only if the host is lost, set up a new one:** [Fresh install](fresh-install.md#install-with-scriptssetup),
   *Before you start* and steps A to D, with the same `<your-hostname>` and these differences:
   - **What the kit does not hold,** get first:

     | Value | Where to get it |
     | --- | --- |
     | Discord client ID, client secret, bot token | The same application in the Developer Portal; reset the secret and the bot token |
     | Registry token, setup's Cloudflare token | Make new ones |
     | Sign-in sync token | Make a new one and delete the old one in Cloudflare |
     | Google OAuth client | The same client in the Google Cloud Console, with a new secret. Another client ID means connecting every account again |
     | Google service account key, `DRIVE_ROOT_FOLDER_ID` | A new key in the Google Cloud Console; the ID is in the folder's address |
     | Luma key | Luma |
     | `CLOUDFLARE_API_TOKEN`, `CLOUDFLARE_ZONE_ID`, `D1_DATABASE_ID`, `BACKUP_MEMBERSHIP_*` | Cloudflare: new tokens, the same IDs |
     | `SMTP_*` | Your mail provider |
     | Other [settings](../configuration.md#optional-features) you had changed | Your copy of the env files; otherwise the defaults apply |

     Only the Discord client, the registry token and setup's token are needed to start. Set the rest before
     step 5 below, or later in Settings where it can be [saved there](../configuration.md#keys-saved-in-the-dashboard).
   - **Step B:** add the kit's values to both `host` commands, each secret in
     [a file of its own](fresh-install.md#the-value-files):

     ```sh
     --backup-hostname <host of the backup address> --age-recipient <the age1… recipient> \
     --secret backup-bearer=<file> --secret token-sealing-key=<file> \
     --secret backup-access-client-id=<file> --secret backup-access-client-secret=<file>
     ```

     Then store the kit's services token:

     ```sh
     install -d -m 0700 -o root -g root secrets/admin
     install -m 0400 -o root -g root <file> secrets/admin/services-access-client-id
     install -m 0400 -o root -g root <file> secrets/admin/services-access-client-secret
     ```

   - **Steps C and D:** repeat `--name-prefix`, `--officers-group`, `--launchpad-group` or `--signin-group` if
     the old install used them (and `--compose-project-name` or `--tunnel-net` in step B). Setup uses the
     Cloudflare pieces that exist and fetches the tunnel's token.
   - **Only if the backup D1 database was deleted and its Worker still exists:** step D makes a new, empty
     database but leaves the Worker on the deleted one, and advises you to keep that. Do not: no backup would
     work. After step D, [redeploy the Worker](#redeploy-the-backup-worker) with the new database's ID.
   - **Then stop.** Skip step E, and **do not run `migrate`:** it creates an empty database.
2. **[Copy](#copy-a-file-to-or-from-the-host) `restored.db` to the host** as `/root/restored.db`.
3. **Unless the data volume is new, move the old files aside,** also when `dashboard.db` itself is missing: a
   leftover `-wal`, `-shm` or `-journal` file would damage the restored database. The block waits for a running
   update, turns the update timer off and deletes nothing. **Write down whether the timer was on,** from the
   first run: a second run finds it off. Start nothing before step 5, and run no `scripts/update` before step 6.

   Set `from_recovery=yes` only if [Interrupted update recovery](upgrade-existing.md#interrupted-update-recovery)
   sent you here:

   ```sh
   (
   set -eu
   from_recovery=no
   dc="docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml"
   if systemctl cat officer-dashboard-update.timer >/dev/null 2>&1; then
     echo "officer-dashboard-update.timer was: $(systemctl is-enabled officer-dashboard-update.timer || true)"
     systemctl disable --now officer-dashboard-update.timer
   fi
   # Every update holds this lock, also one started by hand.
   exec 9>>.update.lock
   flock 9
   if test -e update-recovery-required.json && test "$from_recovery" != yes; then
     echo "an interrupted update must be recovered first (Interrupted update recovery); nothing was stopped or moved" >&2; exit 1
   fi
   $dc stop dashboard backup
   $dc run --rm --no-deps -T --entrypoint /bin/sh dashboard -c '
     set -eu
     umask 077
     old=/data/replaced-$(date -u +%Y%m%dT%H%M%SZ)
     mkdir "$old"
     for f in dashboard.db dashboard.db-wal dashboard.db-shm dashboard.db-journal; do
       if test -e "/data/$f"; then mv "/data/$f" "$old/"; fi
     done
     echo "The old files are in $old"'
   )
   ```

4. **Install it** with the block in step 5 of
   [Move to another machine](upgrade-existing.md#move-to-another-machine). It checks the copy and refuses a
   volume that still holds another database or its leftover files.
5. **Start.** Go back first if you came from
   [Interrupted update recovery](upgrade-existing.md#interrupted-update-recovery) or
   [Going back to an older version](updating.md#7-going-back-to-an-older-version-on-purpose): the right image
   must be pinned before it opens this database. Otherwise:

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d
   ```

6. **Check** as in step 7 of [Move to another machine](upgrade-existing.md#move-to-another-machine). In the
   sign-in list, look for emails to [take over](cloudflare.md#take-over-emails-after-a-restore). If step 3
   said `enabled`, run `systemctl enable --now officer-dashboard-update.timer`.
7. **On a new host,** also:
   - paste the [keys saved in the dashboard](../configuration.md#keys-saved-in-the-dashboard) again;
   - do steps [G](fresh-install.md#g-the-first-owner-and-notifications-discord-connect), for the notification
     webhook, and [H](fresh-install.md#h-check-the-whole-install-verify), with the list after it, which
     installs the updater. The restored owner stays;
   - if the old host could ever start again, rotate the tunnel token, as in step 8 of
     [Move to another machine](upgrade-existing.md#move-to-another-machine).
8. **Look at Members.** A backup can bring back a merge of two members, or its undo, that was settled after it
   was made: if a notice there says that one isn't finished, [settle it](troubleshooting.md#a-merge-of-two-members-stopped-half-way).
   A merge made after the backup stays in Cloudflare, but can't be undone any more.
9. **[Clean up](#clean-up-after-a-restore).**

### Clean up after a restore

Once the dashboard works:

- on the workstation: every `restore-…` folder. Unmount the age identity;
- on the host: `/root/restored.db`, if a step left it, and any copy in your home directory;
- the old database, once you no longer need it: `/data/replaced-…` in the volume, or
  `/var/lib/officer-dashboard/replaced-…` under systemd;
- after a move, finished or given up: the bundle, everywhere, and `server/deploy/secrets/` and the env files on
  the host you no longer use.

### Copy a file to or from the host

When root cannot sign in by SSH, go through your own user. To the host:

```sh
chmod 600 "${try:?}/restored.db" &&
scp -p "${try:?}/restored.db" <user>@<host>: &&
ssh -t <user>@<host> 'sudo install -m 0600 restored.db /root/restored.db && rm restored.db'
```

From the host: run `sudo install -m 0600 -o "$USER" "<file>" ~/` there as your own user, then
`scp <user>@<host>:<name> .` on the other computer, and delete the copy in your home directory.
