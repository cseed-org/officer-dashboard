import type { ComponentChildren } from 'preact';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { api, isStorageUnavailable, STORAGE_UNAVAILABLE_MESSAGE } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import {
  ATTACHMENT_MAX_BYTES,
  ATTACHMENT_MIME_TYPES,
  type CurrentUser,
  type DesignFile,
  type DesignFileKind,
  type DesignRequestDetail as Detail,
  type DesignRequestItem,
  type DesignRequestResponse,
  type DesignStage,
  type UserSummary,
} from '../../../lib/contracts';
import { DELIVERY_QUESTION, DESIGN_LANES, dueText, LANE_LABEL, laneOf, skipsApproval, STAGE_LABEL } from '../../../lib/design';
import { bytes, firstName, fmtDate, fmtDateTime, fmtShort, todayPacific } from '../../../lib/format';
import { href } from '../../../lib/routes';
import { safeUrl } from '../../../lib/url';
import { useAsk } from '../../components/ask';
import { Confetti } from '../../components/Confetti';
import { DesignLinks } from '../../components/DesignLinks';
import { useDrawerForm } from '../../components/Drawer';
import { Icon } from '../../components/Icon';
import { describe, Field } from '../../components/kit';
import { Failed, useFieldBack, useSeen, useTell } from '../../components/panel';
import { errorMessage, ErrorState, Loading, Notice } from '../../components/states';
import { Due, eventDay, High, trouble } from './parts';
import { usePresence } from '../../../lib/live';
import { RichText } from '../../richtext/RichText';
import { RichTextView } from '../../richtext/RichTextView';

/** The one-click next step in the detail (the select in Designer actions still offers every move). */
const NEXT: Partial<Record<DesignStage, { to: DesignStage; label: string }>> = {
  new: { to: 'accepted', label: 'Accept request' },
  accepted: { to: 'in-progress', label: 'Start designing' },
  'in-progress': { to: 'in-review', label: 'Send to review' },
};

/** To do → Doing → Review → Done: filled up to the request's lane, which names its exact stage. */
function LaneSteps({ stage }: { stage: DesignStage }) {
  const at = DESIGN_LANES.indexOf(laneOf(stage));
  return (
    <div class="lane-steps" data-lane={laneOf(stage)} aria-label={`Stage: ${LANE_LABEL[laneOf(stage)]} (${STAGE_LABEL[stage]})`} role="img">
      {DESIGN_LANES.map((l, i) => (
        <span class={`lane-step${i <= at ? ' is-done' : ''}${i === at ? ' is-current' : ''}`} key={l}>
          <i aria-hidden="true" />
          <span aria-hidden="true">{i === at ? STAGE_LABEL[stage] : LANE_LABEL[l]}</span>
        </span>
      ))}
    </div>
  );
}

const KIND_ORDER: DesignFileKind[] = ['delivered', 'review', 'reference'];
const KIND_LABEL: Record<DesignFileKind, string> = { reference: 'Reference', review: 'Review version', delivered: 'Delivered file' };

/** What just happened to the request, said at the top of its panel. */
export type Flash = { tone: 'positive' | 'negative'; text: string };

/** The request drawer: brief, files, approval, designer actions and comments. */
export default function DesignRequestDetail({
  id,
  me,
  flash = null,
  onChanged,
  onShown,
  onEdit,
  onDeleted,
}: {
  id: string;
  me: CurrentUser;
  /** The form that just closed has something to say. */
  flash?: Flash | null;
  onChanged: () => void;
  /** The loaded request, for the panel's heading. */
  onShown?: (r: DesignRequestItem) => void;
  onEdit?: () => void;
  onDeleted: (title: string) => void;
}) {
  const state = useApi('designRequestDetail', { params: { id } });
  const loaded = state.status === 'ready' ? state.data.request : null;
  useEffect(() => {
    if (loaded) onShown?.(loaded);
  }, [loaded]);
  if (state.status === 'loading') return <Loading rows={8} label="Loading the request" />;
  if (state.status === 'error') return <ErrorState error={state.error} onRetry={state.reload} />;
  return (
    <Body
      data={state.data}
      me={me}
      flash={flash}
      onEdit={onEdit}
      onUpdate={(d) => {
        state.set(d);
        onChanged();
      }}
      onDeleted={onDeleted}
      onRefresh={() => {
        state.reload();
        onChanged();
      }}
    />
  );
}

