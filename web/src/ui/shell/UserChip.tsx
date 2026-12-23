import { useMe } from '../../lib/session';
import { watchSystemTheme } from '../../lib/prefs';
import { useEffect } from 'preact/hooks';
import { Avatar } from '../components/people';

/** Sidebar footer: who is signed in, opening their profile in Settings. */
export default function UserChip() {
  const me = useMe();
  useEffect(() => watchSystemTheme(), []);
  if (me.status !== 'ready')
    return (
      <span class="user-chip user-chip--loading" aria-hidden="true">
        <span class="avatar" />
      </span>
    );
  const u = me.user;
  return (
    <a class="user-chip" href="/settings#profile" data-user-chip={u.isOwner ? 'owner' : 'officer'}>
      <Avatar name={u.name} id={u.id} src={u.avatarUrl} size="rail" />
      <span class="user-chip-text">
        <span class="user-chip-name">{u.name}</span>
        <span class="user-chip-role">{u.isOwner ? 'Owner' : 'Officer'}</span>
      </span>
    </a>
  );
}
