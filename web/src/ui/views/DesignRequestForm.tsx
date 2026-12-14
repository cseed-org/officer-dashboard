import { flattenError } from 'zod';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { api, fieldErrors as apiFieldErrors, isStorageUnavailable } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import {
  ATTACHMENT_MAX_BYTES,
  ATTACHMENT_MIME_TYPES,
  DESIGN_TYPES,
  DesignRequestCreateRequest,
  type DesignRequestDetail,
  type DesignRequestDraft,
  type DesignRequestUpdateRequest,
  type DesignType,
  type LookupsResponse,
} from '../../lib/contracts';
import { TYPE_LABEL } from '../../lib/design';
import { bytes, eventMillis, fmtEventDate, plural } from '../../lib/format';
import { DrawerBody, DrawerFoot, useDrawerForm } from '../components/Drawer';
import { Fold, Folds } from '../components/Fold';
import { Icon } from '../components/Icon';
import { describe, Field } from '../components/kit';
import { errorMessage, ErrorState, Loading, Notice } from '../components/states';
import { usePresence } from '../../lib/live';
import { RichText } from '../richtext/RichText';

interface FormState {
  title: string;
  type: DesignType;
  link: string; // event id, PROGRAM, or ''
  program: string;
  dueDate: string;
  urgency: 'normal' | 'high';
  formats: string;
  brief: string;
  references: string;
}

const PROGRAM = '__program';
const DRAFT_KEY = 'cseed-design-draft';
const FRIENDLY: Record<string, string> = {
  title: 'Give the request a short title.',
  brief: 'Describe what you need: the message, the audience and anything that must appear.',
  dueDate: 'Use a valid date.',
  eventId: 'Pick an event from the list.',
};

const empty: FormState = { title: '', type: 'poster', link: '', program: '', dueDate: '', urgency: 'normal', formats: '', brief: '', references: '' };

function fromRequest(r: DesignRequestDetail): FormState {
  return {
    title: r.title, type: r.type, link: r.event ? r.event.id : r.program ? PROGRAM : '', program: r.program ?? '', dueDate: r.dueDate ?? '',
    urgency: r.urgency, formats: r.formats, brief: r.brief, references: r.references,
  };
}

function fromDraft(d: DesignRequestDraft): FormState {
  return { ...empty, title: d.title, type: d.type, link: d.eventId, dueDate: d.dueDate ?? '', urgency: d.urgency, formats: d.formats, brief: d.brief };
}

function toBody(f: FormState) {
  return {
    title: f.title,
    type: f.type,
    formats: f.formats,
    dueDate: f.dueDate || null,
    urgency: f.urgency,
    brief: f.brief,
    references: f.references,
    eventId: f.link && f.link !== PROGRAM ? f.link : null,
    program: f.link === PROGRAM && f.program.trim() ? f.program : null,
  };
}

/** What an edit changed. The event and the program are one choice here, so they go together. */
function changes(from: FormState, body: DesignRequestCreateRequest): DesignRequestUpdateRequest {
  const a = toBody(from);
  const linked = a.eventId !== body.eventId || a.program !== body.program;
  return Object.fromEntries(Object.entries(body).filter(([k, v]) => (k === 'eventId' || k === 'program' ? linked : v !== a[k as keyof typeof a])));
}

const readDraft = (userId: string): FormState | null => {
  try {
    sessionStorage.removeItem(DRAFT_KEY);
    const raw = sessionStorage.getItem(`${DRAFT_KEY}:${userId}`);
    return raw ? { ...empty, ...(JSON.parse(raw) as Partial<FormState>) } : null;
  } catch {
    return null;
  }
};
const writeDraft = (userId: string, f: FormState | null) => {
  try {
    if (f) sessionStorage.setItem(`${DRAFT_KEY}:${userId}`, JSON.stringify(f));
    else sessionStorage.removeItem(`${DRAFT_KEY}:${userId}`);
  } catch {
    /* storage blocked: the form state still lives in memory */
  }
};

export interface Created {
  request: DesignRequestDetail;
  uploadFailed: number;
  storageOff: boolean;
}

/** A new request's text, kept across reloads and lost connections until it is sent or dropped. */
export const dropDraft = (userId: string) => writeDraft(userId, null);

type FormProps = { lookups: LookupsResponse; initial: FormState; editing?: DesignRequestDetail | undefined; note?: string; onDone: (r: Created) => void };

/**
 * A new request (optionally prefilled from an event) or, with `editId`, an existing one. Both
 * live in the page's address (`?new=1`, `?edit=<id>`), so leaving always asks about unsaved text.
 */
