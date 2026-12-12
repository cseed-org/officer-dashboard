import type { DesignNeed, DesignRequestsListResponse } from '../../../lib/contracts';
import { STAGE_LABEL } from '../../../lib/design';
import { plural } from '../../../lib/format';
import { href } from '../../../lib/routes';
import { designRequestHref, followLeaving, type Leave } from './shared';

type Requests = DesignRequestsListResponse['items'];

const BLOCKED = 'The host or someone with Handles design requests can mark it as not needed.';

/** The section's line when it is closed. */
export const designSummary = (need: DesignNeed, requests: Requests) => (requests.length ? plural(requests.length, 'request') : need === 'not_needed' ? 'Not needed' : 'Needs design');

/** Whether the event needs design, and the requests made for it (or the form that makes one). */
export function DesignSection({
  need,
  savedNeed,
  canSkip,
  eventId,
  requests,
  onNeed,
  leave,
}: {
  need: DesignNeed;
  savedNeed: DesignNeed;
  /** Only the host, or someone who handles design requests, can rule design out. */
  canSkip: boolean;
  eventId: string | undefined;
  requests: Requests;
  onNeed: (need: DesignNeed) => void;
  leave: Leave;
}) {
  const blocked = need !== 'not_needed' && !canSkip;
  return (
    <>
      <div class="field" data-design-need>
        <label class="check" title={blocked ? BLOCKED : undefined}>
          <input
            type="checkbox"
            id="ev-design"
            checked={need !== 'not_needed'}
            disabled={blocked}
            aria-describedby="ev-design-hint"
            onChange={(e) => onNeed(e.currentTarget.checked ? (savedNeed === 'not_needed' ? 'needed' : savedNeed) : 'not_needed')}
          />
          <span>Needs design</span>
        </label>
        <p class="field-hint check-sub" id="ev-design-hint">
          {need === 'not_needed'
            ? 'The Design page shows this event as not needing design.'
            : blocked
              ? BLOCKED
              : 'Shown on the Design page until a request is made.'}
        </p>
      </div>
      {requests.length > 0 && (
        <ul class="fold-rows">
          {requests.map((r) => (
            <li class="fold-row" key={r.id}>
              <a href={href.designRequest(r.id)} title={r.title} onClick={followLeaving(leave)}>
                {r.title}
              </a>
              <span class="muted small">{STAGE_LABEL[r.stage]}</span>
            </li>
          ))}
        </ul>
      )}
      {eventId ? (
        <p>
          <a class="btn btn--small" href={designRequestHref(eventId)} onClick={followLeaving(leave)} data-request-design>
            Request design
          </a>
        </p>
      ) : (
        <p class="field-hint">Save the event first. Then you can request a poster or a post for it here.</p>
      )}
    </>
  );
}
