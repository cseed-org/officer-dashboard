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
    its email, trimmed and lower-cased, belongs to a checked-in guest, or is another address
    that guest registered with. One guest's answers from two addresses count once.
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
  404 `not_found`, 409 `conflict` / `invalid_transition` / `over_tolerance`,
  413 `too_large` (a JSON body over the size limit), 422 `import_failed`,
  429 `rate_limited` (with `Retry-After`). On 429, `/oauth/token` and `/oauth/register` return
  `Retry-After` and an OAuth JSON error (`slow_down` and `temporarily_unavailable`, respectively).
  Other `/auth/*` and `/oauth/*` rate-limit responses are plain text. `/mcp` uses JSON-RPC.
- Every response to a signed-in session carries `X-Perm-Version`, a 16-hex fingerprint of the
  user's owner flag, team memberships and every team's permissions, computed on each
  request. The web client compares it with
  the version its `/api/me` was loaded with and refetches `/api/me` when it differs (see
  [roles and permissions](roles-and-permissions.md#permission-changes-apply-at-once)).
- CI validates seeded Go responses against these schemas with `scripts/contract-check.mjs`;
  run it locally with `npm run contract-check`.

## Auth column

| Value | Meaning |
| --- | --- |
| public | No session needed. |
| owner | Active dashboard owner (`isOwner=true`). Owner-only operations recheck authorization inside the transaction. No permission replaces it. |
| officer | Any signed-in, active officer. |
| `permission_key` | An officer who holds that permission through one of their teams, or an owner (owners hold every permission). Checked in the handler (`c.can`), and again inside the write transaction (`c.canIn`); others get 403. The twelve keys are in [Roles and permissions](roles-and-permissions.md#permissions). |
| token:&lt;scope&gt; | `Authorization: Bearer <service token>` with that scope (issued on `/settings#service-tokens`). No session. |
| portal / portal:builder / portal:mentor | A Launchpad portal session (`cseed_launchpad` cookie, `__Host-` over HTTPS) for any, a builder, or a mentor account. Never an officer session: officer cookies get 401 here, and portal cookies get 401 on every officer endpoint. |

## Endpoints

| Method | Path | Auth | Query | Body | Response |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/members` | officer | `MembersQuery` | — | `MembersResponse` |
| GET | `/api/members/export` | `edit_officers` | `MembersExportQuery` (`limit` and `offset` honoured when sent) | — | CSV |
| GET | `/api/members/:id` | officer | — | — | `MemberDetailResponse` |
| PATCH | `/api/members/:id` | `edit_officers` | — | `MemberUpdateRequest` | `MemberResponse` |
| POST | `/api/members/:id/remove` | `edit_officers` | — | `MemberRemoveRequest` | `MemberRemovedResponse` |
| POST | `/api/members/:id/restore` | `edit_officers` | — | `MemberRestoreRequest` | `MemberResponse` |
| GET | `/api/members/:id/delete-preview` | `edit_officers` | — | — | `MemberDeletePreviewResponse` |
| POST | `/api/members/:id/delete` | `edit_officers` | — | `MemberDeleteRequest` | `MemberDeletedResponse` |
| PUT | `/api/members/:id/potential-alum` | `admin` | — | `MemberAlumRequest` | `MemberAlumResponse` |
| DELETE | `/api/members/:id/potential-alum` | `admin` | — | — | `MemberAlumResponse` |
| POST | `/api/cloudflare/sync` | `edit_officers` | — | — | `CloudflareSyncResponse` |
| GET | `/api/cloudflare/widgets` | officer | — | — | `CloudflareWidgetsResponse` |
| GET | `/api/health` | public | — | — | `HealthResponse` |
| POST | `/api/hooks/google-calendar` | public (Google push channel token) | — | — | `204`, no body ([live updates](org-calendar.md#live-updates-from-google)) |
| POST | `/api/hooks/luma` | public (Luma webhook signature) | — | Luma webhook | `{result}` ([Luma](integrations.md#luma)) |
| GET | `/robots.txt` | public | — | — | `text/plain` |
| GET | `/api/me` | officer | — | — | `MeResponse` |
| GET | `/api/me/stats` | officer | — | — | `MyStats` |
| GET | `/api/club/settings` | officer | — | — | `ClubSettings` |
| PUT | `/api/club/settings` | `organization_settings` | — | `ClubSettingsUpdate` | `ClubSettings` |
| GET | `/api/club/link-icons/:link` | officer | — | — | binary (PNG or cleaned SVG) |
| PUT | `/api/club/link-icons/:link` | `organization_settings` | — | multipart `file` | `ClubSettings` |
| GET | `/api/club/welcome-pictures` | officer | — | — | `WelcomePicturesResponse` |
| GET | `/api/club/welcome-pictures/:id` | officer | — | — | binary (JPG) |
| POST | `/api/club/welcome-pictures` | `organization_settings` | — | multipart `file`, `alt` | `WelcomePicturesResponse` |
| PUT | `/api/club/welcome-pictures` | `organization_settings` | — | `WelcomePicturesPut` | `WelcomePicturesResponse` |
| GET | `/api/subteams` | officer | — | — | `TeamsResponse` |
| POST | `/api/subteams` | `manage_teams` | — | `TeamWriteRequest` | 201 `TeamResponse` |
| PATCH | `/api/subteams/:id` | `manage_teams` | — | `TeamUpdateRequest` | `TeamResponse` |
| DELETE | `/api/subteams/:id` | `manage_teams` | `reassignTo` | — | 204, no body |
| PUT | `/api/subteams/:id/permissions/:permission` | Admin and the permission being granted | — | — | `{permissions: Permission[]}` |
| DELETE | `/api/subteams/:id/permissions/:permission` | Admin and the permission being revoked | — | — | 204, no body |
| POST | `/api/org-setup/complete` | `manage_connections` | — | — | `OrgSetupCompleteResponse` |
| GET | `/api/org-setup/progress` | `manage_connections` | — | — | `OrgSetupProgress` |
| PUT | `/api/org-setup/progress` | `manage_connections` | — | `OrgSetupProgressPut` | `OrgSetupProgress` |
| GET | `/api/org-setup/sign-in-email` | `manage_connections` | — | — | `SignInEmailResponse` |
| PUT | `/api/org-setup/sign-in-email` | owner | — | `SignInEmailPutRequest` | `SignInEmailResponse` |
| GET | `/api/me/prefs` | officer | — | — | `WidgetPrefs` |
| PUT | `/api/me/prefs` | officer | — | `PrefsUpdate` | `WidgetPrefs` |
| GET | `/api/me/calendar-widget` | officer | — | — | `CalendarWidgetOptions` |
| PUT | `/api/me/calendar-widget` | officer | — | `CalendarWidgetUpdate` | `CalendarWidgetOptions` |
| GET | `/api/calendar/feed` | officer | `start`, `end`, `sources` | — | `CalendarFeed` |
| GET | `/api/invites` | `invite_officers` | — | — | `InvitesResponse` |
| POST | `/api/invites` | `invite_officers` | — | `InviteCreateRequest` | `InviteResponse` |
| PATCH | `/api/invites/:id` | `invite_officers` | — | `InviteUpdateRequest` | `InviteUpdateResponse` |
| DELETE | `/api/invites/:id` | `invite_officers` | — | — | `OkResponse` |
| GET | `/api/officers` | officer | — | — | `OfficersResponse` |
| GET | `/api/officers/:id` | officer | — | — | `OfficerResponse` |
| GET | `/api/officers/:id/activity` | officer | — | — | `OfficerActivityResponse` |
| PATCH | `/api/officers/:id` | `edit_officers` | — | `OfficerUpdateRequest` | `OfficerResponse` |
| GET | `/api/me/profile` | officer | — | — | `ProfileResponse` |
| PUT | `/api/me/profile` | officer | — | `ProfileUpsertRequest` | `ProfileResponse` |
| PUT | `/api/me/onboarding` | officer | — | `OnboardingSaveRequest` | `OnboardingResponse` |
| POST | `/api/me/onboarding/complete` | officer | — | — | `OnboardingCompleteResponse` |
| GET | `/api/me/calendar` | officer | — | — | `CalendarSettings` |
| PUT | `/api/me/calendar` | officer | — | `CalendarEmailRequest` | `CalendarSettings` |
| GET | `/auth/google/callback` | public | — | — | redirect to `/settings?google=retired` |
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
| POST | `/api/events/:id/luma/refresh` | officer | — | — | `LumaRefreshResponse` |
| GET | `/api/events/:id/luma/guests` | officer | — | — | `LumaGuestsResponse` (Plus) |
| POST | `/api/events/:id/luma/guests/:guestId` | officer | — | `LumaGuestSetRequest` | `LumaGuestsResponse` (Plus) |
| POST | `/api/events/import` | officer | — | multipart: `CsvImportFields` + `file` | `CsvImportResponse` |
| GET | `/api/analytics/attendance` | officer | `AnalyticsQuery` | — | `AnalyticsAttendanceResponse` |
| GET | `/api/analytics/growth` | officer | `AnalyticsQuery` | — | `AnalyticsGrowthResponse` |
| GET | `/api/analytics/events` | officer | `AnalyticsQuery` | — | `AnalyticsEventsResponse` |
| GET | `/api/analytics/people` | officer | `AnalyticsPeopleQuery` | — | `AnalyticsPeopleResponse` |
| GET | `/api/people/reviews` | officer | — | — | `PeopleReviewsResponse` |
| POST | `/api/people/reviews/:id` | officer; `confirm` needs `edit_officers` | — | `MatchReviewDecision` | `OkResponse` |
| GET | `/api/people/:id` | officer; a removed member needs `edit_officers` or `admin`, the potential alum mark `admin` | — | — | `PersonProfile` |
| POST | `/api/people/merges/:id/undo` | `edit_officers`; never an agent | — | — | `MergeUndoneResponse` |
| POST | `/api/people/holds/:id` | officer | — | `EventHoldDecision` | `CsvImportResponse` |
| POST | `/api/ingest/luma` | token:ingest:luma | — | `LumaIngestRequest` | `LumaIngestResponse` |
| GET | `/api/requests` | officer | `PurchaseRequestsListQuery` | — | `PurchaseRequestsListResponse` |
| POST | `/api/requests` | officer | — | `PurchaseRequestCreateRequest` | `PurchaseRequestResponse` |
| GET | `/api/requests/:id` | officer | — | — | `PurchaseRequestResponse` |
| PATCH | `/api/requests/:id` | officer | — | `PurchaseRequestUpdateRequest` | `PurchaseRequestResponse` |
| DELETE | `/api/requests/:id` | officer | — | — | `OkResponse` |
| POST | `/api/requests/:id/submit` | officer | — | — | `PurchaseRequestResponse` |
| POST | `/api/requests/:id/approve` | `approve_purchases` | — | `PurchaseDecisionRequest` | `PurchaseRequestResponse` |
| POST | `/api/requests/:id/deny` | `approve_purchases` | — | `PurchaseDenyRequest` | `PurchaseRequestResponse` |
| POST | `/api/requests/:id/transition` | `approve_purchases` | — | `PurchaseTransitionRequest` | `PurchaseRequestResponse` |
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
| PUT | `/api/finance/budgets` | `approve_purchases` | — | `BudgetsUpsertRequest` | `BudgetsResponse` |
| GET | `/api/finance/periods` | `approve_purchases` | — | — | `FiscalPeriodsResponse` |
| POST | `/api/finance/periods` | `approve_purchases` | — | `FiscalYearPeriodsCreateRequest` | `FiscalPeriodsResponse` |
| POST | `/api/finance/periods/:id/close` | `approve_purchases` | — | `FiscalPeriodCloseRequest` | `FiscalPeriodsResponse` |
| GET | `/api/finance/accounts` | `approve_purchases` | — | — | `ChartOfAccountsResponse` |
| POST | `/api/admin/owners/:userId` | owner | — | — | `AdminUserResponse` |
| DELETE | `/api/admin/owners/:userId` | owner | — | — | `AdminUserResponse` |
| POST | `/api/admin/owners/transfer` | owner | — | `OwnerTransferRequest` | `AdminUsersResponse` |
| GET | `/api/admin/users` | `edit_officers` or `deactivate_accounts` ³ | — | — | `AdminUsersResponse` |
| POST | `/api/admin/users` | `invite_officers` | — | `AdminUserCreateRequest` | `AdminUserResponse` |
| PATCH | `/api/admin/users/:id` | `edit_officers` (edits), `deactivate_accounts` (`active`) ³ | — | `AdminUserUpdateRequest` | `AdminUserResponse` |
| GET | `/api/admin/tokens` | `audit_log_and_tokens` | — | — | `ServiceTokensResponse` |
| POST | `/api/admin/tokens` | `audit_log_and_tokens` | — | `ServiceTokenCreateRequest` | `ServiceTokenCreateResponse` |
| DELETE | `/api/admin/tokens/:id` | `audit_log_and_tokens` | — | — | `OkResponse` |
| GET | `/api/admin/audit` | `audit_log_and_tokens` | `AuditLogQuery` | — | `AuditLogResponse` |
| GET | `/api/admin/access-sync` | `approve_sign_in_changes` | — | — | `AccessSyncStatus` |
| POST | `/api/admin/access-sync/approve` | `approve_sign_in_changes` | — | `AccessSyncApproveRequest` | `AccessSyncOkResponse` |
| POST | `/api/admin/access-sync/drift-checked` | `approve_sign_in_changes` | — | `AccessSyncDriftCheckedRequest` | `AccessSyncOkResponse` |
| POST | `/api/admin/access-sync/pause` | `approve_sign_in_changes` | — | — | `AccessSyncOkResponse` |
| POST | `/api/admin/access-sync/resume` | `approve_sign_in_changes` | — | — | `AccessSyncOkResponse` |
| POST | `/api/admin/access-sync/restore` | `approve_sign_in_changes` | — | `AccessSyncRestoreRequest` | `AccessSyncOkResponse` |
| POST | `/api/admin/access-sync/take-over/preview` | owner | — | `AccessTakeOverPreviewRequest` | `AccessTakeOverPreview` |
| POST | `/api/admin/access-sync/take-over` | owner | — | `AccessTakeOverRequest` | `AccessTakeOverResponse` |
| POST | `/api/admin/access-sync/release` | owner | — | `AccessSyncReleaseRequest` | `AccessSyncOkResponse` |
| GET | `/api/admin/agents` | `manage_connections` (browser session) | — | — | `AdminAgentsResponse` |
| DELETE | `/api/admin/agents/:id` | `manage_connections` (browser session) | — | — | `OkResponse` |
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

Calendar widget options and default feeds are described in [calendar-widget.md](calendar-widget.md).
Buildspace ([buildspace.md](buildspace.md)), Launchpad cohort and portal
([launchpad-cohorts.md](launchpad-cohorts.md)), and OAuth/MCP ([mcp.md](mcp.md)) routes are
documented in those guides.

¹ `?format=csv` returns `text/csv`. `:report` is one of `FINANCE_REPORTS` (`src/core/constants.ts`).
Officers may read `budget-vs-actual` and `fund-balances` (`OFFICER_FINANCE_REPORTS`); the
other reports need `approve_purchases` (403 otherwise).
With `fundId`, `totals` in the summary and in `budget-vs-actual` hold that fund's own budget lines and
all its spending. All-funds budget lines stay visible outside them, with every fund's figures: in the
summary's `allFunds`, and as the report's last rows (`fund` null, "All funds" in the CSV).

² Any officer may set `needed` or `unknown`; `not_needed` needs **Handles design requests** (`handles_design`) or the event's host.

³ The endpoint contract lists `auth: 'officer'` for these two, because its `Auth` type holds a
single value. The handler enforces the rule shown: listing needs either permission; a PATCH
that changes `active` needs `deactivate_accounts`, any other field needs `edit_officers`, and a
body with both needs both. An owner target also needs an owner. A `role` field is refused (400).

## Search

`GET /api/search?q=<text>&limit=<1..50, default 20>` powers the sidebar search. `q` is trimmed,
1–100 characters, matched case-insensitively as a substring (LIKE wildcards in the text are
literal) against:

| Kind | Who sees it | Matched on | `title` / `subtitle` | `href` |
| --- | --- | --- | --- | --- |
| `event` | all officers | name, location, Luma id | name / `<date in the viewer's time zone> · <location>` | `/events?id=<id>` |
| `request` | all officers; other officers' drafts only with `approve_purchases` | number, title, vendor | title / `<number> · <vendor> · <status>` | `/finance?id=<id>` |
| `contact` | all officers | name, organization, role, email, topics | name / `<org> · <role> · <type>` | `/contacts?person=<id>` |
| `user` | `edit_officers` or `deactivate_accounts` | name, email, title | name / `<title> · <email>` | `/officers?person=<id>` |
| `account` | `approve_purchases` only | code, name | `<code> <name>` / account type | `/finance?tab=reports&report=trial-balance` |

Owners hold every permission, so they find every kind. Results are ordered best match first (the primary field starts with the query, then contains
it, then another field matches), ties broken by kind and recency, and cut to `limit`. No match
is `{ "results": [] }`. A missing or blank `q`, or a `limit` outside 1–50, is a 400.

## Live typing

`GET /api/live` is a tab's Server-Sent Events stream and `POST /api/live` joins a record, sends
a draft or leaves; officers' browser sessions only, nothing stored. Protocol, permission scoping
and limits: [Rich text and live typing](live-typing.md#live-typing). With `LIVE_TYPING=off` both
answer 404. A draft for a field the record kind does not have is 400, and one past the limits on
held text is 413. The stream ends when its session does. Long text fields are Markdown under
their existing names and limits.

## Rules the backend enforces

- **Requests.** Every officer can read every request. Only the requester edits or deletes a
  draft (`PATCH`/`DELETE` → 409 after submission) and submits it. Status moves must be allowed
  by `CanTransition` in `server/internal/purchases/lifecycle.go`, else 409 `invalid_transition`.
  Nobody approves their own request (403), whatever their permissions. `totalCents` is always computed
  server-side. `PurchaseRequestDetail.allowedTransitions` and `canEdit` tell the UI which
  buttons to show for the current user.
- **Purchase deadlines.** `neededBy` is an optional date-only `YYYY-MM-DD` (list items and
  detail both carry it). On create, and whenever an edit changes it, it must not be before
  today on the officer's effective time zone (400 with a `neededBy` field error); an
  unchanged deadline that has since passed may stay. Edits follow the draft rule above and
  are audited in `request.updated`. `GET /api/requests?sort=deadline` lists only requests
  with a deadline, soonest first (cursor `YYYY-MM-DD|id`); the default `sort=newest` is
  unchanged. `counts` ignores the order, so it includes requests without a deadline. See [Purchase deadlines](purchase-deadlines.md).
- **No self-payout.** The requester never settles (`fulfilled`, `reimbursed`) or closes their
  own request, whatever their permissions (403); another holder of `approve_purchases` does. `allowedTransitions` leaves
  those moves out for the requester. The same holds for the purchasing agent: a token never
  sees or claims (409) a job for a request its creator filed, and a completion that arrives
  anyway is held (`job.held_for_review`, 409) for another approver to settle.
- **Settlement ceiling.** A holder of `approve_purchases` may record at most the approved estimate plus the agent
  tolerance (`AGENT_SETTLEMENT_TOLERANCE_*`, default max(estimate × 1.10, estimate + $25);
  see [integrations](integrations.md#agent-settlement-tolerance));
  more answers 409 `over_tolerance` and an owner settles it. `PurchaseRequestDetail.maxSettlementCents`
  carries the viewer's ceiling (null when they cannot settle, or for an owner).
- **Settlement: the actual amount replaces the estimate.** `totalCents` is the approved
  estimate (quantity × unit cost + tax/shipping). While a request is `approved` or
  `fulfilling`, that estimate counts as *committed* (encumbered) in budget figures, but not in
  those of a fiscal year that has not started. Moving
  to `fulfilled` or `reimbursed` (`POST /api/requests/:id/transition` with a
  `PurchaseSettlement` body, or the agent's `POST /api/agent/jobs/:id/complete`) requires
  `actualTotalCents`. The backend then:
  1. stores it on the request (`PurchaseRequestDetail.actualTotalCents`);
  2. posts the journal entry for **`actualTotalCents`**, not `totalCents`;
  3. releases the commitment for the estimate.

  Example: a $100.00 approved request bought for $95.00 shows $100.00 committed until
  settlement, then $95.00 spent and $0 committed. The actual amount may be higher or lower
  than the estimate; both stay on the request. `attachmentIds` links files already
  uploaded to the request; its other receipts are linked too.
- **Approve** enqueues a `fulfillment_jobs` row for club purchases and sends a Discord
  notification; submit / deny / fulfilled also notify.
- **Back to approved.** A holder of `approve_purchases` other than the requester can send a request being bought
  (`fulfilling`) back with `POST /api/requests/:id/transition {"to":"approved"}` (the purchase fell
  through, or an agent claim went stale). Its queued, held or claimed job is cancelled, never re-queued, so
  nothing is bought twice: an approver buys it by hand, or cancels it. `to: "approved"` on any other status is 409; decisions use `/approve`.
  The agent's queue (`GET /api/agent/jobs`) lists a queued job only while its request is `approved`.
  Settlement amounts are capped at $1,000,000,000.00 (`actualTotalCents` ≤ 100000000000).
- **Design requests.** Every officer sees the whole board (`GET /api/design-requests`) and
  can create a request, comment, and attach reference files. The designers are the active
  users on any team that has the **Handles design requests** permission (`handles_design`;
  the team's `handlesDesign` field shows it, see
  [Organization setup and teams](#organization-setup-and-teams)). Any team can have it,
  several can, and a team's name gives nothing. With no such team the board has no designers.
  - Designers assign any designer (themselves included) and move cards between New,
    Accepted, In progress and In review. Moving an unassigned card past New assigns the
    designer who moved it. Designers must move work back to New before unassigning (409).
    Owners can move unassigned work and assign or unassign at any stage,
    but can only assign designers (400).
  - **Requester approval uses `POST /approve`** while the card is In review; other users get
    403. An owner alone may instead use `POST /move` with `stage: "delivered"` and
    `confirmDeliveryOverride: true`. This writes a `design_request.delivery_overridden` audit
    entry and leaves requester approval metadata empty. Nobody else can override delivery. The requester can instead send it back with `move` → `in-progress` ("Request
    changes"). Designers can reopen a delivered card to In progress, which clears the approval.
  - The requester (or an owner) edits the fields until delivery (409 after). The requester
    can withdraw (`DELETE`) while the card is New; owners can delete any time.
  - Files: `reference` from the requester or the design team until delivery; `review` from
    the design team while the card is open; `delivered` from the design team at any stage
    (owners share the design team's file rights, as with assign/move). Same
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
    `needed`; setting `not_needed` needs `handles_design` or the event's host (403 otherwise), both
    through `PUT /api/events/:id/design-need` and the `designNeed` field of event create/PATCH
    (re-sending the stored value is always allowed). Each change is audited as
    `event.design_need` (or `event.updated` from the editor). `GET /api/design-requests` adds
    `upcomingEvents`: draft and published events starting within the next six weeks, soonest
    first, each with an `indicator` derived from `design_need` and its linked requests:
    `requested` while any linked request is open, `done` once all are delivered, otherwise
    `not-needed` or `needs-design`. A request on a not-needed event therefore still shows.
- **Admin users.** `deactivate_accounts` deactivates and reactivates accounts; owner accounts
  require an owner, and deactivating an owner also removes their owner flag (the last owner
  cannot be removed, 409). Deactivating a user deletes their sessions.
- **Service tokens.** The plaintext is returned once by `POST /api/admin/tokens`; only a
  SHA-256 hash is stored. Revoking keeps the row for the audit log. A token acts with its
  creator's authority, read again on every call: it answers 401 while the creator is inactive
  or lacks `audit_log_and_tokens`, and 403 while they lack the permission its scope needs
  (`agent:jobs`: `approve_purchases`; `ingest:buildspace`: `manage_launchpad`). Deactivating
  the creator revokes their tokens (`token.revoked_with_user` in the audit log). Deactivation also disconnects the person's MCP
  agents (`agent.revoked_with_user`, see [mcp.md](mcp.md)).
- **Member paging.** Any officer may list members; reading past the first page
  (`offset > 0`) writes a `members.paged` audit row (offset, limit, rows returned, filters). It
  and `members.exported` say that there was a search, never its text: usually a name or email.
- **Health.** `GET /api/health` returns `version` only to signed-in callers.
- **Rate limits.** Per client IP, `/auth/*`, `GET /api/portal/invite` and `POST /oauth/*`
  share a 30-requests-a-minute sign-in budget, except `POST /oauth/register` (its own 5 a minute, and
  60 a minute from all addresses together) and refreshes at `/oauth/token` (their own 120). `POST /api/hooks/google-calendar` and `POST /api/hooks/luma` have their own budget of
  120 a minute. The upload/import routes
  (`POST /api/requests/:id/attachments`, `POST /api/design-requests/:id/files`,
  `PUT /api/events/:id/cover`, `PUT /api/club/link-icons/:link`, `POST /api/club/welcome-pictures`,
  `POST /api/events/import`, `POST /api/ingest/luma`) share a
  separate 30-requests-a-minute upload budget, then answer 429. Behind a trusted proxy (`TRUSTED_PROXIES`, loopback by
  default) the client is the right-most `X-Forwarded-For` hop that is not itself a trusted proxy;
  IPv6 clients share a budget per /64; each limiter tracks at most 10,000 clients. Direct loopback
  requests without the header (local tools, tests) are not limited.
  `/mcp` is limited per agent connection (OAuth grant), not per IP: 120 JSON-RPC calls a minute,
  then 429 with `Retry-After` and a JSON-RPC error body (see [mcp.md](mcp.md)).
- **Audit.** Every state-changing call writes an `audit_log` row (append-only).
  One exception: permanently deleting a member blanks the snapshots of that member's older
  entries (see [Removing and deleting members](#removing-and-deleting-members)).

## Pages

| Path | Access | Notes |
| --- | --- | --- |
| `/login` | public | "Sign in with Discord"; Developer mode panel only in authorized dev builds |
| `/` | officer | Widget grid with KPIs, calendar, recent events, actions, budget and activity |
| `/events`, `/events?id=<id>` | officer | List, month and week views; editor, Luma handoff kit, request design; CSV import on `/events?import=1` |
| `/finance`, `/finance?id=<id>`, `/finance?new=1` | officer | Purchase requests; approve / deny buttons with `approve_purchases`; officers may also read `budget-vs-actual` and `fund-balances` |
| `/members` | officer | Member directory and person drawer |
| `/analytics` | officer | People analytics: attendance and retention, growth, events; `?tab`, `?months`, `?officers=out` and the open list are in the address |
| `/officers` | officer | Officer directory; Invites need `invite_officers`, Access `edit_officers` or `deactivate_accounts`, Tokens and Audit `audit_log_and_tokens` |
| `/contacts` | officer | External Contacts, speaking history and outreach |
| `/design`, `/design?id=<id>`, `/design?new=1&eventId=<id>` | officer | Design needs and request board; query parameters select views, filters and the prefilled form |
| `/settings`, `/settings#<panel>` | officer | The Settings pop-up over an empty page (closing it goes to Home): profile, preferences, the club's settings, connections and the Admin panels (accounts, sign-in list, service tokens, audit log), each shown to those who can use it |
| `/onboarding` | officer | Welcome and officer setup flow |
| `/buildspace-launchpad` | officer | Builder register, projects, mentors, cohorts and accounts |
| `/launchpad/` | portal | Builder/mentor portal; portal session |
| `/launchpad/join` | public | Launchpad invite acceptance |
| `/launchpad/login` | public | Launchpad portal sign-in |
| `/admin`, `/admin/users`, `/admin/tokens`, `/admin/audit` | officer | Redirect to `/settings#accounts`, `#service-tokens` and `#audit-log`; those panels need the permissions above |
| `/speakers` | public | 308 redirect to `/contacts?tab=speakers`, keeping the rest of the query string |
| `/buildspace` | public | 301 redirect to `/buildspace-launchpad`, preserving the query string |

Legacy `/requests`, `/requests/new` and similar v1 links are mapped to current pages only when
the app builds or normalizes an in-app link; the Go static handler does not serve those paths.


## Backend implementation notes

- `FINANCE_REPORTS` additionally includes `form-990` (`approve_purchases` only) → `Form990Report`.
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
  uploader, the request's requester and `approve_purchases` only (403 for other officers, or 404 on a draft
  they can't open; Drive is not called). For other officers, `PurchaseRequestDetail.attachments[].url` is `null` (the
  metadata stays visible). `url` is always `/api/attachments/:id` and `DesignFile.url`
  always `/api/design-files/:id`: no Drive link is ever returned. Uploads answer 503
  `not_configured` when no Google account is connected for Drive (or its access was revoked),
  and 507 `storage_quota` when Drive is full or still rate limiting after retries.
- A restricted-fund settlement posts its expense plus an atomic restriction release.
  Expenses appear without donor restriction; grant attribution stays on the original fund.
- Reimbursement `reimbursed→closed` records payment (debit payable, credit checking).
  The approver must only close after confirming the officer was paid.
- Failed purchasing jobs automatically re-queue and clear ownership until the third
  total attempt. After that they remain failed for an approver to handle. Sparse guest
  imports preserve prior fields.
- `GET /api/admin/audit` takes one `entityType`, or several separated by commas.
- `GET /api/admin/audit` and other lists use opaque date/id cursors in descending date
  order. List adapters currently load their filtered datasets in memory (v1 scale).
- Budgets: `GET /api/finance/budgets` answers with a `version` of the year's stored lines. Send it
  back with `PUT /api/finance/budgets`, which replaces the whole year, so start from a `GET` without
  `fundId`: 400 without a `version`, 409 when the budget has changed since. Either way nothing is saved.
- Fiscal periods: `POST /api/finance/periods` creates the 12 monthly periods of a fiscal
  year that has none (409 otherwise). `POST /api/finance/periods/:id/close` moves
  open → closed/locked or closed → locked; nothing reopens (409). A period whose
  `endDate` is today or later (Pacific) can't be closed or locked (409), and the UI
  shows it as "in progress". The `/finance`
  "periods" tab (`approve_purchases`) drives both. Manual/contribution postings remain core-only.
- Agent settlements above max(estimate × 1.10, estimate + $25) return 409 and move the
  job to `held` (terminal for the agent: claim cleared, never re-queued). The request
  detail's `settlementHold` carries the attempted and approved amounts until an owner settles it
  (an approver shares the same ceiling); a `request.held` notification fires (see README, "Agent settlement tolerance").
- Request numbers (`<FY>-<NNNN>`) come from a per-fiscal-year counter (migration 0004 in the Go
  server), so deleting a draft never frees its number. Journal entries are dated by the
  organisation's Pacific calendar day, not UTC.
- Receipt uploads must carry the magic bytes of their declared type (PDF, PNG, JPEG, WebP, HEIC).
- Known v1 parity: an approver may move `approved → fulfilling` through `/transition` without the
  agent claiming the job, then settles it by hand. The job stays queued, hidden from agents, until the
  request is sent back, cancelled or fulfilled.

## V0.3 foundation

Since 0.18.0 there are no ranks: permissions come from teams (see
[roles-and-permissions.md](roles-and-permissions.md)). `role` is refused (400) on POST and PATCH
`/api/admin/users`. `invite_officers` creates officers and invites, `deactivate_accounts`
deactivates and reactivates them, `edit_officers` edits them; acting on an owner needs an owner.
Team and permission changes keep the person signed in; their next request carries a new
`X-Perm-Version`. Deactivation ends their sessions.

`GET/PUT /api/me/prefs` returns `{widgetLayout: [{id, size}], timezoneMode, timezone, effectiveTimezone, sidebarWidth, dashboardTutorialSeen}`. `dashboardTutorialSeen` is whether they finished or skipped the current dashboard tour (`store.TourVersion`); an older tour doesn’t count. PUT accepts partial updates so widget and timezone preferences never overwrite each other. `timezoneMode` is `club` (the default), `auto`, or `manual`; `timezone` is the detected/manual IANA name, or an empty string for club fallback. Manual mode requires a valid zone. `effectiveTimezone` is read-only. Array order is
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

Dashboard ownership: `CurrentUser` and `AdminUser` include `isOwner`, and `GET /api/me` also
returns the caller's `permissions` (every key for an owner). Owners are always active. Only
owners may add/remove co-owners or transfer ownership. Anyone else receives 403 for these
operations and for editing or deactivating an owner. Owners may deactivate another owner; this
also removes that person's owner flag in the same transaction, subject to the last-owner guard. A name/title-only
edit does not change ownership. Direct user PATCH bodies cannot set `isOwner`.

POST `/api/admin/owners/:userId` adds an active target as co-owner. DELETE removes their
owner flag; their teams then decide their permissions. Last-owner
removal returns 409. Repeating add/remove is safe. POST `/api/admin/owners/transfer`
accepts `{toUserId}`: the active target becomes an owner before the caller loses their
flag, atomically. The caller stays active, with their teams' permissions, and other co-owners remain owners.
It returns `{users: [target, caller]}`. Self-transfer is 400; missing targets are 404;
inactive targets are 400. All changed users receive audit entries. Promotion, transfer and
owner removal keep the target's sessions; the next request reads the new owner flag.

Startup provisioning uses `BOOTSTRAP_OWNER_DISCORD_ID` and `BOOTSTRAP_OWNER_NAME`.
The old `BOOTSTRAP_DIRECTOR_DISCORD_ID` is a deprecated ID alias. If no owner exists,
the configured user is upserted as an active owner and audited. Name defaults to
the existing name, or “Dashboard owner” for a new account when unset. Once any owner
exists, the environment is ignored; a mismatch logs a warning. Ownership transfer is
permanent across restarts with the previous bootstrap configuration.

Migration 0048 starts every team with no permissions except **Handles design requests**
where the team had that switch, so after upgrading only owners can administer until an owner
grants permissions to teams. Deployment operators can configure the initial owner before
startup or explicitly recover an active account with `dashboard provision-leadership --owner
--db /path/dashboard.db --discord-id 123456789012345678`. This is idempotent, ends changed
accounts' sessions and audit-logs the change (`user.provision_owner`). `--owner` is required. Seed data includes a fictional owner for local QA.

The bootstrap environment cannot reclaim ownership after transfer. Explicit operator
recovery with `provision-leadership --owner` remains available even when owners already
exist: shell/database administrators can intentionally add an owner, and this action
is audited. Discord login never grants a permission or ownership; it creates an account only
for a pending, unexpired invite (below).

## V0.3 officers

**Invites.** POST `/api/invites` (`invite_officers`) takes `{name, discordId, subteamIds, method}`
(`subteamIds`: one or more team ids; see [teams on a write](#teams-on-a-write))
with `method` `dm`, `link` (default) or `both`. It returns the invite, a one-time
`token`, the full `link` (`/login?invite=<token>`), `reinvited`, and `dm`:
`{status: sent|failed|not_configured|skipped, sentAt, message}`. The link is always
returned so a failed or unconfigured DM falls back to copy-link; `message` is plain
advice for the inviter (for example Discord error 50007, closed DMs). Only the token's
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
  and Discord ID stay the same. Once accepted, it also needs `edit_officers`; when the account
  it created is an owner, only an owner may edit it, as on PATCH `/api/officers/:id`. For an accepted invite it also renames the account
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
  Cloudflare sign-in address only with proof or an administrator. `approve_sign_in_changes` sees those
  people in the attention list (`kind: "unconfirmed"`); an administrator confirms one by
  saving the school email unchanged (PATCH `/api/admin/users/:id` with the same
  `schoolEmail`), or capture enrols it when the person signs in with that school email or the
  personal email on record. A person's own profile save never enrols. Then:
  - **Capture.** When the server verifies Cloudflare Access (`CLOUDFLARE_ACCESS_TEAM_DOMAIN`,
    `CLOUDFLARE_ACCESS_AUD`, `CLOUDFLARE_ACCESS_SERVICE_AUD`, with `CLOUDFLARE_ACCESS_MODE`
    `enforce` or `report`; in report mode a request whose assertion is refused is let through
    but its email is never used), a signed-in browser request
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
  - **By hand.** Without Access verification nothing can be captured, so someone with
    `edit_officers` sets the school email with PATCH `/api/admin/users/:id`.
- **The attention list.** `GET /api/officers` carries `signInAttention` for
  `approve_sign_in_changes` in the browser only (never anyone else, and never agents): each active person
  with no sign-in email, as `kind: "missing"`, and each active person with an open conflict,
  as `kind: "conflict"`, whether or not they have a sign-in email. A conflict stays listed
  until an administrator changes that person's emails or the flag (or a capture fills the
  account); it gives the address and who holds it (`heldBy` is `user` or `invite`, `heldByName` the name; `heldBy` is `''` when the
  person signed in with an address that is neither of their emails). `source` says where the
  address came from: `cloudflare_access` or `migration`.
- **What `edit_officers` sees.** `Officer` carries `schoolEmail` and `personalEmail` (as before), and,
  for `edit_officers` in the browser only, `accessEmail` and `signInUses` (`school` or
  `personal`). `AdminUser` and `Invite` carry all three inputs and the result.
- **An owner's own, in organization setup.** `GET /api/org-setup/sign-in-email` returns
  `{email, verified, usesPersonal}` for the caller, where `email` is their school email.
  `verified` is true when the server verifies Cloudflare Access: the email then came from the
  caller's own sign-in and the page shows it read-only. `PUT` (`schoolEmail`, required) sets
  the caller's own (owners only, while setup is unfinished); with `verified` true it refuses to replace a school email that is already
  there (409), and it follows the same owner and uniqueness rules as the admin route. It is
  audited as `user.updated`.
- Adding an account (POST `/api/admin/users`) for a Discord ID whose invite has expired
  removes that invite, as before, and keeps its emails and flag for the new account unless
  the request sets `schoolEmail` itself. The `user.created` entry records
  `accessEmailFrom: "expired invite"`, and the "add officer" notice says so.
- Who may change it (the school email, the personal email or the flag, through the admin
  route): `edit_officers`, and only an owner for an owner. Nobody but an owner changes their
  own. Invites follow the invite rules.
- One person per sign-in email: when the resulting address is another account's or a pending
  invite's (expired ones included until revoked) sign-in email, the answer is 409 naming that
  person or invite. Two people may share a school email while one of them signs in with their
  personal email. Only `edit_officers` and `invite_officers` reach
  these routes, and they can already see every account and invite. Unique indexes and
  triggers in the schema back this up. Aliases count as different addresses
  (`name+club@example.org` and `name@example.org` are two), because Cloudflare treats them
  as different people. A value the schema's CHECK refuses answers 400, not "already in use".
- Never filled in automatically: not from the calendar `email`, the profile's personal or
  school email, or Discord. The Accounts panel's "Add officer" form (Settings) offers a button that copies
  the calendar email on request.
- Returned in `AdminUser` and `Invite` (both permission-gated routes) and, only for
  `edit_officers` in the browser, in `Officer` (`GET /api/officers`,
  `GET /api/officers/:id`). Officers never receive it, their own included, and MCP agents
  never do, whatever the officer's permissions (`list_officers`, `get_officer`, `update_officer`). Search
  doesn't match it. Changes are audited in `user.created`, `user.updated`,
  `access_email.captured`, `invite.created`, `invite.reissued` and `invite.updated`. The owner entries
  (`owner.added`, `owner.removed`, `owner.transferred`) carry it too, in their account
  snapshots. Like all audit entries, they are readable only on `/api/admin/audit`
  (`audit_log_and_tokens`).

**Cloudflare Access sync** ([setup](deploy/cloudflare.md#11-optional-let-the-dashboard-manage-officers); `scripts/setup apply` provisions it).
With `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_GROUP_ID` and
`CLOUDFLARE_ACCOUNT_ID` set, one background worker (`internal/accesssync`) keeps the dashboard's
own Access group in step with the database. Without them no worker starts and no Cloudflare
call is made.

- **Who is in the group:** the `accessEmail` of every active account, and of every pending,
  unexpired invite (an old invite with no expiry counts as expired seven days after it was
  created). Turning someone off, revoking or expiring an invite, or changing the email
  takes it out; after the removal is written and read back, the worker ends that email's
  Cloudflare sessions (`revoke_user`). Owner, team and permission changes change nothing. Officers only:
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
  set that person's email) lets the next pass put it back, after the person pressing it confirms, and
  alerts owners (`access-sync-restored`). An email in the group the dashboard didn't record (for
  example after a database restore) is never removed: the plan lists it (`unrecorded`, or
  `byHand` while still wanted), the person's state is `unmanaged_in_group` once they no longer
  belong, the panel always shows it, and `access-sync-unmanaged` alerts once (`access.unmanaged`
  audit). It must be removed in Cloudflare by hand, or an owner takes it over (below). A state never claims "No access" without a
  read of the group to vouch for it: before the first read since a restart it is `not_checked`,
  and while reads fail it is `waiting`.
- **Held for approval** by someone with `approve_sign_in_changes` (`held` in the status, with each guard's reason): the first pass for a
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
  group (or leave only the setup placeholder) or runs on a database with no active owner or account, and removals while the group has
  changed outside the dashboard (additions still go through). POST `/approve` names the held
  plan's `fingerprint`; 409 if it changed since. The approval lifts only that held plan, and lasts
  until its write to Cloudflare is verified: a failed write is retried without asking again, but if
  the plan changes first, the approval is spent (`access.approval_expired`). Taking the group past
  900 rules, and a preview on a group named `Officers` or `Launchpad` or already holding rules
  that aren't plain emails, can't be approved.
- **Checked by hand:** after the group changed outside the dashboard (`drift`) with nothing held,
  POST `/drift-checked` names the group the person saw (`plan.groupFingerprint`) and takes it as the
  dashboard's own last state; 409 if it changed since. That covers the whole group, while the plan
  lists only plain emails: `plan.nonEmailRules` counts the other include rules, and the exclude and
  require rules and the name are only in Cloudflare. It is audited as `access.drift_checked`, and
  a later hand edit sets `drift` again. With changes held, approving them settles it instead.
- **Take over** (owners only, in the browser: never anyone else, an agent or a service token). The
  one exception to "only emails it added": after a restore an owner may record emails that are in
  the group with no record as the dashboard's own. `takeOver` in the status lists the candidates
  (every plain email rule in the last successful read of the configured group that isn't
  recorded), each with `match` (`active`, `invite`, `turned_off`, `nobody`), `owner` and `outcome`
  (`stays`, `removed`, `kept`), and the list's `fingerprint`. POST `/take-over/preview` and
  `/take-over` name the `emails` explicitly (at most 10, the additions hold) and the
  `fingerprint`; `/take-over` also needs `confirm`, the phrase the preview returned
  (`take over <n>`) and the preview's `previewFingerprint`, which names what it said (stays,
  removed, kept, held and the guards): 409 `preview_changed` when the recomputed preview differs.
  The list is read by `approve_sign_in_changes`, who already see the same emails in the plan; only owners act.
  The list is the last successful read of the group, replaced by the read-back after the sync's
  own verified write and forgotten when a write fails part-way or finds the group changed. Refused
  (409) while the sync is paused, not started, with no current read (`no_read`: none since the
  server started, or its last write didn't finish), after a failed call (`read_failed`), or when the last read is
  more than 15 minutes old (`stale`, which also asks the worker to read again); 409
  `list_changed` when the list differs from the one the owner saw, `not_in_group` for anything
  that isn't a plain email rule in that read, `already_recorded` for one that is already the
  dashboard's, `placeholder` for the address setup created the group with
  (`nobody@officer-dashboard.invalid`, which the sync never touches and the list never offers). The preview runs the planner on the last read with the emails recorded, so `held`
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
  survive restarts. A pass that is running stops before its next write or session ending; a write
  already sent is still read back. The worker pauses itself when a write doesn't read back as planned, the
  group is gone (404), Cloudflare refuses a write as malformed (400), or the worker hits an
  internal error (`internal_error`: a panic is caught, the rest of the dashboard keeps running).
- **Failures:** retried after 1, 5 and 15 minutes, then hourly (each queued session ending at its
  own time); a 429 waits for `retry-after`
  (at most an hour); a
  401 or 403 retries hourly and alerts. A revoke refused with 403 is expected (the sync token
  has Access: Groups Edit only, so it can't end sessions): it is skipped and audited as
  `access.revoke_skipped`, logged at info, and raises no alert and no notice on the page. The
  dashboard never asks for a broader permission. Failed group reads and writes are unaffected:
  they still count as failures, show on the page and alert. An email removed within ten minutes of being added still
  has its session ended (an inbox granted by mistake must not keep an open session), and
  `access-sync-quick-removal` alerts so owners can see who set it. If the group keeps changing
  between the read just before the write and the plan, three times in a row, that counts as a
  failure and `access-sync-group-changing` alerts. Each Restore access is alerted on its own.
- **Status:** GET `/api/admin/access-sync` (`approve_sign_in_changes`; `canManage` is true for
  the same permission) shows the last plan, what is held, sessions still to end, failures and
  the token's expiry. The token is checked daily; a check that fails is retried after 1, 5 and 15
  minutes, then hourly, and the setup page calls the token refused only for a 401, a 403 or a
  status other than `active`. `edit_officers` sees each officer's `access` (`{email, state, detail}`) on `Officer` and pending invites'
  on `Invite`, under the same rule as `accessEmail`; officers and agents never do. The reply to
  POST `/api/invites` carries the new invite's `access` too, so the dialog can say whether the
  invitee gets a code yet: until someone with `approve_sign_in_changes` approves the first sync (`not_started`), while a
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
  `access.resumed`, `access.drift`, `access.drift_checked`, `access.readded_by_hand`, `access.restore_requested`,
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
`GET /api/club/settings`, the welcome pictures (`GET /api/club/welcome-pictures` and each
picture) and `/api/health` with **403 `onboarding_required`**. The web
client sends the browser to `/onboarding` when it sees that code. Accounts with no invite
row (seeded, bootstrap, created before V0.4) are never gated.

**Signing out to an invite.** POST `/auth/logout` accepts a form field
`next=/login?invite=<token>` and returns there; any other value lands on `/login`. The
sign-in page uses it when an invite link opens in a browser where someone else is
signed in: it shows "Signed in as X" with a sign-out button instead of continuing as X.
When the session cannot be deleted, the answer is a 500 with a plain sentence and the cookie stays.

**Onboarding** is the first-login flow (welcome intro, five-stage intake, then the dashboard tour). `/api/me`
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
Owners choose their own with `subteamIds` on any save, whatever permissions the teams carry;
leaving it out keeps what they have. For everyone else the teams come from the invite while
onboarding (so an inviter's fix applies), then from the existing profile, and sending a
different list is 403 ("Ask someone with Edit officers to change your teams"). An officer with
neither picks with `subteamIds` on the first save, and only among teams whose permissions they
already hold (403 otherwise; in practice, teams with no permissions). `GET /api/me/profile` returns the team options (`subteams`, each with
`handlesDesign`), `subteamLocked` (true when the person cannot change their own teams) and
`defaultSubteams` (the invite's teams before the first save). Phone is redacted from the audit log. `startTerm` is automatic (the club-calendar term, filled in on the first save if empty) and read-only for officers; `edit_officers` sets it with PATCH `/api/officers/:id`.

**Officers directory.** GET `/api/officers` lists active officers (`edit_officers` also sees
deactivated accounts) with their `subteams`, profile fields and onboarding state, plus
`subteams` and `canManage` (`edit_officers`).
**Phone is only present for `edit_officers` viewers.** Birthday (month-day) is visible to every officer. PATCH
`/api/officers/:id` (`edit_officers`) changes `subteamIds` (the whole list) and `title`; editing
an owner requires an owner, and added teams must carry only permissions the caller holds.
Active status stays on PATCH `/api/admin/users/:id`.

GET `/api/officers/:id/activity` (V0.10 person drawer) returns `stats` (`eventsHosted`: published or completed events they host that have started; `openDesign`: design requests not yet delivered that they requested or are designing; `openPurchases`: their purchase requests that are submitted, approved or fulfilling) and up to 8 recent `items` (`kind` event | design | purchase, `title`, `status`, `role` for design, `at`, `href`), newest first. Drafts are never included. Ex-officers answer 404 to officers, as on GET `/api/officers/:id`.

**Calendar invitations.** Officers get club meetings, Weekly Programs and Events as Google
Calendar invitations from the org account ([org calendar](org-calendar.md)); there is
nothing to connect. GET `/api/me/calendar` returns `accountEmail`, `calendarEmail` (the
optional address for invitations), `effectiveEmail` (the one invitations go to) and
`retiredGoogle`. PUT `/api/me/calendar` with `{calendarEmail}` sets that address; `null`, or
the account email itself, means "use my account email". A change is audited as
`calendar.email_changed`, and upcoming items that invite the officer are updated in Google
on the next sync pass.

The personal Google Calendar sync and `.ics` email delivery were retired in 0.21. At
startup and hourly the server revokes each stored personal grant at Google, deletes it and
audits `calendar.google_retired` (`{accountEmail, revoked}`). When the club calendar or Drive
uses the same Google account, or the grant's account is unknown, it is only deleted
(`accessKept: true`): a revoke would end their access too. A revoke that fails is retried
hourly (`calendar.google_retire_failed` is audited once) and the grant is deleted anyway
after a week. Nothing on anyone's calendar is deleted and no cancellations are sent, so
copies of upcoming Events made by the old sync stay until their dates pass.
`retiredGoogle` (`{accountEmail, retiredAt}`, or null) is the officer's newest
`calendar.google_retired` entry, for a one-time notice. `/auth/google/callback`, the old
consent's return address, now only redirects to `/settings?google=retired`.

## Events (V0.3)

Every officer can create, edit and delete events, set the cover, and request design;
no permission adds event powers except changing a host and marking design not needed (below). Each change writes `event.created`,
`event.updated`, `event.deleted`, `event.cover_set` or `event.cover_removed` to the audit log.

- **Fields.** `status` is `draft | published | completed | cancelled`. New events start as
  `draft`; events created by a Luma import or ingest are `published` (so are the rows that
  existed before migration 0009). `description` (≤ 5000), `capacity` (1–100000),
  `hostSubteamId` (a `subteams` id; the name comes back as `hostSubteam`), `hostUserId`.
  `GET /api/lookups` lists `subteams`, active `hosts` and the Luma plan in force (`lumaPlan`) for the editor.
- **Date or range.** An event has `startsAt`, or `tentativeFrom` and `tentativeTo` (dates, both
  included) while it has no set date. Setting the date ends the range, also when it comes from
  Luma or an ingest. To go back to a range, send `startsAt: null` with it: a range alone on an event
  with a date answers 400.
- **Hosts and lead.** `hostTeamIds` (≤ 20) and `hostOfficerIds` (≤ 50) replace the event's
  host teams and host officers; lists return `hostTeams` and `hostOfficers` (lead first), the
  detail `hostProfiles`. `hostUserId` is the lead: it defaults to the caller on create, is
  always a host, and cannot be cleared (400). An event saved before leads existed may have
  none ("Lead needed"). `POST /api/events` needs a host team (400 on `hostTeamIds`), and a
  `PATCH` cannot clear the teams. Host officers are optional. Events made before these rules,
  or by a Luma ingest or CSV import, may have no lead or no host team; the UI marks the latter
  "Needs a host team". A `PATCH` to such an event that sends only `status` goes through; any
  other `PATCH` answers 400 on `hostUserId`, then on `hostTeamIds`, unless the body picks them.
  `hostSubteamId` still works and is the first host team; `hostTeamIds` wins when a body has both. A host whose account is off and who is no
  current member is named "A former officer", without a picture, title or teams, here and on the
  Design board; their id stays, so saving the event keeps them.
- **Luma plan.** `noLuma: true` gives any event No Luma whatever the plan. On Luma Free a new
  event needs `lumaUrl` otherwise (400 on `lumaUrl`). On Luma Plus an event already on Luma
  refuses another `lumaUrl` (400). The detail's `luma` block is the plan,
  the link and the last status read; `unavailable` means the latest read failed and the
  figures are the last good ones. `registered` is the guests holding a spot (approved,
  checked in or not), here and in the Plus guest counts. `guestsError` is set when the Plus
  guest list could not be read; the status figures are still current. The Luma routes answer 409 when the plan does not include
  them and 429 for a second refresh within a minute. See [Luma](integrations.md#luma).
- **Luma handoff (Free).** Luma Free has no API. The UI shows each field with a copy button,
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
  changes when the cover does. The GET answers with `nosniff` and a sandbox CSP. Luma Plus gets a
  new cover with the next push, a WebP one as a JPG. If the cover does not get there, the rest of
  the event still does and `syncError` says why; the cover alone is sent again after 10
  minutes, or only once it changes if Luma refused it or the picture is unusable. This is kept in
  memory: after a restart it is sent again with the next push. Luma's API cannot take a cover off:
  one removed here stays on Luma until it is changed there.
- **Host.** New events in the UI preselect their creator as host. Once an event has a host,
  only that host or `organization_settings` can change `hostUserId` (403 otherwise), so the host's right to
  mark the event as not needing design can't be taken by another officer.
- **Luma imports find linked events.** An ingest or CSV import for Luma id `evt-…` updates the
  event whose linked page is `https://lu.ma/event/evt-…` when no event stores that id yet,
  instead of creating a second event.
- **Deactivated host.** Re-sending an event's current host is accepted even after that officer
  was deactivated, so others can still edit or cancel the event; picking an inactive host is 400.
- **Cancelled events and design.** `DesignEventRef.status` carries the linked event's status; the
  board marks a cancelled event and its design deadline leaves the Home calendar. A card whose due
  date falls after a (moved) event shows "After the event"; the due date itself is not changed.
- **Search.** `q` matches the event name or location.
- **Delete.** Guests, reflections and the cover go with the event. An event that
  purchase requests point at answers 409 until they are moved. The published Luma event
  must be removed in Luma separately.
- **Notion (stub).** On create the server asks `NotionSync` for a page; the stub stores a
  placeholder link and `notion.placeholder` is `true`. See `docs/notion-integration.md`.
- **Design request.** The detail's `designRequests` are all requests made for the event (id, title,
  stage), delivered ones too. "Request design" opens the Design board's new-request form for the
  event (`/design?new=1&eventId=<id>`). The board prefills it from the event and keeps the
  link on its own side (`design_requests.event_id`), built in the design-requests Pane.

## Membership and Cloudflare

Members use SQL search, exact campus/graduation/officer filters and offset pagination
(default 50, maximum 200). `total` is the filtered count. The CSV export holds
every matching row, or the page that `limit` and `offset` ask for; it neutralizes spreadsheet
formulas and records an audit event.
Member fields retain the source D1 column names and nulls. Detail is read from the local
mirror; submission payloads are stored locally but are not exposed by this API.

`edit_officers` may patch names, emails, major, graduation year, campus and
pronouns with a required `auditNote`. Join date, officer history, identity, demographics
and membership consent are read-only. UW and CS email domains are validated before D1's
own triggers run. Each external write records intent first, then success or an unconfirmed
outcome. A failed response can mean D1 committed: sync before retrying. Writes and sync
share one lock; overlapping operations return 409. Permissions are rechecked before writes.

### Removing and deleting members

Remove, Undo and Delete need `edit_officers`. When the member has a linked officer account
they also need `deactivate_accounts`, and an owner's account needs an owner; the last owner
can't be removed. A linked account is an active one that shares an email with this record and
with no other member's, so removing a duplicate record never locks anyone out. `accounts` names
each account with one of their emails: `on` (Remove and Delete turn it off), `shared` (stays
on, because another member record has the same email) or `off` (this removal turned it off).
`access` says whether the account has Cloudflare access that the dashboard can end.
Nobody can remove or delete the record their own account belongs to.

| Action | Cloudflare D1 | Dashboard |
| --- | --- | --- |
| **Remove** | Deletes the `People` row, its `Membership_submissions` and the member's rows in linked tables | Keeps a private copy for 30 days, hides the member, turns the linked officer account off |
| **Undo** (30 days) | Puts back every saved row D1 doesn't have | Puts the member and the officer account back (ownership too); they sign in again |
| **Delete** (type their name) | Deletes the rows, if Remove hasn't | Erases the local rows, the private copy and the potential alum mark; turns the linked account off; replaces their name and email on past guest, survey and Luma rows with a random address, so event totals don't move (but see **Whose attendance** below); takes them off Luma host lists, out of files that wait for an answer and out of Needs review; blanks their older audit snapshots |

**The saved copy is never dropped until D1 is shown to hold every row in it.** In practice:

- D1 goes first, and the copy is saved before that. The rows D1's delete returns are added to
  the copy, so a form sent a moment earlier is kept too.
- An action succeeds only once D1 confirmed it, or a read shows the rows are gone (Remove,
  Delete) or back (Undo). If D1 refuses, the error (502) carries Cloudflare's reason, and any row
  a half-run delete took is put back. When D1's answer is lost (a timeout, a dropped connection,
  408 or 5xx) the rows are read back, but "still there" doesn't prove the delete won't run: the
  answer is a 502 that says Cloudflare did not confirm it, and the removal is kept as `removing`.
- Closing the browser doesn't stop an action that has started.
- A `removing` copy never expires. Removing them again or undoing it settles it. So does a sync at
  least 15 minutes later, if D1 then holds every saved row.
- A delete D1 never answered can still run after an Undo. The Undo isn't held up for it: the
  member is back at once, and the copy stays (`restored`) until a sync 15 minutes after that
  delete finds them in D1 with the same join date, every saved submission and every linked row.
  Details they edited since are accepted. The dashboard runs one member sync for this 15 to 20 minutes after the
  delete; if that fails, the daily sync does it. If the rows go missing before that, the sync puts
  the member on the removed list with `mismatch: "gone"`, and Undo works again.
- An edit of a member whose copy is kept updates the copy too, but only when D1's row is the saved
  person in every column the edit didn't change. Otherwise the copy is another registration and
  stays as it is.
- Remove and Delete save the names and emails of a newer registration they take along before D1 is
  called, and use them on every try, also after a restart, so its officer account goes off and
  Delete finds its past event rows. They are erased with the copy.
- Delete asks D1 who else has these emails before it deletes anything. Without an answer it stops
  (502) and nothing was changed.
- Delete answers 409 with the time to try again while an Undo from the last 15 minutes that D1
  never answered could still run and put them back.
- If D1 has a removed member again as they were (an Undo that didn't finish), the sync says so
  with `mismatch: "back"`, and Undo finishes it.
- `unfinishedRemovals` in `GET /api/members` counts all of these that need a person, for
  `edit_officers` and `admin`, and the Discord message `member-removal-unfinished` goes out once
  a day.
- Before every Remove and Delete of a member D1 has, the dashboard reads D1's tables, foreign keys
  and triggers. A **linked table** is any other table with a plain foreign key to
  `People(person_id)`. The member's rows there are deleted first, in the same batch, and are in the
  copy like the rest. They are never in an API answer or the audit log.
- It changes nothing (409) and says what is in the way when it can't undo what D1 would do: a
  foreign key with `ON DELETE CASCADE`, `SET NULL` or `SET DEFAULT`, a linked table it can't take
  apart (no primary key, two columns that name a member, a table under it), or a trigger that does
  more than check a new row or count in a table of its own. Remove also refuses when a table has a
  generated or hidden column. See [the release check](releases.md#before-releasing-member-removal)
  for the exact rules.
- It also answers 409 while other records point at this one, for example as its duplicates, and
  names them: D1 would refuse. They have to be removed first.
- Delete also answers 409, and sends nothing, while the kept copy of another removed member points at
  this one, and names them. D1 would never take that copy back, so its Undo would be lost. Undo
  those removals or delete them permanently first. A copy whose 30 days are over doesn't count, and
  Remove is allowed, because it can be undone first.
- Undo looks before it writes. If the record this one points at is gone, or one of its rows in a
  linked table belongs to another member now, it answers 409, says which, and nothing is written.
  It never empties the column instead: then D1 wouldn't hold the saved record.

One thing can still be missed. When D1's answer to a delete is lost, a row that reached D1
after the dashboard read the record, a second or more earlier, is deleted and not in the copy; the
audit entry then says `"d1": "answer lost"`.

**Registered again.** Someone can join again under the same ID while a copy is kept. The sync
lists them as removed, and `registeredAgainOn` gives the new join date. Undo, Remove (of a
removal that was never confirmed) and Delete then answer 409 until the request says
`registeredAgain: true`. Undo keeps the newer details and puts the older submissions back; the
older details are erased. Remove keeps the older details for Undo, and the submissions of both.
Delete deletes both. If they joined under a new ID with the same email, Undo answers 409 and names
that record. After an Undo whose copy is still kept, only another join date or a changed form
answer counts as registering again, because members can edit their own details on the site.

**Whose attendance.** `GET /api/members/:id/delete-preview` lists what Delete would erase on past
events, with the names and emails on each, and what it would leave; the page shows it before
Delete. It changes nothing, needs `edit_officers`, refuses connected agents, and answers 502 when
D1 can't say who else has the emails.

**Delete erases only the list that was approved.** The preview has a `fingerprint`, and
`POST /api/members/:id/delete` must send it back (400 without one, for the API too). Delete makes
the list again before it asks D1 to delete anything, and answers 409 with nothing changed when it
differs. It compares once more in the transaction that erases. If the list changed in those
seconds, D1 no longer has their record, nothing in the dashboard is erased, and the 409 says so:
read the preview again and repeat the Delete. A fingerprint is never stored or logged.

The rule is that in doubt a row stays and is listed. It goes registration by registration, also in
a row that combines several:

- Under an email on their record, or one an officer confirmed, that nobody else has: theirs,
  unless the name on it is exactly another current member's, or an earlier Delete set that name
  apart under that email (`guests_apart`). The list marks any other name their record never had
  (`otherName`). If such a row is someone else's, cancel, take that email off the
  record first, then delete.
- Under an email someone else has (in the directory, in the copy of another removed member, on
  another officer account, or in D1 at that moment): theirs only with exactly their name, when the
  email is one they are known to have and the other person's name is known and different. Anything
  else there stays. A guest who stays with a name that isn't the other member's is not filed under
  that member, now or at a later sync (`guests_apart`).
- Under an email their record only had before: theirs with their name, or without a name when
  nobody else's name turns up under that email.
- Under an email that isn't known to be theirs: it stays, also with their name.
- Under an email that only a **linked table** has for them: it stays too, like any other email that
  isn't on their record. The dashboard does hold such an email while it keeps the saved copy, for
  Undo alone: Delete doesn't look for it on past events, and erases it with the copy. To have those
  rows erased, put the email on their record before Delete.

A registration that stays but was filed under them goes to the member whose email it is, or to an
attendee. `attendanceKept` in the answer (`kept` in the preview) lists each email it left, the
`names` on those rows, the number of rows and why. It covers guest rows and their earlier addresses, hosts, the Luma guest
list, files that wait for an answer, and audit entries:

| `reason` | Why it stays | Before Delete |
| --- | --- | --- |
| `in_use` | someone else has that email | |
| `earlier_removal` | another removed member has it, who can be the same person under an older ID | delete that one too |
| `other_name` | another person's name is on it | |
| `unanswered` | a guest with their name, and nobody said if it is them | answer it in Needs review |
| `same_name` | their name, under an email that isn't known to be theirs | if it is, put the email on their record |
| `audit_log` | their name in entries about someone else | |

A guest somebody already said isn't them in Needs review is another person and isn't listed. An
email that was taken off their record in D1 directly, not here, is known to be theirs only if
visits under it were filed under them.

A survey answer keeps its link to the guest row, so the event's figures stay. Audit entries about
two people, such as a visit that moved from one member to another (`attendance.moved`), are
blanked whole: the other member's history stays, but that move can't be undone any more. The
deletion's own entry lists them in `alsoBlanked`.

**While they are removed** their past events stay filed under their ID, and no other member with
one of their emails gets them before the 30 days are over. What they go to meanwhile is an
attendee's, and Undo gives it to them.

**After 30 days** the private copy is erased within minutes and Undo ends. Nothing else is
erased by itself. `pastRemovals` (with `removed=yes`) lists the ID, so Delete still works: type
the ID, or the name of a potential alum, whose mark keeps it for `admin`. Someone who is in D1
again then syncs as any other member. At that moment, only rows with their name or no name stay
filed under the ID. Nothing about their emails is kept, so from then on no address counts as
theirs by itself: a later Delete takes their names from the rows still filed under them, and erases
rows with those names, or no name, under the addresses on those rows. Guest rows imported after
the 30 days are found only if the same email already had a row then, and a guest, survey answer,
host, waiting file or audit entry that isn't filed under them can't be found or listed. The page
says this. When a guest list gives one of their registrations another email and another name, it
was passed on: the row is the new person's from then on, under the new name.

- `access` says where revoking Cloudflare Access stands: `removed`, `queued`, `held` (waits for
  approval on the Officers page), `by_hand`, `kept` (their account stays on), or `none` when
  there was none to revoke.
- `GET /api/members?removed=yes` lists removed members, for `edit_officers` or `admin` only. There `officer` reads only the member record (`has_been_cseed_officer`), not who is an officer now.
  Connected agents never get it, or a removed member's copy.
- After a Delete the audit log keeps who did what and when, with the member's ID and the IDs of
  the accounts turned off, but no snapshot. The schema allows blanking only for a member with a
  `member.deleted` entry and the entries that one lists, of the five kinds that name two people,
  and nothing else on an entry can change.
- Delete leaves the officer account itself and its history, calendar invitations that were already
  sent, and any external contact, donor or Launchpad account with the same email. Backups keep their copies until they expire (see
  [configuration.md](configuration.md)). Member searches in audit entries from before this
  feature keep their text; newer ones record only that there was a search.
- Reading an event's guests from Luma again, which Luma Plus does by itself, doesn't bring a
  deleted person back, but an old guest list, a second Luma listing of the event or a survey can:
  see [integrations.md](integrations.md#members-deleted-for-good).

A **potential alum** mark (`admin` only, with an optional note) works on current and removed
members. Only `admin` sees it.

Cloudflare configuration is environment-only: `CLOUDFLARE_API_TOKEN`,
`CLOUDFLARE_ACCOUNT_ID`, `CLOUDFLARE_ZONE_ID`, `D1_DATABASE_ID` (the ID of
`cseed-membership`). No settings or tokens are sent to the browser. The token needs
Zone → Analytics → Read on the configured zone for the Traffic & security widget,
and product dataset access for account analytics; D1 reads need D1 Read, and member editing
also needs D1 Edit, as do removing, restoring and deleting members. A read-only token supports analytics and mirror pulls but cannot
perform edits. Unset configuration logs a skip for each job and shows Not connected.

The job runs on startup and every 24 hours, with a four-minute deadline (manual Sync now is bounded to 45 seconds, below the HTTP timeout). D1 pages are
250 rows, ordered by primary key. Only a complete successful pull replaces People and
Membership_submissions in a transaction. Analytics queries fail independently per widget;
last successful data remains available with an error and timestamp. Snapshots upsert by
widget and UTC date. Account analytics cover the account; traffic/security cover the
configured zone. Web Analytics reports seven days; other analytics report the prior 24 hours (D1 usage uses the previous UTC date). Demographics stay in the mirror and are never exposed in directory responses. Signup counts include today and 7/30-day windows, up to the last successful sync and by days in the club's time zone. If a daily job collides with another operation, it retries in one minute.
Last sync timestamps are epoch milliseconds, nullable before the first success.

Traffic requests, cache and bandwidth sync independently of security events. Security
counts appear only when the zone's settings enable `firewallEventsAdaptiveGroups`.
The by-time dataset is not used because a bounded page of time slices can undercount
the period. If settings confirm the supported dataset is disabled, the snapshot has
`data.securityEvents: "unavailable"` and the widget explains the plan requirement.
Any settings or security-query failure (including `authz`, 429, 5xx or network errors)
instead saves `"error"` and shows a neutral "Security events unavailable right now" message.
In both cases requests, cache and bandwidth are saved with a successful traffic sync;
the security-side error is logged, not recorded as a traffic sync error. Available
counts use `"available"`; older snapshots may omit the flag. Only a traffic-query
failure retains the previous traffic snapshot and records a generic sync error.
GraphQL error messages, paths and codes are logged on the server.

Cloudflare references: [D1 query API](https://developers.cloudflare.com/api/resources/d1/subresources/database/methods/query/),
[GraphQL datasets](https://developers.cloudflare.com/analytics/graphql-api/features/data-sets/),
[D1 analytics](https://developers.cloudflare.com/d1/observability/metrics-analytics/).

### People analytics

`GET /api/analytics/attendance`, `/growth` and `/events` each answer one part of the
Analytics page, and `/people` lists who is behind a number. Every officer may read them; they are
read-only and not MCP tools. `months=3` is the period: the last 1 to 24 months up to and with
today, 3 by default. `officers=out` leaves out the people with an active officer account. The
definitions live in `internal/analytics`, which works on what a few whole-set queries read;
nothing runs per person.

| Word | Meaning |
| --- | --- |
| Person | A member or an attendee. A guest whose name match waits for an officer is an attendee until then (`scope.pendingMatches`). |
| RSVP'd, attended | The rule for [guest counts](integrations.md): pending, invited, waitlisted, declined and cancelled guests don't count unless they checked in. Attended is a check-in. |
| Period | Active people, visit frequency, the scorecard, the show-up trend and new members are about exactly the period. `months` in `/growth` are the calendar months it touches, so 3 months on December 12 are September from the 13th, October, November and December up to the 12th. |
| Member, attendee | Somebody is a member from their `join_date` on, that day included, and an attendee before it. An event asks on its own day, a term at its end, the period today. A member without a readable join date always counts as one. `kind` on a person is what their record is today. |
| Term | The event's start date in the club's time zone: Spring is January to May, Summer June to August, Fall September to December. An event without a date is in no term and no period. `terms` are those the period touches, each counted whole. |
| Active | One or more check-ins in the period, or in the term. |
| Retention | Of the people active in the term before, the share active in this one too, for everyone and for those who were members at the end of the term before. |
| Visit frequency | People by check-ins in the period: 1, 2, 3 to 5, 6 or more. |
| Lapsed regular | 3 or more check-ins ever and none in the last 60 days, whatever the period, the longest away first. |
| Members over time | Current members by `join_date`, for each calendar month of the period. A date that can't be read is in no month (`noJoinDate`). Nothing here says why somebody joined. |
| Never came | Current members without a check-in: the share of all of them, and those who joined in each calendar month of the period. |
| Show-up rate | Attended ÷ RSVP'd. The period's own figure adds up its events; Home's card averages the rates of single events, so the two can differ. It also names the fiscal year's best event by that rate and gives its lowest rate (`bestCheckIn`, `lowCheckIn` of `/api/overview`; null while no event has a rate). |

What can't be known is `null`, never 0%: the rate of fewer than 10 people
(`MinForRate`; the counts are still there), and every share of an event without a recorded check-in. Removed members are in no growth figure and no lapsed list;
their earlier check-ins still count as a member's, and lists report them as `removed` without a
name. Deleted people are only anonymous visits in event totals (`erased`). A host whose officer
account is off and who is no current member is "A former officer", without a name or an id. Paging through a list
of people writes `members.paged`, as on Members.

With 2,000 members, 3,000 attendees, 300 events and 30,000 guests (`BenchmarkAnalytics`, SQLite
in Docker on a laptop) a request takes 35 to 42 ms for attendance, 31 to 32 ms for growth, 58 to 60 ms for events
and 31 to 34 ms for a list, with 3 months or 24, so no index was added.

### External Contacts

All active officers may read and edit the shared directory.
Contact writes, event-link replacements and outreach appends are atomic with their audit records.
Service tokens cannot use these session-authenticated endpoints.

| Method | Route | Behavior |
| --- | --- | --- |
| GET | `/api/contacts?q=&type=&topic=&hasSpokenForUs=` | `{items: Contact[]}`, ordered by name. Search covers name, organization, role, email and topics. Type `speaker`/`mentor` includes `both`; `both` matches only `both`. Topic is a case-insensitive exact match. Optional `hasSpokenForUs=true|false` filters speaking history. |
| POST | `/api/contacts` | Create; requires `name`, `type`. Returns `{contact}`. |
| GET | `/api/contacts/:id` | `{contact}` or 404. |
| PATCH | `/api/contacts/:id` | Partial update; omitted fields are preserved. Returns `{contact}`. |
| DELETE | `/api/contacts/:id` | Delete contact, event links and outreach; returns `{ok:true}`. Audit retains the complete prior record. 409 for a mentor with a project or check-ins. A contact with a Launchpad portal account also needs `manage_launchpad` (403 otherwise, nothing deleted): the account and its sessions go too, with their own audit entry. |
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

`GET /api/search` also returns `kind: "contact"` for all officers, linking to `/contacts?person=…`.

External Contacts lives at `/contacts`; `/speakers` permanently redirects to its Speakers tab, keeping the other query parameters. Existing `/api/contacts` endpoints remain unchanged. Migration 0011 initializes `has_spoken_for_us` from linked events whose start time is before migration time. Later event-link edits do not override this manually maintained field. Create/PATCH accepts optional `hasSpokenForUs`; omission on PATCH preserves the value, and changes appear in contact audit before/after records. Types remain `speaker`, `mentor`, and `both`; adding `other` is deferred because the existing database CHECK constraint requires a table rebuild.

### Club location and time zone

`GET /api/club/settings` returns `{location, clubTimezone}` for every officer. `PUT` requires `organization_settings`, rechecks it in the transaction, and records `club_settings.updated` with before/after values. Others receive 403. A save keeps every field it leaves out; location is 1–200 characters and clubTimezone is a valid IANA name. Defaults: University of Washington, Seattle / America/Los_Angeles.

Automatic mode detects the browser zone on load, focus, and visibility return, persisting changes through `/api/me/prefs` for calendar emails. Until detection is possible it uses the club zone. Date-only deadlines remain calendar dates; timestamps remain UTC instants. Invitations retain UTC DTSTART/DTEND for interoperability and include the recipient’s display zone as `X-CSEED-TIMEZONE` metadata. Email text uses that same zone. Calendar clients choose their own display zone.

### Club pictures

`ClubSettings` also has `websiteIcon`, `notionIcon` and `driveIcon`: `''` for none, a built-in name (`LINK_ICONS` in `src/core/constants.ts`), or `upload:<when>` for a picture of the link's own. `PUT /api/club/settings` takes the first two; an icon left out, or sent back as `upload:…`, stays as it is. `PUT /api/club/link-icons/:link` (`website`, `notion` or `drive`) uploads one: PNG, JPG or WebP up to 5 MB, made into a PNG that fits 128 px, or an SVG up to 200 KB.

`/api/club/welcome-pictures` holds up to 12 pictures behind the words on the hello screen. Each PNG, JPG or WebP can be up to 10 MiB (10,485,760 bytes) and is converted to a JPG that fits 1920 px. Each picture needs `alt` (1 to 200 characters after trimming). `POST` adds one at the end. Invitees can read them before they finish onboarding.

`PUT` requires `base` (the original `{id, alt}` list in the order loaded) and `pictures` (the `{id, alt}` list to keep in the desired order). Together, `pictures` and the optional `removed` IDs must name each current picture exactly once. Edits to different pictures are merged. The server returns 409 and saves nothing if the IDs or original order no longer match, two editors chose different new words for the same picture, or someone changed the words on a picture being removed.

Pictures are kept in the database (migration 0061) and only as the server made them (`server/internal/pictures`): a photo loses its metadata, and an SVG is rebuilt from a short list of drawing elements and attributes, without scripts, event handlers, style sheets, links, fonts, embedded images or anything from outside. They are served with `nosniff` and a policy that lets them load and run nothing. One is made at a time: an upload waits for its turn before any of its file is read (429 after 20 seconds), and the memory one took is given back before the next. One with a side over 16,384 pixels, or that could take more than about 200 MB of memory to read, is refused before its pixels are read. That is over 52 megapixels for a PNG, 26 for an interlaced or 16-bit PNG, a JPG or a WebP, and 14 for a progressive JPG (fewer still for an interlaced 16-bit PNG or a progressive JPG in CMYK or RGB).

### Buildspace + Launchpad compatibility

Canonical endpoints use `/api/buildspace-launchpad` and `/api/ingest/buildspace-launchpad`. Old paths remain aliases with identical authorization and bodies. `/buildspace` redirects permanently (301) to `/buildspace-launchpad`, preserving query parameters.

### Launchpad cohorts and portal (V0.12)

Design, lifecycle rules and the security model: [launchpad-cohorts.md](launchpad-cohorts.md). Contracts: `Launchpad*` and `Portal*` in `src/core/contracts.ts`. The new officer routes exist only under `/api/buildspace-launchpad` (no legacy alias).

- `GET /api/buildspace-launchpad?cohort=<id>&archived=1`: the register for one cohort (default: newest active by start date), plus `cohorts` (newest first, with counts), `cohortId`, that cohort's builder `accounts`, and the club-wide mentor roster (`email`, `available`, `maxProjects`, `load`, `account`). Unknown cohort 404; `archived` other than `0`/`1` is a 400.
- `PUT /projects/:id`: `cohortId` picks the cohort when creating (an archived cohort is 409; older clients that omit it get the newest active cohort; 400 when none exists). Ignored on update. `PUT /people/:id` also takes `designation`, `pronouns`, `bio` and `email`; omitted fields keep their stored values. A `discordId` held by a builder in an archived cohort moves to this one; held in an active cohort it is a 409. A builder cannot move between cohorts (409). `POST /activity` takes `visibility` (`team` | `mentors` | `officers`, default `officers`); Discord ingest writes `team`.
- Writes to an archived project, builder or cohort return 409 (restore first), deletes in an archived cohort included. Disabling, enabling and revoking an account still work there. Ingest for an archived builder, project or cohort returns 400.
- Cohorts (`manage_launchpad`): `POST /cohorts`, `PATCH /cohorts/:id` (partial; `status` archives/restores), `DELETE /cohorts/:id` (only when nothing references it, else 409). Duplicate names (case-insensitive) are 409.
- Invites (`manage_launchpad`): `POST /cohorts/:id/invites` with `{invites: [{email, name?}] (1–200), method}`. Emails are lowercased. Duplicates in the request, already-active and disabled accounts are skipped with a reason; a pending invite is re-issued (new token, 14-day expiry). Email is sent in the background through the SMTP mailer; `links` lists join URLs when `method` is `link`/`both` or SMTP is not configured. `POST /accounts/:id/resend` re-issues a pending invite and always returns the link. `POST /accounts/:id/disable` / `POST /accounts/:id/enable` end or restore access; enabling an account that never accepted makes it a pending invite again, and one whose builder moved to a newer cohort is a 409. `DELETE /accounts/:id` revokes a pending invite (409 otherwise). Every account action needs `manage_launchpad`.
- Roster: `POST /mentors/:contactId/invite` (`manage_launchpad`; email defaults to the contact's), `PUT /mentors/:contactId/settings` `{available, maxProjects|null}` (`manage_launchpad`).
- Auto-assign (`manage_launchpad`): `POST /cohorts/:id/auto-assign/preview` returns a plan; `POST /cohorts/:id/auto-assign` `{assignments}` applies it all-or-nothing (409 when any pair is stale or over a cap).
- Archive (officer) / delete (`manage_launchpad`): `POST /projects/:id/archive` / `POST /projects/:id/restore`, `DELETE /projects/:id` (no builders and no activity), `POST /people/:id/archive` / `POST /people/:id/restore`, `DELETE /people/:id` (no activity; deletes their portal account). Archive and restore are idempotent.
- Portal: `GET /api/portal/invite?token=` (public, rate-limited), `GET /api/portal/me`, `POST /api/portal/logout`, `GET /api/portal/builder`, `POST /api/portal/builder/onboarding`, `PATCH /api/portal/builder/profile`, `PATCH /api/portal/builder/project`, `POST /api/portal/builder/activity`, `GET /api/portal/mentor`, `POST /api/portal/mentor/activity`. Builders in an archived cohort read but get 409 on writes. Unsafe portal requests from another origin are 403.
- Sign-in: `/auth/login?launchpad=<token>` accepts an invite; `/auth/login?portal=1` signs a bound account in. Outcomes redirect to `/launchpad`, `/launchpad/join?error=invalid|expired|used|disabled|discord_taken|failed`, or `/launchpad/login?error=not_found|disabled|archived|failed`. The ordinary officer sign-in falls through to a portal session when the Discord account has no officer account but has an active portal account.

## Organization calendar and programs (V0.15)

See [org-calendar.md](org-calendar.md) and [programs.md](programs.md). Shared contracts are
OrgCalendar*, OrgEvent*, Program* and OrgGoogleStatus in both contract files.

- Officer or calendar:read/calendar:write service token: GET /api/orgcal/calendars;
  GET /api/orgcal/events?from&to&cal&mine (date range, to exclusive, maximum 366 days).
  `mine=1` includes invitations to the caller and deadlines without invitees.
  OrgCalendarsResponse has `googleConnected` (org account connected and not revoked) and
  `syncProblem` (needs reconnect, last pass failed, a calendar is missing in Google, or a
  meeting is waiting to be sent again after a failure); no email or error text.
- Officer or calendar:write token: POST /api/orgcal/events; PATCH/DELETE /api/orgcal/events/:id.
  Internal/External only; locked Programs/Events return 403, except a PATCH of only `invitees`
  and `sendInvites`. Responses are {event} or {ok:true}.
  `rrule` accepts `RRULE:FREQ=DAILY|WEEKLY|MONTHLY` with optional INTERVAL=1..52, BYDAY
  (weekly only) and one of UNTIL/COUNT=1..500; anything else is 400 (see org-calendar.md).
  `kind` is `meeting` (default) or `deadline`: a task due on one all-day date (`startsAt`
  YYYY-MM-DD, `endsAt` the next day, `allDay: true`). A deadline with a time, several days, a
  tentative range or an `rrule` is 400. OrgCalendarEvent always has `kind` and boolean `done`.
  PATCH accepts `done` alone on deadlines. Meetings and mixed fields return 400.
  Completion defaults to false and resets when a deadline becomes a meeting. Sending `done`
  preserves `sendInvites` for all callers, including tokens and agents, and sends no Google
  update or email.
  Deadlines accept the same `invitees` and `sendInvites` as meetings. The default calendar
  feed includes them as `org-deadlines` alongside club events, design and purchase deadlines,
  and Buildspace weekly and mentor check-ins for every officer. Absences are opt-in.
  Purchase drafts remain visible only to the requester and purchase approvers.
  The feed marks completed calendar deadlines, delivered designs, bought,
  reimbursed or closed purchases and completed check-ins with `done: true`.
  An `email` invitee that is not of the form `name@example.org` is 400. So is a typed title
  starting with `[Tentative] `, which marks a tentative range in Google.
  OrgCalendarEvent has nullable `seriesStartsAt`/`seriesEndsAt` (master DTSTART/DTEND). PATCH
  keeps a recurring series on its original date unless `moveSeriesStart: true`.
- Officer: GET/POST /api/programs; PATCH/DELETE /api/programs/:id;
  POST/DELETE /api/programs/:id/exceptions (DELETE takes onDate query).
- Officer GET /api/program-tracks; `organization_settings` POST /api/program-tracks and
  PATCH /api/program-tracks/:id (name and hue).
- `manage_connections`, in the browser (agents and service tokens refused): GET
  /api/settings/org-google/status, navigation GET /api/settings/org-google/connect, OAuth
  callback /auth/org-google/callback, DELETE /api/settings/org-google (revokes the grant;
  `grantKept: true` when it may remain). These recheck the
  permission from the DB; callback and disconnect recheck inside the write transaction.
  Others receive 403. The sign-ins are managed in **Settings** → **Google accounts** (`/settings#google-accounts`).
- `manage_connections`, in the browser (Drive file storage, [Integrations](integrations.md#files-in-a-google-shared-drive)):
  GET /api/settings/drive/status (`DriveStatus`: account email, root folder, reachable,
  `canWrite`, usage with `measuredAt`; never tokens; usage comes from the daily check or the
  day's first load, and `?refresh=1` measures it again), navigation GET /api/settings/drive/connect, OAuth callback
  /auth/drive-google/callback, PUT /api/settings/drive/root (`DriveRootRequest`: a folder id or
  `drive.google.com/drive/folders/…` link, checked for Content-manager access; 409 when
  `DRIVE_ROOT_FOLDER_ID` is set or no account is connected), DELETE /api/settings/drive
  (revokes the grant).
  Both status responses include `redirectUri`, generated from server `APP_URL` even before
  OAuth configuration, for registration in [Google setup](deploy/google.md).
  OrgGoogleStatus adds `needsReconnect` (revoked refresh token) and nullable `lastSyncError`
  (the last pass failed, a calendar is missing in Google, or a meeting is waiting to be sent again).
- Token/MCP agent meeting writes default to sendInvites:false unless the request sets it.
  Changing `invitees` on Events and Weekly Programs without it is 400 while their invitation emails are on.
  `false` there also silences later changes and cancellations until somebody turns it on.
- Event create/update accepts nullable startsAt and inclusive tentativeFrom/tentativeTo dates.
  EventListItem startsAt is an empty string for tentative events and gains nullable range fields.
  Tentative Events follow the same convention wherever an event start is returned: lookups
  `events[]` and contact `events[]` have `startsAt:""` plus nullable `tentativeFrom`/`tentativeTo`;
  officer activity items have `at:""`, status `tentative` and the range. Search shows a
  "Tentative <from> – <to>" subtitle. Tentative Events sort at tentativeFrom, are left out of the
  calendar feed (they appear on the org Events calendar) and of time-based stats (hosted counts,
  last event). A published one counts as upcoming, on Home and Events, until its last day ends.

### Organization setup and teams

A new install starts with one account (the bootstrap owner) and one team (Design). Before
anyone else is added, the owner finishes a one-time **organization setup** at `/org-setup`:
name the organization and set its location and time zone, create the teams, optionally
save the Discord and Google keys, review, then (after finishing) invite the first officers. Migration `0043` marks
an install that was already in use (any profile, any invite, or more than one user) as
complete and names it "CSEED", so it is never sent through setup.

- `GET /api/me` carries `orgSetupRequired`. While it is true, sign-in sends owners to
  `/org-setup` (before `/onboarding`), and the web client keeps them there. Nobody else is
  redirected. The setup routes need `manage_connections`.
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
  records that the wizard was left (owners only: **403** for anyone else, because it
  ends the invite step for everyone), after which `/org-setup` redirects Home.
- `PUT /api/club/settings` takes an optional `orgName` (trimmed, 1 to 80 characters); a
  save that leaves it out keeps the current name. `GET` always returns `orgName`, which is
  empty on a new install. Invite DMs name the organization, or "the officer team" without one.

Teams are the `subteams` table. A new install has none: the owner creates every team.
`GET /api/subteams` returns `{subteams:[{id,name,members,handlesDesign,permissions}]}`, where
`members` counts the people on the team (someone on several teams counts on each) and
`permissions` lists the team's permission keys. `manage_teams` creates
(`POST {name, handlesDesign?}`), changes (`PATCH {name?, handlesDesign?}`, at least one) and
removes teams; each change is audited (`subteam.created`, `subteam.renamed`,
`subteam.updated` for a switch-only change, `subteam.deleted`).

- Names are trimmed, 1 to 60 characters, and unique ignoring letter case:
  **409 `team_name_taken`**. No name is reserved.
- **Handles design requests** is a permission (`handles_design`) any team may hold; several
  teams may. `handlesDesign` on a team shows it, and setting it grants or removes it, which
  needs `admin` plus `handles_design` like any grant. A person is a designer when any of their
  teams has it. Before 0.17 the powers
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
  the target handles design requests, the people moved onto it become designers. The caller
  must hold every permission of the target team (403). An unknown or identical `reassignTo` is a 400.
- **Team permissions.** `PUT /api/subteams/:id/permissions/:permission` grants one permission
  and returns `{permissions}`; `DELETE` removes it (204). Both need `admin` and the permission
  itself, are idempotent and audited as `subteam.permissions_updated`, with the team's name. An unknown key is a 400.
- Nobody puts anyone, themselves included, on a team that carries a permission they do not
  hold; owners hold them all. This holds on every route that writes a person's teams: their
  own profile, `POST /api/invites`, `POST /api/admin/users`, `PATCH /api/officers/:id`
  (`subteamIds` or the old `subteamId`) and `PATCH /api/invites/:id` (403). Teams the person
  is already on are not rechecked.
- An MCP agent changes nobody's teams: through one, `PATCH /api/officers/:id` and
  `PUT /api/me/profile` answer 403 to a team list that differs from the person's teams.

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

### Backup schedules

Use `GET /api/settings/backups` to read the schedules and
`PUT /api/settings/backups` to save and audit changes. Both require a dashboard
browser session with Manage connections (`manage_connections`) and return
`{d1Schedule, d1UtcHour, driveSchedule}`. PUT preserves `d1UtcHour` when omitted.

### Connections (owner only)

Four keys can be replaced from the dashboard: `discord-bot` (field `token`),
`discord-webhook` (`url`), `google-oauth` (`clientId`, `clientSecret`) and
`google-service-account` (`key`, `driveRootFolderId`). Every route requires an active owner
signed in to the dashboard: everyone else gets 403, whatever their permissions, a service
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

- `GET /api/settings/luma` and `PUT /api/settings/luma` (`{plan}`) read and set the Luma plan; the answer also has `effectivePlan` and `planReason` (`chosen`, `default`, `no_key`); `PUT /api/settings/luma/key` (`{apiKey}`) saves the Plus key as a managed secret file and `DELETE` removes it; `POST /api/settings/luma/test` calls Luma's `GET /v1/api-keys/get-self` and returns `{ok, message}`; `POST /api/settings/luma/webhook` registers the webhook. All need Manage connections in a browser session; saving and removing the key also need an owner. The key is never returned or audited.
- `GET /api/settings/discord-messages` lists Discord message settings for browser sessions with Manage connections.
- `PUT /api/settings/discord-messages` updates the supplied `{messages: {<id>: boolean}}` entries and audits each change. Locked messages stay on.
- `POST /api/settings/discord-messages/{id}/test` sends a labeled sample for a dashboard channel message and returns `{ok, message}`.

Admin agent management lists every user's unrevoked connections with unexpired refresh tokens, including user, client name, scopes (`dashboard`), connection time and last use. Revocation invalidates access and refresh tokens immediately and writes `agent.revoked` to the audit log with the actor and target user. Personal agent routes remain restricted to the caller's own connections.


### Officer calendar delivery

`GET /api/me/calendar` includes `mode` (`invites` or `calendar`) and `calendarState`
(`creating`, `ready`, `problem`, `offboarded`, `deleted`). `PUT /api/me/calendar`
accepts either or both `mode` and nullable `calendarEmail`; omitted fields stay unchanged.
These endpoints are available during officer onboarding. Invites is the default.

`POST /api/orgcal/events/{id}/rsvp` accepts a `status` of `accepted`, `declined` or `tentative`
and returns `{ok:true}` after queuing the current invited officer's answer. It requires
an officer session: service tokens and MCP agents get 403. A non-invitee, or an invitee of
a draft or tentative Event (its invites are held), is 403.

`GET /api/settings/officer-calendars` returns an `officers` array containing `userId`, `name`,
`mode`, `active`, `email`, `googleCalendarId`, `sharedTo`, `state`, `offboardedAt` and
`deleteAfter`; timestamps are nullable epoch milliseconds.
`POST /api/settings/officer-calendars/{id}/repair` queues lifecycle repair and returns
`{ok:true}`. Both require Manage connections. See
[org calendar](org-calendar.md#officer-delivery-modes) for lifecycle, audit actions,
retries and the required operator live check.
