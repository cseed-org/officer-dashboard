/**
 * The browser's history while the Settings pop-up is open. Opening it adds one entry for the same
 * address, so Back closes it; on a phone the panel is a second entry over the list, so Back goes
 * from panel to list to closed. A pop-up open inside it comes first: Back closes that one, or asks
 * in it, and Settings stays where it is. Closing Settings any other way steps back over its
 * entries, so none is left. An entry says what it is in its state: Forward, a reload or coming
 * back from another page finds Settings open again.
 *
 * On `/settings` itself opening adds nothing: there Back goes to where the person came from.
 */
import { useEffect, useRef, useState } from 'preact/hooks';
import { MOVING, navigate } from '../../lib/nav';

const MARK = 'cseedSettings';
export type Screen = 'list' | 'panel';
/** `up`: how many entries Settings has in the history, this one included. `under`: the address of the one below it. */
interface Entry { screen: Screen; up: number; under: string }

const read = (): Entry | null => (history.state as Record<string, Entry> | null)?.[MARK] ?? null;
const mark = (entry: Entry) => ({ ...(history.state ?? {}), [MARK]: entry });
export const phone = () => matchMedia('(max-width: 767px)').matches;
/** On the Settings page itself the address follows the open panel; over any other page it is that page's. */
export const onSettingsPage = () => location.pathname.replace(/\/+$/, '') === '/settings';
/** Dobby's panel is a frame, which only the page at `/settings` may hold (its CSP): anywhere else that page has to be loaded. */
export const needsPage = (panel?: string) => panel === 'dobby' && !onSettingsPage();

export interface SettingsHistory {
  /** Which screen a phone shows. */
  at: Screen;
  opened: (screen: Screen) => void;
  /** `then` runs once its entries are gone. On `/settings`, where nothing is left to see, that is Home unless `then` goes elsewhere. */
  closed: (then?: () => void) => void;
  toPanel: () => void;
  toList: () => void;
  /** The address is where Back led, not one somebody asked for. */
  ledTo: (url: string) => boolean;
}

/** What the open Settings does with Back before it is let go. Each returns the address to stay at, or null. */
export interface BackHold {
  /** A pop-up is open inside Settings: close it, or let it ask. */
  popup: () => string | null;
  /** Something isn't saved: say so. */
  unsaved: () => string | null;
}

interface Asks {
  isOpen: () => boolean;
  popup: BackHold['popup'];
  hold: BackHold['unsaved'];
  /** The history moved to an entry where Settings is open, or to one where it isn't. */
  onMove: (open: boolean) => void;
}

export function useSettingsHistory(asks: Asks): SettingsHistory {
  const [at, setAt] = useState<Screen>('list');
  const entry = useRef<Entry | null>(null);
  const ask = useRef(asks);
  ask.current = asks;

  // Our own steps back finish later: what comes after them waits its turn.
  const waiting = useRef<(() => void)[] | null>(null);
  const when = (go: () => void) => (waiting.current ? waiting.current.push(go) : go());
  const back = (n: number, then: () => void) => {
    waiting.current = [then];
    history.go(-n);
  };
  const push = (screen: Screen) => {
    entry.current = { screen, up: (entry.current?.up ?? 0) + 1, under: location.href };
    history.pushState(mark(entry.current), '', location.href);
  };
  /** An address Back led to whose `hashchange` is not a request for another panel. */
  const led = useRef<string | null>(null);

  /** A new address typed on the Settings page, not Back: SettingsHost opens the panel it names. */
  const typed = () => !read() && (!entry.current || (onSettingsPage() && location.href !== entry.current.under));
  /** Back has left: put Settings' entry back over the one it led to. */
  const stay = (here: string) => {
    const now = read();
    const screen = now || onSettingsPage() ? 'panel' : 'list';
    // Gone back past the page underneath too: that gets its own entry again first.
    if (!now && !onSettingsPage() && location.href !== here) navigate(here);
    const under = location.href;
    navigate(here);
    entry.current = { screen, up: (now?.up ?? 0) + 1, under };
    history.replaceState(mark(entry.current), '', location.href);
  };

  useEffect(() => {
    // Ahead of the pop-up's own hold on the history (lib/nav.ts), which knows its form's address
    // but not Settings' entries.
    const onPopFirst = (e: Event) => {
      if (waiting.current || !ask.current.isOpen() || typed()) return;
      const here = ask.current.popup();
      if (!here) return;
      e.preventDefault();
      stay(here);
      led.current = location.href;
    };
    const onPop = () => {
      const was = entry.current;
      const now = read();
      led.current = null;
      if (waiting.current) {
        const next = waiting.current;
        waiting.current = null;
        entry.current = now;
        led.current = location.href;
        next.forEach(when);
        return;
      }
      if (!ask.current.isOpen()) {
        entry.current = now;
        if (now) setAt(now.screen);
        if (now || was) ask.current.onMove(!!now);
        return;
      }
      if (typed()) {
        entry.current = null;
        return;
      }
      const here = ask.current.hold();
      if (here) return stay(here);
      entry.current = now;
      // Back to a panel opened by its address shows that panel; back to the list must not open one.
      led.current = now?.screen === 'panel' ? null : location.href;
      if (now) setAt(now.screen);
      else if (onSettingsPage()) setAt('list');
      else ask.current.onMove(false);
    };
    entry.current = read();
    // A reload, or coming back from another page: Settings was open here.
    if (entry.current && !onSettingsPage()) {
      setAt(entry.current.screen);
      ask.current.onMove(true);
    }
    addEventListener(MOVING, onPopFirst);
    addEventListener('popstate', onPop);
    return () => {
      removeEventListener(MOVING, onPopFirst);
      removeEventListener('popstate', onPop);
    };
  }, []);

  return {
    at,
    opened: (screen) => {
      setAt(screen);
      when(() => {
        // Already there: a reload, Forward, or the pop-up coming back after the intro.
        if (entry.current || onSettingsPage()) return;
        push('list');
        if (screen === 'panel' && phone()) push('panel');
      });
    },
    closed: (then) =>
      when(() => {
        const up = entry.current?.up;
        entry.current = null;
        const after = then ?? (onSettingsPage() ? () => location.replace('/') : () => {});
        if (up) back(up, after);
        else after();
      }),
    toPanel: () => {
      setAt('panel');
      when(() => {
        if (phone() && entry.current?.screen !== 'panel' && (entry.current || onSettingsPage())) push('panel');
      });
    },
    toList: () => {
      setAt('list');
      when(() => {
        if (entry.current?.screen === 'panel') back(1, () => {});
      });
    },
    ledTo: (url) => led.current === url,
  };
}
