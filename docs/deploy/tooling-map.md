# Operations tooling map

Which tool does each operations job, what it is written in, what tests it and what it needs. For
people who change these tools: the steps to run them are in the linked guides.

Several tools overlap on purpose. Each recovery path has to work when another one can't: the
checkpoint without the network, the restore client without the image or the lost host.

Three things tie the tools together:

- **The image** ([server/Dockerfile](../../server/Dockerfile)) holds `/app/dashboard` and
  `/app/dashboard-backup`. The host scripts are not in it: they come from the checkout on the host
  and can be older or newer than the image.
- **The backup Worker** ([server/deploy/backup-sink](../../server/deploy/backup-sink)) is embedded in
  `/app/dashboard`, with its D1 migrations. A change to its source needs a new revision in
  [sinkbundle.go](../../server/internal/setup/sinkbundle/sinkbundle.go).
- **Migrations** are two separate sets: the dashboard's
  ([server/internal/store/migrations](../../server/internal/store/migrations)), which the new version
  runs on the live database, and the Worker's
  ([backup-sink/migrations](../../server/deploy/backup-sink/migrations)), which setup or Wrangler
  runs on the backup database.

## Install and run

| Job | Tool | Language | Tests | Depends on |
| --- | --- | --- | --- | --- |
| [Set up a host and Cloudflare, check an install, make the recovery kit](setup.md) | [scripts/setup](../../scripts/setup), which runs `dashboard setup` ([server/internal/setup](../../server/internal/setup)) | Python, Go | `scripts/test_setup.py`, [scripts/setup_e2e.py](../../scripts/setup_e2e.py), the Go tests in `server/internal/setup` | [scripts/hostlib.py](../../scripts/hostlib.py), the pinned image; `apply` also the embedded Worker and its migrations |
| [Move an install to another machine](upgrade-existing.md#move-to-another-machine) | `scripts/setup export` and `import` | Python, Go | `scripts/test_setup.py`, the Go tests in `server/internal/setup/bundle` | the pinned image; the database moves separately |
| Start the dashboard in its container | [server/deploy/entrypoint.sh](../../server/deploy/entrypoint.sh) | Shell | the update rehearsal | the image, which contains it |
| [Run without Docker](other-setups.md#pi-under-systemd-without-docker) | [dashboard.service](../../server/deploy/dashboard.service) | systemd | `server/cmd/dashboard/main_test.go` | a Go binary built from the checkout |

## Update

| Job | Tool | Language | Tests | Depends on |
| --- | --- | --- | --- | --- |
| [Update, and go back when the new version fails](updating.md#what-the-updater-does-step-by-step) | [scripts/update](../../scripts/update) | Python | `scripts/test_operations.py`, [scripts/update-rehearsal.mjs](../../scripts/update-rehearsal.mjs) | [scripts/hostlib.py](../../scripts/hostlib.py); the image's `officerdashboard.*` labels and `dashboard-backup`; the backup Worker; the dashboard's migrations, tried on a copy first |
| [Run the updater every five minutes](updating.md#4-turn-automatic-updates-on-or-off) | [officer-dashboard-update.service](../../server/deploy/officer-dashboard-update.service), [officer-dashboard-update.timer](../../server/deploy/officer-dashboard-update.timer) | systemd | `scripts/test_operations.py`, `scripts/test_setup.py` | `scripts/update`; installed by `scripts/setup install-units` |
| [Save, restore and clean up the checkpoint](upgrade-existing.md#interrupted-update-recovery) | `dashboard-backup checkpoint`, `rollback` and `cleanup` ([server/cmd/dashboard-backup](../../server/cmd/dashboard-backup)) | Go | `checkpoint_test.go` beside it, the update rehearsal | the image; a stopped dashboard; no network |

## Back up

| Job | Tool | Language | Tests | Depends on |
| --- | --- | --- | --- | --- |
| [Back up on a schedule or by hand](backups.md#schedule) | `dashboard-backup loop` and `backup` ([server/cmd/dashboard-backup](../../server/cmd/dashboard-backup)) | Go | the Go tests beside it, [scripts/backup-roundtrip.mjs](../../scripts/backup-roundtrip.mjs) | the image; the backup Worker, at the revision the image needs; the schedule in the dashboard's database |
| [Store and prune the snapshots](backups.md#retention-in-the-backup-worker) | the backup Worker ([server/deploy/backup-sink](../../server/deploy/backup-sink)) | TypeScript | its `test` folder, `server/internal/setup/sinkbundle`, the round trip | its own D1 database and migrations; [redeployed by hand](backups.md#redeploy-the-backup-worker) |
| [Copy a snapshot to Google Drive](backups.md#the-google-drive-copy) | `dashboard-backup` queues it, the dashboard uploads it ([server/internal/drivebackup](../../server/internal/drivebackup)) | Go | `outbox_test.go` and `drive_backup_test.go` in `server/cmd`, the Go tests in `server/internal/drivebackup` | the image; the dashboard's Drive sign-in |
| [Back up without Docker](other-setups.md#pi-under-systemd-without-docker) | [server/scripts/backup](../../server/scripts/backup), [dashboard-backup.service](../../server/deploy/dashboard-backup.service), [dashboard-backup.timer](../../server/deploy/dashboard-backup.timer) | Shell, systemd | the round trip runs the script; the units have no test | `sqlite3`, `gzip` and `age` on the host; no image or Worker |

## Restore

Every restore ends with a person putting the file on the host:
[Put a restored database on the host](backups.md#put-a-restored-database-on-the-host).

| Job | Tool | Language | Tests | Depends on |
| --- | --- | --- | --- | --- |
| [Download, decrypt and check a snapshot off the host](backups.md#monthly-restore-drill) | [scripts/restore-from-d1](../../scripts/restore-from-d1), which runs [server/deploy/backup.py](../../server/deploy/backup.py) | Shell, Python | `scripts/test_recovery_client.py`, `scripts/test_operations.py`, the round trip | Python, `age` and the private key on the recovery workstation; the backup Worker, except with `--input`; no image |
| [Fetch a copy from Drive](backups.md#restore-from-drive) | `dashboard drive-backup list` and `restore` | Go | `server/cmd/dashboard/drive_backup_test.go` | the image and a working database; without them, a browser |
| Fetch the newest snapshot, still encrypted | `dashboard-backup download`, and `loop` when the database is missing | Go | `alerts_test.go` and `main_test.go` beside it | the image and the backup Worker |

## Release

| Job | Tool | Language | Tests | Depends on |
| --- | --- | --- | --- | --- |
| Decide whether to open a release | [scripts/release-gate.mjs](../../scripts/release-gate.mjs) | JavaScript | `scripts/release-gate.test.mjs` | the commit subjects |
| [Publish an image](../releases.md) and [approve it for production](updating.md#2-approve-the-new-version-in-github) | [scripts/release-image.mjs](../../scripts/release-image.mjs), from the release and promotion workflows | JavaScript | `scripts/release-image.test.mjs`, `scripts/release-publish.test.mjs`, `scripts/promote-production.test.mjs` | the image CI built |
| [Build the release package](../releases.md#what-a-release-carries) | [scripts/release-package.mjs](../../scripts/release-package.mjs) | JavaScript | `scripts/release-package.test.mjs` | the release tag |
| Check the release binary | [scripts/release-smoke.mjs](../../scripts/release-smoke.mjs) | JavaScript | CI runs it | a release build of the dashboard |
| [Create the release App](../releases.md#one-time-release-app-setup) | [scripts/setup-release-app.mjs](../../scripts/setup-release-app.mjs) | JavaScript | `scripts/setup-release-app.test.mjs` | the GitHub CLI |

## Change a tool

- `scripts/docs.test.mjs` fails when an operations script isn't linked here. A script that is only for
  development goes in the list in that test instead.
- Two rehearsals use real containers, a local Worker and made-up data, and CI runs both:
  `scripts/backup-roundtrip.mjs` backs up and restores, and
  [the update rehearsal](upgrade-existing.md#rehearse-an-update) updates and rolls back.
