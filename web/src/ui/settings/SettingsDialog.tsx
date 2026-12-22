import '../../styles/settings.css';
import '../../styles/access-sync.css';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { useApi } from '../../lib/api/useApi';
import { CONTRACT_ERROR_EVENT } from '../../lib/api/client';
import { advancedAttention, announceAttention, needWords, stepsWords } from '../../lib/advancedAttention';
import { navigate } from '../../lib/nav';
import { pageOf } from '../../lib/records';
import { can, clearCachedSession, forgetContactDraft, type CurrentUser } from '../../lib/session';
import { onLeaveSettings, type SettingsRequest } from '../../lib/settingsOpen';
import { GROUPS, panelById, PANELS, resolveSettings, searchSettings, visiblePanels, type PanelId, type SettingsHit } from '../../lib/settingsPanels';
import { TEAM_PERMISSIONS } from '../../lib/teamPermissions';
import { unsavedForms } from '../../lib/unsaved';
import { CountBadge } from '../components/CountBadge';
import { Icon } from '../components/Icon';
import { ErrorState } from '../components/states';
import { TimezonePendingNotice } from '../components/TimezonePendingNotice';
import { markGreetingSignedOut } from '../views/home/browserGreeting';
import { BarContext, type SettingsForm, type Step } from './form';
import { onSettingsPage, phone, type BackHold, type SettingsHistory } from './history';
import { lastPanel, saveLastPanel } from './last';
import { SettingsPanelBody } from './panels';
import { PlaceContext, reveal, type PanelPlace } from './place';

type Shown = PanelPlace & { panel: PanelId; missing?: PanelId; focus?: string };

export interface SettingsDialogProps {
  me: CurrentUser;
  /** Bumped by the session when this person's permissions change. */
  epoch: number;
  request: SettingsRequest;
  moves: SettingsHistory;
  /** Filled in here: what Back asks before it is let go. */
  hold: { current: BackHold | null };
  /** `then`: where to go once it is closed. */
  onClose: (then?: () => void) => void;
  onReplayIntro: () => Promise<void>;
}

