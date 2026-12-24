import { useEffect, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import type { ProfileResponse } from '../../../lib/contracts';
import { Drawer, DrawerBody } from '../../components/Drawer';
import { ErrorState, Loading } from '../../components/states';
import { CalendarInvitesPanel } from '../../settings/panels/CalendarInvitesPanel';
import { ProfileForm } from '../ProfileForm';

export function MyProfileDrawer({ open, onClose, onSaved }: { open: boolean; onClose: () => void; onSaved: () => void }) {
  const [data, setData] = useState<ProfileResponse | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [attempt, setAttempt] = useState(0);
  const [calendarTyped, setCalendarTyped] = useState(false);
  useEffect(() => {
    if (!open) return;
    const ctrl = new AbortController();
    setData(null);
    setError(null);
    api('profileGet', { signal: ctrl.signal }).then((data) => !ctrl.signal.aborted && setData(data), (error) => !ctrl.signal.aborted && setError(error));
    return () => ctrl.abort();
  }, [open, attempt]);
  const calendar = (
    <section class="own-profile-calendar" id="calendar">
      <h3>Calendar</h3>
      <CalendarInvitesPanel onTyped={setCalendarTyped} />
    </section>
  );
  return (
    <Drawer open={open} onClose={onClose} id="own-profile" title="My profile" size="lg" popup flush>
      {data
        ? <ProfileForm data={data} drawer={{ below: calendar, typed: calendarTyped }} onSaved={(r) => (setData(r), onSaved())} />
        : <DrawerBody>
            {error ? <ErrorState error={error} onRetry={() => setAttempt((n) => n + 1)} /> : <Loading rows={4} label="Loading your profile" />}
            {!!error && calendar}
          </DrawerBody>}
    </Drawer>
  );
}
