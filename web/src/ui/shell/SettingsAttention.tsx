import { useEffect, useRef, useState } from 'preact/hooks';
import { useApi } from '../../lib/api/useApi';
import { advancedAttention, ATTENTION_EVENT, needWords } from '../../lib/advancedAttention';
import { can, useMe } from '../../lib/session';

/**
 * The red dot on the gear: something in Settings needs attention, for someone who can act on it
 * (Manage connections, or Approve sign-in changes for the sign-in list; the server refuses anyone
 * else the status). The pop-up's list shows how many and where, and announces a fresher count.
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
  // The dot is only a colour; the gear's name says it.
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    ref.current?.closest('a')?.setAttribute('aria-label', count ? `Settings, ${needWords(count)}` : 'Settings');
  }, [count]);
  if (!manager && !approver) return null;
  return <span class="nav-attention" ref={ref} data-nav-attention={count || undefined} aria-hidden="true" />;
}
