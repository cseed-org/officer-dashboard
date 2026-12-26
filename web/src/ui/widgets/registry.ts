import type { ComponentType } from 'preact';
import CalendarWidget from './calendar/CalendarWidget';
import LinksWidget from './links/LinksWidget';
import KpiWidget from './kpi/KpiWidget';
import MyActionWidget from './my-action/MyActionWidget';
import RecentEventsWidget from './recent-events/RecentEventsWidget';
import BudgetWidget from './budget/BudgetWidget';
import ActivityWidget from './activity/ActivityWidget';
import CloudflareWidget from './cloudflare/CloudflareWidget';
import { widgetCatalog, type WidgetCatalogItem, type WidgetId, type WidgetProps } from './catalog';

export * from './catalog';

export interface WidgetDef extends WidgetCatalogItem {
  component: ComponentType<WidgetProps>;
}

/** One per catalog widget: the type check fails on a missing or an unknown ID. */
const components: Record<WidgetId, ComponentType<WidgetProps>> = {
  calendar: CalendarWidget,
  links: LinksWidget,
  'kpi-upcoming': KpiWidget,
  'kpi-checkin': KpiWidget,
  'kpi-reflection': KpiWidget,
  'kpi-budget': KpiWidget,
  'kpi-pending': KpiWidget,
  'my-action': MyActionWidget,
  'recent-events': RecentEventsWidget,
  budget: BudgetWidget,
  activity: ActivityWidget,
  'web-analytics': CloudflareWidget,
  'traffic-security': CloudflareWidget,
  performance: CloudflareWidget,
  'workers-d1': CloudflareWidget,
  'member-signups': CloudflareWidget,
};

/** Full Home registry. Other pages import the component-free catalog instead. */
export const widgetRegistry: WidgetDef[] = widgetCatalog.map((w) => ({ ...w, component: components[w.id] }));
export const widgetDef = (id: string) => widgetRegistry.find((w) => w.id === id);
