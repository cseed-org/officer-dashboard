import { useState } from 'preact/hooks';
import { api } from '../../../../lib/api/client';
import type { LumaView } from '../../../../lib/contracts';
import { fmtDate, fmtTime, relative, safeUrl } from '../../../../lib/format';
import { Badge } from '../../../components/kit';
import { errorMessage } from '../../../components/states';
import type { Tone } from '../../../../lib/format';

const REGISTRATION: Record<string, { label: string; tone: Tone }> = {
  open: { label: 'Registration open', tone: 'positive' },
  waitlist: { label: 'Waitlist', tone: 'attention' },
  sold_out: { label: 'Sold out', tone: 'negative' },
  closed: { label: 'Registration closed', tone: 'neutral' },
};
const PHASE: Record<string, string> = { upcoming: 'Upcoming', live: 'Happening now', ended: 'Ended' };

const iso = (ms: number | null) => (ms === null ? null : new Date(ms).toISOString());

/** The event page's Luma status: counts, capacity, state, approval, phase and last checked. */
export function LumaStatusCard({ eventId, view }: { eventId: string; view: LumaView }) {
  const [v, setV] = useState(view);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);
  if (v.plan === 'none') return null;
  const link = safeUrl(v.url);
  if (v.noLuma)
    return (
      <section class="luma-card" data-luma-card="none" aria-label="Luma">
        <p class="small muted">No Luma for this event.</p>
      </section>
    );

  async function refresh() {
    setBusy(true);
    setNote(null);
    try {
      const r = await api('eventLumaRefresh', { params: { id: eventId } });
      setV(r.luma);
      setNote(r.luma.unavailable ? null : 'Updated.');
    } catch (err) {
      setNote(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const reg = v.registration ? REGISTRATION[v.registration] : null;
  const checked = iso(v.checkedAt);
  const ok = iso(v.okAt);
  const share = v.registered !== null && v.capacity ? Math.min(100, Math.round((v.registered / v.capacity) * 100)) : null;
  const waiting = !link && !v.lumaEventId;
  return (
    <section class="luma-card" data-luma-card={v.plan} aria-labelledby={`luma-h-${eventId}`}>
      <div class="luma-card-head">
        <h2 id={`luma-h-${eventId}`} class="luma-card-title">
          Luma
        </h2>
        <div class="luma-badges">
          {reg && <Badge tone={reg.tone}>{reg.label}</Badge>}
          {v.approvalRequired && <Badge tone="info">Approval required</Badge>}
          {v.phase && <Badge tone="neutral">{PHASE[v.phase]}</Badge>}
        </div>
      </div>
      {waiting ? (
        <p class="small muted" data-luma-waiting>
          {v.plan === 'free' ? 'Add the Luma link in the editor to see registrations here.' : 'The Luma event is created when this event is published.'}
        </p>
      ) : (
        <>
          {v.unavailable && (
            <p class="notice notice--attention" role="status" data-luma-unavailable>
              Luma status unavailable.{' '}
              {ok ? `Showing the values from ${relative(ok)}` : 'No values read yet'}
              {checked ? ` · last tried ${fmtDate(checked)} ${fmtTime(checked)}.` : '.'}
            </p>
          )}
          <p class="luma-count" data-luma-count>
            <strong>{v.registered ?? '—'}</strong> registered
            {v.capacity !== null && (
              <>
                {' '}
                of <strong>{v.capacity}</strong>
              </>
            )}
          </p>
          {share !== null && (
            <div class="luma-meter" role="meter" aria-valuemin={0} aria-valuemax={100} aria-valuenow={share} aria-label="Share of capacity registered">
              <span style={{ width: `${share}%` }} />
            </div>
          )}
          {v.guests && (
            <p class="small" data-luma-guest-counts>
              {v.guests.approved} approved · {v.guests.pending} awaiting approval · {v.guests.waitlist} on the waitlist · {v.guests.checkedIn} checked in
            </p>
          )}
        </>
      )}
      {v.syncError && (
        <p class="notice notice--negative" role="alert">
          Luma did not take the last change: {v.syncError}
        </p>
      )}
      <div class="action-row">
        <span class="small muted" data-luma-checked>
          {checked ? `Last checked ${relative(checked)}` : 'Not checked yet'}
        </span>
        {!waiting && (
          <button type="button" class="btn btn--small" onClick={() => void refresh()} disabled={busy} data-luma-refresh>
            {busy ? 'Refreshing…' : 'Refresh'}
          </button>
        )}
        {link && (
          <a class="btn btn--small" href={link} target="_blank" rel="noopener noreferrer">
            Luma page <span aria-hidden="true">↗</span>
            <span class="visually-hidden"> (opens in a new tab)</span>
          </a>
        )}
      </div>
      <p class="small muted" role="status">
        {note}
      </p>
    </section>
  );
}
