import { h } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { useMe } from '../../lib/session';
import { OPEN_SETTINGS, openSettings, settingsRequest, takeSettingsRequest, type SettingsRequest } from '../../lib/settingsOpen';
import type { HelloMedia } from '../onboarding/WelcomeIntro';

type Dialog = typeof import('../settings/SettingsDialog').SettingsDialog;
type Replay = typeof import('../onboarding/ReplayIntro').ReplayIntro;

const loadDialog = () => import('../settings/SettingsDialog').then((m) => m.SettingsDialog);
const onSettingsPage = () => location.pathname.replace(/\/+$/, '') === '/settings';

/**
 * Opens the Settings pop-up over whatever page is showing: from the gear, the profile name, any
 * link to `/settings…`, Ctrl/Cmd + comma and the command palette. One per page (AppLayout), kept
 * out of the side menu so a closed menu doesn't hide it. The pop-up's own code loads when it is
 * first asked for. On `/settings` itself it opens at once, at the part the address names.
 */
export default function SettingsHost({ helloMedia }: { helloMedia?: HelloMedia }) {
  const me = useMe();
  const [request, setRequest] = useState<SettingsRequest | null>(null);
  const [Dialog, setDialog] = useState<{ view: Dialog } | null>(null);
  const [failed, setFailed] = useState(false);
  const [intro, setIntro] = useState<{ view: Replay } | null>(null);
  const opened = useRef(false);
  opened.current = !!request;

  useEffect(() => {
    const open = (r: SettingsRequest) => {
      // Asked for again with nothing new (the shortcut, while it is open): it stays where it is.
      if (opened.current && !r.target) return;
      if (onSettingsPage() && r.target && location.hash.slice(1) !== r.target) history.replaceState(history.state, '', `/settings#${r.target}`);
      setRequest(r);
      setFailed(false);
      loadDialog().then((view) => setDialog({ view }), () => setFailed(true));
    };
    const asked = () => {
      const r = takeSettingsRequest();
      if (r) open(r);
    };
    const onClick = (e: MouseEvent) => {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      const a = (e.target as Element | null)?.closest?.<HTMLAnchorElement>('a[href]');
      if (!a || a.target || a.hasAttribute('download')) return;
      const raw = a.getAttribute('href')!;
      // Inside the pop-up `#drive` names a part of Settings, whatever page is behind it.
      const r = a.closest('[data-settings]') && raw.startsWith('#') ? { target: raw.slice(1) } : settingsRequest(a.href);
      if (!r) return;
      e.preventDefault();
      open(r);
    };
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || e.key !== ',' || e.isComposing) return;
      // Over another pop-up it waits its turn: that one may hold something half-written.
      if (document.querySelector('dialog:modal:not([data-settings])')) return;
      e.preventDefault();
      open({});
    };
    // The code for it, fetched as soon as someone reaches for the gear.
    const near = (e: Event) => (e.target as Element | null)?.closest?.('[data-nav="settings"], .user-chip') && void loadDialog().catch(() => {});
    const here = () => onSettingsPage() && open(settingsRequest(location.href) ?? {});
    addEventListener(OPEN_SETTINGS, asked);
    addEventListener('hashchange', here);
    document.addEventListener('click', onClick, true);
    document.addEventListener('keydown', onKey);
    document.addEventListener('pointerover', near, { passive: true });
    document.addEventListener('focusin', near);
    asked();
    if (!opened.current) here();
    return () => {
      removeEventListener(OPEN_SETTINGS, asked);
      removeEventListener('hashchange', here);
      document.removeEventListener('click', onClick, true);
      document.removeEventListener('keydown', onKey);
      document.removeEventListener('pointerover', near);
      document.removeEventListener('focusin', near);
    };
  }, []);

  const close = () => {
    setRequest(null);
    if (onSettingsPage()) history.replaceState(history.state, '', '/settings');
  };
  // The intro plays over the page, not over the pop-up; afterwards the pop-up comes back.
  const replay = () =>
    import('../onboarding/ReplayIntro').then((m) => {
      setRequest(null);
      setIntro({ view: m.ReplayIntro });
    });
  const replayed = () => {
    setIntro(null);
    openSettings({ target: 'tour', focus: '[data-replay-intro]' });
  };

  if (intro) return h(intro.view, { media: helloMedia, onClose: replayed });
  if (!request) return null;
  if (failed || me.status === 'error')
    return (
      <p class="notice notice--negative settings-failed" role="alert">
        Settings couldn’t load. Check your connection and{' '}
        <button type="button" class="linkish" onClick={() => location.assign(`/settings${request.target ? `#${request.target}` : ''}`)}>
          try again
        </button>
        .
      </p>
    );
  if (!Dialog || me.status !== 'ready') return null;
  return h(Dialog.view, { me: me.user, epoch: me.epoch, request, onClose: close, onReplayIntro: replay });
}
