/**
 * PersonDrawer: the one panel every people list opens: Officers, Members and
 * External Contacts at the side, Buildspace as the record pop-up (`popup`). It sits on Drawer (native modal <dialog>: focus
 * trapped, Esc and the backdrop close it, focus returns to the opener) and adds the profile
 * hero: a band in the person's colour, a large avatar, name, chips, quick actions and up to
 * three stats, then tabs (whichever the caller passes).
 *
 * The open person lives in the URL (`?person=<id>`, see usePersonParam), so a drawer can be
 * linked to, and Back / Forward close and reopen it.
 */
import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { copyText } from '../../lib/clipboard';
import { personHue } from '../../lib/colors';
import { STAGE_LABEL } from '../../lib/design';
import { fmtDate, fmtRange, STATUS_LABEL } from '../../lib/format';
import { currentParams, setParams, useSearch } from '../../lib/nav';
import type { PersonActivityItem } from '../../lib/contracts';
import { Drawer, DrawerPageButtons, DrawerViewButtons, useDrawerForm } from './Drawer';
import { Icon, type IconName } from './Icon';
import { Dash, Tabs } from './kit';
import { reducedMotion } from './motion';
import { Avatar, RowMenu, type MenuItem } from './people';
import { Notice } from './states';
import { TimezonePendingNotice } from './TimezonePendingNotice';
import './person-drawer.css';

/** The history-state key on entries usePersonParam pushed (Buildspace counts them). */
export const PERSON_MARK = 'cseedPersonDrawer';

/**
 * The person open in this page's drawer, from `?person=<id>`. `open` pushes a history entry
 * (so Back closes the drawer); `close` steps back over that entry when this page pushed it, and
 * otherwise (a deep link) just drops the parameter. `legacy` names an older detail parameter
 * (`?id=`) that is rewritten to `?person=` on load, so old links still land on the drawer.
 */
export function usePersonParam(legacy?: string) {
  const search = useSearch();
  const old = legacy ? search.get(legacy) : null;
  useEffect(() => {
    if (old && !search.get('person')) setParams({ [legacy!]: null, person: old }, { replace: true });
  }, [old]);
  const personId = search.get('person') ?? (old || null);
  const open = (id: string) => {
    if (currentParams().get('person') === id) return;
    const replace = currentParams().has('person');
    const marked = history.state?.[PERSON_MARK];
    setParams({ person: id }, { replace });
    if (!replace || marked) history.replaceState({ ...(history.state ?? {}), [PERSON_MARK]: true }, '', location.href);
  };
  const close = () => {
    if (!currentParams().has('person')) return; // Back already closed it
    if (history.state?.[PERSON_MARK]) history.back();
    else setParams({ person: null }, { replace: true });
  };
  return { personId, open, close };
}

interface PersonAction {
  label: string;
  icon?: IconName;
  href?: string;
  /** Opens in a new tab (LinkedIn, Discord). */
  external?: boolean;
  onClick?: () => void;
  /** Switches the drawer to this tab (a section's main action, e.g. Buildspace's "Log check-in"). */
  tab?: string;
  primary?: boolean;
  /** Stable hook for tests. */
  data?: string;
}

interface PersonStat {
  label: string;
  value: ComponentChildren;
}

export interface PersonTab<K extends string = string> {
  key: K;
  label: string;
  count?: number;
  render: () => ComponentChildren;
}

/** Copies text and says so for a moment (Discord ids, emails). */
export function useCopied(): [string | null, (key: string, text: string) => void] {
  const [copied, setCopied] = useState<string | null>(null);
  useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(null), 1500);
    return () => clearTimeout(t);
  }, [copied]);
  return [
    copied,
    (key, text) => {
      // Where the clipboard is blocked, the value is still shown in Overview.
      void copyText(text).then((ok) => ok && setCopied(key));
    },
  ];
}

/** A two-column definition list; empty values show a dash. */
export function PersonFacts({ facts }: { facts: [label: string, value: ComponentChildren, key?: string][] }) {
  return (
    <dl class="facts person-facts">
      {facts.map(([label, value, key]) => (
        <div key={key ?? label}>
          <dt>{label}</dt>
          <dd>{value === null || value === undefined || value === '' || value === false ? <Dash /> : value}</dd>
        </div>
      ))}
    </dl>
  );
}

/** A titled block inside a tab. */
export function PersonSection({ title, children, data }: { title: string; children: ComponentChildren; data?: string }) {
  return (
    <section class="person-sec" data-person-section={data}>
      <h3>{title}</h3>
      {children}
    </section>
  );
}

const KIND_HUE = { event: 'green', design: 'violet', purchase: 'amber' } as const;
/** The words the rest of the app uses; a status this build doesn't know keeps its own. */
const label = (words: Record<string, string>, s: string) => (words[s] ?? s.replaceAll('-', ' ').replaceAll('_', ' ')).toLowerCase();
const itemText = (i: PersonActivityItem) =>
  i.kind === 'event'
    ? `${i.status === 'hosted' ? 'Hosted' : 'Hosting'} event${i.status === 'tentative' ? ' · date not set' : ''}`
    : i.kind === 'design'
      ? `${i.role === 'designing' ? 'Designing' : 'Requested design'} · ${label(STAGE_LABEL, i.status)}`
      : `Purchase request · ${label(STATUS_LABEL, i.status)}`;

