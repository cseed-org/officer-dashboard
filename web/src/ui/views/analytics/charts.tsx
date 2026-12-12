/**
 * The charts of People > Analytics, drawn by hand like the others (components/charts.tsx). Every
 * mark is a link to the people it counts, with one Tab stop for a chart and the arrow keys between
 * its marks; the same words show in a tooltip on hover and focus. A table with the same numbers
 * folds out under each.
 */
import type { ComponentChildren, TargetedKeyboardEvent } from 'preact';
import { useId, useState } from 'preact/hooks';
import type { Hue } from '../../../lib/colors';
import { useWidth } from '../../components/charts';

/** Left and right, Home and End move between a chart's marks; Tab goes past it. */
function useMarks(count: number, start: number) {
  const [at, setAt] = useState<number | null>(null);
  const stop = Math.min(at ?? start, count - 1);
  const onKeyDown = (e: TargetedKeyboardEvent<HTMLElement>) => {
    const marks = [...e.currentTarget.querySelectorAll<HTMLElement>('[data-mark]')];
    const i = marks.indexOf(document.activeElement as HTMLElement);
    const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: marks.length - 1 }[e.key];
    if (i < 0 || next === undefined) return;
    e.preventDefault();
    marks[Math.max(0, Math.min(marks.length - 1, next))]?.focus();
  };
  return { onKeyDown, mark: (i: number) => ({ 'data-mark': '', tabIndex: i === stop ? 0 : -1, onFocus: () => setAt(i) }) };
}

/** A mark: a link to its people, or only its words when it counts nobody. */
function Mark({ href, label, children, ...rest }: { href: string | null; label: string; class: string; children: ComponentChildren; [k: string]: unknown }) {
  return href ? (
    <a href={href} aria-label={`${label}. Show the people.`} {...rest}>
      {children}
    </a>
  ) : (
    <span role="img" aria-label={label} {...rest}>
      {children}
    </span>
  );
}

const Tip = ({ title, children, side }: { title: string; children: ComponentChildren; side: 'start' | 'mid' | 'end' }) => (
  <span class="ana-tip" data-side={side} aria-hidden="true">
    <b>{title}</b>
    <span>{children}</span>
  </span>
);
const sideOf = (i: number, n: number) => (n > 2 && i < n / 3 ? 'start' : n > 2 && i >= (n * 2) / 3 ? 'end' : 'mid');

export interface ColumnMark {
  key: string;
  /** Under the column. */
  label: string;
  /** In full, for the tooltip and screen readers. */
  title: string;
  /** Over the column. */
  text: string;
  /** In words: "96 members, 46 attendees". */
  detail: string;
  parts: { hue: Hue; value: number }[];
  href: string | null;
  /** The current term. */
  on?: boolean;
}

/** Columns from one zero line, stacked when they have several parts. Of many, only some have a label. */
export function Columns({ marks, label, max: top, low }: { marks: ColumnMark[]; label: string; max?: number; low?: boolean }) {
  const total = (m: ColumnMark) => m.parts.reduce((s, p) => s + p.value, 0);
  const max = top ?? Math.max(1, ...marks.map(total));
  const chosen = marks.findIndex((m) => m.on);
  const keys = useMarks(marks.length, chosen < 0 ? marks.length - 1 : chosen);
  const every = Math.ceil(marks.length / 6);
  return (
    <div class={`ana-cols${low ? ' ana-cols--low' : ''}${marks.length > 12 ? ' is-dense' : ''}`} role="group" aria-label={`${label}. Arrow keys move between the columns.`} onKeyDown={keys.onKeyDown}>
      {marks.map((m, i) => (
        <Mark key={m.key} class={`ana-col${m.on ? ' is-on' : ''}`} href={m.href} label={`${m.title}: ${m.detail}`} {...keys.mark(i)}>
          <span class="ana-col-plot" aria-hidden="true">
            <span class="ana-col-text">{m.text}</span>
            {total(m) > 0 && (
              <span class="ana-col-bar" style={{ height: `calc((100% - 22px) * ${(total(m) / max).toFixed(4)})` }}>
                {m.parts.filter((p) => p.value > 0).map((p) => <span key={p.hue} data-hue={p.hue} style={{ flexGrow: (p.value / total(m)) * 100 }} />)}
              </span>
            )}
          </span>
          <span class="ana-col-label" aria-hidden="true">{(marks.length - 1 - i) % every === 0 && <span>{m.label}</span>}</span>
          <Tip title={m.title} side={sideOf(i, marks.length)}>{m.detail}</Tip>
        </Mark>
      ))}
    </div>
  );
}

