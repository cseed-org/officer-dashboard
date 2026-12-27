# Other setups

The alternatives to the recommended [fresh install](fresh-install.md) (the published image in Docker,
behind a Cloudflare Tunnel). Each one assumes you know that guide.

- [Pi under systemd, without Docker](#pi-under-systemd-without-docker)
- [Build the image yourself](#build-the-image-yourself)
- [What's in the image](#whats-in-the-image)

## Pi under systemd, without Docker

The dashboard runs as a normal program (`dashboard serve`) under systemd, the service manager
built into Linux. You build it on the Pi. Backups are encrypted nightly files on the host
unless you configure an off-site copy.

| | Docker (main guide) | systemd |
| --- | --- | --- |
| Gets the dashboard by | downloading the image | building it on the Pi |
| Database | `/data/dashboard.db` in the `dashboard-data` volume | `/var/lib/officer-dashboard/dashboard.db` |
| Backup | age-encrypted D1 snapshots, daily by default (hourly or every 6 hours if chosen) | age-encrypted `scripts/backup` nightly; off-site with an executable `BACKUP_REMOTE` hook |
| Settings file | `server/deploy/dashboard.env` | `/etc/officer-dashboard/env` |
| Tunnel | a `cloudflared` container → `http://dashboard:8090` | `cloudflared` installed on the Pi → `http://127.0.0.1:8090` |

### Install

Replace `<install-dir>` with your absolute binary installation directory. Render
the unit templates with that path using the `sed` commands below.
For these manual rendering commands, choose a path without `&`, `|`, `\`, `%` or `"`; spaces are supported. It must not be under
`/home` or `/root`, which the units cannot read (`ProtectHome=true`): use, for example, `/opt/officer-dashboard`.

1. **Tools:** `sudo apt install git build-essential sqlite3`, Go matching
   [server/go.mod](../../server/go.mod) from
   [go.dev/dl](https://go.dev/dl/) (`linux-arm64`; Debian's Go is too old), and Node 26 LTS from [nodejs.org](https://nodejs.org/en/download).
2. **Cloudflare:** do [Cloudflare setup](cloudflare.md) with two differences in step 1: pick
   **Debian** and **run** Cloudflare's install command on the Pi, and set the Service URL to
   `http://127.0.0.1:8090`. Configure a separate off-site destination for `BACKUP_REMOTE`.
3. **Discord:** [Discord setup](fresh-install.md#3-create-the-discord-app).
4. **Build**, from the repository root, after checking out your reviewed release tag or commit:
   ```sh
   (cd web && npm ci && npm run build)
   (cd server && make build-release)
   cd server
   ./bin/dashboard version
   ```
   You should see the version or commit. Every command below runs in `server/`.
5. **Install** (this follows the header of `deploy/dashboard.service`):
   ```sh
   sudo useradd --system --home /var/lib/officer-dashboard --shell /usr/sbin/nologin dashboard
   sudo install -d -m 0755 "<install-dir>"
   sudo install -m 0755 bin/dashboard "<install-dir>/dashboard"
   sudo install -d -m 0750 -o root -g dashboard /etc/officer-dashboard
   sudo install -m 0640 -g dashboard deploy/dashboard.env.example /etc/officer-dashboard/env
   sudoedit /etc/officer-dashboard/env
   ```
   Create a host secret file, then enter the Discord client secret with `sudoedit`:
   ```sh
   sudo install -d -m 0750 -o root -g dashboard /etc/officer-dashboard/secrets
   sudo install -m 0640 -o root -g dashboard /dev/null /etc/officer-dashboard/secrets/discord-client-secret
   sudoedit /etc/officer-dashboard/secrets/discord-client-secret
   ```
   Create the [token sealing key](../configuration.md#token-sealing-key) once, and keep a copy offline with
   your backup key. Never run this again on an install that has one:
   ```sh
   sudo sh -c 'set -eu; f=/etc/officer-dashboard/secrets/token-sealing-key; test ! -e "$f"
     umask 077; openssl rand -hex 32 > "$f"; chown root:dashboard "$f"; chmod 0640 "$f"'
   ```
   In `/etc/officer-dashboard/env`, set `APP_URL=https://<your-hostname>`,
   `DISCORD_CLIENT_ID`, `BOOTSTRAP_OWNER_DISCORD_ID` and optionally `BOOTSTRAP_OWNER_NAME`.
   Replace the two active container paths, or the service does not start:
   `DISCORD_CLIENT_SECRET_FILE=/etc/officer-dashboard/secrets/discord-client-secret` and
   `TOKEN_SEALING_KEY_FILE=/etc/officer-dashboard/secrets/token-sealing-key`.
   Do not also set `DISCORD_CLIENT_SECRET`. For each optional `_FILE` setting you enable,
   create a host secret file with the same ownership/mode and use its host path.
   `TRUSTED_PROXIES` can stay unset: `cloudflared` on the Pi connects from the Pi
   itself, which is trusted by default.
6. **Start:**
   ```sh
   sed 's|@INSTALL_DIR@|<install-dir>|g' deploy/dashboard.service | sudo tee /etc/systemd/system/dashboard.service > /dev/null
   sudo systemctl daemon-reload && sudo systemctl enable --now dashboard
   sudo journalctl -u dashboard -n 50 --no-pager
   ```
   You should see `msg=listening`. Then sign in as owner, connect services, and verify the installation
   using [Fresh install](fresh-install.md#7-sign-in-and-connect-services). The checks differ:
   `curl -s http://127.0.0.1:8090/api/health` should print `{"db":true,"ok":true}`, and the
   migration count is
   `sudo -u dashboard env DB_PATH=/var/lib/officer-dashboard/dashboard.db "<install-dir>/dashboard" migrate`.
   The outside check: `./bin/dashboard mcp-check https://<your-hostname>`, with the same two
   variables as [Cloudflare step 10](cloudflare.md#10-check-it-from-outside).
7. **Nightly encrypted backup:** install the age CLI, then set the public `BACKUP_AGE_RECIPIENT` in the
   service env file. Keep its private identity off-host. Leave `BACKUP_DIR` unset: the unit sets
   `/var/lib/officer-dashboard/backups`. Another folder also needs a `ReadWritePaths=` line in the unit.
   ```sh
   sudo install -m 0755 scripts/backup "<install-dir>/backup"
   sed 's|@INSTALL_DIR@|<install-dir>|g' deploy/dashboard-backup.service | sudo tee /etc/systemd/system/dashboard-backup.service > /dev/null
   sudo install -m 0644 deploy/dashboard-backup.timer /etc/systemd/system/
   sudo systemctl daemon-reload && sudo systemctl enable --now dashboard-backup.timer
   sudo systemctl start dashboard-backup.service
   sudo journalctl -u dashboard-backup -n 20 --no-pager
   ```
   You should see `Encrypted backup written`. It keeps the newest 30 (`KEEP`)
   `.db.gz.age` files. `BACKUP_REMOTE`, when set, is an executable hook receiving only
   the ciphertext filename as its single argument. Keep remote-copy configuration
   under `/var/lib/officer-dashboard` because the service has `ProtectHome=true`.
   **Plaintext backups from an older script stay on the disk:** this one neither sends nor deletes them. Move
   them off the host by hand.

Receipts: Google Drive, or `RECEIPTS_DIR=/var/lib/officer-dashboard/receipts`, which you must back
up yourself (it is not in the database).

### Restore a backup under systemd

1. **On the host, find the backup** with `sudo ls -lt /var/lib/officer-dashboard/backups`, or take it from where
   `BACKUP_REMOTE` sends it. [Copy](backups.md#copy-a-file-to-or-from-the-host) it to the recovery workstation.
2. **On the workstation,** at the root of a checkout, decrypt it and check it. Never copy the age private
   identity onto the service host:

   ```sh
   try=restore-1
   mkdir "${try:?}" && scripts/restore-from-d1 --input <file> --identity <identity file> --output "${try:?}/restored.db"
   ```

3. **[Copy](backups.md#copy-a-file-to-or-from-the-host) `restored.db` to the host** as `/root/restored.db`.
4. **Put it in place.** The block checks the copy before it stops anything, keeps the old database files, and
   leaves the dashboard and the nightly timer stopped. **Write down whether the timer was `active`,** from the
   first run. If it stops part way, run it again:

   ```sh
   (
   set -eu
   new=/root/restored.db
   data=/var/lib/officer-dashboard
   sudo test -s "$new"
   test "$(sudo sqlite3 "$new" 'PRAGMA integrity_check;')" = ok
   sudo sqlite3 "$new" 'SELECT 1 FROM schema_migrations LIMIT 1;' >/dev/null
   timer=$(systemctl is-active dashboard-backup.timer || true)
   echo "dashboard-backup.timer was: $timer"
   if test "$timer" = active; then sudo systemctl stop dashboard-backup.timer; fi
   sudo systemctl stop dashboard dashboard-backup.service
   old=$data/replaced-$(date -u +%Y%m%dT%H%M%SZ)
   sudo install -d -m 0700 "$old"
   for f in dashboard.db dashboard.db-wal dashboard.db-shm dashboard.db-journal; do
     if sudo test -e "$data/$f"; then sudo mv "$data/$f" "$old/"; fi
   done
   sudo install -m 0600 -o dashboard -g dashboard "$new" "$data/dashboard.db"
   sudo cmp "$new" "$data/dashboard.db"
   sudo rm "$new"
   echo "The database is in place. The old files are in $old"
   )
   ```

5. **Start** (in a [rollback](#rollback-under-systemd), put the old program back first). Start the timer only if
   it was `active`:

   ```sh
   sudo systemctl start dashboard
   sudo journalctl -u dashboard -n 50 --no-pager
   sudo systemctl start dashboard-backup.timer
   ```

6. **Check** the newest records, then [clean up](backups.md#clean-up-after-a-restore).

### Upgrade under systemd

Use this order: build while the old one serves, test on a copy, stop,
back up, install, start.

In `server/`:

1. **Build:**
   ```sh
   git fetch origin --tags
   git checkout <reviewed-release-tag-or-commit>
   (cd ../web && npm ci && npm run build)
   make build-release
   ./bin/dashboard version
   ```
2. **Test on an off-box restored copy:** trigger a fresh encrypted backup and transfer
   the `.db.gz.age` file to the recovery workstation. Decrypt there with the private
   identity, check integrity, and run candidate migrations on a disposable copy.
   Keep the encrypted rollback point and its off-box identity available.
3. **Stop, back up, keep the old files, install, start:**
   ```sh
   (
   set -eu
   newest() { sudo sh -c 'ls -1t /var/lib/officer-dashboard/backups/dashboard-*.db.gz.age 2>/dev/null | head -1'; }
   sudo systemctl stop dashboard dashboard-backup.service
   before=$(newest)
   sudo systemctl start dashboard-backup.service
   f=$(newest)
   if test -z "$f" || test "$f" = "$before"; then echo "No new backup was made: nothing was installed" >&2; exit 1; fi
   dir="<install-dir>"
   sudo mkdir -p "$dir/pre-upgrade"
   sudo cp -p "$dir/dashboard" "$dir/backup" /etc/systemd/system/dashboard.service \
     /etc/systemd/system/dashboard-backup.service /etc/systemd/system/dashboard-backup.timer "$dir/pre-upgrade/"
   echo "Rollback point: $f"
   sudo install -m 0755 bin/dashboard "$dir/dashboard"
   sudo install -m 0755 scripts/backup "$dir/backup"
   for unit in dashboard.service dashboard-backup.service; do
     sed 's|@INSTALL_DIR@|<install-dir>|g' "deploy/$unit" | sudo tee "/etc/systemd/system/$unit" > /dev/null
   done
   sudo install -m 0644 deploy/dashboard-backup.timer /etc/systemd/system/
   sudo systemctl daemon-reload
   sudo systemctl start dashboard
   )
   sudo journalctl -u dashboard -n 50 --no-pager
   ```
   You should see `Rollback point: …`, then `msg=listening` and no `fatal`. Write the rollback point down and
   [copy that file off the Pi](backups.md#copy-a-file-to-or-from-the-host). If the block stops before it prints that line, nothing was installed:
   `sudo systemctl start dashboard` brings the old version back. If it stops after it, do not run the block
   again; use the rollback below. If you had edited the installed unit files, `diff` them against `deploy/`
   before you run the block.

### Rollback under systemd

Every change since the rollback point is lost.

1. Do steps 1 to 4 of [Restore a backup under systemd](#restore-a-backup-under-systemd) with the rollback point.
2. Put the old program and units back:

   ```sh
   (
   set -eu
   dir="<install-dir>"
   p="$dir/pre-upgrade"
   sudo install -m 0755 "$p/dashboard" "$p/backup" "$dir/"
   sudo install -m 0644 "$p/dashboard.service" "$p/dashboard-backup.service" "$p/dashboard-backup.timer" /etc/systemd/system/
   sudo systemctl daemon-reload
   )
   ```

3. Do steps 5 and 6 there.

## Build the image yourself

Production requires a registry digest even when you build the image yourself. Configure
`.env`, `dashboard.env`, `backup.env` and the separate secret directories using
[Fresh install](fresh-install.md) first. From the repository root, choose a registry
and tag you can push, then publish and resolve that exact build:

```sh
IMAGE=registry.example.org/your-org/officer-dashboard:reviewed-build
docker buildx build --platform linux/amd64,linux/arm64 -f server/Dockerfile \
  --build-arg VERSION="$(git describe --always --dirty)" -t "$IMAGE" --push .
DIGEST=$(docker buildx imagetools inspect "$IMAGE" --format '{{json .Manifest}}' | \
  python3 -c 'import json,sys; print(json.load(sys.stdin)["digest"])')
printf 'DASHBOARD_IMAGE=%s@%s\n' "$IMAGE" "$DIGEST" > server/deploy/prod-image.env
cd server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml pull
```

Use the explicit database initialization in [Fresh install](fresh-install.md) before
`up` on a new host. On an existing host, take the verified backup and follow
[Updates and recovery](upgrade-existing.md) before changing its pin. The updater
follows the repository in `prod-image.env` and expects a `:prod` tag there. Keep the
timer disabled unless your pipeline moves `:prod` only after approval.
Both platforms build without emulation.

After initialization or the upgrade procedure, start the stack:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d
```

For a local build without publishing, use the development stack from the repository root:

```sh
docker compose -f compose.dev.yaml up -d --build
```

This stack is for development with sample data and developer sign-in. The optional
`compose.build.yml` override is build-only and cannot turn a local tag into a production pin.

## What's in the image

- **Platforms:** 64-bit x86 (`linux/amd64`) and 64-bit ARM (`linux/arm64`, a Pi 5).
- **Contents:** the static `dashboard` server with the web front end built in, and the
  `dashboard-backup` helper, on BusyBox musl. It runs as user `dashboard` (uid 10001)
  and keeps its data in `/data`. The runtime contains no Python interpreter.
- **Listens** on port 8090 inside the container (`ADDR=:8090`, `DB_PATH=/data/dashboard.db`).
  Because it listens beyond its own machine, it refuses to start without `APP_URL`.
- **Starts** through `server/deploy/entrypoint.sh`. With `BACKUP_REQUIRED=1`, a missing
  database stops startup; initialize a new installation or restore off-box first.
  The separate backup service stages encrypted recovery snapshots, never plaintext restores.
- **Health check:** `dashboard healthcheck`, every 30 seconds.
- **Behind another proxy** (Caddy, or `cloudflared` you run yourself): set `APP_URL` to the public
  `https` address and `TRUSTED_PROXIES` to the proxy's address or network, so rate limits see each
  visitor instead of the proxy. `compose.cloudflare.yml` does this for you.
  The proxy's `X-Forwarded-Proto` must name the visitor's scheme: agent and service-token requests that
  a trusted proxy marks `http` get a 400, unless Cloudflare's `Cf-Visitor` says `https`.
  Allow at least 11 MiB per request for a 10 MiB welcome picture plus multipart headers and fields.
- **Security build details:** both Go binaries are statically linked with SQLite extension
  loading disabled. Base images are digest-pinned. See the comments in
  `server/Dockerfile`.
