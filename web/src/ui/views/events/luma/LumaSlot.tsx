import type { EventDetailResponse, LumaPlan } from '../../../../lib/contracts';
import { type LumaDraft, LumaFields } from './LumaFields';
import { LumaGuestPanel } from './LumaGuestPanel';
import { LumaStatusCard } from './LumaStatusCard';

export type { LumaDraft } from './LumaFields';

type Props =
  | { where: 'editor'; plan: LumaPlan; value: LumaDraft; onChange: (next: LumaDraft) => void; error?: string }
  | { where: 'event'; event: EventDetailResponse['event']; onChanged: () => void };

/**
 * The one place the events views mount Luma UI. The template follows the club's plan:
 * nothing for No Luma, the link field and status for Free, sync and guests for Plus.
 */
export function LumaSlot(props: Props) {
  if (props.where === 'editor') return <LumaFields plan={props.plan} value={props.value} onChange={props.onChange} error={props.error} />;
  const { event: e, onChanged } = props;
  if (e.luma.plan === 'none') return null;
  return (
    <div class="stack" data-luma-slot={e.luma.plan}>
      <LumaStatusCard eventId={e.id} view={e.luma} cancelled={e.status === 'cancelled'} onChanged={onChanged} />
      {e.luma.plan === 'plus' && !e.luma.noLuma && e.luma.lumaEventId && <LumaGuestPanel eventId={e.id} guestsError={e.luma.guestsError} onChanged={onChanged} />}
    </div>
  );
}
