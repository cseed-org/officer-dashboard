import { memo } from 'preact/compat';
import { useCallback, useMemo, useRef } from 'preact/hooks';
import type { EventsListItem } from '../../../lib/contracts';
import { effectiveTimezone, zoneName } from '../../../lib/timezone';
import { NotReadyBox, WrapUpBox } from './EventSideBoxes';
import { EventTimeline } from './EventTimeline';
import { type EventGroups, notReady } from './groups';
import { PastEvents } from './PastEvents';
import './event-list.css';
import { GROUP_HEADING } from './useEventChanges';
import type { useOpenGroups } from './useOpenGroups';

interface ListProps {
  groups: EventGroups;
  now: number;
  folds: ReturnType<typeof useOpenGroups>;
  searching: boolean;
  saving: string[];
  onNoGuestList: (e: EventsListItem) => void;
}

/**
 * The events in their groups (groups.ts). The page renders at each letter typed in the search and each
 * panel opened; years of rows are only gone through when something they show has changed.
 */
export function EventList(props: ListProps) {
  const { folds, onNoGuestList, ...shown } = props;
  // Both are new at each render of the page, so the rows get ones that stay and call the latest.
  const latest = useRef({ folds, onNoGuestList });
  latest.current = { folds, onNoGuestList };
  const completed = folds.isOpen('completed');
  const cancelled = folds.isOpen('cancelled');
  const steady = useMemo<ListProps['folds']>(
    () => ({ isOpen: (group) => (group === 'completed' ? completed : cancelled), toggle: (group) => latest.current.folds.toggle(group) }),
    [completed, cancelled],
  );
  const noGuestList = useCallback((e: EventsListItem) => latest.current.onNoGuestList(e), []);
  return <Groups {...shown} folds={steady} onNoGuestList={noGuestList} />;
}

const Groups = memo(function Groups({ groups, now, folds, searching, saving, onNoGuestList }: ListProps) {
  const { upcoming, wrapUp } = groups;
  const unready = upcoming.filter(notReady);
  return (
    <div id="view-list" class="ev-list" data-state="ready">
      <div class={`ev-split${wrapUp.length || unready.length ? ' has-boxes' : ''}`}>
        {(upcoming.length > 0 || !searching) && (
          <section class="ev-ahead" aria-labelledby={GROUP_HEADING.upcoming}>
            <h2 class="visually-hidden" id={GROUP_HEADING.upcoming} tabIndex={-1}>
              Upcoming, {upcoming.length}
            </h2>
            {upcoming.length ? <EventTimeline events={upcoming} now={now} searching={searching} /> : <p class="muted ev-none">No upcoming events.</p>}
          </section>
        )}
        {(wrapUp.length > 0 || unready.length > 0) && (
          <div class="ev-boxes">
            {wrapUp.length > 0 && <WrapUpBox items={wrapUp} all={searching} saving={saving} onNoGuestList={onNoGuestList} />}
            {unready.length > 0 && <NotReadyBox items={unready} all={searching} />}
          </div>
        )}
      </div>
      <PastEvents groups={groups} folds={folds} searching={searching} />
      <p class="list-foot ev-foot">Times in {zoneName(effectiveTimezone())}</p>
    </div>
  );
});
