/**
 * API contract between the UI and the backend. Every request body, query string and
 * response the UI calls is a zod schema here, with its TS type inferred next to it.
 * Endpoints, methods and permissions are listed in docs/api.md and in ENDPOINTS below.
 *
 * Conventions
 * - JSON over HTTPS; multipart/form-data only for file uploads (CSV import, attachments).
 * - Money is integer cents (`*Cents`). Rates are fractions 0..1 or null when undefined.
 * - Dates are `YYYY-MM-DD`; datetimes are ISO 8601 with offset; timestamps from the DB are
 *   serialised as ISO datetimes.
 * - Errors always use ApiError with an HTTP status: 400 validation, 401 not signed in,
 *   403 wrong role, 404 not found, 409 invalid state transition / conflict, 422 import errors.
 * - Cursor-paginated lists pass `cursor` from the previous `nextCursor`; Members uses
 *   offset/limit and some small collections are unpaginated.
 */
import { z } from 'zod';
import {
  ACCOUNT_TYPES,
  APPROVAL_DECISIONS,
  ATTACHMENT_KINDS,
  CSV_IMPORT_KINDS,
  ATTACHMENT_MAX_BYTES,
  ATTACHMENT_MIME_TYPES,
  BUILDSPACE_STAGES,
  BUILDSPACE_TRACKS,
  CSV_MAX_BYTES,
  DESIGN_INDICATORS,
  DESIGN_STAGES,
  DESIGN_TYPES,
  SEARCH_KINDS,
  TAG_HUES,
  FINANCE_REPORTS,
  FISCAL_PERIOD_STATUSES,
  FORM990_PARTS,
  FULFILLMENT_JOB_STATUSES,
  FUNCTIONAL_CLASSES,
  FUND_KINDS,
  LINK_ICONS,
  MAX_WELCOME_PICTURES,
  PURCHASE_STATUSES,
  PURCHASE_TYPES,
  RESTRICTIONS,
  ROLES,
  SERVICE_TOKEN_SCOPES,
  STORAGE_BACKENDS,
} from './constants';
export * from './constants';

// Zod's JIT probes `Function('')`, which the pages' Content-Security-Policy (no 'unsafe-eval')
// refuses and reports as a violation; the interpreter is fast enough for these payloads.
// Set here, not by the importer: it has to run before the first schema below.
z.config({ jitless: true });

// ───────────────────────────── Primitives ─────────────────────────────

export const Id = z.string().min(1).max(64);
/** Directory IDs are opaque and can exceed the local ID limit. */
const MemberId = z.string().min(1);
export const IsoDate = z.iso.date();
export const IsoDateTime = z.iso.datetime({ offset: true });
export const Cents = z.number().int();
export const NonNegCents = Cents.nonnegative();
export const Rate = z.number().min(0).max(1).nullable();
export const DiscordId = z.string().regex(/^\d{17,20}$/, 'Discord IDs are 17–20 digits');
export const FiscalYear = z.number().int().min(2000).max(2100);

export const Role = z.enum(ROLES);
export const PurchaseStatus = z.enum(PURCHASE_STATUSES);
export const PurchaseType = z.enum(PURCHASE_TYPES);
export const FunctionalClass = z.enum(FUNCTIONAL_CLASSES);
export const AccountType = z.enum(ACCOUNT_TYPES);
export const Restriction = z.enum(RESTRICTIONS);
export const FundKind = z.enum(FUND_KINDS);
export const AttachmentKind = z.enum(ATTACHMENT_KINDS);
export const ServiceTokenScope = z.enum(SERVICE_TOKEN_SCOPES);
export const FinanceReportName = z.enum(FINANCE_REPORTS);

/** Query-string integers arrive as strings. */
const QueryInt = z.coerce.number().int();

export const PageQuery = z.object({
  cursor: z.string().optional(),
  limit: QueryInt.min(1).max(200).default(50),
});

const page = <T extends z.ZodType>(item: T) =>
  z.object({ items: z.array(item), nextCursor: z.string().nullable() });

export const ApiError = z.object({
  error: z.object({
    code: z.enum([
      'bad_request',
      'unauthenticated',
      'forbidden',
      'not_found',
      'conflict',
      'invalid_transition',
      'import_failed',
      'internal',
      'over_tolerance',
      'archived',
      'rate_limited',
      /** 507: Google Drive is full or throttling the dashboard; the file was not saved. */
      'storage_quota',
      'not_configured',
      'too_large',
      /**
       * 403 while an invited or added officer hasn't finished setup. Open to them: /api/me*,
       * /api/health, GET and HEAD of the club settings and welcome pictures, and
       * /api/portal*, which checks the portal session, never the officer's.
       */
      'onboarding_required',
      /** 409 on adding people (invites, add officer) until organization setup is finished. */
      'org_setup_required',
      /** 409 on POST /api/org-setup/complete; details.missing lists 'orgName', 'teams' and/or 'schoolEmail'. */
      'org_setup_incomplete',
      /** 409: another team already has the name, ignoring letter case. */
      'team_name_taken',
      /** 409 on deleting a team without reassignTo; details counts what still points at it. */
      'team_in_use',
      /** 409: the only team besides Design cannot be removed. */
      'last_team',
    ]),
    message: z.string(),
    /** Field errors (from zod `flatten()`), or per-row import errors. */
    details: z.unknown().optional(),
  }),
});
export type ApiError = z.infer<typeof ApiError>;

export const OkResponse = z.object({ ok: z.literal(true) });
export type OkResponse = z.infer<typeof OkResponse>;

// ───────────────────────────── Shared shapes ─────────────────────────────

export const UserSummary = z.object({
  id: Id,
  name: z.string(),
  avatarUrl: z.string().nullable(),
});
export type UserSummary = z.infer<typeof UserSummary>;

export const Permission = z.enum([
  'invite_officers',
  'edit_officers',
  'deactivate_accounts',
  'manage_teams',
  'organization_settings',
  'approve_purchases',
  'manage_launchpad',
  'audit_log_and_tokens',
  'manage_connections',
  'approve_sign_in_changes',
  'admin',
  'handles_design',
]);
export type Permission = z.infer<typeof Permission>;

export const CurrentUser = UserSummary.extend({
  isOwner: z.boolean(),
  discordId: z.string(),
  role: Role,
  title: z.string().nullable(),
});
export type CurrentUser = z.infer<typeof CurrentUser>;

export const AccountOption = z.object({
  id: Id,
  code: z.string(),
  name: z.string(),
  type: AccountType,
  form990Line: z.string().nullable(),
});
export type AccountOption = z.infer<typeof AccountOption>;

export const FundOption = z.object({
  id: Id,
  code: z.string(),
  name: z.string(),
  kind: FundKind,
  restriction: Restriction,
});
export type FundOption = z.infer<typeof FundOption>;

/**
 * Event health counts (see eventCounts in server/internal/api/dto.go). reflectionRate counts only reflections
 * matched to a checked-in guest by normalized email, so it stays within 0..1; the rest
 * are reported as unmatchedReflections so the UI can flag the data problem.
 */
export const EventCounts = z.object({
  registered: z.number().int().nonnegative(),
  checkedIn: z.number().int().nonnegative(),
  /** All reflections received (distinct respondents). */
  reflections: z.number().int().nonnegative(),
  /** Reflections from guests who checked in (matched by normalized email). */
  matchedReflections: z.number().int().nonnegative(),
  /** Reflections with no matching check-in (reflections − matchedReflections). */
  unmatchedReflections: z.number().int().nonnegative(),
  /** checkedIn / registered */
  checkInRate: Rate,
  /** matchedReflections / checkedIn */
  reflectionRate: Rate,
});
export type EventCounts = z.infer<typeof EventCounts>;

// ───────────────────────────── Session / me ─────────────────────────────

/** GET /api/me */
export const Subteam = z.object({ id: Id, name: z.string() });
export type Subteam = z.infer<typeof Subteam>;
/** A team as the pickers list it. `handlesDesign`: its members run the design desk. */
export const SubteamOption = z.object({ id: Id, name: z.string(), handlesDesign: z.boolean() });
export type SubteamOption = z.infer<typeof SubteamOption>;
/**
 * The teams of a person or an invite on a write: one or more team ids. A person may be on
 * several teams; all are equal.
 */
export const SubteamIds = z.array(Id).min(1).max(50);
/**
 * Present on /api/me while the account still has the first-login flow ahead: it is below the
 * current onboarding version (existing accounts see it once) or an invite is unfinished.
 */
export const OnboardingState = z.object({
  step: z.number().int().min(1).max(5),
  name: z.string(),
  /** From the profile, or from the invite until one exists. */
  subteams: z.array(Subteam),
  hasProfile: z.boolean(),
  /** An existing account seeing the V0.9 intro + intake once (no unfinished invite). */
  returning: z.boolean(),
  /** The term the profile has, or will get on first save. Set automatically; only admins change it. */
  startTerm: z.string(),
});
export type OnboardingState = z.infer<typeof OnboardingState>;
/**
 * `orgSetupRequired`: the install has not finished organization setup; an owner is sent to /org-setup.
 * `dobbyUrl`: the origin of Dobby's own site, which /dobby shows (docs/integrations.md#dobbys-page). Null: no such page.
 */
export const MeResponse = z.object({ user: CurrentUser, onboarding: OnboardingState.nullable(), orgSetupRequired: z.boolean(), permissions: z.array(Permission), dobbyUrl: z.string().nullable() });
export type MeResponse = z.infer<typeof MeResponse>;

/** GET /api/lookups — dropdown options for forms. */
export const LookupsResponse = z.object({
  expenseAccounts: z.array(AccountOption),
  funds: z.array(FundOption),
  events: z.array(z.object({ id: Id, name: z.string(), startsAt: z.union([IsoDateTime, z.literal('')]), tentativeFrom: IsoDate.nullable(), tentativeTo: IsoDate.nullable() })),
  subteams: z.array(z.object({ id: Id, name: z.string() })),
  /** Active officers, by name, with their team ids: the event host and lead pickers. */
  hosts: z.array(UserSummary.extend({ teamIds: z.array(Id) })),
  currentFiscalYear: FiscalYear,
  /** The Luma plan in force (Settings → Luma): which event template the editor shows. */
  lumaPlan: z.lazy(() => LumaPlan),
});
export type LookupsResponse = z.infer<typeof LookupsResponse>;

// ───────────────────────────── Search ─────────────────────────────

export const SearchKind = z.enum(SEARCH_KINDS);

/**
 * GET /api/search?q=<text>&limit=<1..50, default 20> — the sidebar search. Matches
 * case-insensitively on event names and locations, request numbers, titles and vendors, user
 * names and emails, and account names and codes.
 */
export const SearchQuery = z.object({
  q: z.string().trim().min(1).max(100),
  limit: QueryInt.min(1).max(50).default(20),
});
export type SearchQuery = z.infer<typeof SearchQuery>;

/** `href` is an app path: /events?id=<id>, /finance?id=<id>, /officers?person=<id>, /contacts?person=<id> or /finance?tab=reports&report=trial-balance. */
export const SearchResult = z.object({
  kind: SearchKind,
  id: Id,
  title: z.string(),
  subtitle: z.string(),
  href: z.string(),
});
export type SearchResult = z.infer<typeof SearchResult>;

/**
 * Users need Edit officers or Deactivate accounts; accounts and other officers' drafts need
 * Approve purchases (owners hold all three). Best matches first, at most `limit` results.
 */
export const SearchResponse = z.object({ results: z.array(SearchResult) });
export type SearchResponse = z.infer<typeof SearchResponse>;

// ───────────────────────────── Overview ─────────────────────────────

/** draft until published by hand in Luma; imports from Luma arrive as published. */
export const EventStatus = z.enum(['draft', 'published', 'completed', 'cancelled']);
export type EventStatus = z.infer<typeof EventStatus>;
/** Whether an event needs design work. Unknown (never decided) counts as needed. */
export const DesignNeed = z.enum(['unknown', 'needed', 'not_needed']);
export type DesignNeed = z.infer<typeof DesignNeed>;
export const SubteamBrief = z.object({ id: Id, name: z.string() });
export type SubteamBrief = z.infer<typeof SubteamBrief>;

const LUMA_HOSTS = ['lu.ma', 'www.lu.ma', 'luma.com', 'www.luma.com'];
const LUMA_RESERVED = new Set(
  'create discover calendar calendars home signin signup login logout settings explore user u event events pricing help about terms privacy map search dashboard check-in checkin manage embed api ios android download careers blog changelog features community library pay'.split(' '),
);
/**
 * The public Luma event page pasted back after publishing by hand: https on lu.ma or
 * luma.com, path /<slug> or /event/evt-<id>. Luma's own pages (/create, /discover,
 * /calendar, the home page…) are refused. The server applies the same rule and stores the
 * link without query, fragment or trailing slash.
 */
