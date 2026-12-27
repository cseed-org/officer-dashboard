/** An event's long texts: officers' notes, and the description. */
import { href } from '../../../lib/routes';
import { usePresence } from '../../../lib/live';
import { Notes } from '../../notes/Notes';
import { RichTextView } from '../../richtext/RichTextView';

export function EventNotes({ id }: { id: string }) {
  const live = usePresence(`event:${id}`, 'notes');
  return <Notes of="event" id={id} presence={live} />;
}

export function EventDescription({ id, value }: { id: string; value: string | null }) {
  const live = usePresence(`event:${id}`, 'description');
  return (
    <section class="event-description" aria-labelledby={`description-${id}-h`} data-event-description>
      <h2 id={`description-${id}-h`}>Description</h2>
      <RichTextView
        value={value}
        presence={live}
        empty={
          <p class="muted">
            No description yet. <a href={href.eventEdit(id)}>Add one</a>
          </p>
        }
      />
    </section>
  );
}
