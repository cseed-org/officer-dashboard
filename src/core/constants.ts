/**
 * Domain vocabulary shared by the database schema, the API contract and the UI.
 * Framework-free and zod-free so views can use constants without loading the API schemas.
 */

export const ROLES = ['leadership', 'director', 'officer'] as const;

export const ACCOUNT_TYPES = ['asset', 'liability', 'net_asset', 'revenue', 'expense'] as const;

/** Form 990 parts an account can map to: VIII revenue, IX functional expenses, X balance sheet. */
export const FORM990_PARTS = ['VIII', 'IX', 'X'] as const;

export const FUND_KINDS = ['general', 'grant', 'sponsor', 'other'] as const;
export type FundKind = (typeof FUND_KINDS)[number];

/** ASC 958 net asset classes. */
export const RESTRICTIONS = ['without_donor', 'with_donor'] as const;
export type Restriction = (typeof RESTRICTIONS)[number];

/** Form 990 Part IX functional expense columns B/C/D. */
export const FUNCTIONAL_CLASSES = ['program', 'mgmt_general', 'fundraising'] as const;
export type FunctionalClass = (typeof FUNCTIONAL_CLASSES)[number];

export const PURCHASE_TYPES = ['reimbursement', 'club_purchase'] as const;
export type PurchaseType = (typeof PURCHASE_TYPES)[number];

export const PURCHASE_STATUSES = [
  'draft',
  'submitted',
  'approved',
  'denied',
  'fulfilling',
  'fulfilled',
  'reimbursed',
  'closed',
  'cancelled',
] as const;
export type PurchaseStatus = (typeof PURCHASE_STATUSES)[number];

export const APPROVAL_DECISIONS = ['approved', 'denied'] as const;

export const ATTACHMENT_KINDS = ['receipt', 'invoice', 'quote', 'other'] as const;

export const STORAGE_BACKENDS = ['drive', 'local'] as const;

/** `held`: the agent reported an over-tolerance settlement; terminal for the agent, someone with Approve purchases settles the request. */
export const FULFILLMENT_JOB_STATUSES = ['queued', 'claimed', 'held', 'done', 'failed', 'cancelled'] as const;

export const FISCAL_PERIOD_STATUSES = ['open', 'closed', 'locked'] as const;

/** Scopes that Audit log and tokens can grant to a service token (agents / scrapers). */
export const SERVICE_TOKEN_SCOPES = ['ingest:luma', 'ingest:buildspace', 'bot:launchpad-roles', 'bot:settings', 'agent:jobs', 'calendar:read', 'calendar:write', 'dobby:read', 'dobby:write', 'dobby:requests'] as const;
export type ServiceTokenScope = (typeof SERVICE_TOKEN_SCOPES)[number];

export const CSV_IMPORT_KINDS = ['luma_guests', 'reflections'] as const;

export const FINANCE_REPORTS = [
  'trial-balance',
  'statement-of-activities',
  'statement-of-financial-position',
  'statement-of-functional-expenses',
  'budget-vs-actual',
  'fund-balances',
  'form-990',
] as const;
export type FinanceReport = (typeof FINANCE_REPORTS)[number];

/** Reports every officer may read; Approve purchases reads all of FINANCE_REPORTS. */
export const OFFICER_FINANCE_REPORTS = ['budget-vs-actual', 'fund-balances'] as const satisfies readonly FinanceReport[];

export const ATTACHMENT_MAX_BYTES = 10 * 1024 * 1024;
export const ATTACHMENT_MIME_TYPES = [
  'application/pdf',
  'image/png',
  'image/jpeg',
  'image/heic',
  'image/webp',
] as const;
export const CSV_MAX_BYTES = 5 * 1024 * 1024;

export const SEARCH_KINDS = ['event', 'request', 'user', 'account', 'contact', 'meeting'] as const;
/** The colors of a contact type (data-hue in the web app). The server has the same list (contactHues in api/contact_types.go). */
export const TAG_HUES = ['blue', 'amber', 'teal', 'coral', 'violet', 'green', 'pink', 'brown', 'olive', 'slate'] as const;
export const DESIGN_STAGES = ['new', 'accepted', 'in-progress', 'in-review', 'delivered'] as const;
export const DESIGN_TYPES = ['poster', 'social', 'slides', 'merch', 'video', 'other'] as const;
export const DESIGN_INDICATORS = ['needs-design', 'requested', 'not-needed', 'done'] as const;
export const BUILDSPACE_TRACKS = ['Software', 'Hardware', 'Creative', 'Extended Virtual Reality (XR)'] as const;
export const BUILDSPACE_STAGES = ['Ideating', 'Building', 'Demo-ready', 'Shipped', 'At risk'] as const;

/** The club links of the Links card, by the name their settings start with. */
export const CLUB_LINKS = ['website', 'notion', 'drive'] as const;
export type ClubLinkName = (typeof CLUB_LINKS)[number];

/**
 * The built-in icons a club link may have: web/public/link-icons/<name>.svg (LICENSES.txt there says
 * where each is from). The server has the same list (linkIconNames in api/club_pictures.go).
 */
export const LINK_ICONS = [
  'google-drive',
  'google-docs',
  'google-sheets',
  'google-slides',
  'google-forms',
  'notion',
  'onedrive',
  'dropbox',
  'figma',
  'canva',
  'github',
  'discord',
  'slack',
  'instagram',
  'linkedin',
  'youtube',
  'zoom',
  'link',
  'website',
  'folder',
  'document',
  'form',
  'calendar',
  'event',
  'people',
  'video',
] as const;
export type LinkIconName = (typeof LINK_ICONS)[number];

/** The most pictures the hello screen takes turns with. */
export const MAX_WELCOME_PICTURES = 12;
