/**
 * Merging two member records, in two steps: which record stays and whose value each detail gets, then
 * the member as they will be and what moves. The server works the second step out with the merge's own
 * code, and merges only what was reviewed.
 */
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { Member, MemberMergePreview, PersonProfile } from '../../lib/contracts';
import { fmtDate, plural } from '../../lib/format';
import { ConfirmDialog } from './ConfirmDialog';
import { DrawerBody, DrawerFoot } from './Drawer';
import { Fold, Folds } from './Fold';
import { MergeBody } from './MergeBody';
import { DETAILS, differs, emailsOf, isLost, joined, movedList, moveLines, recordName, startsWith, undoEnds, UNSURE, valueOf, type MergeColumn } from './mergeDetails';
import { ownersOnly } from './OfficerLink';
import { errorMessage } from './states';

type Choices = Partial<Record<MergeColumn, string>>;
export type Merged = { id: string; text: string };

/** `onStale`: it closes after a refusal or a lost answer, so what is behind it may be out of date. */
export function MergeMembers({ ids, onBack, onClose, onDone, onStale }: { ids: [string, string]; onBack?: () => void; onClose: () => void; onDone: (m: Merged) => void; onStale: () => void }) {
  const states = [useApi('personProfile', { params: { id: ids[0] } }), useApi('personProfile', { params: { id: ids[1] } })];
  const [stays, setStays] = useState('');
  /** Whose value the officer picked, by the ID of the record; the rest follows the record that stays. */
  const [choices, setChoices] = useState<Choices>({});
  const [preview, setPreview] = useState<MemberMergePreview | null>(null);
  /** The records as the last preview had them, by ID: newer than what was read for step 1. */
  const [seen, setSeen] = useState<Record<string, Member>>({});
  const [busy, setBusy] = useState<'' | 'review' | 'merge'>('');
  const [error, setError] = useState('');
  /** After a refusal: this can't be confirmed as it is. */
  const [over, setOver] = useState(false);
  const stale = useRef(false);
  const body = useRef<HTMLDivElement>(null);
  const notice = useRef<HTMLParagraphElement>(null);
  const step = preview ? 2 : 1;
  const shown = useRef(step);
  useEffect(() => {
    if (shown.current !== step) body.current?.closest('dialog')?.querySelector<HTMLElement>('h2')?.focus();
    shown.current = step;
  }, [step]);
  // The button that was pressed is off or gone by now. On a phone the notice is at the end of step 2,
  // and what may have changed is above it, so that starts at the top again.
  useEffect(() => {
    if (!error) return;
    const dialog = body.current?.closest('dialog');
    if (preview && !over && matchMedia('(max-width: 767px)').matches) {
      dialog?.querySelector<HTMLElement>('h2')?.focus();
      dialog?.querySelector('.dialog-inner')?.scrollTo(0, 0); // focus alone doesn't always scroll
    } else notice.current?.focus();
  }, [error, over, preview]);

  const read = states.map((s) => s.data);
  const people = read.every((p, i) => p?.kind === 'member' && p.member && p.id === ids[i]) ? (read as [PersonProfile, PersonProfile]) : null;
  const failed = states.find((s) => s.status === 'error');
  const members = people?.map((p) => seen[p.id] ?? p.member!) as [Member, Member] | undefined;
  const first = members && members[1].join_date < members[0].join_date ? 1 : 0;
  const keptAt = stays ? ids.indexOf(stays) : first;
  const kept = members?.[keptAt];
  const extra = members?.[1 - keptAt];
  const ownerOf = (column: MergeColumn) => choices[column] ?? startsWith(kept!, extra!, column);
  const different = kept && extra ? DETAILS.filter(([c]) => differs(kept, extra, c)) : [];
  const take = different.map(([c]) => c).filter((c) => ownerOf(c) === extra!.person_id);
  const ask = () => ({ params: { id: kept!.person_id }, body: { extraId: extra!.person_id, take } });

  const gone = !people && !failed && read.every(Boolean);
  const leave = (how: () => void) => () => {
    how();
    if (stale.current || failed || gone) onStale();
  };
  /** Step 2 as it is now, unless a detail isn't what step 1 showed: then that is to be chosen again. */
  const look = async () => {
    const now = await api('memberMergePreview', ask());
    const changed = DETAILS.some(([c]) => differs(now.kept, kept!, c) || differs(now.extra, extra!, c));
    if (changed) setSeen({ [now.kept.person_id]: now.kept, [now.extra.person_id]: now.extra });
    setPreview(changed ? null : now);
    setOver(false);
    return changed ? 'One of the records changed. Check the values again.' : '';
  };
  const review = async () => {
    if (busy || !kept) return;
    setBusy('review');
    setError('');
    try {
      setError(await look());
    } catch (e) {
      stale.current = true;
      setError(errorMessage(e));
    } finally {
      setBusy('');
    }
  };
  const merge = async () => {
    if (busy || !preview) return;
    setBusy('merge');
    setError('');
    try {
      const r = await api('memberMerge', { params: { id: kept!.person_id }, body: { ...ask().body, fingerprint: preview.fingerprint } });
      const moved = movedList(preview.moves);
      onDone({ id: kept!.person_id, text: `The two records of ${recordName(r.member)} are one member now.${moved && ` ${moved} moved here.`} You can undo this until ${fmtDate(r.undoUntil)}.` });
      return;
    } catch (e) {
      stale.current = true;
      // Something changed, or the answer was lost. Looking again tells whether it can still be merged.
      try {
        setError((await look()) || errorMessage(e));
      } catch (again) {
        setOver(true);
        const already = again instanceof ApiCallError && again.message.includes('already merged');
        setError(!isLost(e) ? errorMessage(e) : already ? errorMessage(again) : UNSURE);
      }
    }
    setBusy('');
  };
  const back = () => {
    setPreview(null);
    setError('');
    setOver(false);
  };

  const title = preview ? 'Review the merge' : 'Compare and merge';
  const said = error && <p class="notice notice--negative" role="alert" tabIndex={-1} ref={notice}>{error}</p>;
  return (
    <ConfirmDialog
      label={title}
      title={title}
      under={<p class="muted small">{preview ? (error && !over ? <>Step 2 of 2: check the result, then merge.<strong class="merge-again"> That didn’t go through. Read all of it again first.</strong></> : 'Step 2 of 2: check the result, then merge.') : 'Step 1 of 2: choose what to keep. Nothing changes yet.'}</p>}
      busy={!!busy}
      onClose={leave(onClose)}
    >
      <DrawerBody key={step}>
        <MergeBody ref={body} data-merge-step={step}>
          {preview ? (
            <Review p={preview} />
          ) : kept && extra ? (
            <>
              <section aria-labelledby="merge-stays">
                <h3 id="merge-stays">Which record stays?</h3>
                <p class="small muted">Its ID stays. The other one is the extra record.</p>
                <div class="choice-row" role="radiogroup" aria-labelledby="merge-stays">
                  {people!.map((p, i) => (
                    <label class="choice" key={p.id}>
                      <input type="radio" name="merge-stays" checked={i === keptAt} disabled={!!busy} onChange={() => setStays(p.id)} />
                      <strong>{recordName(p.member!)}</strong>
                      <span class="choice-sub">
                        Joined {joined(p.member!)} · ID {p.id}<br />
                        {emailsOf(p.member!)[0] ?? 'No email on file'}<br />
                        {[plural(p.events.length, 'event'), p.officers.length && (p.officers.length > 1 ? `${p.officers.length} officer accounts` : 'officer account')].filter(Boolean).join(' · ')}
                      </span>
                    </label>
                  ))}
                </div>
              </section>
              <section aria-labelledby="merge-values">
                <h3 id="merge-values">Which values are right?</h3>
                {different.length ? (
                  <>
                    <p class="small muted">Only what differs is listed. To start with, the staying record’s values are ticked, or the other’s where it has none.</p>
                    <table class="merge-table">
                      <thead>
                        <tr>
                          <th scope="col">Field</th>
                          <th scope="col"><strong>Stays</strong> joined {joined(kept)}</th>
                          <th scope="col"><strong>Extra record</strong> joined {joined(extra)}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {different.map(([column, label]) => (
                          <tr key={column}>
                            <th scope="row">{label}</th>
                            {[kept, extra].map((m) => {
                              const value = valueOf(m, column, m === kept ? extra : kept);
                              const from = m === kept ? 'the record that stays' : 'the extra record';
                              return (
                                <td key={m.person_id}>
                                  <label class="merge-pick">
                                    <input type="radio" name={`merge-${column}`} checked={ownerOf(column) === m.person_id} disabled={!!busy} aria-label={`${label}: ${value || 'not provided'}, from ${from}`} onChange={() => setChoices((c) => ({ ...c, [column]: m.person_id }))} />
                                    <span>
                                      {value || <span class="muted">Not provided</span>}
                                      <small class="merge-of">From {from}</small>
                                    </span>
                                  </label>
                                </td>
                              );
                            })}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </>
                ) : (
                  <p class="small muted">Every detail is the same on both.</p>
                )}
              </section>
              <SameOnBoth kept={kept} different={different.map(([c]) => c)} />
              <p class="small muted">The membership agreement, demographics and details only the membership site stores always come from the record that stays. This page never shows them, or says whether they differ.</p>
            </>
          ) : failed ? (
            <>
              <p class="notice notice--negative" role="alert">{errorMessage(failed.error)}</p>
              <button type="button" class="btn btn--small" onClick={() => states.forEach((s) => s.reload())}>Try again</button>
            </>
          ) : gone ? (
            <p class="notice notice--negative" role="alert">These aren’t two current members any more, so there is nothing to merge.</p>
          ) : (
            <p role="status">Looking up both…</p>
          )}
        </MergeBody>
      </DrawerBody>
      <DrawerFoot>
        {preview ? (
          <>
            {said}
            {preview.needs ? (
              <p class="notice notice--attention">
                {preview.needs === 'owner' ? ownersOnly('merge these two') : 'An officer account has an email of one of these records, so merging them needs the Deactivate accounts permission.'}
              </p>
            ) : (
              !over && (
                <p class="notice notice--attention">
                  The extra record (ID {preview.extra.person_id}, joined {joined(preview.extra)}) is <strong>deleted from the member database now</strong>. A private copy is kept for 30 days, and you can undo the merge until then, unless somebody edits {undoEnds(preview)}, or their sign-up forms together grow past 2 MB. Putting a name or another detail back as the merge left it makes the undo possible again. Until then this member can’t be removed unless you undo the merge first.
                </p>
              )
            )}
            <button type="button" class="btn" disabled={!!busy} onClick={back}>Back</button>
            {over || preview.needs ? (
              <button type="button" class="btn" onClick={leave(onClose)}>Close</button>
            ) : (
              <button type="button" class="btn btn--primary" disabled={!!busy} onClick={() => void merge()}>{busy === 'merge' ? 'Merging…' : 'Merge members'}</button>
            )}
          </>
        ) : (
          <>
            {said}
            <button type="button" class="btn" disabled={!!busy} onClick={leave(onBack ?? onClose)}>{onBack ? 'Back' : 'Cancel'}</button>
            <button type="button" class="btn btn--primary" disabled={!!busy || !kept} onClick={() => void review()}>{busy ? 'Looking…' : 'Review the merge'}</button>
          </>
        )}
      </DrawerFoot>
    </ConfirmDialog>
  );
}

function SameOnBoth({ kept, different }: { kept: Member; different: MergeColumn[] }) {
  const same = DETAILS.filter(([c]) => !different.includes(c) && valueOf(kept, c));
  if (!same.length) return null;
  return (
    <Folds>
      <Fold id="merge-same" title="The same on both" count={same.length} summary={same.map(([, label]) => label).join(', ')}>
        <Values of={kept} columns={same} />
      </Fold>
    </Folds>
  );
}

function Values({ of, beside, columns, taken = [] }: { of: Member; beside?: Member; columns: typeof DETAILS; taken?: MergeColumn[] }) {
  return (
    <dl class="merge-final">
      {columns.map(([column, label]) => [
        <dt key={`${column}-t`}>{label}</dt>,
        <dd key={column}>
          {valueOf(of, column, beside) || <span class="muted">Not provided</span>}
          {taken.includes(column) && <small> · from the extra record</small>}
        </dd>,
      ])}
    </dl>
  );
}

/** Step 2, all of it from the server. */
function Review({ p }: { p: MemberMergePreview }) {
  const taken = DETAILS.map(([c]) => c).filter((c) => differs(p.kept, p.extra, c) && !differs(p.result, p.extra, c));
  const moves = moveLines(p);
  const emails = [
    ...p.addresses.map((e) => `${e} still counts as theirs at later check-ins.`),
    ...p.dropped.map((e) => `${e} no longer counts as theirs, because it is on somebody else’s record.`),
    ...p.shared.map((s) => `${s.email} is also on the record of ${s.member}.`),
  ];
  const list = (id: string, title: string, lines: string[]) => (
    <section aria-labelledby={id}>
      <h3 id={id}>{title}</h3>
      <ul class="merge-list">{lines.map((l) => <li key={l}>{l}</li>)}</ul>
    </section>
  );
  return (
    <>
      <section aria-labelledby="merge-after">
        <h3 id="merge-after">The member after the merge</h3>
        <Values of={p.result} beside={taken.includes('join_date') ? p.kept : p.extra} columns={DETAILS} taken={taken} />
        {p.result.has_been_cseed_officer !== p.kept.has_been_cseed_officer && <p class="small">They count as a former officer, as on the extra record.</p>}
      </section>
      {emails.length > 0 && list('merge-emails', 'Emails', emails)}
      {list('merge-moves', 'What moves to this member', moves.length ? moves : [p.moves.formsDeleted ? 'Nothing: the extra record has no events or links.' : 'Nothing: the extra record has no events, forms or links.'])}
      {p.moves.formsDeleted > 0 && list('merge-form', 'The sign-up form', [
        'Both records have a sign-up form, and a member can have only one. The form of the record that stays is kept.',
        'The extra record’s form is deleted from the member database. Undoing the merge puts it back. After 30 days it is gone for good.',
      ])}
      {list('merge-same-as-now', 'What stays as it is', [
        ...p.accounts.map((a) => `The officer account of ${a.name} (${a.email}) stays on, with the same login and access.`),
        ...(p.invites ?? []).map((i) => `The open invite for ${i.name} (${i.email}) stays open.`),
        'The membership agreement and demographics of the record that stays.',
      ])}
    </>
  );
}
