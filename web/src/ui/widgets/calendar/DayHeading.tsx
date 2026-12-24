import { useCallback, useState } from 'preact/hooks';
import { createPortal } from 'preact/compat';
import type { CalendarFeedSource } from '../../../lib/contracts';
import { dayNumber, shortDay, weekdayShort } from '../../../lib/calendar';
import { safeUrl } from '../../../lib/url';
import { Icon } from '../../components/Icon';
import { chipTitle, safeHue, shortTime } from './CalendarChip';
import { countItems, type HomeItem } from './items';

export function DayHeading({ date, list, more, sources, month }: {
  date: string;
  list: HomeItem[];
  more: number;
  sources: Map<string, CalendarFeedSource>;
  month?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const showDialog = useCallback((dialog: HTMLDialogElement | null) => {
    if (!dialog) return;
    dialog.onclose = () => setOpen(false);
    dialog.showModal();
  }, []);
  const count = countItems(list);
  const label = weekdayShort(date) + ', ' + shortDay(date);
  const cls = month ? 'calm-dh' : 'cal-dh';
  const heading = <>{!month && <span>{weekdayShort(date)}</span>}<b>{dayNumber(date)}</b></>;
  if (!list.length || (!month && !more)) return <span class={cls} aria-hidden="true">{heading}</span>;
  return <>
    {!more && <span class="calm-dh cal-desktop-date" aria-hidden="true">{heading}</span>}
    <button type="button" class={cls + (more ? '' : ' cal-phone-date')} aria-label={`Show all ${count} ${count === 1 ? 'item' : 'items'} for ${label}`}
      aria-haspopup="dialog" onClick={() => setOpen(true)}>
      {heading}
      {month && list.slice(0, 3).map((item) => <i key={item.source + item.id} class="cal-dot" data-hue={safeHue(sources.get(item.source)?.hue)} />)}
      {more > 0 && <span class="hcal-more">+{more}</span>}
    </button>
    {open && createPortal(<dialog ref={showDialog} class="cal-day-list" aria-label={label}>
      <header><strong>{label}</strong><button type="button" class="icon-btn" aria-label="Close" onClick={(event) => event.currentTarget.closest('dialog')?.close()}><Icon name="close" /></button></header>
      {list.flatMap((item) => item.group ?? [item]).map((item) => <a key={item.source + item.id} href={safeUrl(item.href) ?? undefined}>
        <strong>{chipTitle(item)}</strong>
        <span>{shortTime(item.startsAt)} · {sources.get(item.source)?.label ?? item.source}</span>
      </a>)}
    </dialog>, document.body)}
  </>;
}
