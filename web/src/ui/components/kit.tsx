import type { ComponentChildren, TargetedKeyboardEvent } from 'preact';
import { createPortal } from 'preact/compat';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { categoryHue, STATUS_HUE, type Hue } from '../../lib/colors';
import type { PurchaseStatus } from '../../lib/domain';
import { pct, STATUS_LABEL, STATUS_TONE, type Tone } from '../../lib/format';
import { Icon } from './Icon';
import '../../styles/bs-table.css';

/** A status: a coloured dot plus a written label (never colour alone). `hue` overrides the tone's dot. */
export function Badge({ tone, hue, children }: { tone: Tone; hue?: Hue | null; children: ComponentChildren }) {
  return (
    <span class={`badge badge--${tone}`} data-hue={hue ?? undefined}>
      {children}
    </span>
  );
}

export function StatusBadge({ status }: { status: PurchaseStatus }) {
  return (
    <span class={`badge badge--${STATUS_TONE[status]}`} data-hue={STATUS_HUE[status] ?? undefined} data-status={status}>
      {STATUS_LABEL[status]}
    </span>
  );
}

/** Budget category: its fixed hue as a dot beside the name. */
export function CategoryDot({ code }: { code: string }) {
  return <span class="cat-dot" data-hue={categoryHue(code)} aria-hidden="true" />;
}

const NUMBER = /-?[\d,]*\.?\d+/;
/** Format `v` like the number inside `template`: same prefix/suffix, decimals and grouping. */
function formatLike(template: string, match: string, v: number) {
  const decimals = (match.split('.')[1] ?? '').length;
  return template.replace(match, v.toLocaleString('en-US', { minimumFractionDigits: decimals, maximumFractionDigits: decimals, useGrouping: match.includes(',') }));
}

/**
 * A figure that renders its final text (first paint, no-JS, reduced motion) and counts up from 0
 * only while the Home entrance runs (an `.is-entering` ancestor): rAF, ease-out cubic, 480ms,
 * starting with its tile's stagger. Tabular numbers keep the width steady.
 */
export function CountUp({ value }: { value: string | number }) {
  const ref = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    const text = el?.firstChild;
    if (!el || !(text instanceof Text) || !el.closest('.is-entering')) return;
    const final = String(value);
    const match = NUMBER.exec(final)?.[0];
    if (!match) return;
    const target = Number(match.replace(/,/g, ''));
    if (!Number.isFinite(target) || target === 0) return;
    const tile = el.closest<HTMLElement>('.blk');
    const index = tile ? Number(getComputedStyle(tile).getPropertyValue('--i')) || 0 : 0;
    const start = performance.now() + Math.min(index, 10) * 40 + 40;
    // Preact owns the text node; only its data changes, and it ends on the final text.
    text.data = formatLike(final, match, 0);
    let frame = requestAnimationFrame(function step(now) {
      const k = Math.min(1, Math.max(0, (now - start) / 480));
      text.data = k >= 1 ? final : formatLike(final, match, target * (1 - Math.pow(1 - k, 3)));
      if (k < 1) frame = requestAnimationFrame(step);
    });
    return () => { cancelAnimationFrame(frame); text.data = final; };
  }, []);
  return <span ref={ref} class="count-up">{value}</span>;
}

/** A tiny trend line (decorative: the tile's text carries the numbers). `width`/`height` let a
 *  widget scale it to the space it has; the stroke and end dot stay the same size. */
export function Sparkline({ values, hue, width = 96, height = 28 }: { values: (number | null)[]; hue: Hue; width?: number; height?: number }) {
  const pts = values.filter((v): v is number => v !== null && Number.isFinite(v));
  if (pts.length < 2) return null;
  const W = Math.max(24, Math.round(width));
  const H = Math.max(16, Math.round(height));
  const lo = Math.min(...pts);
  const hi = Math.max(...pts);
  const span = hi - lo || 1;
  const xy = pts.map((v, i) => [(i / (pts.length - 1)) * (W - 6) + 3, H - 4 - ((v - lo) / span) * (H - 8)] as const);
  const d = xy.map(([x, y], i) => `${i ? 'L' : 'M'}${x.toFixed(1)},${y.toFixed(1)}`).join('');
  const [lx, ly] = xy[xy.length - 1]!;
  return (
    <svg class="sparkline" data-hue={hue} viewBox={`0 0 ${W} ${H}`} width={W} height={H} aria-hidden="true" focusable="false">
      <path d={d} class="sparkline-line" pathLength={1} />
      <circle cx={lx} cy={ly} r={2.5} class="sparkline-dot" />
    </svg>
  );
}

