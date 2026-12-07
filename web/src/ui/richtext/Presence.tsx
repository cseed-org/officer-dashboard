/** Who else is in a field: small avatars and "typing…". Used by the editor and the view. */
import { isTyping, type Peer } from '../../lib/live';
import { Avatar } from '../components/people';

function names(ps: Peer[]) {
  const n = ps.map((p) => p.user.name.split(/\s+/)[0] || p.user.name);
  return n.length <= 2 ? n.join(' and ') : `${n.slice(0, 2).join(', ')} and ${n.length - 2} more`;
}

export function PeerBar({ peers, also }: { peers: Peer[]; also?: boolean }) {
  const here = peers.filter((p) => p.editing);
  if (!here.length) return null;
  const typing = here.filter((p) => isTyping(p));
  const verb = typing.length ? (typing.length === 1 ? 'is typing…' : 'are typing…') : here.length === 1 ? 'is editing' : 'are editing';
  const who = typing.length ? typing : here;
  return (
    <div class="rt-peers" data-rt-peers>
      <span class="rt-peer-faces">
        {here.slice(0, 3).map((p) => (
          <Avatar key={p.user.id} name={p.user.name} id={p.user.id} src={p.user.avatarUrl} size="sm" />
        ))}
      </span>
      <span role="status" aria-live="polite">
        {names(who)} {verb}
        {also && <span class="rt-peer-note"> · You are both editing; the later save asks before it overwrites.</span>}
      </span>
    </div>
  );
}
