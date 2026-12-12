/**
 * The panels about the server: Connections, Google accounts, Backups and Install steps. Each
 * thing says its state and where it is changed: here, by an owner, or on the server.
 */
import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { needWords, type Attention } from '../../lib/advancedAttention';
import { useApi } from '../../lib/api/useApi';
import type { AccessSyncStatus, Connection, ConnectionName, ConnectionsResponse, DriveStatus, OrgGoogleStatus, SetupStatus, SetupStep } from '../../lib/contracts';
import type { CurrentUser } from '../../lib/session';
import { CountBadge } from '../components/CountBadge';
import { ErrorState, errorMessage, Loading } from '../components/states';
import { AllAgentConnections } from '../views/AgentsPanel';
import { accessSyncState } from '../views/AccessSyncPanel';
import { BackupScheduleForm } from '../views/BackupScheduleForm';
import { ConnectionRow } from '../views/ConnectionsPanel';
import { DrivePanel } from '../views/DrivePanel';
import { OrgGooglePanel } from '../views/OrgGooglePanel';
import { CopyLine, PanelHeading, SettingFold, SettingRow } from './parts';

type Integration = SetupStatus['integrations'][number];
type Status = { badge: string; word: string; attention?: boolean };
type Setup = ReturnType<typeof useApi<'setupStatus'>>;
type Sync = ReturnType<typeof useApi<'accessSyncStatus'>>;
type Held = ReturnType<typeof useApi<'connectionsList'>>;

const UNKNOWN: Status = { badge: 'badge--neutral', word: 'Not known here' };
const RED_STEPS = new Set(['backups', 'access-sync']);

const integrationStatus = (i: Integration | undefined): Status =>
  !i ? UNKNOWN
    : i.state === 'connected' ? { badge: 'badge--positive', word: 'Connected' }
    : i.state === 'configured' ? { badge: 'badge--positive', word: 'Configured' }
    : i.state === 'error' ? { badge: 'badge--negative', word: 'Needs attention', attention: true }
    : { badge: 'badge--off', word: 'Not set' };

/**
 * The sign-in sync's status, in the same word and colour as its own panel (accessSyncState).
 * Without Approve sign-in changes the install step stands in: running is On, off is To do,
 * anything else needs attention.
 */
const syncStatus = (step: SetupStep | undefined, sync: AccessSyncStatus | null | undefined): Status => {
  if (sync) return accessSyncState(sync);
  if (step?.state === 'done') return { badge: 'badge--positive', word: 'On' };
  if (step?.state === 'off') return { badge: 'badge--neutral', word: 'To do' };
  if (step?.state === 'todo') return { badge: 'badge--negative', word: 'Needs attention', attention: true };
  return UNKNOWN;
};

const stepStatus = (s: SetupStep): Status =>
  s.state === 'done' ? { badge: 'badge--positive', word: 'Looks done' }
    // Backups and the sign-in sync are things breaking (red, as the attention list says); any other step is only still to do.
    : s.state === 'todo' ? (RED_STEPS.has(s.key) ? { badge: 'badge--negative', word: 'Needs attention', attention: true } : { badge: 'badge--neutral', word: 'To do' })
    : s.state === 'off' ? { badge: 'badge--off', word: 'Off' }
    : UNKNOWN;

function StatusBadge({ status }: { status: Status }) {
  return (
    <span class={`badge ${status.badge}`} role="status" data-connector-status={status.attention ? 'attention' : undefined}>
      {status.word}
    </span>
  );
}

/** The install status's own loading and error, or null once it is there. */
function pendingSetup(status: Setup) {
  if (status.status === 'loading') return <Loading rows={3} label="Loading connection status" />;
  if (status.status === 'error') return <ErrorState error={status.error} onRetry={status.reload} />;
  return null;
}

// ---------- Connections ----------

