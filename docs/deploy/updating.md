# Update the dashboard

How a running install gets a newer version, by hand or automatically. All commands run on the host
as root (`sudo -i`). `<install-dir>` is where the code lives, for example `/opt/officer-dashboard`.

For a first install, see [Fresh install](fresh-install.md). For a lost host, see
[Put a restored database on the host](backups.md#put-a-restored-database-on-the-host). For a move to another
machine or an interrupted update, see [Updates and recovery](upgrade-existing.md).

**In short**

1. A maintainer approves a new version in GitHub ([step 2](#2-approve-the-new-version-in-github)).
2. On the host: `systemctl start officer-dashboard-update.service` ([step 3](#3-update-now)).
3. The updater backs up, tests the new version, switches to it, and goes back by itself if the new
   version is unhealthy.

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

**Don't pull an image and restart Compose by hand to update.** That skips the updater's backup, its test of
the new version and its rollback.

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

**Before you approve,** check that the dashboard address in every bot and script starts with `https://`. The
dashboard refuses agent and service-token requests that came over plain `http://`. With automatic updates on, the
host updates within minutes of the approval.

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

The command returns when the update is over: under a minute on a small database, a few minutes on a
large one. The dashboard is stopped meanwhile, while a backup is taken and the new version is tested.

*You should see* `Production update from … to …` and then `Production update succeeded: <version>` in
the journal, and the second message in Discord if a notification channel was chosen during install.
The version is a release number, or `<version>-dev+<commit>` for a commit between releases.

**If the update fails,** the journal has a line `Update failed: …` and systemd reports the service as
failed. The sure test is the version ([step 1](#1-see-which-version-is-running)): it should now be the
commit you approved.

**If nothing changed,** the journal shows only the systemd lines within a few seconds. Either the host
already runs the approved image (nothing new was approved in step 2), or this exact version failed here
before and is skipped ([step 6](#6-when-an-update-fails)). A version that is waiting for its next try
says so in the journal.

**After an update,** run `dashboard mcp-check https://<your-hostname>`
([the command in Docker](cloudflare.md#10-check-it-from-outside)).

**If it says "https only", don't go back to the older version.** The dashboard works for people in the
browser. Since 1.5.0 it refuses agents, bots and scripts whose requests arrive as plain `http://`. Give them
the `https://` address. If they have it already, a proxy in front of the dashboard reports the wrong scheme:
[set its `X-Forwarded-Proto`](other-setups.md#whats-in-the-image).

**What 1.5.0 changes in Google Calendar.** On its first start it takes the description out of the calendar
entries of coming events that have outside guests, because descriptions are now [notes for
officers](../org-calendar.md#an-events-notes-on-the-calendar).

*If the unit is not found,* the updater was never installed:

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
means the installed unit differs from the new one and was left alone. If you never changed it
yourself, delete it (`rm /etc/systemd/system/<unit>`) and run `install-units` again. If you did, carry
the new file's changes over by hand, above all `KillMode`, `TimeoutStartSec` and `TimeoutStopSec`,
which give a rollback time to finish, then run `systemctl daemon-reload`. Your settings and secrets in `server/deploy` are not tracked by git and
are not touched.

The refresh is also the only way a newer `cloudflared`, the tunnel that faces the
internet, reaches the host: its version is in `compose.cloudflare.yml`, and the updater
replaces only the dashboard and backup containers. Start the new version afterwards; the
site is unreachable for a few seconds:

```sh
cd <install-dir>/server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --no-deps cloudflared
```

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
| Discord says "Production update not started" | Nothing was stopped. The message names a problem in the host's settings, such as an invalid env file or a renamed setting. Fix it, then step 3 again |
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

Prefer fixing forward: get the problem fixed on `main` and approve the fixed version. That path is the
tested one.

Approving an older commit (step 2 with an older SHA, then step 3) is possible but **has not been
tested**, and it is only safe when no database change was made between the two versions. Database
changes only go forward. An older version starts on a newer database and logs a warning that names the
changes it does not know (`unknown_migrations`), but may not work correctly.

Versions before 0.19.0 ignore `CLOUDFLARE_ACCESS_MODE` and enforce whenever the three
[Access settings](../configuration.md#core) are set. If the mode is `report` or `off`, comment the three out
before you go back that far, and do not run `scripts/setup apply` there.

Migration 0077 (members' Discord accounts) is no obstacle to going back to 1.5.0. Migration 0078 is one:

### Back across migration 0078 (contact types)

**Don't start 1.6.1 or older on a database that a version with migration 0078 has changed,** so don't approve
such a version while that database is in use. The migration replaces two columns of the external contacts. An
older version starts with only the warning above, but External Contacts, the search and Buildspace + Launchpad
then fail with `no such column`. Go back only with the backup from before the update: follow [Across a database
change](#across-a-database-change). You lose everything that was entered or changed in the dashboard since that
backup.

The updater's own rollback after a failed update is not affected: it puts back the whole database from before
the update.

### Back from 1.5.0 to 1.4.2 or older

**Don't start 1.4.2 or older on a database that 1.5.0 has changed,** so don't approve such a version while
that database is in use. Go back only with the backup from before the update: follow [Across a database
change](#across-a-database-change). You lose everything that was entered or changed in the dashboard since
that backup. What it already sent to Google, Luma or Discord stays there.

The reason is the events' descriptions. In 1.5.0 they are the officers' internal notes. Older versions take
them for public text.

If you can't avoid starting the older version on the changed database, do this **first, while 1.5.0 still
runs**:

- **Keep the notes from outside guests.** Either take everyone who isn't an active officer off the guest
  lists of all coming events, or disconnect the club calendar in Settings > Google accounts. Google may
  email the guests you take off. Otherwise the older version writes the notes into the calendar entries of
  coming events within seconds of its start, without anyone editing something. No email goes out, but
  invited guests can read them there. While it runs, don't add outside guests to events or connect the
  calendar again. **If it has already happened,** start 1.5.0 again: it takes the notes out of those
  entries.
- **Tell the officers not to choose a plan in Settings > Luma there.** The next part says why.

The older version also does this on such a database:

- Scripts with a `calendar:read` or `calendar:write` token can read the notes of events. Revoke those tokens
  first if they shouldn't.
- The event files in Google Drive also get the text that shared meeting notes added to events.
- People who wait in a group invite can't join. If the sign-in sync is on, it can take their emails out of
  the Cloudflare Access group. After you go forward again, they can join if their link is still open.

**Luma.** Migration 0073 sets Luma to **No Luma** for older versions: they send nothing to Luma, also not
what waits, and take nothing from it, while the newer version keeps the club's plan and key.

- With Luma Plus chosen there, an older version would publish the notes of events that wait to be sent at
  once, those of others with their next edit, and replace notes with the text on Luma. With Luma Free, which
  also runs where nobody ever chose a plan, its handoff kit offers the notes for copying.
- Changes made on Luma meanwhile are missed. After going forward again, compare the events edited in between
  with their Luma pages; what waited is sent then. The newer version forgets a plan chosen in the older one
  and uses its own: check it in Settings > Luma, which says No Luma when it never had one and somebody chose
  there.

### Across a database change

Do not use the updater. Go back with a backup from before the update
changed the database, which loses what was entered since. In a full store on `hourly` or `6h`, the updater's
own copy lasts [about a day, or less for a large database](backups.md#retention-in-the-backup-worker). One made in
the first five minutes of an hour counts as a scheduled copy and can be gone after a few hours. From `server/deploy`:

1. On the recovery workstation, restore
   [a snapshot from before the update changed the database](backups.md#find-a-snapshots-id), or the newest Drive
   copy from before that, and
   [check that it fits](backups.md#check-that-a-backup-fits-an-older-version) the older version. Then do steps
   2 to 4 of [Put a restored database on the host](backups.md#put-a-restored-database-on-the-host).
   **Start nothing, and leave the update timer off:** a newer image would change the restored database again.
2. Get the older version's digest and put it in `prod-image.env`, as
   `DASHBOARD_IMAGE=ghcr.io/cseed-org/officer-dashboard@sha256:<digest>`:

   ```sh
   docker buildx imagetools inspect ghcr.io/cseed-org/officer-dashboard:sha-<first 7 characters of its commit>
   ```

3. Check the pin. This opens no database, and must print the first 7 characters of the older version's
   commit:

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml run --rm --no-deps --entrypoint /app/dashboard dashboard version
   ```

4. Start it: `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d`.
   Do the checks in step 6 there, but not the timer, and [clean up](backups.md#clean-up-after-a-restore).
5. **Updates may go on again** only when `:prod` is this same digest, after you approved the older commit
   ([step 2](#2-approve-the-new-version-in-github)), or a fixed newer version you want. Until then, neither turn
   the timer on nor start the updater by hand; after that, turn the timer on only if it was on before. Check with
   `docker buildx imagetools inspect ghcr.io/cseed-org/officer-dashboard:prod`.

## Re-enable Access verification

Use this to turn Access verification on safely: when you first enable it, and after you turned it off.
`CLOUDFLARE_ACCESS_MODE` says what the dashboard does with the assertion Cloudflare Access adds to each
request, once all three [Access settings](../configuration.md#core) are set:

| Mode | A request without a valid assertion | Sign-in email capture |
| --- | --- | --- |
| `enforce` (when unset) | refused with 401, and logged | from verified assertions |
| `report` | logged with `mode=report`, then let through | from verified assertions only |
| `off` | not checked; the three settings are ignored | none |

No mode relaxes the dashboard's own sign-in. Two sign-in email rules apply only in `enforce`: an owner
may change their own sign-in email only to the address they signed in to Cloudflare with, and
organization setup shows the owner's sign-in email read-only.

**If every page answers "Cloudflare Access authentication required" (401),** set
`CLOUDFLARE_ACCESS_MODE=report` and recreate the dashboard (step 2). Requests are let through again and
every refusal is logged with its reason. Change the mode rather than commenting out the three
settings: `scripts/setup apply` writes a commented-out setting back, but never changes a mode that is set.

1. **Set report mode.** In `server/deploy/dashboard.env`, make sure the three settings are there and
   not commented out ([`scripts/setup apply`](setup.md#sign-in-sync-and-access-verification) writes
   them), and set `CLOUDFLARE_ACCESS_MODE=report`. Run `<install-dir>/scripts/setup verify`: **Access
   verification mode** says `pending`. A **problem** on **Access verification settings** is what
   enforce would refuse, so fix that first.
2. **Recreate the dashboard:**

   ```sh
   cd <install-dir>/server/deploy
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate dashboard
   ```

   Its log says `Cloudflare Access verification in report mode` near the start.
3. **Watch the log for at least 24 hours** of normal use, including a browser sign-in, an agent or MCP
   call and a scheduled service call (ingest, purchasing agent):

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --since 24h dashboard | grep 'Cloudflare Access assertion refused'
   ```

   No output means no refusals. Each line is a request enforce would have refused, with its `reason`
   (`missing_assertion`, `wrong_audience`, `wrong_issuer`, `expired`, `not_yet_valid`,
   `bad_signature`, `keys_unavailable`, `malformed`), the application (`app=site` or `app=services`),
   the path, and the token's issuer and audience. There is at most one line per reason and application
   every 10 seconds; `suppressed` counts the rest. Lines with `accepted only by a tolerance` are not
   refusals. Fix the cause (an application made again with a new audience tag, or a path that reaches
   the dashboard outside Cloudflare), recreate, and watch another 24 hours.
4. **Switch to enforce after a full day with no refusals:** set `CLOUDFLARE_ACCESS_MODE=enforce` and
   recreate the dashboard. Its log says `Cloudflare Access verification on`. Open the site in a browser.
   If pages do not load, set `report` again and recreate.

## What the updater does, step by step

`scripts/update`, for reading its messages:

1. Stops if another update is running, or if an earlier one needs recovery.
2. Reads the approved image. It is done if that is the running one, if it was rejected before, or if the
   wait before the next try is not over. `--retry` overrides the last two.
3. Checks the Compose settings, creates `secrets/app-managed` if it is missing, and refuses a setting
   that has been renamed.
4. Downloads the new image and asks the backup Worker whether it would take a backup.
5. Clears local copies an earlier update left behind.
6. Stops the dashboard and the backup service.
7. Takes an encrypted backup and a local copy of the database, and checks the copy.
8. Tries the new version's database changes on a second copy.
9. Starts the new version and checks its health for up to a minute.
10. Once it is healthy, never goes back. Records the new image in `prod-image.env`.
11. Starts the backup service, waits up to a minute until its log says `Backup loop started.`, and
    cleans up.

On a failure in steps 6 to 9 it goes back as described in step 6 above. An update does not restart the
tunnel.
