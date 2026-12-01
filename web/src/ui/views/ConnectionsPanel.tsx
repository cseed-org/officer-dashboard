import { useEffect, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../lib/api/client';
import type { Connection, ConnectionsResponse, ConnectionTest } from '../../lib/contracts';
import { Drawer } from '../components/Drawer';
import { errorMessage } from '../components/states';
import { fmtDateTime } from '../../lib/format';

type Tone = 'positive' | 'negative' | 'info' | 'attention';
type Note = { tone: Tone; text: string };

const STATE: Record<Connection['state'], { badge: string; word: string }> = {
  active: { badge: 'badge--positive', word: 'Active' },
  incomplete: { badge: 'badge--attention', word: 'Incomplete' },
  unset: { badge: 'badge--neutral', word: 'Not set' },
};
const SOURCE: Record<Connection['source'], string> = { dashboard: 'Dashboard', host: 'Host file', none: 'Not set' };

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
 * One connection: what it is for, where its value comes from, and Replace / Test / Remove.
 * A secret is typed into a password field that is never pre-filled, and is dropped from
 * memory as soon as it is saved; the server never sends a saved secret back.
 */
function ConnectionRow({ conn, writable, onChange }: { conn: Connection; writable: boolean; onChange: (c: Connection) => void }) {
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
          (cleared.connection.source === 'host' ? 'Removed. The host file’s value is in use again.' : 'Removed. This connection is now off.') +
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
  return (
    <li class="conn" id={id} data-connection={conn.name} data-state={conn.state} data-source={conn.source}>
      <div class="conn-head">
        <h3 class="conn-name">{conn.label}</h3>
        <span class={`badge ${st.badge}`} role="status" data-connection-state>
          {st.word}
        </span>
      </div>
      <p class="conn-purpose">{conn.purpose}</p>
      <dl class="conn-facts">
        <div>
          <dt>Source</dt>
          <dd data-connection-source>{SOURCE[conn.source]}</dd>
        </div>
        <div>
          <dt>Last changed</dt>
          <dd data-connection-changed>
            {conn.updatedAt ? `${fmtDateTime(conn.updatedAt)}${conn.updatedBy ? ` by ${conn.updatedBy}` : ''}` : conn.source === 'host' ? 'On the host' : 'Never'}
          </dd>
        </div>
        {conn.fields.map((f) => (
          <div key={f.name}>
            <dt>{f.label}</dt>
            <dd data-connection-field={f.name} style={{ overflowWrap: 'anywhere' }}>
              {f.secret ? (f.set ? 'Saved. Not shown.' : 'Not set') : f.value ? <span class="mono">{f.value}</span> : 'Not set'}
            </dd>
          </div>
        ))}
      </dl>
      {conn.note && <p class="field-hint">{conn.note}</p>}

      {editing ? (
        <form
          class="stack stack--tight conn-form"
          autocomplete="off"
          data-connection-form
          onSubmit={(e) => {
            e.preventDefault();
            save(false);
          }}
        >
          {conn.fields.map((f) => {
            const input = {
              class: 'input',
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
                <span class="field-label">{f.label}</span>
                {f.secret ? <input type="password" {...input} /> : <input type="text" {...input} />}
                {f.secret && <span class="field-hint">Paste the new value. It is stored on the server and is not shown again.</span>}
              </label>
            );
          })}
          <p class="field-hint">{conn.testNote} Saving runs the same test first.</p>
          <div class="action-row">
            <button type="submit" class="btn btn--primary" disabled={!!busy || !complete} data-connection-save>
              {busy === 'save' ? 'Testing and saving…' : 'Test and save'}
            </button>
            <button type="button" class="btn" onClick={() => test(true)} disabled={!!busy || !complete} data-connection-test-candidate>
              {busy === 'test' ? 'Testing…' : 'Test'}
            </button>
            <button type="button" class="btn" onClick={close} disabled={!!busy}>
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
      ) : (
        <div class="action-row">
          <button type="button" class="btn" onClick={open} disabled={!writable || !!busy} data-connection-replace>
            {conn.state === 'unset' ? 'Add' : 'Replace'}
          </button>
          <button type="button" class="btn" onClick={() => test(false)} disabled={conn.state !== 'active' || !!busy} data-connection-test>
            {busy === 'test' ? 'Testing…' : 'Test'}
          </button>
          <button type="button" class="btn" onClick={() => setRemoving(true)} disabled={!writable || conn.source !== 'dashboard' || !!busy} data-connection-remove>
            Remove
          </button>
        </div>
      )}
      {note && (
        <p class={`notice notice--${note.tone}`} role="status" data-connection-note>
          {note.text}
        </p>
      )}
      <Drawer id={`${id}-remove`} kind="dialog" open={removing} onClose={closeRemove} title={`Remove the saved ${conn.label.toLowerCase()} key?`}>
        <div class="stack">
          <p>The value saved in the dashboard is deleted. The host file’s value is used again if there is one; otherwise this connection is turned off.</p>
          {removeRefused && (
            <p class="notice notice--attention" role="status" data-connection-remove-refused>
              {removeRefused}
            </p>
          )}
          <div class="action-row">
            {removeRefused ? (
              <button type="button" class="btn btn--danger" onClick={() => remove(true)} disabled={!!busy} data-confirm-connection-remove-reconnect>
                {busy === 'remove' ? 'Removing…' : 'Remove and require reconnecting'}
              </button>
            ) : (
              <button type="button" class="btn btn--danger" onClick={() => remove(false)} disabled={!!busy} data-confirm-connection-remove>
                {busy === 'remove' ? 'Removing…' : 'Remove'}
              </button>
            )}
            <button type="button" class="btn" onClick={closeRemove} disabled={!!busy}>
              Keep
            </button>
          </div>
        </div>
      </Drawer>
    </li>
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
    <div class="stack" data-connections={data.writable ? 'writable' : 'read-only'}>
      <p>
        Paste a key to replace it. A key saved here is stored on the server as a secret file, takes effect immediately and takes precedence over the host’s own
        file. A saved secret is never displayed.
      </p>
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
      <ul class="conn-list">
        {data.connections.map((c) => (
          <ConnectionRow key={c.name} conn={c} writable={data.writable} onChange={replace} />
        ))}
      </ul>
      <p class="field-hint">
        Discord sign-in, Cloudflare, email (SMTP), backup and tunnel keys are managed on the host and are not listed here.
      </p>
    </div>
  );
}
