# Backups

How the Docker install backs up its database, what it keeps, and how to restore and rehearse. The
systemd install has its own nightly script ([Other setups](other-setups.md#pi-under-systemd-without-docker)).
To set backups up, use [Fresh install](fresh-install.md); settings are in
[Configuration](../configuration.md#backups-encrypted-d1-snapshots).

The backup service takes a consistent copy of the SQLite database, compresses it, encrypts it to
the age public key and uploads it through the backup Worker to a Cloudflare D1 database of its own.
On a second schedule the dashboard also stores the same encrypted file in Google Drive. The private
key never touches the server. Receipts and design files are in Drive, not in these backups.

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

When storage runs short, older copies go early; the newest of each kind always stays.

A change from `hourly` or `6h` to `daily` prunes many hourly snapshots over the next days, which
sends the "pruned" alert below. If the change comes while a daily promotion waits to be tried again,
that UTC day can end without a daily snapshot.

## Alerts from the backup Worker

With its `DISCORD_WEBHOOK_URL` secret (`scripts/setup apply` sets it from
`secrets/backup/discord-webhook-url`), the Worker itself reports:

- **a snapshot is read:** its ID, kind and creation time. A restore drill sends one;
- **requests with a missing or wrong bearer:** at most one alert in five minutes, with a count;
- **a prune deletes more than three snapshots.** Ordinary pruning rarely does. Otherwise it is a bulk
  deletion, a change of schedule, or a growing database pushing old copies out.

Each alert gives the time, country and network number, never an IP address, header or URL. A request
without the Access service token never reaches the Worker: it shows only in Cloudflare's Access
authentication logs.

The backup service sends its own alerts through the webhook in `backup.env`, including one when the
Worker is older than the image needs. Each alert can be turned off in
[Discord messages](../configuration.md#discord-messages).

## Redeploy the backup Worker

`scripts/setup apply` never uploads over an existing Worker. Do this when `scripts/setup verify` or
Discord says that the Worker's revision is too old. Backups continue meanwhile.

1. **Make a short-lived Cloudflare token** (**Manage account** → **Account API tokens** → **Create
   token** → **Create custom token**), limited to your account and expiring in a day, with
   **Account** → **Workers Scripts** → **Edit** and **Account** → **D1** → **Edit**. If the deploy
   fails with a routes or permission error, add **Zone** → **Workers Routes** → **Edit** on the
   dashboard's zone and deploy again.
2. **Get the Worker that belongs to the running release**, on a computer with Node. `<version>` is
   that release's number:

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

**The Worker cannot see the rest of the account.** Membership and other databases share its free
quota, so check the account's metrics before you rely on a schedule, and compare the limits above
with Cloudflare's current [D1 limits](https://developers.cloudflare.com/d1/platform/limits/),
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

Both look in the folder of the saved schedule (`monthly` when it is `off`). `--kind weekly`,
`monthly` or `daily` looks elsewhere, `--kind all` lists every folder, and `--name <file>` restores
one file. The restore checks the SHA-256, writes the still encrypted file and never overwrites one.

**When the database is lost,** skip these commands, which need its Drive sign-in: open the shared
drive in a browser and download the newest file from `Backups/monthly` or `Backups/weekly`.

Then, on the recovery workstation, from `server/deploy` in a checkout, with Python 3 and age:

```sh
python3 backup.py restore --input drive-restore.db.gz.age \
  --identity <identity file> --output restored.db
```

It decrypts, unpacks and checks SQLite's integrity before it places the file. If it fails, read the
`Reason:` line ([Troubleshooting](troubleshooting.md#backups-or-recovery-fail)).

## What to keep, and where

Keep these together in offline storage, with a second offline copy. `scripts/setup kit` shows each
one at the end of setup; `scripts/setup kit --only-list` lists them without values. The first four
bring back the data. The next two keep Google sign-ins and pasted keys working.

| Item | Where it lives | What it is for |
| --- | --- | --- |
| Age private key (`AGE-SECRET-KEY-1…`) | Only where you saved it, never on the host | Decrypts every backup. **If it is lost, every backup is lost with it.** Whoever holds it can read them all |
| Backup address | `backup.env`, `BACKUP_SINK_URL` | Where backups are uploaded and downloaded |
| Backup bearer | `secrets/backup/bearer` | The Worker's `BACKUP_BEARER_SECRET`, sent with every request |
| Backup client ID and secret (`dashboard-backups-host`) | `secrets/backup/access-client-id`, `secrets/backup/access-client-secret` | Get the backup service and a restore past Cloudflare Access |
| Token sealing key | `secrets/app/token-sealing-key` | Opens the Google sign-ins stored in the database. Never replace it ([Token sealing key](../configuration.md#token-sealing-key)) |
| Keys saved in the dashboard | `secrets/app-managed/` | Keys an owner pasted in Settings. They are files on the host, so **no backup holds them**: bring them with `scripts/setup export` and `import`, or paste them again |
| Age public recipient (`age1…`) | `backup.env`, `BACKUP_AGE_RECIPIENT` | The backup service encrypts to it. It decrypts nothing |
| Services token client ID and secret (`officer-dashboard services`) | `secrets/admin/services-access-client-id`, `secrets/admin/services-access-client-secret` | Let bots and agents past Cloudflare Access. No container reads them: these files are the only copy on the host |
| Service token expiry dates | Zero Trust → Access controls → Service credentials → Service Tokens | An expired backup token stops every backup |

To move a working install, use [export and import](upgrade-existing.md#move-to-another-machine).

## Monthly restore drill

On an isolated recovery workstation with Python 3 and the age CLI, check out this repository and
start at its root. Set `BACKUP_SINK_URL`, and `BACKUP_ACCESS_CLIENT_ID_FILE`,
`BACKUP_ACCESS_CLIENT_SECRET_FILE` and `BACKUP_BEARER_SECRET_FILE` to protected files on that
workstation, not to the container paths in `backup.env`. Get the offline age identity. Then:

```sh
scripts/restore-from-d1 --snapshot latest \
  --identity /offline/dashboard.agekey --output ./restored.db
```

It refuses to overwrite, checks SHA-256 and length before it decrypts, requires
`PRAGMA integrity_check = ok`, and prints the snapshot's ID, kind, date and SHA-256.

**None of this proves who made the snapshot.** Anyone who can write to the backup store and knows
the public recipient can put a valid one there, and `latest` would take it. Before you use a
restored database, compare the ID and date with what you expect, and check in the database who the
owners are and that the newest records are yours. If in doubt, restore an older snapshot by its ID,
or the Drive copy, and compare.

`latest` is the newest snapshot of any kind but the membership export. That can be the updater's
pre-update snapshot or one made by hand. On the `daily` schedule, restore such a snapshot by ID
within 48 hours, or keep it, still encrypted:

```sh
python3 server/deploy/backup.py download --snapshot <ID> --output ./snapshot.db.gz.age
```

Check representative records in an isolated dashboard without production integrations. Record the
snapshot's ID and date, the result and the time it took. Delete the plaintext copy and unmount the
identity.

**The weekly membership export** is SQL, not a SQLite file, so drill it separately. `d1-weekly` is
the newest; an older one's ID works too:

```sh
python3 server/deploy/backup.py download --snapshot d1-weekly --output ./membership.sql.gz.age
age -d -i /offline/dashboard.agekey -o ./membership.sql.gz ./membership.sql.gz.age
gunzip ./membership.sql.gz
```

Import `membership.sql` into a local D1 database, never into the live one, then delete the plaintext
files.
