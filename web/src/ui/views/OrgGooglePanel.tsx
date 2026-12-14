import { useEffect, useState } from 'preact/hooks';
import { api, endpointUrl } from '../../lib/api/client';
import type { OrgGoogleStatus } from '../../lib/contracts';
import { fmtDateTime, fmtTime } from '../../lib/format';
import { Drawer } from '../components/Drawer';
import { errorMessage } from '../components/states';
import { SettingRow } from '../settings/parts';
import { NeedsClient } from './DrivePanel';

/** `?orgGoogle=` after Google consent returns (server/internal/api/orgcal_oauth.go). */
const RESULT: Record<string, { tone: 'positive' | 'negative' | 'info'; text: string }> = {
  connected: { tone: 'positive', text: 'Org Google account connected. The four calendars are being set up; officers get their invitations from this account.' },
  failed: { tone: 'negative', text: 'Google sign-in was cancelled or failed. Nothing changed; try Connect again.' },
  scope_required: { tone: 'negative', text: 'Google didn’t grant calendar access. Connect again and allow access to the calendars.' },
  not_configured: { tone: 'info', text: 'Google Calendar OAuth is not configured on this dashboard yet.' },
};

/**
 * Settings > Google accounts > Club calendar, the organization's Google account (plan decision 1): connect the
 * dedicated org Gmail once; the dashboard then owns the Internal, External, Weekly Programs and
 * Events calendars in it. Connect and Reconnect are navigations to Google consent, not fetches.
 */
export function OrgGooglePanel({ onStatus }: { onStatus: (st: OrgGoogleStatus) => void }) {
  const [st, setSt] = useState<OrgGoogleStatus | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<{ tone: 'positive' | 'negative' | 'info'; text: string } | null>(() => {
    if (typeof location === 'undefined') return null;
    const url = new URL(location.href);
    const r = url.searchParams.get('orgGoogle');
    if (!r) return null;
    // Report it once: a reload or a shared link must not repeat "connected" or "failed".
    url.searchParams.delete('orgGoogle');
    history.replaceState(history.state, '', url.pathname + url.search + url.hash);
    return RESULT[r] ?? RESULT.failed!;
  });
  const load = () => {
    setError(null);
    api('orgGoogleStatus').then(setSt, setError);
  };
  useEffect(load, []);
  useEffect(() => {
    if (st) onStatus(st);
  }, [st]);

  const connectHref = endpointUrl('orgGoogleConnect');

  const disconnect = async () => {
    setBusy(true);
    try {
      const after = await api('orgGoogleDisconnect');
      setSt(after);
      setConfirming(false);
      setNote({
        tone: 'info',
        text:
          'Org Google account disconnected. Meetings stay on the dashboard; nothing syncs until it is connected again.' +
          (after.grantKept
            ? ' Google still lists this dashboard’s access, because another connection here may use the same account or Google didn’t confirm the removal. Once nothing here uses that account, remove the access at myaccount.google.com/connections.'
            : ''),
      });
    } catch (e) {
      setNote({ tone: 'negative', text: errorMessage(e) });
      setConfirming(false);
    } finally {
      setBusy(false);
    }
  };

  let body;
  if (error) {
    body = (
      <p class="notice notice--negative" role="alert" data-org-google="error">
        Couldn’t load the org Google status: {errorMessage(error)}{' '}
        <button type="button" class="btn btn--small" onClick={load}>
          Try again
        </button>
      </p>
    );
  } else if (!st) {
    body = <div class="skel skel--row" aria-busy="true" />;
  } else {
    const trouble = st.needsReconnect || !!st.lastSyncError;
    const stopped = st.connected && !st.configured;
    body = (
      <div class="stack stack--tight" data-org-google={!st.configured ? 'not-configured' : trouble ? 'needs-attention' : st.connected ? 'connected' : 'not-connected'}>
        <SettingRow
          title={st.connected ? <span data-org-google-email>{st.email}</span> : 'Not connected'}
          sub={
            st.connected ? (
              <>
                Meetings, weekly programs and events sync to its four calendars, and invitations come from it.
                {st.configured && <LiveUpdates st={st} />}
              </>
            ) : (
              <>
                Meetings are saved here, and sync once the club’s own Gmail is connected. Don’t use a personal account: the dashboard makes four calendars in it.
                {!st.configured && <NeedsClient />}
              </>
            )
          }
        >
          {st.configured && (!st.connected || trouble) && (
            <a class="btn btn--small" href={connectHref} data-reload data-org-google-connect aria-label={st.connected ? 'Reconnect the club calendar' : 'Connect the club calendar'}>
              {st.connected ? 'Reconnect' : 'Connect'}
            </a>
          )}
          {st.connected && (
            <button type="button" class="btn btn--small btn--danger" onClick={() => setConfirming(true)} disabled={busy} data-org-google-disconnect aria-label="Disconnect the club calendar">
              Disconnect
            </button>
          )}
        </SettingRow>
        {stopped && (
          <p class="notice notice--attention" role="status">
            The Google OAuth client isn’t configured any more, so nothing syncs.<NeedsClient />
          </p>
        )}
        {st.configured && trouble && (
          <p class="notice notice--attention" role="status" data-org-google-warning>
            {st.needsReconnect ? 'Google revoked access to the account. Reconnect to resume syncing.' : 'Some changes may not have reached Google.'}
            {st.lastSyncError && (
              <>
                {' '}
                <span class="muted">{st.lastSyncError}</span>
              </>
            )}
          </p>
        )}
        {st.configured && st.connected && <LiveTrouble st={st} />}
      </div>
    );
  }

  return (
    <div class="stack" data-org-google-panel>
      {body}
      {note && (
        <p class={`notice notice--${note.tone}`} role="status" data-org-google-note>
          {note.text}
        </p>
      )}
      <Drawer id="org-google-disconnect" kind="dialog" dismissible={!busy} open={confirming} onClose={() => setConfirming(false)} title="Disconnect the org Google account?">
        <div class="stack">
          <p>
            Syncing with {st?.email ?? 'the org account'} stops: new and changed meetings stay on the dashboard only, and Google edits aren’t pulled. The four calendars
            and their events stay in the Google account, and connecting the same account again picks them up.
          </p>
          <div class="action-row">
            <button type="button" class="btn btn--danger" onClick={disconnect} disabled={busy} data-confirm-org-disconnect>
              {busy ? 'Disconnecting…' : 'Disconnect'}
            </button>
            <button type="button" class="btn" onClick={() => setConfirming(false)} disabled={busy}>
              Keep connected
            </button>
          </div>
        </div>
      </Drawer>
    </div>
  );
}

