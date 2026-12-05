import type { ComponentChildren } from 'preact';
import type { AccessSyncStatus, Connection, ConnectionName, ConnectionsResponse, SetupStatus, SetupStep } from '../../lib/contracts';
import { accessSyncState } from './AccessSyncPanel';
import { ConnectionRow } from './ConnectionsPanel';
import { CountBadge } from '../components/CountBadge';
import { needWords } from '../../lib/advancedAttention';

/**
 * Settings › Advanced as five headed sections. Every connector section and Install steps has
 * one table with the same five columns: the connection, its source (what it connects to), its
 * status, where it is managed (in the dashboard, or on the server: the file or setting and
 * the scripts/setup command where there is one) and its action (the control, for a row
 * managed in the dashboard). Below 640px the ledger
 * table becomes labelled records (ledger.css), so nothing scrolls sideways on a phone.
 */

type Integration = SetupStatus['integrations'][number];
type Status = { badge: string; word: string; attention?: boolean };

export function AdvancedGroup({ id, title, attention = 0, quiet = 0, children }: { id: string; title: string; attention?: number; quiet?: number; children: ComponentChildren }) {
  return (
    // Named by the title alone: the counts stay out of the region's name, as in SettingsSection.
    <section class="section advanced-group" aria-labelledby={id + '-title'} data-advanced-group={id}>
      <div class="section-head">
        <h3 id={id} class="advanced-group-title">
          <span id={id + '-title'}>{title}</span>
          <CountBadge count={attention} tone="alert" label={needWords(attention)} />
          <CountBadge count={quiet} tone="quiet" label={`${quiet} ${quiet === 1 ? 'step' : 'steps'} to do`} />
        </h3>
      </div>
      {children}
    </section>
  );
}

export function ConnectorTable({ caption, data, children }: { caption: string; data: string; children: ComponentChildren }) {
  return (
    <table class="dt dt--ledger conn-table connector-table" data-connector-table={data}>
      <caption class="visually-hidden">{caption}</caption>
      <thead>
        <tr>
          <th scope="col">Connection</th>
          <th scope="col">Source</th>
          <th scope="col">Status</th>
          <th scope="col">Managed</th>
          <th scope="col">Action</th>
        </tr>
      </thead>
      {children}
    </table>
  );
}

const integrationStatus = (i: Integration | undefined): Status =>
  !i ? { badge: 'badge--neutral', word: 'Not known here' }
    : i.state === 'connected' ? { badge: 'badge--positive', word: 'Connected' }
    : i.state === 'configured' ? { badge: 'badge--positive', word: 'Configured' }
    : i.state === 'error' ? { badge: 'badge--negative', word: 'Needs attention', attention: true }
    : { badge: 'badge--off', word: 'Not set' };

const RED_STEPS = new Set(['backups', 'access-sync']);

/** The Action cell: the control for a row managed in the dashboard; a dash (hidden on a phone) for one managed on the server. */
export function ActionCell({ children }: { children?: ComponentChildren }) {
  return children ? <td data-label="Action">{children}</td> : (
    <td data-label="Action" class="connector-no-action">
      <span aria-hidden="true">—</span>
      <span class="visually-hidden">Changed on the server</span>
    </td>
  );
}

/**
 * The sign-in sync's status, in the same word and colour as its panel (accessSyncState). Without
 * the sync's own status (no Approve sign-in changes) the install step stands in: running is On,
 * off is To do, anything else needs attention.
 */
export const syncStatus = (step: SetupStep | undefined, sync: AccessSyncStatus | null | undefined): Status => {
  if (sync) return accessSyncState(sync);
  if (step?.state === 'done') return { badge: 'badge--positive', word: 'On' };
  if (step?.state === 'off') return { badge: 'badge--neutral', word: 'To do' };
  if (step?.state === 'todo') return { badge: 'badge--negative', word: 'Needs attention', attention: true };
  return { badge: 'badge--neutral', word: 'Not known here' };
};

const stepStatus = (s: SetupStep | undefined): Status =>
  !s ? { badge: 'badge--neutral', word: 'Not known here' }
    : s.state === 'done' ? { badge: 'badge--positive', word: 'Looks done' }
    // Backups and the sign-in sync are things breaking (red, as the attention list says); any other step is only still to do.
    : s.state === 'todo' ? (RED_STEPS.has(s.key) ? { badge: 'badge--negative', word: 'Needs attention', attention: true } : { badge: 'badge--neutral', word: 'To do' })
    : s.state === 'off' ? { badge: 'badge--off', word: 'Off' }
    : { badge: 'badge--neutral', word: 'Not known here' };

