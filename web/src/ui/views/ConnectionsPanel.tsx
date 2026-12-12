import { h } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import type { Connection, ConnectionsResponse, ConnectionTest } from '../../lib/contracts';
import { Drawer } from '../components/Drawer';
import { errorMessage } from '../components/states';
import { fmtDate } from '../../lib/format';
import type { SetupStatus } from '../../lib/contracts';

type Tone = 'positive' | 'negative' | 'info' | 'attention';
type Note = { tone: Tone; text: string };

const STATE: Record<Connection['state'], { badge: string; word: string }> = {
  active: { badge: 'badge--positive', word: 'Active' },
  incomplete: { badge: 'badge--attention', word: 'Incomplete' },
  unset: { badge: 'badge--off', word: 'Not set' },
};
const SOURCE: Record<Connection['source'], string> = { dashboard: 'Saved in dashboard', host: 'Server file', none: 'None' };

/** The server refuses a Google OAuth change that would leave connected Google accounts unusable until the owner confirms. */
const needsReconnect = (e: unknown) =>
  e instanceof ApiCallError && e.status === 409 && (e.details as { reason?: string } | undefined)?.reason === 'reconnect_required';
/** The refusal's message, with the host commands it refers to when it carries them. */
const refusalText = (e: unknown) => {
  const commands = e instanceof ApiCallError ? (e.details as { enableCommands?: string[] } | undefined)?.enableCommands : undefined;
  return commands?.length ? `${errorMessage(e)} Commands: ${commands.join(' ; ')}` : errorMessage(e);
};
const reconnectNote = (n: number) =>
  n > 0 ? ` ${n === 1 ? 'One connected Google account' : `${n} connected Google accounts`} must be connected again.` : '';

const testNote = (t: ConnectionTest): Note => ({ tone: t.ok ? 'positive' : 'negative', text: `${t.ok ? 'Test passed' : 'Test failed'}. ${t.message}` });

/**
 * One connection, as a row of the ledger table: what it is for, its status (a dot plus a
 * word), where its value comes from, when it last changed, and Replace / Test / Remove.
 * Replace opens a panel under the row. A secret is typed into a password field that is
 * never pre-filled, and is dropped from memory as soon as it is saved; the server never
 * sends a saved secret back.
 */
