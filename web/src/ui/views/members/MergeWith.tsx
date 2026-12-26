/** "Merge with…" on a member's profile: choosing the other record, then the same dialog as Needs review. */
import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { api, ApiCallError } from '../../../lib/api/client';
import type { Member, PersonProfile } from '../../../lib/contracts';
import { fmtDate } from '../../../lib/format';
import { href } from '../../../lib/routes';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { DrawerBody, DrawerFoot } from '../../components/Drawer';
import { MemberPicker } from '../../components/MemberPicker';
import { MergeFound } from '../../components/MergeFound';
import { MergeMembers, type Merged } from '../../components/MergeMembers';
import type { MenuItem } from '../../components/people';
import { UndoMergeMembers, type Undone } from '../../components/UndoMergeMembers';

export function useMergeWith(p: PersonProfile | null, on: { onDone: (m: Merged) => void; onUndone: (u: Undone) => void; onSettled: (text: string) => void; onStale: () => void }) {
  const [step, setStep] = useState<'' | 'choose' | 'merge' | 'undo' | 'found'>('');
  const [other, setOther] = useState<Member | null>(null);
  const close = () => {
    setStep('');
    setOther(null);
  };
  const items: MenuItem[] = !p?.merging
    ? []
    : p.merge
      ? [{ label: 'Merge with… (undo the last merge first)', disabled: true, onSelect: () => {} }]
      : [{ label: 'Merge with…', onSelect: () => setStep('choose') }];
  const itself = !!other && other.person_id === p?.id;
  const title = 'Merge with another member';
  let dialog: ComponentChildren = null;
  if (p && step === 'choose')
    dialog = (
      <ConfirmDialog label={title} title={title} under={<p class="muted small">{[p.name, p.emails[0]?.email, `ID ${p.id}`].filter(Boolean).join(' · ')}</p>} busy={false} onClose={close}>
        <DrawerBody>
          <div class="merge-body">
            <MemberPicker initial={other?.person_id} onPick={setOther} />
            {itself ? <p class="field-error" role="alert">This is the same record. Choose another one.</p> : <p class="small muted">Nothing changes yet: the next step compares the two.</p>}
          </div>
        </DrawerBody>
        <DrawerFoot>
          <button type="button" class="btn" onClick={close}>Cancel</button>
          <button type="button" class="btn btn--primary" disabled={!other || itself} onClick={() => setStep('merge')}>Compare</button>
        </DrawerFoot>
      </ConfirmDialog>
    );
  else if (p && other && step === 'merge')
    dialog = (
      <MergeMembers
        ids={[p.id, other.person_id]}
        onBack={() => setStep('choose')}
        onClose={close}
        onStale={on.onStale}
        onDone={(m) => {
          close();
          on.onDone(m);
        }}
      />
    );
  else if (p && step === 'undo')
    dialog = (
      <UndoMergeMembers
        id={p.id}
        onClose={close}
        onStale={on.onStale}
        onDone={(u) => {
          close();
          on.onUndone(u);
        }}
      />
    );
  else if (p && step === 'found')
    dialog = (
      <MergeFound
        id={p.id}
        onClose={() => {
          close();
          on.onStale();
        }}
        onSettled={(text) => {
          close();
          on.onSettled(text);
        }}
      />
    );
  return { items, dialog, undo: () => setStep('undo'), found: () => setStep('found'), unsettled: p?.merge && p.merge.state !== 'merged' ? p.merge : null };
}

/** Nothing about this member can be changed until it is known what became of the merge or its undo. */
export function MergeUnsettled({ merge: m, onReload, onFound }: { merge: NonNullable<PersonProfile['merge']>; onReload: () => void; onFound?: () => void }) {
  const what = `${m.state === 'undoing' ? 'the undo of the merge' : 'the merge'} with the record of ${m.otherName} (ID ${m.otherId})`;
  return (
    <div class="notice notice--attention members-outcome" role="status" data-merge-unsettled>
      <span>
        {m.stuck ? (
          <><strong>{what[0]!.toUpperCase() + what.slice(1)} stopped half way</strong>, because Cloudflare had something unexpected. {onFound ? 'See what was found to settle it.' : 'An admin has to settle it.'}</>
        ) : (
          <><strong>Cloudflare hasn’t confirmed {what} yet.</strong> It may be done, partly done or not done. The dashboard checks again by itself, at the latest before the next sync.</>
        )}{' '}
        Both original records are saved, so nothing is lost. Until it’s settled, neither record can be edited, merged, removed or deleted.
      </span>
      {onFound && <button type="button" class="btn btn--small" onClick={onFound}>See what was found</button>}
      <button type="button" class="btn btn--small" onClick={onReload}>Reload</button>
    </div>
  );
}

/** On Members, for the people who can settle them: the Discord message names nobody. */
export const StuckMerges = ({ members }: { members: { id: string; name: string }[] }) => (
  <div class="notice notice--attention members-notice" data-stuck-merges>
    <span>
      {members.length === 1 ? 'A merge of two member records, or its undo, isn’t finished' : `${members.length} merges of member records, or their undos, aren’t finished`} and can’t finish without a person. See what was found on the page of{' '}
      {members.map((m, i) => (
        <span key={m.id}>{i > 0 && ', '}<a href={href.person(m.id)}>{m.name}</a></span>
      ))}.
    </span>
  </div>
);

/** In About, while the merge can be undone. */
export function MergedRecord({ merge: m, onUndo }: { merge: NonNullable<PersonProfile['merge']>; onUndo: () => void }) {
  return (
    <section class="profile-merges" aria-labelledby="profile-merged">
      <h3 id="profile-merged">Merged record</h3>
      <ul class="profile-list">
        <li data-merged-record={m.otherId}>
          <span>
            {m.otherName} · ID {m.otherId}
            <span class="muted small">Merged {fmtDate(m.at)}{m.by && ` by ${m.by}`} · Undo until {fmtDate(m.undoUntil)}</span>
            {m.alumMark && <span class="small">Changing the potential alum mark ends the undo.</span>}
          </span>
          <button type="button" class="btn btn--small" aria-label={`Undo the merge with ${m.otherName}`} onClick={onUndo}>Undo</button>
        </li>
      </ul>
    </section>
  );
}

/** Until when a merge can be undone that editing this member's potential alum mark would end, or "". Throws when that can't be read: then the mark waits. */
export async function undoOfMark(id: string): Promise<string> {
  const p = await api('personProfile', { params: { id } }).catch((e) => {
    if (e instanceof ApiCallError && e.status === 404) return null;
    throw e;
  });
  return p?.merge?.alumMark ? p.merge.undoUntil : '';
}

/** Asked before that. */
export function MarkEndsUndo({ name, until, busy, onClose, onSure }: { name: string; until: string; busy: boolean; onClose: () => void; onSure: () => void }) {
  const title = 'Change the potential alum mark?';
  return (
    <ConfirmDialog label={title} title={title} under={<p class="muted small">{name}</p>} busy={busy} onClose={onClose}>
      <DrawerBody>
        <p>Two records were merged into this member, and the merge changed this mark. <strong>If you change it, the merge can never be undone.</strong> Otherwise it can be until {fmtDate(until)}.</p>
      </DrawerBody>
      <DrawerFoot>
        <button type="button" class="btn" disabled={busy} onClick={onClose}>Cancel</button>
        <button type="button" class="btn btn--primary" disabled={busy} onClick={onSure}>Change it anyway</button>
      </DrawerFoot>
    </ConfirmDialog>
  );
}
