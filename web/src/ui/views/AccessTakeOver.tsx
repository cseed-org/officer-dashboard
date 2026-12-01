import { useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import type { Hue } from '../../lib/colors';
import type { AccessSyncStatus, AccessTakeOver, AccessTakeOverCandidate, AccessTakeOverPreview } from '../../lib/contracts';
import { fmtDateTime } from '../../lib/format';
import { Drawer } from '../components/Drawer';
import { describe, Field } from '../components/kit';
import { PeopleChip } from '../components/PeopleTable';

const errText = (e: unknown) => (e instanceof ApiCallError || e instanceof Error ? e.message : 'That didn’t work.');
/** Refusals that mean the owner should look at the list again before anything else. */
const LOOK_AGAIN = new Set(['list_changed', 'preview_changed']);
/** A refused take-over or release carries its reason in details (AccessTakeOverRefusal). */
const refusalReason = (e: unknown) => (e instanceof ApiCallError ? ((e.details as { reason?: string } | undefined)?.reason ?? '') : '');

const WAY_BACK = 'give access back by setting the person’s school email, or ticking “Use personal email for sign-in”, on the Officers page (and turning them back on if they were turned off), or by sending an invite with it';

/** What the owner reviewed: the emails and both fingerprints the preview was made with. */
interface Reviewed {
  emails: string[];
  fingerprint: string;
  preview: AccessTakeOverPreview;
}

const MATCH: Record<AccessTakeOverCandidate['match'], string> = {
  active: 'an active account’s sign-in email',
  invite: 'a pending invite’s email',
  turned_off: 'a turned-off account’s email',
  nobody: 'matches no one here',
};

const OUTCOME: Record<AccessTakeOverCandidate['outcome'], { label: string; hue: Hue }> = {
  stays: { label: 'Stays: managed from then on', hue: 'teal' },
  removed: { label: 'Would be removed at the next pass', hue: 'coral' },
  kept: { label: 'Kept while they are an owner: never removed', hue: 'blue' },
};

const WARNING = 'Don’t take over anyone you added to this group by hand on purpose: the dashboard would then remove them when they match no active officer.';

function Who({ c }: { c: AccessTakeOverCandidate }) {
  return (
    <>
      <span class="mono">{c.email}</span>
      {c.name && <span class="muted"> · {c.name}</span>}
      <span class="small muted"> · {MATCH[c.match]}</span>
    </>
  );
}

function Names({ list }: { list: AccessTakeOverCandidate[] }) {
  return (
    <ul class="access-sync-list">
      {list.map((c) => (
        <li key={c.email} data-takeover-confirm-item={c.email}>
          <Who c={c} />
        </li>
      ))}
    </ul>
  );
}

/** The typed confirmation: every consequence spelled out before anything is recorded. */
function ConfirmTakeOver({ r, onClose, onDone, onLookAgain }: { r: Reviewed | null; onClose: () => void; onDone: () => void; onLookAgain: () => void }) {
  const [typed, setTyped] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [lookAgain, setLookAgain] = useState(false);
  const close = () => {
    setTyped('');
    setError(null);
    setLookAgain(false);
    onClose();
  };
  const p = r?.preview ?? null;
  const n = r?.emails.length ?? 0;
  return (
    <Drawer open={!!p} onClose={close} id="takeover" kind="dialog" title={`Take over ${n} ${n === 1 ? 'email' : 'emails'}?`}>
      {p && (
        <div class="stack" data-takeover-confirm>
          <p>Nothing changes in Cloudflare now. From now on the dashboard treats these emails as its own, and its next pass acts on them with every usual check.</p>
          {p.removed.length > 0 && (
            <div class="stack" data-takeover-consequence="removed">
              <p>
                <strong>
                  {p.removed.length === 1 ? 'This one' : `These ${p.removed.length}`} will be removed from Cloudflare at the next pass because {p.removed.length === 1 ? 'it matches' : 'they match'} no active officer
                </strong>
                , and their Cloudflare sessions ended if the sync’s token is allowed to:
              </p>
              <Names list={p.removed} />
              {p.held ? (
                <div class="notice notice--attention small" data-takeover-held>
                  <p>
                    The next pass holds these removals for an owner to approve on this panel, for the reason below. They wait while that reason applies: a 24-hour hold lets them go on their own as soon as fewer removals fall within the last 24 hours, at the latest 24 hours after the most recent one; that can be within hours. Release them now if you’re not sure.
                  </p>
                  {p.holds.map((h) => (
                    <p key={h.guard} data-takeover-hold={h.guard}>
                      {h.reason}
                    </p>
                  ))}
                </div>
              ) : (
                <p class="small" data-takeover-not-held>
                  That is within what the sync removes on its own, so no further approval is asked: they go at the next pass (within the hour, or sooner when someone’s access changes).
                </p>
              )}
            </div>
          )}
          {p.stays.length > 0 && (
            <div class="stack" data-takeover-consequence="stays">
              <p>
                {p.stays.length === 1 ? 'This one stays' : `These ${p.stays.length} stay`} in the group, now managed by the dashboard: removed once {p.stays.length === 1 ? 'it no longer belongs' : 'they no longer belong'} (the person turned off, or the invite expired or revoked).
              </p>
              <Names list={p.stays} />
            </div>
          )}
          {p.kept.length > 0 && (
            <div class="stack" data-takeover-consequence="kept">
              <p>{p.kept.length === 1 ? 'This is an owner’s email' : `These ${p.kept.length} are owners’ emails`}: the dashboard takes {p.kept.length === 1 ? 'it' : 'them'} over, but the sync never removes an owner’s email while they are an owner.</p>
              <Names list={p.kept} />
            </div>
          )}
          <p class="small" data-takeover-undo>
            Until a pass starts removing an email, you can release it from this panel: it goes back to “not recorded” and the dashboard leaves it alone. After it is removed, {WAY_BACK}.
          </p>
          <p class="notice notice--attention small" data-takeover-warning>
            {WARNING}
          </p>
          <Field id="takeover-typed" label={<>Type “{p.confirmPhrase}” to confirm</>}>
            <input class="input" {...describe('takeover-typed')} value={typed} autocomplete="off" spellcheck={false} onInput={(e) => setTyped(e.currentTarget.value)} />
          </Field>
          <p class="field-hint">This is recorded in the audit log with your name and the time, and owners get an alert.</p>
          {error && (
            <div class="notice notice--negative" role="alert" data-takeover-error>
              <p>{error}</p>
              {lookAgain && (
                <button
                  class="btn btn--small"
                  data-takeover-look-again
                  onClick={() => {
                    close();
                    onLookAgain();
                  }}
                >
                  Look again
                </button>
              )}
            </div>
          )}
          <div class="action-row">
            <button
              class="btn btn--danger"
              disabled={busy || lookAgain || typed !== p.confirmPhrase}
              data-takeover-go
              onClick={async () => {
                if (!r) return;
                setBusy(true);
                setError(null);
                try {
                  // Exactly what was reviewed: its emails, the list it came from, and what it said.
                  await api('accessSyncTakeOver', { body: { emails: r.emails, fingerprint: r.fingerprint, previewFingerprint: r.preview.previewFingerprint, confirm: typed } });
                  setTyped('');
                  onDone();
                } catch (e) {
                  setError(errText(e));
                  setLookAgain(LOOK_AGAIN.has(refusalReason(e)));
                } finally {
                  setBusy(false);
                }
              }}
            >
              Take over
            </button>
            <button class="btn" onClick={close}>
              Cancel
            </button>
          </div>
        </div>
      )}
    </Drawer>
  );
}

type TakenOverRow = AccessTakeOver['takenOver'][number];

/** Releasing an email someone holds reads the group first, which a paused sync doesn't do. */
const waitsForResume = (t: TakenOverRow, paused: boolean) => paused && t.releasable && (t.match === 'active' || t.match === 'invite');

function takenOverStatus(t: TakenOverRow, paused: boolean) {
  if (t.state === 'removing') return `A pass has started removing it. Too late to release: once it is removed, ${WAY_BACK}.`;
  if (t.state === 'missing') return 'Removed in Cloudflare by hand since.';
  if (t.addedSince)
    return 'The dashboard has since recorded this email as its own (added again, or confirmed in the group after a pass stopped part-way): nothing to release. To take access away, turn the person off or clear their Cloudflare sign-in email.';
  const release = waitsForResume(t, paused)
    ? 'The sync is paused: resume it to release this email, since the dashboard first checks it is still in the group.'
    : t.match === 'active' || t.match === 'invite'
      ? 'You can release it back to “not recorded” (the dashboard first checks it is still in the group).'
      : 'You can release it back to “not recorded”.';
  if (t.outcome === 'stays') return `Managed by the dashboard. ${release}`;
  if (t.outcome === 'kept') return `An owner’s email: never removed while they are an owner. ${release}`;
  if (t.held) return `Its removal is held: it waits while the hold’s reason applies (a 24-hour hold lets it go on its own). Until a pass starts removing it, you can release it.`;
  return 'Will be removed at the next pass. Until then, you can release it.';
}

/** The owner take-over: emails in the group with no record, picked one by one. */
export function AccessTakeOverSection({ s, onChanged }: { s: AccessSyncStatus; onChanged: () => void }) {
  const t = s.takeOver;
  const [picked, setPicked] = useState<string[]>([]);
  const [reviewed, setReviewed] = useState<Reviewed | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  if (!t || (t.candidates.length === 0 && t.takenOver.length === 0 && t.removed.length === 0)) return null;
  const owner = s.canManage;
  const live = picked.filter((e) => t.candidates.some((c) => c.email === e));
  const review = async () => {
    setBusy(true);
    setError(null);
    try {
      const emails = [...live];
      const fingerprint = t.fingerprint;
      const preview = await api('accessSyncTakeOverPreview', { body: { emails, fingerprint } });
      setReviewed({ emails, fingerprint, preview });
    } catch (e) {
      setError(errText(e));
      onChanged();
    } finally {
      setBusy(false);
    }
  };
  const release = async (email: string) => {
    setBusy(true);
    setError(null);
    try {
      await api('accessSyncRelease', { body: { accessEmail: email } });
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy(false);
      onChanged();
    }
  };
  return (
    <section class="stack" data-access-takeover>
      <h3>Take over emails the dashboard has no record of</h3>
      <p class="small">
        After a database restore the dashboard can lose its record of emails it put in this group, and then it never removes them. An owner can take such emails over, one by one: each is then the dashboard’s own, so it stays while the person is an active officer and is removed once they aren’t.
      </p>
      <p class="small muted">{WARNING}</p>
      {t.candidates.length > 0 && (
        <div class="stack" data-takeover-candidates>
          <h4 class="small">
            In the group, not recorded by the dashboard ({t.candidates.length}){t.readAt && <span class="muted"> · as read {fmtDateTime(t.readAt)}</span>}
          </h4>
          {!t.allowed && t.reason && (
            <p class="notice notice--info small" data-takeover-refused={t.refused ?? ''}>
              {t.reason}
            </p>
          )}
          <ul class="access-sync-list access-takeover-list">
            {t.candidates.map((c) => (
              <li key={c.email} data-takeover-candidate={c.email}>
                {owner ? (
                  <label class="check">
                    <input
                      type="checkbox"
                      data-takeover-pick={c.email}
                      checked={live.includes(c.email)}
                      disabled={!live.includes(c.email) && live.length >= t.max}
                      onChange={(e) => setPicked(e.currentTarget.checked ? [...live, c.email] : live.filter((x) => x !== c.email))}
                    />
                    <span>
                      <Who c={c} />
                    </span>
                  </label>
                ) : (
                  <Who c={c} />
                )}{' '}
                <PeopleChip hue={OUTCOME[c.outcome].hue} data={{ 'data-takeover-outcome': c.outcome }}>
                  {OUTCOME[c.outcome].label}
                </PeopleChip>
              </li>
            ))}
          </ul>
          {owner ? (
            <div class="action-row">
              <button class="btn" disabled={busy || live.length === 0 || (!t.allowed && t.refused !== 'stale')} data-takeover-review onClick={review}>
                Review take-over{live.length ? ` (${live.length})` : ''}
              </button>
              <span class="small muted">Pick each email by name; at most {t.max} at a time.</span>
            </div>
          ) : (
            <p class="small muted">Only an owner can take these over.</p>
          )}
        </div>
      )}
      {t.takenOver.length > 0 && (
        <div class="stack" data-takeover-taken>
          <h4 class="small">Taken over by the dashboard ({t.takenOver.length})</h4>
          <ul class="access-sync-list">
            {t.takenOver.map((x) => (
              <li key={x.email} data-takeover-taken-item={x.email}>
                <span class="mono">{x.email}</span>{' '}
                <PeopleChip hue="violet" data={{ 'data-access-source': 'taken_over' }}>
                  Taken over{x.by ? ` by ${x.by}` : ''}
                </PeopleChip>
                <span class="small muted"> · {fmtDateTime(x.at)}</span>
                <span class="small"> {takenOverStatus(x, s.paused)}</span>
                {owner && x.releasable && !waitsForResume(x, s.paused) && (
                  <>
                    {' '}
                    <button class="btn btn--small" disabled={busy} data-takeover-release={x.email} onClick={() => release(x.email)}>
                      Release
                    </button>
                  </>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
      {t.removed.length > 0 && (
        <div class="stack" data-takeover-removed>
          <h4 class="small">Removed after a take-over, last 7 days ({t.removed.length})</h4>
          <p class="small muted">Out of the group, so there is nothing to release. To give someone access again, set their school or personal email on the Officers page (and turn them back on if they were turned off), or send an invite with it.</p>
          <ul class="access-sync-list">
            {t.removed.map((r) => (
              <li key={r.email + r.removedAt}>
                <span class="mono">{r.email}</span> <span class="small muted">· removed {fmtDateTime(r.removedAt)}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {error && (
        <p class="notice notice--negative" role="alert">
          {error}
        </p>
      )}
      <ConfirmTakeOver
        r={reviewed}
        onClose={() => setReviewed(null)}
        onDone={() => {
          setReviewed(null);
          setPicked([]);
          onChanged();
        }}
        onLookAgain={onChanged}
      />
    </section>
  );
}
