/**
 * Plays the dashboard tour again (Settings > Tour and intro). It begins on Home: there it starts
 * as soon as Settings has closed; from any other page Home opens with the tour on.
 */
export const TOUR_EVENT = 'cseed:start-tour';
export const onHome = () => location.pathname === '/' || location.pathname === '/index.html';

export function startTour(): void {
  if (onHome()) window.dispatchEvent(new Event(TOUR_EVENT));
  else location.assign('/?tutorial=1');
}