/** One row: a tbody so a connection row's edit panel can follow it, as in ConnectionRow. */
function Row({ id, data, managed, label, purpose, source, status, where, children, action }: {
  id?: string; data: string; managed?: string; label: string; purpose: string; source: string; status: Status;
  where: 'dashboard' | 'server'; children?: ComponentChildren; action?: ComponentChildren;
}) {
  return (
    <tbody id={id} data-connector={data}>
      <tr data-managed={managed}>
        <th scope="row">
          <span class="cell-title">{label}</span>
          <span class="cell-sub">{purpose}</span>
        </th>
        <td data-label="Source">
          <span data-connector-source>{source}</span>
        </td>
        <td data-label="Status">
          <span class={`badge ${status.badge}`} role="status" data-connector-status={status.attention ? 'attention' : undefined}>
            {status.word}
          </span>
        </td>
        <td data-label="Managed">
          <span class="managed-where" data-managed-where={where}>{where === 'dashboard' ? 'In the dashboard' : 'On the server'}</span>
          {children}
        </td>
        <ActionCell>{action}</ActionCell>
      </tr>
    </tbody>
  );
}

function ServerSetting({ setting, command, detail }: { setting: string; command?: string; detail?: string }) {
  return (
    <>
      <span class="cell-sub" data-server-setting>{setting}</span>
      {command && <span class="cmd mono">{command}</span>}
      {detail && <span class="cell-sub">{detail}</span>}
    </>
  );
}

/** What each dashboard-held connection connects to. */
const CONNECTS_TO: Record<ConnectionName, string> = {
  'discord-bot': 'Discord API, as the club’s bot',
  'discord-webhook': 'A Discord channel webhook',
  'google-oauth': 'Google Cloud OAuth client',
  'google-service-account': 'Google Cloud service account',
};
const OWNER_ONLY: Record<ConnectionName, { label: string; purpose: string; integration?: string }> = {
  'discord-bot': { label: 'Discord bot', purpose: 'Sends invitation links to new officers as Discord direct messages.', integration: 'discord-bot' },
  'discord-webhook': { label: 'Discord notifications', purpose: 'Posts purchase request notifications and operational alerts to a Discord channel.', integration: 'discord-webhook' },
  'google-oauth': { label: 'Google OAuth client', purpose: 'Lets officers connect Google Calendar, and owners connect the organization calendar and Google Drive.' },
  'google-service-account': { label: 'Google service account', purpose: 'Stores uploaded files in Google Drive when no Google account is connected for Drive.' },
};

/** The dashboard-held keys of one section: full rows with Replace / Test / Remove for an owner, a status-only row for anyone else. */
export type Connections = { data: ConnectionsResponse | null; failed: boolean; replace: (c: Connection) => void } | null;

function HeldRows({ names, connections, integrations }: { names: ConnectionName[]; connections: Connections; integrations: Integration[] }) {
  return (
    <>
      {names.map((name) => {
        const conn = connections?.data?.connections.find((c) => c.name === name);
        if (conn) return <ConnectionRow key={name} conn={conn} writable={connections!.data!.writable} onChange={connections!.replace} connectsTo={CONNECTS_TO[name]} />;
        const known = OWNER_ONLY[name];
        const integration = known.integration ? integrations.find((i) => i.key === known.integration) : undefined;
        // Someone with Manage connections who is not an owner: the server reports the bot and the
        // webhook in the install status; the Google keys only to owners, so their status is not shown.
        const status = integration ? integrationStatus(integration) : connections?.failed ? { badge: 'badge--negative', word: 'Unavailable' } : connections ? { badge: 'badge--neutral', word: 'Loading…' } : { badge: 'badge--neutral', word: 'Owner only' };
        return (
          <Row key={name} id={`connection-${name}`} data={name} label={known.label} purpose={known.purpose} source={CONNECTS_TO[name]} status={status} where="dashboard">
            <span class="cell-sub">{connections ? 'An owner adds, replaces or removes it here.' : 'Only an owner adds, replaces or removes it.'}</span>
          </Row>
        );
      })}
    </>
  );
}

const byKey = (integrations: Integration[], key: string) => integrations.find((i) => i.key === key);

