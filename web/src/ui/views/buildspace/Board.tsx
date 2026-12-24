import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";
import { BUILDSPACE_STAGES } from "../../../core/constants";
import type { BuildspaceProject } from "../../../lib/contracts";

/** Projects by stage. The lanes reach the bottom of the window, however few cards they hold. */
export function StageBoard({ projects, card }: { projects: BuildspaceProject[]; card: (p: BuildspaceProject) => ComponentChildren }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const place = () => el.style.setProperty("--bs-board-top", `${Math.round(el.getBoundingClientRect().top + scrollY)}px`);
    place();
    // What is above the board can change height (a notice, a toolbar that wraps).
    const ro = new ResizeObserver(place);
    ro.observe(document.body);
    addEventListener("resize", place);
    return () => {
      ro.disconnect();
      removeEventListener("resize", place);
    };
  }, []);
  return (
    <div class="bs-board" ref={ref}>
      {BUILDSPACE_STAGES.map((s) => {
        const here = projects.filter((p) => p.stage === s);
        return (
          <section class="bs-lane motion-list" key={s}>
            <h3>
              {s}
              <span>{here.length}</span>
            </h3>
            {here.map((p) => card(p))}
            {!here.length && <p class="bs-muted">Nothing here yet.</p>}
          </section>
        );
      })}
    </div>
  );
}