export interface Point {
  key: string;
  label: string;
  title: string;
  detail: string;
  /** One for each series; null where it is not known, and the line breaks there. */
  values: (number | null)[];
  href: string | null;
  on?: boolean;
}
export interface Series {
  hue: Hue | 'ink';
  /** A second line must not be told apart by its colour alone. */
  dashed?: boolean;
}

/** Lines over time, or only dots (`dots`), on one axis that starts at zero. `line` is a dashed reference, named in the legend. */
export function Points({ points, series, max, format, label, line, dots, height = 168 }: { points: Point[]; series: Series[]; max: number; format: (v: number) => string; label: string; line?: { value: number }; dots?: boolean; height?: number }) {
  const [fig, W] = useWidth(520);
  const pad = { l: 40, r: 10, t: 18, b: 24 };
  const slot = (W - pad.l - pad.r) / Math.max(1, points.length);
  const x = (i: number) => pad.l + slot * (i + 0.5);
  const y = (v: number) => pad.t + (1 - v / max) * (height - pad.t - pad.b);
  const keys = useMarks(points.length, points.length - 1);
  const value = (i: number, s: number) => points[i]?.values[s] ?? null;
  const path = (s: number) =>
    points.map((_, i) => {
      const v = value(i, s);
      return v === null ? '' : `${value(i - 1, s) === null ? 'M' : 'L'}${x(i).toFixed(1)},${y(v).toFixed(1)}`;
    }).join('');
  // Every label while they fit, else the first, the middle and the last.
  const last = points.length - 1;
  const every = slot >= 44;
  const shown = (i: number) => every || i === 0 || i === last || (W > 480 && i === Math.floor(last / 2));
  return (
    <div class="ana-points" ref={fig as never} role="group" aria-label={`${label}. Arrow keys move between the points.`} onKeyDown={keys.onKeyDown}>
      <svg viewBox={`0 0 ${W} ${height}`} height={height} aria-hidden="true" focusable="false">
        {[0, max / 2, max].map((t) => (
          <g key={t}>
            <line x1={pad.l} x2={W - pad.r} y1={y(t)} y2={y(t)} class="chart-grid" />
            <text x={pad.l - 8} y={y(t)} class="chart-axis" text-anchor="end" dominant-baseline="middle">
              {format(t)}
            </text>
          </g>
        ))}
        {points.map((p, i) => shown(i) && (
          <text key={p.key} x={every ? x(i) : i === 0 ? pad.l : i === last ? W - pad.r : x(i)} y={height - 6} class={`chart-axis${p.on && !dots ? ' is-on' : ''}`} text-anchor={every || (i > 0 && i < last) ? 'middle' : i === 0 ? 'start' : 'end'}>
            {p.label}
          </text>
        ))}
        {line && (
          <g>
            <line x1={pad.l} x2={W - pad.r} y1={y(line.value)} y2={y(line.value)} class="ana-ref" />
            <text x={pad.l - 8} y={y(line.value)} class="chart-axis is-on" text-anchor="end" dominant-baseline="middle">
              {format(line.value)}
            </text>
          </g>
        )}
        {series.map((s, n) => (
          <g key={n} class="ana-series" data-hue={s.hue}>
            {!dots && <path d={path(n)} class={`ana-line${s.dashed ? ' is-dashed' : ''}`} />}
            {points.map((p, i) => {
              const v = value(i, n);
              return v !== null && <circle key={p.key} cx={x(i)} cy={y(v)} r={dots ? 5 : 4} class="ana-dot" />;
            })}
          </g>
        ))}
      </svg>
      {points.map((p, i) => (
        <Mark key={p.key} class="ana-hit" href={p.href} label={`${p.title}: ${p.detail}`} style={{ left: `${((pad.l + slot * i) / W) * 100}%`, width: `${(slot / W) * 100}%`, bottom: `${pad.b}px` }} {...keys.mark(i)}>
          <Tip title={p.title} side={sideOf(i, points.length)}>{p.detail}</Tip>
        </Mark>
      ))}
    </div>
  );
}

