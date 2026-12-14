import type { ComponentChildren } from 'preact';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { LookupsResponse } from '../../lib/contracts';
import {
  ATTACHMENT_MAX_BYTES,
  ATTACHMENT_MIME_TYPES,
  FUNCTIONAL_CLASSES,
  type FunctionalClass,
  type PurchaseType,
} from '../../core/constants';
import { api, fieldErrors as apiFieldErrors, isStorageUnavailable, loadContracts } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import { DrawerBody, DrawerFoot, useDrawerForm } from '../components/Drawer';
import { Fold, Folds } from '../components/Fold';
import { Icon } from '../components/Icon';
import { describe, Field } from '../components/kit';
import { errorMessage, ErrorState, Loading, Notice } from '../components/states';
import type { Flash } from './RequestDetail';
import { bytes, dollarsToCents, fmtEventDate, formatCents, FUNCTIONAL_LABEL, plural } from '../../lib/format';
import { pacificToday } from '../../lib/calendar';
import { RichText } from '../richtext/RichText';
import { cap } from './finance/pieces';

interface FormState {
  type: PurchaseType;
  title: string;
  vendor: string;
  itemUrl: string;
  quantity: string;
  unitCost: string;
  taxShip: string;
  expenseAccountId: string;
  fundId: string;
  eventId: string;
  functionalClass: FunctionalClass;
  neededBy: string;
  justification: string;
}

const FUNCTIONAL_HINT: Record<FunctionalClass, string> = {
  program: 'Events, workshops, member programs.',
  mgmt_general: 'Admin, tools, officer operations.',
  fundraising: 'Sponsor outreach, donor events.',
};

const FIELD_ORDER = ['type', 'title', 'vendor', 'itemUrl', 'quantity', 'unitCostCents', 'taxShipCents', 'expenseAccountId', 'fundId', 'eventId', 'functionalClass', 'neededBy', 'justification', 'files'];
const FIELD_ID: Record<string, string> = {
  type: 'rq-type-reimbursement',
  title: 'rq-title',
  vendor: 'rq-vendor',
  itemUrl: 'rq-url',
  quantity: 'rq-qty',
  unitCostCents: 'rq-unit',
  taxShipCents: 'rq-tax',
  expenseAccountId: 'rq-account',
  fundId: 'rq-fund',
  eventId: 'rq-event',
  functionalClass: 'rq-class',
  neededBy: 'rq-needed',
  justification: 'rq-why',
  files: 'rq-files',
};

/** Turn contract (zod) messages into plain language for the form. */
const FRIENDLY: Record<string, string> = {
  title: 'Say what you are buying.',
  vendor: 'Who is selling it?',
  itemUrl: 'That link doesn’t look like a full URL (https://…).',
  quantity: 'Quantity must be a whole number from 1 to 10,000.',
  unitCostCents: 'Enter the price per item, like 24.50.',
  taxShipCents: 'Enter tax and shipping, like 3.75, or leave it at 0.',
  expenseAccountId: 'Pick a budget category.',
  fundId: 'Pick the fund that pays for it.',
  justification: 'Explain what it is for, so an approver can review it.',
  neededBy: 'Pick a date that is today or later, or leave it blank.',
};

function toBody(f: FormState, submit: boolean) {
  const unit = dollarsToCents(f.unitCost);
  const tax = dollarsToCents(f.taxShip);
  return {
    type: f.type,
    title: f.title,
    vendor: f.vendor,
    itemUrl: f.itemUrl.trim() ? f.itemUrl.trim() : null,
    quantity: f.quantity.trim() === '' ? Number.NaN : Number(f.quantity),
    unitCostCents: unit ?? Number.NaN,
    taxShipCents: tax ?? 0,
    expenseAccountId: f.expenseAccountId,
    fundId: f.fundId,
    eventId: f.eventId || null,
    functionalClass: f.functionalClass,
    justification: f.justification,
    neededBy: f.neededBy || null,
    submit,
  };
}

type Done = (id: string, flash: Flash) => void;

