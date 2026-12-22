import type { JSX } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, fieldErrors } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { fromLocalInput, toLocalInput } from '../../../lib/calendar';
import { blankWhen, endsOf, type EventWhen, splitWhen, startsOf } from '../../../lib/eventWhen';
import { type DesignNeed, type EventDetailResponse, type EventStatus, type EventUpsertRequest, type LookupsResponse, lumaEventUrlProblem } from '../../../lib/contracts';
import { plural, safeUrl } from '../../../lib/format';
import { can, useMe } from '../../../lib/session';
import { DrawerBody, DrawerFoot, DrawerTools, useDrawerForm } from '../../components/Drawer';
import { Fold, Folds } from '../../components/Fold';
import { Icon } from '../../components/Icon';
import { describe, Field } from '../../components/kit';
import { RowMenu } from '../../components/people';
import { errorMessage, ErrorState, Loading } from '../../components/states';
import { TeamPicker } from '../../components/TeamPicker';
import { BudgetSection, budgetSummary } from './BudgetSection';
import { statusLabel } from './shared';
import { DesignSection, designSummary } from './DesignSection';
import { OfficerPicker } from './HostPickers';
import { WhenFields } from './WhenFields';
import { LumaSlot } from './luma/LumaSlot';
import { usePresence } from '../../../lib/live';
import { RichText } from '../../richtext/RichText';

type Detail = EventDetailResponse['event'];
/** What the footer says. `publish` is the part about publishing: it leads to the status, under Details. */
/** `go`: where publishing is done, for a saved event. */
type Note = { text: string; go?: 'kit' | 'status' };
type Flash = Note & { tone: 'positive' | 'negative' };

const COVER_TYPES = ['image/jpeg', 'image/png', 'image/webp'];
const COVER_MAX = 5 * 1024 * 1024;