export function Legend({ items }: { items: { name: string; hue: Hue | 'ink'; shape?: 'dashed' | 'ref' | 'line' }[] }) {
  return (
    <ul class="ana-legend">
      {items.map((i) => (
        <li key={i.name}>
          <span class={`ana-key${i.shape ? ` ana-key--${i.shape}` : ''}`} data-hue={i.hue} aria-hidden="true" />
          {i.name}
        </li>
      ))}
    </ul>
  );
}

/** One view: what it is, how it is counted, the chart, and its table folded away. */
export function Card({ title, note, legend, aside, table, wide, children }: { title: string; note?: ComponentChildren; legend?: ComponentChildren; aside?: ComponentChildren; table?: ComponentChildren; wide?: boolean; children: ComponentChildren }) {
  const id = useId();
  return (
    <section class={`ana-card${wide ? ' ana-card--wide' : ''}`} aria-labelledby={id}>
      <header class="ana-card-head">
        <h2 class="tidy-h" id={id}>{title}</h2>
        {legend}
        {aside && <span class="ana-aside">{aside}</span>}
      </header>
      {note && <p class="tidy-note">{note}</p>}
      {children}
      {table && (
        <details class="ana-behind">
          <summary>
            Table<span class="visually-hidden">: {title}</span>
          </summary>
          <div class="ana-scroll" tabIndex={0} role="region" aria-label={`${title}, as a table`}>{table}</div>
        </details>
      )}
    </section>
  );
}

/** The numbers behind a chart. The first column names the row. */
export function Figures({ caption, head, rows }: { caption: string; head: string[]; rows: { key: string; on?: boolean; cells: ComponentChildren[] }[] }) {
  return (
    <table class="ana-table">
      <caption class="visually-hidden">{caption}</caption>
      <thead>
        <tr>{head.map((h) => <th key={h} scope="col">{h}</th>)}</tr>
      </thead>
      <tbody>
        {rows.map((r) => (
          <tr key={r.key} class={r.on ? 'is-on' : undefined}>
            {r.cells.map((c, i) => (i ? <td key={i}>{c}</td> : <th key={i} scope="row">{c}</th>))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** A number that opens its people; there is nobody to open at 0. `text` shows instead of the number. */
export const Num = ({ n, href, text }: { n: number; href: string; text?: string }) => (n ? <a class="ana-num" href={href}>{text ?? n}</a> : <>{text ?? 0}</>);

/** A single term has nothing to be compared with: its figure stands in for the chart. */
export function OneTerm({ items, longer }: { items: { href: string; text: string; label: string }[]; longer: boolean }) {
  return (
    <div class="ana-one">
      {items.map((i) => (
        <p class="ana-figure" key={i.label}>
          <a class="ana-num" href={i.href}>{i.text}</a>
          <span>{i.label}</span>
        </p>
      ))}
      <p class="tidy-note">{longer ? 'Lengthen the period to compare terms.' : 'There is no earlier term to compare with.'}</p>
    </div>
  );
}
