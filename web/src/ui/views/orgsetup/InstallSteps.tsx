import { useApi } from '../../../lib/api/useApi';
import { stepName } from '../../../lib/advancedAttention';
import type { SetupStep } from '../../../lib/contracts';
import { ManagedOnServer } from '../../settings/panels/ConnectionsPanel';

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
                  {i + 1}. {stepName(step)}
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

/** The owner's install checklist and server-managed services, read from GET /api/setup/status. */
export function OwnerInstall({ part }: { part: 'steps' | 'managed' }) {
  const st = useApi('setupStatus');
  if (st.status === 'loading') return <p class="onb-sec-note">Loading the install status…</p>;
  if (st.status === 'error') return <p class="onb-sec-note">The install status could not be loaded. It is also in Settings.</p>;
  return part === 'steps' ? <InstallSteps steps={st.data.steps} /> : <ManagedOnServer integrations={st.data.integrations.filter((i) => i.key !== 'drive' && i.key !== 'org-calendar')} />;
}
