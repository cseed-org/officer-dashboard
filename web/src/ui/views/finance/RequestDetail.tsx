import type { ComponentChildren } from 'preact';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { ATTACHMENT_MAX_BYTES, ATTACHMENT_MIME_TYPES } from '../../../core/constants';
import type { PurchaseRequestDetail } from '../../../lib/contracts';
import type { PurchaseStatus } from '../../../lib/domain';
import { api, isStorageUnavailable, STORAGE_UNAVAILABLE_MESSAGE } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { useAsk } from '../../components/ask';
import { DrawerTools, useDrawerForm } from '../../components/Drawer';
import { Icon } from '../../components/Icon';
import { describe, Field, StatusBadge } from '../../components/kit';
import { Failed, useFieldBack, useSeen, useTell } from '../../components/panel';
import { RowMenu } from '../../components/people';
import { ErrorState, errorMessage, Loading, Notice } from '../../components/states';
import { bytes, cap, safeUrl, dollarsToCents, fmtDate, fmtDateTime, formatCents, FUNCTIONAL_LABEL, TYPE_LABEL } from '../../../lib/format';
import { FileDrop } from './RequestForm';
import { href } from '../../../lib/routes';
import { OtherApproverNotice, SettlementHoldNotice } from '../../components/SettlementHoldNotice';
import { DueDate } from '../../components/DueDate';
import { pacificToday } from '../../../lib/calendar';
import { usePresence } from '../../../lib/live';
import { RichText } from '../../richtext/RichText';
import { RichTextView } from '../../richtext/RichTextView';

export interface Flash {
  created?: 'submitted' | 'draft' | null;
  uploadFailed?: number;
  storageOff?: boolean;
}

/** One-line summary under the title: what it costs and where it is. */
export function RequestSummary({ r }: { r: PurchaseRequestDetail }) {
  return (
    <p class="page-sub detail-sub">
      <span class="mono">#{r.number}</span> · {cap(TYPE_LABEL[r.type])} · {r.requester.name} · {r.vendor} · <strong>{formatCents(r.totalCents)}</strong> <StatusBadge status={r.status} full />
    </p>
  );
}

/**
 * Request detail (in the /finance pop-up): decision, settlement and other actions,
 * facts, receipts and the timeline. `onChanged` lets the list behind it refresh.
 */
