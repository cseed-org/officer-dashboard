import { useId, useState } from 'preact/hooks';
import type { HostProfile } from '../../../lib/contracts';
import { Avatar } from '../../components/people';
import './hosts.css';

/** Faces shown before "+N": the lead and up to two more hosts. */
const SHOWN = 3;

/**
 * The event's hosts as a row of profile pictures: the lead first with an accent ring, then up
 * to two hosts, then +N. Hover, focus or a tap opens the full list below (photo, name, role,
 * teams, the lead labelled); a tap or click keeps it open until the next one or Escape.
 * needsTeam adds a quiet "Needs a host team" marker (an event a Luma ingest or CSV import made).
 */
export function HostRow({ hosts, needsTeam = false }: { hosts: HostProfile[]; needsTeam?: boolean }) {
  const id = useId();
  const [hover, setHover] = useState(false);
  const [pinned, setPinned] = useState(false);
  const open = pinned || hover;
  const lead = hosts.find((h) => h.lead);
  if (hosts.length === 0) {
    return (
      <p class="host-row host-row--empty" data-host-row>
        <span class="badge badge--off">Lead needed</span>
        {needsTeam && <NeedsTeam />}
      </p>
    );
  }
  const extra = hosts.length - SHOWN;
  const others = hosts.length - (lead ? 1 : 0);
  const summary = lead ? `Led by ${lead.name}${others > 0 ? ` with ${others} more ${others === 1 ? 'host' : 'hosts'}` : ''}` : `${hosts.length} ${hosts.length === 1 ? 'host' : 'hosts'}, lead needed`;
  return (
    <div class={`host-row${open ? ' is-open' : ''}`} data-host-row onMouseEnter={() => setHover(true)} onMouseLeave={() => setHover(false)}>
      <button
        type="button"
        class="host-faces"
        aria-expanded={open}
        aria-controls={`${id}-list`}
        onClick={() => {
          // A tap also counts as hover on touch screens, so closing clears both.
          if (pinned) setHover(false);
          setPinned(!pinned);
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && open) {
            // Close the list only, not the event dialog around it.
            e.preventDefault();
            e.stopPropagation();
            setPinned(false);
            setHover(false);
          }
        }}
        data-host-faces
      >
        {hosts.slice(0, SHOWN).map((h) => (
          <span class={`host-face${h.lead ? ' host-face--lead' : ''}`} key={h.id}>
            <Avatar name={h.name} id={h.id} src={h.avatarUrl} size="md" />
          </span>
        ))}
        {extra > 0 && (
          <span class="host-face host-more" aria-hidden="true">
            +{extra}
          </span>
        )}
        <span class="host-summary">{summary}</span>
      </button>
      {needsTeam && <NeedsTeam />}
      {/* Always rendered so it can grow open; hidden from assistive tech while closed. */}
      <div class="host-list-wrap" aria-hidden={!open}>
        <ul class="host-list" id={`${id}-list`} aria-label="Hosts" inert={!open}>
          {hosts.map((h) => (
            <li class="host-item" key={h.id} data-host-item={h.id}>
              <span class={`host-face${h.lead ? ' host-face--lead' : ''}`}>
                <Avatar name={h.name} id={h.id} src={h.avatarUrl} size="md" />
              </span>
              <span class="host-item-text">
                <span class="host-item-name">
                  {h.name}
                  {h.lead && <span class="host-lead"> · Lead</span>}
                </span>
                <span class="small muted">{[h.title, h.teams.join(', ')].filter(Boolean).join(' · ') || 'Officer'}</span>
              </span>
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}

const NeedsTeam = () => (
  <span class="badge badge--off host-needs-team" data-needs-team>
    Needs a host team
  </span>
);
