import { useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { fmtDate, relative } from '../../../lib/format';
import { useAsk } from '../../components/ask';
import { ErrorState, Loading } from '../../components/states';
import { CopyLine, PanelHeading } from '../parts';

/** Settings > Connected agents: connect your own AI agent to /mcp, see and disconnect yours (docs/mcp.md). */
export function AgentsPanel() {
  const agents = useApi('agentsList');
  const ask = useAsk();
  const [busy, setBusy] = useState('');
  const [error, setError] = useState('');
  const url = `${typeof location === 'undefined' ? '' : location.origin}/mcp`;

  async function disconnect(id: string, name: string) {
    if (!(await ask({ title: `Disconnect ${name}?`, body: 'It stops working at once; connect it again any time.', confirm: 'Disconnect', danger: true }))) return;
    setBusy(id);
    setError('');
    try {
      await api('agentDisconnect', { params: { id } });
      agents.reload();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy('');
    }
  }

  return (
    <>
      <PanelHeading>Connect one</PanelHeading>
      <div class="form" data-agents-connect>
        <div class="field">
          <span class="field-label">MCP server URL</span>
          <CopyLine text={url} what="URL" data-mcp-url />
        </div>
        <div class="field">
          <span class="field-label">Claude Code</span>
          <CopyLine text={`claude mcp add --transport http cseed ${url}`} what="command" />
        </div>
        <p class="snote">
          In Claude, Cursor or ChatGPT, add the URL as a custom connector (MCP server). Your browser opens this dashboard: sign in if asked, then choose <strong>Allow</strong>.
        </p>
      </div>
      <PanelHeading>Your agents</PanelHeading>
      {error && <p class="notice notice--negative" role="alert">{error}</p>}
      {agents.status === 'loading' ? (
        <Loading rows={2} label="Loading connected agents" />
      ) : agents.status === 'error' ? (
        <ErrorState error={agents.error} onRetry={agents.reload} />
      ) : agents.data.agents.length === 0 ? (
        <p class="st-empty" data-agents-empty>No agents connected yet.</p>
      ) : (
        <ul class="sl" data-agents-list>
          {agents.data.agents.map((a) => (
            <li key={a.id}>
              <span class="sl-m">
                <b>{a.clientName}</b>
                <span>
                  Connected {fmtDate(a.connectedAt)}, {a.lastUsedAt ? `last used ${relative(a.lastUsedAt)}` : 'not used yet'}
                </span>
              </span>
              <button type="button" class="btn btn--small btn--danger" disabled={busy === a.id} aria-label={`Disconnect ${a.clientName}`} onClick={() => disconnect(a.id, a.clientName)}>
                {busy === a.id ? 'Disconnecting…' : 'Disconnect'}
              </button>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

/** Settings > Connections: every officer's agents, which someone with Manage connections may revoke. */
export function AllAgentConnections() {
  const agents = useApi('adminAgents');
  const ask = useAsk();
  const [busy, setBusy] = useState('');
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  async function revoke(id: string, client: string, user: string) {
    if (!(await ask({ title: `Revoke ${client} for ${user}?`, body: `The agent stops working immediately. ${user} can connect it again.`, confirm: 'Revoke access', danger: true }))) return;
    setBusy(id);
    setError('');
    setNotice('');
    try {
      await api('adminAgentRevoke', { params: { id } });
      agents.set((d) => ({ agents: d.agents.filter((a) => a.id !== id) }));
      agents.reload();
      setNotice(`${client} for ${user} was revoked.`);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy('');
    }
  }

  return (
    <section aria-labelledby="all-agents" data-admin-agents>
      <PanelHeading id="all-agents">Agents officers connected</PanelHeading>
      <p class="snote">Revoking stops an agent at once. The audit log keeps who revoked it.</p>
      {error && <p class="notice notice--negative" role="alert">{error}</p>}
      {notice && <p class="snote" role="status">{notice}</p>}
      {agents.status === 'loading' ? <Loading rows={2} label="Loading all agent connections" />
        : agents.status === 'error' ? <ErrorState error={agents.error} onRetry={agents.reload} />
        : agents.data.agents.length === 0 ? <p class="st-empty">No active agent connections.</p>
        : <ul class="sl">
          {agents.data.agents.map((a) => (
            <li key={a.id} data-agent={a.id}>
              <span class="sl-m">
                <b>{a.clientName}</b>
                <span>{a.user.name}, connected {fmtDate(a.connectedAt)}, {a.lastUsedAt ? `last used ${relative(a.lastUsedAt)}` : 'not used yet'}</span>
                <span><code>{a.scopes.join(', ')}</code></span>
              </span>
              <button type="button" class="btn btn--small btn--danger" disabled={busy !== ''} aria-label={`Revoke ${a.clientName} for ${a.user.name}`} onClick={() => revoke(a.id, a.clientName, a.user.name)}>
                {busy === a.id ? 'Revoking…' : 'Revoke'}
              </button>
            </li>
          ))}
        </ul>}
    </section>
  );
}
