# Updates and recovery

Use this for the current Docker deployment. Complete [Fresh install](fresh-install.md)
and verify an off-host restore before enabling automatic updates. Host Compose commands
run from `server/deploy`; every production Compose command needs
`--env-file .env --env-file prod-image.env -f compose.cloudflare.yml`.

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

## Move to another machine

`scripts/setup export` and `scripts/setup import` carry an install's host files to a
new host: the three env files, `prod-image.env`, and every file under `secrets/` with
its owner and mode ([what the bundle holds](../configuration.md#move-to-another-machine-scriptssetup-export-and-import)).
The database is not in the bundle; it moves by backup and restore. Neither is the
backup age private key, which stays on the offline recovery media. Never run two
hosts with the same tunnel token: Cloudflare would split the traffic between them,
and writes would land in two databases.

Run each block from the install's `server/deploy`, as root, with
`dc="docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml"`.

1. **On the old host, freeze writes and take a last backup.** Stop the app and the
   tunnel first, so nothing writes after the snapshot. Then back up and stop the rest.

   ```sh
   $dc stop cloudflared dashboard
   $dc run --rm --no-deps backup backup
   $dc stop
   ```

2. **Export.** Write the bundle outside the checkout:

   ```sh
   scripts/setup export --out /root/club-move.age
   ```

   Export generates the passphrase and shows it once. Write it down: it is saved
   nowhere, and you cannot choose your own. The output ends with the import command
   for the new host, including the `--image` pin. To use the club's offline backup key
   instead of a passphrase, add `--to-recipient age1…`.

3. **Copy the bundle** to the new host, for example with `scp`. Carry the passphrase
   separately, not in the same message or medium.

4. **On the new host, import.** Install Docker Engine with the Compose plugin, and
   check out this repository at any path. Do not run `scripts/setup host` first: it
   would write its own files, and import only fills a deploy directory that is empty
   or holds the same files. Log in to the image registry (`docker login`), because
   its credentials are not in the bundle. Then preview and import:

   ```sh
   scripts/setup import /root/club-move.age --image <pin from step 2> --dry-run
   scripts/setup import /root/club-move.age --image <pin from step 2>
   ```

   Import checks the whole bundle before it writes anything. If a file here already
   differs from the bundle, it lists the differences and writes nothing. Before it
   writes the tunnel token, it asks you to type `stopped <hostname>`. Check first
   that the old host is stopped:
   - Cloudflare → **Zero Trust** → **Networking** → **Tunnels** → your tunnel: it is
     not Healthy and lists no connectors.
   - `$dc ps` on the old host lists no running container.

   Without a terminal, pass `--old-host-stopped <hostname>` instead. For a bundle
   exported with `--to-recipient`, pass `--identity <file on the offline media>`.

5. **Restore the database.** On the recovery workstation, restore the last snapshot
   as in the [restore drill](#monthly-restore-drill)
   (`scripts/restore-from-d1 --snapshot latest --identity … --output restored.db`).
   Copy `restored.db` to the new host, outside the checkout. Then pull the image and
   copy the database into the new data volume. Run this once only, before anything
   starts. Do **not** run `migrate`, because that would start an empty database.

   ```sh
   $dc pull
   chown 10001:10001 /root/restored.db && chmod 0600 /root/restored.db
   $dc run --rm --no-deps -v /root/restored.db:/restore/dashboard.db:ro --entrypoint /bin/sh dashboard \
     -c 'umask 077; test ! -e /data/dashboard.db && cp /restore/dashboard.db /data/dashboard.db'
   rm /root/restored.db
   ```

6. **Start** the stack: `$dc up -d`, then `$dc ps`. On a systemd host, run
   `scripts/setup install-units` to install the updater units for this checkout's path.

7. **Verify.** Run `$dc exec dashboard /app/dashboard healthcheck`. Sign in at
   `APP_URL`, open `/setup` as the owner, and check the Google connections. The
   bundle carried the Google client secret unchanged; it also seals the stored Google
   tokens, so changing it breaks every Google connection. Trigger a backup:
   `$dc run --rm --no-deps backup backup`.

8. **Rotate the tunnel token** now that only the new host runs the tunnel. Setup does
   not rotate it. Open the tunnel → **Overview** → **Refresh token**. Put the new
   token in `secrets/tunnel-token`, keeping owner 65532:65532 and mode 0400. Then run
   `$dc up -d --force-recreate cloudflared`. The old token stops working, so the old
   host can no longer join the tunnel.

9. **Delete the bundle** from the new host, the old host and anywhere you copied it.
   Once the new host is verified, remove the old host's `server/deploy/secrets/` and
   env files, and disable its update timer.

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