/** Recent activity as a dotted timeline of links. */
export function ActivityList({ items }: { items: PersonActivityItem[] }) {
  if (!items.length) return <p class="muted">No recent activity.</p>;
  return (
    <ul class="person-timeline" data-person-activity>
      {items.map((i) => (
        <li key={`${i.kind}-${i.id}`} data-hue={KIND_HUE[i.kind]}>
          <span class="person-timeline-dot" aria-hidden="true" />
          <span class="person-timeline-text">
            <a href={i.href}>{i.title}</a>
            <span class="muted small">{itemText(i)}</span>
          </span>
          {/* A tentative event has at "" and an inclusive range instead. */}
          {!i.at && i.tentativeFrom ? (
            <span class="muted small" data-tentative-range>
              <time dateTime={i.tentativeFrom}>{fmtRange(i.tentativeFrom, i.tentativeTo)}</time> · Tentative
            </span>
          ) : (
            <time class="muted small" dateTime={i.at}>
              {fmtDate(i.at)}
            </time>
          )}
        </li>
      ))}
    </ul>
  );
}

/**
 * The drawer's tab strip. When the tabs are wider than the drawer (Buildspace has six) they
 * scroll sideways; a fade and an arrow at each clipped edge say there is more, the arrows page
 * the strip for pointer users, and the selected tab always scrolls into view.
 */
export function DrawerTabs<K extends string>({ id, name, tabs, active, onChange }: { id: string; name: string; tabs: Omit<PersonTab<K>, 'render'>[]; active: K; onChange: (k: K) => void }) {
  const wrap = useRef<HTMLDivElement>(null);
  const [edges, setEdges] = useState({ start: false, end: false });
  const strip = () => wrap.current?.querySelector<HTMLElement>('.tabs') ?? null;
  useEffect(() => {
    const el = strip();
    if (!el) return;
    const measure = () => {
      const start = el.scrollLeft > 1;
      const end = el.scrollLeft + el.clientWidth < el.scrollWidth - 1;
      setEdges((e) => (e.start === start && e.end === end ? e : { start, end }));
    };
    measure();
    el.addEventListener('scroll', measure, { passive: true });
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(measure) : null;
    ro?.observe(el);
    return () => {
      el.removeEventListener('scroll', measure);
      ro?.disconnect();
    };
  }, [tabs.length]);
  useEffect(() => {
    const el = strip();
    const t = el?.querySelector<HTMLElement>(`[data-key="${active}"]`);
    if (!el || !t) return;
    const pad = 40; // keep clear of the fade
    if (t.offsetLeft - pad < el.scrollLeft) el.scrollLeft = Math.max(0, t.offsetLeft - pad);
    else if (t.offsetLeft + t.offsetWidth + pad > el.scrollLeft + el.clientWidth) el.scrollLeft = t.offsetLeft + t.offsetWidth + pad - el.clientWidth;
  }, [active]);
  const page = (dir: 1 | -1) => {
    const el = strip();
    if (!el) return;
    el.scrollBy({ left: dir * el.clientWidth * 0.7, behavior: reducedMotion() ? 'auto' : 'smooth' });
  };
  return (
    <div class="person-tabs" ref={wrap} data-scroll-start={edges.start || undefined} data-scroll-end={edges.end || undefined}>
      <button type="button" class="person-tabs-arrow is-start" aria-hidden="true" tabIndex={-1} hidden={!edges.start} onClick={() => page(-1)}>
        <Icon name="chevron-down" size={14} />
      </button>
      <Tabs label={`${name}: sections`} idPrefix={`${id}-t`} active={active} tabs={tabs} onChange={onChange} />
      <button type="button" class="person-tabs-arrow is-end" aria-hidden="true" tabIndex={-1} hidden={!edges.end} onClick={() => page(1)}>
        <Icon name="chevron-down" size={14} />
      </button>
    </div>
  );
}

/** Outside the tabs, so changes typed on one are still asked about from another. */
function CloseButton({ dirty, saving, disabled }: { dirty: boolean; saving: boolean; disabled: boolean }) {
  const { close } = useDrawerForm(dirty, saving);
  return (
    <button type="button" class="icon-btn person-close" aria-label="Close" disabled={disabled || saving} onClick={close}>
      <Icon name="close" />
    </button>
  );
}