/** A horizontal progress bar for a share (0..1+), coloured by its hue. */
export function Progress({ value, hue, label }: { value: number | null; hue: Hue; label: string }) {
  const v = value === null ? 0 : Math.max(0, Math.min(value, 1));
  return (
    <span class="progress" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={value === null ? undefined : Math.round(value * 100)} aria-valuetext={value === null ? 'no budget' : pct(value)}>
      <span class="progress-fill" data-hue={hue} style={{ width: `${v * 100}%` }} />
    </span>
  );
}

/** A thin rate meter: 0..1 (values above 1 are drawn full and toned negative). */
export function Meter({ value, label, tone = 'info', max = 1, hue }: { value: number | null; label: string; tone?: Tone; max?: number; hue?: Hue }) {
  const v = value === null ? 0 : Math.max(0, Math.min(value / max, 1));
  return (
    <span class="meter" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={value === null ? undefined : Math.round(value * 100)} aria-valuetext={value === null ? 'no data' : pct(value)}>
      <span class={`meter-fill meter-fill--${tone}`} data-hue={hue} style={{ width: `${v * 100}%` }} />
    </span>
  );
}

export interface Column<T> {
  key: string;
  label: ComponentChildren;
  render: (row: T) => ComponentChildren;
  /** Right-aligned mono figures. */
  num?: boolean;
  /** Shown as the card title on phones (first such column). */
  primary?: boolean;
  /** Hide on phones. */
  hideOnPhone?: boolean;
  /** Hide on tablets and phones (Buildspace-style tables only). */
  hideOnTablet?: boolean;
  /** Plain-text label for the phone card (defaults to label when it is a string). */
  cardLabel?: string;
  /** Compact tables: the column's share of the width (`27%`), or its width (`96px`). */
  width?: string;
  /** Compact tables: the full text, for a cell that may be cut short. */
  title?: (row: T) => string | undefined;
  /** Compact tables: leave the column out when the table is narrower than this. */
  hideUnder?: 620 | 760 | 1000;
  /** Compact tables on phones: under the row's name, or at its right (a figure above a status). */
  phone?: 'figure' | 'status';
  sortDirection?: 'ascending' | 'descending' | 'none';
}

/** The widest a compact table's column gets, and the width of table its shares are written for (a 1440 screen). */
const COL_MAX = 480;
const COL_REF = 1112;

/**
 * The widths of a table's columns, as CSS that always adds up to the table. Columns in px keep them; the
 * rest share what is left by weight, each up to COL_MAX, and what one can't take goes to the others.
 * `--room` is the width per unit of weight: the largest of "the k heaviest are full, the others share the
 * rest". Once those are all full the columns in px grow too, also up to COL_MAX: `--grow` is how many
 * times. There is one of each for every set of columns `hideUnder` leaves (tidy.css picks it). Room that
 * no column can take stays empty after the last one, so the rows still end at the edge of the page.
 */
