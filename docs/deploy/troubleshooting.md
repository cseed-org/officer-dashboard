# Troubleshooting

Run host commands from `server/deploy` using the same OS user used for registry
login. Every production Compose command needs both environment files:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml ps
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --tail 50 dashboard backup cloudflared
```

Keep credentials out of shared logs. Start with [Fresh install](fresh-install.md)
for setup or [Updates and recovery](upgrade-existing.md) for a failed update.

## Image download or configuration fails

| You see | What to check |
| --- | --- |
| `denied` or `unauthorized` when pulling | Package Read access, token expiry, SSO authorization, and the OS user's Docker credential store. Repeat [registry login](fresh-install.md#sign-in-to-the-private-image-registry). |
| `manifest unknown` or `not found` | The approved digest in `prod-image.env`. A source checkout or release tag alone does not approve production deployment. |
| `no matching manifest for linux/arm/v7` | Use a 64-bit OS. `uname -m` should report `aarch64` or `x86_64`. |
| The dashboard container does not start because `secrets/app-managed` is missing | Run `<install-dir>/scripts/setup host --yes`, then recreate the dashboard. |
| Missing `DASHBOARD_IMAGE`, `APP_URL`, or `TUNNEL_TOKEN_FILE` | Check [deployment files](fresh-install.md#5-prepare-the-deployment-files) and pass both env files. |
| Docker socket permission denied | Use the intended deployment OS user and verify its Docker access. |
| `Pool overlaps` | Set `TUNNEL_NET` in `.env` to an unused private network prefix. |

## The dashboard does not start

| You see | What to do |
| --- | --- |
| `Database missing` | For a brand-new installation, run the explicit [initialization](fresh-install.md#6-initialize-and-start). For existing data, restore a verified database off-host and [put it on the host](backups.md#put-a-restored-database-on-the-host); do not initialize an empty replacement. |
| Invalid public URL or forwarded host mismatch | Use the same public HTTPS hostname for `APP_URL` and the tunnel route. |
| Invalid bootstrap Discord ID | Copy the owner's 17–20 digit user ID again; see [Discord setup](fresh-install.md#3-create-the-discord-app). |
| Missing, empty, or unreadable secret file | Check the path, ownership, mode, and mount. App/backup files use UID 10001; the tunnel token uses UID 65532. Do not set both a direct secret and its `_FILE` variant. |
| Migration or health failure during an update | Keep logs, the previous pin, and checkpoint. Follow [interrupted update recovery](upgrade-existing.md#interrupted-update-recovery). |
| The journal says the approved image "failed to update … times in a row" | Fix the cause, then wait for the next try or run `scripts/update --retry`. See [when an update fails](updating.md#6-when-an-update-fails). |
| `update-recovery-required.json` blocks updates | Complete recovery before removing the marker. `--retry` does not override it. |

## The site does not open

| You see | What to check |
| --- | --- |
| Tunnel disconnected | Inspect `cloudflared` logs, the tunnel-token file, and outbound network access. The tunnel service waits for dashboard health. |
| Tunnel connected but origin unavailable | The dashboard must be healthy and the tunnel service URL must be `http://dashboard:8090`. |
| Hostname cannot be resolved | The domain must be active in Cloudflare and the tunnel's published hostname must exist. |

See [Cloudflare setup](cloudflare.md) for the tunnel and Access configuration.

## Signing in fails

