/**
 * Where a running tour is. Each stop is a page of its own, so it is kept for this browser tab
 * between them. Whether someone has had the tour is on the server (`dashboardTutorialSeen`).
 */
import { TOUR_STOPS } from './steps';

export interface TourRun {
  user: string;
  at: number;
  /** Which way they were going: a stop that can't be shown is passed over in that direction. */
  dir: 1 | -1;
  /** Stops whose page or control wasn't there; not tried again. */
  missing: number[];
  /** Asked for in Settings: it runs though they have had it. */
  replay: boolean;
}

const RUN = 'cseed-tour';
const ENDED = 'cseed-tour-ended';
const get = (key: string) => {
  try {
    return sessionStorage.getItem(key);
  } catch {
    return null;
  }
};
const set = (key: string, value: string | null) => {
  try {
    if (value === null) sessionStorage.removeItem(key);
    else sessionStorage.setItem(key, value);
  } catch {
    /* storage blocked: the tour ends with this page */
  }
};

export const saveRun = (run: TourRun | null) => set(RUN, run && JSON.stringify(run));

/** The stops this run can show: the count and the dots leave out those passed over. */
export const stopsOf = (run: TourRun) => TOUR_STOPS.map((_, i) => i).filter((i) => !run.missing.includes(i));

/** The next stop that way, or null past either end. */
export function nextStop(run: TourRun, dir: 1 | -1): number | null {
  for (let i = run.at + dir; i >= 0 && i < TOUR_STOPS.length; i += dir) if (!run.missing.includes(i)) return i;
  return null;
}

/** This person's running tour, at the stop the page `path` is for; null when the page isn't one. Back and Forward land here too. */
export function runHere(user: string, path: string): TourRun | null {
  let run: TourRun;
  try {
    run = JSON.parse(get(RUN) ?? 'null') as TourRun;
  } catch {
    return null;
  }
  if (!run || run.user !== user || !Array.isArray(run.missing)) return null;
  const here = TOUR_STOPS.map((_, i) => i).filter((i) => TOUR_STOPS[i]!.path === path && !run.missing.includes(i));
  if (here.includes(run.at)) return run;
  const at = here.sort((a, b) => Math.abs(a - run.at) - Math.abs(b - run.at))[0];
  return at === undefined ? null : { ...run, at };
}

/** They finished or skipped the tour and the server hasn't confirmed it yet: it never starts by itself meanwhile. */
export const endedUnsaved = (user: string) => get(ENDED) === user;
export const setEndedUnsaved = (user: string | null) => set(ENDED, user);
