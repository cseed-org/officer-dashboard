# Cloudflare setup

The manual reference for the Cloudflare side of a [fresh install](fresh-install.md).
[`scripts/setup`](fresh-install.md#install-with-scriptssetup) normally does steps 1 to 8: `preview` compares
your account with them, and `apply` creates what is missing. Use the steps to understand what it did, to
finish a part it stopped on, or instead of it.

- Do steps 0 to 9 before you start the dashboard. Steps 0 and 9 are always manual. Step 10 checks the
  running site.
- [Step 11](#11-optional-let-the-dashboard-manage-officers) is optional: off until you give `apply` the
  sync's token.
- The backup hostname has its own protection ([backup setup](fresh-install.md#4-prepare-encrypted-backups)).

**Access** is the sign-in layer in front of the dashboard; a **policy** says who may pass it. Replace
`<your-hostname>` with the dashboard address (for example `officers.example.org`), `<subdomain>` with
`officers`, and `<your-domain>` with `example.org`. Cloudflare's menus can change; each section links the
official page.

## 0. Put your domain on Cloudflare and open Zero Trust

*Always manual. `scripts/setup preview` reports when either is missing.*

Skip items 1 and 2 if the domain already shows as **Active** in your Cloudflare account.

1. **Add the domain** ([docs](https://developers.cloudflare.com/fundamentals/manage-domains/add-site/)).
   Sign in at [dash.cloudflare.com](https://dash.cloudflare.com) → **Domains** → **Onboard a domain**. Enter
   it without `www` → **Continue** → **Free** plan. Check that every DNS record you use is in the list
   Cloudflare copied, especially `MX` records if the domain receives email, and add any that are missing:
   after the switch, only the records listed here work. **Continue**.
2. **Point the domain at Cloudflare.** At your registrar, turn DNSSEC off if it is on, then replace the
   domain's nameservers with the two Cloudflare shows. Cloudflare emails you when the domain is active, in
   minutes to a day. *If it stays pending longer,* the nameservers at the registrar are not those two. Steps
   1 and 3 to 8 need the domain **Active**.
3. **Open Zero Trust** ([docs](https://developers.cloudflare.com/cloudflare-one/setup/)) in the left menu. On
   first use it asks for a **team name** (your sign-in page becomes `<team>.cloudflareaccess.com`) and a
   plan. **Free** is enough, but it asks for payment details; review the billing terms first.

You should see the domain as **Active** under **Domains**, and the Zero Trust home page.

## 1. Create the tunnel

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply: it creates the tunnel `officer-dashboard`, writes its token to `secrets/tunnel-token`, then adds the route and the DNS record, keeping every other route. The route goes before a wildcard route that covers the hostname. An existing tunnel is adopted, never replaced.*

([docs](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/get-started/create-remote-tunnel/))

1. **Zero Trust** → **Networking** → **Tunnels** → **Create a tunnel**. If asked for a type,
   pick **Cloudflared**. Name it `officer-dashboard` → **Create Tunnel**.
2. Cloudflare shows install commands for several systems. Pick **Docker**. Don't run the
   command. It looks like this:
   ```
   docker run cloudflare/cloudflared:latest tunnel --no-autoupdate run --token eyJhIjoi…
   ```
   Copy only the long value after `--token` (it starts with `eyJ`) and save it as the **tunnel
   token**. It is a secret: anyone who has it can run your tunnel.
3. Select **Next** to reach the routes, or open the tunnel from the **Tunnels** list → **Routes** tab →
   **Add route** → **Published application**. The service is the dashboard container on Docker's private
   network:
   - **Subdomain:** `<subdomain>`
   - **Domain:** `<your-domain>`
   - **Path:** leave empty
   - **Service URL:** `http://dashboard:8090` (if the form has separate fields instead: **Type**
     `HTTP`, **URL** `dashboard:8090`)

   **Add route**. Cloudflare creates the DNS record for `<your-hostname>` itself.

You should see the tunnel in the list. It shows as down until you start the dashboard in the
fresh-install guide. That is expected.

**If the token leaks:** open the tunnel → **Overview** → **Refresh token**, put the new token in
the host file selected by `TUNNEL_TOKEN_FILE`, preserve UID 65532 and mode 0400,
and recreate cloudflared with
`docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate cloudflared`
([docs](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/remote-tunnel-permissions/)).

## 2. Turn on one-time PIN and create the groups

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply: it adds the One-time PIN identity provider and creates the groups with the emails given by `--officers-email` and `--launchpad-email`. It never changes the members of a group that exists.*

1. **One-time PIN** ([docs](https://developers.cloudflare.com/cloudflare-one/integrations/identity-providers/one-time-pin/)):
   **Zero Trust** → **Integrations** → **Identity providers** → **Add new identity provider** →
   **One-time PIN**. There is nothing to fill in. A PIN works once and expires after 10 minutes.
2. **Groups** ([docs](https://developers.cloudflare.com/cloudflare-one/access-controls/policies/groups/)):
   **Access controls** → **Policies** → **Rule groups** tab → **Add a group**:
   - Name `Officers`. Under **Include**, selector **Emails**, add every officer's email,
     **including your own**. **Save**.
   - Name `Launchpad`. Same, with the email of every current builder and mentor in Launchpad, the
     club's builder program (they sign in to its portal). No builders yet? Put just your own email
     in it for now. **Save**.

You should see both groups on the **Rule groups** tab.

Your own email must be in `Officers`. Cloudflare sends a PIN only to emails a policy allows;
anyone else sees "A code has been emailed to you", but no code arrives.

### Adding someone later

**Access controls** → **Policies** → **Rule groups** → open the group → add the email → **Save**. Do this
**before** you send the person a dashboard or Launchpad invite: the link only opens after this sign-in.
For officers, [step 11](#11-optional-let-the-dashboard-manage-officers) does it for you, in a group of its
own.

For a **group invite** (**Officers** → **Invite a group**), the dashboard lists the emails to add when it doesn't
manage them. When the link ends or is turned off, take out the emails of whoever didn't join.

Add the person's **School email**, or their **Personal email** when **Use personal email for sign-in** is
ticked on their **Manage** tab: Cloudflare sends the code to that address.

Removing an email stops new sign-ins, but a browser already signed in stays in for up to a month. So also
turn the person off in the dashboard (**Officers**, or the Launchpad **Invites** tab), which checks its own
accounts on every request.

## 3. Protect the whole site with an Access application

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply, except the global session duration, which it sets only with `--allow-org-session-write` and only while it is unset. It never edits an application that exists.*

([docs](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/))

**Access controls** → **Applications** → **Create new application** → **Self-hosted and
private**:

1. **Application name:** `Officer Dashboard`.
2. **Add public hostname:** Subdomain `<subdomain>`, Domain `<your-domain>`, **Path empty**. An
   empty path covers every page.
3. **Session Duration:** **1 month**, the longest offered. Each browser then asks for a PIN at
   most once a month.
4. **Access policies:** create a new policy. Name `Officers and Launchpad`, Action **Allow**.
   **Include** → selector **Rule group** → `Officers`. Add a second include: **Rule group** →
   `Launchpad`. (Include rules are alternatives: either group gets in.) Leave the policy's session
   duration as the application's.
5. **Login methods:** only **One-time PIN**. Untick any other. Turn on **Apply instant
   authentication**, so people go straight to the email form.
6. Leave **CORS** settings off. **Create** (or **Save**).

Then make the PIN sign-in itself last a month too
([docs](https://developers.cloudflare.com/cloudflare-one/access-controls/access-settings/session-management/)):
**Access controls** → **Access settings** → **Set your global session duration** → **Edit** →
**1 month** → **Save**.

You should see `Officer Dashboard` in the applications list. Officers will type a PIN once a
month, then sign in with Discord.

## 4. Let AI agents through on their own paths

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply. It creates this application before the tunnel route and DNS record that publish the hostname.*

AI agents (Claude, ChatGPT, Cursor) at `https://<your-hostname>/mcp` and Google Calendar's
[change notices](../org-calendar.md#live-updates-from-google) can't pass a PIN sign-in, so a few exact paths
skip Access. The dashboard protects them itself: agents need an OAuth token, which an officer grants on a
page behind Access, and a calendar notice carries no data and must hold a secret channel token.

**Create new application** → **Self-hosted and private** again:

1. **Application name:** `Officer Dashboard: agents (bypass)`.
2. **Add public hostname** eight times, each with Subdomain `<subdomain>`, Domain `<your-domain>`
   and one of these **Paths** (no slash at the start):
   - `mcp`
   - `oauth/register`
   - `oauth/token`
   - `.well-known/oauth-protected-resource`
   - `.well-known/oauth-protected-resource/mcp`
   - `.well-known/oauth-authorization-server`
   - `api/hooks/google-calendar`
   - `robots.txt`

   On Luma Plus, add `api/hooks/luma` too (Luma's webhook; the dashboard checks Luma's
   signature on every delivery).
3. **Access policies:** a new policy, Action **Bypass**, **Include** → **Everyone**.
4. **Create**.

You should see two applications now. The more specific path wins over the whole-site application
([docs](https://developers.cloudflare.com/cloudflare-one/access-controls/policies/app-paths/)).

**Don't add `oauth` or `oauth/*`.** That would also open `oauth/authorize`, the consent page where an officer
presses **Allow**, which must stay behind the PIN sign-in. Likewise add `api/hooks/google-calendar` exactly,
never `api/hooks` or `api/*`. Cloudflare does not log bypassed requests; the dashboard's own access log does.

**Which paths go where:**

| Path | Called by | Access |
| --- | --- | --- |
| the six agent paths above | AI agents | **Bypass** (this step) |
| `/api/hooks/google-calendar`, `/robots.txt` | Google Calendar push notifications (`APIs-Google`) | **Bypass** (this step) |
| `/api/hooks/luma` | Luma Plus webhooks (signed) | **Bypass** (this step, Luma Plus only) |
| `/api/ingest/…`, `/api/agent/…` | the Discord check-in bot, the Luma import, the purchasing agent | **Service token** (step 5) |
| `/api/bot/…` | the Discord bot that gives Launchpad roles | **Service token** (step 5, only with that bot) |
| everything else, including `/oauth/authorize`, `/launchpad/…` and the sign-in callbacks under `/auth/…` | people's browsers | **PIN sign-in** (step 3) |

## 5. Create a service token for bots

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply: it creates the token, writes its Client ID and Client Secret to `secrets/admin/` (only root can read them), creates the application with the 401 setting on, and writes the origin assertion settings.*

The Discord check-in bot, the Luma import and the purchasing agent run on servers and can't type a PIN. They
pass Access with a Cloudflare **service token**: two values they send as headers.

1. **Create the token** ([docs](https://developers.cloudflare.com/cloudflare-one/access-controls/service-credentials/service-tokens/)):
   **Access controls** → **Service credentials** → **Service Tokens** → **Create Service Token**.
   Name it `officer-dashboard services`. **Service Token Duration:** the longest offered; note the
   expiry date. **Generate token**. Copy the **Client ID** and **Client Secret** now: Cloudflare
   shows the secret only once.
2. **Create the application:** **Applications** → **Create new application** → **Self-hosted and
   private**:
   - **Application name:** `Officer Dashboard: services (service token)`.
   - **Add public hostname** twice, Subdomain `<subdomain>`, Domain `<your-domain>`, Paths
     `api/ingest` and `api/agent`. A path covers everything below it.
   - **Access policies:** a new policy named `Service token`, Action **Service Auth** (not
     **Allow**, which would show the bot the sign-in page). **Include** → selector **Service Token** →
     `officer-dashboard services`.
   - Only for the Discord bot that gives [Launchpad roles](../launchpad-cohorts.md#discord-roles).
     First update the dashboard to a version that offers `bot:launchpad-roles` in **Settings → Service tokens**,
     then add the path and the token: an older `scripts/setup` reports them as `drift`.
     1. Create a second service token, as in step 1, named exactly `officer-dashboard Discord roles`. Only
        that bot gets it.
     2. In this same application (**Applications** → its menu → **Edit**), add a public hostname with the path
        `api/bot`. Don't make a separate application: the dashboard accepts one services audience. Don't use
        **Public path overrides**: those skip Access.
     3. In the `Service token` policy (**Access controls** → **Policies** → **Edit**), add a second **Include** →
        **Service Token** → `officer-dashboard Discord roles`, and **Save**. Keep the first one: either token is
        then enough.

     Both tokens pass Access on all three paths; each bot's dashboard token limits what it can do.
     `scripts/setup` accepts this path and this token, and reports any other as `drift`.
   - Do **not** add `api/orgcal` here. Service tokens with calendar scopes are valid in the dashboard, but at
     `/api/orgcal/` the browser sign-in policy stops an outside script. Changing that needs the owner's approval.
   - In the application's **Additional settings**, turn on **401 Response for Service Auth
     policies**. A wrong token then gets a plain error instead of the sign-in page.
   - **Create**.

You should see three applications now.

**Origin assertion verification.** `scripts/setup apply` writes these settings
([what and when](setup.md#sign-in-sync-and-access-verification)). By hand, once both protected
applications work, copy their Application Audience (AUD) values into `dashboard.env`, all three
together, because a partial set stops startup:

```sh
CLOUDFLARE_ACCESS_TEAM_DOMAIN=<team>.cloudflareaccess.com
CLOUDFLARE_ACCESS_AUD=<Officer Dashboard browser application AUD>
CLOUDFLARE_ACCESS_SERVICE_AUD=<Officer Dashboard services application AUD>
CLOUDFLARE_ACCESS_MODE=report
```

Report mode logs what it would refuse and refuses nothing, until you
[switch to enforce](updating.md#re-enable-access-verification).

**Two kinds of token.** Each bot needs this Cloudflare token to pass Access, and its own **dashboard token**,
which an officer with **Audit log and tokens** creates later in **Settings → Service tokens**
([Integrations](../integrations.md#service-tokens-and-purchasing-agents)). It sends all three headers with
every request:

```
CF-Access-Client-Id: <Client ID>
CF-Access-Client-Secret: <Client Secret>
Authorization: Bearer <the dashboard service token for that bot>
```

| Bot | Where it lives | What its maintainer sets |
| --- | --- | --- |
| Discord check-in bot | its adapter is [`scripts/buildspace-discord-stub.mjs`](../../scripts/buildspace-discord-stub.mjs) | `CF_ACCESS_CLIENT_ID` and `CF_ACCESS_CLIENT_SECRET` in the bot's environment |
| Discord role bot | outside this repository | add both headers, with the values of `officer-dashboard Discord roles`, to every request to `/api/bot/launchpad-roles` |
| Luma import | outside this repository | add both headers to its request |
| [Dobby](../integrations.md#dobby), the Discord bot | [`cseed-org/dobby`](https://github.com/cseed-org/dobby) | save the Client ID and Client Secret in its setup |
| Purchasing agent | outside this repository | add both headers to every request; treat a 401 from Cloudflare as "Access refused the token" |

This token does not go in `dashboard.env`. If the secret leaks: delete the token, create a new one, select it
in the `Service token` policy, and update the bots. If only the Discord role bot's token leaks, replace that
one; the other bots are not affected.

### Dobby's page

Only when the dashboard shows [Dobby's page](../integrations.md#dobbys-page). Dobby then has a public hostname of
its own, on the same domain as the dashboard, such as `dobby.<your-domain>`.

**Leave Cloudflare Access off that hostname.** Officers get in through the dashboard, which is behind Access, and
Dobby shows nothing without that sign-in. Dobby's own guide says the same. With Access in front, its sign-in page
would open inside the dashboard's frame, where the dashboard's security policy blocks it, and the frame stays empty.

If the club wants Access there anyway, add Dobby's hostname to the **same** Access application as the dashboard, not
to a new one, so that one sign-in counts for both. Cloudflare [then sets its cookie on both
hostnames](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/authorization-cookie/).
This is untested. `scripts/setup` also reports the extra hostname as `drift`. Before you rely on it, sign out of
Access, sign in at the dashboard only, and open **Dobby** from the menu.

## 6. Turn off bot checks for agents

*Partly automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply: it adds the skip rule (6.2) first in its phase. Bot Fight Mode (6.1) is zone-wide, so it turns it off only with `--allow-bot-fight-mode-off`; Under Attack Mode (6.3) and AI bot settings (6.4) stay manual, and so does ticking **All rate limiting rules**, which it prints when the zone has such rules.*

Agents and bots can't solve Cloudflare's challenges; in Claude.ai or ChatGPT one shows up as a vague
"couldn't connect". These settings are on your domain, not in Zero Trust.

1. **Bot Fight Mode: off** ([docs](https://developers.cloudflare.com/bots/get-started/bot-fight-mode/)).
   **Security** → **Settings** → filter **Bot traffic** → **Bot Fight Mode** → **Off**. It
   applies to the whole domain, and no rule can exempt some paths. Access still guards every page.
2. **A skip rule for the agent and bot paths**
   ([create a rule](https://developers.cloudflare.com/waf/custom-rules/create-dashboard/),
   [skip options](https://developers.cloudflare.com/waf/custom-rules/skip/options/)):
   **Security** → **Security rules** → **Create rule** → **Custom rules**.
   - **Rule name:** `Agents and services: skip bot checks`.
   - **Edit expression**, and paste this, with your hostname:
     ```
     (http.host eq "<your-hostname>" and (http.request.uri.path eq "/mcp" or starts_with(http.request.uri.path, "/mcp/") or http.request.uri.path in {"/oauth/register" "/oauth/token" "/.well-known/oauth-authorization-server" "/api/hooks/google-calendar" "/robots.txt"} or starts_with(http.request.uri.path, "/.well-known/oauth-protected-resource") or starts_with(http.request.uri.path, "/api/ingest/") or starts_with(http.request.uri.path, "/api/agent/")))
     ```
   - **Action:** **Skip**. Tick **Browser Integrity Check** and **Security Level**. If you have
     them: **All Super Bot Fight Mode rules** (paid plans), **All rate limiting rules**, and on paid
     plans **All managed rules** (agent requests carry JSON and file uploads that can trip them).
   - Keep **Log matching requests** on. **Deploy**, then move the rule to the **top** of the list.
   - **Luma Plus only:** add a second rule for Luma's webhook, with the same action; `scripts/setup` expects
     the first one unchanged. Expression:
     `(http.host eq "<your-hostname>" and http.request.uri.path eq "/api/hooks/luma")`.
   - **Discord role bot only:** add another rule in the same way. Expression:
     `(http.host eq "<your-hostname>" and starts_with(http.request.uri.path, "/api/bot/"))`.
3. **Under Attack Mode: off** ([docs](https://developers.cloudflare.com/fundamentals/reference/under-attack-mode/)).
   On the domain's overview page, in **Quick Actions**, check that **Under Attack Mode** is off.
4. If **Block AI bots** or **AI Crawl Control** is on (**Security** → **Settings**), leave it for
   now. After an officer connects Claude.ai or ChatGPT, look in **Security** → **Events**: if it
   blocked their requests to the agent paths, turn it off. The step 10 check can't see such a block.

You should see the skip rule first in the list. Access still checks the service token on
`/api/ingest/` and `/api/agent/`; the rule only turns off the bot checks.

## 7. Never cache the agent paths

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply. It cannot read back whether the rule says **Bypass cache**: check it in the dashboard.*

([docs](https://developers.cloudflare.com/cache/how-to/cache-rules/create-dashboard/))

Makes sure no broader cache rule can catch these answers. In your domain: **Caching** → **Cache Rules** →
**Create rule**:

- **Rule name:** `Agents and services: bypass cache`.
- **Custom filter expression** → **Edit expression**: the same expression as in step 6.
- **Cache eligibility:** **Bypass cache**.
- **Place at:** last. **Deploy**.

You should see the rule at the bottom of the cache rules.

## 8. Turn off Rocket Loader and Email Obfuscation

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply.*

Both rewrite HTML, and the consent page (`/oauth/authorize`) must arrive unchanged. In your domain, **Rules**
→ **Overview** → **Create rule** → **Configuration Rule**
([docs](https://developers.cloudflare.com/rules/configuration-rules/create-dashboard/)):

- **Rule name:** `Consent page: no rewriting`.
- **Edit expression:**
  ```
  (http.host eq "<your-hostname>" and http.request.uri.path eq "/oauth/authorize")
  ```
- Add the settings **Rocket Loader**: off and **Email Obfuscation**: off. **Deploy**.

You should see the configuration rule deployed.

## 9. Send plain http to https

*Always manual. [Step 10](#10-check-it-from-outside) and `scripts/setup verify` check it.*

An agent or bot set up with an `http://` address would send its token unencrypted. In your domain
([docs](https://developers.cloudflare.com/ssl/edge-certificates/additional-options/always-use-https/)):
**SSL/TLS** → **Edge Certificates** → **Always Use HTTPS** → **On**. It applies to every hostname on the
domain. The option is hidden while the encryption mode on **SSL/TLS** → **Overview** is **Off**.

You should see `http://<your-hostname>` open as `https://`. The dashboard also refuses agent and
service-token requests that Cloudflare says came over plain http (400).

## 10. Check it from outside

*[`scripts/setup verify`](fresh-install.md#h-check-the-whole-install-verify) runs these checks and more. This
command runs them alone, once the dashboard is running.*

`mcp-check` calls your site the way agents and bots do and reports any Cloudflare setting that gets in the
way. On the server, in `<install-dir>/server/deploy`, in a `bash` shell:

```sh
export CF_ACCESS_CLIENT_ID='replace-with-service-token-client-id'
read -rs CF_ACCESS_CLIENT_SECRET && export CF_ACCESS_CLIENT_SECRET   # paste the secret, press Enter
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml run --rm --no-deps \
  -e CF_ACCESS_CLIENT_ID -e CF_ACCESS_CLIENT_SECRET --entrypoint /app/dashboard dashboard \
  mcp-check https://<your-hostname>
```

You should see it end with:

```
10 passed, 0 warnings, 0 failed
```

Each failure names the step to fix. Without the two service-token variables it reports `9 passed` and an
`INFO` line about the token.

Then connect an agent as an officer, for example with Claude Code:
`claude mcp add --transport http cseed https://<your-hostname>/mcp`. The browser shows the PIN sign-in, the
dashboard's sign-in, then **Allow** ([MCP agents](../mcp.md#connecting)).

## 11. Optional: let the dashboard manage officers

Once on, inviting, adding, turning off or removing an officer, or changing the email they sign in with,
updates Cloudflare: the email goes into, or out of, an Access group of the dashboard's own. If the token
allows it, someone turned off also has their open Cloudflare session ended. It is for officers only, not
Launchpad.

**`Officers` stays your break-glass list.** The dashboard never reads or changes the `Officers` and
`Launchpad` groups. Keep your own email and the other owners' in `Officers`: if the sync makes a mistake, is
paused or its token expires, those people still get their sign-in code.

How it stays safe:

- It writes **one group**, named by its ID in `CLOUDFLARE_ACCESS_SYNC_GROUP_ID`, and only removes emails it
  added itself or that an owner [handed to it](#take-over-emails-after-a-restore). It never removes an
  owner's email.
- **Large changes are held** until someone with **Approve sign-in changes** (owners have every permission)
  approves them in **Settings → Sign-in list → Cloudflare access**:

  | Reason | What waits |
  | --- | --- |
  | One pass would remove over 3 officers' emails or over a quarter of the dashboard's emails, or add over 10 (people from group invites have their own limit, below) | Everything, additions too |
  | The group would be left empty (or with only the setup placeholder), or the database has no active owner or no active accounts | Everything, additions too |
  | The group would grow past 900 rules (Cloudflare allows 1,000) | Everything, and nobody can approve it: remove rules by hand first. When only the people from group invites would take it past, only they wait |
  | More than 10 people from group invites, those added in the last 24 hours without an approval included | Only the people from group invites |
  | The same removal limits, reached over 24 hours | Only removals of officers' emails; they go through on their own once earlier ones are 24 hours old |
  | The group is not as the dashboard last recorded it: someone edited it, or a restored database holds an older record | All removals; additions go on, unless a row above holds everything |

  A restore alone holds nothing: when the group still matches the restored record, the next pass removes
  emails as usual. The quarter is taken of at least four emails, without the people from group invites
  who haven't joined. Clearing or changing an officer's email counts as a removal;
  an expired or revoked invite does not. Neither does the end of a group invite.
- **Group invites** may add 10 people in 24 hours without an approval, counted together for every group,
  batch and inviter. Above that, the new people wait; single invites, officers and removals go on. When the
  person adding them, or fixing an email, has **Approve sign-in changes**, that approves exactly the emails of
  that step, and only if nothing else is waiting. Otherwise everything waits to be looked through in the panel.
  People who wait go through on their own once enough of the earlier ones are 24 hours old, if they are 10 or
  fewer. Additions that somebody approved don't count. As with any approval, it ends if the list or what is
  waiting changes before the emails are written: then they wait in the panel again, although the screen said
  they were approved.
- **An email the dashboard has no record of** is never removed on its own. The panel lists it under **Still in
  the group, not managed by the dashboard**, the Officers page marks the person **Still in Cloudflare:
  remove by hand**, and an alert is sent. Remove it in Cloudflare, or take it over.
- **Every write is read back.** Anything unexpected **pauses** the sync and sends an alert.
- **After you edit the group by hand,** the panel and the Officers page say so until someone with **Approve
  sign-in changes** presses **I have checked it** or approves the waiting changes. Check in Cloudflare first:
  the panel only counts include rules that aren't plain emails, and does not show exclude or require rules
  or the group's name.
- **Someone you remove from the group by hand stays removed** and is flagged on the Officers page. Someone
  with **Approve sign-in changes** can press **Restore access**; an owner's email needs an owner.

### Done by setup

Setup does this on a new install and on one that already runs:

- **The group.** Creates `Officer Dashboard sign-in emails`, holding one placeholder,
  `nobody@officer-dashboard.invalid`, because Cloudflare refuses an empty group. Leave it there: editing the
  group by hand makes the dashboard hold its next removals.
- **The `Officer Dashboard` allow policy.** Adds this one group beside `Officers` and `Launchpad`, and
  changes nothing else.
- **The token and the settings.** Installs your token file and writes the sync's and the Access verification
  settings ([what and when](setup.md#sign-in-sync-and-access-verification)).

First [create its token](#create-its-token); setup's own token is never allowed to create tokens. Then:

```sh
nano <values-dir>/cloudflare-access-sync-token      # paste the token, one line
chmod 600 <values-dir>/cloudflare-access-sync-token
<install-dir>/scripts/setup preview --token-file <values-dir>/cloudflare-token
<install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token \
  --access-sync-token-file <values-dir>/cloudflare-access-sync-token
```

`--token-file` is setup's own token ([fresh-install step C](fresh-install.md#c-preview-cloudflare-preview)).
On an install that is otherwise complete, the plan has two steps and nothing else: create the group, and add
it to the allow policy. Then recreate the dashboard so it reads the settings:

```sh
cd <install-dir>/server/deploy
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d --force-recreate dashboard
```

*If it does not start,* its log and `scripts/setup verify` name the setting it refuses. *If every page
answers 401,* [set report mode](updating.md#re-enable-access-verification).

Then run `<install-dir>/scripts/setup verify`, delete setup's token in Cloudflare and `rm -r <values-dir>`.
Keep `officer-dashboard access sync`: the dashboard uses it. Go to [Start syncing](#start-syncing).

Cases setup leaves to you:

- **No `--access-sync-token-file`:** the group and the policy are done, and it prints
  `missing  secrets/app/cloudflare-access-sync-token`. The sync stays off; run `apply` again with the file.
- **The allow policy is shared with other Access applications.** Adding the group would let those people into
  the other applications. Add a second **Allow** policy to `Officer Dashboard` that includes only the new
  group, then run `apply` again.
- **The allow policy holds another group or an email rule.** Add the group
  [by hand](#create-the-group-and-add-it-to-the-policy), then run `apply` again.
- **You set the sync up by hand under another group name.** Pass `--signin-group "<that name>"` to `preview`
  and `apply`. Settings already in `dashboard.env` are kept.

**Do not edit the policy while `apply` runs:** a rule added just before its write can be overwritten.

### Create the group and add it to the policy

By hand, when you are not using setup:

1. **Access controls** → **Policies** → **Rule groups** → **Add a group**. Name it
   `Officer Dashboard sign-in emails`, leave **Include** empty and **Save**. If Cloudflare won't save an empty
   group, add your own email under **Include** → **Emails**; the dashboard never removes it. Add nothing
   that isn't an email: the sync does not start on a group holding other kinds of rule, or one named
   `Officers` or `Launchpad`.
2. Open the group again and copy its **ID** from the page address (the UUID after `groups/`).
3. **Access controls** → **Applications** → `Officer Dashboard` → **Policies** → `Officers and Launchpad` →
   add one more **Include** → **Rule group** → `Officer Dashboard sign-in emails` → **Save**.

Keep everyone in `Officers` until the sync runs. Then you can take officers out by hand, so that the dashboard
fully controls them. Keep yourself and the other owners in it.

### Create its token

Needed with or without setup. **My Profile** → **API Tokens** → **Create Token** → **Create Custom Token**
([docs](https://developers.cloudflare.com/fundamentals/api/get-started/create-token/)):

- **Token name:** `officer-dashboard access sync`.
- **Permissions:** **Account** → **Access: Groups** → **Edit**. Nothing else.
- **Account Resources:** **Include** → your account only.
- **Client IP Address Filtering:** your server's public address, if it has a fixed one.
- **TTL:** one year. The dashboard warns 30 days before it ends.

It must be a token of its own: not setup's, and not `CLOUDFLARE_API_TOKEN` (analytics).

With only that permission the dashboard can't end the open Cloudflare session of someone it removes. Their
browser stays signed in to Cloudflare for up to a month, but the dashboard itself refuses them at once. Each
skipped ending is in the audit log (`access.revoke_skipped`).

#### Optional: let it end sessions too

Add **Account** → **Access: Organizations** → **Edit** to the token
([docs](https://developers.cloudflare.com/api/resources/zero_trust/subresources/organizations/methods/revoke_users/)),
only if you accept what a leaked token could then also do: **edit your Zero Trust organization**, including
its sign-in and session settings, and **end anyone's Access sessions** in every Access application of the
account. `access-sync check` says whether it works.

### Turn it on

By hand; `apply` does this part for you. Put the token in a file only the app user can read:

```sh
cd <install-dir>/server/deploy
read -rs TOKEN && printf '%s' "$TOKEN" > secrets/app/cloudflare-access-sync-token && unset TOKEN
sudo chown 10001:10001 secrets/app/cloudflare-access-sync-token
sudo chmod 0400 secrets/app/cloudflare-access-sync-token
```

Add three lines to `dashboard.env`, all or none: a partial set stops startup, and so does the token itself in
`CLOUDFLARE_ACCESS_SYNC_TOKEN`. `CLOUDFLARE_ACCOUNT_ID` may already be there for analytics.

```sh
CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE=/run/secrets/app/cloudflare-access-sync-token
CLOUDFLARE_ACCESS_SYNC_GROUP_ID=<the group ID from above>
CLOUDFLARE_ACCOUNT_ID=<your account ID>
```

Recreate the dashboard as in [Done by setup](#done-by-setup), then check the token:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml exec dashboard \
  /app/dashboard access-sync check
```

It prints whether the token is active, when it expires, and whether it can read the group and end sessions.
`revoke: REFUSED (HTTP 403)` is expected without the optional permission.

`access-sync plan` in place of `access-sync check` prints what the next pass would add, remove and hold, and
changes nothing in Cloudflare. Run it only inside the running container: like every `dashboard` command, it
applies missing migrations to the database it opens.

### Start syncing

The first pass is a preview, and someone with **Approve sign-in changes** starts it:

1. **Fill in each officer's School email** on the Officers page. The dashboard leaves people without a sign-in
   email alone: manage them in Cloudflare by hand.
2. **Have each officer sign in through Cloudflare once.** With
   [Access verification](#5-create-a-service-token-for-bots) on, that confirms their email. A school email
   that was only typed in is not used until it is confirmed that way, or by an admin with **Confirm … for
   sign-in** in the person's drawer. The Officers page lists those people at the top.
3. **Open Settings → Sign-in list → Cloudflare access** and check who it would add. Emails from invites, and
   addresses that look like another person's alias, are marked. Press **Start syncing**.

### When an invitee gets no sign-in code

Cloudflare says a code was sent whether or not the email is allowed. Check in this order (all read-only):

1. **Is the email in the dashboard's group?** Zero Trust → Access controls → Rule groups → **Officer
   Dashboard sign-in emails**. If **Settings → Sign-in list** has it under **Granted through invites** but
   the group does not, someone removed it by hand: use **Restore access**.
2. **Does the Officer Dashboard application let that group in?** Its Allow policy must include the group.
   `scripts/setup preview` checks it (**Sign-in group in the policy**); the dashboard can't.
3. **Is One-time PIN the application's only login method** (step 3)? If people in `Officers` get a code, this
   is fine.
4. **Did they type exactly that address?** An alias of the same inbox (another domain spelling, a `+tag`,
   dots) is a different address to Cloudflare.
5. **Was the code delivered?** Zero Trust → Logs → Access → Authentication logs, filtered to the email. Then
   check spam or quarantine.

### Take over emails after a restore

A database restore, including the updater's automatic rollback, can leave emails in the dashboard's group that
the database has no record of. The dashboard does not remove those on its own, so someone turned off since
keeps their place in the group. Remove them in Cloudflare by hand, or have an owner hand them back to the
dashboard. Only an owner can, in the browser, never an agent or a service token.

**Don't take over anyone you added to this group by hand on purpose.** Once taken over, an email that matches
no active officer or live invite is removed.

1. As an owner, open **Settings → Sign-in list → Cloudflare access**. **Take over emails the dashboard has no
   record of** lists each one, who it belongs to and what would happen to it.
2. Tick each email you mean (at most 10 at a time) and press **Review take-over**.
3. Read which emails stay, which **will be removed from Cloudflare at the next pass because they match no
   active officer**, whether that removal is held, and which are owners' emails (never removed while they
   are owners). Type the phrase it asks for, such as `take over 2`.

Taking over changes nothing in Cloudflare by itself; the next pass does, with every usual check:

- **A held removal can go through without you.** One held by the 24-hour limit goes on its own, possibly within
  hours. Any other hold waits for **Approve these changes**. If you're not sure, release the email now.
- **Taking over is refused** while the sync is paused, not started or failing, when the list changed since you
  looked, and when the last read of the group is over 15 minutes old. In that last case look again in a
  minute.
- Each take-over is in the audit log (`access.taken_over`), and owners get an alert with the counts.

**Undo.** Until a pass starts removing an email, an owner can press **Release** beside it, and the dashboard
leaves it alone again. Release is refused:

- for an email someone still holds, while the sync is paused or waiting after a failed call (resume, or try
  later), or when someone has removed the email in Cloudflare by hand since. A hand removal in the instant
  before the release is not seen;
- when the dashboard has since recorded the email as its own: turn the person off to take access away.

After the removal, give access again by setting the person's school email on the Officers page (turn them back
on first if they were turned off), or by sending an invite.

### Pause, roll the token, turn it off

- **Pause:** someone with **Approve sign-in changes** presses **Pause sync** in the **Cloudflare access**
  panel. Nothing more reaches Cloudflare, across restarts too, until someone resumes it. A write already on
  its way is finished.
- **Roll the token** (a leak, or the expiry warning): **API Tokens** → the token → **Roll**, write the new
  value to the file as in [Turn it on](#turn-it-on), and recreate the dashboard.
- **Turn it off:** remove `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE` and `CLOUDFLARE_ACCESS_SYNC_GROUP_ID` and
  recreate the dashboard. Keep `CLOUDFLARE_ACCOUNT_ID`: analytics and the membership mirror use it. The group
  stays as it is; remove it from the policy if it should no longer let anyone in.
- **An emergency removal:** take the person out of the group in Cloudflare **and turn them off in the
  dashboard**. A hand edit alone can be overwritten by a write already in flight; turning them off makes the
  next pass remove them too, and end their session if the token may. An email already taken out by hand does
  not count toward the 24-hour limit.

**If the token leaks,** its holder can add any email to any Access group in the account, or empty a group; with
the optional permission, also change the Zero Trust sign-in and session settings and end sessions. It does not
pass the dashboard's own Discord sign-in. Roll it if in doubt.
