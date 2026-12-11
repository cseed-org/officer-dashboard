import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';

/**
 * Week / Month / Agenda as one rounded pill, like the folded main navigation: a grey track and
 * a raised indicator that slides to the chosen view. The indicator is placed before the first
 * paint and only animates after that, so the page never opens mid-slide; base.css turns the
 * slide off under prefers-reduced-motion.
 */
export function ViewSwitch<V extends string>({ views, value, labels, onPick }: { views: readonly V[]; value: V; labels: Record<V, string>; onPick: (v: V) => void }) {
  const track = useRef<HTMLDivElement>(null);
  const [ind, setInd] = useState<{ x: number; w: number } | null>(null);
  const [ready, setReady] = useState(false);
  useLayoutEffect(() => {
    const el = track.current;
    if (!el) return;
    const measure = () => {
      const b = el.querySelector<HTMLElement>('[aria-pressed="true"]');
      if (b) setInd((p) => (p && p.x === b.offsetLeft && p.w === b.offsetWidth ? p : { x: b.offsetLeft, w: b.offsetWidth }));
    };
    measure();
    // Fonts arriving or the toolbar wrapping move the buttons: follow them.
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [value]);
  useEffect(() => {
    if (!ind || ready) return;
    const f = requestAnimationFrame(() => setReady(true));
    return () => cancelAnimationFrame(f);
  }, [ind, ready]);
  return (
    <div class="oc-tabs" role="group" aria-label="Calendar view" ref={track} data-ready={ready || undefined}>
      {ind && <span class="oc-tabs-ind" style={{ '--x': `${ind.x}px`, '--w': `${ind.w}px` }} aria-hidden="true" />}
      {views.map((v) => (
        <button type="button" class="oc-tab" key={v} aria-pressed={value === v} onClick={() => onPick(v)}>
          {labels[v]}
        </button>
      ))}
    </div>
  );
}
