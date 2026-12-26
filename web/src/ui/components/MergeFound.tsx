/** A merge, or its undo, that didn't finish: what Cloudflare holds of it now, what is in the way, and "Look again". */
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { MemberMergeFound, MergeThing } from '../../lib/contracts';
import { fmtDateTime, fmtTime } from '../../lib/format';
import { ConfirmDialog } from './ConfirmDialog';
import { DrawerBody, DrawerFoot } from './Drawer';
import { MergeBody } from './MergeBody';
import { ownersOnly } from './OfficerLink';
import { errorMessage } from './states';

const GUIDE = 'https://github.com/cseed-org/officer-dashboard/blob/main/docs/deploy/troubleshooting.md#a-merge-of-two-members-stopped-half-way';

/** Where it stands and what looking again does, in one or two sentences. */
function standing(f: MemberMergeFound, what: string): string {
  if (f.answer === 'not_connected') return 'Cloudflare isn’t connected, so nobody can look. Whoever runs the server has to connect it again first.';
  if (f.answer === 'unreadable') return 'Cloudflare answers with something the dashboard can’t read, so there is nothing to compare. Someone with access to the member database has to look at it.';
  if (f.answer === 'silent') return 'Cloudflare doesn’t answer now. Try again in a few minutes. The dashboard keeps trying by itself too.';
  if (f.stands === 'unknown') return 'Cloudflare holds something that isn’t from before, during or after it, so the dashboard can’t settle it. Someone with access to the databases has to compare them, with the steps below. Then look again.';
  if (f.tryAgainAt) return `What the dashboard sent last can still run until ${fmtTime(f.tryAgainAt)}. Look again after that.`;
  const last = f.inTheWay.find((t) => t.kind === 'other');
  if (last) return `Nothing is in the way that the dashboard can name. Look again. If it stays, the last look said: ${last.name}.`;
  if (f.inTheWay.length) return `${f.stands === 'end' ? `Cloudflare has finished ${what}, but here it would change something that isn’t only about these two` : `Cloudflare stopped part of the way through ${what}, and can’t go on or back`}. Settle what is in the way, then look again.`;
  if (f.stands === 'start') return `Cloudflare holds everything as it was before ${what}. Look again to close it. Nothing will have changed.`;
  return f.stands === 'end' ? `Cloudflare has finished ${what}. Look again to finish it here too.` : `Cloudflare stopped part of the way through ${what}. Look again to go on, or back if that isn’t possible.`;
}

/** Never says to change one of the two: both are locked, and another change would make it worse. */
function thingLine({ kind, name, person }: MergeThing) {
  const who = person?.name;
  switch (kind) {
    case 'address':
      return who
        ? `The email ${name} is ${who}’s too. Take it off ${who}’s record, not off these two. If it isn’t on that record, it was confirmed for them from an event: see the steps below.`
        : `Somebody else has a claim on the email ${name}. See the steps below.`;
    case 'visit':
      return `An event visit with the email ${name}${who ? ` is ${who}’s` : ' is somebody else’s'}, and would change hands. See the steps below.`;
    case 'officer':
      return `Whose officer account this is would change: ${name}.${who ? ` ${who} is involved too.` : ''} Check the account’s emails, or see the steps below.`;
    case 'alum':
      return 'The potential alum mark was changed since the merge. See the steps below.';
    case 'structure':
      return 'The structure of the member database was changed. Whoever runs the membership site has to change it back.';
    case 'other': // said above
      return null;
  }
}

/** `onSettled` gets what became of it. */
export function MergeFound({ id, onClose, onSettled }: { id: string; onClose: () => void; onSettled: (text: string) => void }) {
  const state = useApi('memberMergeFound', { params: { id } });
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState('');
  const notice = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (said) notice.current?.focus();
  }, [said]);
  const f = state.data;
  const what = f?.kind === 'undo' ? 'the undo' : 'the merge';
  const look = async () => {
    if (!f || busy) return;
    setBusy(true);
    setSaid('');
    try {
      const { result } = await api('memberMergeLookAgain', { params: { id } });
      if (result === 'done') return onSettled(f.kind === 'undo' ? 'The undo is finished: the two records are separate again.' : 'The merge is finished: the two records are one member now.');
      if (result === 'back') return onSettled(f.kind === 'undo' ? 'The undo was given up. The records are still merged, as before it.' : 'The merge was given up. Both records are as they were before it.');
      state.set(await api('memberMergeFound', { params: { id } }));
      setSaid(result === 'waiting' ? 'The dashboard looked, and Cloudflare hasn’t confirmed it yet.' : 'The dashboard looked, and it still can’t be settled.');
    } catch (e) {
      if (e instanceof ApiCallError && e.status === 404) return onSettled('It is settled.');
      setSaid(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };
  const title = `What was found of ${f?.kind === 'undo' ? 'the undo' : 'the merge'}`;
  return (
    <ConfirmDialog label={title} title={title} under={f && <p class="muted small">Started {fmtDateTime(f.at)}{f.by && ` by ${f.by}`}</p>} busy={busy} onClose={onClose}>
      <DrawerBody>
        <MergeBody data-merge-found>
          {f ? (
            <>
              <p>{f.kept.name} (ID {f.kept.id}) stays, and {f.extra.name} (ID {f.extra.id}) is the extra record.</p>
              <p>{standing(f, what)}</p>
              {f.inTheWay.some((t) => t.kind !== 'other') && (
                <section aria-labelledby="found-way">
                  <h3 id="found-way">What is in the way</h3>
                  <ul class="merge-list">{f.inTheWay.map((t, i) => <li key={i}>{thingLine(t)}</li>)}</ul>
                </section>
              )}
              <p class="small">The saved copy of both records stays until this is settled. <a href={GUIDE} target="_blank" rel="noreferrer">Steps for someone with access to the databases</a></p>
            </>
          ) : state.status === 'error' ? (
            <>
              <p class="notice notice--negative" role="alert">{errorMessage(state.error)}</p>
              <button type="button" class="btn btn--small" onClick={state.reload}>Try again</button>
            </>
          ) : (
            <p role="status">Asking Cloudflare…</p>
          )}
        </MergeBody>
      </DrawerBody>
      <DrawerFoot>
        {said && <p class="notice notice--attention" role="alert" tabIndex={-1} ref={notice}>{said}</p>}
        {f?.needs && <p class="notice notice--attention">{f.needs === 'owner' ? ownersOnly('settle this') : 'An officer account has an email of one of these records, so settling this needs the Deactivate accounts permission.'}</p>}
        <button type="button" class="btn" disabled={busy} onClick={onClose}>Close</button>
        {f && !f.needs && f.answer !== 'not_connected' && <button type="button" class="btn btn--primary" disabled={busy} onClick={() => void look()}>{busy ? 'Looking…' : 'Look again'}</button>}
      </DrawerFoot>
    </ConfirmDialog>
  );
}
