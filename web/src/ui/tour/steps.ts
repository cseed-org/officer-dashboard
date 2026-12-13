/**
 * The dashboard tour: six stops, each on its own page (TourHost.tsx takes the officer from one to
 * the next). A stop points at a real control there; the first of its `targets` on the screen is
 * used, and a stop without one is left out. Every officer may use every control pointed at; the
 * words say more to those who may do more.
 */
export interface TourViewer {
  /** May approve purchase requests and set budgets. */
  approves: boolean;
  /** May change the club's links, their icons and the welcome pictures. */
  organizes: boolean;
  /** The side menu is closed behind the Menu button. */
  phone: boolean;
}
export interface TourStop {
  id: string;
  path: string;
  title: string;
  text: (v: TourViewer) => string;
  targets: string[];
}

export const TOUR_STOPS: readonly TourStop[] = [
  {
    id: 'home',
    path: '/',
    title: 'Home',
    text: () => 'What is coming up and what needs you, on one page. Press Edit home to choose your widgets and move them around.',
    targets: ['[data-tour="edit"]:not(:disabled)'],
  },
  {
    id: 'calendar',
    path: '/calendar',
    title: 'Calendar',
    text: (v) => `Club events, meetings and deadlines together. Press ${v.phone ? 'the plus' : 'Create'} to add a meeting or a deadline.`,
    targets: ['#orgcal-new'],
  },
  {
    id: 'events',
    path: '/events',
    title: 'Events',
    text: () => 'Press New event to plan one, and follow it here from draft to attendance. Ask for posters and other artwork on the Design page.',
    targets: ['[data-new-event]'],
  },
  {
    id: 'people',
    path: '/members',
    title: 'People',
    text: () => 'Board/Officers, Members, Analytics and External Contacts live under People. Search members here and open one to see their profile.',
    targets: ['.tools-search:has(#member-search)'],
  },
  {
    id: 'finance',
    path: '/finance',
    title: 'Requests & Finance',
    text: (v) =>
      v.approves
        ? 'Purchase requests to approve, budgets and reports. Press New request when you need to buy something yourself.'
        : 'Ask before you buy something for the club, and see how the budgets are doing. Press New request to start.',
    targets: ['[data-new-request]'],
  },
  {
    // Back on Home, where the tour began: the gear is in the side menu of every page.
    id: 'settings',
    path: '/',
    title: 'Settings',
    text: (v) =>
      `${v.phone ? 'Open the menu and press the gear beside your name' : 'Press the gear beside your name'} for your profile, theme and this tour. ${
        v.organizes ? 'Club links, their icons and the welcome pictures are there too.' : 'Your time zone and calendar invitations are there too.'
      }`,
    targets: ['.nav-gear', '[data-nav-toggle]'],
  },
];