export function ConnectionRow({ conn, writable, onChange, connectsTo }: {
  conn: Connection; writable: boolean; onChange: (c: Connection) => void;
  /** Set in Settings › Advanced: the row of a connector table (Connection, Source, Status, Managed), `connectsTo` filling its Source column. */
  connectsTo?: string;
}) {
  const connector = connectsTo !== undefined;
  const [editing, setEditing] = useState(false);
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState<'' | 'test' | 'save' | 'remove'>('');
  const [note, setNote] = useState<Note | null>(null);
  const [failed, setFailed] = useState(false); // the last save was refused because its test failed
  const [forced, setForced] = useState(false); // the owner chose "save anyway"
  const [confirmReconnect, setConfirmReconnect] = useState(false); // the last change was refused: accounts would have to reconnect
  const [removing, setRemoving] = useState(false);

  const open = () => {
    // Values that are not secret start from what is in effect; secrets always start empty.
    setValues(Object.fromEntries(conn.fields.filter((f) => !f.secret && f.value).map((f) => [f.name, f.value!])));
    setNote(null);
    setFailed(false);
    setForced(false);
    setConfirmReconnect(false);
    setEditing(true);
  };
  const close = () => {
    setValues({});
    setFailed(false);
    setForced(false);
    setConfirmReconnect(false);
    setEditing(false);
  };
  const candidate = () => Object.fromEntries(conn.fields.map((f) => [f.name, (values[f.name] ?? '').trim()]));
  const complete = conn.fields.every((f) => (values[f.name] ?? '').trim() !== '');

  const test = async (withValues: boolean) => {
    setBusy('test');
    setNote(null);
    try {
      setNote(testNote(await api('connectionTest', { params: { name: conn.name }, body: withValues ? { values: candidate() } : {} })));
    } catch (e) {
      setNote({ tone: 'negative', text: errorMessage(e) });
    } finally {
      setBusy('');
    }
  };
  const save = async (force: boolean, reconnect = false) => {
    setBusy('save');
    setNote(null);
    try {
      const saved = await api('connectionPut', {
        params: { name: conn.name },
        body: { values: candidate(), ...(force ? { force: true } : {}), ...(reconnect ? { reconnect: true } : {}) },
      });
      onChange(saved.connection);
      close();
      const lost = reconnectNote(saved.reconnectRequired);
      setNote(
        saved.test.ok && !lost
          ? { tone: 'positive', text: `Saved and in use. ${saved.test.message}` }
          : saved.test.ok
            ? { tone: 'attention', text: `Saved and in use.${lost}` }
            : { tone: 'attention', text: `Saved and in use, although the test failed. ${saved.test.message}${lost}` },
      );
    } catch (e) {
      const refused = e instanceof ApiCallError && e.status === 409 && (e.details as { reason?: string } | undefined)?.reason === 'test_failed';
      setFailed(refused);
      setForced(force);
      setConfirmReconnect(needsReconnect(e));
      setNote({ tone: 'negative', text: refusalText(e) });
    } finally {
      setBusy('');
    }
  };
  const [removeRefused, setRemoveRefused] = useState<string | null>(null);
  const closeRemove = () => {
    setRemoving(false);
    setRemoveRefused(null);
  };
  const remove = async (reconnect: boolean) => {
    setBusy('remove');
    try {
      const cleared = await api('connectionDelete', { params: { name: conn.name }, ...(reconnect ? { query: { reconnect: 'true' as const } } : {}) });
      onChange(cleared.connection);
      setNote({
        tone: cleared.reconnectRequired > 0 ? 'attention' : 'info',
        text:
          (cleared.connection.source === 'host' ? 'Removed. The value in the server’s own file is in use again.' : 'Removed. This connection is now off.') +
          reconnectNote(cleared.reconnectRequired),
      });
      closeRemove();
    } catch (e) {
      if (needsReconnect(e)) {
        // Keep the dialog open: the owner decides whether everyone reconnects.
        setRemoveRefused(errorMessage(e));
      } else {
        setNote({ tone: 'negative', text: refusalText(e) });
        closeRemove();
      }
    } finally {
      setBusy('');
    }
  };

  const st = STATE[conn.state];
  const id = `connection-${conn.name}`;
  const adding = conn.state === 'unset';
  const changed = conn.updatedAt ? (
    <>
      <span class="nowrap">{fmtDate(conn.updatedAt)}</span>
      {conn.updatedBy && <span class="cell-sub">by {conn.updatedBy}</span>}
    </>
  ) : conn.source === 'host' ? (
    <span>On the server</span>
  ) : (
    <span>Never</span>
  );
  const what = conn.fields.length === 1 ? conn.fields[0]!.label : `${conn.label} values`;
  return (
    <tbody id={id} data-connection={conn.name} data-state={conn.state} data-source={conn.source}>
      <tr class={editing || note || conn.note ? 'is-open' : undefined}>
        <th scope="row">
          <span class="cell-title">{conn.label}</span>
          <span class="cell-sub">{conn.purpose}</span>
          <dl class="conn-fields">
            {conn.fields.map((f) => (
              <div key={f.name}>
                <dt>{f.label}</dt>
                <dd data-connection-field={f.name}>{f.secret ? (f.set ? 'Saved. Not shown.' : 'Not set') : f.value ? <span class="mono">{f.value}</span> : 'Not set'}</dd>
              </div>
            ))}
          </dl>
        </th>
        {connector && (
          <td data-label="Source">
            <span data-connector-source>{connectsTo}</span>
          </td>
        )}
        <td data-label="Status">
          <span class={`badge ${st.badge}`} role="status" data-connection-state>
            {st.word}
          </span>
        </td>
        {!connector && (
          <td data-label="Source">
            <span data-connection-source>{SOURCE[conn.source]}</span>
          </td>
        )}
        {!connector && (
          <td data-label="Last changed" data-connection-changed>
            {changed}
          </td>
        )}
        {connector && (
          <td data-label="Managed">
              <span class="managed-where" data-managed-where="dashboard">In the dashboard</span>
              <span class="cell-sub">
                <span data-connection-source>{SOURCE[conn.source]}</span>
                {' · '}
                <span data-connection-changed>{conn.updatedAt ? <>changed {fmtDate(conn.updatedAt)}{conn.updatedBy && <> by {conn.updatedBy}</>}</> : conn.source === 'host' ? 'value from the server file' : 'never changed'}</span>
              </span>
          </td>
        )}
        <td data-label={connector ? 'Action' : 'Actions'}>
          <span class="row-actions">
            <button type="button" class="linkish" onClick={editing ? close : open} disabled={!writable || !!busy} aria-expanded={editing} aria-label={`${adding ? 'Add' : 'Replace'} ${conn.label}`} data-connection-replace>
              {adding ? 'Add' : 'Replace'}
            </button>
            <button type="button" class="linkish" onClick={() => test(false)} disabled={conn.state !== 'active' || !!busy} aria-label={`Test ${conn.label}`} data-connection-test>
              {busy === 'test' && !editing ? 'Testing…' : 'Test'}
            </button>
            <button type="button" class="linkish linkish--danger" onClick={() => setRemoving(true)} disabled={!writable || conn.source !== 'dashboard' || !!busy} aria-label={`Remove ${conn.label}`} data-connection-remove>
              Remove
            </button>
          </span>
          {/* In the Actions cell, which always renders, so Remove opens it whatever the row shows. */}
          <Drawer id={`${id}-remove`} kind="dialog" dismissible={!busy} open={removing} onClose={closeRemove} title={`Remove the saved ${conn.label.toLowerCase()} key?`}>
            <div class="stack">
              <p>The value saved in the dashboard is deleted. The value in the server’s own file is used again if there is one; otherwise this connection is turned off.</p>
              {removeRefused && (
                <p class="notice notice--attention" role="status" data-connection-remove-refused>
                  {removeRefused}
                </p>
              )}
              <div class="action-row">
                {removeRefused ? (
                  <button type="button" class="btn btn--danger" onClick={() => void remove(true)} disabled={!!busy} data-confirm-connection-remove-reconnect>
                    {busy === 'remove' ? 'Removing…' : 'Remove and require reconnecting'}
                  </button>
                ) : (
                  <button type="button" class="btn btn--danger" onClick={() => void remove(false)} disabled={!!busy} data-confirm-connection-remove>
                    {busy === 'remove' ? 'Removing…' : 'Remove'}
                  </button>
                )}
                <button type="button" class="btn" onClick={closeRemove} disabled={!!busy}>
                  Keep
                </button>
              </div>
            </div>
          </Drawer>
        </td>
      </tr>
      {(editing || note || conn.note) && (
        <tr>
          <td class="dt-panel" colSpan={5}>
            <div class="stack stack--tight">
              {conn.note && <p class="field-hint">{conn.note}</p>}
              {editing && (
                <form
                  class="ledger-panel"
                  autocomplete="off"
                  data-connection-form
                  onSubmit={(e) => {
                    e.preventDefault();
                    save(false);
                  }}
                >
                  <div>
                    {h(connector ? 'h4' : 'h3', null, `${adding ? 'Add' : 'Replace'}: ${what}`)}
                    <p class="field-hint">{adding ? 'The value is used only when you select Save.' : 'The current value is never shown. The new value replaces it only when you select Save.'}</p>
                  </div>
                  {conn.fields.map((f) => {
                    const input = {
                      class: f.secret ? 'input mono' : 'input',
                      name: `${conn.name}-${f.name}`,
                      autocomplete: 'off',
                      autocapitalize: 'off',
                      autocorrect: 'off',
                      spellcheck: false,
                      'data-1p-ignore': true,
                      'data-lpignore': 'true',
                      value: values[f.name] ?? '',
                      onInput: (e: Event) => {
                        const value = (e.target as HTMLInputElement).value;
                        setValues((v) => ({ ...v, [f.name]: value }));
                        setFailed(false);
                        setConfirmReconnect(false);
                      },
                      required: true,
                    } as const;
                    return (
                      <label class="field" key={f.name}>
                        <span class="field-label">
                          {f.label} <span class="field-req">(required)</span>
                        </span>
                        {f.secret ? <input type="password" {...input} /> : <input type="text" {...input} />}
                        {f.secret && <span class="field-hint">Paste the new value. It is saved on the server as a secret file and is not shown again.</span>}
                      </label>
                    );
                  })}
                  <p class="field-hint">{conn.testNote} Saving runs the same test first.</p>
                  <div class="conn-test">
                    <button type="button" class="btn" onClick={() => test(true)} disabled={!!busy || !complete} data-connection-test-candidate>
                      {busy === 'test' ? 'Testing…' : 'Test'}
                    </button>
                    <span class="field-hint">The test uses the value typed above, before it is saved.</span>
                  </div>
                  {note && (
                    <p class={`notice notice--${note.tone}`} role="status" data-connection-note>
                      {note.text}
                    </p>
                  )}
                  <div class="action-row">
                    <button type="submit" class="btn btn--primary" disabled={!!busy || !complete} data-connection-save>
                      {busy === 'save' ? 'Testing and saving…' : 'Save'}
                    </button>
                    <button type="button" class="btn btn--text" onClick={close} disabled={!!busy}>
                      Cancel
                    </button>
                    {failed && (
                      <button type="button" class="btn btn--danger" onClick={() => save(true)} disabled={!!busy || !complete} data-connection-force>
                        Save anyway
                      </button>
                    )}
                    {confirmReconnect && (
                      <button type="button" class="btn btn--danger" onClick={() => save(forced, true)} disabled={!!busy || !complete} data-connection-reconnect>
                        Save and require reconnecting
                      </button>
                    )}
                  </div>
                </form>
              )}
              {note && !editing && (
                <p class={`notice notice--${note.tone}`} role="status" data-connection-note>
                  {note.text}
                </p>
              )}
            </div>
          </td>
        </tr>
      )}
    </tbody>
  );
}

