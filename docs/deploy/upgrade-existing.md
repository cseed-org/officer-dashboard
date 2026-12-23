# Updates and recovery

For the Docker install: running `scripts/setup` on an install that exists, what the updater
guarantees, moving to another machine, and recovering an interrupted update. To update, use
[Update the dashboard](updating.md). For backups, restores and the recovery kit's contents, use
[Backups](backups.md). Verify an off-host restore before you turn on automatic updates.

Compose commands run from `server/deploy` and always need
`--env-file .env --env-file prod-image.env -f compose.cloudflare.yml`.

## Run `scripts/setup` on an install that already exists

`scripts/setup` can check an install made by hand, fill a gap, or show the recovery kit. It **adopts**
what exists: a piece it finds is `ok` and used as it is, or `drift` when it differs from the docs, with
what was found, what was expected and what to do. Two pieces that both match stop the run. What each
command writes, and the few things `apply` may change, are in the
[setup reference](setup.md#commands).

A new install has been set up with these commands once, for real. `export`, `import` and the sign-in
sync had only run against simulations when that was last recorded, at 1.0.0. On a live install, go one
read-only step at a time. None of these writes anything:

```sh
<install-dir>/scripts/setup host --dry-run
<install-dir>/scripts/setup preview --token-file <values-dir>/cloudflare-token
<install-dir>/scripts/setup kit --only-list
<install-dir>/scripts/setup verify
```

`preview` needs a Cloudflare API token in a file; a read-only one is enough.
[Fresh install, step C](fresh-install.md#c-preview-cloudflare-preview) lists the permissions `apply`
needs. `verify` needs none.

**Then, only if a line needs it:** `scripts/setup host --yes` adds a missing file or setting,
`scripts/setup apply` creates a missing Cloudflare piece after you confirm, and `scripts/setup kit`
shows the recovery kit's values. Fix a `drift` or `conflict` line by hand as it says. Run
`scripts/setup verify` again at the end.

### Putting Access in front of a live install

On an install that people sign in to without Cloudflare Access, `apply` changes who gets in: it creates
the Officers and Launchpad groups with **only** the emails you pass and puts the site behind them, and
puts `/api/ingest` and `/api/agent` behind the services token. Before you run it:

1. **List everyone who signs in today.** Pass `--officers-email` for **every** officer and
   `--launchpad-email` for every builder and mentor. Anyone left out gets no email code, so cannot
   reach the dashboard. You can add people later
   ([Cloudflare setup, step 2](cloudflare.md#2-turn-on-one-time-pin-and-create-the-groups)).
2. **Prepare the bots and agents.** Right after `apply`, give each program that calls `/api/ingest` or
   `/api/agent` the services token from `secrets/admin/`
   ([Cloudflare setup, step 5](cloudflare.md#5-create-a-service-token-for-bots)). Until then they are
   refused.
3. **Tell the officers.** The first visit in a browser then asks for their email and a code sent to it,
   about once a month, before the Discord sign-in.

If `apply` exits 3, do not start the stack yet. Run `scripts/setup verify` afterwards: it checks that a
request without sign-in is stopped and that the services token gets through.

## Approved updates and rollback

The steps of an update are in
[What the updater does](updating.md#what-the-updater-does-step-by-step). What it guarantees:

- **Nothing stops before a backup can be taken.** The backup Worker must be reachable, accept the
  credentials and have daily budget left. After the app stops, a fresh encrypted D1 snapshot is
  required and verified by download; if it fails, the old app starts again.
- **The first good health check commits the update.** From then on the new version and what was saved in
  it stay, whatever fails later. The site is reachable before that check, so what somebody saves
  between the new version's start and the check is lost if it fails.
- **Rollback uses a local checkpoint,** `/data/.update-before.db`, because the key that decrypts a D1
  snapshot is not on the host. A lost host or disk needs the
  [off-box restore](backups.md#put-a-restored-database-on-the-host). The checkpoint gets its
  final name only after an integrity check, and `.update-before.json` records its checksum and the
  update it belongs to. Rollback checks all of this first and restores in one transaction. If it
  refuses, the live database is unchanged. If it is interrupted, keep the services stopped and run it
  again before anything may write.
- **A version that failed is not tried again** until `:prod` changes. A failure that is not the
  version's fault is tried again at the next poll, then after 1 hour, then every 6 hours.
  `scripts/update --retry` overrides both, for one run: use it only after you resolved the cause.
- **A backup service that does not start** after a good update is reported, and the new version stays. If
  that alert is turned off or cannot be delivered, the recovery marker stays and updates wait.
- **Repeated problems alert every 6 hours,** a required recovery once a day. The journal has every
  poll.
- **A stop request is safe.** At the time limit, a host shutdown, Ctrl-C or a lost SSH connection, the
  updater ends the running step and brings the previous version back, which gets up to 9 more minutes.
  Wait for the prompt. If that is not enough, it keeps the recovery marker and reports a failed rollback.
  A host crash halfway needs [recovery](#interrupted-update-recovery).

Never push a deliberately broken image to production's `:prod` tag. Rehearse instead.

### Rehearse an update

`scripts/update-rehearsal.mjs` runs this checkout's updater against real containers and synthetic data.
It updates image A to B, which must become healthy, then B to a broken C, which must be rejected with
B's data and image pin intact. CI runs it every week and on pull requests that change the update, backup
or deploy files.

Use a development machine, not the production host: the updater's container gets the Docker socket. You
need Docker with Compose, Node 26, and ports 5003 and 8791 free. From the repository root:

```sh
docker build -f server/Dockerfile -t dashboard-backup-qa .
docker build -f server/Dockerfile --target backup-test-image -t dashboard-backup-test .
npm ci --prefix server/deploy/backup-sink
sudo "$(command -v node)" scripts/update-rehearsal.mjs
```

On Docker Desktop, leave out `sudo`. It takes a few minutes and ends with
`rejected C is skipped on subsequent polls`. It uses its own Compose project (`p3-rehearsal-<number>`),
backup Worker and database, ignores exported deployment settings, and removes only what is its own.

If it prints `Teardown of p3-rehearsal-… did not finish`, check what is left with `docker compose ls -a`
and `docker volume ls --filter name=p3-rehearsal-`, and remove only those names. A failed run keeps its
images and its folder under `.pane/scratch` and prints where they are.

## Move to another machine

`scripts/setup export` and `import` carry an install's host files to a new host in one encrypted bundle
([what it holds](setup.md#export-and-import)). `backup.env` moves whole, so the new host backs up to the
same store and the same offline key.

The database is not in the bundle; it moves by backup and restore. Neither is the backup age private
key. **Never run two hosts with the same tunnel token:** Cloudflare would split the
traffic between them, and writes would land in two databases.

Both hosts need Docker. Run every block from the install's `server/deploy` directory, as root. Each block
stops at the first command that fails. Paste one at a time, and read its last line before you go on.

1. **On the old host, check the image, turn the updater off, then freeze writes and
   take a last backup.**
   - The pinned image must have `setup export`; an older one stops the block before anything is
     stopped (update the install first).
   - No file under `secrets/` may be larger than 1 MiB, or export stops
     ([limits](setup.md#export-and-import)). Check before you stop anything:
     `find secrets -type f -size +1024k` must print nothing. It does not check the limits of the whole bundle.
   - The updater goes off next. Otherwise a newly approved image would start the old dashboard and
     backup service again, and a later restore could pick one of their stale snapshots. The block
     stops if an update is running (wait for it) or must be recovered first. **Write down which timers it
     says were `enabled`,** from the first run: a second run finds them off.
   - Then the block stops the app and the tunnel, takes the final backup and stops the rest. **Write
     down the snapshot ID it prints:** step 5 restores exactly that one. On the `daily` schedule it can be
     deleted after 48 hours, so finish step 5 within two days.

   ```sh
   (
   set -eu
   dc="docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml"
   image=$(sed -n 's/^DASHBOARD_IMAGE=//p' prod-image.env | tr -d "\"' \r")
   test -n "$image" || { echo "prod-image.env has no DASHBOARD_IMAGE" >&2; exit 1; }
   docker run --rm --log-driver none --network none --entrypoint /app/dashboard "$image" setup export -h >/dev/null 2>&1 ||
     { echo "the pinned image has no 'setup export': update this install first" >&2; exit 1; }
   for unit in officer-dashboard-update.timer dashboard-backup.timer; do
     if systemctl cat "$unit" >/dev/null 2>&1; then
       echo "$unit was: $(systemctl is-enabled "$unit" || true)"
       systemctl disable --now "$unit"
     fi
   done
   # Every update holds this lock, also one started by hand.
   exec 9>>.update.lock
   flock -n 9 || { echo "an update is running: wait for it to finish, then run this block again" >&2; exit 1; }
   if test -e update-recovery-required.json; then
     echo "an interrupted update must be recovered first (Interrupted update recovery, below); the stack was not stopped" >&2; exit 1
   fi
   $dc stop cloudflared dashboard
   snapshot=$($dc run --rm --no-deps -T backup backup)
   test -n "$snapshot"
   $dc stop
   echo "Final snapshot: $snapshot  (write this ID down for step 5)"
   )
   ```

   If the backup fails, the block stops with the app and tunnel stopped. Fix the
   cause, then run the block again; do not go on without a final snapshot ID. Stopped
   containers stay stopped, even after a reboot, as long as nobody runs `docker compose … up` there.

   If the backup keeps failing, export refuses, or you change your mind later: [Give up the move](#give-up-the-move).

2. **Export.** By default the bundle goes to your home directory; any path outside
   the checkout works:

   ```sh
   ../../scripts/setup export --out /root/club-move.age
   ```

   Export generates the passphrase and shows it once. Write it down: it is saved
   nowhere, and you cannot choose your own. If it is lost, the bundle cannot be
   opened; export again. Export also prints the bundle's SHA-256: note it for step 4.
   The output ends with the import command for the new host, including the `--image`
   pin. To use the club's backup key instead of a passphrase, add `--to-recipient age1…`. Import then needs
   the private key on the new host; use the passphrase if that key must never reach a host.

   Run export in a plain terminal: `script`, tmux or screen logging, and SSH session
   recording all capture the passphrase.

3. **[Copy](backups.md#copy-a-file-to-or-from-the-host) the bundle** to the new host. Carry the passphrase
   separately, not in the same message or medium.

4. **On the new host, import.** Install Docker Engine with the Compose plugin, and
   check out this repository at any path. Do not run `scripts/setup host` first: it
   would write its own files, and import only fills a deploy directory that is empty
   or holds the same files. Log in to the image registry (`docker login`), because
   its credentials are not in the bundle. Then, from the new checkout's
   `server/deploy`, preview and import:

   ```sh
   ../../scripts/setup import /root/club-move.age --image <pin from step 2> --dry-run
   ../../scripts/setup import /root/club-move.age --image <pin from step 2>
   ```

   Import prints the bundle file's SHA-256 and the image it will pin. **Compare the
   SHA-256 with the one export printed.** Encryption does not prove who made the
   bundle, and a forged one would pin an image and settings of someone else's choice.

   If a file here differs from the bundle, import lists the differences and writes
   nothing. If a write fails part way (a full disk, say), run import again.

   Before it writes the tunnel token, it asks you to type `stopped <hostname>`. Check
   first that the old host is stopped:
   - Cloudflare → **Zero Trust** → **Networking** → **Tunnels** → your tunnel: it is
     not Healthy and lists no connectors.
   - On the old host, from `server/deploy`, this lists no running container:
     `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps`

   Without a terminal, pass `--old-host-stopped <hostname>` instead. For a bundle
   exported with `--to-recipient`, pass `--identity <file on the offline media>`. A
   tunnel token kept outside `secrets/` is not in the bundle. Copy it by hand, and
   make the two checks above yourself, because import cannot ask for them.

5. **Restore the final snapshot.** On the recovery workstation, restore the snapshot
   step 1 printed, by its ID, as in the [restore drill](backups.md#monthly-restore-drill). Do
   not use `latest`, which could be an older snapshot if the final one is missing:

   ```sh
   scripts/restore-from-d1 --snapshot <ID from step 1> --identity … --output restored.db
   ```

   If you lost the ID, [find it](backups.md#find-a-snapshots-id): the block's backup is `hourly`, and the newest.

   [Copy](backups.md#copy-a-file-to-or-from-the-host) `restored.db` to the new host as `/root/restored.db`, outside the checkout.
   Then run the block below once, before anything starts. Do **not** run `migrate`,
   because that would start an empty database.

   The block copies the database into the data volume, checks its SHA-256, and puts it
   in place as `dashboard.db`. It never replaces a database that is already there, and
   removes `/root/restored.db` only at the end. If it stops part way, run it again. If it
   refuses because of files already in the volume, move them aside with step 3 of
   [Put a restored database on the host](backups.md#put-a-restored-database-on-the-host).

   ```sh
   (
   set -eu
   dc="docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml"
   src=/root/restored.db
   $dc pull
   chown 10001:10001 "$src"
   chmod 0600 "$src"
   want=$(sha256sum < "$src" | cut -d' ' -f1)
   $dc run --rm --no-deps -T -v "$src:/restore/dashboard.db:ro" -e WANT="$want" --entrypoint /bin/sh dashboard -c '
     set -eu
     umask 077
     for f in dashboard.db-wal dashboard.db-shm dashboard.db-journal; do
       if test -e "/data/$f"; then echo "/data/$f belongs to another database, or this one was already started; nothing was copied" >&2; exit 1; fi
     done
     if test -e /data/dashboard.db; then
       if test "$(sha256sum < /data/dashboard.db | cut -d " " -f 1)" = "$WANT"; then
         rm -f /data/.dashboard.db.restoring
         echo "the restored database is already in place (its SHA-256 matches): the copy is done"
         exit 0
       fi
       echo "a different database is already there; nothing was copied" >&2; exit 1
     fi
     cp /restore/dashboard.db /data/.dashboard.db.restoring
     test "$(sha256sum < /data/.dashboard.db.restoring | cut -d " " -f 1)" = "$WANT"
     ln /data/.dashboard.db.restoring /data/dashboard.db
     rm /data/.dashboard.db.restoring'
   rm "$src"
   echo "The database is in place."
   )
   ```

   On a host with SELinux enforcing, the `-v` mount needs `:ro,z`.

6. **Start** the stack:

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps
   ```

   To install the updater units for this checkout's path, run `../../scripts/setup install-units`.

7. **Verify.** Check the health and trigger a backup:

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml exec dashboard /app/dashboard healthcheck
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml run --rm --no-deps backup backup
   ```

   Sign in at `APP_URL`, open **Settings** → **Google accounts** as the owner, and check the
   connections. If Settings reports that the token sealing key does not match, follow
   [Token sealing key](../configuration.md#token-sealing-key).

8. **Rotate the tunnel token** now that only the new host runs the tunnel. Setup does
   not rotate it. Open the tunnel → **Overview** → **Refresh token**. Put the new
   token in the file import's last lines name (`secrets/tunnel-token` by default),
   keeping the owner and mode they show (65532:65532 and 0400 by default). Then run
   `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate cloudflared`.
   Rotating last makes the token in the
   bundle, and in every copy of it, worthless.

9. **Delete the bundle** from the new host, the old host and anywhere you copied it.
   Once the new host is verified, remove the old host's `server/deploy/secrets/` and
   env files. Keep its update timer disabled.

### Give up the move

Possible until you delete the old host's files in step 9. After that, move back with the same steps.
**Never start the old host while the new one can run.**

1. **If the new host was ever started (step 6),** run the block of step 1 **on the new host**. It turns off the
   timers there, takes a last backup and stops everything. Write down the snapshot ID. If the block fails
   because of the backup, whatever was entered on the new host stays only there. Stop it anyway:
   `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml stop`.
2. **Check that the new host is stopped,** with the two checks in step 4, made for the new host.
3. **To keep what was entered on the new host,** restore that snapshot by its ID and do steps 2 to 4 of
   [Put a restored database on the host](backups.md#put-a-restored-database-on-the-host) on the old host. Skip this and
   the old host goes on from the moment it was frozen.
4. **If the tunnel token was rotated (step 8),** put the new token in the file that `TUNNEL_TOKEN_FILE` names in
   the old host's `.env`, owner 65532:65532, mode 0400. The old token no longer works.
5. **Start the old host:** `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d`.
   Then run `systemctl enable --now <timer>` for each timer that step 1 of the move said was `enabled`.
6. Once the old host works, remove `server/deploy/secrets/` and the env files from the new one, and delete the
   bundle everywhere.

## Interrupted update recovery

`scripts/update` durably writes `update-recovery-required.json` before attempting a stop.
If the host or rollback fails, every later poll refuses to update, including `--retry`.
Keep this marker, `/data/.update-before.db` and `/data/.update-before.json` until recovery
is verified. Never delete the marker just to make another poll proceed.

`/data` is the Docker volume `<project>_dashboard-data`; `<project>` is `COMPOSE_PROJECT_NAME` in `.env`,
or `officer-dashboard`. `docker volume inspect -f '{{ .Mountpoint }}' <project>_dashboard-data` prints its
folder on the host, where root can copy the files named below.

A marker in phase `original-ready` after an alert that the previous image is running and
the update files could not be removed needs only step 6. Check health first; stop nothing.

1. **Stop.** Write down whether the update timer is on (`systemctl is-enabled officer-dashboard-update.timer`),
   then disable it. From `server/deploy`, write down for step 3, and for
   whoever may go on after you, whether the dashboard runs the candidate and is `healthy`, and
   whether the updater said that `prod-image.env could not be written` (in the journal, in
   Discord or, for an update started by hand, in its terminal):

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps -a --no-trunc dashboard
   journalctl -u officer-dashboard-update.service --since "$(date -r update-recovery-required.json '+%F %T')" | grep 'could not be written'
   ```

   Then stop both the dashboard and backup services, and start neither before step 5.
   While the marker exists, no update can start.
2. **Read** the marker and the image pinned in `prod-image.env`. In the marker, `previous`
   and `candidate` are the two images, `maintenance` is the image to run
   `dashboard-backup` from, `transaction` identifies the update and `phase` says how far
   it got.
3. **Decide whether to restore.** Take the first row that matches:

   | What you find | What to do with the database |
   | --- | --- |
   | There is no `phase` | An updater from 1.0.0 or older wrote the marker, and the image pin proves nothing. Follow [Markers from 1.0.0 and older](#markers-from-100-and-older) |
   | `phase` is `original-ready` | The original database is already back, and the previous version may have saved changes since. **Do not restore.** Use the previous image |
   | `phase` is `rolling-back` | The update failed and the restore may not have finished. Run the rollback in step 4, then use the previous image, even if `prod-image.env` pins the candidate |
   | `phase` is `candidate-started` and `prod-image.env` pins the candidate | The update was committed. **Do not restore.** Check the database and health, then keep the candidate. Its backup service may not have been started yet: step 5 does |
   | `phase` is `candidate-started` and `prod-image.env` pins the previous image | The candidate may have been live, with changes saved in it. Decide by the list below: either **do not restore** and keep the candidate, or run the rollback in step 4 and use the previous image |
   | `phase` is `started` | The candidate never opened the live database. **Do not restore.** Use the previous image |

   For `candidate-started` with the previous image pinned, take the first that holds:

   - **The restore already finished:** this prints the `transaction` of the marker and
     `"restored":true`. Run the rollback in step 4 again, which then changes nothing, and
     record it there.

     ```sh
     docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
       run --rm --no-deps --entrypoint cat backup /data/.update-before.json
     ```

   - **Step 1 found the candidate `healthy`, or the message that `prod-image.env could not be
     written`:** it was live. Do not restore; keep the candidate, whatever its state is now.
   - **Neither:** compare the databases with steps 1 and 2 of
     [Markers from 1.0.0 and older](#markers-from-100-and-older). If `dashboard.db` is not
     usable, run the rollback. If the checkpoint is not usable, do what the table there says.
     Otherwise look for changes that people saved since the update began. If there are any, or
     you are not sure, do not restore and keep the candidate. If there are none, run the
     rollback. The candidate changes rows by itself when it starts. These prove nothing:
     - `schema_migrations`, and rows of other tables that differ only by what a migration of
       the new version does;
     - tables named `luma_…`, `cloudflare_…`, `org_cal_…`, `access_sync_…`, `…_mirror` or
       `calendar_…` (but `calendar_widget_settings` is what people save), and `audit_log` rows
       whose three `actor_…` columns are all `None`;
     - `members_generation` and `drive_export_state`, and rows of the `…_google_account` tables
       that differ only in `sealed_access` and `expires_at`;
     - rows missing from `dashboard.db` whose `expires_at` has passed.

     An `audit_log` row with an actor, or a new or changed row in `sessions` or
     `buildspace_launchpad_sessions`, does show that people used it.

4. **Restore**, only if step 3 says so. The restore discards whatever was saved in the
   candidate since it started, so first copy `/data/dashboard.db` and its `-wal` file
   somewhere safe, never over an earlier copy. Then, from `server/deploy`, with the values from the marker:

   ```sh
   DASHBOARD_IMAGE='<maintenance>' docker compose --env-file .env --env-file prod-image.env \
     -f compose.cloudflare.yml run --rm --no-deps backup rollback --transaction '<transaction>'
   ```

   It is safe to run again if it was interrupted. Once it has finished, running it again
   changes nothing. If it fails, its message says why:

   - **There is an unexpected `-wal` or `-journal` file beside the checkpoint.** It is not
     part of the saved copy. Move that one file out of `/data` and run the rollback again;
     the checksum still protects the copy itself.
   - **There is no checkpoint, it belongs to another update, it is not the file this update
     saved, or it could not be verified.** The recovery has failed: the candidate may have
     changed the live database, and the copy from before is not usable. Do not start the
     previous version on it. With the copy you made above kept safe, restore the verified D1
     ciphertext off-box ([restore drill](backups.md#monthly-restore-drill)). `latest` is normally the
     updater's own snapshot: the date that the restore prints must be just before this update. If it is not,
     [find the right ID](backups.md#find-a-snapshots-id). Then
     [put it on the host](backups.md#put-a-restored-database-on-the-host).

   Once the restore has succeeded, from the checkpoint or off-box, record that **before**
   you start the previous image:

   ```sh
   <install-dir>/scripts/update --mark-original-ready
   ```

   The previous version may save changes as soon as it runs. If this recovery is
   interrupted later, even after the checkpoint is gone, step 3 then says not to restore
   again.

5. **Start** the chosen image's services. First make `prod-image.env` pin that image
   (`DASHBOARD_IMAGE=<image>`; if the disk is full, free space before). Then, from
   `server/deploy`, use `up`, not `start`, which would start the old container whatever the pin says:

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --no-deps dashboard backup
   ```

   Check health, data and the log of the backup service. A candidate that you keep and that
   does not become healthy needs its cause fixed, not a rollback.
6. **Finish.** Only after recovery is verified, copy `/data/.update-before.db` and
   `/data/.update-before.json`, those that exist, out of `/data` to a place where you keep
   private data. Then run
   the command from step 4 with
   `cleanup` in place of `rollback`, remove `update-recovery-required.json`, then re-enable
   the timer if it was on. A marker without `maintenance` is from 1.0.0 or older: run `cleanup` as in
   step 7 of [Markers from 1.0.0 and older](#markers-from-100-and-older). A leftover
   `.update-before.db.partial` is an unfinished copy: never rename or restore it; `cleanup`
   removes it. If `cleanup` says that the copy could not be matched to the update that saved
   it, its origin is unknown: it may have been saved by hand or by 1.0.0 or older, or its
   record may be lost or describe another file. Check that your copy opens, remove
   `/data/.update-before.db` and run the same `cleanup` again.

### A checkpoint of unknown origin

An update ends before it stops anything, and Discord names `/data/.update-before.db`, when
that file could not be matched to the update that saved it. Somebody may have saved it by
hand, version 1.0.0 or older may have left it, or its record was lost or describes another
file. Nothing shows which, so the updater does not remove it.

1. Copy `/data/.update-before.db` out of `/data`, to a place where you keep private data,
   and check that the copy opens.
2. Remove `/data/.update-before.db`. The next update removes what is left beside it.
3. Run `<install-dir>/scripts/update --retry`.

### Markers from 1.0.0 and older

If `scripts/update` on this host does not know `--check-image`, refresh the scripts first
([step 5 of the update guide](updating.md#5-refresh-the-scripts-on-the-host)).

This marker does not say whether the original database was already restored, or whether
the checkpoint belongs to this update. The pin in `prod-image.env` does not settle it
either: it can name the candidate although the original database is back. So decide by
what is in the databases. Never run `rollback` from a 1.0.0 or older image: it can replace
the database with an incomplete copy.

1. Copy `/data/dashboard.db`, its `-wal` file if there is one, and
   `/data/.update-before.db` into an empty folder outside `/data` before you change
   anything. Keep the names.
2. In that folder, compare everything in the two databases, including the `-wal` file:

   ```sh
   python3 - <<'PY'
   import sqlite3, sys
   from collections import Counter
   live, saved = 'dashboard.db', '.update-before.db'
   found = {}
   for name in (live, saved):
       try:
           db = sqlite3.connect(name)
           db.text_factory = lambda text: text.decode('utf-8', 'surrogateescape')
           if db.execute('PRAGMA integrity_check').fetchone()[0] != 'ok':
               raise ValueError('it is damaged')
           if not db.execute('SELECT count(*) FROM schema_migrations').fetchone()[0]:
               raise ValueError('it is empty')
           tables = {}
           for (table,) in db.execute("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'").fetchall():
               rows = db.execute(f'SELECT * FROM "{table}"')
               tables[table] = [column[0] for column in rows.description], rows.fetchall()
           found[name] = tables
       except Exception as error:
           print(name, 'is not usable:', error)
   if len(found) == 2:
       same = True
       for table in sorted(set(found[live]) | set(found[saved])):
           (a, a_rows), (b, b_rows) = (found[name].get(table, ([], [])) for name in (live, saved))
           columns = [column for column in a or b if column in (b or a)]
           a_rows = Counter(tuple(row[a.index(column)] for column in columns) for row in a_rows)
           b_rows = Counter(tuple(row[b.index(column)] for column in columns) for row in b_rows)
           only = {live: a_rows - b_rows, saved: b_rows - a_rows}
           if any(only.values()):
               same = False
               print(f'{table}: {sum(only[live].values())} only in {live}, {sum(only[saved].values())} only in {saved}')
               if table in sys.argv:
                   for name, rows in only.items():
                       for row in rows.elements():
                           print(f'  only in {name}:', dict(zip(columns, row)))
       if same:
           print('The two databases hold the same data.')
   PY
   ```

   Only for a marker without `phase`: a checkpoint older than the marker is from an earlier
   update. Treat it as not usable.
3. Take the first row that matches:

   | What you find | What to do |
   | --- | --- |
   | `dashboard.db` is not usable | Restore the verified D1 ciphertext off-box, [put it on the host](backups.md#put-a-restored-database-on-the-host), then use the previous image |
   | The checkpoint is not usable | Nothing shows yet whether the live database is complete. Restore the newest D1 snapshot off-box, copy the result into the folder on the host as `.update-before.db`, and run step 2 again |
   | The two databases hold the same data | The live database is the original. Keep it and use the previous image |
   | Any table is listed | **Do not start any version yet.** Keep both copies and reconcile them in step 4 |

4. **Reconcile**, only if a table is listed. A difference can be a change that the live
   database lost with its `-wal` file, one that the candidate made, or one that was saved
   after a finished restore. The counts cannot tell these apart, and neither can the audit
   log: a sign-out, for example, is not in it. To see the rows of a table, run the script
   again with its name, such as `python3 - sessions <<'PY'`. They are private data: do not
   paste them anywhere.

   Account for every row, then choose:

   - **Every difference was saved after the copy in `.update-before.db`:** keep the live
     database. If `schema_migrations` is listed, the previous image may not understand it:
     pin the candidate in `prod-image.env` if it is healthy, else restore the copy.
   - **The live database lacks anything the copy has, or has anything the copy shows as
     removed or changed before the update:** restore the copy and use the previous image.
     The copy is the checkpoint (step 5), or the restored D1 snapshot if you compared with that:
     [put it on the host](backups.md#put-a-restored-database-on-the-host).
   - **You cannot account for a row:** keep the services stopped and both copies safe until
     you can.

   Before you start anything, write down every later change that the database you chose
   lacks, including removed access. Make those changes again as soon as it runs.
5. To restore the checkpoint, use the exact digest of an approved release that checks it
   first: the marker's candidate, or any release newer than 1.0.0. Check that image's tool
   before it gets the data. This asks what the updater asks:

   ```sh
   docker pull '<image@sha256:digest>'
   <install-dir>/scripts/update --check-image '<image@sha256:digest>'
   ```

   Only if it says the image can be used, run the rollback command from step 4 of
   [Interrupted update recovery](#interrupted-update-recovery) with that same digest and
   without `--transaction '<transaction>'`. If it refuses, do not use that image.
6. If you will use the previous image, run
   `<install-dir>/scripts/update --mark-original-ready` before you start it, also when you
   kept the live database: nothing may be restored over it later.
7. Continue with step 5 of [Interrupted update recovery](#interrupted-update-recovery). Run
   `cleanup` from an image that `--check-image` accepts, also without
   `--transaction '<transaction>'`. It removes `.update-before.db` whoever saved it, so keep
   the copy from step 1 until then, and copy `.update-before.json` too if there is one.

Complete the [live Free-plan CPU and usage rehearsal](backups.md#live-free-plan-rehearsal)
before enabling unattended backups and updates.