export function lumaEventUrlProblem(raw: string): string | null {
  const msg = 'Use the HTTPS link to a Luma event page, like https://lu.ma/your-event';
  const text = raw.trim();
  // Go's url.Parse is stricter than WHATWG URL here: no backslashes, no port (even :443),
  // and the "//" after the scheme is required.
  if (!/^https:\/\//i.test(text) || text.includes('\\') || /^https:\/\/[^/?#]*:\d*(?:[/?#]|$)/i.test(text)) return msg;
  let u: URL;
  try {
    u = new URL(text);
  } catch {
    return msg;
  }
  if (u.protocol !== 'https:' || u.username || u.password || u.port || !LUMA_HOSTS.includes(u.hostname.toLowerCase())) return msg;
  const [first = '', second, ...rest] = u.pathname.replace(/\/$/, '').replace(/^\//, '').split('/');
  if (second === undefined && /^[A-Za-z0-9][A-Za-z0-9-]{1,99}$/.test(first) && !LUMA_RESERVED.has(first.toLowerCase())) return null;
  if (rest.length === 0 && first === 'event' && second !== undefined && /^evt-[A-Za-z0-9]{4,64}$/.test(second)) return null;
  return msg;
}
export const LumaEventUrl = z
  .string()
  .max(300)
  .refine((v) => lumaEventUrlProblem(v) === null, { message: 'Use the HTTPS link to a Luma event page, like https://lu.ma/your-event' });

export const EventListItem = z.object({
  id: Id,
  lumaId: z.string().nullable(),
  name: z.string(),
  startsAt: z.union([IsoDateTime,z.literal('')]),
  tentativeFrom: IsoDate.nullable(), tentativeTo: IsoDate.nullable(),
  endsAt: IsoDateTime.nullable(),
  location: z.string().nullable(),
  host: UserSummary.nullable(),
  hostSubteam: SubteamBrief.nullable(),
  status: EventStatus,
  capacity: z.number().int().positive().nullable(),
  /** The Luma event page saved after the manual handoff; never synced. */
  lumaUrl: z.string().nullable(),
  /** App path of the cover image (GET, officer session), cache-busted by `v`. */
  coverUrl: z.string().nullable(),
  metrics: EventCounts,
  designNeed: DesignNeed,
  /** Every host team, in the order picked (hostSubteam is the first). */
  hostTeams: z.array(SubteamBrief),
  /** Every host officer, the lead (host) first. */
  hostOfficers: z.array(UserSummary),
});
export type EventListItem = z.infer<typeof EventListItem>;

/** A host officer on the event page: role (title), team names, and whether they lead. */
export const HostProfile = UserSummary.extend({ title: z.string().nullable(), teams: z.array(z.string()), lead: z.boolean() });
export type HostProfile = z.infer<typeof HostProfile>;

const RatedEvent = z.object({ name: z.string(), rate: Rate.unwrap() });
/** GET /api/overview */
export const OverviewResponse = z.object({
  fiscalYear: FiscalYear,
  kpis: z.object({
    upcomingEvents: z.number().int().nonnegative(),
    /** Mean over past events in the fiscal year (one vote per event), without drafts, cancelled events and unknown rates. */
    avgCheckInRate: Rate,
    avgReflectionRate: Rate,
    /** The fiscal year's events with the highest and the lowest check-in rate; null when none has a rate. */
    bestCheckIn: RatedEvent.nullable(),
    lowCheckIn: RatedEvent.nullable(),
    budgetCents: NonNegCents,
    spentCents: Cents,
    /** Approved but not yet posted (encumbered). */
    committedCents: NonNegCents,
    /** budget − spent − committed; may be negative when over budget. */
    remainingCents: Cents,
    pendingRequests: z.number().int().nonnegative(),
    pendingRequestsCents: NonNegCents,
  }),
  /** Newest first: the next four events on the calendar, then the latest past ones. A past event
   *  has no rates as a draft or cancelled, and no check-in rate without a check-in. */
  recentEvents: z.array(EventListItem).max(10),
});
export type OverviewResponse = z.infer<typeof OverviewResponse>;

// ───────────────────────────── Events ─────────────────────────────

/** GET /api/events */
export const EventsListQuery = PageQuery.extend({
  when: z.enum(['upcoming', 'past', 'all']).default('all'),
  q: z.string().max(100).optional(),
  from: IsoDate.optional(),
  to: IsoDate.optional(),
});
export type EventsListQuery = z.infer<typeof EventsListQuery>;

/**
 * How much of the guest list is in: nothing, a list from before the event's end with nobody checked in,
 * or a complete one. An event marked No Luma needs none.
 */
export const EventGuestData = z.enum(['none', 'early', 'final', 'notNeeded']);
export const EventsListItem = EventListItem.extend({ guestData: EventGuestData });
export type EventsListItem = z.infer<typeof EventsListItem>;
export const EventsListResponse = page(EventsListItem);
export type EventsListResponse = z.infer<typeof EventsListResponse>;

export const LumaPlan = z.enum(['none', 'free', 'plus']);
export type LumaPlan = z.infer<typeof LumaPlan>;
export const LumaRegistration = z.enum(['open', 'waitlist', 'sold_out', 'closed']);

/** Plus guests by status. registered is the guests holding a spot (approved, checked in or not), as on the status card. */
export const LumaGuestCounts = z.object({
  registered: z.number().int(), approved: z.number().int(), pending: z.number().int(),
  waitlist: z.number().int(), declined: z.number().int(), checkedIn: z.number().int(),
});
export type LumaGuestCounts = z.infer<typeof LumaGuestCounts>;

/**
 * An event's Luma block. The figures are the last good read; unavailable is true when the
 * latest read failed (show "Luma status unavailable" with checkedAt and okAt).
 */
export const LumaView = z.object({
  plan: LumaPlan,
  noLuma: z.boolean(),
  url: z.string().nullable(),
  lumaEventId: z.string().nullable(),
  registered: z.number().int().nullable(),
  capacity: z.number().int().nullable(),
  registration: LumaRegistration.nullable(),
  approvalRequired: z.boolean().nullable(),
  phase: z.enum(['upcoming', 'live', 'ended']).nullable(),
  /** Epoch ms of the latest read, and of the latest one that worked. */
  checkedAt: z.number().int().nullable(),
  okAt: z.number().int().nullable(),
  unavailable: z.boolean(),
  /** Plus: why the last send to Luma failed. */
  syncError: z.string().nullable(),
  /** Plus: why the last guest-list read failed (the status figures are still current). */
  guestsError: z.string().nullable(),
  guests: LumaGuestCounts.nullable(),
});
export type LumaView = z.infer<typeof LumaView>;

/** POST /api/events/:id/luma/refresh */
export const LumaRefreshResponse = z.object({ luma: LumaView });

/** A Plus guest. memberId is the matched member, by email. */
export const LumaGuest = z.object({
  id: z.string(), email: z.string(), name: z.string().nullable(), status: z.string(),
  registeredAt: z.string().nullable(), checkedInAt: z.string().nullable(), memberId: MemberId.nullable(),
});
export type LumaGuest = z.infer<typeof LumaGuest>;
/** GET /api/events/:id/luma/guests and the answer to approving or declining one. */
export const LumaGuestsResponse = z.object({ guests: z.array(LumaGuest), counts: LumaGuestCounts });
export type LumaGuestsResponse = z.infer<typeof LumaGuestsResponse>;
/** POST /api/events/:id/luma/guests/:guestId — Luma emails the guest. */
export const LumaGuestSetRequest = z.object({ status: z.enum(['approved', 'declined']) });

/** GET /api/events/:id */
export const EventDetailResponse = z.object({
  event: EventListItem.extend({
    url: z.string().nullable(),
    /** The officers' internal notes (Markdown). They never go to Luma, and Luma never writes them. */
    description: z.string().nullable(),
    /** The public description on Luma, while Luma Plus is in force. Null: nobody ever wrote one; "": cleared. */
    lumaDescription: z.string().nullable(),
    /** TODO(notion): placeholder is true while the NotionSync stub is in use (no page exists). */
    notion: z.object({ url: z.string().nullable(), placeholder: z.boolean() }),
    updatedAt: IsoDateTime,
    /** The host officers, lead first. */
    hostProfiles: z.array(HostProfile),
    luma: LumaView,
  }),
  /** Purchase requests linked to this event. */
  requests: z.array(z.lazy(() => PurchaseRequestListItem)),
  spentCents: Cents,
  /** Every design request made for this event, delivered ones too. */
  designRequests: z.array(z.lazy(() => z.object({ id: Id, title: z.string(), stage: DesignStage }))),
});
export type EventDetailResponse = z.infer<typeof EventDetailResponse>;

/** GET /api/events/:id/metrics — chart data. */
export const EventMetricsResponse = z.object({
  eventId: Id,
  totals: EventCounts,
  /** Cumulative registrations by day up to the event date. */
  registrationsByDay: z.array(z.object({ date: IsoDate, cumulative: z.number().int().nonnegative() })),
  /** Reflections received by day after the event. */
  reflectionsByDay: z.array(z.object({ date: IsoDate, count: z.number().int().nonnegative() })),
});
export type EventMetricsResponse = z.infer<typeof EventMetricsResponse>;

/** A stored link (event, item, Luma): absolute http(s) only, like the server's validate.IsURL. */
export const HttpUrl = z.url({ protocol: /^https?$/ });

/** POST /api/events (create manually) and PATCH /api/events/:id (all fields optional). */
export const EventUpsertRequest = z.object({
  name: z.string().trim().min(1).max(200),
  startsAt: IsoDateTime.nullable().optional(),
  tentativeFrom: IsoDate.nullable().optional(), tentativeTo: IsoDate.nullable().optional(),
  endsAt: IsoDateTime.nullable().optional(),
  location: z.string().max(200).nullable().optional(),
  url: HttpUrl.nullable().optional(),
  lumaId: z.string().max(100).nullable().optional(),
  /** The lead, always a host. Defaults to the caller on create; it can be changed but not cleared. */
  hostUserId: Id.optional(),
  /** Host teams, replacing the stored ones. Without it, hostSubteamId sets the first team. At least one is required on create, and on update when the event has none (except a status-only change); it cannot be cleared. */
  hostTeamIds: z.array(Id).max(20).optional(),
  /** Host officers, replacing the stored ones; the lead is always added. */
  hostOfficerIds: z.array(Id).max(50).optional(),
  /** Defaults to draft on create. */
  status: EventStatus.optional(),
  /** The officers' internal notes, as Markdown. Never sent to Luma. */
  description: z.string().max(20000).nullable().optional(),
  /** The public description on Luma, as Markdown. Luma Plus sends it; on other plans it is only kept. Empty clears it on Luma too, unless nobody ever wrote one. */
  lumaDescription: z.string().max(5000).nullable().optional(),
  /** The stored text a new description was written from: 409 when the event holds another by now. */
  descriptionWas: z.string().max(20000).nullable().optional(),
  /** The same for lumaDescription. */
  lumaDescriptionWas: z.string().max(5000).nullable().optional(),
  capacity: z.number().int().min(1).max(100000).nullable().optional(),
  hostSubteamId: Id.nullable().optional(),
  lumaUrl: LumaEventUrl.nullable().optional(),
  /** Defaults to unknown on create. Setting not_needed needs Handles design requests or being the event's host (403 otherwise). */
  designNeed: DesignNeed.optional(),
  /** This event has no Luma page, whatever the plan. On Free a new event needs lumaUrl otherwise. */
  noLuma: z.boolean().optional(),
});
export type EventUpsertRequest = z.infer<typeof EventUpsertRequest>;
export const EventPatchRequest = EventUpsertRequest.partial();
export type EventPatchRequest = z.infer<typeof EventPatchRequest>;

export const EventUpsertResponse = z.object({ event: EventListItem });
export type EventUpsertResponse = z.infer<typeof EventUpsertResponse>;

// ───────────────────────────── CSV import ─────────────────────────────

/**
 * POST /api/events/import — multipart/form-data with these text fields plus `file` (CSV,
 * ≤ 5 MB). `dryRun=true` validates and returns the same report without writing.
 * Luma guest export: one CSV per event (eventId, or lumaEventId/eventName to create one).
 */
export const CsvImportFields = z.object({
  kind: z.enum(CSV_IMPORT_KINDS),
  eventId: Id.optional(),
  /** Create or match an event by Luma id when importing a fresh guest export. */
  lumaEventId: z.string().optional(),
  eventName: z.string().optional(),
  eventStartsAt: IsoDateTime.optional(),
  dryRun: z.enum(['true', 'false']).default('false').transform((v) => v === 'true'),
});
export type CsvImportFields = z.infer<typeof CsvImportFields>;

/** A guest whose full name (not email) is one member's, waiting for an officer. Until then they count as an attendee. */
export const MatchReview = z.object({
  /** Null in a preview: there is nothing saved to answer yet. */
  id: Id.nullable(),
  email: z.string(),
  guestName: z.string(),
  /** Events in the attendee's history, which move to the member on a yes. */
  events: z.number().int().nonnegative(),
  member: z.object({ id: MemberId, name: z.string(), email: z.string().nullable(), joinDate: z.string() }),
  /** Opens the guest's own page; null in a preview. */
  attendeeId: Id.nullable().default(null),
});
export type MatchReview = z.infer<typeof MatchReview>;

/** A new event with the title and day of events already here. A file waits for an officer; the ingest API does not, and its event is listed. */
export const EventHold = z.object({
  /** Null in a preview. */
  id: Id.nullable(),
  kind: z.enum(CSV_IMPORT_KINDS),
  /** Empty, with 0 rows, when the event was imported automatically. */
  fileName: z.string(),
  rows: z.number().int().nonnegative(),
  name: z.string(),
  startsAt: z.string(),
  /** The event the ingest API made, which only "different" answers. Null when a file waits. */
  eventId: Id.nullable(),
  /** The events it may be, oldest first, without those deleted or cancelled since. */
  candidates: z.array(z.object({ id: Id, name: z.string(), startsAt: z.string() })),
  createdBy: z.string().nullable(),
  createdAt: IsoDateTime,
});
export type EventHold = z.infer<typeof EventHold>;

export const CsvImportResponse = z.object({
  /** Null while there is no event: a preview of a new one, or a held import. */
  eventId: Id.nullable(),
  /** The event the file went into, or would. */
  event: z.object({ id: Id, name: z.string(), startsAt: z.string() }).nullable(),
  /** Set when the file goes there because an officer said this Luma event is that one, also when this request said it. `id` is the hold that "forget" takes back. */
  chosen: z.object({ id: Id, at: IsoDateTime, by: z.string().nullable() }).nullable(),
  kind: z.enum(CSV_IMPORT_KINDS),
  dryRun: z.boolean(),
  /**
   * already_imported: the event has this very file, so nothing changed (see previousImport).
   * discarded: an officer threw the held file away. separate: an automatically imported event
   * is confirmed as its own, or a "same event" answer was taken back; nothing was imported.
   */
  status: z.enum(['previewed', 'imported', 'held', 'already_imported', 'discarded', 'separate']),
  rows: z.number().int().nonnegative(),
  created: z.number().int().nonnegative(),
  updated: z.number().int().nonnegative(),
  skipped: z.number().int().nonnegative(),
  errors: z.array(z.object({ row: z.number().int().positive(), message: z.string() })),
  metrics: EventCounts,
  /** Guest files: every guest in one group. Null for reflections and held imports. */
  people: z
    .object({
      members: z.number().int().nonnegative(),
      reviews: z.number().int().nonnegative(),
      attendeesNew: z.number().int().nonnegative(),
      attendeesKnown: z.number().int().nonnegative(),
      alreadyImported: z.number().int().nonnegative(),
      /** Left out: members deleted for good, known by their Luma guest id. Absent when none. */
      erased: z.number().int().positive().optional(),
    })
    .nullable(),
  nameMatches: z.array(MatchReview),
  /** New attendees whose name several members have, so there is no one member to ask about. */
  sharedNames: z.array(z.object({ guestName: z.string(), email: z.string(), members: z.number().int().min(2) })),
  /** Preview of a new event: another event that day with at least half of the file's people. Only a notice; importing with its eventId and the lumaEventId sends every later import of that Luma event there too, until "forget". */
  similarEvent: z.object({ id: Id, name: z.string(), startsAt: z.string(), shared: z.number().int().positive(), people: z.number().int().positive() }).nullable(),
  hold: EventHold.nullable(),
  previousImport: z.object({ at: IsoDateTime, by: z.string().nullable() }).nullable(),
  /** Files that waited for the same answer and came in too, with how many new guests they had. Absent when none. */
  waiting: z.object({ files: z.number().int().positive(), guests: z.number().int().nonnegative() }).optional(),
});
export type CsvImportResponse = z.infer<typeof CsvImportResponse>;

/** POST /api/ingest/luma — service token with scope `ingest:luma` (future scraper agent). */
export const LumaIngestRequest = z.object({
  event: z.object({
    lumaId: z.string().min(1),
    name: z.string().min(1),
    startsAt: IsoDateTime,
    endsAt: IsoDateTime.nullable().optional(),
    location: z.string().nullable().optional(),
    url: HttpUrl.nullable().optional(),
  }),
  guests: z
    .array(
      z.object({
        email: z.email().transform((e) => e.toLowerCase()),
        name: z.string().nullable().optional(),
        lumaGuestId: z.string().nullable().optional(),
        approvalStatus: z.string().nullable().optional(),
        registeredAt: IsoDateTime.nullable().optional(),
        checkedInAt: IsoDateTime.nullable().optional(),
      }),
    )
    .max(5000),
});
export type LumaIngestRequest = z.infer<typeof LumaIngestRequest>;
export const LumaIngestResponse = CsvImportResponse.omit({ event: true, chosen: true, kind: true, dryRun: true, status: true, people: true, nameMatches: true, sharedNames: true, similarEvent: true, hold: true, previousImport: true, waiting: true }).extend({ eventId: Id });
export type LumaIngestResponse = z.infer<typeof LumaIngestResponse>;

// ───────────────────────────── People > Analytics ─────────────────────────────
// Read-only, for every officer. The definitions are in docs/api.md, People analytics.

const AnalyticsTermKey = z.string().regex(/^(spring|summer|fall)-20\d\d$/);
/** months: the period, the last 1 to 24 months up to today. officers=out leaves out people with an active officer account. */
export const AnalyticsQuery = z.object({ months: QueryInt.min(1).max(24).default(3), officers: z.enum(['out']).optional() });
export type AnalyticsQuery = z.infer<typeof AnalyticsQuery>;

const Count = z.number().int().nonnegative();
/** n of a whole. rate is null with fewer than 10 people to count: never a 0% of nothing. */
export const AnalyticsShare = z.object({ n: Count, of: Count, rate: z.number().nullable() });
export type AnalyticsShare = z.infer<typeof AnalyticsShare>;
/** What a part covers, and what the dashboard can't know. */
export const AnalyticsScope = z.object({
  /** The period and its first and last dates; the last one is today. */
  months: z.number().int(),
  from: z.string(),
  to: z.string(),
  currentTerm: AnalyticsTermKey,
  /** The fewest people a percentage is given for. */
  minPeople: Count,
  /** How many people officers=out left out; null without it. */
  officersLeftOut: Count.nullable(),
  /** The period's past events, and those of them with a check-in. */
  events: Count,
  checkedIn: Count,
  /** The date of the earliest visit on record; null before the first check-in. */
  firstCheckInOn: z.string().nullable(),
  /** Attendees who may be a member until an officer decides. */
  pendingMatches: Count,
  /** Check-ins of deleted people: in event totals, in no figure about people. */
  erasedCheckIns: Count,
  /** Check-ins at events without a date, so in no term and no period. */
  undatedCheckIns: Count,
});
export type AnalyticsScope = z.infer<typeof AnalyticsScope>;

export const AnalyticsPersonKind = z.enum(['member', 'attendee']);
function validAnalyticsId({ kind, id }: { kind: string | null; id: string | null }) {
  return kind === 'member' || id === null || Id.safeParse(id).success;
}
export const AnalyticsPerson = z.object({
  /** Today: what their record is. */
  kind: AnalyticsPersonKind,
  id: MemberId,
  name: z.string(),
  /** All their check-ins, and those in the list's own period or term. */
  visits: Count,
  visitsThen: Count,
  lastVisit: z.string().nullable(),
  joinedOn: z.string().nullable(),
  mayBeMember: z.boolean(),
  /** Null for people without Admin, and for attendees. */
  potentialAlum: z.boolean().nullable(),
}).refine(validAnalyticsId, { path: ['id'] });
export type AnalyticsPerson = z.infer<typeof AnalyticsPerson>;

const AnalyticsVisits = z.enum(['1', '2', '3-5', '6+']);
/** GET /api/analytics/attendance — active people and visit frequency in the period, active people and retention per term, lapsed regulars. */
export const AnalyticsAttendanceResponse = z.object({
  scope: AnalyticsScope,
  active: z.object({ members: Count, attendees: Count }),
  /** The terms the period touches, each counted whole, oldest first. returned: of the people active in `from` (the term before), those active in this one too. */
  terms: z.array(z.object({ term: AnalyticsTermKey, from: AnalyticsTermKey, members: Count, attendees: Count, returned: z.object({ members: AnalyticsShare, everyone: AnalyticsShare }) })),
  frequency: z.array(z.object({ visits: AnalyticsVisits, members: Count, attendees: Count })),
  /** The total, and the first few people. */
  lapsed: z.object({ total: Count, people: z.array(AnalyticsPerson) }),
});
export type AnalyticsAttendanceResponse = z.infer<typeof AnalyticsAttendanceResponse>;

/** GET /api/analytics/growth — members over time, members who never came. Removed members are in none of it. */
export const AnalyticsGrowthResponse = z.object({
  scope: AnalyticsScope,
  /** The calendar months the period touches, oldest first. The first and the last can be part of a month. */
  months: z.array(
    z.object({
      from: z.string(),
      to: z.string(),
      newMembers: Count,
      /** All who had joined by its end. */
      members: Count,
      /** Of the new members, those without a check-in to this day. */
      neverCame: Count,
    }),
  ),
  members: Count,
  /** Members whose join date can't be read or has yet to come: in `members`, in no month. */
  noJoinDate: Count,
  neverCame: AnalyticsShare,
  neverCameNoDate: Count,
  /** The last member sync failed, so the directory may be out of date. */
  syncFailed: z.boolean(),
});
export type AnalyticsGrowthResponse = z.infer<typeof AnalyticsGrowthResponse>;

export const AnalyticsEvent = z.object({
  id: Id,
  name: z.string(),
  startsAt: z.string(),
  registered: Count,
  attended: Count,
  /** Null without a recorded check-in: not known, not 0%. */
  showUp: AnalyticsShare.nullable(),
  firstTimers: Count,
  /** The check-ins by people who were a member that day; null without a check-in. */
  members: AnalyticsShare.nullable(),
  /** The checked-in guests who answered the survey; null without an answer. */
  reflected: AnalyticsShare.nullable(),
  hosts: z.array(z.object({
    name: z.string(), kind: AnalyticsPersonKind.nullable(), id: MemberId.nullable(),
  }).refine(validAnalyticsId, { path: ['id'] })),
});
export type AnalyticsEvent = z.infer<typeof AnalyticsEvent>;
/** GET /api/analytics/events — the period's past events, newest first. */
export const AnalyticsEventsResponse = z.object({
  scope: AnalyticsScope,
  events: z.array(AnalyticsEvent),
  showUpLine: z.number(),
  /** The events with a check-in, added up. */
  showUp: z.object({ events: Count, attended: Count, registered: Count, rate: z.number().nullable() }),
});
export type AnalyticsEventsResponse = z.infer<typeof AnalyticsEventsResponse>;

export const AnalyticsList = z.enum(['active', 'returned', 'not-returned', 'visits', 'lapsed', 'joined', 'members', 'never-came', 'event-registered', 'event-attended', 'event-no-show', 'event-first-timers', 'event-reflected']);
export type AnalyticsList = z.infer<typeof AnalyticsList>;
/** GET /api/analytics/people — who is behind a number. `visits` goes with list=visits, `event` with the event lists. `kind` is what people were then: a member from the join date on. `term` puts the lists about one term in it. `from` and `to` are join dates for joined, members (`to`) and never-came, which also takes joined=unknown. */
export const AnalyticsPeopleQuery = AnalyticsQuery.extend({
  list: AnalyticsList,
  kind: AnalyticsPersonKind.optional(),
  visits: AnalyticsVisits.optional(),
  term: AnalyticsTermKey.optional(),
  from: IsoDate.optional(),
  to: IsoDate.optional(),
  joined: z.enum(['unknown']).optional(),
  event: Id.optional(),
  limit: QueryInt.min(1).max(200).default(50),
  offset: QueryInt.min(0).max(1_000_000).default(0),
});
export type AnalyticsPeopleQuery = z.infer<typeof AnalyticsPeopleQuery>;
/** total = named + removed + erased. Removed members and deleted people are counted, never named. */
export const AnalyticsPeopleResponse = z.object({
  event: z.object({ id: Id, name: z.string() }).nullable(),
  total: Count,
  named: Count,
  removed: Count,
  erased: Count,
  limit: z.number().int(),
  offset: z.number().int(),
  items: z.array(AnalyticsPerson),
});
export type AnalyticsPeopleResponse = z.infer<typeof AnalyticsPeopleResponse>;

/** GET /api/people/reviews — name matches and possible duplicate events waiting for an officer. */
export const PeopleReviewsResponse = z.object({ matches: z.array(MatchReview), holds: z.array(EventHold) });
export type PeopleReviewsResponse = z.infer<typeof PeopleReviewsResponse>;

/** POST /api/people/reviews/:id — confirm (needs edit_officers): it's them, and their history moves to the member. reject: not them, never asked again. */
export const MatchReviewDecision = z.object({ decision: z.enum(['confirm', 'reject']) });
export type MatchReviewDecision = z.infer<typeof MatchReviewDecision>;

/**
 * POST /api/people/holds/:id — same: import into `eventId`, one of the candidates. different:
 * import into a new event. discard: delete the held file. The first two settle every file
 * waiting for the same Luma event. forget: take back a "same event" answer (`chosen.id`), so
 * later imports no longer go into that event; what was imported stays.
 */
export const EventHoldDecision = z.object({ decision: z.enum(['same', 'different', 'discard', 'forget']), eventId: Id.optional() });
export type EventHoldDecision = z.infer<typeof EventHoldDecision>;

// ───────────────────────────── Purchase requests ─────────────────────────────

export const Attachment = z.object({
  id: Id,
  kind: AttachmentKind,
  filename: z.string(),
  mimeType: z.string(),
  sizeBytes: z.number().int().nonnegative(),
  storage: z.enum(STORAGE_BACKENDS),
  /** /api/attachments/:id, the authorized download (never a Drive link); null for viewers who may not open it. */
  url: z.string().nullable(),
  uploadedBy: UserSummary,
  createdAt: IsoDateTime,
});
export type Attachment = z.infer<typeof Attachment>;

export const Approval = z.object({
  id: Id,
  director: UserSummary,
  decision: z.enum(APPROVAL_DECISIONS),
  comment: z.string().nullable(),
  createdAt: IsoDateTime,
});
export type Approval = z.infer<typeof Approval>;

export const PurchaseRequestListItem = z.object({
  id: Id,
  number: z.string(),
  title: z.string(),
  vendor: z.string(),
  type: PurchaseType,
  status: PurchaseStatus,
  totalCents: NonNegCents,
  requester: UserSummary,
  expenseAccount: AccountOption.pick({ id: true, code: true, name: true }),
  fund: FundOption.pick({ id: true, code: true, name: true }),
  eventId: Id.nullable(),
  /** Optional date-only purchase deadline ("needed by"). */
  neededBy: IsoDate.nullable(),
  submittedAt: IsoDateTime.nullable(),
  updatedAt: IsoDateTime,
});
export type PurchaseRequestListItem = z.infer<typeof PurchaseRequestListItem>;

/** GET /api/requests — every officer can read every submitted request (scope=all); a draft, only its requester and people with Approve purchases. `mine` is the default tab. */
export const PurchaseRequestsListQuery = PageQuery.extend({
  scope: z.enum(['mine', 'all']).default('mine'),
  status: z
    .union([PurchaseStatus, z.literal('pending')])
    .optional()
    .describe('`pending` = submitted (awaiting someone with Approve purchases)'),
  eventId: Id.optional(),
  q: z.string().max(100).optional(),
  /** `deadline` lists only requests with a needed-by date, soonest first. */
  sort: z.enum(['newest', 'deadline']).default('newest'),
});
export type PurchaseRequestsListQuery = z.infer<typeof PurchaseRequestsListQuery>;

export const PurchaseRequestsListResponse = page(PurchaseRequestListItem).extend({
  /** Counts per status for tab badges, over the same scope. */
  counts: z.partialRecord(PurchaseStatus, z.number().int().nonnegative()),
});
export type PurchaseRequestsListResponse = z.infer<typeof PurchaseRequestsListResponse>;

const PurchaseRequestFields = z.object({
  type: PurchaseType,
  title: z.string().trim().min(1).max(200),
  vendor: z.string().trim().min(1).max(200),
  itemUrl: HttpUrl.nullable().optional(),
  quantity: z.number().int().min(1).max(10_000),
  unitCostCents: NonNegCents,
  taxShipCents: NonNegCents.default(0),
  expenseAccountId: Id,
  fundId: Id,
  eventId: Id.nullable().optional(),
  functionalClass: FunctionalClass.default('program'),
  justification: z.string().trim().min(1).max(4000),
  neededBy: IsoDate.nullable().optional(),
});

/**
 * POST /api/requests. The server computes totalCents (quantity × unitCost + taxShip).
 * `submit: true` creates and submits in one step; otherwise it is saved as a draft.
 */
export const PurchaseRequestCreateRequest = PurchaseRequestFields.extend({
  submit: z.boolean().default(false),
});
export type PurchaseRequestCreateRequest = z.infer<typeof PurchaseRequestCreateRequest>;

/** PATCH /api/requests/:id — drafts only (409 otherwise). */
export const PurchaseRequestUpdateRequest = PurchaseRequestFields.partial().extend({
  // Zod 4 applies defaults inside optional fields; PATCH must preserve omitted values.
  taxShipCents: NonNegCents.optional(),
  functionalClass: FunctionalClass.optional(),
});
export type PurchaseRequestUpdateRequest = z.infer<typeof PurchaseRequestUpdateRequest>;

export const PurchaseRequestDetail = PurchaseRequestListItem.extend({
  itemUrl: z.string().nullable(),
  quantity: z.number().int().positive(),
  unitCostCents: NonNegCents,
  taxShipCents: NonNegCents,
  /** Set at settlement (fulfilled / reimbursed); the amount actually posted. totalCents stays the approved estimate. */
  actualTotalCents: NonNegCents.nullable(),
  functionalClass: FunctionalClass,
  justification: z.string(),
  event: z.object({ id: Id, name: z.string() }).nullable(),
  decidedAt: IsoDateTime.nullable(),
  createdAt: IsoDateTime,
  approvals: z.array(Approval),
  attachments: z.array(Attachment),
  /** Journal entries posted for this request (fulfilment / reimbursement). */
  journalEntryIds: z.array(Id),
  /** Status moves the current user may make right now (drives the action buttons). */
  allowedTransitions: z.array(PurchaseStatus),
  /** Whether the current user may edit (draft + requester). */
  canEdit: z.boolean(),
  /**
   * Most this viewer may record as the actual total when settling (approved estimate plus
   * the agent tolerance). null when they cannot settle, or are an owner (uncapped).
   */
  maxSettlementCents: z.number().int().nullable(),
  /**
   * This viewer may approve purchases, but a service token they created filed the request, so another
   * approver must approve, settle or close it.
   */
  otherApproverNeeded: z.boolean(),
  /**
   * Set while the purchasing agent's settlement is held for review (it reported more
   * than the approved estimate plus tolerance). Someone with Approve purchases clears it
   * by moving the request with POST /transition; settling above that limit needs an owner.
   */
  settlementHold: z
    .object({ attemptedCents: NonNegCents, approvedCents: NonNegCents, reason: z.string(), heldAt: IsoDateTime })
    .nullable(),
});
export type PurchaseRequestDetail = z.infer<typeof PurchaseRequestDetail>;

/** Response of GET/POST/PATCH /api/requests/:id and every action endpoint. */
export const PurchaseRequestResponse = z.object({ request: PurchaseRequestDetail });
export type PurchaseRequestResponse = z.infer<typeof PurchaseRequestResponse>;

/** POST /api/requests/:id/approve | /deny (Approve purchases). A comment is required to deny. */
export const PurchaseDecisionRequest = z.object({
  comment: z.string().trim().max(2000).optional(),
});
export type PurchaseDecisionRequest = z.infer<typeof PurchaseDecisionRequest>;
export const PurchaseDenyRequest = z.object({ comment: z.string().trim().min(1).max(2000) });
export type PurchaseDenyRequest = z.infer<typeof PurchaseDenyRequest>;

const TransitionComment = z.string().trim().max(2000).optional();

/**
 * Settlement: what was actually paid. Moving to `fulfilled` (club purchase) or
 * `reimbursed` (reimbursement) posts the journal entry for **actualTotalCents**, not the
 * approved estimate (`totalCents`); the encumbrance for the estimate is released at the
 * same time. The actual amount may be lower or higher than the estimate (discounts,
 * shipping); both are kept on the request so the difference stays visible.
 */
export const PurchaseSettlement = z.object({
  actualTotalCents: NonNegCents,
  /** Receipts already uploaded via POST /api/requests/:id/attachments. */
  attachmentIds: z.array(Id).max(20).default([]),
  /** e.g. order number from the vendor. */
  orderReference: z.string().trim().max(200).optional(),
  comment: TransitionComment,
});
export type PurchaseSettlement = z.infer<typeof PurchaseSettlement>;

/**
 * POST /api/requests/:id/transition — later lifecycle moves (Approve purchases). The body is
 * discriminated on `to`: the two posting moves (`fulfilled`, `reimbursed`) require a
 * PurchaseSettlement; the others take an optional comment.
 */
export const PurchaseTransitionRequest = z.discriminatedUnion('to', [
  // Back from being bought (purchase fell through or a stale agent claim); not a decision.
  z.object({ to: z.literal('approved'), comment: TransitionComment }),
  z.object({ to: z.literal('fulfilling'), comment: TransitionComment }),
  PurchaseSettlement.extend({ to: z.literal('fulfilled') }),
  PurchaseSettlement.extend({ to: z.literal('reimbursed') }),
  z.object({ to: z.literal('closed'), comment: TransitionComment }),
  z.object({ to: z.literal('cancelled'), comment: TransitionComment }),
]);
export type PurchaseTransitionRequest = z.infer<typeof PurchaseTransitionRequest>;

/** POST /api/requests/:id/attachments — multipart: `file` (≤ 10 MB; pdf/png/jpeg/heic/webp) + these fields. */
export const AttachmentUploadFields = z.object({ kind: AttachmentKind.default('receipt') });
export type AttachmentUploadFields = z.infer<typeof AttachmentUploadFields>;
export const AttachmentUploadResponse = z.object({ attachment: Attachment });
export type AttachmentUploadResponse = z.infer<typeof AttachmentUploadResponse>;

export { ATTACHMENT_MAX_BYTES, ATTACHMENT_MIME_TYPES, CSV_MAX_BYTES };

// ───────────────────────────── Finance ─────────────────────────────

export const FinanceQuery = z.object({
  fiscalYear: QueryInt.pipe(FiscalYear).optional(),
  /** Report "as of" / period end; defaults to today. */
  asOf: IsoDate.optional(),
  fundId: Id.optional(),
});
export type FinanceQuery = z.infer<typeof FinanceQuery>;

const FinanceCategory = z.object({
  account: AccountOption.pick({ id: true, code: true, name: true }),
  budgetCents: NonNegCents,
  spentCents: Cents,
  committedCents: NonNegCents,
  remainingCents: Cents,
});

/** GET /api/finance/summary — what officers see on /finance. */
export const FinanceSummaryResponse = z.object({
  fiscalYear: FiscalYear,
  asOf: IsoDate,
  totals: z.object({
    budgetCents: NonNegCents,
    spentCents: Cents,
    committedCents: NonNegCents,
    remainingCents: Cents,
  }),
  byCategory: z.array(FinanceCategory),
  /** With `fundId`: the all-funds budget lines, with every fund's figures, outside `totals` and `byCategory`. Else empty. */
  allFunds: z.array(FinanceCategory),
  funds: z.array(
    FundOption.extend({ balanceCents: Cents, awardedCents: NonNegCents.nullable(), endDate: IsoDate.nullable() }),
  ),
});
export type FinanceSummaryResponse = z.infer<typeof FinanceSummaryResponse>;

const ReportMeta = z.object({
  fiscalYear: FiscalYear,
  from: IsoDate,
  asOf: IsoDate,
  generatedAt: IsoDateTime,
  fundId: Id.nullable(),
});

const AccountRef = AccountOption.pick({ id: true, code: true, name: true, type: true, form990Line: true });

export const TrialBalanceReport = ReportMeta.extend({
  report: z.literal('trial-balance'),
  rows: z.array(z.object({ account: AccountRef, debitCents: NonNegCents, creditCents: NonNegCents })),
  totals: z.object({ debitCents: NonNegCents, creditCents: NonNegCents }),
});

const ActivityRow = z.object({
  account: AccountRef,
  withoutDonorCents: Cents,
  withDonorCents: Cents,
  totalCents: Cents,
});
export const StatementOfActivitiesReport = ReportMeta.extend({
  report: z.literal('statement-of-activities'),
  revenue: z.array(ActivityRow),
  /** Net assets released from restriction (reclassification). */
  releasesCents: Cents,
  expenses: z.array(ActivityRow),
  changeInNetAssets: z.object({ withoutDonorCents: Cents, withDonorCents: Cents, totalCents: Cents }),
  netAssetsBeginning: z.object({ withoutDonorCents: Cents, withDonorCents: Cents, totalCents: Cents }),
  netAssetsEnding: z.object({ withoutDonorCents: Cents, withDonorCents: Cents, totalCents: Cents }),
});

const BalanceRow = z.object({ account: AccountRef, balanceCents: Cents });
export const StatementOfFinancialPositionReport = ReportMeta.extend({
  report: z.literal('statement-of-financial-position'),
  assets: z.array(BalanceRow),
  liabilities: z.array(BalanceRow),
  netAssets: z.object({ withoutDonorCents: Cents, withDonorCents: Cents }),
  totals: z.object({
    assetsCents: Cents,
    liabilitiesCents: Cents,
    netAssetsCents: Cents,
    /** Must be true: assets = liabilities + net assets. */
    balanced: z.boolean(),
  }),
});

export const StatementOfFunctionalExpensesReport = ReportMeta.extend({
  report: z.literal('statement-of-functional-expenses'),
  rows: z.array(
    z.object({
      account: AccountRef,
      programCents: Cents,
      mgmtGeneralCents: Cents,
      fundraisingCents: Cents,
      totalCents: Cents,
    }),
  ),
  totals: z.object({
    programCents: Cents,
    mgmtGeneralCents: Cents,
    fundraisingCents: Cents,
    totalCents: Cents,
  }),
});

export const BudgetVsActualReport = ReportMeta.extend({
  report: z.literal('budget-vs-actual'),
  /** `fund` null is an all-funds line. With `fundId` it comes last, with every fund's figures, outside `totals`. */
  rows: z.array(
    z.object({
      account: AccountRef,
      fund: FundOption.pick({ id: true, code: true, name: true }).nullable(),
      budgetCents: NonNegCents,
      actualCents: Cents,
      committedCents: NonNegCents,
      varianceCents: Cents,
      /** actual / budget, null when budget is 0. Not bounded to 1 (over budget > 1). */
      usedRate: z.number().nonnegative().nullable(),
    }),
  ),
  totals: z.object({ budgetCents: NonNegCents, actualCents: Cents, committedCents: NonNegCents, varianceCents: Cents }),
});

export const FundBalancesReport = ReportMeta.extend({
  report: z.literal('fund-balances'),
  rows: z.array(
    z.object({
      fund: FundOption,
      beginningCents: Cents,
      additionsCents: Cents,
      releasesCents: Cents,
      expensesCents: Cents,
      endingCents: Cents,
      restrictedEndingCents: Cents,
      unrestrictedEndingCents: Cents,
    }),
  ),
});

/**
 * GET /api/finance/reports/:report — JSON by default; `?format=csv` returns text/csv
 * with a Content-Disposition filename. Officers may read OFFICER_FINANCE_REPORTS only.
 */
export const FinanceReportQuery = FinanceQuery.extend({ format: z.enum(['json', 'csv']).default('json') });
export type FinanceReportQuery = z.infer<typeof FinanceReportQuery>;

export const Form990Report = ReportMeta.extend({
  report: z.literal('form-990'),
  rows: z.array(z.object({ part: z.enum(['VIII', 'IX']), line: z.string(), totalCents: Cents, programCents: Cents, mgmtGeneralCents: Cents, fundraisingCents: Cents })),
  /** Totals over mapped lines: Part VIII line 12 (total revenue) and Part IX line 25 (total functional expenses). */
  totals: z.object({
    partVIIILine12Cents: Cents,
    partIXLine25: z.object({ totalCents: Cents, programCents: Cents, mgmtGeneralCents: Cents, fundraisingCents: Cents }),
  }),
  /** Line 1g memo: noncash (in-kind, stock) contributions already included in lines 1a–1f. */
  line1gNoncashCents: Cents,
  /** Revenue/expense accounts with no 990 mapping; their amounts are NOT in the totals above. */
  unmappedAccounts: z.array(z.object({ account: AccountRef, totalCents: Cents })),
});
export type Form990Report = z.infer<typeof Form990Report>;

export const FinanceReportResponse = z.discriminatedUnion('report', [
  TrialBalanceReport,
  StatementOfActivitiesReport,
  StatementOfFinancialPositionReport,
  StatementOfFunctionalExpensesReport,
  BudgetVsActualReport,
  FundBalancesReport,
  Form990Report,
]);
export type FinanceReportResponse = z.infer<typeof FinanceReportResponse>;

/** GET /api/finance/budgets?fiscalYear= */
export const BudgetLine = z.object({
  id: Id,
  fiscalYear: FiscalYear,
  account: AccountOption.pick({ id: true, code: true, name: true }),
  fund: FundOption.pick({ id: true, code: true, name: true }).nullable(),
  amountCents: NonNegCents,
  notes: z.string().nullable(),
});
export type BudgetLine = z.infer<typeof BudgetLine>;
/** `version` names the year's stored lines, all of them even with `fundId`: send it back with a save. */
export const BudgetsResponse = z.object({ fiscalYear: FiscalYear, version: z.string(), lines: z.array(BudgetLine) });
export type BudgetsResponse = z.infer<typeof BudgetsResponse>;

/** PUT /api/finance/budgets (Approve purchases) — replaces the whole fiscal year's budget: start from GET without `fundId`. */
export const BudgetsUpsertRequest = z.object({
  fiscalYear: FiscalYear,
  version: Id.describe('The `version` of the budget these lines were edited from: read the budget first (GET budgets) and send its version. 400 without it, 409 when the budget has changed since; then nothing is saved.'),
  lines: z
    .array(
      z.object({
        accountId: Id,
        fundId: Id.nullable(),
        amountCents: NonNegCents,
        notes: z.string().max(500).nullable().optional(),
      }),
    )
    .max(500),
});
export type BudgetsUpsertRequest = z.infer<typeof BudgetsUpsertRequest>;

/** GET /api/finance/periods (Approve purchases) */
export const FiscalPeriodsResponse = z.object({
  periods: z.array(
    z.object({
      id: Id,
      fiscalYear: FiscalYear,
      name: z.string(),
      startDate: IsoDate,
      endDate: IsoDate,
      status: z.enum(FISCAL_PERIOD_STATUSES),
    }),
  ),
});
export type FiscalPeriodsResponse = z.infer<typeof FiscalPeriodsResponse>;
export type FinancePeriod = FiscalPeriodsResponse['periods'][number];

/** POST /api/finance/periods (Approve purchases) — creates the 12 monthly periods of a fiscal year that has none. */
export const FiscalYearPeriodsCreateRequest = z.object({ fiscalYear: FiscalYear });
export type FiscalYearPeriodsCreateRequest = z.infer<typeof FiscalYearPeriodsCreateRequest>;

/**
 * POST /api/finance/periods/:id/close (Approve purchases) — open → closed or locked, closed → locked.
 * Closed and locked periods reject new entries; neither can reopen.
 */
export const FiscalPeriodCloseRequest = z.object({ to: z.enum(['closed', 'locked']) });
export type FiscalPeriodCloseRequest = z.infer<typeof FiscalPeriodCloseRequest>;

/** GET /api/finance/accounts (Approve purchases) — chart of accounts with 990 mapping. */
export const ChartOfAccountsResponse = z.object({
  accounts: z.array(
    AccountOption.extend({
      form990Part: z.enum(FORM990_PARTS).nullable(),
      form990Label: z.string().nullable(),
      restriction: Restriction.nullable(),
      budgetable: z.boolean(),
      active: z.boolean(),
    }),
  ),
});
export type ChartOfAccountsResponse = z.infer<typeof ChartOfAccountsResponse>;

// ───────────────────────────── Admin: users ─────────────────────────────

/**
 * An email address as the sign-in email rules store it: trimmed and lower-case. The sign-in
 * email (accessEmail in responses) is where Cloudflare Access sends a person's one-time code.
 * It is derived, never typed: the school email, or the personal email when an admin ticks
 * "Use personal email for sign-in". It is unique across accounts and pending invites. While
 * the Access sync is configured, the dashboard keeps its own Access group in step with these
 * emails; without it the email is only stored.
 */
export const AccessEmail = z.email().max(254);

/**
 * The emails a sign-in email is derived from. `schoolEmail` is the sign-in email unless
 * `usePersonalEmail` is true, in which case `personalEmail` is.
 * `usePersonalEmail` needs a personal email (400), is set only by someone who may change
 * that person's sign-in email (403), and never by the person for themself (403). The school
 * email cannot be emptied for an active person or an open invite, and the personal email
 * cannot be emptied while it is in use (400).
 */
const SignInEmailFields = {
  schoolEmail: AccessEmail.nullable().optional(),
  personalEmail: AccessEmail.nullable().optional(),
  usePersonalEmail: z.boolean().optional(),
};

/** A person's Cloudflare access as someone with Edit officers sees it (Officers page chip), or, on an invite, with Invite and add officers. */
export const AccessStateName = z.enum(['sync_off', 'no_email', 'paused', 'not_started', 'has_access', 'adding', 'removing', 'waiting', 'held', 'removed_by_hand', 'by_hand', 'unmanaged_in_group', 'not_checked', 'none']);
export type AccessStateName = z.infer<typeof AccessStateName>;
export const AccessState = z.object({ email: z.string().nullable(), state: AccessStateName, detail: z.string().optional() });
export type AccessState = z.infer<typeof AccessState>;
/** Where a wanted email comes from: invite emails grant access before anyone signs in. */
export const AccessSource = z.enum(['account', 'invite', 'expired_invite']);
export const AccessSyncItem = z.object({
  email: z.string(), name: z.string().optional(), source: AccessSource.optional(), inviteId: z.string().optional(), invitedBy: z.string().optional(),
  /** They wait in this group invite (then without inviteId). */
  groupId: z.string().optional(),
  /** Other people's emails this one is a plus-address or dot variant of. */
  aliasOf: z.array(z.string()).optional(),
  note: z.string().optional(),
  /** A removal of an email the dashboard added for an account (counts toward the hold). */
  account: z.boolean().optional(),
  /** An owner took this email over: it was in the group with no record (for example after a restore). */
  takenOver: z.boolean().optional(),
});
export type AccessSyncItem = z.infer<typeof AccessSyncItem>;
/** scope: all (nothing is written), removals (additions go on), account_removals (only removals of account emails wait) or group_adds (only the people of group invites wait). */
export const AccessSyncHold = z.object({ guard: z.string(), reason: z.string(), scope: z.enum(['all', 'removals', 'account_removals', 'group_adds']), approvable: z.boolean() });
export type AccessSyncHold = z.infer<typeof AccessSyncHold>;
export const AccessSyncPlan = z.object({
  adds: z.array(AccessSyncItem), removes: z.array(AccessSyncItem), kept: z.array(AccessSyncItem), missing: z.array(AccessSyncItem),
  byHand: z.array(z.string()), unrecorded: z.array(z.string()), holds: z.array(AccessSyncHold),
  drift: z.boolean(), preview: z.boolean(), rulesBefore: z.number().int(), rulesAfter: z.number().int(), groupFingerprint: z.string(), fingerprint: z.string(),
  /** Include rules that aren't plain emails (everyone, an email domain…): counted, not listed. */
  nonEmailRules: z.number().int(),
});
export type AccessSyncPlan = z.infer<typeof AccessSyncPlan>;
/** A pending invite whose email is in the dashboard's group: access granted before anyone signed in. */
export const AccessInviteGrant = z.object({
  email: z.string(), name: z.string(), inviteId: z.string(), invitedBy: z.string().nullable(),
  /** Someone waiting in this group invite; inviteId is then their entry in it. */
  groupId: z.string().optional(),
  firstSentAt: IsoDateTime, expiresAt: IsoDateTime.nullable(),
  /** How many times it was reissued, each one keeping the email in the group another week. */
  reissues: z.number().int(),
  /** First sent more than 14 days ago. */
  longLived: z.boolean(),
});
export type AccessInviteGrant = z.infer<typeof AccessInviteGrant>;
/** An email in the dashboard's group that it has no record of, and what taking it over would lead to. */
export const AccessTakeOverCandidate = z.object({
  email: z.string(), name: z.string().optional(),
  /** Who it belongs to by the dashboard's records now. */
  match: z.enum(['active', 'invite', 'turned_off', 'nobody']),
  /** An owner's email: never removed. */
  owner: z.boolean().optional(),
  /** What the sync's next pass does once it is taken over. */
  outcome: z.enum(['stays', 'removed', 'kept']),
});
export type AccessTakeOverCandidate = z.infer<typeof AccessTakeOverCandidate>;
/** The owner take-over: what may be taken over (as of the last read of the group), and what was. */
export const AccessTakeOver = z.object({
  allowed: z.boolean(),
  refused: z.enum(['paused', 'not_started', 'no_read', 'read_failed', 'stale']).nullable(), reason: z.string().nullable(),
  readAt: IsoDateTime.nullable(), fingerprint: z.string(), max: z.number().int(),
  candidates: z.array(AccessTakeOverCandidate),
  takenOver: z.array(z.object({
    email: z.string(), by: z.string().nullable(), at: IsoDateTime, state: z.enum(['adding', 'added', 'removing', 'missing']),
    outcome: z.enum(['stays', 'removed', 'kept']),
    /** Who holds it now; releasing one an active account or invite holds reads the group first (not while paused). */
    match: z.enum(['active', 'invite', 'turned_off', 'nobody']),
    held: z.boolean(),
    /** The dashboard has since recorded this email as its own (added again, or confirmed in the group): it can't be released. */
    addedSince: z.boolean(),
    releasable: z.boolean(),
  })),
  /** Taken-over emails the sync removed in the last week: the way back is an access email or an invite. */
  removed: z.array(z.object({ email: z.string(), removedAt: IsoDateTime })),
});
export type AccessTakeOver = z.infer<typeof AccessTakeOver>;
/** GET /api/admin/access-sync — read with Approve sign-in changes; canManage says the viewer holds Approve sign-in changes. */
export const AccessSyncStatus = z.object({
  configured: z.boolean(), groupId: z.string().nullable(), groupName: z.string().nullable(), started: z.boolean(),
  paused: z.boolean(), pausedReason: z.string().nullable(), lastSuccessAt: IsoDateTime.nullable(), lastError: z.string().nullable(),
  failures: z.number().int(), failingSince: IsoDateTime.nullable(), failing: z.boolean(), drift: z.boolean(),
  plan: AccessSyncPlan.nullable(), plannedAt: IsoDateTime.nullable(),
  held: z.object({ plan: AccessSyncPlan, holds: z.array(AccessSyncHold), fingerprint: z.string(), approvable: z.boolean(), heldAt: IsoDateTime.nullable() }).nullable(),
  revocations: z.array(z.object({ email: z.string(), attempts: z.number().int(), lastError: z.string().nullable() })),
  token: z.object({ status: z.string(), expiresOn: IsoDateTime.nullable(), expiringSoon: z.boolean(), error: z.string().nullable() }).nullable(),
  noAccessEmail: z.number().int(), inviteGrants: z.array(AccessInviteGrant), canManage: z.boolean(),
  takeOver: AccessTakeOver.nullable(),
});
export type AccessSyncStatus = z.infer<typeof AccessSyncStatus>;
/** POST /api/admin/access-sync/approve — Approve sign-in changes; names the held plan they reviewed (409 if it changed). */
export const AccessSyncApproveRequest = z.object({ fingerprint: z.string().min(1).max(128) });
/** POST /api/admin/access-sync/drift-checked — Approve sign-in changes; names the group they checked, plan.groupFingerprint (409 if it changed). */
export const AccessSyncDriftCheckedRequest = z.object({ fingerprint: z.string().min(1).max(128) });
/** POST /api/admin/access-sync/restore — put back an email someone removed in Cloudflare by hand. */
export const AccessSyncRestoreRequest = z.object({ accessEmail: AccessEmail });
export const AccessSyncOkResponse = z.object({ ok: z.literal(true), paused: z.boolean().optional() });
/** POST /api/admin/access-sync/take-over/preview — owners; names the emails one by one and the list's fingerprint. */
export const AccessTakeOverPreviewRequest = z.object({ emails: z.array(z.string().min(1).max(254)).min(1).max(10), fingerprint: z.string().min(1).max(128) });
export const AccessTakeOverPreview = z.object({
  stays: z.array(AccessTakeOverCandidate), removed: z.array(AccessTakeOverCandidate), kept: z.array(AccessTakeOverCandidate),
  /** The next pass will hold these removals for approval by someone with Approve sign-in changes. */
  held: z.boolean(), holds: z.array(AccessSyncHold),
  confirmPhrase: z.string(),
  /** Names what this preview said; the take-over quotes it and is refused (preview_changed) if it would now differ. */
  previewFingerprint: z.string(),
});
export type AccessTakeOverPreview = z.infer<typeof AccessTakeOverPreview>;
/** POST /api/admin/access-sync/take-over — owners; confirm is the phrase the preview gave. */
export const AccessTakeOverRequest = AccessTakeOverPreviewRequest.extend({ previewFingerprint: z.string().min(1).max(128), confirm: z.string().max(64) });
export const AccessTakeOverResponse = z.object({ ok: z.literal(true), result: AccessTakeOverPreview });
/** A refused take-over or release: ApiError code bad_request, forbidden or conflict, with the reason in details. */
export const AccessTakeOverRefusal = z.object({
  reason: z.enum([
    'paused', 'not_started', 'no_read', 'read_failed', 'stale', 'no_emails', 'too_many', 'duplicate', 'not_in_group', 'already_recorded', 'placeholder',
    'list_changed', 'preview_changed', 'confirm', 'removed', 'not_taken_over', 'removing', 'added_since', 'removed_by_hand',
  ]),
});
/** POST /api/admin/access-sync/release — owners; a taken-over email back to "not recorded". */
export const AccessSyncReleaseRequest = z.object({ accessEmail: AccessEmail });
export const AdminUser = CurrentUser.extend({
  email: z.string().nullable(),
  schoolEmail: z.string().nullable(),
  personalEmail: z.string().nullable(),
  usePersonalEmail: z.boolean(),
  /** The sign-in email: schoolEmail, or personalEmail when usePersonalEmail. Read-only. */
  accessEmail: z.string().nullable(),
  active: z.boolean(),
  /** Made a former officer: only POST /api/officers/:id/make-officer turns the account on. Only in the list, for Edit officers in the browser. */
  former: z.boolean().optional(),
  lastLoginAt: IsoDateTime.nullable(),
  createdAt: IsoDateTime,
});
export type AdminUser = z.infer<typeof AdminUser>;

/** GET /api/admin/users */
export const AdminUsersResponse = z.object({ users: z.array(AdminUser) });
export type AdminUsersResponse = z.infer<typeof AdminUsersResponse>;

/** POST /api/admin/users — allowlist a Discord account. 409 if the Discord ID exists. */
export const AdminUserCreateRequest = z.object({
  discordId: DiscordId,
  name: z.string().trim().min(1).max(100),
  /** The account goes through onboarding with these teams, like an invitee. */
  subteamIds: SubteamIds,
  title: z.string().trim().max(100).nullable().optional(),
  email: z.email().nullable().optional(),
  /**
   * schoolEmail is required (400 without one), unless the Discord ID has an expired invite
   * whose emails are then kept. 409 naming the holder when another account or pending invite
   * already has the resulting sign-in email.
   */
  ...SignInEmailFields,
});
export type AdminUserCreateRequest = z.infer<typeof AdminUserCreateRequest>;

/**
 * PATCH /api/admin/users/:id — change a person's name, title and emails (Edit officers), or
 * turn the account off or on (Deactivate accounts). An owner's account needs an owner.
 * Deactivating ends the person's sessions, disconnects their agents and revokes their service
 * tokens; it removes an owner's ownership, and the last owner's is refused (409).
 */
export const AdminUserUpdateRequest = z.object({
  name: z.string().trim().min(1).max(100).optional(),
  active: z.boolean().optional(),
  title: z.string().trim().max(100).nullable().optional(),
  email: z.email().nullable().optional(),
  /**
   * Edit officers, and an owner for an owner. Reactivating someone who has no school email needs one in the same request (400).
   * Nobody but an owner changes their own sign-in address (403); with Cloudflare Access
   * verification on, an owner's own new address must be the one the request was verified
   * for (403). Naming an unconfirmed school email unchanged confirms it as the sign-in email.
   */
  ...SignInEmailFields,
});
export type AdminUserUpdateRequest = z.infer<typeof AdminUserUpdateRequest>;

export const AdminUserResponse = z.object({ user: AdminUser });
export type AdminUserResponse = z.infer<typeof AdminUserResponse>;

// ───────────────────────────── Admin: service tokens ─────────────────────────────

export const ServiceToken = z.object({
  id: Id,
  name: z.string(),
  prefix: z.string(),
  scopes: z.array(ServiceTokenScope),
  createdBy: UserSummary,
  createdAt: IsoDateTime,
  lastUsedAt: IsoDateTime.nullable(),
  expiresAt: IsoDateTime.nullable(),
  revokedAt: IsoDateTime.nullable(),
});
export type ServiceToken = z.infer<typeof ServiceToken>;

/** GET /api/admin/tokens */
export const ServiceTokensResponse = z.object({ tokens: z.array(ServiceToken) });
export type ServiceTokensResponse = z.infer<typeof ServiceTokensResponse>;

/** POST /api/admin/tokens */
export const ServiceTokenCreateRequest = z.object({
  name: z.string().trim().min(1).max(100),
  /** Dobby's (`dobby:`) and the Discord bot's (`bot:`) each stay on a token of their own: it tells which bot is calling. */
  scopes: z.array(ServiceTokenScope).min(1).refine((all) => {
    const bots = all.map((s) => /^(dobby|bot):/.exec(s)?.[1]);
    return bots.every((b) => b === bots[0]);
  }, 'A bot’s token can’t hold other permissions as well. Create one token for each.'),
  /** Days until expiry; null = never. */
  expiresInDays: z.number().int().min(1).max(365).nullable().default(90),
});
export type ServiceTokenCreateRequest = z.infer<typeof ServiceTokenCreateRequest>;

/** The plaintext token appears only in this response. */
export const ServiceTokenCreateResponse = z.object({ token: ServiceToken, plaintext: z.string() });
export type ServiceTokenCreateResponse = z.infer<typeof ServiceTokenCreateResponse>;

// DELETE /api/admin/tokens/:id → OkResponse (revokes; the row is kept for audit).

// ───────────────────────────── Admin: audit log ─────────────────────────────

/** GET /api/admin/audit. `entityType`: one, or several separated by commas. */
export const AuditLogQuery = PageQuery.extend({ entityType: z.string().optional(), entityId: z.string().min(1).optional() });
export type AuditLogQuery = z.infer<typeof AuditLogQuery>;
export const AuditLogEntry = z.object({
  id: Id,
  actor: UserSummary.nullable(),
  actorTokenName: z.string().nullable(),
  /** The MCP agent the actor worked through (docs/mcp.md), e.g. "Claude Code". */
  actorAgentName: z.string().nullable(),
  action: z.string(),
  entityType: z.string(),
  entityId: z.string().nullable(),
  before: z.unknown().nullable(),
  after: z.unknown().nullable(),
  createdAt: IsoDateTime,
});
export type AuditLogEntry = z.infer<typeof AuditLogEntry>;
export const AuditLogResponse = page(AuditLogEntry);
export type AuditLogResponse = z.infer<typeof AuditLogResponse>;

/** GET /api/me/agents: MCP agents this officer connected with OAuth (docs/mcp.md). */
export const ConnectedAgent = z.object({
  id: Id,
  clientName: z.string(),
  connectedAt: IsoDateTime,
  lastUsedAt: IsoDateTime.nullable(),
});
export type ConnectedAgent = z.infer<typeof ConnectedAgent>;
export const ConnectedAgentsResponse = z.object({ agents: z.array(ConnectedAgent) });
export type ConnectedAgentsResponse = z.infer<typeof ConnectedAgentsResponse>;

/** Browser-only management of every user's live OAuth agent connections. */
export const AdminAgent = ConnectedAgent.extend({ user: UserSummary, scopes: z.array(z.literal('dashboard')) });
export type AdminAgent = z.infer<typeof AdminAgent>;
export const AdminAgentsResponse = z.object({ agents: z.array(AdminAgent) });
export type AdminAgentsResponse = z.infer<typeof AdminAgentsResponse>;

// ───────────────────────────── Agent (service token `agent:jobs`) ─────────────────────────────

export const FulfillmentJob = z.object({
  id: Id,
  status: z.enum(FULFILLMENT_JOB_STATUSES),
  attempts: z.number().int().nonnegative(),
  request: PurchaseRequestDetail.omit({ allowedTransitions: true, canEdit: true, maxSettlementCents: true, otherApproverNeeded: true }),
  createdAt: IsoDateTime,
  claimedAt: IsoDateTime.nullable(),
});
export type FulfillmentJob = z.infer<typeof FulfillmentJob>;

/** GET /api/agent/jobs?status=queued */
export const AgentJobsQuery = z.object({ status: z.enum(FULFILLMENT_JOB_STATUSES).default('queued') });
export type AgentJobsQuery = z.infer<typeof AgentJobsQuery>;
export const AgentJobsResponse = z.object({ jobs: z.array(FulfillmentJob) });
export type AgentJobsResponse = z.infer<typeof AgentJobsResponse>;

// POST /api/agent/jobs/:id/claim → { job: FulfillmentJob } (409 if already claimed)
export const AgentJobResponse = z.object({ job: FulfillmentJob });
export type AgentJobResponse = z.infer<typeof AgentJobResponse>;

/** POST /api/agent/jobs/:id/complete */
export const AgentJobCompleteRequest = z.discriminatedUnion('outcome', [
  z.object({
    outcome: z.literal('done'),
    /** What was actually paid; posted instead of the estimate, as in PurchaseSettlement. */
    actualTotalCents: NonNegCents,
    attachmentIds: z.array(Id).max(20).default([]),
    orderReference: z.string().max(200).optional(),
    notes: z.string().max(2000).optional(),
  }),
  z.object({ outcome: z.literal('failed'), error: z.string().min(1).max(2000) }),
]);
export type AgentJobCompleteRequest = z.infer<typeof AgentJobCompleteRequest>;

// ───────────────────────────── Health ─────────────────────────────

/** GET /api/health (public) */
/** `version` is shown to signed-in callers only. */
export const HealthResponse = z.object({ ok: z.literal(true), db: z.boolean(), version: z.string().optional() });
export type HealthResponse = z.infer<typeof HealthResponse>;

// ───────────────────────────── Preferences, club settings and organization setup ─────────────────────────────

/** V0.4 block sizes are W×H in Home grid blocks. S/M/L are V0.3 sizes: still accepted and returned for
 *  layouts saved before V0.4; the web client migrates them on load (web/src/ui/widgets/grid/layout.ts). */
export const WidgetBlockSize = z.enum(['1x1', '2x1', '1x2', '2x2', '4x1', '4x2']);
export type WidgetBlockSize = z.infer<typeof WidgetBlockSize>;
export const WidgetLegacySize = z.enum(['S', 'M', 'L']);
export const WidgetPlacement = z.object({ id: Id, size: z.union([WidgetBlockSize, WidgetLegacySize]) });
export type WidgetPlacement = z.infer<typeof WidgetPlacement>;
export const IanaTimezone = z.string().max(100).refine((v) => {
  try { return v !== 'Local' && (v === 'UTC' || v.includes('/')) && !!new Intl.DateTimeFormat('en-US', { timeZone: v }); } catch { return false; }
}, 'Choose an IANA time zone');
const ClubLink = z.string().max(2048).refine(v => { if (!v) return true; try { const u = new URL(v); return ['http:', 'https:'].includes(u.protocol) && !!u.hostname && !u.username && !u.password; } catch { return false; } }, 'Use an http or https URL');
/** The icon of a club link: '' for none, a built-in one, or 'upload:<when>' for a picture of its own (`linkIconGet`). */
export const ClubLinkIcon = z.union([z.enum(['', ...LINK_ICONS]), z.string().regex(/^upload:\d+$/)], 'Choose an icon from the list');
export type ClubLinkIcon = z.infer<typeof ClubLinkIcon>;
/** `orgName` is the organization's own name: empty until it is set during organization setup. */
export const ClubSettings = z.object({ websiteUrl: ClubLink.default(''), notionUrl: ClubLink.default(''), driveUrl: ClubLink.default(''), clubTimezone: IanaTimezone, location: z.string().trim().min(1).max(200), orgName: z.string().max(80), websiteIcon: ClubLinkIcon.default(''), notionIcon: ClubLinkIcon.default(''), driveIcon: ClubLinkIcon.default('') });
export type ClubSettings = z.infer<typeof ClubSettings>;
export const BackupSettings = z.object({
  d1Schedule: z.enum(['hourly', '6h', 'daily']),
  d1UtcHour: z.number().int().min(0).max(23),
  driveSchedule: z.enum(['off', 'weekly', 'monthly']),
});
export type BackupSettings = z.infer<typeof BackupSettings>;
export const BackupSettingsPut = BackupSettings.partial({ d1UtcHour: true });
/**
 * PUT /api/club/settings. Every field is optional: a save keeps what it leaves out.
 * An icon sent back as 'upload:…' also stays as it is; `linkIconPut` uploads one.
 */
export const ClubSettingsUpdate = ClubSettings.extend({
  websiteUrl: ClubLink,
  notionUrl: ClubLink,
  driveUrl: ClubLink,
  orgName: z.string().trim().min(1).max(80),
  websiteIcon: ClubLinkIcon,
  notionIcon: ClubLinkIcon,
  driveIcon: ClubLinkIcon,
}).partial();
export type ClubSettingsUpdate = z.infer<typeof ClubSettingsUpdate>;
/** A picture behind the words on the hello screen. `alt` says what it shows. */
export const WelcomePicture = z.object({ id: Id, alt: z.string().min(1).max(200), url: z.string(), width: z.number().int().positive(), height: z.number().int().positive() });
export type WelcomePicture = z.infer<typeof WelcomePicture>;
export const WelcomePicturesResponse = z.object({ pictures: z.array(WelcomePicture).max(MAX_WELCOME_PICTURES) });
/** The order and words the editor saw, the pictures to keep in their new order, and any removals. */
export const WelcomePicturesPut = z.object({
  base: z.array(z.object({ id: Id, alt: z.string().trim().min(1).max(200) })).max(MAX_WELCOME_PICTURES),
  pictures: z.array(z.object({ id: Id, alt: z.string().trim().min(1).max(200) })).max(MAX_WELCOME_PICTURES),
  removed: z.array(Id).max(MAX_WELCOME_PICTURES).optional(),
});

// ───────────────────────────── Teams and organization setup ─────────────────────────────

/**
 * A team (subteam) with the number of people on it; a person on several teams counts on
 * each. `handlesDesign`: its members run the design desk. Any team may have it, and several may.
 */
export const Team = z.object({ id: Id, name: z.string(), members: z.number().int().nonnegative(), handlesDesign: z.boolean(), permissions: z.array(Permission) });
export type Team = z.infer<typeof Team>;
export const TeamsResponse = z.object({ subteams: z.array(Team) });
export type TeamsResponse = z.infer<typeof TeamsResponse>;
/** Names are trimmed, 1 to 60 characters and unique ignoring letter case. No name is reserved. */
export const TeamWriteRequest = z.object({ name: z.string().trim().min(1).max(60), handlesDesign: z.boolean().optional() });
export type TeamWriteRequest = z.infer<typeof TeamWriteRequest>;
/** PATCH /api/subteams/:id: a new name, the design switch, or both (at least one). */
export const TeamUpdateRequest = z.object({ name: z.string().trim().min(1).max(60).optional(), handlesDesign: z.boolean().optional() });
export type TeamUpdateRequest = z.infer<typeof TeamUpdateRequest>;
export const TeamResponse = z.object({ subteam: Team });
export type TeamResponse = z.infer<typeof TeamResponse>;
/**
 * DELETE /api/subteams/:id. `reassignTo` names the team that takes its events and calendar
 * invitees, and that people and invites with no other team are put on. People and invites
 * with another team just lose this one.
 */
export const TeamDeleteQuery = z.object({ reassignTo: Id.optional() });
export type TeamDeleteQuery = z.infer<typeof TeamDeleteQuery>;
/** `details` of a 409 team_in_use. */
export const TeamUsage = z.object({ profiles: z.number().int(), invites: z.number().int(), events: z.number().int(), calendarInvitees: z.number().int() });
export type TeamUsage = z.infer<typeof TeamUsage>;
export const OrgSetupCompleteResponse = z.object({ orgSetupRequired: z.literal(false) });
export type OrgSetupCompleteResponse = z.infer<typeof OrgSetupCompleteResponse>;
/** The steps of organization setup, in order. `invite` follows Finish; `done` means the wizard was left. */
export const OrgSetupStep = z.enum(['organization', 'teams', 'connections', 'review', 'invite', 'done']);
export type OrgSetupStep = z.infer<typeof OrgSetupStep>;
/** `step` is the furthest step reached, kept on the server so setup resumes there from any browser. */
export const OrgSetupProgress = z.object({ step: OrgSetupStep, completed: z.boolean(), /** When setup was finished. */ completedAt: IsoDateTime.nullable() });
export type OrgSetupProgress = z.infer<typeof OrgSetupProgress>;
/** The stored step only moves forward. `invite` is reached by finishing setup; `done` only after it. */
export const OrgSetupProgressPut = z.object({ step: OrgSetupStep });
export type OrgSetupProgressPut = z.infer<typeof OrgSetupProgressPut>;
/**
 * GET and PUT /api/org-setup/sign-in-email — the caller's own school email, which is their
 * sign-in email unless they were switched to their personal one (`usesPersonal`). GET needs
 * Manage connections, PUT an owner.
 * `verified`: the server checks Cloudflare Access sign-ins, so `email` is the address the
 * caller signed in with and PUT refuses to replace it (409); otherwise the caller types it.
 */
export const SignInEmailResponse = z.object({ email: z.string().nullable(), verified: z.boolean(), usesPersonal: z.boolean() });
export type SignInEmailResponse = z.infer<typeof SignInEmailResponse>;
export const SignInEmailPutRequest = z.object({ schoolEmail: AccessEmail });
export type SignInEmailPutRequest = z.infer<typeof SignInEmailPutRequest>;
export const TimezoneMode = z.enum(['club', 'auto', 'manual']);
/** Left nav width in px: 0 = never resized (default), else 64 (icons only) to 320. The Go handler enforces the same bounds. */
export const SidebarWidth = z.number().int().refine((v) => v === 0 || (v >= 64 && v <= 320), 'Sidebar width must be 0 (default) or 64 to 320 px');
export const WidgetPrefs = z.object({ sidebarWidth: SidebarWidth.default(0), dashboardTutorialSeen: z.boolean().default(false), timezoneMode: TimezoneMode, timezone: z.union([IanaTimezone, z.literal('')]), effectiveTimezone: IanaTimezone, widgetLayout: z.array(WidgetPlacement).max(50).refine((v) => new Set(v.map((w) => w.id)).size === v.length, 'Widget IDs must be unique') });
export const PrefsUpdate = WidgetPrefs.omit({ effectiveTimezone: true }).extend({ dashboardTutorialSeen: z.boolean(), sidebarWidth: SidebarWidth }).partial().refine((p) => p.timezoneMode !== 'manual' || !!p.timezone, 'Choose a manual time zone').refine((p) => p.timezone === undefined || p.timezoneMode !== undefined, 'Specify the time zone mode').refine((p) => p.widgetLayout !== undefined || p.timezoneMode !== undefined || p.dashboardTutorialSeen !== undefined || p.sidebarWidth !== undefined, 'No preferences supplied');
export type WidgetPrefs = z.infer<typeof WidgetPrefs>;
export const CalendarWidgetOptions = z.object({
  view: z.enum(['auto', 'agenda', 'week', 'month']),
  sources: z.array(Id).max(32),
  colourBy: z.enum(['source', 'type']),
  showWeekends: z.boolean(),
});
export type CalendarWidgetOptions = z.infer<typeof CalendarWidgetOptions>;
/** The signed-in user's own hosting numbers (hosted = events.host_user_id, published/completed and already started). */
export const MyStats = z.object({
  eventsHosted: z.number().int().min(0),
  attendees: z.number().int().min(0),
  lastEvent: z.object({ id: Id, name: z.string(), startsAt: IsoDateTime }).nullable(),
});
export type MyStats = z.infer<typeof MyStats>;
/** Person drawer (V0.10): hero stats and recent activity for one officer, all from existing rows. */
export const PersonActivityItem = z.object({
  kind: z.enum(['event', 'design', 'purchase']),
  id: Id,
  title: z.string(),
  /** event: hosted | hosting | tentative; design: its stage; purchase: its status. */
  status: z.string(),
  /** design only: whether they requested it or are designing it. */
  role: z.enum(['requested', 'designing']).nullable(),
  /** "" for a tentative event, which carries its inclusive tentativeFrom/tentativeTo range (as EventListItem). */
  at: z.union([IsoDateTime, z.literal('')]),
  tentativeFrom: IsoDate.nullable(), tentativeTo: IsoDate.nullable(),
  href: z.string().startsWith('/'),
});
export type PersonActivityItem = z.infer<typeof PersonActivityItem>;
export const OfficerActivityResponse = z.object({
  stats: z.object({ eventsHosted: z.number().int().min(0), openDesign: z.number().int().min(0), openPurchases: z.number().int().min(0) }),
  items: z.array(PersonActivityItem),
  /** The bots that stop when this person's account is turned off: they use a key this person made. In the browser only, for people who may do that. */
  stopsBots: z.array(z.enum(['dobby', 'public'])).optional(),
});
export type OfficerActivityResponse = z.infer<typeof OfficerActivityResponse>;
export const CalendarWidgetUpdate = z.union([CalendarWidgetOptions, CalendarWidgetOptions.omit({ sources: true }).extend({ events: z.boolean(), design: z.boolean() })]);
export const CalendarFeedItem = z.object({
  id: Id, source: Id, type: z.string(), title: z.string(),
  date: z.string(), startsAt: IsoDateTime.nullable(), endsAt: IsoDateTime.nullable(), lumaUrl: z.string().nullable(), location: z.string().nullable(), href: z.string().startsWith('/'),
  done: z.boolean().optional(),
  /** Optional one-line summary for the popover, e.g. "#2027-0004 · $45.00 · approved". */
  detail: z.string().nullable().optional(),
});
export type CalendarFeedItem = z.infer<typeof CalendarFeedItem>;
export const CalendarFeedSource = z.object({ id: Id, label: z.string(), icon: z.string(), hue: z.string() });
export type CalendarFeedSource = z.infer<typeof CalendarFeedSource>;
export const CalendarFeed = z.object({ items: z.array(CalendarFeedItem), timezone: IanaTimezone, sources: z.array(CalendarFeedSource) });
export const InviteMethod = z.enum(['dm', 'link', 'both']);
/**
 * schoolEmail is required (400 without one), whether or not the Cloudflare Access sync is
 * on: the invitee's sign-in code goes there, or to personalEmail when usePersonalEmail. A
 * re-invite (same Discord ID) that leaves a field out keeps the invite's current value. The
 * emails move to the account when the invite is accepted, and prefill the profile.
 */
export const InviteCreateRequest = z.object({ name: z.string().trim().min(1).max(100), discordId: DiscordId, /** Required for a new invite; a re-invite without it keeps the invite's teams. */ subteamIds: SubteamIds.optional(), method: InviteMethod.default('link'), ...SignInEmailFields });
export const Invite = z.object({
  id: Id, name: z.string(), discordId: DiscordId, subteams: z.array(Subteam), invitedBy: UserSummary.nullable(), method: InviteMethod,
  status: z.enum(['pending', 'expired', 'accepted', 'onboarded']),
  dmSentAt: IsoDateTime.nullable(), dmError: z.string().nullable(), createdAt: IsoDateTime, expiresAt: IsoDateTime.nullable(),
  acceptedAt: IsoDateTime.nullable(), onboardedAt: IsoDateTime.nullable(), userId: Id.nullable(),
  /** Copied to the account when the invite is accepted. */
  schoolEmail: z.string().nullable(), personalEmail: z.string().nullable(), usePersonalEmail: z.boolean(),
  /** The sign-in email derived from them. Read-only. */
  accessEmail: z.string().nullable(),
  /** Its Cloudflare access state, on GET /api/invites for invites not yet accepted and on the reply to POST /api/invites. */
  access: AccessState.optional(),
});
export type Invite = z.infer<typeof Invite>;
export const DMResult = z.object({ status: z.enum(['sent', 'failed', 'not_configured', 'skipped']), sentAt: IsoDateTime.nullable(), message: z.string().nullable() });
export type DMResult = z.infer<typeof DMResult>;
/** `link` is always returned so a failed or unconfigured DM can fall back to copy-link. */
export const InviteResponse = z.object({ invite: Invite, token: z.string(), link: z.url(), reinvited: z.boolean(), dm: DMResult });
export type InviteResponse = z.infer<typeof InviteResponse>;
/** accessSync: the Cloudflare Access sync is configured, so the dashboard puts each invite's accessEmail on the sign-in list itself. */
export const InvitesResponse = z.object({ invites: z.array(Invite), dmConfigured: z.boolean(), accessSync: z.boolean() });
/** PATCH /api/invites/:id — fix the details of an invite that hasn't finished onboarding. */
/** The emails can change only before the invite is accepted (409 after); the school email can never be removed (400). */
export const InviteUpdateRequest = z.object({ name: z.string().trim().min(1).max(100).optional(), subteamIds: SubteamIds.optional(), ...SignInEmailFields });
export const InviteUpdateResponse = z.object({ invite: Invite });

/**
 * Group invites: one link for up to 50 named people, who all get the same teams. Someone joins
 * with the link, the email Cloudflare Access verified for them and any Discord account without an
 * officer account. The link works until expiresAt; whoever hasn't joined by then is removed.
 */
export const InviteGroupPersonInput = z.object({ name: z.string().trim().min(1).max(100), /** Their school email, stored in lower case. */ email: AccessEmail });
export const InviteGroupPeople = z.array(InviteGroupPersonInput).min(1).max(50);
/** Send one of the two. */
const InviteGroupExpiry = {
  expiresInDays: z.union([z.literal(1), z.literal(3), z.literal(7), z.literal(14), z.literal(30)]).optional(),
  /** In the future, at most 30 days from now. */
  expiresAt: IsoDateTime.optional(),
};
const oneExpiry = (v: { expiresInDays?: unknown; expiresAt?: unknown }) => (v.expiresInDays === undefined) !== (v.expiresAt === undefined);
const ONE_EXPIRY = { path: ['expiresAt'], message: 'Choose when the link expires' };
export const InviteGroupCreateRequest = z.object({ people: InviteGroupPeople, subteamIds: SubteamIds, ...InviteGroupExpiry }).refine(oneExpiry, ONE_EXPIRY);
export const InviteGroupUpdateRequest = z.object(InviteGroupExpiry).refine(oneExpiry, ONE_EXPIRY);
export const InviteGroupPeopleRequest = z.object({ people: InviteGroupPeople });
/** Only someone who hasn't joined (409 after). */
export const InviteGroupPersonUpdateRequest = InviteGroupPersonInput.partial();
export const InviteGroupPerson = z.object({
  /** The account's name once they joined; email is null then. */
  id: Id, name: z.string(), email: z.string().nullable(), joinedAt: IsoDateTime.nullable(), userId: Id.nullable(),
  /** While they wait: whether Cloudflare lets their email in. */
  access: AccessState.optional(),
});
export type InviteGroupPerson = z.infer<typeof InviteGroupPerson>;
export const InviteGroup = z.object({
  id: Id, status: z.enum(['open', 'expired', 'turned_off']), subteams: z.array(Subteam), createdBy: UserSummary.nullable(),
  createdAt: IsoDateTime, expiresAt: IsoDateTime, endedAt: IsoDateTime.nullable(), people: z.array(InviteGroupPerson),
  /** How many still waited when it ended; they are no longer in people. */
  neverJoined: z.number().int(),
});
export type InviteGroup = z.infer<typeof InviteGroup>;
/** What has to be set up first: Cloudflare Access verification, an email it verified on this request, or the server's sealing key. */
export const InviteGroupMissing = z.enum(['verification', 'verified_email', 'sealing_key']);
/** Open groups, and those that ended in the last 7 days. */
export const InviteGroupsResponse = z.object({ groups: z.array(InviteGroup), available: z.boolean(), missing: z.array(InviteGroupMissing), accessSync: z.boolean() });
export type InviteGroupsResponse = z.infer<typeof InviteGroupsResponse>;
/** account_off: also a former officer, for a caller without edit_officers. former_member: a member marked as a former officer, with no account that is known. repeated: earlier in the same list. */
export const InviteGroupSkipReason = z.enum(['officer', 'former_officer', 'former_member', 'account_off', 'invited', 'in_group', 'in_this_group', 'repeated']);
export type InviteGroupSkipReason = z.infer<typeof InviteGroupSkipReason>;
export const InviteGroupSkipped = z.object({ name: z.string(), email: z.string(), reason: InviteGroupSkipReason });
/** What added people wait for in Cloudflare. off: nothing adds them, so someone does by hand. approved: more than 10, and the caller approved exactly these. held: waits for someone with approve_sign_in_changes. */
export const InviteGroupAccess = z.enum(['off', 'adding', 'approved', 'held', 'paused', 'not_started', 'unknown']);
export type InviteGroupAccess = z.infer<typeof InviteGroupAccess>;
/** Every change answers this. group: null when nobody could be added, so none was made. link: only on creating it. access: null when nobody was added. */
export const InviteGroupChange = z.object({ group: InviteGroup.nullable(), link: z.url().nullable(), skipped: z.array(InviteGroupSkipped), access: InviteGroupAccess.nullable() });
export type InviteGroupChange = z.infer<typeof InviteGroupChange>;
export const InviteGroupLinkResponse = z.object({ link: z.url() });
/** GET /api/join: whether the link works for the email Cloudflare verified for the caller, which is `email`. A wrong, expired or turned-off link and an email that isn't waiting answer the same. */
export const JoinQuery = z.object({ token: z.string().min(1).max(128) });
export const JoinPreview = z.object({ valid: z.boolean(), email: z.string().nullable() });

/** Birthday is month-day (MM-DD); no year is collected. */
export const MonthDay = z.string().regex(/^(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])$/, 'Enter a month and day, like 04-21');
export const Officer = UserSummary.extend({
  discordId: DiscordId, role: Role, isOwner: z.boolean(), active: z.boolean(), title: z.string().nullable(), subteams: z.array(Subteam),
  preferredName: z.string().nullable(), pronouns: z.string().nullable(), birthday: MonthDay.nullable(),
  personalEmail: z.string().nullable(), schoolEmail: z.string().nullable(), gradDate: z.string().nullable(), startTerm: z.string().nullable(), team: z.string().nullable(), linkedin: z.string().nullable(),
  /** For people with Edit officers; absent otherwise (your own is in MyProfile). */
  phone: z.string().optional(),
  profileComplete: z.boolean(),
  onboarding: z.enum(['none', 'pending', 'done']),
  lastLoginAt: IsoDateTime.nullable().optional(),
  /**
   * The sign-in email, and which of the two emails it is. For people with Edit officers, in the
   * browser only and only when set; never for agents.
   */
  accessEmail: z.string().optional(),
  signInUses: z.enum(['school', 'personal']).optional(),
  /** Their Cloudflare access state, under the same rule as accessEmail. */
  access: AccessState.optional(),
  /** Someone made them a former officer: since when, who, and which of the teams they had still exist. Under the same rule as accessEmail; absent for an account that is only deactivated. */
  former: z.object({ since: IsoDateTime, by: UserSummary.nullable(), subteams: z.array(Subteam) }).optional(),
});
export type Officer = z.infer<typeof Officer>;
/**
 * An active person whose sign-in email needs a look. `missing`: they have no sign-in email.
 * `unconfirmed`: no sign-in email, and `email` is the school (or personal) email on record,
 * typed by the person themself; an administrator confirms it by saving it unchanged, or a
 * verified Cloudflare sign-in with it enrols it.
 * `conflict`: `email` could not become it, or they signed in to Cloudflare with `email`
 * although their sign-in email is another address (capture never changes it); it stays
 * listed until an administrator changes that person's emails. `source` 'cloudflare_access': they signed in to
 * Cloudflare with it; 'migration': it is their school email. `heldByName` (an account, or an
 * open invite when `heldBy` is 'invite', or someone in a group invite when 'group') already has it; `heldBy` is '' when the address they
 * signed in with is neither their school nor their personal email.
 */
export const SignInAttention = z.object({
  userId: Id, name: z.string(), kind: z.enum(['missing', 'unconfirmed', 'conflict']),
  email: z.string().nullable(), heldBy: z.enum(['user', 'invite', 'group', '']).nullable(), heldByName: z.string().nullable(),
  source: z.enum(['cloudflare_access', 'migration']).nullable(),
});
export type SignInAttention = z.infer<typeof SignInAttention>;
/**
 * A line under Former officers: one person. `former`: someone made them a former officer.
 * `account_off`: their account is only off. `marked`: a member whose record has the mark, with no account known to be theirs.
 * `accounts` are all their accounts, the one that gives the reason first; `memberId` is the member they are.
 */
export const FormerPerson = z.object({ accounts: z.array(Id), memberId: MemberId.nullable(), name: z.string(), preferredName: z.string().nullable(), email: z.string().nullable(), reason: z.enum(['former', 'account_off', 'marked']) });
export type FormerPerson = z.infer<typeof FormerPerson>;
/** signInAttention is present only for people with Approve sign-in changes, and formerPeople for people with Edit officers; both in the browser (never an agent). */
export const OfficersResponse = z.object({ officers: z.array(Officer), subteams: z.array(SubteamOption), canManage: z.boolean(), formerPeople: z.array(FormerPerson).optional(), signInAttention: z.array(SignInAttention).optional() });
export type OfficersResponse = z.infer<typeof OfficersResponse>;
export const OfficerResponse = z.object({ officer: Officer });
export const OfficerUpdateRequest = z.object({ subteamIds: SubteamIds.optional(), title: z.string().trim().max(100).nullable().optional(), startTerm: z.string().trim().max(40).nullable().optional() });
/** POST /api/officers/:id/make-former — off every team, account off. The teams, account state and ownership the caller saw; 409 when they changed. */
export const OfficerMakeFormerRequest = z.object({ subteamIds: z.array(Id).max(50), active: z.boolean(), isOwner: z.boolean() });
/** POST /api/officers/:id/make-officer — account on, with these teams. 409 for anyone who isn't a former officer. */
export const OfficerMakeAgainRequest = z.object({ subteamIds: SubteamIds });
export const MyProfile = z.object({
  subteams: z.array(Subteam), phone: z.string(), birthday: MonthDay,
  preferredName: z.string().nullable(), pronouns: z.string().nullable(), personalEmail: z.string().nullable(), schoolEmail: z.string().nullable(),
  gradDate: z.string().nullable(), title: z.string().nullable(), startTerm: z.string().nullable(), team: z.string().nullable(), linkedin: z.string().nullable(),
});
export type MyProfile = z.infer<typeof MyProfile>;
export const ProfileResponse = z.object({ profile: MyProfile.nullable(), subteams: z.array(SubteamOption),
  /** True when the person cannot change their own teams (owners always can). */
  subteamLocked: z.boolean(),
  /** The invite's teams, before the first save. */
  defaultSubteams: z.array(Subteam),
  /**
   * The caller's own emails, present before the first save (the invite carried them).
   * signInUses names the one that is their sign-in email ('' when they have none yet).
   * locked names the one they cannot change (400): the one that decides their sign-in
   * address, locked even while they have none, so nobody chooses their own.
   */
  emails: z.object({ schoolEmail: z.string().nullable(), personalEmail: z.string().nullable(), signInUses: z.enum(['school', 'personal', '']), locked: z.enum(['school', 'personal']) }),
});
export type ProfileResponse = z.infer<typeof ProfileResponse>;
const optText = (max: number) => z.string().trim().max(max).nullable().optional();
export const ProfileUpsertRequest = z.object({
  phone: z.string().trim().min(1).max(32), birthday: MonthDay,
  /**
   * Owners choose their own teams. Anyone else sends them only without a profile
   * or invite (and never a team that handles design requests); otherwise they must match.
   */
  subteamIds: SubteamIds.optional(),
  preferredName: optText(60), pronouns: optText(40),
  /**
   * Left out: kept. null or '': removed. The one named by `emails.locked` cannot be changed
   * here (400), even when the person has no sign-in email yet, and a school email is never
   * removed.
   */
  personalEmail: optText(254), schoolEmail: optText(254),
  gradDate: z.string().regex(/^\d{4}-(0[1-9]|1[0-2])$/).nullable().optional(), title: optText(100), team: optText(60), linkedin: optText(300),
});
export type ProfileUpsertRequest = z.infer<typeof ProfileUpsertRequest>;
export const OnboardingSaveRequest = z.object({ step: z.number().int().min(1).max(5) });
export const OnboardingResponse = z.object({ onboarding: OnboardingState.nullable() });
export const OnboardingCompleteResponse = z.object({ user: CurrentUser, onboarding: z.null() });
/**
 * Where the org calendar invites the signed-in officer. accountEmail: the account email; calendarEmail: the optional
 * address for calendar invites; effectiveEmail: the one invitations go to. retiredGoogle: set for people whose personal
 * Google Calendar sync the 0.21 upgrade disconnected (a one-time notice); null otherwise.
 */
export const CalendarMode = z.enum(['invites', 'calendar']);
export const PersonalCalendarState = z.enum(['creating', 'ready', 'problem', 'offboarded', 'deleted']);
export const OfficerCalendar = z.object({ userId: Id, name: z.string(), mode: CalendarMode, active: z.boolean(), email: z.string().nullable(), googleCalendarId: z.string().nullable(), sharedTo: z.string().nullable(), state: PersonalCalendarState, offboardedAt: z.number().nullable(), deleteAfter: z.number().nullable() });
export const OfficerCalendarsResponse = z.object({ officers: z.array(OfficerCalendar) });
export const OrgRSVPRequest = z.object({status: z.enum(['accepted','declined','tentative'])});
export const CalendarSettings = z.object({
  mode: CalendarMode, calendarState: PersonalCalendarState,
  /** False until the server sets ORG_CALENDAR_PERSONAL_MODE=1: offer only invites. */
  calendarModeAvailable: z.boolean(),
  accountEmail: z.string().nullable(), calendarEmail: z.string().nullable(), effectiveEmail: z.string().nullable(),
  retiredGoogle: z.object({ accountEmail: z.string().nullable(), retiredAt: IsoDateTime }).nullable(),
});
export type CalendarSettings = z.infer<typeof CalendarSettings>;
/** calendarEmail: null (or the account email) means "use my account email". */
export const CalendarEmailRequest = z.object({ calendarEmail: z.string().trim().email().max(254).nullable().optional(), mode: CalendarMode.optional() }).refine((v) => v.calendarEmail !== undefined || v.mode !== undefined, {message: 'Choose a mode or calendar email'});

// ───────────────────────────── Design requests ─────────────────────────────
// One board everyone sees. People with Handles design requests assign and move work;
// only the requester approves in review, which is the only way to reach Delivered.

export const DesignStage = z.enum(DESIGN_STAGES);
export type DesignStage = z.infer<typeof DesignStage>;
export const DesignType = z.enum(DESIGN_TYPES);
export type DesignType = z.infer<typeof DesignType>;
export const DesignUrgency = z.enum(['normal', 'high']);
export const DesignFileKind = z.enum(['reference', 'review', 'delivered']);
export type DesignFileKind = z.infer<typeof DesignFileKind>;

export const DesignEventRef = z.object({ id: Id, name: z.string(), startsAt: z.string(), status: EventStatus });
export const DesignRequestItem = z.object({
  id: Id,
  title: z.string(),
  type: DesignType,
  formats: z.string(),
  dueDate: IsoDate.nullable(),
  urgency: DesignUrgency,
  stage: DesignStage,
  event: DesignEventRef.nullable(),
  program: z.string().nullable(),
  requester: UserSummary,
  assignee: UserSummary.nullable(),
  commentCount: z.number().int().nonnegative(),
  fileCount: z.number().int().nonnegative(),
  createdAt: IsoDateTime,
  updatedAt: IsoDateTime,
});
export type DesignRequestItem = z.infer<typeof DesignRequestItem>;
export const DesignComment = z.object({ id: Id, author: UserSummary, body: z.string(), createdAt: IsoDateTime });
export type DesignComment = z.infer<typeof DesignComment>;
export const DesignFile = z.object({
  id: Id, kind: DesignFileKind, filename: z.string(), mimeType: z.string(), sizeBytes: z.number().int().nonnegative(),
  /** /api/design-files/:id, the authorized download (never a Drive link). */
  url: z.string(), uploadedBy: UserSummary, createdAt: IsoDateTime,
});
export type DesignFile = z.infer<typeof DesignFile>;
/** What the current viewer may do; the server enforces the same rules. */
export const DesignPermissions = z.object({
  canEdit: z.boolean(),
  canDelete: z.boolean(),
  canAssign: z.boolean(),
  canAssignSelf: z.boolean(),
  moveTo: z.array(DesignStage),
  canApprove: z.boolean(),
  canRequestChanges: z.boolean(),
  uploadKinds: z.array(DesignFileKind),
});
export type DesignPermissions = z.infer<typeof DesignPermissions>;
export const DesignRequestDetail = DesignRequestItem.extend({
  brief: z.string(),
  references: z.string(),
  approvedBy: UserSummary.nullable(),
  approvedAt: IsoDateTime.nullable(),
  comments: z.array(DesignComment),
  files: z.array(DesignFile),
  permissions: DesignPermissions,
});
export type DesignRequestDetail = z.infer<typeof DesignRequestDetail>;

/**
 * The Design page's design indicator for an event: requested while any linked request is open,
 * done once every linked request is delivered, otherwise not-needed or needs-design from designNeed.
 */
export const DesignIndicator = z.enum(DESIGN_INDICATORS);
export type DesignIndicator = z.infer<typeof DesignIndicator>;
/** An event being planned (draft or published, starting within six weeks) and its design state. */
export const DesignUpcomingEvent = z.object({
  id: Id,
  name: z.string(),
  startsAt: IsoDateTime,
  status: EventStatus,
  host: UserSummary.nullable(),
  hostSubteam: SubteamBrief.nullable(),
  designNeed: DesignNeed,
  indicator: DesignIndicator,
  /** Linked requests, open ones first. */
  requests: z.array(z.object({ id: Id, title: z.string(), stage: DesignStage, assignee: UserSummary.nullable() })),
  /** People with Handles design requests or the event's host may mark it not needed. */
  canSetNotNeeded: z.boolean(),
});
export type DesignUpcomingEvent = z.infer<typeof DesignUpcomingEvent>;

export const DesignRequestsListQuery = z.object({ deliveredCursor: z.string().optional(), deliveredOnly: z.enum(['true', 'false']).optional() });
/** GET /api/design-requests: active cards and a page of delivered history. */
export const DesignRequestsListResponse = z.object({
  deliveredNextCursor: z.string().nullable(),
  /** Total delivered requests, including history not loaded into items. */
  deliveredTotal: z.number().int().nonnegative(),
  items: z.array(DesignRequestItem),
  designers: z.array(UserSummary),
  viewer: z.object({ isDesigner: z.boolean(), canAssign: z.boolean() }),
  /** Draft and published events starting in the next six weeks, soonest first. */
  upcomingEvents: z.array(DesignUpcomingEvent),
});
export type DesignRequestsListResponse = z.infer<typeof DesignRequestsListResponse>;
export const DesignRequestResponse = z.object({ request: DesignRequestDetail, designers: z.array(UserSummary) });
export type DesignRequestResponse = z.infer<typeof DesignRequestResponse>;

export const DesignRequestCreateRequest = z.object({
  title: z.string().trim().min(1).max(200),
  type: DesignType,
  formats: z.string().trim().max(500).optional(),
  dueDate: IsoDate.nullable().optional(),
  urgency: DesignUrgency.optional(),
  brief: z.string().trim().min(1).max(4000),
  references: z.string().trim().max(4000).optional(),
  eventId: Id.nullable().optional(),
  program: z.string().trim().max(200).nullable().optional(),
});
export type DesignRequestCreateRequest = z.infer<typeof DesignRequestCreateRequest>;
export const DesignRequestUpdateRequest = DesignRequestCreateRequest.partial();
export type DesignRequestUpdateRequest = z.infer<typeof DesignRequestUpdateRequest>;
export const DesignAssignRequest = z.object({ assigneeId: Id.nullable() });
export const DesignMoveRequest = z.object({ stage: DesignStage, confirmDeliveryOverride: z.boolean().optional() });
export const DesignCommentRequest = z.object({ body: z.string().trim().min(1).max(4000) });
/** multipart fields of POST /api/design-requests/:id/files, plus `file` (PDF, PNG, JPEG, WebP, HEIC; ≤ 10 MB). */
export const DesignFileUploadFields = z.object({ kind: DesignFileKind.default('reference') });

/** GET /api/events/:id/design-request-draft: a request prefilled from the event. */
export const DesignRequestDraft = z.object({
  title: z.string(), type: DesignType, formats: z.string(), dueDate: IsoDate.nullable(), urgency: DesignUrgency,
  brief: z.string(), eventId: Id, event: DesignEventRef,
});
export type DesignRequestDraft = z.infer<typeof DesignRequestDraft>;
export const DesignRequestDraftResponse = z.object({ draft: DesignRequestDraft });
/** POST /api/events/:id/design-requests: every field optional; missing ones come from the draft. The event link is fixed. */
export const DesignRequestFromEventRequest = DesignRequestCreateRequest.omit({ eventId: true }).partial();
/** PUT /api/events/:id/design-need: anyone may say needed; not_needed needs Handles design requests or being the host (403). */
export const EventDesignNeedRequest = z.object({ designNeed: DesignNeed });
export const EventDesignNeedResponse = z.object({ event: DesignUpcomingEvent });
export type EventDesignNeedResponse = z.infer<typeof EventDesignNeedResponse>;

export const OwnerTransferRequest = z.object({ toUserId: Id });

/** One scripts/setup step as far as the dashboard can tell by itself, with the host command (or the page) for it. `off` is an optional step that is not configured. */
export const SetupStep = z.object({
  key: z.string(), label: z.string(), state: z.enum(['done', 'todo', 'unknown', 'off']), detail: z.string(), command: z.string(),
});
export type SetupStep = z.infer<typeof SetupStep>;

export const SetupStatus = z.object({integrations: z.array(z.object({
  key: z.string(), label: z.string(), state: z.enum(['connected', 'configured', 'missing', 'error']),
  detail: z.string(), action: z.enum(['connect', 'env', 'none']), docs: z.url(),
})), steps: z.array(SetupStep)});
export type SetupStatus = z.infer<typeof SetupStatus>;

/** The keys an owner can replace in Settings, Connections. Discord sign-in, Cloudflare, SMTP and backup keys stay on the host. */
export const ConnectionName = z.enum(['discord-bot', 'discord-webhook', 'google-oauth', 'google-service-account']);
export type ConnectionName = z.infer<typeof ConnectionName>;
/** One value of a connection. `value` is null for every secret, saved or not: no route returns a secret. */
export const ConnectionField = z.object({name: z.string(), label: z.string(), secret: z.boolean(), set: z.boolean(), value: z.string().nullable()});
/** source: `dashboard` = saved in Settings (a file in the managed secrets directory, which wins), `host` = the host's secret file or environment. */
export const Connection = z.object({
  name: ConnectionName, label: z.string(), purpose: z.string(), note: z.string(), testNote: z.string(),
  state: z.enum(['active', 'incomplete', 'unset']), source: z.enum(['dashboard', 'host', 'none']),
  updatedAt: IsoDateTime.nullable(), updatedBy: z.string().nullable(), fields: z.array(ConnectionField),
});
export type Connection = z.infer<typeof Connection>;
/** writable is false on an install without the managed secrets directory; enableCommands are the host commands that add it. */
export const ConnectionsResponse = z.object({writable: z.boolean(), readOnlyReason: z.string().nullable(), enableCommands: z.array(z.string()), connections: z.array(Connection)});
export type ConnectionsResponse = z.infer<typeof ConnectionsResponse>;
export const DiscordMessageSetting = z.object({
  id: z.string(),
  label: z.string(),
  description: z.string(),
  destination: z.enum(['channel', 'dm', 'host']),
  enabled: z.boolean(),
  sensitive: z.boolean(),
  warning: z.string(),
});
export type DiscordMessageSetting = z.infer<typeof DiscordMessageSetting>;
export const DiscordMessagesResponse = z.object({messages: z.array(DiscordMessageSetting)});
export const DiscordMessagesPut = z.object({messages: z.record(z.string(), z.boolean())});

export const ConnectionTest = z.object({ok: z.boolean(), message: z.string()});
export type ConnectionTest = z.infer<typeof ConnectionTest>;

/** Settings → Luma. The API key is never sent back: keySaved says whether one is in effect. */
export const LumaSettings = z.object({
  /** The owner's choice; free when no owner has chosen one. */
  plan: LumaPlan,
  /** The plan in force: Free when none was chosen (default) or Plus has no API key (no_key). */
  effectivePlan: LumaPlan,
  planReason: z.enum(['chosen', 'default', 'no_key']),
  keySaved: z.boolean(),
  keySavedAt: z.number().int().nullable(),
  /** The key comes from the host (LUMA_API_KEY_FILE), not Settings. */
  keyFromHost: z.boolean(),
  /** This install can save keys (MANAGED_SECRETS_DIR is set). */
  canSaveKey: z.boolean(),
  webhookRegistered: z.boolean(),
  /** The address Luma posts to; Cloudflare Access must let it through. */
  webhookUrl: z.string(),
  updatedAt: z.number().int().nullable(),
  updatedBy: z.string().nullable(),
});
export type LumaSettings = z.infer<typeof LumaSettings>;
export const LumaSettingsResponse = z.object({ settings: LumaSettings });
export type LumaSettingsResponse = z.infer<typeof LumaSettingsResponse>;
export const LumaSettingsPut = z.object({ plan: LumaPlan });
export const LumaKeyPut = z.object({ apiKey: z.string().trim().min(1).max(500) });
/** Field name to pasted value; every field of the connection is required. */
export const ConnectionValues = z.record(z.string().min(1).max(64), z.string().min(1).max(262144));
/** force saves although the test failed ("save anyway"); it never bypasses the format checks. reconnect confirms that connected Google accounts whose tokens the new client cannot open must reconnect (refused with 409 reason `reconnect_required` otherwise). */
export const ConnectionPutBody = z.object({values: ConnectionValues, force: z.boolean().optional(), reconnect: z.boolean().optional()});
/** reconnect=true confirms removing the only Google OAuth client although connected Google accounts then must reconnect. */
export const ConnectionDeleteQuery = z.object({reconnect: z.enum(['true']).optional()});
/** Without values, the test checks what is in effect now. */
export const ConnectionTestBody = z.object({values: ConnectionValues.optional()});
/** reconnectRequired: connected Google accounts that must reconnect after a confirmed change (0 normally). */
export const ConnectionSaved = z.object({connection: Connection, test: ConnectionTest, reconnectRequired: z.number().int().min(0)});
export const ConnectionCleared = z.object({connection: Connection, reconnectRequired: z.number().int().min(0)});

type Auth = 'owner' | Permission | 'public' | 'officer' | 'portal' | 'portal:builder' | 'portal:mentor' | 'token:bot' | `token:${(typeof SERVICE_TOKEN_SCOPES)[number]}`;
export interface EndpointSpec {
  method: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE';
  path: string;
  auth: Auth;
  query?: z.ZodType;
  body?: z.ZodType | 'multipart';
  response: z.ZodType | 'csv' | 'redirect' | 'binary';
}

/** `major` can hold several, separated by commas; docs/api.md#several-majors says how to read it. */
export const Member = z.object({
  person_id: MemberId, first_name: z.string(), last_name: z.string(),
  preferred_name: z.string().nullable(), uw_email: z.string().nullable(), cs_email: z.string().nullable(), personal_email: z.string().nullable(),
  major: z.string().nullable(), grad_year: z.string().nullable(), campus: z.string().nullable(), pronouns: z.string().nullable(), demographics: z.string().nullable(),
  join_date: z.string(), agreed_to_membership_agreement: z.number().int().min(0).max(1), has_been_cseed_officer: z.number().int().min(0).max(1),
});
export type Member = z.infer<typeof Member>;
export const MembersExportQuery = z.object({q:z.string().max(200).optional(),campus:z.string().max(100).optional(),gradYear:z.string().max(20).optional(),officer:z.enum(['yes','no']).optional(),limit:QueryInt.min(1).max(200).optional(),offset:QueryInt.min(0).max(1000000).default(0)});
/** `removed=yes`: the members removed in the last 30 days instead of the directory (Edit officers or Admin; never an agent). `rows=members`: without the officers who are no member. */
export const MembersQuery = MembersExportQuery.extend({limit:QueryInt.min(1).max(200).default(50),removed:z.enum(['yes']).optional(),rows:z.enum(['members']).optional()});
/** An active officer listed with the members. memberId is the member they are: the only one that their emails are, by a member record or confirmed. Several officers can have the same one. */
export const MemberOfficer = z.object({id:Id,name:z.string(),title:z.string().nullable(),subteams:z.array(z.string()),email:z.string(),memberId:MemberId.nullable(),isOwner:z.boolean().default(false)});
/** Where revoking a removed member's Cloudflare Access stands; `message` is the sentence to show. by_hand: the dashboard can't do it (no Access sync, a pending invite, or an email it didn't add). kept: their officer account stays on, so nothing is revoked. */
export const MemberAccess = z.object({state:z.enum(['none','removed','queued','held','by_hand','kept']),message:z.string()});
/** An officer account with one of a member's emails. on: Remove and Delete turn it off. shared: it stays on, because another member record uses the same email. off: this removal turned it off. left_off: it did, and Undo leaves it off because they were made a former officer since (`off` for someone without Edit officers). `access`: it has Cloudflare access that the dashboard ends with it. */
export const MemberAccount = z.object({id:Id,name:z.string(),email:z.string(),state:z.enum(['on','shared','off','left_off']),access:z.boolean().default(false)});
export type MemberAccount = z.infer<typeof MemberAccount>;
/** A removed member. `removing`: Cloudflare never confirmed it; remove them again or undo it to finish. `restored`: undone, but Cloudflare doesn't hold all of it. `mismatch`: `back`, Cloudflare has a removed member again as they were; `gone`, it lacks rows of a restored one. After `undoUntil` the kept record is erased. `registeredAgainOn`: the join date of a different record Cloudflare has under the same ID since, so Undo, Remove and Delete need `registeredAgain`. */
export const MemberRemoval = z.object({personId:MemberId,mismatch:z.enum(['back','gone']).nullable().default(null),state:z.enum(['removing','removed','restored']),removedAt:IsoDateTime,removedBy:z.string().nullable(),undoUntil:IsoDateTime,access:MemberAccess,accounts:z.array(MemberAccount).default([]),registeredAgainOn:z.string().nullable().default(null)});
/** A removal whose 30 days are over: the saved copy is erased and only Delete is left. `name` is known only for a potential alum, and only to Admin. */
export const PastRemoval = z.object({personId:MemberId,name:z.string().nullable(),removedAt:IsoDateTime,undoEndedAt:IsoDateTime,potentialAlum:z.boolean()});
export type PastRemoval = z.infer<typeof PastRemoval>;
export type MemberRemoval = z.infer<typeof MemberRemoval>;
/** A potential alum mark: someone to keep in touch with after they leave. Only Admin sees it. */
export const MemberAlum = z.object({markedAt:IsoDateTime,markedBy:z.string().nullable(),note:z.string().nullable()});
export type MemberAlum = z.infer<typeof MemberAlum>;
const MergePerson = z.object({id:MemberId,name:z.string()});
/** `removals` describes `items` when `removed=yes` was asked for, else it is empty; so is `pastRemovals`. `unfinishedRemovals` counts the removals and undos that won't finish by themselves, for the people who can finish them. `stuckMerges`: members whose merge or its undo waits for a person, only for Admin. `potentialAlums` are person ids, empty without Admin. */
export const MembersResponse = z.object({removals:z.array(MemberRemoval).default([]),pastRemovals:z.array(PastRemoval).default([]),unfinishedRemovals:z.number().int().default(0),stuckMerges:z.array(MergePerson).default([]),potentialAlums:z.array(MemberId).default([]),officers:z.array(MemberOfficer),officerRows:z.array(MemberOfficer),items:z.array(Member),total:z.number().int(),limit:z.number().int(),offset:z.number().int(),connected:z.boolean(),lastSync:z.number().nullable(),syncError:z.string(),facets:z.object({campus:z.array(z.string()),grad_year:z.array(z.string())})});
export const MemberResponse = z.object({member:Member});
/** An officer account that is only linked to a member. `paused`: Remove doesn't touch the link, Delete erases it. */
export const LinkedAccount = z.object({id:Id,name:z.string(),email:z.string(),paused:z.boolean()});
export type LinkedAccount = z.infer<typeof LinkedAccount>;
/** `accounts`: the officer accounts Remove or Delete would touch, empty for people who can do neither. `linkedAccounts`: those that are only linked to the member and stay on, for Edit officers. */
export const MemberDetailResponse = z.object({member:Member,removal:MemberRemoval.nullable().default(null),potentialAlum:MemberAlum.nullable().default(null),accounts:z.array(MemberAccount).default([]),linkedAccounts:z.array(LinkedAccount).default([])});
/** `accountsLeftOff`: names of the officer accounts the removal turned off that Undo leaves off, because their person was made a former officer since. */
export const MemberRestoredResponse = z.object({member:Member,accountsLeftOff:z.array(z.string())});
const MERGE_COLUMNS = ['first_name','last_name','preferred_name','uw_email','cs_email','personal_email','major','grad_year','campus','pronouns','join_date'] as const;
/** Merging two members; `:id` is the one who is kept. `take`: the details whose value comes from the other record, the rest stay. 409 for a new merge with `MEMBER_MERGING=off`; Undo still works. */
export const MemberMergePreviewRequest = z.object({extraId:MemberId,take:z.array(z.enum(MERGE_COLUMNS)).max(MERGE_COLUMNS.length)});
/** `fingerprint` is the preview's. When anything about the two has changed since, it answers 409 and changes nothing. */
export const MemberMergeRequest = MemberMergePreviewRequest.extend({fingerprint:z.string().min(1).max(64)});
export const MemberMergeUndoRequest = z.object({fingerprint:z.string().min(1).max(64)});
/** What the other record has. `formsDeleted`: forms that a merge deletes instead, because a member can have only one and the one that stays has its own; always 0 for an undo, where they count in `forms`. `linked`: rows in other tables of the membership database. `eventsJoined`: of `events`, those that both were at. `guests`: visits of guests with an email that was on both records, so it was nobody's. */
export const MergeMoves = z.object({forms:z.number().int(),formsDeleted:z.number().int(),linked:z.array(z.object({table:z.string(),rows:z.number().int()})),events:z.number().int(),eventsJoined:z.number().int(),guests:z.number().int(),builders:z.number().int(),officerLinks:z.number().int(),questions:z.number().int()});
export type MergeMoves = z.infer<typeof MergeMoves>;
const MergeAccount = z.object({id:Id,name:z.string(),email:z.string()});
/** What the officer lacks to confirm it, null for nothing. */
const MergeNeeds = z.enum(['deactivate_accounts','owner']).nullable();
/** POST /api/members/:id/merge/preview. Demographics are always null, whatever they are. `addresses`: emails that become confirmed for the kept member. `dropped`: emails of the two that will be neither on the result nor confirmed. `shared`: emails of the result that another member's record has too, with that member's name. `accounts`: active officer accounts with an email of either; a merge changes none. `invites`: null without Invite officers. `alum`: only for Admin, null when neither has a mark; `note` is the merged one. `undoEndsWith`: what makes the undo impossible for good when it is edited later (`any_detail`: any at all, alone or with `alum_mark`; `chosen`: a detail the merge changed; `alum_mark` only for Admin). */
export const MemberMergePreview = z.object({kept:Member,extra:Member,result:Member,moves:MergeMoves,addresses:z.array(z.string()),dropped:z.array(z.string()),shared:z.array(z.object({email:z.string(),member:z.string()})),accounts:z.array(MergeAccount),invites:z.array(MergeAccount).nullable(),needs:MergeNeeds,alum:z.object({kept:MemberAlum.nullable(),extra:MemberAlum.nullable(),note:z.string().nullable()}).nullable(),undoEndsWith:z.array(z.enum(['any_detail','name','join_date','chosen','alum_mark'])),fingerprint:z.string()});
export type MemberMergePreview = z.infer<typeof MemberMergePreview>;
export const MemberMergedResponse = z.object({member:Member,undoUntil:IsoDateTime});
/** Something an undo can't put back as it was. `unclear`: a visit that can't be shown to be one member's, and `goes` says who has it then. Otherwise somebody changed it since, and it stays as it is now, which can be with somebody else (`goes` is null). `name` can be an address. It is empty when the thing is gone, and always for `merged`. */
export const MergeStay = z.object({kind:z.enum(['confirmed','builders','links','dismissals','merged','reviews','guests']),name:z.string(),event:z.string().nullable(),goes:z.enum(['kept','extra']).nullable(),unclear:z.boolean()});
export type MergeStay = z.infer<typeof MergeStay>;
/** GET /api/members/:id/merge/undo. `kept` and `extra` as they will be; `back` counts what `extra` will have, `addresses` are the emails confirmed for them, both also since the merge. `alum`: the marks after it, only for Admin, null when neither has one. */
export const MemberMergeUndoPreview = z.object({kept:Member,extra:Member,undoUntil:IsoDateTime,back:MergeMoves,addresses:z.array(z.string()),stays:z.array(MergeStay),needs:MergeNeeds,alum:z.object({kept:MemberAlum.nullable(),extra:MemberAlum.nullable()}).nullable(),fingerprint:z.string()});
export type MemberMergeUndoPreview = z.infer<typeof MemberMergeUndoPreview>;
export const MemberMergeUndoneResponse = z.object({member:Member,extra:Member});
/** What keeps an unsettled merge from going on and from going back. `name` is the email, the officer or, for `other`, the reason saved at the last look, because nothing is in the way that can be named; `person` the other member. */
export const MergeThing = z.object({kind:z.enum(['address','visit','officer','alum','structure','other']),name:z.string(),person:MergePerson.nullable()});
export type MergeThing = z.infer<typeof MergeThing>;
/** GET /api/members/:id/merge/found: what Cloudflare holds now of a merge or undo that isn't finished, for either of the two. `answer`: only with `read` is there anything else. `stands`: where Cloudflare is; `unknown` when it is nowhere for certain. `tryAgainAt`: what was sent last may still run until then. */
export const MemberMergeFound = z.object({kind:z.enum(['merge','undo']),kept:MergePerson,extra:MergePerson,at:IsoDateTime,by:z.string().nullable(),answer:z.enum(['read','unreadable','silent','not_connected']),stands:z.enum(['start','step','end','unknown']).nullable(),tryAgainAt:IsoDateTime.nullable(),inTheWay:z.array(MergeThing),needs:MergeNeeds});
export type MemberMergeFound = z.infer<typeof MemberMergeFound>;
/** POST /api/members/:id/merge/look-again. `done`: what was asked for is finished. `back`: it was given up, and everything is as before it. */
export const MemberMergeLookResponse = z.object({result:z.enum(['done','back','waiting','stuck'])});
/** POST /api/members/:id/remove. `registeredAgain`: only for a removal Cloudflare never confirmed, when they registered again since; that registration is removed too, and Undo brings back the earlier details. */
export const MemberRemoveRequest = z.object({registeredAgain:z.boolean().optional()});
export const MemberRemovedResponse = z.object({removal:MemberRemoval});
/** POST /api/members/:id/restore. `registeredAgain`: keep the newer registration's details and put the rest back. Without it, a newer registration answers 409. */
export const MemberRestoreRequest = z.object({registeredAgain:z.boolean().optional()});
/** POST /api/members/:id/delete. `confirmName` is their first and last name, as shown (or their ID, once the name is erased). `fingerprint` is the one the delete-preview gave, for the list the officer approved; when Delete would erase something else by now, it answers 409 and erases nothing. `registeredAgain`: delete the newer registration too. Without it, one answers 409. */
export const MemberDeleteRequest = z.object({fingerprint:z.string().trim().min(1).max(64),confirmName:z.string().trim().min(1).max(600),registeredAgain:z.boolean().optional()});
/** Past event rows Delete leaves alone. `in_use`: another person has that email. `earlier_removal`: another removed member has it, who may be this same person under an older ID. `other_name`: the rows carry someone else's name. `unanswered`: a guest with the member's name, and nobody said in Needs review whether it is them. `same_name`: their name, under an email that isn't known to be theirs. `audit_log`: their name in audit log entries about someone else. `names`: the names on those rows. */
export const AttendanceKept = z.object({email:z.string(),names:z.array(z.string()),rows:z.number().int(),reason:z.enum(['in_use','earlier_removal','other_name','unanswered','same_name','audit_log'])});
export type AttendanceKept = z.infer<typeof AttendanceKept>;
/** One line of what Delete erases: what an event, or a file that waits for an answer (`eventId` null), has of the member. `survey`: an answer without a guest row. `otherName`: a name on it was never on their record. */
export const ErasedVisit = z.object({eventId:z.string().nullable(),eventName:z.string(),startsAt:z.string(),kind:z.enum(['guest','survey','host','file']),names:z.array(z.string()),emails:z.array(z.string()),otherName:z.boolean()});
export type ErasedVisit = z.infer<typeof ErasedVisit>;
/** Another record that Delete covers too, because it was merged into the member's. `name` is null once it is erased. */
export const MergedRecord = z.object({id:z.string(),name:z.string().nullable()});
/** GET /api/members/:id/delete-preview: what Delete would erase on past events now, newest first, what it would leave, and the records merged into theirs that go with it. `fingerprint` stands for this list; Delete needs it. */
export const MemberDeletePreviewResponse = z.object({merged:z.array(MergedRecord).default([]),erased:z.array(ErasedVisit),kept:z.array(AttendanceKept),fingerprint:z.string()});
export const MemberDeletedResponse = z.object({ok:z.literal(true),access:MemberAccess,accounts:z.array(MemberAccount).default([]),attendanceKept:z.array(AttendanceKept).default([])});
export const MemberAlumRequest = z.object({note:z.string().trim().max(500).nullable().optional()});
export const MemberAlumResponse = z.object({potentialAlum:MemberAlum.nullable()});
/** The member as Cloudflare has them after the former officer mark (`has_been_cseed_officer`) changed. */
export const MemberFormerResponse = z.object({member:Member});
/** eventsMoved: events whose attendance went to or from this member because an email changed. eventsKept: events recorded under an email this edit took out, which stay with them. emailsShared: emails this edit added that another member's record has too, with that member's name. */
export const MemberUpdateResponse = z.object({member:Member,eventsMoved:z.number().int().nonnegative(),eventsKept:z.number().int().nonnegative(),emailsShared:z.array(z.object({email:z.string(),member:z.string()}))});
export const MemberUpdateRequest = z.object({first_name:z.string().trim().min(1).max(254).optional(),last_name:z.string().trim().min(1).max(254).optional(),preferred_name:z.string().max(254).nullable().optional(),uw_email:z.email().max(254).nullable().optional(),cs_email:z.email().max(254).nullable().optional(),personal_email:z.email().max(254).nullable().optional(),major:z.string().max(254).nullable().optional(),grad_year:z.string().max(254).nullable().optional(),campus:z.string().max(254).nullable().optional(),pronouns:z.string().max(254).nullable().optional(),auditNote:z.string().trim().min(1).max(2000)}).strict();
/** Why two member records may be one person, the strongest first. `uw_email`: one UW address, in any case, or one NetID at uw.edu, u.washington.edu or washington.edu. `email`: another address on both. `name`: the same first and last name. `preferred_name`: the same only with a name one of them goes by. */
export const DuplicateReason = z.enum(['uw_email', 'email', 'name', 'preferred_name']);
export type DuplicateReason = z.infer<typeof DuplicateReason>;
/** `email`: the shared address as this record has it, or else their first one. */
export const DuplicatePerson = z.object({ kind: z.enum(['member', 'officer']), id: MemberId, name: z.string(), preferredName: z.string().nullable(), email: z.string().nullable(), joinDate: z.string().nullable(), title: z.string().nullable(), isOwner: z.boolean() });
/** Two member records that may be one person; the one that joined first comes first. `field`: where both have the shared address, when it is the same place. `fingerprint` stands for what is shown here; an answer sends it back. */
export const DuplicatePair = z.object({ reason: DuplicateReason, field: z.enum(['uw', 'cs', 'personal']).nullable(), people: z.array(DuplicatePerson).length(2), fingerprint: z.string() });
export type DuplicatePair = z.infer<typeof DuplicatePair>;
export const DuplicatesQuery = z.object({ limit: QueryInt.min(1).max(100).default(10), offset: QueryInt.min(0).max(1_000_000).default(0) });
/** GET /api/people/duplicates — the pairs of two members, or of an officer and a member (the officer first), that wait for an officer, the strongest reason first. `crowded`: a name or an address on too many records, so its pairs aren't listed. */
export const DuplicatesResponse = z.object({ items: z.array(DuplicatePair), total: z.number().int(), limit: z.number().int(), offset: z.number().int(), crowded: z.array(z.object({ reason: DuplicateReason, value: z.string(), members: z.number().int() })),
  /** This officer may merge two members. False with `MEMBER_MERGING=off`. */
  merging: z.boolean().default(false) });
export type DuplicatesResponse = z.infer<typeof DuplicatesResponse>;
/** POST /api/people/duplicates/dismiss — these two are not the same person. The pair comes back only for a stronger reason. 409 when the pair isn't on the list any more, or changed since `fingerprint`. */
/** `kind`: `officer_member` when the first ID is an officer's account; an owner's account takes an owner. */
export const DuplicateDismissRequest = z.object({ kind: z.enum(['members', 'officer_member']).optional(), personIds: z.array(MemberId.max(500)).length(2), fingerprint: z.string().min(1).max(64) });
/** `answerId` is this answer, for its Undo. */
export const DuplicateDismissedResponse = z.object({ answerId: Id });
/** POST /api/people/duplicates/undo — takes back that one answer; an earlier one about the pair stands. 409 when it was undone already, or the pair was answered again since. */
export const DuplicateUndoRequest = z.object({ answerId: z.string().min(1).max(64) });
/** Why a link doesn't count: the officer's emails name another member, the member was removed, their ID was registered again, or they are back without an Undo. */
export const OfficerLinkPause = z.enum(['emails', 'removed', 'registered_again', 'returned']);
export type OfficerLinkPause = z.infer<typeof OfficerLinkPause>;
/** The member an officer was linked to by hand. `revision` is for Unlink. */
export const OfficerLink = z.object({ memberId: MemberId, by: UserSummary.nullable(), at: IsoDateTime, paused: OfficerLinkPause.nullable(), pausedAt: IsoDateTime.nullable(), revision: z.string() });
export type OfficerLink = z.infer<typeof OfficerLink>;
/** What removing the member does to the account: turns it off, or leaves it on, because its email is on another member's record too or because no email is exactly the same. */
export const LinkRemoveEffect = z.enum(['turns_off', 'shared', 'stays']);
const LinkedPerson = z.object({ id: MemberId, name: z.string(), joinDate: z.string() });
/** An officer whose emails name two members, or whose link is paused (`link`; `member` has its ID in the directory now, `removal` is the one whose Undo brings them back, and only a `removed` one ends at `undoUntil`, `match` is whose line the officer is on by an email). `claims`: each email that names a member; `email` is null for an old sign-in email that isn't shown. */
export const OfficerReview = z.object({ id: Id, name: z.string(), title: z.string().nullable(), isOwner: z.boolean(), active: z.boolean(), claims: z.array(z.object({ field: z.enum(['school', 'personal', 'sign_in']), email: z.string().nullable(), member: LinkedPerson })), match: LinkedPerson.nullable(), link: OfficerLink.nullable(), member: LinkedPerson.nullable(), removal: z.object({ name: z.string(), state: z.enum(['removing', 'removed', 'restored']), undoUntil: IsoDateTime }).nullable() });
export type OfficerReview = z.infer<typeof OfficerReview>;
/** GET /api/people/officer-links — `conflicts`: officers whose emails name two members. `paused`: every paused link, whatever paused it. */
export const OfficerLinksResponse = z.object({ conflicts: z.array(OfficerReview), paused: z.array(OfficerReview) });
export const CurrentOfficerLinkQuery = z.object({ userId: z.string().min(1).max(64) });
/** GET /api/people/officer-links/current — the link an account has, paused or not and also when the account is off, with the `revision` that ends it. `member`: who has that ID in the directory now. */
export const CurrentOfficerLink = z.object({ link: OfficerLink.nullable(), member: LinkedPerson.nullable(), hostedEvents: z.number().int() });
export type CurrentOfficerLink = z.infer<typeof CurrentOfficerLink>;
export const OfficerLinkQuery = z.object({ userId: z.string().min(1).max(64), memberId: MemberId.max(500) });
/** GET /api/people/officer-links/preview — both sides of a link, and what Remove would do to the account: turn it off, leave it on because its email is on another member's record too, or leave it on. `link`: the paused one this would replace. 409 when they can't be linked. */
export const OfficerLinkPreview = z.object({
  officer: z.object({ id: Id, name: z.string(), title: z.string().nullable(), subteams: z.array(z.string()), emails: z.array(z.string()) }),
  member: z.object({ id: MemberId, name: z.string(), preferredName: z.string().nullable(), major: z.string().nullable(), gradYear: z.string().nullable(), campus: z.string().nullable(), emails: z.array(z.string()), joinDate: z.string() }),
  reason: DuplicateReason.nullable(), remove: LinkRemoveEffect, link: OfficerLink.nullable(), hostedEvents: z.number().int(), fingerprint: z.string(),
});
export type OfficerLinkPreview = z.infer<typeof OfficerLinkPreview>;
/** POST /api/people/officer-links — 409 when either side changed since `fingerprint`. */
export const OfficerLinkRequest = z.object({ userId: z.string().min(1).max(64), memberId: MemberId.max(500), fingerprint: z.string().min(1).max(64) });
export const OfficerLinkedResponse = z.object({ revision: z.string() });
/** POST /api/people/officer-links/unlink — 409 when the link was changed or ended since. */
export const OfficerUnlinkRequest = z.object({ userId: z.string().min(1).max(64), revision: z.string().min(1).max(64) });
/** A dashboard account of someone on a profile. `match`: how it is this member's, by an email, a link or both; null for people who can't link. */
export const PersonOfficer = z.object({ id: Id, name: z.string(), title: z.string().nullable(), isOwner: z.boolean(), match: z.object({ byEmail: z.boolean(), email: z.string().nullable(), link: OfficerLink.nullable(), remove: LinkRemoveEffect, hostedEvents: z.number().int() }).nullable() });
export type PersonOfficer = z.infer<typeof PersonOfficer>;
/** `uw`, `cs`, `personal`: from the member record. `confirmed`: an officer said a guest with it is them. `luma`: from an event registration. */
export const PersonEmail = z.object({ email: z.string(), source: z.enum(['uw', 'cs', 'personal', 'confirmed', 'luma']), confirmedBy: z.string().nullable(), confirmedAt: IsoDateTime.nullable() });
export type PersonEmail = z.infer<typeof PersonEmail>;
/** One event of one person. `noShow`: registered, not checked in, and someone else was. `beforeJoining`: before a member's join date. */
export const PersonEvent = z.object({ id: Id, name: z.string(), startsAt: IsoDateTime, location: z.string().nullable(), term: z.string(), cancelled: z.boolean(), upcoming: z.boolean(), rsvp: z.boolean(), attended: z.boolean(), hosted: z.boolean(), noShow: z.boolean(), beforeJoining: z.boolean() });
export type PersonEvent = z.infer<typeof PersonEvent>;
/** A guest who became part of this member. `answer`: an officer said "It's them" (else a member record had the email). `blocked`: why it can't be undone now. */
export const PersonMerge = z.object({ id: Id, email: z.string(), name: z.string().nullable(), by: z.string().nullable(), at: IsoDateTime, answer: z.boolean(), events: z.number().int().nonnegative(), blocked: z.string().nullable() });
export type PersonMerge = z.infer<typeof PersonMerge>;
/**
 * GET /api/people/:id: a member, a removed member (Edit officers or Admin, while their name is
 * known) or an attendee. The id of an attendee who became a member answers with that member.
 * Figures leave out cancelled events; `rsvp` and `hosted` count upcoming ones too; `rate` counts events that have started, as Home does.
 * `past`: a removal whose 30 days are over, with a name only a potential alum mark kept (Admin).
 */
export const PersonProfile = z.object({
  id: MemberId, kind: z.enum(['member', 'removed', 'attendee']), name: z.string(),
  member: Member.nullable(), joinedTerm: z.string().nullable(), firstSeenAt: IsoDateTime.nullable(),
  removal: MemberRemoval.nullable(), past: PastRemoval.nullable(), potentialAlum: MemberAlum.nullable(), accounts: z.array(MemberAccount),
  /** Their active accounts. */
  officers: z.array(PersonOfficer),
  /** Accounts that are off and still linked to them, for people who can unlink. */
  offOfficers: z.array(PersonOfficer).default([]),
  figures: z.object({ rsvp: z.number().int(), attended: z.number().int(), hosted: z.number().int(), rate: z.object({ attended: z.number().int(), of: z.number().int() }) }),
  emails: z.array(PersonEmail), events: z.array(PersonEvent), merges: z.array(PersonMerge),
  /** The Discord accounts the membership site has for them, several after a merge. Null for anybody who isn't a member now. The id is text: JavaScript rounds a number that long. */
  discord: z.array(z.object({ id: z.string(), username: z.string() })).nullable().default(null),
  /** This officer may merge them with another member. False with `MEMBER_MERGING=off`. */
  merging: z.boolean().default(false),
  /** A merge of this member that can still be undone or isn't settled, for people who may merge. `stuck`: it waits for a person, not for Cloudflare. `alumMark`: marking or clearing them as a potential alum now ends the undo; false for people without Admin. */
  merge: z.object({ state: z.enum(['merging', 'merged', 'undoing']), stuck: z.boolean(), otherId: MemberId, otherName: z.string(), by: z.string().nullable(), at: IsoDateTime, undoUntil: IsoDateTime, alumMark: z.boolean() }).nullable().default(null),
});
export type PersonProfile = z.infer<typeof PersonProfile>;
/** POST /api/people/merges/:id/undo. `events` moved to `personId`: the guest again, or the member named in `member` who has the email by now. 409 says why it can't be done. */
export const MergeUndoneResponse = z.object({ ok: z.literal(true), events: z.number().int().nonnegative(), personId: MemberId.nullable(), member: z.string().nullable() });
export const CloudflareSyncResponse = z.object({ok:z.literal(true),connected:z.boolean()});
/** Traffic security: available counts, confirmed dataset unavailable, or optional-query error. Older snapshots omit the flag. */
export const CloudflareWidget = z.object({id:z.string(),connected:z.boolean(),lastSync:z.number().nullable(),error:z.string(),data:z.object({securityEvents:z.enum(['available','unavailable','error']).optional()}).passthrough().nullable()});
export const CloudflareWidgetsResponse = z.object({widgets:z.array(CloudflareWidget)});

// External Contacts
/** A tag on contacts, with how many contacts have it. The built-in ids are speaker, mentor and club_support. */
export const ContactType = z.object({ id: Id, name: z.string(), hue: z.enum(TAG_HUES), builtin: z.boolean(), contacts: z.number().int().nonnegative() });
export type ContactType = z.infer<typeof ContactType>;
export const ContactTypeCreateRequest = z.object({ name: z.string().trim().min(1).max(40), hue: z.enum(TAG_HUES) });
export const ContactTypePatchRequest = ContactTypeCreateRequest.partial();
export const ContactTypeResponse = z.object({ type: ContactType });
export const OutreachChannel = z.enum(['email', 'linkedin', 'discord', 'phone', 'in_person']);
export const OutreachOutcome = z.enum(['awaiting_reply', 'interested', 'confirmed', 'declined', 'follow_up']);
export const ContactOutreach = z.object({ id: Id, officerId: Id, officerName: z.string(), date: IsoDateTime, channel: OutreachChannel, outcome: OutreachOutcome, note: z.string(), createdAt: z.number().int() });
export const Contact = z.object({
 id: Id, name: z.string(), org: z.string(), role: z.string(), types: z.array(Id), hasSpokenForUs: z.boolean(),
 topics: z.array(z.string()), email: z.string(), linkedin: z.string(), notes: z.string(),
 createdAt: z.number().int(), updatedAt: z.number().int(),
 events: z.array(z.object({ id: Id, name: z.string(), startsAt: z.union([IsoDateTime, z.literal('')]), tentativeFrom: IsoDate.nullable(), tentativeTo: IsoDate.nullable() })),
 outreach: z.array(ContactOutreach), lastOutreach: ContactOutreach.nullable(),
});
export type Contact = z.infer<typeof Contact>;
export const ContactCreateRequest = z.object({ hasSpokenForUs: z.boolean().optional(), name: z.string().trim().min(1).max(200), org: z.string().trim().max(200).optional(), role: z.string().trim().max(200).optional(), types: z.array(Id).max(100).optional(),
 topics: z.array(z.string().trim().min(1).max(100)).max(30).optional(), email: z.union([z.string().trim().pipe(z.email().max(254)), z.literal('')]).optional(), linkedin: z.union([z.string().trim().pipe(z.url({ protocol: /^https?$/ }).max(2000)), z.literal('')]).optional(), notes: z.string().max(10000).optional(), eventIds: z.array(Id).max(100).optional() });
export const ContactPatchRequest = ContactCreateRequest.partial();
export const ContactResponse = z.object({ contact: Contact });
export const ContactsQuery = z.object({ hasSpokenForUs: z.enum(['true', 'false']).optional(), q: z.string().trim().max(100).optional(), type: Id.optional(), topic: z.string().trim().max(100).optional() });
export const OutreachCreateRequest = z.object({ date: IsoDateTime, channel: OutreachChannel, outcome: OutreachOutcome, note: z.string().max(10000).optional() });

export const BuildspaceProjectBody = z.object({
 name: z.string().trim().min(1).max(200), description: z.string().max(10000),
 track: z.enum(BUILDSPACE_TRACKS), stage: z.enum(BUILDSPACE_STAGES),
 links: z.array(z.url().refine(s => /^https?:\/\//.test(s))).max(10), mentorIds: z.array(Id).max(2),
 /** Required when creating; a project's cohort never changes. */
 cohortId: Id.optional(),
});
export const BuildspaceProject = BuildspaceProjectBody.extend({id: Id, updatedAt: z.number().int(), cohortId: Id, archivedAt: z.number().int().nullable(), lastActivityDate: IsoDate.nullable(),
 /** Archived builders included, even when the register leaves them out. */
 builderCount: z.number().int()});
export type BuildspaceProject = z.infer<typeof BuildspaceProject>;
export const BuildspacePersonBody = z.object({
 name: z.string().trim().min(1).max(200), memberId: MemberId.nullable().optional(), discordId: DiscordId.nullable().optional(), projectId: Id, joinedOn: IsoDate,
 designation: z.string().trim().max(80).optional(), pronouns: z.string().trim().max(40).optional(), bio: z.string().trim().max(500).optional(),
 email: z.string().trim().toLowerCase().max(254).email().nullable().optional(),
});
export const BuildspacePerson = BuildspacePersonBody.extend({
 id: Id, memberId: MemberId.nullable(), discordId: DiscordId.nullable(), cohortId: Id, archivedAt: z.number().int().nullable(),
 designation: z.string(), pronouns: z.string(), bio: z.string(), email: z.string().nullable(),
 /** The builder's portal account, when one exists. */
 accountId: Id.nullable(), accountStatus: z.enum(['invited', 'active', 'disabled']).nullable(),
 /** Latest project-wide or own activity, retained outside the bounded history page. */
 lastActivityDate: IsoDate.nullable(),
 /** Own entries only, also those outside the bounded history page. */
 hasActivity: z.boolean(),
});
export type BuildspacePerson = z.infer<typeof BuildspacePerson>;
export const BuildspaceActivityBody = z.object({
 projectId: Id, personId: Id.nullable().optional(), mentorId: Id.nullable().optional(),
 kind: z.enum(['weekly','mentor','request','purchase','absence']), date: IsoDate,
 body: z.string().trim().min(1).max(10000), status: z.enum(['open','resolved','on-track','needs-help']), purchaseId: Id.nullable().optional(),
 visibility: z.enum(['team','mentors','officers']).optional(),
});
export const BuildspaceActivity = BuildspaceActivityBody.extend({
 id: Id, personId: Id.nullable(), mentorId: Id.nullable(), purchaseId: Id.nullable(),
 source: z.enum(['manual','discord']), externalId: z.string().nullable(), createdAt: z.number().int(),
 purchaseTitle: z.string().nullable(), purchaseStatus: z.string().nullable(), purchaseNeededBy: IsoDate.nullable(),
 visibility: z.enum(['team','mentors','officers']), authorAccountId: Id.nullable(), authorName: z.string().nullable(),
});
export type BuildspaceActivity = z.infer<typeof BuildspaceActivity>;
/** Check-in weeks are date ranges in the club time zone; see docs/launchpad-cohorts.md. */
export const BuildspaceWeek = z.object({start: IsoDate, due: IsoDate});
export const DueTime = z.string().regex(/^([01]\d|2[0-3]):[0-5]\d$/);
export const BuildspaceWeekRule = z.object({effectiveFrom: IsoDate, dueWeekday: z.number().int().min(0).max(6), dueTime: DueTime.nullable(), updatedAt: z.number().int(), updatedBy: z.string().nullable()});
export const BuildspaceSchedule = z.object({
 timezone: z.string(), today: IsoDate, current: BuildspaceWeekRule, pending: BuildspaceWeekRule.nullable(),
 week: BuildspaceWeek, dueAt: IsoDateTime, pastDue: z.boolean(), pendingFirstWeek: BuildspaceWeek.nullable(),
});
export type BuildspaceSchedule = z.infer<typeof BuildspaceSchedule>;
export const BuildspaceScheduleBody = z.object({dueWeekday: z.number().int().min(0).max(6), dueTime: DueTime.nullable().optional()});
export const BuildspaceEntryResponse = z.object({ok: z.literal(true), week: BuildspaceWeek});
// ───────────── Launchpad cohorts, portal accounts, mentor roster (docs/launchpad-cohorts.md) ─────────────
export const Email = z.string().trim().toLowerCase().max(254).email();
export const LaunchpadVisibility = z.enum(['team', 'mentors', 'officers']);
export type LaunchpadVisibility = z.infer<typeof LaunchpadVisibility>;
export const LaunchpadCohortBody = z.object({
 name: z.string().trim().min(1).max(100), startsOn: IsoDate, endsOn: IsoDate.nullable().optional(),
});
export const LaunchpadCohortPatch = LaunchpadCohortBody.partial().extend({status: z.enum(['active', 'archived']).optional()});
export const LaunchpadCohort = z.object({
 id: Id, name: z.string(), startsOn: IsoDate, endsOn: IsoDate.nullable(), status: z.enum(['active', 'archived']),
 createdAt: z.number().int(), updatedAt: z.number().int(),
 counts: z.object({projects: z.number().int(), builders: z.number().int(), invited: z.number().int()}),
});
export type LaunchpadCohort = z.infer<typeof LaunchpadCohort>;
export const LaunchpadAccountStatus = z.enum(['invited', 'active', 'disabled']);
/** A portal account as officers see it. Invite tokens are never part of it. */
export const LaunchpadAccount = z.object({
 id: Id, kind: z.enum(['builder', 'mentor']), email: z.string(), name: z.string(), status: LaunchpadAccountStatus,
 cohortId: Id.nullable(), personId: Id.nullable(), contactId: Id.nullable(), discordLinked: z.boolean(),
 inviteExpiresAt: z.number().int().nullable(), inviteExpired: z.boolean(), inviteSentAt: z.number().int().nullable(), inviteError: z.string().nullable(),
 createdAt: z.number().int(), acceptedAt: z.number().int().nullable(), onboardedAt: z.number().int().nullable(), lastLoginAt: z.number().int().nullable(),
});
export type LaunchpadAccount = z.infer<typeof LaunchpadAccount>;
export const LaunchpadInviteMethod = z.enum(['email', 'link', 'both']);
export const LaunchpadInviteBody = z.object({
 invites: z.array(z.object({email: Email, name: z.string().trim().max(200).optional()})).min(1).max(200),
 method: LaunchpadInviteMethod.default('email'),
});
export const LaunchpadInviteLink = z.object({accountId: Id, email: z.string(), url: z.string()});
export const LaunchpadInviteResponse = z.object({
 accounts: z.array(LaunchpadAccount), links: z.array(LaunchpadInviteLink),
 skipped: z.array(z.object({email: z.string(), reason: z.enum(['already_active', 'disabled', 'duplicate'])})),
 emailConfigured: z.boolean(),
});
/** emailConfigured: only a resend says whether the invite is emailed too. */
export const LaunchpadAccountResponse = z.object({account: LaunchpadAccount, link: LaunchpadInviteLink.nullable(), emailConfigured: z.boolean().optional()});
export const LaunchpadMentorInviteBody = z.object({email: Email.optional(), method: LaunchpadInviteMethod.default('email')});
export const LaunchpadMentorSettingsBody = z.object({available: z.boolean(), maxProjects: z.number().int().min(1).max(50).nullable()});
/** A roster row: a mentor contact with availability, cap, load and portal account state. */
export const LaunchpadMentor = z.object({
 id: Id, name: z.string(), org: z.string(), topics: z.array(z.string()), email: z.string(),
 available: z.boolean(), maxProjects: z.number().int().nullable(), load: z.number().int(),
 account: z.object({id: Id, status: LaunchpadAccountStatus, inviteExpired: z.boolean(), lastLoginAt: z.number().int().nullable()}).nullable(),
});
export type LaunchpadMentor = z.infer<typeof LaunchpadMentor>;
export const LaunchpadAssignment = z.object({projectId: Id, mentorId: Id});
export const LaunchpadAutoAssignPreview = z.object({
 assignments: z.array(LaunchpadAssignment), unassigned: z.array(Id),
 mentors: z.array(z.object({id: Id, loadBefore: z.number().int(), loadAfter: z.number().int(), hasAccount: z.boolean()})),
});
export const LaunchpadAutoAssignBody = z.object({assignments: z.array(LaunchpadAssignment).min(1).max(500)});
export const LaunchpadAutoAssignResponse = z.object({ok: z.literal(true), assigned: z.number().int()});
export const LaunchpadOk = z.object({ok: z.literal(true)});
export const ActivityHistoryQuery = z.object({activityCursor: z.string().max(128).optional()});
export const LaunchpadQuery = ActivityHistoryQuery.extend({cohort: Id.optional(), archived: z.enum(['0', '1']).optional()});

// Portal (builder / mentor accounts; their own cookie, never an officer session).
export const PortalInvitePreview = z.object({
 valid: z.boolean(), reason: z.enum(['expired', 'used', 'disabled', 'not_found']).nullable(),
 kind: z.enum(['builder', 'mentor']).nullable(), cohortName: z.string().nullable(), emailHint: z.string().nullable(), name: z.string().nullable(),
});
export const PortalInviteQuery = z.object({token: z.string().min(1).max(128)});
export const PortalMe = z.object({
 account: z.object({id: Id, kind: z.enum(['builder', 'mentor']), name: z.string(), email: z.string(), status: LaunchpadAccountStatus, onboarded: z.boolean()}),
 cohort: z.object({id: Id, name: z.string(), status: z.enum(['active', 'archived'])}).nullable(),
 officer: z.boolean(),
});
export type PortalMe = z.infer<typeof PortalMe>;
export const PortalPerson = z.object({
 id: Id, name: z.string(), pronouns: z.string(), designation: z.string(), bio: z.string(), joinedOn: IsoDate,
});
export type PortalPerson = z.infer<typeof PortalPerson>;
export const PortalMentorCard = z.object({id: Id, name: z.string(), org: z.string(), topics: z.array(z.string())});
export const PortalProject = z.object({
 id: Id, name: z.string(), description: z.string(), track: z.enum(BUILDSPACE_TRACKS), stage: z.enum(BUILDSPACE_STAGES),
 links: z.array(z.string()), archived: z.boolean(), lastActivityDate: IsoDate.nullable(),
});
export type PortalProject = z.infer<typeof PortalProject>;
export const PortalActivity = z.object({
 id: Id, projectId: Id, personId: Id.nullable(), mentorId: Id.nullable(),
 kind: z.enum(['weekly', 'mentor', 'request', 'purchase', 'absence']), date: IsoDate, body: z.string(),
 status: z.enum(['open', 'resolved', 'on-track', 'needs-help']), visibility: LaunchpadVisibility,
 authorName: z.string().nullable(), createdAt: z.number().int(),
});
export type PortalActivity = z.infer<typeof PortalActivity>;
export const PortalWeekStatus = z.enum(['done', 'awaiting', 'past-due', 'not-joined']);
export const PortalBuilderResponse = z.object({
 activityNextCursor: z.string().nullable().optional(),
 cohort: z.object({id: Id, name: z.string(), status: z.enum(['active', 'archived']), startsOn: IsoDate, endsOn: IsoDate.nullable()}),
 onboarded: z.boolean(), readOnly: z.boolean(),
 me: PortalPerson.nullable(), email: z.string(),
 project: PortalProject.nullable(), teammates: z.array(PortalPerson), mentors: z.array(PortalMentorCard),
 activity: z.array(PortalActivity), schedule: BuildspaceSchedule, thisWeek: PortalWeekStatus,
 joinable: z.array(z.object({id: Id, name: z.string(), track: z.enum(BUILDSPACE_TRACKS), description: z.string(), builders: z.array(z.string())})),
});
export type PortalBuilderResponse = z.infer<typeof PortalBuilderResponse>;
export const PortalProfileBody = z.object({
 name: z.string().trim().min(1).max(200), pronouns: z.string().trim().max(40), designation: z.string().trim().max(80), bio: z.string().trim().max(500),
});
export const PortalNewProject = z.object({
 name: z.string().trim().min(1).max(200), description: z.string().max(10000), track: z.enum(BUILDSPACE_TRACKS),
 links: z.array(z.url().refine(s => /^https?:\/\//.test(s))).max(10),
});
export const PortalOnboardingBody = PortalProfileBody.extend({
 project: z.discriminatedUnion('mode', [
  z.object({mode: z.literal('new')}).extend(PortalNewProject.shape),
  z.object({mode: z.literal('join'), projectId: Id}),
 ]),
});
export const PortalProjectPatch = PortalNewProject.extend({stage: z.enum(BUILDSPACE_STAGES)});
export const PortalBuilderActivityBody = z.object({
 kind: z.enum(['weekly', 'request', 'absence']), date: IsoDate, body: z.string().trim().min(1).max(10000),
 status: z.enum(['open', 'on-track', 'needs-help']),
});
export const PortalMentorProject = PortalProject.extend({
 cohortName: z.string(), builders: z.array(PortalPerson.extend({thisWeek: PortalWeekStatus})),
 coMentors: z.array(PortalMentorCard), activity: z.array(PortalActivity),
 flags: z.object({awaiting: z.number().int(), needsHelp: z.boolean(), openRequests: z.number().int()}),
});
export type PortalMentorProject = z.infer<typeof PortalMentorProject>;
export const PortalMentorResponse = z.object({
 activityNextCursor: z.string().nullable().optional(),
 mentor: PortalMentorCard, projects: z.array(PortalMentorProject), schedule: BuildspaceSchedule,
});
export type PortalMentorResponse = z.infer<typeof PortalMentorResponse>;
export const PortalMentorActivityBody = z.object({
 projectId: Id, personId: Id.nullable().optional(), date: IsoDate, body: z.string().trim().min(1).max(10000),
 status: z.enum(['on-track', 'needs-help']), visibility: z.enum(['team', 'mentors']),
});

export const BuildspaceResponse = z.object({
 activityNextCursor: z.string().nullable().optional(),
 projects: z.array(BuildspaceProject), people: z.array(BuildspacePerson),
 mentors: z.array(LaunchpadMentor),
 activity: z.array(BuildspaceActivity), weekStart: IsoDate, weekDue: IsoDate, today: IsoDate, schedule: BuildspaceSchedule,
 /** All cohorts, newest first; the register below is for `cohortId`. Null only when no cohort exists yet. */
 cohorts: z.array(LaunchpadCohort), cohortId: Id.nullable(),
 /** Builder portal accounts of the selected cohort (invites included). */
 accounts: z.array(LaunchpadAccount),
});
export type BuildspaceData = z.infer<typeof BuildspaceResponse>;
export const BuildspaceIngest = z.object({
 discordId: DiscordId, externalId: z.string().trim().min(1).max(100), kind: z.literal('weekly'), date: IsoDate,
 body: z.string().trim().min(1).max(10000), status: z.enum(['resolved','on-track','needs-help']),
});
export const BOT_SETTINGS_LIST_MAX = 20;
const BotIdList = z.array(DiscordId).max(BOT_SETTINGS_LIST_MAX);
/**
 * What an owner changed for the club's Discord bot. A field that is missing keeps the value from the
 * bot's setup; an empty list means none. Never a key, token or the server's ID.
 */
export const BotSettings = z.object({
 memberRoleId: DiscordId.optional(), builderRoleId: DiscordId.optional(), mentorRoleId: DiscordId.optional(), officerRoleId: DiscordId.optional(),
 officerChannelId: DiscordId.optional(), officerChannelViewerIds: BotIdList.optional(), mentionChannelIds: BotIdList.optional(), practiceMode: z.boolean().optional(),
});
export type BotSettings = z.infer<typeof BotSettings>;
/**
 * GET /api/bot/settings. `revision` is 0 until the first save and goes up with each; a restored backup
 * can lower it, so the bot takes any other number as a change.
 */
export const BotSettingsResponse = z.object({revision: z.number().int().min(0), settings: BotSettings});
/** All the settings as the bot has them: an ID that isn't set is null, an empty list means none. */
export const BotValues = z.object({
 memberRoleId: DiscordId.nullable(), builderRoleId: DiscordId.nullable(), mentorRoleId: DiscordId.nullable(), officerRoleId: DiscordId.nullable(),
 officerChannelId: DiscordId.nullable(), officerChannelViewerIds: BotIdList, mentionChannelIds: BotIdList, practiceMode: z.boolean(),
});
export type BotValues = z.infer<typeof BotValues>;
/**
 * POST /api/bot/settings/current: what the bot uses now, and what its own setup says. It reports after a
 * start and after each revision that it applied or refused; the last report wins. `appliedRevision` is null
 * while it uses none from the dashboard. Fields the dashboard doesn't know are ignored and not stored.
 */
export const BotReportBody = z.object({
 appliedRevision: z.number().int().min(0).nullable(), refused: z.object({revision: z.number().int().min(0), setting: z.string().nullish()}).nullable(),
 settings: BotValues, setupSettings: BotValues,
});
/** The last report as an owner sees it. `setting` is null when the dashboard doesn't know its name. */
export const BotCurrent = BotReportBody.extend({
 refused: z.object({revision: z.number().int().min(0), setting: BotValues.keyof().nullable()}).nullable(), reportedAt: z.string(),
});
export type BotCurrent = z.infer<typeof BotCurrent>;
/** What Settings shows an owner. `updatedBy` is a name; `current` is null until the bot reports. */
export const DiscordBotSettings = BotSettingsResponse.extend({updatedAt: z.string().nullable(), updatedBy: z.string().nullable(), current: BotCurrent.nullable()});
export type DiscordBotSettings = z.infer<typeof DiscordBotSettings>;
/**
 * PUT /api/settings/discord-bot replaces all of them: null is the same as missing, and {} goes back to the
 * bot's setup. The roles must differ and a list has no doubles. `revision` is the one that was
 * read: 409 when someone saved since. A save that changes nothing keeps the revision.
 */
export const DiscordBotSettingsPut = z.object({revision: z.number().int().min(0), settings: z.object({
 memberRoleId: DiscordId.nullish(), builderRoleId: DiscordId.nullish(), mentorRoleId: DiscordId.nullish(), officerRoleId: DiscordId.nullish(),
 officerChannelId: DiscordId.nullish(), officerChannelViewerIds: BotIdList.nullish(), mentionChannelIds: BotIdList.nullish(), practiceMode: z.boolean().nullish(),
})});

/** GET /api/bot/launchpad-roles: who gets which Discord role. Nothing else about a person belongs here. */
export const LaunchpadRolesResponse = z.object({
 roles: z.array(z.object({discordId: z.string().min(1), kind: z.enum(['builder', 'mentor'])})),
});

/** `name`: discord, database, feed, model, …; an unknown one is fine. A name left out means "not known yet", not "fine". */
export const BotCheck = z.object({ name: z.string().regex(/^[a-z][a-z0-9_-]{0,31}$/), ok: z.boolean() });
/** POST /api/bot/status, once a minute from each Discord bot. Unknown fields are ignored and never stored; no free text. */
export const BotStatusRequest = z.object({
  version: z.string().min(1).max(50),
  startedAt: IsoDateTime,
  practiceMode: z.boolean().nullable().optional(),
  checks: z.array(BotCheck).max(10),
});
/** Only ever grows: bots ignore what they don't know. */
export const BotStatusResponse = z.object({
  apiVersion: z.literal(1),
  /** One word for each thing this dashboard has for bots (docs/integrations.md#bots). */
  features: z.array(z.string()),
  clubTimezone: IanaTimezone,
  now: IsoDateTime,
  key: z.object({ expiresAt: IsoDateTime.nullable() }),
});
/** A service token of a bot: every one that isn't revoked, and the one the bot last called with even if it is. */
export const BotKey = z.object({
  id: Id,
  name: z.string(),
  prefix: z.string(),
  scopes: z.array(ServiceTokenScope),
  createdBy: z.string(),
  /** Their account is on. */
  creatorActive: z.boolean(),
  /** They still hold what the key needs; without that the dashboard refuses it. */
  creatorAllowed: z.boolean(),
  createdAt: IsoDateTime,
  lastUsedAt: IsoDateTime.nullable(),
  expiresAt: IsoDateTime.nullable(),
  revokedAt: IsoDateTime.nullable(),
});
export type BotKey = z.infer<typeof BotKey>;
/** `waiting`: the dashboard itself started less than five minutes ago and hasn't heard from the bot since. */
export const BotState = z.enum(['never', 'waiting', 'ok', 'degraded', 'offline']);
export type BotState = z.infer<typeof BotState>;
export const BotView = z.object({
  /** `public`: the bot in the club's Discord server. */
  bot: z.enum(['dobby', 'public']),
  state: BotState,
  lastSeenAt: IsoDateTime.nullable(),
  version: z.string().nullable(),
  startedAt: IsoDateTime.nullable(),
  practiceMode: z.boolean().nullable(),
  checks: z.array(BotCheck),
  /** The key it last called with, which may be revoked since. */
  keyId: Id.nullable(),
  keys: z.array(BotKey),
});
export type BotView = z.infer<typeof BotView>;
/** GET /api/settings/bots */
export const SettingsBotsResponse = z.object({ bots: z.array(BotView) });

// Org-wide Google-backed calendar. Date ranges are inclusive for tentative items.
export const OrgCalendarKey = z.enum(['internal', 'external', 'programs', 'events']);
export type OrgCalendarKey = z.infer<typeof OrgCalendarKey>;
export const OrgCalendar = z.object({ key: OrgCalendarKey, name: z.string(), googleCalendarId: z.string().nullable(), hue: z.string(), locked: z.boolean() });
export type OrgCalendar = z.infer<typeof OrgCalendar>;
/** kind 'all' (ref '') is every active officer. */
export const OrgInvitee = z.union([z.object({ kind: z.enum(['subteam','user','email']), ref: z.string().min(1).max(254) }), z.object({ kind: z.literal('all'), ref: z.literal('') })]);
export type OrgInvitee = z.infer<typeof OrgInvitee>;
export const OrgResponseStatus = z.enum(['needsAction','accepted','tentative','declined']);
export const OrgAttendee = z.object({ email: z.string(), userId: Id.nullable(), name: z.string().nullable(), status: OrgResponseStatus });
export type OrgAttendee = z.infer<typeof OrgAttendee>;
export const OrgReminder = z.object({ method: z.enum(['email','popup']), minutes: z.number().int().min(0).max(40320) });
/** A manual org calendar item: a meeting, or a deadline (a task due on one all-day date). */
export const OrgItemKind = z.enum(['meeting','deadline']);
export const OrgEventWriteRequest = z.object({
 calendarKey: OrgCalendarKey, title: z.string().trim().min(1).max(200), description: z.string().max(10000).optional(), location: z.string().max(500).optional(),
 startsAt: z.string().nullable().optional(), endsAt: z.string().nullable().optional(), allDay: z.boolean().optional(),
 tentativeFrom: IsoDate.nullable().optional(), tentativeTo: IsoDate.nullable().optional(), rrule: z.string().max(500).nullable().optional(),
 reminders: z.array(OrgReminder).max(5).optional(), sendInvites: z.boolean().optional(), invitees: z.array(OrgInvitee).max(200).optional(),
 /** Defaults to meeting. A deadline is one all-day date (endsAt the next day) and never tentative. */
 kind: OrgItemKind.optional(),
});
export type OrgEventWriteRequest = z.infer<typeof OrgEventWriteRequest>;
/** PATCH keeps a recurring series on its original date (new times of day apply there) unless moveSeriesStart is true. */
export const OrgEventPatchRequest = OrgEventWriteRequest.partial().extend({ moveSeriesStart: z.boolean().optional(), done: z.boolean().optional().describe('Deadline only. Send alone, without other fields.') });
export const OrgCalendarEvent = z.object({
 id: Id, calendarKey: OrgCalendarKey, title: z.string(), description: z.string(), location: z.string(),
 startsAt: z.string().nullable(), endsAt: z.string().nullable(), allDay: z.boolean(), tentativeFrom: IsoDate.nullable(), tentativeTo: IsoDate.nullable(),
 rrule: z.string().nullable(),
 /** The recurring master's DTSTART/DTEND on every occurrence; edit times against these. Null when not recurring. */
 seriesStartsAt: z.string().nullable(), seriesEndsAt: z.string().nullable(),
 reminders: z.array(OrgReminder), sendInvites: z.boolean(), invitees: z.array(OrgInvitee),
 sourceKind: z.enum(['manual','event','program']), sourceId: Id.nullable(), sourceHref: z.string().nullable(),
 googleEventId: z.string().nullable(), googleEtag: z.string().nullable(), createdBy: Id.nullable(), updatedBy: Id.nullable(), createdAt: z.number(), updatedAt: z.number(),
 /** origin 'inbound': an invite someone else sent the org account (its organizerEmail); guestsCanInvite: that organizer lets guests add people. */
 origin: z.enum(['dashboard','inbound']), organizerEmail: z.string().nullable(), guestsCanInvite: z.boolean(),
 /** Who the invitees expand to, with their Google answers; myStatus is the caller's own answer when invited. */
 attendees: z.array(OrgAttendee), myStatus: OrgResponseStatus.nullable(),
 kind: OrgItemKind, done: z.boolean(),
});
export type OrgCalendarEvent = z.infer<typeof OrgCalendarEvent>;
export const OrgCalendarsResponse = z.object({calendars: z.array(OrgCalendar), timezone: z.literal('America/Los_Angeles'), googleConnected: z.boolean(), syncProblem: z.boolean()});
/** mine=1 includes invitations to the caller and deadlines without invitees. */
export const OrgEventsQuery = z.object({from: IsoDate, to: IsoDate, cal: z.string().optional(), mine: z.literal('1').optional()});
export const OrgEventsResponse = z.object({events: z.array(OrgCalendarEvent), timezone: z.literal('America/Los_Angeles')});
export const OrgEventResponse = z.object({event: OrgCalendarEvent});
export const ProgramTrack = z.object({id: Id, key: z.string(), name: z.string(), hue: z.string()});
export type ProgramTrack = z.infer<typeof ProgramTrack>;
export const ProgramTrackCreateRequest = z.object({key: z.string().trim().regex(/^[a-z0-9-]{1,64}$/), name: z.string().trim().min(1).max(200), hue: z.enum(['blue','amber','teal','coral','violet','green'])});
/** The key stays as it was created: a body with one is 400. */
export const ProgramTrackPatchRequest = ProgramTrackCreateRequest.pick({name: true, hue: true}).partial();
export const ProgramExceptionWriteRequest = z.object({onDate: IsoDate, kind: z.enum(['skip','move']), newStartsAt: IsoDateTime.nullable().optional(), newEndsAt: IsoDateTime.nullable().optional(), newLocation: z.string().max(500).nullable().optional()});
export const ProgramException = z.object({programId: Id, onDate: IsoDate, kind: z.enum(['skip','move']), newStartsAt: IsoDateTime.nullable(), newEndsAt: IsoDateTime.nullable(), newLocation: z.string().nullable()});
export type ProgramException = z.infer<typeof ProgramException>;
export const ProgramWriteRequest = z.object({trackId: Id, name: z.string().trim().min(1).max(200), weekday: z.number().int().min(0).max(6), startTime: z.string().regex(/^([01]\d|2[0-3]):[0-5]\d$/), durationMin: z.number().int().min(1).max(1440), location: z.string().max(500).optional(), startsOn: IsoDate, endsOn: IsoDate, description: z.string().max(10000).optional()});
export type ProgramWriteRequest = z.infer<typeof ProgramWriteRequest>;
export const ProgramPatchRequest = ProgramWriteRequest.partial();
export const Program = ProgramWriteRequest.extend({id: Id, location: z.string(), description: z.string(), createdAt: z.number(), updatedAt: z.number(), exceptions: z.array(ProgramException)});
export type Program = z.infer<typeof Program>;
export const ProgramsResponse = z.object({programs: z.array(Program)});
export const ProgramResponse = z.object({program: Program});
export const ProgramTracksResponse = z.object({tracks: z.array(ProgramTrack)});
/** needsReconnect: the org refresh token was revoked, or was issued by an OAuth client the dashboard no longer uses. lastSyncError: the last pass failed, a calendar is missing in Google, or a meeting is waiting to be sent again (null when healthy). */
export const OrgGooglePush = z.object({
  /** Push is on: APP_URL is a public https origin and ORG_CALENDAR_PUSH isn't off. */
  enabled: z.boolean(),
  /** Why messages aren't arriving: off (ORG_CALENDAR_PUSH=off), local (APP_URL Google can't reach), failing (Google refused the channel), unverified_domain (Google wants the hostname verified). */
  reason: z.enum(['off', 'local', 'failing', 'unverified_domain']).nullable(),
  channels: z.array(z.object({ calendar: z.enum(['internal', 'external', 'programs', 'events', 'inbox']), expiresAt: z.number().int(), confirmed: z.boolean(), lastMessageAt: z.number().int().nullable() })),
});
export const OrgGoogleStatus = z.object({redirectUri: z.url(), configured: z.boolean(), connected: z.boolean(), email: z.string().nullable(), needsReconnect: z.boolean(), lastSyncError: z.string().nullable(),
  push: OrgGooglePush, inbox: z.object({ lastImportAt: z.number().int().nullable() }),
  /** Until when Google's calendar usage limits hold back writes (Unix ms), else null. */
  quotaLimitedUntil: z.number().int().nullable(),
  /** True only in a disconnect's answer: the grant may remain at Google (Drive uses or may use the account, or Google didn't confirm). */
  grantKept: z.boolean().optional()});
export type OrgGoogleStatus = z.infer<typeof OrgGoogleStatus>;
/** Owners' view of file storage (server/internal/api/drive.go). Never carries tokens. */
export const DriveStatus = z.object({
  redirectUri: z.url(),
  configured: z.boolean(), connected: z.boolean(), email: z.string().nullable(), needsReconnect: z.boolean(),
  rootFolderId: z.string(), rootFromEnv: z.boolean(), rootReachable: z.boolean(), rootName: z.string().nullable(),
  sharedDrive: z.boolean(), canWrite: z.boolean(), storage: z.enum(['drive', 'local', '']),
  /** From the daily check or the day's first status load; `?refresh=1` measures again (it lists the whole drive). */
  usage: z.object({ usedBytes: z.number().int().nonnegative(), quotaBytes: z.number().int().positive(), percent: z.number().int().nonnegative(), measuredAt: IsoDateTime }).nullable(),
  error: z.string().nullable(),
});
export type DriveStatus = z.infer<typeof DriveStatus>;
export const DriveStatusQuery = z.object({ refresh: z.literal('1').optional() });
export type DriveStatusQuery = z.infer<typeof DriveStatusQuery>;
/** A shared-drive folder id, or its drive.google.com/drive/folders/… link. */
export const DriveRootRequest = z.object({ folderId: z.string().trim().min(1).max(2048) });
export type DriveRootRequest = z.infer<typeof DriveRootRequest>;

// ───────────────────────────── Endpoint index ─────────────────────────────

// ───────────────────────────── Meeting notes ─────────────────────────────
// docs/meeting-notes.md. Only an officer's browser session; never an agent.

export const MeetingNoteStatus = z.enum(['draft', 'shared', 'private']);
export type MeetingNoteStatus = z.infer<typeof MeetingNoteStatus>;
export const MeetingNoteKind = z.enum(['in_person', 'discord', 'written']);
export type MeetingNoteKind = z.infer<typeof MeetingNoteKind>;
/** How far Dobby is; null for notes written by hand. */
export const MeetingRecording = z.enum(['recording', 'processing', 'failed', 'done']);
export type MeetingRecording = z.infer<typeof MeetingRecording>;
export const MeetingItemKind = z.enum(['decision', 'update', 'task']);
export type MeetingItemKind = z.infer<typeof MeetingItemKind>;
export const MeetingCertainty = z.enum(['decided', 'proposed', 'unclear']);
export type MeetingCertainty = z.infer<typeof MeetingCertainty>;
const MeetingRef = z.object({ id: Id, name: z.string() });
export type MeetingRef = z.infer<typeof MeetingRef>;
/** `text`, `owner` and `due` are plain text. `done` is for tasks. */
export const MeetingItem = z.object({
  id: Id, kind: MeetingItemKind, certainty: MeetingCertainty, text: z.string(), owner: z.string().nullable(), due: z.string().nullable(), done: z.boolean(),
  events: z.array(MeetingRef), projects: z.array(MeetingRef),
});
export type MeetingItem = z.infer<typeof MeetingItem>;
/** `mine`: the caller wrote or recorded it, and alone may share it, make it private or delete it. `deletesAt`: an unshared draft goes then. */
export const MeetingNoteListItem = z.object({
  id: Id, title: z.string(), startsAt: IsoDateTime, endsAt: IsoDateTime.nullable(), kind: MeetingNoteKind, status: MeetingNoteStatus, mine: z.boolean(), recorder: UserSummary,
  events: z.array(MeetingRef), openTasks: z.number().int().nonnegative(), restricted: z.boolean(), recording: MeetingRecording.nullable(), recordingReason: z.string().nullable(),
  deletesAt: IsoDateTime.nullable(),
});
export type MeetingNoteListItem = z.infer<typeof MeetingNoteListItem>;
export const MeetingNotesResponse = page(MeetingNoteListItem);
/** The owner identifies notes by club date, writer and status. The ID is for deletion. */
export const FormerMeetingNotesResponse = z.object({
  items: z.array(z.strictObject({ id: Id, date: IsoDate, recorder: z.string(), status: MeetingNoteStatus })),
});
/** Only shared notes name the events where an added part could not be found. */
export const FormerMeetingDeleteResponse = z.object({ missing: z.boolean(), events: z.array(MeetingRef) });
/** `summary` is Markdown. `event` is what the meeting was started for. */
export const MeetingNote = MeetingNoteListItem.extend({
  readOnly: z.boolean(),
  event: MeetingRef.nullable(), attendees: z.array(UserSummary), summary: z.string(), gaps: z.array(z.string()), items: z.array(MeetingItem),
  version: z.number().int(), createdAt: IsoDateTime, updatedAt: IsoDateTime, updatedBy: UserSummary.nullable(),
});
export type MeetingNote = z.infer<typeof MeetingNote>;
export const MeetingNoteResponse = z.object({ meeting: MeetingNote });
/** Always the whole notes. An event or project that is gone is left off. Items keep their `id`; new ones have none. */
export const MeetingNoteCreateRequest = z.object({
  title: z.string().trim().min(1).max(200), startsAt: IsoDateTime, endsAt: IsoDateTime.nullable().optional(), kind: MeetingNoteKind,
  attendeeIds: z.array(Id).max(200), eventId: Id.nullable().optional(), summary: z.string().max(4000).optional(), gaps: z.array(z.string().max(300)).max(60).optional(),
  items: z.array(z.object({
    id: Id.optional(), kind: MeetingItemKind, certainty: MeetingCertainty, text: z.string().trim().min(1).max(500), owner: z.string().max(100).nullable().optional(),
    due: z.string().max(100).nullable().optional(), done: z.boolean().optional(), eventIds: z.array(Id).max(20).optional(), projectIds: z.array(Id).max(20).optional(),
  })).max(300),
});
export type MeetingNoteCreateRequest = z.infer<typeof MeetingNoteCreateRequest>;
/** `version` is the one these notes were read at; 409 `changed` when they have another by now. */
export const MeetingNoteSaveRequest = MeetingNoteCreateRequest.extend({ version: z.number().int().min(1) });
/** Why a 409 refused, in `details.reason`. `full` also has `details.events`. */
export const MeetingRefusal = z.enum(['changed', 'recording', 'restricted', 'full', 'parts_edited']);
export type MeetingRefusal = z.infer<typeof MeetingRefusal>;
/** What Share adds to an event's notes (`new`, exactly as it will land), or added: as written, edited there since, or gone from there. */
export const MeetingPart = z.object({ event: MeetingRef, state: z.enum(['new', 'added', 'edited', 'gone']), text: z.string(), full: z.boolean() });
export type MeetingPart = z.infer<typeof MeetingPart>;
export const MeetingPartsResponse = z.object({ parts: z.array(MeetingPart), preview: z.string(), version: z.number().int() });
/** `preview` and `version` as the parts were read. `edited`: what becomes of parts edited since; asked for with 409 `parts_edited`. */
export const MeetingStepRequest = z.object({
  version: z.number().int().min(1), preview: z.string().max(64), edited: z.enum(['remove', 'keep']).optional(), withoutDobby: z.boolean().optional(), confirmRestricted: z.boolean().optional(),
});
export type MeetingStepRequest = z.infer<typeof MeetingStepRequest>;
const EventMeetingLine = z.object({
  kind: MeetingItemKind, certainty: MeetingCertainty, text: z.string(), owner: z.string().nullable(), due: z.string().nullable(), meetingId: Id, title: z.string(), at: IsoDateTime,
});
export type EventMeetingLine = z.infer<typeof EventMeetingLine>;
/** What shared notes say about an event, latest first: three updates at most, the last thing decided, and up to 20 open tasks. Never from drafts or private notes. */
export const EventMeetings = z.object({
  event: MeetingRef, startsAt: z.string().nullable(), updates: z.array(EventMeetingLine), decision: EventMeetingLine.nullable(), openTasks: z.array(EventMeetingLine), openTaskCount: z.number().int().nonnegative(),
});
export type EventMeetings = z.infer<typeof EventMeetings>;
export const EventMeetingsResponse = z.object({ events: z.array(EventMeetings) });

// ───────────────────────────── Dobby ─────────────────────────────
// /api/agent/dobby/*, for the club's Discord bot (docs/integrations.md#dobby). The header
// X-Dobby-Officer names the officer a request is for, by Discord ID; every write also takes an
// Idempotency-Key. The only email addresses in an answer are the named officer's own (DobbyCalendarEmail).

/** The way from Dobby's page to the dashboard and back. `state` is Dobby's, a SHA-256 in base64url, and goes back unchanged. */
export const DobbySignInQuery = z.object({ state: z.string().regex(/^[A-Za-z0-9_-]{43}$/) });
/** The Ed25519 key that checks sign-in codes for Dobby's page: its 32 raw bytes in base64url. */
export const DobbySignInKeyResponse = z.object({ publicKey: z.string().regex(/^[A-Za-z0-9_-]{43}$/) });

const DobbyRef = z.object({ id: Id, name: z.string() });
/** What an event still needs. Purchases: `waiting` for a decision, `approved` but not bought or paid yet, `done`. */
export const DobbyEvent = z.object({
  id: Id, name: z.string(), status: EventStatus,
  startsAt: z.string().nullable(), endsAt: z.string().nullable(), tentativeFrom: IsoDate.nullable(), tentativeTo: IsoDate.nullable(),
  location: z.string().nullable(), capacity: z.number().int().nullable(), lumaUrl: z.string().nullable(),
  lead: DobbyRef.nullable(), hosts: z.array(DobbyRef), hostTeams: z.array(DobbyRef),
  design: z.object({ indicator: DesignIndicator, open: z.number().int().nonnegative(), dueDate: IsoDate.nullable() }),
  purchases: z.object({ waiting: z.number().int().nonnegative(), approved: z.number().int().nonnegative(), done: z.number().int().nonnegative(), neededBy: IsoDate.nullable() }),
  rsvps: z.object({ registered: z.number().int().nonnegative(), checkedIn: z.number().int().nonnegative() }),
  updatedAt: IsoDateTime,
});
export type DobbyEvent = z.infer<typeof DobbyEvent>;
export const DobbyEventsResponse = page(DobbyEvent);
export const DobbyEventResponse = z.object({ event: DobbyEvent });
export const DobbyProgramsResponse = z.object({ programs: z.array(z.object({
  id: Id, name: z.string(), track: z.string(), weekday: z.number().int().min(0).max(6), startTime: z.string(), durationMin: z.number().int(),
  location: z.string(), startsOn: IsoDate, endsOn: IsoDate, exceptions: z.array(ProgramException.omit({ programId: true })),
})) });
/** A project that isn't archived, in an active cohort (`cohort` is its name). */
export const DobbyProject = z.object({
  id: Id, name: z.string(), description: z.string(), track: z.enum(BUILDSPACE_TRACKS), stage: z.enum(BUILDSPACE_STAGES), cohort: z.string(), updatedAt: IsoDateTime,
});
export type DobbyProject = z.infer<typeof DobbyProject>;
export const DobbyProjectsResponse = z.object({ projects: z.array(DobbyProject) });
export const DobbyProjectResponse = z.object({ project: DobbyProject });
/** Something on the club calendar, once per date. `editable`: Dobby may change it, as a single meeting made in the dashboard. */
export const DobbyMeeting = z.object({
  id: Id, calendarKey: OrgCalendarKey, title: z.string(), startsAt: z.string().nullable(), endsAt: z.string().nullable(), allDay: z.boolean(),
  tentativeFrom: IsoDate.nullable(), tentativeTo: IsoDate.nullable(), location: z.string(), kind: OrgItemKind, done: z.boolean(),
  sourceKind: z.enum(['manual', 'event', 'program']), sourceId: Id.nullable(), sendInvites: z.boolean(),
  /** Who is invited. `emails` is how many guests are invited by address, `everyone` that all active officers are. */
  guests: z.object({ officers: z.array(DobbyRef), teams: z.array(DobbyRef), everyone: z.boolean(), emails: z.number().int().nonnegative() }),
  editable: z.boolean(), updatedAt: IsoDateTime,
});
export type DobbyMeeting = z.infer<typeof DobbyMeeting>;
/** `to` is exclusive, at most 366 days after `from`. */
export const DobbyCalendarQuery = z.strictObject({ from: IsoDate, to: IsoDate });
export const DobbyCalendarResponse = z.object({ items: z.array(DobbyMeeting) });
export const DobbyMeetingResponse = z.object({ meeting: DobbyMeeting });
/** Every account. An inactive one has no Discord ID, name or teams here. */
export const DobbyOfficersResponse = z.object({ officers: z.array(z.object({
  id: Id, discordId: DiscordId.nullable(), name: z.string(), teams: z.array(DobbyRef), active: z.boolean(),
})) });
/** Do these addresses sign an active officer in? Only the sign-in address counts. `active` is in the same order. */
export const DobbyOfficersCheckRequest = z.strictObject({ emails: z.array(z.string().trim().min(1).max(254)).min(1).max(10) });
export const DobbyOfficersCheckResponse = z.object({ active: z.array(z.boolean()) });
/** Where the named officer gets calendar invitations: their `calendarEmail`, or without one the account email. */
export const DobbyCalendarEmail = CalendarSettings.pick({ accountEmail: true, calendarEmail: true, effectiveEmail: true });
export const DobbyCalendarEmailRequest = z.strictObject({ calendarEmail: z.string().trim().email().max(254).nullable() });
/** The `cursor` of the last answer; without one, the answer only says where to start. */
export const DobbyChangesQuery = z.strictObject({ cursor: z.string().optional() });
/**
 * What to read again; a 404 then means it was deleted. `officerId` is whose request it is (requests are listed only for a
 * token with dobby:requests). `more`: ask again now. `reset`: the cursor is unknown, so read everything again.
 */
export const DobbyChangesResponse = z.object({
  items: z.array(z.object({ type: z.enum(['event', 'program', 'project', 'meeting', 'officer', 'team', 'purchase_request', 'design_request']), id: z.string(), officerId: Id.nullable() })),
  cursor: z.string(), more: z.boolean(), reset: z.boolean(),
});
/**
 * A meeting whose notes the named officer keeps; anyone else's is a 404. `draft` is null once they shared it or made it
 * private. `textEdited`: they wrote in the notes. A `failed` recording may be one Dobby said nothing about for 28 hours.
 */
export const DobbyMeetingNoteResponse = z.object({ meeting: z.object({
  id: Id, status: MeetingNoteStatus, recording: MeetingRecording.nullable(), url: z.string(), updatedAt: IsoDateTime,
  draft: z.object({
    title: z.string(), kind: MeetingNoteKind, startsAt: IsoDateTime, endsAt: IsoDateTime.nullable(), event: DobbyRef.nullable(), attendees: z.array(DobbyRef),
    restricted: z.boolean(), textEdited: z.boolean(),
  }).nullable(),
}) });
/** One begun in Discord. `restricted`: not every officer can read its channel; true when unsure. Attendees who aren't active officers, and an event that is gone, are left out. */
export const DobbyMeetingNoteCreateRequest = z.strictObject({
  title: z.string().trim().min(1).max(200), startsAt: IsoDateTime, endsAt: IsoDateTime.nullable().optional(), recording: z.enum(['recording', 'processing']),
  restricted: z.boolean(), attendeeIds: z.array(Id).max(200).optional(), eventId: Id.nullable().optional(),
});
/** `reason` goes with `failed`, and only with it. */
export const DobbyMeetingNoteStateRequest = z.strictObject({ recording: z.enum(['recording', 'processing', 'failed']), reason: z.string().trim().min(1).max(200).optional() });
/** The first result goes below what the officer wrote meanwhile. Later ones replace the last; 409 `edited` when the officer wrote something. */
export const DobbyMeetingNoteResultRequest = z.strictObject({
  startsAt: IsoDateTime.optional(), endsAt: IsoDateTime.nullable().optional(), attendeeIds: z.array(Id).max(200).optional(),
  summary: z.string().trim().max(4000), gaps: z.array(z.string().max(300)).max(20).optional(),
  items: z.array(z.object({
    kind: MeetingItemKind, certainty: MeetingCertainty, text: z.string().trim().min(1).max(500), owner: z.string().max(100).nullable().optional(), due: z.string().max(100).nullable().optional(),
    eventIds: z.array(Id).max(20).optional(), projectIds: z.array(Id).max(20).optional(),
  })).max(100),
});
const expectedUpdatedAt = IsoDateTime.describe('The updatedAt you last read; 409 when the record changed since.');
export const DobbyEventPatchRequest = z.strictObject({
  expectedUpdatedAt, name: z.string().trim().min(1).max(200).optional(), startsAt: IsoDateTime.nullable().optional(), endsAt: IsoDateTime.nullable().optional(),
  tentativeFrom: IsoDate.nullable().optional(), tentativeTo: IsoDate.nullable().optional(), location: z.string().max(200).nullable().optional(),
  capacity: z.number().int().min(1).max(100000).nullable().optional(), hostUserId: Id.optional(), hostTeamIds: z.array(Id).min(1).optional(), hostOfficerIds: z.array(Id).optional(),
});
export const DobbyProjectPatchRequest = z.strictObject({
  expectedUpdatedAt, name: z.string().trim().min(1).max(200).optional(), description: z.string().max(10000).optional(),
  track: z.enum(BUILDSPACE_TRACKS).optional(), stage: z.enum(BUILDSPACE_STAGES).optional(),
});
const DobbyMeetingFields = OrgEventWriteRequest.pick({
  title: true, description: true, location: true, startsAt: true, endsAt: true, allDay: true, tentativeFrom: true, tentativeTo: true, sendInvites: true,
});
/** Guests are emailed only with `sendInvites: true`. */
export const DobbyMeetingCreateRequest = z.strictObject({
  ...DobbyMeetingFields.shape, calendarKey: z.enum(['internal', 'external']),
  invitees: z.array(z.union([z.object({ kind: z.enum(['subteam', 'user']), ref: Id }), z.object({ kind: z.literal('all'), ref: z.literal('') })])).max(200).optional(),
});
const DobbyGuests = z.array(z.strictObject({ kind: z.enum(['subteam', 'user']), id: Id })).min(1).max(200);
/**
 * `sendInvites` is required while the meeting emails its guests. `true` emails all of them, addresses outside the club
 * included, also when one officer is added or removed, and invites them for the first time if the meeting was silent.
 * `false` stops its emails, about later changes too. Guests by email, and `everyone`, stay as they are.
 */
export const DobbyMeetingPatchRequest = z.strictObject({ ...DobbyMeetingFields.partial().shape, addInvitees: DobbyGuests.optional(), removeInvitees: DobbyGuests.optional(), expectedUpdatedAt });
export const DobbyMeetingDeleteQuery = z.strictObject({ expectedUpdatedAt });
export const DobbyRequestOptionsResponse = z.object({ expenseAccounts: z.array(DobbyRef), funds: z.array(DobbyRef) });
/** The named officer's own request. `comment` is what the approver wrote. */
export const DobbyPurchase = z.object({
  id: Id, number: z.string(), type: PurchaseType, title: z.string(), vendor: z.string(), status: PurchaseStatus, totalCents: Cents, eventId: Id.nullable(), neededBy: IsoDate.nullable(),
  submittedAt: IsoDateTime.nullable(), decidedAt: IsoDateTime.nullable(), comment: z.string().nullable(), attachments: z.number().int().nonnegative(), updatedAt: IsoDateTime,
});
export type DobbyPurchase = z.infer<typeof DobbyPurchase>;
export const DobbyPurchasesResponse = z.object({ requests: z.array(DobbyPurchase) });
export const DobbyPurchaseResponse = z.object({ request: DobbyPurchase });
export const DobbyPurchaseCreateRequest = z.strictObject(PurchaseRequestCreateRequest.omit({ functionalClass: true }).shape);
export const DobbyAttachmentResponse = z.object({ attachment: z.object({ id: Id, requestId: Id, kind: AttachmentKind, filename: z.string(), sizeBytes: z.number().int().nonnegative() }) });
export const DobbyDesignRequest = z.object({
  id: Id, title: z.string(), type: DesignType, stage: DesignStage, urgency: DesignUrgency, dueDate: IsoDate.nullable(), eventId: Id.nullable(), assignee: DobbyRef.nullable(), updatedAt: IsoDateTime,
});
export type DobbyDesignRequest = z.infer<typeof DobbyDesignRequest>;
export const DobbyDesignRequestsResponse = z.object({ requests: z.array(DobbyDesignRequest) });
export const DobbyDesignRequestResponse = z.object({ request: DobbyDesignRequest });
export const DobbyDesignRequestCreateRequest = z.strictObject(DesignRequestCreateRequest.omit({ program: true }).shape);

/**
 * Machine-readable index of every endpoint; docs/api.md and the feature guides are the
 * human version. scripts/docs.test.mjs checks that every path is documented.
 */
export const ENDPOINTS = {
  orgRSVP: {method:'POST', path:'/api/orgcal/events/:id/rsvp', auth:'officer', body:OrgRSVPRequest, response:OkResponse},
  officerCalendars: {method:'GET', path:'/api/settings/officer-calendars', auth:'manage_connections', response:OfficerCalendarsResponse},
  repairOfficerCalendar: {method:'POST', path:'/api/settings/officer-calendars/:id/repair', auth:'manage_connections', response:OkResponse},
  orgCalendars: {method:'GET', path:'/api/orgcal/calendars', auth:'officer', response:OrgCalendarsResponse},
  orgEvents: {method:'GET', path:'/api/orgcal/events', auth:'officer', query:OrgEventsQuery, response:OrgEventsResponse},
  orgEventCreate: {method:'POST', path:'/api/orgcal/events', auth:'officer', body:OrgEventWriteRequest, response:OrgEventResponse},
  orgEventUpdate: {method:'PATCH', path:'/api/orgcal/events/:id', auth:'officer', body:OrgEventPatchRequest, response:OrgEventResponse},
  orgEventDelete: {method:'DELETE', path:'/api/orgcal/events/:id', auth:'officer', response:OkResponse},
  programTracks: {method:'GET', path:'/api/program-tracks', auth:'officer', response:ProgramTracksResponse},
  programTrackCreate: {method:'POST', path:'/api/program-tracks', auth: 'organization_settings', body:ProgramTrackCreateRequest, response:z.object({track:ProgramTrack})},
  programTrackUpdate: {method:'PATCH', path:'/api/program-tracks/:id', auth: 'organization_settings', body:ProgramTrackPatchRequest, response:z.object({track:ProgramTrack})},
  programsList: {method:'GET', path:'/api/programs', auth:'officer', response:ProgramsResponse},
  programCreate: {method:'POST', path:'/api/programs', auth:'officer', body:ProgramWriteRequest, response:ProgramResponse},
  programUpdate: {method:'PATCH', path:'/api/programs/:id', auth:'officer', body:ProgramPatchRequest, response:ProgramResponse},
  programDelete: {method:'DELETE', path:'/api/programs/:id', auth:'officer', response:OkResponse},
  programExceptionSave: {method:'POST', path:'/api/programs/:id/exceptions', auth:'officer', body:ProgramExceptionWriteRequest, response:ProgramResponse},
  programExceptionDelete: {method:'DELETE', path:'/api/programs/:id/exceptions', auth:'officer', query:z.object({onDate:IsoDate}), response:ProgramResponse},
  orgGoogleStatus: {method:'GET', path:'/api/settings/org-google/status', auth: 'manage_connections', response:OrgGoogleStatus},
  orgGoogleConnect: {method:'GET', path:'/api/settings/org-google/connect', auth: 'manage_connections', response:'redirect'},
  orgGoogleCallback: {method:'GET', path:'/auth/org-google/callback', auth: 'manage_connections', response:'redirect'},
  orgGoogleDisconnect: {method:'DELETE', path:'/api/settings/org-google', auth: 'manage_connections', response:OrgGoogleStatus},
  setupStatus: {method:'GET', path:'/api/setup/status', auth: 'manage_connections', response:SetupStatus},
  discordMessagesGet: {method:'GET', path:'/api/settings/discord-messages', auth:'manage_connections', response:DiscordMessagesResponse},
  discordMessagesPut: {method:'PUT', path:'/api/settings/discord-messages', auth:'manage_connections', body:DiscordMessagesPut, response:DiscordMessagesResponse},
  lumaSettingsGet: {method:'GET', path:'/api/settings/luma', auth:'manage_connections', response:LumaSettingsResponse},
  lumaSettingsPut: {method:'PUT', path:'/api/settings/luma', auth:'manage_connections', body:LumaSettingsPut, response:LumaSettingsResponse},
  lumaKeyPut: {method:'PUT', path:'/api/settings/luma/key', auth:'owner', body:LumaKeyPut, response:LumaSettingsResponse},
  lumaKeyDelete: {method:'DELETE', path:'/api/settings/luma/key', auth:'owner', response:LumaSettingsResponse},
  lumaTest: {method:'POST', path:'/api/settings/luma/test', auth:'manage_connections', response:ConnectionTest},
  lumaWebhook: {method:'POST', path:'/api/settings/luma/webhook', auth:'manage_connections', response:LumaSettingsResponse},
  discordMessageTest: {method:'POST', path:'/api/settings/discord-messages/:id/test', auth:'manage_connections', response:ConnectionTest},
  connectionsList: {method:'GET', path:'/api/settings/connections', auth:'owner', response:ConnectionsResponse},
  connectionPut: {method:'PUT', path:'/api/settings/connections/:name', auth:'owner', body:ConnectionPutBody, response:ConnectionSaved},
  connectionDelete: {method:'DELETE', path:'/api/settings/connections/:name', auth:'owner', query:ConnectionDeleteQuery, response:ConnectionCleared},
  connectionTest: {method:'POST', path:'/api/settings/connections/:name/test', auth:'owner', body:ConnectionTestBody, response:ConnectionTest},
  driveStatus: {method:'GET', path:'/api/settings/drive/status', auth: 'manage_connections', query:DriveStatusQuery, response:DriveStatus},
  driveConnect: {method:'GET', path:'/api/settings/drive/connect', auth: 'manage_connections', response:'redirect'},
  driveCallback: {method:'GET', path:'/auth/drive-google/callback', auth: 'manage_connections', response:'redirect'},
  driveDisconnect: {method:'DELETE', path:'/api/settings/drive', auth: 'manage_connections', response:DriveStatus},
  driveRootPut: {method:'PUT', path:'/api/settings/drive/root', auth: 'manage_connections', body:DriveRootRequest, response:DriveStatus},

 buildspaceList: {method: 'GET', path: '/api/buildspace-launchpad', auth: 'officer', query: LaunchpadQuery, response: BuildspaceResponse},
 buildspaceProjectSave: {method: 'PUT', path: '/api/buildspace-launchpad/projects/:id', auth: 'officer', body: BuildspaceProjectBody, response: z.object({project: BuildspaceProject})},
 buildspacePersonSave: {method: 'PUT', path: '/api/buildspace-launchpad/people/:id', auth: 'officer', body: BuildspacePersonBody, response: z.object({person: BuildspacePerson})},
 buildspaceActivityCreate: {method: 'POST', path: '/api/buildspace-launchpad/activity', auth: 'officer', body: BuildspaceActivityBody, response: BuildspaceEntryResponse},
 buildspaceActivityResolve: {method: 'POST', path: '/api/buildspace-launchpad/activity/:id/resolve', auth: 'officer', response: z.object({ok: z.literal(true)})},
 buildspaceIngest: {method: 'POST', path: '/api/ingest/buildspace-launchpad', auth: 'token:ingest:buildspace', body: BuildspaceIngest, response: BuildspaceEntryResponse},
 launchpadRoles: {method: 'GET', path: '/api/bot/launchpad-roles', auth: 'token:bot:launchpad-roles', response: LaunchpadRolesResponse},
 /** `token:bot`: any service token with only one bot's scopes. The token says which bot is calling. */
 botStatus: {method: 'POST', path: '/api/bot/status', auth: 'token:bot', body: BotStatusRequest, response: BotStatusResponse},
 botSettings: {method: 'GET', path: '/api/bot/settings', auth: 'token:bot:settings', response: BotSettingsResponse},
 botSettingsCurrent: {method: 'POST', path: '/api/bot/settings/current', auth: 'token:bot:settings', body: BotReportBody, response: OkResponse},
 buildspaceSchedulePut: {method: 'PUT', path: '/api/buildspace-launchpad/schedule', auth: 'organization_settings', body: BuildspaceScheduleBody, response: BuildspaceSchedule},
 launchpadCohortCreate: {method: 'POST', path: '/api/buildspace-launchpad/cohorts', auth: 'manage_launchpad', body: LaunchpadCohortBody, response: z.object({cohort: LaunchpadCohort})},
 launchpadCohortUpdate: {method: 'PATCH', path: '/api/buildspace-launchpad/cohorts/:id', auth: 'manage_launchpad', body: LaunchpadCohortPatch, response: z.object({cohort: LaunchpadCohort})},
 launchpadCohortDelete: {method: 'DELETE', path: '/api/buildspace-launchpad/cohorts/:id', auth: 'manage_launchpad', response: LaunchpadOk},
 launchpadInvite: {method: 'POST', path: '/api/buildspace-launchpad/cohorts/:id/invites', auth: 'manage_launchpad', body: LaunchpadInviteBody, response: LaunchpadInviteResponse},
 launchpadAccountResend: {method: 'POST', path: '/api/buildspace-launchpad/accounts/:id/resend', auth: 'manage_launchpad', response: LaunchpadAccountResponse},
 launchpadAccountDisable: {method: 'POST', path: '/api/buildspace-launchpad/accounts/:id/disable', auth: 'manage_launchpad', response: LaunchpadAccountResponse},
 launchpadAccountEnable: {method: 'POST', path: '/api/buildspace-launchpad/accounts/:id/enable', auth: 'manage_launchpad', response: LaunchpadAccountResponse},
 launchpadAccountRevoke: {method: 'DELETE', path: '/api/buildspace-launchpad/accounts/:id', auth: 'manage_launchpad', response: LaunchpadOk},
 launchpadMentorInvite: {method: 'POST', path: '/api/buildspace-launchpad/mentors/:contactId/invite', auth: 'manage_launchpad', body: LaunchpadMentorInviteBody, response: LaunchpadAccountResponse},
 launchpadMentorSettings: {method: 'PUT', path: '/api/buildspace-launchpad/mentors/:contactId/settings', auth: 'manage_launchpad', body: LaunchpadMentorSettingsBody, response: z.object({mentor: LaunchpadMentor})},
 launchpadAutoAssignPreview: {method: 'POST', path: '/api/buildspace-launchpad/cohorts/:id/auto-assign/preview', auth: 'manage_launchpad', response: LaunchpadAutoAssignPreview},
 launchpadAutoAssign: {method: 'POST', path: '/api/buildspace-launchpad/cohorts/:id/auto-assign', auth: 'manage_launchpad', body: LaunchpadAutoAssignBody, response: LaunchpadAutoAssignResponse},
 launchpadProjectArchive: {method: 'POST', path: '/api/buildspace-launchpad/projects/:id/archive', auth: 'officer', response: LaunchpadOk},
 launchpadProjectRestore: {method: 'POST', path: '/api/buildspace-launchpad/projects/:id/restore', auth: 'officer', response: LaunchpadOk},
 launchpadProjectDelete: {method: 'DELETE', path: '/api/buildspace-launchpad/projects/:id', auth: 'manage_launchpad', response: LaunchpadOk},
 launchpadPersonArchive: {method: 'POST', path: '/api/buildspace-launchpad/people/:id/archive', auth: 'officer', response: LaunchpadOk},
 launchpadPersonRestore: {method: 'POST', path: '/api/buildspace-launchpad/people/:id/restore', auth: 'officer', response: LaunchpadOk},
 launchpadPersonDelete: {method: 'DELETE', path: '/api/buildspace-launchpad/people/:id', auth: 'manage_launchpad', response: LaunchpadOk},
 portalInvitePreview: {method: 'GET', path: '/api/portal/invite', auth: 'public', query: PortalInviteQuery, response: PortalInvitePreview},
 portalMe: {method: 'GET', path: '/api/portal/me', auth: 'portal', response: PortalMe},
 portalLogout: {method: 'POST', path: '/api/portal/logout', auth: 'portal', response: LaunchpadOk},
 portalBuilder: {method: 'GET', path: '/api/portal/builder', auth: 'portal:builder', query: ActivityHistoryQuery, response: PortalBuilderResponse},
 portalBuilderOnboarding: {method: 'POST', path: '/api/portal/builder/onboarding', auth: 'portal:builder', body: PortalOnboardingBody, response: LaunchpadOk},
 portalBuilderProfile: {method: 'PATCH', path: '/api/portal/builder/profile', auth: 'portal:builder', body: PortalProfileBody, response: z.object({me: PortalPerson})},
 portalBuilderProject: {method: 'PATCH', path: '/api/portal/builder/project', auth: 'portal:builder', body: PortalProjectPatch, response: z.object({project: PortalProject})},
 portalBuilderActivity: {method: 'POST', path: '/api/portal/builder/activity', auth: 'portal:builder', body: PortalBuilderActivityBody, response: BuildspaceEntryResponse},
 portalMentor: {method: 'GET', path: '/api/portal/mentor', auth: 'portal:mentor', query: ActivityHistoryQuery, response: PortalMentorResponse},
 portalMentorActivity: {method: 'POST', path: '/api/portal/mentor/activity', auth: 'portal:mentor', body: PortalMentorActivityBody, response: BuildspaceEntryResponse},
  membersList: {method:'GET',path:'/api/members',auth:'officer',query:MembersQuery,response:MembersResponse},
  membersExport: {method:'GET',path:'/api/members/export',auth: 'edit_officers',query:MembersExportQuery,response:'csv'},
  memberDetail: {method:'GET',path:'/api/members/:id',auth:'officer',response:MemberDetailResponse},
  memberUpdate: {method:'PATCH',path:'/api/members/:id',auth: 'edit_officers',body:MemberUpdateRequest,response:MemberUpdateResponse},
  memberRemove: {method:'POST',path:'/api/members/:id/remove',auth: 'edit_officers',body:MemberRemoveRequest,response:MemberRemovedResponse},
  memberRestore: {method:'POST',path:'/api/members/:id/restore',auth: 'edit_officers',body:MemberRestoreRequest,response:MemberRestoredResponse},
  memberMergePreview: {method:'POST',path:'/api/members/:id/merge/preview',auth: 'edit_officers',body:MemberMergePreviewRequest,response:MemberMergePreview},
  memberMerge: {method:'POST',path:'/api/members/:id/merge',auth: 'edit_officers',body:MemberMergeRequest,response:MemberMergedResponse},
  memberMergeUndoPreview: {method:'GET',path:'/api/members/:id/merge/undo',auth: 'edit_officers',response:MemberMergeUndoPreview},
  memberMergeUndo: {method:'POST',path:'/api/members/:id/merge/undo',auth: 'edit_officers',body:MemberMergeUndoRequest,response:MemberMergeUndoneResponse},
  memberMergeFound: {method:'GET',path:'/api/members/:id/merge/found',auth: 'admin',response:MemberMergeFound},
  memberMergeLookAgain: {method:'POST',path:'/api/members/:id/merge/look-again',auth: 'admin',response:MemberMergeLookResponse},
  memberDeletePreview: {method:'GET',path:'/api/members/:id/delete-preview',auth: 'edit_officers',response:MemberDeletePreviewResponse},
  memberDelete: {method:'POST',path:'/api/members/:id/delete',auth: 'edit_officers',body:MemberDeleteRequest,response:MemberDeletedResponse},
  memberAlumMark: {method:'PUT',path:'/api/members/:id/potential-alum',auth: 'admin',body:MemberAlumRequest,response:MemberAlumResponse},
  memberFormerMark: {method:'PUT',path:'/api/members/:id/former-officer',auth: 'edit_officers',response:MemberFormerResponse},
  memberFormerClear: {method:'DELETE',path:'/api/members/:id/former-officer',auth: 'edit_officers',response:MemberFormerResponse},
  memberAlumClear: {method:'DELETE',path:'/api/members/:id/potential-alum',auth: 'admin',response:MemberAlumResponse},
  cloudflareSync: {method:'POST',path:'/api/cloudflare/sync',auth: 'edit_officers',response:CloudflareSyncResponse},
  cloudflareWidgets: {method:'GET',path:'/api/cloudflare/widgets',auth:'officer',response:CloudflareWidgetsResponse},

  meetingNotes: { method: 'GET', path: '/api/meeting-notes', auth: 'officer', query: PageQuery, response: MeetingNotesResponse },
  formerMeetingNotes: { method: 'GET', path: '/api/meeting-notes/former', auth: 'owner', response: FormerMeetingNotesResponse },
  formerMeetingDelete: { method: 'DELETE', path: '/api/meeting-notes/former/:id', auth: 'owner', response: FormerMeetingDeleteResponse },
  meetingNoteEvents: { method: 'GET', path: '/api/meeting-notes/events', auth: 'officer', response: EventMeetingsResponse },
  meetingNoteCreate: { method: 'POST', path: '/api/meeting-notes', auth: 'officer', body: MeetingNoteCreateRequest, response: MeetingNoteResponse },
  meetingNote: { method: 'GET', path: '/api/meeting-notes/:id', auth: 'officer', response: MeetingNoteResponse },
  meetingNoteSave: { method: 'PUT', path: '/api/meeting-notes/:id', auth: 'officer', body: MeetingNoteSaveRequest, response: MeetingNoteResponse },
  meetingNoteParts: { method: 'GET', path: '/api/meeting-notes/:id/parts', auth: 'officer', response: MeetingPartsResponse },
  meetingNoteShare: { method: 'POST', path: '/api/meeting-notes/:id/share', auth: 'officer', body: MeetingStepRequest, response: MeetingNoteResponse },
  meetingNotePrivate: { method: 'POST', path: '/api/meeting-notes/:id/private', auth: 'officer', body: MeetingStepRequest, response: MeetingNoteResponse },
  meetingNoteDelete: { method: 'POST', path: '/api/meeting-notes/:id/delete', auth: 'officer', body: MeetingStepRequest, response: OkResponse },
 contactsList: { method: 'GET', path: '/api/contacts', auth: 'officer', query: ContactsQuery, response: z.object({ items: z.array(Contact) }) },
 contactCreate: { method: 'POST', path: '/api/contacts', auth: 'officer', body: ContactCreateRequest, response: ContactResponse },
 contactDetail: { method: 'GET', path: '/api/contacts/:id', auth: 'officer', response: ContactResponse },
 contactUpdate: { method: 'PATCH', path: '/api/contacts/:id', auth: 'officer', body: ContactPatchRequest, response: ContactResponse },
 contactDelete: { method: 'DELETE', path: '/api/contacts/:id', auth: 'officer', response: OkResponse },
 contactTypesList: { method: 'GET', path: '/api/contact-types', auth: 'officer', response: z.object({ items: z.array(ContactType) }) },
 contactTypeCreate: { method: 'POST', path: '/api/contact-types', auth: 'officer', body: ContactTypeCreateRequest, response: ContactTypeResponse },
 contactTypeUpdate: { method: 'PATCH', path: '/api/contact-types/:id', auth: 'officer', body: ContactTypePatchRequest, response: ContactTypeResponse },
 contactTypeDelete: { method: 'DELETE', path: '/api/contact-types/:id', auth: 'officer', response: OkResponse },
 contactOutreachCreate: { method: 'POST', path: '/api/contacts/:id/outreach', auth: 'officer', body: OutreachCreateRequest, response: ContactResponse },
  ownerAdd: { method: 'POST', path: '/api/admin/owners/:userId', auth: 'owner', response: AdminUserResponse },
  ownerRemove: { method: 'DELETE', path: '/api/admin/owners/:userId', auth: 'owner', response: AdminUserResponse },
  ownerTransfer: { method: 'POST', path: '/api/admin/owners/transfer', auth: 'owner', body: OwnerTransferRequest, response: AdminUsersResponse },
  clubSettingsGet: { method: 'GET', path: '/api/club/settings', auth: 'officer', response: ClubSettings },
  settingsBots: { method: 'GET', path: '/api/settings/bots', auth: 'audit_log_and_tokens', response: SettingsBotsResponse },
  backupSettingsGet: { method: 'GET', path: '/api/settings/backups', auth: 'manage_connections', response: BackupSettings },
  backupSettingsPut: { method: 'PUT', path: '/api/settings/backups', auth: 'manage_connections', body: BackupSettingsPut, response: BackupSettings },
  discordBotSettingsGet: { method: 'GET', path: '/api/settings/discord-bot', auth: 'owner', response: DiscordBotSettings },
  discordBotSettingsPut: { method: 'PUT', path: '/api/settings/discord-bot', auth: 'owner', body: DiscordBotSettingsPut, response: DiscordBotSettings },
  clubSettingsPut: { method: 'PUT', path: '/api/club/settings', auth: 'organization_settings', body: ClubSettingsUpdate, response: ClubSettings },
  /** A link's uploaded icon (PNG, or an SVG the server has cleaned). `link`: website, notion or drive. */
  linkIconGet: { method: 'GET', path: '/api/club/link-icons/:link', auth: 'officer', response: 'binary' },
  /** Field `file`: PNG, JPG, WebP up to 5 MB, or SVG up to 200 KB. */
  linkIconPut: { method: 'PUT', path: '/api/club/link-icons/:link', auth: 'organization_settings', body: 'multipart', response: ClubSettings },
  /** Open during onboarding, as is each picture: the hello screen comes first. */
  welcomePicturesList: { method: 'GET', path: '/api/club/welcome-pictures', auth: 'officer', response: WelcomePicturesResponse },
  welcomePictureGet: { method: 'GET', path: '/api/club/welcome-pictures/:id', auth: 'officer', response: 'binary' },
  /** Fields `file` (PNG, JPG or WebP, up to 10 MiB) and `alt`. It goes last. */
  welcomePictureAdd: { method: 'POST', path: '/api/club/welcome-pictures', auth: 'organization_settings', body: 'multipart', response: WelcomePicturesResponse },
  welcomePicturesPut: { method: 'PUT', path: '/api/club/welcome-pictures', auth: 'organization_settings', body: WelcomePicturesPut, response: WelcomePicturesResponse },
  subteamsList: { method: 'GET', path: '/api/subteams', auth: 'officer', response: TeamsResponse },
  subteamCreate: { method: 'POST', path: '/api/subteams', auth: 'manage_teams', body: TeamWriteRequest, response: TeamResponse },
  subteamRename: { method: 'PATCH', path: '/api/subteams/:id', auth: 'manage_teams', body: TeamUpdateRequest, response: TeamResponse },
  /** Answers 204; clients read it as `{ ok: true }`. */
  subteamDelete: { method: 'DELETE', path: '/api/subteams/:id', auth: 'manage_teams', query: TeamDeleteQuery, response: OkResponse },
  teamPermissionGrant: { method: 'PUT', path: '/api/subteams/:id/permissions/:permission', auth: 'admin', response: z.object({ permissions: z.array(Permission) }) },
  teamPermissionRevoke: { method: 'DELETE', path: '/api/subteams/:id/permissions/:permission', auth: 'admin', response: OkResponse },
  orgSetupComplete: { method: 'POST', path: '/api/org-setup/complete', auth: 'manage_connections', response: OrgSetupCompleteResponse },
  orgSetupProgress: { method: 'GET', path: '/api/org-setup/progress', auth: 'manage_connections', response: OrgSetupProgress },
  orgSetupProgressPut: { method: 'PUT', path: '/api/org-setup/progress', auth: 'manage_connections', body: OrgSetupProgressPut, response: OrgSetupProgress },
  orgSetupSignInEmail: { method: 'GET', path: '/api/org-setup/sign-in-email', auth: 'manage_connections', response: SignInEmailResponse },
  orgSetupSignInEmailPut: { method: 'PUT', path: '/api/org-setup/sign-in-email', auth: 'owner', body: SignInEmailPutRequest, response: SignInEmailResponse },
  prefsGet: { method: 'GET', path: '/api/me/prefs', auth: 'officer', response: WidgetPrefs },
  prefsPut: { method: 'PUT', path: '/api/me/prefs', auth: 'officer', body: PrefsUpdate, response: WidgetPrefs },
  invitesList: { method: 'GET', path: '/api/invites', auth: 'invite_officers', response: InvitesResponse },
  inviteCreate: { method: 'POST', path: '/api/invites', auth: 'invite_officers', body: InviteCreateRequest, response: InviteResponse },
  inviteUpdate: { method: 'PATCH', path: '/api/invites/:id', auth: 'invite_officers', body: InviteUpdateRequest, response: InviteUpdateResponse },
  inviteRevoke: { method: 'DELETE', path: '/api/invites/:id', auth: 'invite_officers', response: OkResponse },
  inviteGroupsList: { method: 'GET', path: '/api/invite-groups', auth: 'invite_officers', response: InviteGroupsResponse },
  inviteGroupCreate: { method: 'POST', path: '/api/invite-groups', auth: 'invite_officers', body: InviteGroupCreateRequest, response: InviteGroupChange },
  inviteGroupUpdate: { method: 'PATCH', path: '/api/invite-groups/:id', auth: 'invite_officers', body: InviteGroupUpdateRequest, response: InviteGroupChange },
  inviteGroupEnd: { method: 'DELETE', path: '/api/invite-groups/:id', auth: 'invite_officers', response: InviteGroupChange },
  inviteGroupLink: { method: 'GET', path: '/api/invite-groups/:id/link', auth: 'invite_officers', response: InviteGroupLinkResponse },
  inviteGroupPeopleAdd: { method: 'POST', path: '/api/invite-groups/:id/people', auth: 'invite_officers', body: InviteGroupPeopleRequest, response: InviteGroupChange },
  inviteGroupPersonUpdate: { method: 'PATCH', path: '/api/invite-groups/:id/people/:personId', auth: 'invite_officers', body: InviteGroupPersonUpdateRequest, response: InviteGroupChange },
  inviteGroupPersonRemove: { method: 'DELETE', path: '/api/invite-groups/:id/people/:personId', auth: 'invite_officers', response: InviteGroupChange },
  joinPreview: { method: 'GET', path: '/api/join', auth: 'public', query: JoinQuery, response: JoinPreview },
  officersList: { method: 'GET', path: '/api/officers', auth: 'officer', response: OfficersResponse },
  officerDetail: { method: 'GET', path: '/api/officers/:id', auth: 'officer', response: OfficerResponse },
  officerActivity: { method: 'GET', path: '/api/officers/:id/activity', auth: 'officer', response: OfficerActivityResponse },
  officerUpdate: { method: 'PATCH', path: '/api/officers/:id', auth: 'edit_officers', body: OfficerUpdateRequest, response: OfficerResponse },
  officerMakeFormer: { method: 'POST', path: '/api/officers/:id/make-former', auth: 'edit_officers', body: OfficerMakeFormerRequest, response: OfficerResponse },
  officerMakeAgain: { method: 'POST', path: '/api/officers/:id/make-officer', auth: 'edit_officers', body: OfficerMakeAgainRequest, response: OfficerResponse },
  profileGet: { method: 'GET', path: '/api/me/profile', auth: 'officer', response: ProfileResponse },
  profilePut: { method: 'PUT', path: '/api/me/profile', auth: 'officer', body: ProfileUpsertRequest, response: ProfileResponse },
  onboardingSave: { method: 'PUT', path: '/api/me/onboarding', auth: 'officer', body: OnboardingSaveRequest, response: OnboardingResponse },
  onboardingComplete: { method: 'POST', path: '/api/me/onboarding/complete', auth: 'officer', response: OnboardingCompleteResponse },
  calendarFeed: { method: 'GET', path: '/api/calendar/feed', auth: 'officer', query: z.object({ start: z.string(), end: z.string(), sources: z.string().optional() }), response: CalendarFeed },
  calendarWidgetGet: { method: 'GET', path: '/api/me/calendar-widget', auth: 'officer', response: CalendarWidgetOptions },
  calendarWidgetPut: { method: 'PUT', path: '/api/me/calendar-widget', auth: 'officer', body: CalendarWidgetUpdate, response: CalendarWidgetOptions },
  calendarGet: { method: 'GET', path: '/api/me/calendar', auth: 'officer', response: CalendarSettings },
  calendarPut: { method: 'PUT', path: '/api/me/calendar', auth: 'officer', body: CalendarEmailRequest, response: CalendarSettings },
  designRequestsList: { method: 'GET', path: '/api/design-requests', auth: 'officer', query: DesignRequestsListQuery, response: DesignRequestsListResponse },
  designRequestCreate: { method: 'POST', path: '/api/design-requests', auth: 'officer', body: DesignRequestCreateRequest, response: DesignRequestResponse },
  designRequestDetail: { method: 'GET', path: '/api/design-requests/:id', auth: 'officer', response: DesignRequestResponse },
  designRequestUpdate: { method: 'PATCH', path: '/api/design-requests/:id', auth: 'officer', body: DesignRequestUpdateRequest, response: DesignRequestResponse },
  designRequestDelete: { method: 'DELETE', path: '/api/design-requests/:id', auth: 'officer', response: OkResponse },
  designRequestAssign: { method: 'POST', path: '/api/design-requests/:id/assign', auth: 'officer', body: DesignAssignRequest, response: DesignRequestResponse },
  designRequestMove: { method: 'POST', path: '/api/design-requests/:id/move', auth: 'officer', body: DesignMoveRequest, response: DesignRequestResponse },
  designRequestApprove: { method: 'POST', path: '/api/design-requests/:id/approve', auth: 'officer', response: DesignRequestResponse },
  designRequestComment: { method: 'POST', path: '/api/design-requests/:id/comments', auth: 'officer', body: DesignCommentRequest, response: DesignRequestResponse },
  designRequestUpload: { method: 'POST', path: '/api/design-requests/:id/files', auth: 'officer', body: 'multipart', response: DesignRequestResponse },
  designFileDownload: { method: 'GET', path: '/api/design-files/:id', auth: 'officer', response: 'binary' },
  designRequestDraftFromEvent: { method: 'GET', path: '/api/events/:id/design-request-draft', auth: 'officer', response: DesignRequestDraftResponse },
  designRequestCreateFromEvent: { method: 'POST', path: '/api/events/:id/design-requests', auth: 'officer', body: DesignRequestFromEventRequest, response: DesignRequestResponse },
  eventDesignNeed: { method: 'PUT', path: '/api/events/:id/design-need', auth: 'officer', body: EventDesignNeedRequest, response: EventDesignNeedResponse },

  health: { method: 'GET', path: '/api/health', auth: 'public', response: HealthResponse },
  me: { method: 'GET', path: '/api/me', auth: 'officer', response: MeResponse },
  meStats: { method: 'GET', path: '/api/me/stats', auth: 'officer', response: MyStats },
  lookups: { method: 'GET', path: '/api/lookups', auth: 'officer', response: LookupsResponse },
  overview: { method: 'GET', path: '/api/overview', auth: 'officer', response: OverviewResponse },
  search: { method: 'GET', path: '/api/search', auth: 'officer', query: SearchQuery, response: SearchResponse },

  eventsList: { method: 'GET', path: '/api/events', auth: 'officer', query: EventsListQuery, response: EventsListResponse },
  eventCreate: { method: 'POST', path: '/api/events', auth: 'officer', body: EventUpsertRequest, response: EventUpsertResponse },
  eventDetail: { method: 'GET', path: '/api/events/:id', auth: 'officer', response: EventDetailResponse },
  eventUpdate: { method: 'PATCH', path: '/api/events/:id', auth: 'officer', body: EventPatchRequest, response: EventUpsertResponse },
  eventDelete: { method: 'DELETE', path: '/api/events/:id', auth: 'officer', response: OkResponse },
  eventCoverGet: { method: 'GET', path: '/api/events/:id/cover', auth: 'officer', response: 'binary' },
  eventCoverPut: { method: 'PUT', path: '/api/events/:id/cover', auth: 'officer', body: 'multipart', response: EventUpsertResponse },
  eventCoverDelete: { method: 'DELETE', path: '/api/events/:id/cover', auth: 'officer', response: EventUpsertResponse },
  eventMetrics: { method: 'GET', path: '/api/events/:id/metrics', auth: 'officer', response: EventMetricsResponse },
  eventLumaRefresh: { method: 'POST', path: '/api/events/:id/luma/refresh', auth: 'officer', response: LumaRefreshResponse },
  eventLumaGuests: { method: 'GET', path: '/api/events/:id/luma/guests', auth: 'officer', response: LumaGuestsResponse },
  eventLumaGuestSet: { method: 'POST', path: '/api/events/:id/luma/guests/:guestId', auth: 'officer', body: LumaGuestSetRequest, response: LumaGuestsResponse },
  eventsImport: { method: 'POST', path: '/api/events/import', auth: 'officer', body: 'multipart', response: CsvImportResponse },
  analyticsAttendance: { method: 'GET', path: '/api/analytics/attendance', auth: 'officer', query: AnalyticsQuery, response: AnalyticsAttendanceResponse },
  analyticsGrowth: { method: 'GET', path: '/api/analytics/growth', auth: 'officer', query: AnalyticsQuery, response: AnalyticsGrowthResponse },
  analyticsEvents: { method: 'GET', path: '/api/analytics/events', auth: 'officer', query: AnalyticsQuery, response: AnalyticsEventsResponse },
  analyticsPeople: { method: 'GET', path: '/api/analytics/people', auth: 'officer', query: AnalyticsPeopleQuery, response: AnalyticsPeopleResponse },
  peopleReviews: { method: 'GET', path: '/api/people/reviews', auth: 'officer', response: PeopleReviewsResponse },
  duplicatesList: { method: 'GET', path: '/api/people/duplicates', auth: 'officer', query: DuplicatesQuery, response: DuplicatesResponse },
  duplicateDismiss: { method: 'POST', path: '/api/people/duplicates/dismiss', auth: 'edit_officers', body: DuplicateDismissRequest, response: DuplicateDismissedResponse },
  duplicateDismissUndo: { method: 'POST', path: '/api/people/duplicates/undo', auth: 'edit_officers', body: DuplicateUndoRequest, response: OkResponse },
  officerLinksList: { method: 'GET', path: '/api/people/officer-links', auth: 'edit_officers', response: OfficerLinksResponse },
  officerLinkCurrent: { method: 'GET', path: '/api/people/officer-links/current', auth: 'edit_officers', query: CurrentOfficerLinkQuery, response: CurrentOfficerLink },
  officerLinkPreview: { method: 'GET', path: '/api/people/officer-links/preview', auth: 'edit_officers', query: OfficerLinkQuery, response: OfficerLinkPreview },
  officerLink: { method: 'POST', path: '/api/people/officer-links', auth: 'edit_officers', body: OfficerLinkRequest, response: OfficerLinkedResponse },
  officerUnlink: { method: 'POST', path: '/api/people/officer-links/unlink', auth: 'edit_officers', body: OfficerUnlinkRequest, response: OkResponse },
  matchReviewDecide: { method: 'POST', path: '/api/people/reviews/:id', auth: 'officer', body: MatchReviewDecision, response: OkResponse },
  personProfile: { method: 'GET', path: '/api/people/:id', auth: 'officer', response: PersonProfile },
  mergeUndo: { method: 'POST', path: '/api/people/merges/:id/undo', auth: 'edit_officers', response: MergeUndoneResponse },
  eventHoldResolve: { method: 'POST', path: '/api/people/holds/:id', auth: 'officer', body: EventHoldDecision, response: CsvImportResponse },
  ingestLuma: { method: 'POST', path: '/api/ingest/luma', auth: 'token:ingest:luma', body: LumaIngestRequest, response: LumaIngestResponse },

  requestsList: { method: 'GET', path: '/api/requests', auth: 'officer', query: PurchaseRequestsListQuery, response: PurchaseRequestsListResponse },
  requestCreate: { method: 'POST', path: '/api/requests', auth: 'officer', body: PurchaseRequestCreateRequest, response: PurchaseRequestResponse },
  requestDetail: { method: 'GET', path: '/api/requests/:id', auth: 'officer', response: PurchaseRequestResponse },
  requestUpdate: { method: 'PATCH', path: '/api/requests/:id', auth: 'officer', body: PurchaseRequestUpdateRequest, response: PurchaseRequestResponse },
  requestDelete: { method: 'DELETE', path: '/api/requests/:id', auth: 'officer', response: OkResponse },
  requestSubmit: { method: 'POST', path: '/api/requests/:id/submit', auth: 'officer', response: PurchaseRequestResponse },
  requestApprove: { method: 'POST', path: '/api/requests/:id/approve', auth: 'approve_purchases', body: PurchaseDecisionRequest, response: PurchaseRequestResponse },
  requestDeny: { method: 'POST', path: '/api/requests/:id/deny', auth: 'approve_purchases', body: PurchaseDenyRequest, response: PurchaseRequestResponse },
  requestTransition: { method: 'POST', path: '/api/requests/:id/transition', auth: 'approve_purchases', body: PurchaseTransitionRequest, response: PurchaseRequestResponse },
  requestAttach: { method: 'POST', path: '/api/requests/:id/attachments', auth: 'officer', body: 'multipart', response: AttachmentUploadResponse },

  attachmentDownload: { method: 'GET', path: '/api/attachments/:id', auth: 'officer', response: 'binary' },

  financeSummary: { method: 'GET', path: '/api/finance/summary', auth: 'officer', query: FinanceQuery, response: FinanceSummaryResponse },
  financeReport: { method: 'GET', path: '/api/finance/reports/:report', auth: 'officer', query: FinanceReportQuery, response: FinanceReportResponse },
  budgetsGet: { method: 'GET', path: '/api/finance/budgets', auth: 'officer', query: FinanceQuery, response: BudgetsResponse },
  budgetsPut: { method: 'PUT', path: '/api/finance/budgets', auth: 'approve_purchases', body: BudgetsUpsertRequest, response: BudgetsResponse },
  periods: { method: 'GET', path: '/api/finance/periods', auth: 'approve_purchases', response: FiscalPeriodsResponse },
  periodsCreate: { method: 'POST', path: '/api/finance/periods', auth: 'approve_purchases', body: FiscalYearPeriodsCreateRequest, response: FiscalPeriodsResponse },
  periodClose: { method: 'POST', path: '/api/finance/periods/:id/close', auth: 'approve_purchases', body: FiscalPeriodCloseRequest, response: FiscalPeriodsResponse },
  accounts: { method: 'GET', path: '/api/finance/accounts', auth: 'approve_purchases', response: ChartOfAccountsResponse },

  adminUsers: { method: 'GET', path: '/api/admin/users', auth: 'edit_officers', response: AdminUsersResponse }, // or deactivate_accounts
  adminUserCreate: { method: 'POST', path: '/api/admin/users', auth: 'invite_officers', body: AdminUserCreateRequest, response: AdminUserResponse },
  adminUserUpdate: { method: 'PATCH', path: '/api/admin/users/:id', auth: 'edit_officers', body: AdminUserUpdateRequest, response: AdminUserResponse }, // or deactivate_accounts
  adminTokens: { method: 'GET', path: '/api/admin/tokens', auth: 'audit_log_and_tokens', response: ServiceTokensResponse },
  adminTokenCreate: { method: 'POST', path: '/api/admin/tokens', auth: 'audit_log_and_tokens', body: ServiceTokenCreateRequest, response: ServiceTokenCreateResponse },
  adminTokenRevoke: { method: 'DELETE', path: '/api/admin/tokens/:id', auth: 'audit_log_and_tokens', response: OkResponse },
  adminAudit: { method: 'GET', path: '/api/admin/audit', auth: 'audit_log_and_tokens', query: AuditLogQuery, response: AuditLogResponse },
  accessSyncStatus: { method: 'GET', path: '/api/admin/access-sync', auth: 'approve_sign_in_changes', response: AccessSyncStatus },
  accessSyncApprove: { method: 'POST', path: '/api/admin/access-sync/approve', auth: 'approve_sign_in_changes', body: AccessSyncApproveRequest, response: AccessSyncOkResponse },
  accessSyncDriftChecked: { method: 'POST', path: '/api/admin/access-sync/drift-checked', auth: 'approve_sign_in_changes', body: AccessSyncDriftCheckedRequest, response: AccessSyncOkResponse },
  accessSyncPause: { method: 'POST', path: '/api/admin/access-sync/pause', auth: 'approve_sign_in_changes', response: AccessSyncOkResponse },
  accessSyncResume: { method: 'POST', path: '/api/admin/access-sync/resume', auth: 'approve_sign_in_changes', response: AccessSyncOkResponse },
  accessSyncRestore: { method: 'POST', path: '/api/admin/access-sync/restore', auth: 'approve_sign_in_changes', body: AccessSyncRestoreRequest, response: AccessSyncOkResponse },
  accessSyncTakeOverPreview: { method: 'POST', path: '/api/admin/access-sync/take-over/preview', auth: 'owner', body: AccessTakeOverPreviewRequest, response: AccessTakeOverPreview },
  accessSyncTakeOver: { method: 'POST', path: '/api/admin/access-sync/take-over', auth: 'owner', body: AccessTakeOverRequest, response: AccessTakeOverResponse },
  accessSyncRelease: { method: 'POST', path: '/api/admin/access-sync/release', auth: 'owner', body: AccessSyncReleaseRequest, response: AccessSyncOkResponse },
  adminAgents: { method: 'GET', path: '/api/admin/agents', auth: 'manage_connections', response: AdminAgentsResponse },
  adminAgentRevoke: { method: 'DELETE', path: '/api/admin/agents/:id', auth: 'manage_connections', response: OkResponse },
  agentsList: { method: 'GET', path: '/api/me/agents', auth: 'officer', response: ConnectedAgentsResponse },
  agentDisconnect: { method: 'DELETE', path: '/api/me/agents/:id', auth: 'officer', response: OkResponse },

  agentJobs: { method: 'GET', path: '/api/agent/jobs', auth: 'token:agent:jobs', query: AgentJobsQuery, response: AgentJobsResponse },
  agentJobClaim: { method: 'POST', path: '/api/agent/jobs/:id/claim', auth: 'token:agent:jobs', response: AgentJobResponse },
  agentJobComplete: { method: 'POST', path: '/api/agent/jobs/:id/complete', auth: 'token:agent:jobs', body: AgentJobCompleteRequest, response: AgentJobResponse },

  dobbyChanges: { method: 'GET', path: '/api/agent/dobby/changes', auth: 'token:dobby:read', query: DobbyChangesQuery, response: DobbyChangesResponse },
  dobbySignInKey: { method: 'GET', path: '/api/agent/dobby/sign-in-key', auth: 'token:dobby:read', response: DobbySignInKeyResponse },
  dobbySignIn: { method: 'GET', path: '/api/dobby/sign-in', auth: 'officer', query: DobbySignInQuery, response: 'redirect' },
  dobbyOfficers: { method: 'GET', path: '/api/agent/dobby/officers', auth: 'token:dobby:read', response: DobbyOfficersResponse },
  dobbyEvents: { method: 'GET', path: '/api/agent/dobby/events', auth: 'token:dobby:read', query: EventsListQuery, response: DobbyEventsResponse },
  dobbyEvent: { method: 'GET', path: '/api/agent/dobby/events/:id', auth: 'token:dobby:read', response: DobbyEventResponse },
  dobbyPrograms: { method: 'GET', path: '/api/agent/dobby/programs', auth: 'token:dobby:read', response: DobbyProgramsResponse },
  dobbyProjects: { method: 'GET', path: '/api/agent/dobby/projects', auth: 'token:dobby:read', response: DobbyProjectsResponse },
  dobbyCalendar: { method: 'GET', path: '/api/agent/dobby/calendar', auth: 'token:dobby:read', query: DobbyCalendarQuery, response: DobbyCalendarResponse },
  dobbyEventUpdate: { method: 'PATCH', path: '/api/agent/dobby/events/:id', auth: 'token:dobby:write', body: DobbyEventPatchRequest, response: DobbyEventResponse },
  dobbyProjectUpdate: { method: 'PATCH', path: '/api/agent/dobby/projects/:id', auth: 'token:dobby:write', body: DobbyProjectPatchRequest, response: DobbyProjectResponse },
  dobbyMeetingCreate: { method: 'POST', path: '/api/agent/dobby/meetings', auth: 'token:dobby:write', body: DobbyMeetingCreateRequest, response: DobbyMeetingResponse },
  dobbyMeetingUpdate: { method: 'PATCH', path: '/api/agent/dobby/meetings/:id', auth: 'token:dobby:write', body: DobbyMeetingPatchRequest, response: DobbyMeetingResponse },
  dobbyMeetingDelete: { method: 'DELETE', path: '/api/agent/dobby/meetings/:id', auth: 'token:dobby:write', query: DobbyMeetingDeleteQuery, response: OkResponse },
  dobbyOfficersCheck: { method: 'POST', path: '/api/agent/dobby/officers/check', auth: 'token:dobby:read', body: DobbyOfficersCheckRequest, response: DobbyOfficersCheckResponse },
  dobbyCalendarEmailGet: { method: 'GET', path: '/api/agent/dobby/calendar-email', auth: 'token:dobby:write', response: DobbyCalendarEmail },
  dobbyCalendarEmailPut: { method: 'PUT', path: '/api/agent/dobby/calendar-email', auth: 'token:dobby:write', body: DobbyCalendarEmailRequest, response: DobbyCalendarEmail },
  dobbyMeetingNote: { method: 'GET', path: '/api/agent/dobby/meeting-notes/:id', auth: 'token:dobby:write', response: DobbyMeetingNoteResponse },
  dobbyMeetingNoteCreate: { method: 'POST', path: '/api/agent/dobby/meeting-notes', auth: 'token:dobby:write', body: DobbyMeetingNoteCreateRequest, response: DobbyMeetingNoteResponse },
  dobbyMeetingNoteState: { method: 'PUT', path: '/api/agent/dobby/meeting-notes/:id/state', auth: 'token:dobby:write', body: DobbyMeetingNoteStateRequest, response: DobbyMeetingNoteResponse },
  dobbyMeetingNoteResult: { method: 'PUT', path: '/api/agent/dobby/meeting-notes/:id/result', auth: 'token:dobby:write', body: DobbyMeetingNoteResultRequest, response: DobbyMeetingNoteResponse },
  dobbyRequestOptions: { method: 'GET', path: '/api/agent/dobby/request-options', auth: 'token:dobby:requests', response: DobbyRequestOptionsResponse },
  dobbyPurchases: { method: 'GET', path: '/api/agent/dobby/purchase-requests', auth: 'token:dobby:requests', response: DobbyPurchasesResponse },
  dobbyPurchase: { method: 'GET', path: '/api/agent/dobby/purchase-requests/:id', auth: 'token:dobby:requests', response: DobbyPurchaseResponse },
  dobbyPurchaseCreate: { method: 'POST', path: '/api/agent/dobby/purchase-requests', auth: 'token:dobby:requests', body: DobbyPurchaseCreateRequest, response: DobbyPurchaseResponse },
  dobbyPurchaseSubmit: { method: 'POST', path: '/api/agent/dobby/purchase-requests/:id/submit', auth: 'token:dobby:requests', response: DobbyPurchaseResponse },
  dobbyPurchaseAttach: { method: 'POST', path: '/api/agent/dobby/purchase-requests/:id/attachments', auth: 'token:dobby:requests', body: 'multipart', response: DobbyAttachmentResponse },
  dobbyDesignRequests: { method: 'GET', path: '/api/agent/dobby/design-requests', auth: 'token:dobby:requests', response: DobbyDesignRequestsResponse },
  dobbyDesignRequest: { method: 'GET', path: '/api/agent/dobby/design-requests/:id', auth: 'token:dobby:requests', response: DobbyDesignRequestResponse },
  dobbyDesignRequestCreate: { method: 'POST', path: '/api/agent/dobby/design-requests', auth: 'token:dobby:requests', body: DobbyDesignRequestCreateRequest, response: DobbyDesignRequestResponse },

  authLogin: { method: 'GET', path: '/auth/login', auth: 'public', response: 'redirect' },
  authCallback: { method: 'GET', path: '/auth/callback', auth: 'public', response: 'redirect' },
  authLogout: { method: 'POST', path: '/auth/logout', auth: 'officer', response: 'redirect' },
} as const satisfies Record<string, EndpointSpec>;
export type EndpointName = keyof typeof ENDPOINTS;
