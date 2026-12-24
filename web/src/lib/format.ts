import { dateTimeFormatter } from './timezone';
import type { FunctionalClass, PurchaseStatus, PurchaseType, Restriction, FundKind, FinanceReport } from './domain';
const usd = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD' });
/** 123450 → "$1,234.50"; -310 → "-$3.10". */
const coreFormatCents = (cents: number) => usd.format(cents / 100);


/** CSEED is in Washington: dates and numbers use US formats; times follow the account preference. */
const LOCALE = 'en-US';
/** Like core formatCents, but never prints "-$0.00". */
export const formatCents = (cents: number) => coreFormatCents(cents === 0 ? 0 : cents);

/** 0.784 → "78%"; null → "—" (no data, not zero). */
export function pct(rate: number | null | undefined, digits = 0): string {
  if (rate === null || rate === undefined) return '—';
  return `${(rate * 100).toFixed(digits)}%`;
}

/** Whole dollars for tiles and axes: 123456 → "$1,235". */
const usd0 = new Intl.NumberFormat(LOCALE, { style: 'currency', currency: 'USD', maximumFractionDigits: 0 });
export const dollars = (cents: number) => usd0.format(Math.round(Math.abs(cents) / 100) * Math.sign(cents) || 0);



/** Today's date in selected time zone time as YYYY-MM-DD (not the UTC date). */
export function todayPacific(now = new Date()): string {
  const p = Object.fromEntries(dateTimeFormatter({ year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(now).map((x) => [x.type, x.value]));
  return `${p.year}-${p.month}-${p.day}`;
}
const toDate = (v: string) => (v.length === 10 ? new Date(`${v}T12:00:00Z`) : new Date(v));
/** False for "" (a tentative event's startsAt) and other unparseable values: they print as "—" or nothing. */
const valid = (v: string | null | undefined): v is string => !!v && !Number.isNaN(toDate(v).getTime());
export const fmtDate = (v: string | null | undefined) => valid(v) ? dateTimeFormatter({ month: 'short', day: 'numeric', year: 'numeric' }, v.length === 10).format(toDate(v)) : '—';
export const fmtShort = (v: string) => !valid(v) ? '—' : dateTimeFormatter({ month: 'short', day: 'numeric' }, v.length === 10).format(toDate(v));
export const fmtTime = (v: string) => !valid(v) ? '' : dateTimeFormatter({ hour: 'numeric', minute: '2-digit' }).format(toDate(v));
export const fmtDateTime = (v: string | null | undefined) => valid(v) ? `${fmtDate(v)}, ${fmtTime(v)}` : '—';
export const fmtWeekday = (v: string) => !valid(v) ? '' : dateTimeFormatter({ weekday: 'short' }, v.length === 10).format(toDate(v));

/**
 * Events planned without a date ("No set date yet") carry startsAt "" and an inclusive
 * tentativeFrom/tentativeTo range. These helpers date, sort and label either kind.
 */
type DatedEvent = { startsAt: string; tentativeFrom?: string | null; tentativeTo?: string | null };

/** "Dec 1 – Dec 12, 2026"; one day prints once; a range across years names both years. */
export function fmtRange(from: string, to?: string | null): string {
  const end = to || from;
  if (end === from) return fmtDate(from);
  return from.slice(0, 4) === end.slice(0, 4) ? `${fmtShort(from)} – ${fmtDate(end)}` : `${fmtDate(from)} – ${fmtDate(end)}`;
}

/** "Dec 5, 2026", "Tentative · Dec 1 – Dec 12, 2026" for an undated event, or "Date not set" when it carries no range. */
export const fmtEventDate = (e: DatedEvent) =>
  e.startsAt ? fmtDate(e.startsAt) : e.tentativeFrom ? `Tentative · ${fmtRange(e.tentativeFrom, e.tentativeTo)}` : 'Date not set';

/** A sort key in milliseconds: the start, or noon UTC on a tentative event's first day; NaN when neither. */
export const eventMillis = (e: DatedEvent) =>
  e.startsAt ? Date.parse(e.startsAt) : e.tentativeFrom ? Date.parse(`${e.tentativeFrom}T12:00:00Z`) : Number.NaN;

/** Already happened: a start before now, or a tentative range that ended before today. */
export const eventIsPast = (e: DatedEvent, now = Date.now()) =>
  e.startsAt ? Date.parse(e.startsAt) < now : !!e.tentativeFrom && (e.tentativeTo || e.tentativeFrom) < todayPacific(new Date(now));

export function relative(v: string | null | undefined, now = Date.now()): string {
  if (!v) return 'never';
  const diff = toDate(v).getTime() - now;
  const abs = Math.abs(diff);
  const rtf = new Intl.RelativeTimeFormat(LOCALE, { numeric: 'auto' });
  if (abs < 3_600_000) return rtf.format(Math.round(diff / 60_000), 'minute');
  if (abs < 86_400_000) return rtf.format(Math.round(diff / 3_600_000), 'hour');
  if (abs < 30 * 86_400_000) return rtf.format(Math.round(diff / 86_400_000), 'day');
  return fmtDate(v);
}

/** "budget vs actual" → "Budget vs actual". */
export const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

export const CONTACT_TYPE_LABEL = { speaker: 'Speaker', mentor: 'Mentor', both: 'Speaker and mentor' } as const;

export const STATUS_LABEL: Record<PurchaseStatus, string> = {
  draft: 'draft',
  submitted: 'pending',
  approved: 'approved',
  denied: 'denied',
  fulfilling: 'buying',
  fulfilled: 'bought',
  reimbursed: 'approved for payout — awaiting payment',
  closed: 'closed',
  cancelled: 'cancelled',
};
export type Tone = 'positive' | 'attention' | 'info' | 'negative' | 'neutral';
export const STATUS_TONE: Record<PurchaseStatus, Tone> = {
  draft: 'neutral',
  submitted: 'attention',
  approved: 'positive',
  denied: 'negative',
  fulfilling: 'info',
  fulfilled: 'positive',
  reimbursed: 'positive',
  closed: 'neutral',
  cancelled: 'neutral',
};
export const TYPE_LABEL: Record<PurchaseType, string> = { reimbursement: 'reimbursement', club_purchase: 'club purchase' };
export const FUNCTIONAL_LABEL: Record<FunctionalClass, string> = {
  program: 'program',
  mgmt_general: 'management & general',
  fundraising: 'fundraising',
};
export const RESTRICTION_LABEL: Record<Restriction, string> = { without_donor: 'unrestricted', with_donor: 'donor-restricted' };
export const FUND_KIND_LABEL: Record<FundKind, string> = { general: 'general', grant: 'grant', sponsor: 'sponsor', other: 'other' };
export const REPORT_LABEL: Record<FinanceReport, string> = {
  'budget-vs-actual': 'budget vs actual',
  'fund-balances': 'fund balances',
  'trial-balance': 'trial balance',
  'statement-of-activities': 'activities',
  'statement-of-financial-position': 'financial position',
  'statement-of-functional-expenses': 'functional expenses',
  'form-990': 'form 990 lines',
};

export const bytes = (n: number) => (n < 1024 ? `${n} B` : n < 1024 * 1024 ? `${(n / 1024).toFixed(0)} KB` : `${(n / 1024 / 1024).toFixed(1)} MB`);

/** "$12.50" / "12.5" → 1250 cents; '' → null; garbage → NaN. */
export function dollarsToCents(input: string): number | null {
  const s = input.trim().replace(/[$,\s]/g, '');
  if (!s) return null;
  if (!/^\d+(\.\d{0,2})?$/.test(s)) return Number.NaN;
  const [whole, frac = ''] = s.split('.');
  return Number(whole) * 100 + Number(frac.padEnd(2, '0'));
}

/** Link safety lives in ./url (same-origin check via new URL); re-exported for existing callers. */
export { safeUrl } from './url';

/**
 * A selected-zone wall time ("2026-10-31", "18:00") as an ISO datetime with its offset
 * ("2026-10-31T18:00:00-07:00"), whatever the browser's own time zone is.
 */
export function pacificIso(date: string, time = '18:00'): string {
  const [y, m, d] = date.split('-').map(Number) as [number, number, number];
  const [hh, mm] = time.split(':').map(Number) as [number, number];
  const wall = Date.UTC(y, m - 1, d, hh, mm);
  const offsetAt = (instant: number) => {
    const p = Object.fromEntries(
      dateTimeFormatter({ hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
        .formatToParts(new Date(instant))
        .map((x) => [x.type, x.value]),
    );
    return Date.UTC(+p.year!, +p.month! - 1, +p.day!, +p.hour!, +p.minute!) - instant;
  };
  let offset = offsetAt(wall);
  offset = offsetAt(wall - offset); // settle around DST changes
  const mins = Math.round(offset / 60_000);
  const sign = mins < 0 ? '-' : '+';
  const pad = (n: number) => String(Math.abs(n)).padStart(2, '0');
  return `${date}T${pad(hh)}:${pad(mm)}:00${sign}${pad(Math.trunc(Math.abs(mins) / 60))}:${pad(Math.abs(mins) % 60)}`;
}

/** "1 row", "2 rows"; pass the plural when it isn't just +s. */
export const plural = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;
export const firstName = (name: string) => name.trim().split(/\s+/)[0] || name;

/** Luma's host page for an event id (evt-…), for events imported without a public URL. */
export const lumaManageUrl = (lumaId: string | null | undefined) =>
  lumaId && /^evt-[\w-]+$/.test(lumaId) ? `https://lu.ma/event/manage/${lumaId}` : null;

/** Calendar date in the effective time zone for any instant. */
export const pacificDate = (value: Date | string) => todayPacific(new Date(value));
