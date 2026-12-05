# Real-world tests for `scripts/setup`

Until November 2026 everything in this list had only run against simulated Cloudflare
and simulated Discord. The run log below records the first real install; lines it
proved are marked `[x]`. Every line still marked `[ ]` is unproven on a real account.
Work through those on a **test** install first, then on the real one. See
[What setup has and has not been tested against](setup-testing.md) for what this
means for you.

Mark each line: `[ ]` not run, `[x]` passed, `[!]` failed (write what happened).

**Status of the code this list covers** (update as pull requests merge):

- Merged: #119 paths, #124 preview, #125 and #127 Cloudflare apply, #126 host
  files, #128 Discord, #129 backup Worker, database and backup sign-in, #130 access
  email, #131 export and import, #132 access sync, #133 recovery kit, #134
  `scripts/setup verify`, the setup-page steps and this documentation, #135 an owner
  take-over of leftover emails after a restore, #159 clear backup and update alerts and
  the restore tool on Windows, #160 `verify` recognises Access on the backup store,
  #162 backup Worker revision 3 and its alerts.

- Not merged yet (2026-12-01): setup provisions the sign-in sync and the Access
  verification settings; see "Setup provisions the sign-in sync" in section 6.

Keep this file up to date: add a line whenever a pull request's status lists
something under "Unproven until the first real run". Items added from a review say
which one, for example "(review of #129)".

## Run log: first real install (2026-11-30)

The first run on real accounts, following [Fresh install](fresh-install.md) step by
step. Host: Raspberry Pi (aarch64), Debian 13, Docker 29.10.1 (rootful), Compose
v5.8.0, buildx v0.39.1, Python 3.13.5. Image: commit `3d855f9` (#138), approved as
`:prod`. It is the real install, not a `--name-prefix` test install, so lines that
need a test prefix stay `[ ]`.

What the run found, in order. Each line says where the fix went.

1. **Step A failed before anything else:** "Cannot resolve
   ghcr.io/cseed-org/officer-dashboard:prod". No image had ever been approved (the
   **Approve production image** workflow had no runs) and root had no registry
   login. The guide listed both as prerequisite 4 of 4, behind two links into the
   manual steps. *Fixed in the guide:* "Before you start" is now six ordered steps,
   each with a check, and the image comes before step A with the commands inline.