export default function RequestDetail({
  id,
  meId,
  canApprove = false,
  flash = {},
  onTitle,
  onChanged,
  onDeleted,
}: {
  id: string;
  meId: string;
  canApprove?: boolean;
  flash?: Flash;
  onTitle?: (title: string) => void;
  onChanged?: () => void;
  onDeleted?: () => void;
}) {
  const state = useApi('requestDetail', { params: { id } });
  const created = flash.created ?? null;
  const uploadFailed = flash.uploadFailed ?? 0;
  const [notice, setNotice] = useState<{ text: string; n: number } | null>(null);
  // What is typed or being saved in each part: leaving asks about the first, and waits for the
  // second, so a failure is always seen.
  const [typed, setTyped] = useState({ action: false, date: false });
  const [saving, setSaving] = useState({ action: false, date: false, files: false });
  useDrawerForm(typed.action || typed.date, saving.action || saving.date || saving.files);
  const statusRef = useRef<HTMLDivElement>(null);
  // Keyboard and screen-reader users land on the outcome: after a decision or other action,
  // and on arrival from the new-request form (flash.created).
  const ready = state.status === 'ready';
  const loadedTitle = ready ? state.data.request.title : null;
  useEffect(() => {
    if (loadedTitle) onTitle?.(loadedTitle);
  }, [loadedTitle]);
  useEffect(() => {
    if (ready && (notice || created || uploadFailed)) statusRef.current?.focus();
  }, [notice?.n, ready]);

  if (state.status === 'loading') return <Loading rows={8} label="Loading the request" />;
  if (state.status === 'error') return <ErrorState error={state.error} onRetry={state.reload} />;

  const r = state.data.request;
  const update = (next: PurchaseRequestDetail, text: string) => {
    state.set({ request: next });
    setNotice({ text, n: Date.now() });
    onChanged?.();
  };

  return (
    <div class="fin-detail" data-state="ready" data-request-detail={r.number}>
      <RequestSummary r={r} />
      <SettlementHoldNotice hold={r.settlementHold} canSettle={r.allowedTransitions.some((t) => t === 'fulfilled' || t === 'reimbursed')} maxCents={r.maxSettlementCents} />
      {r.otherApproverNeeded && <OtherApproverNotice deciding={r.status === 'submitted'} />}
      {(created || uploadFailed > 0 || notice) && (
        <div class="notice-stack" ref={statusRef} tabIndex={-1} data-status-region>
          {created === 'submitted' && <Notice tone="positive">Submitted. Your request is awaiting review.</Notice>}
          {created === 'draft' && <Notice tone="positive">Saved as a draft. Submit it when you are ready.</Notice>}
          {uploadFailed > 0 && (
            <Notice tone="negative">
              {uploadFailed} file{uploadFailed === 1 ? '' : 's'} didn't upload.{' '}
              {flash.storageOff ? STORAGE_UNAVAILABLE_MESSAGE : `Add ${uploadFailed === 1 ? 'it' : 'them'} again below.`}
            </Notice>
          )}
          {notice && <Notice tone="positive">{notice.text}</Notice>}
        </div>
      )}

      <Actions
        r={r}
        meId={meId}
        onDone={update}
        onDeleted={onDeleted}
        onTyped={(action) => setTyped((t) => ({ ...t, action }))}
        onSaving={(action) => setSaving((s) => ({ ...s, action }))}
      />

      <section aria-labelledby="details-h">
        <h3 class="tidy-h" id="details-h">Details</h3>
        <dl class="fin-facts">
          <Fact label={r.actualTotalCents === null ? 'Estimated total' : 'Approved estimate'}>{formatCents(r.totalCents)}</Fact>
          {r.actualTotalCents !== null && (
            <Fact label="Actually paid">
              {formatCents(r.actualTotalCents)}
              {r.actualTotalCents !== r.totalCents && (
                <span class="muted">
                  , {r.actualTotalCents < r.totalCents ? `${formatCents(r.totalCents - r.actualTotalCents)} under` : `${formatCents(r.actualTotalCents - r.totalCents)} over`}
                </span>
              )}
            </Fact>
          )}
          <Fact label="Quantity × unit cost">
            {r.quantity} × {formatCents(r.unitCostCents)}
          </Fact>
          <Fact label="Tax + shipping">{formatCents(r.taxShipCents)}</Fact>
          <Fact label="Needed by">
            <NeededBy
              r={r}
              onSaved={(next) => {
                state.set({ request: next });
                onChanged?.();
              }}
              onTyped={(date) => setTyped((t) => ({ ...t, date }))}
              onSaving={(date) => setSaving((s) => ({ ...s, date }))}
            />
          </Fact>
          <Fact label="Vendor">{r.vendor}</Fact>
          <Fact label="Item link">
            {safeUrl(r.itemUrl) ? (
              <a class="data-link" href={safeUrl(r.itemUrl)!} target="_blank" rel="noopener noreferrer">
                {hostOf(r.itemUrl!)} <span aria-hidden="true">↗</span>
              </a>
            ) : (
              '—'
            )}
          </Fact>
          <Fact label="Budget category">
            {r.expenseAccount.code} · {r.expenseAccount.name}
          </Fact>
          <Fact label="Fund">{r.fund.name}</Fact>
          <Fact label="Event">{r.event ? <a class="data-link" href={href.event(r.event.id)}>{r.event.name}</a> : '—'}</Fact>
          <Fact label="Functional class">{cap(FUNCTIONAL_LABEL[r.functionalClass])}</Fact>
          <Fact label="Requested by">{r.requester.name}</Fact>
        </dl>
      </section>
      <section aria-labelledby="why-h">
        <h3 class="tidy-h" id="why-h">
          Justification
        </h3>
        <RichTextView value={r.justification} />
      </section>

      <Attachments r={r} authorized={canApprove || meId === r.requester.id} onSaving={(files) => setSaving((s) => ({ ...s, files }))} onUploaded={(added) => state.set((current) => ({ request: { ...current.request, attachments: [...current.request.attachments, ...added.filter((a) => !current.request.attachments.some((old) => old.id === a.id))] } }))} />

      <section aria-labelledby="timeline-h">
        <h3 class="tidy-h" id="timeline-h">
          Timeline
        </h3>
        <Timeline r={r} />
        {r.journalEntryIds.length > 0 && (
          <p class="tidy-note">
            Posted to the ledger: <span class="mono">{r.journalEntryIds.join(', ')}</span>
          </p>
        )}
      </section>
    </div>
  );
}