/** New purchase request, in the pop-up at `?new=1`. Saves, uploads the files, then hands over the new id. */
export default function RequestFormView({ initialEventId, onCreated }: { initialEventId?: string | undefined; onCreated: Done }) {
  const lookups = useApi('lookups');
  if (lookups.status === 'ready') return <RequestForm lookups={lookups.data} initialEventId={initialEventId} onCreated={onCreated} />;
  return <DrawerBody>{lookups.status === 'error' ? <ErrorState error={lookups.error} onRetry={lookups.reload} /> : <Loading rows={8} label="Loading the form" />}</DrawerBody>;
}

/** The fields inside "More details". */
const FOLDED = ['itemUrl', 'eventId', 'functionalClass'];

function RequestForm({ lookups, initialEventId, onCreated }: { lookups: LookupsResponse; initialEventId?: string | undefined; onCreated: Done }) {
  const general = lookups.funds.find((f) => f.kind === 'general') ?? lookups.funds[0];
  const [initial] = useState<FormState>({
    type: 'reimbursement',
    title: '',
    vendor: '',
    itemUrl: '',
    quantity: '1',
    unitCost: '',
    taxShip: '0',
    expenseAccountId: '',
    fundId: general?.id ?? '',
    eventId: lookups.events.some((e) => e.id === initialEventId) ? initialEventId! : '',
    functionalClass: 'program',
    neededBy: '',
    justification: '',
  });
  const [f, setF] = useState(initial);
  const [files, setFiles] = useState<File[]>([]);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState<string | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const saving = useRef(false);
  // A layout effect: its cleanup runs as the form goes, a plain effect's only after the next paint.
  const alive = useRef(true);
  useLayoutEffect(() => () => void (alive.current = false), []);
  const set = <K extends keyof FormState>(k: K, v: FormState[K]) => setF((s) => ({ ...s, [k]: v }));

  // Saving creates the request, so the form stays open and takes no typing until it is done.
  const { close } = useDrawerForm(files.length > 0 || JSON.stringify(f) !== JSON.stringify(initial), !!busy);

  const total = useMemo(() => {
    const q = Number(f.quantity);
    const u = dollarsToCents(f.unitCost);
    const t = dollarsToCents(f.taxShip) ?? 0;
    if (!Number.isInteger(q) || q < 1 || u === null || Number.isNaN(u) || Number.isNaN(t)) return null;
    return q * u + t;
  }, [f.quantity, f.unitCost, f.taxShip]);

  const addFiles = (list: FileList | null) => {
    if (!list) return;
    const next = [...files];
    const problems: string[] = [];
    for (const file of Array.from(list)) {
      if (!(ATTACHMENT_MIME_TYPES as readonly string[]).includes(file.type)) problems.push(`${file.name}: use PDF, PNG, JPEG, HEIC or WebP`);
      else if (file.size > ATTACHMENT_MAX_BYTES) problems.push(`${file.name} is ${bytes(file.size)}; the limit is ${bytes(ATTACHMENT_MAX_BYTES)}`);
      else if (next.length >= 10) problems.push('Up to 10 files per request');
      else if (!next.some((x) => x.name === file.name && x.size === file.size)) next.push(file);
    }
    setFiles(next);
    setErrors((e) => {
      const { files: _drop, ...rest } = e;
      return problems.length ? { ...rest, files: problems.join('. ') + '.' } : rest;
    });
  };

  // After a refused save the first field with a mistake takes the focus (its section opens).
  const [refused, setRefused] = useState(0);
  useEffect(() => {
    if (!refused || busy) return;
    const first = FIELD_ORDER.find((k) => errors[k]);
    if (!first) return;
    const frame = requestAnimationFrame(() => requestAnimationFrame(() => document.getElementById(FIELD_ID[first]!)?.focus()));
    return () => cancelAnimationFrame(frame);
  }, [refused, busy]);
  const showErrors = (e: Record<string, string>) => {
    setErrors(e);
    if (Object.keys(e).length) setRefused((n) => n + 1);
  };

  const save = async (submit: boolean) => {
    if (saving.current) return;
    saving.current = true;
    setFailure(null);
    setBusy(submit ? 'Submitting…' : 'Saving…');
    try {
      // Validation is needed only on submit; api() has normally prefetched both modules by then.
      const { PurchaseRequestCreateRequest } = await loadContracts();
      const { flattenError } = await import('zod');
      const parsed = PurchaseRequestCreateRequest.safeParse(toBody(f, submit));
      // Date-only: compare with today on the selected time zone (the server checks the same).
      const pastDeadline = !!f.neededBy && f.neededBy < pacificToday();
      if (!parsed.success || pastDeadline) {
        const flat = parsed.success ? {} : (flattenError(parsed.error).fieldErrors as Record<string, string[] | undefined>);
        const e: Record<string, string> = {};
        for (const k of Object.keys(flat)) if (flat[k]?.length) e[k] = FRIENDLY[k] ?? flat[k]![0]!;
        if (pastDeadline) e.neededBy = FRIENDLY.neededBy!;
        if (errors.files) e.files = errors.files;
        return showErrors(e);
      }
      setErrors({});
      const { request } = await api('requestCreate', { body: parsed.data });
      let failed = 0;
      let storageOff = false;
      for (const [i, file] of files.entries()) {
        setBusy(`Uploading ${i + 1} of ${files.length}…`);
        const form = new FormData();
        form.set('kind', f.type === 'reimbursement' ? 'receipt' : 'quote');
        form.set('file', file);
        try {
          await api('requestAttach', { params: { id: request.id }, body: form });
        } catch (err) {
          failed++;
          if (isStorageUnavailable(err)) {
            storageOff = true;
            failed = files.length - i; // the rest would fail the same way
            break;
          }
        }
      }
      if (alive.current) onCreated(request.id, { created: submit ? 'submitted' : 'draft', uploadFailed: failed, storageOff });
    } catch (err) {
      const fe = apiFieldErrors(err);
      const friendly = Object.fromEntries(Object.keys(fe).map((k) => [k, FRIENDLY[k] ?? fe[k]!]));
      setFailure(errorMessage(err));
      showErrors(friendly);
    } finally {
      saving.current = false;
      setBusy(null);
    }
  };

  const errCount = Object.keys(errors).length;
  const acctHint = lookups.expenseAccounts.find((a) => a.id === f.expenseAccountId)?.form990Line;
  const foldedErrors = useMemo(() => (FOLDED.some((k) => errors[k]) ? errors : null), [errors]);
  const event = lookups.events.find((e) => e.id === f.eventId);
  const unit = dollarsToCents(f.unitCost) ?? 0;
  const extra = dollarsToCents(f.taxShip) ?? 0;

  return (
    <form
      class="drawer-form"
      noValidate
      data-request-form
      aria-busy={busy ? 'true' : undefined}
      onSubmit={(e) => {
        e.preventDefault();
        void save(true);
      }}
    >
      <DrawerBody inert={!!busy}>
        <div class="fields">
          <fieldset class="fieldset team-picker">
            <legend class="field-label">What kind of request?</legend>
            <div class="team-chips" role="radiogroup" aria-label="Request type">
              <label class="team-chip">
                <input type="radio" id="rq-type-reimbursement" name="type" aria-describedby="rq-type-hint" checked={f.type === 'reimbursement'} onChange={() => set('type', 'reimbursement')} />
                Pay me back
              </label>
              <label class="team-chip">
                <input type="radio" id="rq-type-club" name="type" aria-describedby="rq-type-hint" checked={f.type === 'club_purchase'} onChange={() => set('type', 'club_purchase')} />
                Club buys it
              </label>
            </div>
            <p class="field-hint" id="rq-type-hint">
              {f.type === 'reimbursement' ? 'Reimbursement: you already paid, attach the receipt.' : 'Club purchase: CSEED orders it after approval.'}
            </p>
          </fieldset>
          <Field id="rq-title" label="What is it?" error={errors.title}>
            <input class="input" {...describe('rq-title', errors.title)} value={f.title} maxLength={200} placeholder="Pizza for Hack Night" onInput={(e) => set('title', e.currentTarget.value)} />
          </Field>
          <div class="fields-2">
            <Field id="rq-vendor" label="Vendor" error={errors.vendor}>
              <input class="input" {...describe('rq-vendor', errors.vendor)} value={f.vendor} maxLength={200} placeholder="Costco" autoComplete="organization" onInput={(e) => set('vendor', e.currentTarget.value)} />
            </Field>
            <Field id="rq-needed" label="Needed by" error={errors.neededBy} hint="The last day it’s useful. Shows on the Home calendar.">
              <input class="input" type="date" min={pacificToday()} {...describe('rq-needed', errors.neededBy, true)} value={f.neededBy} onInput={(e) => set('neededBy', e.currentTarget.value)} />
            </Field>
          </div>
          <div class="fin-cost">
            <Field id="rq-qty" label="Quantity" error={errors.quantity}>
              <input class="input input--money" type="number" min={1} max={10000} step={1} inputMode="numeric" {...describe('rq-qty', errors.quantity)} value={f.quantity} onInput={(e) => set('quantity', e.currentTarget.value)} />
            </Field>
            <Field id="rq-unit" label="Unit cost" error={errors.unitCostCents}>
              <span class="money">
                <input class="input input--money" inputMode="decimal" {...describe('rq-unit', errors.unitCostCents)} value={f.unitCost} placeholder="0.00" onInput={(e) => set('unitCost', e.currentTarget.value)} />
              </span>
            </Field>
            <Field id="rq-tax" label="Tax + shipping" error={errors.taxShipCents}>
              <span class="money">
                <input class="input input--money" inputMode="decimal" {...describe('rq-tax', errors.taxShipCents)} value={f.taxShip} placeholder="0.00" onInput={(e) => set('taxShip', e.currentTarget.value)} />
              </span>
            </Field>
          </div>
          <div class="fields-2">
            <Field id="rq-account" label="Budget category" error={errors.expenseAccountId} hint={acctHint ? `Form 990 ${acctHint}` : undefined}>
              <select class="select" {...describe('rq-account', errors.expenseAccountId, !!acctHint)} value={f.expenseAccountId} onChange={(e) => set('expenseAccountId', e.currentTarget.value)}>
                <option value="">Choose…</option>
                {lookups.expenseAccounts.map((a) => (
                  <option value={a.id} key={a.id}>
                    {a.code} · {a.name}
                  </option>
                ))}
              </select>
            </Field>
            <Field id="rq-fund" label="Fund" error={errors.fundId} hint="Grant funds can only pay for what the grant covers.">
              <select class="select" {...describe('rq-fund', errors.fundId, true)} value={f.fundId} onChange={(e) => set('fundId', e.currentTarget.value)}>
                <option value="">Choose…</option>
                {lookups.funds.map((x) => (
                  <option value={x.id} key={x.id}>
                    {x.name}
                    {x.restriction === 'with_donor' ? ' (restricted)' : ''}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <Field id="rq-why" label="Justification" error={errors.justification} hint="Who it's for, how many people, and why this vendor.">
            <RichText handle="menu" {...describe('rq-why', errors.justification, true)} value={f.justification} maxLength={4000} onChange={(v) => set('justification', v)} />
          </Field>
          <Field
            id="rq-files"
            label={f.type === 'reimbursement' ? 'Receipt files' : 'Quote or receipt files'}
            error={errors.files}
            hint={`PDF or photo, up to ${bytes(ATTACHMENT_MAX_BYTES)} each. ${f.type === 'reimbursement' ? 'Reimbursements are paid once a receipt is attached.' : 'You can add the receipt later from the request.'}`}
          >
            <FileDrop onFiles={addFiles}>
              <input type="file" multiple accept={ATTACHMENT_MIME_TYPES.join(',')} {...describe('rq-files', errors.files, true)} onChange={(e) => {
                addFiles(e.currentTarget.files);
                e.currentTarget.value = '';
              }} />
            </FileDrop>
          </Field>
          {files.length > 0 && (
            <ul class="fin-files" aria-label="Files to upload">
              {files.map((file, i) => (
                <li key={`${file.name}-${file.size}`}>
                  <Icon name="file" size={14} />
                  <span class="file-name">{file.name}</span>
                  <span class="file-meta">{bytes(file.size)}</span>
                  <button type="button" class="linkish linkish--danger" onClick={() => setFiles(files.filter((_, j) => j !== i))} aria-label={`Remove ${file.name}`}>
                    Remove
                  </button>
                </li>
              ))}
            </ul>
          )}
          <Folds>
            <Fold id="fold-more" title="More details" summary={[event?.name ?? 'No event', cap(FUNCTIONAL_LABEL[f.functionalClass]), f.itemUrl.trim() && 'link added'].filter(Boolean).join(', ')} openOn={foldedErrors}>
              <Field id="rq-url" label="Item link" error={errors.itemUrl}>
                <input class="input" type="url" inputMode="url" {...describe('rq-url', errors.itemUrl)} value={f.itemUrl} placeholder="https://" onInput={(e) => set('itemUrl', e.currentTarget.value)} />
              </Field>
              <div class="fields-2">
                <Field id="rq-event" label="Event" error={errors.eventId}>
                  <select class="select" {...describe('rq-event', errors.eventId)} value={f.eventId} onChange={(e) => set('eventId', e.currentTarget.value)}>
                    <option value="">Not for a specific event</option>
                    {lookups.events.map((ev) => (
                      <option value={ev.id} key={ev.id}>
                        {ev.name} · {fmtEventDate(ev)}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field id="rq-class" label="Functional class" error={errors.functionalClass} hint={FUNCTIONAL_HINT[f.functionalClass]}>
                  <select class="select" {...describe('rq-class', errors.functionalClass, true)} value={f.functionalClass} onChange={(e) => set('functionalClass', e.currentTarget.value as FunctionalClass)}>
                    {FUNCTIONAL_CLASSES.map((c) => (
                      <option value={c} key={c}>
                        {cap(FUNCTIONAL_LABEL[c])}
                      </option>
                    ))}
                  </select>
                </Field>
              </div>
            </Fold>
          </Folds>
        </div>
      </DrawerBody>
      <DrawerFoot>
        <div class="drawer-foot-note fin-foot">
          <span class="fin-total">
            Estimated total{' '}
            <output for="rq-qty rq-unit rq-tax" aria-live="polite" data-total title={total !== null ? `${f.quantity} × ${formatCents(unit)} + ${formatCents(extra)}` : undefined}>
              {total === null ? '—' : formatCents(total)}
            </output>
          </span>
          {errCount > 0 ? (
            <Notice tone="negative">
              {errCount === 1 ? 'One field needs attention.' : `${errCount} fields need attention.`} {failure && failure !== 'Some fields need attention.' ? failure : ''}
            </Notice>
          ) : failure ? (
            <Notice tone="negative">{failure}</Notice>
          ) : total !== null && (f.quantity !== '1' || extra > 0) ? (
            <span>
              {f.quantity} × {formatCents(unit)}
              {extra > 0 && ` + ${formatCents(extra)}`}
            </span>
          ) : (
            files.length > 0 && <span>{plural(files.length, 'file')} attached</span>
          )}
        </div>
        <button type="button" class="btn fin-cancel" onClick={close} disabled={!!busy}>
          Cancel
        </button>
        <button type="button" class="btn" disabled={!!busy} onClick={() => void save(false)}>
          {busy === 'Saving…' ? busy : 'Save as draft'}
        </button>
        <button type="submit" class="btn btn--primary" disabled={!!busy}>
          {busy && busy !== 'Saving…' ? busy : 'Submit for approval'}
        </button>
      </DrawerFoot>
    </form>
  );
}

/** One line to choose files or drop them on. */
export function FileDrop({ onFiles, children }: { onFiles: (f: FileList | null) => void; children: ComponentChildren }) {
  const [over, setOver] = useState(false);
  return (
    <span
      class={`file-pick dropzone-line${over ? ' is-over' : ''}`}
      data-dropzone
      onDragOver={(e) => {
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setOver(false);
        onFiles(e.dataTransfer?.files ?? null);
      }}
    >
      <Icon name="upload" size={14} />
      <span>Choose files, or drop them here</span>
      {children}
    </span>
  );
}
