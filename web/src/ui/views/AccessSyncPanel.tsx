import { createContext, type ComponentChildren } from 'preact';
import { useContext, useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { AccessState, AccessSyncItem, AccessSyncStatus } from '../../lib/contracts';
import { ACCESS_SOURCE_LABEL, ACCESS_STATE } from '../../lib/accessEmail';
import { fmtDateTime } from '../../lib/format';
import { PeopleChip } from '../components/PeopleTable';
import { AccessTakeOverSection } from './AccessTakeOver';
import { Hn } from '../components/Hn';
import { ErrorState, Loading } from '../components/states';
import { SettingFold, SettingRow } from '../settings/parts';

/** The level of the panel's small sub-list headings (ItemList, EmailList), one below its own. */
const SubLevel = createContext(4);

/** A person's Cloudflare access chip. */
export function AccessChip({ access }: { access: AccessState | undefined }) {
  if (!access || access.state === 'sync_off') return null;
  const s = ACCESS_STATE[access.state];
  return (
    <span title={access.detail || undefined}>
      <PeopleChip hue={s.hue} ghost={!s.hue} data={{ 'data-access-state': access.state }}>
        {s.label}
      </PeopleChip>
    </span>
  );
}

const PAUSED_REASON: Record<string, string> = {
  owner: 'Someone with Approve sign-in changes paused it.',
  verify: 'A write didn’t read back as planned. Check the group in Cloudflare, then resume.',
  group_missing: 'Its Access group no longer exists. Check the group ID, then resume.',
  rejected_write: 'Cloudflare refused a write. Check the group, then resume.',
  unexpected_answer: 'Cloudflare sent an unexpected answer. Check the group, then resume.',
  internal_error: 'It stopped on an internal error. Check the server log, then resume.',
};

/**
 * The sync's state in one word and colour, the same in the panel's summary, the "Access sign-in
 * sync" row of Cloudflare connectors and the Access sync install step. Red for what the attention
 * rules count (paused, waiting for approval, failing, changed by hand, token expiring within 30 days); green when
 * it runs; grey "To do" when the sync is not configured.
 */
export type SyncState = { key: 'off' | 'paused' | 'waiting' | 'failing' | 'drift' | 'token' | 'on'; word: string; badge: string; attention: boolean };
export function accessSyncState(s: AccessSyncStatus): SyncState {
  if (!s.configured) return { key: 'off', word: 'To do', badge: 'badge--neutral', attention: false };
  if (s.paused) return { key: 'paused', word: 'Paused', badge: 'badge--negative', attention: true };
  if (s.held || !s.started) return { key: 'waiting', word: 'Waiting for approval', badge: 'badge--negative', attention: true };
  if (s.failing) return { key: 'failing', word: 'Failing', badge: 'badge--negative', attention: true };
  if (s.drift) return { key: 'drift', word: 'Changed by hand', badge: 'badge--negative', attention: true };
  if (s.token?.expiringSoon) return { key: 'token', word: 'Token expiring', badge: 'badge--negative', attention: true };
  return { key: 'on', word: 'On', badge: 'badge--positive', attention: false };
}

/** Why the sync needs someone, in a few words each: paused, changes held, failing, changed by hand, token expiring. Empty when it does not. */
export function accessSyncAttention(s: AccessSyncStatus | null | undefined): string[] {
  if (!s?.configured) return [];
  const why: string[] = [];
  if (s.paused) why.push('paused');
  if (s.held) why.push(s.held.plan.preview ? 'ready to start, waiting for approval' : 'changes waiting for approval');
  if (s.failing) why.push(`failing since ${fmtDateTime(s.failingSince!)}`);
  if (s.drift && !s.held) why.push('its group was changed in Cloudflare by hand');
  if (s.token?.expiringSoon) why.push('its token expires within 30 days');
  return why;
}

/**
 * The Officers page's one line when the sync needs someone (D-9/D-11): what is wrong and a link
 * to the sync panel, Settings > Sign-in list.
 */
export function AccessSyncAttentionLine({ s }: { s: AccessSyncStatus | null }) {
  const why = accessSyncAttention(s);
  if (!why.length) return null;
  return (
    <p class="notice notice--negative access-sync-line" role="status" data-access-sync-attention>
      <strong>The Cloudflare access sync needs attention:</strong> {why.join('; ')}.{' '}
      <a href="/settings#sign-in-list">Review it in Settings › Sign-in list</a>
    </p>
  );
}

function Fact({ label, children, data }: { label: string; children: ComponentChildren; data?: string }) {
  return (
    <div {...(data ? { [`data-access-sync-${data}`]: '' } : {})}>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function ItemList({ items, label, data }: { items: AccessSyncItem[]; label: string; data: string }) {
  const sub = useContext(SubLevel);
  if (!items.length) return null;
  return (
    <div class="stack" {...{ [`data-access-${data}`]: '' }}>
      <Hn level={sub} class="small">
        {label} ({items.length})
      </Hn>
      <ul class="access-sync-list">
        {items.map((it) => (
          <li key={it.email} data-access-item={it.email}>
            <span class="mono">{it.email}</span>
            {it.name && <span class="muted"> · {it.name}</span>}
            {it.source && it.source !== 'account' && (
              <>
                {' '}
                <PeopleChip hue="amber" data={{ 'data-access-source': it.source }}>
                  {ACCESS_SOURCE_LABEL[it.source]}
                  {it.invitedBy ? ` from ${it.invitedBy}` : ''}
                </PeopleChip>
              </>
            )}
            {it.aliasOf?.length ? (
              <>
                {' '}
                <PeopleChip hue="coral" data={{ 'data-access-alias': '' }}>
                  Alias of {it.aliasOf.join(', ')}
                </PeopleChip>
              </>
            ) : null}
            {it.takenOver && (
              <>
                {' '}
                <PeopleChip hue="violet" data={{ 'data-access-source': 'taken_over' }}>
                  Taken over
                </PeopleChip>
              </>
            )}
            {it.note && <span class="small muted"> {it.note}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}

function EmailList({ emails, label, hint, data }: { emails: string[]; label: string; hint: string; data: string }) {
  const sub = useContext(SubLevel);
  if (!emails.length) return null;
  return (
    <div class="stack" {...{ [`data-access-${data}`]: '' }}>
      <Hn level={sub} class="small">
        {label} ({emails.length})
      </Hn>
      <p class="small muted">{hint}</p>
      <ul class="access-sync-list">
        {emails.map((e) => (
          <li key={e} class="mono">
            {e}
          </li>
        ))}
      </ul>
    </div>
  );
}

/**
 * The Cloudflare access sync itself. Approve sign-in changes (`s.canManage`) approves, pauses and
 * resumes; taking over and releasing emails is for owners only, as on the server. `plain` is the
 * Settings panel: the state first, what needs someone next, and the rest in closed sections.
 * Organization setup shows all of it folded into one.
 */
function AccessSyncPanel({ s, isOwner, onChanged, level = 3, plain = false }: { s: AccessSyncStatus; isOwner: boolean; onChanged: () => void; level?: number; plain?: boolean }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const run = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      onChanged();
    } catch (e) {
      setError(e instanceof ApiCallError || e instanceof Error ? e.message : 'That didn’t work.');
      onChanged();
    } finally {
      setBusy(false);
    }
  };
  // The status an approval was sent from: until the sync has acted on it, say so instead of offering it again.
  const [approved, setApproved] = useState<AccessSyncStatus | null>(null);
  const syncing = !!approved && !s.paused && s.lastSuccessAt === approved.lastSuccessAt && s.failures === approved.failures && (!s.held || s.held.fingerprint === approved.held?.fingerprint);
  const latestOnChanged = useRef(onChanged);
  latestOnChanged.current = onChanged;
  useEffect(() => {
    if (!syncing) return;
    const again = setTimeout(() => latestOnChanged.current(), 3000);
    return () => clearTimeout(again);
  }, [syncing, s]);
  const state = accessSyncState(s);
  const held = s.held;
  const takeOverHint = isOwner ? 'Remove them by hand, or take them over below.' : 'Remove them by hand; only an owner can take them over.';
  const status = s.paused ? `Paused. ${PAUSED_REASON[s.pausedReason ?? ''] ?? ''}` : !s.started ? 'Not started: someone with Approve sign-in changes starts it after a preview.' : s.failing ? 'Failing' : 'Running';
  // A level under the closed section it is in, in Settings.
  const inner = plain ? 4 : level;
  const facts = (
    <dl class="facts small">
      <Fact label="Group">
        {s.groupName ?? 'Not read yet'} <span class="mono muted">{s.groupId}</span>
      </Fact>
      <Fact label="Status" data="status">
        {status}
      </Fact>
      <Fact label="Last success">{s.lastSuccessAt ? fmtDateTime(s.lastSuccessAt) : 'Not yet'}</Fact>
      {s.lastError && <Fact label="Last error">{s.lastError}</Fact>}
      {s.token && (
        <Fact label="Token">{s.token.error ? `Couldn’t check: ${s.token.error}` : `${s.token.status}${s.token.expiresOn ? `, expires ${fmtDateTime(s.token.expiresOn)}` : ', no expiry'}`}</Fact>
      )}
      <Fact label="No sign-in email">{s.noAccessEmail} active people (they cannot be sent a code until they have one)</Fact>
    </dl>
  );
  const heldReview = held && (
    <section class="stack" data-access-held>
      <Hn level={level}>{held.plan.preview ? 'Preview: what Start syncing would do' : 'Held for review'}</Hn>
      {held.holds.map((h) => (
        <p key={h.guard} class="notice notice--info small" data-access-hold={h.guard}>
          {h.reason}
        </p>
      ))}
      <ItemList items={held.plan.adds} label="Add" data="held-adds" />
      <ItemList items={held.plan.removes} label="Remove" data="held-removes" />
      <ItemList items={held.plan.kept} label="Kept (an owner’s email)" data="held-kept" />
      {held.plan.preview && (
        <>
          <EmailList emails={held.plan.byHand} label="In the group, not recorded by the dashboard (for example after a restore)" hint="Still in Cloudflare; the dashboard doesn’t manage these. Remove them by hand." data="by-hand" />
          <EmailList emails={held.plan.unrecorded} label="In the group, matching no one here" hint="Still in Cloudflare; the dashboard doesn’t manage these. Remove them by hand." data="unrecorded" />
          <p class="small muted" data-access-officers-note>
            Anyone you also added to the Officers group by hand keeps that access when the dashboard turns them off: the dashboard never reads or changes that group. Remove them from Officers by hand if you want the dashboard to fully control them.
          </p>
        </>
      )}
      {syncing ? null : s.canManage ? (
        held.approvable ? (
          <div class="action-row">
            <button class="btn btn--primary" disabled={busy} data-access-approve onClick={() => run(async () => { await api('accessSyncApprove', { body: { fingerprint: held.fingerprint } }); setApproved(s); })}>
              {held.plan.preview ? 'Start syncing' : 'Approve these changes'}
            </button>
          </div>
        ) : (
          <p class="small muted">This can’t be approved: fix it in Cloudflare first.</p>
        )
      ) : (
        <p class="small muted">Only someone with Approve sign-in changes can approve held changes.</p>
      )}
    </section>
  );
  // Approving held changes settles the hand edit too, so this waits for nothing held.
  const plan = s.plan;
  const drift = s.drift && !held && (
    <div class="notice notice--negative" role="status" data-access-drift>
      <p>Someone changed this group in Cloudflare by hand. Check who is in it; until then the sync holds any removal.</p>
      {plan && (
        <p data-access-drift-unlisted>
          Include rules that aren’t plain emails, such as everyone or an email domain: <strong>{plan.nonEmailRules}</strong>. Those, exclude rules, require rules and the group’s name aren’t listed here: check them in Cloudflare.
        </p>
      )}
      {s.canManage && plan && (
        <button class="btn" disabled={busy} data-access-drift-checked onClick={() => run(() => api('accessSyncDriftChecked', { body: { fingerprint: plan.groupFingerprint } }))}>
          I have checked it
        </button>
      )}
    </div>
  );
  const nextPass = s.plan && !held && (
    <section class="stack" data-access-plan>
      <Hn level={level}>Next pass</Hn>
      {s.plan.adds.length + s.plan.removes.length === 0 ? <p class="small muted">Nothing to change.</p> : null}
      <ItemList items={s.plan.adds} label="Add" data="plan-adds" />
      <ItemList items={s.plan.removes} label="Remove" data="plan-removes" />
    </section>
  );
  const missing = s.plan && <ItemList items={s.plan.missing} label="Removed in Cloudflare by hand (left removed)" data="missing" />;
  const unmanaged = s.plan && !s.plan.preview && (
    <>
      <EmailList emails={s.plan.unrecorded} label="Still in the group, not managed by the dashboard" hint={`Still in Cloudflare; the dashboard doesn’t manage these. ${takeOverHint} This includes anyone turned off whose email the dashboard never recorded, for example after a database restore.`} data="unmanaged" />
      <EmailList emails={s.plan.byHand} label="In the group, not recorded by the dashboard (for example after a restore)" hint={`Still in Cloudflare; the dashboard doesn’t manage these. ${takeOverHint} The dashboard won’t remove these when the person is turned off.`} data="unmanaged-wanted" />
    </>
  );
  const takeOver = s.started && isOwner && <AccessTakeOverSection s={s} onChanged={onChanged} level={inner} />;
  const grants = s.inviteGrants.length > 0 && (
    <div class="stack" data-access-invite-grants>
      <Hn level={level + 1} class="small">Granted through invites, before anyone signed in ({s.inviteGrants.length})</Hn>
      <ul class="access-sync-list">
        {s.inviteGrants.map((g) => (
          <li key={g.inviteId} data-access-grant={g.email}>
            <span class="mono">{g.email}</span> <span class="muted">· {g.name}</span>
            <span class="small muted">
              {' '}
              · first sent {fmtDateTime(g.firstSentAt)}
              {g.invitedBy ? ` by ${g.invitedBy}` : ''} · reissued {g.reissues} {g.reissues === 1 ? 'time' : 'times'}
            </span>
            {g.longLived && (
              <>
                {' '}
                <PeopleChip hue="coral" data={{ 'data-access-long-lived': '' }}>
                  Kept alive over 14 days
                </PeopleChip>
              </>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
  const revocations = s.revocations.length > 0 && (
    <div class="stack" data-access-revocations>
      <Hn level={level + 1} class="small">Sessions still to end ({s.revocations.length})</Hn>
      <ul class="access-sync-list">
        {s.revocations.map((r) => (
          <li key={r.email}>
            <span class="mono">{r.email}</span>
            {r.lastError && <span class="small muted"> · {r.lastError}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
  const control =
    s.canManage &&
    (s.paused ? (
      <button class="btn" disabled={busy} data-access-resume onClick={() => run(() => api('accessSyncResume', {}))}>
        Resume sync
      </button>
    ) : (
      <button class="btn" disabled={busy} data-access-pause onClick={() => run(() => api('accessSyncPause', {}))}>
        Pause sync
      </button>
    ));
  const failed = error ? (
    <p class="notice notice--negative" role="alert">
      {error}
    </p>
  ) : syncing && (
    <p class="notice" role="status" data-access-syncing>Approved, syncing…</p>
  );
  if (plain) {
    const others = s.plan && !s.plan.preview ? s.plan.unrecorded.length + s.plan.byHand.length : 0;
    const taken = s.takeOver ? s.takeOver.candidates.length + s.takeOver.takenOver.length + s.takeOver.removed.length : 0;
    return (
      <SubLevel.Provider value={4}>
        <div data-access-sync>
          <SettingRow
            title={<>Cloudflare access <span class={`badge ${state.badge}`} data-access-sync-summary={state.key}>{state.word}</span></>}
            sub={[status.replace(/\.?\s*$/, '.'), s.lastSuccessAt ? `Last checked ${fmtDateTime(s.lastSuccessAt)}.` : 'Not checked yet.', s.lastError && `Last error: ${s.lastError}`].filter(Boolean).join(' ')}
          >
            {control}
          </SettingRow>
          {failed}
          {drift}
          {heldReview}
          {nextPass}
          {missing}
          {revocations}
          <div class="folds">
            {grants && <SettingFold level={3} title="Invited, not signed in yet" aside={plural(s.inviteGrants.length)}>{grants}</SettingFold>}
            {(others > 0 || (takeOver && taken > 0)) && (
              <SettingFold level={3} title="In the group, not managed here" aside={plural(Math.max(others, s.takeOver?.candidates.length ?? 0))} data-access-others>
                {unmanaged}
                {takeOver}
              </SettingFold>
            )}
            <SettingFold level={3} title="Group and token" aside={s.groupName ?? 'Not read yet'} data-access-group>{facts}</SettingFold>
          </div>
        </div>
      </SubLevel.Provider>
    );
  }
  return (
    <SubLevel.Provider value={level + 1}>
      {/* Open whenever the sync needs someone, so what needs attention is in view. */}
      <details class="card access-sync" data-access-sync open={accessSyncAttention(s).length > 0}>
        <summary>
          <strong>Cloudflare access</strong> <span class={`badge ${state.badge}`} data-access-sync-summary={state.key}>{state.word}</span>
        </summary>
        <div class="stack">
          {facts}
          {drift}
          {heldReview}
          {nextPass}
          {missing}
          {unmanaged}
          {takeOver}
          {grants}
          {revocations}
          {control && <div class="action-row">{control}</div>}
          {failed}
        </div>
      </details>
    </SubLevel.Provider>
  );
}

const plural = (n: number) => `${n} ${n === 1 ? 'address' : 'addresses'}`;

type Phase = 'off' | 'waiting' | 'paused' | 'on';
const phaseOf = (s: AccessSyncStatus): Phase => (!s.configured ? 'off' : !s.started ? 'waiting' : s.paused ? 'paused' : 'on');

/** What the sign-in list's state means for the people someone invites. */
function PhaseNote({ s, phase }: { s: AccessSyncStatus; phase: Phase }) {
  if (phase === 'off')
    return (
      <p>
        The dashboard isn’t managing the Cloudflare sign-in list on this server. People you invite are saved with their sign-in email, but they will not get a one-time code until someone adds the address to the Officers group in Cloudflare by hand.
        To have the dashboard do it, run <span class="mono">scripts/setup preview</span> and <span class="mono">scripts/setup apply</span> on the host with the sign-in list token.
      </p>
    );
  if (phase === 'waiting')
    return (
      <p class="notice notice--attention" role="status" data-sign-in-list-waiting>
        <strong>The sign-in list is waiting for approval.</strong> New people get no one-time code until the first sync is approved.{' '}
        {s.held ? (s.canManage ? 'Review who it would add below, then press Start syncing.' : 'Someone with Approve sign-in changes reviews it, then presses Start syncing.') : 'The preview is being prepared: refresh in a few seconds.'}
      </p>
    );
  if (phase === 'paused')
    return <p class="notice notice--attention" role="status">The sign-in list sync is paused. New people get no one-time code until someone with Approve sign-in changes resumes it.</p>;
  return <p>The dashboard keeps the Cloudflare sign-in list in step with everyone’s sign-in email: a new person can get a one-time code within seconds of being invited.</p>;
}

type Sync = ReturnType<typeof useApi<'accessSyncStatus'>>;

/** Settings > Sign-in list. `sync` is the pop-up's own read, so an approval updates its counts; `onChanged` runs after any change. */
export function SignInListPanel({ isOwner, sync, onChanged }: { isOwner: boolean; sync: Sync; onChanged: () => void }) {
  if (sync.status === 'loading') return <Loading rows={3} label="Loading the sign-in list" />;
  if (sync.status === 'error') return <ErrorState error={sync.error} onRetry={sync.reload} />;
  const s = sync.data;
  const phase = phaseOf(s);
  return (
    <div class="sign-in-list" data-sign-in-list={phase}>
      <PhaseNote s={s} phase={phase} />
      {s.configured ? (
        <AccessSyncPanel s={s} isOwner={isOwner} plain onChanged={() => { sync.reload(); onChanged(); }} />
      ) : (
        s.noAccessEmail > 0 && <p class="snote">{s.noAccessEmail} active people have no sign-in email yet.</p>
      )}
    </div>
  );
}

/** The sign-in list in organization setup's review step: whether the dashboard manages it, and the whole sync panel when it does. */
export function SignInListSetup({ isOwner }: { isOwner: boolean }) {
  const st = useApi('accessSyncStatus');
  if (st.status !== 'ready') return null;
  const s = st.data;
  const phase = phaseOf(s);
  return (
    <section class="section sign-in-list" aria-labelledby="sign-in-list" data-sign-in-list={phase}>
      <div class="section-head">
        <h2 id="sign-in-list">Sign-in list</h2>
      </div>
      <div class="stack stack--tight">
        <PhaseNote s={s} phase={phase} />
        {s.configured && <AccessSyncPanel s={s} isOwner={isOwner} level={3} onChanged={st.reload} />}
      </div>
    </section>
  );
}