| You see | What to check |
| --- | --- |
| No Cloudflare PIN email | Add the email to the correct [Access group](cloudflare.md#adding-someone-later) and check spam. |
| Discord rejects the redirect URI | Register exactly `https://<your-hostname>/auth/callback`, without a trailing slash. |
| Discord sign-in is not configured | Set `DISCORD_CLIENT_ID` and a readable `DISCORD_CLIENT_SECRET_FILE`, then recreate the dashboard service. |
| Signed in without owner access | Check [ownership and recovery](../roles-and-permissions.md#dashboard-ownership-and-recovery). Bootstrap settings do not replace an existing owner. |
| An invitation stops at Access | Add that person's email to the Access group before they open the invitation. |

## Agent or bot connections fail

Run [the outside check](cloudflare.md#10-check-it-from-outside). Each failure
names a Cloudflare setup step.

| Check fails on… | Where to look |
| --- | --- |
| Access sign-in on an agent path | [Exact agent bypass paths](cloudflare.md#4-let-ai-agents-through-on-their-own-paths) |
| A bot challenge or WAF block | [Bot checks](cloudflare.md#6-turn-off-bot-checks-for-agents) |
| Cached responses | [Cache rule](cloudflare.md#7-never-cache-the-agent-paths) |
| Unprotected consent page | [Whole-site Access application](cloudflare.md#3-protect-the-whole-site-with-an-access-application) |
| Plain http reaches the dashboard, or an agent gets 400 "https only" | Use the `https://` address, and turn on [Always Use HTTPS](cloudflare.md#9-send-plain-http-to-https) |
| Service token refused | [Bot service-token application](cloudflare.md#5-create-a-service-token-for-bots), token expiry, and headers |

The backup hostname uses its own Access service token and bearer; dashboard
agent bypass rules must not expose it.

## Backups or recovery fail

| You see | What to check |
| --- | --- |
| Backup upload refused | Check backup URL, Access service-token expiry, and bearer secret. The Worker and host must use the same bearer. |
| Backup quota or CPU failure | Inspect usage and alerts using the [capacity limits](backups.md#capacity) and [live rehearsal](backups.md#live-free-plan-rehearsal). Resolve the limit before relying on automatic updates. |
| `Backup operation failed` from `backup.py` or `scripts/restore-from-d1` | Read the `Reason:` line below it. HTTP 401 or 403 means the sink refused the Access credentials or the bearer; `scripts/setup verify` on the host tells which. An error without a `Reason:` line shows only its type, because its text could hold an address or a credential. |
| Restore cannot decrypt | On the recovery workstation, use the offline age identity matching the configured public recipient. Never copy the identity to production. |
| Restore integrity or hash check fails | Keep the failed artifact for investigation; select another verified snapshot and repeat the [restore drill](backups.md#monthly-restore-drill). Do not install an unverified database. |
| Drive copy is missing | Only a scheduled backup makes one. Check the Drive connection, root folder, quota, and backup alerts. See [the Drive copy](backups.md#the-google-drive-copy). |

## A Discord message is missing

1. **Settings → Discord messages**: is it on? For a message to the dashboard channel, press **Send test**. It names the error.
2. Read the dashboard's log for the time of the event:

| In the log | Meaning |
| --- | --- |
| `muted=true` | It is turned off |
| `ops alert` with `webhook_configured=false` | No webhook is set |
| `ops alert delivery failed`, then `ops alert given up` | An alert failed, and its tries ran out after about five minutes |
| `Discord notification delivery failed` | A purchase message failed. It is not sent again |
| `optional Discord DM failed`, `invite DM failed` | A direct message failed. Usually the person must share a server with the bot and allow its messages |
| Nothing, for an optional direct message | It is turned off, no bot token is set, or the person has no Discord account here. A message about a purchase decision also isn't sent to someone who decided on their own request |

The same alert goes out at most once an hour, and a repeat within it logs nothing. The backup service, the updater and the
backup Worker use their own webhooks: test them with
[`scripts/update --verify-discord`](../architecture.md#testing-discord-delivery).

## A merge of two members stopped half way

An admin opens the member from Members and chooses **See what was found**. It names what is in the way, for
example an email that a third member has too. Settle that, then **Look again**. Until then neither member can be
changed, and the dashboard keeps its copy of both records.

Some of it isn't on any page. For an email that was confirmed for the third member from an event, somebody with
access to the dashboard's database makes a backup and deletes that email's row in `member_emails`. For a visit, a
changed alum mark, or an officer account whose emails are right, ask a developer.

When Cloudflare holds a record or a form that the dashboard can't place, somebody with access to both databases
has to correct it. The page shows no private details, so the saved copy is needed:

1. Make a backup after the merge stopped, and open it as in the [restore drill](backups.md#monthly-restore-drill).
   The running database stays as it is. The copy holds private data: delete it afterwards.
2. Read the saved copy in it:

   ```sh
   sqlite3 restored.db "SELECT kept_id, extra_id, state, problem, plan_json, undo_json FROM member_merges WHERE state<>'merged'"
   ```

   For a merge use `plan_json`, for an undo `undo_json`. `states` has what Cloudflare holds after each step, the
   first from before and the last from after it. In each state:

   - `extraOwns` are the forms of the extra record; the others are the kept one's. `submissions` has every form.
   - `gone` are the forms that must not be in the membership database, because a member can have only one.
   - `moved` are the linked tables, such as `Member_identities`, whose saved rows belong to the kept record. Those of
     the other tables belong to the extra one. `rows` has them all, by `table`; `column` says whose a row is.

   Without `gone`, `moved` or `rows` there are none.
3. In the membership database, make the two records, their forms and the saved linked rows the same as in the first
   or the last state. Every one of `rows` has to be there as saved, apart from whose it is.
   - **The one with a single record** is easier. The saved linked rows are the kept record's, and so are the forms,
     except those under `gone`: delete them. Then delete the extra record. The first name, the last name, the join
     date and what differs between the states are as in that state. Newer forms may stay, and so may other newer
     details when a form listed under `own` is still there.
   - **The one with both records** needs every column and every form exactly as saved, also a form that is under
     `gone` in the other states. Write the extra record first, then its forms, and give it its linked rows back.

   Newer linked rows of the kept record may stay. If a column was added to `People` since, only the one with a single
   record can be reached.
4. Choose **Look again**.

If a form or a linked row that has to be there can't be put back, neither state can be reached: ask a developer.
Never delete the row in `member_merges`. It is the only complete copy of both records.

## Google calendar

For all Google connections, use [Google setup](google.md), including its [troubleshooting table](google.md#troubleshooting).

An owner or someone with **Manage connections** can inspect the connection in **Settings** → **Google accounts** (`/settings#google-accounts`).

| You see | What to check |
| --- | --- |
| Reconnect Google | Reconnect the org account and check the OAuth app's publishing status and account permissions. |
| No Connect button | Configure the Google OAuth Client ID and secret file; see [Google setup](google.md#2-add-the-client-to-the-dashboard). |
| `redirect_uri_mismatch` | Copy the exact server URI from the relevant Settings panel. Register both [Google callbacks](google.md#1-cloud-console-checklist), including `/auth/drive-google/callback`, in the configured OAuth client. |
| Sync fails, or an officer gets no invitations | Read the app logs and check the officer's account email; the calendars are not shared with officers. See [Organization calendar](../org-calendar.md). |