export default function DesignRequestForm({ eventId, editId, userId, onDraft, onDone }: {
  userId: string;
  eventId?: string | undefined;
  editId?: string | null;
  /** The form now shows the kept draft: closing it drops that text. */
  onDraft: () => void;
  onDone: (r: Created) => void;
}) {
  const lookups = useApi('lookups');
  const drafting = lookups.status === 'ready' && !editId && !eventId;
  useLayoutEffect(() => {
    if (drafting) onDraft();
  }, [drafting]);
  if (lookups.status === 'loading') return <Waiting label="Loading the form" />;
  if (lookups.status === 'error') return <Failed error={lookups.error} onRetry={lookups.reload} />;
  const common = { lookups: lookups.data, onDone };
  if (editId) return <EditRequest key={editId} id={editId} {...common} />;
  if (eventId) return <FromEvent key={eventId} eventId={eventId} {...common} />;
  return <Form key={userId} draftOf={userId} initial={empty} {...common} />;
}

const Waiting = ({ label }: { label: string }) => (
  <DrawerBody>
    <Loading rows={8} label={label} />
  </DrawerBody>
);
const Failed = (props: { error: unknown; onRetry: () => void }) => (
  <DrawerBody>
    <ErrorState {...props} />
  </DrawerBody>
);

type Loaded = Pick<FormProps, 'lookups' | 'onDone'>;

function EditRequest({ id, ...common }: Loaded & { id: string }) {
  const state = useApi('designRequestDetail', { params: { id } });
  if (state.status === 'loading') return <Waiting label="Loading the request" />;
  if (state.status === 'error') return <Failed error={state.error} onRetry={state.reload} />;
  const r = state.data.request;
  if (!r.permissions.canEdit)
    return (
      <DrawerBody>
        <Notice tone="attention">{r.stage === 'delivered' ? 'This request is delivered, so it can no longer be edited.' : 'Only the person who asked and owners can edit this request.'}</Notice>
      </DrawerBody>
    );
  return <Form editing={r} initial={fromRequest(r)} {...common} />;
}

function FromEvent({ eventId, ...common }: Loaded & { eventId: string }) {
  const draft = useApi('designRequestDraftFromEvent', { params: { id: eventId } });
  if (draft.status === 'loading') return <Waiting label="Preparing the request from the event" />;
  if (draft.status === 'error') return <Form initial={{ ...empty, link: eventId }} note={`Couldn't prefill from that event: ${errorMessage(draft.error)} Fill in the brief below.`} {...common} />;
  return <Form initial={fromDraft(draft.data.draft)} {...common} />;
}

