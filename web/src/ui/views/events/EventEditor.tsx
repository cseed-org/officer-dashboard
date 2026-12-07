import { effectiveTimezone } from '../../../lib/timezone';
import type { JSX } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, fieldErrors } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { fromLocalInput, toLocalInput } from '../../../lib/calendar';
import { type DesignNeed, type EventDetailResponse, type EventStatus, type EventUpsertRequest, type LookupsResponse, lumaEventUrlProblem } from '../../../lib/contracts';
import { safeUrl } from '../../../lib/format';
import { can, useMe } from '../../../lib/session';
import { describe, Field } from '../../components/kit';
import { errorMessage, ErrorState, Loading, Notice } from '../../components/states';
import { TeamPicker } from '../../components/TeamPicker';
import { OfficerPicker } from './HostPickers';
import { LumaSlot } from './luma/LumaSlot';
import { usePresence } from '../../../lib/live';
import { RichText } from '../../richtext/RichText';

type Detail = EventDetailResponse['event'];
type Flash = { tone: 'positive' | 'negative'; text: string };

const COVER_TYPES = ['image/jpeg', 'image/png', 'image/webp'];
const COVER_MAX = 5 * 1024 * 1024;

interface Draft {
  name: string;
  /** "No set date yet": plan with a tentative date range instead of a start/end. */
  tentative: boolean;
  tentativeFrom: string;
  tentativeTo: string;
  starts: string;
  ends: string;
  location: string;
  hostTeamIds: string[];
  hostOfficerIds: string[];
  /** The lead ("" until one is picked: older events can have none). */
  hostUserId: string;
  description: string;
  capacity: string;
  status: EventStatus;
  /** "Needs design" toggle: unchecked means not_needed. Unknown stays unknown until changed. */
  designNeed: DesignNeed;
  /** The Luma template: the Free link, and No Luma (any plan). */
  lumaUrl: string;
  noLuma: boolean;
}

const blank: Draft = { name: '', tentative: false, tentativeFrom: '', tentativeTo: '', starts: '', ends: '', location: '', hostTeamIds: [], hostOfficerIds: [], hostUserId: '', description: '', capacity: '', status: 'draft', designNeed: 'unknown', lumaUrl: '', noLuma: false };

function fromEvent(e: Detail): Draft {
  return {
    name: e.name,
    tentative: !!e.tentativeFrom,
    tentativeFrom: e.tentativeFrom ?? '',
    tentativeTo: e.tentativeTo ?? '',
    starts: toLocalInput(e.startsAt),
    ends: toLocalInput(e.endsAt),
    location: e.location ?? '',
    hostTeamIds: e.hostTeams.map((t) => t.id),
    hostOfficerIds: e.hostOfficers.map((u) => u.id),
    hostUserId: e.host?.id ?? '',
    description: e.description ?? '',
    capacity: e.capacity === null ? '' : String(e.capacity),
    status: e.status,
    designNeed: e.designNeed,
    lumaUrl: e.lumaUrl ?? '',
    noLuma: e.luma.noLuma,
  };
}

type EditorProps = {
  eventId: string | null;
  onSaved: (id: string, created: boolean) => void;
  onRequestDesign: (id: string) => void;
  onDelete: (id: string) => void;
  onOpenKit: (id: string) => void;
};

/** Load the host pickers (and the event, when editing), then show the form. */
export function EventEditor(props: EditorProps) {
  const look = useApi('lookups');
  // Survives the remount when a new draft becomes an edit of its saved id.
  const [flash, setFlash] = useState<Flash | null>(null);
  if (look.status === 'loading') return <Loading rows={8} label="Loading the editor" />;
  if (look.status === 'error') return <ErrorState error={look.error} onRetry={look.reload} />;
  const form = (event: Detail | null, reload?: () => void) => (
    <EditorForm
      {...props}
      event={event}
      lookups={look.data}
      flash={flash}
      onSaved={(id, created, message) => {
        setFlash(message);
        if (!created) reload?.();
        props.onSaved(id, created);
      }}
      key={event?.id ?? 'new'}
    />
  );
  return props.eventId ? <WithEvent id={props.eventId} render={form} /> : form(null);
}

