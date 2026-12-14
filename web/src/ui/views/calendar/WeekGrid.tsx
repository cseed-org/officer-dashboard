import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { dayNumber, minuteRange, pacificParts, pacificToday, timeRange, weekDays, weekdayShort, weekLabel } from '../../../lib/calendar';
import { effectiveTimezone } from '../../../lib/timezone';
import { zoneAbbr, zoneName } from '../../../lib/orgcal';
import { cascade, clipSpan, daySlot, entryDays, hueStyle, isSpan, overlapLanes, startsOn, weekOpensAt, type CalEntry, type TimedSlot } from '../../components/calendar/layout';
import { Icon } from '../../components/Icon';

/** 13 → "1 PM". */
export const hourLabel = (h: number) => `${h % 12 === 0 ? 12 : h % 12} ${h < 12 || h === 24 ? 'AM' : 'PM'}`;
const pad = (n: number) => String(n).padStart(2, '0');
export const clockParam = (min: number) => `${pad(Math.floor(min / 60))}:${pad(min % 60)}`;

/** The draft block a new meeting shows while its card is open: a day and [start, end) minutes. */
export type DraftSlot = { date: string; start: number; end: number };

export const entryMods = (e: CalEntry) => `${e.draft ? ' is-draft' : ''}${e.tentative ? ' is-tentative' : ''}${e.overlay ? ' is-overlay' : ''}${e.locked ? ' is-locked' : ''}${e.deadline ? ' is-deadline' : ''}`;

/** The item's mark before its title: the calendar's dot, or a flag for a deadline. */
export function Mark({ entry }: { entry: CalEntry }) {
  return entry.deadline ? (
    <span class="oc-flag" aria-hidden="true">
      <Icon name="flag" size={11} stroke={2.25} />
    </span>
  ) : (
    <i class="oc-dot" aria-hidden="true" />
  );
}

/**
 * Week (Ink and Paper): hairline hours, centred day headers, an all-day band, and timed blocks.
 * The grid covers the whole day and scrolls inside its pane under the sticky headers; it opens on
 * the now line, or the week's earliest start (8 AM at the latest). Overlapping blocks cascade:
 * each later one sits a step to the right and on top, with a page-coloured edge, so every title
 * stays readable. Click a slot for an hour-long draft, or drag down a column for any length
 * (30-minute steps). Phones show three days at a time and scroll sideways beside the hours.
 */