2. **The newest commit on `main` could not be approved.** Three Dependabot merges had
   no CI run for the push, so the approval workflow would have refused them. The
   newest commit with a green push run was three commits back. *Fixed in the guide:*
   it now says how to find that commit. (#142 is about the missing CI runs.)
3. **The guide never said where a value goes before you run anything.** There was no
   example values folder, no command to create it, and the value files were named
   only inside steps B and C. *Fixed in the guide:* a table of every value file, what
   goes in it, where the value comes from and which step reads it.
4. **The registry login must be root's.** The guide said "the same OS identity"; a
   login as the ordinary user leaves `scripts/setup` (root) unable to pull. *Fixed in
   the guide.*
5. **`host` prints advice that belongs to the manual route.** Its `missing` lines say
   "pass --discord-client-id", "pass --owner-discord-id" and "give tunnel-token with
   `scripts/setup host --secret …`", and after writing it says to run
   `npx wrangler secret put BACKUP_BEARER_SECRET`. On the normal route none of that
   is done by hand: steps B (`discord`), D, E and G fill each one. *Fixed in the
   guide:* step B now says which later step fills each `missing` line and to ignore
   the wrangler line. *Still to fix in the setup program* (needs a new image): the
   messages themselves.
6. **The backup hostname is chosen silently.** `host` wrote
   `BACKUP_SINK_URL=https://backups.<domain>` without the guide having mentioned it.
   *Fixed in the guide:* named in "Before you start", item 2.
7. Value files made with `nano` under `sudo` came out mode 0644. `discord` would
   have warned; the folder is 0700, so nothing was exposed. The guide's `chmod 600`
   line now sits right under the `nano` line.

8. **The token permission names in step C did not match Cloudflare's token form.**
   Some account names showed as Legacy and several zone names were hard to find.
   Cloudflare's API reference (read 2026-11-30) lists, for each call setup makes, an
   older and a newer name that both work: "Cloudflare Tunnel" or "Cloudflare One
   Connector: cloudflared" (or "Cloudflare One Connectors"); "Access: Apps and
   Policies" or "Access: Apps" and "Access: Policies"; "Access: Organizations,
   Identity Providers, and Groups" or the three separate ones. The API reference
   says "Write" where the form says "Edit", and calls "Cache Rules" and "Config
   Rules" "Cache Settings" and "Config Settings". "Zero Trust Write" also covers
   every Access call but is far wider. *Fixed in the guide:* step C is now two
   tables with both names. The zone names could not be found at all at first: the
   form groups permissions into policies of type Account, User or Zone, and an
   Account policy lists only account permissions (a search for DNS there shows
   "Account DNS Settings", "DNS Firewall", "DNS View" and the Registrar entries).
   The token needs a second policy of type Zone; step C now says so. The setup
   program's own text ("Account: …, Zone: …" on one line) gives no hint of this.
   *Not yet confirmed on a real token:* which name the form
   shows today for each row, and whether attaching the Worker's hostname needs
   anything beyond Workers Scripts (the reference lists only that). *Still to fix in
   the setup program* (needs a new image): `ApplyPermissions` in
   `server/internal/setup/apply_cmd.go`, the names in the "token lacks …" messages
   (`cfprovision/apply.go`), `dashboard setup -h` and
   `docs/configuration.md` all carry the old list and should name both.
9. **First real `preview` (step C) ran and exited 0:** 8 ok, 17 create, 1 drift,
   1 unknowable, 1 manual, and no area reported as unreadable. The token was made
   with an Account policy and a Zone policy, using the names the form showed
   ("Cache Settings", "Config Settings", "Zone WAF Rules"); reads worked, writes
   are not proven until `apply`. It found the hand-made tunnel, route, DNS record,
   `dashboard-backups-host` service token and the backup Access application
   (named "backups", matched by hostname), and wants to create the D1 database and
   Worker. What the guide did not prepare the reader for:
   - **Launchpad cannot be left empty.** `apply` refuses to create an Access group
     without a member, so a club with nobody for Launchpad yet must still pass one
     `--launchpad-email`. Step D should say so.
   - **A service token made by hand has no secret on a new host.** The preview
     calls it `unknowable`; `apply` then asks for a rotation by hand and two files
     written by hand. The guide should say this before `apply`, with the commands.
   - **Global session duration** (`manual`) and **Bot Fight Mode** (`drift`) each
     need a by-hand change or an extra token permission and flag; the guide's
     step C mentions the flags but not that a typical account hits both.
   - The token file again came out 0644 (finding 7); the launcher warned.
10. **First real `apply` (step D) ran to the end: 15 steps, 18 writes, every step
    read back ok**, with `--officers-email` and `--launchpad-email` and the hostname
    typed at the prompt. Token names that proved enough for the writes: the Account
    list in step C plus, in a Zone policy, Zone Read, DNS Edit, "Zone WAF Rules"
    Edit, "Cache Settings" Edit, "Config Settings" Edit, Bot Management Read. So the
    first real `POST` to each of the three rule phases, the D1 create and migrations,
    the Worker upload, the tunnel-token fetch and the Worker custom domain all work.
    Checked afterwards, independently of the tool:
    - `preview` again: 24 ok, 0 create, 1 drift (Bot Fight Mode, left on by choice),
      4 unknowable, 0 manual.
    - From outside with no credentials: `https://<hostname>/` answers 302 to
      `<team>.cloudflareaccess.com`; `/api/ingest` 401; the backup hostname 403;
      `/mcp` and the discovery path 530 (bypass works, no connector running yet).
    - Backup hostname with the hand-pasted service token: reaches the Worker, which
      answers its own JSON 401 for the missing bearer; with a wrong secret Access
      itself answers an HTML 401. Service token secrets are no longer 64 hex
      characters (this one is 54 characters).
    - Secret files: `secrets` 0711, `tunnel-token` 65532 0400, `secrets/admin` 0700
      with both services files root 0400, backup and app files 10001 0400.
    Found on the way:
    - The plan's "People sign in to <hostname> today … everyone else is locked out"
      warning appears on a brand-new install where nobody can sign in (route and DNS
      exist, no connector). The guide should say to expect it.
    - Hand-written secret files came out root 0644; `apply` accepted them as "already
      on the host" without remarking on owner or mode. They were fixed by hand.
    - A zone with an existing rate limiting rule gets a `manual` item (tick "All
      rate limiting rules" on the skip rule) that only appears in the apply plan,
      not in `preview`.
    - Checked by eye by the operator: the cache rule reads **Bypass cache** (first
      confirmation that `cache: false` gives that on real Cloudflare). After ticking
      "All rate limiting rules" by hand, the rule read back from the API with
      `phases: ["http_ratelimit"]`.
11. **First real `kit` (step E), key made on the host and shown once: worked.**
    `BACKUP_AGE_RECIPIENT` was written to `backup.env`. Found on the way:
    - The operator read the long closing output ("Setup restarted nothing …") as a
      failure and pasted it into a chat to ask. That output prints the bearer and
      both service token secrets in full, so they were exposed. The guide's step E
      should say what a successful end looks like and that everything after "The rest
      of the recovery kit" is secret; the tool could end with one plain "Done" line.
    - Service token secrets now start `cfast_` (54 characters).
12. **Step F as written worked on the first try:** pull, `migrate` (43 migrations),
    `up -d`; dashboard healthy, cloudflared registered 4 connections. From outside:
    `/` still 302 to Access, `/mcp` 405 and the discovery path 200 JSON from the
    dashboard (no challenge, with Bot Fight Mode still on), `/api/ingest/…` 401,
    backup hostname 403. A manual `run --rm --no-deps backup backup` exited 0 and
    printed a snapshot id. The backup container logs nothing on a successful
    backup, so "the backup service backs up at once" cannot be seen in its log;
    the guide should give the manual command as the check. Docker on Raspberry Pi
    OS prints "Your kernel does not support memory limit capabilities" for every
    container; harmless, worth one line in the guide.

13. **First real `verify` (step H): 25 ok, 1 problem, exit 1. The problem is a false
    alarm.** "backup store without Access credentials: the request reached the Worker
    (HTTP 403)". Access did stop it: the reply carries `cf-access-domain` and
    `cf-access-aud`. But `verify` sends `Accept: application/json`, real Access then
    answers 403 with a JSON body, and `accessStopped()`
    (`server/internal/setup/verify/probes.go`) treats any JSON 401/403 as the Worker's
    own. The HTML form of the same Access page contains "challenge-platform", so
    `challenged()` would misread that one as a bot challenge. *Fixed in the setup
    program* (#160): Access is recognised by the `Cf-Access-Domain` / `Cf-Access-Aud`
    response headers; not yet rerun on a real host. Everything else passed with Bot
    Fight Mode still on, including the agent paths.
14. **`install-units --no-enable-updates`, then one manual start: worked.** Both units
    created, timer left disabled, `systemctl start officer-dashboard-update.service`
    finished in 3 seconds with nothing to do and printed nothing but systemd's three
    lines. A no-op and a successful update look almost the same in the journal; the
    new [Update the dashboard](updating.md) page says how to tell (the version).
15. **In the app, the first owner cannot finish onboarding on a new database.** The
    only team is Design, nobody may choose it for themselves, and nothing can create a
    team. Not a setup fault; fixed by the organization setup feature (separate pull
    request). Until that version is installed, a new install's owner is held on
    `/onboarding`.
16. **First real update, following [Update the dashboard](updating.md) exactly:
    worked.** 0.15.1 (`3d855f9`) to 0.16.0 (`314c9e8`), which carries the fix for
    finding 15. Approval in GitHub, then `systemctl start
    officer-dashboard-update.service`: 12 seconds, journal line "Production update
    succeeded", version changed, dashboard healthy, backup service back. Then
    `install-units --enable-updates`: timer enabled, its first run did nothing. The
    page said an update "can take a few minutes" and did not show the success line;
    both corrected. Not yet exercised on a real host: a failed update and its
    rollback, and going back to an older version.

Findings 9 to 12 are now in the guide (steps C to G rewritten 2026-11-30).

## Run log: 0.17.0 on the production host and the first restore drill (2026-12-01)

The same Raspberry Pi, now running 0.17.0 (`86b8600`), which the automatic updater
had installed that day: GitHub Actions run 46743355595 ("Approve production image" for
`86b8600`) completed at 21:30 UTC, and the owner received "Production update succeeded"
in Discord. Then a manual backup, `verify`, and a restore drill on a
separate Windows computer. Each line says where the fix went.

1. **A false "Backup operation failed" alert in Discord.** The host had restarted
   (the journal is not kept across restarts, so why is not recorded). The backup
   service treated its own shutdown as a failure, and the alert dropped the real
   error. *Fixed in the code* (#159): stopping the hourly loop now sends "Backups
   paused: the backup service is stopping …", and a real failure names the command
   and a safe reason. The update's success message named the image digest, which
   says nothing to a reader; it now names the version (#159).
2. **The [0.17.0 one-time step](updating.md#one-time-step-after-updating-to-0170-host-folders-for-saved-keys)
   as written: worked.** `git pull`, then `host --yes` created `secrets/app-managed`
   and `secrets/app/token-sealing-key` and left everything else `exists`. The
   dashboard was recreated and came back healthy on the same version.
3. **`install-units --no-enable-updates` left the units unchanged and the timer on,**
   as the guide says, but printed "Automatic updates stay off" although they were on.
   *Still to fix in the setup program:* the message.
4. **Manual backup** (`run --rm --no-deps backup backup`): exit 0, printed one
   snapshot ID.
5. **`verify`: 27 ok, 1 problem, exit 1.** The problem was the false alarm of the
   first run's finding 13; fixed in #160.
6. **Docker warns that the kernel has no memory cgroup,** so the compose memory limits
   are ignored (`cgroup_enable=memory` is not set). Not changed on the host. *Fixed in
   the guide:* step F and [Configuration](../configuration.md) now say the limits are
   not enforced there.
7. **[Restore drill](upgrade-existing.md#monthly-restore-drill) from a separate Windows
   recovery computer: passed,** with two bugs worked around in a local copy of the
   restore tool. age 1.4.0, Python 3.14. The saved key's public half matched
   `BACKUP_AGE_RECIPIENT`. The latest hourly snapshot (2026-12-01 23:00 UTC, one of
   36 in the store): `sha256 verified; integrity ok`, `PRAGMA integrity_check = ok`,
   tables `users`, `subteams`, `officer_subteams` and `owner_access_emails` present
   (81 tables), 2 seconds. The restored copy and the copied credentials were deleted
   afterwards; nothing was written to the host. The bugs, both *fixed in the code*
   (#159):
   - The restore tool sent no User-Agent, so Cloudflare refused the documented
     restore with `403 error code: 1010`.
   - `backup.py` imported `fcntl`, so the restore tool could not start on Windows.
8. age 1.4 prints a notice that X25519 backups could be read by a future quantum
   computer. Informational; nothing changed.

## 0. Before you start

- [ ] Use a **test** install: a spare hostname for the dashboard and one for the
  backup, both under your existing domain, and run every command with
  `--name-prefix` so each resource gets a test name. The real install is not
  touched.
- [ ] Create a Cloudflare API token limited to this one account and this one zone,
  with the permissions [Fresh install, step C](fresh-install.md#c-preview-cloudflare-preview)
  lists. Give it a short expiry.
  Never paste it into chat; use a file.
- [ ] Note the zone's current state so you can compare afterwards: the number of
  custom firewall rules (the Free plan allows 5), cache rules, configuration
  rules, whether Bot Fight Mode is on, and the list of Access applications,
  groups and service tokens.
- [ ] The tool never deletes. Keep the list of everything each run prints as
  created: you remove the test resources by hand in the Cloudflare dashboard
  afterwards (section 9).
- [ ] Do **not** start cloudflared for any hostname until the run says Access is
  in place for it.

## 1. Host and launcher (real Linux host, real Docker, real image)

- [x] `scripts/setup host --dry-run` prints a plan and changes nothing (check the
  file times before and after).
- [x] `scripts/setup host --yes` writes `.env`, `dashboard.env`, `backup.env` and
  the secret directories. Check owners and modes:
  `secrets/app/*` owner 10001, mode 0400; `secrets/backup/*` owner 10001, mode
  0400; `secrets/tunnel-token` (later) owner 65532, mode 0400.
- [x] Run `host --yes` a second time: it reports nothing to do, and no file's
  content, mode, owner or modified time changes.
- [ ] Run from a directory that is not `/opt/officer-dashboard`, and from a path
  with a space in its name.
- [x] `prod-image.env` is written once and never replaced on a later run.
- [ ] `scripts/setup install-units` renders the systemd units for the real path;
  `systemd-analyze verify` accepts them; the update timer is **not** enabled
  unless you asked for it.
- [ ] On a host with rootless Docker, user-namespace remapping or SELinux
  enforcing (if you have one): the launcher refuses with a clear message.
- [ ] A second install on the same host: the tool stops and asks you to pass a
  project name and subnet; it never picks them itself.

## 2. Preview (reads only)

- [ ] `scripts/setup preview` on the test hostname lists everything as `create`
  and sends no change (compare the account before and after).
- [ ] `scripts/setup preview` on the **real** hostname: read every line. Expected
  from the earlier read-only check: the tunnel route and DNS record exist, no
  Access applications, no groups, no one-time PIN, Bot Fight Mode on, none of the
  three rules, the backup Worker and database present.
- [ ] A token missing one permission: the message names the permission.
- [ ] An invalid token: a clear message, nothing else attempted.
- [ ] Every `drift` and `unknowable` line on the real account says what was
  found, what was expected and what to do, and no first step deletes or replaces
  anything (PR 9). Write down any line that does not.

## 3. Cloudflare apply: tunnel, DNS, Access, rules (#125, #127)

None of these create calls has ever run on real Cloudflare.

- [ ] Without `--yes` and without typing the hostname: nothing is written.
- [ ] The plan shown before confirming is exactly what gets created.
- [ ] The one-time PIN sign-in method is created.
- [ ] The Access groups (Officers, Launchpad) are created with the emails given.
- [ ] The three Access applications and their policies are created, and they
  exist **before** the tunnel route and DNS record appear.
- [ ] The `officer-dashboard services` service token is created; its client ID and
  secret are in `secrets/admin/` (owner root, mode 0400) and appear nowhere in the
  terminal output.
- [ ] The tunnel is created; its token is in `secrets/tunnel-token`; other ingress
  rules on an existing tunnel and its catch-all rule are untouched.
- [ ] The DNS record for the hostname is created.
- [ ] Firewall skip rule: created, first in its phase, limited to the test
  hostname; the zone's other rules are untouched; the Free plan's 5-rule limit is
  checked before anything is written.
- [ ] Cache rule: created. **Look at it in the dashboard**: it must show
  "Bypass cache" for the hostname (this setting was an educated guess).
- [ ] Configuration rule: created and limited to the hostname.
- [ ] Session length: the application shows 1 month. **Look at it**: the tool
  sends 730 hours and assumes Cloudflare shows that as "1 month".
- [ ] The global session length is **not** changed unless you passed
  `--allow-org-session-write`.
- [ ] Bot Fight Mode is left alone and printed as a manual step unless you passed
  `--allow-bot-fight-mode-off`. Note: an account-level API token may not be able to
  read or change Bot Fight Mode at all; write down what the tool says.
- [ ] Every created item is read back as `ok`, and a preview straight after reports
  nothing left to create.
- [ ] Run apply a second time: nothing is created twice (count tunnels,
  applications, policies, groups, tokens, records, rules).
- [ ] Interrupt a run with Ctrl-C partway, then run again: no duplicate, no lost
  secret; if a secret was lost the tool says to rotate it.
- [ ] Put a file where a secret would go, then apply: the old file is not
  replaced, the new value is saved beside it, the run stops and tells you which one
  Cloudflare now holds.
- [ ] Change something by hand in Cloudflare (for example a policy), then
  preview: it is reported as different, with what to do, and apply does not change
  it.
- [ ] After apply, open the test hostname in a private window: Cloudflare asks for
  an email, sends a code only to an allowed email, and only then shows the
  dashboard's Discord sign-in.
- [ ] An email that is not on the list gets no code.

## 4. Backup: database, Worker, backup sign-in, hostname (#129)

None of these calls has ever run on real Cloudflare. The Worker upload is the least
certain of all.

On the **test** prefix (fresh):

- [ ] The backup database is created.
- [ ] Its tables, the storage-limit trigger and the migration record are created;
  `wrangler d1 migrations apply` afterwards finds nothing to do.
- [ ] The Worker is uploaded and answers 401 without the secret.
- [ ] workers.dev and preview URLs are switched off right after the upload (check
  the Worker's settings page).
- [ ] The backup Access application and the `dashboard-backups-host` token are
  created **before** the backup hostname is attached.
- [ ] The backup hostname is attached to the Worker.
- [ ] `backup.env` gets the sink URL; `BACKUP_AGE_RECIPIENT` is **not** written and
  the tool says backups stay off until it is set.
- [ ] The backup secret appears in exactly one place (the Worker) and never in the
  terminal output.
- [ ] Each create call is accepted as sent: the D1 create, the migration query, the
  multipart Worker upload, the workers.dev switch-off and the custom-domain PUT
  (review of #129).
- [ ] D1 returns each table's definition (`sqlite_master.sql`) as SQLite stores
  it, so the preview shows the backup tables as `ok`, not "could not read the
  definition" (review of #129).
- [ ] Before the first upload, Cloudflare answers the missing Worker's settings
  with 404 and code 10007. If it does not, setup refuses to upload and says to
  deploy the Worker by hand: write down what it printed (review of #129).

On the **real** account (existing backups):

- [ ] Preview and apply report the existing database as fine and write
  **nothing** to it. Expected: it is already set up. If the tool says it "could not
  read the definition", write down exactly what it printed.
- [ ] The existing Worker is **not** uploaded again. Its version is reported as
  unknown (it was deployed with Wrangler), with a step.
- [ ] The existing backups are still listed and a restore drill still works after
  the run.
- [ ] After the image update, the backup service sends **no** "Worker is older"
  alert.
- [ ] An hourly backup still runs and is not delayed.

Different-format checks (on the test prefix):

- [ ] Change a table by hand, then preview: reported as different, both
  definitions shown, the first step offered changes nothing, and any delete step
  says it is permanent and how to check first.
- [ ] Point the Worker at another database by hand, then preview: reported, and
  the advice says where the existing backups live.
- [ ] A healthy install ends with **no** "Needs your attention" section.

## 5. Discord (#128)

Nothing here has run against real Discord.

- [ ] `scripts/setup discord`: a correct client ID and secret are accepted (passed
  2026-11-30, with a bot token); a wrong secret is refused and nothing is written
  (not tried yet).
- [ ] A bot token from a different application is refused.
- [x] With a bot token, the tool says whether the redirect address
  `<APP_URL>/auth/callback` is registered in the Discord application.
- [ ] The values typed are never shown on screen or left in a file other than the
  documented secret files.
- [ ] `scripts/setup discord connect` prints one link. Approving it in a browser
  shows a page with a setup code, once.
- [ ] **Does one approval give both** the owner's Discord account and the webhook?
  This is undocumented. If not, the tool should print a second link for the
  webhook alone. Write down which happened.
- [ ] The tool shows the Discord account (ID first) and writes the owner only after
  you type `yes`. Typing anything else writes no owner.
- [ ] Paste the code together with an extra line saying `yes`: the owner question
  must still wait for you to type.
- [ ] Reload the code page: it shows a sign-in error, not the code again.
- [ ] Wait more than 10 minutes before approving: the link no longer works and the
  tool prints a new one.
- [ ] Restart the dashboard, then open an earlier link: it no longer works.
- [ ] A normal Discord sign-in to the dashboard still works exactly as before, for
  an officer and for the owner.
- [ ] Change the `state` in a normal sign-in link to start with `setup.`: you land
  on the sign-in error page, and no code is shown.
- [ ] After the restart the tool asks for, the owner account is the one you
  confirmed, and a test alert arrives in the chosen Discord channel.
- [ ] The bot invite link adds the bot with no permissions, and the bot can send a
  direct message.

## 6. Access email and access sync (#130 and #132, merged)

Access email (merged):

- [ ] After the update, the dashboard starts and existing officers, invites and
  sessions are unaffected.
- [ ] Someone with **Edit officers** can set the email for an officer; cannot for
  themselves or for an owner; owners can as documented.
- [ ] An officer cannot see anyone's access email anywhere (officers list,
  profile, search, export) and neither can a connected AI agent.
- [ ] Re-inviting someone with the email field left empty keeps their email.
- [ ] With no sync configured, nothing changes in Cloudflare.

Access sync (#132; it will not have run on real Cloudflare before you turn it on;
keep it paused until each step passes):

- [ ] With no settings, the dashboard makes no Cloudflare call at all.
- [ ] Create the dashboard's own group, add it to the site policy, create the
  token with only the two permissions listed in the docs.
- [ ] The first pass after switch-on is a preview that an owner must start.
- [ ] Invite someone with an email: the email appears in the dashboard's group
  within a few seconds; the Officers group is untouched.
- [ ] Turn an officer off: the email leaves the group, and their Cloudflare
  session ends. **Does the narrow "revoke" permission work?** If not, the tool
  should skip it and show a warning. Write down which happened.
- [ ] Remove someone by hand in Cloudflare: the dashboard flags it and does
  **not** add them back.
- [ ] Add an email by hand to the Officers group: the dashboard never touches it.
- [ ] Turn off more than three people at once: the change is held for someone with
  **Approve sign-in changes** to approve.
- [ ] Stop the dashboard's access to Cloudflare (wrong token): turning someone off
  still locks them out of the dashboard at once, and the page shows the Cloudflare
  part as waiting.
- [ ] Pause and resume from the Officers page (owner only).
- [ ] Restore an older database backup on a test install: nobody is removed or
  re-added without an owner approving. Check what the Officers page shows for
  anyone left in the group.
- [ ] Run `dashboard access-sync check` and write down what it says about ending
  sessions, with and without the broader permission.
- [ ] Watch the first write: does Cloudflare accept it, and does the dashboard's
  read-back check pass? If not it should pause with a warning, not retry.
- [ ] Does Cloudflare let you save the dashboard's group empty? If not, put your own
  email in it; the dashboard leaves it alone.
- [ ] Clear or change four officers' emails at once: held for **Approve sign-in changes**.
- [ ] Let an invite with an email expire: its email leaves within the hour, with no
  hold.
- [ ] Edit the group by hand in Cloudflare: the next removal is held.
- [ ] Revoke the token in Cloudflare: an alert, and recovery after replacing the file.
- [ ] Point the settings at the Officers group by mistake on a test copy: it must
  refuse to start.
- [ ] The "Access sync" step in Settings → Advanced → Install steps (also the "Access sign-in sync" row under Cloudflare connectors) and `scripts/setup verify` show the same
  state as the Cloudflare access panel in Settings → Advanced → Cloudflare connectors: off, waiting for an owner,
  running, paused or held (#134).
- [ ] Cloudflare accepts the group written back with every field it returned
  (`id`, `created_at`, `updated_at` included), and keeps fields the sync does not
  send. If it refuses or drops one, the sync must pause with nothing written
  (#132).
- [ ] Whether the group answer includes `updated_at` (the sync does not depend on
  it; note what it shows) (#132).
- [ ] Which permission `revoke_user` accepts, and what it answers for an email that
  has no session (#132).
- [ ] Which token-verify call answers for the sync's token (account first, then
  user): the expiry warning depends on it (#132).
- [ ] Whether Cloudflare rewrites a rule the sync added (case, key order). A
  missing or changed address must pause the sync (#132).

Owner take-over of emails the dashboard has no record of (this PR; test on a
test install, with the sync paused until each step passes, and with a test email
you control in place of anyone real):

- [ ] Restore an older database on the test install so an email is in the group
  with no record, turn that person off, and resume: the Officers page lists the
  email under **Take over emails the dashboard has no record of**, as a turned-off
  account's, with "Would be removed at the next pass".
- [ ] As someone with **Approve sign-in changes** who isn't an owner, the list
  shows with no tick boxes and no buttons.
- [ ] As an owner, take that one email over. Before typing the phrase, the
  confirmation names it as removed at the next pass because it matches no active
  officer, and says the removal is held (the restore changed the group behind the
  dashboard's back). Nothing changes in Cloudflare when you confirm: check the
  group.
- [ ] The next pass holds the removal; **Approve these changes**; the pass after
  removes the email from the group and (with the session permission) ends the
  session. The audit log has `access.taken_over` with your name, and owners got one
  alert with no email in it.
- [ ] Take over an email an active officer holds (added by hand in Cloudflare):
  it stays in the group, and turning that officer off later removes it as for any
  officer (after an approval, since the hand edit changed the group).
- [ ] Take over an email, then press **Release** before approving: it is back under
  "not recorded" and the next pass removes nothing. After a removal, the panel says
  to give access back with the sign-in email or an invite, and Release is gone.
- [ ] Take over four emails that match no one at once: the confirmation says the
  removal will be held, and it is, until someone with **Approve sign-in changes** approves.
- [ ] Wait more than 15 minutes with no pass, then press **Review take-over**: it is
  refused as stale, and a fresh read follows within a minute.
- [ ] Pause the sync: the take-over is refused, and says why.
- [ ] Open the list, then turn someone in it on or off in another tab: confirming
  the take-over is refused as changed.
- [ ] The `Officers` and `Launchpad` groups are unchanged throughout, and a
  non-email rule you added to the dashboard's group (on a test copy) is never
  offered for take-over.
- [ ] Take over an active officer's email, remove it by hand in Cloudflare, then
  press Release. It is refused, and the next pass marks it removed by hand and does
  **not** put it back.
- [ ] Turn someone off and let the pass remove them. The take-over list does not
  offer their email afterwards.
- [ ] Take over **your own owner email** after a restore. The dialog says it is never
  removed. Turn nothing off; it stays through several passes.
- [ ] How Cloudflare stores an email rule added by hand in the dashboard UI (case,
  key order, extra fields). Does a hand-added address show as a take-over
  candidate, or is it opaque (the safe outcome)?
- [ ] With a pending 24-hour hold, the Officers page loads and **Approve these
  changes** works.
- [ ] An unattended update with a taken-over row present, then a forced rollback to
  the previous image. The previous image runs, treats the row as an ordinary added
  email, and the take-over section is simply absent. Update again: the row shows as
  taken over.
- [ ] A taken-over removal ends the person's Cloudflare session (with the revoke
  permission), and the `access.removed` audit row says `takenOver`.
- [ ] With real Cloudflare latency, how soon after a `stale` refusal a fresh read
  lands, and a second **Review take-over** succeeds.
- [ ] Take over one email, then check the Officers page and the Cloudflare access
  panel in Settings → Advanced → Cloudflare connectors still load, for someone with **Approve sign-in changes** and for an owner.
- [ ] A take-over held only by the 24-hour rule goes on its own once 24 hours have
  passed since the earlier removal, with no approval, as the dialog says.
- [ ] The Release window that remains: Release reads the group, then forgets the
  record. A hand removal made in the instant between that read and the forget is not
  seen, and the next pass adds the email back (Cloudflare offers no conditional
  request to close this). Remove by hand **after** releasing, or turn the person off.

Setup provisions the sign-in sync (added 2026-12-01). **None of this is proven on a
real account yet:** it has only run against the simulated Cloudflare API. Try it on a
test install (`--name-prefix`) before the real one, and keep your own email in the
hand-typed Officers group throughout.

- [ ] Cloudflare accepts the new group with its placeholder member
  `nobody@officer-dashboard.invalid` (an address under `.invalid`, which cannot
  receive mail). If it refuses that address, note the error: setup then needs another
  placeholder.
- [ ] The group's ID comes back as a UUID and the account ID as 32 hex characters,
  the shapes the dashboard requires before it starts the sync.
- [ ] New install: the Officer Dashboard policy is created with three groups
  (Officers, Launchpad, the sign-in group) and reads back `ok`.
- [ ] Existing install: `preview` shows exactly two `create` lines (the group, and
  **Sign-in group in the policy**), and `apply` sends exactly one `POST …/access/groups`
  and one `PUT …/access/policies/<id>`.
- [ ] That `PUT` keeps every other field of the policy: name, decision, the existing
  includes in their order, exclude and require rules, session duration, approval
  settings. Setup sends back every field the API reference lists as writable and
  compares the policy before and after; whether Cloudflare resets a field the
  reference does not list has not been seen. If a restore record
  (`cloudflare-restore-access-policy-…json`) appears, record which field changed.
- [ ] Cloudflare's list of reusable policies returns `app_count`, and it is 1 for a
  policy only the Officer Dashboard application uses. (With another number, or
  without the field, setup leaves the policy alone and prints the manual step.)
- [ ] A policy that belongs to the application alone (made in the dashboard before
  reusable policies) is updated on `…/access/apps/<app>/policies/<id>`.
- [ ] A second `apply` sends no write and changes no byte of `dashboard.env`.
- [ ] The re-read just before the policy write (review of #151): an edit made in the
  Cloudflare dashboard while `apply` waits at its confirmation question is caught, and
  nothing is sent. The remaining window (between that re-read and the write) is not closed.
- [ ] The narrow token (**Account** → **Access: Groups** → **Edit** only) is enough:
  `dashboard access-sync check` in the container reads the group, and the first
  approved pass adds an email.
- [ ] The token file is `secrets/app/cloudflare-access-sync-token`, owner
  `10001:10001`, mode `0400`, and the token appears nowhere in the terminal, the
  journal or `docker logs`.
- [ ] Giving setup's own token, or the analytics token, as
  `--access-sync-token-file` is refused before anything is read or written.
- [ ] Access verification on a live install: after `apply` writes
  `CLOUDFLARE_ACCESS_TEAM_DOMAIN`, `CLOUDFLARE_ACCESS_AUD` and
  `CLOUDFLARE_ACCESS_SERVICE_AUD` and the dashboard restarts, pages still load through
  the hostname, `scripts/setup verify` still passes (agent paths, service token),
  the container stays healthy, and a request that does not come through Cloudflare
  gets 401. This was off on the one real install until now.
- [ ] Report mode on a live install: with `CLOUDFLARE_ACCESS_MODE=report`, a request that
  does not come through Cloudflare still loads (with a session) and logs
  `Cloudflare Access assertion refused ... mode=report`; a day of normal use logs no
  refusal from real browser, agent and service traffic before switching to `enforce`.
- [ ] The audience tags setup reads from the applications list (`aud`) are the ones in
  the assertion Cloudflare sends.
- [ ] After the sync is started, how the placeholder shows on the Officers page
  (**Still in the group, not managed by the dashboard**) and whether its alert
  repeats after each restart.
- [ ] `scripts/setup verify` reports both sets of settings and the token file as ok.

The sign-in email is the school email unless an admin ticks "Use personal email for
sign-in" (added 2026-12-01, amendment to the same pull request). **Not proven on a real
account yet:** only the Go tests and the simulated Cloudflare API have run it.

- [ ] On the real install, the update's migration gives each person who had typed a
  school email in their profile that address as their sign-in email, and lists anyone
  it could not (another person has it) at the top of the Officers page.
- [ ] The owner's first sign-in after the update: with no school email on record, the
  address Cloudflare sent the code to becomes their school email (the read-only field
  in organization setup step 1 and the Officers drawer show it).
- [ ] An officer who signs in to Cloudflare with their personal email is switched to
  it (the drawer then says "Signs in with their personal email"), and the sync puts that
  address in the group and takes the school email out.
- [ ] Ticking and unticking "Use personal email for sign-in" moves the address in the
  Cloudflare group within one pass, and the removed address's Cloudflare session ends.

## 7. Export and import (#131, merged)

- [ ] Export writes one encrypted file, mode 0600, and shows a generated passphrase
  once.
- [ ] The file does not contain the database or the backup encryption key.
- [ ] Import on a second machine recreates every settings and secret file with the
  same content, owner and mode.
- [ ] Import refuses to write the tunnel token until you confirm the old host is
  stopped.
- [ ] Import over an existing install replaces nothing.
- [ ] A wrong passphrase or a damaged file is refused with nothing written.
- [ ] After restoring the database on the new host: sign-in works and the Google
  connections still work.
- [ ] Delete the bundle afterwards.
- [ ] Export on a host whose Docker logs to journald: neither `docker logs` nor the
  journal shows the passphrase.
- [ ] Move between two real hosts at the **same** install path and at a
  **different** one. The old-host question appears each time.
- [ ] Compare the SHA-256 import prints with the one export printed.
- [ ] Step 1 of the move guide while an automatic update is running: it must stop
  and say an update is running.
- [ ] Make the final backup fail on purpose: step 1 must stop, not carry on.
- [ ] The database copy step against the real image and volume; interrupt it once
  and run it again.
- [ ] In Cloudflare, look at the tunnel's connectors with the old host stopped, then
  refresh the tunnel token: is an old connector dropped?
- [ ] Leave the old host's update timer on, approve a release, and watch whether the
  old host restarts. Then repeat following step 1.
- [ ] Kill the import container partway, run import again: it completes and lists
  any leftover temporary files.
- [ ] On the smallest host you support, time how long import takes to open the
  bundle.
- [ ] Step 1 on a host whose installed release is older than export: it stops
  before anything is turned off.
- [ ] A hard link inside `secrets/` to a file named `cloudflare-setup-token…` is
  left out of the bundle and listed as left out (#134, review H-1 of #131).
- [ ] A real `docker run` of `scripts/setup export` and `import --dry-run` with a
  built image, on a test host (the launcher tests fake Docker) (#131).
- [ ] The runbook's database copy command
  (`compose run … cp /restore/dashboard.db /data/dashboard.db`) against a real
  image and volume (#131).
- [ ] The Cloudflare dashboard's wording for a tunnel's connectors matches what the
  import tells you to check (#131).
- [ ] Importing a missing file into an existing directory changes only that
  directory's modified time; files already there keep theirs (#131).

## 8. Recovery kit (#133) and verify (PR 9)

- [ ] The backup encryption key is shown once and backups do not start until you
  confirm you saved it.
- [ ] Run the kit over SSH on a real host through the real image. Save the key by
  triple-click into a file on your own computer, paste it back from that file, then
  decrypt a real backup made afterwards with it (`scripts/restore-from-d1`).
- [ ] Repeat the copy and paste-back from Windows Terminal, PuTTY and macOS
  Terminal, in a wide (80-column) and a narrow (60-column) window. Note what a
  double-click and a triple-click select.
- [ ] Paste the key back in a terminal that uses bracketed paste: the kit reads
  it as the key (review of #133, N2-1).
- [ ] Paste a wrong line once, then the right one: the second try writes the
  recipient with the same key, and three wrong tries discard it (review of #133,
  N2-2).
- [ ] At "Press Enter once it is saved", type or paste something: it is not shown
  (review of #133, N2-6).
- [ ] Inside tmux or screen, or with SSH logging on: is the warning shown before
  the key, and is the key still in history after the clear?
- [ ] Drop the SSH connection while the key is on screen, and while the key is
  asked for: does the container stop (`docker ps`), and is anything written?
- [ ] The make-the-key-on-your-own-computer route (`--age-recipient`) from a
  Windows computer (PowerShell, then Git Bash) and from a Mac, including the paste
  with Ctrl-Z.
- [ ] Run the kit twice at once, in two SSH sessions on the same host (review of
  #133).
- [ ] During and after a run, look at `docker logs`, `docker inspect` and `docker
  events`, the journal and `auth.log`: no key, no secret (review of #133).
- [ ] On Ubuntu (apport, `fs.suid_dumpable=2`), send `kill -SEGV` to the kit
  process while the key is shown: no core appears in apport or `coredumpctl`
  (review of #133).
- [ ] On a host with swap on, the swap warning shows; with swap off, it does not
  (review of #133).
- [ ] Decline the kit, start the stack, and read the hourly alert. Then run the kit
  and check backups start at the next `docker compose up -d`.
- [ ] On an install whose backup key was written by hand in an unusual way
  (commented out, with a colon, in a file saved by a Windows editor with a byte
  order mark): the kit must refuse or adopt, never make a new key.
- [ ] After apply, the kit shows the service tokens' expiry dates, also on a
  `--name-prefix` install (review of #133).
- [ ] On an existing install the key is never regenerated.
- [x] A restore from a backup made after setup works using only what the recovery
  kit told you to save (2026-12-01, from a Windows computer, with the two restore-tool
  bugs since fixed in #159 worked around).
- [ ] `scripts/setup verify` passes (exit 0, no "Needs your attention") on a
  healthy install, and names the problem on a broken one: stop cloudflared, then
  the backup service, then change a secret file's mode, one at a time (PR 9).
- [ ] `scripts/setup verify`: an unauthenticated request to the dashboard and to
  the backup hostname is stopped by real Access, and the backup Worker answers 401
  with Access credentials but no bearer (PR 9).
- [ ] `scripts/setup verify` reads the real `docker compose ps --format json`
  output of your Compose version (PR 9).
- [ ] Settings → Advanced → Install steps lists each step, and "Backups" turns to
  "looks done" after the first hourly backup (PR 9).
- [ ] Run `verify` with Bot Fight Mode **on** and Access missing on a test hostname:
  "the site without signing in" must say a Cloudflare challenge, not Access
  (review of #134, N-1).
- [ ] Run `verify` three times within a minute: a rate-limited mcp-check line reads
  "could not check", not "problem" (review of #134, F-2).
- [ ] Run `verify` on an install made by hand, with no `setup-state.json`: it exits
  3, the tokens read "could not check", and nothing tells you to "fix" a healthy
  file (review of #134).
- [ ] Run `verify` after an interrupted `docker compose run … backup` left a one-off
  container: the services still read `ok` (review of #134, N-2).
- [ ] Read the verify container's Docker log (`docker logs` before it is removed, or
  the json-file log): no secret (review of #134).
- [ ] With the test install's `BACKUP_SINK_URL` pointed by mistake at the real
  Worker, run verify: its first step must be to check `BACKUP_SINK_URL`, and it must
  not lead you to replace the real Worker's secret (review of #134, F-3).
- [ ] Settings → Advanced → Install steps before the kit has run: "Backups" names `scripts/setup kit`. After
  the first backup it reads "looks done"; after the backup service is stopped for
  over 3 hours it reads "to do" (review of #134, F-6).
- [ ] Roll back to the previous image with `.backup-status.json` in the volume: the
  dashboard and the backup service start normally (review of #134).
- [ ] Open Settings → Advanced as an officer without **Manage connections**: no install checks show. Load it
  with the browser's network panel open: no request to Cloudflare or Discord
  (review of #134).
- [ ] On the real install (live officers, no Access yet): list every officer in
  `--officers-email`, and give the bots the services token right after `apply`.
  Check that a bot call and an officer sign-in both still work (review of #134,
  F-7).
- [ ] `apply` exits 3 and says "Do not start the stack yet" when an Access
  application differs (review of #134, F-1).

## 9. Clean up the test install (by hand, in the Cloudflare dashboard)

The tool never deletes. Remove, in this order, everything the test runs printed as
created (all carry the test prefix):

- [ ] The custom domain on the test backup Worker, then the test Worker.
- [ ] The test backup database (it holds no real backups).
- [ ] The test DNS records and the test tunnel.
- [ ] The test Access applications, policies, service tokens and groups.
- [ ] The three test rules (firewall, cache, configuration).
- [ ] The Cloudflare API token used for the tests.
- [ ] The test webhooks in Discord (channel settings, Integrations).
- [ ] Leave the one-time PIN sign-in method: the real install needs it.
- [ ] Confirm the real install's resources are all still there and the real
  dashboard still works.

## 10. Then the real install

- [ ] Run preview first and read every line.
- [ ] Apply; confirm Access is in place on the dashboard hostname.
- [ ] Only then start cloudflared.
- [ ] Delete the read-only Cloudflare token from the first research step (Manage
  account, Account API tokens), if it still exists.
- [ ] Run `scripts/setup verify` and keep its output.
