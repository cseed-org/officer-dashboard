import type { ComponentChildren, Ref } from 'preact';

/**
 * The ledger shell shared by organization setup and officer onboarding (web/design/spec.md,
 * "Setup ledger"): a top bar, then one centred column holding the stepper, the step's
 * heading block, its sections and the footer actions.
 */

export interface StepItem {
  key: string;
  name: string;
}

/**
 * The stepper: an ordered list of named steps. The current step carries
 * `aria-current="step"`; a step already reached is a button that goes to it. Each step's
 * state is written under its name (Complete, Current, In progress, Not started), so it
 * never depends on colour.
 */
export function Stepper({
  steps,
  current,
  reached,
  label,
  onGo,
  canGo,
  disabled,
}: {
  steps: StepItem[];
  /** Index of the step shown. */
  current: number;
  /** Index of the furthest step reached. */
  reached: number;
  /** Names the flow, for example "Organization setup". */
  label: string;
  onGo?: (index: number) => void;
  /** Whether a reached step can be opened (defaults to every reached step). */
  canGo?: (index: number) => boolean;
  disabled?: boolean;
}) {
  return (
    <nav aria-label={`${label} steps`}>
      <ol class="onb-progress steps-h" style={`--steps:${steps.length}`} aria-label={`${label}, step ${current + 1} of ${steps.length}`} data-stepper>
        {steps.map((s, i) => {
          const isCurrent = i === current;
          const done = i < reached && !isCurrent;
          const state = isCurrent ? 'Current' : i < reached ? 'Complete' : i === reached ? 'In progress' : 'Not started';
          const open = !isCurrent && i <= reached && !!onGo && (canGo ? canGo(i) : true);
          const inner = (
            <>
              <span class="step-n" aria-hidden="true">
                {done ? '✓' : i + 1}
              </span>
              <span class="step-t">
                <span class="step-name">{s.name}</span>
                <span class="step-state">{state}</span>
              </span>
            </>
          );
          return (
            <li key={s.key} class={`${done ? 'is-done' : ''}${i <= reached ? ' is-reached' : ''}`.trim() || undefined} aria-current={isCurrent ? 'step' : undefined} data-step-item={s.key} data-step-state={state}>
              {open ? (
                <button type="button" class="step-item" onClick={() => onGo!(i)} disabled={disabled} aria-label={`Step ${i + 1}, ${s.name}: ${state}. Go to this step.`}>
                  {inner}
                </button>
              ) : (
                <span class="step-item">
                  <span class="visually-hidden">Step {i + 1}, </span>
                  {inner}
                </span>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

/** The step's heading block: "Step N of M", the heading (focused on navigation), what the step is for, and what is required. */
export function StepHead({
  index,
  total,
  title,
  lede,
  required,
  titleRef,
}: {
  index: number;
  total: number;
  title: string;
  lede: ComponentChildren;
  required: ComponentChildren;
  titleRef?: Ref<HTMLHeadingElement>;
}) {
  return (
    <header class="onb-head">
      <span class="eyebrow">
        Step {index + 1} of {total}
      </span>
      <h1 id="step-title" tabIndex={-1} ref={titleRef}>
        {title}
      </h1>
      <p class="onb-lede">{lede}</p>
      <p class="onb-required" data-step-required>
        <strong>Required:</strong> {required}
      </p>
    </header>
  );
}

/** A ruled section of a step: a heading, an optional action beside it, then its content. */
export function StepSection({ title, action, note, children, ...rest }: { title: ComponentChildren; action?: ComponentChildren; note?: ComponentChildren; children?: ComponentChildren; [attr: `data-${string}`]: unknown }) {
  return (
    <section class="onb-sec" {...rest}>
      <div class="onb-sec-head">
        <h2>{title}</h2>
        {action}
      </div>
      {note && <p class="onb-sec-note">{note}</p>}
      {children}
    </section>
  );
}

/**
 * An on/off switch: a native checkbox with `role="switch"`, so Space toggles it and the
 * browser reports its state. The state is also written in words beside the track.
 */
export function Switch({
  checked,
  onChange,
  label,
  disabled,
  describedBy,
  ...rest
}: {
  checked: boolean;
  onChange: (on: boolean) => void;
  /** The accessible name, for example "Events handles design requests". */
  label: string;
  disabled?: boolean;
  describedBy?: string;
  [attr: `data-${string}`]: unknown;
}) {
  return (
    <label class="switch">
      <input type="checkbox" role="switch" checked={checked} disabled={disabled} aria-label={label} aria-describedby={describedBy} onChange={(e) => onChange(e.currentTarget.checked)} {...rest} />
      <span class="switch-track" aria-hidden="true" />
      <span class="switch-word" aria-hidden="true">
        {checked ? 'On' : 'Off'}
      </span>
    </label>
  );
}