function WithEvent({ id, render }: { id: string; render: (event: Detail, reload: () => void) => JSX.Element }) {
  const detail = useApi('eventDetail', { params: { id } });
  if (detail.status === 'loading') return <Loading rows={8} label="Loading the editor" />;
  if (detail.status === 'error') return <ErrorState error={detail.error} onRetry={detail.reload} />;
  return render(detail.data.event, detail.reload);
}

function EditorForm({
  event,
  lookups,
  onSaved,
  onRequestDesign,
  onDelete,
  onOpenKit,
  flash,
}: {
  event: Detail | null;
  lookups: LookupsResponse;
  onSaved: (id: string, created: boolean, message: Flash) => void;
  onRequestDesign: (id: string) => void;
  onDelete: (id: string) => void;
  onOpenKit: (id: string) => void;
  flash: Flash | null;
}) {
  const [d, setD] = useState<Draft>(event ? fromEvent(event) : blank);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ tone: 'positive' | 'negative'; text: string } | null>(
    flash ?? (event ? null : { tone: 'positive', text: 'New event · Add the details, then save your draft.' }),
  );
  const [cover, setCover] = useState<File | null>(null);
  const [removeCover, setRemoveCover] = useState(false);
  const [preview, setPreview] = useState<string | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const me = useMe();
  const user = me.status === 'ready' ? me.user : null;
  // Ruling an event out of design is a design team member or the host's call (the server checks the saved host).
  const canSkipDesign = can(user, 'handles_design') || (!!user && (event ? event.host?.id === user.id : d.hostUserId === user.id));
  // Once an event has a lead, the lead or someone with Organization settings hands it on (the server checks too).
  const canChangeHost = !event?.host || can(user, 'organization_settings') || event.host.id === user?.id;
  const savedNeed = event?.designNeed ?? 'unknown';
  const plan = lookups.lumaPlan;
  const hostTouched = useRef(false);
  const descLive = usePresence(event ? `event:${event.id}` : null, 'description');
  const set = (k: keyof Draft) => (e: Event) => {
    if (k === 'hostUserId') hostTouched.current = true;
    setD({ ...d, [k]: (e.currentTarget as HTMLInputElement).value });
  };
  // Whoever creates an event usually hosts it: preselect them (they can pick someone else or
  // "No one yet"), which also lets them rule the event out of design on their own.
  useEffect(() => {
    if (!event && user && !hostTouched.current) setD((cur) => (cur.hostUserId ? cur : { ...cur, hostUserId: user.id }));
  }, [event, user?.id]);

  useEffect(() => {
    if (!cover) return setPreview(null);
    const url = URL.createObjectURL(cover);
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [cover]);

  const existingCover = !removeCover && event?.coverUrl ? safeUrl(event.coverUrl) : null;
  const shownCover = preview ?? existingCover;
  const id = event?.id;

  function check(): Record<string, string> {
    const e: Record<string, string> = {};
    if (!d.name.trim()) e.name = 'Give the event a name.';
    if (d.tentative) {
      if (!d.tentativeFrom) e.tentativeFrom = 'Pick the earliest date it could be.';
      if (d.tentativeFrom && d.tentativeTo && d.tentativeTo < d.tentativeFrom) e.tentativeTo = 'The range ends before it starts.';
    } else {
      const starts = fromLocalInput(d.starts);
      if (!starts) e.startsAt = 'Pick when it starts.';
      const ends = d.ends ? fromLocalInput(d.ends) : null;
      if (d.ends && !ends) e.endsAt = 'Pick a valid end time.';
      if (starts && ends && new Date(ends) < new Date(starts)) e.endsAt = 'The event ends before it starts.';
    }
    if (!d.hostUserId) e.hostUserId = 'Pick the lead.';
    if (!d.hostTeamIds.length) e.hostTeamIds = 'Pick at least one host team.';
    if (plan === 'free' && !d.noLuma) {
      const link = d.lumaUrl.trim();
      if (link) {
        const problem = lumaEventUrlProblem(link);
        if (problem) e.lumaUrl = problem;
      } else if (!event) e.lumaUrl = "Paste the event's Luma link, or choose No Luma.";
    }
    if (d.capacity.trim() && !/^\d+$/.test(d.capacity.trim())) e.capacity = 'Capacity is a whole number.';
    else if (d.capacity.trim() && (Number(d.capacity) < 1 || Number(d.capacity) > 100000)) e.capacity = 'Capacity is between 1 and 100,000.';
    return e;
  }

  async function save(ev: Event) {
    ev.preventDefault();
    const found = check();
    setErrors(found);
    if (Object.keys(found).length) {
      setMessage({ tone: 'negative', text: 'Fix the highlighted fields, then save again.' });
      return;
    }
    // Fixed dates clear any saved range; a range clears the fixed start/end.
    const body: EventUpsertRequest = {
      name: d.name.trim(),
      startsAt: d.tentative ? null : fromLocalInput(d.starts)!,
      endsAt: d.tentative ? null : d.ends ? fromLocalInput(d.ends) : null,
      tentativeFrom: d.tentative ? d.tentativeFrom : null,
      tentativeTo: d.tentative ? d.tentativeTo || d.tentativeFrom : null,
      location: d.location.trim() || null,
      hostTeamIds: d.hostTeamIds,
      hostOfficerIds: d.hostOfficerIds.filter((id) => id !== d.hostUserId),
      hostUserId: d.hostUserId,
      description: d.description.trim() || null,
      capacity: d.capacity.trim() ? Number(d.capacity) : null,
      ...(event ? { status: d.status } : {}),
      ...(d.designNeed !== savedNeed ? { designNeed: d.designNeed } : {}),
      ...(plan !== 'none' || d.noLuma !== (event?.luma.noLuma ?? false) ? { noLuma: d.noLuma } : {}),
      ...(plan === 'free' && !d.noLuma ? { lumaUrl: d.lumaUrl.trim() || null } : {}),
    };
    setBusy(true);
    setMessage(null);
    let sid: string;
    try {
      const saved = event ? await api('eventUpdate', { params: { id: event.id }, body }) : await api('eventCreate', { body });
      sid = saved.event.id;
      descLive?.saved(body.description ?? '');
    } catch (err) {
      setErrors(fieldErrors(err));
      setMessage({ tone: 'negative', text: errorMessage(err) });
      setBusy(false);
      return;
    }
    // The event is saved from here on: a cover failure is reported on its own, and the next
    // Save edits this event instead of creating another draft.
    const done = event
      ? 'Changes saved.'
      : d.noLuma
        ? 'Draft saved.'
        : plan === 'plus'
          ? 'Draft saved. Publishing it creates the Luma event.'
          : 'Draft saved. Open its Luma handoff kit when you are ready to publish.';
    let result: Flash = { tone: 'positive', text: done };
    try {
      if (cover) {
        const f = new FormData();
        f.set('file', cover, cover.name);
        await api('eventCoverPut', { params: { id: sid }, body: f });
        setCover(null);
        if (fileRef.current) fileRef.current.value = '';
      } else if (removeCover && event?.coverUrl) {
        await api('eventCoverDelete', { params: { id: sid } });
      }
      setRemoveCover(false);
    } catch (err) {
      const retry = event ? 'Choose Save again to retry, or pick another image.' : 'Choose the image again to retry.';
      result = { tone: 'negative', text: `${done.replace(/\.$/, '')}, but the cover couldn't be uploaded: ${errorMessage(err)} ${retry}` };
      setErrors({ cover: errorMessage(err) });
    }
    setMessage(result);
    setBusy(false);
    onSaved(sid, !event, result);
  }

  function pickCover(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0] ?? null;
    if (f && !COVER_TYPES.includes(f.type)) {
      setErrors({ ...errors, cover: 'Choose a JPG, PNG or WebP image.' });
      (e.currentTarget as HTMLInputElement).value = '';
      return;
    }
    if (f && f.size > COVER_MAX) {
      setErrors({ ...errors, cover: 'The cover must be 5 MB or smaller.' });
      (e.currentTarget as HTMLInputElement).value = '';
      return;
    }
    const { cover: _drop, ...rest } = errors;
    setErrors(rest);
    setCover(f);
    if (f) setRemoveCover(false);
  }

  const isDraft = (event?.status ?? 'draft') === 'draft';
  const plus = plan === 'plus' && !d.noLuma;
  return (
    <div class="stack" data-event-editor={id ?? 'new'}>
      <Notice tone="info">
        {isDraft
          ? plus
            ? 'Draft · Publishing it creates the Luma event.'
            : 'Draft · Only saved in this workspace until you publish in Luma.'
          : event?.status === 'cancelled'
            ? 'Cancelled · If it was published in Luma, cancel it there too.'
            : plus
              ? 'Published · Changes here update the Luma event.'
              : 'Published in Luma · Changes here do not update the Luma page.'}
      </Notice>
      <form class="stack" onSubmit={save} noValidate>
        <Field id="ev-name" label="Event name" error={errors.name}>
          <input class="input" type="text" maxLength={200} value={d.name} onInput={set('name')} {...describe('ev-name', errors.name)} />
        </Field>
        <div class="field" data-tentative-field>
          <label class="check">
            <input
              type="checkbox"
              id="ev-tentative"
              checked={d.tentative}
              aria-describedby="ev-tentative-hint"
              onChange={(e) => setD({ ...d, tentative: e.currentTarget.checked })}
            />
            <span>No set date yet</span>
          </label>
          <p class="field-hint check-sub" id="ev-tentative-hint">
            {d.tentative
              ? 'Shown as a tentative date range on the calendar until you pick the real date. Leave the latest date blank for a single day.'
              : 'Plan with a date range when the day is not decided yet.'}
          </p>
        </div>
        {d.tentative ? (
          <div class="grid-fields" data-tentative-range-fields>
            <Field id="ev-tfrom" label="Earliest date" error={errors.tentativeFrom}>
              <input class="input" type="date" value={d.tentativeFrom} onInput={set('tentativeFrom')} {...describe('ev-tfrom', errors.tentativeFrom)} />
            </Field>
            <Field id="ev-tto" label="Latest date" error={errors.tentativeTo} optional>
              <input class="input" type="date" value={d.tentativeTo} onInput={set('tentativeTo')} {...describe('ev-tto', errors.tentativeTo)} />
            </Field>
          </div>
        ) : (
          <div class="grid-fields">
            <Field id="ev-starts" label={`Starts · ${effectiveTimezone()}`} error={errors.startsAt}>
              <input class="input" type="datetime-local" value={d.starts} onInput={set('starts')} {...describe('ev-starts', errors.startsAt)} />
            </Field>
            <Field id="ev-ends" label={`Ends · ${effectiveTimezone()}`} error={errors.endsAt} optional>
              <input class="input" type="datetime-local" value={d.ends} onInput={set('ends')} {...describe('ev-ends', errors.endsAt)} />
            </Field>
          </div>
        )}
        <Field id="ev-location" label="Location" error={errors.location} optional>
          <input class="input" type="text" maxLength={200} value={d.location} onInput={set('location')} {...describe('ev-location', errors.location)} />
        </Field>
        <Field id="ev-host" label="Lead" error={errors.hostUserId} hint={event && !event.host ? 'Lead needed · Pick who leads this event.' : 'Any officer can lead. The lead is always a host.'}>
          <select
            class="select"
            value={d.hostUserId}
            onChange={set('hostUserId')}
            disabled={!canChangeHost}
            title={canChangeHost ? undefined : 'Changing the lead requires Organization settings or being the current lead.'}
            {...describe('ev-host', errors.hostUserId, true)}
          >
            <option value="">Lead needed</option>
            {lookups.hosts.map((u) => (
              <option value={u.id} key={u.id}>
                {u.name}
              </option>
            ))}
          </select>
        </Field>
        <TeamPicker id="ev-teams" label={<>Host teams <span class="field-req">(required)</span></>} teams={lookups.subteams} value={d.hostTeamIds} onChange={(ids) => setD({ ...d, hostTeamIds: ids })} error={errors.hostTeamIds} hint={event && !event.hostTeams.length ? 'Host team needed · Pick at least one.' : 'Pick at least one.'} columns />
        <OfficerPicker hosts={lookups.hosts} teamIds={d.hostTeamIds} value={d.hostOfficerIds} lead={d.hostUserId} onChange={(ids) => setD({ ...d, hostOfficerIds: ids })} error={errors.hostOfficerIds} />
        <div class="grid-fields">
          <Field id="ev-capacity" label="Capacity" error={errors.capacity} optional>
            <input class="input" type="number" inputMode="numeric" min={1} max={100000} step={1} value={d.capacity} onInput={set('capacity')} {...describe('ev-capacity', errors.capacity)} />
          </Field>
          {event && (
            <Field id="ev-status" label="Status">
              <select class="select" id="ev-status" value={d.status} onChange={set('status')}>
                <option value="draft">Draft</option>
                <option value="published">Published</option>
                <option value="completed">Completed</option>
                <option value="cancelled">Cancelled</option>
              </select>
            </Field>
          )}
        </div>
        <div class="field" data-design-need>
          <label class="check">
            <input
              type="checkbox"
              id="ev-design"
              checked={d.designNeed !== 'not_needed'}
              disabled={d.designNeed !== 'not_needed' && !canSkipDesign}
              aria-describedby="ev-design-hint"
              onChange={(e) => setD({ ...d, designNeed: e.currentTarget.checked ? (savedNeed === 'not_needed' ? 'needed' : savedNeed) : 'not_needed' })}
            />
            <span>Needs design</span>
          </label>
          <p class="field-hint check-sub" id="ev-design-hint">
            {d.designNeed === 'not_needed'
              ? 'The Design page shows this event as not needing design.'
              : canSkipDesign
                ? 'Shown on the Design page until a request is made. Untick if no poster or post is needed.'
                : 'Shown on the Design page until a request is made. The host or someone with Handles design requests can mark it as not needed.'}
          </p>
        </div>
        <LumaSlot where="editor" plan={plan} value={{ lumaUrl: d.lumaUrl, noLuma: d.noLuma }} onChange={(v) => setD({ ...d, ...v })} error={errors.lumaUrl} />
        <div class={`field${errors.cover ? ' field--error' : ''}`}>
          <label class="dropzone" for="ev-cover">
            <span>Cover image · JPG, PNG or WebP, up to 5 MB</span>
            <input
              ref={fileRef}
              id="ev-cover"
              type="file"
              accept="image/jpeg,image/png,image/webp"
              onChange={pickCover}
              aria-invalid={errors.cover ? true : undefined}
              aria-describedby={errors.cover ? 'ev-cover-error' : 'ev-cover-hint'}
            />
          </label>
          {errors.cover && (
            <p class="field-error" id="ev-cover-error">
              {errors.cover}
            </p>
          )}
          {shownCover ? (
            <>
              <img class="event-cover" src={shownCover} alt={`Cover for ${d.name || 'this event'}`} />
              <p class="field-hint" id="ev-cover-hint">
                {cover ? `${cover.name} · saved with the event.` : 'Current cover.'}{' '}
                <button
                  type="button"
                  class="linkish"
                  onClick={() => {
                    setCover(null);
                    if (fileRef.current) fileRef.current.value = '';
                    if (event?.coverUrl) setRemoveCover(true);
                  }}
                >
                  Remove cover
                </button>
              </p>
            </>
          ) : (
            <p class="field-hint" id="ev-cover-hint">
              {removeCover ? 'The cover is removed when you save.' : 'Use approved event artwork. Luma asks for it as an upload.'}
            </p>
          )}
        </div>
        <Field id="ev-description" label="Description" error={errors.description} optional hint={plus ? 'Sent to Luma as Markdown.' : 'Copied into Luma from the handoff kit.'}>
          <RichText size="page" maxLength={5000} value={d.description} onChange={(description) => setD((cur) => ({ ...cur, description }))} presence={descLive} {...describe('ev-description', errors.description, true)} />
        </Field>
        <div class="action-row">
          <button class="btn btn--primary" type="submit" disabled={busy}>
            {busy ? 'Saving…' : event ? 'Save changes' : 'Save draft'}
          </button>
          {id && (
            <>
              {plan !== 'plus' && !d.noLuma && (
                <button class="btn" type="button" onClick={() => onOpenKit(id)}>
                  Open handoff kit
                </button>
              )}
              <button class="btn" type="button" onClick={() => onRequestDesign(id)} data-request-design>
                Request design
              </button>
              <button class="btn" type="button" onClick={() => onDelete(id)} data-delete-event>
                Delete event
              </button>
            </>
          )}
        </div>
        <p role="status" id="ev-saved" class={message ? `notice notice--${message.tone}` : 'visually-hidden'}>
          {message?.text ?? ''}
        </p>
      </form>
    </div>
  );
}
