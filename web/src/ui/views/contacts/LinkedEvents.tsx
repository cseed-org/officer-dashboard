import { useEffect, useState } from "preact/hooks";
import { useApi } from "../../../lib/api/useApi";
import type { Contact, EventListItem } from "../../../lib/contracts";
import { fmtEventDate } from "../../../lib/format";
import { ErrorState } from "../../components/states";

/** The editor-only event picker; reading a contact never fetches the 100-event directory. */
export function LinkedEvents({ value, contact, onChange }: { value: string[]; contact: Contact | null; onChange: (eventIds: string[]) => void }) {
  const [eventCursor, setEventCursor] = useState<string | undefined>();
  const events = useApi("eventsList", { query: { limit: 100, when: "all", cursor: eventCursor } });
  const [eventOptions, setEventOptions] = useState<EventListItem[]>([]);
  const page = events.data?.items;
  useEffect(() => {
    if (page) setEventOptions((prev) => [...new Map([...prev, ...page].map((e) => [e.id, e])).values()]);
  }, [page]);
  const next = events.status === "ready" ? events.data.nextCursor ?? undefined : eventCursor;
  const toggle = (id: string, checked: boolean) => onChange(checked ? [...value, id] : value.filter((eventId) => eventId !== id));
  return <fieldset class="speakers-fieldset stack">
    <legend class="field-label">Linked events</legend>
    {eventOptions.length > 0 && <>
      {eventOptions.map((ev) => <label class="choice" key={ev.id}>
        <input type="checkbox" checked={value.includes(ev.id)} onChange={(e) => toggle(ev.id, e.currentTarget.checked)} />
        <span>{ev.name} · {fmtEventDate(ev)}</span>
      </label>)}
      {contact?.events.filter((ev) => !eventOptions.some((e) => e.id === ev.id)).map((ev) => <label class="choice" key={ev.id}>
        <input type="checkbox" checked={value.includes(ev.id)} onChange={(e) => toggle(ev.id, e.currentTarget.checked)} />
        <span>{ev.name}</span>
      </label>)}
    </>}
    {next && events.status !== "error" && <button type="button" class="btn" onClick={() => setEventCursor(next)}>Load more events</button>}
    {events.status === "error" ? <ErrorState error={events.error} onRetry={events.reload} /> : events.status === "loading" && <p>Loading events…</p>}
  </fieldset>;
}
