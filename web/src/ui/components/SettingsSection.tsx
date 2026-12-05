import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { settingsSection, settingsTarget } from '../../lib/settingsSections';

/**
 * One collapsible Settings section. A `#fragment` naming the section, or anything inside it,
 * opens it and scrolls there. Its body mounts the first time it opens, so a visit to Settings
 * does not load every panel. The region is named by the title alone, not the summary. `pinned`
 * keeps it open with no toggle: while organization setup is unfinished the owner sees only
 * Advanced (SettingsPage), so closing it would leave an empty page.
 */
export function SettingsSection({ id, title, summary, attention, badges, pinned = false, children }: {
  id: string; title: string; summary: string; attention?: string; pinned?: boolean; children: ComponentChildren;
  /** Count pills after the title (Advanced: what needs attention, install steps to do). */
  badges?: ComponentChildren;
}) {
  const [target, setTarget] = useState(settingsTarget);
  const [expanded, setExpanded] = useState(() => settingsSection(target) === id);
  const open = pinned || expanded;
  // Once mounted, the body stays mounted when the section closes, keeping unsaved input.
  const opened = useRef(false);
  opened.current ||= open;
  useEffect(() => {
    const navigate = () => {
      const next = settingsTarget();
      setTarget(next);
      // Open the section a link points into; leave the others as the person left them, so a
      // link never hides a section they are editing in.
      if (settingsSection(next) === id) setExpanded(true);
    };
    window.addEventListener('hashchange', navigate);
    window.addEventListener('cseed:locationchange', navigate);
    return () => {
      window.removeEventListener('hashchange', navigate);
      window.removeEventListener('cseed:locationchange', navigate);
    };
  }, [id]);
  useEffect(() => {
    if (!open || settingsSection(target) !== id) return;
    const heading = document.getElementById(id);
    const anchor = document.getElementById(target);
    (anchor ?? heading)?.scrollIntoView({ block: 'start' });
    const panel = document.getElementById(id + '-panel');
    if (!panel || (!anchor && target === id)) return;
    // The target may arrive after the status requests (integration tables), and panels above
    // it load their own data and grow after it is scrolled to (Advanced's Drive, calendar and
    // sign-in list): keep it in view while the section settles, until the person scrolls or
    // three seconds after it appears.
    let timer: ReturnType<typeof setTimeout> | undefined;
    const follow = () => {
      const el = document.getElementById(target);
      if (!el) return;
      el.scrollIntoView({ block: 'start' });
      timer ??= setTimeout(stop, 3000);
    };
    const resized = new ResizeObserver(follow);
    const added = new MutationObserver(follow);
    resized.observe(panel);
    added.observe(panel, { childList: true, subtree: true });
    const events = ['wheel', 'touchstart', 'keydown', 'pointerdown'] as const;
    const stop = () => {
      resized.disconnect();
      added.disconnect();
      for (const name of events) window.removeEventListener(name, stop);
    };
    for (const name of events) window.addEventListener(name, stop, { passive: true });
    if (anchor) timer = setTimeout(stop, 3000);
    return () => {
      clearTimeout(timer);
      stop();
    };
  }, [open, target, id]);
  const label = <>
    <span class="settings-title-row"><span id={id + '-title'}>{title}</span>{badges}</span>
    <span class="settings-summary">{summary}</span>
    {attention && <span class="badge badge--attention">{attention}</span>}
  </>;
  return <section class="settings-section" aria-labelledby={id + '-title'}>
    <h2 id={id}>
      {pinned ? <span class="settings-toggle settings-toggle--pinned">{label}</span> :
        <button type="button" class="settings-toggle" aria-expanded={open} aria-controls={id + '-panel'} onClick={() => {
          setExpanded(!open);
          if (open && settingsSection(target) === id) {
            history.replaceState(history.state, '', location.pathname + location.search);
            setTarget('');
          }
        }}>
          {label}
        </button>}
    </h2>
    <div id={id + '-panel'} class="settings-content" hidden={!open}>{opened.current && children}</div>
  </section>;
}
