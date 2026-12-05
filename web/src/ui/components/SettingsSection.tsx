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
export function SettingsSection({ id, title, summary, attention, pinned = false, children }: {
  id: string; title: string; summary: string; attention?: string; pinned?: boolean; children: ComponentChildren;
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
    if (anchor || !panel) return;
    // Integration tables and their anchors arrive after the status requests.
    const observer = new MutationObserver(() => {
      const row = document.getElementById(target);
      if (row) {
        row.scrollIntoView({ block: 'start' });
        observer.disconnect();
      }
    });
    observer.observe(panel, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [open, target, id]);
  const label = <>
    <span id={id + '-title'}>{title}</span>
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
