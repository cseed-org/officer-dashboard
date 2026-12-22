import type { ComponentChildren } from 'preact';
import { useEffect, useRef } from 'preact/hooks';
import type { OrgCalendar, OrgCalendarKey } from '../../../lib/contracts';
import { CAL_KEYS, OVERLAYS, hueColor, type OverlayKey, type Toggles } from '../../../lib/orgcal';
import { Icon } from '../../components/Icon';
import { MiniMonth } from './MiniMonth';

/**
 * The calendar's left panel, a floating card: the mini month, "My meetings only", the calendars and the dashboard
 * overlays with their colours, and the Google sync line. It folds to a thin icon rail (like the
 * main navigation's rail) that keeps one colour circle per calendar, so what shows can still change. On
 * a phone the same panel opens as a bottom sheet.
 */
export function CalendarPanel({
  month,
  inView,
  onPick,
  toggles,
  flip,
  calOf,
  folded,
  onFold,
  sheet,
  onSheet,
  sync,
}: {
  month: string;
  inView: (date: string) => boolean;
  onPick: (date: string) => void;
  toggles: Toggles;
  flip: (k: keyof Toggles) => void;
  calOf: (k: OrgCalendarKey) => OrgCalendar;
  folded: boolean;
  onFold: (folded: boolean) => void;
  /** Phone: the panel is open as a sheet. */
  sheet: boolean;
  onSheet: (open: boolean) => void;
  /** The sync line, when Google needs attention; `tone` colours the rail's dot. */
  sync: { node: ComponentChildren; text: string } | null;
}) {
  const body = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!sheet) return;
    const panel = body.current;
    requestAnimationFrame(() => {
      if (!panel?.contains(document.activeElement)) panel?.querySelector<HTMLElement>('[data-panel-title]')?.focus();
    });
    const key = (e: KeyboardEvent) => e.key === 'Escape' && onSheet(false);
    document.addEventListener('keydown', key);
    return () => {
      document.removeEventListener('keydown', key);
      const at = document.activeElement;
      if (at === document.body || panel?.contains(at)) document.querySelector<HTMLElement>('.oc-sheet-btn')?.focus();
    };
  }, [sheet]);
  return (
    <aside class="oc-panel" id="orgcal-panel" aria-label="Calendars" data-folded={folded ? 'true' : undefined} data-sheet={sheet ? 'true' : undefined}>
      <div class="oc-rail" aria-hidden={folded ? undefined : 'true'}>
        <button type="button" class="oc-rb" aria-label="Show the calendar panel" title="Show the panel" aria-expanded="false" aria-controls="orgcal-panel-body" onClick={() => onFold(false)} data-panel-toggle>
          <Icon name="panelLeft" size={18} />
        </button>
        <button type="button" class="oc-rb" aria-label="Pick a date" title="Pick a date" onClick={() => onFold(false)}>
          <Icon name="calendar" size={18} />
        </button>
        <span class="oc-rail-sep" aria-hidden="true" />
        <button type="button" class="oc-rb" aria-label="My meetings only" title="My meetings only" aria-pressed={toggles.mine} onClick={() => flip('mine')} data-rail-mine>
          <Icon name="user" size={18} />
        </button>
        {CAL_KEYS.map((k) => {
          const c = calOf(k);
          return (
            <button
              type="button"
              class="oc-rb oc-rb-cal"
              key={k}
              style={{ '--hue': `var(--c-${c.hue})` }}
              aria-label={`Show ${c.name}`}
              title={c.name}
              aria-pressed={toggles[k]}
              data-rail-cal={k}
              onClick={() => flip(k)}
            >
              <i class="oc-rdot" aria-hidden="true" />
            </button>
          );
        })}
        {sync && <i class="oc-rail-sync" role="img" aria-label={sync.text} title={sync.text} />}
      </div>

      <div class="oc-sheet-scrim" onClick={() => onSheet(false)} aria-hidden="true" />
      <div class="oc-panel-body" id="orgcal-panel-body" ref={body} role={sheet ? 'dialog' : undefined} aria-labelledby={sheet ? 'orgcal-panel-title' : undefined}>
        <div class="oc-panel-top">
          <h2 class="oc-panel-title" id="orgcal-panel-title" tabIndex={-1} data-panel-title>
            Calendars
          </h2>
          <button type="button" class="oc-ibtn oc-panel-fold" aria-label="Collapse the calendar panel" title="Collapse the panel" aria-expanded="true" aria-controls="orgcal-panel-body" onClick={() => onFold(true)} data-panel-toggle>
            <Icon name="panelLeft" size={16} />
          </button>
          <button type="button" class="oc-ibtn oc-panel-close" aria-label="Close" onClick={() => onSheet(false)}>
            <Icon name="close" size={16} />
          </button>
        </div>
        <MiniMonth month={month} inView={inView} onPick={onPick} />
        <label class="oc-mine" data-mine>
          <span class="oc-mine-t">
            <Icon name="user" size={15} />
            My meetings only
          </span>
          <input type="checkbox" role="switch" class="oc-switch" checked={toggles.mine} onChange={() => flip('mine')} />
        </label>
        <fieldset class="oc-tgs">
          <legend class="oc-pnl-label">Calendars</legend>
          {CAL_KEYS.map((k) => {
            const c = calOf(k);
            return (
              <label class="oc-tg orgcal-toggle" key={k} style={{ '--hue': `var(--c-${c.hue})` }} data-cal={k}>
                <input type="checkbox" class="oc-sw" checked={toggles[k]} onChange={() => flip(k)} />
                <i class="oc-ck" aria-hidden="true" />
                <span class="oc-tg-n">{c.name}</span>
                {c.locked && (
                  <span class="oc-tg-lock" title="Read-only here: changes come from the Events page and Buildspace programs">
                    <Icon name="lock" size={13} label="Read-only" />
                  </span>
                )}
              </label>
            );
          })}
        </fieldset>
        <fieldset class="oc-tgs">
          <legend class="oc-pnl-label">Dashboard overlays</legend>
          {OVERLAYS.map((o) => (
            <label class="oc-tg orgcal-toggle" key={o.key} style={{ '--hue': hueColor(o.hue) }} data-overlay={o.key}>
              <input type="checkbox" class="oc-sw oc-sw--overlay" checked={toggles[o.key as OverlayKey]} onChange={() => flip(o.key as OverlayKey)} />
              <i class="oc-ck" aria-hidden="true" />
              <span class="oc-tg-n">{o.label}</span>
            </label>
          ))}
          <p class="oc-pnl-note">Shown here only, never sent to Google.</p>
        </fieldset>
        {sync && <div class="oc-pnl-foot">{sync.node}</div>}
      </div>
    </aside>
  );
}