function Body({ data, me, flash, onEdit, onUpdate, onDeleted, onRefresh }: { data: DesignRequestResponse; me: CurrentUser; flash: Flash | null; onEdit?: () => void; onUpdate: (d: DesignRequestResponse) => void; onDeleted: (title: string) => void; onRefresh: () => void }) {
  const r = data.request;
  const p = r.permissions;
  const briefLive = usePresence(`design:${r.id}`, 'brief');
  const refsLive = usePresence(`design:${r.id}`, 'references');
  const [busy, setBusy] = useState<string | null>(null);
  const locked = useRef(false);
  const ask = useAsk([r.id, r.title, r.stage, p]);
  const begin = (label: string) => { if (locked.current) return false; locked.current = true; setBusy(label); return true; };
  const end = () => { locked.current = false; setBusy(null); };
  const [message, setMessage] = useState<Flash | null>(flash);
  /** Why the last action failed, said by the button that was pressed. */
  const [failed, setFailed] = useState<{ at: Place; text: string } | null>(null);
  const failedAt = (at: Place) => failed?.at === at && <Failed>{failed.text}</Failed>;
  // A comment that isn't posted yet or a designer, stage or date that isn't saved: leaving the
  // panel asks first. While something saves the panel stays, so a failure is always seen.
  const [comment, setComment] = useState('');
  const [chosen, setChosen] = useState(false);
  const { leave } = useDrawerForm(!!comment.trim() || chosen, !!busy);
  /** The Done moment: the stage a request came from when it just landed in Done here (for Undo). */
  const [landed, setLanded] = useState<DesignStage | null>(null);

  const run: Run = async (label, fn, done, at = 'next') => {
    const from = r.stage;
    if (!begin(label)) return;
    setMessage(null);
    setFailed(null);
    setLanded(null);
    try {
      const res = await fn();
      onUpdate(res);
      if (res.request.stage === 'delivered' && from !== 'delivered') setLanded(from);
      setMessage({ tone: 'positive', text: done });
    } catch (err) {
      setFailed({ at, text: errorMessage(err) });
    } finally {
      end();
    }
  };
  const undoDelivery = async (to: DesignStage) => {
    if (!begin('Undoing…')) return;
    setLanded(null);
    setFailed(null);
    try {
      onUpdate(await api('designRequestMove', { params: { id: r.id }, body: { stage: to } }));
      setMessage({ tone: 'positive', text: `Delivery undone: back in ${STAGE_LABEL[to]}.` });
    } catch (err) {
      // Show the server's truth, not what we hoped for.
      setMessage(null);
      setFailed({ at: 'next', text: `Couldn't undo the delivery: ${errorMessage(err)}` });
      onRefresh();
    } finally {
      end();
    }
  };

  const move = (label: string, stage: DesignStage, done: string) => run(label, () => api('designRequestMove', { params: { id: r.id }, body: { stage } }), done);
  const remove = async () => {
    const withdraw = r.stage === 'new' && requesterIsMe;
    if (!(await ask({ title: withdraw ? `Withdraw “${r.title}”?` : `Delete “${r.title}” and its files and comments?`, confirm: withdraw ? 'Withdraw request' : 'Delete request', danger: true }))) return;
    if (!begin('Deleting…')) return;
    setMessage(null);
    setFailed(null);
    try {
      await api('designRequestDelete', { params: { id: r.id } });
      onDeleted(r.title);
    } catch (err) {
      end();
      setFailed({ at: 'manage', text: errorMessage(err) });
    }
  };

  const next = NEXT[r.stage];
  const files = [...r.files].sort((a, b) => KIND_ORDER.indexOf(a.kind) - KIND_ORDER.indexOf(b.kind));
  const has = (k: DesignFileKind) => r.files.some((f) => f.kind === k);
  const requesterIsMe = r.requester.id === me.id;
  const you = (u: UserSummary) => (u.id === me.id ? `${u.name} (you)` : u.name);
  // The approver's only move on a delivered request is taking the approval back (Undo), not designer work.
  const approverUndoOnly = r.stage === 'delivered' && p.moveTo.length === 1 && p.moveTo[0] === 'in-review' && !p.canAssign;
  const works = p.canAssign || (p.moveTo.length > 0 && !p.canRequestChanges && !approverUndoOnly);
  const wrong = trouble(r);

  return (
    <div class="design-detail" data-state="ready" data-design-detail={r.id} data-stage={r.stage}>
      <LaneSteps stage={r.stage} />

      {landed && r.stage === 'delivered' ? (
        <div class="notice notice--positive done-moment" role="status" data-done-moment>
          <Confetti />
          <span>{message?.text ?? 'Delivered.'}</span>
          {p.moveTo.includes(landed) && (
            <button type="button" class="linkish design-undo" disabled={!!busy} onClick={() => void undoDelivery(landed)}>
              Undo
            </button>
          )}
        </div>
      ) : (
        message && <Notice tone={message.tone}>{message.text}</Notice>
      )}
      {r.stage === 'in-review' && (
        <p class="design-approval" data-approval>
          {p.canApprove
            ? 'This version is waiting for your approval. Approving marks it delivered.'
            : `Waiting for ${firstName(r.requester.name)}, the requester, to approve this version. Approval is available only to the requester while in review.`}
        </p>
      )}
      {r.stage === 'delivered' && r.approvedBy && r.approvedAt && !landed && (
        <p class="design-approval is-approved">
          Approved by {r.approvedBy.name}, {fmtDateTime(r.approvedAt)}
        </p>
      )}

      {failedAt('next')}
      {/* The next step first, then the request's design file and folder. */}
      <div class="design-next-row">
        {next && p.moveTo.includes(next.to) && (
          <button type="button" class="btn btn--primary" disabled={!!busy} data-next-step onClick={() => move('Moving…', next.to, `Moved to ${STAGE_LABEL[next.to]}.`)}>
            {next.label}
          </button>
        )}
        {p.canApprove && (
          <button type="button" class="btn btn--primary" disabled={!!busy} onClick={() => run('Approving…', () => api('designRequestApprove', { params: { id: r.id } }), 'Approved and delivered. Thank you!')}>
            {busy === 'Approving…' ? busy : 'Approve this version'}
          </button>
        )}
        {p.canRequestChanges && (
          <button type="button" class="btn" disabled={!!busy} onClick={() => move('Sending back…', 'in-progress', 'Sent back to In progress. Add a comment with what to change.')}>
            Request changes
          </button>
        )}
        {/* No link data yet: an agent will fill these (see DesignLinks). */}
        <DesignLinks links={{}} title={r.title} />
      </div>

      {works && <DesignerActions r={r} designers={data.designers} me={me} busy={!!busy} run={run} onStep={onUpdate} onChosen={setChosen} failed={failedAt('worker')} />}
      {!p.canAssign && p.moveTo.length === 0 && <p class="tidy-note">Only designers and owners can move requests. The requester can approve or request changes during review.</p>}

      <dl class="design-facts">
        <div>
          <dt>Asked for by</dt>
          <dd>{you(r.requester)}</dd>
        </div>
        {!works && (
          <div>
            <dt>Designer</dt>
            <dd>{r.assignee ? you(r.assignee) : 'Nobody yet'}</dd>
          </div>
        )}
        <div>
          <dt>Due</dt>
          <dd>
            <Due item={r}>{dueText(r, todayPacific(), fmtDate)}</Due>
            {r.urgency === 'high' && (
              <>
                {' '}
                <High />
              </>
            )}
          </dd>
        </div>
        <div>
          <dt>{r.event || !r.program ? 'Event' : 'Program'}</dt>
          <dd>
            {r.event ? (
              <>
                <a href={href.event(r.event.id)}>{r.event.name}</a>, {eventDay(r.event)}
              </>
            ) : (
              (r.program ?? 'Not linked')
            )}
            {wrong && <span class="design-trouble"> {wrong}</span>}
          </dd>
        </div>
        <div>
          <dt>Sizes</dt>
          <dd>{r.formats || 'Not specified'}</dd>
        </div>
      </dl>
      {failedAt('manage')}
      {(p.canEdit || p.canDelete) && (
        <div class="design-actions">
          {p.canEdit && onEdit && (
            <button type="button" class="btn btn--small" onClick={() => leave(onEdit)} disabled={!!busy}>
              Edit request
            </button>
          )}
          {p.canDelete && (
            <button type="button" class="btn btn--small btn--danger" disabled={!!busy} onClick={() => void remove()}>
              {r.stage === 'new' && requesterIsMe ? 'Withdraw request' : 'Delete request'}
            </button>
          )}
        </div>
      )}

      <section aria-labelledby="dr-brief-h">
        <h3 class="tidy-h" id="dr-brief-h">
          Brief
        </h3>
        <RichTextView value={r.brief} presence={briefLive} />
      </section>
      <section aria-labelledby="dr-refs-h">
        <h3 class="tidy-h" id="dr-refs-h">
          References
        </h3>
        <RichTextView value={r.references} presence={refsLive} empty={<p class="tidy-note">No references yet.</p>} />
      </section>
      <section aria-labelledby="dr-files-h">
        <h3 class="tidy-h" id="dr-files-h">
          Files
        </h3>
        <FileList files={files} label="Files" />
        {r.stage === 'in-review' && !has('review') ? (
          <p class="tidy-note">The designer hasn't attached a version yet; check the comments.</p>
        ) : r.stage === 'delivered' && !has('delivered') ? (
          <p class="tidy-note">No delivered files attached.</p>
        ) : (
          files.length === 0 && <p class="tidy-note">No files yet.</p>
        )}
        {p.uploadKinds.length > 0 && <Upload r={r} kinds={p.uploadKinds} onUpdate={onUpdate} mutation={{ busy: !!busy, begin, end }} />}
      </section>

      <Comments r={r} me={me} body={comment} setBody={setComment} onUpdate={onUpdate} mutation={{ busy: !!busy, begin, end }} />
    </div>
  );
}

