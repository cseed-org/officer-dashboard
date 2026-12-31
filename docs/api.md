# API reference

The UI and the backend meet at `src/core/contracts.ts`: every request body, query string and response is a
zod schema there, with a TypeScript type of the same name. The [table below](#endpoints) is generated from
`ENDPOINTS` in that file and covers every entry; the few routes outside it follow the table. This guide
holds the rules a schema can't show.

CI keeps them together: `scripts/contract-check.mjs` (`npm run contract-check`) validates the answers of a
seeded Go server against the schemas, `scripts/gen-api-docs.mjs --check` compares the table, and
`scripts/gen-mcp-tools.mjs --check` and `TestMCPToolsMatchRoutes` compare the [MCP tools](mcp.md) with the
contract and the routes.

## Conventions

- JSON in and out. File uploads are `multipart/form-data`: a `file`, plus the fields of `CsvImportFields`,
  `AttachmentUploadFields` or `DesignFileUploadFields`, or `alt` for a welcome picture.
- **Money is integer cents** (`*Cents`). The UI formats it with `formatCents` from `web/src/lib/format.ts`.
- **Rates** are fractions 0–1, or `null` when the denominator is zero ("no data", not 0%).
- Dates are `YYYY-MM-DD`; datetimes are ISO 8601 with an offset.
- Cursor-paginated lists take `?cursor=&limit=` (`PageQuery`) and return `{ items, nextCursor }`. Members
  instead uses `offset`/`limit` and returns `total`, `limit` and `offset`. Contacts and the Buildspace
  register are the exceptions: contacts come as one unpaginated `items`, and the register is one cohort at a
  time, with its activity paged by `activityCursor` and `activityNextCursor`.
- A JSON API error is an `ApiError` body: `{ error: { code, message, details? } }`.

  | Status | `code` |
  | --- | --- |
  | 400 | `bad_request`, with zod `flatten()` in `details` for a field error |
  | 401, 403, 404 | `unauthenticated`, `forbidden`, `not_found`; 403 also `onboarding_required` and `archived` |
  | 409 | `conflict`, `invalid_transition`, `over_tolerance`, and the ones named with their rule below |
  | 413 | `too_large`: a JSON body over the size limit |
  | 422 | `import_failed` |
  | 429 | `rate_limited`, with `Retry-After` |
  | 503, 507 | `not_configured` (409 for the Access sync), `storage_quota` |

- Every answer to a signed-in session carries `X-Perm-Version`, a 16-hex fingerprint of the user's owner
  flag, their teams and every team's permissions. When it changes, the web client refetches `/api/me` (see
  [roles and permissions](roles-and-permissions.md#permission-changes-apply-at-once)).
- Every state-changing call writes an append-only `audit_log` row. The one exception to append-only:
  deleting a member blanks the snapshots of their older entries ([below](#removing-and-deleting-members)).
- `GET /api/health` returns `version` only to signed-in callers.

### Rate limits

| Budget | Requests a minute | Routes |
| --- | --- | --- |
| Sign-in | 30 per IP | `/auth/*`, `GET /api/portal/invite`, `GET /api/join`, `POST /oauth/*` except the next two |
| Client registration | 5 per IP, 60 in all | `POST /oauth/register` |
| Token refresh | 120 per IP | refreshes at `POST /oauth/token` |
| Webhooks | 120 per IP | `/api/hooks/google-calendar`, `/api/hooks/luma` |
| Uploads | 30 per IP | receipts, design files, event covers, link icons, welcome pictures, `POST /api/events/import`, `POST /api/ingest/luma` |
| Connection tests | 20 per person | saves and tests under `/api/settings` |
| Dobby's page | 30 per IP | `GET /api/dobby/sign-in` ([details](integrations.md#dobbys-page)) |
| MCP | 120 per agent connection | `/mcp` ([details](mcp.md)) |
| Dobby | 120 reads, 20 writes and 30 checked addresses per token, 10 writes per officer | `/api/agent/dobby/*` ([details](integrations.md#dobby)) |

Behind a trusted proxy (`TRUSTED_PROXIES`, loopback by default) the client is the right-most
`X-Forwarded-For` hop that is not itself a trusted proxy. IPv6 clients share a budget per /48, and each
limiter tracks at most 10,000 clients. Direct loopback requests without the header are not limited. On 429,
`/oauth/token` and `/oauth/register` answer an OAuth JSON error (`slow_down` and `temporarily_unavailable`),
`/mcp` a JSON-RPC error, and other `/auth/*` and `/oauth/*` routes plain text.

## Who may call

| Value | Meaning |
| --- | --- |
| public | No session needed. |
| officer | Any signed-in, active officer. |
| `permission_key` | An officer who holds that [permission](roles-and-permissions.md#permissions) through a team, or an owner. The handler checks it (`c.can`) and the write transaction checks it again (`c.canIn`); others get 403. |
| owner | An active owner (`isOwner=true`). No permission replaces it. |
| token:&lt;scope&gt; | `Authorization: Bearer <service token>` with that scope. No session. |
| portal, portal:builder, portal:mentor | A [Launchpad portal](launchpad-cohorts.md) session (`cseed_launchpad` cookie, `__Host-` over HTTPS). Officer cookies get 401 here, and portal cookies get 401 on every officer endpoint. |

`/api/settings/*`, `/api/setup/status` and `/api/admin/agents` also need a browser session: agents and
service tokens are refused. The checks behind each route are in the [authorization
matrix](security/route-authorization.md).

## Endpoints

Names are exports of `src/core/contracts.ts`. `{ … }` lists the fields of a schema without a name.

<!-- endpoints:start (scripts/gen-api-docs.mjs writes this table; do not edit) -->

| Method | Path | Who | Request | Response | Notes |
| --- | --- | --- | --- | --- | --- |
| GET | `/api/admin/access-sync` | `approve_sign_in_changes` |  | `AccessSyncStatus` |  |
| POST | `/api/admin/access-sync/approve` | `approve_sign_in_changes` | `AccessSyncApproveRequest` | `AccessSyncOkResponse` |  |
| POST | `/api/admin/access-sync/drift-checked` | `approve_sign_in_changes` | `AccessSyncDriftCheckedRequest` | `AccessSyncOkResponse` |  |
| POST | `/api/admin/access-sync/pause` | `approve_sign_in_changes` |  | `AccessSyncOkResponse` |  |
| POST | `/api/admin/access-sync/release` | owner | `AccessSyncReleaseRequest` | `AccessSyncOkResponse` | browser only |
| POST | `/api/admin/access-sync/restore` | `approve_sign_in_changes` | `AccessSyncRestoreRequest` | `AccessSyncOkResponse` | an owner's email needs an owner |
| POST | `/api/admin/access-sync/resume` | `approve_sign_in_changes` |  | `AccessSyncOkResponse` |  |
| POST | `/api/admin/access-sync/take-over` | owner | `AccessTakeOverRequest` | `AccessTakeOverResponse` | browser only |
| POST | `/api/admin/access-sync/take-over/preview` | owner | `AccessTakeOverPreviewRequest` | `AccessTakeOverPreview` | browser only |
| GET | `/api/admin/agents` | `manage_connections` |  | `AdminAgentsResponse` |  |
| DELETE | `/api/admin/agents/:id` | `manage_connections` |  | `OkResponse` |  |
| GET | `/api/admin/audit` | `audit_log_and_tokens` | query `AuditLogQuery` | `AuditLogResponse` |  |
| POST | `/api/admin/owners/:userId` | owner |  | `AdminUserResponse` |  |
| DELETE | `/api/admin/owners/:userId` | owner |  | `AdminUserResponse` |  |
| POST | `/api/admin/owners/transfer` | owner | `OwnerTransferRequest` | `AdminUsersResponse` |  |
| GET | `/api/admin/tokens` | `audit_log_and_tokens` |  | `ServiceTokensResponse` |  |
| POST | `/api/admin/tokens` | `audit_log_and_tokens` | `ServiceTokenCreateRequest` | `ServiceTokenCreateResponse` |  |
| DELETE | `/api/admin/tokens/:id` | `audit_log_and_tokens` |  | `OkResponse` |  |
| GET | `/api/admin/users` | `edit_officers` or `deactivate_accounts` |  | `AdminUsersResponse` |  |
| POST | `/api/admin/users` | `invite_officers` | `AdminUserCreateRequest` | `AdminUserResponse` |  |
| PATCH | `/api/admin/users/:id` | `edit_officers` or `deactivate_accounts` | `AdminUserUpdateRequest` | `AdminUserResponse` | `active` needs `deactivate_accounts`, any other field `edit_officers`, a body with both needs both; an owner target needs an owner |
| GET | `/api/agent/dobby/calendar` | token:dobby:read | query `DobbyCalendarQuery` | `DobbyCalendarResponse` |  |
| GET | `/api/agent/dobby/calendar-email` | token:dobby:write |  | `DobbyCalendarEmail` | the officer in `X-Dobby-Officer` |
| PUT | `/api/agent/dobby/calendar-email` | token:dobby:write | `DobbyCalendarEmailRequest` | `DobbyCalendarEmail` | the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| GET | `/api/agent/dobby/changes` | token:dobby:read | query `DobbyChangesQuery` | `DobbyChangesResponse` |  |
| GET | `/api/agent/dobby/design-requests` | token:dobby:requests |  | `DobbyDesignRequestsResponse` | for the officer in `X-Dobby-Officer` |
| POST | `/api/agent/dobby/design-requests` | token:dobby:requests | `DobbyDesignRequestCreateRequest` | `DobbyDesignRequestResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| GET | `/api/agent/dobby/design-requests/:id` | token:dobby:requests |  | `DobbyDesignRequestResponse` | for the officer in `X-Dobby-Officer` |
| GET | `/api/agent/dobby/events` | token:dobby:read | query `EventsListQuery` | `DobbyEventsResponse` |  |
| GET | `/api/agent/dobby/events/:id` | token:dobby:read |  | `DobbyEventResponse` |  |
| PATCH | `/api/agent/dobby/events/:id` | token:dobby:write | `DobbyEventPatchRequest` | `DobbyEventResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| POST | `/api/agent/dobby/meeting-notes` | token:dobby:write | `DobbyMeetingNoteCreateRequest` | `DobbyMeetingNoteResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| GET | `/api/agent/dobby/meeting-notes/:id` | token:dobby:write |  | `DobbyMeetingNoteResponse` | for the officer in `X-Dobby-Officer`, whose notes they must be |
| PUT | `/api/agent/dobby/meeting-notes/:id/result` | token:dobby:write | `DobbyMeetingNoteResultRequest` | `DobbyMeetingNoteResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| PUT | `/api/agent/dobby/meeting-notes/:id/state` | token:dobby:write | `DobbyMeetingNoteStateRequest` | `DobbyMeetingNoteResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| POST | `/api/agent/dobby/meetings` | token:dobby:write | `DobbyMeetingCreateRequest` | `DobbyMeetingResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| PATCH | `/api/agent/dobby/meetings/:id` | token:dobby:write | `DobbyMeetingPatchRequest` | `DobbyMeetingResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| DELETE | `/api/agent/dobby/meetings/:id` | token:dobby:write | query `DobbyMeetingDeleteQuery` | `OkResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| GET | `/api/agent/dobby/officers` | token:dobby:read |  | `DobbyOfficersResponse` |  |
| POST | `/api/agent/dobby/officers/check` | token:dobby:read | `DobbyOfficersCheckRequest` | `DobbyOfficersCheckResponse` | for the officer in `X-Dobby-Officer` |
| GET | `/api/agent/dobby/programs` | token:dobby:read |  | `DobbyProgramsResponse` |  |
| GET | `/api/agent/dobby/projects` | token:dobby:read |  | `DobbyProjectsResponse` |  |
| PATCH | `/api/agent/dobby/projects/:id` | token:dobby:write | `DobbyProjectPatchRequest` | `DobbyProjectResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| GET | `/api/agent/dobby/purchase-requests` | token:dobby:requests |  | `DobbyPurchasesResponse` | for the officer in `X-Dobby-Officer` |
| POST | `/api/agent/dobby/purchase-requests` | token:dobby:requests | `DobbyPurchaseCreateRequest` | `DobbyPurchaseResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| GET | `/api/agent/dobby/purchase-requests/:id` | token:dobby:requests |  | `DobbyPurchaseResponse` | for the officer in `X-Dobby-Officer` |
| POST | `/api/agent/dobby/purchase-requests/:id/attachments` | token:dobby:requests | multipart | `DobbyAttachmentResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| POST | `/api/agent/dobby/purchase-requests/:id/submit` | token:dobby:requests |  | `DobbyPurchaseResponse` | for the officer in `X-Dobby-Officer`; `Idempotency-Key` required |
| GET | `/api/agent/dobby/request-options` | token:dobby:requests |  | `DobbyRequestOptionsResponse` | for the officer in `X-Dobby-Officer` |
| GET | `/api/agent/dobby/sign-in-key` | token:dobby:read |  | `DobbySignInKeyResponse` | 404 without `DOBBY_URL` |
| GET | `/api/agent/jobs` | token:agent:jobs | query `AgentJobsQuery` | `AgentJobsResponse` |  |
| POST | `/api/agent/jobs/:id/claim` | token:agent:jobs |  | `AgentJobResponse` |  |
| POST | `/api/agent/jobs/:id/complete` | token:agent:jobs | `AgentJobCompleteRequest` | `AgentJobResponse` |  |
| GET | `/api/analytics/attendance` | officer | query `AnalyticsQuery` | `AnalyticsAttendanceResponse` |  |
| GET | `/api/analytics/events` | officer | query `AnalyticsQuery` | `AnalyticsEventsResponse` |  |
| GET | `/api/analytics/growth` | officer | query `AnalyticsQuery` | `AnalyticsGrowthResponse` |  |
| GET | `/api/analytics/people` | officer | query `AnalyticsPeopleQuery` | `AnalyticsPeopleResponse` |  |
| GET | `/api/attachments/:id` | officer |  | binary | requester, uploader or `approve_purchases` |
| GET | `/api/bot/launchpad-roles` | token:bot:launchpad-roles |  | `LaunchpadRolesResponse` |  |
| GET | `/api/bot/settings` | token:bot:settings |  | `BotSettingsResponse` |  |
| POST | `/api/bot/settings/current` | token:bot:settings | `BotReportBody` | `OkResponse` |  |
| POST | `/api/bot/status` | token:bot | `BotStatusRequest` | `BotStatusResponse` |  |
| GET | `/api/buildspace-launchpad` | officer | query `LaunchpadQuery` | `BuildspaceResponse` |  |
| DELETE | `/api/buildspace-launchpad/accounts/:id` | `manage_launchpad` |  | `LaunchpadOk` |  |
| POST | `/api/buildspace-launchpad/accounts/:id/disable` | `manage_launchpad` |  | `LaunchpadAccountResponse` |  |
| POST | `/api/buildspace-launchpad/accounts/:id/enable` | `manage_launchpad` |  | `LaunchpadAccountResponse` |  |
| POST | `/api/buildspace-launchpad/accounts/:id/resend` | `manage_launchpad` |  | `LaunchpadAccountResponse` |  |
| POST | `/api/buildspace-launchpad/activity` | officer | `BuildspaceActivityBody` | `BuildspaceEntryResponse` |  |
| POST | `/api/buildspace-launchpad/activity/:id/resolve` | officer |  | `{ ok }` |  |
| POST | `/api/buildspace-launchpad/cohorts` | `manage_launchpad` | `LaunchpadCohortBody` | `{ cohort }` |  |
| PATCH | `/api/buildspace-launchpad/cohorts/:id` | `manage_launchpad` | `LaunchpadCohortPatch` | `{ cohort }` |  |
| DELETE | `/api/buildspace-launchpad/cohorts/:id` | `manage_launchpad` |  | `LaunchpadOk` |  |
| POST | `/api/buildspace-launchpad/cohorts/:id/auto-assign` | `manage_launchpad` | `LaunchpadAutoAssignBody` | `LaunchpadAutoAssignResponse` |  |
| POST | `/api/buildspace-launchpad/cohorts/:id/auto-assign/preview` | `manage_launchpad` |  | `LaunchpadAutoAssignPreview` |  |
| POST | `/api/buildspace-launchpad/cohorts/:id/invites` | `manage_launchpad` | `LaunchpadInviteBody` | `LaunchpadInviteResponse` |  |
| POST | `/api/buildspace-launchpad/mentors/:contactId/invite` | `manage_launchpad` | `LaunchpadMentorInviteBody` | `LaunchpadAccountResponse` |  |
| PUT | `/api/buildspace-launchpad/mentors/:contactId/settings` | `manage_launchpad` | `LaunchpadMentorSettingsBody` | `{ mentor }` |  |
| PUT | `/api/buildspace-launchpad/people/:id` | officer | `BuildspacePersonBody` | `{ person }` |  |
| DELETE | `/api/buildspace-launchpad/people/:id` | `manage_launchpad` |  | `LaunchpadOk` |  |
| POST | `/api/buildspace-launchpad/people/:id/archive` | officer |  | `LaunchpadOk` |  |
| POST | `/api/buildspace-launchpad/people/:id/restore` | officer |  | `LaunchpadOk` |  |
| PUT | `/api/buildspace-launchpad/projects/:id` | officer | `BuildspaceProjectBody` | `{ project }` |  |
| DELETE | `/api/buildspace-launchpad/projects/:id` | `manage_launchpad` |  | `LaunchpadOk` |  |
| POST | `/api/buildspace-launchpad/projects/:id/archive` | officer |  | `LaunchpadOk` |  |
| POST | `/api/buildspace-launchpad/projects/:id/restore` | officer |  | `LaunchpadOk` |  |
| PUT | `/api/buildspace-launchpad/schedule` | `organization_settings` | `BuildspaceScheduleBody` | `BuildspaceSchedule` |  |
| GET | `/api/calendar/feed` | officer | query `{ start, end, sources }` | `CalendarFeed` |  |
| POST | `/api/cloudflare/sync` | `edit_officers` |  | `CloudflareSyncResponse` |  |
| GET | `/api/cloudflare/widgets` | officer |  | `CloudflareWidgetsResponse` |  |
| GET | `/api/club/link-icons/:link` | officer |  | binary |  |
| PUT | `/api/club/link-icons/:link` | `organization_settings` | multipart | `ClubSettings` |  |
| GET | `/api/club/settings` | officer |  | `ClubSettings` |  |
| PUT | `/api/club/settings` | `organization_settings` | `ClubSettingsUpdate` | `ClubSettings` |  |
| GET | `/api/club/welcome-pictures` | officer |  | `WelcomePicturesResponse` |  |
| POST | `/api/club/welcome-pictures` | `organization_settings` | multipart | `WelcomePicturesResponse` |  |
| PUT | `/api/club/welcome-pictures` | `organization_settings` | `WelcomePicturesPut` | `WelcomePicturesResponse` |  |
| GET | `/api/club/welcome-pictures/:id` | officer |  | binary |  |
| GET | `/api/contact-types` | officer |  | `{ items }` |  |
| POST | `/api/contact-types` | officer | `ContactTypeCreateRequest` | `ContactTypeResponse` |  |
| PATCH | `/api/contact-types/:id` | officer | `ContactTypePatchRequest` | `ContactTypeResponse` |  |
| DELETE | `/api/contact-types/:id` | officer |  | `OkResponse` |  |
| GET | `/api/contacts` | officer | query `ContactsQuery` | `{ items }` |  |
| POST | `/api/contacts` | officer | `ContactCreateRequest` | `ContactResponse` |  |
| GET | `/api/contacts/:id` | officer |  | `ContactResponse` |  |
| PATCH | `/api/contacts/:id` | officer | `ContactPatchRequest` | `ContactResponse` |  |
| DELETE | `/api/contacts/:id` | officer |  | `OkResponse` | for a contact with a portal account, also `manage_launchpad` |
| POST | `/api/contacts/:id/outreach` | officer | `OutreachCreateRequest` | `ContactResponse` |  |
| GET | `/api/design-files/:id` | officer |  | binary |  |
| GET | `/api/design-requests` | officer | query `DesignRequestsListQuery` | `DesignRequestsListResponse` |  |
| POST | `/api/design-requests` | officer | `DesignRequestCreateRequest` | `DesignRequestResponse` |  |
| GET | `/api/design-requests/:id` | officer |  | `DesignRequestResponse` |  |
| PATCH | `/api/design-requests/:id` | officer | `DesignRequestUpdateRequest` | `DesignRequestResponse` | requester or an owner |
| DELETE | `/api/design-requests/:id` | officer |  | `OkResponse` | requester while New, or an owner |
| POST | `/api/design-requests/:id/approve` | officer |  | `DesignRequestResponse` | requester only |
| POST | `/api/design-requests/:id/assign` | officer | `DesignAssignRequest` | `DesignRequestResponse` | `handles_design` or an owner |
| POST | `/api/design-requests/:id/comments` | officer | `DesignCommentRequest` | `DesignRequestResponse` |  |
| POST | `/api/design-requests/:id/files` | officer | multipart | `DesignRequestResponse` |  |
| POST | `/api/design-requests/:id/move` | officer | `DesignMoveRequest` | `DesignRequestResponse` | `handles_design` or an owner; the requester for some moves |
| GET | `/api/dobby/sign-in` | officer | query `DobbySignInQuery` | redirect | browser only; without a session it redirects with an error; 404 without `DOBBY_URL` |
| GET | `/api/events` | officer | query `EventsListQuery` | `EventsListResponse` |  |
| POST | `/api/events` | officer | `EventUpsertRequest` | `EventUpsertResponse` |  |
| GET | `/api/events/:id` | officer |  | `EventDetailResponse` |  |
| PATCH | `/api/events/:id` | officer | `EventPatchRequest` | `EventUpsertResponse` |  |
| DELETE | `/api/events/:id` | officer |  | `OkResponse` |  |
| GET | `/api/events/:id/cover` | officer |  | binary |  |
| PUT | `/api/events/:id/cover` | officer | multipart | `EventUpsertResponse` |  |
| DELETE | `/api/events/:id/cover` | officer |  | `EventUpsertResponse` |  |
| PUT | `/api/events/:id/design-need` | officer | `EventDesignNeedRequest` | `EventDesignNeedResponse` | `not_needed` needs `handles_design` or to be the event's host |
| GET | `/api/events/:id/design-request-draft` | officer |  | `DesignRequestDraftResponse` |  |
| POST | `/api/events/:id/design-requests` | officer | `DesignRequestFromEventRequest` | `DesignRequestResponse` |  |
| GET | `/api/events/:id/luma/guests` | officer |  | `LumaGuestsResponse` |  |
| POST | `/api/events/:id/luma/guests/:guestId` | officer | `LumaGuestSetRequest` | `LumaGuestsResponse` |  |
| POST | `/api/events/:id/luma/refresh` | officer |  | `LumaRefreshResponse` |  |
| GET | `/api/events/:id/metrics` | officer |  | `EventMetricsResponse` |  |
| POST | `/api/events/import` | officer | multipart | `CsvImportResponse` |  |
| GET | `/api/finance/accounts` | `approve_purchases` |  | `ChartOfAccountsResponse` |  |
| GET | `/api/finance/budgets` | officer | query `FinanceQuery` | `BudgetsResponse` |  |
| PUT | `/api/finance/budgets` | `approve_purchases` | `BudgetsUpsertRequest` | `BudgetsResponse` |  |
| GET | `/api/finance/periods` | `approve_purchases` |  | `FiscalPeriodsResponse` |  |
| POST | `/api/finance/periods` | `approve_purchases` | `FiscalYearPeriodsCreateRequest` | `FiscalPeriodsResponse` |  |
| POST | `/api/finance/periods/:id/close` | `approve_purchases` | `FiscalPeriodCloseRequest` | `FiscalPeriodsResponse` |  |
| GET | `/api/finance/reports/:report` | officer | query `FinanceReportQuery` | `FinanceReportResponse` | most reports need `approve_purchases`; `format=csv` answers CSV |
| GET | `/api/finance/summary` | officer | query `FinanceQuery` | `FinanceSummaryResponse` |  |
| GET | `/api/health` | public |  | `HealthResponse` |  |
| POST | `/api/ingest/buildspace-launchpad` | token:ingest:buildspace | `BuildspaceIngest` | `BuildspaceEntryResponse` |  |
| POST | `/api/ingest/luma` | token:ingest:luma | `LumaIngestRequest` | `LumaIngestResponse` |  |
| GET | `/api/invite-groups` | `invite_officers` |  | `InviteGroupsResponse` |  |
| POST | `/api/invite-groups` | `invite_officers` | `InviteGroupCreateRequest` | `InviteGroupChange` |  |
| PATCH | `/api/invite-groups/:id` | `invite_officers` | `InviteGroupUpdateRequest` | `InviteGroupChange` |  |
| DELETE | `/api/invite-groups/:id` | `invite_officers` |  | `InviteGroupChange` |  |
| GET | `/api/invite-groups/:id/link` | `invite_officers` |  | `InviteGroupLinkResponse` |  |
| POST | `/api/invite-groups/:id/people` | `invite_officers` | `InviteGroupPeopleRequest` | `InviteGroupChange` |  |
| PATCH | `/api/invite-groups/:id/people/:personId` | `invite_officers` | `InviteGroupPersonUpdateRequest` | `InviteGroupChange` |  |
| DELETE | `/api/invite-groups/:id/people/:personId` | `invite_officers` |  | `InviteGroupChange` |  |
| GET | `/api/invites` | `invite_officers` |  | `InvitesResponse` |  |
| POST | `/api/invites` | `invite_officers` | `InviteCreateRequest` | `InviteResponse` |  |
| PATCH | `/api/invites/:id` | `invite_officers` | `InviteUpdateRequest` | `InviteUpdateResponse` | for an accepted invite, also `edit_officers` |
| DELETE | `/api/invites/:id` | `invite_officers` |  | `OkResponse` |  |
| GET | `/api/join` | public | query `JoinQuery` | `JoinPreview` |  |
| GET | `/api/lookups` | officer |  | `LookupsResponse` |  |
| GET | `/api/me` | officer |  | `MeResponse` |  |
| GET | `/api/me/agents` | officer |  | `ConnectedAgentsResponse` |  |
| DELETE | `/api/me/agents/:id` | officer |  | `OkResponse` |  |
| GET | `/api/me/calendar` | officer |  | `CalendarSettings` |  |
| PUT | `/api/me/calendar` | officer | `CalendarEmailRequest` | `CalendarSettings` |  |
| GET | `/api/me/calendar-widget` | officer |  | `CalendarWidgetOptions` |  |
| PUT | `/api/me/calendar-widget` | officer | `CalendarWidgetUpdate` | `CalendarWidgetOptions` |  |
| PUT | `/api/me/onboarding` | officer | `OnboardingSaveRequest` | `OnboardingResponse` |  |
| POST | `/api/me/onboarding/complete` | officer |  | `OnboardingCompleteResponse` |  |
| GET | `/api/me/prefs` | officer |  | `WidgetPrefs` |  |
| PUT | `/api/me/prefs` | officer | `PrefsUpdate` | `WidgetPrefs` |  |
| GET | `/api/me/profile` | officer |  | `ProfileResponse` |  |
| PUT | `/api/me/profile` | officer | `ProfileUpsertRequest` | `ProfileResponse` |  |
| GET | `/api/me/stats` | officer |  | `MyStats` |  |
| GET | `/api/meeting-notes` | officer | query `PageQuery` | `MeetingNotesResponse` |  |
| POST | `/api/meeting-notes` | officer | `MeetingNoteCreateRequest` | `MeetingNoteResponse` |  |
| GET | `/api/meeting-notes/:id` | officer |  | `MeetingNoteResponse` |  |
| PUT | `/api/meeting-notes/:id` | officer | `MeetingNoteSaveRequest` | `MeetingNoteResponse` |  |
| POST | `/api/meeting-notes/:id/delete` | officer | `MeetingStepRequest` | `OkResponse` |  |
| GET | `/api/meeting-notes/:id/parts` | officer |  | `MeetingPartsResponse` |  |
| POST | `/api/meeting-notes/:id/private` | officer | `MeetingStepRequest` | `MeetingNoteResponse` |  |
| POST | `/api/meeting-notes/:id/share` | officer | `MeetingStepRequest` | `MeetingNoteResponse` |  |
| GET | `/api/meeting-notes/events` | officer |  | `EventMeetingsResponse` |  |
| GET | `/api/meeting-notes/former` | owner |  | `FormerMeetingNotesResponse` |  |
| DELETE | `/api/meeting-notes/former/:id` | owner |  | `FormerMeetingDeleteResponse` |  |
| GET | `/api/members` | officer | query `MembersQuery` | `MembersResponse` |  |
| GET | `/api/members/:id` | officer |  | `MemberDetailResponse` |  |
| PATCH | `/api/members/:id` | `edit_officers` | `MemberUpdateRequest` | `MemberUpdateResponse` |  |
| POST | `/api/members/:id/delete` | `edit_officers` | `MemberDeleteRequest` | `MemberDeletedResponse` | for a member with an officer account, also `deactivate_accounts` |
| GET | `/api/members/:id/delete-preview` | `edit_officers` |  | `MemberDeletePreviewResponse` | agents refused |
| PUT | `/api/members/:id/former-officer` | `edit_officers` |  | `MemberFormerResponse` | browser only |
| DELETE | `/api/members/:id/former-officer` | `edit_officers` |  | `MemberFormerResponse` | browser only |
| POST | `/api/members/:id/merge` | `edit_officers` | `MemberMergeRequest` | `MemberMergedResponse` | for a member with an officer account, also `deactivate_accounts` |
| GET | `/api/members/:id/merge/found` | `admin` |  | `MemberMergeFound` | browser only; also `edit_officers` |
| POST | `/api/members/:id/merge/look-again` | `admin` |  | `MemberMergeLookResponse` | browser only; also `edit_officers`, and `deactivate_accounts` for a member with an officer account |
| POST | `/api/members/:id/merge/preview` | `edit_officers` | `MemberMergePreviewRequest` | `MemberMergePreview` | browser only |
| GET | `/api/members/:id/merge/undo` | `edit_officers` |  | `MemberMergeUndoPreview` | browser only |
| POST | `/api/members/:id/merge/undo` | `edit_officers` | `MemberMergeUndoRequest` | `MemberMergeUndoneResponse` | for a member with an officer account, also `deactivate_accounts` |
| PUT | `/api/members/:id/potential-alum` | `admin` | `MemberAlumRequest` | `MemberAlumResponse` |  |
| DELETE | `/api/members/:id/potential-alum` | `admin` |  | `MemberAlumResponse` |  |
| POST | `/api/members/:id/remove` | `edit_officers` | `MemberRemoveRequest` | `MemberRemovedResponse` | for a member with an officer account, also `deactivate_accounts` |
| POST | `/api/members/:id/restore` | `edit_officers` | `MemberRestoreRequest` | `MemberRestoredResponse` | for a member with an officer account, also `deactivate_accounts` |
| GET | `/api/members/export` | `edit_officers` | query `MembersExportQuery` | csv |  |
| GET | `/api/officers` | officer |  | `OfficersResponse` |  |
| GET | `/api/officers/:id` | officer |  | `OfficerResponse` |  |
| PATCH | `/api/officers/:id` | `edit_officers` | `OfficerUpdateRequest` | `OfficerResponse` | an owner target needs an owner |
| GET | `/api/officers/:id/activity` | officer |  | `OfficerActivityResponse` |  |
| POST | `/api/officers/:id/make-former` | `edit_officers` | `OfficerMakeFormerRequest` | `OfficerResponse` | also `deactivate_accounts`; an owner target needs an owner; browser only |
| POST | `/api/officers/:id/make-officer` | `edit_officers` | `OfficerMakeAgainRequest` | `OfficerResponse` | also `deactivate_accounts`; browser only |
| POST | `/api/org-setup/complete` | `manage_connections` |  | `OrgSetupCompleteResponse` |  |
| GET | `/api/org-setup/progress` | `manage_connections` |  | `OrgSetupProgress` |  |
| PUT | `/api/org-setup/progress` | `manage_connections` | `OrgSetupProgressPut` | `OrgSetupProgress` | `done` needs an owner |
| GET | `/api/org-setup/sign-in-email` | `manage_connections` |  | `SignInEmailResponse` |  |
| PUT | `/api/org-setup/sign-in-email` | owner | `SignInEmailPutRequest` | `SignInEmailResponse` |  |
| GET | `/api/orgcal/calendars` | officer |  | `OrgCalendarsResponse` | a `calendar:read` or `calendar:write` token also works |
| GET | `/api/orgcal/events` | officer | query `OrgEventsQuery` | `OrgEventsResponse` | a `calendar:read` or `calendar:write` token also works |
| POST | `/api/orgcal/events` | officer | `OrgEventWriteRequest` | `OrgEventResponse` | a `calendar:write` token also works |
| PATCH | `/api/orgcal/events/:id` | officer | `OrgEventPatchRequest` | `OrgEventResponse` | a `calendar:write` token also works |
| DELETE | `/api/orgcal/events/:id` | officer |  | `OkResponse` | a `calendar:write` token also works |
| POST | `/api/orgcal/events/:id/rsvp` | officer | `OrgRSVPRequest` | `OkResponse` | invited officers, browser only |
| GET | `/api/overview` | officer |  | `OverviewResponse` |  |
| GET | `/api/people/:id` | officer |  | `PersonProfile` | a removed member needs `edit_officers` or `admin`, and refuses agents |
| GET | `/api/people/duplicates` | officer | query `DuplicatesQuery` | `DuplicatesResponse` | browser only |
| POST | `/api/people/duplicates/dismiss` | `edit_officers` | `DuplicateDismissRequest` | `DuplicateDismissedResponse` | browser only; owner for an owner's account |
| POST | `/api/people/duplicates/undo` | `edit_officers` | `DuplicateUndoRequest` | `OkResponse` | browser only; owner for an owner's account |
| POST | `/api/people/holds/:id` | officer | `EventHoldDecision` | `CsvImportResponse` |  |
| POST | `/api/people/merges/:id/undo` | `edit_officers` |  | `MergeUndoneResponse` | agents refused |
| GET | `/api/people/officer-links` | `edit_officers` |  | `OfficerLinksResponse` | browser only |
| POST | `/api/people/officer-links` | `edit_officers` | `OfficerLinkRequest` | `OfficerLinkedResponse` | browser only; owner for an owner's account |
| GET | `/api/people/officer-links/current` | `edit_officers` | query `CurrentOfficerLinkQuery` | `CurrentOfficerLink` | browser only; owner for an owner's account |
| GET | `/api/people/officer-links/preview` | `edit_officers` | query `OfficerLinkQuery` | `OfficerLinkPreview` | browser only; owner for an owner's account |
| POST | `/api/people/officer-links/unlink` | `edit_officers` | `OfficerUnlinkRequest` | `OkResponse` | browser only; owner for an owner's account |
| GET | `/api/people/reviews` | officer |  | `PeopleReviewsResponse` |  |
| POST | `/api/people/reviews/:id` | officer | `MatchReviewDecision` | `OkResponse` | `confirm` needs `edit_officers` |
| GET | `/api/portal/builder` | portal:builder | query `ActivityHistoryQuery` | `PortalBuilderResponse` |  |
| POST | `/api/portal/builder/activity` | portal:builder | `PortalBuilderActivityBody` | `BuildspaceEntryResponse` |  |
| POST | `/api/portal/builder/onboarding` | portal:builder | `PortalOnboardingBody` | `LaunchpadOk` |  |
| PATCH | `/api/portal/builder/profile` | portal:builder | `PortalProfileBody` | `{ me }` |  |
| PATCH | `/api/portal/builder/project` | portal:builder | `PortalProjectPatch` | `{ project }` |  |
| GET | `/api/portal/invite` | public | query `PortalInviteQuery` | `PortalInvitePreview` |  |
| POST | `/api/portal/logout` | portal |  | `LaunchpadOk` |  |
| GET | `/api/portal/me` | portal |  | `PortalMe` |  |
| GET | `/api/portal/mentor` | portal:mentor | query `ActivityHistoryQuery` | `PortalMentorResponse` |  |
| POST | `/api/portal/mentor/activity` | portal:mentor | `PortalMentorActivityBody` | `BuildspaceEntryResponse` |  |
| GET | `/api/program-tracks` | officer |  | `ProgramTracksResponse` |  |
| POST | `/api/program-tracks` | `organization_settings` | `ProgramTrackCreateRequest` | `{ track }` |  |
| PATCH | `/api/program-tracks/:id` | `organization_settings` | `ProgramTrackPatchRequest` | `{ track }` |  |
| GET | `/api/programs` | officer |  | `ProgramsResponse` |  |
| POST | `/api/programs` | officer | `ProgramWriteRequest` | `ProgramResponse` |  |
| PATCH | `/api/programs/:id` | officer | `ProgramPatchRequest` | `ProgramResponse` |  |
| DELETE | `/api/programs/:id` | officer |  | `OkResponse` |  |
| POST | `/api/programs/:id/exceptions` | officer | `ProgramExceptionWriteRequest` | `ProgramResponse` |  |
| DELETE | `/api/programs/:id/exceptions` | officer | query `{ onDate }` | `ProgramResponse` |  |
| GET | `/api/requests` | officer | query `PurchaseRequestsListQuery` | `PurchaseRequestsListResponse` |  |
| POST | `/api/requests` | officer | `PurchaseRequestCreateRequest` | `PurchaseRequestResponse` |  |
| GET | `/api/requests/:id` | officer |  | `PurchaseRequestResponse` |  |
| PATCH | `/api/requests/:id` | officer | `PurchaseRequestUpdateRequest` | `PurchaseRequestResponse` | requester, while a draft |
| DELETE | `/api/requests/:id` | officer |  | `OkResponse` | requester, while a draft |
| POST | `/api/requests/:id/approve` | `approve_purchases` | `PurchaseDecisionRequest` | `PurchaseRequestResponse` |  |
| POST | `/api/requests/:id/attachments` | officer | multipart | `AttachmentUploadResponse` | requester or `approve_purchases` |
| POST | `/api/requests/:id/deny` | `approve_purchases` | `PurchaseDenyRequest` | `PurchaseRequestResponse` |  |
| POST | `/api/requests/:id/submit` | officer |  | `PurchaseRequestResponse` | requester only |
| POST | `/api/requests/:id/transition` | `approve_purchases` | `PurchaseTransitionRequest` | `PurchaseRequestResponse` |  |
| GET | `/api/search` | officer | query `SearchQuery` | `SearchResponse` |  |
| GET | `/api/settings/backups` | `manage_connections` |  | `BackupSettings` |  |
| PUT | `/api/settings/backups` | `manage_connections` | `BackupSettingsPut` | `BackupSettings` |  |
| GET | `/api/settings/bots` | `audit_log_and_tokens` |  | `SettingsBotsResponse` |  |
| GET | `/api/settings/connections` | owner |  | `ConnectionsResponse` |  |
| PUT | `/api/settings/connections/:name` | owner | `ConnectionPutBody` | `ConnectionSaved` |  |
| DELETE | `/api/settings/connections/:name` | owner | query `ConnectionDeleteQuery` | `ConnectionCleared` |  |
| POST | `/api/settings/connections/:name/test` | owner | `ConnectionTestBody` | `ConnectionTest` |  |
| GET | `/api/settings/discord-bot` | owner |  | `DiscordBotSettings` |  |
| PUT | `/api/settings/discord-bot` | owner | `DiscordBotSettingsPut` | `DiscordBotSettings` |  |
| GET | `/api/settings/discord-messages` | `manage_connections` |  | `DiscordMessagesResponse` |  |
| PUT | `/api/settings/discord-messages` | `manage_connections` | `DiscordMessagesPut` | `DiscordMessagesResponse` |  |
| POST | `/api/settings/discord-messages/:id/test` | `manage_connections` |  | `ConnectionTest` |  |
| DELETE | `/api/settings/drive` | `manage_connections` |  | `DriveStatus` |  |
| GET | `/api/settings/drive/connect` | `manage_connections` |  | redirect |  |
| PUT | `/api/settings/drive/root` | `manage_connections` | `DriveRootRequest` | `DriveStatus` |  |
| GET | `/api/settings/drive/status` | `manage_connections` | query `DriveStatusQuery` | `DriveStatus` |  |
| GET | `/api/settings/luma` | `manage_connections` |  | `LumaSettingsResponse` |  |
| PUT | `/api/settings/luma` | `manage_connections` | `LumaSettingsPut` | `LumaSettingsResponse` |  |
| PUT | `/api/settings/luma/key` | owner | `LumaKeyPut` | `LumaSettingsResponse` |  |
| DELETE | `/api/settings/luma/key` | owner |  | `LumaSettingsResponse` |  |
| POST | `/api/settings/luma/test` | `manage_connections` |  | `ConnectionTest` |  |
| POST | `/api/settings/luma/webhook` | `manage_connections` |  | `LumaSettingsResponse` |  |
| GET | `/api/settings/officer-calendars` | `manage_connections` |  | `OfficerCalendarsResponse` |  |
| POST | `/api/settings/officer-calendars/:id/repair` | `manage_connections` |  | `OkResponse` |  |
| DELETE | `/api/settings/org-google` | `manage_connections` |  | `OrgGoogleStatus` |  |
| GET | `/api/settings/org-google/connect` | `manage_connections` |  | redirect |  |
| GET | `/api/settings/org-google/status` | `manage_connections` |  | `OrgGoogleStatus` |  |
| GET | `/api/setup/status` | `manage_connections` |  | `SetupStatus` |  |
| GET | `/api/subteams` | officer |  | `TeamsResponse` |  |
| POST | `/api/subteams` | `manage_teams` | `TeamWriteRequest` | `TeamResponse` | answers 201 |
| PATCH | `/api/subteams/:id` | `manage_teams` | `TeamUpdateRequest` | `TeamResponse` |  |
| DELETE | `/api/subteams/:id` | `manage_teams` | query `TeamDeleteQuery` | `OkResponse` | answers 204, no body |
| PUT | `/api/subteams/:id/permissions/:permission` | `admin` |  | `{ permissions }` | also needs the permission itself |
| DELETE | `/api/subteams/:id/permissions/:permission` | `admin` |  | `OkResponse` | also needs the permission itself; answers 204, no body |
| GET | `/auth/callback` | public |  | redirect |  |
| GET | `/auth/drive-google/callback` | `manage_connections` |  | redirect |  |
| GET | `/auth/login` | public |  | redirect |  |
| POST | `/auth/logout` | public; ends the session if there is one |  | redirect |  |
| GET | `/auth/org-google/callback` | `manage_connections` |  | redirect |  |

<!-- endpoints:end -->

Routes outside the contract:

| Route | Who | What |
| --- | --- | --- |
| `GET`, `POST /api/live` | officers' browser sessions | [Live typing](live-typing.md#live-typing); 404 with `LIVE_TYPING=off` |
| `POST /api/hooks/google-calendar` | Google push channel token | 204; [calendar updates](org-calendar.md) |
| `POST /api/hooks/luma` | Luma signature | `{result}`; [Luma](integrations.md#luma) |
| `/mcp`, `/oauth/*`, `/.well-known/oauth-*` | see the guide | [MCP agents](mcp.md) |
| `GET /robots.txt` | public | text |
| `GET /auth/dev` | dev builds only | A confirmation page that posts the form. Query: `as`, `user`, `discord`, `launchpad`, `next`, `key`; the two reset fields are not carried over |
| `POST /auth/dev` | dev builds only, same origin | The [developer sign-in](#developer-sign-in) form; redirects (303) |
| `GET /auth/dev/info` | dev builds only | `DevInfoResponse`; query `key` |

### Developer sign-in

Only in binaries built with the `dev` tag and with `DEV_AUTH=1`; without them the routes answer like any
unknown page. While `DEV_AUTH_KEY` is set, `GET` and `POST /auth/dev` do the same for a missing or wrong
`key`, but `GET /auth/dev/info` answers 200 with `keyRequired: true` and `authorized: false`. Setup is in
[Development](development.md#developer-mode-on-a-test-deployment). The form of `POST /auth/dev` takes `key`,
`next` and one of:

- `as=officer` or `as=coordinator` for a seeded officer, or `user=<id>` for any active officer who isn't an
  owner. `onboarding=reset` with these replays that person's onboarding.
- `as=builder` or `as=mentor`, with an optional `user=<account id>`: a portal session.
- `discord=<id>`: the normal account lookup and invite acceptance, never an owner. With `launchpad=<token>`
  it accepts that Launchpad invite. With `group=<token>` it joins through that
  [group invite](#group-invites), which still needs the request's verified Access email.
- `as=owner`: refused (403) when `DEV_AUTH_KEY` is set, so it works only on a local server. `orgsetup=reset`
  with it starts organization setup again and **clears the organization's name**.

## Search

`GET /api/search?q=<text>&limit=<1..50, default 20>` matches `q` (trimmed, 1–100 characters)
case-insensitively as a literal substring:

| Kind | Who sees it | Matched on | `title` / `subtitle` | `href` |
| --- | --- | --- | --- | --- |
| `event` | all officers | name, location, Luma id | name / `<date in the viewer's time zone> · <location>` (`Tentative <from> – <to>` without a date) | `/events?id=<id>` |
| `request` | all officers; other officers' drafts only with `approve_purchases` | number, title, vendor | title / `<number> · <vendor> · <status>` | `/finance?id=<id>` |
| `contact` | all officers | name, organization, role, email, topics | name / `<org> · <role> · <type names>` | `/contacts?person=<id>` |
| `meeting` | who may read the [meeting notes](meeting-notes.md); never an agent | title, summary, items | title / `<date>`, with `Draft` or `Private` | `/meeting-notes?id=<id>` |
| `user` | `edit_officers` or `deactivate_accounts` | name, email, title | name / `<title> · <email>` | `/officers?person=<id>` |
| `account` | `approve_purchases` | code, name | `<code> <name>` / account type | `/finance?tab=reports&report=trial-balance` |

Results come best match first (the primary field starts with the query, then contains it, then another field
matches), ties by kind and recency, cut to `limit`. No match is `{ "results": [] }`. A missing or blank `q`,
or a `limit` outside 1–50, is a 400.

## Purchase requests

- **Reading.** Every officer can read every submitted request. A draft is only for its requester and
  `approve_purchases`; for others it is a 404 and is left out of lists and `counts`.
- **Editing.** Only the requester edits, deletes or submits a request, and only while it is a draft (409
  after).
- **Status moves.** `Decide` in `server/internal/purchases/decide.go` says who may make each move, for the
  buttons and the API alike. A move the lifecycle doesn't have is 409 `invalid_transition`.
  `PurchaseRequestDetail.allowedTransitions` and `canEdit` tell the UI which buttons to show. `totalCents`
  is always computed by the server.
- **No self-approval or self-payout.** Whatever their permissions, nobody approves, settles (`fulfilled`,
  `reimbursed`) or closes their own request (403). The same holds for the purchasing agent: a token never
  sees or claims (409) a job for a request its creator filed, and a completion that arrives anyway is held
  (`job.held_for_review`, 409) for another approver.
- **Requests filed by a service token.** Requester and approver stay separate here too: whoever created a token
  that created or submitted a request can deny or cancel it, but not approve it, send it back to approved,
  settle or close it (403), and nor can a purchasing agent's token they created. Any other approver can. This
  stays after the token is revoked. `otherApproverNeeded` tells the UI to say so. If nobody else can,
  someone with **Admin** gives another officer **Approve purchases** in **Settings** → **Teams**.
- **Settlement: the actual amount replaces the estimate.** While a request is `approved` or `fulfilling`,
  `totalCents` counts as *committed* in budget figures, but not in those of a fiscal year that has not
  started. Settling (`POST /api/requests/:id/transition` or the agent's `/complete`) requires
  `actualTotalCents`, at most 100000000000. The backend stores it, posts the journal entry for it and
  releases the commitment. A $100.00 request bought for $95.00 ends as $95.00 spent and $0 committed.
  `attachmentIds` links files already uploaded to the request; its other receipts are linked too.
- **Settlement ceiling.** A holder of `approve_purchases` may record at most the estimate plus the [agent
  tolerance](integrations.md#agent-settlement-tolerance). More is 409 `over_tolerance`, and an owner settles
  it. `maxSettlementCents` carries the viewer's ceiling (null when they cannot settle, or for an owner).
- **Approve** queues a `fulfillment_jobs` row for club purchases. Submit, approve, deny and fulfilled notify
  on Discord.
- **Bought by hand.** An approver may move `approved → fulfilling` without the agent claiming the job, then
  settles it. The job stays queued but hidden from agents (`GET /api/agent/jobs` lists a job only while its
  request is `approved`) until the request is sent back, cancelled or fulfilled.
- **Back to approved.** A holder of `approve_purchases` other than the requester can send a `fulfilling`
  request back with `{"to":"approved"}`. Its queued, held or claimed job is cancelled and never re-queued,
  so nothing is bought twice: an approver buys it by hand, or cancels it. From any other status this is 409;
  decisions use `/approve`.
- **Agent jobs.** A failed job re-queues until its third attempt, then waits for an approver. A settlement
  over the ceiling moves the job to `held`: the agent can't retry it, `settlementHold` on the request
  carries both amounts until an owner settles it, and a notification goes out.
- **Receipts** are PDF, PNG, JPEG, WebP or HEIC up to 10 MB, with the magic bytes of their declared type.
  `GET /api/attachments/:id` streams the bytes to the uploader, the requester and `approve_purchases`; for
  others `attachments[].url` is null. No Drive link is ever returned. A draft the caller can't open is not
  found (404). An upload answers 503 `not_configured` without a connected Drive account or after its access
  was revoked, and 507 `storage_quota` when Drive is full or still busy after retries.
- Request numbers (`<FY>-<NNNN>`) come from a counter per fiscal year, so deleting a draft never frees its
  number.

### Purchase deadlines

`neededBy` is an optional date (`YYYY-MM-DD`), the last day the purchase is useful.

- "Today" is the date in the officer's effective time zone. An earlier date on create, or a changed date in an
  edit, is 400 on `neededBy`. An unchanged date that has passed may stay, so a late draft can still be edited.
- Only the requester changes it, while the request is a draft: 404 for a draft you can't open, 403 for someone
  else's request, 409 after submission. `null` clears it. The change is in the `request.updated` audit entry.
- `GET /api/requests?sort=deadline` lists only requests with a date, soonest first, with a `YYYY-MM-DD|id`
  cursor.
- The [Home calendar](calendar-widget.md#the-feed) shows them as `purchase-deadlines`.

## Finance

- **Reports.** `:report` is one of `FINANCE_REPORTS` (`src/core/constants.ts`). Officers may read
  `budget-vs-actual` and `fund-balances` (`OFFICER_FINANCE_REPORTS`); the others need `approve_purchases`.
  Every report supports `?format=csv`, with metadata, section names and integer cents.
- With `fundId`, `totals` in the summary and in `budget-vs-actual` hold that fund's own budget lines and all
  its spending. All-funds budget lines stay outside them, with every fund's figures: in the summary's
  `allFunds`, and as the report's last rows (`fund` null, "All funds" in the CSV).
- **`form-990`** groups accounts by Part VIII/IX line. `totals.partVIIILine12Cents` and
  `totals.partIXLine25` sum the mapped lines; `line1gNoncashCents` is the memo for in-kind and stock
  contributions, already inside lines 1a–1f; amounts in `unmappedAccounts` are **not** in the totals.
- Opening balances (`source = 'opening_balance'`) count toward net assets at the start of the year whatever
  their date, so revenue − expenses + releases = change in unrestricted net assets, and revenue − releases =
  change in restricted net assets.
- Net expense and release fields are signed, for corrections and refunds. `releasesCents` in fund balances
  is informational: it is not subtracted again from the combined roll-forward.
- A restricted-fund settlement posts its expense, without donor restriction, plus a restriction release in
  one step. Grant attribution stays on the original fund.
- `reimbursed → closed` records the payment (debit payable, credit checking): close only after confirming
  the officer was paid.
- **Budgets.** `GET` returns a `version` of the year's lines. `PUT` replaces the whole year and must send it
  back, so start from a `GET` without `fundId`. 400 without a `version`, 409 when the budget has changed
  since; nothing is saved either way.
- **Fiscal periods.** `POST` creates the 12 months of a fiscal year that has none (409 otherwise). Closing
  moves open → closed or locked, or closed → locked; nothing reopens (409). A period whose `endDate` is
  today or later (Pacific) can't be closed. Journal entries are dated by the Pacific calendar day.

More in [Accounting](accounting.md).

## Design requests

Every officer sees the whole board, creates requests and comments. Designers are the active people on a team
with **Handles design requests** (`handles_design`); without such a team there are none.
`DesignRequestDetail.permissions` tells the UI what the viewer may do. The list pages its delivered cards.

- **Assign and move.** Designers assign any designer and move cards between New, Accepted, In progress and
  In review. Moving an unassigned card past New assigns the designer who moved it, and a card must be back
  in New before a designer unassigns it (409). Owners can move unassigned work and assign or unassign at any
  stage, but only assign designers (400).
- **Approval.** Only the requester approves, with `POST /approve` while the card is In review. The requester
  can also send it back (`move` to `in-progress`). An owner may deliver it with `stage: "delivered"` and
  `confirmDeliveryOverride: true`: audited as `design_request.delivery_overridden`, with no approval
  recorded.
- **Reopening.** Designers and owners can move a delivered card to any earlier stage. The requester who
  approved it can take that back to In review. Either clears the approval.
- **Edit and delete.** The requester or an owner edits the fields until delivery (409 after). The requester
  deletes while the card is New, an owner any time. Deleting removes local files and trashes Drive copies;
  the audit row lists the files and comments removed.
- **Files.** `reference` from the requester or the design side until delivery; `review` from the design side
  while open; `delivered` from the design side at any stage (owners count as the design side). Same types,
  sizes and storage answers as receipts. Every officer can download them.
- A call that changes nothing answers with the current request and writes no audit row, but is still
  permission-checked.
- **From an event.** `GET /api/events/:id/design-request-draft` proposes a request due a week before the
  event, never before today, or without a date for a past event. `POST /api/events/:id/design-requests`
  creates it; any field sent overrides the draft, and the event link is fixed.
- **Design need.** `designNeed` on an event is `unknown` (treated as needed), `needed` or `not_needed`.
  Setting `not_needed` needs `handles_design` or being the event's host (403), here and in event create and
  PATCH; re-sending the stored value is always allowed. `upcomingEvents` on the board lists draft and
  published events in the next six weeks with an `indicator`: `requested` while a linked request is open,
  `done` once all are delivered, otherwise `not-needed` or `needs-design`.

## Events

Every officer can create, edit and delete events and set the cover.

- **Two texts**, both Markdown. `description` is the officers' internal **notes** (20,000 characters): it never goes to
  Luma, and service tokens don't get it from `/api/orgcal/events`. `lumaDescription` is the **public** text on Luma (5,000
  characters), sent only on Luma Plus: `null` when nobody ever wrote one, `""` when it was cleared.
- **A newer text isn't overwritten.** Send the text yours was made from as `descriptionWas` or `lumaDescriptionWas`.
  When the event holds another by now, the answer is 409 `conflict` with `details.fieldErrors`, and nothing is saved.
  Without it, the text is replaced.

- **Status** is `draft`, `published`, `completed` or `cancelled`. New events are drafts; a Luma import or
  ingest creates published ones, and importing a guest list for a draft publishes it
  (`reason: luma_import`); a dry run or a reflections file doesn't. A sparse guest import keeps the fields
  it leaves out.
- **Metrics** (`eventCounts` in `server/internal/api/dto.go`): `checkInRate` = checked in ÷ registered.
  `reflectionRate` = `matchedReflections` ÷ checked in, where a reflection matches when its email, trimmed
  and lower-cased, is a checked-in guest's or another address that guest registered with. One guest's
  answers from two addresses count once. The rest are in `unmatchedReflections`: a data problem to show,
  such as a missed scan.
- **Date or range.** An event has `startsAt`, or `tentativeFrom` and `tentativeTo` (both included). Setting
  the date ends the range, also when it comes from Luma. To go back, send `startsAt: null` with the range
  (400 without it).
- **Reading a tentative event.** Lists, lookups and contacts return `startsAt: ""` plus the range; officer
  activity has `at: ""` and status `tentative`. It sorts at `tentativeFrom`, counts as upcoming until its
  last day ends when published, and is left out of the calendar feed and time-based stats.
- **Hosts and lead.** `hostTeamIds` (≤ 20) and `hostOfficerIds` (≤ 50) replace the host teams and officers.
  `hostUserId` is the lead: the caller by default, always a host, and never cleared (400). Once an event has
  one, only that lead or `organization_settings` can change it (403). A new event needs a host team, and a
  `PATCH` can't clear them. `hostSubteamId` is the first host team; `hostTeamIds` wins when both are sent.
- **Events without a lead or team** exist from imports and old data. A `PATCH` of only `status` goes
  through; any other answers 400 on `hostUserId`, then `hostTeamIds`, unless the body picks them.
- **Inactive hosts.** The current lead can be re-sent after deactivation; picking another inactive one is
  refused (400). A host whose account is off and who is no current member is named "A former officer", here
  and on the Design board; their id stays, so saving the event keeps them.
- **Luma.** `lumaPlan` in `GET /api/lookups` is the plan in force. `noLuma: true` opts an event out. On Luma
  Free a new event otherwise needs `lumaUrl` (400); on Luma Plus an event already on Luma refuses another
  (400). The Luma routes answer 409 when the plan does not include them, and 429 for a second refresh within
  a minute. In the `luma` block, `registered` is the approved guests, checked in or not, `unavailable` means
  the last read failed and the figures are the last good ones, and `guestsError` that only the guest list
  failed. See [Luma](integrations.md#luma).
- **`lumaUrl`** must be `https://` on `lu.ma`, `www.lu.ma`, `luma.com` or `www.luma.com`, with the path
  `/<slug>` or `/event/evt-<id>`. Luma's own pages, ports, userinfo and backslashes are refused (400). It is
  stored as `https://lu.ma/…` without query or fragment. One page belongs to one event (409, ignoring case).
  Linking imports nobody, and an import for `evt-…` updates the event linked to that page instead of
  creating another.
- **Cover.** JPG, PNG or WebP up to 5 MB, kept in the database. `coverUrl` changes with the cover. Luma Plus
  gets it with the next push; when that fails, `syncError` says why and the rest of the event is still sent.
  Luma's API can't remove a cover: one removed here stays there until it is changed in Luma.
- **Delete** takes guests, reflections and the cover along. 409 while purchase requests point at the event,
  until they are moved. The Luma event must be removed in Luma.
- **Notion.** `notion.placeholder` is `true`: the link is a [stub](integrations.md).

## Officers, invites and sign-in

What a person may do, ownership and owner recovery are in [Roles and permissions](roles-and-permissions.md).
`role` is refused (400) on `/api/admin/users`. Acting on an owner needs an owner.

- **Owners.** Adding or removing twice is safe. Removing or deactivating the last owner is 409.
  `POST /api/admin/owners/transfer {toUserId}` makes the active target an owner before the caller loses the
  flag, in one transaction, and returns `{users: [target, caller]}`. To yourself or to an inactive target is
  400, to a missing one 404. Sessions are kept.
- **Deactivating** ends the person's sessions, revokes their service tokens, disconnects their agents and
  removes their owner flag.
- **Service tokens** are shown once by `POST /api/admin/tokens`; only a SHA-256 hash is stored. A token acts
  with its creator's authority, read on every call: see [Service
  tokens](integrations.md#service-tokens-and-purchasing-agents). `/api/agent/dobby/*` also takes the officer it
  is for and, on a write, an `Idempotency-Key`: see [Dobby](integrations.md#dobby).
- **Agents.** `/api/admin/agents` lists and revokes every user's live [MCP](mcp.md) connections;
  `/api/me/agents` only the caller's own.
- **Audit log.** `GET /api/admin/audit` takes one `entityType`, or several separated by commas.

### Invites

`POST /api/invites` takes `{name, discordId, schoolEmail, subteamIds, method}` with `method` `dm`, `link`
(default) or `both`. It returns the invite, a one-time `token`, the `link` (`/login?invite=<token>`),
`reinvited` and `dm: {status, sentAt, message}`, where `status` is `sent`, `failed`, `not_configured` or
`skipped`. The link always comes back, so a failed DM falls back to copying it. Only the token's SHA-256 is
stored. Invites expire after 7 days. DMs need `DISCORD_BOT_TOKEN`, and the bot must share a server with the
invitee.

- A Discord ID that already has an account is 409.
- A Discord ID with a pending invite is **re-invited**: same id, new token and expiry; the old link stops
  working. Emails, the flag and teams left out keep the invite's; a first invite without teams is a 400.
- `GET` lists the newest 200, with `status` `pending`, `expired`, `accepted` or `onboarded`. `DELETE`
  revokes a pending one (409 once accepted).
- `PATCH` fixes an invite that is not yet onboarded (409 after) and keeps its link. An accepted one also
  needs `edit_officers`, or an owner when the account is one, and the change reaches the account.
- `POST /api/admin/users` adds an account directly and records an accepted invite, so the person goes
  through the same setup. 409 while the Discord ID has a pending invite. Over an expired one, it removes
  that invite and keeps its emails unless the request sets `schoolEmail`.

**Accepting.** Signing in with Discord on a pending, unexpired invite creates the officer and goes to
`/onboarding`. A sign-in started from an invite link must carry the current token; signing in directly with
the invited account works without it. Without an invite the answer is `not_allowlisted`; from a dead link it
is `/onboarding?unavailable=1`, with no details.

**Setup gate.** Until an invited or added person finishes onboarding, every API call answers 403
`onboarding_required` except `/api/me` and `/api/me/*`, `/api/portal/*`, `/api/health`, and `GET` of
`/api/club/settings` and the welcome pictures. Accounts without an invite record are never gated.

**Signing out.** `POST /auth/logout` accepts a form field `next=/login?invite=<token>` or
`next=/join?invite=<token>`; any other value goes to `/login`. When the session cannot be deleted, the answer is a 500 and the cookie stays.

### Group invites

One link lets up to 50 named people become officers with the same teams. `POST /api/invite-groups` takes
`{people: [{name, email}], subteamIds, expiresInDays}` (1, 3, 7, 14 or 30) or `expiresAt` instead (at most 30
days from now), and answers the `group`, its `link` (`/join?invite=<token>`), who was `skipped` and why, and
what the added people wait for in Cloudflare (`access`). When everybody is skipped, `group` is null and there is
no link. Everything here needs `invite_officers` in the browser. Agents and service tokens are refused.

- **What it needs.** [Cloudflare Access verification](configuration.md), an email it verified on the
  caller's own request, and the [token sealing key](configuration.md#token-sealing-key). Without them the list
  answers `available: false` with `missing`, and creating a group or adding people is 409 `not_configured`.
- **The link** stays the same until the group ends. `GET /api/invite-groups/:id/link` shows it again. The
  token is looked up by its SHA-256 and kept encrypted for copying; the copy is erased when the group ends. It is
  never in the audit log, a log, an error, search, an export or a live event.
- **Skipped:** an active officer, an account that is off (`former_officer` only for `edit_officers`), a member
  marked as a former officer without an account (`former_member`), someone with a pending invite, someone in
  another group or already in this one, and an email that is twice in the list. The others are added. An account
  is found by any of its emails, the old contact `email` included, and a marked member by any email on their record
  in the directory's copy. `POST /api/invites` still invites a marked member.
- **While it is open:** `POST …/people` adds people, `PATCH …/people/:personId` fixes a name or email, `DELETE`
  removes someone who hasn't joined (409 once they have), `PATCH /api/invite-groups/:id` changes the end, and
  `DELETE` turns the link off.
- **Teams.** Creating, adding, fixing and extending need every permission the group's teams have at that moment.
  Removing someone and turning the link off don't.
- **The end.** When the time is over or the link is turned off, everyone who hasn't joined is deleted, and their
  emails leave the Access group. Officers who joined keep their accounts. An ended group is listed for 7 days with
  who joined and `neverJoined`. Audit entries about people of a group, the Access sync's included, therefore have
  only ids and counts, never a name or email; whoever joined is named as any officer.

**Joining.** The link leads through Cloudflare Access, then `/join`, then Discord (`/auth/login?group=<token>`).
The email comes only from the verified Access assertion of the request that comes back from Discord, also in
`report` mode, where an assertion that doesn't verify counts for nothing. It has to be waiting in that group. The
Discord account can be any without an officer account. The new officer gets the listed name, that school email and
the group's teams, with an accepted invite, so the setup gate applies. Everything is checked in the transaction
that makes the account, so an email joins once.

- A wrong, expired or turned-off link and an unlisted email all go to `/join?error=unavailable`, and
  `GET /api/join?token=` answers `valid: false` for each. It names nobody but the caller's own verified email.
- A Discord account that is an officer signs in as always and uses nobody's place. A deactivated one is refused
  as always.
- A Discord account with its own unexpired invite goes to `/join?error=own_invite`: its teams may differ, so the
  person uses that invite or another account. No place is used.
- As with a single invite, people can still join when a team got more permissions since, or when whoever invited
  them left or lost the permission. A deleted team is replaced as for invites. With no team left nobody can join.

### Onboarding and profiles

- `/api/me` carries `onboarding` (the step to resume, name, `subteams`, `hasProfile`, `returning`,
  `startTerm`) or `null`. It is present until the person has finished the current version of the flow.
  `PUT /api/me/onboarding {step}` (1–5) saves where to resume. `/complete` needs a saved profile (409) and
  is idempotent.
- `PUT /api/me/profile` replaces the caller's profile. Required: `phone` (7–15 digits) and `birthday` as
  **MM-DD** (no year is collected). Null or omitted clears the other fields, except emails and teams. `team`
  is deprecated: the field stays, and a save that leaves it out keeps it.
- **Teams.** Owners choose their own. For everyone else they come from the invite, then the profile, and a
  different list is 403. With neither, the first save picks among teams whose permissions the person already
  holds. `subteamLocked` says whether they may change them.
- `startTerm` is filled in on the first save. Only `edit_officers` changes it, with
  `PATCH /api/officers/:id`.
- `GET /api/officers` lists active officers; `edit_officers` also sees accounts that are off and `phone`,
  which is redacted from the audit log. Every officer sees the school and personal email of people with a
  profile. Birthday (month and day) is visible to every officer.
- `GET /api/officers/:id/activity` returns `stats` (`eventsHosted`, `openDesign`, `openPurchases`) and up to
  8 recent `items`. Drafts are never included. A former officer is a 404 for officers.

### Former officers

An officer always has a team, so taking the last one away makes them a **former officer**. That is a status of
its own, not only an account that is off: `Officer.former` says since when, who did it and which of the teams
they had still exist (for `edit_officers`, in the browser). An account that is only deactivated keeps its teams
and has no `former`.

- `POST /api/officers/:id/make-former {subteamIds, active, isOwner}` takes the person off every team, on an unfinished
  invite too, and turns the account off as deactivating does: sessions, agents, service tokens and ownership
  end. The body is what the caller saw; 409 when any of it changed since. It works without a
  profile and on an account that is already off. Nobody can do it to themselves, and the last owner is refused
  (409 both).
- `POST /api/officers/:id/make-officer {subteamIds}` turns the account on with the teams chosen now. The caller
  must hold the permissions of each (403), and the person needs a school email and a confirmed
  sign-in email (400) that is nobody else's (409). Ownership, agents and tokens don't come back.
- Both need `edit_officers` and `deactivate_accounts`, and an owner for an owner's account. Agents are refused.
- **Nothing else brings them back.** For a former officer, `active: true` on `/api/admin/users`, a change of
  teams on `/api/officers` or `/api/invites`, and a new invite are 409. The Undo of a member's removal
  from before leaves the account off and doesn't make them an owner again, also once they are an officer again;
  the member and their attendance do come back. The account's `state` is then `left_off`, `access.message` says
  so, and Undo answers its name in `accountsLeftOff`.
- **Recovery by the person who runs the server is the exception.** When no owner is left, the
  [bootstrap owner](roles-and-permissions.md#dashboard-ownership-and-recovery) comes back as an owner even if
  they were made a former officer. They have no team then: give them one on the Officers page.
- Who is a former officer is for `edit_officers`: `GET /api/admin/users` leaves `former` out for others, and the
  409 above only says that the account can't be turned on there. An invite and a removed member say only that
  the account is off.
- Design requests, purchases and event history stay theirs; nothing is reassigned. No Discord message is sent
  about the teams. Calendar invitations through a team, the person or everyone stop. One typed in as an email
  address stays: remove it from the meeting by hand.
- Deleting a team still moves its people to another team, and makes nobody a former officer.

**The mark on a member.** `PUT` and `DELETE /api/members/:id/former-officer` set and clear
`has_been_cseed_officer` on the member's record in Cloudflare D1. It is about the past: no account goes on or
off, and turning an account off doesn't set it.

- Both need `edit_officers`, in the browser. They are refused (409) for a member with an officer account that is
  on, for one who is removed, and while a removal, a merge or an undo of either isn't confirmed.
- D1 changes only if it still has the registration and the value the directory shows. The record is then read
  back, and the directory takes what D1 has. If that isn't what was asked, the answer is 409. When D1 refuses,
  or nobody knows whether it did it, the answer is 502.

**The list.** `formerPeople` in `GET /api/officers`, for `edit_officers` in the browser, has one line per person:
every account that is off, and every marked member. Accounts and members are put together by the
[rule for which member an officer is](#officers-and-their-member-records), and an account it can't place keeps its own line. Someone with an account
that is on is a current officer and isn't listed; neither is a removed member. `reason` says why the line is
there: `former`, `account_off` or `marked`. While an account is on, every member it
names counts as a current officer, here and for the mark: by its link, or by an address in any field of their
record, also when several records have that address and the rule gives the account to one of them or to none.

### Sign-in emails

`accessEmail` is where Cloudflare Access sends a person's sign-in code. **It is derived, never typed:** the
`schoolEmail`, or the `personalEmail` while `usePersonalEmail` is on. The server recomputes it in the same
transaction as any change to the three (`store/access_email.go`; a test fails if other code writes the
column). It is separate from `email` and `calendarEmail`.

- **Inputs** are `schoolEmail`, `personalEmail` and `usePersonalEmail`, on `/api/invites` and
  `/api/admin/users`. An `accessEmail` in a body is a 400. Emails are stored trimmed and lower-case.
- **Required.** A new invite or account needs a school email (400). It can't be emptied for an active person
  or open invite, and reactivating someone without one needs one in the same request. The personal email
  can't be emptied while the flag is on, nor the flag turned on without it.
- An invite's emails can change only before it is accepted (409 after); accepting copies them to the
  account.
- **Who may change it:** `edit_officers`, and only an owner for an owner. **Nobody but an owner changes
  their own**, through any route (403). When the server enforces Cloudflare Access verification
  (`CLOUDFLARE_ACCESS_MODE=enforce`; not in `report` mode), an owner's own new address must equal the email
  of the request's verified assertion (403).
- **In the own profile** the email that decides the sign-in address is locked, even when it is still empty:
  400 on that field. `GET /api/me/profile` returns
  `emails: {schoolEmail, personalEmail, signInUses, locked}`. The other email stays editable, but a school
  email is never removed.
- **One person per sign-in email.** An address that is another account's, a pending invite's (expired ones
  included until revoked) or that of someone waiting in a group invite is 409 and names them. Two people may share a school email while one of them signs
  in with a personal one. Aliases (`name+club@`) count as different addresses, as they do for Cloudflare.
- **Accounts without one** can exist, such as the bootstrap owner. When the server verifies Cloudflare
  Access (`enforce` or `report` mode), a signed-in browser request fills an empty sign-in email from the
  verified assertion (`access_email.captured`): the address becomes the school email when there is none, or
  confirms the school or personal email on record. Capture never changes an existing one and never takes an
  address someone else holds; it records a conflict instead. An email from a refused assertion, another
  header, a service token or an agent call is never used. Otherwise someone with `edit_officers` sets the
  school email; saving it unchanged confirms one the person typed.
- **Who sees it.** `AdminUser` and `Invite` carry the inputs and the result. `Officer` carries `accessEmail`
  and `signInUses` only for `edit_officers` in the browser. Officers and agents never get it, their own
  included, and search doesn't match it. The audit entries for accounts, invites and ownership hold it, for
  `audit_log_and_tokens`.
- `signInAttention` on `GET /api/officers` is for `approve_sign_in_changes` in the browser: active people
  with no sign-in email (`missing`), one nobody confirmed (`unconfirmed`), or an address that did not match
  (`conflict`, with `heldBy`, `heldByName` and `source`). A conflict is listed also for people who have a
  sign-in email, and stays until that person's emails or flag change.

### Cloudflare Access sync

With `CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE`, `CLOUDFLARE_ACCESS_SYNC_GROUP_ID` and `CLOUDFLARE_ACCOUNT_ID` set,
one worker (`internal/accesssync`) keeps the dashboard's own Access group in step with the database. Without
them it makes no Cloudflare call. Setup, safety rules and recovery steps are in [Cloudflare
setup](deploy/cloudflare.md).

- **Who is in the group:** the `accessEmail` of every active account and every pending, unexpired invite,
  and of everyone waiting in an open group invite. An invite's email therefore gives access before the person has signed in with Discord. When an email leaves,
  the worker ends its Cloudflare sessions if the token may. Launchpad accounts are never involved, and
  ownership, team and permission changes change nothing.
- **Order.** The dashboard change commits first. The worker plans, reads the group again just before
  writing, writes, reads it back, then records the result. A write is never repeated to fix a surprise: the
  sync pauses. A hand edit made while a write is in flight can be lost.
- **What it touches:** plain email rules in that one group, and only emails it recorded as added itself;
  every other rule and field goes back as received. It never removes an owner's email or an address an owner
  has had: those are listed as `kept` and come out only by hand. The exception is a former address that now
  belongs to someone who isn't an owner, or to an invite: it follows that person and can be removed with
  them. An address removed by hand in Cloudflare stays out (`removed_by_hand`) until `POST /restore`. One it
  has no record of is listed as `unrecorded` or `byHand` and never removed (the person is
  `unmanaged_in_group`): take it out in Cloudflare by hand, or an owner takes it over. The setup placeholder
  `nobody@officer-dashboard.invalid` stays in every write and is never listed. Without a current read of the
  group a state is `not_checked` or `waiting`.
- **Held for approval** (`held`, with each reason). Everything waits on the first pass for a group, when a
  pass would leave the group empty (the setup placeholder doesn't count) or the database has no active owner
  or account, and when one pass has more than 10 additions, more than 3 account removals, or account
  removals over a quarter of the dashboard-managed emails in the group (counted as at least four). Only
  account removals wait when they pass the same removal limits together with those of the last 24 hours,
  which then count on both sides of the quarter. Only removals wait when the group changed outside the
  dashboard. An account removal is the removal of an email that was added for an account, taken over, or
  recorded without a source, also when the person's address changed; an email added for an invite counts
  only once the invite is accepted. More in [Cloudflare
  setup](deploy/cloudflare.md#11-optional-let-the-dashboard-manage-officers).
- **Group invites.** Their additions wait (scope `group_adds`) when a pass has more than 10 of them, together
  with those added in the last 24 hours without an approval, across groups and inviters; everything else goes on.
  They never count toward the 10 additions of a pass or in the quarter of the emails, nor toward the 900 rules
  while they wait, so other additions and removals are held as without them. Only those already in the Access group
  take a place in the 900. Making a group, adding people or fixing an email
  approves the plan at once when the caller has `approve_sign_in_changes`, this is its only hold, and its changes
  are exactly the additions of that request. Someone who already waits, any other change or a hand edit leaves
  everything waiting (`access: held`).
- **`POST /approve`** names the plan's `fingerprint` (409 if it changed) and covers only that plan, until
  its write is verified: a failed write is retried without asking again, and a changed plan needs another
  approval. Going past 900 rules, or a preview on a group named `Officers` or `Launchpad` or with rules that
  aren't plain emails, can't be approved. When only people of group invites would go past 900, the rest can be
  approved and they stay out.
- **`POST /drift-checked`** takes the group the person saw (`plan.groupFingerprint`, 409 if it changed) as
  the dashboard's last state. With changes held, approve them instead. The plan lists only plain emails:
  other include rules are counted in `plan.nonEmailRules`, and exclude and require rules are only in
  Cloudflare.
- **Take over** (owners): after a database restore, an owner may record unrecorded emails as the dashboard's
  own. `takeOver` in the status lists candidates with `match`, `outcome` and a `fingerprint`.
  `/take-over/preview` and `/take-over` name at most 10 `emails` and that `fingerprint`; `/take-over` also
  sends `confirm` and `previewFingerprint` from the preview. It is refused (409) while the sync is paused or
  not started, or has no successful read of the group from the last 15 minutes. It writes nothing to
  Cloudflare; the next pass acts with every hold, and removes an email that matches no active officer or
  invite, unless it is a protected owner address (`kept`). `POST /release` can undo it before a pass starts
  removing the email, but is refused in some states, such as a paused sync for an email someone still holds.
  The steps and refusals are in [Take over emails after a
  restore](deploy/cloudflare.md#take-over-emails-after-a-restore). A refusal's reason is in `details.reason`
  (`AccessTakeOverRefusal`).
- **Pause and failures.** `/pause` and `/resume` stop and start the worker, across restarts. A running pass
  stops before its next write or session ending, but a write already sent is still read back.
  `access-sync plan` and `check` still call Cloudflare. The worker pauses itself when a write doesn't read
  back as planned, the group is gone, Cloudflare refuses a write as malformed, or on an internal error.
  Failures are retried after 1, 5 and 15 minutes, then hourly; a 429 waits for `retry-after`, at most an
  hour. A 401 or 403 on the group goes straight to hourly and alerts. A refused session ending (403) is
  expected without that permission: it is audited as `access.revoke_skipped` and raises no alert.
- **Status** also shows sessions still to end, the token's expiry, and `inviteGrants` (`longLived` past 14
  days). `aliasOf` marks an address that looks like a variant of another person's. `edit_officers` sees each
  person's `access: {email, state, detail}` on `Officer` and `Invite`, in the browser only.
- **Audit and alerts.** Actions are `access.*` on the entity type `access_sync`. Alerts go to the failure
  webhook, at most hourly per key. Logs never hold an email or the token.
- **Commands.** `dashboard access-sync plan` prints the plan (GET requests only), `check` verifies the
  token, the group and the session permission, and `status` prints the saved state as one JSON line without
  calling Cloudflare. `plan` migrates an older database file first; `check` doesn't open the database, and
  `status` opens it read-only.

### Calendar invitations

`GET /api/me/calendar` returns `mode`, `calendarState`, `calendarModeAvailable`, `accountEmail`,
`calendarEmail` (the optional address for invitations), `effectiveEmail` (the one in use) and
`retiredGoogle`, for a one-time notice. `PUT` takes `calendarEmail`, `mode` or both; `null` or the account
email means "use my account email". `mode: "calendar"` is 409 unless `calendarModeAvailable`. Meetings,
answers and delivery are in [Organization calendar](org-calendar.md).

## Preferences

`PUT /api/me/prefs` is partial, so saving widgets never overwrites the time zone. `timezoneMode` is `club`
(default), `auto` or `manual`; `manual` needs a valid IANA `timezone`, and `effectiveTimezone` is read-only.
`widgetLayout` is up to 50 `{id, size}` with unique ids, in order. Unknown ids survive a round trip, and an
empty array is kept. The sizes a widget supports are in `web/src/ui/widgets/catalog.ts`, the default layout
in `defaultLayout.ts` beside it and in `server/internal/api/preferences.go`. The server still accepts the
older sizes `S`, `M` and `L`; Home converts them. `dashboardTutorialSeen` is whether they finished or
skipped the current tour. `sidebarWidth` is 0 or 64–320. The Home calendar options are in [Home
calendar](calendar-widget.md).

## Members

`GET /api/members` pages in SQL (50 by default, at most 200) with exact campus, graduation and officer
filters; `total` counts the matches. Officers without a member record come first, in `officerRows`, and
count in `total`; `rows=members` leaves them out. A search (`q`) also finds a member by the name and emails of their officer account, but
only by emails the viewer may see. The CSV export holds only real member records: every match, or the
page `limit` and `offset` ask for, counted without the officer-only rows, so the same page can hold other people than the
directory's. It refuses `removed=yes` (400) and neutralizes spreadsheet formulas. Its last two columns are the Discord
username and ID, several separated by a comma and a space; an apostrophe before the ID keeps it text. Reading past the first
page writes `members.paged`; it and `members.exported` record that there was a search, not its text.

Members are a local mirror of the Cloudflare D1 membership database, with its column names. Demographics
stay in the mirror and are never returned. `edit_officers` may patch names, emails, major, graduation year,
campus and pronouns, with a required `auditNote`; join date, officer history, identity, demographics and
membership consent are read-only, and UW and CS emails must be on their domains. Each external write records
its intent, then success or an unconfirmed outcome. A failed answer can mean D1 committed: sync before
retrying. Writes and sync share one lock (409 on overlap).

#### Discord accounts

`discord` in `GET /api/people/:id` has the accounts that the membership site's bot linked to a member (table
`Member_discord`), with the `id` as text: `[]` for a member who isn't linked, null for a removed member or an attendee.
`q` in `GET /api/members` also looks in the usernames. The list, `GET /api/members/:id` and the audit log don't have them.
The sync copies the whole table. When it is missing or can't be read to the end, the last copy stays and the members are
copied all the same. Rows of unknown members are skipped.

#### Several majors

`major` is one text that can hold several majors, such as `Informatics, Mathematics`. To read it, split it at the
commas and at nothing else: `HCDE / Design` is one major. Spaces around a major and empty ones are ignored, the order
is kept, and a repeat counts once, whatever its case. Anybody who counts by major counts each of them.
`cloudflare.Majors` does this on the server.

An edit of the major is saved in that form, with `, ` between them: `a ,b,, a` becomes `a, b`, at most 254 characters.
Nothing else rewrites the text: the sync, a merge and its undo, and an edit of other fields keep it as D1 has it. The
CSV has one Major column with the same text. Not solved: a major whose own name has a comma reads as two, and different
spellings, such as `CS` and `Computer Science`, are different majors.

The sync runs at startup and every 24 hours, for at most four minutes (45 seconds for **Sync now**). Only a
complete pull replaces the mirror. Each analytics widget fails by itself and keeps its last good data with
an error and a timestamp. Web Analytics covers seven days, D1 usage the previous UTC date, and the other
analytics queries 24 hours. Member signups count today and the last 7 and 30 days, today included, by days
in the club's time zone, up to the last successful sync. Tokens and the traffic widget's states are in
[Integrations](integrations.md#cloudflare-analytics-and-membership-d1).

### Removing and deleting members

Remove, Undo and Delete need `edit_officers`. When the member has a linked officer account they also need
`deactivate_accounts`, and an owner's account needs an owner; the last owner can't be removed. A linked
account is an active one that shares an email with this record and with no other member's, so removing a
duplicate record never locks anyone out. `accounts` names each account with one of their emails: `on`
(Remove and Delete turn it off), `shared` (stays on, because another member record has the same email), `off` (this removal turned it off) or
`left_off` (it did, and Undo [leaves it off](#former-officers); `off` for someone without `edit_officers`).
`access` says whether the account has Cloudflare access that the dashboard can end. Nobody can remove or delete the record their own account belongs to.

| Action | Cloudflare D1 | Dashboard |
| --- | --- | --- |
| **Remove** | Deletes the `People` row, its `Membership_submissions` and the member's rows in linked tables | Keeps a private copy for 30 days, hides the member, turns the linked officer account off |
| **Undo** (30 days) | Puts back every saved row D1 doesn't have | Puts the member and the officer account back (ownership too); they sign in again. Links their Launchpad builders again, unless linked to someone else since |
| **Delete** (type their name) | Deletes the rows, if Remove hasn't | Erases the local rows, the private copy and the potential alum mark; turns the linked account off; replaces their name and email on past guest, survey and Luma rows with a random address, so event totals don't move (but see **Whose attendance** below); takes them off Luma host lists, out of files that wait for an answer and out of Needs review; blanks their older audit snapshots |

**The saved copy is never dropped until D1 is shown to hold every row in it.** In practice:

- D1 goes first, and the copy is saved before that. The rows D1's delete returns are added to the copy, so a
  form sent a moment earlier is kept too.
- An action succeeds only once D1 confirmed it, or a read shows the rows are gone (Remove, Delete) or back
  (Undo). If D1 refuses, the error (502) carries Cloudflare's reason, and any row a half-run delete took is
  put back. When D1's answer is lost (a timeout, a dropped connection, 408 or 5xx) the rows are read back.
  Either way "still there" doesn't prove the delete won't run, so the answer to Remove and Delete is a 502
  that says so, and the removal is kept as `removing`.
- Closing the browser doesn't stop an action that has started.
- A `removing` copy never expires. Removing them again or undoing it settles it. So does a sync at least 15
  minutes later, if D1 then has them with the same join date, every saved submission and
  every linked row: they are an ordinary member again. Details they edited since are accepted. The dashboard runs one for this
  15 to 20 minutes after the delete.
- A delete D1 refused or never answered can still run after an Undo. The Undo isn't held up for it: the member is back
  at once, and the copy stays (`restored`) until a sync 15 minutes after that delete finds them in D1 with
  the same join date, every saved submission and every linked row. Details they edited since are accepted.
  The same sync does this; if it fails, the daily one does. If the rows go missing before that, the sync puts the member on the removed list with
  `mismatch: "gone"`, and Undo works again.
- An edit of a member whose copy is kept updates the copy too, but only when D1's row is the saved person in
  every column the edit didn't change. Otherwise the copy is another registration and stays as it is.
- Remove and Delete save the names and emails of a newer registration they take along before D1 is called,
  and use them on every try, also after a restart, so its officer account goes off and Delete finds its past
  event rows. They are erased with the copy.
- Delete asks D1 who else has these emails before it deletes anything. Without an answer it stops (502) and
  nothing was changed.
- Delete answers 409 with the time to try again while an Undo from the last 15 minutes that D1 never
  answered could still run and put them back.
- If D1 has a removed member again as they were (an Undo that didn't finish), the sync says so with
  `mismatch: "back"`, and Undo finishes it.
- `unfinishedRemovals` in `GET /api/members` counts all of these that need a person, for `edit_officers` and
  `admin`, and the Discord message `member-removal-unfinished` goes out once a day.
- `stuckMerges` there names the members whose merge, or its undo, waits for a person, for `admin` with
  `edit_officers`. The Discord message `member-merge-unfinished` goes out once a day for them. While D1 isn't
  connected, every merge that isn't settled counts. `GET /api/members/:id/merge/found` says what D1 holds and
  what is in the way, and `POST …/merge/look-again` does at once what the dashboard does by itself every few
  minutes.
- Before every Remove and Delete of a member D1 has, the dashboard reads D1's tables, foreign keys and
  triggers. A **linked table** is any other table with a plain foreign key to `People(person_id)`. The
  member's rows there are deleted first, in the same batch, and are in the copy like the rest. They are
  never in an API answer or the audit log.
- It changes nothing (409) and says what is in the way when it can't undo what D1 would do: a foreign key
  with `ON DELETE CASCADE`, `SET NULL` or `SET DEFAULT`, a linked table it can't take apart (no primary key,
  two columns that name a member, a table under it), or a trigger that does more than check a new row or
  count in a table of its own. Remove also refuses when a table has a generated or hidden column.
  [Releases](releases.md) has the exact rules.
- It also answers 409 while other records point at this one, for example as its duplicates, and names them:
  D1 would refuse. They have to be removed first.
- Delete also answers 409, and sends nothing, while the kept copy of another removed member points at this
  one, and names them. D1 would never take that copy back, so its Undo would be lost. Undo those removals or
  delete them permanently first. A copy whose 30 days are over doesn't count, and Remove is allowed, because
  it can be undone first.
- Undo looks before it writes. If the record this one points at is gone, or one of its rows in a linked
  table belongs to another member now, it answers 409, says which, and nothing is written. It never empties
  the column instead: then D1 wouldn't hold the saved record.

One thing can still be missed. When D1's answer to a delete is lost, a row that reached D1 after the
dashboard read the record, a second or more earlier, is deleted and not in the copy; the audit entry then
says `"d1": "answer lost"`.

**Registered again.** Someone can join again under the same ID while a copy is kept. The sync lists them as
removed, and `registeredAgainOn` gives the new join date. Undo, Remove (of a removal that was never
confirmed) and Delete then answer 409 until the request says `registeredAgain: true`. Undo keeps the newer
details and puts the older submissions back; the older details are erased. Remove keeps the older details
for Undo, and the submissions of both. Delete deletes both. If they joined under a new ID with the same
email, Undo answers 409 and names that record. After an Undo whose copy is still kept, only another join
date or a changed form answer counts as registering again, because members can edit their own details on the
site.

**Whose attendance.** `GET /api/members/:id/delete-preview` lists what Delete would erase on past events,
with the names and emails on each, and what it would leave; the page shows it before Delete. `merged` names
the other records Delete covers, because they were merged into this one. It changes nothing, needs `edit_officers`, refuses connected agents, and answers 502 when D1 can't say who else has the
emails.

**Delete erases only the list that was approved.** The preview has a `fingerprint`, and
`POST /api/members/:id/delete` must send it back (400 without one, for the API too). Delete makes the list
again before it asks D1 to delete anything, and answers 409 with nothing changed when it differs. It
compares once more in the transaction that erases. If the list changed in those seconds, D1 no longer has
their record, nothing in the dashboard is erased, and the 409 says so: read the preview again and repeat the
Delete. A fingerprint is never stored or logged.

The rule is that in doubt a row stays and is listed. It goes registration by registration, also in a row
that combines several:

- Under an email on their record, or one an officer confirmed, that nobody else has: theirs, unless the name
  on it is exactly another current member's, or an earlier Delete set that name apart under that email
  (`guests_apart`). The list marks any other name their record never had (`otherName`). If such a row is
  someone else's, cancel, take that email off the record first, then delete.
- Under an email someone else has (in the directory, in the copy of another removed member, on another
  officer account, or in D1 at that moment): theirs only with exactly their name, when the email is one they
  are known to have and the other person's name is known and different. Anything else there stays. A guest
  who stays with a name that isn't the other member's is not filed under that member, now or at a later sync
  (`guests_apart`).
- Under an email their record only had before: theirs with their name, or without a name when nobody else's
  name turns up under that email.
- Under an email that isn't known to be theirs: it stays, also with their name.
- Under an email that only a **linked table** has for them: it stays too, like any other email that isn't on
  their record. The dashboard does hold such an email while it keeps the saved copy, for Undo alone: Delete
  doesn't look for it on past events, and erases it with the copy. To have those rows erased, put the email
  on their record before Delete.

A registration that stays but was filed under them goes to the member whose email it is, or to an attendee.
`attendanceKept` in the answer (`kept` in the preview) lists each email it left, the `names` on those rows,
the number of rows and why. It covers guest rows and their earlier addresses, hosts, the Luma guest list,
files that wait for an answer, and audit entries:

| `reason` | Why it stays | Before Delete |
| --- | --- | --- |
| `in_use` | someone else has that email | |
| `earlier_removal` | another removed member has it, who can be the same person under an older ID | delete that one too |
| `other_name` | another person's name is on it | |
| `unanswered` | a guest with their name, and nobody said if it is them | answer it in Needs review |
| `same_name` | their name, under an email that isn't known to be theirs | if it is, put the email on their record |
| `audit_log` | their name in entries about someone else | |

A guest somebody already said isn't them in Needs review is another person and isn't listed. An email that
was taken off their record in D1 directly, not here, is known to be theirs only if visits under it were
filed under them.

A survey answer keeps its link to the guest row, so the event's figures stay. Audit entries about two
people, such as a visit that moved from one member to another (`attendance.moved`), are blanked whole: the
other member's history stays, but that move can't be undone any more. The deletion's own entry lists them in
`alsoBlanked`.

**While they are removed** their past events stay filed under their ID, and no other member with one of
their emails gets them before the 30 days are over. What they go to meanwhile is an attendee's, and Undo
gives it to them.

**After 30 days** the private copy is erased within minutes and Undo ends. Nothing else is erased by itself.
`pastRemovals` (with `removed=yes`) lists the ID, so Delete still works: type the ID, or the name of a
potential alum, whose mark keeps it for `admin`. Someone who is in D1 again then syncs as any other member.
At that moment, only rows with their name or no name stay filed under the ID. Nothing about their emails is
kept, so from then on no address counts as theirs by itself: a later Delete takes their names from the rows
still filed under them, and erases rows with those names, or no name, under the addresses on those rows.
Guest rows imported after the 30 days are found only if the same email already had a row then, and a guest,
survey answer, host, waiting file or audit entry that isn't filed under them can't be found or listed. The
page says this. When a guest list gives one of their registrations another email and another name, it was
passed on: the row is the new person's from then on, under the new name.

- `access` says where revoking Cloudflare Access stands: `removed`, `queued`, `held` (waits for approval in
  **Settings** → **Sign-in list**), `by_hand`, `kept` (their account stays on), or `none` when there was
  none to revoke.
- `GET /api/members?removed=yes` lists removed members, for `edit_officers` or `admin` only. There `officer`
  reads only the member record (`has_been_cseed_officer`), not who is an officer now. Connected agents never
  get it, or a removed member's copy.
- After a Delete the audit log keeps who did what and when, with the member's ID and the IDs of the accounts
  turned off, but no snapshot. The schema allows blanking only for a member with a `member.deleted` entry
  and the entries that one lists, of the five kinds that name two people, and nothing else on an entry can
  change.
- Delete leaves the officer account itself and its history, calendar invitations that were already sent, and
  any external contact, donor or Launchpad account with the same email. Backups keep their copies until they
  expire ([retention](deploy/backups.md#retention-in-the-backup-worker)). Audit entries about searches of the whole directory are
  not blanked, and older ones can hold the text that was searched, often a name or an email.
- Reading an event's guests from Luma again, which Luma Plus does by itself, doesn't bring a deleted person
  back, but an old guest list, a second Luma listing of the event or a survey can: see
  [integrations.md](integrations.md#members-deleted-for-good).

A **potential alum** mark (`admin` only, with an optional note) works on current and removed members. Only
`admin` sees it.

### Possible duplicates

`GET /api/people/duplicates` lists pairs of member records that may be one person, for any officer. Agents are
refused, and `GET /api/people/reviews` doesn't mention them. `reason` is the strongest one that holds, and the
strongest come first:

| `reason` | The two records have |
| --- | --- |
| `uw_email` | one UW address in any case, or one NetID at `uw.edu`, `u.washington.edu` or `washington.edu` |
| `email` | another address on both, in any of the three email fields |
| `name` | the same first and last name (case, accents and punctuation ignored) |
| `preferred_name` | the same name only with the name one of them goes by |

- The NetID rule is for this list only. It never decides who signs in, whose an address is or what Delete erases.
- A name or an address on more than ten records makes no pairs; `crowded` says which and how many. A pair that
  something else makes still has its strongest reason, however many records share that.
- A member whose removal or undo isn't finished is left out.
- An officer is listed beside a member (`kind` of each is `officer` or `member`, the officer first) while their account
  is on, its emails name no member and no link of theirs waits. The reasons are the same, from the name, the name they go
  by and the emails the caller may see, so two callers can get another reason for one pair, or one of them no pair.
- `POST /api/people/duplicates/dismiss` says the two are different people. For an officer and a member it takes
  `kind: "officer_member"`, and an owner when the account is an owner's. It needs `edit_officers` and the
  `fingerprint` the list gave: 409 when the pair is gone or a record changed since.
- `duplicate_dismissals` keeps both IDs, who, when and the reason, never the name or address. The pair is listed again
  only for a stronger reason. Remove keeps the answers. Delete erases those that name the member, and blanks the audit
  entries about them, also those filed under the other member.
- `POST /api/people/duplicates/undo` takes back one answer, by the `answerId` the dismissal gave. An earlier answer for
  a weaker reason stands. 409 when it was undone already or the pair was answered again since.

### Officers and their member records

An officer is the member who has one of the account's emails, on their record or confirmed. When the emails name
different members, the officer is none of them and keeps a line of their own.

When the emails name nobody, an officer can be **linked** to a member by hand. A link says who somebody is in the
directory, search, the export, profiles, host credit and Analytics. It has no say over anything else: Remove, Delete
and turning accounts off go by the exact emails on the member's own record, a link is no confirmed email, and guests,
Luma hosts and the names of former hosts don't follow it.

- `GET /api/people/officer-links` lists officers whose emails name two members, and every paused link, whatever paused it
  and also when the account is off, so that it can be ended.
- `GET /api/people/officer-links/current?userId=…` is the link an account has, with the `revision` that ends it, also when
  it is paused, the account is off or no new link would be allowed.
- `GET /api/people/officer-links/preview?userId=…&memberId=…` shows both, how many events the account hosted and what
  Remove would do to the account. 409 when they can't be linked: the account is off or linked already, the member
  isn't in the directory or is part of an unfinished merge, or one of the account's emails names a member.
- `POST /api/people/officer-links` links them, with the preview's `fingerprint`; everything in it is looked at again.
- `POST /api/people/officer-links/unlink` ends a link, with its `revision`. It waits, as linking does, while a merge of the member isn't settled.
- All need `edit_officers`, and all but the first an owner when the account is an owner's. Agents are refused.

A link is **paused** as soon as it is in doubt, and stays paused when the reason goes away:

| `paused` | Since then | The officer |
| --- | --- | --- |
| `emails` | the account's emails name another member, or different ones; or they changed, or named somebody else for a while, while the member was away | is nobody's while the emails and the link disagree, then goes by the emails |
| `removed` | the member was removed, or is gone from the member list | goes by the emails |
| `registered_again` | the member's ID has another join date, or an Undo kept a newer registration | goes by the emails |
| `returned` | the member was gone and is listed again without an Undo | goes by the emails |

Only linking again ends a pause, with one exception: the Undo of a removal brings back the links that are still paused
for `removed`. So a link stays paused when the officer's emails changed meanwhile, even if they were changed back, and
when the Undo kept a newer registration, even one with the same join date. Any link can be ended at any time, except
while a merge of its member isn't settled. Delete and the end of the 30 days erase a member's links.

## People analytics

`GET /api/analytics/attendance`, `/growth` and `/events` each answer one part of the Analytics page, and
`/people` lists who is behind a number. Every officer may read them; they are read-only and not MCP tools.
`months=3` is the period: the last 1 to 24 months up to and with today, 3 by default. `officers=out` leaves
out the people with an active officer account. The definitions live in `internal/analytics`, which works on
what a few whole-set queries read; nothing runs per person.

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

What can't be known is `null`, never 0%: the rate of fewer than 10 people (`MinForRate`; the counts are
still there), and every share of an event without a recorded check-in. Removed members are in no growth
figure and no lapsed list; their earlier check-ins still count as a member's, and lists report them as
`removed` without a name. Deleted people are only anonymous visits in event totals (`erased`). A host whose
officer account is off and who is no current member is "A former officer", without a name or an id. Paging
through a list of people writes `members.paged`, as on Members.

## External contacts

Every active officer may read and edit the shared directory.

- **List.** `q` covers name, organization, role, email and topics. `type` is one contact type id; an
  unknown one is a 400. `topic` is a case-insensitive exact match. `hasSpokenForUs` takes `true` or `false`.
- **Fields.** `name` (1–200) is required on create. `types` holds the ids of the contact's types, none or
  many: it replaces the ones the contact had, and comes back in the order of the types. `org` and
  `role` (≤ 200), `email`, `linkedin` (http/https) and `notes` (≤ 10,000) clear with an empty string; null
  is a 400. `topics` holds up to 30, deduplicated ignoring case. `eventIds` (≤ 100) replaces the event
  links. `hasSpokenForUs` is set by hand: linking an event doesn't change it.
- **Older clients.** `type` and `clubSupport` in a body, and the `clubSupport` filter, are a 400 that names
  `types`. An agent connected before this change must reload its tools.
- **PATCH** keeps the fields it leaves out.
- **Types.** `/api/contact-types` lists them in order, each with `contacts`, the number of contacts that have
  it. Any officer may add, edit and delete one. `name` is 1–40 characters after trimming and unique ignoring
  case (409); `hue` is one of `TAG_HUES` in `src/core/constants.ts`. A new type goes last. `speaker`, `mentor`
  and `club_support` are built in: they can be renamed and recolored, but deleting one is a 409. Launchpad's
  mentors are the contacts with `mentor`, and the club support list on Officers those with `club_support`,
  whatever the names. Deleting a type takes it off its contacts and deletes no contact; the audit entry lists
  them.
- **Delete** also removes event links and outreach; the audit log keeps the record. 409 for a mentor with a
  project or check-ins. A contact with a Launchpad portal account also needs `manage_launchpad` (403,
  nothing deleted): the account and its sessions go too, with their own audit entry.
- **Outreach** is append-only: `date` (ISO datetime with offset), `channel`, `outcome` and an optional
  `note`; the officer comes from the session. `lastOutreach` is the entry with the latest date, not the
  newest entry, and null before the first.

## Meeting notes

[Meeting notes](meeting-notes.md) has who reads what and what Share does. For the routes under `/api/meeting-notes`:

- Only an officer's browser session may call them. Reading inaccessible notes gives a 404, like an unknown ID.
- Only owners can use `GET /former` and `DELETE /former/:id`. The list gives the ID, club date, writer's name and
  status while the writer's account is off. Deletion rechecks both accounts and returns 404 for an active writer or
  missing notes. It removes even edited event parts and returns `missing` if a part could not be found.
  Only for shared notes does `events` name the affected events.
- Private notes have `readOnly: true` while the writer is inactive. Attendees can still read them but saves return 403.
- `PUT` sends the whole notes with the `version` they were read at. Another version is a 409 with
  `details.reason: "changed"`. `endsAt` may be at most 24 hours after `startsAt`. Notes hold 200 items and 40 gaps.
- `GET …/parts` shows what Share adds to each event, or has added. `share`, `private` and `delete` take its `version`
  and `preview` back, and write nothing when either is out of date (`changed`).
- Their other 409 reasons: `recording` (Dobby is still working; `withoutDobby: true` goes on without it), `restricted`
  (`confirmRestricted: true` shares it anyway), `full` (`details.events` are the events without room) and
  `parts_edited` (send `edited`: `keep` or `remove`).

## Club settings and pictures

- `PUT /api/club/settings` keeps every field it leaves out and audits `club_settings.updated`. `location` is
  1–200 characters, `clubTimezone` a valid IANA name and `orgName` 1–80 characters (empty on a new install).
- `websiteIcon`, `notionIcon` and `driveIcon` are `''`, a built-in name (`LINK_ICONS` in
  `src/core/constants.ts`) or `upload:<when>` for an uploaded picture, which only the next route sets.
  `PUT /api/club/link-icons/:link` takes a PNG, JPG or WebP up to 5 MB, made into a PNG that fits 128 px, or
  an SVG up to 200 KB.
- `/api/club/welcome-pictures` holds up to 12 pictures for the hello screen: PNG, JPG or WebP up to 10 MiB,
  converted to a JPG that fits 1920 px, each with an `alt` of 1–200 characters.
- `PUT /api/club/welcome-pictures` sends `base` (the `{id, alt}` list as loaded), `pictures` (the list to
  keep, in order) and optional `removed` ids. The last two must name each current picture exactly once.
  Edits to different pictures are merged; 409, with nothing saved, when the ids or original order no longer
  match, two editors changed the same words, or someone changed the words on a picture being removed.
- Pictures are kept only as the server remade them (`server/internal/pictures`): photos lose their metadata,
  and an SVG is rebuilt from a short list of elements and attributes. They are served with `nosniff` and a
  policy that runs nothing. One is made at a time (429 after 20 seconds of waiting). A side over 16,384
  pixels, or a picture that needs more than about 200 MB of memory to read, is refused.

## Organization setup and teams

Before anyone else is added, the owner of a new install finishes a one-time setup at `/org-setup`:
organization name, location, time zone, their own school email and the teams. A new install starts with no
teams.

- `orgSetupRequired` in `GET /api/me` is true until then, and owners are sent to `/org-setup`.
  `POST /api/invites` and `POST /api/admin/users` answer 409 `org_setup_required`.
- `POST /api/org-setup/complete` needs a name, a team, and a school and sign-in email of the caller; else
  409 `org_setup_incomplete` with `details.missing`. Repeating it changes nothing.
- `/api/org-setup/progress` keeps the furthest step (`organization`, `teams`, `connections`, `review`, then
  `invite` and `done`), so the wizard resumes on any device. It only moves forward. `invite` and `done` are
  409 before setup is finished, and `done` is for owners.
- `GET /api/org-setup/sign-in-email` returns the caller's own school email, for `manage_connections`.
  `verified` is true when the server enforces Cloudflare Access verification, also while the email is empty;
  it doesn't say where the email came from. `PUT` is for owners. It is 409 once setup is finished, and,
  while `verified` is true, when it would replace a school email that is already there.

**Teams** are the `subteams` table. `members` counts the people on a team, and someone on several teams
counts on each.

- Names are 1–60 characters and unique ignoring case (409 `team_name_taken`).
- `handlesDesign` shows whether a team has `handles_design`. Setting it grants or removes that permission,
  so it needs `admin` plus `handles_design`.
- `DELETE` refuses the last team once setup is complete (409 `last_team`). A team in use is 409
  `team_in_use` with counts in `details`, unless `?reassignTo=<team id>` names another: people and invites
  left with no team join it, and its events and calendar invitees move there. The caller must hold every
  permission of that team (403).
- Granting and revoking permissions is idempotent and audited as `subteam.permissions_updated`. The rules,
  and who may put whom on a team, are in [No escalation](roles-and-permissions.md#no-escalation).
- An agent changes nobody's teams: a team list that differs is 403.
- **On a write**, invites, `POST /api/admin/users`, `PATCH /api/officers/:id` and `PUT /api/me/profile` take
  `subteamIds`, one to 50 ids that replace the whole list. The single `subteamId` is a 400. Responses carry
  `subteams: [{id, name}]`.

## Settings

`GET /api/setup/status` returns `integrations` (`{key, label, state, detail, action, docs}`, with `state`
`connected`, `configured`, `missing` or `error`) and `steps`: each `scripts/setup` step as far as the
dashboard can tell (`done`, `todo`, `unknown`, `off`), with its command. It never returns credentials or
webhook URLs.

### Connections

An owner can replace four keys: `discord-bot` (field `token`), `discord-webhook` (`url`), `google-oauth`
(`clientId`, `clientSecret`) and `google-service-account` (`key`, `driveRootFolderId`). An agent acting for
an owner is refused, and none is an MCP tool. No route returns a saved secret, and request bodies are never
logged or audited. Changes are audited as `connection.updated` and `connection.cleared`.

- **`GET`** gives each connection's `state`, `source` (`dashboard` = saved here, `host` = the host's file or
  environment, `none`) and `fields`; `value` is null for every secret. `writable` is false when the server
  has no managed secrets directory; `enableCommands` then lists the host commands that add it.
- **`PUT`** `{values, force?, reconnect?}` needs every field. It checks the format (400, never bypassed),
  tests the values, writes the files and swaps the client in. A failed test is 409 with
  `details.reason: "test_failed"`, unless `force` is true. 503 `not_configured` when the page is read-only.
- **`DELETE`** removes the saved files; the host's value is in effect again.
- **`google-oauth`** is refused without a token sealing key: 409 `conflict` with
  `details.reason: "sealing_key_missing"` and `details.enableCommands`. A change of client ID while Google
  grants of another client are stored is 409 `conflict` with `details.reason: "reconnect_required"` and the
  number of accounts in `details.accounts`, and nothing changes; `reconnect: true` (or `?reconnect=true` on
  `DELETE`) confirms it, and `reconnectRequired` counts the accounts to connect again.
- **`POST …/test`** tests the given values, or the ones in effect, and changes nothing.

Storage and precedence are in [Configuration](configuration.md).

### Google and Drive accounts

- The `connect` routes are browser navigations that end at the callbacks. `redirectUri` in both status
  answers is the address to register in [Google setup](deploy/google.md). `DELETE` disconnects and revokes
  the grant; `grantKept: true` on the organization account when it may remain.
- `OrgGoogleStatus` has `needsReconnect` (refresh token revoked) and `lastSyncError`.
- `DriveStatus` never holds tokens. Its usage comes from the daily check or the day's first load;
  `?refresh=1` measures again. `PUT /api/settings/drive/root` takes a folder id or link and checks for
  Content-manager access; 409 when `DRIVE_ROOT_FOLDER_ID` is set or no account is connected.

### Backup schedules

`GET` and `PUT /api/settings/backups` read and save `{d1Schedule, d1UtcHour, driveSchedule}`. `PUT` keeps
`d1UtcHour` when it is left out, and each change is audited.

### Luma, Discord messages and officer calendars

- `/api/settings/luma` answers the plan, `effectivePlan` and `planReason` (`chosen`, `default`, `no_key`).
  The key is a managed secret file, never returned or audited, and only an owner saves or removes it.
  `POST …/test` calls Luma, and `POST …/webhook` registers the webhook.
- `PUT /api/settings/discord-messages` updates the `{messages: {<id>: boolean}}` it is sent.
  `POST …/:id/test` sends a labeled sample of a channel message.
- `POST /api/settings/officer-calendars/:id/repair` queues a repair ([Organization
  calendar](org-calendar.md)).

## Calendar, programs and Launchpad

Their rules are in [Organization calendar](org-calendar.md), [Home calendar](calendar-widget.md), [Weekly
programs](programs.md) and [Buildspace + Launchpad](launchpad-cohorts.md). Not said there:

- An RSVP by someone who isn't invited, or on a draft or tentative Event, is 403.
- In the calendar feed, `done: true` marks completed deadlines, delivered designs, bought, reimbursed or
  closed purchases and completed check-ins.
- Launchpad: an unknown `cohort` is 404. A duplicate cohort name, ignoring case, is 409. An ingest for an
  archived project, builder or cohort is 400.
- An unsafe portal request from another origin is 403.