const PUSH_REASON: Record<NonNullable<OrgGoogleStatus['push']['reason']>, string> = {
  off: 'Live updates are off, so changes made in Google show up within five minutes.',
  local: 'Live updates need a public https address, so changes made in Google show up within five minutes.',
  failing: 'Google refused live updates. Changes made in Google still show up within five minutes, and the dashboard keeps trying.',
  unverified_domain:
    'Google wants this dashboard’s hostname verified before it sends live updates (“Unauthorized WebHook callback channel”). Changes still show up within five minutes. See the Google setup guide, “Live updates”.',
};
const FAULTS = new Set(['failing', 'unverified_domain']);

/** Whether Google tells the dashboard about changes as they happen, in the row's own line. */
function LiveUpdates({ st: { push } }: { st: OrgGoogleStatus }) {
  if (push.reason) return FAULTS.has(push.reason) ? null : <span data-org-google-push={push.reason}> {PUSH_REASON[push.reason]}</span>;
  if (!push.channels.length) return <span data-org-google-push="starting"> Live updates are starting.</span>;
  const last = push.channels.reduce<number | null>((m, c) => (c.lastMessageAt && (!m || c.lastMessageAt > m) ? c.lastMessageAt : m), null);
  return <span data-org-google-push="live"> Live updates are on{last && `, the last one ${fmtDateTime(new Date(last).toISOString())}`}.</span>;
}

/** What keeps changes waiting, as notices under the row. */
function LiveTrouble({ st: { push, quotaLimitedUntil } }: { st: OrgGoogleStatus }) {
  return (
    <>
      {push.reason && FAULTS.has(push.reason) && (
        <p class="notice notice--attention" data-org-google-push={push.reason}>
          {PUSH_REASON[push.reason]}
        </p>
      )}
      {quotaLimitedUntil && (
        <p class="notice notice--attention" role="status" data-org-google-quota>
          Google’s calendar usage limits were reached. Changes wait until {fmtTime(new Date(quotaLimitedUntil).toISOString())} and then go out.
        </p>
      )}
    </>
  );
}