interface Draft {
  name: string;
  /** "No set date yet": plan with a tentative date range instead of a start/end. */
  tentative: boolean;
  tentativeFrom: string;
  tentativeTo: string;
  when: EventWhen;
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

const blank: Draft = { name: '', tentative: false, tentativeFrom: '', tentativeTo: '', when: blankWhen, location: '', hostTeamIds: [], hostOfficerIds: [], hostUserId: '', description: '', capacity: '', status: 'draft', designNeed: 'unknown', lumaUrl: '', noLuma: false };

function fromEvent(e: Detail): Draft {
  return {
    name: e.name,
    tentative: !!e.tentativeFrom,
    tentativeFrom: e.tentativeFrom ?? '',
    tentativeTo: e.tentativeTo ?? '',
    when: splitWhen(toLocalInput(e.startsAt), toLocalInput(e.endsAt)),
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
  /** Show the event itself instead of its form. */
  onOpen: (id: string) => void;
};

/** Load the host pickers (and the event, when editing), then show the form. */
export function EventEditor(props: EditorProps) {
  const look = useApi('lookups');
  // Survives the remount when a new draft becomes an edit of its saved id.
  const [flash, setFlash] = useState<Flash | null>(null);
  if (look.status === 'loading') return <Waiting />;
  if (look.status === 'error') return <Failed error={look.error} onRetry={look.reload} />;
  const form = (detail: EventDetailResponse | null, reload?: () => void) => (
    <EditorForm
      {...props}
      detail={detail}
      lookups={look.data}
      flash={flash}
      onSaved={(id, created, message) => {
        setFlash(message);
        if (!created) reload?.();
        props.onSaved(id, created);
      }}
      key={detail?.event.id ?? 'new'}
    />
  );
  return props.eventId ? <WithEvent id={props.eventId} render={form} /> : form(null);
}

const Waiting = () => (
  <DrawerBody>
    <Loading rows={8} label="Loading the editor" />
  </DrawerBody>
);
const Failed = (props: { error: unknown; onRetry: () => void }) => (
  <DrawerBody>
    <ErrorState {...props} />
  </DrawerBody>
);

function WithEvent({ id, render }: { id: string; render: (detail: EventDetailResponse, reload: () => void) => JSX.Element }) {
  const detail = useApi('eventDetail', { params: { id } });
  // After a save the event is read again. If that fails, the form stays as it is: it may hold
  // something typed since.
  const last = useRef<{ id: string; data: EventDetailResponse } | null>(null);
  if (detail.status === 'ready') last.current = { id, data: detail.data };
  if (last.current?.id === id) return render(last.current.data, detail.reload);
  if (detail.status === 'error') return <Failed error={detail.error} onRetry={detail.reload} />;
  return <Waiting />;
}

/** What the form says about the event's state, at the left of its buttons. */
function stateNote(status: EventStatus, plan: LookupsResponse['lumaPlan'], noLuma: boolean, saved: boolean): Note {
  const plus = plan === 'plus';
  if (status === 'draft') {
    if (noLuma) return saved ? { text: 'Draft. Only saved here. Set its status to publish it.', go: 'status' } : { text: 'Draft. Only saved here.' };
    return plus ? { text: 'Draft. Publishing it creates the Luma event.', go: 'status' } : { text: 'Draft. Only saved here until you publish in Luma.', go: 'kit' };
  }
  if (status === 'cancelled') return { text: noLuma ? 'Cancelled.' : 'Cancelled. If it was published in Luma, cancel it there too.' };
  const shown = status === 'completed' ? 'Completed.' : 'Published.';
  return { text: noLuma ? shown : `${shown} Changes here ${plus ? 'update the Luma event' : 'do not update the Luma page'}.` };
}

function EditorForm({
  detail,
  lookups,
  onSaved,
  onRequestDesign,
  onDelete,
  onOpenKit,
  onOpen,
  flash,
}: {
  detail: EventDetailResponse | null;
  lookups: LookupsResponse;
  onSaved: (id: string, created: boolean, message: Flash) => void;
  onRequestDesign: (id: string) => void;
  onDelete: (id: string) => void;
  onOpenKit: (id: string) => void;
  onOpen: (id: string) => void;
  flash: Flash | null;
}) {
  const event = detail?.event ?? null;
  const [d, setD] = useState<Draft>(event ? fromEvent(event) : blank);
  /** The form as it was loaded or last saved: anything else is an unsaved change. */
  const [clean, setClean] = useState<Draft>(d);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<Flash | null>(flash);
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
    if (event || !user || hostTouched.current) return;
    const lead = (cur: Draft) => (cur.hostUserId ? cur : { ...cur, hostUserId: user.id });
    setD(lead);
    setClean(lead);
  }, [event, user?.id]);

