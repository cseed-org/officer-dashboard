import type { SetupStep } from '../../lib/contracts';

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
