# Updates and recovery

Use this for the current Docker deployment. Complete [Fresh install](fresh-install.md)
and verify an off-host restore before enabling automatic updates. Host Compose commands
run from `server/deploy`; every production Compose command needs
`--env-file .env --env-file prod-image.env -f compose.cloudflare.yml`.

## Run `scripts/setup` on an install that already exists

An install made by hand, or by an earlier version of setup, can use `scripts/setup`
too: to check it, to fill a gap, or to get the recovery kit. To move it to another
machine, follow [Move to another machine](#move-to-another-machine) below. Setup was built for
this: it **adopts** what exists and changes none of it. Its Cloudflare and Discord
steps have so far run only against simulations
([What setup has and has not been tested against](https://github.com/cseed-org/officer-dashboard/blob/v1.0.0/docs/deploy/setup-testing.md),
as of 1.0.0), so on a live
install go one read-only step at a time.

**Read first, in this order.** None of these writes anything:

```sh
<install-dir>/scripts/setup host --dry-run
<install-dir>/scripts/setup preview --token-file <values-dir>/cloudflare-token
<install-dir>/scripts/setup kit --only-list
<install-dir>/scripts/setup verify
```

`preview` needs a Cloudflare API token, saved in a file in a folder you choose
(replace `<values-dir>` with its absolute path); a read-only one is enough for it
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

## Upgrading from 1.2.2 or older: renamed settings

Do this **before** updating (with automatic updates on, before a maintainer approves the
release). The new version no longer knows these old names:

| Old name | New name |
| --- | --- |
| `BOOTSTRAP_DIRECTOR_DISCORD_ID` | `BOOTSTRAP_OWNER_DISCORD_ID` |
| `GOOGLE_DRIVE_FOLDER_ID` | `DRIVE_ROOT_FOLDER_ID` |

1. Look for them. With Docker, in `server/deploy`:

   ```sh
   sudo sh -c '
   file=dashboard.env
   grep -nE "^[[:space:]]*(export[[:space:]]+)?(BOOTSTRAP_DIRECTOR_DISCORD_ID|GOOGLE_DRIVE_FOLDER_ID)[[:space:]]*=." "$file"
   case $? in
     0) echo "Rename the lines above in $file" ;;
     1) echo "Nothing to rename in $file" ;;
     *) echo "NOT CHECKED: could not read $file" ;;
   esac'
   ```

   Without Docker, use `file=/etc/officer-dashboard/env` in the second line.

   *Only if it says `Nothing to rename`,* you are done.
2. In each line printed, change only the name. If the new name has a value too, delete the old
   line: the new one already counts. The running version knows both names, so nothing needs a restart.

If you skip it, nothing is lost: the new version does not start, and its log says which name to
change. An old name without a value, or beside the new one, is ignored. What the updater does
depends on its scripts on the host:

- **Refreshed after this change** ([Update the dashboard, step 5](updating.md#5-refresh-the-scripts-on-the-host)):
  the update ends before anything is stopped. Discord gets the same message, at most every six hours.
- **Older:** the dashboard is stopped for a moment, the new version refuses to start on a copy of
  the database, and the previous version comes back with its data. The Discord alert says that the
  update failed, but not why. That image is not tried again: rename the settings, then run
  `scripts/update --retry`.

Without Docker there is no updater to stop or go back: the dashboard stays down until the settings
are renamed.

Programs that call the API: the addresses `/api/buildspace…` and `/api/ingest/buildspace` are gone
(use `/api/buildspace-launchpad…` and `/api/ingest/buildspace-launchpad`), and a write that sends
`accessEmail` or `subteamId` for a person or an invite is refused (send `schoolEmail`, and
`subteamIds` with a list).

## Upgrading to 0.21: org calendar invitations

0.21 sends org calendar invitations from the org Google account and stops the per-officer
Google Calendar sync and `.ics` emails ([org calendar](../org-calendar.md)). Before or right
after updating, an owner does three things by hand: `scripts/setup` never edits an Access
application or a rule that exists, so `preview` and `verify` report the first two as `drift`
until they are done.

1. **Cloudflare Access.** In Zero Trust → Access controls → Applications →
   `Officer Dashboard: agents (bypass)` → Edit, add two public hostnames with the paths
   `api/hooks/google-calendar` and `robots.txt` ([Cloudflare step 4](cloudflare.md#4-let-ai-agents-through-on-their-own-paths)).
   Without them Google's live updates can't reach the dashboard; it then picks up changes
   made in Google every five minutes instead.
2. **Cloudflare rules.** In your domain, edit the skip rule `Agents and services: skip bot
   checks` (Security → Security rules) and the cache rule `Agents and services: bypass cache`
   (Caching → Cache Rules): replace their expression with the one in
   [Cloudflare step 6](cloudflare.md#6-turn-off-bot-checks-for-agents), which adds
   `"/api/hooks/google-calendar" "/robots.txt"` to the list of exact paths.
3. **The org Gmail.** Signed in as the org account, in Google Calendar → Settings → Event
   settings → **Add invitations to my calendar**, choose **From everyone**, so invitations
   partners send it land on its calendar for the dashboard to import
   ([Google setup](google.md#org-calendar-invitations)).

Then run `mcp-check` ([Cloudflare step 10](cloudflare.md#10-check-it-from-outside)): the
`POST /api/hooks/google-calendar (Google push)` line passes once step 1 is done, and
Settings → Google accounts → **Org Google account** says live updates are on.

**What officers notice.** Officers' own Google connections are revoked once, on the first
start (no events are deleted). Copies the old sync put on their calendars stay there:
until those dates pass, people may see an upcoming Event twice, once from the old sync and
once as an invitation from the org account. They can delete the old copy by hand. The
dashboard also stops sharing the four org calendars with officers (without emails): each
person now gets invitations for what they are invited to instead.

After the release is live, in the Google Cloud Console (signed in as the org Gmail) →
Google Auth Platform → Clients → the web client, remove the redirect URI
`https://<host>/auth/google/callback` (keep `/auth/org-google/callback` and
`/auth/drive-google/callback`), and under Data access remove the scope
`…/auth/calendar.events` if nothing else uses it.

## Approved updates and rollback

*For the commands to update, see [Update the dashboard](updating.md). This section
explains what the updater does and why.*

Every five minutes `scripts/update` compares `:prod` to `prod-image.env`. On change it
pulls the candidate by digest and asks the backup Worker whether it would take a backup now
(`dashboard-backup sink-check`: it is reachable, accepts the credentials and has daily budget
left). If not, the update ends there and nothing is stopped. Otherwise it
stops the app and backup service to freeze writes, and requires a fresh
encrypted D1 snapshot plus download verification. Snapshot failure restarts the old app.
It keeps a temporary local SQLite checkpoint, applies candidate migrations to a second
copy, starts the candidate, and checks the real `/api/health` via `dashboard healthcheck`.
The first good health check commits the update: the candidate and what was saved in it stay,
whatever fails later. The persistent image pin changes; if it cannot be written, the updater
keeps the recovery marker and asks for an operator. Then the backup service starts
on the candidate, and the updater waits up to a minute until its log says `Backup loop started.`
and it runs without a restart (an image without that line: for that whole minute). If not,
Discord says so and the updater ends with an error. When that alert cannot be delivered, or is
switched off, the marker stays: updates wait and the alert about it is repeated daily. Neither
the tunnel nor cloudflared is replaced by this command. The site is reachable meanwhile, so what
somebody saves between the start of the candidate and that health check is lost if the check fails.

If startup or health fails after migrations could run, it stops the candidate, restores
the pre-update local checkpoint, starts the
previous digest and checks health. Keeping the decryption key off-host prevents decrypting a D1
snapshot automatically on the host, so immediate rollback uses the stopped local
checkpoint. A host/disk loss still requires the off-box restore. The checkpoint and
migration copy have the data volume's existing access controls and are removed after
success; these are temporary local working databases, not unencrypted remote backups.

The checkpoint is written as `.update-before.db.partial` and gets its final name,
`.update-before.db`, only after it passes an integrity check, is confirmed to be a
dashboard database and is on disk. `.update-before.json` records its checksum and the ID
of the update it belongs to. Rollback checks all of this before it changes anything, reads
only the file the checksum covers, and restores in one SQLite transaction. If it refuses,
the live database stays as it was. If it is interrupted, the live database is either as it
was or the complete restored copy: keep the services stopped and run the rollback again
before anything may write. Files left by an earlier update are never reused: each update
removes them before it stops the app, once the sink check has passed. A `.update-before.db`
that does not match the record of an update is kept instead, and the update ends there: see
[A checkpoint of unknown origin](#a-checkpoint-of-unknown-origin).

The installed image's `dashboard-backup` does this work. Version 1.0.0 and older do not
make these checks, so on the first update from one of them the updater uses the approved
image's `dashboard-backup` instead. It only copies and checks the old database. It does the
same for 1.1.0, whose tool makes these checks but can still remove a checkpoint that the
update did not save. So the approved release must be newer than 1.1.0 then. Labels on the image say what its tool can do, and
the updater asks the tool itself before it relies on that. If neither image can do it
safely, or an image cannot be checked, the update ends before anything is stopped. The
sink check runs from the same image.

Discord receives success, rollback or rollback-failed status without credentials or
subprocess logs. When a backup, sink check or checkpoint failed, that message gives the
reason, and the backup service sends its own alert too; a failed rollback, or a failed
clean-up after the update, sends its reason in a message of its own. After successful rollback the rejected digest is recorded; the timer
skips it until `:prod` changes, protecting scheduled backups from repeated failed-update
snapshots. A failure that does not reject the image, such as a failed pull or backup, is
tried again: at the next poll, then 1 hour after the second
failure in a row and 6 hours after each later one. `update-retry.json` in the deploy
directory keeps the count; a newly approved image starts from zero. Use
`scripts/update --retry` only after resolving the cause: it overrides both the rejection and
the wait, for that one run. If a rejected image then fails for a reason that does not reject
it, it stays rejected: no poll tries it again, and the alert asks for another `--retry`. A
failed rollback
retains the checkpoint for operator recovery. While a poll keeps finding the same problem,
its alert is repeated every 6 hours, and the one about a required recovery once a day. A
clean-up that fails after a good rollback keeps the recovery marker, in phase
`original-ready`, so updates wait for you: only a clean-up that ran tells whose the copy is. The
journal has it for every poll. When systemd stops the updater, at its time limit or because
the host shuts down, the running step is ended, after a minute by force, and the previous
version is brought back. The rollback, or the clean-up after the image pin changed, gets
9 more minutes; a step still running then is ended too, and the updater keeps the recovery
marker and reports a failed rollback. Ctrl-C and a lost SSH connection during `scripts/update --retry` do the same: the
updater says that it got the request, and you wait for the prompt. A host
crash halfway through an update needs operator inspection before restarting the timer:
follow [Interrupted update recovery](#interrupted-update-recovery). The updater takes an
exclusive host lock to prevent overlap.

Never push a deliberately broken image to production's `:prod` tag. Rehearse instead.

### Rehearse an update

`scripts/update-rehearsal.mjs` runs this checkout's updater against real containers and
synthetic data. It builds images A, B and a deliberately unhealthy C, pushes them to a
throwaway registry on `127.0.0.1:5003`, and updates A to B and then B to C. A has no label
for a safe checkpoint tool, like 1.0.0, so the first update uses B's. B must become
healthy. C overwrites the data before it fails, and must be rejected: B runs again, with
the data from before C and the image pin intact. CI runs the rehearsal every week, and on
pull requests that change the update, backup or deploy files
(`.github/workflows/update-rehearsal.yml`).

Use a development machine, not the production host: the updater's container gets the Docker
socket. You need Docker with Compose, Node 26, and ports 5003 and 8791 free. From the
repository root, build the two images it needs and install the backup Worker's tools:

```sh
docker build -f server/Dockerfile -t dashboard-backup-qa .
docker build -f server/Dockerfile --target backup-test-image -t dashboard-backup-test .
npm ci --prefix server/deploy/backup-sink
```

Then run the rehearsal. On Linux run it as root, because the updater's container writes
root-only files that the script reads back:

```sh
sudo "$(command -v node)" scripts/update-rehearsal.mjs
```

On Docker Desktop, `node scripts/update-rehearsal.mjs` is enough. It takes a few minutes and
ends with `rejected C is skipped on subsequent polls`.

The script starts its own backup Worker from a copy of `server/deploy/backup-sink`, with a
new, empty D1 database and a random bearer. It does not use your local D1 data,
`.dev.vars` or exported settings such as a webhook. The Worker listens on port 8791 of Docker's bridge address, or of loopback
with Docker Desktop, and stops when the run ends.

Every run has its own Compose project, `p3-rehearsal-<number>`. Exported deployment
settings, such as `COMPOSE_PROJECT_NAME` and `DASHBOARD_IMAGE`, are ignored. The script asks Compose which project, volumes and
networks it would act on twice: before it starts the Compose services, and before
`down -v` removes them. If any is not that run's own, it does not start or remove them. The
registry and the two volumes with synthetic secrets are outside the Compose project. They
carry the same `p3-rehearsal-<number>` prefix, are created before the first check, and are
removed at the end even when a check fails.

If it prints `Teardown of p3-rehearsal-… did not finish`, check what is left with
`docker compose ls -a` and `docker volume ls --filter name=p3-rehearsal-`, and remove only
those names. A run that passed also removes the images it built and its folder under
`.pane/scratch`; any other run keeps them and prints where they are. The two images you built
for it stay.

## What to keep, and where

Keep these together in offline recovery storage, with a second offline copy.
`scripts/setup kit` shows each one at the end of setup, and
`scripts/setup kit --only-list` lists them later without values. A restore on a
new machine needs the first four rows; the next two keep its Google sign-ins and
pasted keys working.

| Item | Where it lives | What it is for |
| --- | --- | --- |
| Age private key (`AGE-SECRET-KEY-1…`) | Only where you saved it, never on the host | Decrypts every backup. **If it is lost, every backup is lost with it.** Whoever holds it can read them all |
| Backup sink URL | `backup.env`, `BACKUP_SINK_URL` | Where backups are uploaded and downloaded |
| Backup bearer | `secrets/backup/bearer` | The Worker's `BACKUP_BEARER_SECRET`, sent with every backup request |
| Backup Access client ID and secret (`dashboard-backups-host`) | `secrets/backup/access-client-id`, `secrets/backup/access-client-secret` | Get the backup service and a restore past Cloudflare Access on the backup hostname |
| Token sealing key | `secrets/app/token-sealing-key` | Opens the Google sign-ins stored in the database. A restore without it keeps them only until each is connected again. Never replace it ([Token sealing key](../configuration.md#token-sealing-key)) |
| Keys saved in the dashboard (Settings → Connections) | `secrets/app-managed/` | The Discord and Google keys an owner pasted. They are files on the host, so no backup holds them: bring them with `scripts/setup export` and `import`, or paste them again |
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
scripts/restore-from-d1 --snapshot latest \
  --identity /offline/dashboard.agekey --output ./restored.db
```

The command refuses to overwrite, verifies ciphertext SHA-256 and length before age
decryption, gunzips, and requires `PRAGMA integrity_check = ok` before installing the file.
It then prints the snapshot's ID, kind, date and SHA-256.

**None of this proves who made the snapshot.** Anyone who can write to the backup store and
knows the public age recipient can put a valid one there, and `latest` would take it. Before
you use a restored database, compare the ID and date with what you expect (`backup` prints the
ID of the snapshot it makes), and check in the database itself who the owners are and that the
newest records are yours. If in doubt, restore an older snapshot by its ID or the Google Drive
copy, and compare.

Use an isolated dashboard instance with no production integrations to check representative
records. Record snapshot ID/date, hash/integrity result and elapsed recovery time; delete
the drill's plaintext copy and unmount the offline identity.

Separately drill the weekly membership export. It is SQL, not a SQLite file, so
`restore-from-d1` refuses it: download the ciphertext, which checks its SHA-256 and length,
then decrypt and gunzip it. `d1-weekly` is the newest export; the ID of an older one works too.

```sh
python3 server/deploy/backup.py download --snapshot d1-weekly --output ./membership.sql.gz.age
age -d -i /offline/dashboard.agekey -o ./membership.sql.gz ./membership.sql.gz.age
gunzip ./membership.sql.gz
```

Import `membership.sql` into a local D1 database, never into the live mirror, then delete the
plaintext files.

`latest` is the newest snapshot of any kind but the membership export, which can be the
updater's pre-update snapshot or a hand-run `backup`. Both are stored as kind `hourly`,
and with the default `daily` schedule the backup Worker (revision 5) deletes hourly
snapshots once they are 48 hours old. To drill on a particular pre-update snapshot,
restore it by ID within 48 hours of the update.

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
`backup.env` moves whole, with the backup key's public recipient, the sink URL and
its credentials, so the new host's backups go to the same offline key and the same
store, and one identity restores both hosts' snapshots.

The database is not in the bundle; it moves by backup and restore. Neither is the
backup age private key, which stays on the offline recovery media. Never run two
hosts with the same tunnel token: Cloudflare would split the traffic between them,
and writes would land in two databases.

This procedure moves a Docker install: `scripts/setup` needs Docker on both hosts.
Run every block from the install's `server/deploy` directory, as root. The launcher
is then `../../scripts/setup`. Each block runs in a subshell with `set -eu`, so it
stops at the first command that fails. Paste one block at a time, and read its last
line before you go on.

1. **On the old host, check the image, turn the updater off, then freeze writes and
   take a last backup.**
   - The pinned image must have `setup export`; an older one stops the block before
     anything is stopped (update the install first).
   - The updater comes next. While its timer runs, a newly approved image makes
     `scripts/update` back up the old database and start the old dashboard and backup
     service again. They would upload stale snapshots beside the new host's, with the
     same credentials, and a later restore could pick one. The block stops if an
     update is running (wait for it), or if `update-recovery-required.json` says an
     interrupted update must be recovered first.
   - Then the block stops the app and the tunnel, takes the final backup, and stops
     the rest. The backup prints the ID of the snapshot it committed: **write it
     down**, because step 5 restores exactly that snapshot. It is stored as an
     hourly snapshot, which the backup Worker deletes after 48 hours on the default
     `daily` schedule, so finish step 5 within two days.

   ```sh
   (
   set -eu
   dc="docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml"
   image=$(sed -n 's/^DASHBOARD_IMAGE=//p' prod-image.env | tr -d "\"' \r")
   test -n "$image" || { echo "prod-image.env has no DASHBOARD_IMAGE" >&2; exit 1; }
   docker run --rm --log-driver none --network none --entrypoint /app/dashboard "$image" setup export -h >/dev/null 2>&1 ||
     { echo "the pinned image has no 'setup export': update this install first" >&2; exit 1; }
   for unit in officer-dashboard-update.timer dashboard-backup.timer; do
     if systemctl cat "$unit" >/dev/null 2>&1; then systemctl disable --now "$unit"; fi
   done
   # The updater is a oneshot service: while it runs its state is "activating", not
   # "active", so read the state itself. Only inactive, failed or no such unit may go on.
   state=$(systemctl show -p ActiveState --value officer-dashboard-update.service 2>/dev/null || true)
   case "$state" in
     inactive|failed|"") ;;
     *) echo "an update is running ($state): wait for it to finish, then run this block again" >&2; exit 1;;
   esac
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
   cause, then run the block again; do not go on without a final snapshot ID. Nothing
   else restarts the stack: Compose's `restart: unless-stopped` leaves containers you
   stopped alone, even after a reboot, as long as nobody runs `$dc up` there.

   If export (step 2) then refuses and you stop the move, bring the old host back:
   `$dc up -d`, then `systemctl enable --now officer-dashboard-update.timer` (and
   `dashboard-backup.timer` if the block disabled it).

2. **Export.** By default the bundle goes to your home directory; any path outside
   the checkout works:

   ```sh
   ../../scripts/setup export --out /root/club-move.age
   ```

   Export generates the passphrase and shows it once. Write it down: it is saved
   nowhere, and you cannot choose your own. If it is lost, the bundle cannot be
   opened; export again. Export also prints the bundle's SHA-256: note it for step 4.
   The output ends with the import command for the new host, including the `--image`
   pin. To use the club's offline backup key instead of a passphrase, add
   `--to-recipient age1…`.

   Run export in a plain terminal. Docker keeps none of the container's output (the
   launcher runs it with `--log-driver none`), but a terminal recorder does: `script`,
   tmux or screen logging, and SSH session recording all capture the passphrase.

3. **Copy the bundle** to the new host, for example with `scp`. Carry the passphrase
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
   SHA-256 with the one export printed.** The encryption proves the bundle was not
   changed after it was made, but not who made it: anyone with the recipient's public
   key (or the passphrase) can make a valid bundle, and a forged one would pin an
   image and settings of their choice.

   Import checks the whole bundle before it writes anything. If a file here already
   differs from the bundle, it lists the differences and writes nothing at all. Files
   here that the bundle does not list are not checked. If a write fails part way (a
   full disk, say), the files already written are complete and correct; run import
   again and it writes the rest.

   Before it writes the tunnel token, it asks you to type `stopped <hostname>`. It
   recognises the token by its content as well as by its path. Check first that the
   old host is stopped:
   - Cloudflare → **Zero Trust** → **Networking** → **Tunnels** → your tunnel: it is
     not Healthy and lists no connectors.
   - `$dc ps` on the old host lists no running container.

   Without a terminal, pass `--old-host-stopped <hostname>` instead. For a bundle
   exported with `--to-recipient`, pass `--identity <file on the offline media>`. A
   tunnel token kept outside `secrets/` is not in the bundle. Copy it by hand, and
   make the two checks above yourself, because import cannot ask for them.

5. **Restore the final snapshot.** On the recovery workstation, restore the snapshot
   step 1 printed, by its ID, as in the [restore drill](#monthly-restore-drill). Do
   not use `latest`, which could be an older snapshot if the final one is missing:

   ```sh
   scripts/restore-from-d1 --snapshot <ID from step 1> --identity … --output restored.db
   ```

   Copy `restored.db` to the new host as `/root/restored.db`, outside the checkout.
   Then run the block below once, before anything starts. Do **not** run `migrate`,
   because that would start an empty database.

   The block copies the database into the data volume under a temporary name, checks
   its SHA-256 against the source, and then links it into place as `dashboard.db`. The
   link never replaces a database that is already there. Only after all of that does
   it remove `/root/restored.db`. If the block stops part way, run it again: the
   temporary copy is rewritten, and a copy that already finished is recognised by its
   SHA-256, so the retry only cleans up the temporary link and the staged file.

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

6. **Start** the stack. Steps 6 to 8 use
   `dc="docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml"`
   in this shell: run `$dc up -d`, then `$dc ps`. To install the updater units for
   this checkout's path, run `../../scripts/setup install-units`.

7. **Verify.** Run `$dc exec dashboard /app/dashboard healthcheck`. Sign in at
   `APP_URL`, open **Settings** → **Google accounts** as the owner, and check the connections. The
   bundle carried the token sealing key (`secrets/app/token-sealing-key`), which seals the
   stored Google tokens, and the Google client secret unchanged. If Setup reports that the
   token sealing key does not match, the key that sealed this database is not the one on
   this host: follow [Token sealing key](../configuration.md#token-sealing-key) to put it
   back. Trigger a backup:
   `$dc run --rm --no-deps backup backup`.

8. **Rotate the tunnel token** now that only the new host runs the tunnel. Setup does
   not rotate it. Open the tunnel → **Overview** → **Refresh token**. Put the new
   token in the file import's last lines name (`secrets/tunnel-token` by default),
   keeping the owner and mode they show (65532:65532 and 0400 by default). Then run
   `$dc up -d --force-recreate cloudflared`. Rotating last makes the token in the
   bundle, and in every copy of it, worthless.

9. **Delete the bundle** from the new host, the old host and anywhere you copied it.
   Once the new host is verified, remove the old host's `server/deploy/secrets/` and
   env files. Keep its update timer disabled.

## Interrupted update recovery

`scripts/update` durably writes `update-recovery-required.json` before attempting a stop.
If the host or rollback fails, every later poll refuses to update, including `--retry`.
Keep this marker, `/data/.update-before.db` and `/data/.update-before.json` until recovery
is verified. Never delete the marker just to make another poll proceed.

A marker in phase `original-ready` after an alert that the previous image is running and
the update files could not be removed needs only step 6. Check health first; stop nothing.

1. **Stop.** Disable the update timer. From `server/deploy`, write down for step 3, and for
   whoever may go on after you, whether the dashboard runs the candidate and is `healthy`, and
   whether the updater said that `prod-image.env could not be written` (in the journal, in
   Discord or, for an update started by hand, in its terminal):

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps -a --no-trunc dashboard
   journalctl -u officer-dashboard-update.service --since "$(date -r update-recovery-required.json '+%F %T')" | grep 'could not be written'
   ```

   Then stop both the dashboard and backup services, and start neither before step 5.
   If this host still has the scripts of 1.0.0 or older, refresh them now
   ([step 5 of the update guide](updating.md#5-refresh-the-scripts-on-the-host)): the
   commands below need them. While the marker exists, no update can start.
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
     ciphertext off-box.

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
   private data. Do this for every marker: the `maintenance` image can be 1.1.0, whose
   `cleanup` can remove a copy that the update did not save without saying so. `--check-image`
   accepts 1.1.0, because it only tells whether an image *restores* safely. Then run
   the command from step 4 with
   `cleanup` in place of `rollback`, remove `update-recovery-required.json`, then re-enable
   the timer. A marker without `maintenance` is from 1.0.0 or older: run `cleanup` as in
   step 7 of [Markers from 1.0.0 and older](#markers-from-100-and-older). A leftover
   `.update-before.db.partial` is an unfinished copy: never rename or restore it; `cleanup`
   removes it. If `cleanup` says that the copy could not be matched to the update that saved
   it, its origin is unknown: it may have been saved by hand or by 1.0.0 or older, or its
   record may be lost or describe another file. Check that your copy opens, remove
   `/data/.update-before.db` and run the same `cleanup` again.

A pre-swap sink outage that recovers normally is retried automatically, with a longer wait
after each failure ([Approved updates and rollback](#approved-updates-and-rollback)); candidate
migration/startup failures are rejected after successful rollback.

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
   | `dashboard.db` is not usable | Restore the verified D1 ciphertext off-box, then use the previous image |
   | The checkpoint is not usable | Nothing shows yet whether the live database is complete. Restore the newest D1 snapshot off-box, put it in the folder as `.update-before.db`, and run step 2 again |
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
     The copy is the checkpoint (step 5), or the D1 ciphertext if you compared with that.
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

Complete the [live Free-plan CPU and usage rehearsal](../deployment.md#live-free-plan-rehearsal)
before enabling unattended backups and updates.
