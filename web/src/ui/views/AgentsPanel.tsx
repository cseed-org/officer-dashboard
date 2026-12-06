import { useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import { fmtDate, relative } from '../../lib/format';
import { SettingsSection as Section } from '../components/SettingsSection';
import { ErrorState, Loading } from '../components/states';

/** Settings → Connected agents: connect your own AI agent to /mcp, see and disconnect agents (docs/mcp.md). */
export function AgentsPanel({ canManage = false }: { canManage?: boolean }) {
  const agents = useApi('agentsList');
  const [busy, setBusy] = useState('');
  const [error, setError] = useState('');
  const [copied, setCopied] = useState('');
  const [revision, setRevision] = useState(0);
  const url = `${typeof location === 'undefined' ? '' : location.origin}/mcp`;
  const command = `claude mcp add --transport http cseed ${url}`;

  async function copy(text: string, which: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(which);
    } catch {
      setCopied('');
    }
  }

  async function disconnect(id: string, name: string) {
    if (!confirm(`Disconnect ${name}? It stops working at once; connect it again any time.`)) return;
    setBusy(id);
    setError('');
    try {
      await api('agentDisconnect', { params: { id } });
      agents.reload();
      setRevision((r) => r + 1);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy('');
    }
  }

  return (
    <Section title="Connected agents" id="agents" summary={agents.data ? `${agents.data.agents.length} connected` : "Agent access"} attention={agents.status === "error" ? "Agent list unavailable" : undefined}>
      <p class="small muted flush">
        Connect your own AI agent (Claude Code, Claude, Cursor, ChatGPT…) to work in the dashboard for you. It signs in as you and can do exactly what you can, nothing more; everything it changes shows in the audit log as you, via the agent.
      </p>
      <div class="stack" data-agents-connect>
        <div class="field">
          <span>MCP server URL</span>
          <span class="secret">
            <code data-mcp-url>{url}</code>
            <button type="button" class="btn" onClick={() => copy(url, 'url')}>
              {copied === 'url' ? 'copied ✓' : 'copy'}
            </button>
          </span>
        </div>
        <div class="field">
          <span>Claude Code</span>
          <span class="secret">
            <code>{command}</code>
            <button type="button" class="btn" onClick={() => copy(command, 'cmd')}>
              {copied === 'cmd' ? 'copied ✓' : 'copy'}
            </button>
          </span>
        </div>
        <p class="small muted flush">
          In Claude, Cursor or ChatGPT, add the URL as a custom connector / MCP server. Your browser opens this dashboard: sign in if asked, then choose <strong>Allow</strong>.
        </p>
      </div>
      {error && <p role="alert">{error}</p>}
      <h3 class="flush">Your agents</h3>
      {agents.status === 'loading' ? (
        <Loading rows={2} label="Loading connected agents" />
      ) : agents.status === 'error' ? (
        <ErrorState error={agents.error} onRetry={agents.reload} />
      ) : agents.data.agents.length === 0 ? (
        <p class="small muted" data-agents-empty>No agents connected yet.</p>
      ) : (
        <ul class="list agents-list" data-agents-list>
          {agents.data.agents.map((a) => (
            <li class="list-row" key={a.id}>
              <span class="list-main">
                <strong>{a.clientName}</strong>
                <span class="small muted">
                  connected {fmtDate(a.connectedAt)} · {a.lastUsedAt ? `last used ${relative(a.lastUsedAt)}` : 'not used yet'}
                </span>
              </span>
              <span class="list-side">
                <button type="button" class="btn btn--danger" disabled={busy === a.id} onClick={() => disconnect(a.id, a.clientName)}>
                  {busy === a.id ? 'disconnecting…' : 'disconnect'}
                </button>
              </span>
            </li>
          ))}
        </ul>
      )}
      {canManage && <AllAgentConnections revision={revision} onRevoke={agents.reload} />}
    </Section>
  );
}

function AllAgentConnections({ revision, onRevoke }: { revision: number; onRevoke: () => void }) {
  const agents = useApi('adminAgents', {}, revision);
  const [busy, setBusy] = useState('');
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  async function revoke(id: string, client: string, user: string) {
    if (!confirm(`Revoke ${client} for ${user}? The agent stops working immediately. ${user} can connect it again.`)) return;
    setBusy(id);
    setError('');
    setNotice('');
    try {
      await api('adminAgentRevoke', { params: { id } });
      agents.set((d) => ({ agents: d.agents.filter((a) => a.id !== id) }));
      agents.reload();
      onRevoke();
      setNotice(`${client} for ${user} was revoked.`);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy('');
    }
  }

  return <div class="stack stack--tight" data-admin-agents>
    <h3 class="flush">All agent connections</h3>
    <p class="small muted flush">Active connections across all users. Revoking a connection stops its access immediately and records who revoked it in the audit log.</p>
    {error && <p role="alert">{error}</p>}
    {notice && <p class="small flush" role="status">{notice}</p>}
    {agents.status === 'loading' ? <Loading rows={2} label="Loading all agent connections" />
      : agents.status === 'error' ? <ErrorState error={agents.error} onRetry={agents.reload} />
      : agents.data.agents.length === 0 ? <p class="small muted flush">No active agent connections.</p>
      : <table class="dt dt--ledger agent-connections">
        <caption class="visually-hidden">All active agent connections</caption>
        <thead><tr>
          <th scope="col">User</th><th scope="col">Agent</th><th scope="col">Scopes</th><th scope="col">Created</th><th scope="col">Last used</th><th scope="col">Action</th>
        </tr></thead>
        <tbody>{agents.data.agents.map((a) => <tr key={a.id}>
          <th scope="row">{a.user.name}</th>
          <td data-label="Agent">{a.clientName}</td>
          <td data-label="Scopes"><code>{a.scopes.join(', ')}</code></td>
          <td data-label="Created">{fmtDate(a.connectedAt)}</td>
          <td data-label="Last used">{a.lastUsedAt ? relative(a.lastUsedAt) : 'Not used yet'}</td>
          <td data-label="Action"><button type="button" class="btn btn--danger" disabled={busy !== ''} aria-label={`Revoke ${a.clientName} for ${a.user.name}`} onClick={() => revoke(a.id, a.clientName, a.user.name)}>{busy === a.id ? 'Revoking…' : 'Revoke'}</button></td>
        </tr>)}</tbody>
      </table>}
  </div>;
}
