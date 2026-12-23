# Google setup: calendars, Drive and backups

The setup guide for both Google connections, after [Fresh install](fresh-install.md). A person has to do
these steps: you need access to the club's Google Cloud project, and **Manage connections** in the
dashboard (owners have it).

## Integrations at a glance

Both flows use the **same** `GOOGLE_OAUTH_CLIENT_ID` and secret, with separate account connections and
tokens. Connecting the org calendar does not connect Drive. **Settings** → **Google accounts** →
**Setup details** shows the exact redirect URIs, with a copy button.

| Integration | Redirect URI | Requested scopes | Account that connects | Purpose |
| --- | --- | --- | --- | --- |
| Org calendar | `${APP_URL}/auth/org-google/callback` | `openid email https://www.googleapis.com/auth/calendar` | Dedicated org Gmail, connected by someone with Manage connections | Owns the Internal Meetings, External Meetings, Weekly Programs and Events calendars and sends officers their invitations |
| Drive / Shared Drive backups | `${APP_URL}/auth/drive-google/callback` | `openid email https://www.googleapis.com/auth/drive` | Durable club account with Content manager access to the Shared Drive, connected by someone with Manage connections | Receipts, design files, event exports and encrypted database backup copies |

`email` is the OpenID scope also displayed in Console as
`https://www.googleapis.com/auth/userinfo.email`. Drive requests full `drive` access:
`drive.file` cannot access the existing Shared Drive created by somebody else.
The org connection needs full `calendar` access to create its calendars and invite people.

## 1. Cloud Console checklist

