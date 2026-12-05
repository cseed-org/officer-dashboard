import type { ComponentChildren } from 'preact';
import { SettingsSection } from '../components/SettingsSection';
import { isSetupTarget, settingsTarget } from '../../lib/settingsSections';
import type { SetupStep } from '../../lib/contracts';
import { useApi } from '../../lib/api/useApi';
import { can, type CurrentUser } from '../../lib/session';
import { ErrorState, errorMessage, Loading } from '../components/states';
import { SignInListSetup } from '../views/AccessSyncPanel';
import { AdvancedGroup, CloudflareConnectors, type Connections, DiscordConnectors, GoogleConnectors, InstallStepsTable } from '../views/AdvancedConnectors';
import { advancedAttention, announceAttention, type Attention, groupCount, needWords } from '../../lib/advancedAttention';
import { CountBadge } from '../components/CountBadge';
import { useEffect } from 'preact/hooks';
import { DrivePanel } from '../views/DrivePanel';
import { BackupScheduleForm } from '../views/BackupScheduleForm';
import { OrgGooglePanel } from '../views/OrgGooglePanel';

const driveWord = { connected: 'Drive connected', configured: 'Drive configured', missing: 'Drive not set up', error: 'Drive needs attention' } as const;
const d1Word = { hourly: 'hourly', '6h': 'every 6 hours', daily: 'daily' } as const;
/** Addresses that open the sign-in list, which someone with Approve sign-in changes reaches without Manage connections. */
const SIGN_IN_TARGETS = new Set(['sign-in-list', 'cloudflare-connectors', 'cloudflare-access-sync']);
const stepsWords = (n: number) => `${n} install ${n === 1 ? 'step' : 'steps'} to do`;
const driveCopyWord = { off: 'Drive copies off', weekly: 'Drive copies weekly', monthly: 'Drive copies monthly' } as const;

/** Settings › Advanced. `pinned`: kept open, for the owner during organization setup (SettingsPage). */
export function AdvancedSettings({ me, pinned, children }: { me: CurrentUser; pinned?: boolean; children?: ComponentChildren }) {
  const manager = can(me, 'manage_connections');
  const status = useApi('setupStatus', {}, null, manager);
  const backups = useApi('backupSettingsGet', {}, null, manager);
  // The Cloudflare access panel lives here (D-9/D-11): Approve sign-in changes reaches it, with
  // or without Manage connections, and its state feeds the attention counts.
  const approver = can(me, 'approve_sign_in_changes');
  const sync = useApi('accessSyncStatus', {}, null, approver);
  const drive = status.data?.integrations.find((item) => item.key === 'drive');
  const attention = advancedAttention(status.data, sync.data);
  const red = attention.items.length;
  const known = manager ? status.status === 'ready' : sync.status === 'ready';
  useEffect(() => { if (known) announceAttention(red); }, [red, known]);
  const unavailable = status.status === 'error' ? 'Install status unavailable' : backups.status === 'error' ? 'Backup schedule unavailable' : undefined;
  const summary = [
    drive && driveWord[drive.state],
    backups.data && 'D1 backups ' + d1Word[backups.data.d1Schedule],
    backups.data && driveCopyWord[backups.data.driveSchedule],
  ].filter(Boolean).join(' · ');
  const badges = manager || approver ? <>
    <CountBadge count={red} tone="alert" label={needWords(red)} />
    <CountBadge count={attention.quiet} tone="quiet" label={stepsWords(attention.quiet)} />
  </> : undefined;
  return <SettingsSection id="advanced" title="Advanced" pinned={pinned} summary={manager ? summary || 'Connections and install checks' : approver ? 'Cloudflare sign-in list, dashboard tour and welcome intro' : 'Dashboard tour and welcome intro'} attention={unavailable} badges={badges}>
    {me.isOwner && me.orgSetupRequired && <p class="notice notice--info" role="status" data-org-setup-unfinished>
      Organization setup is unfinished. <a href="/org-setup">Return to organization setup</a>
    </p>}
    {!manager && isSetupTarget(settingsTarget()) && !(approver && SIGN_IN_TARGETS.has(settingsTarget())) && <p class="notice" data-advanced-needs-permission>
      Connections, backups and install checks require Manage connections.
    </p>}
    {manager && <SetupChecklist me={me} status={status} backups={backups} attention={attention} sync={sync} />}
    {!manager && approver && <div class="stack settings settings--ledger advanced-groups">
      <NeedsAttention attention={attention} />
      <AdvancedGroup title="Cloudflare connectors" id="cloudflare-connectors" attention={groupCount(attention, 'cloudflare-connectors')}>
        <SignInListSetup isOwner={me.isOwner} level={4} sync={sync} />
      </AdvancedGroup>
    </div>}
    {children}
  </SettingsSection>;
}

