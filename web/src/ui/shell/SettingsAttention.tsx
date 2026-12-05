import { useEffect, useRef, useState } from 'preact/hooks';
import { useApi } from '../../lib/api/useApi';
import { advancedAttention, ATTENTION_EVENT, needWords } from '../../lib/advancedAttention';
import { can, useMe } from '../../lib/session';
import { CountBadge } from '../components/CountBadge';

/**
 * The red count on the Settings nav item: what in Settings › Advanced needs attention, for
 * someone with Manage connections (nobody else can act on it, and the server refuses them the
 * status). Settings › Advanced announces a fresher count after it reloads.
 */
export default function SettingsAttention() {
  const me = useMe();
  const user = me.status === 'ready' ? me.user : null;
  const manager = can(user, 'manage_connections');
  const approver = can(user, 'approve_sign_in_changes');
  const status = useApi('setupStatus', {}, null, manager);
  const sync = useApi('accessSyncStatus', {}, null, approver);
  const [announced, setAnnounced] = useState<number | null>(null);
  useEffect(() => {
    const on = (e: Event) => setAnnounced((e as CustomEvent<number>).detail);
    window.addEventListener(ATTENTION_EVENT, on);
    return () => window.removeEventListener(ATTENTION_EVENT, on);
  }, []);
  const count = manager || approver ? announced ?? advancedAttention(status.data, sync.data).items.length : 0;
  // The link's name says both, whether or not its label shows (the icons-only rail hides it).
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    const link = ref.current?.closest('a');
    if (!link) return;
    if (count) link.setAttribute('aria-label', `Settings, ${needWords(count)}`);
    else link.removeAttribute('aria-label');
  }, [count]);
  if (!manager && !approver) return null;
  return <span class="nav-attention" ref={ref} data-nav-attention={count || undefined}><CountBadge count={count} tone="alert" label={needWords(count)} /></span>;
}
