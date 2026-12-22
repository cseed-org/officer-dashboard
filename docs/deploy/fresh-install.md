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
follow eight steps, A to H. [The manual steps](#the-manual-steps-reference-and-fallback)
after it describe the same result by hand, about 45 steps. They stay the
reference for what the tool does, and the fallback when it stops. **If steps A to H
work, you never need the manual steps.**

Already installed and want a newer version? See [Update the dashboard](updating.md).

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

> **Tested on one real install.** The whole route below ran on real Cloudflare,
> Discord and GitHub accounts once, on a Raspberry Pi, in November 2026. What that
> run covered, and what has still only run against simulations, is recorded at tag
> `v1.0.0`:
> [What setup has and has not been tested against](https://github.com/cseed-org/officer-dashboard/blob/v1.0.0/docs/deploy/setup-testing.md)
> and the run log in
> [Real-world tests](https://github.com/cseed-org/officer-dashboard/blob/v1.0.0/docs/deploy/real-world-tests.md).

## Install with `scripts/setup`

`scripts/setup` runs on the Linux host, as root. It never deletes anything and
never changes what already exists: it fills in only what is missing, and reports
anything that differs with what to do about it. Each step prints its plan before it
writes. The tool never starts or restarts a service; you do that in step F.

Do the six things in "Before you start" first, then steps A to H in order. Everything
you need is on this page; links lead to background you can skip. Allow about two
hours, most of it waiting on Cloudflare and GitHub pages.

Every step below has the same four parts: what it does, the command, what you should
see, and what to do if you see something else.

**What you need in hand**

- A 64-bit Linux host you can become root on (a VPS or a Raspberry Pi both work).
- A domain you own, and a Cloudflare account that can manage it.
- A GitHub account that may pull the dashboard's image.
- A maintainer of the dashboard's GitHub repository, to approve an image (item 3).
  If that is not you, ask them now: you cannot start step A until they have done it.
- A Discord account, to create the application and become the first owner.
- A password manager or other private place off the host, for the backup key.

**Words used on this page**

| Placeholder | What it is | Example |
| --- | --- | --- |
| `<your-hostname>` | The address officers will open. A subdomain of a domain you own | `officers.example.org` |
| `<your domain>` | The domain itself, as Cloudflare lists it | `example.org` |
| `<install-dir>` | Where the code and the install's own files live. Any absolute path; quote it if it contains spaces | `/opt/officer-dashboard` |
| `<values-dir>` | A folder for the secret values you paste in during setup. You delete it at the end | `/root/officer-dashboard-values` |
| `<your GitHub user>` | The GitHub account that pulls the image | `octocat` |
| `<your email>` | The email you will sign in to the dashboard with | `you@example.org` |

**Wherever a command shows a word in angle brackets, type your own value in its
place, without the brackets.** Choose the first four now and write them down. The backups get their own hostname,
`backups.<your domain>`, unless you choose another with `--backup-hostname` in step B.
Check that nothing else uses it.

**Three rules about secrets**

1. A secret goes into a file with an editor. Never put one in a command, and never
   paste one into a chat, an issue or an email, including when asking for help.
2. Step E prints several secrets on your screen on purpose. Copy them to your private
   storage and nowhere else.
3. If a secret does get out, replace it: the step that made it says how.

### Before you start: what the tool cannot do

Do these six things in order. Each one ends with a check; go on only when it passes.

**1. Check the host.** It needs Git, Docker (rootful, with Compose v2 and buildx) and
Python 3.11 or newer.

```sh
git --version
python3 --version
docker --version
docker compose version
docker buildx version
```

*You should see* five version lines, with Python at 3.11 or higher. *If a command is
not found,* install that tool first; for Docker, use Docker's own packages, not a
rootless setup. *If Python is older,* upgrade the host's operating system.

**2. Get the code and make the values folder.** Become root and stay root: every
command from here on runs as root, from the deploy directory.

```sh
sudo -i
git clone https://github.com/cseed-org/officer-dashboard.git <install-dir>
install -d -m 0700 <values-dir>
cd <install-dir>/server/deploy
```

*You should see* the clone finish and your prompt end in `server/deploy#`. **Stay in
this directory for every command on this page**; if you open a new terminal, run
`sudo -i` and the `cd` line again. *If the clone says the destination already exists,*
choose another `<install-dir>` or remove the old one if it is yours to remove. No git on
the host? Use a [release package](#install-from-a-release-package-instead-of-git-clone)
in place of the `git clone` line.

**3. Approve an image.** Every `scripts/setup` step runs from the dashboard's image,
and a host only ever runs an image a maintainer approved. A repository maintainer
does this in GitHub, once per release:

1. One time only: in the repository's **Settings** → **Environments**, an environment
   named `production` must exist, with required reviewers and a branch rule allowing
   `main` only. If it is missing, create it; the approval fails without it.
2. Find the commit to approve. Open **Actions** → **CI**, filter to branch `main` and
   event `push`, open the newest green run and copy its full 40-character commit SHA.
   A commit merged by Dependabot may have no such run; use the newest commit that does.
3. Open **Actions** → **Approve production image** → **Run workflow**, on `main`, and
   paste that SHA.
4. The run waits for a person. Open it, choose **Review deployments**, tick
   `production`, then **Approve and deploy**.

*You should see* the run finish green in about a minute. *If it fails on "CI",* the SHA
has no green push run: pick an older commit. *If there is no **Review deployments**
button,* you are not a reviewer of the `production` environment: ask a maintainer.

**4. Log in to the image registry as root.** The image is private. In GitHub, open
**Settings** → **Developer settings** → **Personal access tokens** → **Tokens
(classic)** and create a token with only `read:packages`. Then, in the root shell:

```sh
docker login ghcr.io --username <your GitHub user>
```

Paste the token at the Password prompt (nothing is shown as you paste). The login
must be root's, not your own user's, because `scripts/setup` and the updater run as
root. Check both halves at once:

```sh
docker buildx imagetools inspect ghcr.io/cseed-org/officer-dashboard:prod
```

*You should see* a `Digest: sha256:…` line. *If you see "unauthorized" or "denied",* the
token lacks `read:packages` or your account cannot read the package. *If you see "not
found",* no image has been approved yet (item 3). Docker warns that the token is stored
unencrypted; [Sign in to the private image registry](#sign-in-to-the-private-image-registry)
describes a credential store if you want one.

**5. Your domain on Cloudflare, and the Zero Trust team.** Neither has an API, so you do
both by hand at [dash.cloudflare.com](https://dash.cloudflare.com):

1. **Domains** → **Onboard a domain**, enter `<your domain>`, choose the Free plan, and
   check that every DNS record you rely on is in the list Cloudflare copied (mail
   records especially). Then replace the nameservers at your registrar with the two
   Cloudflare shows. Skip this if the domain already shows **Active**.
2. **Zero Trust** in the left menu. On first use it asks for a team name (your sign-in
   page becomes `<team>.cloudflareaccess.com`) and a plan; Free is enough, and it asks
   for payment details even so.

*You should see* the domain as **Active** under **Domains**, and the Zero Trust home
page. Activation can take from minutes to a day. Item 6 and steps A and B do not need
it, so carry on with those; **step C onwards needs the domain Active.** *If it stays
pending for more than a day,* the nameservers at the registrar are not the two
Cloudflare gave. More detail:
[Cloudflare setup, step 0](cloudflare.md#0-put-your-domain-on-cloudflare-and-open-zero-trust).

**6. The Discord application.** In the
[Discord Developer Portal](https://discord.com/developers/applications), choose **New
Application**. Under **OAuth2**, add the redirect `https://<your-hostname>/auth/callback`
(no trailing slash) and save. Then put the application's values into files, as
described next. Decide now whether you want the bot: with a bot token the dashboard
can send a new officer their invitation as a Discord message; without it you send
them the invitation link yourself. You can add it later.

#### The value files

The tool reads secret values from files, so they never appear in a command or in your
shell history. These are all of them, and the step that reads each:

| File | What you paste into it | Where the value comes from | Read by |
| --- | --- | --- | --- |
| `<values-dir>/discord-client-id` | Discord Client ID | Developer Portal → your application → **OAuth2** | Step B |
| `<values-dir>/discord-client-secret` | Discord Client Secret | Same page, **Reset Secret** (shown once) | Step B |
| `<values-dir>/discord-bot-token` | Bot token. Optional: only for invitation DMs | Same application → **Bot** → **Reset Token** | Step B |
| `<values-dir>/cloudflare-token` | Cloudflare API token for setup | You create it in step C, which lists its permissions | Steps C and D |
| `<values-dir>/cloudflare-access-sync-token` | A second, narrow Cloudflare API token, for the dashboard itself | You create it in step C with one permission | Step D |

Create each file with an editor, never with `echo`, then close it to other users:

```sh
nano <values-dir>/discord-client-id      # paste the value, Ctrl-O, Enter, Ctrl-X
chmod 600 <values-dir>/discord-client-id
```

Do the same two lines for each file in the table. One value per file, on one line,
with nothing else in it. Run the `chmod` line for every file: an editor run as root leaves a new file readable by other users, and
setup warns about it. Use the files themselves, not symbolic links, which setup
refuses.

*Check:* `ls -l <values-dir>` shows each file with `-rw-------`.

Two more things are asked for later and are not files: your own school email, which
is your sign-in email (step D), and where you will keep the backup key (step E).

### A. Check the host

Checks that this host can run the dashboard, and that the approved image can be pulled.
It changes nothing.

```sh
<install-dir>/scripts/setup check --image ghcr.io/cseed-org/officer-dashboard
```

*You should see* a list of checks ending in:

```text
The host is ready for scripts/setup.
```

*If it fails:*

| Message | What to do |
| --- | --- |
| `Cannot resolve …:prod` | No image is approved, or root is not logged in: items 3 and 4 above |
| Rootless Docker, `userns-remap`, or SELinux enforcing | Setup cannot work with these; it says what to change. Alternatives: [Other setups](other-setups.md) |
| Must run as root | Run `sudo -i` first |

Use your club's own image name if you build your own ([Other setups](other-setups.md)).

### B. Host files and the Discord values (`host`, `discord`)

Writes the settings files and the secret folders in the deploy directory, pins the
approved image, and stores the Discord values. Each command is run twice: first with
`--dry-run`, which only prints the plan, then with `--yes`, which does it.

```sh
<install-dir>/scripts/setup host --dry-run --image ghcr.io/cseed-org/officer-dashboard \
  --app-url https://<your-hostname>
<install-dir>/scripts/setup host --yes --image ghcr.io/cseed-org/officer-dashboard \
  --app-url https://<your-hostname>
```

*You should see* a list of `create` lines for `.env`, `dashboard.env`, `backup.env`,
`prod-image.env` and the `secrets/` folders, then several lines marked `missing`.

**The `missing` lines are expected. Do nothing about them here.** Each comes with
advice such as "pass --discord-client-id" or "give tunnel-token with `scripts/setup
host --secret …`", and after writing it says to run `npx wrangler secret put
BACKUP_BEARER_SECRET`. That advice is for the manual route. On this route, later steps
fill each one:

| `missing` line | Filled by |
| --- | --- |
| `DISCORD_CLIENT_ID`, `secrets/app/discord-client-secret` | The `discord` command just below |
| `secrets/tunnel-token`, `secrets/backup/access-client-id`, `secrets/backup/access-client-secret` | Step D, which also gives the Worker the backup bearer |
| `BACKUP_AGE_RECIPIENT` | Step E |
| `BOOTSTRAP_OWNER_DISCORD_ID` | Step G |

It also generates the backup bearer, a secret the backup service and the backup Worker
share, in `secrets/backup/bearer`.

*If it stops* saying Docker already uses the default project name or tunnel subnet,
something else on this host has them: it says which option to pass. All options:
[Host files](../configuration.md#host-files-scriptssetup). Running the command again
later is safe; what is already done is kept.

Then store the Discord values from the files you made in
[The value files](#the-value-files):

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

*You should see* Discord accept the values, the exact redirect address to register,
and, with a bot token, whether that redirect is registered and a link that adds the
bot to your server. *If Discord refuses a value,* nothing is written: paste the value
into its file again (a stray space or a second line is the usual cause) and re-run.
If an earlier run already stored the value, the message gives the command that replaces it.
*If the redirect is reported as not registered,* add it in the Developer Portal
(item 6) and re-run.

This has to happen before step F: the dashboard does not start without its client
secret file. Details:
[Discord setup](../configuration.md#discord-setup-scriptssetup-discord).

### C. Preview Cloudflare (`preview`)

Reads your Cloudflare account and lists what the dashboard needs, without changing
anything. First you make the API token it reads with. Your domain must show **Active**
by now (item 5).

**Create the token.** In the Cloudflare dashboard: **Manage account** → **Account API
tokens** → **Create Token** → custom token. Give it an expiry about a week away: it
is needed through step D, and you delete it in step H.

The token form groups permissions into **policies**, and each policy has a type:
*Account*, *User* or *Zone*. A policy only lists permissions of its own type, so the
token needs **two policies**:

1. A policy of type **Account**, limited to the dashboard's account, holding the
   first table.
2. A second policy of type **Zone**, limited to `<your domain>`, holding the second
   table.

If you look for **DNS** and see only entries such as "Account DNS Settings" and "DNS
Firewall", you are still inside the Account policy.

Cloudflare has renamed several permissions and lists old names beside new ones, some
marked **Legacy**. Either name in a row works; prefer the one not marked Legacy.

| Account permission | Level | Older name that also works | What setup uses it for |
| --- | --- | --- | --- |
| Cloudflare One Connector: cloudflared | Edit | Cloudflare Tunnel | The tunnel, its token and its route |
| Access: Apps | Edit | Access: Apps and Policies | The Access applications |
| Access: Policies | Edit | Access: Apps and Policies | Their policies. On an install that already runs, also adding the sign-in group to the Officer Dashboard allow policy |
| Access: Groups | Edit | Access: Organizations, Identity Providers, and Groups | The Officers and Launchpad groups, and the sign-in group the dashboard keeps up to date |
| Access: Identity Providers | Edit | Access: Organizations, Identity Providers, and Groups | The one-time PIN sign-in |
| Access: Organizations | Read | Access: Organizations, Identity Providers, and Groups | The team name and session length |
| Access: Service Tokens | Edit | none | The two service tokens |
| D1 | Edit | none | The backup database |
| Workers Scripts | Edit | none | The backup Worker and its hostname |

| Zone permission | Level | Name seen in the form (November 2026) | What setup uses it for |
| --- | --- | --- | --- |
| Zone | Read | Zone | Finding the zone and its plan |
| DNS | Edit | DNS | The hostname's record |
| Zone WAF | Edit | Zone WAF Rules | The skip rule for agents and services |
| Cache Rules | Edit | Cache Settings | The cache bypass rule |
| Config Rules | Edit | Config Settings | The consent page rule |
| Bot Management | Read | Bot Management | Reading Bot Fight Mode |

A full install has run with a token made from these two tables. If you can only find
the older combined Access name, "Access: Organizations, Identity Providers, and
Groups" must be **Edit**. A wrong or missing permission is safe: the preview names
what it could not read, and step D stops at the first refused request, names the
permission, and continues from there when run again with a corrected token.

Only if you will use one of the two opt-in flags of step D, raise its permission:

- Account: Access: Organizations Edit (in place of Read), for `--allow-org-session-write`. It lets the
  token change the account's global session length, which applies to every Access
  application in the account.
- Zone: Bot Management Edit (in place of Read), for `--allow-bot-fight-mode-off`. It lets the token turn
  Bot Fight Mode off for the whole zone, including its other hostnames.

**Create the second token, for the dashboard.** The dashboard adds each officer's
sign-in email to an Access group of its own, so a new officer gets their one-time code
without anyone opening Cloudflare. It does that with a token of its own, which has one
permission and stays on the host after setup is done. Setup cannot make this token for
you: a token that can create tokens could create one with any permission you have, so
setup's token is never given that. Create it in **My Profile** → **API Tokens** →
**Create Token** → **Create Custom Token**:

| Field | Value |
| --- | --- |
| Token name | `officer-dashboard access sync` |
| Permissions | **Account** → **Access: Groups** → **Edit** (shown as "Access: Groups Write" in the API). Nothing else |
| Account Resources | **Include** → your account only |
| Client IP Address Filtering | Your server's public address, if it has a fixed one |
| TTL | One year. The Officers page warns 30 days before it ends |

With only that permission the dashboard cannot end the open Cloudflare session of
someone it removes; [Cloudflare setup, step 11](cloudflare.md#optional-let-it-end-sessions-too)
says what the broader permission for that would allow. It must be a different token
from the first one: setup refuses the same token twice.

**Save both tokens and run the preview.**

```sh
nano <values-dir>/cloudflare-token
chmod 600 <values-dir>/cloudflare-token
nano <values-dir>/cloudflare-access-sync-token
chmod 600 <values-dir>/cloudflare-access-sync-token
<install-dir>/scripts/setup preview --token-file <values-dir>/cloudflare-token
```

The preview reads Cloudflare with the first token only. The second is used in step D.

*You should see* one line per piece, each marked with one of five words, then a
summary line. The numbers depend on what your account already holds; one real account
gave `8 ok, 17 create, 1 drift, 1 unknowable, 1 manual`:

| Word | Meaning | What you do |
| --- | --- | --- |
| `ok` | Exists and matches | Nothing |
| `create` | Missing; step D will make it | Nothing |
| `drift` | Exists but differs from what the dashboard expects | Read it and decide (below) |
| `manual` | Setup will not change it for you | Do it by hand, or pass the flag it names |
| `unknowable` | Cloudflare will not show it (a secret, usually) | Read it (below) |

Among the lines are three for the sign-in emails: an **Access group** named
`Officer Dashboard sign-in emails`; on an install that already runs, **Sign-in group in
the policy**, marked `create` when step D will add that group to the Officer Dashboard
allow policy; and **Access sync token**, always `unknowable` in a preview, because a
preview cannot see the host's files (step D reports it).

It closes with **Needs your attention**, which says for each item what was found, what
was expected, why setup will not change it, and what to do. On a typical account,
expect these three:

- **`manual` Global session duration.** Cloudflare's default is 24 hours; the dashboard
  expects one month. In Zero Trust: **Access controls** → **Access settings** → **Set
  your global session duration** → **Edit** → 1 month → **Save**. Then run the preview
  again; the line becomes `ok`.
- **`drift` Bot Fight Mode.** It is on for the whole domain. Bots and AI agents that
  call the dashboard cannot pass its challenges, and no rule can exempt them. People in
  browsers are not affected. You choose:
  - *Turn it off:* your domain → **Security** → **Settings** → filter **Bot traffic** →
    **Bot Fight Mode** → **Off**. This affects every hostname on the domain, so if
    another site there has a public form, make sure it has its own protection (for
    example Turnstile, checked on the server).
  - *Leave it on:* the install still works and step D does not touch it. Agents may be
    challenged, and step H may report it.
- **`unknowable` Service token secret**, only when a service token named
  `dashboard-backups-host` already exists from an earlier setup. Cloudflare shows a
  token's secret once, when it is made, so this host does not have it. Before step D,
  from `<install-dir>/server/deploy`, either paste the client ID and secret you saved
  back then into the two files below,
  or rotate the token (Zero Trust → **Access controls** → **Service credentials** →
  **Service Tokens** → `dashboard-backups-host` → **Rotate**) and paste the new values:

  ```sh
  nano secrets/backup/access-client-id
  nano secrets/backup/access-client-secret
  chown 10001:10001 secrets/backup/access-client-id secrets/backup/access-client-secret
  chmod 400 secrets/backup/access-client-id secrets/backup/access-client-secret
  ```

  The client ID ends in `.access`. On a brand-new account this line does not appear.

*If the preview names an area it could not read,* the token lacks that permission:
edit the token, add it, and run the preview again. Read every line before step D.

### D. Create what is missing in Cloudflare (`apply`)

Creates everything the preview marked `create`. It prints its plan and asks before it
changes anything, and it never deletes.

```sh
<install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token \
  --access-sync-token-file <values-dir>/cloudflare-access-sync-token \
  --officers-email <your email> \
  --launchpad-email <your email>
```

**Give your own email with `--officers-email`.** The Officers group is the list you keep
by hand, and the one the dashboard never touches: whoever is in it can always get a
sign-in code, even if the dashboard's own list is ever wrong, paused or out of date.
Keep yourself and the other owners in it. Everyone else gets in through the dashboard:
once the stack runs, inviting or adding an officer with their school email is enough,
so you do not need to list every officer here. **Both groups need at least one email.**
If you have nobody for Launchpad yet, give your own.

*You should see,* in order:

1. The preview again, then a numbered plan. The number of steps depends on what the
   preview marked `create`.
2. Two warnings that are expected on a new install and need no action: that the
   hostname "is already published … but no Access application protects it" (only when a
   tunnel route existed already; nothing is reachable until step F), and that "people
   sign in to `<your-hostname>` today … everyone else is locked out" (nobody signs in
   yet).
3. The question `Type the dashboard hostname (<your-hostname>) to go ahead`. Check that
   the plan has no step you did not expect, then type the hostname.
4. Each step with `read back: ok`, then:

   ```text
   Done: 15 steps, 18 writes.        (your numbers may differ)
   …
   Cloudflare is set up for <your-hostname>: every step read back ok, except the items under Needs your attention above.
   ```

It creates the one-time PIN sign-in, the Officers and Launchpad groups, the sign-in
group the dashboard keeps up to date, the Access
applications (three for the dashboard and one for the backups), the services token,
three rules, the backup database and Worker with its hostname, and it fetches the tunnel's token. Each secret Cloudflare hands out goes
straight into its file under `secrets/`; none is printed.

After the Cloudflare steps it writes six settings into `dashboard.env`, and prints one
line for each under two headings:

| Heading in the output | Settings | Written when |
| --- | --- | --- |
| **Access verification in dashboard.env** | `CLOUDFLARE_ACCESS_TEAM_DOMAIN`, `CLOUDFLARE_ACCESS_AUD`, `CLOUDFLARE_ACCESS_SERVICE_AUD`, and `CLOUDFLARE_ACCESS_MODE=report` | The Officer Dashboard application and its services application exist. The dashboard then checks that each request really came through Cloudflare Access, and learns which email the person signed in with. It starts in report mode: refusals are logged, not enforced, until you [switch to enforce](updating.md#re-enable-access-verification) |
| **Sign-in email sync** | `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_GROUP_ID`, `CLOUDFLARE_ACCOUNT_ID` | The sign-in group exists, the allow policy includes it, and the second token is installed as `secrets/app/cloudflare-access-sync-token` (owner `10001:10001`, mode `0400`) |

Each set is written whole or not at all, and a setting that already has a value is
kept. *You should see* `update` (or, on a later run, `exists`) beside all six. The
second token is copied from your value file into `secrets/app/`; it is never printed.
Nothing is synced yet: once the stack runs, you approve the first pass in the dashboard
(step G).

**Then check three things by hand** in the Cloudflare dashboard, because setup cannot
read them back:

1. Your domain → **Caching** → **Cache Rules** → "Agents and services: bypass cache"
   must say **Bypass cache**.
2. Only if the plan listed "the zone has … rate limiting rules": your domain →
   **Security** → **Security rules** → "Agents and services: skip bot checks" → **Edit**
   → tick **All rate limiting rules** → **Save**.
3. Bot Fight Mode, as you decided in step C.

*If it stops:*

| What you see | What it means | What to do |
| --- | --- | --- |
| Exit 1 or 2, "token lacks …" or a refused request | A permission is missing | Add it to the token (step C) and run the same command again; it continues where it stopped and makes nothing twice |
| "must be created, and Cloudflare needs at least one member" | A group has no email | Add `--officers-email` or `--launchpad-email` |
| "`--access-sync-token-file` holds the setup token itself", or "the same token as CLOUDFLARE_API_TOKEN_FILE" | The second token must be its own | Create it as step C says, save it in its own file, run `apply` again. Nothing was changed |
| `missing  secrets/app/cloudflare-access-sync-token` under **Sign-in email sync** | No second token was given. Everything else is done | Run `apply` again with `--access-sync-token-file`. Until then people get a sign-in code only if they are in the Officers group |
| `conflict` or `not written` under either heading | A setting already holds another value, or the allow policy is not one setup will add to | The line says which, and what to do. Setup never replaces a setting. Details: [Cloudflare setup, step 11](cloudflare.md#done-by-setup) |
| Exit 3, "Do not start the stack yet" | Something that decides who can reach the hostname is unresolved | Resolve the line it names, run `apply` again |
| Exit 3, "check by hand" about a local cloudflared `config.yml` | The tunnel is configured on a machine, which setup cannot read | Check that its ingress sends the hostname to `http://dashboard:8090` |

Go on to step E only when it exits 0. Keep the Cloudflare token file for now; step H
says when to delete it.

On an install people already use without Access, read
[Putting Access in front of a live install](upgrade-existing.md#putting-access-in-front-of-a-live-install)
first. Account-wide settings are left to you unless you pass
`--allow-org-session-write` or `--allow-bot-fight-mode-off`. Details:
[Setup apply](../configuration.md#setup-apply-scriptssetup-apply).

### E. Backup key and recovery kit (`kit`)

Every backup is encrypted to a key. This step makes that key, has you save it, and
then shows you everything else a restore would need.

**Before you run it:** open your password manager (or other private storage off the
host) and make sure nobody can see your screen. This step shows secrets on purpose.

There are two ways. Pick one.

**The simple way: the key is made on the host and shown once.**

```sh
<install-dir>/scripts/setup kit
```

1. It asks you to confirm the screen is private.
2. It shows the private key, alone on its line, starting `AGE-SECRET-KEY-1`. Save that
   whole line in your private storage, and make a second offline copy.
3. Press Enter, then paste the whole key back from where you saved it. This proves the
   saved copy works. A copy that is indented, cut or wrapped is refused with the
   reason; fix the saved copy and paste again (three tries).
4. Only then does it write `BACKUP_AGE_RECIPIENT`, which turns backups on.

**The stricter way: the private key never touches the host.** On a separate computer
with the `age` tool, run `age-keygen -pq=false -o dashboard.agekey`, keep that file
offline with a second copy, and copy the `age1…` recipient it prints. Backups take only
this classic key. From age 1.4, plain `age-keygen` makes a post-quantum `age1pq1…` key,
which setup refuses. On age 1.3 or older, plain `age-keygen -o dashboard.agekey` makes
the classic key (age 1.2 and older have no `-pq` flag). Then on the host:

```sh
<install-dir>/scripts/setup kit --age-recipient <the age1… recipient>
```

It prints a short encrypted block. On the other computer, run
`age -d -i dashboard.agekey`, paste the block, end the input (Ctrl-D on Linux and
macOS; Ctrl-Z then Enter on Windows), and type back the code it prints. age 1.4 and
later first warn that the file "could be decrypted by a future quantum computer"; that
is expected for these keys, and a restore prints the same warning.

*You should see, either way,* a paragraph beginning "Setup restarted nothing", then a
numbered list headed **"The rest of the recovery kit"**. That is a successful end, not
an error. The paragraph only says that backups begin when the stack starts in step F.

> **Everything in that numbered list is secret.** It prints the backup bearer and both
> service token secrets in full. Copy them into your private storage beside the key.
> Do not paste this output anywhere else, even to ask whether it worked.

**What a restore needs.** The key alone is not enough. Keep these together:

| Item | Why |
| --- | --- |
| The age private key | Decrypts the backups. If it is lost, every backup is lost with it |
| The backup bearer | The backup Worker demands it on every request |
| The backup client ID and client secret | Get a restore past Cloudflare Access on the backup hostname |
| The backup address (`https://backups.<your domain>`) | Where the backups are fetched from |
| The token sealing key (`secrets/app/token-sealing-key`) | Opens the Google sign-ins stored in the database. Without it, a restored database keeps them only until each is connected again |
| The keys saved in the dashboard (`secrets/app-managed`) | Keys an owner pasted in **Settings** → **Connections**. They are files on the host, so no backup holds them: bring them with `scripts/setup export` and `import`, or paste them again |

The first four bring back the data. The dashboard itself is reinstalled with this guide.

*If it writes nothing* (three failed pastes, no answer, or Ctrl-C), the key is
discarded: destroy the copy you saved and run the command again. An existing
`BACKUP_AGE_RECIPIENT` is never changed. Details:
[Recovery kit](../configuration.md#recovery-kit-scriptssetup-kit) and
[What to keep, and where](upgrade-existing.md#what-to-keep-and-where).

### F. Start the stack

Downloads the images, creates the empty database, and starts the three services. The
`migrate` line is for a brand-new install only.

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml pull
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  run --rm --no-deps --entrypoint /bin/sh dashboard -c 'umask 077; exec /app/dashboard migrate'
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps
```

*You should see* `migrate` print `/data/dashboard.db: … migrations applied`, and the
last command list three services. `(healthy)` can take up to a minute to appear; run
the last command again if it says `starting`:

```text
SERVICE       STATUS
backup        Up …
cloudflared   Up …
dashboard     Up … (healthy)
```

On a Raspberry Pi, Docker prints "Your kernel does not support memory limit
capabilities" for each container. The containers run normally, but their memory
limits are not enforced.

**Check the first backup.** The backup service backs up at once and then on its
schedule (daily at 03:00 UTC by default; [backup schedule](../configuration.md#backup-schedule)),
but it logs nothing when a backup succeeds. To see one succeed, run one by hand
(a hand-run backup is kept for 48 hours on the daily schedule):

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml \
  run --rm --no-deps backup backup
```

*You should see* one line of letters and digits (the backup's ID) and no error.

**Check from another device** (a phone off your Wi-Fi is enough): open
`https://<your-hostname>`. *You should see* Cloudflare's sign-in page asking for an
email, not the dashboard.

*If something is wrong:*

| What you see | What to do |
| --- | --- |
| `dashboard` is not `healthy` | `docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 50 dashboard` and read the last error; a missing Discord secret means step B's `discord` command was skipped |
| The site shows a Cloudflare tunnel error | `… logs --tail 50 cloudflared`: the tunnel token is missing or wrong; run step D again |
| The manual backup prints 401 or 403 | The backup client ID or secret is wrong: rotate the token as in step C and paste the new values |
| The dashboard opens with no sign-in page | Stop it (`… down`) and run step D again: Access is not in front |

More symptoms: [Troubleshooting](troubleshooting.md).

### G. The first owner and notifications (`discord connect`)

Makes your Discord account the dashboard's first owner and chooses the Discord channel
that receives its notifications.

```sh
<install-dir>/scripts/setup discord connect
```

1. It prints one Discord link. You have 10 minutes to reach step 4 below, so have your
   email open. Open the link in a browser.
2. Sign in to Discord as yourself, pick the server and channel for dashboard
   notifications, and approve.
3. The browser goes to your dashboard's hostname. Cloudflare asks for your email and
   sends a code; use the email you gave with `--officers-email` in step D.
4. The dashboard shows a **setup code**. Paste it into the terminal. It is a secret:
   never send it to anyone.
5. The terminal shows which Discord account approved. Check it is yours and type `yes`.
6. It writes your Discord user ID as the first owner and the notification webhook, then
   prints a restart command. Run it. It looks like this:

   ```sh
   docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate dashboard backup
   ```

*You should see* the services recreated. Then open `https://<your-hostname>`, pass the
email code, and sign in with Discord.

On a new install the dashboard takes you, the first owner, straight to **Organization
setup** (from version 0.16.0). It runs once and has four steps:

1. **Organization:** its name, time zone and location.
2. **Teams:** add the teams your officers belong to. You need at least one. The
   built-in Design team does not count and cannot be renamed or removed.
3. **Review:** the install checklist (backups, notifications, Google). Nothing here
   blocks you. Choose **Finish setup**.
4. **Invite your first officers.** You can skip this and invite people later.

**Your sign-in email and the first pass of the sync.** The dashboard records the email
you passed Cloudflare with as your own school email, which is your sign-in email; you do
not type it. (An admin can later switch anyone but themself to their personal email with
**Use personal email for sign-in**.) When step D
wrote the sign-in sync's settings, the sync starts as a preview and adds nobody: the
**Review** step and **Settings** → **Sign-in list** say that it is waiting, show who it would add,
and have the button to start it. Only an owner, or an officer with **Approve sign-in changes**, can. Until you start it, an invitation
still saves, and the page says the invited person will not get a sign-in code yet.

Then you fill in your own profile. Until you finish step 3, nobody can be invited or
added. Everything you entered can be changed later in **Settings**, by owners and
officers with **Organization settings**. **Settings** → **Install steps** (`/settings#install-steps`) shows the install checklist again at any
time, with the command for each step that does not look done.

*If the link expired or you closed the page,* run the command again for a new link.
*If the terminal shows someone else's Discord account,* type anything but `yes` and
start again signed in to the right account.

### H. Check the whole install (`verify`)

Tests the finished install from the outside and the inside. It changes nothing and
asks for no Cloudflare token.

```sh
<install-dir>/scripts/setup verify
```

*You should see* a list of checks marked `ok`, and one marked `pending`:
**Access verification mode**, `report mode: switch to enforce after 24h with zero
refusals`. Setup turned Cloudflare Access verification on in report mode, which checks
every request but refuses none yet. The run ends with:

```text
No problem found; the pending items above are steps still to take.
```

**The install passes when every line is `ok` or `pending`, or when the only line that
is not is the one described next.** Anything else under **Needs your attention** is a
real finding: it says what was found, what was expected and what to do. Lines under
**For information** need nothing now. (For scripts: it exits 0 when no check is a
problem, including pending and for-information ones, 1 on a problem, 3 when something
could not be checked.)

- *A challenge on the agent paths,* if you left Bot Fight Mode on in step C.

After a day of normal use, finish the pending step: [Re-enable Access
verification](updating.md#re-enable-access-verification) from step 3, which lists any
refusals and switches to enforce. Once it is done, verify ends with `The install works
as the documentation describes.`

A run repeated within a minute may report "could not check", because its test
requests count against the dashboard's own rate limits. Run it again whenever
something changes, and about once a month: it warns 30 days before a service token
expires.

**Then finish:**

1. **Install the updater.** It lets this host pick up newly approved versions:

   ```sh
   <install-dir>/scripts/setup install-units --no-enable-updates
   systemctl start officer-dashboard-update.service
   journalctl -u officer-dashboard-update.service -n 20 --no-pager
   ```

   *You should see* "Finished officer-dashboard-update.service". Automatic updates stay
   off until you turn them on. How to update, by hand or automatically:
   [Update the dashboard](updating.md).
2. **Give the backup Worker the webhook.** Step D uploaded the Worker before step G
   wrote the webhook, so run `apply` once more:

   ```sh
   <install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token
   ```

   *You should see* the step "set the backup Worker's Discord webhook secret from
   secrets/backup/discord-webhook-url" in the plan. From then on the Worker alerts when
   a backup is read ([what alerts](../configuration.md#backups-encrypted-d1-snapshots)).
   Skip this if the install has no notification webhook (`secrets/backup/discord-webhook-url`
   does not exist); the plan step does not appear then.
3. **Delete the value files, now.** The Discord values and the dashboard's own
   Cloudflare token are stored where the dashboard reads them, so the copies can go.
   Delete setup's Cloudflare token as well, both in
   Cloudflare (**Manage account** → **Account API tokens**) and on the host. Keep the
   second token, `officer-dashboard access sync`, in Cloudflare: the dashboard uses it
   every day. If you ever need `preview` again, make a new setup token then:

   ```sh
   rm -r <values-dir>
   ```
4. **Do the [restore drill](upgrade-existing.md#monthly-restore-drill) once.** A backup
   you have never restored is a hope, not a backup.
5. **Connect Google services** from **Settings** → **Google accounts**, if you use them
   ([step 7](#7-sign-in-and-connect-services)).
6. If step D printed `missing` for the second token, the dashboard does not yet keep
   the officers' Cloudflare sign-in emails in step with its own officers list: create
   the token and run `apply` again
   ([Cloudflare setup, step 11](cloudflare.md#11-optional-let-the-dashboard-manage-officers)).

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
as the tag, without the screenshot folders. The check below needs the GitHub CLI (`gh`), signed in with
`gh auth login` as the same user; or verify the file on another computer, copy it over
and run only the `install`, `tar` and `cd` lines.
Replace `<version>` with the release number:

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

`sha256sum` only finds a damaged download. The GitHub CLI (`gh`) checks where it was
built, and nothing is unpacked if that fails; see
[Verify a download](../releases.md#verify-a-download).

Everything else in this guide is the same. The app updates the same way too: the
updater pulls the approved image and needs no git checkout. What differs is the
install directory's own files (Compose files, `scripts/setup`, `scripts/update`,
these docs): a package has no git history, so `git pull` and `git checkout <tag>`
do not work there. To refresh them, back up, then repeat the block above for the newer
package, verification included, with the same directory; your `.env`, `prod-image.env` and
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

1. On the recovery workstation, run `age-keygen -pq=false -o dashboard.agekey`
   (plain `age-keygen` on age 1.3 or older; see step 4 of the setup).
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
   Optionally, `npx wrangler secret put DISCORD_WEBHOOK_URL` with the backup service's
   webhook URL turns on the Worker's own alerts
   ([what alerts](../configuration.md#backups-encrypted-d1-snapshots)).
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

Open **Settings** → **Connections** as the owner to see integration status, and **Google accounts** to connect Google services.
Follow [Google setup](google.md) and
[Google Shared Drive setup](../deployment.md#file-storage-the-google-shared-drive-person-only-setup)
for invites, file uploads, and the second backup copy in Drive. Optional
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
revision, then publishes the digest that CI run recorded as `:prod`. Release
version tags alone do not approve a production image.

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