/** Owners' list of the keys the dashboard can hold: Discord bot, notification webhook, Google OAuth client, Google service account. */
export function ConnectionsPanel() {
  const [data, setData] = useState<ConnectionsResponse | null>(null);
  const [error, setError] = useState<unknown>(null);
  const load = () => {
    setError(null);
    api('connectionsList').then(setData, setError);
  };
  useEffect(load, []);

  if (error) {
    return (
      <p class="notice notice--negative" role="alert" data-connections="error">
        The connections could not be loaded: {errorMessage(error)}{' '}
        <button type="button" class="btn btn--small" onClick={load}>
          Try again
        </button>
      </p>
    );
  }
  if (!data) return <div class="skel skel--row" aria-busy="true" />;
  const replace = (c: Connection) => setData({ ...data, connections: data.connections.map((x) => (x.name === c.name ? c : x)) });
  return (
    <div class="ledger-sec" data-connections={data.writable ? 'writable' : 'read-only'}>
      <div class="ledger-sec-head">
        <p>
          The outside services this dashboard uses. A value saved here is stored on the server as a secret file, takes effect immediately and takes precedence over
          the server’s own file. A saved secret is never shown again. Only an owner can change these.
        </p>
      </div>
      {!data.writable && (
        <div class="notice notice--attention stack stack--tight" role="status" data-connections-read-only>
          <p style={{ margin: 0 }}>{data.readOnlyReason}</p>
          <ol class="conn-commands">
            {data.enableCommands.map((command) => (
              <li key={command}>
                <code class="mono">{command}</code>
              </li>
            ))}
          </ol>
        </div>
      )}
      <table class="dt dt--ledger conn-table">
        <caption class="visually-hidden">Connections saved in the dashboard or read from a server file</caption>
        <thead>
          <tr>
            <th scope="col">Connection</th>
            <th scope="col">Status</th>
            <th scope="col">Source</th>
            <th scope="col">Last changed</th>
            <th scope="col">Actions</th>
          </tr>
        </thead>
        {data.connections.map((c) => (
          <ConnectionRow key={c.name} conn={c} writable={data.writable} onChange={replace} />
        ))}
      </table>
    </div>
  );
}

