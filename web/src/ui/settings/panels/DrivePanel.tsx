import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { api, endpointUrl } from '../../../lib/api/client';
import type { DriveStatus } from '../../../lib/contracts';
import { Drawer } from '../../components/Drawer';
import { errorMessage, Loading } from '../../components/states';
import { fmtDateTime } from '../../../lib/format';
import { SettingRow } from '../parts';

type Note = { tone: 'positive' | 'negative' | 'info'; text: string };

/** `?drive=` after Google consent returns (server/internal/api/drive.go). */
const RESULT: Record<string, Note> = {
  connected: { tone: 'positive', text: 'Google account connected. Choose the shared drive folder below if it isn’t set yet.' },
  connected_kept: { tone: 'info', text: 'Google account connected. Google didn’t confirm that the account used before lost this dashboard’s access: remove it at myaccount.google.com/connections, signed in as that account.' },
  connected_shared: { tone: 'info', text: 'Google account connected. The account used before keeps this dashboard’s access at Google: the club calendar uses it too, or that couldn’t be checked. Removing it at myaccount.google.com/connections, signed in as that account, could stop the club calendar.' },
  failed: { tone: 'negative', text: 'Google sign-in was cancelled or failed. Nothing changed; try Connect again.' },
  scope_required: { tone: 'negative', text: 'Google didn’t grant Drive access. Connect again and allow access to your Drive files.' },
  scope_required_kept: { tone: 'negative', text: 'Google didn’t grant Drive access, and didn’t confirm that this dashboard’s access was removed. Connect again and allow access to your Drive files, or remove it at myaccount.google.com/connections.' },
  scope_required_shared: { tone: 'negative', text: 'Google didn’t grant Drive access. Connect again and allow access to your Drive files. This dashboard’s access stays at Google: the club calendar or Drive uses the same Google account, or that couldn’t be checked.' },
  not_configured: { tone: 'info', text: 'Google OAuth is not configured on this dashboard yet.' },
};

/** Neither account can be connected before this. The server's own names for it are in Setup details. */
export const NeedsClient = () => <> Add the <a href="#connection-google-oauth">Google OAuth client</a> in Connections first.</>;

/** A Google account's status, the note after its sign-in returns to `?param=`, and what runs on it. */
export function useGoogleAccount<T>(param: string, results: Record<string, Note>, read: () => Promise<T>, onStatus: (st: T) => void) {
  const [st, setSt] = useState<T | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<Note | null>(() => {
    if (typeof location === 'undefined') return null;
    const url = new URL(location.href);
    const r = url.searchParams.get(param);
    if (!r) return null;
    // Report it once: a reload or a shared link must not repeat "connected" or "failed".
    url.searchParams.delete(param);
    history.replaceState(history.state, '', url.pathname + url.search + url.hash);
    return results[r] ?? results.failed!;
  });
  const show = (now: T) => {
    setSt(now);
    onStatus(now);
  };
  const load = () => {
    setError(null);
    read().then(show, setError);
  };
  useEffect(load, []);
  const run = async (fn: () => Promise<T>, done: (after: T) => string) => {
    setBusy(true);
    try {
      const after = await fn();
      show(after);
      setNote({ tone: 'info', text: done(after) });
    } catch (e) {
      setNote({ tone: 'negative', text: errorMessage(e) });
    } finally {
      setBusy(false);
      setConfirming(false);
    }
  };
  return { st, error, note, busy, confirming, setConfirming, load, run };
}

/** Asks before a Google account is disconnected. It can't be closed while that runs. */
export function DisconnectDialog({ id, title, confirm, account, onDisconnect, children }: {
  id: string; title: string; confirm: Record<`data-${string}`, boolean>; account: Pick<ReturnType<typeof useGoogleAccount>, 'busy' | 'confirming' | 'setConfirming'>;
  onDisconnect: () => void; children: ComponentChildren;
}) {
  const { busy, confirming, setConfirming } = account;
  return (
    <Drawer id={id} kind="dialog" dismissible={!busy} open={confirming} onClose={() => setConfirming(false)} title={title}>
      <div class="stack">
        <p>{children}</p>
        <div class="action-row">
          <button type="button" class="btn btn--danger" onClick={onDisconnect} disabled={busy} {...confirm}>
            {busy ? 'Disconnecting…' : 'Disconnect'}
          </button>
          <button type="button" class="btn" onClick={() => setConfirming(false)} disabled={busy}>
            Keep connected
          </button>
        </div>
      </div>
    </Drawer>
  );
}

const gb = (n: number) => `${(n / 1e9).toFixed(1)} GB`;

/**
 * Settings > Google accounts > Google Drive, where files are stored: connect the Google account the dashboard stores receipts and
 * design files as (a member of the club's shared drive), and choose the shared drive folder.
 * Officers never need access to the drive: files open through the dashboard.
 */
