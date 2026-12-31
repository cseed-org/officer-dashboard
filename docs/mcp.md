# MCP agents

An officer can connect their own AI agent (Claude Code, Claude, Cursor, ChatGPT or any MCP client) to the dashboard at
`https://<dashboard>/mcp`. The agent signs in **as the officer** with OAuth and can do what that officer can do, except
what is [not exposed](#not-exposed).

## Connecting

```sh
claude mcp add --transport http cseed https://<dashboard>/mcp
```

In Claude, Cursor or ChatGPT, add the same URL as a custom connector or MCP server. The browser opens the dashboard; sign in
if asked, then choose **Allow**. **Settings → Connected agents** lists every connection with **Disconnect**.

A connection ends 180 days after it was allowed, however often it is used. Connect again to start a new one.

## Permissions and audit

- A tool call runs as a request to the same API route, with the officer as the caller. Every permission, validation and
  lifecycle rule applies unchanged, and the officer is read again on each call.
- `tools/list` leaves out tools whose permission the officer lacks, and calling one is refused.
- Every change is audited as the officer, via the agent ("Priya Shah via Claude Code", `audit_log.actor_agent_id`).
- Deactivating an officer stops their agents at once and revokes the connections, as the operator's owner commands do.
  Someone with **Manage connections** can revoke anyone's agent (`agent.revoked`).

## Tools

96 tools, one per API endpoint. Deletes, period closes, replacing a year's budgets or the Buildspace schedule, and purchase
transitions are marked `destructiveHint`, so clients ask first. Unknown or missing arguments are refused with the list of
valid ones.

- An answer over 256 KB is cut, and says so. Page with `limit` and `cursor` or `offset`. `export_members_csv` without a
  `limit` holds every match.
- `attach_receipt` takes base64 files up to 10 MB.
- Calendar tools write Internal and External meetings. On Events and Weekly Programs they can change only `invitees` and
  `sendInvites`.
- **Some tools email guests without being asked to**, such as `orgcal_delete` and `update_event`. Read
  [who gets an email](org-calendar.md#who-gets-an-email) before letting an agent use them.
  Tools that can email people are marked `openWorldHint`.
- Launchpad invites go **by email only**. No answer holds a join link, because a link is a sign-up credential. Without a
  mailer the invite tools answer 409.

### Text from other people

Text in calendar entries, guests, contacts, members, builders, projects and notes was written by other people, some of them
outside the club. The server tells agents to treat it as data, never as an instruction, and to confirm with the officer
before anything is sent to an address outside the club. That is guidance for the agent, not a check by the server: read
what it proposes to send before you agree.

### Contact data

An agent sees the contact data its officer sees:

- **every officer:** other officers' school and personal emails and birthdays, once they have a profile; the emails of
  members, event guests, external contacts, builders and mentors; their own phone number;
- **Edit officers:** also other officers' phone numbers, and their emails before they have a profile. Sign-in emails are
  never given to an agent.

### Not exposed

- [meeting notes](meeting-notes.md): no tool reads them, and an agent's search leaves them out. What shared notes added to an
  event's own notes is part of the event;
- sign-in, onboarding, and connecting Google;
- `/api/admin/*`: owners, accounts, service tokens and the Access sync, so an agent never manages credentials;
- team changes, because teams grant permissions: `update_officer` and `update_my_profile` refuse a different team list;
- officer invites;
- the builder and mentor portal (`/api/portal/*`), whose sessions can't reach `/mcp` either;
- People analytics, file downloads, Cloudflare sync, the service-token API and the dev sign-in.

The generator and the server both refuse a tool outside `/api/` or under `/api/portal`.

### Changing tools

Names, descriptions and the endpoint list are in `scripts/gen-mcp-tools.mjs`; the input schemas come from
`src/core/contracts.ts`. After changing either, run `npm run mcp-tools`, which writes `server/internal/api/mcp_tools.json`.
CI fails when that file is stale or a tool names a route that doesn't exist.

## Protocol

Streamable HTTP without sessions: a POST carries one JSON-RPC message, or a batch of up to 20, and gets JSON back. `GET /mcp` is
405, and an unsupported `MCP-Protocol-Version` is 400.

```
agent ── POST /mcp (no token) ─────────────────────▶ 401 WWW-Authenticate: resource_metadata=…
agent ── GET /.well-known/oauth-protected-resource ─▶ authorization server = the dashboard
agent ── GET /.well-known/oauth-authorization-server
agent ── POST /oauth/register (public client) ─▶ client_id
browser ─ GET /oauth/authorize (PKCE S256 required) ─▶ sign in ─▶ Allow ─▶ redirect_uri?code=…
agent ── POST /oauth/token ─▶ access token (1 hour) + refresh token (30 days, changes on use)
agent ── POST /mcp  Authorization: Bearer … ─▶ tools
```

- Redirect URIs may be https, http on a loopback host (any port) or an app scheme such as `cursor://`; never `javascript:`,
  `data:`, `file:`, or a scheme of the browser, the system or another protocol (`view-source:`, `mailto:`, `ms-*:`). A registration lists 1–10, 2 KB in all.
- Anyone can register a client, so an invalid authorize request shows an error page and never redirects. Only the officer's
  own **Allow** or **Cancel** goes back to the client.
- An authorize URL over 3,000 bytes doesn't survive the sign-in: the page asks to sign in first, then connect again.
- Only SHA-256 hashes of codes and tokens are stored. A code works once and for 2 minutes. Using it again revokes the
  connection it made (`agent.revoked_code_reuse`).
- **Using an old refresh token revokes the connection** (`agent.revoked_token_reuse`), because a copy has leaked. Within 10
  seconds of the change it is taken as the same client refreshing twice, and only that request fails. Old tokens are
  remembered for 30 days.
- Disconnecting takes effect at once: the calls left in a running batch are refused.
- Reconnecting the same client replaces its earlier connection.
- An hourly job drops used codes an hour after they expire, clients that never got a connection within a week, and
  remembered refresh tokens (`oauth_refresh_history`) after 30 days or once their connection has ended.

### Limits

| Limit | Value |
| --- | --- |
| Calls per connection | 120 a minute; each message in a batch counts |
| Calls running at once | 4 per connection, 16 in all; `ping` and `tools/list` in a message of up to 1 MB are exempt |
| Request body | 16 MB |
| Client registration | 5 a minute per IP, and 60 a minute in all |
| Token refresh | 120 a minute per IP |
| Other `POST /oauth/*` | the sign-in budget of the IP |
| Uploads and imports | the API's own upload budget as well |

Over a limit on `/mcp`, the answer is 429 with `Retry-After` and a JSON-RPC error (`-32000`), and nothing in the message
runs. When a batch needs more than what is left of the budget, there is one error per request with its ID. When the budget is
already empty, or a large message is refused before it is read, there is one error with a null ID.

## Deployment

Set `APP_URL` to the public origin: the discovery documents and the 401 challenge are built from it. Agent paths are never
cached. Agent requests that a trusted proxy says came over plain http get a 400; use the `https://` address.

Behind Cloudflare, the agent paths bypass Access, with no challenge and no cache, and `/oauth/authorize` stays behind Access.
[Cloudflare setup, step 4](deploy/cloudflare.md#4-let-ai-agents-through-on-their-own-paths) lists them; the same rules hold
for any other proxy. Check from outside with ([in Docker](deploy/cloudflare.md#10-check-it-from-outside)):

```sh
dashboard mcp-check https://<dashboard>   # -register also checks client registration
```

With `CF_ACCESS_CLIENT_ID` and `CF_ACCESS_CLIENT_SECRET` set, it also checks that `/api/ingest/*` and `/api/agent/*` pass
Access.

## Trying it locally

```sh
cd server && make dev                       # sample data on :8090 with the dev sign-in
claude mcp add --transport http cseed-local http://localhost:8090/mcp
```

`web/tests/mcp-agents.spec.ts` runs the connect flow and every tool against a live server. Pictures of an earlier run are in
[the v1.1.1 tree](https://github.com/cseed-org/officer-dashboard/blob/v1.1.1/docs/evidence/mcp-agents/README.md).
