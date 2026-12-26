import { can } from '../../lib/session';
import type { CurrentUser, WidgetBlockSize } from '../../lib/contracts';
import type { useApi } from '../../lib/api/useApi';
import type { Hue } from '../../lib/colors';
import type { IconName } from '../components/Icon';
import { href } from '../../lib/routes';
import { defaultWidgetLayout } from './defaultLayout';

export interface WidgetProps { id: string; size: BlockSize; me: CurrentUser; overview: ReturnType<typeof useApi<'overview'>>; cloudflare: ReturnType<typeof useApi<'cloudflareWidgets'>>; }

export type BlockSize = WidgetBlockSize;
/** Component-free widget metadata, safe for onboarding, layout helpers and Node tests. */
export interface WidgetCatalogItem<Id extends string = string> {
  /** Stable ID: part of the persisted contract (user_prefs). */
  id: Id;
  title: string;
  /** What it shows, in one line: the gallery and setup print it. */
  about: string;
  /** Sizes this widget supports, smallest first. */
  sizes: BlockSize[];
  /** Size when onboarding adds a widget that is not in the default layout. Home adds it at its smallest size. */
  size: BlockSize;
  /** Widgets offered together as one onboarding choice. */
  group?: 'kpis';
  /** Title chip icon and accent (web/design/spec.md § Home). */
  icon: IconName;
  accent: Hue;
  /** Where the whole card goes; null means the card has no card link (only its rows link). */
  href: (me: CurrentUser) => string | null;
  /** The card link opens another site in a new tab. */
  external?: boolean;
}

const CLOUDFLARE = 'https://dash.cloudflare.com';
const pending = () => href.requests({ scope: 'all', status: 'pending' });

/** Keeps the IDs as literal types, for WidgetId. */
const catalog = <Id extends string>(items: WidgetCatalogItem<Id>[]) => items;

/** Every Home widget. A new one needs no server change if its sizes are in widgetSizes (server/internal/api/preferences.go). The first layout (defaultLayout.ts) must match the one there. */
export const widgetCatalog = catalog([
  { id: 'calendar', title: 'Calendar', about: 'Club events, your meetings and deadlines', sizes: ['2x1', '2x2', '4x2'], size: '2x2', icon: 'calendar', accent: 'blue', href: () => href.calendar() },
  { id: 'links', title: 'Links', about: 'The club’s links, as set in Settings', sizes: ['2x1', '1x2', '2x2'], size: '2x1', icon: 'link', accent: 'teal', href: (me) => (can(me, 'organization_settings') ? '/settings#club-links' : null) },
  { id: 'kpi-upcoming', title: 'Upcoming events', about: 'How many events are coming up, and the next one', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'clock', accent: 'blue', href: () => href.events({ when: 'upcoming' }) },
  { id: 'kpi-checkin', title: 'Avg check-in rate', about: 'The average check-in rate of this fiscal year’s events', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'check', accent: 'teal', href: () => href.events({ when: 'past' }) },
  { id: 'kpi-reflection', title: 'Reflection rate', about: 'The average reflection rate of this fiscal year’s events', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'message', accent: 'violet', href: () => href.events({ when: 'past' }) },
  { id: 'kpi-budget', title: 'Budget remaining', about: 'What is left of this fiscal year’s budget after spending and commitments', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'wallet', accent: 'green', href: () => href.finance('budgets') },
  { id: 'kpi-pending', title: 'Pending requests', about: 'Purchase requests waiting for approval, and their total', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'inbox', accent: 'amber', href: pending },
  { id: 'my-action', title: 'My actions', about: 'Requests to approve, or your own open ones', sizes: ['2x1', '2x2', '4x2'], size: '2x1', icon: 'flag', accent: 'amber', href: (me) => (can(me, 'approve_purchases') ? pending() : href.requests({ scope: 'mine' })) },
  { id: 'recent-events', title: 'Recent events', about: 'Upcoming and latest events, with guests and check-in rates', sizes: ['2x2', '4x2'], size: '2x2', icon: 'ticket', accent: 'blue', href: () => href.events() },
  { id: 'budget', title: 'Budget vs actual', about: 'Spending and commitments against the budget, by category', sizes: ['1x1', '2x2', '4x2'], size: '2x2', icon: 'pie', accent: 'green', href: () => href.finance('budgets') },
  { id: 'activity', title: 'Activity', about: 'Recent changes in the dashboard, or the latest requests', sizes: ['2x1', '1x2', '2x2', '4x2'], size: '2x1', icon: 'activity', accent: 'coral', href: (me) => (can(me, 'audit_log_and_tokens') ? href.admin('audit') : href.requests({ scope: 'all' })) },
  { id: 'web-analytics', title: 'Web Analytics', about: 'Visits and page views in the last 7 days, from Cloudflare', sizes: ['1x1', '2x2', '4x2'], size: '1x1', icon: 'globe', accent: 'blue', href: () => CLOUDFLARE, external: true },
  { id: 'traffic-security', title: 'Traffic & security', about: 'Requests and security events in the last 24 hours, from Cloudflare', sizes: ['1x1', '2x2'], size: '1x1', icon: 'shield', accent: 'coral', href: () => CLOUDFLARE, external: true },
  { id: 'performance', title: 'Performance', about: 'How fast pages load and respond in the last 24 hours, from Cloudflare', sizes: ['1x1', '2x2'], size: '1x1', icon: 'gauge', accent: 'teal', href: () => CLOUDFLARE, external: true },
  { id: 'workers-d1', title: 'Workers/D1 usage', about: 'Cloudflare Workers requests and D1 database reads and writes', sizes: ['1x1', '2x2'], size: '1x1', icon: 'database', accent: 'violet', href: () => CLOUDFLARE, external: true },
  { id: 'member-signups', title: 'Member signups', about: 'How many members there are, and how many joined lately', sizes: ['1x1', '2x2'], size: '1x1', icon: 'users', accent: 'violet', href: () => '/members' },
]);
export type WidgetId = (typeof widgetCatalog)[number]['id'];

