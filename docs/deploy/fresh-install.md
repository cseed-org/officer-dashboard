# Fresh install

Installs the production dashboard on a 64-bit Linux server with Docker, Cloudflare Tunnel and Access,
and encrypted backups. For other tasks:

- a local trial: [Development](../development.md);
- a newer version: [Update the dashboard](updating.md);
- a server with existing data, or a move: [Updates and recovery](upgrade-existing.md). Do not initialize
  a replacement database.

**The normal way is one tool, `scripts/setup`:** six things by hand, then steps A to H. If those work, you
never need [the manual steps](#the-manual-steps-reference-and-fallback), which describe the same result by
hand: the reference for what the tool does, and the fallback when it stops.

- **[Install with `scripts/setup`](#install-with-scriptssetup):**
  [Before you start](#before-you-start-what-the-tool-cannot-do) ·
  [A. Check the host](#a-check-the-host) ·
  [B. Host files and Discord values](#b-host-files-and-the-discord-values-host-discord) ·
  [C. Preview Cloudflare](#c-preview-cloudflare-preview) ·
  [D. Create what is missing](#d-create-what-is-missing-in-cloudflare-apply) ·
  [E. Backup key and recovery kit](#e-backup-key-and-recovery-kit-kit) ·
  [F. Start the stack](#f-start-the-stack) ·
  [G. First owner and notifications](#g-the-first-owner-and-notifications-discord-connect) ·
  [H. Check the whole install](#h-check-the-whole-install-verify)
- **[The manual steps](#the-manual-steps-reference-and-fallback):**
  [1. Before you start](#1-before-you-start) ·
  [2. Cloudflare](#2-set-up-cloudflare) ·
  [3. Discord app](#3-create-the-discord-app) ·
  [4. Backups](#4-prepare-encrypted-backups) ·
  [Registry sign-in](#sign-in-to-the-private-image-registry) ·
  [5. Deployment files](#5-prepare-the-deployment-files) ·
  [6. Start](#6-initialize-and-start) ·
  [7. Sign in](#7-sign-in-and-connect-services) ·
  [8. Verify](#8-verify-the-installation) ·
  [Approval gate](#github-approval-gate-repository-settings-requires-approval)

## Install with `scripts/setup`

The tool never deletes anything and never starts or restarts a service. It fills in what is missing and
reports what differs ([reference](setup.md)). Do "Before you start", then steps A to H in order. Allow
about two hours, most of it waiting. The whole route has been done once on a real install, on a
Raspberry Pi.

**What you need**

- A 64-bit Linux host (`x86_64` or `aarch64`) you can become root on, such as a VPS or a Raspberry Pi.
- A domain you own, and a Cloudflare account that can manage it.
- A GitHub account that may pull the dashboard's image.
- A maintainer of the dashboard's GitHub repository, to approve an image (item 3). Ask them now.
- A Discord account, which becomes the first owner.
- A private place off the host, such as a password manager, for the backup key.

**Type your own value wherever a command shows angle brackets,** without the brackets:

| Placeholder | What it is | Example |
| --- | --- | --- |
| `<your-hostname>` | The address officers will open, a subdomain of your domain | `officers.example.org` |
| `<your domain>` | The domain, as Cloudflare lists it | `example.org` |
| `<install-dir>` | Absolute path for the code and the install's files. Quote it if it contains spaces | `/opt/officer-dashboard` |
| `<values-dir>` | A folder for secret values during setup. You delete it at the end | `/root/officer-dashboard-values` |
| `<your GitHub user>` | The GitHub account that pulls the image | `octocat` |
| `<your email>` | The email you will sign in to the dashboard with | `you@example.org` |

The backups get the hostname `backups.<your domain>`, unless you pass `--backup-hostname` in step B. Check
that nothing else uses it.

**Secrets:** put a secret into a file with an editor, never into a command, a chat, an issue or an email.
If one gets out, replace it.

### Before you start: what the tool cannot do

**1. Check the host.** It needs Git, Docker (rootful, with Compose v2 and buildx) and Python 3.11 or newer.

```sh
git --version
python3 --version
docker --version
docker compose version
docker buildx version
```

*If a command is not found,* install that tool; for Docker, use Docker's own packages. *If Python is
older,* upgrade the operating system.

**2. Get the code and make the values folder.** Every command from here on runs as root, from the deploy
directory. In a new terminal, run `sudo -i` and the `cd` line again.

```sh
sudo -i
git clone https://github.com/cseed-org/officer-dashboard.git <install-dir>
install -d -m 0700 <values-dir>
cd <install-dir>/server/deploy
```

No git on the host? Use a [release package](#install-from-a-release-package-instead-of-git-clone) in place
of the `git clone` line.

**3. Approve an image.** A host only runs an image that a repository maintainer approved in GitHub:

1. Once per repository: the `production` environment must exist with its protections
   ([approval gate](#github-approval-gate-repository-settings-requires-approval)).
2. **Actions** → **CI**, filter to branch `main` and event `push`, open the newest green run and copy its
   full 40-character commit SHA. A commit merged by Dependabot may have no such run; use the newest that does.
3. **Actions** → **Approve production image** → **Run workflow**, on `main`, and paste the SHA.
4. Open the run, choose **Review deployments**, tick `production`, then **Approve and deploy**.

*You should see* the run finish green in about a minute. *If it fails on "CI",* that commit has no finished
green push run: wait, or pick an older one. *If there is no **Review deployments** button,* you are not a
reviewer of `production`.

**4. Log in to the image registry as root,** because setup and the updater run as root. In GitHub:
**Settings** → **Developer settings** → **Personal access tokens** → **Tokens (classic)**, a token with
only `read:packages`. Paste it at the Password prompt, which shows nothing:

```sh
docker login ghcr.io --username <your GitHub user>
docker buildx imagetools inspect ghcr.io/cseed-org/officer-dashboard:prod
```

*You should see* a `Digest: sha256:…` line. *"unauthorized" or "denied":* the token lacks `read:packages`,
or the account cannot read the package. *"not found":* no image is approved yet (item 3). Docker stores the
token unencrypted unless you set up a [credential store](#sign-in-to-the-private-image-registry).

**5. Put your domain on Cloudflare and open Zero Trust:**
[Cloudflare setup, step 0](cloudflare.md#0-put-your-domain-on-cloudflare-and-open-zero-trust). It can take
a day until the domain is **Active**. Carry on with item 6 and steps A and B meanwhile; step C needs it.

**6. Create the Discord application.** In the
[Discord Developer Portal](https://discord.com/developers/applications), choose **New Application**. Under
**OAuth2**, add the redirect `https://<your-hostname>/auth/callback` (no trailing slash) and save. With an
optional bot token, the dashboard can send officers their invitation as a Discord message; without it you
send the link yourself. You can add the bot later.

#### The value files

Setup reads secret values from these files:

| File in `<values-dir>` | What you paste into it | Read by |
| --- | --- | --- |
| `discord-client-id` | Client ID: Developer Portal → your application → **OAuth2** | Step B |
| `discord-client-secret` | Client Secret: same page, **Reset Secret** (shown once) | Step B |
| `discord-bot-token` (optional) | Bot token: same application → **Bot** → **Reset Token** | Step B |
| `cloudflare-token` | Setup's Cloudflare API token, which you create in step C | Steps C, D and H |
| `cloudflare-access-sync-token` | The dashboard's own Cloudflare token, also from step C | Step D |

Create each file with an editor, one value on one line, then close it to other users:

```sh
nano <values-dir>/discord-client-id      # paste the value, Ctrl-O, Enter, Ctrl-X
chmod 600 <values-dir>/discord-client-id
```

*Check:* `ls -l <values-dir>` shows each file with `-rw-------`. Setup refuses symbolic links.

### A. Check the host

Changes nothing.

```sh
<install-dir>/scripts/setup check --image ghcr.io/cseed-org/officer-dashboard
```

*You should see* `The host is ready for scripts/setup.` as the last line. On a new host, `Note:` lines
before it name files that step B creates.

| If it fails with | What to do |
| --- | --- |
| `Cannot resolve …:prod` | No image is approved, or root is not logged in: items 3 and 4 |
| Rootless Docker, `userns-remap`, or SELinux enforcing | Setup cannot work with these; it says what to change. Alternatives: [Other setups](other-setups.md) |
| Must run as root | Run `sudo -i` first |

If you build your own image ([Other setups](other-setups.md)), use its name.

### B. Host files and the Discord values (`host`, `discord`)

Writes the settings files and secret folders, pins the approved image and stores the Discord values.
`--dry-run` prints the plan; `--yes` does it.

```sh
<install-dir>/scripts/setup host --dry-run --image ghcr.io/cseed-org/officer-dashboard \
  --app-url https://<your-hostname>
<install-dir>/scripts/setup host --yes --image ghcr.io/cseed-org/officer-dashboard \
  --app-url https://<your-hostname>
```

*You should see* `create` lines, then several `missing` lines. **The `missing` lines are expected;** later
steps fill them:

| `missing` line | Filled by |
| --- | --- |
| `DISCORD_CLIENT_ID`, `secrets/app/discord-client-secret` | The `discord` command below |
| `secrets/tunnel-token`, `secrets/backup/access-client-id`, `secrets/backup/access-client-secret` | Step D |
| `BACKUP_AGE_RECIPIENT` | Step E |
| `BOOTSTRAP_OWNER_DISCORD_ID` | Step G |

*If it stops* because Docker already uses the default project name or tunnel subnet, pass the options it
names ([Host files](setup.md#host-files)).

Then store the Discord values. The dashboard does not start without them.

```sh
<install-dir>/scripts/setup discord --dry-run \
  --client-id-file <values-dir>/discord-client-id \
  --client-secret-file <values-dir>/discord-client-secret \
  --bot-token-file <values-dir>/discord-bot-token
<install-dir>/scripts/setup discord --yes \
  --client-id-file <values-dir>/discord-client-id \
  --client-secret-file <values-dir>/discord-client-secret \
  --bot-token-file <values-dir>/discord-bot-token
```

Without a bot token, replace the `--bot-token-file` lines with `--no-bot-token`.

*You should see* Discord accept the values and, with a bot token, whether the redirect is registered and a
link that adds the bot to your server. *If Discord refuses a value,* nothing is written: paste it into its
file again (a stray space or second line is the usual cause) and re-run. *If an earlier run stored a
value,* the message gives the command that replaces it. *If the redirect is not registered,* add it (item
6) and re-run.

### C. Preview Cloudflare (`preview`)

Lists what the dashboard needs in Cloudflare and changes nothing. Your domain must be **Active** (item 5).

**Create setup's token.** **Manage account** → **Account API tokens** → **Create Token** → custom token,
expiring in about a week. You delete it in step H. A permission policy lists only one type of permission,
so the token needs **two policies**:

1. Type **Account**, limited to the dashboard's account:

   | Account permission | Level | Older name that also works |
   | --- | --- | --- |
   | Cloudflare One Connector: cloudflared | Edit | Cloudflare Tunnel |
   | Access: Apps | Edit | Access: Apps and Policies |
   | Access: Policies | Edit | Access: Apps and Policies |
   | Access: Groups | Edit | Access: Organizations, Identity Providers, and Groups |
   | Access: Identity Providers | Edit | Access: Organizations, Identity Providers, and Groups |
   | Access: Organizations | Read | Access: Organizations, Identity Providers, and Groups (then **Edit**) |
   | Access: Service Tokens | Edit | none |
   | D1 | Edit | none |
   | Workers Scripts | Edit | none |

2. Type **Zone**, limited to `<your domain>`:

   | Zone permission | Level | Name in the form |
   | --- | --- | --- |
   | Zone | Read | Zone |
   | DNS | Edit | DNS (if you see only "Account DNS Settings", you are in the Account policy) |
   | Zone WAF | Edit | Zone WAF Rules |
   | Cache Rules | Edit | Cache Settings |
   | Config Rules | Edit | Config Settings |
   | Bot Management | Read | Bot Management |

Prefer a name that is not marked **Legacy**. A missing permission is safe: setup names it, and continues
once the token has it. Two opt-in flags of step D need **Edit** instead of Read:

- `--allow-org-session-write`: Access: Organizations. The token can then change the session length of every
  Access application in the account.
- `--allow-bot-fight-mode-off`: Bot Management. The token can then turn Bot Fight Mode off for the whole
  zone.

**Create the dashboard's own token.** The dashboard uses it every day to let new officers through
Cloudflare. Follow [Cloudflare setup, Create its token](cloudflare.md#create-its-token): one permission,
**Account** → **Access: Groups** → **Edit**. It must be a different token from setup's.

**Save both and run the preview:**

```sh
nano <values-dir>/cloudflare-token
chmod 600 <values-dir>/cloudflare-token
nano <values-dir>/cloudflare-access-sync-token
chmod 600 <values-dir>/cloudflare-access-sync-token
<install-dir>/scripts/setup preview --token-file <values-dir>/cloudflare-token
```

*You should see* one line per piece and a summary. Read every line before step D:

| Word | Meaning | What you do |
| --- | --- | --- |
| `ok` | Exists and matches | Nothing |
| `create` | Missing; step D makes it | Nothing |
| `drift` | Exists but differs | Read it and decide |
| `manual` | Setup will not change it for you | Do it by hand, or pass the flag it names |
| `unknowable` | Cloudflare will not show it, usually a secret | Read it |

**Needs your attention** says what was found, what was expected and what to do. Expect these:

- **`manual` Global session duration.** Zero Trust → **Access controls** → **Access settings** → **Set your
  global session duration** → **Edit** → 1 month → **Save**. Run the preview again; the line becomes `ok`.
- **`drift` Bot Fight Mode.** Agents and bots cannot pass its challenges, and no rule can exempt them.
  People in browsers are not affected. Choose:
  - *Turn it off:* your domain → **Security** → **Settings** → filter **Bot traffic** → **Bot Fight Mode**
    → **Off**. This affects every hostname on the domain, so a public form on another site there needs its
    own protection, such as Turnstile.
  - *Leave it on:* the install works, but agents may be challenged and step H may report it.
- **`unknowable` Access sync token.** A preview cannot see the host's files; step D reports it.
- **`unknowable` Service token secret,** only when a service token `dashboard-backups-host` exists from an
  earlier setup. Before step D, put its client ID (it ends in `.access`) and secret into the files below.
  If you did not save them, rotate the token first: Zero Trust → **Access controls** → **Service
  credentials** → **Service Tokens** → `dashboard-backups-host` → **Rotate**.

  ```sh
  nano secrets/backup/access-client-id
  nano secrets/backup/access-client-secret
  chown 10001:10001 secrets/backup/access-client-id secrets/backup/access-client-secret
  chmod 400 secrets/backup/access-client-id secrets/backup/access-client-secret
  ```

*If the preview names an area it could not read,* add that permission to the token and run it again.

### D. Create what is missing in Cloudflare (`apply`)

Creates what the preview marked `create`, after you confirm. On an install people already use without
Access, read [Putting Access in front of a live install](upgrade-existing.md#putting-access-in-front-of-a-live-install)
first.

```sh
<install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token \
  --access-sync-token-file <values-dir>/cloudflare-access-sync-token \
  --officers-email <your email> \
  --launchpad-email <your email>
```

**Give your own email with `--officers-email`.** The dashboard never touches the Officers group: whoever is
in it can always get a sign-in code. Keep yourself and the other owners in it. Other officers get in when
you invite them in the dashboard. **Both groups need at least one email;** if you have nobody for
Launchpad yet, give your own.

*You should see,* in order:

1. The preview again, then a numbered plan. On a new install two warnings are expected: that the hostname
   "is already published … but no Access application protects it", and that "people sign in to
   `<your-hostname>` today … everyone else is locked out".
2. `Type the dashboard hostname (<your-hostname>) to go ahead`. Check that the plan has no step you did not
   expect, then type it.
3. Each step with `read back: ok`, then `Cloudflare is set up for <your-hostname>`.
4. `update` (on a later run, `exists`) beside each setting under **Access verification in dashboard.env**
   and **Sign-in email sync** ([what they do](setup.md#sign-in-sync-and-access-verification)).

Secrets go straight into files under `secrets/`; none is printed.

**Then check by hand** in the Cloudflare dashboard, under your domain:

1. **Caching** → **Cache Rules** → "Agents and services: bypass cache" says **Bypass cache**.
2. Only if the plan listed "the zone has … rate limiting rules": **Security** → **Security rules** →
   "Agents and services: skip bot checks" → **Edit** → tick **All rate limiting rules** → **Save**.
3. Bot Fight Mode is as you decided in step C.

| If it stops with | What to do |
| --- | --- |
| "token lacks …" or a refused request | Add the permission (step C) and run the same command again; it makes nothing twice |
| "must be created, and Cloudflare needs at least one member" | Add `--officers-email` or `--launchpad-email` |
| "`--access-sync-token-file` holds the setup token itself", or "the same token as CLOUDFLARE_API_TOKEN" | Create the dashboard's own token (step C) and run `apply` again |
| `missing  secrets/app/cloudflare-access-sync-token` | Run `apply` again with `--access-sync-token-file`. Until then only people in the Officers group get a sign-in code |
| `conflict` or `not written` | The line says which setting or policy, and what to do ([cases](cloudflare.md#done-by-setup)) |
| Exit 3, "Do not start the stack yet" | Something that decides who can reach the hostname is unresolved. Resolve the line it names, run `apply` again |
| Exit 3, "check by hand" about a local cloudflared `config.yml` | Check that its ingress sends the hostname to `http://dashboard:8090` |

Go on when it exits 0, or once you made the last check in the table. All options: [Apply](setup.md#apply).

### E. Backup key and recovery kit (`kit`)

Makes the key every backup is encrypted to, and shows everything else a restore needs. **It shows secrets
on purpose:** open your private storage and make sure nobody can see your screen. Pick one way.

**The simple way: the key is made on the host, in setup's memory, and shown once on this terminal.** Setup
writes it to no file, but a copy can stay in swap or in a terminal's history.

```sh
<install-dir>/scripts/setup kit
```

1. Confirm that the screen is private.
2. Save the whole `AGE-SECRET-KEY-1…` line in your private storage, and make a second offline copy.
3. Press Enter, then paste the key back from where you saved it. A copy that is indented, cut or wrapped is
   refused; fix the saved copy and paste again (three tries).

**The stricter way, which setup recommends: the private key never touches the host.** On a separate computer with `age`, run
`age-keygen -pq=false -o dashboard.agekey` (age 1.2 and older have no `-pq` flag: leave it out). Keep that
file offline, with a second copy. Then on the host:

```sh
<install-dir>/scripts/setup kit --age-recipient <the age1… recipient it printed>
```

It prints a short encrypted block. On the other computer, run `age -d -i dashboard.agekey`, paste the block,
end the input (Ctrl-D; on Windows Ctrl-Z, then Enter), and type the code it prints back on the host. age 1.4
and later warn that the file "could be decrypted by a future quantum computer"; that is expected.

*You should see, either way,* "Setup restarted nothing", then a list headed **"The rest of the recovery
kit"**. That is a successful end.

> **Everything in that list is secret.** Copy it into your private storage beside the key, and nowhere
> else, not even to ask whether it worked.

**The key alone is not enough for a restore:** keep it with the rest of
[the kit](backups.md#what-to-keep-and-where). **If the key is lost, every backup is lost with it.**

*If it writes nothing* (three failed pastes, no answer, or Ctrl-C), the key is discarded: destroy the copy
you saved and run the command again. More: [Recovery kit](setup.md#recovery-kit).

### F. Start the stack

**The `migrate` line creates an empty database: it is for a brand-new install only.**

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml pull
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  run --rm --no-deps --entrypoint /bin/sh dashboard -c 'umask 077; exec /app/dashboard migrate'
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps
```

*You should see* `/data/dashboard.db: … migrations applied`, then `backup`, `cloudflared` and `dashboard`
as `Up`, with `dashboard` `(healthy)` after up to a minute. On a Raspberry Pi, "Your kernel does not support
memory limit capabilities" is expected: the containers run, without memory limits.

**Run a first backup by hand,** because the backup service logs nothing when one succeeds:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  run --rm --no-deps backup backup
```

*You should see* the backup's ID and no error.

**Check from another device,** such as a phone off your Wi-Fi: `https://<your-hostname>` must show
Cloudflare's sign-in page asking for an email, not the dashboard.

| What you see | What to do |
| --- | --- |
| `dashboard` is not `healthy` | Read the last error: `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 50 dashboard`. A missing Discord secret means step B's `discord` command was skipped |
| A Cloudflare tunnel error | The tunnel token is missing or wrong: run step D again. Log: `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 50 cloudflared` |
| The backup prints 401 or 403 | Run `<install-dir>/scripts/setup verify`: it tells the two causes apart. If **Access** refused the token, rotate it as in step C and paste the new values. If the **Worker** refused the bearer, first check that `BACKUP_SINK_URL` is this install's own, then give the Worker the value of `secrets/backup/bearer` ([step 4](#4-prepare-encrypted-backups), item 5). Change only the one that is wrong |
| **The dashboard opens with no sign-in page** | Access is not in front. Stop the stack at once with `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml down`, then run step D again |

More: [Troubleshooting](troubleshooting.md).

### G. The first owner and notifications (`discord connect`)

Makes your Discord account the first owner and picks the Discord channel for notifications.

```sh
<install-dir>/scripts/setup discord connect
```

1. Open the link it prints, with your email at hand: it works for 10 minutes.
2. Sign in to Discord as yourself, pick the server and channel, and approve.
3. Cloudflare asks for your email and sends a code. Use the email you gave with `--officers-email`.
4. The dashboard shows a **setup code**. Paste it into the terminal, and never send it to anyone.
5. The terminal shows which Discord account approved. Check that it is yours and type `yes`.
6. Run the restart command it prints:

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate dashboard backup
   ```

*If the link expired,* run the command again. *If the terminal shows someone else's account,* type anything
but `yes` and start again signed in to the right one.

Then open `https://<your-hostname>`, pass the email code and sign in with Discord. **Organization setup**
opens, with five steps:

1. **Organization:** its name, time zone and location.
2. **Teams:** add at least one.
3. **Connections:** Google, Discord and the others. You can do these later.
4. **Review:** the install checklist. Nothing here blocks you. Choose **Finish setup**; nobody can be invited
   or added before that.
5. **Invite officers,** now or later.

**Start the sign-in sync:** **Settings** → **Sign-in list** shows who it would add; press **Start
syncing** ([details](cloudflare.md#start-syncing)). Until then an invited person gets no sign-in code. The
dashboard records the email you passed Cloudflare with as your own sign-in email.

You can change everything later in **Settings**. **Settings** → **Install steps** shows the checklist again.

### H. Check the whole install (`verify`)

Changes nothing and asks for no Cloudflare token.

```sh
<install-dir>/scripts/setup verify
```

*You should see* every line `ok`, except one `pending`: **Access verification mode**. The run ends with `No
problem found; the pending items above are steps still to take.` Anything under **Needs your attention** is
a real finding, except a challenge on the agent paths if you left Bot Fight Mode on. "Could not check" can
appear when you run it twice within a minute.

**Then finish:**

1. **Install the updater.** Automatic updates stay off until you
   [turn them on](updating.md#4-turn-automatic-updates-on-or-off).

   ```sh
   <install-dir>/scripts/setup install-units --no-enable-updates
   systemctl start officer-dashboard-update.service
   journalctl -u officer-dashboard-update.service -n 20 --no-pager
   ```

   *You should see* "Finished officer-dashboard-update.service".
2. **Give the backup Worker the webhook** from step G, so that it can
   [alert](backups.md#alerts-from-the-backup-worker). Skip this if you chose no notification channel.

   ```sh
   <install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token
   ```

   *You should see* the step "set the backup Worker's Discord webhook secret from
   secrets/backup/discord-webhook-url" in the plan.
3. **If step D printed `missing` for the dashboard's own token,** create it and run `apply` with it now
   ([Cloudflare setup, step 11](cloudflare.md#done-by-setup)).
4. **Delete the value files and setup's token** (**Manage account** → **Account API tokens**). Keep
   `officer-dashboard access sync` in Cloudflare: the dashboard uses it.

   ```sh
   rm -r <values-dir>
   ```
5. **Do the [restore drill](backups.md#monthly-restore-drill) once.** A backup you have never restored is a
   hope, not a backup.
6. **After a day of normal use, switch Access verification to enforce:**
   [Re-enable Access verification](updating.md#re-enable-access-verification), from step 3.
7. **Connect Google,** if you use it: [Google setup](google.md).

Run `verify` again whenever something changes, and about once a month: it warns 30 days before a service
token expires.

That is the end of the normal install.

## The manual steps (reference and fallback)

> **The normal install ends above, at step H.** To install the dashboard, go to
> [Install with `scripts/setup`](#install-with-scriptssetup).

What `scripts/setup` carries out, by hand: to understand it, to finish a part it stopped on, or instead of
it.

## 1. Before you start

You need what [the normal install needs](#install-with-scriptssetup), items 1 to 6 of
[Before you start](#before-you-start-what-the-tool-cannot-do), and a separate recovery workstation with
Python 3 and the `age` CLI. Allow outbound TCP and UDP port 7844 for the tunnel, and review your providers'
plan limits and billing first.

Use the same OS user for the registry login, Compose and the updater: root, which the updater runs as. All
Compose commands below run from `<install-dir>/server/deploy`.

#### Install from a release package instead of git clone

*Following the normal install? Run these commands in place of the `git clone` line, then go back to
[Before you start](#before-you-start-what-the-tool-cannot-do).*

Each [release](https://github.com/cseed-org/officer-dashboard/releases/latest) has
`officer-dashboard-<version>.tar.gz` under **Downloads**. The check needs the GitHub CLI, signed in with
`gh auth login` as the same user. Or verify the file on another computer, copy it over, and run only the
`install`, `tar` and `cd` lines.

```sh
curl -fLO https://github.com/cseed-org/officer-dashboard/releases/download/v<version>/officer-dashboard-<version>.tar.gz
curl -fLO https://github.com/cseed-org/officer-dashboard/releases/download/v<version>/SHA256SUMS
sha256sum -c SHA256SUMS --ignore-missing
install -d <install-dir>
gh attestation verify officer-dashboard-<version>.tar.gz --repo cseed-org/officer-dashboard \
  --signer-workflow cseed-org/officer-dashboard/.github/workflows/release-package.yml &&
  tar -xzf officer-dashboard-<version>.tar.gz --strip-components=1 -C <install-dir>
cd <install-dir>/server/deploy
```

Nothing is unpacked if the [origin check](../releases.md#verify-a-download) fails.

Updates of the app work the same. `git pull` does not: to refresh the scripts and Compose files, back up,
then repeat the block for the newer package with the same directory. Your env and secret files stay. A file
that a newer release removed is left behind.

## 2. Set up Cloudflare

**With `scripts/setup`:** steps C and D do this, except the parts they print as manual.

Follow [Cloudflare setup](cloudflare.md), steps 0 to 8. Save the tunnel token for step 5. The dashboard
hostname must match `APP_URL`. The backup service uses a separate hostname, such as `backups.example.org`
(step 4).

## 3. Create the Discord app

**With `scripts/setup`:** items 1 and 2 stay manual; steps B and G replace items 3 and 4.

In the [Discord Developer Portal](https://discord.com/developers/applications):

1. Create an application for the dashboard.
2. Under OAuth2, register `https://<your-hostname>/auth/callback` as a redirect, without a trailing slash.
3. Save the Client ID and Client Secret. The secret goes in a host secret file, not in the env file.
4. In your Discord account, enable **User Settings → Advanced → Developer Mode**. Copy your user ID from
   your profile's context menu. This 17–20 digit number becomes `BOOTSTRAP_OWNER_DISCORD_ID`.

A bot token for invitations is optional
([Discord integration](../integrations.md#discord-sign-in-and-officer-invitations)).

## 4. Prepare encrypted backups

**With `scripts/setup`:** step D does items 2 to 6 without Node on any machine, step E does item 1, and step
H does item 7's checks.

1. On the recovery workstation, run `age-keygen -pq=false -o dashboard.agekey`
   (plain `age-keygen` on age 1.3 or older; see [step E](#e-backup-key-and-recovery-kit-kit)).
   Save the private identity in offline recovery storage with a second offline copy.
   Copy only its printed `age1…` public recipient into `BACKUP_AGE_RECIPIENT`.
2. Create a D1 database named `dashboard-backups`. Check account capacity using
   the [backup capacity limits](backups.md#capacity).
   Put its ID in `server/deploy/backup-sink/wrangler.toml`. The Worker must bind
   only this backup database, not the membership database.
3. Create a Cloudflare Access service token named `dashboard-backups-host`.
   Save its Client ID and Client Secret for the backup secret files in step 5.
4. Create an Access application for `backups.<your-domain>` covering all paths.
   Add a **Service Auth** policy allowing only that service token. Do not add a
   public Allow or Bypass policy.
5. On an administration workstation with Node and Cloudflare deployment access,
   enter `server/deploy/backup-sink` and run:
   ```sh
   npm ci
   npx wrangler d1 migrations apply BACKUPS --remote
   npx wrangler secret put BACKUP_BEARER_SECRET
   ```
   At the secret prompt, enter a separate random bearer secret with at least
   32 bytes. Save the same value for the host backup service. For example,
   `openssl rand -hex 32` produces a suitable value; keep its output private.
   Optionally, `npx wrangler secret put DISCORD_WEBHOOK_URL` with the backup service's
   webhook URL turns on the Worker's own alerts
   ([what alerts](backups.md#alerts-from-the-backup-worker)).
6. Add the custom domain before `[[d1_databases]]` in `wrangler.toml`, replacing
   the example domain, then deploy:
   ```toml
   routes = [{ pattern = "backups.example.org", custom_domain = true }]
   ```
   ```sh
   npm run deploy
   ```
   Keep `workers_dev` and `preview_urls` disabled. To update a Worker that is already running, follow
   [Redeploy the backup Worker](backups.md#redeploy-the-backup-worker).
7. Check that the hostname rejects requests without Access credentials. With
   Access credentials but no bearer it must return 401. With both, `/usage`
   and `/snapshots` must return JSON.

The backup Access token and bearer are both required. Keep them separate from
the tokens for dashboard bots.

Weekly exports of an existing membership D1 database are optional. If enabled,
use the `BACKUP_MEMBERSHIP_*` settings from [Configuration](../configuration.md#backups-encrypted-d1-snapshots).
The export API requires an account-scoped D1 Edit token, which can modify other
D1 databases in that account; keep it only in the backup service. Schedule exports
during a quiet period because they briefly lock the membership database.

## Sign in to the private image registry

[Before you start](#before-you-start-what-the-tool-cannot-do), item 4, has the commands. Also:

- Authorize the token for organization SSO if GitHub asks for it, and note its expiry date: updates stop
  when it expires.
- To keep the token encrypted, set up a Docker
  [credential store](https://docs.docker.com/reference/cli/docker/login/#credential-stores) for root before
  you log in. It must also work in the unattended updater service.
- Use the same OS user for every pull. Never put the token in env files, command arguments or Git.

## 5. Prepare the deployment files

**With `scripts/setup`:** steps B, D and E write the same files ([Host files](setup.md#host-files)).

### By hand

On the host, from `<install-dir>/server/deploy`:

```sh
umask 077
cp .env.example .env
cp dashboard.env.example dashboard.env
cp backup.env.example backup.env
install -d -m 0700 -o 10001 -g 10001 secrets/app secrets/app-managed secrets/backup
chmod 0600 .env dashboard.env backup.env
```

| File | What to set |
| --- | --- |
| `.env` | Public `APP_URL` and host `TUNNEL_TOKEN_FILE` path |
| `dashboard.env` | Discord Client ID, bootstrap owner ID/name, and app secret-file paths |
| `backup.env` | Backup URL, public age recipient, and backup secret-file paths |
| `prod-image.env` | Approved immutable image reference, resolved below |

Use a protected editor to create the following files. App and backup files need
owner UID 10001 and mode 0400; the tunnel token file needs UID 65532 and mode 0400.
The root-owned `secrets` parent must permit directory traversal by UID 65532.

| Host secret file | Contents |
| --- | --- |
| `secrets/app/discord-client-secret` | Discord OAuth Client Secret |
| `secrets/app/token-sealing-key` | 32 random bytes in hex (`openssl rand -hex 32`); seals stored Google tokens; never replace it |
| `secrets/backup/bearer` | Same bearer secret as the backup Worker |
| `secrets/backup/access-client-id` | Backup Access service-token Client ID |
| `secrets/backup/access-client-secret` | Backup Access service-token Client Secret |
| `secrets/tunnel-token` | Cloudflare Tunnel token |

After creating the files, set their ownership and permissions:

```sh
chown 10001:10001 secrets/app/discord-client-secret secrets/app/token-sealing-key secrets/backup/bearer secrets/backup/access-client-id secrets/backup/access-client-secret
chmod 0400 secrets/app/discord-client-secret secrets/app/token-sealing-key secrets/backup/bearer secrets/backup/access-client-id secrets/backup/access-client-secret
chown 65532:65532 secrets/tunnel-token
chmod 0400 secrets/tunnel-token
chmod 0711 secrets
```

The templates use container paths such as
`DISCORD_CLIENT_SECRET_FILE=/run/secrets/app/discord-client-secret`.
Leave optional integrations commented out unless configured. Do not create
empty credential files. App, backup, and tunnel credentials have separate mounts;
see [secret-file requirements](../configuration.md#container-secret-files-and-isolation).

Resolve the approved image ([Before you start](#before-you-start-what-the-tool-cannot-do), item 3):

```sh
docker buildx imagetools inspect ghcr.io/cseed-org/officer-dashboard:prod
```

Copy the displayed multi-platform manifest digest into `prod-image.env`:

```dotenv
DASHBOARD_IMAGE=ghcr.io/cseed-org/officer-dashboard@sha256:<approved digest>
```

Replace the entire `<approved digest>` placeholder with the 64-character digest
after `sha256:`. Protect the file with `chmod 0600 prod-image.env`.

## 6. Initialize and start

Pass both environment files on every production Compose invocation:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml pull
```

**Brand-new installation only:** initialize the empty data volume explicitly.
If a previous installation existed, [put its restored database on the host](backups.md#put-a-restored-database-on-the-host)
instead.

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  run --rm --no-deps --entrypoint /bin/sh dashboard -c 'umask 077; exec /app/dashboard migrate'
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps
```

Expect the dashboard to become healthy and cloudflared to connect. Production
startup refuses a missing database. The backup service can stage encrypted
recovery data, but decryption must happen off-host.

## 7. Sign in and connect services

Open `APP_URL`, pass Cloudflare Access, and sign in with the Discord account whose ID is
`BOOTSTRAP_OWNER_DISCORD_ID`. It becomes the owner only while there is none
([ownership and recovery](../roles-and-permissions.md#dashboard-ownership-and-recovery)).

**Settings** → **Connections** shows each integration's status. Then follow [Google setup](google.md) for
invitations, file uploads and the second backup copy. Other integrations:
[Configuration](../configuration.md#optional-features).

## 8. Verify the installation

**With `scripts/setup`:** step H, `<install-dir>/scripts/setup verify`, runs the
host, Access, backup-store and Discord checks in one go and changes nothing. The
checks below remain; the restore drill and the capacity rehearsal are not part of
it.

- Check app health:
  `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml exec dashboard /app/dashboard healthcheck`.
- Check the owner can sign in and load the main pages.
- Trigger a backup:
  `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml run --rm --no-deps backup backup`.
- Complete the [restore drill](backups.md#monthly-restore-drill) on the
  recovery workstation; verify representative records in an isolated instance.
- Run [Cloudflare's outside check](cloudflare.md#10-check-it-from-outside)
  if agents or bots will connect.
- Complete the [live capacity rehearsal](backups.md#live-free-plan-rehearsal)
  before accepting the backup workload and enabling unattended updates.

See [Troubleshooting](troubleshooting.md) if a check fails.

## GitHub approval gate (repository settings; requires approval)

Repository administrators set this up once. In **Settings** → **Environments**, create `production` with
required maintainer reviewers and a branch policy allowing `main` only; approvals fail without it. With one
maintainer, self-review must stay possible. With another reviewer, prevent self-review and disable
administrator bypass where available.

Approving is item 3 of [Before you start](#before-you-start-what-the-tool-cannot-do). A release's version
tag alone approves nothing.

**The updater units.** Once installation, backups and recovery checks pass, run
`<install-dir>/scripts/setup install-units`, or install them by hand (the install path must not contain
`&`, `|`, `\`, `%` or `"`):

```sh
sed 's|@INSTALL_DIR@|<install-dir>|g' officer-dashboard-update.service | tee /etc/systemd/system/officer-dashboard-update.service > /dev/null
install -m 0644 officer-dashboard-update.timer /etc/systemd/system/
systemctl daemon-reload
systemctl start officer-dashboard-update.service
journalctl -u officer-dashboard-update.service -n 50 --no-pager
```

Check that the service completes, which shows that it can read the registry login unattended. Then turn
updates on:

```sh
systemctl enable --now officer-dashboard-update.timer
```
