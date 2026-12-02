# API contract

The UI and the backend meet at `src/core/contracts.ts`: every request body, query string
and response is a zod schema there with its TypeScript type inferred under the same name.
`ENDPOINTS` in that file is the machine-readable version of the table below. CI's contract
job (`scripts/contract-check.mjs`) runs a seeded Go server and validates every response against
these schemas; `gen-mcp-tools --check` and `TestMCPToolsMatchRoutes` fail if `ENDPOINTS` and
`routes.go` drift. `scripts/docs.test.mjs` checks that every endpoint path appears in these guides.

## Conventions

- JSON in and out. File uploads (CSV import, receipts) are `multipart/form-data`.
- **Money is integer cents** (`*Cents`). Format it in the UI with `formatCents` from `web/src/lib/format.ts`.
- **Rates** are fractions 0–1, or `null` when the denominator is zero ("no data", not 0%).
- **Event metrics** (`EventCounts`, computed by `eventCounts` in `server/internal/api/dto.go`):
  - `checkInRate` = checkedIn ÷ registered.
  - `reflectionRate` = `matchedReflections` ÷ checkedIn, where a reflection is matched when
    its email, trimmed and lower-cased, belongs to a checked-in guest.
  - Reflections without a matching check-in are counted in `unmatchedReflections` and left
    out of the rate. The UI should flag a non-zero value as a data problem, such as a missed
    door scan or a typo'd email.
- Dates are `YYYY-MM-DD`; datetimes are ISO 8601 with an offset.
- Cursor-paginated lists take `?cursor=&limit=` (`PageQuery`) and return `{ items, nextCursor }`.
  Members instead uses `offset`/`limit` and returns `total`, `limit` and `offset`; small
  collections such as Contacts and the Buildspace register return unpaginated `items` or a
  complete register without a cursor.
- Every JSON API error is an `ApiError` body: `{ error: { code, message, details? } }`, with status
  400 `bad_request` (zod `flatten()` in `details`), 401 `unauthenticated`, 403 `forbidden`,
  404 `not_found`, 409 `conflict` / `invalid_transition` / `over_tolerance`, 422 `import_failed`,
  429 `rate_limited` (with `Retry-After`). Rate-limited `/auth/*` and `/oauth/*` responses are
  plain text; `/mcp` rate-limit errors use JSON-RPC.