/**
 * The server sends `url` only to viewers who may open the receipt (uploader, requester,
 * purchase approvers): always /api/attachments/:id, which streams the file after the same check,
 * wherever it is stored. null → no link.
 */
const attachmentHref = (a: { url: string | null }) => (a.url ? safeUrl(a.url) : null);

const hostOf = (u: string) => {
  try {
    return new URL(u).hostname.replace(/^www\./, '');
  } catch {
    return u;
  }
};

/** The deadline, with an inline editor for whoever may edit the request (its requester, while a draft). */
function NeededBy({ r, onSaved, onTyped, onSaving }: { r: PurchaseRequestDetail; onSaved: (r: PurchaseRequestDetail) => void; onTyped: (on: boolean) => void; onSaving: (on: boolean) => void }) {
  const [editing, setEditing] = useState(false);
  const [value, setValue] = useState(r.neededBy ?? '');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  useTell(editing && value !== (r.neededBy ?? ''), onTyped);
  useTell(busy, onSaving);
  useSeen('rq-needed-edit-error', error);
  useFieldBack('rq-needed-edit', !!error && !busy);
  useLayoutEffect(() => {
    if (editing) input.current?.focus();
  }, [editing]);
  if (!editing)
    return (
      <span class="due-fact">
        <DueDate date={r.neededBy} status={r.status} />
        {r.canEdit && (
          <button
            type="button"
            class="linkish small"
            onClick={() => {
              setValue(r.neededBy ?? '');
              setError('');
              setEditing(true);
            }}
          >
            {r.neededBy ? 'Change' : 'Add a date'}
          </button>
        )}
      </span>
    );
  const today = pacificToday();
  const save = async () => {
    // An unchanged past deadline may stay; a new one must be today or later (the server agrees).
    if (value && value !== r.neededBy && value < today) return setError('Pick a date that is today or later, or leave it blank.');
    setBusy(true);
    setError('');
    try {
      const { request } = await api('requestUpdate', { params: { id: r.id }, body: { neededBy: value || null } });
      setEditing(false);
      onSaved(request);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      class="due-edit"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <label class="visually-hidden" for="rq-needed-edit">
        Needed by
      </label>
      <input
        ref={input}
        class="input"
        type="date"
        min={r.neededBy && r.neededBy < today ? r.neededBy : today}
        value={value}
        disabled={busy}
        onInput={(e) => setValue(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.key !== 'Escape') return;
          e.preventDefault(); // only the date field closes, not the panel
          setEditing(false);
        }}
        {...describe('rq-needed-edit', error || undefined)}
      />
      <button class="btn btn--small btn--primary" disabled={busy}>
        {busy ? 'Saving…' : 'Save'}
      </button>
      <button type="button" class="linkish small" disabled={busy} onClick={() => setEditing(false)}>
        Cancel
      </button>
      {error && (
        <span class="field-error" id="rq-needed-edit-error" role="alert">
          {error}
        </span>
      )}
    </form>
  );
}