export function columnWidths(columns: Pick<Column<unknown>, 'width' | 'hideUnder'>[]) {
  type C = (typeof columns)[number];
  const px = (c: C) => (c.width?.endsWith('px') ? parseFloat(c.width) : 0);
  const sum = (ns: number[]) => ns.reduce((a, b) => a + b, 0);
  const share = (c: C) => (c.width?.endsWith('%') ? (parseFloat(c.width) / 100) * COL_REF : 0);
  const open = columns.filter((c) => !c.width).length;
  const rest = Math.max(COL_REF - sum(columns.map(px)) - sum(columns.map(share)), 80 * open) / (open || 1);
  const weight = (c: C) => Math.round(px(c) ? 0 : share(c) || rest);
  const room = (shown: C[]) => {
    const fixed = sum(shown.map(px)) + 1; // a pixel to spare for rounding
    const weights = shown.map(weight).filter(Boolean).sort((a, b) => b - a);
    return `max(${weights.map((_, k) => `(100cqi - ${fixed + k * COL_MAX}px) / ${sum(weights.slice(k))}`).join(', ') || '0px'})`;
  };
  const grow = (shown: C[]) => `(100cqi - ${shown.filter(weight).length * COL_MAX + 1}px) / ${sum(shown.map(px)) || 1}`;
  const under = (n: number) => columns.filter((c) => !c.hideUnder || c.hideUnder < n);
  return {
    table: {
      '--room-all': room(columns), '--room-1000': room(under(1000)), '--room-760': room(under(760)), '--room-620': room(under(620)),
      '--grow-all': grow(columns), '--grow-1000': grow(under(1000)), '--grow-760': grow(under(760)), '--grow-620': grow(under(620)),
    },
    column: (c: C) => (px(c) ? `clamp(${px(c)}px, ${px(c)} * var(--grow), ${COL_MAX}px)` : `min(${COL_MAX}px, ${weight(c)} * var(--room))`),
  };
}

/**
 * The box of a Buildspace-style table. It scrolls sideways only when the table is wider than it
 * (`data-scrolls`): a box that scrolls would keep the headings from staying at the top of the window.
 */
export function TableBox({ label, region = true, children }: { label: string; region?: boolean; children: ComponentChildren }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const box = ref.current!;
    const table = box.firstElementChild as HTMLElement;
    const fit = () => box.toggleAttribute('data-scrolls', table.offsetWidth > box.clientWidth + 1);
    const seen = new ResizeObserver(fit);
    seen.observe(box);
    seen.observe(table);
    return () => seen.disconnect();
  }, []);
  return (
    <div ref={ref} class="table-wrap bs-wrap" tabIndex={0} role={region ? 'region' : undefined} aria-label={label}>
      {children}
    </div>
  );
}

/**
 * Hairline table on tablet/desktop; under 640px each row becomes a stacked card where
 * cells show their column label (data-label).
 *
 * `compact` is the Tidy table (spec.md § Tidy): 38px rows of one line each, columns with fixed
 * shares of the width. On phones a row is two lines: the name over `phoneLine`, and at the
 * right the columns marked `phone`. `compact="people"` is the same table with 48px rows, for
 * lists of people.
 */