export function DrivePanel({ onStatus }: { onStatus: (st: DriveStatus) => void }) {
  const account = useGoogleAccount('drive', RESULT, () => api('driveStatus'), onStatus);
  const { st, error, note, busy, setConfirming, load, run } = account;
  const [folder, setFolder] = useState('');

  const connectHref = endpointUrl('driveConnect');
  const refreshUsage = () => run(() => api('driveStatus', { query: { refresh: '1' } }), () => 'Storage use measured again.');
  const disconnect = () => run(() => api('driveDisconnect'), () => 'Google account disconnected. Uploads fail until one is connected again; stored files stay in Drive.');
  const saveRoot = (e: Event) => {
    e.preventDefault();
    run(() => api('driveRootPut', { body: { folderId: folder.trim() } }), () => 'Folder saved. New receipts and design files go there.');
  };

  let body;
  if (error) {
    body = (
      <p class="notice notice--negative" role="alert" data-drive="error">
        Couldn’t load the Drive status: {errorMessage(error)}{' '}
        <button type="button" class="btn btn--small" onClick={load}>
          Try again
        </button>
      </p>
    );
  } else if (!st) {
    body = <Loading rows={1} label="Loading Google Drive" />;
  } else {
    const trouble = st.needsReconnect || (st.connected && !!st.rootFolderId && !st.rootReachable) || (st.rootReachable && !st.canWrite);
    const place = st.rootReachable && st.rootName ? <>in <strong>{st.rootName}</strong>{st.sharedDrive && ', on the shared drive'}</> : 'in Google Drive';
    const [title, sub] = st.needsReconnect
      ? [st.email ?? 'The Drive account', 'Google revoked access. Uploads are paused until you reconnect.']
      : st.connected
        ? [<span data-drive-email>{st.email}</span>, <>Receipts and design files are stored {place}. Officers open them here and need no access to the drive.</>]
        : st.storage === 'drive'
          ? [<span data-drive-service-account>The server’s service account</span>, <>Receipts and design files are stored {place}. Officers open them here.</>]
          : st.storage === 'local'
            ? ['On this server’s disk', 'To store files in the club’s shared drive, connect the Google account that has Content manager access to it.']
            : ['Not connected', 'Connect the Google account that has Content manager access to the club’s shared drive.'];
    body = (
      <div class="stack stack--tight" data-drive={trouble ? 'needs-attention' : st.connected ? 'connected' : 'not-connected'}>
        <SettingRow title={title} sub={<>{sub}{!st.configured && !st.connected && <NeedsClient />}</>}>
          {st.configured && (!st.connected || st.needsReconnect) && (
            <a class="btn btn--small" href={connectHref} data-reload data-drive-connect aria-label={st.needsReconnect ? 'Reconnect Google Drive' : 'Connect Google Drive'}>
              {st.needsReconnect ? 'Reconnect' : 'Connect'}
            </a>
          )}
          {st.connected && (
            <button type="button" class="btn btn--small btn--danger" onClick={() => setConfirming(true)} disabled={busy} data-drive-disconnect aria-label="Disconnect Google Drive">
              Disconnect
            </button>
          )}
        </SettingRow>
        {st.error && (
          <p class="notice notice--attention" role="status" data-drive-warning>
            {st.error}
          </p>
        )}
        {st.rootReachable && !st.canWrite && (
          <p class="notice notice--attention" role="status">
            The connected account can’t add files to the folder. Give it Content manager access on the shared drive.
          </p>
        )}
        {st.usage && (
          <div data-drive-usage>
            <div class="smeter" role="img" aria-label={`${st.usage.percent} percent of storage used`}>
              <i style={{ width: `${Math.min(100, st.usage.percent)}%` }} />
            </div>
            <p class="snote">
              {gb(st.usage.usedBytes)} of {gb(st.usage.quotaBytes)} used, measured {fmtDateTime(st.usage.measuredAt)}. Owners are told at 70%.{' '}
              <button type="button" class="linkish" onClick={refreshUsage} disabled={busy} data-drive-refresh>
                Measure again
              </button>
            </p>
          </div>
        )}
        {st.connected && !st.rootFromEnv && (
          <form class="stack stack--tight" onSubmit={saveRoot} data-drive-root>
            <label class="field">
              <span class="field-label">Shared drive folder</span>
              <input
                type="text"
                class="input"
                value={folder}
                placeholder={st.rootFolderId || 'https://drive.google.com/drive/folders/…'}
                onInput={(e) => setFolder((e.target as HTMLInputElement).value)}
                required
              />
              <span class="field-hint">Paste the folder’s link from Drive. The dashboard makes Finance, Events, Design requests and Backups folders inside it.</span>
            </label>
            <div class="action-row">
              <button type="submit" class="btn" disabled={busy || !folder.trim()}>
                {busy ? 'Checking…' : 'Check and use folder'}
              </button>
            </div>
          </form>
        )}
      </div>
    );
  }

  return (
    <div class="stack" data-drive-panel>
      {body}
      {note && (
        <p class={`notice notice--${note.tone}`} role="status" data-drive-note>
          {note.text}
        </p>
      )}
      <DisconnectDialog id="drive-disconnect" title="Disconnect Google Drive?" confirm={{ 'data-confirm-drive-disconnect': true }} account={account} onDisconnect={disconnect}>
        Uploads stop until a Google account is connected again, and stored receipts and design files can’t be opened in the meantime. Nothing is deleted from Drive.
      </DisconnectDialog>
    </div>
  );
}
