import { useCallback, useState } from 'preact/hooks';
import { createPortal } from 'preact/compat';
import type { CalendarFeedItem, CalendarFeedSource } from '../../../lib/contracts';
import { dayNumber, shortDay, weekdayShort } from '../../../lib/calendar';
import { safeUrl } from '../../../lib/url';
import { syncScrollLock } from '../../components/scrollLock';
import { isDraft, safeHue, shortTime } from './CalendarChip';

export function DayHeading({ date, list, more, sources, month }: {
  date: string;
  list: CalendarFeedItem[];
  more: number;
  sources: Map<string, CalendarFeedSource>;
  month?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const showDialog = useCallback((dialog: HTMLDialogElement | null) => {
    if (!dialog) return;
    dialog.onclose = () => { setOpen(false); syncScrollLock(); };
    dialog.showModal();
    syncScrollLock();
  }, []);
  const label = weekdayShort(date) + ', ' + shortDay(date);
  const cls = month ? 'calm-dh' : 'cal-dh';
  const heading = <>{!month && <span>{weekdayShort(date)}</span>}<b>{dayNumber(date)}</b></>;
  if (!list.length || (!month && !more)) return <span class={cls} aria-hidden="true">{heading}</span>;
  return <>
    {!more && <span class="calm-dh cal-desktop-date" aria-hidden="true">{heading}</span>}
    <button type="button" class={cls + (more ? '' : ' cal-phone-date')} aria-label={`Show all ${list.length} ${list.length === 1 ? 'item' : 'items'} for ${label}`}
      aria-haspopup="dialog" onClick={() => setOpen(true)}>
      {heading}
      {month && list.slice(0, 3).map((item) => <i key={item.source + item.id} class="cal-dot" data-hue={safeHue(sources.get(item.source)?.hue)} />)}
      {more > 0 && <span class="hcal-more">+{more}</span>}
    </button>
    {open && createPortal(<dialog ref={showDialog} class="cal-day-list" aria-label={label}>
      <header><strong>{label}</strong><button type="button" class="btn btn--small" onClick={(event) => event.currentTarget.closest('dialog')?.close()}>Close</button></header>
      {list.map((item) => <a key={item.source + item.id} href={safeUrl(item.href) ?? undefined}>
        <strong>{isDraft(item) ? 'Draft: ' : item.done && 'Done · '}{item.title}</strong>
        <span>{shortTime(item.startsAt)} · {sources.get(item.source)?.label ?? item.source}</span>
      </a>)}
    </dialog>, document.body)}
  </>;
}
