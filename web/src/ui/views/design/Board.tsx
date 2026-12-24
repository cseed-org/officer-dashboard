import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import type { CurrentUser, DesignRequestItem, DesignRequestsListResponse, DesignStage } from '../../../lib/contracts';
import { DESIGN_LANES, LANE_LABEL, laneItems, laneOf, laneRefusal, laneTarget, needsApproval, type DesignLane } from '../../../lib/design';
import { firstName, plural } from '../../../lib/format';
import { href } from '../../../lib/routes';
import { Confetti } from '../../components/Confetti';
import { Icon } from '../../components/Icon';
import { useNarrow } from '../../components/calendar/AnchoredCard';
import { tabKeys } from '../../components/kit';
import { useFlip } from '../../components/motion';
import { RowMenu, type MenuItem } from '../../components/people';
import { DesignerMark, Due, eventDay, High, requestLink, trouble, TypeChip } from './parts';

export type Menu = (i: DesignRequestItem, d: DesignRequestsListResponse) => MenuItem[];
export type Viewer = { id: string; isDesigner: boolean; isWorker: boolean; isLeadership: boolean };

/** Delivered work shown in Done before "Show all". */
const DONE_SHOWN = 6;

/**
 * One request card, three lines: type, title and menu; what it is for and who asked; the due
 * date, urgency, stage, comments and designer. A fourth line only when the event got in the way.
 */
function CardBody({ item, meId, menu, grip, onOpen }: { item: DesignRequestItem; meId: string; menu: MenuItem[]; grip?: ComponentChildren; onOpen: (id: string) => void }) {
  const wrong = trouble(item);
  return (
    <>
      <div class="kanban-card-top">
        <TypeChip type={item.type} />
        <p class="kanban-card-title" title={item.title}>
          <a {...requestLink(item.id, onOpen)} draggable={false}>
            {item.title}
          </a>
        </p>
        {grip}
        <RowMenu label={`Actions for ${item.title}`} items={menu} floating />
      </div>
      <p class="kanban-event">
        {item.event ? (
          <>
            <a href={href.event(item.event.id)} draggable={false}>
              {item.event.name}
            </a>
            , {eventDay(item.event)}{' '}
          </>
        ) : (
          item.program && `${item.program} `
        )}
        <span class="kanban-from">from {firstName(item.requester.name)}</span>
      </p>
      <div class="kanban-card-foot">
        <span class="kanban-card-meta">
          <Due item={item} />
          {item.urgency === 'high' && item.stage !== 'delivered' && <High />}
          {needsApproval(item) && (
            <span class="approval-chip" title="Needs approval: the design team hasn't accepted it yet">
              New<span class="visually-hidden">, needs approval</span>
            </span>
          )}
        </span>
        {item.commentCount > 0 && (
          <span class="kanban-comments" title={plural(item.commentCount, 'comment')}>
            <Icon name="message" size={14} />
            <span aria-hidden="true">{item.commentCount}</span>
            <span class="visually-hidden">{plural(item.commentCount, 'comment')}</span>
          </span>
        )}
        <DesignerMark item={item} meId={meId} />
      </div>
      {wrong && (
        <p class="kanban-trouble" data-event-trouble>
          {wrong}
        </p>
      )}
    </>
  );
}

