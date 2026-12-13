/**
 * The lists behind the numbers: each is a set of parameters in the address, so a number is a
 * link, Back closes its list, and a list can be shared. A list is about the page's period unless
 * it names a term (`in`) or join dates (`from`, `to`), as a chart's column does.
 */
import type { AnalyticsList, AnalyticsPeopleQuery } from '../../../lib/contracts';
import { fmtDate, fmtShort, pct } from '../../../lib/format';

const LISTS: readonly AnalyticsList[] = ['active', 'returned', 'not-returned', 'visits', 'lapsed', 'joined', 'members', 'never-came', 'event-registered', 'event-attended', 'event-no-show', 'event-first-timers', 'event-reflected'];
const TERM = /^(spring|summer|fall)-20\d\d$/;
const termParam = (v: string | null) => (v && TERM.test(v) ? v : undefined);

/** The address parameters a list is opened by. */
export interface ListParams {
  list: AnalyticsList;
  in?: string;
  kind?: AnalyticsPeopleQuery['kind'];
  visits?: AnalyticsPeopleQuery['visits'];
  from?: string;
  to?: string;
  joined?: 'unknown';
  event?: string;
}
export const NO_LIST = { list: null, in: null, kind: null, visits: null, from: null, to: null, joined: null, event: null };

/** The page's address with this list open. */
export function listHref(search: URLSearchParams, params: ListParams): string {
  const p = new URLSearchParams(search);
  for (const [k, v] of Object.entries({ ...NO_LIST, ...params })) {
    if (v) p.set(k, v);
    else p.delete(k);
  }
  return `/analytics?${p}`;
}

const oneOf = <T extends string>(v: string | null, all: readonly T[]) => all.find((x) => x === v);

/** The list the address opens, or null. A parameter that says nothing is left out. */
export function readList(search: URLSearchParams): ListParams | null {
  const list = oneOf(search.get('list'), LISTS);
  if (!list) return null;
  const visits = oneOf(search.get('visits'), ['1', '2', '3-5', '6+'] as const);
  const event = search.get('event') ?? undefined;
  if ((list === 'visits' && !visits) || (list.startsWith('event-') && !event)) return null;
  const joins = ['joined', 'members', 'never-came'].includes(list);
  const date = (k: string) => (joins && /^20\d\d-\d\d-\d\d$/.test(search.get(k) ?? '') ? search.get(k)! : undefined);
  return {
    list,
    in: termParam(search.get('in')),
    kind: oneOf(search.get('kind'), ['member', 'attendee'] as const),
    visits: list === 'visits' ? visits : undefined,
    from: date('from'),
    to: date('to'),
    joined: list === 'never-came' ? oneOf(search.get('joined'), ['unknown'] as const) : undefined,
    event: list.startsWith('event-') ? event : undefined,
  };
}

/** The period the page opens on, as the server has it; the address names any other. */
export const DEFAULT_MONTHS = 3;
export const MAX_MONTHS = 24;
export function monthsOf(search: URLSearchParams): number {
  const n = Number(search.get('months') ?? DEFAULT_MONTHS);
  return Number.isInteger(n) && n >= 1 && n <= MAX_MONTHS ? n : DEFAULT_MONTHS;
}
export const lastMonths = (n: number) => (n === 1 ? 'in the last month' : `in the last ${n} months`);

/** "fall-2026" is Fall 2026, and F26 under a column. */
export const termLabel = (key: string) => `${key[0]!.toUpperCase()}${key.slice(1).replace('-', ' ')}`;
export const termShort = (key: string) => `${{ spring: 'Sp', summer: 'Su', fall: 'F' }[key.split('-')[0]!]}${key.slice(-2)}`;

/** The term a date is in and its first day, as the server counts them (docs/api.md, People analytics). */
export function termOf(date: string): { key: string; from: string } {
  const year = date.slice(0, 4);
  const month = Number(date.slice(5, 7));
  const [season, start] = month <= 5 ? ['spring', '01'] : month <= 8 ? ['summer', '06'] : ['fall', '09'];
  return { key: `${season}-${year}`, from: `${year}-${start}-01` };
}

/** The term before: Spring follows Fall. */
export function termBefore(key: string): string {
  const [season, year] = key.split('-') as [string, string];
  return season === 'fall' ? `summer-${year}` : season === 'summer' ? `spring-${year}` : `fall-${Number(year) - 1}`;
}

/** A share in figures: 46%; "2 of 4" when that is too few for a share; a dash with nothing to count. */
export const shareText = (s: { n: number; of: number; rate: number | null }) => (s.rate !== null ? pct(s.rate) : s.of ? `${s.n} of ${s.of}` : '–');

/** "Sep 13 to Oct 12, 2026". */
export const dates = (from: string, to: string) => `${from.slice(0, 4) === to.slice(0, 4) ? fmtShort(from) : fmtDate(from)} to ${fmtDate(to)}`;

/** "Sep 18" this year, "Sep 18, 2025" in another. */
export const day = (v: string) => (fmtDate(v).endsWith(String(new Date().getFullYear())) ? fmtShort(v) : fmtDate(v));