/** The Settings pop-up: groups and search on the left, one panel on the right; two screens on a phone. */
export function SettingsDialog({ me, epoch, request, moves, hold: backHold, onClose, onReplayIntro }: SettingsDialogProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const searchBox = useRef<HTMLInputElement>(null);
  const save = useRef<HTMLButtonElement>(null);

  const manager = can(me, 'manage_connections');
  const approver = can(me, 'approve_sign_in_changes');
  const status = useApi('setupStatus', {}, epoch, manager);
  const sync = useApi('accessSyncStatus', {}, epoch, approver);
  const calendar = useApi('calendarGet', {}, epoch, manager);
  const [last] = useState(lastPanel);
  // Until the calendar answers, a link to Officer calendars, or having had it open last, is taken at its word.
  const officerCalendars = calendar.data ? calendar.data.calendarModeAvailable : (request.target ?? last) === 'officer-calendars';
  const panels = useMemo(() => visiblePanels(me, { officerCalendars }), [me, officerCalendars]);
  const has = panels.map((p) => p.id);
  const hasRef = useRef(has);
  hasRef.current = has;

  /** Only an address can ask for a panel someone doesn't have; the last one open is just gone. */
  const locate = (r: SettingsRequest): Shown => {
    if (r.target) return { ...resolveSettings(r.target, hasRef.current), create: r.create, focus: r.focus };
    return last && hasRef.current.includes(last) ? { panel: last } : resolveSettings('', hasRef.current);
  };
  const [shown, setShown] = useState<Shown>(() => locate(request));
  const byAddress = useRef(!!request.target);
  /** Which screen a phone shows. The gear opens the list, an address its panel. */
  const { at } = moves;
  /** Remounts the panel: Discard, or new permissions. */
  const [mount, setMount] = useState(0);
  const [q, setQ] = useState('');

  // ---------- Attention ----------
  const attention = advancedAttention(status.data, sync.data);
  const red = attention.items.length;
  const known = manager ? status.status === 'ready' : sync.status === 'ready';
  useEffect(() => {
    if (known) announceAttention(red);
  }, [red, known]);
  const counts = new Map<PanelId, number>();
  for (const item of attention.items) {
    const { panel } = resolveSettings(item.href.slice(1), has);
    counts.set(panel, (counts.get(panel) ?? 0) + 1);
  }

  // ---------- Unsaved changes ----------
  const forms = useRef(new Map<symbol, SettingsForm>());
  /** Something to do before leaving that isn't a form: a secret shown only once. */
  const [step, setStep] = useState<Step | null>(null);
  const stepRef = useRef<Step | null>(null);
  const [bar, setBar] = useState({ open: false, busy: false });
  const [held, setHeld] = useState(0);
  const [saved, setSaved] = useState(false);
  const barApi = useMemo(
    () => ({
      step: (next: Step | null) => {
        stepRef.current = next;
        setStep(next);
        if (!next) setHeld(0);
      },
      set: (key: symbol, form: SettingsForm | null) => {
        // Saved means a save ran and the form came out of it with nothing left to save.
        const ran = !form && forms.current.get(key)?.busy;
        if (form) forms.current.set(key, form);
        else forms.current.delete(key);
        const all = [...forms.current.values()];
        setBar({ open: all.length > 0, busy: all.some((f) => f.busy) });
        if (all.length) return setSaved(false);
        if (!stepRef.current) setHeld(0);
        if (ran) setSaved(true);
      },
    }),
    [],
  );
  /** Typed into a small form that has its own button (a new team's name, a key): said only when leaving. */
  const drafts = () => (body.current ? unsavedForms(body.current) : []);
  const dirty = () => !!stepRef.current || forms.current.size > 0 || drafts().length > 0;
  const showBar = bar.open || held > 0;
  const point = () => setHeld((n) => n + 1);
  /** The panel's own pop-up (Add officer, Create token, a question before removing something). */
  const popup = () => ref.current?.querySelector<HTMLDialogElement>('dialog:modal') ?? null;
  /** The way Escape does: with something typed in it, it asks (Drawer). True when it is gone. */
  const closePopup = (d: HTMLDialogElement) => {
    if (!d.querySelector('dialog:modal') && d.dispatchEvent(new Event('cancel', { cancelable: true }))) d.close();
    return !d.open;
  };
  const hold = () => {
    const over = popup();
    if (over && !closePopup(over)) return;
    moves.toPanel();
    point();
  };
  /** Leave the panel, or point at the bar while something in it isn't saved. */
  const leave = (go: () => void) => (dirty() ? hold() : go());
  const leaveRef = useRef(leave);
  leaveRef.current = leave;
  /** The address of the page underneath, or of the open panel on the Settings page. */
  const under = useRef(location.href);
  const here = () => (onSettingsPage() ? `/settings#${shown.panel}` : under.current);
  backHold.current = {
    popup: () => {
      const over = popup();
      if (!over) return null;
      closePopup(over);
      return here();
    },
    unsaved: () => {
      if (!dirty()) return null;
      point();
      return here();
    },
  };
  useEffect(() => {
    const release = onLeaveSettings((go) => leaveRef.current(() => onClose(go)));
    return () => {
      release();
      backHold.current = null;
    };
  }, []);
  useEffect(() => {
    if (held) save.current?.focus();
  }, [held]);
  const recheck = useRef(() => {});
  useEffect(() => {
    // A draft saved or undone by its own button lets go of the bar.
    const check = () => {
      if (dirty()) return;
      setHeld(0);
      recheck.current();
    };
    const unload = (e: BeforeUnloadEvent) => {
      if (dirty()) e.preventDefault();
    };
    addEventListener('cseed-unsaved', check);
    addEventListener('beforeunload', unload);
    return () => {
      removeEventListener('cseed-unsaved', check);
      removeEventListener('beforeunload', unload);
    };
  }, []);
  useEffect(() => {
    if (!saved) return;
    const t = setTimeout(() => setSaved(false), 2500);
    return () => clearTimeout(t);
  }, [saved]);
  const saveAll = () => {
    if (step) return step.done();
    // The button goes off while it saves. The focus goes first, so a form can still put it on what's wrong.
    title.current?.focus({ preventScroll: true });
    const all = [...[...forms.current.values()].map((f) => f.form()), ...drafts()];
    for (const form of all) form?.requestSubmit();
  };
  // Not from a field already in use: what is typed next would be lost.
  const focusTitle = () => requestAnimationFrame(() => {
    if (!body.current?.contains(document.activeElement)) title.current?.focus({ preventScroll: true });
  });
  const discard = () => {
    forms.current.clear();
    setBar({ open: false, busy: false });
    setHeld(0);
    setShown((s) => ({ panel: s.panel }));
    setMount((n) => n + 1);
    setChanged((c) => c && 'updated');
    focusTitle();
  };

  // ---------- Moving about ----------
  const show = (next: Shown, fromLink = false) => {
    setShown(next);
    byAddress.current = fromLink;
    moves.toPanel();
    setSaved(false);
    saveLastPanel(next.panel);
    if (onSettingsPage() && !fromLink) history.replaceState(history.state, '', `/settings#${next.panel}`);
    if (phone()) focusTitle();
  };
  const go = (panel: PanelId, word?: string) => {
    const same = panel === shown.panel;
    const next = () => show({ panel, word });
    if (same) next();
    else leave(next);
  };
  const close = () => leave(() => onClose());
  const list = () => leave(moves.toList);
  // The back arrow, Escape and the browser's own Back all lead to the list.
  const wasAt = useRef(at);
  useEffect(() => {
    if (wasAt.current === at) return;
    wasAt.current = at;
    if (!phone()) return;
    if (at === 'list') ref.current?.querySelector<HTMLElement>(`.st-list [data-panel="${shown.panel}"]`)?.focus();
    else focusTitle();
  }, [at]);

  // Another request while it is open (a link in a panel, the gear by keyboard).
  const first = useRef(true);
  useEffect(() => {
    if (first.current) {
      first.current = false;
      saveLastPanel(shown.panel);
      return;
    }
    if (!request.target) return;
    const next = locate(request);
    if (next.panel === shown.panel) show(next, true);
    else leave(() => show(next, true));
  }, [request]);

  // New permissions: the list follows; the panel starts again unless something in it isn't saved.
  const [changed, setChanged] = useState<'updated' | 'stale' | null>(null);
  const seen = useRef(epoch);
  useEffect(() => {
    if (seen.current === epoch) return;
    seen.current = epoch;
    if (dirty()) return setChanged('stale');
    setChanged('updated');
    setMount((n) => n + 1);
  }, [epoch]);
  const allowed = has.includes(shown.panel);
  const settled = !manager || calendar.status !== 'loading';
  useEffect(() => {
    if (allowed || !settled || dirty()) return;
    const { missing, ...next } = resolveSettings(byAddress.current ? shown.panel : '', has);
    setShown(byAddress.current ? { ...next, missing } : next);
  }, [allowed, settled, changed, mount]);
  // Saved or undone since the permissions changed: now the panel can start again.
  recheck.current = () => {
    if (changed !== 'stale') return;
    setChanged('updated');
    setMount((n) => n + 1);
  };

  const [contractError, setContractError] = useState<unknown>(null);
  useEffect(() => {
    const failed = (e: Event) => setContractError((e as CustomEvent).detail);
    addEventListener(CONTRACT_ERROR_EVENT, failed);
    return () => removeEventListener(CONTRACT_ERROR_EVENT, failed);
  }, []);

  // ---------- Opening and closing ----------
  const opener = useRef<HTMLElement | null>(null);
  /** Set once it is being taken down, so its own close event isn't read as the person closing it. */
  const gone = useRef(false);
  useLayoutEffect(() => {
    const d = ref.current!;
    const root = document.documentElement;
    opener.current = document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : null;
    d.showModal();
    root.classList.add('has-modal');
    if (request.focus) body.current?.querySelector<HTMLElement>(request.focus)?.focus();
    // An address names a panel, so that is where reading starts; the gear starts on the list.
    else if (request.target || onSettingsPage()) title.current?.focus({ preventScroll: true });
    else d.querySelector<HTMLElement>('.st-list [aria-current]')?.focus({ preventScroll: true });
    return () => {
      gone.current = true;
      if (d.open) d.close();
      root.classList.toggle('has-modal', Array.from(document.querySelectorAll('dialog:modal')).some((x) => x !== d));
      const back = [opener.current, document.querySelector<HTMLElement>('[data-nav="settings"]'), document.querySelector<HTMLElement>('[data-nav-toggle]')];
      back.find((el) => el?.isConnected && el.checkVisibility?.({ visibilityProperty: true }) !== false)?.focus({ preventScroll: true });
    };
  }, []);

  // The panel starts at its top, then goes to the setting that was asked for.
  useLayoutEffect(() => {
    if (body.current) body.current.scrollTop = 0;
  }, [shown.panel, mount]);
  useEffect(() => (body.current ? reveal(body.current, shown) : undefined), [shown, mount]);

  /** Esc, in order: an open menu (it closes itself), the search, on a phone the list, then the pop-up. */
  const escape = () => {
    if (q) {
      setQ('');
      searchBox.current?.focus();
    } else if (phone() && at === 'panel') list();
    else close();
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const target = e.target as HTMLElement;
    if (target.closest('dialog') !== ref.current) return; // a pop-up of the panel's own
    if (e.key === 'Escape' && !e.isComposing) {
      const menu = e.defaultPrevented;
      // Always taken here: the browser lets a second Escape close a dialog without asking.
      e.preventDefault();
      if (!menu) escape();
      return;
    }
    const inSearch = target === searchBox.current;
    const items = Array.from(ref.current!.querySelectorAll<HTMLElement>('.st-list button'));
    const i = items.indexOf(target);
    if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && (i >= 0 || inSearch)) {
      e.preventDefault();
      const step = e.key === 'ArrowDown' ? 1 : -1;
      const n = inSearch ? (step > 0 ? 0 : items.length - 1) : i + step;
      if (n < 0) searchBox.current?.focus();
      else items[Math.min(n, items.length - 1)]?.focus();
    } else if (e.key === 'Enter' && inSearch && q.trim()) {
      e.preventDefault();
      // Sign out is found too, and takes a press of its own.
      if (items[0]?.dataset.panel) items[0].click();
      else items[0]?.focus();
    }
  };
  // With the focus on nothing (the button that had it went off) the keys don't come through the dialog.
  const escapeRef = useRef(escape);
  escapeRef.current = escape;
  useEffect(() => {
    const outside = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.isComposing || e.defaultPrevented) return;
      if (ref.current?.contains(e.target as Node) || document.querySelector('dialog:modal:not([data-settings])')) return;
      e.preventDefault();
      escapeRef.current();
    };
    document.addEventListener('keydown', outside, true);
    return () => document.removeEventListener('keydown', outside, true);
  }, []);
  /** A link to another page leaves Settings; links to Settings itself are SettingsHost's. */
  const onClickCapture = (e: MouseEvent) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const a = (e.target as Element).closest<HTMLAnchorElement>('a[href]');
    if (!a || a.target || a.hasAttribute('download') || e.defaultPrevented) return;
    const url = new URL(a.href);
    if (url.origin !== location.origin) return;
    if (dirty()) {
      e.preventDefault();
      e.stopPropagation();
      hold();
    } else if (pageOf(url.pathname) === pageOf(location.pathname)) {
      e.preventDefault();
      e.stopPropagation();
      onClose(() => navigate(url.pathname + url.search + url.hash));
    }
  };
  const onMouseDown = (e: MouseEvent) => {
    if (e.target !== ref.current) return;
    const r = ref.current!.getBoundingClientRect();
    if (e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom) return;
    // Else the press takes the focus that closing gives back.
    e.preventDefault();
    close();
  };

  // ---------- The list ----------
  const listBox = useRef<HTMLDivElement>(null);
  /** Whether there is more of the list past its edges (settings.css fades it out there). */
  const more = () => {
    const l = listBox.current;
    l?.toggleAttribute('data-more', l.scrollHeight - l.scrollTop - l.clientHeight > 8);
    l?.toggleAttribute('data-above', l.scrollTop > 8);
  };
  useLayoutEffect(more);
  useEffect(() => {
    const size = new ResizeObserver(more);
    size.observe(listBox.current!);
    return () => size.disconnect();
  }, []);
  useLayoutEffect(() => listBox.current?.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest' }), [shown.panel, panels.length]);
  const searching = q.trim() !== '';
  const messages = useApi('discordMessagesGet', {}, null, manager && searching);
  const hits = searching ? searchSettings(panels, q, { discord: messages.data?.messages.map((m) => m.label) }) : [];
  // Sign out is no panel, and people look for it here.
  const signOut = q.trim().length > 2 && ['sign out', 'log out', 'logout', 'signout'].some((w) => w.includes(q.trim().toLowerCase()));
  const found = hits.length + Number(signOut);
  const item = ({ panel, word, label }: Omit<SettingsHit, 'word'> & { word?: string }) => {
    const count = counts.get(panel.id) ?? 0;
    const todo = panel.id === 'install-steps' ? attention.quiet : 0;
    return (
      <li key={panel.id}>
        <button type="button" data-panel={panel.id} aria-current={!searching && panel.id === shown.panel ? 'page' : undefined} onClick={() => go(panel.id, label)}>
          <Icon name={panel.icon} size={16} />
          <span>
            {panel.name}
            {word && word !== panel.name && <small>{word}</small>}
          </span>
          <CountBadge count={count} tone="alert" label={needWords(count)} />
          <CountBadge count={todo} tone="quiet" label={stepsWords(todo)} />
        </button>
      </li>
    );
  };

  const panel = panelById(shown.panel);
  const closeButton = (
    <button type="button" class="icon-btn" aria-label="Close settings" onClick={close}>
      <Icon name="close" size={18} />
    </button>
  );
  return (
    <dialog
      ref={ref}
      class="st"
      data-settings
      data-at={at}
      aria-label="Settings"
      onKeyDown={onKeyDown}
      onClickCapture={onClickCapture}
      onMouseDown={onMouseDown}
      onCancel={(e) => {
        if (e.target !== ref.current) return;
        e.preventDefault();
        escape();
      }}
      onClose={(e) => {
        if (e.target !== ref.current || gone.current) return;
        if (!dirty()) return onClose();
        // The browser closed it by itself (a phone's back gesture can): nothing unsaved goes with it.
        ref.current!.showModal();
        hold();
      }}
    >
      <nav class="st-n" aria-label="Settings">
        <header>
          <h2>Settings</h2>
          {closeButton}
        </header>
        <label class="st-search">
          <span class="visually-hidden">Search settings</span>
          <Icon name="search" size={14} />
          <input ref={searchBox} class="input" type="search" placeholder="Search settings" value={q} autocomplete="off" onInput={(e) => setQ(e.currentTarget.value)} />
        </label>
        <p class="visually-hidden" role="status">
          {searching ? `${found} found` : ''}
        </p>
        {me.isOwner && me.orgSetupRequired && (
          // A phone shows the list alone, so the way back to setup is here too.
          <p class="notice notice--info st-unfinished">
            Organization setup is unfinished. <a href="/org-setup">Return to organization setup</a>
          </p>
        )}
        <div class="st-list" ref={listBox} onScroll={more}>
          {searching ? (
            found ? (
              <ul>
                {hits.map(item)}
                {signOut && (
                  <li>
                    <button type="submit" form="session">
                      <Icon name="out" size={16} />
                      <span>Sign out</span>
                    </button>
                  </li>
                )}
              </ul>
            ) : <p class="st-none">No setting called “{q.trim()}”.</p>
          ) : (
            GROUPS.map(([id, name]) => {
              const own = panels.filter((p) => p.group === id);
              return own.length > 0 && (
                <div key={id}>
                  <h3 id={`st-g-${id}`}>{name}</h3>
                  <ul aria-labelledby={`st-g-${id}`}>{own.map((p) => item({ panel: p }))}</ul>
                </div>
              );
            })
          )}
        </div>
        <form
          class="st-foot"
          id="session"
          method="post"
          action="/auth/logout"
          onSubmit={(e) => {
            if (dirty()) {
              e.preventDefault();
              hold();
              return;
            }
            markGreetingSignedOut(me.id);
            clearCachedSession();
            forgetContactDraft(me.id);
          }}
        >
          <button type="submit" class="st-out" data-sign-out>
            <Icon name="out" size={16} />
            Sign out
          </button>
        </form>
      </nav>
      <section class="st-p" aria-labelledby="st-title" data-settings-panel={shown.panel}>
        <header class="st-h">
          <button type="button" class="icon-btn st-back" aria-label="All settings" onClick={list}>
            <Icon name="chevronLeft" size={18} />
          </button>
          <h2 id="st-title" ref={title} tabIndex={-1}>
            {panel.name}
          </h2>
          {closeButton}
        </header>
        <div class={`st-b${showBar ? ' has-bar' : ''}`} ref={body}>
          <div class="st-col">
            <TimezonePendingNotice />
            {me.isOwner && me.orgSetupRequired && (
              <p class="notice notice--info" role="status" data-org-setup-unfinished>
                Organization setup is unfinished. <a href="/org-setup">Return to organization setup</a>
              </p>
            )}
            {changed && (
              <div class="notice notice--info permissions-notice" role="status" data-permissions-changed>
                <span>{changed === 'stale' ? 'Your permissions changed. Save or discard your edits to see what you can do now.' : 'Your permissions changed. Settings now shows what you can use.'}</span>
                <button type="button" class="btn btn--text btn--small" onClick={() => setChanged(null)}>Dismiss</button>
              </div>
            )}
            {shown.missing && (
              <p class="notice" role="status" data-settings-missing={shown.missing}>
                {missingText(shown.missing, me)}
              </p>
            )}
            {panel.about && <p class="st-about">{panel.about}</p>}
            {contractError ? (
              <ErrorState error={contractError} onRetry={() => location.reload()} />
            ) : (
              <BarContext.Provider value={barApi}>
                <PlaceContext.Provider value={shown}>
                  <SettingsPanelBody key={`${shown.panel}-${mount}`} id={shown.panel} me={me} status={status} sync={sync} attention={attention} onReplayIntro={onReplayIntro} onLeave={(go) => leave(() => onClose(go))} />
                </PlaceContext.Provider>
              </BarContext.Provider>
            )}
          </div>
        </div>
        {showBar && (
          <div class="st-save" key={held} role="status" data-settings-bar data-held={held ? '' : undefined}>
            <span>{step ? step.say : held ? 'Save or discard these first' : 'You have unsaved changes'}</span>
            {!step && <button type="button" class="btn" disabled={bar.busy} onClick={discard}>Discard</button>}
            <button type="button" class="btn btn--primary" ref={save} disabled={bar.busy} onClick={saveAll}>{step ? step.button : bar.busy ? 'Saving…' : 'Save'}</button>
          </div>
        )}
        {saved && !showBar && (
          <p class="st-saved" role="status" data-settings-saved>
            <Icon name="check" size={16} /> Saved
          </p>
        )}
      </section>
    </dialog>
  );
}

function missingText(id: PanelId, me: CurrentUser): string {
  const panel = PANELS.find((p) => p.id === id)!;
  if (!panel.needs || panel.needs.some((p) => can(me, p))) return `${panel.name} isn’t available right now.`;
  const names = panel.needs.map((p) => TEAM_PERMISSIONS[p][0]);
  return `${panel.name} needs the ${names.length > 1 ? `${names.slice(0, -1).join(', ')} or ${names.at(-1)}` : names[0]} permission.`;
}
