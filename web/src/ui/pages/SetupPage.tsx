import { useEffect } from 'preact/hooks';
import type { SetupStep } from '../../lib/contracts';
import { useApi } from '../../lib/api/useApi';
import { can, type CurrentUser } from '../../lib/session';
import { Gate } from '../shell/Gate';
import { Section } from '../components/kit';
import { ErrorState, Loading } from '../components/states';
import { SignInListSetup } from '../views/AccessSyncPanel';
import { ConnectionsPanel, ManagedOnServer } from '../views/ConnectionsPanel';
import { DrivePanel } from '../views/DrivePanel';
import { OrgGooglePanel } from '../views/OrgGooglePanel';

/**
 * While organization setup is unfinished the owner is kept on /org-setup, except for this
 * page, which they may need (Google accounts, the install steps). It says so and links back.
 */
function SetupUnfinishedNotice() {
  const me = useApi('me');
  if (me.status !== 'ready' || !me.data.orgSetupRequired) return null;
  return (
    <p class="notice notice--info" role="status" data-org-setup-unfinished>
      Organization setup is not finished, so the other pages are not open yet. <a href="/org-setup">Return to organization setup</a>
    </p>
  );
}

function Setup({ me }: { me: CurrentUser }) {
  if (!can(me, 'manage_connections')) return <p class="notice">Opening Setup requires Manage connections.</p>;
  return <>{me.isOwner && <SetupUnfinishedNotice />}<SetupChecklist me={me} /></>;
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

function SetupChecklist({ me }: { me: CurrentUser }) {
  const status = useApi('setupStatus');
  useEffect(() => {
    if (status.status === 'ready' && location.hash) document.getElementById(location.hash.slice(1))?.scrollIntoView({ block: 'start' });
  }, [status.status]);
  return <div class="stack settings settings--ledger">
    <p class="page-sub">Review integration status and manage the dashboard’s Google accounts.</p>
    <div><button type="button" class="btn" onClick={status.reload}>Refresh status</button></div>
    {me.isOwner && <Section title="Connections" id="connections"><ConnectionsPanel /></Section>}
    {status.status === 'loading' ? <Loading rows={5} label="Loading integration status" /> : status.status === 'error' ?
      <ErrorState error={status.error} onRetry={status.reload} /> : [
        <Section key="managed" title="Managed on the server" id="managed-on-server"><ManagedOnServer integrations={status.data.integrations.filter((item) => !HAS_OWN_SECTION.has(item.key))} /></Section>,
        ...status.data.integrations.filter((item) => HAS_OWN_SECTION.has(item.key)).map((item) => (
          <Section key={item.key} title={item.label} id={item.key}>
            <div class="stack stack--tight">
              <div><span class={`badge ${item.state === 'connected' || item.state === 'configured' ? 'badge--positive' : item.state === 'error' ? 'badge--negative' : 'badge--attention'}`} role="status">{item.state}</span></div>
              <p style={{ overflowWrap: 'anywhere', margin: 0 }}>{item.detail}</p>
              {item.key === 'drive' && <DrivePanel />}
              {item.key === 'org-calendar' && <OrgGooglePanel />}
              <div><a href={item.docs} target="_blank" rel="noopener noreferrer">Configuration guide</a></div>
            </div>
          </Section>
        )),
        can(me, 'approve_sign_in_changes') && <SignInListSetup key="sign-in-list" isOwner={me.isOwner} />,
        <Section key="install-steps" title="Install steps" id="install-steps"><InstallSteps steps={status.data.steps} /></Section>,
      ]}
  </div>;
}

export default function SetupPage() {
  return <Gate label="setup">{(me) => <Setup me={me} />}</Gate>;
}
