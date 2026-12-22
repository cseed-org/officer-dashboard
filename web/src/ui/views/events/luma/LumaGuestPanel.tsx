import { useState } from 'preact/hooks';
import { api } from '../../../../lib/api/client';
import { useApi } from '../../../../lib/api/useApi';
import type { LumaGuest, LumaGuestsResponse } from '../../../../lib/contracts';
import type { Tone } from '../../../../lib/format';
import { Badge } from '../../../components/kit';
import { Empty, errorMessage, ErrorState, Loading } from '../../../components/states';

const STATUS: Record<string, { label: string; tone: Tone }> = {
  approved: { label: 'Approved', tone: 'positive' },
  pending_approval: { label: 'Awaiting approval', tone: 'attention' },
  waitlist: { label: 'Waitlist', tone: 'attention' },
  declined: { label: 'Declined', tone: 'negative' },
  invited: { label: 'Invited', tone: 'neutral' },
};

/** Luma Plus: the live guest list, with approve and decline. A decision runs onChanged (the registered figure moves). */
export function LumaGuestPanel({ eventId, guestsError, onChanged }: { eventId: string; guestsError?: string | null; onChanged: () => void }) {
  const res = useApi('eventLumaGuests', { params: { id: eventId } });
  const [data, setData] = useState<LumaGuestsResponse | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [note, setNote] = useState<string | null>(null);
  if (res.status === 'loading') return <Loading rows={4} label="Loading the guest list" />;
  if (res.status === 'error') return <ErrorState error={res.error} onRetry={res.reload} />;
  const { guests, counts } = data ?? res.data;

  async function set(g: LumaGuest, status: 'approved' | 'declined') {
    setBusy(g.id);
    setNote(null);
    try {
      setData(await api('eventLumaGuestSet', { params: { id: eventId, guestId: g.id }, body: { status } }));
      onChanged();
      setNote(`${g.name ?? g.email} ${status === 'approved' ? 'approved' : 'declined'}. Luma emails them.`);
    } catch (err) {
      setNote(errorMessage(err));
    } finally {
      setBusy(null);
    }
  }

  return (
    <section class="stack luma-guests" aria-labelledby={`luma-guests-${eventId}`} data-luma-guests>
      <h2 id={`luma-guests-${eventId}`} class="subhead">
        Luma guests
      </h2>
      {/* Registered is the same figure as the status card: guests holding a spot. */}
      <p class="small" data-luma-guest-summary>
        {counts.registered} registered ({counts.checkedIn} checked in) · {counts.pending} awaiting approval · {counts.waitlist} on the waitlist · {counts.declined} declined
      </p>
      {guestsError && (
        <p class="notice notice--attention" role="status" data-luma-guests-error>
          Luma did not send the latest guest list ({guestsError}). Showing the last one read.
        </p>
      )}
      {guests.length === 0 ? (
        <Empty title="No guests yet">Registrations on Luma show up here.</Empty>
      ) : (
        <ul class="luma-guest-list">
          {guests.map((g) => {
            const st = STATUS[g.status] ?? { label: g.status, tone: 'neutral' as Tone };
            const decide = g.status === 'pending_approval' || g.status === 'waitlist';
            return (
              <li key={g.id} data-luma-guest={g.id}>
                <div class="luma-guest-who">
                  <span class="luma-guest-name">{g.name ?? g.email}</span>
                  <span class="small muted">{g.email}</span>
                </div>
                <div class="luma-badges luma-guest-status">
                  <Badge tone={st.tone}>{st.label}</Badge>
                  {g.checkedInAt && <Badge tone="positive">Checked in</Badge>}
                  {g.memberId ? <Badge tone="info">Member</Badge> : <span class="small muted">Guest</span>}
                </div>
                {decide ? (
                  <div class="action-row luma-guest-actions">
                    <button type="button" class="btn btn--small" disabled={busy !== null} onClick={() => void set(g, 'approved')}>
                      Approve<span class="visually-hidden"> {g.name ?? g.email}</span>
                    </button>
                    <button type="button" class="btn btn--small" disabled={busy !== null} onClick={() => void set(g, 'declined')}>
                      Decline<span class="visually-hidden"> {g.name ?? g.email}</span>
                    </button>
                  </div>
                ) : (
                  <span class="luma-guest-actions" aria-hidden="true" />
                )}
              </li>
            );
          })}
        </ul>
      )}
      <p class="small muted" role="status">
        {note}
      </p>
    </section>
  );
}
