import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { AccessState, AccessSyncItem, AccessSyncStatus } from '../../lib/contracts';
import { ACCESS_SOURCE_LABEL, ACCESS_STATE } from '../../lib/accessEmail';
import { fmtDateTime } from '../../lib/format';
import { PeopleChip } from '../components/PeopleTable';
import { AccessTakeOverSection } from './AccessTakeOver';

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
};

/** What a refused session revoke means for people, then why. The HTTP detail stays in the card's muted line. */
const REVOKE_REFUSED = 'Removed officers stay signed in until their session ends. The sync token can’t end sessions, by design.';

/** The banner above the list when the sync needs someone: failing, held, paused, or unable to end sessions. */
export function AccessSyncBanner({ s }: { s: AccessSyncStatus | null }) {
  if (!s?.configured) return null;
  const lines: string[] = [];
  if (s.paused) lines.push(`The Cloudflare access sync is paused. ${PAUSED_REASON[s.pausedReason ?? ''] ?? ''}`.trim());
  if (s.held) lines.push(s.held.plan.preview ? 'The Cloudflare access sync is ready to start. Someone with Approve sign-in changes reviews it, then presses Start syncing.' : 'Cloudflare access changes are waiting for someone with Approve sign-in changes.');
  if (s.failing) lines.push(`The Cloudflare access sync has been failing since ${fmtDateTime(s.failingSince!)}. Changes are saved and go through when it recovers.`);
  if (s.revokeRefusedAt) lines.push(REVOKE_REFUSED);
  if (s.token?.expiringSoon) lines.push('The Cloudflare access sync token expires within 30 days. Roll it in Cloudflare, replace the token file, then restart.');
  if (!lines.length) return null;
  return (
    <div class="notice notice--attention" role="status" data-access-sync-banner>
      {lines.map((l) => (
        <p key={l}>{l}</p>
      ))}
    </div>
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
  if (!items.length) return null;
  return (
    <div class="stack" {...{ [`data-access-${data}`]: '' }}>
      <h4 class="small">
        {label} ({items.length})
      </h4>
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
  if (!emails.length) return null;
  return (
    <div class="stack" {...{ [`data-access-${data}`]: '' }}>
      <h4 class="small">
        {label} ({emails.length})
      </h4>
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
 * The collapsed "Cloudflare access" section of the Officers page. Approve sign-in changes
 * (`s.canManage`) approves, pauses and resumes; taking over and releasing emails is for owners
 * only, as on the server.
 */
export function AccessSyncPanel({ s, isOwner, onChanged }: { s: AccessSyncStatus; isOwner: boolean; onChanged: () => void }) {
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
  const summary = !s.configured ? 'Off' : s.paused ? 'Paused' : s.held ? (s.held.plan.preview ? 'Ready to start' : 'Changes held') : !s.started ? 'Not started' : s.failing ? 'Failing' : 'On';
  const held = s.held;
  const takeOverHint = isOwner ? 'Remove them by hand, or take them over below.' : 'Remove them by hand; only an owner can take them over.';
  return (
    <details class="card access-sync" data-access-sync open={!!(s.configured && (held || s.paused))}>
      <summary>
        <strong>Cloudflare access</strong> <span class="muted small" data-access-sync-summary>{summary}</span>
      </summary>
      {!s.configured ? (
        <div class="stack">
          <p class="small">
            The Cloudflare access sync isn’t configured on this server. Sign-in emails are only stored: add and remove people in the Officers group in Cloudflare by hand.
          </p>
          {s.noAccessEmail > 0 && <p class="small muted">{s.noAccessEmail} active people have no sign-in email yet.</p>}
        </div>
      ) : (
        <div class="stack">
          <dl class="facts small">
            <Fact label="Group">
              {s.groupName ?? 'Not read yet'} <span class="mono muted">{s.groupId}</span>
            </Fact>
            <Fact label="Status" data="status">
              {s.paused ? `Paused. ${PAUSED_REASON[s.pausedReason ?? ''] ?? ''}` : !s.started ? 'Not started: someone with Approve sign-in changes starts it after a preview.' : s.failing ? 'Failing' : 'Running'}
            </Fact>
            <Fact label="Last success">{s.lastSuccessAt ? fmtDateTime(s.lastSuccessAt) : 'Not yet'}</Fact>
            {s.lastError && <Fact label="Last error">{s.lastError}</Fact>}
            {s.token && (
              <Fact label="Token">{s.token.error ? `Couldn’t check: ${s.token.error}` : `${s.token.status}${s.token.expiresOn ? `, expires ${fmtDateTime(s.token.expiresOn)}` : ', no expiry'}`}</Fact>
            )}
            <Fact label="No sign-in email">{s.noAccessEmail} active people (they cannot be sent a code until they have one)</Fact>
          </dl>
          {s.revokeRefusedAt && (
            <p class="notice notice--attention small" data-access-revoke-warning>
              {REVOKE_REFUSED}{' '}
              <span class="muted" data-access-revoke-detail>
                Since {fmtDateTime(s.revokeRefusedAt)} · HTTP 403 on revoke_user
              </span>
            </p>
          )}
          {held && (
            <section class="stack" data-access-held>
              <h3>{held.plan.preview ? 'Preview: what Start syncing would do' : 'Held for review'}</h3>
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
              {s.canManage ? (
                held.approvable ? (
                  <div class="action-row">
                    <button class="btn btn--primary" disabled={busy} data-access-approve onClick={() => run(() => api('accessSyncApprove', { body: { fingerprint: held.fingerprint } }))}>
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
          )}
          {s.plan && !held && (
            <section class="stack" data-access-plan>
              <h3>Next pass</h3>
              {s.plan.adds.length + s.plan.removes.length === 0 ? <p class="small muted">Nothing to change.</p> : null}
              <ItemList items={s.plan.adds} label="Add" data="plan-adds" />
              <ItemList items={s.plan.removes} label="Remove" data="plan-removes" />
            </section>
          )}
          {s.plan && <ItemList items={s.plan.missing} label="Removed in Cloudflare by hand (left removed)" data="missing" />}
          {/* After switch-on too: emails the dashboard can't remove must never be invisible (review F-1). */}
          {s.plan && !s.plan.preview && (
            <>
              <EmailList emails={s.plan.unrecorded} label="Still in the group, not managed by the dashboard" hint={`Still in Cloudflare; the dashboard doesn’t manage these. ${takeOverHint} This includes anyone turned off whose email the dashboard never recorded, for example after a database restore.`} data="unmanaged" />
              <EmailList emails={s.plan.byHand} label="In the group, not recorded by the dashboard (for example after a restore)" hint={`Still in Cloudflare; the dashboard doesn’t manage these. ${takeOverHint} The dashboard won’t remove these when the person is turned off.`} data="unmanaged-wanted" />
            </>
          )}
          {s.started && isOwner && <AccessTakeOverSection s={s} onChanged={onChanged} />}
          {s.inviteGrants.length > 0 && (
            <div class="stack" data-access-invite-grants>
              <h4 class="small">Granted through invites, before anyone signed in ({s.inviteGrants.length})</h4>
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
          )}
          {s.revocations.length > 0 && (
            <div class="stack" data-access-revocations>
              <h4 class="small">Sessions still to end ({s.revocations.length})</h4>
              <ul class="access-sync-list">
                {s.revocations.map((r) => (
                  <li key={r.email}>
                    <span class="mono">{r.email}</span>
                    {r.lastError && <span class="small muted"> · {r.lastError}</span>}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {s.canManage && (
            <div class="action-row">
              {s.paused ? (
                <button class="btn" disabled={busy} data-access-resume onClick={() => run(() => api('accessSyncResume', {}))}>
                  Resume sync
                </button>
              ) : (
                <button class="btn" disabled={busy} data-access-pause onClick={() => run(() => api('accessSyncPause', {}))}>
                  Pause sync
                </button>
              )}
            </div>
          )}
          {error && (
            <p class="notice notice--negative" role="alert">
              {error}
            </p>
          )}
        </div>
      )}
    </details>
  );
}

/**
 * The sign-in list in Settings › Advanced and in organization setup's review step: whether the
 * dashboard manages it, and, when the first sync is waiting for approval, the preview with
 * the approve action right there.
 */
/** `nested`: under a Settings section's heading, so the title is an h3. */
export function SignInListSetup({ isOwner, nested = false }: { isOwner: boolean; nested?: boolean }) {
  const st = useApi('accessSyncStatus');
  if (st.status !== 'ready') return null;
  const s = st.data;
  const phase = !s.configured ? 'off' : !s.started ? 'waiting' : s.paused ? 'paused' : 'on';
  return (
    <section class="section" aria-labelledby="sign-in-list" data-sign-in-list={phase}>
      <div class="section-head">
        {nested ? <h3 id="sign-in-list">Sign-in list</h3> : <h2 id="sign-in-list">Sign-in list</h2>}
      </div>
      <div class="stack stack--tight">
        {phase === 'off' && (
          <p>
            The dashboard isn’t managing the Cloudflare sign-in list on this server. People you invite are saved with their sign-in email, but they will not get a one-time code until someone adds the address to the Officers group in Cloudflare by hand.
            To have the dashboard do it, run <span class="mono">scripts/setup preview</span> and <span class="mono">scripts/setup apply</span> on the host with the sign-in list token.
          </p>
        )}
        {phase === 'waiting' && (
          <p class="notice notice--attention" role="status" data-sign-in-list-waiting>
            <strong>The sign-in list is waiting for approval.</strong> New people get no one-time code until the first sync is approved.{' '}
            {s.held ? (s.canManage ? 'Review who it would add below, then press Start syncing.' : 'Someone with Approve sign-in changes reviews it, then presses Start syncing.') : 'The preview is being prepared: refresh in a few seconds.'}
          </p>
        )}
        {phase === 'paused' && <p class="notice notice--attention" role="status">The sign-in list sync is paused. New people get no one-time code until someone with Approve sign-in changes resumes it.</p>}
        {phase === 'on' && <p>The dashboard keeps the Cloudflare sign-in list in step with everyone’s sign-in email: a new person can get a one-time code within seconds of being invited.</p>}
        {s.configured && <AccessSyncPanel s={s} isOwner={isOwner} onChanged={st.reload} />}
      </div>
    </section>
  );
}
