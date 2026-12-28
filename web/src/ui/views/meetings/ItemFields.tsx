import type { LookupsResponse, MeetingCertainty, MeetingItemKind, MeetingRef } from '../../../lib/contracts';
import { fmtEventDate } from '../../../lib/format';
import { Icon } from '../../components/Icon';
import type { DraftItem } from './draft';
import { CERTAINTY_LABEL, ITEM_LABEL } from './labels';

const options = (labels: Record<string, string>) => Object.entries(labels).map(([value, label]) => <option key={value} value={value}>{label}</option>);

function Chips({ refs, what, onRemove }: { refs: MeetingRef[]; what: string; onRemove: (id: string) => void }) {
  return <>{refs.map((r) => (
    <span class="meeting-chip" key={r.id}>
      <span>{r.name}</span>
      <button type="button" aria-label={`Take ${r.name} off this ${what}`} onClick={() => onRemove(r.id)}><Icon name="close" size={12} /></button>
    </span>
  ))}</>;
}

/** One decision, update or task: its words, how sure it is, and what it is about. */
export function ItemFields({ item, error, events, onChange, onRemove }: {
  item: DraftItem;
  error?: string;
  events: LookupsResponse['events'];
  onChange: (item: DraftItem) => void;
  onRemove: () => void;
}) {
  const id = `item-${item.key}`;
  const what = ITEM_LABEL[item.kind].toLowerCase();
  const set = (patch: Partial<DraftItem>) => onChange({ ...item, ...patch });
  const free = events.filter((e) => !item.events.some((x) => x.id === e.id));
  return (
    <li class="meeting-item-form" data-item-kind={item.kind}>
      <div class="meeting-item-row">
        <select class="select" aria-label="What it is" value={item.kind} onChange={(e) => set({ kind: e.currentTarget.value as MeetingItemKind })}>{options(ITEM_LABEL)}</select>
        <select class="select" aria-label="How sure it is" value={item.certainty} onChange={(e) => set({ certainty: e.currentTarget.value as MeetingCertainty })}>{options(CERTAINTY_LABEL)}</select>
        {item.kind === 'task' && <label class="check"><input type="checkbox" checked={item.done} onChange={(e) => set({ done: e.currentTarget.checked })} /><span>Done</span></label>}
        <button type="button" class="icon-btn" aria-label={`Remove this ${what}`} title="Remove" onClick={onRemove}><Icon name="trash" size={16} /></button>
      </div>
      <textarea class="textarea" id={id} rows={2} maxLength={500} aria-label={ITEM_LABEL[item.kind]} placeholder="One sentence that says it on its own" value={item.text}
        aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : undefined} onInput={(e) => set({ text: e.currentTarget.value })} />
      {error && <p class="field-error" id={`${id}-error`}>{error}</p>}
      {(item.kind === 'task' || item.owner || item.due) && (
        <div class="fields-2 meeting-pair">
          <input class="input" aria-label="Who does it" placeholder="Who does it" maxLength={100} value={item.owner} onInput={(e) => set({ owner: e.currentTarget.value })} />
          <input class="input" aria-label="By when" placeholder="By when, as said" maxLength={100} value={item.due} onInput={(e) => set({ due: e.currentTarget.value })} />
        </div>
      )}
      <div class="meeting-item-row" role="group" aria-label={`What this ${what} is about`}>
        <Chips refs={item.events} what={what} onRemove={(gone) => set({ events: item.events.filter((e) => e.id !== gone) })} />
        <Chips refs={item.projects} what={what} onRemove={(gone) => set({ projects: item.projects.filter((p) => p.id !== gone) })} />
        {item.events.length < 20 && (
          <select class="select meeting-add-event" aria-label={`Add an event to this ${what}`} value="" onChange={(e) => {
            const chosen = events.find((x) => x.id === e.currentTarget.value);
            if (chosen) set({ events: [...item.events, { id: chosen.id, name: chosen.name }] });
            e.currentTarget.value = '';
          }}>
            <option value="">{item.events.length ? 'Add another event' : 'Add an event'}</option>
            {free.map((e) => <option key={e.id} value={e.id}>{e.name} · {fmtEventDate(e)}</option>)}
          </select>
        )}
      </div>
    </li>
  );
}