function FileList({ files, label }: { files: DesignFile[]; label: string }) {
  if (!files.length) return null;
  return (
    <ul class="design-files" aria-label={label}>
      {files.map((f) => (
        <li key={f.id} title={`${f.filename}: ${f.uploadedBy.name}, ${fmtDateTime(f.createdAt)}`}>
          <Icon name="file" size={14} />
          <a class="file-name" href={safeUrl(f.url) ?? '#'} rel="noopener noreferrer" download={f.filename}>
            {f.filename}
          </a>
          <span class="file-meta">
            {KIND_LABEL[f.kind]} · {bytes(f.sizeBytes)} · {f.uploadedBy.name}, {fmtShort(f.createdAt)}
          </span>
        </li>
      ))}
    </ul>
  );
}

/** The panel's groups of buttons: next step, designer actions, edit and delete. */
type Place = 'next' | 'worker' | 'manage';
type Run = (label: string, fn: () => Promise<DesignRequestResponse>, done: string, at?: Place) => Promise<void>;

/** Designer, stage and (for whoever may edit) the due date: an explicit alternative to dragging. */
function DesignerActions({
  r,
  designers,
  me,
  busy,
  run,
  onStep,
  onChosen,
  failed,
}: {
  r: Detail;
  designers: UserSummary[];
  me: CurrentUser;
  busy: boolean;
  run: Run;
  onStep: (d: DesignRequestResponse) => void;
  /** Something is chosen here that isn't saved yet. */
  onChosen: (on: boolean) => void;
  failed: ComponentChildren;
}) {
  const p = r.permissions;
  const ask = useAsk([r.id, r.stage, r.assignee?.id, r.dueDate, p]);
  const [assignee, setAssignee] = useState(r.assignee?.id ?? '');
  const [stage, setStage] = useState<DesignStage>(r.stage);
  const [due, setDue] = useState(r.dueDate ?? '');
  // Each follows its own server value, so a partial update keeps the other choices. Before the paint, or opening would undo a choice made at once.
  useLayoutEffect(() => setAssignee(r.assignee?.id ?? ''), [r.assignee?.id]);
  useLayoutEffect(() => setStage(r.stage), [r.stage]);
  useLayoutEffect(() => setDue(r.dueDate ?? ''), [r.dueDate]);

  const options = designers.filter((d) => p.canAssign || d.id === me.id || d.id === r.assignee?.id);
  // Whoever has the request is named here, also after leaving the design team.
  if (r.assignee && !options.some((d) => d.id === r.assignee!.id)) options.unshift(r.assignee);
  const changed = assignee !== (r.assignee?.id ?? '') || stage !== r.stage || due !== (r.dueDate ?? '');
  useTell(changed, onChosen);
  useFieldBack(due !== (r.dueDate ?? '') ? 'dr-due-now' : stage !== r.stage ? 'dr-stage' : 'dr-assignee', !!failed && !busy);
  const meDesigner = designers.some((d) => d.id === me.id);
  const current = r.assignee?.id ?? '';
  // Past New a card keeps its designer, so "Unassigned + New" moves first, then unassigns.
  const unassignAfterMove = !assignee && current !== '' && stage === 'new' && r.stage !== 'new';
  const apply = async () => {
    if (skipsApproval(r.stage, stage) && !(await ask(DELIVERY_QUESTION))) return;
    const done = [
      assignee !== current ? (assignee ? `Assigned to ${designers.find((d) => d.id === assignee)?.name ?? 'the designer'}` : 'Unassigned') : '',
      stage !== r.stage ? `Moved to ${STAGE_LABEL[stage]}` : '',
      due !== (r.dueDate ?? '') ? (due ? `Due ${fmtDate(due)}` : 'Due date removed') : '',
    ].filter(Boolean);
    return run(
      'Updating…',
      async () => {
        let res: DesignRequestResponse | null = null;
        // Show each step that landed even if a later one fails.
        const step = async (p: Promise<DesignRequestResponse>) => {
          res = await p;
          onStep(res);
        };
        // The date first: a delivered request can no longer be edited.
        if (due !== (r.dueDate ?? '')) await step(api('designRequestUpdate', { params: { id: r.id }, body: { dueDate: due || null } }));
        if (assignee !== current && !unassignAfterMove) await step(api('designRequestAssign', { params: { id: r.id }, body: { assigneeId: assignee || null } }));
        if (stage !== r.stage) await step(api('designRequestMove', { params: { id: r.id }, body: { stage, confirmDeliveryOverride: stage === 'delivered' } }));
        if (unassignAfterMove) await step(api('designRequestAssign', { params: { id: r.id }, body: { assigneeId: null } }));
        return res!;
      },
      `${done.join('. ')}.`,
      'worker',
    );
  };

  const keepsDesigner = !me.isOwner && stage !== 'new' && !assignee;
  return (
    <section class="design-worker" aria-label="Designer, stage and due date" data-designer-actions>
      <div class="design-worker-fields">
        <Field id="dr-assignee" label="Designer">
          <select class="select" {...describe('dr-assignee')} aria-describedby={keepsDesigner ? 'dr-worker-hint' : undefined} value={assignee} disabled={busy || !p.canAssign} onChange={(e) => setAssignee(e.currentTarget.value)}>
            <option value="">Nobody yet</option>
            {options.map((d) => (
              <option value={d.id} key={d.id}>
                {d.name}
                {d.id === me.id ? ' (you)' : ''}
              </option>
            ))}
          </select>
        </Field>
        <Field id="dr-stage" label="Stage">
          <select class="select" id="dr-stage" value={stage} disabled={busy || p.moveTo.length === 0} onChange={(e) => setStage(e.currentTarget.value as DesignStage)}>
            <option value={r.stage}>{STAGE_LABEL[r.stage]}</option>
            {p.moveTo.map((s) => (
              <option value={s} key={s}>
                {STAGE_LABEL[s]}
              </option>
            ))}
          </select>
        </Field>
        {p.canEdit && (
          <Field id="dr-due-now" label="Due">
            <input class="input" id="dr-due-now" type="date" value={due} disabled={busy} onInput={(e) => setDue(e.currentTarget.value)} />
          </Field>
        )}
      </div>
      {keepsDesigner && (
        <p class="tidy-note" id="dr-worker-hint">
          {current ? 'Work past New keeps a designer: move it to New to unassign.' : 'Work past New needs a designer; moving it assigns you.'}
        </p>
      )}
      {failed}
      {changed ? (
        <button type="button" class="btn btn--primary" disabled={busy || (stage !== r.stage || assignee !== current ? keepsDesigner && (current !== '' || !meDesigner) : false)} onClick={() => void apply()}>
          Update request
        </button>
      ) : (
        p.canAssignSelf && (
          <button type="button" class="btn" disabled={busy} onClick={() => run('Assigning…', () => api('designRequestAssign', { params: { id: r.id }, body: { assigneeId: me.id } }), 'Assigned to you.', 'worker')}>
            Assign to me
          </button>
        )
      )}
    </section>
  );
}

