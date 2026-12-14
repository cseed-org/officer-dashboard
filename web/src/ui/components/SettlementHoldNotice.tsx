import type { PurchaseRequestDetail } from '../../lib/contracts';
import { formatCents } from '../../lib/format';
import { Notice } from './states';

/**
 * Banner for a request whose agent settlement is held for review (PR #6, M1). The next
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
  // An over-tolerance reason ends in who settles it, wrongly in holds saved by 1.1.1: `next` says it.
  const reason = hold.reason.split(' Held for ')[0];
  return (
    <div data-settlement-hold>
      <Notice tone="attention">
        <strong>Held for review:</strong> the purchasing agent reported {formatCents(hold.attemptedCents)} vs{' '}
        {formatCents(hold.approvedCents)} approved. {next} Reason: {reason}
      </Notice>
    </div>
  );
}