/** `draftOf`: keep an unsent new request of this person across reloads and lost connections. */
function Form({ draftOf, lookups, editing, initial, note, onDone }: FormProps & { draftOf?: string }) {
  const [clean, setClean] = useState<FormState>(initial);
  const [f, setF] = useState<FormState>(() => (draftOf && readDraft(draftOf)) || initial);
  const [files, setFiles] = useState<File[]>([]);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState<string | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const set = <K extends keyof FormState>(k: K, v: FormState[K]) => setF((s) => ({ ...s, [k]: v }));
  const briefLive = usePresence(editing ? `design:${editing.id}` : null, 'brief');
  const refsLive = usePresence(editing ? `design:${editing.id}` : null, 'references');

  const dirty = files.length > 0 || JSON.stringify(f) !== JSON.stringify(clean);
  // While it saves, the form stays open and takes no typing: what is typed then would be lost.
  const { close } = useDrawerForm(dirty, !!busy);
  // A layout effect: its cleanup runs as the form goes, a plain effect's only after the next paint.
  const alive = useRef(true);
  useLayoutEffect(() => () => void (alive.current = false), []);

  useEffect(() => {
    if (draftOf) writeDraft(draftOf, f);
  }, [f, draftOf]);

  // After a refused save the first field with a mistake takes the focus (its section opens).
  const form = useRef<HTMLFormElement>(null);
  const [refused, setRefused] = useState(0);
  useEffect(() => {
    if (!refused) return;
    const frame = requestAnimationFrame(() => requestAnimationFrame(() => form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()));
    return () => cancelAnimationFrame(frame);
  }, [refused]);

  // Newest first; an undated (tentative) event sorts by the first day of its range.
  const events = lookups.events.slice().sort((a, b) => (eventMillis(b) || 0) - (eventMillis(a) || 0));
  const linkedMissing = f.link && f.link !== PROGRAM && !events.some((e) => e.id === f.link);

  const addFiles = (list: FileList | null) => {
    if (!list) return;
    const next = [...files];
    const problems: string[] = [];
    for (const file of Array.from(list)) {
      if (!(ATTACHMENT_MIME_TYPES as readonly string[]).includes(file.type)) problems.push(`${file.name}: use PDF, PNG, JPEG, WebP or HEIC`);
      else if (file.size > ATTACHMENT_MAX_BYTES) problems.push(`${file.name} is ${bytes(file.size)}; the limit is ${bytes(ATTACHMENT_MAX_BYTES)}`);
      else if (next.length >= 10) problems.push('Up to 10 files at a time');
      else if (!next.some((x) => x.name === file.name && x.size === file.size)) next.push(file);
    }
    setFiles(next);
    setErrors((e) => {
      const { files: _drop, ...rest } = e;
      return problems.length ? { ...rest, files: problems.join('. ') + '.' } : rest;
    });
  };

  const showErrors = (e: Record<string, string>) => {
    setErrors(e);
    if (Object.keys(e).length) setRefused((n) => n + 1);
  };

  const save = async () => {
    setFailure(null);
    const parsed = DesignRequestCreateRequest.safeParse(toBody(f));
    if (!parsed.success) {
      const flat = flattenError(parsed.error).fieldErrors as Record<string, string[] | undefined>;
      const e: Record<string, string> = {};
      for (const k of Object.keys(flat)) if (flat[k]?.length) e[k] = FRIENDLY[k] ?? flat[k]![0]!;
      if (f.link === PROGRAM && !f.program.trim()) e.program = 'Name the program, or choose None.';
      return showErrors(e);
    }
    if (f.link === PROGRAM && !f.program.trim()) return showErrors({ program: 'Name the program, or choose None.' });
    const edit = changes(clean, parsed.data);
    // "Keep yours" after a colleague's save: the text goes even when it is back to what the form opened with.
    if ((briefLive?.lastSaved()?.text ?? f.brief) !== f.brief) edit.brief = parsed.data.brief;
    if ((refsLive?.lastSaved()?.text ?? f.references) !== f.references) edit.references = parsed.data.references;
    setErrors({});
    setBusy(editing ? 'Saving…' : 'Sending…');
    try {
      let { request } = editing ? await api('designRequestUpdate', { params: { id: editing.id }, body: edit }) : await api('designRequestCreate', { body: parsed.data });
      // Sent: a reload while the files upload must not bring the text back to be sent again.
      if (draftOf) writeDraft(draftOf, null);
      briefLive?.saved(request.brief);
      refsLive?.saved(request.references ?? '');
      let failed = 0;
      let storageOff = false;
      for (const [i, file] of files.entries()) {
        setBusy(`Uploading ${i + 1} of ${files.length}…`);
        const form = new FormData();
        form.set('kind', 'reference');
        form.set('file', file);
        try {
          request = (await api('designRequestUpload', { params: { id: request.id }, body: form })).request;
        } catch (err) {
          failed++;
          if (isStorageUnavailable(err)) {
            storageOff = true;
            failed = files.length - i;
            break;
          }
        }
      }
      if (!alive.current) return;
      setClean(f);
      setFiles([]);
      setBusy(null);
      onDone({ request, uploadFailed: failed, storageOff });
    } catch (err) {
      setBusy(null);
      const fe = apiFieldErrors(err);
      setFailure(`${errorMessage(err)} Your brief is still here; try again when you're ready.`);
      showErrors(Object.fromEntries(Object.keys(fe).map((k) => [k, FRIENDLY[k] ?? fe[k]!])));
    }
  };

  const inFold = !!(errors.references || errors.files);
  const folded = [files.length > 0 && plural(files.length, 'file'), f.references.trim() && 'references added'].filter(Boolean).join(', ');
  const said = failure ?? (Object.keys(errors).length ? 'Fix the highlighted fields, then try again.' : null);

  return (
    <form
      class="drawer-form"
      ref={form}
      noValidate
      aria-busy={busy ? 'true' : undefined}
      data-design-form
      onSubmit={(e) => {
        e.preventDefault();
        if (!busy) void save();
      }}
    >
      <DrawerBody inert={!!busy}>
        <div class="fields">
          {note && <Notice tone="attention">{note}</Notice>}
          <Field id="dr-title" label="Title" error={errors.title}>
            <input class="input" {...describe('dr-title', errors.title)} value={f.title} maxLength={200} placeholder="Venture night poster" onInput={(e) => set('title', e.currentTarget.value)} />
          </Field>
          <fieldset class="fieldset team-picker" id="dr-type">
            <legend class="field-label">Type</legend>
            <div class="team-chips">
              {DESIGN_TYPES.map((t) => (
                <label class="team-chip" key={t}>
                  <input type="radio" name="dr-type" value={t} checked={f.type === t} onChange={() => set('type', t)} />
                  {TYPE_LABEL[t]}
                </label>
              ))}
            </div>
          </fieldset>
          <div class="fields-2">
            <Field id="dr-link" label="Event or program" error={errors.eventId}>
              <select class="select" {...describe('dr-link', errors.eventId)} value={f.link} onChange={(e) => set('link', e.currentTarget.value)}>
                <option value="">None</option>
                {linkedMissing && editing?.event && <option value={f.link}>{editing.event.name}</option>}
                <option value={PROGRAM}>A program (not an event)…</option>
                {events.map((ev) => (
                  <option value={ev.id} key={ev.id}>
                    {ev.name} · {fmtEventDate(ev)}
                  </option>
                ))}
              </select>
            </Field>
            <Field id="dr-due" label="Needed by" error={errors.dueDate} hint="Leave a week for design and review.">
              <input class="input" type="date" {...describe('dr-due', errors.dueDate, true)} value={f.dueDate} onInput={(e) => set('dueDate', e.currentTarget.value)} />
            </Field>
          </div>
          {f.link === PROGRAM && (
            <Field id="dr-program" label="Program name" error={errors.program}>
              <input class="input" {...describe('dr-program', errors.program)} value={f.program} maxLength={200} placeholder="Mentorship" onInput={(e) => set('program', e.currentTarget.value)} />
            </Field>
          )}
          <Field id="dr-formats" label="Sizes" error={errors.formats}>
            <input class="input" {...describe('dr-formats', errors.formats)} value={f.formats} maxLength={500} placeholder="A3 print PDF; 1080 × 1350 PNG" onInput={(e) => set('formats', e.currentTarget.value)} />
          </Field>
          <label class="check">
            <input type="checkbox" id="dr-urgency" checked={f.urgency === 'high'} onChange={(e) => set('urgency', e.currentTarget.checked ? 'high' : 'normal')} />
            High urgency: the date cannot move
          </label>
          <Field id="dr-brief" label="Brief" error={errors.brief} hint="The message, the audience, and anything that must appear (date, place, QR code, sponsors).">
            <RichText handle="menu" {...describe('dr-brief', errors.brief, true)} value={f.brief} maxLength={4000} onChange={(v) => set('brief', v)} onAdopt={(v) => setClean((c) => ({ ...c, brief: v }))} presence={briefLive} />
          </Field>
          <Folds>
            <Fold id="fold-refs" title="References and files" summary={folded || 'None yet'} openOn={inFold ? errors : null}>
              <Field id="dr-refs" label="References" error={errors.references} hint="Templates, links or past work to follow.">
                <RichText size="short" {...describe('dr-refs', errors.references, true)} value={f.references} maxLength={4000} onChange={(v) => set('references', v)} onAdopt={(v) => setClean((c) => ({ ...c, references: v }))} presence={refsLive} />
              </Field>
              <Field id="dr-files" label="Files" error={errors.files} hint={`Copy, logos or examples. PDF, PNG, JPEG, WebP or HEIC, up to ${bytes(ATTACHMENT_MAX_BYTES)} each.`}>
                <span class="file-pick">
                  <Icon name="upload" size={14} />
                  <span>Choose files</span>
                  <input
                    type="file"
                    multiple
                    accept={ATTACHMENT_MIME_TYPES.join(',')}
                    {...describe('dr-files', errors.files, true)}
                    onChange={(e) => {
                      addFiles(e.currentTarget.files);
                      e.currentTarget.value = '';
                    }}
                  />
                </span>
              </Field>
              {files.length > 0 && (
                <ul class="files" aria-label="Files to upload">
                  {files.map((file, i) => (
                    <li key={`${file.name}-${file.size}`}>
                      <span class="file-name">{file.name}</span>
                      <span class="file-meta">{bytes(file.size)}</span>
                      <button type="button" class="linkish linkish--danger" onClick={() => setFiles(files.filter((_, j) => j !== i))} aria-label={`Remove ${file.name}`}>
                        Remove
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </Fold>
          </Folds>
        </div>
      </DrawerBody>
      <DrawerFoot>
        <p role="status" class={`drawer-foot-note${said ? ' notice notice--negative' : editing ? '' : ' is-draft'}`}>
          {said ?? (editing ? '' : 'The design team gets it right away.')}
        </p>
        <button type="button" class="btn" onClick={close} disabled={!!busy}>
          Cancel
        </button>
        <button type="submit" class="btn btn--primary" disabled={!!busy}>
          {busy ?? (editing ? 'Save changes' : 'Send request')}
        </button>
      </DrawerFoot>
    </form>
  );
}