/** One connection: closed, its name, what it is for and its state; open, where it is changed and how. */
function Connector({ id, data, managed, label, purpose, source, status, setting, command, detail, children }: {
  id: string; data: string; managed?: string; label: string; purpose: string; source: string; status: Status;
  /** Set for one changed on the server: the file and settings that hold it. */
  setting?: string; command?: string; detail?: string; children?: ComponentChildren;
}) {
  return (
    <SettingFold id={id} title={label} sub={purpose} aside={<StatusBadge status={status} />} data-connector={data} data-managed={managed}>
      {detail && <p>{detail}</p>}
      <dl class="st-facts">
        <div>
          <dt>Connects to</dt>
          <dd data-connector-source>{source}</dd>
        </div>
        <div>
          <dt>Changed</dt>
          <dd data-managed-where={setting ? 'server' : 'dashboard'}>{setting ? 'On the server, as root in the installation folder' : 'Here, by an owner'}</dd>
        </div>
        {setting && (
          <div>
            <dt>Setting</dt>
            <dd data-server-setting>{setting}</dd>
          </div>
        )}
      </dl>
      {command && <CopyLine text={command} what="command" data-server-command />}
      {children}
    </SettingFold>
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

/** The keys the dashboard holds: Replace, Test and Remove for an owner, the state alone for anyone else. */
function HeldKeys({ names, held, isOwner, integrations }: { names: ConnectionName[]; held: Held; isOwner: boolean; integrations: Integration[] }) {
  const data: ConnectionsResponse | null = isOwner && held.status === 'ready' ? held.data : null;
  const replace = (c: Connection) => held.set((d) => ({ ...d, connections: d.connections.map((x) => (x.name === c.name ? c : x)) }));
  return (
    <>
      {names.map((name) => {
        const conn = data?.connections.find((c) => c.name === name);
        if (conn) return <ConnectionRow key={name} conn={conn} writable={data!.writable} onChange={replace} connectsTo={CONNECTS_TO[name]} />;
        const known = OWNER_ONLY[name];
        const integration = known.integration ? integrations.find((i) => i.key === known.integration) : undefined;
        // Someone with Manage connections who is not an owner: the server reports the bot and the
        // webhook in the install status; the Google keys only to owners, so their status is not shown.
        const status: Status = integration ? integrationStatus(integration)
          : !isOwner ? { badge: 'badge--neutral', word: 'Owner only' }
          : held.status === 'error' ? { badge: 'badge--negative', word: 'Unavailable' } : { badge: 'badge--neutral', word: 'Loading…' };
        return <Connector key={name} id={`connection-${name}`} data={name} label={known.label} purpose={known.purpose} source={CONNECTS_TO[name]} status={status} />;
      })}
    </>
  );
}

/** What needs attention across the server's panels, each going to its own place. */
function NeedsAttention({ attention }: { attention: Attention }) {
  if (!attention.items.length) return null;
  return (
    <section class="st-needs" aria-labelledby="needs-attention" data-needs-attention>
      <h3 id="needs-attention">
        Needs attention <CountBadge count={attention.items.length} tone="alert" label={needWords(attention.items.length)} />
      </h3>
      <ul>
        {attention.items.map((item) => (
          <li key={item.key} data-attention-item={item.key}>
            <a href={item.href}>{item.label}</a> <span>{item.text}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** Whether keys can be changed here, in one line. */
const heldWords = (isOwner: boolean, held: Held) =>
  !isOwner ? 'Only an owner can change keys.'
  : held.status === 'error' ? 'The saved keys could not be checked.'
  : held.status !== 'ready' ? 'Checking the saved keys…'
  : held.data.writable ? 'You can change keys here.' : 'Keys can’t be changed here yet.';

/** The owner's keys: one load error with a retry, and when the server cannot save them, the commands that let it. */
function HeldNotice({ held }: { held: Held }) {
  if (held.status === 'error')
    return (
      <p class="notice notice--negative" role="alert" data-connections="error">
        The connections saved in the dashboard could not be loaded: {errorMessage(held.error)}{' '}
        <button type="button" class="btn btn--small" onClick={held.reload}>Try again</button>
      </p>
    );
  if (held.status !== 'ready') return null;
  const data = held.data;
  return (
    <div data-connections={data.writable ? 'writable' : 'read-only'}>
      {!data.writable && (
        <div class="folds">
          <SettingFold level={3} title="Set up on the server" sub="For whoever runs the server, to let keys be changed here" data-connections-read-only>
            <div class="stack">
              <p>{data.readOnlyReason}</p>
              {data.enableCommands.map((command) => <CopyLine key={command} text={command} what="command" />)}
            </div>
          </SettingFold>
        </div>
      )}
    </div>
  );
}

export function ConnectionsSettings({ me, status, sync, attention }: { me: CurrentUser; status: Setup; sync: Sync; attention: Attention }) {
  const held = useApi('connectionsList', {}, null, me.isOwner);
  const integrations = status.data?.integrations ?? [];
  const steps = status.data?.steps ?? [];
  const syncStep = steps.find((s) => s.key === 'access-sync');
  const tokens = steps.find((s) => s.key === 'tokens');
  const duringSetup = me.isOwner && me.orgSetupRequired;

  /** One server-managed integration from the install status, at its `#key` address. */
  const server = (key: string, label: string, purpose: string, source: string, setting: string, command?: string, alwaysDetail = false) => {
    const i = integrations.find((x) => x.key === key);
    if (!i) return null;
    // The server's own hint repeats the setting; it is shown only when something is to be done.
    const detail = alwaysDetail || (i.state !== 'configured' && i.state !== 'connected') ? i.detail : undefined;
    return <Connector id={key} data={key} managed={key} label={label} purpose={purpose} source={source} status={integrationStatus(i)} setting={setting} command={command} detail={detail} />;
  };
  const keys = (names: ConnectionName[]) => <HeldKeys names={names} held={held} isOwner={me.isOwner} integrations={integrations} />;

  return (
    <div data-connections-panel>
      <NeedsAttention attention={attention} />
      <div class="st-state">
        <p role="status" data-connections-status>{heldWords(me.isOwner, held)}</p>
        <button type="button" class="btn" onClick={() => { status.reload(); if (sync.status !== 'loading' && sync.data) sync.reload(); if (me.isOwner) held.reload(); }}>
          Refresh status
        </button>
      </div>
      {me.isOwner && <HeldNotice held={held} />}
      {pendingSetup(status) ?? (
        <>
          <PanelHeading id="discord-connectors">Discord</PanelHeading>
          <div class="folds" data-connector-group="discord">
            {keys(['discord-bot', 'discord-webhook'])}
            {server('discord-login', 'Discord login', 'Officers sign in with their Discord account.', 'Discord OAuth application',
              'dashboard.env: DISCORD_CLIENT_ID, DISCORD_CLIENT_SECRET_FILE', 'scripts/setup discord --yes')}
            {server('bootstrap-owner', 'Bootstrap owner', 'The Discord account that became the first owner of this dashboard.', 'A Discord account ID',
              'dashboard.env: BOOTSTRAP_OWNER_DISCORD_ID, BOOTSTRAP_OWNER_NAME', 'scripts/setup discord connect')}
          </div>
          <PanelHeading id="google-connectors">Google</PanelHeading>
          <div class="folds" data-connector-group="google">
            {keys(['google-oauth', 'google-service-account'])}
            {server('sealing-key', 'Token sealing key', 'Protects the stored Google sign-ins of connected accounts.', 'A secret on the server',
              'Server secret file, written by scripts/setup host', 'scripts/setup host --yes')}
          </div>
          <p class="snote">
            Google Drive and the club calendar are in <a href="#google-accounts">Google accounts</a>.
          </p>
          <PanelHeading id="cloudflare-connectors">Cloudflare</PanelHeading>
          <div class="folds" data-connector-group="cloudflare">
            {server('cloudflare', 'Cloudflare API token', 'Reads the membership mirror and the analytics widgets from Cloudflare.', 'Cloudflare API',
              'dashboard.env: CLOUDFLARE_API_TOKEN_FILE, CLOUDFLARE_ACCOUNT_ID and the resource IDs', 'scripts/setup apply', true)}
            {server('d1-backups', 'D1 backups', 'Encrypted copies of the database, made by the backup service.', 'Cloudflare D1, through the backup container',
              'backup.env (the backup container)')}
            {syncStep && (
              <Connector id="cloudflare-access-sync" data="access-sync" label="Access sign-in sync" purpose="Keeps the Cloudflare Access sign-in group in step with officers’ sign-in emails." source="Cloudflare Access group"
                status={syncStatus(syncStep, sync.data)} setting="dashboard.env: CLOUDFLARE_ACCESS_SYNC_TOKEN_FILE, CLOUDFLARE_ACCESS_SYNC_GROUP_ID" command={syncStep.command} detail={syncStep.detail}>
                {sync.data && <p><a href="#sign-in-list" data-connector-control>Open the sign-in list</a></p>}
              </Connector>
            )}
            <Connector id="access-verification" data="access-verification" label="Access verification" purpose="Checks the Cloudflare Access assertion on every request; the mode is enforce, report or off." source="Cloudflare Access applications"
              status={UNKNOWN} setting="dashboard.env: CLOUDFLARE_ACCESS_TEAM_DOMAIN, CLOUDFLARE_ACCESS_AUD, CLOUDFLARE_ACCESS_SERVICE_AUD, CLOUDFLARE_ACCESS_MODE" command="scripts/setup verify" />
            {tokens && (
              <Connector id="cloudflare-tokens" data="tokens" label="Cloudflare service tokens" purpose="The Cloudflare Access service tokens the backup and agents use, and when they expire." source="Cloudflare Access service tokens"
                status={stepStatus(tokens)} setting="Read by root on the server" command={tokens.command} detail={tokens.detail} />
            )}
          </div>
          {integrations.some((i) => i.key === 'smtp') && (
            <>
              <PanelHeading id="email-connectors">Email</PanelHeading>
              <div class="folds" data-connector-group="email">
                {server('smtp', 'SMTP email', 'Sends .ics calendar invitations and Launchpad invitations by email.', 'Your mail server (SMTP)',
                  'dashboard.env: SMTP_HOST, SMTP_FROM, SMTP_USERNAME_FILE, SMTP_PASSWORD_FILE')}
              </div>
            </>
          )}
        </>
      )}
      {me.isOwner && (
        <p class="snote">
          A value saved here is stored on the server as a secret file, takes effect immediately and takes precedence over the server’s own file. A saved secret is never shown again. Only an owner can change these.
        </p>
      )}
      {!duringSetup && <AllAgentConnections />}
    </div>
  );
}

// ---------- Google accounts ----------

const GOOGLE_GUIDE = 'https://github.com/cseed-org/officer-dashboard/blob/main/docs/deploy/google.md';

/** One row and one action for each account. What only the person setting up Google needs is in Setup details. */
export function GoogleAccountsSettings({ status }: { status: Setup }) {
  const [drive, setDrive] = useState<DriveStatus | null>(null);
  const [calendar, setCalendar] = useState<OrgGoogleStatus | null>(null);
  const item = (key: 'drive' | 'org-calendar') => status.data?.integrations.find((i) => i.key === key);
  const heading = (key: 'drive' | 'org-calendar', title: string) => {
    const found = item(key);
    return <PanelHeading id={key} aside={found && <StatusBadge status={integrationStatus(found)} />}>{title}</PanelHeading>;
  };
  // The server's own note: which account, and when files were last copied to Drive.
  const note = (key: 'drive' | 'org-calendar', title: string) => {
    const found = item(key);
    return found && (
      <p data-connector-detail={key}>
        {title}: {found.detail.replace(/\.?\s*;\s*/g, '. ').replace(/\.?\s*$/, '.')}
      </p>
    );
  };
  return (
    <div data-google-accounts>
      <section class="st-google" aria-labelledby="drive">
        {heading('drive', 'Google Drive')}
        <DrivePanel onStatus={setDrive} />
      </section>
      <section class="st-google" aria-labelledby="org-calendar">
        {heading('org-calendar', 'Club calendar')}
        <OrgGooglePanel onStatus={setCalendar} />
      </section>
      <div class="folds">
        <SettingFold level={3} title="Setup details" sub="For whoever sets up the Google OAuth client" data-google-setup>
          <div class="stack">
            <p>
              Both accounts use one Google OAuth client. Set it in <a href="#connection-google-oauth">Connections</a>, or on the server as <code>GOOGLE_OAUTH_CLIENT_ID</code> and{' '}
              <code>GOOGLE_OAUTH_CLIENT_SECRET</code>.
            </p>
            {(drive || calendar) && (
              <div class="field">
                <span class="field-label">Redirect addresses to add to the client</span>
                {drive && <CopyLine text={drive.redirectUri} what="Google Drive redirect address" data-google-redirect="drive" />}
                {calendar && <CopyLine text={calendar.redirectUri} what="club calendar redirect address" data-google-redirect="org-calendar" />}
              </div>
            )}
            {drive?.rootFromEnv && (
              <p>
                The shared drive folder <code>{drive.rootFolderId}</code> is set on the server as <code>DRIVE_ROOT_FOLDER_ID</code>.
              </p>
            )}
            {calendar?.push.reason === 'off' && (
              <p>
                Live updates are turned off on the server with <code>ORG_CALENDAR_PUSH=off</code>.
              </p>
            )}
            {note('drive', 'Google Drive')}
            {note('org-calendar', 'Club calendar')}
            <p>
              <a href={GOOGLE_GUIDE} target="_blank" rel="noopener noreferrer">Google setup guide</a>
              {item('drive') && (
                <>
                  {' '}and{' '}
                  <a href={item('drive')!.docs} target="_blank" rel="noopener noreferrer">configuration guide</a>
                </>
              )}
            </p>
          </div>
        </SettingFold>
      </div>
    </div>
  );
}

// ---------- Backups ----------

export function BackupsSettings({ status }: { status: Setup }) {
  const backups = useApi('backupSettingsGet');
  const step = status.data?.steps.find((s) => s.key === 'backups');
  return (
    <div data-backups>
      <SettingRow
        title="Last backup"
        sub={step?.detail ?? (status.status === 'loading' ? 'Checking the last backup…' : 'Last successful backup time unavailable.')}
        data-last-backup
      >
        {step && <StatusBadge status={step.state === 'done' ? { badge: 'badge--positive', word: 'Up to date' } : stepStatus(step)} />}
      </SettingRow>
      <PanelHeading>Schedule</PanelHeading>
      {backups.status === 'loading' ? (
        <Loading rows={2} label="Loading backup schedule" />
      ) : backups.status === 'error' ? (
        <ErrorState error={backups.error} onRetry={backups.reload} />
      ) : (
        <BackupScheduleForm
          saved={backups.data}
          onSaved={(saved) => { backups.set(saved); status.reload(); }}
          driveState={status.data?.integrations.find((i) => i.key === 'drive')?.state}
        />
      )}
    </div>
  );
}

// ---------- Install steps ----------

/** Where each install step's state comes from. */
const STEP_SOURCE: Record<string, string> = {
  settings: 'dashboard.env on the server',
  owner: 'The dashboard’s database',
  notifications: 'The host’s webhook file',
  backups: 'The backup service’s status note',
  tokens: 'Cloudflare Access service tokens',
  'access-sync': 'Cloudflare Access sync state',
};

export function InstallStepsSettings({ status, sync }: { status: Setup; sync: Sync }) {
  return (
    <div>
      {pendingSetup(status) ?? (
        <div class="folds" data-install-steps>
          {status.data!.steps.map((step, i) => (
            <SettingFold
              key={step.key} level={3} id={`step-${step.key}`} data-install-step={step.key} title={`${i + 1}. ${step.label}`}
              aside={<StatusBadge status={step.key === 'access-sync' ? syncStatus(step, sync.data) : stepStatus(step)} />}
            >
              <p>{step.detail}</p>
              <dl class="st-facts">
                <div>
                  <dt>Checked from</dt>
                  <dd>{STEP_SOURCE[step.key] ?? 'The server'}</dd>
                </div>
              </dl>
              <CopyLine text={step.command} what="command" data-server-command />
            </SettingFold>
          ))}
        </div>
      )}
      <PanelHeading>Check everything</PanelHeading>
      <CopyLine text="scripts/setup verify" what="command" />
      <p class="snote">Run it as root in the installation folder. It also checks Cloudflare Access, the backup store and when the service tokens expire.</p>
    </div>
  );
}