1. Sign in to [Google Cloud Console](https://console.cloud.google.com) with a club-controlled
   account. Select the project for the dashboard's existing client, or create an
   `officer-dashboard` project. Keep project ownership with the club.
2. In **APIs & Services → Library**, enable **Google Calendar API** and **Google Drive API**
   in that project. Review its API quotas and billing settings.
3. Open **Google Auth Platform** (older UI: **APIs & Services → OAuth consent screen**).
   Configure app name, support/contact email and authorized domain for your deployment.
   Choose **External** for normal Gmail or accounts across organizations; **Internal** is
   only suitable when the project and all connecting users belong to one Workspace organization.
4. Under **Data access**, add the union of the scopes in the table: `openid`, email,
   `calendar` and `drive`. Save. Each connection requests only its own scopes.
5. Under **Clients**, create or open a **Web application** OAuth client. Under
   **Authorized redirect URIs**, register **both**, exactly, without a slash at the end.
   For the production CSEED deployment these are:

   ```text
   https://officers.cseed.co/auth/org-google/callback
   https://officers.cseed.co/auth/drive-google/callback
   ```

   Other installations must replace `https://officers.cseed.co` with their server's `APP_URL`.
   These belong in redirect URIs, not JavaScript origins. Save the client. The ID must be
   the one configured on the dashboard; editing a different client's URIs has no effect.
6. Under **Audience**, if External is still **Testing**, add every connecting account as
   a **test user**, including the org Gmail and Drive account, before trying consent.
   For durable connections, change publishing status to **In production**. External Testing
   grants with these scopes normally expire after seven days, including refresh tokens.
7. Publishing and verification are separate. External unverified apps using these scopes
   can show warnings and face user limits; public use may require Google's verification.
   Workspace policy can block access independently. Review Google's
   [app state and verification rules](https://developers.google.com/identity/protocols/oauth2/production-readiness/overview)
   for your audience rather than assuming publication removes all restrictions.
8. Save the Client ID and Client Secret securely and configure the dashboard below.

Google requires the redirect to match the client's registration, including scheme, case and
trailing slash; see [Google's web-server OAuth reference](https://developers.google.com/identity/protocols/oauth2/web-server).
Use HTTPS for production. Local development may use a registered localhost HTTP callback
with the exact backend port. A frontend proxy's URL is not necessarily the backend `APP_URL`.

## 2. Add the client to the dashboard

The env template is [`server/deploy/dashboard.env.example`](../../server/deploy/dashboard.env.example).
For Compose, set the public origin in `server/deploy/.env`:

```dotenv
APP_URL=https://officers.cseed.co
```

Compose passes this to the server and overrides `dashboard.env`'s `APP_URL`.
Use your own hostname for other installs; omit the trailing slash.
In `server/deploy/dashboard.env` configure:

```dotenv
GOOGLE_OAUTH_CLIENT_ID=<your-client-id>.apps.googleusercontent.com
GOOGLE_OAUTH_CLIENT_SECRET_FILE=/run/secrets/app/google-oauth-client-secret
TOKEN_SEALING_KEY_FILE=/run/secrets/app/token-sealing-key
```

Store the client secret at `server/deploy/secrets/app/google-oauth-client-secret`, readable by
uid 10001 with mode 0400; see [secret files](fresh-install.md#5-prepare-the-deployment-files).
Remove a direct `GOOGLE_OAUTH_CLIENT_SECRET` line when using its `_FILE` variant: both together
fail startup. Keep the generated [token sealing key](../configuration.md#token-sealing-key) with the
recovery kit; without it, replacing the client secret disconnects every Google account. After a change of
client ID, connect every account again.

Alternatively, save the OAuth client in **Settings → Connections**.
[Keys saved in the dashboard](../configuration.md#keys-saved-in-the-dashboard) override host env values.
Check the effective client before editing Console redirect registrations.

From `server/deploy`, apply host env changes:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml logs --since 2m dashboard
```

Check that the server is listening and no longer warns that the Google OAuth client is not configured.
Each account still needs its own consent.

## 3. Org calendar

**Settings → Google accounts → Club calendar → Connect**.
Copy the club calendar's redirect address from **Setup details** there into Console first. Choose the dedicated org Gmail and allow
calendar access. Use a private browser window if multiple Google accounts make selection confusing.
The shared client and sealing-key variables above are the only Google env settings needed here.

Before connecting, check that every officer has an account email in **Settings → Accounts**: invitations
go there, or to the address an officer sets in **Settings → Calendar**. After consent, the panel should
say **Connected as** the org Gmail.

The first sync creates **Internal Meetings**, **External Meetings**, **Weekly Programs** and **Events**
in that account. The dashboard does not share these calendars with officers: it removes an officer's
reader access if somebody adds it, because everybody gets invitations instead.

**Check it:** create an Internal meeting for tomorrow with one officer and **send invites** on. It should
appear in the org account's Google Calendar, and the officer should receive an invitation. Change its
title in Google; the dashboard should show it within about five minutes. Edits made in Google to Events
and Weekly Programs are overwritten: change those in the dashboard. Google sends the invitations, so no
SMTP is needed.

### Live updates

When `APP_URL` is a public `https` address, the dashboard asks Google to notify it of changes
to the four calendars, so answers and edits made in Google show up within seconds. It needs
the two Cloudflare Access bypass paths `api/hooks/google-calendar` and `robots.txt`
([Cloudflare step 4](cloudflare.md#4-let-ai-agents-through-on-their-own-paths)) and nothing in
the Cloud Console: the org grant's `calendar` scope covers it. The org panel says
**Live updates on** once channels are open. Set `ORG_CALENDAR_PUSH=off` to keep the
five-minute pull only.

If the panel says Google wants the hostname verified ("Unauthorized WebHook callback
channel"), verify the dashboard's hostname in [Search Console](https://search.google.com/search-console)
as the org Gmail (a DNS TXT record in Cloudflare), then add it in the Cloud Console under
**APIs & Services → Domain verification**. Current Google docs don't require this, so it is
a fallback only. Changes made in Google still arrive within five minutes meanwhile.

### Org calendar invitations

Signed in as the org Gmail, open Google Calendar → **Settings** → **Event settings** →
**Add invitations to my calendar** and choose **From everyone**. Invitations partners send to
the org account then land on its calendar, where the dashboard imports them.

Disconnect stops synchronization, keeps meetings and calendars, and asks Google to remove the
dashboard's access (best effort). Google removes it for every connection of that account at once,
so it isn't asked while Drive uses the same account. Settings says when the access may remain:
once Drive no longer uses the account, check
[myaccount.google.com/connections](https://myaccount.google.com/connections). Reconnecting the same account
reuses its four calendars; a different account gets new calendars, and the dashboard's access to the old
account is removed by the same rules. How it syncs, and how agents and service tokens use it, is in
[Organization calendar](../org-calendar.md), with
[the agent tools that can email guests](../org-calendar.md#who-gets-an-email). A service token's calendar scope does not get an outside script
past Cloudflare Access at `/api/orgcal/`, and that path must not go into the bots' Access application
([Cloudflare step 5](cloudflare.md#5-create-a-service-token-for-bots)).

## 4. Drive and Shared Drive backups

Have the Shared Drive's administrator:

- turn off sharing outside the organization;
- create a root folder for the dashboard;
- give the connecting account **Content manager** access. Choose an account that outlives one officer's
  term. It may differ from the org calendar Gmail.

Officers open files through the dashboard and need no Drive access.

Use the shared OAuth variables in section 2. Optional Drive settings in `dashboard.env`:

```dotenv
# Pins the root folder; overrides the folder chosen in Settings when set.
#DRIVE_ROOT_FOLDER_ID=<folder-id>
#DRIVE_QUOTA_BYTES=100e9
# Optional service-account fallback instead of a connected Google account:
#GOOGLE_SERVICE_ACCOUNT_JSON_FILE=/run/secrets/app/google-service-account-json
```

**A service account instead of a connected account:** add it to the Shared Drive as a Content manager,
and to nothing else. Save its key as `secrets/app/google-service-account-json`, and set
`GOOGLE_SERVICE_ACCOUNT_JSON_FILE` and `DRIVE_ROOT_FOLDER_ID`. A connected account wins over it. It uses
no OAuth callback, so skip steps 1 to 4. `RECEIPTS_DIR` is a local file fallback, not a Drive backup
destination.

1. Open **Settings → Google accounts → Google Drive** (`/settings#drive`).
2. Open **Setup details**, copy the Google Drive redirect address, add it to the configured OAuth client in Console, and save.
3. Under **Google Drive**, choose **Connect**, select the Shared Drive member account, and allow Drive access.
4. Paste the root folder's link and choose **Check and use folder**, unless the env pins it.
   This is the folder ID, not a Google project/client ID. A Shared Drive ID alone does not
   replace checking that the selected root is reachable and writable.
5. Confirm the panel shows the intended account and root, a reachable Shared Drive with write
   access, and measured storage usage. Upload and reopen a test receipt or design attachment.

Owners hear on Discord when the drive is 70 % full, when it is full, and when the account's access was
revoked, if [notifications](../configuration.md#discord-messages) are set up.

### Verify backups after connecting

The backup service queues an encrypted copy, and the dashboard uploads it through this connection within
the hour ([how the Drive copy works](backups.md#the-google-drive-copy)). Connecting Drive makes no backup
by itself:

- The backup service must be set up and healthy (`<install-dir>/scripts/setup verify`).
- **Settings → Backups** must have **Google Drive copies** on weekly or monthly.
- **Only the first scheduled backup of the period makes a Drive copy**; one run by hand goes to D1 only.
  So wait for the next scheduled backup, and up to an hour for the upload.

Then look for the current month's or week's file in `Backups/monthly` or `Backups/weekly` under the root
folder. If it is not there, read the dashboard's log and Discord for Drive alerts. If access expired or
was revoked, reconnect Drive; reconnecting the calendar does not repair it.

The D1 backup and the Drive copy are separate: verify both, and
[restore from Drive](backups.md#restore-from-drive) once as a drill.

## Troubleshooting

| Symptom | Check and repair |
| --- | --- |
| `redirect_uri_mismatch` | Copy the exact address from **Settings → Google accounts → Setup details**. Register it under Authorized redirect URIs of the client actually configured on the server. Match HTTPS, hostname, port, case and final slash. Production Drive is `https://officers.cseed.co/auth/drive-google/callback`. Check Compose `.env` and managed-key overrides; the browser origin can differ. Retry Connect after saving. |
| `access_denied` | If consent was cancelled, retry. For External Testing add the actual Google account under Test users. Check Internal audience membership and ask the Workspace administrator about blocked apps or restricted scopes. Publication alone does not override Workspace policy. |
| Google has not verified this app | Confirm the app/client belongs to the club. Where Google offers Advanced → continue, only proceed for this known installation. If continuation is unavailable, resolve verification, user limits or administrator restrictions with the project owner; see Google's app-state rules above. |
| Reconnect every week / `invalid_grant` | Check Testing status, revoked permissions, client changes and token sealing key. Publish for durable grants where appropriate, then reconnect. |
| Google did not grant access | Reconnect and allow all permissions requested by that integration. Drive requires the full `drive` scope; org calendars require `calendar`. |
| Sign-in cancelled or failed | Retry in one browser, as the same dashboard user, within ten minutes; ensure cookies work and the OAuth client was not replaced during consent. |
| No Connect button | Set both shared OAuth credentials, verify managed values and restart after host env changes. The URI remains visible even before configuration. |
| Connected but Drive uploads/backups fail | Check root ID, Shared Drive membership and write access, Drive API, quota, sealing key and refresh errors. Then check backup snapshot production, encryption and saved schedule; connecting Drive alone does not create snapshots. |
| Calendar sync fails, or an officer gets no invitations | Check the officer's account email or **Settings → Calendar** address, that the item sends invites, the Calendar API, the org account's connection and the app logs; see [Organization calendar](../org-calendar.md). |
| Org panel: live updates failing | Check the two Access bypass paths with `mcp-check` ([Cloudflare step 10](cloudflare.md#10-check-it-from-outside)). For "Unauthorized WebHook callback channel" see [Live updates](#live-updates). Changes made in Google still arrive within five minutes. |

For deployment-wide problems use [Troubleshooting](troubleshooting.md).