  useEffect(() => {
    if (!cover) return setPreview(null);
    const url = URL.createObjectURL(cover);
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [cover]);

  const existingCover = !removeCover && event?.coverUrl ? safeUrl(event.coverUrl) : null;
  const shownCover = preview ?? existingCover;
  const dirty = !!cover || removeCover || JSON.stringify(d) !== JSON.stringify(clean);
  // The first save creates the event and reopens the form on it. Until then it stays open, and
  // takes no typing: neither could be honoured.
  const creating = busy && !event;
  const { close, leave } = useDrawerForm(dirty, creating);
  const requests = detail?.designRequests ?? [];

  // After a refused save the first field with a mistake takes the focus (its section opens).
  const form = useRef<HTMLFormElement>(null);
  const [refused, setRefused] = useState(0);
  useEffect(() => {
    if (!refused) return;
    const frame = requestAnimationFrame(() => requestAnimationFrame(() => form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()));
    return () => cancelAnimationFrame(frame);
  }, [refused]);
  const id = event?.id;

  function check(): Record<string, string> {
    const e: Record<string, string> = {};
    if (!d.name.trim()) e.name = 'Give the event a name.';
    if (d.tentative) {
      if (!d.tentativeFrom) e.tentativeFrom = 'Pick the earliest date it could be.';
      if (d.tentativeFrom && d.tentativeTo && d.tentativeTo < d.tentativeFrom) e.tentativeTo = 'The range ends before it starts.';
    } else {
      const { when } = d;
      const starts = fromLocalInput(startsOf(when));
      const ends = fromLocalInput(endsOf(when));
      if (!when.date) e.date = 'Pick the date.';
      if (!when.starts) e.startsAt = 'Pick when it starts.';
      else if (when.date && !starts) e.startsAt = 'Pick a valid start time.';
      if (when.long && !when.endDate) e.endDate = 'Pick the day it ends.';
      if (when.long && !when.ends) e.endsAt = 'Pick when it ends.';
      else if (endsOf(when) && !ends) e.endsAt = 'Pick a valid end time.';
      if (starts && ends && new Date(ends) < new Date(starts)) e[when.long ? 'endDate' : 'endsAt'] = 'The event ends before it starts.';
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
      setRefused((n) => n + 1);
      return;
    }
    // Fixed dates clear any saved range; a range clears the fixed start/end.
    const body: EventUpsertRequest = {
      name: d.name.trim(),
      startsAt: d.tentative ? null : fromLocalInput(startsOf(d.when))!,
      endsAt: d.tentative ? null : fromLocalInput(endsOf(d.when)),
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
    const from = document.activeElement as HTMLElement | null;
    setBusy(true);
    setMessage(null);
    let sid: string;
    try {
      const saved = event ? await api('eventUpdate', { params: { id: event.id }, body }) : await api('eventCreate', { body });
      sid = saved.event.id;
      descLive?.saved(body.description ?? '');
    } catch (err) {
      const fields = fieldErrors(err);
      setErrors(fields);
      setMessage({ tone: 'negative', text: errorMessage(err) });
      if (Object.keys(fields).length) setRefused((n) => n + 1);
      else requestAnimationFrame(() => requestAnimationFrame(() => document.activeElement === document.body && from?.focus()));
      setBusy(false);
      return;
    }
    setClean(d);
    // The event is saved from here on: a cover failure is reported on its own, and the next
    // Save edits this event instead of creating another draft.
    const onLuma = plan !== 'none' && !!(event?.luma.lumaEventId || event?.lumaUrl);
    const done: Note = event
      ? { text: onLuma && d.status === 'cancelled' && event.status !== 'cancelled' ? 'Changes saved. It is still on Luma: cancel it there too.' : 'Changes saved.' }
      : d.noLuma
        ? { text: 'Draft saved. Set its status to publish it.', go: 'status' }
        : plan === 'plus'
          ? { text: 'Draft saved. Publishing it creates the Luma event.', go: 'status' }
          : { text: 'Draft saved. Publish it in Luma.', go: 'kit' };
    let result: Flash = { tone: 'positive', ...done };
    try {
      if (cover) {
        const f = new FormData();
        f.set('file', cover, cover.name);
        await api('eventCoverPut', { params: { id: sid }, body: f });
        setCover(null);
        if (fileRef.current) fileRef.current.value = '';
      } else if (removeCover && event?.coverUrl) {
        await api('eventCoverDelete', { params: { id: sid } });
        // Luma's API cannot take a cover off.
        if (plan === 'plus' && event.luma.lumaEventId && !d.noLuma && d.status !== 'cancelled') result = { tone: 'positive', text: 'Changes saved. Luma keeps the old cover: change it there.' };
      }
      setRemoveCover(false);
    } catch (err) {
      const retry = event ? 'Choose Save again to retry, or pick another image.' : 'Choose the image again to retry.';
      result = { tone: 'negative', text: `${event ? 'Changes' : 'Draft'} saved, but the cover couldn't be uploaded: ${errorMessage(err)} ${retry}` };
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

  const status = event?.status ?? 'draft';
  // "Changes saved." is true only until the next change; a failure stays until the next save.
  const said = message && (message.tone === 'negative' || !dirty) ? message : null;
  const inDetails = !!(errors.hostOfficerIds || errors.capacity || errors.cover);
  const coHosts = d.hostOfficerIds.filter((h) => h !== d.hostUserId).length;
  const details = [event && statusLabel(d.status), coHosts > 0 && plural(coHosts, 'co-host'), d.capacity.trim() && `${Number(d.capacity).toLocaleString('en-US')} people`, shownCover && 'cover added'].filter(Boolean).join(', ');
  const note = said ?? stateNote(status, plan, d.noLuma, !!event);
  /** Opens Details at the status. */
  const showStatus = () => {
    form.current?.querySelector<HTMLElement>('#fold-details .fold-btn[aria-expanded="false"]')?.click();
    requestAnimationFrame(() => requestAnimationFrame(() => form.current?.querySelector<HTMLElement>('#ev-status')?.focus()));
  };
  const luma = <LumaSlot where="editor" plan={plan} value={{ lumaUrl: d.lumaUrl, noLuma: d.noLuma }} onChange={(v) => setD({ ...d, ...v })} error={errors.lumaUrl} />;
  return (
    <form class="drawer-form" ref={form} onSubmit={save} noValidate data-event-editor={id ?? 'new'}>
      {id && (
        <DrawerTools>
          <RowMenu
            label="More actions"
            items={[
              { label: 'Open event', onSelect: () => leave(() => onOpen(id)) },
              ...(event?.lumaUrl || (plan !== 'plus' && !d.noLuma) ? [{ label: 'Open handoff kit', onSelect: () => leave(() => onOpenKit(id)) }] : []),
              { label: 'Request design', onSelect: () => leave(() => onRequestDesign(id)) },
              { label: 'Delete event', danger: true, onSelect: () => onDelete(id) },
            ]}
          />
        </DrawerTools>
      )}
      <DrawerBody inert={creating}>
        <div class="fields">
          <Field id="ev-name" label="Event name" error={errors.name}>
            <input class="input" type="text" maxLength={200} value={d.name} onInput={set('name')} {...describe('ev-name', errors.name)} />
          </Field>
          <WhenFields
            value={d.when}
            tentative={d.tentative}
            from={d.tentativeFrom}
            to={d.tentativeTo}
            errors={errors}
            onWhen={(when) => setD({ ...d, when })}
            onRange={(range) => setD({ ...d, ...range })}
          />
          <div class="fields-2 is-place">
            <Field id="ev-location" label="Location" error={errors.location}>
              <input class="input" type="text" maxLength={200} value={d.location} onInput={set('location')} {...describe('ev-location', errors.location)} />
            </Field>
            <Field id="ev-host" label="Lead" error={errors.hostUserId} hint={event && !event.host ? 'Pick who leads this event.' : undefined}>
              <select
                class="select"
                value={d.hostUserId}
                onChange={set('hostUserId')}
                disabled={!canChangeHost}
                title={canChangeHost ? undefined : 'Changing the lead requires Organization settings or being the current lead.'}
                {...describe('ev-host', errors.hostUserId, !!event && !event.host)}
              >
                <option value="">Lead needed</option>
                {lookups.hosts.map((u) => (
                  <option value={u.id} key={u.id}>
                    {u.name}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          {/* On Luma Free a new event needs its link, or No Luma: never hidden in a section. */}
          {plan === 'free' && luma}
          <TeamPicker
            id="ev-teams"
            label="Host teams"
            teams={lookups.subteams}
            value={d.hostTeamIds}
            onChange={(ids) => setD({ ...d, hostTeamIds: ids })}
            error={errors.hostTeamIds}
            hint={event && !event.hostTeams.length ? 'Pick at least one.' : undefined}
            chips
          />
          <Folds>
            <Fold id="fold-details" title="Details" summary={details || 'Co-hosts, capacity, cover'} openOn={inDetails ? errors : null}>
              <OfficerPicker hosts={lookups.hosts} teamIds={d.hostTeamIds} value={d.hostOfficerIds} lead={d.hostUserId} onChange={(ids) => setD({ ...d, hostOfficerIds: ids })} error={errors.hostOfficerIds} />
              <div class="fields-2">
                <Field id="ev-capacity" label="Capacity" error={errors.capacity}>
                  <input
                    class="input"
                    type="number"
                    inputMode="numeric"
                    min={1}
                    max={100000}
                    step={1}
                    placeholder="No limit"
                    value={d.capacity}
                    onInput={set('capacity')}
                    {...describe('ev-capacity', errors.capacity)}
                  />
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
                <div class={`field${errors.cover ? ' field--error' : ''}`}>
                  <label class="field-label" for="ev-cover">
                    Cover image
                  </label>
                  <span class="file-pick">
                    <Icon name="upload" size={14} />
                    <span>{cover ? cover.name : shownCover ? 'Replace image' : 'Choose image'}</span>
                    <input
                      ref={fileRef}
                      id="ev-cover"
                      type="file"
                      accept="image/jpeg,image/png,image/webp"
                      onChange={pickCover}
                      aria-invalid={errors.cover ? true : undefined}
                      aria-describedby={errors.cover ? 'ev-cover-error' : 'ev-cover-hint'}
                    />
                  </span>
                  {errors.cover ? (
                    <p class="field-error" id="ev-cover-error">
                      {errors.cover}
                    </p>
                  ) : (
                    <p class="field-hint" id="ev-cover-hint">
                      {removeCover ? 'The cover is removed when you save.' : 'JPG, PNG or WebP, up to 5 MB'}
                    </p>
                  )}
                </div>
              </div>
              {shownCover && (
                <div class="event-cover-now">
                  <img class="event-cover" src={shownCover} alt={`Cover for ${d.name || 'this event'}`} />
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
                </div>
              )}
              {plan !== 'free' && luma}
            </Fold>
            <Fold id="fold-budget" title="Budget" summary={budgetSummary(detail)}>
              <BudgetSection detail={detail} leave={leave} />
            </Fold>
            <Fold id="fold-design" title="Design request" summary={designSummary(d.designNeed, requests)}>
              <DesignSection need={d.designNeed} savedNeed={savedNeed} canSkip={canSkipDesign} eventId={id} requests={requests} onNeed={(designNeed) => setD({ ...d, designNeed })} leave={leave} />
            </Fold>
          </Folds>
          <Field id="ev-description" label="Description" error={errors.description}>
            <RichText handle="menu" maxLength={5000} value={d.description} onChange={(description) => setD((cur) => ({ ...cur, description }))} onAdopt={(description) => setClean((cur) => ({ ...cur, description }))} presence={descLive} {...describe('ev-description', errors.description)} />
          </Field>
        </div>
      </DrawerBody>
      <DrawerFoot>
        <p role="status" id="ev-saved" class={said ? `drawer-foot-note notice notice--${said.tone}` : `drawer-foot-note${status === 'draft' ? ' is-draft' : ''}`}>
          {note.text}
          {id && note.go && (
            <>
              {' '}
              <button type="button" class="linkish" onClick={note.go === 'kit' ? () => leave(() => onOpenKit(id)) : showStatus}>
                {note.go === 'kit' ? 'Open handoff kit' : 'Show status'}
              </button>
            </>
          )}
        </p>
        <button class="btn" type="button" onClick={close} disabled={creating}>
          {event && !dirty ? 'Done' : 'Cancel'}
        </button>
        <button class="btn btn--primary" type="submit" disabled={busy}>
          {busy ? 'Saving…' : event ? 'Save changes' : 'Save draft'}
        </button>
      </DrawerFoot>
    </form>
  );
}
