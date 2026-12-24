import type { CalendarSettings } from '../../../lib/contracts';
import { onboardingChoices } from '../../widgets/catalog';
import { StepSection } from '../../components/SetupShell';
import { CalendarInvitesPanel } from '../../settings/panels/CalendarInvitesPanel';

const WIDGET_SUB: Record<string, string> = {
  kpis: 'Events, check-ins and spending at a glance',
  'my-action': 'Requests waiting on you',
  'recent-events': 'Upcoming events and the most recent ones',
  budget: 'Budget against actual spending',
  activity: 'Recent changes across the organization',
};

export function WidgetsStep({ picked, onPick, onCalendar }: { picked: Set<string>; onPick: (ids: Set<string>) => void; onCalendar: (settings: CalendarSettings) => void }) {
  return (
    <>
      <StepSection title="Calendar delivery">
        <CalendarInvitesPanel onState={onCalendar} />
      </StepSection>
      <StepSection title="Widgets on your Home page">
        <div class="onb-form">
          <fieldset class="fieldset">
            <legend class="visually-hidden">Widgets for your Home page</legend>
            <div class="choice-row">
              {onboardingChoices.map((w) => (
                <label class="choice" key={w.id}>
                  <input
                    type="checkbox"
                    value={w.id}
                    checked={picked.has(w.id)}
                    onChange={(e) => {
                      const s = new Set(picked);
                      (e.target as HTMLInputElement).checked ? s.add(w.id) : s.delete(w.id);
                      onPick(s);
                    }}
                  />
                  <span class="choice-title">{w.title}</span>
                  <span class="choice-sub">{WIDGET_SUB[w.id] ?? 'Available on Home'}</span>
                </label>
              ))}
            </div>
          </fieldset>
          <p class="field-hint" aria-live="polite" data-widget-count>
            {picked.size ? `${picked.size} widget${picked.size === 1 ? '' : 's'} selected. The layout is saved to your account and is the same on every device.` : 'No widgets selected. Home starts empty, and widgets can be added there later.'}
          </p>
        </div>
      </StepSection>
    </>
  );
}