const stepBadge = { done: 'badge--positive', todo: 'badge--attention', unknown: 'badge--neutral', off: 'badge--off' } as const;
const stepWord = { done: 'Looks done', todo: 'To do', unknown: 'Not known here', off: 'Off' } as const;

/** The scripts/setup steps, as far as the dashboard can tell by itself, each with its server command. */
export function InstallSteps({ steps }: { steps: SetupStep[] }) {
  return (
    <div class="ledger-sec">
      <div class="ledger-sec-head">
        <p>
          What the dashboard can tell by itself. Run each command on the server, in the installation directory, as root. For the full check, including Cloudflare
          Access, the backup store and when the service tokens expire, run <span class="cmd">scripts/setup verify</span>.
        </p>
      </div>
      <table class="dt dt--ledger conn-table" data-install-steps>
        <caption class="visually-hidden">Install steps and whether each looks done</caption>
        <thead>
          <tr>
            <th scope="col">Step</th>
            <th scope="col">Status</th>
            <th scope="col">{'Command or place'}</th>
          </tr>
        </thead>
        <tbody>
          {steps.map((step, i) => (
            <tr key={step.key} id={`step-${step.key}`} data-install-step={step.key}>
              <th scope="row">
                <span class="cell-title">
                  {i + 1}. {step.label}
                </span>
                <span class="cell-sub">{step.detail}</span>
              </th>
              <td data-label="Status">
                <span class={`badge ${stepBadge[step.state]}`} role="status">
                  {stepWord[step.state]}
                </span>
              </td>
              <td data-label={step.command.startsWith('scripts/') ? 'Command' : 'Where'}>
                <span class="cmd mono">{step.command}</span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function SetupChecklist({ me, status, backups, attention, sync }: { me: CurrentUser; status: ReturnType<typeof useApi<'setupStatus'>>; backups: ReturnType<typeof useApi<'backupSettingsGet'>>; attention: Attention; sync: ReturnType<typeof useApi<'accessSyncStatus'>> }) {
  // The dashboard-held keys are an owner's (the server refuses anyone else), loaded once for all three connector sections.
  const held = useApi('connectionsList', {}, null, me.isOwner);
  const connections: Connections = !me.isOwner ? null : {
    data: held.status === 'ready' ? held.data : null,
    failed: held.status === 'error',
    replace: (c) => held.set((d) => ({ ...d, connections: d.connections.map((x) => (x.name === c.name ? c : x)) })),
  };
  const ready = status.status === 'ready' ? status.data : null;
  const integrations = ready?.integrations ?? [];
  const steps = ready?.steps ?? [];
  const signInList = can(me, 'approve_sign_in_changes');
  const pending = status.status === 'loading' ? <Loading rows={3} label="Loading integration status" /> :
    status.status === 'error' ? <ErrorState error={status.error} onRetry={status.reload} /> : null;
  const google = (key: 'drive' | 'org-calendar') => {
    const item = integrations.find((i) => i.key === key);
    if (!item) return null;
    return <div class="stack stack--tight advanced-panel" key={key}>
      <h4 id={key}>{item.label}</h4>
      {key === 'drive' ? <DrivePanel /> : <OrgGooglePanel />}
      <div><a href={item.docs} target="_blank" rel="noopener noreferrer">Configuration guide</a></div>
    </div>;
  };
  return <div class="stack settings settings--ledger advanced-groups">
    <p class="page-sub">Each section lists its connections, where they come from, their status and where each is managed: in the dashboard, or on the server.</p>
    <div><button type="button" class="btn" onClick={() => { status.reload(); backups.reload(); if (signInList) sync.reload(); if (me.isOwner) held.reload(); }}>Refresh status</button></div>
    <NeedsAttention attention={attention} />
    <AdvancedGroup title="Backup schedule" id="backups" attention={groupCount(attention, 'backups')}>
      {backups.status === 'loading' ? <Loading rows={2} label="Loading backup schedule" /> :
        backups.status === 'error' ? <ErrorState error={backups.error} onRetry={backups.reload} /> :
        <BackupScheduleForm saved={backups.data} onSaved={(saved) => { backups.set(saved); status.reload(); }}
          driveState={ready ? ready.integrations.find((item) => item.key === 'drive')?.state : undefined} />}
      <p class="field-hint">{steps.find(step => step.key === 'backups')?.detail ??
        (status.status === 'loading' ? 'Checking the last backup…' : 'Last successful backup time unavailable.')}</p>
    </AdvancedGroup>
    {me.isOwner && <HeldNotice held={held} />}
    <AdvancedGroup title="Discord connectors" id="discord-connectors" attention={groupCount(attention, 'discord-connectors')}>
      {pending ?? <DiscordConnectors integrations={integrations} connections={connections} />}
    </AdvancedGroup>
    <AdvancedGroup title="Google connectors" id="google-connectors" attention={groupCount(attention, 'google-connectors')}>
      {pending ?? <>
        <GoogleConnectors integrations={integrations} connections={connections} />
        {google('drive')}
        {google('org-calendar')}
      </>}
    </AdvancedGroup>
    <AdvancedGroup title="Cloudflare connectors" id="cloudflare-connectors" attention={groupCount(attention, 'cloudflare-connectors')}>
      {pending ?? <CloudflareConnectors integrations={integrations} steps={steps} signInList={signInList} sync={sync.data} />}
      {/* The sign-in list and the whole Cloudflare access panel (Q-7, D-9/D-11). A change there
          also reloads the install status, whose sync step it changes. */}
      {ready && signInList && <SignInListSetup isOwner={me.isOwner} level={4} sync={sync} onChanged={status.reload} />}
    </AdvancedGroup>
    <AdvancedGroup title="Install steps" id="install-steps" attention={groupCount(attention, 'install-steps')} quiet={attention.quiet}>
      {pending ?? <InstallStepsTable steps={steps} integrations={integrations} sync={sync.data} />}
    </AdvancedGroup>
  </div>;
}

/** The list at the top of Advanced: each item that needs attention, linking to its row or control. */
function NeedsAttention({ attention }: { attention: Attention }) {
  if (!attention.items.length) return null;
  return <section class="needs-attention" aria-labelledby="needs-attention" data-needs-attention>
    <h3 id="needs-attention" class="needs-attention-title">
      Needs attention <CountBadge count={attention.items.length} tone="alert" label={needWords(attention.items.length)} />
    </h3>
    <ul class="needs-attention-list">
      {attention.items.map((item) => <li key={item.key} data-attention-item={item.key}>
        <a href={item.href}>{item.label}</a> <span class="muted">{item.text}</span>
      </li>)}
    </ul>
  </section>;
}

/** The owner's keys: one load error with a retry, and when the server cannot save them, the commands that let it. */
function HeldNotice({ held }: { held: ReturnType<typeof useApi<'connectionsList'>> }) {
  if (held.status === 'error') {
    return <p class="notice notice--negative" role="alert" data-connections="error">
      The connections saved in the dashboard could not be loaded: {errorMessage(held.error)}{' '}
      <button type="button" class="btn btn--small" onClick={held.reload}>Try again</button>
    </p>;
  }
  if (held.status !== 'ready') return null;
  const data = held.data;
  return <div class="stack stack--tight" data-connections={data.writable ? 'writable' : 'read-only'}>
    <p class="field-hint" style={{ margin: 0 }}>A value saved in the dashboard is stored on the server as a secret file, takes effect immediately and takes precedence over the server’s own file. A saved secret is never shown again. Only an owner can change these.</p>
    {!data.writable && <div class="notice notice--attention stack stack--tight" role="status" data-connections-read-only>
      <p style={{ margin: 0 }}>{data.readOnlyReason}</p>
      <ol class="conn-commands">
        {data.enableCommands.map((command) => <li key={command}><code class="mono">{command}</code></li>)}
      </ol>
    </div>}
  </div>;
}
