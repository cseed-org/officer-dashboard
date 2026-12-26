/** Undoing a merge: what goes back and what can't, by the server's own trial of it, and then the undo. */
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { MemberMergeUndoPreview, MergeStay } from '../../lib/contracts';
import { fmtDate, plural } from '../../lib/format';
import { ConfirmDialog } from './ConfirmDialog';
import { DrawerBody, DrawerFoot } from './Drawer';
import { MergeBody } from './MergeBody';
import { emailsOf, isLost, joined, movedList, recordName, UNSURE } from './mergeDetails';
import { ownersOnly } from './OfficerLink';
import { errorMessage } from './states';

/** `personId` and `name` are the record that is one of its own again. */
export type Undone = { text: string; personId: string; name: string };

const KIND: Record<MergeStay['kind'], (name: string) => string> = {
  confirmed: (n) => `The confirmed email ${n}`,
  builders: (n) => `The Launchpad builder ${n}`,
  links: (n) => `The link to the officer account of ${n}`,
  dismissals: (n) => `The answer “Not the same person” about ${n}`,
  merged: () => 'A record that was merged earlier',
  reviews: (n) => `The question about the guest ${n}`,
  guests: (n) => `The visit of ${n}`,
};
/** What is gone since has no name. */
function stayLine(s: MergeStay) {
  const what = s.name || s.kind === 'merged' ? KIND[s.kind](s.name) : `${KIND[s.kind]('').replace(/( (of|about|the guest))* ?$/, '')} (gone since)`;
  const at = s.event ? ` at ${s.event}` : '';
  if (s.unclear) return `${what}${at} can’t be shown to be one record’s. It ${s.goes === 'extra' ? 'goes to the other record, which has that email' : 'stays with this member'}.`;
  return `${what}${at} was changed since the merge, so it stays as it is now.`;
}

function backLines(p: MemberMergeUndoPreview): string[] {
  const { guests } = p.back;
  const moved = movedList({ ...p.back, guests: 0 });
  return [
    'Both records go back to how they were before the merge. What was changed in this member’s other details since then stays.',
    moved ? `Back to the other record: ${moved}.` : 'No events, forms or links go back to the other record.',
    guests && `${plural(guests, 'visit')} ${guests === 1 ? 'belongs' : 'belong'} to a guest again, because both records have that email.`,
    p.addresses.length && `Confirmed for the other record again: ${p.addresses.join(', ')}.`,
    p.alum && `After it, ${p.alum.kept && p.alum.extra ? 'both records have' : p.alum.extra ? 'the other record has' : 'this member has'} the potential alum mark.`,
  ].filter(Boolean) as string[];
}

export function UndoMergeMembers({ id, onClose, onDone, onStale }: { id: string; onClose: () => void; onDone: (u: Undone) => void; onStale: () => void }) {
  const state = useApi('memberMergeUndoPreview', { params: { id } });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const p = state.data;
  /** An undo was sent and failed, and there is nothing to confirm any more: only what it said counts. */
  const [over, setOver] = useState(false);
  /** The answer to an undo was lost, so with no merge left to undo, it was done. */
  const lost = useRef(false);
  const tried = useRef(false);
  const notice = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (error) notice.current?.focus();
  }, [error, over]);
  const refused = state.status === 'error' ? errorMessage(state.error) : '';
  const leave = () => {
    onClose();
    if (tried.current || refused) onStale();
  };
  const done = (of: MemberMergeUndoPreview) => {
    const name = recordName(of.extra);
    onDone({ text: `The merge is undone: the two records of ${recordName(of.kept)} are separate again.`, personId: of.extra.person_id, name });
  };
  const undo = async () => {
    if (!p || busy) return;
    setBusy(true);
    setError('');
    try {
      await api('memberMergeUndo', { params: { id }, body: { fingerprint: p.fingerprint } });
      return done(p);
    } catch (e) {
      tried.current = true;
      if (isLost(e)) lost.current = true;
      try {
        state.set(await api('memberMergeUndoPreview', { params: { id } }));
        setError(errorMessage(e));
      } catch (again) {
        if (lost.current && again instanceof ApiCallError && again.status === 404) return done(p);
        setOver(true);
        setError(lost.current ? UNSURE : errorMessage(e));
      }
    }
    setBusy(false);
  };
  const title = 'Undo this merge?';
  const said = error && <p class="notice notice--negative" role="alert" tabIndex={-1} ref={notice}>{error}</p>;
  return (
    <ConfirmDialog label={title} title={title} under={p && <p class="muted small">{recordName(p.kept)} · ID {p.kept.person_id} · undo until {fmtDate(p.undoUntil)}</p>} busy={busy} onClose={leave}>
      <DrawerBody>
        <MergeBody data-undo-merge>
          {over ? (
            said
          ) : p ? (
            <>
              <section aria-labelledby="undo-back">
                <h3 id="undo-back">What goes back</h3>
                <ul class="merge-list">{backLines(p).map((l) => <li key={l}>{l}</li>)}</ul>
              </section>
              <section aria-labelledby="undo-other">
                <h3 id="undo-other">The other record</h3>
                <p class="small">{[recordName(p.extra), ...emailsOf(p.extra), `joined ${joined(p.extra)}`, `ID ${p.extra.person_id}`].join(' · ')}</p>
              </section>
              {p.stays.length > 0 && (
                <section aria-labelledby="undo-stays">
                  <h3 id="undo-stays">What can’t go back as it was</h3>
                  <ul class="merge-list">{p.stays.map((s, i) => <li key={i}>{stayLine(s)}</li>)}</ul>
                </section>
              )}
            </>
          ) : refused ? (
            <>
              <p class="notice notice--negative" role="alert">{refused}</p>
              <button type="button" class="btn btn--small" onClick={state.reload}>Try again</button>
            </>
          ) : (
            <p role="status">Looking up what goes back…</p>
          )}
        </MergeBody>
      </DrawerBody>
      <DrawerFoot>
        {!over && said}
        {p?.needs && !over && (
          <p class="notice notice--attention">{p.needs === 'owner' ? ownersOnly('undo this merge') : 'An officer account has an email of one of these records, so undoing the merge needs the Deactivate accounts permission.'}</p>
        )}
        <button type="button" class="btn" disabled={busy} onClick={leave}>{refused || over ? 'Close' : 'Cancel'}</button>
        {!refused && !over && !p?.needs && <button type="button" class="btn btn--primary" disabled={busy || !p} onClick={() => void undo()}>{busy ? 'Undoing…' : 'Undo the merge'}</button>}
      </DrawerFoot>
    </ConfirmDialog>
  );
}
