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
| [Set up a host and Cloudflare, check an install, make the recovery kit](setup.md) | [scripts/setup](../../scripts/setup), which runs `dashboard setup` ([server/internal/setup](../../server/internal/setup)) | Python, Go | `scripts/test_setup.py`, [scripts/setup_e2e.py](../../scripts/setup_e2e.py), the Go tests in `server/internal/setup` | [scripts/hostlib.py](../../scripts/hostlib.py), Docker Compose, the pinned image; `apply` also the embedded Worker and its migrations |
| [Move an install to another machine](upgrade-existing.md#move-to-another-machine) | `scripts/setup export` and `import` | Python, Go | `scripts/test_setup.py`, the Go tests in `server/internal/setup/bundle` | the pinned image; the database is not in the bundle and moves by backup and restore |
| [Run the production stack](fresh-install.md) | [compose.cloudflare.yml](../../server/deploy/compose.cloudflare.yml), and [entrypoint.sh](../../server/deploy/entrypoint.sh) in the image | Compose, Shell | `scripts/deployment-env.test.mjs`, `server/internal/setup/hostfiles/layout_test.go`; [CI](../../.github/workflows/ci.yml) starts the dashboard from it | Docker Compose, the image pinned in `prod-image.env`, the env files and `secrets/` |
| [Build the image yourself](other-setups.md#build-the-image-yourself) | `docker buildx`; [compose.build.yml](../../server/deploy/compose.build.yml) is a build-only override | Compose | `scripts/deployment-env.test.mjs` | [server/Dockerfile](../../server/Dockerfile), a registry you can push to |
| [Run without Docker](other-setups.md#pi-under-systemd-without-docker) | [dashboard.service](../../server/deploy/dashboard.service) | systemd | `server/cmd/dashboard/main_test.go` | a Go binary built from the checkout |

## Update

| Job | Tool | Language | Tests | Depends on |
| --- | --- | --- | --- | --- |
| [Update, and go back when the new version fails](updating.md#what-the-updater-does-step-by-step) | [scripts/update](../../scripts/update) | Python | `scripts/test_operations.py`, the update rehearsal | [scripts/hostlib.py](../../scripts/hostlib.py), Docker Compose; the image's `officerdashboard.*` labels and `dashboard-backup`; the backup Worker; the dashboard's migrations, tried on a copy first |
| [Run the updater every five minutes](updating.md#4-turn-automatic-updates-on-or-off) | [officer-dashboard-update.service](../../server/deploy/officer-dashboard-update.service), [officer-dashboard-update.timer](../../server/deploy/officer-dashboard-update.timer) | systemd | `scripts/test_operations.py`, `scripts/test_setup.py` | `scripts/update`; installed by `scripts/setup install-units` |
| Ask the Worker whether it would take a backup now | `dashboard-backup sink-check`, which the updater runs before it stops anything | Go | `sink_check_test.go` | the image, the backup Worker |
| Save the checkpoint, `/data/.update-before.db` | `dashboard-backup checkpoint`, run by the updater | Go | `checkpoint_test.go`, the update rehearsal | the image; **the dashboard and backup service stopped** |
| Clean the checkpoint up | `dashboard-backup cleanup --leftover`, run by the updater before it stops anything; `cleanup --transaction <ID>`, run by the updater at the end, or by hand at the end of [a recovery](upgrade-existing.md#interrupted-update-recovery); without either only after [a marker from 1.0.0 or older](upgrade-existing.md#markers-from-100-and-older) | Go | `checkpoint_test.go`, the update rehearsal | the image; the dashboard can run |
| Rehearse an update | [scripts/update-rehearsal.mjs](../../scripts/update-rehearsal.mjs), in its [workflow](../../.github/workflows/update-rehearsal.yml) | JavaScript | `scripts/update-rehearsal.test.mjs` | Docker Compose, a local Worker and registry |
| Rehearse the latest published database upgrade and rollback | [Release rehearsal](../../scripts/release-rehearsal.mjs), [sample data](../../scripts/tests/release-rehearsal/seed.go), [row comparison and allowed changes](../../scripts/tests/release-rehearsal/compare.mjs), [workflow](../../.github/workflows/release-rehearsal.yml) | JavaScript and Go | `node --test scripts/release-rehearsal.test.mjs` | Verified release package, loopback only during the rehearsal |

The [fixture rows](../../scripts/tests/release-rehearsal/seed.sql) cover stored data from the published release.
An empty table the sample already fills fails the check, while a new empty table triggers a warning to add rows in `seed.sql` and its name to `sampledTables` in `compare.mjs`.
The [program runner](../../scripts/tests/release-rehearsal/program.mjs) starts the old server only on its original or restored database.
The rehearsal does not test v1.4.2 directly on the upgraded database.

For an intended change, add its reason and exact expected values to `afterUpgrade` in
[compare.mjs](../../scripts/tests/release-rehearsal/compare.mjs) under the migration filename.
For example, 0071 uses `add('access_sync_members', 'group_approved', () => 0n)` because existing members have no group approval.
Rebuilds must also preserve rowids unless an exception explicitly accounts for them.

The Go tests named here and below without a folder are in
[server/cmd/dashboard-backup](../../server/cmd/dashboard-backup).

## Back up

| Job | Tool | Language | Tests | Depends on |
| --- | --- | --- | --- | --- |
| [Back up on a schedule](backups.md#schedule) | `dashboard-backup loop`, the backup service | Go | the Go tests beside it, the round trip | the image; the backup Worker (an older revision than the image needs only alerts); the schedule in the dashboard's database, which `dashboard-backup schedule` prints |
| [Back up by hand](backups.md#schedule), and before an update | `dashboard-backup backup`: to D1 only, never to Drive | Go | the same | the image, the backup Worker |
| [Copy a snapshot to Google Drive](backups.md#the-google-drive-copy) | `dashboard-backup loop` queues it, the dashboard uploads it ([server/internal/drivebackup](../../server/internal/drivebackup)) | Go | `outbox_test.go`, `server/cmd/dashboard/drive_backup_test.go`, the Go tests in `server/internal/drivebackup` | the image; the dashboard's Drive sign-in |
| [Export the membership database](backups.md#monthly-restore-drill), as SQL | `dashboard-backup loop` each week when it is set up, or `dashboard-backup membership` by hand | Go | `outbox_test.go` | the image; the membership D1 database and a token for it ([settings](../configuration.md#backups-encrypted-d1-snapshots)); the backup Worker, which stores it as `d1-weekly` |
| [Store and prune the snapshots](backups.md#retention-in-the-backup-worker) | the backup Worker ([server/deploy/backup-sink](../../server/deploy/backup-sink)) | TypeScript | its `test` folder, `server/internal/setup/sinkbundle`, the round trip | its own D1 database and migrations; [redeployed by hand](backups.md#redeploy-the-backup-worker) |
| [Back up without Docker](other-setups.md#pi-under-systemd-without-docker) | [server/scripts/backup](../../server/scripts/backup), [dashboard-backup.service](../../server/deploy/dashboard-backup.service), [dashboard-backup.timer](../../server/deploy/dashboard-backup.timer) | Shell, systemd | the round trip runs the script; the units have no test | `sqlite3`, `gzip` and `age` on the host; no image or Worker |

The round trip is [scripts/backup-roundtrip.mjs](../../scripts/backup-roundtrip.mjs), which the
[security workflow](../../.github/workflows/security.yml) runs: it backs up to a local Worker and
restores.

## Restore

In an emergency, follow the procedure for the install. Don't work from the tables below.

| What happened | Procedure |
| --- | --- |
| Docker: the database or the host is lost, or the data must go back to a backup | [Put a restored database on the host](backups.md#put-a-restored-database-on-the-host) |
| Docker: an update was interrupted, or its rollback failed | [Interrupted update recovery](upgrade-existing.md#interrupted-update-recovery). It says whether to restore at all |
| Docker: back to an older version on purpose | [Going back to an older version](updating.md#7-going-back-to-an-older-version-on-purpose) |
| systemd: the database must go back to a backup | [Restore a backup under systemd](other-setups.md#restore-a-backup-under-systemd) |
| systemd: an upgrade must be undone | [Rollback under systemd](other-setups.md#rollback-under-systemd) |

**From a snapshot.** Getting one does not replace the live database, so the dashboard can keep running.
Putting the decrypted file in place is done by hand, with the dashboard and its backup service or timer
stopped.

| Job | Tool | Takes | Leaves | Tests | Depends on |
| --- | --- | --- | --- | --- | --- |
| [Download, decrypt and check](backups.md#monthly-restore-drill) | [scripts/restore-from-d1](../../scripts/restore-from-d1) (Shell), which runs [server/deploy/backup.py](../../server/deploy/backup.py) `restore` (Python) | the newest snapshot of the dashboard, or the one `--snapshot <ID>` names; with `--input`, a file you have | a decrypted database at `--output` | `scripts/test_recovery_client.py`, `scripts/test_operations.py`, the round trip | a recovery workstation with Python, `age` and the private key; the backup Worker, except with `--input`; no image |
| [Keep a snapshot, still encrypted](backups.md#monthly-restore-drill) | `backup.py download` (Python) | the same choice, without `--input` | an encrypted file at `--output` | the same script tests | Python and the backup Worker |
| [Get the membership export](backups.md#monthly-restore-drill) | `backup.py download --snapshot d1-weekly` (Python) | the newest export | encrypted, compressed SQL, **not a dashboard database** | the same script tests | Python and the backup Worker; its own drill, into a local D1 database |
| [Get a copy from Drive](backups.md#restore-from-drive) | `dashboard drive-backup list` and `restore` (Go) | `--latest`, the newest in the folder of the saved schedule (`monthly` when it is `off`), or `--name <file>` | an encrypted file at `--output` | `server/cmd/dashboard/drive_backup_test.go` | the image and the dashboard's database, for its Drive sign-in; without them, download it in a browser. Both commands may save the Drive sign-in in that database, but never migrate it |
| Get a snapshot on the host | `dashboard-backup download --output <file>` (Go) | the newest snapshot of the dashboard | an encrypted file at `--output` | `main_test.go`, `alerts_test.go` | the image and the backup Worker |
| Have one ready when the database is missing | `dashboard-backup loop` (Go), by itself | the newest snapshot of the dashboard, but **it keeps an older one it staged before** while the Worker still has that one | `/data/dashboard.db.recovery.age`, encrypted; it restores nothing | `recovery_test.go` | the image and the backup Worker |

**From the checkpoint.** Only for the update that saved it.

| Job | Tool | Tests | Depends on |
| --- | --- | --- | --- |
| Put `/data/.update-before.db` back as the live database after a failed update | `dashboard-backup rollback --transaction <ID>` (Go), run by the updater, or by hand in [the recovery](upgrade-existing.md#interrupted-update-recovery) | `checkpoint_test.go`, the update rehearsal | the image named as `maintenance` in `update-recovery-required.json`, and its `transaction` ([a marker from 1.0.0 or older](upgrade-existing.md#markers-from-100-and-older) has neither); **the dashboard and backup service stopped**; no key or Worker |
| Check that an image is safe to roll back with, when [the marker names none](upgrade-existing.md#markers-from-100-and-older) | `scripts/update --check-image <image@sha256:…>` (Python) | `scripts/test_operations.py` | Docker and that image |
| Record that the original database is back | `scripts/update --mark-original-ready` (Python), before the previous version starts | `scripts/test_operations.py` | the recovery marker |

## Release

| Job | Tool | Language | Tests | Depends on |
| --- | --- | --- | --- | --- |
| Decide whether to open a release | [scripts/release-gate.mjs](../../scripts/release-gate.mjs), in [release-please.yml](../../.github/workflows/release-please.yml) | JavaScript | `scripts/release-gate.test.mjs` | the commit subjects |
| [Publish an image](../releases.md) | [scripts/release-image.mjs](../../scripts/release-image.mjs), in [release-publish.yml](../../.github/workflows/release-publish.yml) | JavaScript | `scripts/release-image.test.mjs`, `scripts/release-publish.test.mjs` | the image CI built |
| [Approve an image for production](updating.md#2-approve-the-new-version-in-github) | the same script, in [promote-production.yml](../../.github/workflows/promote-production.yml) | JavaScript | `scripts/release-image.test.mjs`, `scripts/promote-production.test.mjs` | the image CI built |
| [Build the release package](../releases.md#what-a-release-carries) | [scripts/release-package.mjs](../../scripts/release-package.mjs), in [release-package.yml](../../.github/workflows/release-package.yml) | JavaScript | `scripts/release-package.test.mjs` | Git, the release tag, and the list of published releases or `--backfill` |
| Check the release binary | [scripts/release-smoke.mjs](../../scripts/release-smoke.mjs), in [ci.yml](../../.github/workflows/ci.yml) | JavaScript | CI runs it | a release build of the dashboard |
| [Create the release App](../releases.md#one-time-release-app-setup) | [scripts/setup-release-app.mjs](../../scripts/setup-release-app.mjs) | JavaScript | `scripts/setup-release-app.test.mjs` | the GitHub CLI |

## Change a tool

`scripts/docs.test.mjs` fails when a file in `scripts/`, `server/scripts/` or `server/deploy/` isn't
linked here. One that isn't an operations script goes in the list in that test instead.