export function DataTable<T>({
  rows,
  columns,
  rowKey,
  caption,
  foot,
  dense,
  showCaption,
  wide,
  bs,
  compact,
  phoneLine,
  onOpen,
  groups,
  rowData,
}: {
  rows: T[];
  columns: Column<T>[];
  rowKey: (row: T) => string;
  caption?: string;
  foot?: ComponentChildren;
  dense?: boolean;
  /** Show the caption as a heading (statements with several tables). */
  showCaption?: boolean;
  /** Many columns: use stacked cards below desktop width, not only on phones. */
  wide?: boolean;
  /** Buildspace-style table (bs-table.css) instead of the hairline one. */
  bs?: boolean;
  compact?: boolean | 'people';
  /** Compact tables: the muted line under the name on phones. */
  phoneLine?: (row: T) => ComponentChildren;
  /** Compact tables: a click anywhere on a row (its links and buttons keep their own). */
  onOpen?: (row: T) => void;
  /** Compact tables can share one set of columns across collapsible groups. */
  groups?: { id: string; label: string; rows: T[]; empty?: ComponentChildren }[];
  rowData?: (row: T) => Record<string, string>;
}) {
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  if (compact) {
    const widths = columnWidths(columns);
    const cell = (c: Column<T>) =>
      [c.num ? 'num' : '', c.hideUnder ? `tt-under-${c.hideUnder}` : '', c.primary ? 'tt-name' : c.phone ? `tt-phone-${c.phone}` : 'tt-wide'].filter(Boolean).join(' ') || undefined;
    const renderRows = (items: T[]) => items.map((row) => (
      <tr
        key={rowKey(row)}
        {...rowData?.(row)}
        onClick={onOpen && ((e) => {
          if ((e.target as Element).closest('a, button, input, select, label, summary') || e.defaultPrevented || getSelection()?.toString()) return;
          onOpen(row);
        })}
      >
        {columns.map((c) => (
          <td key={c.key} class={cell(c)} title={c.title?.(row)}>
            {c.render(row)}
            {c.primary && phoneLine && <span class="tt-line">{phoneLine(row)}</span>}
          </td>
        ))}
      </tr>
    ));
    return (
      <div class="tt-wrap">
        <table class={`tt${compact === 'people' ? ' tt--people' : ''}${onOpen ? ' tt--opens' : ''}`} style={widths.table}>
          {caption && <caption class="visually-hidden">{caption}</caption>}
          <thead>
            <tr>
              {columns.map((c) => (
                <th key={c.key} scope="col" aria-sort={c.sortDirection} class={cell(c)} style={{ width: widths.column(c) }}>
                  {c.label}
                </th>
              ))}
            </tr>
          </thead>
          {groups ? groups.map((group) => {
            const open = !collapsed[group.id];
            return (
              <tbody key={group.id} data-section={group.id}>
                <tr class="tt-group">
                  <th scope="rowgroup">
                    <button type="button" aria-expanded={open} onClick={() => setCollapsed((previous) => ({ ...previous, [group.id]: open }))}>
                      <Icon name="chevron-down" size={14} />
                      {group.label} <span class="tab-count">{group.rows.length}</span>
                    </button>
                  </th>
                  {columns.slice(1).map((c) => <td key={c.key} class={cell(c)} />)}
                </tr>
                {open && (group.rows.length ? renderRows(group.rows) : group.empty && (
                  // It spans the columns that always show. The others keep a cell each, or a hidden one would still take up room.
                  <tr class="tt-group-empty"><td colSpan={columns.filter((c) => !c.hideUnder).length}>{group.empty}</td>{columns.filter((c) => c.hideUnder).map((c) => <td key={c.key} class={cell(c)} />)}</tr>
                ))}
              </tbody>
            );
          }) : <tbody class="motion-list">{renderRows(rows)}</tbody>}
        </table>
      </div>
    );
  }
  const table = (
      <table class={bs ? 'bs-table' : `dt${dense ? ' dt--dense' : ''}${wide ? ' dt--wide' : ''}`}>
        {caption && <caption class={showCaption ? 'dt-caption' : 'visually-hidden'}>{caption}</caption>}
        <thead>
          <tr>
            {columns.map((c) => (
              <th key={c.key} scope="col" class={[c.num ? 'num' : '', bs && c.hideOnTablet ? 'bs-hide-tablet' : ''].filter(Boolean).join(' ') || undefined}>
                {c.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody class={bs ? 'motion-list' : undefined}>
          {rows.map((row) => (
            <tr key={rowKey(row)}>
              {columns.map((c) => (
                <td
                  key={c.key}
                  class={[c.num ? 'num' : '', c.primary ? 'dt-primary' : '', c.hideOnPhone ? (bs ? 'bs-hide-phone' : 'dt-hide-phone') : '', bs && c.hideOnTablet ? 'bs-hide-tablet' : ''].filter(Boolean).join(' ') || undefined}
                  data-label={c.cardLabel ?? (typeof c.label === 'string' ? c.label : '')}
                >
                  {c.render(row)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
        {foot && <tfoot>{foot}</tfoot>}
      </table>
  );
  return bs ? <TableBox label={caption ?? 'Table'}>{table}</TableBox> : <div class="table-wrap">{table}</div>;
}

/** Accessible tabs (roving tabindex, arrow keys). Panels are rendered by the caller. */
export function Tabs<K extends string>({
  tabs,
  active,
  onChange,
  label,
  idPrefix,
}: {
  tabs: { key: K; label: ComponentChildren; count?: number }[];
  active: K;
  onChange: (k: K) => void;
  label: string;
  idPrefix: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const bar = useRef<HTMLSpanElement>(null);
  // The underline is one element that slides (transform only) to the selected tab.
  useLayoutEffect(() => {
    const place = () => {
      const t = ref.current?.querySelector<HTMLElement>(`[data-key="${active}"]`);
      if (!t || !bar.current) return;
      bar.current.style.transform = `translateX(${t.offsetLeft}px) scaleX(${t.offsetWidth})`;
      bar.current.dataset.ready = '';
    };
    place();
    addEventListener('resize', place);
    // Tabs drawn before their dialog opens measure 0 wide: place again once they have a size.
    const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(place);
    if (ref.current) ro?.observe(ref.current);
    return () => {
      removeEventListener('resize', place);
      ro?.disconnect();
    };
    // Counts that arrive later (the Buildspace Programs tab draws before the register loads)
    // change the tabs' widths, so they re-place the underline too.
  }, [active, tabs.length, tabs.map((t) => t.count ?? '').join()]);
  const onKey = (e: TargetedKeyboardEvent<HTMLButtonElement>) => {
    const i = tabs.findIndex((t) => t.key === active);
    let next = -1;
    if (e.key === 'ArrowRight') next = (i + 1) % tabs.length;
    else if (e.key === 'ArrowLeft') next = (i - 1 + tabs.length) % tabs.length;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = tabs.length - 1;
    if (next < 0) return;
    e.preventDefault();
    onChange(tabs[next]!.key);
    requestAnimationFrame(() => ref.current?.querySelector<HTMLButtonElement>(`[data-key="${tabs[next]!.key}"]`)?.focus());
  };
  return (
    <div class="tabs" role="tablist" aria-label={label} ref={ref}>
      {tabs.map((t) => (
        <button
          type="button"
          role="tab"
          key={t.key}
          data-key={t.key}
          id={`${idPrefix}-tab-${t.key}`}
          aria-controls={`${idPrefix}-panel`}
          aria-selected={t.key === active}
          tabIndex={t.key === active ? 0 : -1}
          class="tab"
          onClick={() => onChange(t.key)}
          onKeyDown={onKey}
        >
          {t.label}
          {t.count !== undefined && <span class="tab-count">{t.count}</span>}
        </button>
      ))}
      <span class="tab-indicator" ref={bar} aria-hidden="true" />
    </div>
  );
}

export function Field({
  id,
  label,
  hint,
  error,
  children,
  optional,
  wide,
}: {
  id: string;
  label: ComponentChildren;
  hint?: ComponentChildren;
  error?: string;
  children: ComponentChildren;
  optional?: boolean;
  wide?: boolean;
}) {
  return (
    <div class={`field${error ? ' field--error' : ''}${wide ? ' field--wide' : ''}`}>
      <label class="field-label" for={id}>
        {label}
        {optional && <span class="field-optional"> (optional)</span>}
      </label>
      {children}
      {hint && !error && (
        <p class="field-hint" id={`${id}-hint`}>
          {hint}
        </p>
      )}
      {error && (
        <p class="field-error" id={`${id}-error`}>
          {error}
        </p>
      )}
    </div>
  );
}

/** aria-describedby / aria-invalid for an input inside <Field>. */
export const describe = (id: string, error?: string, hint?: boolean) => ({
  id,
  'aria-invalid': error ? true : undefined,
  'aria-describedby': error ? `${id}-error` : hint ? `${id}-hint` : undefined,
});

/** `level` 3: a section nested under another heading, such as a Settings section. */
export function Section({ title, children, actions, id, level = 2 }: { title: ComponentChildren; children: ComponentChildren; actions?: ComponentChildren; id?: string; level?: 2 | 3 }) {
  const Heading = level === 3 ? 'h3' : 'h2';
  return (
    <section class="section" aria-labelledby={id}>
      <div class="section-head">
        <Heading id={id}>{title}</Heading>
        {actions && <div class="section-actions">{actions}</div>}
      </div>
      {children}
    </section>
  );
}

/**
 * Buttons that depend on who is signed in, put in the page's header (AppLayout draws it and its title
 * with the page). Without that header, as when a test mounts the island alone, they stay in place.
 */
export function PageActions({ children }: { children: ComponentChildren }) {
  const slot = typeof document === 'undefined' ? null : document.getElementById('page-actions');
  return slot ? createPortal(children, slot) : <div class="page-actions">{children}</div>;
}