function Fact({ label, children }: { label: string; children: ComponentChildren }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function Timeline({ r }: { r: PurchaseRequestDetail }) {
  type Item = { key: string; title: string; when: string | null; tone?: string; comment?: string | null; by?: string };
  const items: Item[] = [{ key: 'created', title: r.submittedAt === r.createdAt ? 'Created' : 'Created as a draft', when: r.createdAt, by: r.requester.name }];
  if (r.submittedAt) items.push({ key: 'submitted', title: 'Submitted for approval', when: r.submittedAt, by: r.requester.name, tone: 'attention' });
  for (const a of r.approvals)
    items.push({ key: a.id, title: a.decision === 'approved' ? 'Approved' : 'Denied', when: a.createdAt, by: a.director.name, comment: a.comment, tone: a.decision === 'approved' ? 'positive' : 'negative' });
  // Past-tense history labels, separate from STATUS_LABEL: the badge says where the request
  // is now ("awaiting payment"), the timeline says what already happened.
  const later: Partial<Record<PurchaseStatus, string>> = {
    fulfilling: 'Purchase started',
    fulfilled: 'Bought',
    reimbursed: 'Payout approved',
    closed: r.type === 'reimbursement' ? 'Reimbursement paid' : 'Closed',
  };
  const order: PurchaseStatus[] = ['fulfilling', 'fulfilled', 'reimbursed', 'closed'];
  const reached = order.indexOf(r.status);
  if (reached >= 0) {
    for (const s of order.slice(0, reached + 1)) {
      if (s === 'fulfilling' && r.type !== 'club_purchase') continue;
      if ((s === 'fulfilled' && r.type !== 'club_purchase') || (s === 'reimbursed' && r.type !== 'reimbursement')) continue;
      const settled = s === 'fulfilled' || s === 'reimbursed';
      items.push({
        key: s,
        title: later[s]! + (settled && r.actualTotalCents !== null ? ` · ${formatCents(r.actualTotalCents)}` : ''),
        when: s === r.status ? r.updatedAt : null,
        tone: settled ? 'positive' : undefined,
      });
    }
  }
  if (r.status === 'cancelled') items.push({ key: 'cancelled', title: 'Cancelled', when: r.updatedAt });
  const next: Partial<Record<PurchaseStatus, string>> = {
    draft: 'Submit when ready',
    submitted: 'Awaiting approval',
    approved: r.type === 'club_purchase' ? 'Next: the club buys it' : 'Next: reimbursement is paid',
    fulfilling: 'Next: purchase confirmed with the receipt',
    fulfilled: 'Next: close it out',
    reimbursed: 'Next: an approver confirms payment',
  };
  return (
    <ol class="timeline">
      {items.map((i) => (
        <li key={i.key} class={i.tone ? `is-${i.tone}` : undefined}>
          <span class="timeline-title">{i.title}</span>
          <span class="timeline-meta">
            {[i.by, i.when ? fmtDateTime(i.when) : null].filter(Boolean).join(' · ')}
          </span>
          {i.comment && <RichTextView class="timeline-comment" value={i.comment} />}
        </li>
      ))}
      {next[r.status] && (
        <li class="is-future">
          <span class="timeline-title muted">{next[r.status]}</span>
        </li>
      )}
    </ol>
  );
}

function Actions({
  r,
  meId,
  onDone,
  onDeleted,
  onTyped,
  onSaving,
}: {
  r: PurchaseRequestDetail;
  meId: string;
  onDone: (r: PurchaseRequestDetail, msg: string) => void;
  onDeleted?: (() => void) | undefined;
  onTyped: (on: boolean) => void;
  onSaving: (on: boolean) => void;
}) {
  const [comment, setComment] = useState('');
  const [commentError, setCommentError] = useState<string | undefined>();
  const commentLive = usePresence(`request:${r.id}`, 'comment', { overwrites: false });
  const [busy, setBusy] = useState<string | null>(null);
  const [actual, setActual] = useState(() => (r.totalCents / 100).toFixed(2));
  const [orderRef, setOrderRef] = useState('');
  const ask = useAsk([r.id, r.title, r.status, r.totalCents, r.actualTotalCents, r.allowedTransitions, r.canEdit]);
  const [actualError, setActualError] = useState<string | undefined>();
  /** Why the last action failed, said by its button. */
  const [failed, setFailed] = useState<{ label: string; text: string } | null>(null);
  const t = new Set(r.allowedTransitions);
  // Decisions only happen on a submitted request. (A request being bought also lists
  // `approved` — the agent's revert when buying fails — which is not an approval decision.)
  const deciding = r.status === 'submitted';
  const canApprove = deciding && t.has('approved');
  const canDeny = deciding && t.has('denied');
  const canDecide = canApprove || canDeny;
  const settleTo = t.has('fulfilled') ? 'fulfilled' : t.has('reimbursed') ? 'reimbursed' : null;
  const mine = r.requester.id === meId;
  // Leaving asks about these. Only fields still on screen count; deciding removes their panel.
  useTell((canDecide && comment.trim() !== '') || (!!settleTo && (orderRef.trim() !== '' || actual !== (r.totalCents / 100).toFixed(2))), onTyped);
  useTell(!!busy, onSaving);
  useFieldBack('decision-comment', !busy && comment.trim() !== '' && (failed?.label === 'approve' || failed?.label === 'deny'));
  const place = !failed ? null : failed.label === 'approve' || failed.label === 'deny' ? 'decide' : failed.label === 'settle' ? 'settle' : 'other';
  const failedAt = (at: 'decide' | 'settle' | 'other') => place === at && <Failed>{failed!.text}</Failed>;

  const run = async (label: string, fn: () => Promise<{ request: PurchaseRequestDetail }>, msg: string) => {
    setBusy(label);
    setFailed(null);
    try {
      const res = await fn();
      setComment('');
      onDone(res.request, msg);
    } catch (e) {
      setFailed({ label, text: errorMessage(e) });
    } finally {
      setBusy(null);
    }
  };

  const cancel = async () => {
    if (await ask({ title: 'Cancel this request?', body: 'This can’t be undone.', confirm: 'Cancel request', cancel: 'Keep request', danger: true })) void run('cancel', () => api('requestTransition', { params: { id: r.id }, body: { to: 'cancelled' } }), 'Cancelled.');
  };
  const more = t.has('cancelled') ? [{ label: 'Cancel request', danger: true, disabled: !!busy, onSelect: () => void cancel() }] : [];
  const menu = <DrawerTools><RowMenu label="More actions" items={more} /></DrawerTools>;
  const visible = [...t].filter((s) => s !== 'approved' && s !== 'denied' && s !== 'cancelled');
  if (!canDecide && !visible.length && !r.canEdit) return (
    <>
      {menu}
      {failedAt('other')}
      {r.status === 'submitted' && mine && <Notice tone="attention">Waiting for approval.</Notice>}
    </>
  );

  return (
    <div class="stack stack--tight">
      {menu}
      {canDecide && (
        <section class="action-panel fields" aria-labelledby="decide-h">
          <h3 class="tidy-h" id="decide-h" tabIndex={-1}>
            Your decision
          </h3>
          {mine && !canApprove && (
            <p class="small flush" data-self-approval>
              Another approver must approve your own requests. You can still deny or cancel it.
            </p>
          )}
          <Field id="decision-comment" label="Comment" error={commentError} hint="Required to deny. The requester sees it.">
            <RichText size="short" {...describe('decision-comment', commentError, true)} value={comment} maxLength={2000} disabled={!!busy} onChange={setComment} presence={commentLive} />
          </Field>
          {failedAt('decide')}
          <div class="action-row">
            {canApprove && (
              <button
                type="button"
                class="btn btn--primary"
                disabled={!!busy}
                onClick={async () => {
                  const amount = formatCents(r.totalCents);
                  if (!(await ask({ title: `Approve ${amount} for “${r.title}” from ${r.requester.name}?`, body: 'This commits the money in the budget.', confirm: `Approve ${amount}` }))) return;
                  void run('approve', () => api('requestApprove', { params: { id: r.id }, body: { comment: comment.trim() || undefined } }), 'Approved.');
                }}
              >
                {busy === 'approve' ? 'Approving…' : `Approve ${formatCents(r.totalCents)}`}
              </button>
            )}
            {canDeny && (
              <button
                type="button"
                class="btn btn--danger"
                disabled={!!busy}
                onClick={() => {
                  if (!comment.trim()) {
                    setCommentError('Say why it is denied, so the requester can fix it.');
                    document.getElementById('decision-comment')?.focus();
                    return;
                  }
                  setCommentError(undefined);
                  void run('deny', () => api('requestDeny', { params: { id: r.id }, body: { comment: comment.trim() } }), 'Denied.');
                }}
              >
                {busy === 'deny' ? 'Denying…' : 'Deny'}
              </button>
            )}
          </div>
        </section>
      )}

      {r.status === 'fulfilling' && (
        <p class="small muted flush">
          Being bought. If the purchase fails, the purchasing agent puts the request back to approved; it doesn’t need approving again.
        </p>
      )}

      {settleTo && (
        <section class="action-panel fields" aria-labelledby="settle-h">
          <h3 class="tidy-h" id="settle-h">
            {settleTo === 'reimbursed' ? 'Record the reimbursement' : 'Record the purchase'}
          </h3>
          <p class="small muted flush">
            The ledger posts what was actually paid, which can differ from the {formatCents(r.totalCents)} estimate. Attach the receipt first.
            {r.maxSettlementCents !== null && ` You can record up to ${formatCents(r.maxSettlementCents)}. An owner can settle larger amounts.`}
          </p>
          <div class="fields-2">
            <Field id="settle-actual" label="Actual total" error={actualError}>
              <span class="money">
                <input class="input input--money" inputMode="decimal" {...describe('settle-actual', actualError)} value={actual} disabled={!!busy} onInput={(e) => setActual(e.currentTarget.value)} />
              </span>
            </Field>
            <Field id="settle-ref" label="Order / payment reference">
              <input class="input" id="settle-ref" value={orderRef} maxLength={200} disabled={!!busy} onInput={(e) => setOrderRef(e.currentTarget.value)} />
            </Field>
          </div>
          {failedAt('settle')}
          <div class="action-row">
            <button
              type="button"
              class="btn btn--primary"
              disabled={!!busy}
              onClick={() => {
                const cents = dollarsToCents(actual);
                if (cents === null || Number.isNaN(cents)) {
                  setActualError('Enter the amount paid, like 95.00.');
                  return;
                }
                if (r.maxSettlementCents !== null && cents > r.maxSettlementCents) {
                  setActualError(`That is over the ${formatCents(r.maxSettlementCents)} you can record. Ask an owner to settle it.`);
                  return;
                }
                setActualError(undefined);
                void run(
                  'settle',
                  () =>
                    api('requestTransition', {
                      params: { id: r.id },
                      body: { to: settleTo, actualTotalCents: cents, attachmentIds: r.attachments.filter((a) => a.kind === 'receipt').slice(-20).map((a) => a.id), orderReference: orderRef.trim() || undefined },
                    }),
                  settleTo === 'reimbursed'
                    ? `Payout of ${formatCents(cents)} to ${r.requester.name} approved and posted to the ledger; it is awaiting payment.`
                    : `Marked bought and posted ${formatCents(cents)} to the ledger.`,
                );
              }}
            >
              {busy === 'settle' ? 'Saving…' : settleTo === 'reimbursed' ? 'Approve payout' : 'Mark bought'}
            </button>
          </div>
        </section>
      )}

      {failedAt('other')}
      {(t.has('submitted') || t.has('fulfilling') || (r.status === 'fulfilling' && t.has('approved')) || t.has('closed') || r.canEdit) && (
        <div class="action-row" role="group" aria-label="Other actions">
          {t.has('submitted') && (
            <button type="button" class="btn btn--primary" disabled={!!busy} onClick={() => run('submit', () => api('requestSubmit', { params: { id: r.id } }), 'Submitted. Your request is awaiting review.')}>
              {busy === 'submit' ? 'Submitting…' : 'Submit for approval'}
            </button>
          )}
          {t.has('fulfilling') && (
            <button type="button" class="btn" disabled={!!busy} onClick={() => run('fulfilling', () => api('requestTransition', { params: { id: r.id }, body: { to: 'fulfilling' } }), 'Marked as being purchased.')}>
              Mark as buying
            </button>
          )}
          {r.status === 'fulfilling' && t.has('approved') && (
            <button
              type="button"
              class="btn"
              disabled={!!busy}
              onClick={async () => {
                if (!(await ask({ title: 'Send this back to approved?', body: 'Any purchasing-agent job for it is cancelled, so it is not bought twice.', confirm: 'Send back to approved' }))) return;
                void run('unbuy', () => api('requestTransition', { params: { id: r.id }, body: { to: 'approved' } }), 'Back to approved. Buy it by hand, or cancel it.');
              }}
            >
              {busy === 'unbuy' ? 'Sending back…' : 'Back to approved'}
            </button>
          )}
          {t.has('closed') && (
            r.type === 'reimbursement' && r.status === 'reimbursed' ? (
              // reimbursed → closed records the cash payout to the officer.
              <button
                type="button"
                class="btn btn--primary"
                disabled={!!busy}
                onClick={async () => {
                  const amount = formatCents(r.actualTotalCents ?? r.totalCents);
                  if (!(await ask({ title: `Confirm ${r.requester.name} has been paid ${amount}?`, body: 'This records the payout in the books and closes the request.', confirm: 'Confirm payment' }))) return;
                  void run('close', () => api('requestTransition', { params: { id: r.id }, body: { to: 'closed' } }), `Payout of ${amount} to ${r.requester.name} recorded. Request closed.`);
                }}
              >
                {busy === 'close' ? 'Saving…' : 'Confirm reimbursement paid'}
              </button>
            ) : (
              <button
                type="button"
                class="btn"
                disabled={!!busy}
                onClick={async () => {
                  if (await ask({ title: 'Close this request?', body: 'It can no longer be changed, and this can’t be undone.', confirm: 'Close request' })) void run('close', () => api('requestTransition', { params: { id: r.id }, body: { to: 'closed' } }), 'Closed.');
                }}
              >
                Close request
              </button>
            )
          )}
          {r.canEdit && (
            <button
              type="button"
              class="linkish linkish--danger"
              disabled={!!busy}
              onClick={async () => {
                if (!(await ask({ title: 'Delete this draft?', confirm: 'Delete draft', danger: true }))) return;
                setBusy('delete');
                setFailed(null);
                try {
                  await api('requestDelete', { params: { id: r.id } });
                  if (onDeleted) onDeleted();
                  else location.assign(href.requests());
                } catch (e) {
                  setFailed({ label: 'delete', text: errorMessage(e) });
                  setBusy(null);
                }
              }}
            >
              Delete draft
            </button>
          )}
        </div>
      )}
    </div>
  );
}

function Attachments({ r, authorized, onSaving, onUploaded }: { r: PurchaseRequestDetail; authorized: boolean; onSaving: (on: boolean) => void; onUploaded: (added: PurchaseRequestDetail['attachments']) => void }) {
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const uploading = useRef(false);
  useTell(!!busy, onSaving);
  const canUpload = authorized && !['denied', 'closed', 'cancelled'].includes(r.status);
  // Settling links the receipts. An approved purchase can be bought by hand, so its receipt can come.
  const quoting = r.type === 'club_purchase' && ['draft', 'submitted'].includes(r.status);

  const upload = async (list: FileList | null) => {
    if (!list?.length || uploading.current || !canUpload) return;
    uploading.current = true;
    setError(null);
    const added = [];
    const problems: string[] = [];
    for (const [i, file] of Array.from(list).entries()) {
      if (!(ATTACHMENT_MIME_TYPES as readonly string[]).includes(file.type)) {
        problems.push(`${file.name}: use PDF, PNG, JPEG, WebP or HEIC`);
        continue;
      }
      if (file.size > ATTACHMENT_MAX_BYTES) {
        problems.push(`${file.name} is over ${bytes(ATTACHMENT_MAX_BYTES)}`);
        continue;
      }
      setBusy(`Uploading ${i + 1} of ${list.length}…`);
      const form = new FormData();
      form.set('kind', quoting ? 'quote' : 'receipt');
      form.set('file', file);
      try {
        added.push((await api('requestAttach', { params: { id: r.id }, body: form })).attachment);
      } catch (e) {
        if (isStorageUnavailable(e)) {
          problems.length = 0;
          problems.push(STORAGE_UNAVAILABLE_MESSAGE);
          break;
        }
        problems.push(`${file.name}: ${errorMessage(e)}`);
      }
    }
    setBusy(null);
    if (problems.length) setError(problems.join('. '));
    if (added.length) onUploaded(added);
    uploading.current = false;
  };

  return (
    <section class="fields" aria-labelledby="files-h">
      <h3 class="tidy-h" id="files-h">
        Receipts and files
      </h3>
      {r.attachments.length === 0 ? (
        <p class="tidy-note">No files yet. {r.type === 'reimbursement' ? 'Attach the receipt so the reimbursement can be paid.' : quoting ? 'Attach the quote. You can add the receipt once the request is approved.' : 'Attach the quote or the receipt once it is bought.'}</p>
      ) : (
        <ul class="fin-files">
          {r.attachments.map((a) => (
            <li key={a.id}>
              <Icon name="file" size={14} />
              <span class="file-name">
                {attachmentHref(a) ? (
                  <a href={attachmentHref(a)!} target="_blank" rel="noopener noreferrer">
                    {a.filename}
                  </a>
                ) : (
                  a.filename
                )}
              </span>
              <span class="file-meta">
                {cap(a.kind)} · {bytes(a.sizeBytes)} · {fmtDate(a.createdAt)}
                {!a.url && ' · requester and purchase approvers only'}
              </span>
            </li>
          ))}
        </ul>
      )}
      {error && <Failed>{error}</Failed>}
      {canUpload && (
        <Field id="att-files" label="Add files" hint={busy ?? `PDF or photo, up to ${bytes(ATTACHMENT_MAX_BYTES)} each`}>
          <FileDrop onFiles={(f) => void upload(f)}>
            <input
              type="file"
              multiple
              accept={ATTACHMENT_MIME_TYPES.join(',')}
              {...describe('att-files', undefined, true)}
              disabled={!!busy}
              onChange={(e) => {
                void upload(e.currentTarget.files);
                e.currentTarget.value = '';
              }}
            />
          </FileDrop>
        </Field>
      )}
      <p class="tidy-note">Receipts are private. The requester and purchase approvers open them here.</p>
    </section>
  );
}