- Every response to a signed-in session carries `X-Perm-Version`, a 16-hex fingerprint of the
  user's role, owner flag, team memberships and every team's design switch, computed on each
  request. The web client compares it with
  the version its `/api/me` was loaded with and refetches `/api/me` when it differs (see
  [roles and permissions](roles-and-permissions.md#permission-changes-apply-at-once)).
- CI validates seeded Go responses against these schemas with `scripts/contract-check.mjs`;
  run it locally with `npm run contract-check`.

## Auth column

| Value | Meaning |
| --- | --- |
| public | No session needed. |
| owner | Active dashboard owner (`isOwner=true`, role leadership). Owner-only operations recheck authorization inside the transaction. |
| officer | Any signed-in, active officer, director, or leadership user. |
| director | Director or leadership; officers get 403. `/api/admin/*` is enforced by the middleware, the rest by a role check in the handler (`c.director()`). |
| token:&lt;scope&gt; | `Authorization: Bearer <service token>` with that scope (issued on `/officers?tab=tokens`). No session. |
| portal / portal:builder / portal:mentor | A Launchpad portal session (`cseed_launchpad` cookie, `__Host-` over HTTPS) for any, a builder, or a mentor account. Never an officer session: officer cookies get 401 here, and portal cookies get 401 on every officer endpoint. |

## Endpoints

| Method | Path | Auth | Query | Body | Response |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/members` | officer | `MembersQuery` | — | `MembersResponse` |
| GET | `/api/members/export` | director | `MembersQuery` | — | CSV |
| GET | `/api/members/:id` | officer | — | — | `MemberResponse` |
| PATCH | `/api/members/:id` | director | — | `MemberUpdateRequest` | `MemberResponse` |
| POST | `/api/cloudflare/sync` | director | — | — | `CloudflareSyncResponse` |
| GET | `/api/cloudflare/widgets` | officer | — | — | `CloudflareWidgetsResponse` |
| GET | `/api/health` | public | — | — | `HealthResponse` |
| GET | `/api/me` | officer | — | — | `MeResponse` |
| GET | `/api/me/stats` | officer | — | — | `MyStats` |
| GET | `/api/club/settings` | officer | — | — | `ClubSettings` |
| PUT | `/api/club/settings` | leadership | — | `ClubSettingsUpdate` | `ClubSettings` |
| GET | `/api/subteams` | officer | — | — | `TeamsResponse` |
| POST | `/api/subteams` | leadership | — | `TeamWriteRequest` | 201 `TeamResponse` |
| PATCH | `/api/subteams/:id` | leadership | — | `TeamUpdateRequest` | `TeamResponse` |
| DELETE | `/api/subteams/:id` | leadership | `reassignTo` | — | 204, no body |
| PUT | `/api/subteams/:id/permissions/:permission` | Admin and the permission being granted | — | — | `{permissions: Permission[]}` |
| DELETE | `/api/subteams/:id/permissions/:permission` | Admin and the permission being revoked | — | — | 204, no body |
| POST | `/api/org-setup/complete` | leadership | — | — | `OrgSetupCompleteResponse` |
| GET | `/api/org-setup/progress` | leadership | — | — | `OrgSetupProgress` |
| PUT | `/api/org-setup/progress` | leadership | — | `OrgSetupProgressPut` | `OrgSetupProgress` |
| GET | `/api/org-setup/sign-in-email` | leadership | — | — | `SignInEmailResponse` |
| PUT | `/api/org-setup/sign-in-email` | leadership | — | `SignInEmailPutRequest` | `SignInEmailResponse` |
| GET | `/api/me/prefs` | officer | — | — | `WidgetPrefs` |
| PUT | `/api/me/prefs` | officer | — | `PrefsUpdate` | `WidgetPrefs` |
| GET | `/api/me/calendar-widget` | officer | — | — | `CalendarWidgetOptions` |
| PUT | `/api/me/calendar-widget` | officer | — | `CalendarWidgetUpdate` | `CalendarWidgetOptions` |
| GET | `/api/calendar/feed` | officer | `start`, `end`, `sources` | — | `CalendarFeed` |
| GET | `/api/me/calendar-emails` | officer | — | — | `CalendarEmailsResponse` |
| POST | `/api/me/calendar-emails` | officer | — | `CalendarEmailCreateRequest` | `CalendarEmailResponse` |
| PATCH | `/api/me/calendar-emails/:id` | officer | — | `CalendarEmailUpdateRequest` | `CalendarEmailResponse` |
| DELETE | `/api/me/calendar-emails/:id` | officer | — | — | `OkResponse` |
| GET | `/api/invites` | director | — | — | `InvitesResponse` |
| POST | `/api/invites` | director | — | `InviteCreateRequest` | `InviteResponse` |
| PATCH | `/api/invites/:id` | director | — | `InviteUpdateRequest` | `InviteUpdateResponse` |
| DELETE | `/api/invites/:id` | director | — | — | `OkResponse` |
| GET | `/api/officers` | officer | — | — | `OfficersResponse` |
| GET | `/api/officers/:id` | officer | — | — | `OfficerResponse` |
| GET | `/api/officers/:id/activity` | officer | — | — | `OfficerActivityResponse` |
| PATCH | `/api/officers/:id` | director | — | `OfficerUpdateRequest` | `OfficerResponse` |
| GET | `/api/me/profile` | officer | — | — | `ProfileResponse` |
| PUT | `/api/me/profile` | officer | — | `ProfileUpsertRequest` | `ProfileResponse` |
| PUT | `/api/me/onboarding` | officer | — | `OnboardingSaveRequest` | `OnboardingResponse` |
| POST | `/api/me/onboarding/complete` | officer | — | — | `OnboardingCompleteResponse` |
| GET | `/api/me/calendar` | officer | — | — | `CalendarSettings` |
| PUT | `/api/me/calendar` | officer | — | `CalendarModeRequest` | `CalendarSettings` |
| POST | `/api/me/calendar/test` | officer | — | — | `CalendarTestResponse` |
| GET | `/api/me/calendar/google/connect` | officer | `next` | — | redirect to Google |
| DELETE | `/api/me/calendar/google` | officer | — | — | `CalendarSettings` |
| GET | `/auth/google/callback` | public (session) | — | — | redirect |
| GET | `/api/lookups` | officer | — | — | `LookupsResponse` |
| GET | `/api/overview` | officer | — | — | `OverviewResponse` |
| GET | `/api/search` | officer | `SearchQuery` | — | `SearchResponse` |
| GET | `/api/events` | officer | `EventsListQuery` | — | `EventsListResponse` |
| POST | `/api/events` | officer | — | `EventUpsertRequest` | `EventUpsertResponse` |
| GET | `/api/events/:id` | officer | — | — | `EventDetailResponse` |
| PATCH | `/api/events/:id` | officer | — | `EventPatchRequest` | `EventUpsertResponse` |
| DELETE | `/api/events/:id` | officer | — | — | `OkResponse` |
| GET | `/api/events/:id/cover` | officer | — | — | cover image bytes |
| PUT | `/api/events/:id/cover` | officer | — | multipart: `file` (JPG, PNG or WebP, ≤ 5 MB) | `EventUpsertResponse` |
| DELETE | `/api/events/:id/cover` | officer | — | — | `EventUpsertResponse` |
| GET | `/api/events/:id/metrics` | officer | — | — | `EventMetricsResponse` |
| POST | `/api/events/import` | officer | — | multipart: `CsvImportFields` + `file` | `CsvImportResponse` |
| POST | `/api/ingest/luma` | token:ingest:luma | — | `LumaIngestRequest` | `LumaIngestResponse` |
| GET | `/api/requests` | officer | `PurchaseRequestsListQuery` | — | `PurchaseRequestsListResponse` |
| POST | `/api/requests` | officer | — | `PurchaseRequestCreateRequest` | `PurchaseRequestResponse` |
| GET | `/api/requests/:id` | officer | — | — | `PurchaseRequestResponse` |
| PATCH | `/api/requests/:id` | officer | — | `PurchaseRequestUpdateRequest` | `PurchaseRequestResponse` |
| DELETE | `/api/requests/:id` | officer | — | — | `OkResponse` |
| POST | `/api/requests/:id/submit` | officer | — | — | `PurchaseRequestResponse` |
| POST | `/api/requests/:id/approve` | director | — | `PurchaseDecisionRequest` | `PurchaseRequestResponse` |
| POST | `/api/requests/:id/deny` | director | — | `PurchaseDenyRequest` | `PurchaseRequestResponse` |
| POST | `/api/requests/:id/transition` | director | — | `PurchaseTransitionRequest` | `PurchaseRequestResponse` |
| POST | `/api/requests/:id/attachments` | officer | — | multipart: `AttachmentUploadFields` + `file` | `AttachmentUploadResponse` |
| GET | `/api/attachments/:id` | officer | — | — | receipt bytes (streamed from Drive or disk) |
| GET | `/api/design-requests` | officer | — | — | `DesignRequestsListResponse` |
| POST | `/api/design-requests` | officer | — | `DesignRequestCreateRequest` | `DesignRequestResponse` |
| GET | `/api/design-requests/:id` | officer | — | — | `DesignRequestResponse` |
| PATCH | `/api/design-requests/:id` | officer | — | `DesignRequestUpdateRequest` | `DesignRequestResponse` |
| DELETE | `/api/design-requests/:id` | officer | — | — | `OkResponse` |
| POST | `/api/design-requests/:id/assign` | officer | — | `DesignAssignRequest` | `DesignRequestResponse` |
| POST | `/api/design-requests/:id/move` | officer | — | `DesignMoveRequest` | `DesignRequestResponse` |
| POST | `/api/design-requests/:id/approve` | officer | — | — | `DesignRequestResponse` |
| POST | `/api/design-requests/:id/comments` | officer | — | `DesignCommentRequest` | `DesignRequestResponse` |
| POST | `/api/design-requests/:id/files` | officer | — | multipart: `DesignFileUploadFields` + `file` | `DesignRequestResponse` |
| GET | `/api/design-files/:id` | officer | — | — | file bytes (streamed from Drive or disk) |
| GET | `/api/events/:id/design-request-draft` | officer | — | — | `DesignRequestDraftResponse` |
| POST | `/api/events/:id/design-requests` | officer | — | `DesignRequestFromEventRequest` (optional) | `DesignRequestResponse` |
| PUT | `/api/events/:id/design-need` | officer ² | — | `EventDesignNeedRequest` | `EventDesignNeedResponse` |
| GET | `/api/finance/summary` | officer | `FinanceQuery` | — | `FinanceSummaryResponse` |
| GET | `/api/finance/reports/:report` | officer | `FinanceReportQuery` | — | `FinanceReportResponse` or CSV ¹ |
| GET | `/api/finance/budgets` | officer | `FinanceQuery` | — | `BudgetsResponse` |
| PUT | `/api/finance/budgets` | director | — | `BudgetsUpsertRequest` | `BudgetsResponse` |
| GET | `/api/finance/periods` | director | — | — | `FiscalPeriodsResponse` |
| POST | `/api/finance/periods` | director | — | `FiscalYearPeriodsCreateRequest` | `FiscalPeriodsResponse` |
| POST | `/api/finance/periods/:id/close` | director | — | `FiscalPeriodCloseRequest` | `FiscalPeriodsResponse` |
| GET | `/api/finance/accounts` | director | — | — | `ChartOfAccountsResponse` |
| POST | `/api/admin/owners/:userId` | owner | — | — | `AdminUserResponse` |
| DELETE | `/api/admin/owners/:userId` | owner | — | — | `AdminUserResponse` |
| POST | `/api/admin/owners/transfer` | owner | — | `OwnerTransferRequest` | `AdminUsersResponse` |
| GET | `/api/admin/users` | director | — | — | `AdminUsersResponse` |
| POST | `/api/admin/users` | director | — | `AdminUserCreateRequest` | `AdminUserResponse` |
| PATCH | `/api/admin/users/:id` | director | — | `AdminUserUpdateRequest` | `AdminUserResponse` |
| GET | `/api/admin/tokens` | director | — | — | `ServiceTokensResponse` |
| POST | `/api/admin/tokens` | director | — | `ServiceTokenCreateRequest` | `ServiceTokenCreateResponse` |
| DELETE | `/api/admin/tokens/:id` | director | — | — | `OkResponse` |
| GET | `/api/admin/audit` | director | `AuditLogQuery` | — | `AuditLogResponse` |
| GET | `/api/admin/access-sync` | director | — | — | `AccessSyncStatus` |
| POST | `/api/admin/access-sync/approve` | owner | — | `AccessSyncApproveRequest` | `AccessSyncOkResponse` |
| POST | `/api/admin/access-sync/pause` | owner | — | — | `AccessSyncOkResponse` |
| POST | `/api/admin/access-sync/resume` | owner | — | — | `AccessSyncOkResponse` |
| POST | `/api/admin/access-sync/restore` | director | — | `AccessSyncRestoreRequest` | `AccessSyncOkResponse` |
| POST | `/api/admin/access-sync/take-over/preview` | owner | — | `AccessTakeOverPreviewRequest` | `AccessTakeOverPreview` |
| POST | `/api/admin/access-sync/take-over` | owner | — | `AccessTakeOverRequest` | `AccessTakeOverResponse` |
| POST | `/api/admin/access-sync/release` | owner | — | `AccessSyncReleaseRequest` | `AccessSyncOkResponse` |
| GET | `/api/me/agents` | officer | — | — | `ConnectedAgentsResponse` |
| DELETE | `/api/me/agents/:id` | officer | — | — | `OkResponse` |
| GET | `/api/agent/jobs` | token:agent:jobs | `AgentJobsQuery` | — | `AgentJobsResponse` |
| POST | `/api/agent/jobs/:id/claim` | token:agent:jobs | — | — | `AgentJobResponse` |
| POST | `/api/agent/jobs/:id/complete` | token:agent:jobs | — | `AgentJobCompleteRequest` | `AgentJobResponse` |
| GET | `/auth/login` | public | — | — | redirect |
| GET | `/auth/callback` | public | — | — | redirect |
| POST | `/auth/logout` | officer | — | — | redirect |
| GET | `/auth/dev` | public (dev builds) | `as`/`user`/`discord`, `next`, `key` | — | confirmation page (HTML form) |
| POST | `/auth/dev` | public (dev builds) | — | form: `as`/`user`/`discord`, `next`, `key` | redirect (303) |
| GET | `/auth/dev/info` | public (dev builds) | `key` | — | `DevInfoResponse` |

Calendar widget options and role-default feeds are described in [calendar-widget.md](calendar-widget.md).
Buildspace ([buildspace.md](buildspace.md)), Launchpad cohort and portal
([launchpad-cohorts.md](launchpad-cohorts.md)), and OAuth/MCP ([mcp.md](mcp.md)) routes are
documented in those guides.

¹ `?format=csv` returns `text/csv`. `:report` is one of `FINANCE_REPORTS` (`src/core/domain.ts`).
Officers may read `budget-vs-actual` and `fund-balances` (`OFFICER_FINANCE_REPORTS`); the
other reports return 403 for officers.

² Any officer may set `needed` or `unknown`; `not_needed` needs director+ or the event's host.

## Search

`GET /api/search?q=<text>&limit=<1..50, default 20>` powers the sidebar search. `q` is trimmed,
1–100 characters, matched case-insensitively as a substring (LIKE wildcards in the text are
literal) against:

| Kind | Who sees it | Matched on | `title` / `subtitle` | `href` |
| --- | --- | --- | --- | --- |
| `event` | officers, directors | name, location, Luma id | name / `<date in the viewer's time zone> · <location>` | `/events?id=<id>` |
| `request` | officers, directors | number, title, vendor | title / `<number> · <vendor> · <status>` | `/finance?id=<id>` |
| `contact` | all officers | name, organization, role, email, topics | name / `<org> · <role> · <type>` | `/contacts?id=<id>` |
| `user` | directors only | name, email, title | name / `<title> · <role> · <email>` | `/officers?person=<id>` |
| `account` | directors only | code, name | `<code> <name>` / account type | `/finance?tab=reports&report=trial-balance` |

Results are ordered best match first (the primary field starts with the query, then contains
it, then another field matches), ties broken by kind and recency, and cut to `limit`. No match
is `{ "results": [] }`. A missing or blank `q`, or a `limit` outside 1–50, is a 400.

## Rules the backend enforces

- **Requests.** Every officer can read every request. Only the requester edits or deletes a
  draft (`PATCH`/`DELETE` → 409 after submission) and submits it. Status moves must be allowed
  by `CanTransition` in `server/internal/purchases/lifecycle.go`, else 409 `invalid_transition`.
  A director cannot approve their own request (403). `totalCents` is always computed
  server-side. `PurchaseRequestDetail.allowedTransitions` and `canEdit` tell the UI which
  buttons to show for the current user.
- **Purchase deadlines.** `neededBy` is an optional date-only `YYYY-MM-DD` (list items and
  detail both carry it). On create, and whenever an edit changes it, it must not be before
  today on the officer's effective time zone (400 with a `neededBy` field error); an
  unchanged deadline that has since passed may stay. Edits follow the draft rule above and
  are audited in `request.updated`. `GET /api/requests?sort=deadline` lists only requests
  with a deadline, soonest first (cursor `YYYY-MM-DD|id`); the default `sort=newest` is
  unchanged. See [Purchase deadlines](purchase-deadlines.md).
- **No self-payout.** The requester never settles (`fulfilled`, `reimbursed`) or closes their
  own request, whatever their role (403); another director does. `allowedTransitions` leaves
  those moves out for the requester. The same holds for the purchasing agent: a token never
  sees or claims (409) a job for a request its creator filed, and a completion that arrives
  anyway is held (`job.held_for_review`, 409) for another director to settle.
- **Settlement ceiling.** A director may record at most the approved estimate plus the agent
  tolerance (`AGENT_SETTLEMENT_TOLERANCE_*`, default max(estimate × 1.10, estimate + $25);
  see [integrations](integrations.md#agent-settlement-tolerance));
  more answers 409 `over_tolerance` and leadership settles it. `PurchaseRequestDetail.maxSettlementCents`
  carries the viewer's ceiling (null when they cannot settle, or for leadership).
- **Settlement: the actual amount replaces the estimate.** `totalCents` is the approved
  estimate (quantity × unit cost + tax/shipping). While a request is `approved` or
  `fulfilling`, that estimate counts as *committed* (encumbered) in budget figures. Moving
  to `fulfilled` or `reimbursed` (`POST /api/requests/:id/transition` with a
  `PurchaseSettlement` body, or the agent's `POST /api/agent/jobs/:id/complete`) requires
  `actualTotalCents`. The backend then:
  1. stores it on the request (`PurchaseRequestDetail.actualTotalCents`);
  2. posts the journal entry for **`actualTotalCents`**, not `totalCents`;
  3. releases the commitment for the estimate.

  Example: a $100.00 approved request bought for $95.00 shows $100.00 committed until
  settlement, then $95.00 spent and $0 committed. The actual amount may be higher or lower
  than the estimate; both stay on the request. `attachmentIds` links receipts already
  uploaded to the request.
- **Approve** enqueues a `fulfillment_jobs` row for club purchases and sends a Discord
  notification; submit / deny / fulfilled also notify.
- **Back to approved.** A director other than the requester can send a request being bought
  (`fulfilling`) back with `POST /api/requests/:id/transition {"to":"approved"}` (the purchase fell
  through, or an agent claim went stale). Its held or claimed job is cancelled, never re-queued, so
  nothing is bought twice. `to: "approved"` on any other status is 409; decisions use `/approve`.
  The agent's queue (`GET /api/agent/jobs`) lists a queued job only while its request is `approved`.
  Settlement amounts are capped at $1,000,000,000.00 (`actualTotalCents` ≤ 100000000000).
- **Design requests.** Every officer sees the whole board (`GET /api/design-requests`) and
  can create a request, comment, and attach reference files. The designers are the active
  users on any team whose **handles design requests** switch is on (`handlesDesign`, see
  [Organization setup and teams](#organization-setup-and-teams)). Any team can have the switch,
  several can, and a team's name gives nothing. With no such team the board has no designers.
  - Designers assign any designer (themselves included) and move cards between New,
    Accepted, In progress and In review. Moving an unassigned card past New assigns the
    designer who moved it. Designers must move work back to New before unassigning (409).
    Directors and leadership can move unassigned work and assign or unassign at any stage,
    but can only assign designers (400).
  - **Requester approval uses `POST /approve`** while the card is In review; other users get
    403. Leadership alone may instead use `POST /move` with `stage: "delivered"` and
    `confirmDeliveryOverride: true`. This writes a `design_request.delivery_overridden` audit
    entry and leaves requester approval metadata empty. Directors cannot override delivery. The requester can instead send it back with `move` → `in-progress` ("Request
    changes"). Designers can reopen a delivered card to In progress, which clears the approval.
  - The requester (or a director) edits the fields until delivery (409 after). The requester
    can withdraw (`DELETE`) while the card is New; directors can delete any time.
  - Files: `reference` from the requester or the design team until delivery; `review` from
    the design team while the card is open; `delivered` from the design team at any stage
    (directors and leadership share the design team's file rights, as with assign/move). Same
    storage, size and type rules as receipts (PDF, PNG, JPEG, WebP, HEIC; up to 10 MB; content
    sniffed), rechecked inside the write. Downloads are officer-only. Deleting a request removes
    its local files and trashes Drive copies; the audit row lists the files and comments removed.
  - A call that changes nothing (moving to the current stage, an empty `PATCH`) answers with
    the current request and writes no audit row, but is still permission-checked.
  - `DesignRequestDetail.permissions` tells the UI which actions the viewer has.
  - **From an event.** `GET /api/events/:id/design-request-draft` proposes a request for
    the event: title "<event> promo", type social, a brief with the date, place and RSVP
    link, and a due date a week before the event (in the club time zone, Settings), never
    before today, or null for a past event. `POST /api/events/:id/design-requests` creates it directly; any
    supplied field overrides the draft, and the event link is fixed. The Design page also
    opens the prefilled form at `/design?new=1&eventId=<id>`.
  - **Upcoming events and design needs (V0.4).** `events.design_need` (migration 0013) is
    `unknown` (the default, treated as needed), `needed` or `not_needed`. Any officer may set
    `needed`; setting `not_needed` needs director+ or the event's host (403 otherwise), both
    through `PUT /api/events/:id/design-need` and the `designNeed` field of event create/PATCH
    (re-sending the stored value is always allowed). Each change is audited as
    `event.design_need` (or `event.updated` from the editor). `GET /api/design-requests` adds
    `upcomingEvents`: draft and published events starting within the next six weeks, soonest
    first, each with an `indicator` derived from `design_need` and its linked requests:
    `requested` while any linked request is open, `done` once all are delivered, otherwise
    `not-needed` or `needs-design`. A request on a not-needed event therefore still shows.
- **Admin users.** Directors may deactivate officers. Deactivating directors or leadership requires leadership; owner accounts additionally require an owner. Deactivating a user deletes their sessions. The last active director can't
  be demoted or deactivated (409).
- **Service tokens.** The plaintext is returned once by `POST /api/admin/tokens`; only a
  SHA-256 hash is stored. Revoking keeps the row for the audit log. A token acts with its
  creator's authority: it answers 401 once the creator is inactive or below director, and
  deactivating or demoting the creator below director revokes their tokens
  (`token.revoked_with_user` in the audit log). Deactivation also disconnects the person's MCP
  agents (`agent.revoked_with_user`, see [mcp.md](mcp.md)).
- **Member paging.** Any officer may list members; reading past the first page
  (`offset > 0`) writes a `members.paged` audit row (offset, limit, rows returned, filters).
- **Health.** `GET /api/health` returns `version` only to signed-in callers.
- **Rate limits.** Per client IP, `/auth/*`, `GET /api/portal/invite` and every `POST /oauth/*`
  share a 30-requests-a-minute sign-in budget. The upload/import routes
  (`POST /api/requests/:id/attachments`, `POST /api/design-requests/:id/files`,
  `PUT /api/events/:id/cover`, `POST /api/events/import`, `POST /api/ingest/luma`) share a
  separate 30-requests-a-minute upload budget, then answer 429. Behind a trusted proxy (`TRUSTED_PROXIES`, loopback by
  default) the client is the right-most `X-Forwarded-For` hop that is not itself a trusted proxy;
  IPv6 clients share a budget per /64; each limiter tracks at most 10,000 clients. Direct loopback
  requests without the header (local tools, tests) are not limited.
  `/mcp` is limited per agent connection (OAuth grant), not per IP: 120 JSON-RPC calls a minute,
  then 429 with `Retry-After` and a JSON-RPC error body (see [mcp.md](mcp.md)).
- **Audit.** Every state-changing call writes an `audit_log` row (append-only).

## Pages

| Path | Role | Notes |
| --- | --- | --- |
| `/login` | public | "Sign in with Discord"; Developer mode panel only in authorized dev builds |
| `/` | officer | Widget grid with KPIs, calendar, recent events, actions, budget and activity |
| `/events`, `/events?id=<id>` | officer | List, month and week views; editor, Luma handoff kit, request design; CSV import on `/events?import=1` |
| `/finance`, `/finance?id=<id>`, `/finance?new=1` | officer | Purchase requests; approve / deny buttons for directors; officers may also read `budget-vs-actual` and `fund-balances` |
| `/members` | officer | Member directory and person drawer |
| `/officers` | officer | Officer directory; Invites, Access, Tokens and Audit tabs require director |
| `/contacts` | officer | External Contacts, speaking history and outreach |
| `/design`, `/design?id=<id>`, `/design?new=1&eventId=<id>` | officer | Design needs and request board; query parameters select views, filters and the prefilled form |
| `/settings` | officer | Profile, preferences, calendar, connected agents and sign out |
| `/onboarding` | officer | Welcome and officer setup flow |
| `/buildspace-launchpad` | officer | Builder register, projects, mentors, cohorts and accounts |
| `/launchpad/` | portal | Builder/mentor portal; portal session |
| `/launchpad/join` | public | Launchpad invite acceptance |
| `/launchpad/login` | public | Launchpad portal sign-in |
| `/admin`, `/admin/users`, `/admin/tokens`, `/admin/audit` | officer | Redirect to Officers; management tabs require director |
| `/speakers` | public | 308 redirect to `/contacts`, preserving the query string |
| `/buildspace` | public | 301 redirect to `/buildspace-launchpad`, preserving the query string |

Legacy `/requests`, `/requests/new` and similar v1 links are mapped to current pages only when
the app builds or normalizes an in-app link; the Go static handler does not serve those paths.


## Backend implementation notes

- `FINANCE_REPORTS` additionally includes director-only `form-990` → `Form990Report`.
  It groups Part VIII/IX account mappings and functional expense columns; every report
  supports tabular `?format=csv` with metadata, section names and integer cents.
  `totals.partVIIILine12Cents` and `totals.partIXLine25` sum the mapped lines;
  `line1gNoncashCents` is the memo for in-kind/stock contributions (already inside
  lines 1a–1f); `unmappedAccounts` lists revenue/expense accounts with no 990 line,
  whose amounts are **not** in the totals.
- Opening-balance entries (`source = 'opening_balance'`) count toward net assets at the
  beginning of the year whatever their date, so the statement of activities foots:
  revenue − expenses + releases = change in unrestricted net assets, and
  revenue − releases = change in restricted net assets.
- Net expense/release fields are signed cents so correcting entries/refunds validate.
  Fund-balance rows additionally expose `restrictedEndingCents` and
  `unrestrictedEndingCents`; `releasesCents` is informational and is not subtracted a
  second time from the combined fund roll-forward.
- `GET /api/attachments/:id` streams the receipt's bytes, from Drive or local disk, for the
  uploader, the request's requester and directors only (403 for other officers, and Drive is
  not called). For other officers, `PurchaseRequestDetail.attachments[].url` is `null` (the
  metadata stays visible). `url` is always `/api/attachments/:id` and `DesignFile.url`
  always `/api/design-files/:id`: no Drive link is ever returned. Uploads answer 503
  `not_configured` when no Google account is connected for Drive (or its access was revoked),
  and 507 `storage_quota` when Drive is full or still rate limiting after retries.
- A restricted-fund settlement posts its expense plus an atomic restriction release.
  Expenses appear without donor restriction; grant attribution stays on the original fund.
- Reimbursement `reimbursed→closed` records payment (debit payable, credit checking).
  The director must only close after confirming the officer was paid.
- Failed purchasing jobs automatically re-queue and clear ownership until the third
  total attempt. After that they remain failed for director intervention. Sparse guest
  imports preserve prior fields.
- `GET /api/admin/audit` and other lists use opaque date/id cursors in descending date
  order. List adapters currently load their filtered datasets in memory (v1 scale).
- Fiscal periods: `POST /api/finance/periods` creates the 12 monthly periods of a fiscal
  year that has none (409 otherwise). `POST /api/finance/periods/:id/close` moves
  open → closed/locked or closed → locked; nothing reopens (409). A period whose
  `endDate` is today or later (Pacific) can't be closed or locked (409), and the UI
  shows it as "in progress". The `/finance`
  "periods" tab (directors) drives both. Manual/contribution postings remain core-only.
- Agent settlements above max(estimate × 1.10, estimate + $25) return 409 and move the
  job to `held` (terminal for the agent: claim cleared, never re-queued). The request
  detail's `settlementHold` carries the attempted and approved amounts until a director
  settles it; a `request.held` notification fires (see README, "Agent settlement tolerance").
- Request numbers (`<FY>-<NNNN>`) come from a per-fiscal-year counter (migration 0004 in the Go
  server), so deleting a draft never frees its number. Journal entries are dated by the
  organisation's Pacific calendar day, not UTC.
- Receipt uploads must carry the magic bytes of their declared type (PDF, PNG, JPEG, WebP, HEIC).
- Known v1 parity: a director may move `approved → fulfilling` through `/transition` without the
  agent claiming a job; no purchasing job exists for that request, so a director settles it by hand.

## V0.3 foundation

Roles rank `leadership > director > officer`. Only leadership may change `role` in
PATCH `/api/admin/users/:id` or create a user with a role other than officer.
Directors may create officers and invites, and deactivate or reactivate officers. Changing
the active status of a director or leadership account, or modifying an existing leadership
user at all, requires leadership. Role changes keep the person signed in; their next request
carries a new `X-Perm-Version` (see [roles-and-permissions.md](roles-and-permissions.md)).
Deactivation ends their sessions. The last active director-or-leadership account cannot be
deactivated or demoted to officer.

`GET/PUT /api/me/prefs` returns `{widgetLayout: [{id, size}], timezoneMode, timezone, effectiveTimezone}`. PUT accepts partial updates so widget and timezone preferences never overwrite each other. `timezoneMode` is `club` (the default), `auto`, or `manual`; `timezone` is the detected/manual IANA name, or an empty string for club fallback. Manual mode requires a valid zone. `effectiveTimezone` is read-only. Array order is
widget order, IDs are unique (1–64 characters), maximum 50 widgets. Sizes are Home grid
blocks, `W×H`: `1x1`, `2x1`, `1x2`, `2x2`, `4x1`, `4x2` (each widget supports a subset; see
`web/src/ui/widgets/registry.ts`). V0.3 sizes `S`, `M`, `L` and the old `kpis` widget are still
accepted and returned; the web client migrates them to blocks on load and automatically saves the converted
layout once on first load. An empty array is intentional. Missing prefs return the
default Home layout (five stat tiles, My actions, Recent events, Budget vs actual, Activity, Web Analytics).
Unknown IDs survive round trips for forward compatibility. Theme and density remain
in localStorage. All preference writes are audit logged.

Calendar email routes operate only on the signed-in user's collection. Up to five
addresses are allowed; the sixth returns 409 with “You can save at most 5 calendar
emails”. SQLite enforces the same limit on inserts and user reassignment. Addresses
are trimmed, lowercased and unique per user. The first is active automatically;
selecting another switches atomically, and deleting the active address selects the
oldest remaining one. A partial unique index prevents multiple active addresses.
Mutations audit the entire before/after collection. Calendar delivery mode is stored
on `officer_profiles` as `ics` (default) or `google`; delivery and OAuth belong to the
officers/onboarding feature.

See "V0.3 officers" below for invites, profiles, onboarding and calendar delivery.

Dashboard ownership: `CurrentUser` and `AdminUser` include `isOwner`. Owners are
always active leadership. Only owners may add/remove co-owners or transfer ownership.
Non-owner leadership receive 403 for these operations and for demoting or deactivating
an owner. Owners may demote/deactivate another owner; this also removes that person's
owner flag in the same transaction, subject to the last-owner guard. A name/title-only
edit does not change ownership. Direct user PATCH bodies cannot set `isOwner`.

POST `/api/admin/owners/:userId` adds an active target as co-owner, promoting their
role if needed. DELETE removes their owner flag, retaining leadership. Last-owner
removal returns 409. Repeating add/remove is safe. POST `/api/admin/owners/transfer`
accepts `{toUserId}`: the active target becomes an owner before the caller loses their
flag, atomically. Caller remains active leadership and other co-owners remain owners.
It returns `{users: [target, caller]}`. Self-transfer is 400; missing targets are 404;
inactive targets are 400. All changed users receive audit entries. Promotion, transfer and
owner removal keep the target's sessions; the next request reads the new role and owner flag.

Startup provisioning uses `BOOTSTRAP_OWNER_DISCORD_ID` and `BOOTSTRAP_OWNER_NAME`.
The old `BOOTSTRAP_DIRECTOR_DISCORD_ID` is a deprecated ID alias. If no owner exists,
the configured user is upserted as active leadership/owner and audited. Name defaults to
the existing name, or “Dashboard owner” for a new account when unset. Once any owner
exists, the environment is ignored; a mismatch logs a warning. Ownership transfer is
permanent across restarts with the previous bootstrap configuration.

Migration preserves existing roles; deployment operators can configure the initial
owner before startup or explicitly recover an active account with `dashboard
provision-leadership --owner --db /path/dashboard.db --discord-id 123456789012345678`.
This is idempotent, ends changed accounts' sessions and audit-logs the change. Without
`--owner`, it grants leadership only. Seed data includes a fictional owner for local QA.

The bootstrap environment cannot reclaim ownership after transfer. Explicit operator
recovery with `provision-leadership --owner` remains available even when owners already
exist: shell/database administrators can intentionally add an owner, and this action
is audited. Discord login never grants leadership/ownership; it creates an account only
for a pending, unexpired invite (below).

## V0.3 officers

**Invites.** POST `/api/invites` (director+) takes `{name, discordId, subteamIds, method}`
(`subteamIds`: one or more team ids; see [teams on a write](#teams-on-a-write))
with `method` `dm`, `link` (default) or `both`. It returns the invite, a one-time
`token`, the full `link` (`/login?invite=<token>`), `reinvited`, and `dm`:
`{status: sent|failed|not_configured|skipped, sentAt, message}`. The link is always
returned so a failed or unconfigured DM falls back to copy-link; `message` is plain
advice for the director (for example Discord error 50007, closed DMs). Only the token's
SHA-256 is stored. Invites expire after 7 days.

- A Discord ID that already belongs to an account is refused with 409 (active: "they
  can sign in now"; deactivated: "reactivate them on the Officers page"). A database
  trigger enforces the same rule.
- A Discord ID with a pending invite is **re-invited**: same invite id, new token, name,
  teams, inviter and expiry; the old link and DM status are cleared. A re-invite that
  leaves `subteamIds` (and `subteamId`) out keeps the invite's teams, so resending a link
  never puts back a team someone removed; a new invite without them is a 400.
- GET lists the newest 200 invites with `status` pending | expired | accepted |
  onboarded and `dmConfigured`. DELETE revokes a pending invite (409 once accepted).
- PATCH `/api/invites/:id {name?, subteamIds?}` fixes the details of any invite that is
  not yet onboarded: pending, expired or accepted (409 once onboarded). The link, token
  and Discord ID stay the same. When the account it created is leadership or an owner,
  only leadership may edit it (403 for directors), as on PATCH `/api/officers/:id`. For an accepted invite it also renames the account
  and gives a saved profile the new teams, so the invitee's Confirm step shows the
  fix at once. Leaving `subteamIds` out keeps the invite's teams; the web app sends them
  only when they changed. Audited as `invite.updated`.
- POST `/api/admin/users` (Access tab, "add officer") now requires `subteamIds` and
  records an accepted invite for the new account, so it goes through the same setup as
  an invitee. A Discord ID with a pending invite is refused (409): revoke the invite or
  let them accept it.
- DMs go through the Discord bot API (`DISCORD_BOT_TOKEN`, `notify.DiscordBot`). The bot
  must share a server with the invitee. Without the token, `dm.status` is
  `not_configured`.

**Sign-in email (`accessEmail`).** `accessEmail` is where Cloudflare Access sends a person's
one-time code each time they sign in. **It is derived, never typed:** it is the person's
`schoolEmail`, unless the per-person flag `usePersonalEmail` ("Use personal email for
sign-in" in the officer's drawer) is on, in which case it is their `personalEmail`. In
responses `accessEmail` is read-only. The server stores the result in `users.access_email`
and `invites.access_email` and recomputes it in the same transaction whenever the school
email, the personal email or the flag changes (`store/access_email.go`; a test fails if any
other code writes the column). Without the Access sync configured it is stored and people are
still added to the `Officers` group by hand
([Cloudflare setup](deploy/cloudflare.md#adding-someone-later)). With the sync on, see
**Cloudflare Access sync** below. The calendar emails (`calendar_emails`, up to five, one
active), the Google Calendar account's address and the account's `email` field (the address
the organization calendar shares events with) are separate and are never used for sign-in.

- **Inputs.** POST `/api/invites`, PATCH `/api/invites/:id`, POST `/api/admin/users` and
  PATCH `/api/admin/users/:id` take `schoolEmail`, `personalEmail` (both an address, or
  `null`/empty for none) and `usePersonalEmail` (boolean). **Deprecated:** for one release
  these routes, and PUT `/api/org-setup/sign-in-email`, still accept `accessEmail` on writes as
  another name for `schoolEmail`; field errors then name `accessEmail`. Send `schoolEmail`.
- **School email required** on POST `/api/invites` and POST `/api/admin/users`, whether or not
  the sync is on: without one the answer is 400 with a field error on `schoolEmail`. Two cases
  may leave it out: a re-invite (same Discord ID) keeps each email and the flag the invite
  already has, and adding an account over an expired invite keeps that invite's emails (below).
- **Never empty.** The school email cannot be emptied for an active person or an open invite
  (400), and reactivating someone who has none needs one in the same request (400). The
  personal email cannot be emptied while the flag is on (400 on `personalEmail`). The flag
  cannot be turned on without a personal email (400 on `usePersonalEmail`). Stored trimmed and
  lower-case. An invite's emails can change only before it is accepted (409 after); accepting
  copies all three to the new account in the same sign-in transaction, and the officer's
  profile then shows them (`GET /api/me/profile` → `emails`), so they are not typed again.
- **The flag** is set only by someone who may change that person's sign-in email (the rules
  in "Who may change it" below).
- **Nobody but an owner changes their own sign-in address**, through any route (403): not
  their school email when it decides, nor the flag, nor the personal email while ticked. An
  **owner** may set and change their own school email and choice at any time, because an
  install can have a single owner and no other admin; with Cloudflare Access verification on,
  the owner's own new address must equal the email of the request's verified assertion (403
  otherwise: sign in through Cloudflare with the new address first). PUT
  `/api/org-setup/sign-in-email` is for owners only (403 otherwise) and only while
  organization setup is not finished (409 afterwards; use the admin route).
- **Self-edit lock.** In their own profile or onboarding (PUT `/api/me/profile`) a person
  cannot change the email that decides their sign-in address: the school email, or the
  personal email while the flag is on. That holds even when they have no sign-in address yet,
  so nobody chooses their own; only someone with edit rights, or a verified Cloudflare
  sign-in (Capture, below), sets it. A change is refused with 400 on that field ("This is your
  sign-in email. Ask an admin to change it.", or "Your sign-in email is set by an admin. Ask
  one to add or confirm your school email." when they have none). The other email stays editable
  (leaving a field out keeps it; `null` or `''` removes it), but a school email is never
  removed. `GET /api/me/profile` returns `emails: {schoolEmail, personalEmail, signInUses,
  locked}` with `signInUses` `school`, `personal` or `''`, and `locked` `school` or
  `personal`.
- **Accounts from before the rule** (the bootstrap owner, and anyone created earlier) may
  still have none. There is deliberately no `NOT NULL` constraint: such a row exists until
  the person's next sign-in. Migration `0046_sign_in_email_source.sql` moves the school and
  personal email from `officer_profiles` to the account. A profile value that fails the
  application's email rule (the same check requests get) is not used; its original is kept in
  an `access_email.migration_rejected` audit entry (`field`, `value`). Everyone keeps the sign-in email
  they had, exactly: if it equals their school email nothing changes, if they had no school
  email it becomes their school email (when it passes the email rule; one that does not stays
  their sign-in address, recorded as the personal email in use and in a
  `access_email.migration_rejected` entry), and otherwise it becomes their personal email with
  the flag on (a different personal email they had typed is kept in an `access_email.migrated`
  audit entry). **Nobody is given a sign-in address by the migration:** a school email someone
  typed in their own profile is kept on the account but stays **unconfirmed** (no
  `accessEmail`), active or not, because an address a person typed themself becomes a
  Cloudflare sign-in address only with proof or an administrator. Leadership sees those
  people in the attention list (`kind: "unconfirmed"`); an administrator confirms one by
  saving the school email unchanged (PATCH `/api/admin/users/:id` with the same
  `schoolEmail`), or capture enrols it when the person signs in with that school email or the
  personal email on record. A person's own profile save never enrols. Then:
  - **Capture.** When the server verifies Cloudflare Access (`CLOUDFLARE_ACCESS_TEAM_DOMAIN`,
    `CLOUDFLARE_ACCESS_AUD`, `CLOUDFLARE_ACCESS_SERVICE_AUD`), a signed-in browser request
    whose verified assertion carries an `email` claim is compared with the account (rules
    below). A change is audited as `access_email.captured` on the user, and the sync's
    roster generation moves. Capture never replaces an email someone has and never takes an
    address another account or an open invite holds (that is a conflict too). The email is taken only from an assertion
    whose signature, issuer, expiry and audience (the site application's) were verified. A
    header such as `Cf-Access-Authenticated-User-Email`, an unverified token, a service
    token's assertion (`common_name`, empty `sub`), the service paths' audience and an MCP
    agent's call are all ignored.
    A verified email proves which mailbox the person holds; it never carries authority to
    choose or change which address lets them through Cloudflare. So capture only **fills an
    account that has no sign-in address** (enrolment), decided inside the write transaction
    on the row as it is then. An account that has one is never changed: an address that is
    not its sign-in email is only recorded as a conflict. Without a sign-in address: no school
    email → the address becomes the school email; it is the personal email on record → that
    is used; it is the school email the migration could not use → that is used once free;
    anything else, or an address someone else holds → a conflict.
  - **By hand.** Without Access verification nothing can be captured, so directors and
    leadership set the school email with PATCH `/api/admin/users/:id`.
- **Leadership's attention list.** `GET /api/officers` carries `signInAttention` for
  leadership in the browser only (never directors, officers or agents): each active person
  with no sign-in email, as `kind: "missing"`, and each active person with an open conflict,
  as `kind: "conflict"`, whether or not they have a sign-in email. A conflict stays listed
  until an administrator changes that person's emails or the flag (or a capture fills the
  account); it gives the address and who holds it (`heldBy` is `user` or `invite`, `heldByName` the name; `heldBy` is `''` when the
  person signed in with an address that is neither of their emails). `source` says where the
  address came from: `cloudflare_access` or `migration`.
- **What directors see.** `Officer` carries `schoolEmail` and `personalEmail` (as before), and,
  for directors and leadership in the browser only, `accessEmail` and `signInUses` (`school` or
  `personal`). `AdminUser` and `Invite` carry all three inputs and the result.
- **Leadership's own, in organization setup.** `GET /api/org-setup/sign-in-email` returns
  `{email, verified, usesPersonal}` for the caller, where `email` is their school email.
  `verified` is true when the server verifies Cloudflare Access: the email then came from the
  caller's own sign-in and the page shows it read-only. `PUT` (`schoolEmail`, required) sets
  the caller's own; with `verified` true it refuses to replace a school email that is already
  there (409), and it follows the same owner and uniqueness rules as the admin route. It is
  audited as `user.updated`.
- Adding an account (POST `/api/admin/users`) for a Discord ID whose invite has expired
  removes that invite, as before, and keeps its emails and flag for the new account unless
  the request sets `schoolEmail` itself. The `user.created` entry records
  `accessEmailFrom: "expired invite"`, and the "add officer" notice says so.
- Who may change it (the school email, the personal email or the flag, through the admin
  route): directors for officers, leadership for directors and leadership (a director's own
  included), and only an owner for an owner. Invites follow the invite rules.
- One person per sign-in email: when the resulting address is another account's or a pending
  invite's (expired ones included until revoked) sign-in email, the answer is 409 naming that
  person or invite. Two people may share a school email while one of them signs in with their
  personal email. Only directors and above reach
  these routes, and they can already see every account and invite. Unique indexes and
  triggers in the schema back this up. Aliases count as different addresses
  (`name+club@example.org` and `name@example.org` are two), because Cloudflare treats them
  as different people. A value the schema's CHECK refuses answers 400, not "already in use".
- Never filled in automatically: not from the calendar `email`, the profile's personal or
  school email, or Discord. The Access tab's "add officer" form offers a button that copies
  the calendar email on request.
- Returned in `AdminUser` and `Invite` (both director-only routes) and, only for a
  director or leadership in the browser, in `Officer` (`GET /api/officers`,
  `GET /api/officers/:id`). Officers never receive it, their own included, and MCP agents
  never do, even a director's (`list_officers`, `get_officer`, `update_officer`). Search
  doesn't match it. Changes are audited in `user.created`, `user.updated`,
  `access_email.captured`, `invite.created`, `invite.reissued` and `invite.updated`. The owner entries
  (`owner.added`, `owner.removed`, `owner.transferred`) carry it too, in their account
  snapshots. Like all audit entries, they are readable only on the director+
  `/api/admin/audit`.

**Cloudflare Access sync** ([setup](deploy/cloudflare.md#11-optional-let-the-dashboard-manage-officers); `scripts/setup apply` provisions it).
With `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_GROUP_ID` and
`CLOUDFLARE_ACCOUNT_ID` set, one background worker (`internal/accesssync`) keeps the dashboard's
own Access group in step with the database. Without them no worker starts and no Cloudflare
call is made.

- **Who is in the group:** the `accessEmail` of every active account, and of every pending,
  unexpired invite (an old invite with no expiry counts as expired seven days after it was
  created). Turning someone off, revoking or expiring an invite, or changing the email
  takes it out; after the removal is written and read back, the worker ends that email's
  Cloudflare sessions (`revoke_user`). Role and owner changes change nothing. Officers only:
  Launchpad and builders are never involved.
- **Order:** the dashboard change commits first, exactly as without the sync (the dashboard's own
  checks lock a turned-off person out at once). The worker plans from the database and one read
  of the group, records what it is about to add or remove, reads the group once more (and writes
  nothing, planning again, if it changed since), writes the group, reads it back, then records
  the result and sends the revokes. A write is never retried to fix a result it doesn't
  understand: the sync pauses instead. A hand edit made while the write itself is in flight can
  still be lost: Cloudflare offers no ETag or If-Match.
- **What it touches:** only the group named by ID, only plain email rules, and only emails it
  recorded as added itself. Every other rule and field goes back exactly as received. An owner's
  email is never removed, and neither is any address an owner has had, however it changed (an
  administrator's edit, a capture, the flag, migration 0046): triggers on `users` record each
  one in `owner_access_emails`, so no code path can forget to. Both are listed as `kept`, and come out only
  by hand in Cloudflare. An old address that has since gone to someone who is not an owner,
  or to an invite, follows that person instead. The one member `scripts/setup` creates the
  group with (`nobody@officer-dashboard.invalid`, because Cloudflare refuses an empty group)
  is kept in every write and never listed. An email someone removed in Cloudflare by hand stays removed and shows
  `removed_by_hand`; POST `/api/admin/access-sync/restore` (`accessEmail`, the same people who may
  set that person's email) lets the next pass put it back, after the director confirms, and
  alerts owners (`access-sync-restored`). An email in the group the dashboard didn't record (for
  example after a database restore) is never removed: the plan lists it (`unrecorded`, or
  `byHand` while still wanted), the person's state is `unmanaged_in_group` once they no longer
  belong, the panel always shows it, and `access-sync-unmanaged` alerts once (`access.unmanaged`
  audit). It must be removed in Cloudflare by hand, or an owner takes it over (below). A state never claims "No access" without a
  read of the group to vouch for it: before the first read since a restart it is `not_checked`,
  and while reads fail it is `waiting`.
- **Held for an owner** (`held` in the status, with each guard's reason): the first pass for a
  group (a preview; approving it is "Start syncing"); more than 3 account removals or a quarter
  of the dashboard's emails in one pass, or more than 10 additions (everything waits); more than
  3 account removals or a quarter within 24 hours, counting this pass's and the `access.removed`
  rows marked `account` in the last day (only those removals wait; additions, and invite emails
  leaving, go on). What counts is where the email came from when the dashboard added it,
  recorded with it (`access_sync_members.source`): every removal of an email added for an
  account counts, whether the person was turned off or their email cleared or changed; an
  invite's email doesn't, and becomes an account's once the invite is accepted. An email recorded
  before the source was (no source) counts as an account's. The quarter counts at least four
  emails. Also
  held: a pass that would empty the
  group or runs on a database with no active owner or account, and removals while the group has
  changed outside the dashboard (additions still go through). POST `/approve` names the held
  plan's `fingerprint`; 409 if it changed since. The approval lifts only that held plan: if the
  plan changes before the pass, it is spent (`access.approval_expired`). Taking the group past
  900 rules, and a preview on a group named `Officers` or `Launchpad` or already holding rules
  that aren't plain emails, can't be approved.
- **Take over** (owners only, in the browser: never a director, an agent or a service token). The
  one exception to "only emails it added": after a restore an owner may record emails that are in
  the group with no record as the dashboard's own. `takeOver` in the status lists the candidates
  (every plain email rule in the last successful read of the configured group that isn't
  recorded), each with `match` (`active`, `invite`, `turned_off`, `nobody`), `owner` and `outcome`
  (`stays`, `removed`, `kept`), and the list's `fingerprint`. POST `/take-over/preview` and
  `/take-over` name the `emails` explicitly (at most 10, the additions hold) and the
  `fingerprint`; `/take-over` also needs `confirm`, the phrase the preview returned
  (`take over <n>`) and the preview's `previewFingerprint`, which names what it said (stays,
  removed, kept, held and the guards): 409 `preview_changed` when the recomputed preview differs.
  The list is read by directors, who already see the same emails in the plan; only owners act.
  The list is the last successful read of the group, replaced by the read-back after the sync's
  own verified write and forgotten when a write fails part-way or finds the group changed. Refused
  (409) while the sync is paused, not started, with no current read (`no_read`: none since the
  server started, or its last write didn't finish), after a failed call (`read_failed`), or when the last read is
  more than 15 minutes old (`stale`, which also asks the worker to read again); 409
  `list_changed` when the list differs from the one the owner saw, `not_in_group` for anything
  that isn't a plain email rule in that read, `already_recorded` for one that is already the
  dashboard's. The preview runs the planner on the last read with the emails recorded, so `held`
  and `holds` are the real ones. The take-over writes nothing to Cloudflare: each email is
  recorded `added` with source `account` (its removal counts toward the hold) and who took it
  over and when (`taken_over_at`, `taken_over_by`, migration 0042). The next pass acts on it with
  every guard: it stays while wanted, is removed once it matches no active officer or invite, and
  an owner's email (active or not) is never removed (outcome `kept`). Audited as `access.taken_over` (the owner, each email, its
  match and outcome, and the predicted holds); `access-sync-taken-over-<uuid>` alerts owners with
  counts and no email. POST `/release` (`accessEmail`) puts a taken-over email back to "not
  recorded" while it is still only recorded. For an email someone still holds it first reads the
  group (one GET under the pass lock), after every refusal that depends on the row alone: 409
  `removed_by_hand` if it is no longer there as a plain email rule (and a pass is asked for),
  `read_failed` if the read fails or the sync is backing off (no call then), and `paused` while
  the sync is paused. 409 `removing` once a
  pass has started removing it, `added_since` once the dashboard has added it itself again, and
  `removed` after a removal, with the way back: the sign-in email (turning the person back on) or
  an invite. Audited as `access.released`. A refusal's ApiError `code` is `bad_request` or
  `conflict`, with the specific reason in `details.reason` (`AccessTakeOverRefusal`); a non-owner
  (or an agent) gets 403 `forbidden` with no reason.
  The real responses are recorded by `access_sync_contract_test.go` and parsed with both
  contracts by `scripts/access-sync-contract.test.mjs`. Plan items carry `takenOver`, and `access.removed` rows `takenOver: true`.
- **Pause:** POST `/pause` and `/resume` (owners) switch every Cloudflare call off and on, and
  survive restarts. The worker pauses itself when a write doesn't read back as planned, the
  group is gone (404), Cloudflare refuses a write as malformed (400), or the worker hits an
  internal error (`internal_error`: a panic is caught, the rest of the dashboard keeps running).
- **Failures:** retried after 1, 5 and 15 minutes, then hourly; a 429 waits for `retry-after`
  (at most an hour); a
  401 or 403 retries hourly and alerts. A revoke refused with 403 is skipped with a warning
  (`revokeRefusedAt`, `access.revoke_skipped`): the token can't end sessions, and the dashboard
  never asks for a broader permission. An email removed within ten minutes of being added still
  has its session ended (an inbox granted by mistake must not keep an open session), and
  `access-sync-quick-removal` alerts so owners can see who set it. If the group keeps changing
  between the read just before the write and the plan, three times in a row, that counts as a
  failure and `access-sync-group-changing` alerts. Each Restore access is alerted on its own.
- **Status:** GET `/api/admin/access-sync` (directors; `canManage` is true for an owner) shows
  the last plan, what is held, sessions still to end, failures and the token's expiry. Directors
  see each officer's `access` (`{email, state, detail}`) on `Officer` and pending invites'
  on `Invite`, under the same rule as `accessEmail`; officers and agents never do. The reply to
  POST `/api/invites` carries the new invite's `access` too, so the dialog can say whether the
  invitee gets a code yet: until an owner approves the first sync (`not_started`), while a
  change is held or the sync is paused, the invite is saved and the dialog says no code is
  sent yet. `InvitesResponse.accessSync` is true while the sync is configured.
- **Invite emails grant access** before anyone has signed in with the invited Discord account.
  They are marked `invite` (or `expired_invite`, for an account that kept an expired invite's
  email) in the plan and status, count toward the additions hold, and each grant is audited in
  `access.added` with the invite and who sent it. `inviteGrants` in the status lists every
  pending invite whose email is in the group, with when it was first sent, how many times it was
  reissued and `longLived` past 14 days. A reissue while the sync is on is audited as
  `access.grant_extended`. The plan also flags an email that is a
  plus-address or dot variant of another person's (`aliasOf`).
- **Audit** (`entity_type` `access_sync`, readable on `/api/admin/audit`): `access.added`,
  `access.removed`, `access.revoked`, `access.revoke_skipped`, `access.revoke_failed`,
  `access.revoke_cancelled`, `access.held`, `access.approved`, `access.paused`,
  `access.resumed`, `access.drift`, `access.readded_by_hand`, `access.restore_requested`,
  `access.unmanaged`, `access.grant_extended`, `access.approval_expired`, `access.taken_over`,
  `access.released`,
  `access.failing` and `access.recovered` (on change only). Alerts go through the failure
  webhook at most hourly per key. Logs carry counts and HTTP statuses, never an email or the
  token.
- **CLI:** `dashboard access-sync plan` prints the plan (GET requests only; changes nothing in
  Cloudflare, though like every command it migrates an older database file first);
  `dashboard access-sync check` verifies the token, reads the group and tests the revoke
  permission on `access-sync-check@example.invalid`.

**Accepting.** Signing in with Discord as an account that has no user row but a pending,
unexpired invite creates an active officer named as invited, marks the invite accepted,
audits `user.created` and `invite.accepted` as the new user, and redirects to
`/onboarding`. Without an invite the usual `not_allowlisted` applies; when the sign-in
started from an invite link (or the invite expired), it redirects to
`/onboarding?unavailable=1` without revealing any invite details. A sign-in started from
an invite link must carry the invite's current token: a re-invite makes older links show
"invitation unavailable", while signing in directly with the invited account still works. Until onboarding is
complete, every sign-in lands on `/onboarding`.

**Setup gate.** Until onboarding is complete, the server answers every API call outside
`/api/me` and `/api/me/*` (profile, prefs, calendar, calendar emails, onboarding),
`GET /api/club/settings` and `/api/health` with **403 `onboarding_required`**. The web
client sends the browser to `/onboarding` when it sees that code. Accounts with no invite
row (seeded, bootstrap, created before V0.4) are never gated.

**Signing out to an invite.** POST `/auth/logout` accepts a form field
`next=/login?invite=<token>` and returns there; any other value lands on `/login`. The
sign-in page uses it when an invite link opens in a browser where someone else is
signed in: it shows "Signed in as X" with a sign-out button instead of continuing as X.

**Onboarding** is the first-login flow (welcome intro, five-stage intake, then the Home tour). `/api/me`
carries `onboarding` (step to resume, the account's name and `subteams`, `hasProfile`, `returning`,
`startTerm`) or `null`. It is present for invitees and admin-created accounts until they finish,
and for every account below the server's onboarding version (existing officers see it once).
PUT `/api/me/onboarding {step}` (1–5) saves where to resume ("Finish later"). POST
`/api/me/onboarding/complete` requires a saved profile (409 otherwise), sets the version and is
idempotent. Only unfinished invitees are blocked from the rest of the API.

**Profiles.** PUT `/api/me/profile` replaces the caller's profile. Required: `phone`
(7–15 digits; `+ ( ) . -` and spaces allowed) and `birthday` as **MM-DD** (no year is
collected; Feb 29 allowed). Optional (null or omitted clears): preferredName, pronouns,
personalEmail, schoolEmail (lower-cased), gradDate (`YYYY-MM`), title (also the
user's display title), linkedin (https on linkedin.com). `team` (free text, "team or committee")
is **deprecated**: the web app no longer shows or writes it, the field stays in the API and
the database, and a save that leaves it out keeps what is stored.

A person's teams are `subteams` on the profile (one or more; all equal, none is primary).
Leadership and owners choose their own with `subteamIds` on any save, including teams that
handle design requests; leaving it out keeps what they have. For everyone else the teams come
from the invite while onboarding (so an inviter's fix applies), then from the existing
profile, and sending a different list is 403 ("ask a director"). An officer with neither
picks with `subteamIds` on the first save, and may not pick a team that handles design
requests (403). `GET /api/me/profile` returns the team options (`subteams`, each with
`handlesDesign`), `subteamLocked` (true when the person cannot change their own teams) and
`defaultSubteams` (the invite's teams before the first save). Phone is redacted from the audit log. `startTerm` is automatic (the club-calendar term, filled in on the first save if empty) and read-only for officers; directors and leadership set it with PATCH `/api/officers/:id`.

**Officers directory.** GET `/api/officers` lists active officers (director+ also see
deactivated accounts) with their `subteams`, profile fields and onboarding state, plus
`subteams`, `canManage` and `canChangeRoles`. **Phone is only present for director+
viewers.** Birthday (month-day) is visible to every officer. PATCH
`/api/officers/:id` (director+) changes `subteamIds` (the whole list) and `title`; editing a leadership
user requires leadership. Role and active status stay on PATCH `/api/admin/users/:id`. Making someone a co-owner
(POST `/api/admin/owners/:userId`) also promotes them to leadership.

GET `/api/officers/:id/activity` (V0.10 person drawer) returns `stats` (`eventsHosted`: published or completed events they host that have started; `openDesign`: design requests not yet delivered that they requested or are designing; `openPurchases`: their purchase requests that are submitted, approved or fulfilling) and up to 8 recent `items` (`kind` event | design | purchase, `title`, `status`, `role` for design, `at`, `href`), newest first. Drafts are never included. Ex-officers answer 404 to officers, as on GET `/api/officers/:id`.

**Calendar delivery.** Each officer's mode is `ics` or `google`.

- `ics`: dashboard events are emailed as RFC 5545 invitations (METHOD:REQUEST, a stable
  UID per event, SEQUENCE bumped on each update) to the officer's active calendar email.
  Needs `SMTP_HOST`, `SMTP_FROM` and usually `SMTP_USERNAME`/`SMTP_PASSWORD`; port 465
  is implicit TLS, others require STARTTLS (except localhost).
- `google`: GET `/api/me/calendar/google/connect?next=` sends the officer to Google
  consent (PKCE, offline access, scope `calendar.events`); `/auth/google/callback`
  stores the AES-GCM-sealed tokens (token sealing key, docs/configuration.md) with the ID
  token's `sub` as the account's identity (a grant without one is refused with
  `?google=failed`), switches the mode to google and returns to `next` with `?google=connected|cancelled|failed`.
  Needs `GOOGLE_OAUTH_CLIENT_ID`/`_SECRET`, redirect URI `APP_URL/auth/google/callback`.
  DELETE disconnects, revokes the grant and falls back to ics.
  Each grant records the OAuth client ID that issued it; a callback whose consent began
  under another client than the one now in effect is refused with `?google=failed`.
  `google.needsReconnect` is true when the stored grant was issued by a client the
  dashboard no longer uses. Tokens are sealed with the token sealing key, so replacing the
  client secret in Settings keeps them; on an install without that key they are sealed
  with the client secret, which the dashboard then refuses to change.
- Without configuration, `ics.configured`/`google.configured` are false and the UI shows
  "not configured"; choosing google then is 409.
- Event create/update (including CSV import and Luma ingest) sends to every active officer
  with a profile. Each change writes a job to `calendar_outbox` in the same transaction;
  one background worker drains it in FIFO order and each job re-reads the event, so the
  newest content wins; a newer sync of an event (or backfill of an officer) replaces a
  queued one. A job is removed only when all of it succeeded: a failed one stays
  and is retried with backoff (1 minute doubling to an hour) on later changes, and in full
  at startup and hourly; nothing is dropped after repeated failures. Jobs left by a stop or
  crash run at the next start (delivery is at least once, with the same UID and SEQUENCE;
  each send is recorded on its destination before it goes out, a retry of the same
  content reuses the recorded SEQUENCE, and Google events get a stable dashboard-chosen
  id, so a repeated insert updates the first copy). A destination that has received
  invites keeps its work queued while a restart is missing its transport (SMTP or the
  Google OAuth config, or both) and gets it once that is configured again; one that never had a
  working transport, and a Google account the officer has disconnected, are skipped, so on a
  dashboard that never had either the outbox stays empty. Each recipient
  has its own 45s timeout. Upcoming events (not cancelled ones) are backfilled, queued in the
  same transaction, when an officer saves their first profile, finishes onboarding,
  changes their active calendar email or delivery mode (including Disconnect Google), or
  connects Google. `calendar_deliveries` has one row per
  destination (an .ics address, or one Google account, keyed by its `sub`; deliveries
  from a pre-V0.14.1 grant, keyed by its email or by nothing, move to the account when the
  officer reconnects, and their next delivery updates each stored Google event, or creates it
  if that account doesn't have it) recording what it last received
  (a content fingerprint), so unchanged events are never resent, updates replace rather
  than duplicate, a failed attempt keeps the last success, and a newly connected Google
  account gets its own copies. Setting an event's status to cancelled withdraws it from
  every destination that has it; restoring it sends a normal update. Event deletion
  queues a cancellation for every destination still showing the event, or that may show it
  from a send whose outcome was never recorded (the rows cascade, so `eventDelete` stores
  them in the job); failed cancellations are retried until they succeed.
  Shutdown takes at most 15s in all.
- POST `/api/me/calendar/test` sends a sample invite synchronously and reports the result.

## Events (V0.3)

Every officer can create, edit and delete events, set the cover, and request design;
directors and leadership have the same event powers. Each change writes `event.created`,
`event.updated`, `event.deleted`, `event.cover_set` or `event.cover_removed` to the audit log.

- **Fields.** `status` is `draft | published | completed | cancelled`. New events start as
  `draft`; events created by a Luma import or ingest are `published` (so are the rows that
  existed before migration 0009). `description` (≤ 5000), `capacity` (1–100000),
  `hostSubteamId` (a `subteams` id; the name comes back as `hostSubteam`), `hostUserId`.
  `GET /api/lookups` lists `subteams` and active `hosts` for the editor.
- **Luma handoff.** There is no Luma API. The UI shows each field with a copy button,
  the cover to download, and a link to `https://lu.ma/create`. The officer pastes the
  published page back as `lumaUrl`. The server accepts only `https://` on `lu.ma`,
  `www.lu.ma`, `luma.com` or `www.luma.com` with the path `/<slug>` (letters, digits,
  hyphens) or `/event/evt-<id>`; Luma's own pages (`/create`, `/discover`, `/calendar`,
  `/home`, the bare home page and similar) are refused with 400, and so are ports,
  userinfo and backslashes. The stored value is on the canonical host (`https://lu.ma/…`)
  without query, fragment or trailing slash. A Luma page can be linked to one event only
  (409), compared case-insensitively, so `luma.com/X` and `lu.ma/x` are the same page.
  Linking never imports attendees: those still arrive by CSV import or
  `POST /api/ingest/luma`.
- **Luma import publishes drafts.** A Luma guest list for a draft (CSV `kind=luma_guests`, not a
  dry run, or `POST /api/ingest/luma`) moves it to `published`, audited as `event.updated`
  with `reason: luma_import`. Reflection imports and other statuses are left alone.
- **Cover.** `PUT /api/events/:id/cover` takes one image (content is checked against its
  type). It is stored in the database; `coverUrl` is `/api/events/:id/cover?v=<ms>` and
  changes when the cover does. The GET answers with `nosniff` and a sandbox CSP.
- **Host.** New events in the UI preselect their creator as host. Once an event has a host,
  only that host or a director+ can change `hostUserId` (403 otherwise), so the host's right to
  mark the event as not needing design can't be taken by another officer.
- **Luma imports find linked events.** An ingest or CSV import for Luma id `evt-…` updates the
  event whose linked page is `https://lu.ma/event/evt-…` when no event stores that id yet,
  instead of creating a second event.
- **Deactivated host.** Re-sending an event's current host is accepted even after that officer
  was deactivated, so others can still edit or cancel the event; picking an inactive host is 400.
  Clearing the host (`hostUserId: null`) is a host change (host or director+ only).
- **Cancelled events and design.** `DesignEventRef.status` carries the linked event's status; the
  board marks a cancelled event and its design deadline leaves the Home calendar. A card whose due
  date falls after a (moved) event shows "After the event"; the due date itself is not changed.
- **Search.** `q` matches the event name or location.
- **Delete.** Guests, reflections and the cover go with the event. An event that
  purchase requests point at answers 409 until they are moved. The published Luma event
  must be removed in Luma separately.
- **Notion (stub).** On create the server asks `NotionSync` for a page; the stub stores a
  placeholder link and `notion.placeholder` is `true`. See `docs/notion-integration.md`.
- **Design request.** "Request design" opens the Design board's new-request form for the
  event (`/design?new=1&eventId=<id>`). The board prefills it from the event and keeps the
  link on its own side (`design_requests.event_id`), built in the design-requests Pane.

## Membership and Cloudflare

Members use SQL search, exact campus/graduation/officer filters and offset pagination
(default 50, maximum 200). `total` is the filtered count. CSV exports every matching
row, ignores offset/limit, neutralizes spreadsheet formulas, and records an audit event.
Member fields retain the source D1 column names and nulls. Detail is read from the local
mirror; submission payloads are stored locally but are not exposed by this API.

Directors and leadership may patch names, emails, major, graduation year, campus and
pronouns with a required `auditNote`. Join date, officer history, identity, demographics
and membership consent are read-only. UW and CS email domains are validated before D1's
own triggers run. Each external write records intent first, then success or an unconfirmed
outcome. A failed response can mean D1 committed: sync before retrying. Writes and sync
share one lock; overlapping operations return 409. Roles are rechecked before writes.

Cloudflare configuration is environment-only: `CLOUDFLARE_API_TOKEN`,
`CLOUDFLARE_ACCOUNT_ID`, `CLOUDFLARE_ZONE_ID`, `D1_DATABASE_ID` (the ID of
`cseed-membership`). No settings or tokens are sent to the browser. The token needs
Analytics Read and product dataset access; D1 reads need D1 Read, and member editing
also needs D1 Edit. A read-only token supports analytics and mirror pulls but cannot
perform edits. Unset configuration logs a skip for each job and shows Not connected.

The job runs on startup and every 24 hours, with a four-minute deadline (manual Sync now is bounded to 45 seconds, below the HTTP timeout). D1 pages are
250 rows, ordered by primary key. Only a complete successful pull replaces People and
Membership_submissions in a transaction. Analytics queries fail independently per widget;
last successful data remains available with an error and timestamp. Snapshots upsert by
widget and UTC date. Account analytics cover the account; traffic/security cover the
configured zone. Web Analytics reports seven days; other analytics report the prior 24 hours (D1 usage uses the previous UTC date). Demographics stay in the mirror and are never exposed in directory responses. Signup counts include today and 7/30-day windows. If a daily job collides with another operation, it retries in one minute.
Last sync timestamps are epoch milliseconds, nullable before the first success.

Cloudflare references: [D1 query API](https://developers.cloudflare.com/api/resources/d1/subresources/database/methods/query/),
[GraphQL datasets](https://developers.cloudflare.com/analytics/graphql-api/features/data-sets/),
[D1 analytics](https://developers.cloudflare.com/d1/observability/metrics-analytics/).

### External Contacts

All active officers (including director and leadership) may read and edit the shared directory.
Contact writes, event-link replacements and outreach appends are atomic with their audit records.
Service tokens cannot use these session-authenticated endpoints.

| Method | Route | Behavior |
| --- | --- | --- |
| GET | `/api/contacts?q=&type=&topic=&hasSpokenForUs=` | `{items: Contact[]}`, ordered by name. Search covers name, organization, role, email and topics. Type `speaker`/`mentor` includes `both`; `both` matches only `both`. Topic is a case-insensitive exact match. Optional `hasSpokenForUs=true|false` filters speaking history. |
| POST | `/api/contacts` | Create; requires `name`, `type`. Returns `{contact}`. |
| GET | `/api/contacts/:id` | `{contact}` or 404. |
| PATCH | `/api/contacts/:id` | Partial update; omitted fields are preserved. Returns `{contact}`. |
| DELETE | `/api/contacts/:id` | Delete contact, event links and outreach; returns `{ok:true}`. Audit retains the complete prior record. |
| POST | `/api/contacts/:id/outreach` | Append outreach; requires `date` (ISO datetime with offset), `channel`, `outcome`; optional `note`. Returns `{contact}`. Officer comes from the session. |

Contact fields: `id`, `name` (1–200), `org`, `role` (up to 200), `type`
(`speaker`, `mentor`, `both`), `topics` (up to 30 nonblank strings, 100 characters each),
`email` (email or empty), `linkedin` (http/https URL or empty), `notes` (up to 10,000),
`hasSpokenForUs` (boolean, editable; defaults to false for new contacts), `createdAt` and `updatedAt` (epoch milliseconds), `events`, `outreach`, `lastOutreach`.
Create/PATCH accepts `eventIds` (up to 100 distinct existing event IDs); it replaces the links.
Empty strings clear optional text fields; empty arrays clear topics/event links. Nulls are rejected.
Topics are trimmed and deduplicated case-insensitively. Linked events carry `id`, `name`, `startsAt`.
The UI labels only events that have started as past events.

Outreach entries contain `id`, `officerId`, `officerName`, `date`, `channel`, `outcome`, `note`,
`createdAt`. Channels: `email`, `linkedin`, `discord`, `phone`, `in_person`.
Outcomes: `awaiting_reply`, `interested`, `confirmed`, `declined`, `follow_up`.
Dates are normalized to UTC; the latest dated entry wins, with creation time then ID as deterministic
 tie breakers. Backdated entries remain in the history. `lastOutreach` is null before outreach is logged.
General contact edits never change the derived last outreach. Outreach is append-only.

`GET /api/search` also returns `kind: "contact"` for all officers, linking to `/contacts?id=…`.

External Contacts lives at `/contacts`; `/speakers` permanently redirects there, preserving query parameters. Existing `/api/contacts` endpoints remain unchanged. Migration 0011 initializes `has_spoken_for_us` from linked events whose start time is before migration time. Later event-link edits do not override this manually maintained field. Create/PATCH accepts optional `hasSpokenForUs`; omission on PATCH preserves the value, and changes appear in contact audit before/after records. Types remain `speaker`, `mentor`, and `both`; adding `other` is deferred because the existing database CHECK constraint requires a table rebuild.

### Club location and time zone

`GET /api/club/settings` returns `{location, clubTimezone}` for every officer. `PUT` requires active leadership (including owners), rechecks permission in the transaction, and records `club_settings.updated` with before/after values. Directors and officers receive 403. Both fields are required; location is 1–200 characters and clubTimezone is a valid IANA name. Defaults: University of Washington, Seattle / America/Los_Angeles.

Automatic mode detects the browser zone on load, focus, and visibility return, persisting changes through `/api/me/prefs` for calendar emails. Until detection is possible it uses the club zone. Date-only deadlines remain calendar dates; timestamps remain UTC instants. Invitations retain UTC DTSTART/DTEND for interoperability and include the recipient’s display zone as `X-CSEED-TIMEZONE` metadata. Email text uses that same zone. Calendar clients choose their own display zone.

### Buildspace + Launchpad compatibility

Canonical endpoints use `/api/buildspace-launchpad` and `/api/ingest/buildspace-launchpad`. Old paths remain aliases with identical authorization and bodies. `/buildspace` redirects permanently (301) to `/buildspace-launchpad`, preserving query parameters.

### Launchpad cohorts and portal (V0.12)

Design, lifecycle rules and the security model: [launchpad-cohorts.md](launchpad-cohorts.md). Contracts: `Launchpad*` and `Portal*` in `src/core/contracts.ts`. The new officer routes exist only under `/api/buildspace-launchpad` (no legacy alias).

- `GET /api/buildspace-launchpad?cohort=<id>&archived=1`: the register for one cohort (default: newest active by start date), plus `cohorts` (newest first, with counts), `cohortId`, that cohort's builder `accounts`, and the club-wide mentor roster (`email`, `available`, `maxProjects`, `load`, `account`). Unknown cohort 404; `archived` other than `0`/`1` is a 400.
- `PUT /projects/:id`: `cohortId` picks the cohort when creating (an archived cohort is 409; older clients that omit it get the newest active cohort; 400 when none exists). Ignored on update. `PUT /people/:id` also takes `designation`, `pronouns`, `bio` and `email`; omitted fields keep their stored values. A builder cannot move between cohorts (409). `POST /activity` takes `visibility` (`team` | `mentors` | `officers`, default `officers`); Discord ingest writes `team`.
- Writes to an archived project, builder or cohort return 409 (restore first). Ingest for an archived builder, project or cohort returns 400.
- Cohorts (director): `POST /cohorts`, `PATCH /cohorts/:id` (partial; `status` archives/restores), `DELETE /cohorts/:id` (only when nothing references it, else 409). Duplicate names (case-insensitive) are 409.
- Invites (officer): `POST /cohorts/:id/invites` with `{invites: [{email, name?}] (1–200), method}`. Emails are lowercased. Duplicates in the request, already-active and disabled accounts are skipped with a reason; a pending invite is re-issued (new token, 14-day expiry). Email is sent in the background through the SMTP mailer; `links` lists join URLs when `method` is `link`/`both` or SMTP is not configured. `POST /accounts/:id/resend` re-issues a pending invite and always returns the link. `POST /accounts/:id/disable` / `POST /accounts/:id/enable` (director) end or restore access; enabling an account that never accepted makes it a pending invite again. `DELETE /accounts/:id` revokes a pending invite (409 otherwise). Mentor accounts need director access for every account action.
- Roster: `POST /mentors/:contactId/invite` (director; email defaults to the contact's), `PUT /mentors/:contactId/settings` `{available, maxProjects|null}` (officer).
- Auto-assign (officer): `POST /cohorts/:id/auto-assign/preview` returns a plan; `POST /cohorts/:id/auto-assign` `{assignments}` applies it all-or-nothing (409 when any pair is stale or over a cap).
- Archive (officer) / delete (director): `POST /projects/:id/archive` / `POST /projects/:id/restore`, `DELETE /projects/:id` (no builders and no activity), `POST /people/:id/archive` / `POST /people/:id/restore`, `DELETE /people/:id` (no activity; deletes their portal account). Archive and restore are idempotent.
- Portal: `GET /api/portal/invite?token=` (public, rate-limited), `GET /api/portal/me`, `POST /api/portal/logout`, `GET /api/portal/builder`, `POST /api/portal/builder/onboarding`, `PATCH /api/portal/builder/profile`, `PATCH /api/portal/builder/project`, `POST /api/portal/builder/activity`, `GET /api/portal/mentor`, `POST /api/portal/mentor/activity`. Builders in an archived cohort read but get 409 on writes. Unsafe portal requests from another origin are 403.
- Sign-in: `/auth/login?launchpad=<token>` accepts an invite; `/auth/login?portal=1` signs a bound account in. Outcomes redirect to `/launchpad`, `/launchpad/join?error=invalid|expired|used|disabled|discord_taken|failed`, or `/launchpad/login?error=not_found|disabled|archived`. The ordinary officer sign-in falls through to a portal session when the Discord account has no officer account but has an active portal account.

## Organization calendar and programs (V0.15)

See [org-calendar.md](org-calendar.md) and [programs.md](programs.md). Shared contracts are
OrgCalendar*, OrgEvent*, Program* and OrgGoogleStatus in both contract files.

- Officer or calendar:read/calendar:write service token: GET /api/orgcal/calendars;
  GET /api/orgcal/events?from&to&cal (date range, to exclusive, maximum 366 days).
  OrgCalendarsResponse has `googleConnected` (org account connected and not revoked) and
  `syncProblem` (needs reconnect or last pass failed); no email or error text.
- Officer or calendar:write token: POST /api/orgcal/events; PATCH/DELETE /api/orgcal/events/:id.
  Internal/External only; locked Programs/Events return 403. Responses are {event} or {ok:true}.
  `rrule` accepts `RRULE:FREQ=DAILY|WEEKLY|MONTHLY` with optional INTERVAL=1..52, BYDAY
  (weekly only) and one of UNTIL/COUNT=1..500; anything else is 400 (see org-calendar.md).
  OrgCalendarEvent has nullable `seriesStartsAt`/`seriesEndsAt` (master DTSTART/DTEND). PATCH
  keeps a recurring series on its original date unless `moveSeriesStart: true`.
- Officer: GET/POST /api/programs; PATCH/DELETE /api/programs/:id;
  POST/DELETE /api/programs/:id/exceptions (DELETE takes onDate query).
- Officer GET /api/program-tracks; leadership POST /api/program-tracks.
- Leadership: GET /api/settings/org-google/status (read-only account status).
- Owner: navigation GET /api/settings/org-google/connect, OAuth callback
  /auth/org-google/callback, DELETE /api/settings/org-google. These sign-in management
  operations recheck ownership from the DB; callback and disconnect recheck inside the
  write transaction. Non-owner leadership receives 403. Owners manage sign-ins on `/setup`.
- Owner (Drive file storage, [Integrations](integrations.md#files-in-a-google-shared-drive)):
  GET /api/settings/drive/status (`DriveStatus`: account email, root folder, reachable,
  `canWrite`, usage with `measuredAt`; never tokens; usage comes from the daily check or the
  day's first load, and `?refresh=1` measures it again), navigation GET /api/settings/drive/connect, OAuth callback
  /auth/drive-google/callback, PUT /api/settings/drive/root (`DriveRootRequest`: a folder id or
  `drive.google.com/drive/folders/…` link, checked for Content-manager access; 409 when
  `DRIVE_ROOT_FOLDER_ID` is set or no account is connected), DELETE /api/settings/drive
  (revokes the grant).
  OrgGoogleStatus adds `needsReconnect` (revoked refresh token) and nullable `lastSyncError`.
- Token/MCP agent meeting writes default to sendInvites:false unless the request sets it.
- Event create/update accepts nullable startsAt and inclusive tentativeFrom/tentativeTo dates.
  EventListItem startsAt is an empty string for tentative events and gains nullable range fields.
  Tentative Events follow the same convention wherever an event start is returned: lookups
  `events[]` and contact `events[]` have `startsAt:""` plus nullable `tentativeFrom`/`tentativeTo`;
  officer activity items have `at:""`, status `tentative` and the range. Search shows a
  "Tentative <from> – <to>" subtitle. Tentative Events sort at tentativeFrom, are left out of the
  calendar feed (they appear on the org Events calendar) and of time-based stats (hosted counts,
  last event, events summary).

### Organization setup and teams

A new install starts with one account (the bootstrap owner) and one team (Design). Before
anyone else is added, leadership finishes a one-time **organization setup** at `/org-setup`:
name the organization and set its location and time zone, create the teams, optionally
save the Discord and Google keys, review, then (after finishing) invite the first officers. Migration `0043` marks
an install that was already in use (any profile, any invite, or more than one user) as
complete and names it "CSEED", so it is never sent through setup.

- `GET /api/me` carries `orgSetupRequired`. While it is true, sign-in sends leadership to
  `/org-setup` (before `/onboarding`), and the web client keeps leadership there. Directors
  and officers are not redirected.
- Until setup is finished, `POST /api/invites` and `POST /api/admin/users` answer
  **409 `org_setup_required`**, checked inside the write transaction.
- `POST /api/org-setup/complete` needs a non-empty organization name and at least one team
  (any team), and the caller must have a school email and a sign-in email (captured from
  their Cloudflare sign-in, or typed in step 1 as "Your school email"); otherwise **409
  `org_setup_incomplete`** with `details.missing` listing `orgName`, `teams` and/or
  `schoolEmail`. It completes once: repeating it
  returns `{orgSetupRequired:false}` and changes nothing. Audited as `org_setup.completed`.
- `GET /api/org-setup/progress` returns `{step, completed, completedAt}`: the furthest step of the wizard
  reached so far (`organization`, `teams`, `connections`, `review`, then `invite` and `done`),
  whether setup is finished, and when. It is kept on the server (migration `0047`,
  `club_settings.org_setup_step`), so signing out, closing the tab or using another device
  resumes at that step. `PUT` with `{step}` records a step as reached; the stored step only
  moves forward, and each forward move is audited as `org_setup.step` (before and after step). Finishing setup sets `invite` (the wizard's last step, shown once);
  `invite` and `done` are refused with **409 `org_setup_required`** before that, and `done`
  records that the wizard was left (owners only: **403** for other leadership, because it
  ends the invite step for everyone), after which `/org-setup` redirects Home.
- `PUT /api/club/settings` takes an optional `orgName` (trimmed, 1 to 80 characters); a
  save that leaves it out keeps the current name. `GET` always returns `orgName`, which is
  empty on a new install. Invite DMs name the organization, or "the officer team" without one.

Teams are the `subteams` table. A new install has none: leadership creates every team.
`GET /api/subteams` returns `{subteams:[{id,name,members,handlesDesign}]}`, where `members`
counts the people on the team (someone on several teams counts on each). Leadership creates
(`POST {name, handlesDesign?}`), changes (`PATCH {name?, handlesDesign?}`, at least one) and
removes teams; each change is audited (`subteam.created`, `subteam.renamed`,
`subteam.updated` for a switch-only change, `subteam.deleted`).

- Names are trimmed, 1 to 60 characters, and unique ignoring letter case:
  **409 `team_name_taken`**. No name is reserved.
- **Handles design requests** (`handlesDesign`) is a switch on any team; several teams may
  have it. A person is a designer when any of their teams has it on. Before 0.17 the powers
  followed the team named "Design", which could not be renamed or removed; that team, where an
  install has one, is now an ordinary team with the switch on. The
  `design_team_protected` error is gone.
- A person may be on several teams (`officer_subteams`), and an invite may give several
  (`invite_subteams`). An event still has one host team, and a calendar team invitee is one
  team; it reaches everyone on that team, once each.
- `DELETE` refuses the last remaining team once organization setup is complete
  (**409 `last_team`**). A team that still has people, invites, hosted events or calendar
  invitees answers **409 `team_in_use`** with `details`
  `{profiles, invites, events, calendarInvitees}`; pass `?reassignTo=<team id>` to remove it
  in one transaction: people and invites that would be left with no team are put on that
  team, the others just lose this one, and its events and calendar invitees move there. If
  the target handles design requests, the people moved onto it become designers. An unknown
  or identical `reassignTo` is a 400.
- Nobody without leadership adds themselves to a team that handles design requests; a
  director or leadership adds them. This holds on every route that writes a person's
  teams: their own profile, `PATCH /api/officers/:id` on themselves (`subteamIds` or the old
  `subteamId`) and `PATCH /api/invites/:id` on the invite that created their account (403).
  A design team someone else gave them may be kept.

### Teams on a write

Invites (`POST`, `PATCH /api/invites`), `POST /api/admin/users`, `PATCH /api/officers/:id` and
`PUT /api/me/profile` take `subteamIds`: an array of one or more team ids (at most 50, repeats
ignored), which replaces the whole list. An unknown id is a 400. The single `subteamId` these
requests took before 0.17 is **deprecated** and still accepted for one release as a list of
one, so the MCP tools and scripts keep working; `subteamIds` wins when both are sent. Responses
carry `subteams: [{id, name}]`, ordered by name, where they carried one `subteam`: on officers,
invites, the own profile and `onboarding`. `GET /api/members` lists each officer's team names
as `subteams: string[]`.

### Owner setup status

`GET /api/setup/status` requires an active owner and returns
`{integrations: [{key, label, state, detail, action, docs}]}`.
States are `connected`, `configured`, `missing`, or `error`; actions are
`connect`, `env`, or `none`. Metadata is limited to account emails, root folder
name, quota percentage and successful-operation timestamps. It never returns
credentials or webhook URLs. Missing optional export/backup integrations are
identified in the detail text. Host secrets are configured outside the UI, except the
connections below.

### Connections (owner only)

Four keys can be replaced from the dashboard: `discord-bot` (field `token`),
`discord-webhook` (`url`), `google-oauth` (`clientId`, `clientSecret`) and
`google-service-account` (`key`, `driveRootFolderId`). Every route requires an active owner
signed in to the dashboard: other leadership, directors and officers get 403, a service
token 401, and an agent acting for an owner 403. None is an MCP tool.

- `GET /api/settings/connections` → `{writable, readOnlyReason, enableCommands, connections}`.
  Each connection has `name`, `label`, `purpose`, `note`, `testNote`, `state`
  (`active`, `incomplete`, `unset`), `source` (`dashboard` = saved here, `host` = the host's
  file or environment, `none`), `updatedAt` and `updatedBy` (for a saved value: the file's
  modification time and the last audit actor; otherwise null) and `fields`
  `[{name, label, secret, set, value}]`. `value` is null for every secret, saved or not; the
  client ID and the Drive root folder ID are returned in full. `writable` is false when the
  server has no managed secrets directory it can write; `enableCommands` then lists the host
  commands that add it.
- `PUT /api/settings/connections/{name}` `{values: {<field>: string}, force?, reconnect?}` → checks the
  format, tests the values, writes the files, swaps the affected client in and returns
  `{connection, test: {ok, message}, reconnectRequired}`. Every field of the connection is required. 400 for a
  malformed value (never bypassed by `force`); 409 `conflict` with
  `details: {reason: "test_failed", test}` when the test fails and `force` is not true; 503
  `not_configured` with `details.enableCommands` when the page is read-only; 429 past 20
  tests and saves a minute per owner.
- `DELETE /api/settings/connections/{name}` `?reconnect=true` → removes the saved files; the
  host value is in effect again. Returns `{connection, reconnectRequired}`.
- For `google-oauth`:
  - without a token sealing key every save and removal is refused with 409 `conflict`,
    `details: {reason: "sealing_key_missing", enableCommands}`;
  - a save, or a removal that falls back to the host's client, that changes the client ID
    while Google grants issued by another client are stored is refused with 409 `conflict`,
    `details: {reason: "reconnect_required", accounts}`, and nothing changes.
    `reconnect: true` (PUT body) or `?reconnect=true` (DELETE) confirms it;
    `reconnectRequired` then counts the accounts that must reconnect (0 otherwise), and
    those grants report `needsReconnect`. Replacing only the secret, or removing the only
    client, needs no confirmation: tokens are sealed with the sealing key.
- `POST /api/settings/connections/{name}/test` `{values?}` → `{ok, message}` for the given
  values, or for the values in effect when none are given. It never changes anything.

No route returns a saved secret, and request bodies are not logged or audited. Changes are
audited as `connection.updated` and `connection.cleared` with the connection name, the
actor, the source and the non-secret values.
