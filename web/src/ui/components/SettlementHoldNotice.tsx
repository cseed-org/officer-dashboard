import type { PurchaseRequestDetail } from '../../lib/contracts';
import { formatCents } from '../../lib/format';
import { useMe } from '../../lib/session';
import { Notice } from './states';

/**
 * Banner for a request whose agent settlement is held for review. The next
 * step depends on the viewer: someone who can settle it is told to (or, above their ceiling, that
 * an owner must); everyone else, the requester included, is told that someone else does.
 */
export function SettlementHoldNotice({ hold, canSettle, maxCents }: { hold: PurchaseRequestDetail['settlementHold']; canSettle: boolean; maxCents: number | null }) {
  if (!hold) return null;
  const next = !canSettle
    ? 'Someone else who may record that amount settles it.'
    : maxCents !== null && hold.attemptedCents > maxCents
      ? `That is over the ${formatCents(maxCents)} you can record, so an owner settles it.`
      : 'Settle it below with the actual amount.';
  // A saved reason ends in who settles it, which older holds get wrong: `next` says it.
  const reason = hold.reason.split(/[.;] held for /i)[0];
  return (
    <div data-settlement-hold>
      <Notice tone="attention">
        <strong>Held for review:</strong> the purchasing agent reported {formatCents(hold.attemptedCents)} vs{' '}
        {formatCents(hold.approvedCents)} approved. {next} Reason: {reason}
      </Notice>
    </div>
  );
}

/** For an approver whose own service token filed the request: why the next step isn't theirs, and who can take it. */
export function OtherApproverNotice({ deciding }: { deciding: boolean }) {
  const me = useMe();
  const owner = me.status === 'ready' && me.user.isOwner;
  return (
    <Notice tone="attention">
      A service token you created filed this request, so another approver must {deciding ? 'approve it. You can still deny or cancel it.' : 'settle or close it.'}
      {owner && ' An amount over the approved estimate needs another owner.'} If nobody else can, give another officer Approve purchases in <a href="/settings#teams">Teams</a>.
    </Notice>
  );
}