type Integration = SetupStatus['integrations'][number];

/** Shown as rows of the Connections table, or with their own panel, instead of here. */
const NOT_SERVER_MANAGED = new Set(['discord-bot', 'discord-webhook', 'drive', 'org-calendar']);

/** What each server-managed service is for, and the scripts/setup command that changes it where the server names one (setup.go). */
const MANAGED: Record<string, { purpose: string; command?: string }> = {
  'discord-login': { purpose: 'Officers sign in with their Discord account.', command: 'scripts/setup discord --yes' },
  smtp: { purpose: 'Sends .ics calendar invitations and Launchpad invitations by email.' },
  cloudflare: { purpose: 'Reads the membership mirror and the analytics widgets from Cloudflare.' },
  'd1-backups': { purpose: 'Encrypted copies of the database, made by the backup service.' },
  'bootstrap-owner': { purpose: 'The Discord account that became the first owner of this dashboard.', command: 'scripts/setup discord connect' },
  'sealing-key': { purpose: 'Protects the stored Google sign-ins of connected accounts.' },
};
const managedState = (i: Integration) =>
  i.state === 'connected' || i.state === 'configured' ? { badge: 'badge--positive', word: 'Configured' } : i.state === 'error' ? { badge: 'badge--negative', word: 'Needs attention' } : { badge: 'badge--off', word: 'Not set' };