/** Four lanes; phones show one at a time behind a switch that stays in view. */
export function Board({
  pending,
  data,
  items: all,
  me,
  viewer,
  menu,
  onMove,
  lane: shownLane,
  onLane,
  scope,
  filtered,
  party,
  onOpen,
}: {
  pending: boolean;
  data: DesignRequestsListResponse;
  items: DesignRequestItem[];
  me: CurrentUser;
  viewer: Viewer;
  menu: Menu;
  onMove: (i: DesignRequestItem, to: DesignStage) => Promise<void>;
  lane: DesignLane;
  onLane: (l: DesignLane) => void;
  scope: string;
  filtered: boolean;
  party: number;
  onOpen: (id: string) => void;
}) {
  const phone = useNarrow();
  const [dragging, setDragging] = useState<string | null>(null);
  const [over, setOver] = useState<DesignLane | null>(null);
  const [allDone, setAllDone] = useState(false);
  const deliveredCount = data.items.filter((i) => i.stage === 'delivered').length;
  useEffect(() => {
    if (deliveredCount > DONE_SHOWN) setAllDone(true);
  }, [deliveredCount]);
  const [announcement, setAnnouncement] = useState('');
  const dragged = useRef<DesignRequestItem | null>(null);
  const root = useRef<HTMLDivElement>(null);
  // Cards glide to their new lane after a move (FLIP; off under reduced motion).
  useFlip(root, scope, { skip: (id) => id === dragging, revision: all.map((i) => i.id + i.stage).join() });

  const allowed = (l: DesignLane) => (dragged.current ? laneTarget(dragged.current, l, viewer) !== null : false);
  const lanesFor = (item: DesignRequestItem) => DESIGN_LANES.filter((l) => laneTarget(item, l, viewer) !== null);
  const reset = () => {
    dragged.current = null;
    setDragging(null);
    setOver(null);
  };
  const drop = (item: DesignRequestItem, l: DesignLane | null) => {
    const to = l ? laneTarget(item, l, viewer) : null;
    reset();
    if (to) {
      if (l) onLane(l);
      void onMove(item, to);
    } else setAnnouncement('Move cancelled.');
  };
  const pick = (item: DesignRequestItem) => {
    dragged.current = item;
    setDragging(item.id);
    setOver(null);
  };
  const laneAt = (x: number, y: number) => {
    const el = document.elementFromPoint(x, y)?.closest<HTMLElement>('[data-lane]');
    return el && root.current?.contains(el) ? (el.dataset.lane as DesignLane) : null;
  };

  const count = (l: DesignLane) => (l === 'done' && !filtered ? data.deliveredTotal : all.filter((i) => laneOf(i.stage) === l).length);
  const countText = (l: DesignLane) => `${count(l)}${l === 'done' && filtered && data.deliveredNextCursor ? '+' : ''}`;
  // While dragging: allowed lanes are outlined, refused lanes fade; the card's own lane stays as it is.
  const laneClass = (l: DesignLane) => {
    const from = dragged.current && laneOf(dragged.current.stage);
    if (!dragging || from === l) return '';
    return `${allowed(l) ? ' is-target' : ' is-unavailable'}${over === l && allowed(l) ? ' is-over' : ''}`;
  };

  const card = (item: DesignRequestItem) => {
    const movable = viewer.isWorker && lanesFor(item).length > 0;
    // Touch has no native drag, so the handle moves the card there; with a mouse the whole card does too.
    const grip = movable ? (
      <button
        type="button"
        class="design-drag-handle"
        disabled={pending}
        tabIndex={-1}
        aria-label={`Drag ${item.title}`}
        title="Drag to another lane"
        style={{ touchAction: 'none' }}
        onPointerDown={(e) => {
          if (e.button !== 0) return;
          e.currentTarget.setPointerCapture(e.pointerId);
          pick(item);
        }}
        onPointerMove={(e) => {
          if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
          const l = laneAt(e.clientX, e.clientY);
          setOver(l && laneTarget(item, l, viewer) ? l : null);
        }}
        onPointerUp={(e) => {
          if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
          e.currentTarget.releasePointerCapture(e.pointerId);
          drop(item, laneAt(e.clientX, e.clientY));
        }}
        onPointerCancel={reset}
      >
        <Icon name="grip" size={14} />
      </button>
    ) : undefined;
    return (
      <li
        class={`kanban-card${dragging === item.id ? ' is-dragging' : ''}`}
        key={item.id}
        data-request={item.id}
        data-flip={item.id}
        tabIndex={movable ? 0 : undefined}
        aria-label={movable ? `${item.title}, ${LANE_LABEL[laneOf(item.stage)]}` : undefined}
        aria-describedby={movable ? 'design-drag-help' : undefined}
        data-movable={movable}
        draggable={movable && !pending}
        onClick={(e) => {
          if ((e.target as Element).closest('a, button') || e.defaultPrevented || getSelection()?.toString()) return;
          onOpen(item.id);
        }}
        onKeyDown={(e) => {
          if (e.target !== e.currentTarget) return;
          if (e.key === 'Enter' && !dragging) {
            e.preventDefault();
            onOpen(item.id);
            return;
          }
          if (!movable || pending) return;
          const targets = lanesFor(item);
          if (e.key === 'Escape' && dragging === item.id) {
            e.preventDefault();
            reset();
            setAnnouncement('Move cancelled.');
          } else if (e.key === ' ') {
            e.preventDefault();
            if (dragging === item.id) drop(item, over);
            else {
              pick(item);
              setAnnouncement(`${item.title} picked up. Arrow keys choose a lane: ${targets.map((l) => LANE_LABEL[l]).join(', ')}. Space drops, Escape cancels.`);
            }
          } else if (dragging === item.id && ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(e.key)) {
            e.preventDefault();
            const delta = e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 1;
            const index = over ? targets.indexOf(over) : delta > 0 ? -1 : 0;
            const next = targets[(index + delta + targets.length) % targets.length]!;
            setOver(next);
            setAnnouncement(`${LANE_LABEL[next]}. Space to drop.`);
            document.getElementById(`lane-${next}`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
          }
        }}
        onDragStart={(e) => {
          if (!movable || pending || dragged.current) {
            e.preventDefault();
            return;
          }
          if (e.dataTransfer) {
            e.dataTransfer.effectAllowed = 'move';
            e.dataTransfer.setData('text/plain', item.id);
          }
          pick(item);
        }}
        onDragEnd={reset}
      >
        <CardBody item={item} meId={me.id} menu={menu(item, data)} grip={grip} onOpen={onOpen} />
      </li>
    );
  };

  return (
    <div class="board" ref={root} role="region" aria-label="Design request board" aria-busy={pending} data-board data-dragging={dragging ? 'true' : undefined}>
      <p class="visually-hidden" id="design-drag-help">
        Enter opens the request. Space picks the card up, arrow keys choose a lane, Space drops it, Escape cancels.
      </p>
      <p class="visually-hidden" role="status">
        {announcement}
      </p>
      {/* Phones: one lane at a time. The tabs are drop targets too, for the drag handle. */}
      <div class="board-tabs" role="tablist" aria-label="Lanes">
        {DESIGN_LANES.map((l) => (
          <button
            type="button"
            role="tab"
            class={`board-tab${laneClass(l)}`}
            key={l}
            data-lane={l}
            data-drop-allowed={dragging ? String(allowed(l)) : undefined}
            id={`lane-tab-${l}`}
            aria-selected={shownLane === l}
            tabIndex={shownLane === l ? 0 : -1}
            onKeyDown={tabKeys(DESIGN_LANES, shownLane, onLane)}
            aria-controls={`lane-panel-${l}`}
            onClick={() => onLane(l)}
          >
            {LANE_LABEL[l]} <span class="board-tab-n">{countText(l)}</span>
            {l === 'done' && party > 0 && <Confetti />}
          </button>
        ))}
      </div>
      <div class="board-lanes">
        {DESIGN_LANES.map((l) => {
          const items = laneItems(all, l);
          const canDrop = dragging !== null && allowed(l);
          return (
            <section
              class={`lane${laneClass(l)}`}
              data-lane={l}
              data-active={shownLane === l ? 'true' : undefined}
              data-drop-allowed={dragging ? String(canDrop) : undefined}
              id={`lane-panel-${l}`}
              key={l}
              role={phone ? 'tabpanel' : undefined}
              aria-labelledby={phone ? `lane-tab-${l}` : `lane-${l}`}
              onDragOver={(e) => {
                if (!canDrop) return;
                e.preventDefault();
                if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
                if (over !== l) setOver(l);
              }}
              onDragLeave={(e) => {
                if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node | null)) setOver((o) => (o === l ? null : o));
              }}
              onDrop={(e) => {
                e.preventDefault();
                const it = dragged.current;
                if (it) drop(it, canDrop ? l : null);
              }}
            >
              <header class="lane-head">
                <span class="lane-dot" aria-hidden="true" />
                <h2 class="lane-name" id={`lane-${l}`}>
                  {LANE_LABEL[l]}
                </h2>
                <span class="lane-count">
                  {countText(l)}
                  <span class="visually-hidden"> {count(l) === 1 ? 'request' : 'requests'}</span>
                </span>
                {l === 'done' && party > 0 && <Confetti />}
              </header>
              {dragging && !canDrop && dragged.current && laneOf(dragged.current.stage) !== l && <p class="lane-refusal">{laneRefusal(l, viewer)}</p>}
              {items.length > 0 ? (
                <ul class="kanban-list" aria-label={l === 'done' ? 'Delivered work' : undefined}>
                  {(l === 'done' && !allDone ? items.slice(0, DONE_SHOWN) : items).map(card)}
                </ul>
              ) : (
                <p class="lane-empty">{filtered ? (l === 'done' && data.deliveredNextCursor ? 'No matches in the work loaded so far' : 'No matches') : l === 'done' ? 'Nothing delivered yet' : l === 'review' ? 'Nothing waiting for review' : 'Nothing here'}</p>
              )}
              {l === 'done' && items.length > DONE_SHOWN && (
                <button type="button" class="linkish lane-more" onClick={() => setAllDone((v) => !v)}>
                  {allDone ? 'Show fewer' : `Show all ${items.length}`}
                </button>
              )}
            </section>
          );
        })}
      </div>
    </div>
  );
}
