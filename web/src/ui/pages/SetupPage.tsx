import { useEffect } from 'preact/hooks';
import type { CurrentUser, SetupStep } from '../../lib/contracts';
import { useApi } from '../../lib/api/useApi';
import { Gate } from '../shell/Gate';
import { Section } from '../components/kit';
import { ErrorState, Loading } from '../components/states';
import { ConnectionsPanel } from '../views/ConnectionsPanel';
import { SignInListSetup } from '../views/AccessSyncPanel';
import { DrivePanel } from '../views/DrivePanel';
import { OrgGooglePanel } from '../views/OrgGooglePanel';

function OwnerSetup({ me }: { me: CurrentUser }) {
  useEffect(() => { if (!me.isOwner) location.replace('/'); }, [me.isOwner]);
  return me.isOwner ? <SetupChecklist /> : null;
}

/** Shown as rows of the Connections section instead of as their own status blocks. */
const MANAGED_IN_CONNECTIONS = new Set(['discord-bot', 'discord-webhook']);

const stepBadge = { done: 'badge--positive', todo: 'badge--attention', unknown: 'badge--neutral', off: 'badge--neutral' } as const;
const stepWord = { done: 'looks done', todo: 'to do', unknown: 'not known here', off: 'off' } as const;

/** The scripts/setup steps, as far as the dashboard can tell by itself, each with its host command. */
function InstallSteps({ steps }: { steps: SetupStep[] }) {
  return <Section title="Install steps" id="install-steps">
    <div class="stack stack--tight">
      <p>What the dashboard can tell by itself. Run each command on the host, in the checkout, as root.
        For the full check, including Cloudflare Access, the backup store and when the service tokens expire, run <span class="mono">scripts/setup verify</span>.</p>
      <ol class="stack" data-install-steps style={{ margin: 0 }}>
        {steps.map((step) => <li key={step.key} id={`step-${step.key}`}>
          <div><strong>{step.label}</strong> <span class={`badge ${stepBadge[step.state]}`} role="status">{stepWord[step.state]}</span></div>
          <div style={{ overflowWrap: 'anywhere' }}>{step.detail}</div>
          <div>{step.command.startsWith('scripts/') ? 'Command' : 'Where'}: <span class="mono" style={{ overflowWrap: 'anywhere' }}>{step.command}</span></div>
        </li>)}
      </ol>
    </div>
  </Section>;
}

export function SetupChecklist() {
  const status = useApi('setupStatus');
  useEffect(() => {
    if (status.status === 'ready' && location.hash) document.getElementById(location.hash.slice(1))?.scrollIntoView({ block: 'start' });
  }, [status.status]);
  return <div class="stack settings">
    <p>Connect the club's Google accounts, manage the Discord and Google keys, and check integration configuration. Discord sign-in, Cloudflare, email and backup keys are managed in host secret files.</p>
    <div><button type="button" class="btn" onClick={status.reload}>Refresh status</button></div>
    <Section title="Connections" id="connections"><ConnectionsPanel /></Section>
    {status.status === 'loading' ? <Loading rows={5} label="Loading integration status" /> : status.status === 'error' ?
      <ErrorState error={status.error} onRetry={status.reload} /> : [<SignInListSetup key="sign-in-list" />, <InstallSteps key="install-steps" steps={status.data.steps} />, ...status.data.integrations.filter((item) => !MANAGED_IN_CONNECTIONS.has(item.key)).map((item) => (
        <Section key={item.key} title={item.label} id={item.key}>
          <div class="stack stack--tight">
            <div><span class={`badge ${item.state === 'connected' || item.state === 'configured' ? 'badge--positive' : item.state === 'error' ? 'badge--negative' : 'badge--attention'}`} role="status">{item.state}</span></div>
            <p style={{ overflowWrap: 'anywhere' }}>{item.detail}</p>
            {item.key === 'drive' && <DrivePanel />}
            {item.key === 'org-calendar' && <OrgGooglePanel />}
            <div><a href={item.docs} target="_blank" rel="noopener noreferrer">Configuration guide</a></div>
          </div>
        </Section>
      ))]}
  </div>;
}

export default function SetupPage() {
  return <Gate label="setup">{(me) => <OwnerSetup me={me} />}</Gate>;
}
