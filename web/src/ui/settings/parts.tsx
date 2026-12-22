import type { ComponentChildren } from 'preact';
import { useEffect, useId, useState } from 'preact/hooks';
import { Hn } from '../components/Hn';
import { Icon } from '../components/Icon';
import { copyText } from '../views/buildspace/launchpad';

/** One setting: its name and a muted line on the left, its control on the right. */
export function SettingRow({ title, sub, children, ...rest }: { title: ComponentChildren; sub?: ComponentChildren; children?: ComponentChildren; [attr: `data-${string}`]: unknown }) {
  return (
    <div class="sr" {...rest}>
      <div class="sr-t">
        <b>{title}</b>
        {sub && <span>{sub}</span>}
      </div>
      {children && <div class="sr-c">{children}</div>}
    </div>
  );
}

/** A heading inside a panel, with a status or a control at its right. */
export function PanelHeading({ id, children, aside }: { id?: string; children: ComponentChildren; aside?: ComponentChildren }) {
  return (
    <div class="sh">
      <h3 id={id}>{children}</h3>
      {aside}
    </div>
  );
}

/** A line of code to copy: an address, a command. `what` finishes the button's name ("Copy the URL"). */
export function CopyLine({ text, what, ...rest }: { text: string; what: string; [attr: `data-${string}`]: unknown }) {
  const [state, setState] = useState<'' | 'copied' | 'failed'>('');
  const copy = async () => {
    if (!(await copyText(text))) return setState('failed');
    setState('copied');
    setTimeout(() => setState(''), 1600);
  };
  return (
    <div class="scode">
      <code {...rest}>{text}</code>
      <span class="scode-said" role="status">
        {state === 'copied' ? 'Copied' : state === 'failed' ? 'Select it to copy' : ''}
      </span>
      <button type="button" class="icon-btn" aria-label={`Copy the ${what}`} title="Copy" onClick={copy}>
        <Icon name={state === 'copied' ? 'check' : 'copy'} size={16} />
      </button>
    </div>
  );
}

/**
 * A closed section of a panel, its state at the right of its name ("5 of 6 on", a badge). The
 * look is Fold's (tidy.css); this one also takes a line under the name, the row's data and an
 * old address's id, and can start open. Closed, its contents keep what was typed.
 */
export function SettingFold({ id, title, sub, aside, level = 4, start = false, openOn, children, ...rest }: {
  id?: string;
  title: ComponentChildren;
  sub?: ComponentChildren;
  aside?: ComponentChildren;
  /** Its heading's level: 4 under a heading of the panel, 3 straight under the panel's title. */
  level?: 3 | 4;
  start?: boolean;
  /** Opens it whenever this changes to something true: a form or a message appeared inside. */
  openOn?: unknown;
  children: ComponentChildren;
  [attr: `data-${string}`]: unknown;
}) {
  const [open, setOpen] = useState(start);
  const body = useId();
  useEffect(() => {
    if (openOn) setOpen(true);
  }, [openOn]);
  return (
    <section class={`fold${open ? ' is-open' : ''}`} id={id} {...rest}>
      <Hn level={level} class="fold-head">
        <button type="button" class="fold-btn" aria-expanded={open} aria-controls={body} onClick={() => setOpen(!open)}>
          <Icon name="chevronRight" size={14} />
          <span class="fold-name">
            <span class="fold-title">{title}</span>
            {sub && <span class="fold-sub">{sub}</span>}
          </span>
          {aside && <span class="fold-summary">{aside}</span>}
        </button>
      </Hn>
      <div class="fold-wrap" id={body} inert={!open}>
        <div class="fold-body">
          <div class="fold-content">{children}</div>
        </div>
      </div>
    </section>
  );
}