type Mutation = { busy: boolean; begin: (label: string) => boolean; end: () => void };

function Upload({ r, kinds, onUpdate, mutation }: { mutation: Mutation; r: Detail; kinds: DesignFileKind[]; onUpdate: (d: DesignRequestResponse) => void }) {
  const [chosen, setKind] = useState<DesignFileKind>(kinds.includes('review') && (r.stage === 'in-review' || r.stage === 'in-progress') ? 'review' : kinds[0]!);
  // Allowed kinds shrink on delivery; never send one that is no longer offered.
  const kind = kinds.includes(chosen) ? chosen : kinds[0]!;
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const upload = async (list: FileList | null) => {
    if (!list?.length || !mutation.begin('Uploading…')) return;
    setBusy(true);
    setMsg(null);
    let ok = 0;
    const problems: string[] = [];
    for (const file of Array.from(list)) {
      if (!(ATTACHMENT_MIME_TYPES as readonly string[]).includes(file.type) || file.size > ATTACHMENT_MAX_BYTES) {
        problems.push(`${file.name}: use PDF, PNG, JPEG, WebP or HEIC up to ${bytes(ATTACHMENT_MAX_BYTES)}.`);
        continue;
      }
      const form = new FormData();
      form.set('kind', kind);
      form.set('file', file);
      try {
        onUpdate(await api('designRequestUpload', { params: { id: r.id }, body: form }));
        ok++;
      } catch (err) {
        problems.push(isStorageUnavailable(err) ? STORAGE_UNAVAILABLE_MESSAGE : `${file.name}: ${errorMessage(err)}`);
        if (isStorageUnavailable(err)) break;
      }
    }
    setBusy(false);
    mutation.end();
    if (problems.length) setMsg({ ok: false, text: problems.join(' ') });
    else if (ok) setMsg({ ok: true, text: `${ok === 1 ? 'File' : `${ok} files`} added.` });
  };
  return (
    <div class="design-upload">
      {msg && !msg.ok && <Failed>{msg.text}</Failed>}
      <div class="design-upload-row">
        {kinds.length > 1 && (
          <select class="select" id="dr-upload-kind" aria-label="File type" value={kind} onChange={(e) => setKind(e.currentTarget.value as DesignFileKind)}>
            {kinds.map((k) => (
              <option value={k} key={k}>
                {KIND_LABEL[k]}
              </option>
            ))}
          </select>
        )}
        <span class="file-pick">
          <Icon name="upload" size={14} />
          <span>{busy ? 'Uploading…' : 'Add files'}</span>
          <input
            id="dr-upload-file"
            aria-label="Add files"
            aria-describedby="dr-upload-hint"
            type="file"
            multiple
            accept={ATTACHMENT_MIME_TYPES.join(',')}
            disabled={mutation.busy}
            onChange={(e) => {
              void upload(e.currentTarget.files);
              e.currentTarget.value = '';
            }}
          />
        </span>
      </div>
      <p class="tidy-note" id="dr-upload-hint">
        PDF, PNG, JPEG, WebP or HEIC, up to {bytes(ATTACHMENT_MAX_BYTES)} each.
      </p>
      {busy && (
        <p class="visually-hidden" role="status">
          Uploading…
        </p>
      )}
      {msg?.ok && <Notice tone="positive">{msg.text}</Notice>}
    </div>
  );
}

