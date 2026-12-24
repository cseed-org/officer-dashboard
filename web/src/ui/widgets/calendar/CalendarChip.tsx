import { safeUrl } from "../../../lib/url";
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { createPortal } from 'preact/compat';
import type { CalendarFeedItem, CalendarFeedSource } from '../../../lib/contracts';
import type { HomeItem } from './items';
import { pacificParts, shortDay, timeRange } from '../../../lib/calendar';
import { Icon } from '../../components/Icon';

const HUES = ['blue', 'amber', 'teal', 'coral', 'violet', 'green'];
export const safeHue = (hue?: string) => (HUES.includes(hue ?? '') ? hue! : 'teal');
const SOURCE_ICONS = ['pen', 'user', 'check', 'wallet'] as const;
const sourceIcon = (source?: CalendarFeedSource) => SOURCE_ICONS.find((icon) => icon === source?.icon) ?? 'calendar';

/** A club event that isn't published: shown as a draft, and left out of counts. */
export const isDraft = (item: CalendarFeedItem) => item.source === 'events' && item.type === 'draft';

export const chipTitle = (item: CalendarFeedItem) => (isDraft(item) ? `Draft: ${item.title}` : item.done ? `Done · ${item.title}` : item.title);

/** "6:30p", "12p", or "All day". */
export function shortTime(iso: string | null) {
  if (!iso) return 'All day';
  const minutes = pacificParts(iso).minutes;
  const hour = Math.floor(minutes / 60);
  return `${hour % 12 || 12}${minutes % 60 ? ':' + String(minutes % 60).padStart(2, '0') : ''}${hour < 12 ? 'a' : 'p'}`;
}

/**
 * One calendar item as a chip that opens its own item. Hover or focus shows a details card
 * (portalled, fixed) so the chip never needs a menu or button.
 */
export function CalendarChip({ item, source, index, twoLine }: { item: HomeItem; source?: CalendarFeedSource; index: number; twoLine?: boolean }) {
  const [position, setPosition] = useState<{ top: number; left: number } | null>(null);
  const wrapper = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLAnchorElement>(null);
  const card = useRef<HTMLDivElement>(null);
  const id = useId();
  const openedAt = useRef({ top: 0, left: 0 });
  const closeTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const title = chipTitle(item);
  const hue = safeHue(source?.hue);
  const cancelClose = () => { if (closeTimer.current) clearTimeout(closeTimer.current); };
  useEffect(() => () => cancelClose(), []);
  const contains = (node: Node | null) => !!node && (!!wrapper.current?.contains(node) || !!card.current?.contains(node));
  const leave = () => { cancelClose(); closeTimer.current = setTimeout(() => { if (!contains(document.activeElement)) setPosition(null); }, 180); };
  const blur = (event: FocusEvent) => { if (!contains(event.relatedTarget as Node | null)) setPosition(null); };
  const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') { event.preventDefault(); cancelClose(); trigger.current?.focus(); setPosition(null); } };
  const open = () => {
    // Edit mode makes the body inert; no details card while arranging.
    if (trigger.current?.closest('.is-editing')) return;
    cancelClose();
    const rect = trigger.current?.getBoundingClientRect();
    if (!rect) return;
    openedAt.current = rect;
    const width = Math.min(280, window.innerWidth - 24);
    const height = item.group ? 270 : 190;
    const top = rect.bottom + height + 10 > window.innerHeight ? Math.max(12, rect.top - height) : rect.bottom + 5;
    setPosition({ top, left: Math.max(12, Math.min(rect.left, window.innerWidth - width - 12)) });
  };
  // A layout effect: a passive one runs after the paint and misses a resize just before it.
  useLayoutEffect(() => {
    if (!position) return;
    const close = () => setPosition(null);
    // Only a scroll that moves the chip: focusing it can scroll the page first, and the list inside the card scrolls too.
    // Up to 4px doesn't count: a widget lifts by 2px under the pointer, and the card opens 5px from its chip.
    const scrolled = (event: Event) => {
      if (card.current?.contains(event.target as Node | null)) return;
      const now = trigger.current?.getBoundingClientRect();
      if (!now || Math.abs(now.top - openedAt.current.top) > 4 || Math.abs(now.left - openedAt.current.left) > 4) close();
    };
    window.addEventListener('scroll', scrolled, true);
    window.addEventListener('resize', close);
    return () => { window.removeEventListener('scroll', scrolled, true); window.removeEventListener('resize', close); };
  }, [!!position]);
  return <div ref={wrapper} class="cal-chip-wrap" onMouseEnter={open} onMouseLeave={leave} onFocusIn={open} onFocusOut={blur}
    onKeyDown={(e) => {
      if (e.key === 'Tab' && !e.shiftKey && position && e.target === trigger.current) { e.preventDefault(); card.current?.querySelector<HTMLAnchorElement>('a')?.focus(); }
      else escape(e);
    }}>
    <a ref={trigger} href={safeUrl(item.href) ?? undefined} class={`cal-chip${twoLine ? ' cal-chip--2' : ''}`} data-hue={hue} style={{ '--c': index }} aria-describedby={position ? id : undefined}>
      <time dateTime={item.startsAt ?? item.date}>{shortTime(item.startsAt)}</time>
      <span>{title}</span>
    </a>
    {position && createPortal(<div ref={card} id={id} class="cw-item-popover" data-hue={hue} onMouseEnter={cancelClose} onMouseLeave={leave} onFocusIn={cancelClose} onFocusOut={blur} onKeyDown={(e) => {
      const links = card.current?.querySelectorAll('a');
      if (e.key === 'Tab' && e.shiftKey && e.target === links?.[0]) { e.preventDefault(); trigger.current?.focus(); }
      else if (e.key === 'Tab' && !e.shiftKey && e.target === links?.[links.length - 1]) {
        const stops = [...document.querySelectorAll<HTMLElement>('a[href],button:not(:disabled),summary,select,input,[tabindex="0"]')].filter((el) => el.getClientRects().length && !card.current?.contains(el));
        const next = stops[stops.indexOf(trigger.current!) + 1];
        if (next) { e.preventDefault(); next.focus(); setPosition(null); }
      } else escape(e);
    }}
    style={{ top: `${position.top}px`, left: `${position.left}px` }} role="group" aria-label={`${title} details`}>
      <strong>{title}</strong>
      <span>{item.startsAt ? timeRange(item.startsAt, item.endsAt) : 'All day'} · {shortDay(item.date)}</span>
      {item.group ? <ul class="cw-popover-group">{item.group.map((each) => <li key={each.id}><a href={safeUrl(each.href) ?? undefined}>{chipTitle(each)}</a></li>)}</ul>
        : <span>{item.location || (item.startsAt || item.type === 'meeting' ? 'Location not set' : 'Deadline')}</span>}
      {item.detail && <span class="cw-popover-detail">{item.detail}</span>}
      <span class="cw-popover-source"><Icon name={sourceIcon(source)} size={13} />{source?.label ?? item.source}</span>
      <a href={safeUrl(item.href) ?? undefined}>{item.group ? 'Open in Calendar' : 'Open details'}</a>
      {safeUrl(item.lumaUrl) && <a href={safeUrl(item.lumaUrl)!} target="_blank" rel="noopener noreferrer">Open in Luma <Icon name="external" size={12} /><span class="visually-hidden"> (opens in a new tab)</span></a>}
    </div>, document.body)}
  </div>;
}
