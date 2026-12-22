# Update the dashboard

How a running install gets a newer version, by hand or automatically. All commands
run on the host as root (`sudo -i`). `<install-dir>` is where the code lives, for
example `/opt/officer-dashboard`.

Steps 1 to 4 were run exactly as written on a real host on 2026-11-30 (0.15.1 to
0.16.0). Steps 6 and 7 describe what the updater is built to do and have not yet been
needed on a real host.

For a first install, see [Fresh install](fresh-install.md). For recovery after a lost
host, restore drills and moving machines, see
[Updates and recovery](upgrade-existing.md).

**In short**

1. A maintainer approves a new version in GitHub ([step 2](#2-approve-the-new-version-in-github)).
2. On the host: `systemctl start officer-dashboard-update.service`
   ([step 3](#3-update-now)).
3. The updater backs up, tests the new version, switches to it, and goes back by
   itself if the new version is unhealthy.

**Host scripts from 1.2.2 or older?** Do [step 5](#5-refresh-the-scripts-on-the-host) once,
before the next approval or manual start: their update service gives the rollback too little time.

**Updating from 1.2.2 or older?** Two settings have a new name. Rename them *before* the update
if you use the old ones: see [the step](upgrade-existing.md#upgrading-from-122-or-older-renamed-settings).

**Updating to 0.19.0?** One step has to happen *before* the update:
[choose the backup schedule](#1-before-updating-choose-the-backup-schedule), or an install
that backs up every hour backs up once a day afterwards. With automatic updates on, do it
before a maintainer approves 0.19.0.

**Updating to 1.0.0?** Just *before* it, take a backup by hand and keep it:
see [the step for 1.0.0](#one-time-step-for-100-keep-a-backup-from-just-before). With
automatic updates on, do it before a maintainer approves 1.0.0.

**Updating from 1.0.0 or older to a newer release?** First refresh the scripts on the host
([step 5](#5-refresh-the-scripts-on-the-host)). The updater that came with those versions
does not check its local copy of the database, so an update interrupted at the wrong
moment could not be undone safely. With automatic updates on, do it before a maintainer
approves the release.

## How updates work

The host never follows the newest code by itself. It runs one exact image, written in
`<install-dir>/server/deploy/prod-image.env`. A new version reaches it in two moves:

- **Approval, in GitHub.** A maintainer picks a commit and approves it. That marks its
  image as `:prod`.
- **Pickup, on the host.** The updater compares `:prod` with the image the host runs.
  If they differ, it updates. You start the updater by hand, or a timer starts it
  every five minutes when automatic updates are on.

`git pull` on the host does **not** update the dashboard. It only refreshes the
scripts and unit files ([step 5](#5-refresh-the-scripts-on-the-host)).

## 1. See which version is running

```sh
cd <install-dir>/server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  logs dashboard | grep -o 'version=[0-9a-f]*' | tail -1
```

*You should see* something like `version=3d855f9`: the first seven characters of the
commit the running image was built from. Compare it with the commits on `main` in
GitHub to see how far behind the host is. *If nothing is printed,* the dashboard is
not running; see [step 6](#6-when-an-update-fails).

## 2. Approve the new version in GitHub

A repository maintainer does this, in the browser:

1. Open **Actions** → **CI**, filter to branch `main` and event `push`, open the newest
   green run, and copy its full 40-character commit SHA. A commit merged by Dependabot
   may have no such run; use the newest commit that does.
2. Open **Actions** → **Approve production image** → **Run workflow**, on `main`, and
   paste the SHA.
3. The run waits for a person. Open it, choose **Review deployments**, tick
   `production`, then **Approve and deploy**.

*You should see* the run finish green in about a minute. *If it fails on "CI",* that
commit has no green push run: pick another, or its run has not finished: wait.

Only the image that green run recorded can be approved, and GitHub keeps the record for 90
days. *If the run says it found 0 `image-digest` artifacts,* build the image again:

- CI run less than 30 days old: open it, choose **Re-run all jobs**, wait until it is green,
  then approve the same SHA. **Re-run failed jobs** doesn't record the image again.
- Older: GitHub can't rerun it. Bring the code back to `main` with a pull request, for
  example one that reverts the later changes, and approve the commit that makes.

## 3. Update now

```sh
systemctl start officer-dashboard-update.service
journalctl -u officer-dashboard-update.service -n 20 --no-pager
```

Updating to 0.19.0, first do [its step 1](#1-before-updating-choose-the-backup-schedule).

The command returns when the update is over. On a small database that is under a
minute (12 seconds on the first real update); allow a few minutes on a large one. The
dashboard is stopped meanwhile, while a backup is taken and the new version is tested.

*You should see* in the journal:

```text
Starting officer-dashboard-update.service - Apply an approved dashboard prod digest...
Production update from ghcr.io/cseed-org/officer-dashboard@sha256:… to ghcr.io/cseed-org/officer-dashboard@sha256:…
Production update succeeded: 0.18.0
officer-dashboard-update.service: Deactivated successfully.
Finished officer-dashboard-update.service - Apply an approved dashboard prod digest.
```

and, if a notification channel was chosen during install, the same "Production update
succeeded" message in Discord. It names the new version: a release number such as
`0.18.0`, `<version>-dev+<commit>` for a commit between releases, or the short commit
for an image older than 0.18.0. The image digests appear only in the journal. A line
`Update failed: …` instead means it did not work, even though "Finished" still follows
it. The sure test is the version:
check it again ([step 1](#1-see-which-version-is-running)); it should now be the commit
you approved.

**If nothing changed,** the journal shows only the three systemd lines, with no
"Production update succeeded" line, within a few seconds, and the version is the same. That means the host already runs the approved image:
either nothing new was approved (step 2), or this exact version failed here before and
is being skipped ([step 6](#6-when-an-update-fails)). A version that is only waiting for
its next try says so in the journal.

*If the command says the unit is not found,* the updater was never installed:

```sh
<install-dir>/scripts/setup install-units --no-enable-updates
```

## 4. Turn automatic updates on or off

With automatic updates on, the host checks every five minutes and updates by itself
whenever a maintainer approves a version. Approval in GitHub is then the only step.

```sh
# on
<install-dir>/scripts/setup install-units --enable-updates

# off
systemctl disable --now officer-dashboard-update.timer

# which is it?
systemctl is-enabled officer-dashboard-update.timer
```

*You should see,* after turning them on, `Automatic updates are on
(officer-dashboard-update.timer).` The timer runs the updater once straight away; with
nothing new approved, that run does nothing.

Turn them on only after one manual update ([step 3](#3-update-now)) has worked on this
host, so you know the updater can reach the image registry unattended.

## 5. Refresh the scripts on the host

The scripts in `<install-dir>` (`scripts/setup`, `scripts/update`, the unit files and
this documentation) are a copy of the repository, separate from the image. Refresh
them when the [release notes](https://github.com/cseed-org/officer-dashboard/releases)
mention the scripts or the updater, or twice a year. No update may run meanwhile: the
new script would run under the old unit file.

```sh
timer=$(systemctl is-active officer-dashboard-update.timer)
systemctl stop officer-dashboard-update.timer
until systemctl show -p ActiveState --value officer-dashboard-update.service | grep -qxE 'inactive|failed'; do sleep 5; done
systemctl is-failed officer-dashboard-update.service && journalctl -u officer-dashboard-update.service -n 20 --no-pager
git -C <install-dir> pull
<install-dir>/scripts/setup install-units --no-enable-updates
```

The loop waits for an update that is still running. If the service ended `failed`, the
journal lines say why: see [step 6](#6-when-an-update-fails) before you go on.

*You should see* `exists` for both unit files when nothing changed. A `conflict` line
means the installed unit differs from the new one; it is left alone and the line says
what to do. Your settings and secrets in `server/deploy` are not tracked by git and
are not touched.

The refresh is also the only way a newer `cloudflared`, the tunnel that faces the
internet, reaches the host: its version is in `compose.cloudflare.yml`, and the updater
replaces only the dashboard and backup containers. Start the new version afterwards; the
site is unreachable for a few seconds:

```sh
cd <install-dir>/server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --no-deps cloudflared
```

The service file of 1.2.2 and older gives an update 15 minutes and the rollback after that
only the host's default stop time, usually 90 seconds. If `officer-dashboard-update.service`
shows `conflict` and you never changed it yourself, remove it and run `install-units` again:

```sh
rm /etc/systemd/system/officer-dashboard-update.service
<install-dir>/scripts/setup install-units --no-enable-updates
systemctl show -p KillMode -p TimeoutStartUSec -p TimeoutStopUSec officer-dashboard-update.service
```

*You should see* `KillMode=mixed`, `TimeoutStartUSec=30min` and `TimeoutStopUSec=15min`. A
service file you changed yourself needs these three settings too; run `systemctl daemon-reload`
after you edit it, then the `systemctl show` line again.

Last, in the same shell, start the timer again if it was running:

```sh
[ "$timer" = active ] && systemctl start officer-dashboard-update.timer
```

Installed from a release package instead of git? See
[Install from a release package](fresh-install.md#install-from-a-release-package-instead-of-git-clone).

## 6. When an update fails

The updater is built to leave you where you were:

- **Before stopping anything,** it asks the backup Worker whether it would take a backup.
  If not, the update ends there and the dashboard keeps running.
- **Before switching,** it takes an encrypted backup and keeps a local copy of the
  database. It checks that the copy is complete before it goes on.
- **If the new version does not become healthy,** it stops it, puts the database copy
  back, starts the previous version, and sends "Production update to <version>
  failed. Previous image <version> is running. Pre-update database restored." to
  Discord, with the snapshot ID of the backup it took.
- **It then skips that version** until a different one is approved, so a bad version
  is not retried every five minutes.
- **Once the new version is healthy, it stays.** The site was online meanwhile, so going back
  would lose what was saved in it. If its backup service then does not start, or
  `prod-image.env` cannot be written, Discord says so.
- **If the version is not to blame,** because the backup failed for example, it
  tries the same version again: at the next check, then after 1 hour, then every 6 hours.
  Discord says when the next try is. The same happens when the update takes longer than 30
  minutes or the host shuts down meanwhile.

What to do:

| What you see | What to do |
| --- | --- |
| Discord says the update failed and was rolled back | Nothing urgent: the old version is running. Get the problem fixed and a new version approved. To try the same version again after fixing a cause on the host: `python3 <install-dir>/scripts/update --retry` |
| Discord says "This version was rejected before, so it is not tried again automatically" | A `--retry` failed because of the host, not the version. Fix the cause, then run `python3 <install-dir>/scripts/update --retry` again: the timer keeps skipping this version |
| Discord says the new version "is live and stays. Its backup service did not start" | The site works, but no backups are taken, and the updater does not try again. In `<install-dir>/server/deploy`, `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 20 backup` says why. Fix it, then run the same command with `up -d --no-deps backup` in place of `logs --tail 20 backup` |
| Discord says that `/data/.update-before.db` is of unknown origin | Nothing was stopped. Keep the file until you have copied it: [A checkpoint of unknown origin](upgrade-existing.md#a-checkpoint-of-unknown-origin) |
| Discord says "Next try in … h at the earliest" | The backup or something else on the host keeps failing, and the old version is running. Fix the cause; when the backup failed, the same message names it after "Reason:". Then wait for the next try, or start it: `python3 <install-dir>/scripts/update --retry` |
| Discord says "prod-image.env could not be written" | The new version runs and stays; later updates wait. **Do not start or recreate services before the image is pinned:** that would start the old version. Follow [Interrupted update recovery](upgrade-existing.md#interrupted-update-recovery) |
| The journal says `Update failed: RuntimeError`, and Discord says "recovery required" or "rollback FAILED" | The update was interrupted halfway. **Do not delete any file to make it go again.** Follow [Interrupted update recovery](upgrade-existing.md#interrupted-update-recovery) |
| The journal or Discord says "the approved image cannot be read from the registry" | Discord says so once it has lasted about ten minutes. Usually root's registry login expired: `docker login ghcr.io --username <your GitHub user>`, then step 3 again |
| The dashboard is down and nothing was reported | `cd <install-dir>/server/deploy`, then `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps`, then [Troubleshooting](troubleshooting.md) |

## 7. Going back to an older version on purpose

Prefer fixing forward: get the problem fixed on `main` and approve the fixed version.
That path is the tested one.

Going back by approving an older commit (step 2 with an older SHA, then step 3) is
possible but **has not been tested**, and it is only safe when no database change
was made between the two versions. Database changes only go forward: an older version
may not understand a database a newer one has changed. It starts anyway and logs a warning
that names the changes it does not know (`unknown_migrations`). If you must go back across a
database change, the safe route is a restore from a backup taken before the update
([Updates and recovery](upgrade-existing.md)), which loses what was entered since.

## One-time step for 1.0.0: keep a backup from just before

1.0.0 sorts the guests already stored into members and attendees, and joins rows that are
the same person at the same event. When one Luma guest was stored under two addresses, the
older row's address, earliest registration and check-in are kept, but not the name and
approval status it had. Only a backup from before the update still has those.

The updater takes one too, but reports its ID only when an update fails. So just before the
update, take your own:

```sh
cd <install-dir>/server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  run --rm --no-deps backup backup
```

It prints the snapshot ID. On the default schedule that snapshot is deleted after **48
hours**. Before then, on the recovery workstation, set up as for the
[restore drill](upgrade-existing.md#monthly-restore-drill), save it as it is, still encrypted:

```sh
DB_PATH=./drill-lock.db python3 server/deploy/backup.py download --snapshot <ID> \
  --output ./before-update.db.gz.age
```

`DB_PATH` is there for a recovery checkout of 1.0.0 or older, whose `download` stops without it
on a machine that has no `/data` folder. Later versions ignore it.

The command checks the file's size and SHA-256 and needs no age identity. Store the file with
your other long-term copies, and keep it until officers have checked the attendance of past
events. To open it later, use `scripts/restore-from-d1 --input <file>` with `--identity` and `--output`.

## One-time steps after updating to 0.19.0

0.19.0 makes the backup schedule configurable and changes its defaults: one Cloudflare
D1 backup a day at 03:00 UTC (it was every hour) and one Google Drive copy a month (it
was every day, plus a monthly copy). It also carries revision 5 of the backup Worker,
which keeps monthly recovery points and expires old hourly snapshots
([backup schedule and retention](../configuration.md#backup-schedule)). Step 1 has to
happen **before** the update; the others after it (step 3 of the update,
[*Update now*](#3-update-now)).

### 1. Before updating: choose the backup schedule

The schedule is saved in the dashboard database. The first time the 0.19.0 backup
service runs, it fills it in from `backup.env`, using the defaults for anything not
set there, and never reads those settings again. So an install that backs up every
hour today **backs up once a day after the update**, unless `backup.env` says
otherwise first.

To keep hourly backups (or to pick another schedule), add the settings you want to
`<install-dir>/server/deploy/backup.env` before you start the update, for example:

```sh
printf '
BACKUP_D1_SCHEDULE=hourly
' >> <install-dir>/server/deploy/backup.env
```

(run as root, like the rest of this page; it appends the line
`BACKUP_D1_SCHEDULE=hourly` to the file, after a blank line in case the file does not
end with one).

The other choices are `6h` and `daily` for `BACKUP_D1_SCHEDULE`, the UTC hour of the
daily backup in `BACKUP_D1_UTC_HOUR` (default `3`), and `off`, `weekly` or `monthly`
for `BACKUP_DRIVE_SCHEDULE`. Write the values exactly so, in lower case: any other
value (`1h`, `Hourly`) stops the 0.19.0 backup service, which then takes no backups;
the check below prints the error instead of the schedule. Nothing needs restarting: the update starts the backup
service afresh, and it reads `backup.env` then.

*To see what was saved,* after the update:

```sh
cd <install-dir>/server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  exec -T backup /app/dashboard-backup schedule
```

*You should see* `{"d1Schedule":"hourly","d1UtcHour":3,"driveSchedule":"monthly"}`, or
`"daily"` if you kept the default.

*If you updated first,* changing `backup.env` no longer does anything. Change the
saved schedule with `PUT /api/settings/backups` ([API](../api.md#backup-schedules)):
once the dashboard's Settings page for backups ships, use that instead; it is the
preferred route. Until then, sign in to the dashboard as someone with **Manage
connections**, open the browser's developer console on a dashboard page, and run
exactly this snippet (change only the three values; `d1UtcHour` is the UTC hour, 0 to
23, of the `daily` backup):

```js
fetch('/api/settings/backups', {method: 'PUT', headers: {'Content-Type': 'application/json'},
  body: JSON.stringify({d1Schedule: 'hourly', d1UtcHour: 3, driveSchedule: 'monthly'})}).then(r => r.json()).then(console.log)
```

Pasting code into the developer console is normally a warning sign: a page or a person
asking you to do it may be trying to take over your session. Paste only this snippet,
from this page. Chrome refuses the first paste and asks you to type `allow pasting`
first; do that, then paste again. The console prints the saved schedule, and the
backup service picks the change up within a minute.

### 2. Redeploy the backup Worker at revision 5

Setup never uploads over an existing Worker
([why](../configuration.md#the-backup-worker)), so an install made before 0.19.0 keeps
its old Worker until you redeploy it. Backups keep working meanwhile, but the old
Worker keeps only the newest 30 daily snapshots (no monthly ones), the backup service
alerts on Discord once that the Worker is out of date, and `scripts/setup verify`
reports **backup Worker revision** as a problem.

1. **Make a short-lived Cloudflare token** (**Manage account** → **Account API
   tokens** → **Create token** → **Create custom token**), limited to your account,
   expiring in a day:
   - **Account** → **Workers Scripts** → **Edit**: needed.
   - **Account** → **D1** → **Edit**: only for the migration step below.
   - **Zone** → **Workers Routes** → **Edit**, on the dashboard's zone: possibly
     needed. If the deploy fails with a routes or permission error, add it to the
     token and deploy again.
2. **Deploy**, on a computer with Node, from the `v0.19.0` tag of this repository:

   ```sh
   git clone <repository URL> officer-dashboard
   cd officer-dashboard
   git checkout v0.19.0
   cd server/deploy/backup-sink
   ```

   (In an existing checkout, `git fetch --tags && git checkout v0.19.0` instead.) Then
   edit `wrangler.toml`:
   - **Names.** If setup ran with `--name-prefix`, it put the prefix in front of the
     Worker's and the database's names. Set `name` to the Worker's real name (for
     example `club-dashboard-backup-sink`) and `database_name` to the database's,
     or `wrangler deploy` creates a second, unprefixed Worker beside yours. The
     prefix is `name_prefix` in `<install-dir>/server/deploy/setup-state.json` on
     the host (`sudo grep name_prefix …`; empty means no prefix), and the Cloudflare
     dashboard lists the real names under **Workers & Pages** and **Storage &
     databases** → **D1**.
   - **`database_id`**: your backup database's ID, from that D1 page.
   - **The backup hostname**, as in
     [fresh install step 4, item 6](fresh-install.md#4-prepare-encrypted-backups).

   Then, still in `server/deploy/backup-sink`:

   ```sh
   npm ci
   read -rs CLOUDFLARE_API_TOKEN && export CLOUDFLARE_API_TOKEN
   export CLOUDFLARE_ACCOUNT_ID=<your account ID>
   npx wrangler d1 migrations apply BACKUPS --remote   # only for a Worker older than revision 3
   npx wrangler deploy --keep-vars --var SINK_REVISION:5
   unset CLOUDFLARE_API_TOKEN
   ```

   The `read` line shows no prompt: paste the token and press Enter; nothing will
   appear.

   Revision 5 adds no migration. The migration step matters only for a Worker
   deployed before 0.18.0 that never got revision 3's table; on any other it finds
   nothing to apply. The deploy keeps the Worker's secrets and its other variables.
3. **Tidy up:** delete the token in Cloudflare. Then check, on the host, as in
   [step 5](#5-check).

### 3. If you run `scripts/setup apply`: check Access verification

0.19.0 needs no `setup apply`. If you run it anyway (for another one-time step, or
to give the Worker its webhook), it treats a **commented-out**
`CLOUDFLARE_ACCESS_TEAM_DOMAIN`, `CLOUDFLARE_ACCESS_AUD` or
`CLOUDFLARE_ACCESS_SERVICE_AUD` line in `server/deploy/dashboard.env` as missing and
writes all three back. When it turns verification on like this and
`CLOUDFLARE_ACCESS_MODE` is not set, it also writes `CLOUDFLARE_ACCESS_MODE=report`:
the dashboard then logs each request enforce would refuse but refuses none. A mode that
is set (`off`, `report` or `enforce`) is never changed.

So if you turned verification off by commenting those lines out
([as in the rollback](#one-time-step-sign-in-emails-for-an-install-that-already-runs)),
switch to the mode setting instead: uncomment the three lines and set
`CLOUDFLARE_ACCESS_MODE=off` (stop checking) or `CLOUDFLARE_ACCESS_MODE=report` (check
and log, refuse nothing) in `dashboard.env`, then recreate the dashboard as in
[Re-enable Access verification](#re-enable-access-verification), step 2. `setup apply`
leaves that line alone. To turn enforcement back on later, follow
[Re-enable Access verification](#re-enable-access-verification).

### 4. Google Drive: `Backups/daily` is no longer pruned

Drive copies now go to `Backups/monthly` (or `Backups/weekly`), and only that folder is
pruned, to its newest 12 copies. `Backups/daily` keeps the up to 30 daily copies made
before 0.19.0 for good. They stay restorable (`drive-backup list --kind daily`,
[Drive restore](../deployment.md#a-second-copy-in-google-drive)); delete the
folder by hand in Drive once you no longer want them.

Daily copies still waiting in the outbox when you update (Drive was disconnected or
failing) are never uploaded after it, and no alert names them. To see whether there
are any, after the update:

```sh
cd <install-dir>/server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml   exec -T backup ls /data/drive-outbox
```

Files named `dashboard-<YYYY-MM-DD>.db.gz.age` and `.json` are such copies. The same
backups are in Cloudflare D1, so delete them:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml   exec -T backup sh -c 'rm -f /data/drive-outbox/dashboard-????-??-??.*'
```

### 5. Check

```sh
<install-dir>/scripts/setup verify
```

*You should see,* under **Backups**, once the Worker is redeployed:

```text
  ok               backup Worker revision: revision 5
  ok               last backup: 2026-12-03 03:00 UTC (5h12m0s ago)
```

The **last backup** may be up to 26 hours old on the `daily` schedule (3 hours on
`hourly`, 8 on `6h`); it is a problem after that. Before the redeploy, the revision
line reads `problem … revision 4` (or 3), with "redeploy the Worker … to enable
revision 5 retention" under **Needs your attention**.

*Expect a "Backup store pruned N snapshots" alert in the first days* after moving
from `hourly` to `daily` with the revision 5 Worker (when the Worker has a working
Discord webhook). The old hourly snapshots now expire by age, at the daily backup: up
to about 24 a day over the first two or three days, or up to 48 at once if the Worker
is redeployed days after the update. That is more than the three that ordinary pruning
stays under. It stops once they are gone.

For a restore drill: the updater's pre-update snapshot is stored as an hourly snapshot,
and on the `daily` schedule revision 5 deletes hourly snapshots after 48 hours. To
restore that exact snapshot, do it by ID within two days of the update
([restore drill](upgrade-existing.md#monthly-restore-drill)).

## One-time step after updating to 0.18.0: grant permissions to teams

0.18.0 replaces the officer, director and leadership ranks with permissions that
teams hold ([Roles and permissions](../roles-and-permissions.md)). The update gives no
team any permission, except **Handles design requests** on teams that had that switch.
So right after it, only owners can invite, edit or deactivate officers, approve
purchases, change settings or do anything else that needs a permission. Everyone
else keeps what every officer can do (events, requests, contacts, design requests).

Do it once, as an owner, after the update itself ([step 3](#3-update-now)): sign in
to the dashboard and open **Settings** → **Teams**. For each team, open
**<team> permissions** and turn on what its members should be able to do; each switch
says what it allows ([the twelve permissions](../roles-and-permissions.md#permissions)).
To let someone else grant permissions later, give their team **Admin** as well as the
permissions they may hand out.

Each grant is in the audit log (`subteam.permissions_updated`) and reaches the team's
members without signing out: their open pages say "Your permissions changed" and show
what they can do now. A person's drawer on the Officers page lists what they can do and
which team grants it. People on no team with a permission still have
none, so put people with responsibilities on the teams that carry them.

## One-time step after updating to 0.18.0: backup Worker revision 3

0.18.0 carries revision 3 of the backup Worker, which sends Discord alerts when a
backup is read, when a request reaches it with a wrong bearer, and when many backups
are deleted at once ([what alerts](../configuration.md#backups-encrypted-d1-snapshots)).
Setup never uploads over an existing Worker, so an install made before 0.18.0 keeps
its old Worker until you redeploy it. Backups keep working meanwhile, but
`scripts/setup verify` reports **backup Worker revision** as a problem.

Do it once, after the update itself ([step 3](#3-update-now)). Updating straight to
0.19.0 or later, do item 1 as in
[0.19.0 step 2](#2-redeploy-the-backup-worker-at-revision-5) instead, with its
migration step; items 2 and 3 still apply.

1. **Redeploy the Worker,** on a computer with Node and Wrangler signed in to your
   Cloudflare account. In this release's `server/deploy/backup-sink`, set
   `database_id` in `wrangler.toml` to your backup database's ID and add your backup
   hostname as in [fresh install step 4, item 6](fresh-install.md#4-prepare-encrypted-backups).
   Then:

   ```sh
   npm ci
   npx wrangler d1 migrations apply BACKUPS --remote
   npx wrangler deploy --keep-vars --var SINK_REVISION:3
   ```

   The migration adds one table and changes nothing else. The deploy keeps the
   Worker's secrets.
2. **Give the Worker its webhook,** on the host, with a short-lived setup token
   ([fresh install, step C](fresh-install.md#c-preview-cloudflare-preview)) in
   `<values-dir>/cloudflare-token`:

   ```sh
   git -C <install-dir> pull
   <install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token
   ```

   *You should see* the step "set the backup Worker's Discord webhook secret from
   secrets/backup/discord-webhook-url" in the plan. It is there only when that file
   exists; without it the Worker sends no alerts.
3. **Check, then tidy up:** `<install-dir>/scripts/setup verify` reports the Worker at
   revision 3 (revision 5 if you deployed it as in 0.19.0 step 2). Delete the setup token in Cloudflare and `rm -r <values-dir>`.

## One-time step after updating to 0.17.0: host folders for saved keys

From 0.17.0 an owner can paste Discord and Google keys in the dashboard (**Settings** →
**Connections**), and stored Google sign-ins are sealed with their own key file. Both
need something on the host that an install made before 0.17.0 does not have. Until you
do this, the dashboard runs as before and the Connections panel is read-only.

Do it once, after the update itself ([step 3](#3-update-now)):

```sh
git -C <install-dir> pull
<install-dir>/scripts/setup host --yes
<install-dir>/scripts/setup install-units --no-enable-updates
cd <install-dir>/server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate dashboard
```

`install-units --no-enable-updates` refreshes the unit files and leaves automatic
updates as they are, on or off.

*You should see* `host` create two things and leave everything else as `exists`:
`secrets/app-managed`, the one folder the dashboard may write pasted keys to, and
`secrets/app/token-sealing-key`, the key that seals stored Google sign-ins. Then the
dashboard is recreated and **Settings** → **Connections** accepts changes.

Two things to know:

- **Pasted keys are files on the host, not rows in the database, so no backup holds
  them.** After a restore on a new machine, bring them with `scripts/setup export` and
  `import`, or paste them again.
- **Keep `token-sealing-key` with your recovery kit and never replace it.** A database
  restored without it keeps its Google sign-ins only until each is reconnected
  ([Token sealing key](../configuration.md#token-sealing-key)).

## One-time step: sign-in emails for an install that already runs

From the version in which every officer needs a **sign-in email** (their school email,
or their personal email when an admin ticks **Use personal email for sign-in**), the
dashboard puts that email on Cloudflare's allow list itself, and reads from Cloudflare which email each
person signed in with. An install made before that version needs the Cloudflare side
set up once. Until you do, everything keeps working as before: people get a sign-in
code only if their email is in the `Officers` group you keep by hand.

Do this after the update itself ([step 3](#3-update-now)), so the host runs the new
image. It takes about fifteen minutes. Nothing is deleted, and the `Officers` group is
not touched: it stays your break-glass list, so keep your own email in it.

1. **Refresh the scripts,** which gained a flag for this:

   ```sh
   git -C <install-dir> pull
   ```

2. **Make two Cloudflare tokens** and save each in its own file. Both are described in
   [Fresh install, step C](fresh-install.md#c-preview-cloudflare-preview):
   - *Setup's token:* the two permission tables of step C, with a one-week expiry. It
     needs nothing it did not need at install time: adding the group uses
     **Access: Groups Edit** and **Access: Policies Edit**, which are in the table.
   - *The dashboard's token,* named `officer-dashboard access sync`: only **Account** →
     **Access: Groups** → **Edit**, your account only, one year.

   ```sh
   mkdir -p <values-dir> && chmod 700 <values-dir>
   nano <values-dir>/cloudflare-token
   nano <values-dir>/cloudflare-access-sync-token
   chmod 600 <values-dir>/cloudflare-token <values-dir>/cloudflare-access-sync-token
   ```

3. **Preview.** It changes nothing.

   ```sh
   <install-dir>/scripts/setup preview --token-file <values-dir>/cloudflare-token
   ```

   *You should see* everything `ok` as before, plus `create` beside **Access group**
   `Officer Dashboard sign-in emails` and beside **Sign-in group in the policy**. If the
   second of those says `drift` instead, your allow policy is not the one the install
   guide describes; the line says what to add by hand
   ([Cloudflare setup, step 11](cloudflare.md#done-by-setup)).

4. **Apply.** No `--officers-email` is needed: the groups exist.

   ```sh
   <install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token \
     --access-sync-token-file <values-dir>/cloudflare-access-sync-token
   ```

   *You should see* a plan with exactly two steps, the group and its place in the
   policy, the question to type the hostname, `read back: ok` for both, and then
   `update` beside six settings under **Access verification in dashboard.env** and
   **Sign-in email sync**. When this run is the one turning verification on and the mode
   was not set, the Access verification heading has a seventh row,
   `update       dashboard.env CLOUDFLARE_ACCESS_MODE  = report`, followed by a line
   starting `CLOUDFLARE_ACCESS_MODE=report: the dashboard checks every assertion and logs
   each refusal, but refuses nothing yet.` Report mode refuses nothing, so this restart
   cannot lock anyone out; [switch to enforce](#re-enable-access-verification) once the
   log is clean. Run the same command a second time if you like: it reports
   `Nothing to create`, `exists` six times and `CLOUDFLARE_ACCESS_MODE=report is kept as it
   is; setup never changes it.`, and changes nothing.

5. **Restart the dashboard** so it reads the new settings:

   ```sh
   cd <install-dir>/server/deploy
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate dashboard
   ```

6. **Sign in, and start the sync.** Open `https://<your-hostname>` and pass the email
   code as usual. From that sign-in on, the dashboard knows your sign-in email: it becomes
   your school email if you had none, or switches you to your personal email if that is
   the one you signed in with. The same happens for each officer the next time they sign
   in, when the email they signed in with matches the school or personal email on their
   record. A school email someone typed into their old profile is kept but is **not** used
   for sign-in until it is proven that way or an admin confirms it: those people are
   listed at the top of the Officers page, with **Confirm … for sign-in** in each
   person's drawer. As an owner, open **Settings** →
   **Sign-in list**: the sync is waiting for you, shows
   who it would add, and starts when you press **Start syncing**
   ([details](cloudflare.md#start-syncing)).

7. **Check, then tidy up.**

   ```sh
   <install-dir>/scripts/setup verify
   rm -r <values-dir>
   ```

   Delete setup's token in Cloudflare (**Manage account** → **Account API tokens**).
   Keep `officer-dashboard access sync`: the dashboard uses it every day.

*If the dashboard does not start after step 5,* read its log
(`docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 30 dashboard`):
it names the setting it refuses. `scripts/setup verify` names it too.

*If every page answers "Cloudflare Access authentication required" (401) after step 5,*
the dashboard is enforcing and requests are reaching it without passing through its
Cloudflare Access application, or the application was made again and has a new audience
tag. To go back at once, set `CLOUDFLARE_ACCESS_MODE=report` in
`server/deploy/dashboard.env` (add the line, or change `enforce` to `report`) and repeat
step 5. Requests are let through again, and every refusal is still logged with its reason,
which is what you need to find the cause. Use `CLOUDFLARE_ACCESS_MODE=off` instead to stop
checking altogether. Change the mode rather than commenting out the three
`CLOUDFLARE_ACCESS_*` settings: `scripts/setup apply` treats a commented-out setting as
missing and writes it back, while it never changes a mode that is set. Then run `preview`
and compare, and follow
[Re-enable Access verification](#re-enable-access-verification).

*To turn the sync off again,* see
[Pause, roll the token, turn it off](cloudflare.md#pause-roll-the-token-turn-it-off).

## Re-enable Access verification

Use this to turn Access verification on safely: on first enabling it, after the rollback
above, or on an install where it was turned off by commenting out the three
`CLOUDFLARE_ACCESS_*` settings. `CLOUDFLARE_ACCESS_MODE` says what the dashboard does with
the assertion Cloudflare Access adds to each request, once all three settings are set:

| Mode | A request without a valid assertion | Sign-in email capture |
| --- | --- | --- |
| `enforce` (the default when unset) | refused with 401, and logged | from verified assertions |
| `report` | logged as `enforce` would refuse it (with `mode=report`), then let through | from verified assertions only; a refused one is never used |
| `off` | not checked; the three settings are ignored even when set | none |

Report mode never relaxes the dashboard's own sign-in: sessions, service tokens and OAuth
tokens are required as always. An unknown value stops the dashboard at startup, like a
partial set of the three settings. Two sign-in email rules apply only in `enforce` mode,
because only then does every request carry a verified email: an owner may change their own
sign-in email only to the address they signed in to Cloudflare with, and organization
setup shows the owner's sign-in email read-only. In `report` and `off` the owner can type
it, as on an install without verification.

**Before going back to an older image** (one released before `CLOUDFLARE_ACCESS_MODE`
existed, by hand or as in [Going back to an older version on
purpose](#7-going-back-to-an-older-version-on-purpose)): an older dashboard ignores the
mode and enforces whenever the three settings are set. Setting `report` or `off` is not
enough there. Comment out the three `CLOUDFLARE_ACCESS_*` settings first, and do not run
`scripts/setup apply` until you are back on a version that reads the mode.

1. **Set report mode.** In `server/deploy/dashboard.env`, make sure the three settings are
   set and not commented out (`scripts/setup apply` writes them, together with
   `CLOUDFLARE_ACCESS_MODE=report` when the mode was not set), and set:

   ```sh
   CLOUDFLARE_ACCESS_MODE=report
   ```

   Run `<install-dir>/scripts/setup verify`: **Access verification mode** says `pending`,
   `report mode: switch to enforce after 24h with zero refusals`. A **problem** on **Access verification settings** (an audience or team that
   does not match the application Cloudflare sends people to) is what enforce would refuse;
   fix that first.

2. **Recreate the dashboard** so it reads the setting:

   ```sh
   cd <install-dir>/server/deploy
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate dashboard
   ```

   Its log says `Cloudflare Access verification in report mode` near the start.

3. **Watch the log for at least 24 hours** of normal use, including a browser sign-in, an
   agent or MCP call and a scheduled service call (ingest, purchasing agent). From
   `<install-dir>/server/deploy`, list the refusals of the last day:

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --since 24h dashboard | grep 'Cloudflare Access assertion refused'
   ```

   No output means no refusals. Each `Cloudflare Access assertion refused ... mode=report` line is a request enforce
   would have refused. It names the `reason` (`missing_assertion`, `wrong_audience`,
   `wrong_issuer`, `expired`, `not_yet_valid`, `bad_signature`, `keys_unavailable`,
   `malformed`), the application (`app=site` or `app=services`), the path and the token's
   own issuer and audience. Lines are rate-limited to one per reason and application every
   10 seconds; `suppressed` counts the rest. `accepted only by a tolerance` lines are not
   refusals: they name a tolerance the request needed. Fix what the refusals point to (an
   application made again with a new audience tag, a path reaching the dashboard outside
   Cloudflare), recreate, and watch another 24 hours.

4. **Switch to enforce once there are zero refusals** in a full day: set
   `CLOUDFLARE_ACCESS_MODE=enforce` and recreate the dashboard as in step 2. Keep the line
   rather than removing it, so the file says which mode you chose. Its log says
   `Cloudflare Access verification on`. Open the site in a browser and check that pages
   still load; if they do not, set `report` again and recreate.

## What the updater does, step by step

For the curious, and for reading its messages. `scripts/update`:

1. Stops if another update is running, or if an earlier one needs recovery.
2. Reads the approved image. Same as the running one: done, silently.
3. Downloads the new image and clears local copies an earlier update left behind.
4. Stops the dashboard and the backup service, so nothing is written.
5. Takes an encrypted backup and a local copy of the database, and checks the copy.
6. Tries the new version's database changes on a second copy.
7. Starts the new version and checks its health for up to a minute.
8. Once it is healthy, never goes back. Records the new image in `prod-image.env`.
9. Starts the backup service, waits up to a minute until its log says `Backup loop started.`,
   and cleans up.
10. On any failure in steps 4 to 7, goes back as described in step 6 above.

The tunnel is not restarted by an update.