/** One onboarding choice for every stat tile; also the ID of a widget that older layouts saved. */
export const KPI_GROUP_ID = 'kpis';
export const kpiIds = widgetCatalog.filter((w) => w.group === 'kpis').map((w) => w.id);

export { defaultWidgetLayout } from './defaultLayout';

export const widgetDef = (id: string) => widgetCatalog.find((w) => w.id === id);

/** Onboarding offers the stat tiles as one "Key figures" choice; everything else one by one. */
export const onboardingChoices: { id: string; title: string; about: string; ids: string[] }[] = [
  { id: KPI_GROUP_ID, title: 'Key figures', about: 'Upcoming events, check-in and reflection rates, budget left and pending requests', ids: kpiIds },
  ...widgetCatalog.filter((w) => !w.group).map((w) => ({ id: w.id, title: w.title, about: w.about, ids: [w.id] })),
];
/** The onboarding choice a saved widget ID belongs to (the older "kpis" included). */
export const choiceOf = (id: string) => onboardingChoices.find((c) => c.id === id || c.ids.includes(id))?.id;
/** A layout for the picked choices: default order and sizes first, then the rest at their default size. */
export function layoutForChoices(picked: Set<string>): { id: string; size: BlockSize }[] {
  const ids = onboardingChoices.filter((c) => picked.has(c.id)).flatMap((c) => c.ids);
  const first = defaultWidgetLayout.filter((p) => ids.includes(p.id));
  const rest = ids.filter((id) => !first.some((p) => p.id === id)).map((id) => ({ id, size: widgetDef(id)!.size }));
  return [...first, ...rest];
}

/**
 * An existing layout adjusted to the picked choices: widgets whose choice was unticked go, ticked
 * ones that are missing are added at their default size, and everything else keeps its place and size.
 */
export function applyChoices<T extends { id: string }>(saved: T[], picked: Set<string>): (T | { id: string; size: BlockSize })[] {
  const kept = saved.filter((w) => {
    const c = choiceOf(w.id);
    return !c || picked.has(c);
  });
  // A choice that already has any widget on the page (e.g. some of the Key figures) is left as the officer arranged it.
  const present = new Set(kept.map((w) => choiceOf(w.id)));
  const missing = [...picked].filter((id) => !present.has(id));
  return [...kept, ...layoutForChoices(new Set(missing))];
}