export function WeekGrid({
  monday,
  entries,
  onOpen,
  onCreate,
  draft,
  selected,
  day,
  home = 0,
}: {
  monday: string;
  entries: CalEntry[];
  onOpen: (e: CalEntry) => void;
  onCreate: (date: string, start: number, end: number) => void;
  draft: DraftSlot | null;
  /** The entry whose card is open (outlined). */
  selected: string | null;
  /** The day to open on where the pane is narrower than the week (phones show three days). */
  day: string;
  /** Bumped by Today: scroll back to the now line even when the week stays the same. */
  home?: number;
}) {
  const today = pacificToday();
  const days = weekDays(monday);
  const timed = new Map<string, CalEntry[]>();
  for (const e of entries) {
    if (isSpan(e)) continue;
    for (const d of entryDays(e)) timed.set(d, [...(timed.get(d) ?? []), e]);
  }
  for (const list of timed.values()) list.sort((a, b) => Date.parse(a.startsAt!) - Date.parse(b.startsAt!) || Date.parse(b.endsAt ?? b.startsAt!) - Date.parse(a.endsAt ?? a.startsAt!));
  const spans = entries
    .filter(isSpan)
    .map((e) => ({ e, clip: clipSpan(e.from!, e.to ?? e.from!, monday) }))
    .filter((x): x is { e: CalEntry; clip: { start: number; len: number } } => !!x.clip)
    .sort((a, b) => a.clip.start - b.clip.start || b.clip.len - a.clip.len || a.e.title.localeCompare(b.e.title));
  const band = overlapLanes(spans.map((x) => x.clip));

  const inWeek = days.flatMap((d) => (timed.get(d) ?? []).filter((e) => startsOn(e, d)));
  const first = 0;
  const last = 24;
  const rows = (last - first) * 2;
  const tz = effectiveTimezone();

  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 60_000);
    return () => clearInterval(t);
  }, []);
  const nowParts = pacificParts(new Date(now));
  const nowRow = (nowParts.minutes - first * 60) / 30;

  // Drag to create: a mouse or pen press on an empty part of a column, then 30-minute steps.
  const [drag, setDrag] = useState<{ date: string; a: number; b: number } | null>(null);
  const dragged = useRef(false);
  const rowAt = (col: HTMLElement, y: number) => {
    const r = col.getBoundingClientRect();
    return Math.max(0, Math.min(rows - 1, Math.floor(((y - r.top) / r.height) * rows)));
  };
  const scroller = useRef<HTMLDivElement>(null);
  const head = () => scroller.current?.querySelector<HTMLElement>('.oc-wk-head')?.offsetHeight ?? 0;
  // Open on the now line in today's week, else the earliest start (8 AM at the latest); Today
  // comes back here. Until the person scrolls, the place holds while the pane and the headers
  // settle (the all-day row arrives with the overlays).
  const opening = useRef<{ minute: number; at: number } | null>(null);
  const place = () => {
    const el = scroller.current;
    const col = el?.querySelector<HTMLElement>('.oc-col');
    const to = opening.current;
    if (!el || !col || !to) return;
    const half = col.offsetHeight / rows;
    const y = (to.minute / 30) * half;
    el.scrollTop = Math.max(0, to.at ? y - (el.clientHeight - head()) * to.at : y - half);
  };
  const release = () => {
    opening.current = null;
  };
  const starts = inWeek.map((e) => pacificParts(e.startsAt!).minutes);
  useLayoutEffect(() => {
    opening.current = weekOpensAt(days, today, pacificParts(new Date()).minutes, starts);
    place();
  }, [monday, home]);
  // Overlay items arrive after the meetings: while the opening still holds, take them into account.
  useLayoutEffect(() => {
    if (!opening.current) return;
    opening.current = weekOpensAt(days, today, pacificParts(new Date()).minutes, starts);
    place();
  }, [starts.join()]);
  // Twelve hours share the height the page gives the week (half-hours at least 22px); the rest
  // of the day scrolls.
  const [slot, setSlot] = useState(24);
  useEffect(() => {
    const el = scroller.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const fit = () => {
      setSlot(Math.max(22, Math.floor(((el.clientHeight - head() - 1) / 24) * 10) / 10));
      place();
    };
    const ro = new ResizeObserver(fit);
    ro.observe(el);
    fit();
    return () => ro.disconnect();
  }, [spans.length]);
  useLayoutEffect(place, [slot, spans.length]);
  // Phones: all-day titles follow the sideways scroll (--sx), so a range begun earlier keeps its name.
  const follow = () => {
    const el = scroller.current;
    const x = `${el?.scrollLeft ?? 0}px`;
    if (el && el.style.getPropertyValue('--sx') !== x) el.style.setProperty('--sx', x);
  };
  useLayoutEffect(() => {
    const el = scroller.current;
    const col = el?.querySelector<HTMLElement>(`.oc-col[data-date="${day}"]`);
    const gutter = el?.querySelector<HTMLElement>('.oc-wk-gut');
    if (!el || !col || !gutter || el.scrollWidth <= el.clientWidth) return;
    el.scrollLeft += col.getBoundingClientRect().left - gutter.getBoundingClientRect().right;
    follow();
  }, [monday, day, home]);

  const live = drag ? { date: drag.date, start: first * 60 + Math.min(drag.a, drag.b) * 30, end: first * 60 + (Math.max(drag.a, drag.b) + 1) * 30 } : draft;

  return (
    <section class="oc-wk" aria-label={`Week of ${weekLabel(monday)}`} style={{ '--rows': rows, '--slot': `${slot}px` } as Record<string, string | number>}>
      <div class="oc-wk-scroll" ref={scroller} tabIndex={0} role="region" aria-label="Hours, midnight to midnight" onScroll={follow} onWheel={release} onTouchStart={release} onKeyDown={release} onPointerDown={release}>
        <div class="oc-wk-head">
          <div class="oc-wk-corner" aria-hidden="true" title={zoneName(tz)} data-zone>
            {zoneAbbr(tz)}
          </div>
          {days.map((d) => (
            <div class={`oc-dh${d === today ? ' is-today' : ''}${weekdayShort(d).startsWith('S') ? ' is-weekend' : ''}`} key={d} aria-current={d === today ? 'date' : undefined}>
              <span class="oc-dh-dow">{weekdayShort(d)}</span>
              <span class="oc-dh-n">{dayNumber(d)}</span>
            </div>
          ))}
          {spans.length > 0 && (
            <>
              <div class="oc-wk-adl">All day</div>
              <div class="oc-wk-ad">
                {spans.map(({ e, clip }, i) => (
                  <button
                    type="button"
                    class={`oc-ad${entryMods(e)}${selected === e.id ? ' is-selected' : ''}`}
                    style={{ ...hueStyle(e.hue), gridColumn: `${clip.start + 1} / span ${clip.len}`, gridRow: band[i]!.lane + 1, '--col': clip.start } as Record<string, string | number>}
                    key={e.id}
                    data-cal-event={e.id}
                    data-tentative-range={e.tentative || undefined}
                    data-locked={e.locked || undefined}
                    onClick={() => onOpen(e)}
                  >
                    <span class="oc-ad-t">
                      <Mark entry={e} />
                      {e.tentative && <span class="oc-tag">Tentative · </span>}
                      {e.title}
                      {e.deadline && <span class="visually-hidden"> · Due</span>}
                      {e.locked && <span class="visually-hidden"> (read-only)</span>}
                    </span>
                  </button>
                ))}
              </div>
            </>
          )}
        </div>
        <div class="oc-wk-body">
          <div class="oc-wk-gut" aria-hidden="true">
            {Array.from({ length: last - first - 1 }, (_, i) => (
              <span class="oc-hr" style={{ '--at': (i + 1) * 2 } as Record<string, number>} key={i}>
                {hourLabel(first + i + 1)}
              </span>
            ))}
          </div>
          {days.map((d) => {
            const slots: TimedSlot[] = [];
            for (const e of timed.get(d) ?? []) {
              const s = daySlot(e, d, first, last);
              if (s) slots.push({ entry: e, ...s });
            }
            const layers = cascade(slots);
            return (
              <div
                class={`oc-col${d === today ? ' is-today' : ''}`}
                key={d}
                data-date={d}
                onPointerDown={(ev) => {
                  if (ev.button !== 0 || ev.pointerType === 'touch' || (ev.target as Element).closest('button')) return;
                  const col = ev.currentTarget as HTMLElement;
                  const r = rowAt(col, ev.clientY);
                  dragged.current = false;
                  setDrag({ date: d, a: r, b: r });
                  col.setPointerCapture?.(ev.pointerId);
                  ev.preventDefault();
                }}
                onPointerMove={(ev) => {
                  if (!drag || drag.date !== d) return;
                  const r = rowAt(ev.currentTarget as HTMLElement, ev.clientY);
                  if (r !== drag.b) {
                    dragged.current = true;
                    setDrag({ ...drag, b: r });
                  }
                }}
                onPointerUp={() => {
                  if (!drag || drag.date !== d) return;
                  const a = Math.min(drag.a, drag.b);
                  const b = Math.max(drag.a, drag.b);
                  setDrag(null);
                  // A plain click is an hour; a drag is what was swept.
                  onCreate(d, first * 60 + a * 30, dragged.current ? first * 60 + (b + 1) * 30 : first * 60 + a * 30 + 60);
                }}
                onPointerCancel={() => setDrag(null)}
                onClick={(ev) => {
                  // Touch has no drag: a tap starts an hour-long draft.
                  if ((ev.target as Element).closest('button') || (ev as unknown as PointerEvent).pointerType !== 'touch') return;
                  const r = rowAt(ev.currentTarget as HTMLElement, ev.clientY);
                  onCreate(d, first * 60 + r * 30, first * 60 + r * 30 + 60);
                }}
              >
                {slots.map((s, i) => {
                  const layer = layers[i]!;
                  // Short, or covered by the next layer within half an hour: one line. Covered
                  // within an hour: the title keeps one line so the time still shows.
                  const short = s.len <= 1 || layer.room <= 1;
                  const covered = !short && layer.room <= 2 && layer.room < s.len;
                  return (
                    <button
                      type="button"
                      class={`oc-ev${entryMods(s.entry)}${short ? ' is-short' : s.len <= 2 ? ' is-hour' : ''}${covered ? ' is-covered' : ''}${selected === s.entry.id ? ' is-selected' : ''}`}
                      style={{ ...hueStyle(s.entry.hue), '--start': s.start, '--len': s.len, '--layer': Math.min(layer.depth, 4), '--z': layer.z } as Record<string, string | number>}
                      key={s.entry.id}
                      data-cal-event={s.entry.id}
                      data-layer={layer.depth > 0 ? layer.depth : undefined}
                      data-locked={s.entry.locked || undefined}
                      onClick={() => onOpen(s.entry)}
                    >
                      <span class="oc-ev-t">
                        <Mark entry={s.entry} />
                        {s.entry.title}
                        {s.entry.note ?? ''}
                        {s.entry.locked && <span class="visually-hidden"> (read-only)</span>}
                      </span>
                      <span class="oc-ev-m">
                        {timeRange(s.entry.startsAt!, s.entry.endsAt)}
                        {s.entry.location && s.len > 2 && <span class="oc-ev-loc"> · {s.entry.location}</span>}
                      </span>
                    </button>
                  );
                })}
                {live && live.date === d && live.end > first * 60 && live.start < last * 60 && (
                  <div
                    class="oc-draft"
                    data-draft
                    style={{ '--start': Math.max(0, (live.start - first * 60) / 30), '--len': Math.max(1, (Math.min(live.end, last * 60) - Math.max(live.start, first * 60)) / 30) } as Record<string, number>}
                    aria-hidden="true"
                  >
                    <span class="oc-ev-t">New meeting</span>
                    <span class="oc-ev-m">
                      {minuteRange(live.start, live.end)}
                    </span>
                  </div>
                )}
                {d === nowParts.date && nowRow >= 0 && nowRow <= rows && <div class="oc-now" style={{ '--now': nowRow } as Record<string, number>} aria-hidden="true" />}
              </div>
            );
          })}
        </div>
      </div>
    </section>
  );
}