function Comments({ r, me, body, setBody, onUpdate, mutation }: { mutation: Mutation; r: Detail; me: CurrentUser; body: string; setBody: (v: string) => void; onUpdate: (d: DesignRequestResponse) => void }) {
  const commentLive = usePresence(`design:${r.id}`, 'comment', { overwrites: false });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | undefined>();
  useSeen('dr-comment-error', error);
  useFieldBack('dr-comment', !!error && !busy);
  return (
    <section aria-labelledby="dr-comments-h">
      <h3 class="tidy-h" id="dr-comments-h">
        Comments
      </h3>
      {r.comments.length > 0 && (
        <ol class="timeline" aria-label="Comments">
          {r.comments.map((c) => (
            <li key={c.id}>
              <span class="timeline-title">
                {c.author.id === me.id ? `${c.author.name} (you)` : c.author.name}
                {c.author.id === r.requester.id ? ' · requester' : c.author.id === r.assignee?.id ? ' · designer' : ''}
              </span>
              <span class="timeline-meta">{fmtDateTime(c.createdAt)}</span>
              <RichTextView value={c.body} />
            </li>
          ))}
        </ol>
      )}
      <form
        class="design-comment"
        noValidate
        onSubmit={async (e) => {
          e.preventDefault();
          if (!body.trim()) {
            setError('Write a comment first.');
            document.getElementById('dr-comment')?.focus();
            return;
          }
          if (!mutation.begin('Posting…')) return;
          setBusy(true);
          setError(undefined);
          try {
            onUpdate(await api('designRequestComment', { params: { id: r.id }, body: { body } }));
            setBody('');
          } catch (err) {
            setError(errorMessage(err)); // the text stays in the box
          } finally {
            setBusy(false);
            mutation.end();
          }
        }}
      >
        <Field id="dr-comment" label="Add a comment" error={error}>
          <RichText size="short" {...describe('dr-comment', error)} value={body} maxLength={4000} disabled={busy} onChange={setBody} presence={commentLive} />
        </Field>
        <button type="submit" class="btn" disabled={mutation.busy}>
          {busy ? 'Posting…' : 'Post comment'}
        </button>
      </form>
    </section>
  );
}
