# Fresh install

This guide installs the production dashboard on a 64-bit Linux server using
Docker, Cloudflare Tunnel and Access, and encrypted backups. For a local trial,
use [Development](../development.md). For a server with existing data, use
[Updates and recovery](upgrade-existing.md); do not initialize a replacement database.

To move a working install to another machine, follow
[Move to another machine](upgrade-existing.md#move-to-another-machine) instead
(`scripts/setup export` and `import`).

There are two ways to install. **The normal way is one tool, `scripts/setup`**,
described first: you do six things by hand that no tool can do for you, then
run eight commands. [The manual steps](#the-manual-steps-reference-and-fallback)
after it describe the same result by hand, about 45 steps. They stay the
reference for what the tool does, and the fallback when it stops.

**On this page**

- **The normal install: [Install with `scripts/setup`](#install-with-scriptssetup).**
  Follow it from top to bottom:
  [Before you start](#before-you-start-what-the-tool-cannot-do) ·
  [A. Check the host](#a-check-the-host) ·
  [B. Host files and Discord values](#b-host-files-and-the-discord-values-host-discord) ·
  [C. Preview Cloudflare](#c-preview-cloudflare-preview) ·
  [D. Create what is missing in Cloudflare](#d-create-what-is-missing-in-cloudflare-apply) ·
  [E. Backup key and recovery kit](#e-backup-key-and-recovery-kit-kit) ·
  [F. Start the stack](#f-start-the-stack) ·
  [G. First owner and notifications](#g-the-first-owner-and-notifications-discord-connect) ·
  [H. Check the whole install](#h-check-the-whole-install-verify)
- **Reference and fallback: [The manual steps](#the-manual-steps-reference-and-fallback).**
  Most readers do not need these. The normal install links to the few parts it
  uses, and each of those says where to go back to.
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

> **Tested so far only against simulations.** The Cloudflare and Discord parts of
> `scripts/setup` have run only against simulated Cloudflare and Discord, never a
> real account. Read [What setup has and has not been tested against](setup-testing.md)
> first, and try a test install before the real one
> ([Real-world tests](real-world-tests.md)).

## Install with `scripts/setup`

`scripts/setup` runs on the Linux host, as root. It never deletes anything and
never changes what already exists: it fills in only what is missing, and reports
anything that differs with what to do about it. Each step prints its plan before it
writes. The tool never starts or restarts a service; you do that in step F.

Do the six things in "Before you start" first, then steps A to H in order. Some
lines link into the manual steps further down for a detail; read that part, then
come back here.

### Before you start: what the tool cannot do

Do these six things in order. Each one ends with a check; go on only when it passes.
Nothing below needs a value you have not been told to collect yet.

**1. Check the host.** A 64-bit Linux host with Git, Docker (rootful, with Compose v2
and buildx) and Python 3.11+. Each of these must print a version:

```sh
git --version
python3 --version
docker --version
docker compose version
docker buildx version
```

**2. Choose three names and write them down.** Every command below uses them.

| Placeholder | What it is | Example |
| --- | --- | --- |
| `<your-hostname>` | The address officers will open. A subdomain of a domain you own | `officers.example.org` |
| `<install-dir>` | Where the code and the install's own files live. Any absolute path; quote it if it contains spaces | `/opt/officer-dashboard` |
| `<values-dir>` | A folder for the secret values you paste in during setup. You delete it at the end | `/root/officer-dashboard-values` |

The backups get their own hostname, `backups.<your domain>` unless you choose another
with `--backup-hostname` in step B. Check that nothing else uses it.

**3. Get the code and make the values folder.** Become root and stay root: every
command from here on runs as root, from the deploy directory.

```sh
sudo -i
git clone https://github.com/cseed-org/officer-dashboard.git <install-dir>
install -d -m 0700 <values-dir>
cd <install-dir>/server/deploy
```

No git on the host? Use a [release package](#install-from-a-release-package-instead-of-git-clone)
in place of the `git clone` line.

**4. An approved image this host can pull.** Every `scripts/setup` step runs from the
dashboard's image, so step A fails with "Cannot resolve …:prod" until both halves are done.

- *Approve an image* (a repository maintainer, once per release). Find the newest
  commit on `main` whose **CI** run for the push to `main` is green: in GitHub, open
  **Actions** → **CI**, filter to branch `main` and event `push`, open the newest
  green run and copy its full 40-character commit SHA. A commit merged by Dependabot
  may have no such run; use the newest commit that does. Then **Actions** →
  **Approve production image** → **Run workflow** on `main` with that SHA. The run
  waits: open it, choose **Review deployments**, tick `production` and **Approve and
  deploy**. Background:
  [approval gate](#github-approval-gate-repository-settings-requires-approval).
- *Log in to the registry as root.* The image is private. In GitHub, create a
  personal access token (classic) with only `read:packages`, then, still in the root
  shell:
  ```sh
  docker login ghcr.io --username YOUR_GITHUB_USERNAME
  ```
  Paste the token at the Password prompt. The login must be root's, not your own
  user's: `scripts/setup` and the updater run as root. Details and credential stores:
  [Sign in to the private image registry](#sign-in-to-the-private-image-registry).

Check, as root: this prints a digest starting `sha256:`.

```sh
docker buildx imagetools inspect ghcr.io/cseed-org/officer-dashboard:prod
```

**5. Your domain on Cloudflare, and the Zero Trust team.** Moving the nameservers and
opening Zero Trust (it asks for payment details, even on the free plan) have no API, so
you do both by hand:
[Cloudflare setup, step 0](cloudflare.md#0-put-your-domain-on-cloudflare-and-open-zero-trust).
Check: the domain shows **Active** under **Domains**, and the Zero Trust home page opens.

**6. The Discord application and its redirect address.** In the
[Discord Developer Portal](https://discord.com/developers/applications), create an
application, and under **OAuth2** add the redirect
`https://<your-hostname>/auth/callback` (no trailing slash). Discord has no API for
either. Then save two values from the **OAuth2** page into files, as shown under
"The value files" below: the **Client ID** and the **Client Secret** (**Reset Secret**
shows it once).

#### The value files

The tool reads secret values from files, so they never appear in a command or in your
shell history. These are all of them, and the step that reads each:

| File | What you paste into it | Where the value comes from | Read by |
| --- | --- | --- | --- |
| `<values-dir>/discord-client-id` | Discord Client ID | Developer Portal → your application → **OAuth2** | Step B |
| `<values-dir>/discord-client-secret` | Discord Client Secret | Same page, **Reset Secret** | Step B |
| `<values-dir>/discord-bot-token` | Bot token. Optional: only for invitation DMs | Same application → **Bot** → **Reset Token** | Step B |
| `<values-dir>/cloudflare-token` | Cloudflare API token | You create it in step C, which lists its permissions | Steps C and D |

Create each file with an editor, never with `echo`, then close it to other users:

```sh
nano <values-dir>/discord-client-id      # paste the value, Ctrl-O, Enter, Ctrl-X
chmod 600 <values-dir>/discord-client-id
```

One value per file, on one line, with nothing else in it. Use the files themselves,
not symbolic links, which setup refuses; setup warns when other users can read one.
You delete the whole folder at the end of step H.

Two more things are asked for later and are not files: the sign-in emails of your
officers and Launchpad members (step D), and the backup key's public recipient
(step E). Recommended for step E: a separate recovery workstation with the `age`
command-line tool, so the backup key never touches the host.

### A. Check the host

```sh
<install-dir>/scripts/setup check --image ghcr.io/cseed-org/officer-dashboard
```

It stops on rootless Docker, `userns-remap` and SELinux enforcing, and says what to
change. Use your club's own image name if you build your own
([Other setups](other-setups.md)).

### B. Host files and the Discord values (`host`, `discord`)

Write the env files and the secret directories, and pin the approved image:

```sh
<install-dir>/scripts/setup host --dry-run --image ghcr.io/cseed-org/officer-dashboard \
  --app-url https://<your-hostname>
<install-dir>/scripts/setup host --yes --image ghcr.io/cseed-org/officer-dashboard \
  --app-url https://<your-hostname>
```

It generates the backup bearer, a secret the backup service and the backup Worker
share, in `secrets/backup/bearer` (step D uploads it to the backup Worker).

The plan ends with several lines marked `missing`, each with advice such as "pass
--discord-client-id" or "give tunnel-token with `scripts/setup host --secret …`", and
after writing it says to run `npx wrangler secret put BACKUP_BEARER_SECRET`. That
advice is for the manual route. **Do none of it here**: the next steps fill each one.

| `missing` line | Filled by |
| --- | --- |
| `DISCORD_CLIENT_ID`, `secrets/app/discord-client-secret` | The `discord` command just below |
| `secrets/tunnel-token`, `secrets/backup/access-client-id`, `secrets/backup/access-client-secret` | Step D, which also gives the Worker the backup bearer |
| `BACKUP_AGE_RECIPIENT` | Step E |
| `BOOTSTRAP_OWNER_DISCORD_ID` | Step G |

Run the command again later and the steps already done are kept. Setup never chooses the
Compose project name or the tunnel subnet: if Docker already uses the defaults for
something setup cannot prove is this install, it stops and says what to pass. All
options: [Host files](../configuration.md#host-files-scriptssetup).

Then store the Discord values from the three files you made in
[The value files](#the-value-files) (the bot token is optional):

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

Without a bot token, leave out the `--bot-token-file` lines and add `--no-bot-token`.
It checks the values with Discord first and writes nothing if Discord refuses them.
It prints the exact redirect address to register and, with a bot token, says
whether it is registered, and prints the link that adds the bot to your server.
This has to happen before step F: the dashboard does not start without its client
secret file. Details:
[Discord setup](../configuration.md#discord-setup-scriptssetup-discord).

### C. Preview Cloudflare (`preview`)

Create an API token under **Manage account** → **Account API tokens**, limited to
the dashboard's account and its one zone, with a short expiry and these
permissions:

Cloudflare has renamed several permissions and still lists the old names beside
the new ones, some marked **Legacy**. Either name in a row works; take the one your
token form shows, and prefer the one not marked Legacy.

The token form groups permissions into **policies**, and each policy has a type:
*Account*, *User* or *Zone*. A policy only lists permissions of its own type, so the
token needs two policies:

1. A policy of type **Account**, limited to the dashboard's account, holding the
   first table.
2. A second policy of type **Zone**, limited to the dashboard's one zone, holding
   the second table.

If the list shows only entries such as "Account DNS Settings" and "DNS Firewall"
when you look for **DNS**, you are still inside the Account policy.

| Account permission | Level | Older name that also works | What setup uses it for |
| --- | --- | --- | --- |
| Cloudflare One Connector: cloudflared | Edit | Cloudflare Tunnel | The tunnel, its token and its route |
| Access: Apps | Edit | Access: Apps and Policies | The four Access applications |
| Access: Policies | Edit | Access: Apps and Policies | Their policies |
| Access: Groups | Edit | Access: Organizations, Identity Providers, and Groups | The Officers and Launchpad groups |
| Access: Identity Providers | Edit | Access: Organizations, Identity Providers, and Groups | The one-time PIN sign-in |
| Access: Organizations | Read | Access: Organizations, Identity Providers, and Groups | The team name and session length |
| Access: Service Tokens | Edit | none | The two service tokens |
| D1 | Edit | none | The backup database |
| Workers Scripts | Edit | none | The backup Worker and its hostname |

| Zone permission | Level | Other name you may see | What setup uses it for |
| --- | --- | --- | --- |
| Zone | Read | none | Finding the zone and its plan |
| DNS | Edit | none | The hostname's record |
| Zone WAF | Edit | Zone WAF Rules (seen in the form 2026-11-30) | The skip rule for agents and services |
| Cache Rules | Edit | Cache Settings | The cache bypass rule |
| Config Rules | Edit | Config Settings | The consent page rule |
| Bot Management | Read | none | Reading Bot Fight Mode |

If you can only find the older combined Access names, "Access: Organizations,
Identity Providers, and Groups" must be **Edit** (it also covers the groups and the
sign-in method), which is wider than Read on the organization alone. A missing
permission is safe to get wrong: the preview names what it could not read, and
`apply` stops at the first refused request, names the permission, and continues from
there when you run it again with a corrected token.

Only if you will use one of the two opt-in flags of step D, add its permission:

- Account: Access: Organizations Edit (in place of Read), for `--allow-org-session-write`. It lets the
  token change the account's global session length, which applies to every Access
  application in the account.
- Zone: Bot Management Edit (in place of Read), for `--allow-bot-fight-mode-off`. It lets the token turn
  Bot Fight Mode off for the whole zone, including its other hostnames.

Save it in `<values-dir>/cloudflare-token`, then read the account:

```sh
chmod 600 <values-dir>/cloudflare-token
<install-dir>/scripts/setup preview --token-file <values-dir>/cloudflare-token
```

The preview only reads. It lists every piece the dashboard needs as `ok`, `create`,
`drift` (exists, but differs from the docs), `unknowable` or `manual`, and closes
with **Needs your attention**: each item there says what was found, what was
expected, why setup will not change it, and what to do. A step that deletes or
replaces something says so, and is never the first one offered. Read every line
before step D.

### D. Create what is missing in Cloudflare (`apply`)

```sh
<install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token \
  --officers-email <your email> --officers-email <another officer's email> \
  --launchpad-email <a mentor's email, or your own for now>
```

On an install people already use without Access, read
[Putting Access in front of a live install](upgrade-existing.md#putting-access-in-front-of-a-live-install)
first: list every officer, builder and mentor who signs in today, or they are locked
out.

`apply` reads the account again, prints the plan, and asks you to type the
dashboard hostname before it changes anything. It creates the one-time PIN sign-in,
the Officers and Launchpad groups, the three Access applications, the services
token, the three rules, the backup database, Worker and Access application, and
only then the tunnel route, the DNS record and the backup hostname. Each secret
Cloudflare hands out goes into its file under `secrets/` before the next request:
the tunnel token, the services token (`secrets/admin/`) and the backup token
(`secrets/backup/`). The backup bearer from step B goes to the Worker.

Account-wide settings it leaves to you unless you ask: the global session length
(`--allow-org-session-write`) and Bot Fight Mode (`--allow-bot-fight-mode-off`,
which lists the zone's other hostnames first). It cannot read back two settings,
so check them in the Cloudflare dashboard: the cache rule must say **Bypass
cache**, and Bot Fight Mode must be **Off**
([cloudflare.md](cloudflare.md) steps 6.1 and 7).

Start the stack only when `apply` exits 0 and its last line is "Next: … then start
the stack". It exits 3 and says "Do not start the stack yet" when every step read
back `ok` but a line that decides who can reach the hostname is left (an Access
application missing or open, or a different tunnel, route or DNS record): resolve
that line first and run `apply` again. A setting you keep on purpose, such as a
session length, does not hold the stack. It also exits 3, with "Before you start
the stack, … check by hand", when the tunnel runs from a local cloudflared
`config.yml`, which setup cannot read: check that its ingress rules send the
hostname to `http://dashboard:8090`, and then you may start the stack. It exits 1 when it stopped: fix what it names and run it
again; it continues where it stopped, without making a second copy. Then delete the token in Cloudflare and
`<values-dir>/cloudflare-token`. Details:
[Setup apply](../configuration.md#setup-apply-scriptssetup-apply).

### E. Backup key and recovery kit (`kit`)

The recommended way keeps the private key off the host. On the recovery
workstation, run `age-keygen -o dashboard.agekey`, keep that file in offline
storage with a second copy, and copy the `age1…` recipient it prints. Then, in a
terminal on the host:

```sh
<install-dir>/scripts/setup kit --age-recipient <age1… recipient>
```

It prints a short encrypted block. On the workstation, run
`age -d -i dashboard.agekey`, paste the block, then end the input (Ctrl-D on Linux
and macOS; Ctrl-Z, then Enter, on Windows). Type back the code age prints. Only
then is `BACKUP_AGE_RECIPIENT` written.

Or run `<install-dir>/scripts/setup kit` without `--age-recipient`: it makes the
key on the host, in memory, and shows the private key once, alone on its line,
after you confirm the screen is private. Save that line as a file, offline, with a
second copy. Press Enter, then paste the whole key back from the file you saved.
The kit checks that copy with age itself. A copy age could not use (indented, lower
case, cut or wrapped) is refused with what is wrong, and you can fix the saved file
and paste again, three tries in all. After the third, or on no answer or Ctrl-C,
the kit writes nothing and discards the key: destroy the copy, and run the kit
again.

Either way it then shows the rest of the recovery kit: everything a restore on a
new machine needs. Copy it to your offline recovery storage, beside the private
key. **If the private key is lost, every backup is lost with it.** An existing
`BACKUP_AGE_RECIPIENT` is never changed. Details:
[Recovery kit](../configuration.md#recovery-kit-scriptssetup-kit) and
[What to keep, and where](upgrade-existing.md#what-to-keep-and-where).

### F. Start the stack

These are the same commands as [manual step 6](#6-initialize-and-start). The
`migrate` line is for a brand-new install only: it creates the empty database.

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml pull
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  run --rm --no-deps --entrypoint /bin/sh dashboard -c 'umask 077; exec /app/dashboard migrate'
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps
```

Expect the dashboard to become healthy and cloudflared to connect. The backup
service backs up at once, then every hour.

### G. The first owner and notifications (`discord connect`)

```sh
<install-dir>/scripts/setup discord connect
```

It prints one Discord link. Within 10 minutes, open it in a browser, sign in to
Discord as yourself, pick the channel for dashboard notifications, and approve.
The dashboard shows a setup code: paste it into the terminal, and never send it to
anyone. Setup shows the Discord account that approved, asks you to type `yes`, then
writes your Discord user ID as the first owner and the notification webhook, and
prints the command that restarts the services that read them. Run that command.

Then open `https://<your-hostname>`, pass the PIN sign-in and sign in with Discord.
The **Setup** page (`/setup`) shows which of these steps look done and the
command for each one that does not.

### H. Check the whole install (`verify`)

```sh
<install-dir>/scripts/setup verify
```

It changes nothing, and needs no Cloudflare token. It sends GET requests, plus the
four requests `mcp-check` sends that the dashboard refuses (a call to `/mcp` without
a token, its preflight, a token request with a bad code, and a service call
without a dashboard token); each counts against the dashboard's per-address
limits, so a run repeated within a minute may report "could not check". It checks the host files (owners,
modes, lines setup cannot read), the running services, the dashboard through its
public hostname with Cloudflare Access in front (the checks of
[`mcp-check`](cloudflare.md#10-check-it-from-outside)), the backup store, when the
last backup succeeded, the service tokens' expiry dates, and the Discord
credentials. Each check is `ok`, `problem` or `could not check`, and **Needs your
attention** says what was found, what was expected and what to do. It ends with
"The install works as the documentation describes." and exits 0 only when every
check is ok (1: a problem; 3: no problem, but something could not be checked). Run
it again whenever something changes, and at least once a month: it warns 30 days
before a service token expires. It cannot see the dashboard's database, so it
cannot tell whether the first owner has signed in: the **Setup** page's "First
owner" step shows that.

Then:

- delete the value files you saved in `<values-dir>`;
- do the [restore drill](upgrade-existing.md#monthly-restore-drill) once, on the
  recovery workstation;
- connect Google services from the **Setup** page ([step 7](#7-sign-in-and-connect-services));
- optional, off by default, once everything above works: let the dashboard keep the
  officers' Cloudflare sign-in emails in step with its own officers list
  ([Cloudflare setup, step 11](cloudflare.md#11-optional-let-the-dashboard-manage-officers)).
  The **Setup** page's "Access sync" step and `verify` then show its state;
- install the updater units: `<install-dir>/scripts/setup install-units`. It asks
  whether to turn automatic updates on; the default is no
  ([approval gate](#github-approval-gate-repository-settings-requires-approval)).

That is the end of the normal install.

---

## The manual steps (reference and fallback)

> **The normal install ends above, at step H.** Most readers do not need anything
> from here to the end of the page. If you arrived here by scrolling or from a
> link and want to install the dashboard, go to
> [Install with `scripts/setup`](#install-with-scriptssetup).

These are the steps `scripts/setup` carries out, by hand. Use them to understand
what the tool did, to finish a part it stopped on, or instead of it. Where a step
has a `scripts/setup` equivalent, it says which. [Cloudflare setup](cloudflare.md)
is the manual reference for the Cloudflare part.

## 1. Before you start

You need:

- A 64-bit Linux host (`x86_64` or `aarch64`), such as a VPS or Raspberry Pi.
- Git, Docker with Compose v2 and buildx, and Python 3.11+ on the host.
- Administrator access to the host and permission to use Docker.
- A domain managed through Cloudflare and access to its Zero Trust settings.
- A Discord application and the first owner's Discord user ID (step 3).
- GitHub package access to download the production image.
- A separate recovery workstation with Python 3 and the `age` encryption CLI.

Keep credentials in a password manager. Review your provider's current plan limits
and billing settings before creating resources. Allow the outbound traffic needed
by the tunnel and integrations; Cloudflare Tunnel uses TCP/UDP port 7844.

The supplied updater runs as root. For the default setup, enter a root shell with
`sudo -i`. Any directory works: replace `<install-dir>` in these commands with
your absolute installation path, quoting it if it contains spaces. Use the same OS
identity for registry login, Compose, and the updater.

```sh
git clone https://github.com/cseed-org/officer-dashboard.git <install-dir>
cd <install-dir>/server/deploy
```

All host Compose commands below run from this directory. Render the systemd
updater template with the same installation path before enabling it.

#### Install from a release package instead of git clone

*Following the normal install? Run these commands in place of the `git clone`
line, then go back to [Before you start](#before-you-start-what-the-tool-cannot-do).*

Each [release](https://github.com/cseed-org/officer-dashboard/releases/latest) has
`officer-dashboard-<version>.tar.gz` under **Downloads**: the same source, scripts and docs
as the tag, without the screenshot folders. Replace `<version>` with the release number:

```sh
curl -fLO https://github.com/cseed-org/officer-dashboard/releases/download/v<version>/officer-dashboard-<version>.tar.gz
curl -fLO https://github.com/cseed-org/officer-dashboard/releases/download/v<version>/SHA256SUMS
sha256sum -c SHA256SUMS --ignore-missing
install -d <install-dir>
tar -xzf officer-dashboard-<version>.tar.gz --strip-components=1 -C <install-dir>
cd <install-dir>/server/deploy
```

Everything else in this guide is the same. The app updates the same way too: the
updater pulls the approved image and needs no git checkout. What differs is the
install directory's own files (Compose files, `scripts/setup`, `scripts/update`,
these docs): a package has no git history, so `git pull` and `git checkout <tag>`
do not work there. To refresh them, back up, then unpack the newer package over the
same directory with the same `tar` command; your `.env`, `prod-image.env` and
secret files are not in the package and stay as they are, but a file a newer
release removed is left behind. Clone with git instead if you want `git pull`,
`git status` and exact file removal on the host.
For these manual rendering commands, choose a path without `&`, `|`, `\`, `%` or `"`; spaces are supported.

## 2. Set up Cloudflare

Follow [Cloudflare setup](cloudflare.md), steps 0–8. It covers the domain,
outgoing tunnel, browser sign-in, and access for agents and bots. The tunnel's
service URL is `http://dashboard:8090`. Save its token privately; step 5 puts it
in a separate file.

The dashboard hostname, for example `officers.example.org`, must match
`APP_URL=https://officers.example.org`. The backup service uses a separate
hostname, such as `backups.example.org`, configured in step 4.

**With `scripts/setup`:** steps C and D of [Install with `scripts/setup`](#install-with-scriptssetup)
do Cloudflare setup steps 1–8, except the few they print as manual. Step 0 stays
manual.

## 3. Create the Discord app

*Following the normal install? Do items 1 and 2 here and save the Client ID and
Client Secret, then go back to [Before you start](#before-you-start-what-the-tool-cannot-do).*

Officers sign in using Discord. In the
[Discord Developer Portal](https://discord.com/developers/applications):

1. Create an application for the dashboard.
2. Under OAuth2, register `https://<your-hostname>/auth/callback` as a redirect.
   Replace `<your-hostname>` with the dashboard hostname; do not include angle
   brackets or add a trailing slash.
3. Save the Client ID and Client Secret. The secret goes in a host secret file,
   not in the environment file.
4. In your Discord account, enable **User Settings → Advanced → Developer Mode**.
   Copy your user ID from your profile's context menu. This 17–20 digit number
   becomes `BOOTSTRAP_OWNER_DISCORD_ID`.

A bot token for invitation DMs is optional and separate from OAuth.
See [Discord integration](../integrations.md#discord-sign-in-and-officer-invitations).

**With `scripts/setup`:** items 1 and 2 stay manual. Steps B and G of
[Install with `scripts/setup`](#install-with-scriptssetup) replace items 3 and 4:
`scripts/setup discord` stores the values after checking them with Discord, and
`scripts/setup discord connect` writes your user ID and the notification webhook.
Details: [Discord setup](../configuration.md#discord-setup-scriptssetup-discord).

## 4. Prepare encrypted backups

A snapshot is a consistent copy of the SQLite database. The backup service
compresses and encrypts it before uploading it to a dedicated Cloudflare D1
database through a Worker (a small hosted API). The private decryption key stays
on the recovery workstation, never on the production server.

**With `scripts/setup`:** step D of [Install with `scripts/setup`](#install-with-scriptssetup)
does items 2–6 below: the D1 database and its tables, the `dashboard-backups-host`
token (into `secrets/backup/`), the backup hostname's Access application, and the
Worker with the bearer `scripts/setup host` generated, workers.dev and preview URLs
off and its custom domain attached last. No Node is needed on any machine. Step E
does item 1, and step H does item 7's checks. The items below stay the way to do
it by hand.

1. On the recovery workstation, run `age-keygen -o dashboard.agekey`.
   Save the private identity in offline recovery storage with a second offline copy.
   Copy only its printed `age1…` public recipient into `BACKUP_AGE_RECIPIENT`.
2. Create a D1 database named `dashboard-backups`. Check account capacity using
   the [backup capacity reference](../deployment.md#measured-size-and-free-tier-budget).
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
6. Add the custom domain before `[[d1_databases]]` in `wrangler.toml`, replacing
   the example domain, then deploy:
   ```toml
   routes = [{ pattern = "backups.example.org", custom_domain = true }]
   ```
   ```sh
   npm run deploy
   ```
   Keep `workers_dev` and `preview_urls` disabled.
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

*Following the normal install? Do this whole section, then go back to
[Before you start](#before-you-start-what-the-tool-cannot-do).*

The GHCR image is private. The GitHub account used for deployment needs package
Read access and a personal access token (classic) with `read:packages`.
Authorize it for organization SSO if required and record its expiry date.

Before logging in, configure a Docker
[credential store](https://docs.docker.com/reference/cli/docker/login/#credential-stores)
for the deployment OS user. The helper and its backing store must also work in
the unattended root updater service. Without a helper, Docker may save the token
unencrypted in its configuration.

```sh
docker login ghcr.io --username YOUR_GITHUB_USERNAME
```

Paste the token at the Password prompt. Expect `Login Succeeded`.
Use this same OS user for subsequent pulls. Never put the token in env files,
command arguments, or Git. For access details, see
[GitHub's registry authentication guide](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry#authenticating-with-a-personal-access-token-classic).

## 5. Prepare the deployment files

**With `scripts/setup`:** step B of [Install with `scripts/setup`](#install-with-scriptssetup)
writes the same files, with the same owners and modes, as the steps below; step D
adds the secrets Cloudflare hands out, and step E writes `BACKUP_AGE_RECIPIENT`.
Setup leaves alone any key or file you already have, and reports it. For every
option, see [Host files](../configuration.md#host-files-scriptssetup).

### By hand

On the host, from `<install-dir>/server/deploy`:

```sh
umask 077
cp .env.example .env
cp dashboard.env.example dashboard.env
cp backup.env.example backup.env
install -d -m 0700 -o 10001 -g 10001 secrets/app secrets/backup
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
| `secrets/backup/bearer` | Same bearer secret as the backup Worker |
| `secrets/backup/access-client-id` | Backup Access service-token Client ID |
| `secrets/backup/access-client-secret` | Backup Access service-token Client Secret |
| `secrets/tunnel-token` | Cloudflare Tunnel token |

After creating the files, set their ownership and permissions:

```sh
chown 10001:10001 secrets/app/discord-client-secret secrets/backup/bearer secrets/backup/access-client-id secrets/backup/access-client-secret
chmod 0400 secrets/app/discord-client-secret secrets/backup/bearer secrets/backup/access-client-id secrets/backup/access-client-secret
chown 65532:65532 secrets/tunnel-token
chmod 0400 secrets/tunnel-token
chmod 0711 secrets
```

The templates use container paths such as
`DISCORD_CLIENT_SECRET_FILE=/run/secrets/app/discord-client-secret`.
Leave optional integrations commented out unless configured. Do not create
empty credential files. App, backup, and tunnel credentials have separate mounts;
see [secret-file requirements](../configuration.md#container-secret-files-and-isolation).

A maintainer must first approve a production image using the
[approval workflow below](#github-approval-gate-repository-settings-requires-approval).
Resolve that approved image:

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
If a previous installation existed, restore its verified database using
[Updates and recovery](upgrade-existing.md) instead.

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

Open `APP_URL`, pass Cloudflare Access, and sign in with the Discord account whose
ID matches `BOOTSTRAP_OWNER_DISCORD_ID`. That account becomes the initial owner
only while no owner exists. For problems, see
[ownership and recovery](../roles-and-permissions.md#dashboard-ownership-and-recovery).

Open `/setup` as the owner to see integration status and connect Google services.
Follow [Google Calendar setup](google-calendar.md) and
[Google Shared Drive setup](../deployment.md#file-storage-the-google-shared-drive-person-only-setup)
for invites, file uploads, and the independent Drive backup copy. Optional
notifications, invitation DMs, membership sync, and analytics are listed in
[Configuration](../configuration.md).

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
- Complete the [restore drill](upgrade-existing.md#monthly-restore-drill) on the
  recovery workstation; verify representative records in an isolated instance.
- Run [Cloudflare's outside check](cloudflare.md#10-check-it-from-outside)
  if agents or bots will connect.
- Complete the [live capacity rehearsal](../deployment.md#live-free-plan-rehearsal)
  before accepting the backup workload and enabling unattended updates.

See [Troubleshooting](troubleshooting.md) if a check fails.

## GitHub approval gate (repository settings; requires approval)

*Following the normal install? The first two paragraphs are the approval that
[Before you start](#before-you-start-what-the-tool-cannot-do) asks for. The updater
units come last, at the end of [step H](#h-check-the-whole-install-verify).*

Repository administrators configure this once; server installation alone does
not create it. In repository Settings → Environments, create `production` with
required maintainer reviewers and a branch policy allowing `main` only. Verify
these protections before promotion. With one maintainer, self-review must remain
possible; with another reviewer, enable prevention of self-review and disable
administrator bypass where available.

In Actions → **Approve production image**, run on `main` with the full commit SHA
whose main CI publication passed. A maintainer reviews that SHA and approves the
pending `production` deployment. The workflow checks ancestry, CI, and image
revision, then publishes its digest as `:prod`. Release version tags alone do
not approve a production image.

Once installation, backups, and recovery checks pass, install the updater units.
`<install-dir>/scripts/setup install-units` renders the service for this
checkout's path and installs both units. It then asks whether to enable the timer;
the default is no. Or install the units by hand:

```sh
sed 's|@INSTALL_DIR@|<install-dir>|g' officer-dashboard-update.service | tee /etc/systemd/system/officer-dashboard-update.service > /dev/null
install -m 0644 officer-dashboard-update.timer /etc/systemd/system/
systemctl daemon-reload
systemctl start officer-dashboard-update.service
journalctl -u officer-dashboard-update.service -n 50 --no-pager
```

Confirm the service can read the registry credential store unattended and completes
successfully. Then enable polling:

```sh
systemctl enable --now officer-dashboard-update.timer
```

The timer checks for approved updates every five minutes. The updater backs up,
tests migrations, checks health, and rolls back on failure. See
[Updates and recovery](upgrade-existing.md) before doing manual maintenance.
