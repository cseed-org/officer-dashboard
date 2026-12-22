# Cloudflare setup

Use this alongside [Fresh install](fresh-install.md). Complete steps 0-8 before
starting the dashboard; step 10 verifies the running site. Backup storage and its
separate protected hostname are covered in [backup setup](fresh-install.md#4-prepare-encrypted-backups).

**This page is the manual reference.** The normal way to do steps 1–8 is [`scripts/setup`](fresh-install.md#install-with-scriptssetup):
`scripts/setup preview` reads your account and compares it with these steps, and
`scripts/setup apply` creates what is missing (steps C and D of the install guide).
Each step below says what the tool does for it. Use the steps here to understand
what it did, to finish a part it stopped on, or instead of it. Step 0 has no API
and stays manual. [Step 11](#11-optional-let-the-dashboard-manage-officers) is optional,
off by default, and not part of setup: turn it on, if you want it, once the install
works.

- **Tunnel:** an outgoing connection from `cloudflared` to your dashboard container.
- **Access:** a sign-in layer in front of the dashboard, allowing the emails you list.
- **Policy:** a rule specifying who can access an application or path.
- **WAF:** the web application firewall, which filters requests.

Replace `<your-hostname>` with the dashboard address (for example
`officers.example.org`), `<subdomain>` with `officers`, and `<your-domain>` with
`example.org`. Provider menus can change; each section links the official reference.

## 0. Put your domain on Cloudflare and open Zero Trust

*Manual in every case: Cloudflare has no API for moving nameservers or opening Zero Trust. `scripts/setup preview` reports when either is missing.*

The tunnel and the sign-in only work for a domain whose DNS (the internet's address book for your
domain) Cloudflare runs. That is why the domain's nameservers move to Cloudflare. Skip items 1 and
2 if your domain already shows as **Active** in your Cloudflare account.

1. **Add the domain** ([docs](https://developers.cloudflare.com/fundamentals/manage-domains/add-site/)).
   Sign in at [dash.cloudflare.com](https://dash.cloudflare.com) → **Domains** → **Onboard a
   domain**. Enter your domain without `www` (for example `example.org`) → **Continue**. Choose
   the **Free** plan. Cloudflare copies the domain's existing DNS records. Check that every
   record you use is in the list, especially `MX` records if the domain receives email, and add
   any that are missing: after the switch, only the records listed here work. **Continue**.
2. **Point the domain at Cloudflare.** Cloudflare shows two nameservers. At your registrar (where
   you bought the domain), replace the domain's nameservers with those two. If DNSSEC is on at the
   registrar, turn it off first. Cloudflare emails you when the domain is active; this can take
   from minutes to a day. Steps 1 and 3 to 8 need the domain **Active**: they use its name or
   its settings. Meanwhile, open Zero Trust and prepare Discord and backup credentials
   using the fresh-install guide.
3. **Open Zero Trust** ([docs](https://developers.cloudflare.com/cloudflare-one/setup/)). In the
   Cloudflare dashboard, select **Zero Trust** in the left menu. On first use it asks for a
   **team name**. Pick something short, like your club's name: your sign-in page will be
   `<team>.cloudflareaccess.com`. Choose the **Free** plan. It asks for payment details even on
   that plan; review the account
   subscription and billing terms before continuing.

You should see the domain as **Active** under **Domains**, and the Zero Trust home page.

## 1. Create the tunnel

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply: it creates the tunnel `officer-dashboard`, writes its token to `secrets/tunnel-token`, then adds the route and the DNS record, keeping every other route. The route goes before a wildcard route that covers the hostname, because cloudflared uses the first one that matches. An existing tunnel is adopted, never replaced.*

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
3. Select **Next** to reach the routes. (If the wizard ends without a routes page, open the tunnel
   from the **Tunnels** list; the same form is on its **Routes** tab.) A route tells Cloudflare where to send visitors: here, to
   `http://dashboard:8090`, the dashboard container's name and port on the private network Docker
   creates between the two containers. On the tunnel's **Routes** tab → **Add route** →
   **Published application**:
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

**Access controls** → **Policies** → **Rule groups** → open the group → add the email → **Save**.
It works at that person's next sign-in. Do this **before** you send them a dashboard or Launchpad
invite: the invite link only opens after they pass this sign-in.

Removing an email stops new sign-ins, but a browser already signed in stays in until its session
ends (up to a month). So also turn the person off in the dashboard (**Officers**, or the Launchpad
**Invites** tab): the dashboard checks its own accounts on every request.

The officer invite and the person's **Manage** tab ask for a **School email** and an optional
**Personal email**. Cloudflare sends the one-time code to the school email, unless **Use personal
email for sign-in** is ticked on the person's **Manage** tab. Add that address here. On its own the dashboard only stores it, so keep adding
and removing people by hand as described above. To have the dashboard do this for officers, set
up [step 11](#11-optional-let-the-dashboard-manage-officers).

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

Officers can connect their own AI agents (Claude, ChatGPT, Cursor) to the dashboard at
`https://<your-hostname>/mcp`, using MCP, a standard way for agents to use an app.
They can't type a PIN, and Claude.ai and ChatGPT can't send extra headers either. So a few exact
paths skip Access. They stay safe: the dashboard itself requires an OAuth token there, and
getting one needs an officer to press **Allow** on a page that stays behind Access.

Google Calendar can't sign in either. When something changes on one of the org calendars, Google
sends the dashboard a short notice at `/api/hooks/google-calendar`, after reading `/robots.txt`
([org calendar](../org-calendar.md#live-updates-from-google)). The notice carries no data: the
dashboard checks its secret channel token and then asks Google what changed, so a forged notice
does nothing.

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

You should see two applications now. A path that is listed in a more specific application uses
that application's policy instead of the whole-site one
([docs](https://developers.cloudflare.com/cloudflare-one/access-controls/policies/app-paths/)).

**Don't add `oauth` or `oauth/*`.** That would also open `oauth/authorize`, the consent page where
an officer presses **Allow**, which must stay behind the PIN sign-in. Likewise add
`api/hooks/google-calendar` exactly, never `api/hooks` or `api/*`. Cloudflare does not log
bypassed requests; the dashboard's own access log does.

**Which paths go where.** Everything not listed here stays behind the PIN sign-in, including the
Discord and Google sign-in callbacks (`/auth/callback`, `/auth/org-google/callback`,
`/auth/drive-google/callback`): they are browser redirects, and the browser is already signed in to
Access. The dashboard receives two webhooks: Google Calendar's and, on Luma Plus, Luma's.

| Path | Called by | Access |
| --- | --- | --- |
| the six agent paths above | AI agents | **Bypass** (this step) |
| `/api/hooks/google-calendar`, `/robots.txt` | Google Calendar push notifications (`APIs-Google`) | **Bypass** (this step) |
| `/api/hooks/luma` | Luma Plus webhooks (signed) | **Bypass** (this step, Luma Plus only) |
| `/api/ingest/…`, `/api/agent/…` | the Discord check-in bot, the Luma import, the purchasing agent | **Service token** (step 5) |
| everything else, including `/oauth/authorize`, `/launchpad/…`, `/auth/…` | people's browsers | **PIN sign-in** (step 3) |

## 5. Create a service token for bots

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply: it creates the token, writes its Client ID and Client Secret to `secrets/admin/` (only root can read them), and creates the application with the 401 setting on. The AUD values for the optional origin assertion are not written for you.*

Three club programs call the dashboard automatically: the Discord check-in bot (records Buildspace
check-ins), the Luma import (guest lists from Luma, the events site) and the purchasing agent. They
run on servers and can't type a PIN. They pass Access with a Cloudflare **service token**: two
values they send as headers.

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
   - In the application's **Additional settings**, turn on **401 Response for Service Auth
     policies**. A wrong token then gets a plain error instead of the sign-in page.
   - **Create**.

You should see three applications now.

**Origin assertion verification:** `scripts/setup apply` writes these three settings for you once
both protected applications exist, and leaves them alone if they are already set. By hand: after
creating both protected applications, copy their Application Audience (AUD) values into
`dashboard.env`. Set
`CLOUDFLARE_ACCESS_TEAM_DOMAIN=<team>.cloudflareaccess.com`,
`CLOUDFLARE_ACCESS_AUD=<Officer Dashboard browser application AUD>` and
`CLOUDFLARE_ACCESS_SERVICE_AUD=<Officer Dashboard services application AUD>` together.
The service AUD is accepted only for `/api/ingest` and `/api/agent` and their descendants;
all other protected paths require the browser AUD. These are separate from the service
Client ID/Secret below. Leave all three unset until both Access applications work;
partial configuration refuses dashboard startup. Add `CLOUDFLARE_ACCESS_MODE=report` with
them (setup does when it writes them and no mode is set): the dashboard then logs each
assertion it would refuse but refuses nothing, until you
[switch to enforce](updating.md#re-enable-access-verification). `CLOUDFLARE_ACCESS_MODE=off`
turns verification off while leaving the three settings in place.

**Two kinds of token.** Each bot needs this Cloudflare service token, to get past Access, and its
own **dashboard token**, so the dashboard lets it in. An officer with **Audit log and tokens** creates the
dashboard tokens later, in the dashboard at **Officers → Service tokens**, one per bot
([Integrations](../integrations.md#service-tokens-and-purchasing-agents)). Nothing to do for that
now. Each bot sends all three headers with every request:

```
CF-Access-Client-Id: <Client ID>
CF-Access-Client-Secret: <Client Secret>
Authorization: Bearer <the dashboard service token for that bot>
```

| Bot | Where it lives | What its maintainer sets |
| --- | --- | --- |
| Discord check-in bot | its adapter is [`scripts/buildspace-discord-stub.mjs`](../../scripts/buildspace-discord-stub.mjs) | `CF_ACCESS_CLIENT_ID` and `CF_ACCESS_CLIENT_SECRET` in the bot's environment |
| Luma import | outside this repository | add both headers to its request |
| Purchasing agent | outside this repository | add both headers to every request; treat a 401 from Cloudflare as "Access refused the token" |

The dashboard itself never uses this token, so it does not go in `dashboard.env`. If the secret
leaks: delete the token, create a new one, select it in the `Service token` policy, and update the
bots.

## 6. Turn off bot checks for agents

*Partly automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply: it adds the skip rule (6.2) first in its phase. Bot Fight Mode (6.1) is zone-wide, so it turns it off only with `--allow-bot-fight-mode-off`; Under Attack Mode (6.3) and AI bot settings (6.4) stay manual, and so does ticking **All rate limiting rules**, which it prints when the zone has such rules.*

Agents and bots can't solve Cloudflare's "are you human?" challenges. A challenge shows up in
Claude.ai or ChatGPT as a vague "couldn't connect". These settings are on your domain, not in Zero
Trust: in the Cloudflare dashboard, open your domain first.

1. **Bot Fight Mode: off** ([docs](https://developers.cloudflare.com/bots/get-started/bot-fight-mode/)).
   **Security** → **Settings** → filter **Bot traffic** → **Bot Fight Mode** → **Off**. It
   applies to the whole domain and can't be turned off for some paths only ("You cannot bypass or
   skip Bot Fight Mode using WAF custom rules or Page Rules"). Access still guards every page.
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
3. **Under Attack Mode: off** ([docs](https://developers.cloudflare.com/fundamentals/reference/under-attack-mode/)).
   On the domain's overview page, in **Quick Actions**, check that **Under Attack Mode** is off.
4. If **Block AI bots** or **AI Crawl Control** is on (**Security** → **Settings**), leave it for
   now. After an officer connects Claude.ai or ChatGPT, look in **Security** → **Events**: if it
   blocked their requests to the agent paths, turn it off. The step 10 check runs from your
   computer and can't see a block that only hits their servers.

You should see the skip rule first in the list. Access still checks the service token on
`/api/ingest/` and `/api/agent/`; the rule only turns off the bot checks.

## 7. Never cache the agent paths

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply. It cannot read back whether the rule says **Bypass cache**: check it in the dashboard.*

([docs](https://developers.cloudflare.com/cache/how-to/cache-rules/create-dashboard/))

Cloudflare doesn't cache these answers by default, and the dashboard marks them `no-store`. This
rule makes sure a broader cache rule can never catch them. In your domain: **Caching** → **Cache
Rules** → **Create rule**:

- **Rule name:** `Agents and services: bypass cache`.
- **Custom filter expression** → **Edit expression**: the same expression as in step 6.
- **Cache eligibility:** **Bypass cache**.
- **Place at:** last. **Deploy**.

You should see the rule at the bottom of the cache rules.

## 8. Turn off Rocket Loader and Email Obfuscation

*Automated by [`scripts/setup`](fresh-install.md#install-with-scriptssetup) apply.*

Both change the page's HTML on the way through. The consent page (`/oauth/authorize`) allows no
outside scripts and has hidden form fields that must arrive unchanged. Add this rule
([docs](https://developers.cloudflare.com/rules/configuration-rules/create-dashboard/)). In your
domain, **Rules** → **Overview** → **Create rule** → **Configuration Rule**:

- **Rule name:** `Consent page: no rewriting`.
- **Edit expression:**
  ```
  (http.host eq "<your-hostname>" and http.request.uri.path eq "/oauth/authorize")
  ```
- Add the settings **Rocket Loader**: off and **Email Obfuscation**: off. **Deploy**.

You should see the configuration rule deployed. The rule is enough on its own. If nothing else on
your domain needs the two features, you may also turn both off for the whole domain: Rocket Loader
under **Speed** → **Settings** → **Content Optimization**
([docs](https://developers.cloudflare.com/speed/optimization/content/rocket-loader/enable/)), and
Email Address Obfuscation under **Security** → **Settings**, filter **Client-side abuse**
([docs](https://developers.cloudflare.com/waf/tools/scrape-shield/email-address-obfuscation/)).

## 10. Check it from outside

*`scripts/setup verify` runs these checks in-process, with the services token from `secrets/admin/`, together with the backup store and host checks ([step H](fresh-install.md#h-check-the-whole-install-verify)). The command below remains the way to run them alone.*

Run this after [installation verification](fresh-install.md#8-verify-the-installation).
It needs the dashboard running.

`mcp-check`, built into the dashboard, calls your site the way agents and bots do and reports any
Cloudflare setting that gets in the way. On the server, in `<install-dir>/server/deploy`
(or your chosen checkout location):

```sh
export CF_ACCESS_CLIENT_ID='replace-with-service-token-client-id'
read -rs CF_ACCESS_CLIENT_SECRET && export CF_ACCESS_CLIENT_SECRET   # paste the secret, press Enter
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml run --rm --no-deps \
  -e CF_ACCESS_CLIENT_ID -e CF_ACCESS_CLIENT_SECRET --entrypoint /app/dashboard dashboard \
  mcp-check https://<your-hostname>
```

(The `read -rs` line needs the `bash` shell, the default on Raspberry Pi OS.) You should see it
end with:

```
9 passed, 0 warnings, 0 failed
```

It checks that the agent paths and the Google Calendar hook get through (step 4), the consent page
meets the PIN sign-in (step 3), and the service token gets through (step 5). Each failure names the
step to fix. Without the two service-token variables it reports `8 passed` and an `INFO` line about the token; that is
fine for a first check.

Then connect an agent as an officer, for example with Claude Code:
`claude mcp add --transport http cseed https://<your-hostname>/mcp`. The browser shows the PIN
sign-in, then the dashboard's sign-in, then **Allow** ([MCP agents](../mcp.md#connecting)).

[Return to installation verification](fresh-install.md#8-verify-the-installation).

## 11. Optional: let the dashboard manage officers

`scripts/setup apply` now does this step: see [Done by setup](#done-by-setup) just below. The
by-hand sections after it are the fallback, and the reference for what setup does.

Off until its token is on the host. Once on, inviting, adding, turning off or removing an
officer, or changing the email they sign in with (their **School email**, or their **Personal
email** when **Use personal email for sign-in** is ticked), updates Cloudflare by itself: the email
goes into, or out of, an Access group of the dashboard's own, and someone turned off also has
their open Cloudflare session ended. It is for officers only. It never reads or changes the
`Officers` or `Launchpad` groups or any other.

**`Officers` stays your break-glass list.** The dashboard writes only its own group. The
`Officers` group you typed by hand is never read or changed by the dashboard or by setup, and the
`Officer Dashboard` policy keeps allowing it. Keep your own email and the other owners' in it: if
the sync ever makes a mistake, is paused, or its token expires, the people in `Officers` still
get their sign-in code.

How it stays safe:

- It writes **one group**, named by its ID in `CLOUDFLARE_ACCESS_SYNC_GROUP_ID`, and only removes
  emails it added itself. Your own email stays in `Officers` by hand, so the dashboard can't lock
  you out.
- A change bigger than a few people is **held** until someone with **Approve sign-in changes** (owners have every permission) approves it in the **Cloudflare access** panel (Settings → Sign-in list; the Officers page shows a red line linking there while anything waits):
  removing over 3 officers' emails, or over a quarter of the dashboard's emails, within 24 hours
  (one at a time counts too; so does clearing or changing an officer's email), or over 10
  additions at once. Invites expiring or being revoked don't count. While removals wait, new officers
  are still added and expired invites still leave. Also held: a database with no active owner, a
  change that would empty the group (or leave only the setup placeholder), and any removal after the group was edited outside the
  dashboard (or the database was restored from a backup). On a very small club the quarter rule
  counts at least four emails: with one to three people, turning one off goes through on its
  own, but a second within 24 hours, or emptying the group, waits for approval.
- An email in the group that the dashboard didn't record (for example after a database restore)
  is never removed by the dashboard on its own. The Officers page lists it under **Still in the
  group, not managed by the dashboard**, marks the person **Still in Cloudflare: remove by hand**,
  and sends an alert: remove it in Cloudflare yourself, or an owner can
  [take it over](#take-over-emails-after-a-restore).
- Every write is read back. Anything unexpected **pauses** the sync and sends an alert; it never
  writes a second time to fix a surprise.
- After you edit the group by hand, the **Cloudflare access** panel and the Officers page say so until
  someone with **Approve sign-in changes** presses **I have checked it** (or approves the changes that
  wait on it). Another edit raises it again. The panel counts the include rules that aren't plain
  emails but doesn't list them, the exclude and require rules or the group's name: check those in
  Cloudflare first.
- Someone you remove from the group by hand stays removed and is flagged on the Officers page.
  Someone with **Approve sign-in changes** can press **Restore access** on that officer or invite (an owner's email needs an owner).

### Done by setup

`scripts/setup preview` shows these pieces and `scripts/setup apply` makes them, on a new install
and on one that is already running:

| Piece | What setup does |
| --- | --- |
| The dashboard's own Access group | Creates `Officer Dashboard sign-in emails`. Cloudflare will not create an empty group, so it starts with one placeholder, `nobody@officer-dashboard.invalid`: an address that cannot receive mail, so it lets nobody in. The dashboard never removes it, because it only removes emails it added itself, and lists it under **Still in the group, not managed by the dashboard**. Leave it there: editing the group by hand makes the dashboard hold its next removals for an owner |
| The `Officer Dashboard` allow policy | A new install gets the group in the policy when setup creates it. On an existing install setup **adds this one group** to the policy, beside `Officers` and `Launchpad`, and changes nothing else. It is the only change setup ever makes to an Access policy that exists; it never removes an include |
| The sync's token | You create it (setup cannot: see below) and pass its file with `--access-sync-token-file`. Setup installs it as `secrets/app/cloudflare-access-sync-token`, owner `10001:10001`, mode `0400`. It is never printed and never given on a command line |
| `dashboard.env` | Writes `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_GROUP_ID` and `CLOUDFLARE_ACCOUNT_ID` together, only once the group, the policy and the token file are all in place, so the dashboard is never left with a partial set |
| Access verification | Writes `CLOUDFLARE_ACCESS_TEAM_DOMAIN`, `CLOUDFLARE_ACCESS_AUD` and `CLOUDFLARE_ACCESS_SERVICE_AUD` together (step 5, "origin assertion verification"), with `CLOUDFLARE_ACCESS_MODE=report` when no mode is set, so the first restart refuses nobody. A mode that is set is never changed. With them the dashboard also learns which email a person signed in to Cloudflare with |

**Why you create the token.** A token that can create other tokens needs Cloudflare's
**API Tokens: Edit** permission (the "Create Additional Tokens" template) or **Account API
Tokens: Edit**. Either lets its holder mint a token with any permission you have, which is far
more than setup's token should carry. So setup never mints the sync's token: you make it once,
with the single permission in [Create its token](#create-its-token), and hand setup the file.
The setup token itself needs nothing new for this step: **Access: Groups Edit** and
**Access: Policies Edit** were already on its list.

Make the token as [Create its token](#create-its-token) says, then:

```sh
nano <values-dir>/cloudflare-access-sync-token      # paste the token, one line
chmod 600 <values-dir>/cloudflare-access-sync-token
<install-dir>/scripts/setup preview --token-file <values-dir>/cloudflare-token
<install-dir>/scripts/setup apply --token-file <values-dir>/cloudflare-token \
  --access-sync-token-file <values-dir>/cloudflare-access-sync-token
```

`--token-file` is setup's own token ([fresh-install step C](fresh-install.md#c-preview-cloudflare-preview));
the two must be different tokens, and setup refuses the same one twice, or the analytics token
(`CLOUDFLARE_API_TOKEN`). On an existing install the plan has two steps and nothing else:

```text
 1. create Access group Officer Dashboard sign-in emails for the dashboard's sync, holding only the placeholder nobody@officer-dashboard.invalid
 2. add Access group Officer Dashboard sign-in emails in Officer Dashboard, to its allow policy, keeping every rule it has
```

After the steps it prints two sections, **Access verification in dashboard.env** and **Sign-in
email sync**, with one line per setting (`update`, `exists`, or why it was not written). Run it
again at any time: a second run changes nothing. Then restart the dashboard
([fresh-install step F](fresh-install.md#f-start-the-stack)) and go to
[Start syncing](#start-syncing).

Cases setup leaves to you, each with its own line saying what to do:

- **Without `--access-sync-token-file`** it still makes the group and adds it to the policy, and
  prints `missing  secrets/app/cloudflare-access-sync-token`. The sync stays off and nothing of
  it is written; run `apply` again with the file when you have the token.
- **The allow policy is shared.** If `Officers and Launchpad` is a reusable policy that other
  Access applications use too, adding the group there would let those people into the other
  applications. Setup does not edit it and says so: add a second **Allow** policy to
  `Officer Dashboard` that includes only the new group, then run `apply` again.
- **The allow policy is not the one this guide describes** (another group or an email rule was
  added by hand). Setup adds nothing to it: add the group yourself as in the by-hand section
  below, then run `apply` again.
- **Someone edits the policy while setup runs.** Cloudflare's API offers no conditional
  update for Access policies (no ETag, If-Match or version on either policy endpoint; API
  reference checked 2026-12-01). So setup reads the policy, prepares its write, reads it
  again just before sending, and refuses with nothing sent if anything differs. A rule added
  in the dashboard after that last read and before the write lands would still be
  overwritten: the window is narrowed to that one round trip, not closed. Do not edit the
  policy while `apply` runs.
- **You already set the sync up by hand** on a group with another name, such as
  `Officers (dashboard)`. Pass `--signin-group "Officers (dashboard)"` to `preview` and `apply`
  and setup adopts that group. Settings already in `dashboard.env` are kept, never replaced.

`scripts/setup verify` checks the host side afterwards: both sets of settings are whole, the
token file is there for UID 10001 with mode 0400, and it is not the analytics token.

### Create the group and add it to the policy

By hand, when you are not using setup:

1. **Access controls** → **Policies** → **Rule groups** → **Add a group**. Name it
   `Officer Dashboard sign-in emails`. Leave **Include** empty for now: the dashboard fills it. **Save**.
   If Cloudflare won't save a group with no rule, add your own email under **Include** →
   **Emails**. The dashboard leaves it alone: it isn't one the dashboard added, so it's never
   removed, and the switch-on preview lists it as already in the group. Don't add anything that
   isn't an email: the dashboard refuses to start on a group holding other kinds of rule, or one
   named `Officers` or `Launchpad`.
2. Open the group again and copy its **ID** from the page address (the part after `groups/`, a
   UUID such as `3f2c1a9e-…`).
3. **Access controls** → **Applications** → `Officer Dashboard` → **Policies** →
   `Officers and Launchpad` → add one more **Include** → **Rule group** →
   `Officer Dashboard sign-in emails` → **Save**. Include rules are alternatives, so `Officers` keeps working.

Keep everyone you already have in `Officers` for now. When the sync is running you can take
officers out of `Officers` by hand so the dashboard fully controls them. Keep yourself and the
other owners in `Officers`.

### Create its token

You do this part with or without setup.

**My Profile** → **API Tokens** → **Create Token** → **Create Custom Token**
([docs](https://developers.cloudflare.com/fundamentals/api/get-started/create-token/)):

- **Token name:** `officer-dashboard access sync`.
- **Permissions:** **Account** → **Access: Groups** → **Edit**. Nothing else.
- **Account Resources:** **Include** → your account only.
- **Client IP Address Filtering:** your server's public address, if it has a fixed one.
- **TTL:** one year. The Officers page warns 30 days before it ends.

With only that permission the dashboard adds and removes people, but can't end the open
Cloudflare session of someone it removes: their browser stays signed in to Cloudflare until the
session expires (up to a month; the dashboard itself still refuses them at once). That is
expected with this token, so the Officers page shows no warning for it: each skipped session
ending is in the audit log (`access.revoke_skipped`). The dashboard never asks for more than you
give it.

#### Optional: let it end sessions too

Ending a session needs a broader permission. The narrowest one Cloudflare's reference lists for
[revoking a user](https://developers.cloudflare.com/api/resources/zero_trust/subresources/organizations/methods/revoke_users/)
is **Account** → **Access: Organizations** → **Edit** ("Access: Organizations Write"). Add it only
if you accept what a leaked token could then also do: **edit your Zero Trust organization**,
including its sign-in and session settings, and **end anyone's Access sessions** in the account,
in every Access application. Run `access-sync check` afterwards: it says whether revoking is
allowed.

Use a new token for this. Never reuse `CLOUDFLARE_API_TOKEN` (analytics) or setup's token: the
dashboard refuses to start if the two are the same.

With setup, save the token in `<values-dir>/cloudflare-access-sync-token` and pass it to
`scripts/setup apply --access-sync-token-file` ([Done by setup](#done-by-setup)); skip the rest
of this section and [Turn it on](#turn-it-on).

By hand, put the token in a file beside the other app secrets, readable only by the app user:

```sh
cd <install-dir>/server/deploy
read -rs TOKEN && printf '%s' "$TOKEN" > secrets/app/cloudflare-access-sync-token && unset TOKEN
sudo chown 10001:10001 secrets/app/cloudflare-access-sync-token
sudo chmod 0400 secrets/app/cloudflare-access-sync-token
```

### Turn it on

By hand (setup writes these three lines itself). Add three lines to `dashboard.env` (all three,
or none: a partial set stops startup):

```sh
CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE=/run/secrets/app/cloudflare-access-sync-token
CLOUDFLARE_ACCESS_SYNC_GROUP_ID=<the group ID from above>
CLOUDFLARE_ACCOUNT_ID=<your account ID>
```

`CLOUDFLARE_ACCOUNT_ID` may already be there for analytics. The token is read from the file only;
`CLOUDFLARE_ACCESS_SYNC_TOKEN` set directly stops startup.

Restart the dashboard, then check the token from the server:

```sh
docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml exec dashboard \
  /app/dashboard access-sync check
```

It prints whether the token is active and when it expires, whether it can read the group, and
whether it may end sessions (it asks Cloudflare to end the session of
`access-sync-check@example.invalid`, an address that can't exist). `revoke: REFUSED (HTTP 403)`
means removed officers keep an open session until it expires, as described above.

`dashboard access-sync plan` prints what the next pass would add, remove and hold. It sends GET
requests only and changes nothing in Cloudflare. Like every `dashboard` command, it first brings
the database file up to date, so on a database copy from an older version it applies the
missing migrations; run it inside the running container, on the live database.

### Start syncing

Setup never starts the sync: someone with **Approve sign-in changes** (owners have every permission) does, in the dashboard, after looking at the first pass.

Fill in each officer's **School email** on the Officers page first: the **Cloudflare access** panel
in Settings → Sign-in list counts who still has no sign-in email. People with no email are left alone, and Cloudflare stays managed
by hand for them.

The first pass after you turn it on is a preview. As an owner (or with **Approve sign-in changes**), open **Cloudflare access** on the
Officers page, check who it would add (emails from invites, and addresses that look like another
person's alias, are marked), and press **Start syncing**. Inviting someone always needs their
school email.

### When an invitee gets no sign-in code

Cloudflare's sign-in page says a code was sent whether or not the email is allowed, so "no code"
can mean refused or not delivered. Check in this order (all read-only):

1. **Is the email in the dashboard's group?** Zero Trust → Access controls → Rule groups →
   **Officer Dashboard sign-in emails** (its ID is the one on the Officers page,
   `CLOUDFLARE_ACCESS_SYNC_GROUP_ID`). The Officers page lists invite emails under **Granted
   through invites** once a pass has written them and read them back. If an email is listed there
   but not in the group, someone removed it after it was added: the next pass lists it under
   **Removed in Cloudflare by hand** (the dashboard never puts it back on its own; **Restore access** does).
2. **Does the Officer Dashboard application let that group in?** Its Allow policy must include
   the rule group **Officer Dashboard sign-in emails** (beside `Officers` and `Launchpad`).
   `scripts/setup preview` checks it (the **Sign-in group in the policy** line). The dashboard
   itself can't: its token can only edit groups.
3. **Is One-time PIN the application's login method?** Applications → **Officer Dashboard** →
   Login methods: only **One-time PIN**, with instant authentication on (step 3). If people in
   `Officers` get a code, this is fine.
4. **Did they type exactly that address?** Cloudflare matches the address typed on its sign-in
   page against the group. An alias of the same inbox (another domain spelling, a `+tag`, dots)
   is a different address to Cloudflare.
5. **Was the code delivered?** Zero Trust → Logs → Access → Authentication logs, filtered to
   the email. Then ask them to check spam or quarantine: school mail systems sometimes hold
   Cloudflare's code emails.

### Take over emails after a restore

A database restore, including the updater's own automatic rollback after a failed update, can
leave emails in the dashboard's group that the restored database has no record of. The dashboard
never removes those on its own, so someone turned off since keeps their place in the group. An
owner can hand such emails back to the dashboard instead of removing them in Cloudflare by hand.

**Don't take over anyone you added to this group by hand on purpose.** Once taken over, the
dashboard removes an email when it matches no active officer: that is the point.

1. As an owner, open **Cloudflare access** in Settings → Sign-in list. **Take over emails the dashboard
   has no record of** lists every plain email in the group that it doesn't record, as of the
   sync's last read of the group (or the read-back of its own last write), with who it belongs to
   (an active officer, a pending invite, someone turned off, or no one) and what would happen to
   it. The list shows whatever its age; only taking over is refused when it is old (below).
2. Tick each email you mean, by name (at most 10 at a time; there is no "select all"), and press
   **Review take-over**.
3. The confirmation spells out what happens next: which emails stay (an active officer's or a
   live invite's: managed by the dashboard from then on, and removed once they no longer belong),
   which **will be removed from Cloudflare at the next pass because they match no active
   officer** (and their sessions ended if the token allows it), whether that removal is held for
   now, and which are owners' emails (active or not), which are taken over but never removed while
   they are owners. Type the phrase it asks for, such as `take over 2`. If what it said no
   longer holds when you confirm (a hold has lapsed or now applies, or the list changed), the
   take-over is refused and asks you to look again.

What the take-over does and doesn't do:

- It changes nothing in Cloudflare. It records the emails as the dashboard's own; the sync's next
  pass acts on them with every usual check. A removal counts toward the hold like an officer's:
  more than 3 at once or within 24 hours, or over a quarter of the dashboard's emails, is held.
  A held removal waits while the hold's reason applies: one held by the 24-hour rule goes on its
  own as soon as fewer removals fall within the last 24 hours, at the latest 24 hours after the
  most recent one, which can be within hours (sooner still if someone presses **Approve these
  changes**); one held because the group was edited outside the dashboard or the database was
  restored waits for **Approve these changes**. Release it now if you're not sure. It never removes an owner's email while they are an owner.
- It only offers plain email rules from the dashboard's own group, as the sync last read it (after
  its own last write). Taking over is refused while the sync is paused, not started or failing,
  and when that read is more than 15 minutes old; only that last refusal asks the sync for a fresh
  read, so look again in a minute. If the list changed since you looked (someone new in the group,
  or someone in the list turned on or off), it refuses and asks you to look again.
- It never touches `Officers`, `Launchpad` or any other group, or a rule that isn't a plain email.
  Only an owner can do it, in the browser: nobody else, whatever their permissions, and not an agent or a service token.
- Every take-over is in the audit log (`access.taken_over`, with the owner, each email and what it
  leads to), and owners get an alert with the counts (no email in it). The panel shows each
  taken-over email as **Taken over by** the owner.

**Undo.** Until a pass starts removing an email, an owner can press
**Release** beside it: it goes back to "not recorded" and the dashboard leaves it alone again.

- For an email someone still holds, Release first reads the group in Cloudflare. If someone has
  removed the email there by hand since, Release is refused and the email stays out: the next
  pass marks it removed by hand. While the sync is paused, or waiting after a failed or limited
  call to Cloudflare, such a Release is refused: resume first, or try again later. An email nobody
  holds can be released at any time. A hand removal made in the instant between that read and
  the release is not seen.
- If the dashboard has since recorded the email as its own (it added it again, or confirmed it in
  the group after a pass stopped part-way), it can't be released: turn the person off to take
  access away.
- Once an email is removed, there is nothing to release: give the person access again by setting
  their school email (or ticking **Use personal email for sign-in**) on the Officers page (turning
  them back on, if they were turned off), or by sending an invite with it.

### Pause, roll the token, turn it off

- **Pause:** someone with **Approve sign-in changes** presses **Pause sync** in the **Cloudflare access** panel (Settings → Sign-in list). Nothing reaches Cloudflare
  until someone with that permission resumes it, across restarts too. Only a write already on its way
  is finished, with its read-back.
- **Roll the token** (a leak, or the expiry warning): **API Tokens** → the token → **Roll**,
  write the new value to the file as above, restart the dashboard.
- **Turn it off:** remove `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE` and
  `CLOUDFLARE_ACCESS_SYNC_GROUP_ID` and restart. Keep `CLOUDFLARE_ACCOUNT_ID`: analytics and the
  membership mirror use it. Nothing in Cloudflare is undone; the dashboard's group just stops
  changing. Remove the group from the policy if you no longer want it to let anyone in.
- **An emergency removal:** take the person out of the group in Cloudflare, **and turn them off
  in the dashboard**. The dashboard leaves a hand removal removed and flags it, and it reads the
  group again just before each write, but a hand edit made while its write is in flight can
  still be overwritten (Cloudflare offers no way to detect that). Turning them off makes sure the
  next pass wants them out too, and that pass finishes the removal: it records it and ends their
  Cloudflare session if the token may. It doesn't count toward the 24-hour hold.

What the token could do if it leaked: add any email to any Access group in the account, or
empty a group. With the optional session permission, also edit your Zero Trust organization's
sign-in and session settings and end anyone's Access sessions in the account. It still doesn't
get anyone past the dashboard's own Discord sign-in. Keep it to one account, add the IP filter where you can, and roll it if in doubt.