/** One server-managed integration from the install status, keeping its `#key` anchor and `data-managed` mark. */
function ServerRow({ integrations, ikey, label, purpose, source, setting, command, alwaysDetail = false }: {
  integrations: Integration[]; ikey: string; label: string; purpose: string; source: string; setting: string; command?: string;
  /** Show the server's note even when configured (Cloudflare's carries the last sync time). */
  alwaysDetail?: boolean;
}) {
  const i = byKey(integrations, ikey);
  if (!i) return null;
  return (
    <Row id={ikey} data={ikey} managed={ikey} label={label} purpose={purpose} source={source} status={integrationStatus(i)} where="server">
      {/* The server's own hint repeats the setting; it is shown only when something is to be done. */}
      <ServerSetting setting={setting} command={command} detail={alwaysDetail || (i.state !== 'configured' && i.state !== 'connected') ? i.detail : undefined} />
    </Row>
  );
}

const DISCORD_HELD: ConnectionName[] = ['discord-bot', 'discord-webhook'];
const GOOGLE_HELD: ConnectionName[] = ['google-oauth', 'google-service-account'];

export function DiscordConnectors({ integrations, connections }: { integrations: Integration[]; connections: Connections }) {
  return (
    <ConnectorTable caption="Discord connections: source, status and where each is managed" data="discord">
      <HeldRows names={DISCORD_HELD} connections={connections} integrations={integrations} />
      <ServerRow integrations={integrations} ikey="discord-login" label="Discord login" purpose="Officers sign in with their Discord account." source="Discord OAuth application"
        setting="dashboard.env: DISCORD_CLIENT_ID, DISCORD_CLIENT_SECRET_FILE" command="scripts/setup discord --yes" />
      <ServerRow integrations={integrations} ikey="bootstrap-owner" label="Bootstrap owner" purpose="The Discord account that became the first owner of this dashboard." source="A Discord account ID"
        setting="dashboard.env: BOOTSTRAP_OWNER_DISCORD_ID, BOOTSTRAP_OWNER_NAME" command="scripts/setup discord connect" />
    </ConnectorTable>
  );
}

export function GoogleConnectors({ integrations, connections }: { integrations: Integration[]; connections: Connections }) {
  const panelRow = (key: string, label: string, purpose: string, source: string, control: string) => {
    const i = byKey(integrations, key);
    if (!i) return null;
    return (
      <Row data={key} label={label} purpose={purpose} source={source} status={integrationStatus(i)} where="dashboard"
        action={<a href={`#${key}`} class="linkish" data-connector-control>{control}</a>}>
        <span class="cell-sub">{i.detail}</span>
      </Row>
    );
  };
  return (
    <ConnectorTable caption="Google connections: source, status and where each is managed" data="google">
      <HeldRows names={GOOGLE_HELD} connections={connections} integrations={integrations} />
      {panelRow('drive', 'Google Drive', 'Where uploaded files and Drive backup copies are stored.', 'A Google account and a shared drive folder', 'Open Google Drive controls')}
      {panelRow('org-calendar', 'Org Google Calendar', 'Syncs the club’s events to the organization’s Google Calendar.', 'The organization’s Google account', 'Open calendar controls')}
      <ServerRow integrations={integrations} ikey="sealing-key" label="Token sealing key" purpose="Protects the stored Google sign-ins of connected accounts." source="A secret on the server"
        setting="Server secret file, written by scripts/setup host" command="scripts/setup host --yes" />
    </ConnectorTable>
  );
}

