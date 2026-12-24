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
export interface WidgetCatalogItem {
  /** Stable ID: part of the persisted contract (user_prefs). */
  id: string;
  title: string;
  /** Sizes this widget supports, smallest first. */
  sizes: BlockSize[];
  /** Size when onboarding adds a widget that is not in the default layout. Home adds it at its smallest size. */
  size: BlockSize;
  /** Widgets offered together as one onboarding choice (the old "Key figures" row). */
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

/** Every Home widget. A new one needs no server change if its sizes are in widgetSizes (server/internal/api/preferences.go). The first layout (defaultLayout.ts) must match the one there. */
export const widgetCatalog: WidgetCatalogItem[] = [
  { id: 'calendar', title: 'Calendar', sizes: ['2x1', '2x2', '4x2'], size: '2x2', icon: 'calendar', accent: 'blue', href: () => href.calendar() },
  { id: 'links', title: 'Links', sizes: ['2x1', '1x2', '2x2'], size: '2x1', icon: 'link', accent: 'teal', href: (me) => (can(me, 'organization_settings') ? '/settings#club-links' : null) },
  { id: 'kpi-upcoming', title: 'Upcoming events', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'clock', accent: 'blue', href: () => href.events({ when: 'upcoming' }) },
  { id: 'kpi-checkin', title: 'Avg check-in rate', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'check', accent: 'teal', href: () => href.events({ when: 'past' }) },
  { id: 'kpi-reflection', title: 'Reflection rate', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'message', accent: 'violet', href: () => href.events({ when: 'past' }) },
  { id: 'kpi-budget', title: 'Budget remaining', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'wallet', accent: 'green', href: () => href.finance('budgets') },
  { id: 'kpi-pending', title: 'Pending requests', sizes: ['1x1', '2x1'], size: '1x1', group: 'kpis', icon: 'inbox', accent: 'amber', href: pending },
  { id: 'my-action', title: 'My actions', sizes: ['2x1', '2x2', '4x2'], size: '2x1', icon: 'flag', accent: 'amber', href: (me) => (can(me, 'approve_purchases') ? pending() : href.requests({ scope: 'mine' })) },
  { id: 'recent-events', title: 'Recent events', sizes: ['2x2', '4x2'], size: '2x2', icon: 'ticket', accent: 'blue', href: () => href.events() },
  { id: 'budget', title: 'Budget vs actual', sizes: ['1x1', '2x2', '4x2'], size: '2x2', icon: 'pie', accent: 'green', href: () => href.finance('budgets') },
  { id: 'activity', title: 'Activity', sizes: ['2x1', '1x2', '2x2', '4x2'], size: '2x1', icon: 'activity', accent: 'coral', href: (me) => (can(me, 'audit_log_and_tokens') ? href.admin('audit') : href.requests({ scope: 'all' })) },
  { id: 'web-analytics', title: 'Web Analytics', sizes: ['1x1', '2x2', '4x2'], size: '1x1', icon: 'globe', accent: 'blue', href: () => CLOUDFLARE, external: true },
  { id: 'traffic-security', title: 'Traffic & security', sizes: ['1x1', '2x2'], size: '1x1', icon: 'shield', accent: 'coral', href: () => CLOUDFLARE, external: true },
  { id: 'performance', title: 'Performance', sizes: ['1x1', '2x2'], size: '1x1', icon: 'gauge', accent: 'teal', href: () => CLOUDFLARE, external: true },
  { id: 'workers-d1', title: 'Workers/D1 usage', sizes: ['1x1', '2x2'], size: '1x1', icon: 'database', accent: 'violet', href: () => CLOUDFLARE, external: true },
  { id: 'member-signups', title: 'Member signups', sizes: ['1x1', '2x2'], size: '1x1', icon: 'users', accent: 'violet', href: () => '/members' },
];

/** One onboarding choice for every stat tile; also the ID of a widget that older layouts saved. */
export const KPI_GROUP_ID = 'kpis';
export const kpiIds = widgetCatalog.filter((w) => w.group === 'kpis').map((w) => w.id);

export { defaultWidgetLayout } from './defaultLayout';

export const widgetDef = (id: string) => widgetCatalog.find((w) => w.id === id);

/** Onboarding offers the stat tiles as one "Key figures" choice; everything else one by one. */
export const onboardingChoices: { id: string; title: string; ids: string[] }[] = [
  { id: KPI_GROUP_ID, title: 'Key figures', ids: kpiIds },
  ...widgetCatalog.filter((w) => !w.group).map((w) => ({ id: w.id, title: w.title, ids: [w.id] })),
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
