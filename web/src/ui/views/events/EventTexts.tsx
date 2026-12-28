/**
 * An event's two long texts: the officers' notes, which never leave for Luma, and the Luma
 * description, which anyone can read there. The second shows only while Luma Plus is in force (the
 * plan the server reports is Free without a key) and the event uses Luma; hidden, its text is kept.
 */
import type { EventDetailResponse, EventStatus, EventUpsertRequest, LumaPlan } from '../../../lib/contracts';
import { usePresence, type Presence } from '../../../lib/live';
import { href } from '../../../lib/routes';
import { Badge, describe, Field } from '../../components/kit';
import { RichText } from '../../richtext/RichText';
import { RichTextView } from '../../richtext/RichTextView';
import './event-texts.css';

const NOTES_MAX = 20000;
const LUMA_MAX = 5000;

export interface EventTextValues {
  description: string;
  lumaDescription: string;
}

export const usesLumaText = (plan: LumaPlan, noLuma: boolean) => plan === 'plus' && !noLuma;

type Texts = Pick<EventDetailResponse['event'], 'lumaDescription' | 'lumaUrl' | 'lumaId' | 'luma'>;
const LUMA_KEEPS = 'Luma keeps its own description until you write one here.';
/** On Luma, and nobody ever wrote a text here: Luma's own isn't known here. */
const lumaHasItsOwn = (e: Texts | null) => !!e && e.lumaDescription === null && !!(e.luma.lumaEventId || e.lumaUrl || e.lumaId);

/** Said beside Save while the Luma description is empty. */
export const emptyLumaNote = (plan: LumaPlan, d: { noLuma: boolean; status: EventStatus; lumaDescription: string }, saved: Texts | null) =>
  !usesLumaText(plan, d.noLuma) || d.status === 'cancelled' || d.lumaDescription.trim() ? '' : lumaHasItsOwn(saved) ? ` ${LUMA_KEEPS}` : ' The Luma description is empty.';

const publicHint = (onLuma: boolean) => (onLuma ? 'Anyone can read this on the event’s Luma page.' : 'Anyone can read this once the event is on Luma.');

/** Who else is in each text of a saved event. */
export function useEventTexts(id: string | undefined): Record<keyof EventTextValues, Presence | null> {
  const description = usePresence(id ? `event:${id}` : null, 'description');
  const lumaDescription = usePresence(id ? `event:${id}` : null, 'lumaDescription');
  return { description, lumaDescription };
}

/** The texts this form changed, with what each was changed from: the server refuses one that is newer there. */
export function changedTexts(now: EventTextValues, was: EventTextValues): Partial<EventUpsertRequest> {
  return {
    ...(now.description !== was.description ? { description: now.description.trim() || null, descriptionWas: was.description } : {}),
    ...(now.lumaDescription !== was.lumaDescription ? { lumaDescription: now.lumaDescription.trim() || null, lumaDescriptionWas: was.lumaDescription } : {}),
  };
}

/** Tells the others about the texts a save wrote. */
export function textsSaved(live: ReturnType<typeof useEventTexts>, body: Partial<EventUpsertRequest>) {
  if (body.description !== undefined) live.description?.saved(body.description ?? '');
  if (body.lumaDescription !== undefined) live.lumaDescription?.saved(body.lumaDescription ?? '');
}

/** After a refused save: read what the event holds now, so its text can be taken or replaced knowingly. */
export function textsRefused(live: ReturnType<typeof useEventTexts>, errors: Record<string, string>) {
  if (errors.description) live.description?.refresh();
  if (errors.lumaDescription) live.lumaDescription?.refresh();
}

const LUMA_LABEL = (
  <>
    Luma description <Badge tone="info">Public</Badge>
  </>
);

export function EventTextFields({
  value,
  saved,
  errors,
  live,
  luma,
  onLuma,
  onChange,
  onAdopt,
}: {
  value: EventTextValues;
  /** What the form counts as saved. */
  saved: EventTextValues;
  errors: Record<string, string>;
  live: ReturnType<typeof useEventTexts>;
  /** Show the Luma description: also hidden by No Luma when its save was refused, to answer there. */
  luma: boolean;
  onLuma: boolean;
  onChange: (next: Partial<EventTextValues>) => void;
  /** Someone else saved a text: what the form counts as saved changes with it. */
  onAdopt: (saved: Partial<EventTextValues>) => void;
}) {
  return (
    <div class={`event-texts${luma ? ' is-two' : ''}`}>
      <Field id="ev-description" label="Notes" error={errors.description} hint="For officers only. Never sent to Luma.">
        <RichText
          maxLength={NOTES_MAX}
          value={value.description}
          onChange={(description) => onChange({ description })}
          onAdopt={(description) => onAdopt({ description })}
          presence={live.description}
          {...describe('ev-description', errors.description, true)}
        />
      </Field>
      {luma && (
        <div class="event-luma-text">
          <Field id="ev-luma-description" label={LUMA_LABEL} error={errors.lumaDescription} hint={publicHint(onLuma)}>
            <RichText
              maxLength={LUMA_MAX}
              value={value.lumaDescription}
              base={saved.lumaDescription}
              onChange={(lumaDescription) => onChange({ lumaDescription })}
              onAdopt={(lumaDescription) => onAdopt({ lumaDescription })}
              presence={live.lumaDescription}
              {...describe('ev-luma-description', errors.lumaDescription, true)}
            />
          </Field>
        </div>
      )}
    </div>
  );
}

export function EventTextsView({ event: e }: { event: EventDetailResponse['event'] }) {
  const live = useEventTexts(e.id);
  const luma = usesLumaText(e.luma.plan, e.luma.noLuma);
  const none = (what: string, add: string) => (
    <p class="muted">
      {what} <a href={href.eventEdit(e.id)}>{add}</a>
    </p>
  );
  return (
    <div class={`event-texts event-texts--page${luma ? ' is-two' : ''}`}>
      <section class="event-notes" aria-labelledby={`notes-${e.id}-h`} data-event-notes>
        <h2 id={`notes-${e.id}-h`}>Notes</h2>
        <RichTextView value={e.description} presence={live.description} empty={none('No notes yet.', 'Add some')} />
      </section>
      {luma && (
        <section class="event-luma-text" aria-labelledby={`luma-text-${e.id}-h`} data-event-luma-text>
          <h2 id={`luma-text-${e.id}-h`}>{LUMA_LABEL}</h2>
          <p class="field-hint">{publicHint(!!e.luma.lumaEventId)}</p>
          <RichTextView value={e.lumaDescription} presence={live.lumaDescription} empty={none(lumaHasItsOwn(e) ? LUMA_KEEPS : 'No Luma description yet.', 'Add one')} />
        </section>
      )}
    </div>
  );
}