/**
 * The services that are set when the dashboard is installed and cannot be changed in the
 * browser: one row each, with the server's own note on what to set and, where there is
 * one, the scripts/setup command that changes it.
 */
export function ManagedOnServer({ integrations }: { integrations: Integration[] }) {
  const rows = integrations.filter((i) => !NOT_SERVER_MANAGED.has(i.key));
  if (!rows.length) return null;
  return (
    <div class="ledger-sec" data-managed-on-server>
      <div class="ledger-sec-head">
        <p>These are set when the dashboard is installed and cannot be changed here. To change one, follow its note; where a command is shown, run it on the server, in the installation directory, as root.</p>
      </div>
      <table class="dt dt--ledger conn-table">
        <caption class="visually-hidden">Connections managed on the server</caption>
        <thead>
          <tr>
            <th scope="col">Connection</th>
            <th scope="col">Status</th>
            <th scope="col">Source</th>
            <th scope="col">To change it</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((i) => {
            const st = managedState(i);
            const known = MANAGED[i.key];
            return (
              <tr key={i.key} id={i.key} data-managed={i.key}>
                <th scope="row">
                  <span class="cell-title">{i.label}</span>
                  {known && <span class="cell-sub">{known.purpose}</span>}
                </th>
                <td data-label="Status">
                  <span class={`badge ${st.badge}`} role="status">
                    {st.word}
                  </span>
                </td>
                <td data-label="Source">
                  <span>Managed on the server</span>
                </td>
                <td data-label="To change it">
                  {known?.command && <span class="cmd">{known.command}</span>}
                  <span class="cell-sub">{i.detail}</span>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