export function CloudflareConnectors({ integrations, steps, signInList, sync }: { integrations: Integration[]; steps: SetupStep[]; signInList: boolean; sync?: AccessSyncStatus | null }) {
  const syncStep = steps.find((s) => s.key === 'access-sync');
  const tokens = steps.find((s) => s.key === 'tokens');
  return (
    <ConnectorTable caption="Cloudflare connections: source, status and where each is managed" data="cloudflare">
      <ServerRow integrations={integrations} ikey="cloudflare" label="Cloudflare API token" purpose="Reads the membership mirror and the analytics widgets from Cloudflare." source="Cloudflare API"
        setting="dashboard.env: CLOUDFLARE_API_TOKEN_FILE, CLOUDFLARE_ACCOUNT_ID and the resource IDs" command="scripts/setup apply" alwaysDetail />
      <ServerRow integrations={integrations} ikey="d1-backups" label="D1 backups" purpose="Encrypted copies of the database, made by the backup service." source="Cloudflare D1, through the backup container"
        setting="backup.env (the backup container)" />
      {syncStep && (
        <Row id="cloudflare-access-sync" data="access-sync" label="Access sign-in sync" purpose="Keeps the Cloudflare Access sign-in group in step with officers’ sign-in emails." source="Cloudflare Access group"
          status={syncStatus(syncStep, sync)} where="server" action={signInList ? <a href="#sign-in-list" class="linkish" data-connector-control>Open the sign-in list</a> : undefined}>
          <ServerSetting setting="dashboard.env: CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE, CLOUDFLARE_ACCESS_SYNC_GROUP_ID" command={syncStep.command} detail={syncStep.detail} />
        </Row>
      )}
      <Row id="access-verification" data="access-verification" label="Access verification" purpose="Checks the Cloudflare Access assertion on every request; the mode is enforce, report or off." source="Cloudflare Access applications"
        status={{ badge: 'badge--neutral', word: 'Not known here' }} where="server">
        <ServerSetting setting="dashboard.env: CLOUDFLARE_ACCESS_TEAM_DOMAIN, CLOUDFLARE_ACCESS_AUD, CLOUDFLARE_ACCESS_SERVICE_AUD, CLOUDFLARE_ACCESS_MODE" command="scripts/setup verify" />
      </Row>
      {tokens && (
        <Row id="cloudflare-tokens" data="tokens" label="Service tokens" purpose="The Cloudflare Access service tokens the backup and agents use, and when they expire." source="Cloudflare Access service tokens"
          status={stepStatus(tokens)} where="server">
          <ServerSetting setting="Read by root on the server" command={tokens.command} detail={tokens.detail} />
        </Row>
      )}
    </ConnectorTable>
  );
}

/** Where each install step's state comes from. */
const STEP_SOURCE: Record<string, string> = {
  settings: 'dashboard.env on the server',
  owner: 'The dashboard’s database',
  notifications: 'The host’s webhook file',
  backups: 'The backup service’s status note',
  tokens: 'Cloudflare Access service tokens',
  'access-sync': 'Cloudflare Access sync state',
};

/** The scripts/setup steps in the four-column layout, then the server settings no connector section claims (SMTP). */
export function InstallStepsTable({ steps, integrations, sync }: { steps: SetupStep[]; integrations: Integration[]; sync?: AccessSyncStatus | null }) {
  const smtp = byKey(integrations, 'smtp');
  return (
    <div class="ledger-sec">
      <div class="ledger-sec-head">
        <p>
          What the dashboard can tell by itself. Run each command on the server, in the installation directory, as root. For the full check, including Cloudflare
          Access, the backup store and when the service tokens expire, run <span class="cmd">scripts/setup verify</span>.
        </p>
      </div>
      <table class="dt dt--ledger conn-table connector-table" data-install-steps>
        <caption class="visually-hidden">Install steps: source, status and the server command for each</caption>
        <thead>
          <tr>
            <th scope="col">Step</th>
            <th scope="col">Source</th>
            <th scope="col">Status</th>
            <th scope="col">Managed</th>
            <th scope="col">Action</th>
          </tr>
        </thead>
        <tbody>
          {steps.map((step, i) => {
            const st = step.key === 'access-sync' ? syncStatus(step, sync) : stepStatus(step);
            return (
              <tr key={step.key} id={`step-${step.key}`} data-install-step={step.key}>
                <th scope="row">
                  <span class="cell-title">
                    {i + 1}. {step.label}
                  </span>
                  <span class="cell-sub">{step.detail}</span>
                </th>
                <td data-label="Source">{STEP_SOURCE[step.key] ?? 'The server'}</td>
                <td data-label="Status">
                  <span class={`badge ${st.badge}`} role="status">
                    {st.word}
                  </span>
                </td>
                <td data-label="Managed">
                  <span class="managed-where" data-managed-where="server">On the server</span>
                  <span class="cmd mono">{step.command}</span>
                </td>
                <ActionCell />
              </tr>
            );
          })}
        </tbody>
      </table>
      {smtp && (
        <ConnectorTable caption="Other server settings: source, status and where each is managed" data="server-settings">
          <ServerRow integrations={integrations} ikey="smtp" label="SMTP email" purpose="Sends .ics calendar invitations and Launchpad invitations by email." source="Your mail server (SMTP)"
            setting="dashboard.env: SMTP_HOST, SMTP_FROM, SMTP_USERNAME_FILE, SMTP_PASSWORD_FILE" />
        </ConnectorTable>
      )}
    </div>
  );
}