export function PersonDrawer<K extends string>({
  open,
  onClose,
  id = 'person',
  personKey,
  name,
  avatarUrl,
  eyebrow,
  subtitle,
  chips,
  actions = [],
  more = [],
  stats = [],
  tabs,
  status,
  notice,
  dismissible = true,
  record = 'person',
  ownPage,
  startTab,
  compact = false,
  popup = false,
  dirty = false,
  saving = false,
  held = false,
}: {
  open: boolean;
  onClose: () => void;
  id?: string;
  /** Stable key for the person (their id): picks the colour and resets the tab on change. */
  personKey: string;
  name: string;
  avatarUrl?: string | null;
  /** Small label above the name, lowercase like the other panels': "officer", "member", "external contact". */
  eyebrow?: string;
  subtitle?: ComponentChildren;
  chips?: ComponentChildren;
  actions?: PersonAction[];
  /** Less common or destructive actions, in a "More" menu after the buttons. */
  more?: MenuItem[];
  stats?: PersonStat[];
  tabs: PersonTab<K>[];
  /** Replaces the tabs while the person loads or fails to (Loading / ErrorState). */
  status?: ComponentChildren;
  /** What an action just did, under the header: the page behind the drawer can't be seen or read out. */
  notice?: string;
  dismissible?: boolean;
  /** The query parameter naming the person, for the full page (Drawer `record`). */
  record?: string;
  /** The full page is the person's profile, not this drawer laid out as a page. */
  ownPage?: boolean;
  /** The tab to open on, instead of the first. */
  startTab?: K;
  compact?: boolean;
  /** Open as the record pop-up, in the centre or at the side (Drawer `popup`). */
  popup?: boolean;
  /** Unsaved changes on any tab: leaving asks first. While `saving`, leaving waits. */
  dirty?: boolean;
  saving?: boolean;
  /** The open tab is sending something it would lose if it went: its tabs, the actions, the subtitle's link and leaving wait. */
  held?: boolean;
}) {
  const [tab, setTab] = useState<K | null>(startTab ?? null);
  const body = useRef<HTMLDivElement>(null);
  useEffect(() => setTab(startTab ?? null), [personKey]);
  const active = tabs.find((t) => t.key === tab) ?? tabs[0];
  const change = (k: K) => {
    if (held) return;
    setTab(k);
    body.current?.scrollTo?.({ top: 0 });
  };

  return (
    <Drawer open={open} onClose={onClose} id={id} title={name} bare className={compact ? 'person-drawer person-drawer--tidy' : 'person-drawer'} dismissible={dismissible} record={record} ownPage={ownPage} popup={popup} size={popup ? 'lg' : 'md'}>
      <div class="person-scroll" ref={body} data-person={personKey}>
        <div class="person-band" data-hue={personHue(personKey)} aria-hidden="true" />
        <div class="person-tools">
          <DrawerPageButtons />
          <DrawerViewButtons />
        </div>
        <CloseButton dirty={dirty} saving={saving || held} disabled={!dismissible} />
        <header class="person-hero">
          <Avatar name={name} id={personKey} src={avatarUrl} size="xl" />
          <div class="person-id">
            {eyebrow && <span class="eyebrow">{eyebrow}</span>}
            <h2 id={`${id}-title`} tabIndex={-1}>
              {name}
            </h2>
            {subtitle && <p class="muted person-sub" inert={held}>{subtitle}</p>}
          </div>
          {chips && <div class="person-chips">{chips}</div>}
          {(actions.length > 0 || more.length > 0) && (
            <div class="person-actions" inert={held}>
              {actions.map((a) =>
                a.href ? (
                  <a
                    key={a.label}
                    class={`btn${a.primary ? ' btn--primary' : ''}`}
                    href={a.href}
                    data-person-action={a.data}
                    {...(a.external ? { target: '_blank', rel: 'noopener noreferrer' } : {})}
                  >
                    {a.icon && <Icon name={a.icon} />}
                    {a.label}
                  </a>
                ) : (
                  <button key={a.label} type="button" class={`btn${a.primary ? ' btn--primary' : ''}`} data-person-action={a.data} onClick={a.tab ? () => change(a.tab as K) : a.onClick}>
                    {a.icon && <Icon name={a.icon} />}
                    {a.label}
                  </button>
                ),
              )}
              {more.length > 0 && <RowMenu label={`More actions for ${name}`} trigger="More" triggerClass="btn" floating items={more} />}
            </div>
          )}
        </header>
        <TimezonePendingNotice />
        {notice && <div class="person-notice"><Notice tone="positive">{notice}</Notice></div>}
        {status ?? (
          <>
            {tabs.length > 1 && active && (
              <DrawerTabs id={id} name={name} tabs={tabs} active={active.key} onChange={change} />
            )}
            <div class="person-body" {...(tabs.length > 1 ? { id: `${id}-t-panel`, role: 'tabpanel', 'aria-labelledby': `${id}-t-tab-${active?.key}` } : {})}>
              {stats.length > 0 && active === tabs[0] && (
                <dl class="person-stats" data-person-stats>
                  {stats.map((s) => (
                    <div key={s.label}>
                      <dt>{s.label}</dt>
                      <dd>{s.value}</dd>
                    </div>
                  ))}
                </dl>
              )}
              {active?.render()}
            </div>
          </>
        )}
      </div>
    </Drawer>
  );
}
