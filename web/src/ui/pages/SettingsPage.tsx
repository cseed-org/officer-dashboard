import { useMemo } from 'preact/hooks';
import { useApi } from '../../lib/api/useApi';
import { can, useMe, type CurrentUser } from '../../lib/session';
import { GROUPS, visiblePanels } from '../../lib/settingsPanels';
import { Icon } from '../components/Icon';
import { ErrorState, Loading } from '../components/states';

/**
 * The page at `/settings`. Settings is a pop-up (SettingsHost opens it here at once, at the part
 * the address names); this is what is behind it, and what is left when it is closed: every panel
 * the person has, as a link that opens it again.
 */
function SettingsIndex({ me }: { me: CurrentUser }) {
  const calendar = useApi('calendarGet', {}, null, can(me, 'manage_connections'));
  const panels = useMemo(() => visiblePanels(me, { officerCalendars: !!calendar.data?.calendarModeAvailable }), [me, calendar.data]);
  return (
    <nav class="st-index" aria-label="All settings" data-settings-index>
      {GROUPS.map(([id, name]) => {
        const own = panels.filter((p) => p.group === id);
        return own.length > 0 && (
          <section key={id} aria-labelledby={`st-i-${id}`}>
            <h2 id={`st-i-${id}`}>{name}</h2>
            <ul>
              {own.map((p) => (
                <li key={p.id}>
                  <a href={`/settings#${p.id}`}>
                    <Icon name={p.icon} size={16} />
                    {p.name}
                  </a>
                </li>
              ))}
            </ul>
          </section>
        );
      })}
    </nav>
  );
}

export default function SettingsPage() {
  const me = useMe();
  if (me.status === 'loading') return <Loading rows={6} label="Loading settings" />;
  if (me.status === 'error') return <ErrorState error={me.error} onRetry={me.retry} />;
  return <SettingsIndex me={me.user} />;
}
