import { h } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import { can, useMe } from '../../lib/session';
import { timezoneSnapshot } from '../../lib/timezone';
import { calm } from './calm';
import { endedUnsaved, nextStop, runHere, saveRun, setEndedUnsaved, stopsOf, type TourRun } from './run';
import { onHome, TOUR_EVENT } from './startTour';
import { TOUR_STOPS } from './steps';
import { findTarget } from './target';

type View = typeof import('./Tour').default;
const loadTour = () => import('./Tour').then((m) => m.default);

const CHECK_MS = 300;
/** How long a stop's control, or the next page, may take before the tour passes it over. */
const PATIENCE_MS = 8000;
/** How long a later stop waits for something in its way, before it shows over it. */
const HOLD_MS = 4000;

/**
 * Runs the dashboard tour (steps.ts), one per page (AppLayout). It starts by itself on Home, once
 * for each officer and tour version, and again from Settings or `/?tutorial=1`; on the pages
 * between it picks up where it was. It waits for `calm()` before it covers anything. The tour's
 * own code loads only when there is one to show.
 */
export default function TourHost() {
  const me = useMe();
  const user = me.status === 'ready' ? me.user : null;
  const [run, setRun] = useState<TourRun | null>(null);
  const [view, setView] = useState<{ Tour: View } | null>(null);
  const [moving, setMoving] = useState(false);
  const [unsaved, setUnsaved] = useState(false);
  /** Counts each start, move and end, so a page check that answers late does nothing. */
  const turn = useRef(0);
  const waiting = useRef(0);

  /** Show this stop; unless `sure`, only once nothing is in the way. */
  const open = (next: TourRun, sure = false) => {
    const mine = ++turn.current;
    loadTour().then(
      (Tour) => {
        if (mine !== turn.current) return;
        // The first stop waits as long as it takes. A tour under way shows its stop in the end: that
        // loses nothing typed, and the tour never stops without a word.
        if (!sure && !calm()) return whenCalm(() => true, () => open(next, next.at > 0), next.at > 0 ? HOLD_MS : Infinity);
        setView({ Tour });
        setMoving(false);
        setRun(next);
      },
      () => mine === turn.current && saveRun(null), // nothing to show it with: Home offers it again
    );
  };

  /** Wait until nothing is in the way and `ready`, twice in a row, or for `limit` ms in view, then go on. */
  const whenCalm = (ready: () => boolean, then: () => void, limit = Infinity) => {
    clearInterval(waiting.current);
    let before = false;
    let waited = 0;
    waiting.current = window.setInterval(() => {
      const now = calm() && ready();
      if (!document.hidden) waited += CHECK_MS;
      if ((now && before) || waited >= limit) {
        clearInterval(waiting.current);
        then();
      }
      before = now;
    }, CHECK_MS);
  };

  const begin = (id: string, forced: boolean) => {
    const first: TourRun = { user: id, at: 0, dir: 1, missing: [], replay: forced };
    saveRun(null);
    void loadTour().catch(() => {});
    const start = () => {
      saveRun(first);
      open(first);
    };
    // By itself it also waits for Home to be there; asked for, it says what it is waiting for.
    const wait = () =>
      whenCalm(
        () => forced || !!findTarget(TOUR_STOPS[0]!),
        () => {
          if (forced) return start();
          // It may have waited long, and they may have had it in another tab or on their phone since.
          const mine = turn.current;
          api('prefsGet').then(
            (p) => mine === turn.current && !p.dashboardTutorialSeen && (calm() ? start() : wait()),
            () => {}, // can't tell: not now
          );
        },
      );
    wait();
  };

  const save = (id: string) => {
    setEndedUnsaved(id);
    setUnsaved(false);
    api('prefsPut', { body: { dashboardTutorialSeen: true }, keepalive: true }).then(
      () => setEndedUnsaved(null),
      () => setUnsaved(true),
    );
  };

  const id = user?.id;
  useEffect(() => {
    if (!id) return;
    let live = true;
    const arrive = () => {
      let here = runHere(id, onHome() ? '/' : location.pathname.replace(/\/+$/, ''));
      // Finished or skipped elsewhere since.
      if (here && !here.replay && timezoneSnapshot().prefs?.dashboardTutorialSeen) here = null;
      saveRun(here);
      if (here) open(here);
      return !!here;
    };
    const replay = () => begin(id, true);
    // Back to a page the browser kept whole: the tour may have moved on, or ended, since.
    const back = (e: PageTransitionEvent) => {
      if (!e.persisted) return;
      ++turn.current;
      clearInterval(waiting.current);
      setRun(null);
      arrive();
    };
    addEventListener(TOUR_EVENT, replay);
    addEventListener('pageshow', back);

    const url = new URL(location.href);
    const forced = onHome() && url.searchParams.get('tutorial') === '1';
    if (forced) {
      // Out of the address, or Back would play it once more.
      url.searchParams.delete('tutorial');
      history.replaceState(history.state, '', url);
    }
    if (endedUnsaved(id)) save(id);
    if (forced) replay();
    else if (!arrive() && onHome() && !endedUnsaved(id)) {
      const prefs = timezoneSnapshot().prefs;
      (prefs ? Promise.resolve(prefs) : api('prefsGet')).then(
        (p) => live && !p.dashboardTutorialSeen && begin(id, false),
        () => {}, // can't tell whether they had it: not now
      );
    }
    return () => {
      live = false;
      ++turn.current;
      clearInterval(waiting.current);
      // Another officer signed in, in a second tab: this tour was not theirs.
      setRun(null);
      setUnsaved(false);
      removeEventListener(TOUR_EVENT, replay);
      removeEventListener('pageshow', back);
    };
  }, [id]);

  const end = () => {
    if (!run) return;
    ++turn.current;
    clearInterval(waiting.current);
    saveRun(null);
    setRun(null);
    const url = new URL(location.href);
    if (url.searchParams.has('tutorial')) {
      url.searchParams.delete('tutorial');
      history.replaceState(history.state, '', url);
    }
    save(run.user);
  };

  /** To the next stop that way whose page answers; past the last one the tour is over. */
  const move = async (dir: 1 | -1, missing = false) => {
    if (!run) return;
    const mine = ++turn.current;
    setMoving(true);
    const next: TourRun = { ...run, dir, missing: missing ? [...run.missing, run.at] : run.missing };
    for (;;) {
      let at = nextStop(next, dir);
      // Nothing to go back to: stay, unless the stop they are on can't be shown either.
      if (at === null && dir === -1) {
        if (!missing) return setMoving(false);
        at = nextStop(next, 1);
      }
      if (at === null) return end();
      const { path } = TOUR_STOPS[at]!;
      const here = path === '/' ? onHome() : location.pathname.replace(/\/+$/, '') === path;
      if (here || (await answers(path))) {
        if (mine !== turn.current) return;
        const to = { ...next, at };
        saveRun(to);
        if (here) return open(to, true);
        location.assign(path);
        // Still here much later: the browser didn't go. Let them try again, or skip.
        setTimeout(() => mine === turn.current && setMoving(false), PATIENCE_MS);
        return;
      }
      if (mine !== turn.current) return;
      next.missing = [...next.missing, at];
    }
  };

  return (
    <>
      {run && view && user && h(view.Tour, {
        key: run.at,
        at: run.at,
        stops: stopsOf(run),
        viewer: { approves: can(user, 'approve_purchases'), organizes: can(user, 'organization_settings'), phone: matchMedia('(max-width: 767px)').matches },
        hasBack: nextStop(run, -1) !== null,
        hasNext: nextStop(run, 1) !== null,
        moving,
        patience: PATIENCE_MS,
        onMove: (dir) => void move(dir),
        onMissing: () => void move(run.dir, true),
        onEnd: end,
      })}
      {unsaved && id && (
        <div class="toast" role="alert" data-tour-unsaved>
          Couldn’t save that you’ve seen the tour, so it may show again.{' '}
          <button type="button" class="linkish" onClick={() => save(id)}>Try again</button>{' '}
          <button type="button" class="linkish" onClick={() => setUnsaved(false)}>Dismiss</button>
        </div>
      )}
    </>
  );
}

/** Does the page answer? Asked before leaving for it, so the tour never ends on a browser's error page. */
async function answers(path: string): Promise<boolean> {
  try {
    return (await fetch(path, { credentials: 'same-origin', signal: AbortSignal.timeout(PATIENCE_MS) })).ok;
  } catch {
    return false;
  }
}
