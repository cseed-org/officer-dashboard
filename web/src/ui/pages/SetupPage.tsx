import type { ComponentChildren } from 'preact';
import { SettingsSection } from '../components/SettingsSection';
import { isSetupTarget, settingsTarget } from '../../lib/settingsSections';
import type { SetupStep } from '../../lib/contracts';
import { useApi } from '../../lib/api/useApi';
import { can, type CurrentUser } from '../../lib/session';
import { Section } from '../components/kit';
import { ErrorState, Loading } from '../components/states';
import { SignInListSetup } from '../views/AccessSyncPanel';
import { ConnectionsPanel, ManagedOnServer } from '../views/ConnectionsPanel';
import { DrivePanel } from '../views/DrivePanel';
import { BackupScheduleForm } from '../views/BackupScheduleForm';
import { OrgGooglePanel } from '../views/OrgGooglePanel';

const driveWord = { connected: 'Drive connected', configured: 'Drive configured', missing: 'Drive not set up', error: 'Drive needs attention' } as const;
const d1Word = { hourly: 'hourly', '6h': 'every 6 hours', daily: 'daily' } as const;
const driveCopyWord = { off: 'Drive copies off', weekly: 'Drive copies weekly', monthly: 'Drive copies monthly' } as const;

/** Settings › Advanced. `pinned`: kept open, for the owner during organization setup (SettingsPage). */
export function AdvancedSettings({ me, pinned, children }: { me: CurrentUser; pinned?: boolean; children?: ComponentChildren }) {
  const manager = can(me, 'manage_connections');
  const status = useApi('setupStatus', {}, null, manager);
  const backups = useApi('backupSettingsGet', {}, null, manager);
  const drive = status.data?.integrations.find((item) => item.key === 'drive');
  const todo = status.data?.steps.filter((step) => step.state === 'todo').length;
  const problem = status.data?.integrations.find((item) => item.state === 'error');
  const attention = status.status === 'error' ? 'Install status unavailable' : problem ? problem.label + ' needs attention' : todo ? `${todo} install ${todo === 1 ? 'step' : 'steps'} to do` : undefined;
  const summary = [
    drive && driveWord[drive.state],
    backups.data && 'D1 backups ' + d1Word[backups.data.d1Schedule],
    backups.data && driveCopyWord[backups.data.driveSchedule],
  ].filter(Boolean).join(' · ');
  return <SettingsSection id="advanced" title="Advanced" pinned={pinned} summary={manager ? summary || 'Connections and install checks' : 'Dashboard tour and welcome intro'} attention={attention ?? (backups.status === 'error' ? 'Backup schedule unavailable' : undefined)}>
    {me.isOwner && me.orgSetupRequired && <p class="notice notice--info" role="status" data-org-setup-unfinished>
      Organization setup is unfinished. <a href="/org-setup">Return to organization setup</a>
    </p>}
    {!manager && isSetupTarget(settingsTarget()) && <p class="notice" data-advanced-needs-permission>
      Connections, backups and install checks require Manage connections.
    </p>}
    {manager && <SetupChecklist me={me} status={status} backups={backups} />}
    {children}
  </SettingsSection>;
}

/** Shown in the two Connections tables instead of as their own sections. */
const HAS_OWN_SECTION = new Set(['drive', 'org-calendar']);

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

function SetupChecklist({ me, status, backups }: { me: CurrentUser; status: ReturnType<typeof useApi<'setupStatus'>>; backups: ReturnType<typeof useApi<'backupSettingsGet'>> }) {
  return <div class="stack settings settings--ledger">
    <p class="page-sub">Review integration status and manage the dashboard’s Google accounts.</p>
    <div><button type="button" class="btn" onClick={() => { status.reload(); backups.reload(); }}>Refresh status</button></div>
    <Section level={3} title="Backup schedule" id="backups">
      {backups.status === 'loading' ? <Loading rows={2} label="Loading backup schedule" /> :
        backups.status === 'error' ? <ErrorState error={backups.error} onRetry={backups.reload} /> :
        <BackupScheduleForm saved={backups.data} onSaved={(saved) => { backups.set(saved); status.reload(); }}
          driveState={status.status === 'ready' ? status.data.integrations.find((item) => item.key === 'drive')?.state : undefined} />}
      <p class="field-hint">{status.data?.steps.find(step => step.key === 'backups')?.detail ??
        (status.status === 'loading' ? 'Checking the last backup…' : 'Last successful backup time unavailable.')}</p>
    </Section>
    {me.isOwner && <Section level={3} title="Connections" id="connections"><ConnectionsPanel /></Section>}
    {status.status === 'loading' ? <Loading rows={5} label="Loading integration status" /> : status.status === 'error' ?
      <ErrorState error={status.error} onRetry={status.reload} /> : [
        <Section level={3} key="managed" title="Managed on the server" id="managed-on-server"><ManagedOnServer integrations={status.data.integrations.filter((item) => !HAS_OWN_SECTION.has(item.key))} /></Section>,
        ...status.data.integrations.filter((item) => HAS_OWN_SECTION.has(item.key)).map((item) => (
          <Section level={3} key={item.key} title={item.label} id={item.key}>
            <div class="stack stack--tight">
              <div><span class={`badge ${item.state === 'connected' || item.state === 'configured' ? 'badge--positive' : item.state === 'error' ? 'badge--negative' : 'badge--attention'}`} role="status">{item.state}</span></div>
              <p style={{ overflowWrap: 'anywhere', margin: 0 }}>{item.detail}</p>
              {item.key === 'drive' && <DrivePanel />}
              {item.key === 'org-calendar' && <OrgGooglePanel />}
              <div><a href={item.docs} target="_blank" rel="noopener noreferrer">Configuration guide</a></div>
            </div>
          </Section>
        )),
        can(me, 'approve_sign_in_changes') && <SignInListSetup key="sign-in-list" isOwner={me.isOwner} nested />,
        <Section level={3} key="install-steps" title="Install steps" id="install-steps"><InstallSteps steps={status.data.steps} /></Section>,
      ]}
  </div>;
}
