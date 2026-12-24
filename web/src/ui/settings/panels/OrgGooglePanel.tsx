import { api, endpointUrl } from '../../../lib/api/client';
import type { OrgGoogleStatus } from '../../../lib/contracts';
import { fmtDateTime, fmtTime } from '../../../lib/format';
import { errorMessage, Loading } from '../../components/states';
import { SettingRow } from '../parts';
import { DisconnectDialog, NeedsClient, useGoogleAccount } from './DrivePanel';

/** `?orgGoogle=` after Google consent returns (server/internal/api/orgcal_oauth.go). */
const RESULT: Parameters<typeof useGoogleAccount>[1] = {
  connected: { tone: 'positive', text: 'Org Google account connected. The four calendars are being set up; officers get their invitations from this account.' },
  connected_kept: { tone: 'info', text: 'Org Google account connected. Google didn’t confirm that the account used before lost this dashboard’s access: remove it at myaccount.google.com/connections, signed in as that account.' },
  connected_shared: { tone: 'info', text: 'Org Google account connected. The account used before keeps this dashboard’s access at Google: Google Drive here uses it too, or that couldn’t be checked. Removing it at myaccount.google.com/connections, signed in as that account, could stop Google Drive here.' },
  failed: { tone: 'negative', text: 'Google sign-in was cancelled or failed. Nothing changed; try Connect again.' },
  scope_required: { tone: 'negative', text: 'Google didn’t grant calendar access. Connect again and allow access to the calendars.' },
  scope_required_kept: { tone: 'negative', text: 'Google didn’t grant calendar access, and didn’t confirm that this dashboard’s access was removed. Connect again and allow access to the calendars, or remove it at myaccount.google.com/connections.' },
  scope_required_shared: { tone: 'negative', text: 'Google didn’t grant calendar access. Connect again and allow access to the calendars. This dashboard’s access stays at Google: the club calendar or Drive uses the same Google account, or that couldn’t be checked.' },
  not_configured: { tone: 'info', text: 'Google Calendar OAuth is not configured on this dashboard yet.' },
};

/**
 * Settings > Google accounts > Club calendar, the organization's Google account (plan decision 1): connect the
 * dedicated org Gmail once; the dashboard then owns the Internal, External, Weekly Programs and
 * Events calendars in it. Connect and Reconnect are navigations to Google consent, not fetches.
 */
export function OrgGooglePanel({ onStatus }: { onStatus: (st: OrgGoogleStatus) => void }) {
  const account = useGoogleAccount('orgGoogle', RESULT, () => api('orgGoogleStatus'), onStatus);
  const { st, error, note, busy, setConfirming, load, run } = account;

  const connectHref = endpointUrl('orgGoogleConnect');

  const disconnect = () =>
    run(
      () => api('orgGoogleDisconnect'),
      (after) =>
        'Org Google account disconnected. Meetings stay on the dashboard; nothing syncs until it is connected again.' +
        (after.grantKept
          ? ' This dashboard’s access may remain at Google, because Drive uses the same account or Google didn’t confirm the removal. Once Drive no longer uses that account, check myaccount.google.com/connections.'
          : ''),
    );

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
    body = <Loading rows={1} label="Loading the club calendar" />;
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
      <DisconnectDialog id="org-google-disconnect" title="Disconnect the org Google account?" confirm={{ 'data-confirm-org-disconnect': true }} account={account} onDisconnect={disconnect}>
        Syncing with {st?.email ?? 'the org account'} stops: new and changed meetings stay on the dashboard only, and Google edits aren’t pulled. The four calendars and
        their events stay in the Google account, and connecting the same account again picks them up.
      </DisconnectDialog>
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
