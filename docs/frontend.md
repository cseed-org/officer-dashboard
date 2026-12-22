# Front-end reference

A static Astro site with Preact islands. There is no server code here: every page is
plain HTML from `npm run build` (`web/dist`), and all data comes from `/api/*` at
runtime, same origin, with the session cookie. The Go backend serves `web/dist`.

- Contract: `src/lib/contracts.ts` re-exports `../src/core/contracts.ts`, the only copy. Every
  response is validated with its
  zod schema (`src/lib/api/client.ts`); drift shows as a "did not match the API contract" error,
  not a blank page. `api()` sends requests from `src/lib/endpoints.generated.ts` (method and path
  only, rewritten from `ENDPOINTS` by every `npm run build`/`npm run dev`; commit it with contract
  changes). On Home, Members, Contacts, Settings, Onboarding and the Launchpad join/login pages,
  the zod contract is not in the first JavaScript and the schemas load in the background. Events,
  Finance, Design, Officers, the Buildspace + Launchpad register and the `/launchpad/` portal still
  import it statically. Reads that arrive before the
  schemas load render at once and are validated when they load (a mismatch replaces the page with
  the same error); writes and later reads are validated before they return.
- Early reads: signed-in pages start `/api/me`, `/api/me/prefs` and `/api/club/settings` (Home
  also `/api/overview` and `/api/cloudflare/widgets`) from an inline head script
  (`src/lib/early.ts`); `api()` uses each response once. The build adds low-priority
  `modulepreload` links for each page's island modules (`integrations/modulepreload.mjs`).
- Auth: each page calls `GET /api/me`; a 401 sends the browser to `/login?next=<here>`.
  UI that needs a permission is hidden from officers who lack it (`can(me, permission)` in
  `src/lib/session.ts`: owners hold every permission); the server still enforces every rule.
- Styles: `src/styles/{tokens,base,components}.css` and `design/` belong to the designer.
  Markup uses the class contract in `design/spec.md`.

Paths in this guide are relative to `web/` unless stated otherwise.

## Develop

The default proxy origin is `http://localhost:8090`, matching the Go server's default `APP_URL`. If you override `API_ORIGIN`, set the backend's `APP_URL` to the same origin.

```sh
cd web
npm ci
API_ORIGIN=http://localhost:8090 npm run dev            # http://127.0.0.1:4340
```

The Vite dev server proxies `/api` and `/auth` to `API_ORIGIN`.

The proxy rewrites `Origin` to the backend (its CSRF check), strips any cookie `Domain`
and keeps redirects on :4340, so dev sign-in works: open `/login` and use the **Developer
mode** panel (see [development](development.md#developer-mode-on-a-test-deployment)).

## Routes (for the Go server)

**Design board.** `/design` shows four lanes over the five stages: To do (`new` + `accepted`;
`new` cards carry a "Needs approval" chip), Doing (`in-progress`), Review (`in-review`), Done
(`delivered`, a gallery). Query: `?view=board|list|mine`, `?filter=mine|waiting|unassigned|due`, `?type=`,
`?id=<request>` (detail), `?new=1[&eventId=]`, and `?lane=doing|review|done`, the lane a phone shows
(stage tabs below 640px). A drop on a lane sets its stage only when `laneTarget` in `lib/design.ts`
allows it (it mirrors the server's move rules); refused lanes fade while dragging. Keyboard: Space picks
up, arrows choose a lane, Space drops, Escape cancels, Enter opens. Cards and the detail show the
`DesignLinks` buttons (Figma/Canva + Folder): there is no data yet, so they render "Not linked yet".
Pass `links={{ design, folder }}` once something stores them.

Each page is a static file. Details, drawers, tabs and filters live in the query
string, so **no SPA fallback is needed**: serve `<path>/index.html` for `<path>`
and `<path>/` (Astro `build.format: 'directory'`), static assets as files, the list page for a
record's full-page link (below), and `404.html` for anything else (status 404).

| URL | File in `dist/` | Notes |
| --- | --- | --- |
| `/` | `index.html` | Home: KPIs, calendar, recent events, my action queue, budget vs actual, activity |
| `/events` | `events/index.html` | `?when=upcoming\|past`, `?q=` filters |
| `/events?id=<eventId>` | `events/index.html` | event detail slide-over |
| `/events?import=1` | `events/index.html` | CSV import dialog |
| `/calendar` | `calendar/index.html` | Organization calendar. `?view=week\|month\|agenda` (else the last view chosen, else week), `?m=YYYY-MM`, `?w=<Monday>`, `?id=<item>[&at=<occurrence>]` (item card), `?new=1\|<date>\|<date>T<HH:MM>[-<HH:MM>]` (new meeting draft), `?edit=<id>`, `?delete=<id>` |
| `/finance` | `finance/index.html` | requests tab; `?scope=mine\|all`, `?status=` |
| `/finance?id=<requestId>` | `finance/index.html` | request detail slide-over (works with any tab) |
| `/finance?new=1[&eventId=]` | `finance/index.html` | new request drawer |
| `/finance?tab=budgets\|reports\|periods` | `finance/index.html` | `&fy=`, `&fund=`, `&report=<FINANCE_REPORTS key>` |
| `/members` | `members/index.html` | Members directory; `?person=<personId\|userId>` opens the person drawer; `/members/<id>` is a person's profile |
| `/analytics` | `analytics/index.html` | Analytics: `?tab=growth\|events` (else attendance), `?months=1` to `24` (else 3), `?officers=out`, `?sort=[-]<column>` (event scorecard). A number opens its people: `?list=<list>` with `in` (a term), `kind`, `visits`, `from` and `to` (join dates), `joined` or `event` (`ui/views/analytics/lists.ts`). A name opens the quick panel (`?person=<id>`) over it, and that the profile |
| `/officers` | `officers/index.html` | Board Members: `?tab=invites` (needs Invite and add officers); the old `?tab=access\|tokens\|audit` go to the Settings panels Accounts, Service tokens and Audit log; directory for everyone (Officers, Club support contacts, Former officers), with each officer's Cloudflare access and Restore. `?invite=new` opens the invite form, `?invite=<inviteId>` fills it from that invite. `?profile=me` opens My profile. With **Approve sign-in changes**, a notice names who gets no sign-in code and whose sign-in email needs a look; each person's panel says the rest. With **Approve sign-in changes**, one red line links to the Cloudflare access panel in Settings → Sign-in list while the sync is paused, waiting for approval, failing or its token expires within 30 days |
| `/officers?person=<userId\|contactId>` · `/contacts?person=<contactId>` | (same pages) | person drawer; old `?id=` detail links on Members and Contacts are rewritten to `?person=` |
| `/contacts` | `contacts/index.html` | External Contacts: `?tab=speakers\|mentors\|support` (else Everyone), speaking history and outreach. `?new=1` opens the Add contact form |
| `/design` | `design/index.html` | Design board; query parameters select views, filters, requests and the new-request form |
| `/onboarding` | `onboarding/index.html` | Officer welcome and setup flow |
| `/buildspace-launchpad` | `buildspace-launchpad/index.html` | Builder register, projects, mentors, cohorts and accounts; `?tab=programs[&program=<id>]` weekly programs ([programs](programs.md)) |
| `/launchpad/` | `launchpad/index.html` | Launchpad builder/mentor portal; portal session |
| `/launchpad/join` | `launchpad/join/index.html` | Public invite acceptance; `?token=` |
| `/launchpad/login` | `launchpad/login/index.html` | Public Launchpad portal sign-in |
| `/admin` | `admin/index.html` | Redirects to **Settings** → **Accounts** (`/settings#accounts`); query/hash tabs and legacy subpaths go to Service tokens and Audit log |
| `/settings` | `settings/index.html` | The Settings pop-up (`ui/settings/`, `lib/settingsPanels.ts`) over an empty page; closing it goes to Home. The gear beside the profile name, Ctrl/Cmd + comma and any `/settings#<panel>` link inside the dashboard open the same pop-up over the current page instead, which stays where it was. Opening adds one history entry (`ui/settings/history.ts`), so Back closes it, and on a phone goes from panel to list first; a pop-up open inside it (Add officer, Create token) is closed before either, and asks there when something is typed in it; closing it any other way removes the entry. Panels are grouped: **My account** (profile, time zone, connected agents, tour and intro), **Appearance** (theme and spacing), **Notifications** (calendar invitations), **Organization** (club details, teams, club links, Discord messages, Luma, officer calendars) and **Admin** (accounts, sign-in list, service tokens, audit log, connections, Google accounts, backups, install steps). A panel shows only to someone who can use it, a group only when it has a panel, and a link to a panel the person lacks says so. Search covers panel names and the settings inside them, and marks the setting; words that only name an action (Deactivate, in a row's menu) have `null` for a label in `settingsPanels.ts` and open the panel without a mark. Text fields share one bar with Discard and Save, and unsaved text (or a new service token not yet copied) holds every way out, Back included; switches and choices save at once. What needs attention (a connection in error, backups overdue, the sign-in sync paused, waiting for approval or failing, its token expiring within 30 days) shows as a red dot on the gear and a red count beside the panel; install steps still to do get a grey count. Old addresses still land: `#organization`, `#advanced`, `#discord-connectors`, `#google-connectors`, `#cloudflare-connectors`, `#managed-on-server`, `#discord-bot` / `#discord-webhook` and each row's `#key`, `#drive`, `#org-calendar` and `#install-steps`. While organization setup is unfinished the owner sees only Sign-in list, Connections, Google accounts, Backups and Install steps |
| `/setup` | `setup/index.html` | Redirects to **Settings** → **Connections**, keeping the query and the `#fragment` of a panel or row it used to hold |
| `/login` | `login/index.html` | `?next=`, `?error=not_allowlisted\|inactive\|state\|discord\|invite_unavailable` |
| `/speakers` | Go redirect | 308 to `/contacts?tab=speakers`, keeping the rest of the query string |
| `/buildspace` | Go redirect | 301 to `/buildspace-launchpad`, preserving the query string |
| `/events/<id>` · `/requests/<id>` · `/design/<id>` · `/members/<id>` · `/officers/<id>` · `/contacts/<id>` · `/buildspace/<personId>` · `/buildspace/projects/<id>` · `/buildspace/programs/<id>` | the list page (`events/`, `finance/`, `design/`, `members/`, `officers/`, `contacts/`, `buildspace-launchpad/` `index.html`) | A record's full page (see Side panels below), status 200. `/events/import` and `/requests/new` are not records |
| anything else | `404.html` | |

`/api/*` and `/auth/*` are the backend's. Sign-out is a form `POST /auth/logout`.

**Search hrefs.** `GET /api/search` results use the current URLs above (`/finance?id=…`,
`/events?id=…`, `/settings#accounts`, `/finance?tab=budgets`). The palette also maps legacy
paths (`/requests/:id`, `/events/:id`, `/requests/new`, `/events/import`, `/admin/users|tokens`)
through `normalizeHref` in `src/lib/routes.ts`. For compatibility with older backends, when
`/api/search` answers 404, the palette falls back to `GET /api/requests?scope=all&q=` and
`GET /api/events?q=`.

**Side panels.** Every `kind="drawer"` `Drawer` resizes from its left edge on desktop and
tablet: drag the handle, or focus it and use Left/Right (Shift for 64px steps, Home/End for the
limits, double-click for the default). The width runs from 380px to 85% of the window and is
saved per panel `id` in `localStorage` (`cseed-drawer-w:<id>`). Phones keep full-screen sheets.
A drawer given `record` (the query parameter naming its record: `id`, `person`, `project`,
`program`) also opens as a full page at the record's own link: the expand button in its header,
Ctrl/Cmd+Enter, or a drag past 85%. `src/lib/records.ts` maps each link to its list page and
parameter; `lib/nav.ts` reads the id back into the query, so the page sees `/events/<id>` as
`/events?id=<id>` and moves between the two with `pushState` (Back returns to the panel). On
the link the same dialog shows in the page, non-modal and 880px wide, and the rest of `#main`
is hidden (never an open dialog or what holds one, so a confirm step opened from the page
shows). Every record page has one bar above its title: "Back to <list>" (the route's `label`)
in place of the close button, and Copy link and Open in side panel, labelled from 640px. The
title is 28px. Charts draw at their measured width and a fixed height, so they reflow when a
panel is resized instead of zooming. The page uses the panel's API
calls, so permissions and live typing are the same. The Go server (`internal/web`) and the dev
server (`integrations/records.mjs`) serve the list page for these paths; sign-in keeps them as
`?next=`.

## Preferences

Theme (`cseed-theme`: `light` default, `dark`, `system`) and density (`cseed-density`:
`comfortable`, `compact`) are in `localStorage` and applied to `<html data-theme
data-density>` by an inline script in `<head>` before first paint. No rank is cached: the
session removes the old `cseed-role` key, and anything marked `data-manage-connections-only` stays hidden until `/api/me`
confirms **Manage connections** (`<html data-manage-connections>`).

## Check and test

```sh
npm run lint           # hooks rules and import boundaries
npm run check          # astro check, 0 errors
npx playwright test    # phone 390×844, tablet 820×1180, desktop 1440×900; light + dark
SHOTS=1 npx playwright test tests/shots.spec.ts --project=desktop --project=phone   # tmp/shots/<set>/*.png
```

`SHOTS=1` takes every screenshot set, `SHOTS=<set>` one (`SHOTS=admin`). For a set in another spec, run
that spec: `SHOTS=calendar-redesign npx playwright test tests/calendar.spec.ts`. Pictures go to
`web/tmp/shots/<set>/`, which is git-ignored.

Playwright reuses a dev server already on :4340 (otherwise it starts one). The backend
behind it needs seed data; the lifecycle tests create new requests titled `agent-e2e-…`.

## Layout

```
src/lib/          contract re-export, API client + useApi, routes, same-page router, session, prefs
src/layouts/      AppLayout.astro: pre-paint script, sidebar / top bar, palette
src/pages/        page routes + login + 404 (each mounts one island)
src/ui/pages/     page islands (auth gate + view)
src/ui/views/     page bodies, including Home, Events, Finance (+ request detail/form), Settings, Officers, Members, External Contacts, Design, Onboarding
src/ui/components/ kit, states, charts, drawer, icons, CSV import (ported from v1)
src/ui/shell/     command palette, user chip, auth gate
tests/            Playwright
```

External Contacts uses `/contacts`. The legacy `/speakers` route redirects to it (including contact deep links). The directory has Everyone, Speakers, Mentors and Club support tabs, speaking-history and topic filters, and an editable “Has spoken for CSEED before” checkbox.

## Onboarding hello screen

`src/ui/onboarding/` holds `WelcomeIntro({ onDone, media, leaving })`, the first step of onboarding. The screen is the only thing on screen: a liquid-glass "Hello, welcome to cseed" over a looping background video (or its stand-in), cycling through 15 languages (`greetings.ts`; `cseed` is always lowercase LTR Latin). There are no buttons or hints. A click, a tap, a swipe or any key starts it (printable keys, Enter, Space, the arrows). F-keys, Tab, modifiers, media keys and browser shortcuts are left to the browser. Escape is an invisible skip, and a second press fast-forwards to the final swap. A press within 650 ms of the one that started it (a double-click, a bounce) and key auto-repeat are the same press, so the intro is never skipped by accident.

**What happens.** The rest of the sentence melts away in a few wide drips (a press during a language change melts both phrases from where they are) while the glass word **cseed** stays. It moves to the centre and holds, then glides and shrinks into the logo's corner, where it becomes the real wordmark (opacity only, same box) and the sapling fades in. The backdrop fades onto `--paper`, the page's own colour, by the end of the glide. The page logo stays hidden (`.onb--intro .onb-shell-logo`) until the overlay unmounts in the same frame, so the two are never drawn at once. On the tablet rail the word fades and the sapling mark fades in. The whole run takes about 1.5 s.

**Who draws what.** The motion is `introPlan.ts` (the timeline: `buildPlan`, `sampleAt`, `retargetPlan`, `skipPlan`; pure, unit-tested in `tests/onboarding-plan.spec.ts`). The screen draws only what `sampleAt(plan, ms)` returns on each animation frame, by `transform` and `opacity`, and skips style writes whose value hasn't changed. Playback, fast-forward, Escape and resize all go through the sampler. The page logo is measured again when the word starts to travel, and a resize mid-run jumps to the end on the freshly measured logo.

**First paint.** The overlay is server-rendered (`OnboardingPage` starts in `pending`), so it is the first thing painted, not the loading state. An inline script (`introEarly.ts`, hashed into the CSP like the other inline scripts) keeps a press made before the page's script has run, and the island replays it. Once the account is loaded, a resumed setup lets the overlay fade out (`leaving`), with the page logo showing under it. The same script hides the overlay before the first paint (`html.wi-off`) on a Google consent return, on the unavailable page, or when this browser has seen the intro (`localStorage['cseed:hello-seen']`, the user ids that finished or resumed it), so resumes and onboarded accounts never get a flash of it. Another invitee on the same browser still gets it, faded in once their account loads. Without the page logo to land on, it fades away without landing.

**Glass.** Liquid glass: each phrase is a translucent slab in the shape of its letters (`.wi-face`). The greeting and the cseed wordmark share neutral highlights and a translucent centre. The glass samples the poster or carousel picture at a different scale and offset via `--wi-refract`. The sample changes once a picture finishes fading in and stays fixed during the glide. Without a still image, the moving background shows through. A light rim on the upper edges and a darker lower edge (its thickness) give it depth; they are two crisp drop-shadows painted once per phrase. (An SVG lighting bevel and a large blurred shadow were tried and dropped: in software rendering they stalled frames at each language change and under the moving light.) A band of light (`.wi-sheen`) glides across the letters once per language: the window moves one way and the copy of the words inside it the other, so only the light travels, by transform. All of it sits over a fixed contrast scrim, and the stack is the same in light and dark. The fill is cloned per line with vertical padding, so tall marks (Vietnamese stacked accents, Devanagari vowel signs, Arabic marks) are never clipped. There are two phrase slots in a fixed-height band, so the layout never jumps between languages. With `prefers-contrast: more`, `prefers-reduced-transparency: reduce` or `forced-colors`, the type is solid. There is no `backdrop-filter`.

**Fonts.** `public/fonts/hello/` holds subsets with exactly the glyphs of the 15 greetings: Poppins for Latin, Vietnamese and Devanagari; Montserrat for Cyrillic; Noto Kufi Arabic; and Noto Sans SC, JP and KR. They are one family (`cseed Hello`, weight 500, no synthesis) split by `unicode-range`, so only the scripts on screen are downloaded. If you change a greeting, regenerate them with Google Fonts' `text=` subsetting (`https://fonts.googleapis.com/css2?family=<Family>:wght@500&text=<characters>`; all OFL). "bem-vindo" has a word joiner after its hyphen so it never breaks.

**Reduced motion.** There is no video, centring or glide. The stand-in (or poster) stands still, the languages cross-fade slowly, and a press fades to the logo in about half a second.

Specs:
- `tests/onboarding-intro.spec.ts`: only intro layers show, first paint, early presses, keys, swipe, all 15 languages in the glass with no ink lost, the video slot, exact landing with no double draw at every width in light and dark, and reduced motion. `SHOTS=onboarding-intro` saves frame strips.
- `tests/onboarding-intro-frames.spec.ts`: frame times, also under a 4× CPU throttle. It runs without tracing.
- `tests/csp.spec.ts`: an invitee plays the intro under the page policy.
- `tests/settings-replay-intro.spec.ts`: the Settings replay (below).
- `tests/welcome-pictures.spec.ts`: the club's own pictures (below), and the panel that manages them.

**Replay from Settings.** Settings › Tour and intro › *Replay welcome intro* (every signed-in role) plays the full intro over Settings (`ReplayIntro.tsx`, loaded only when pressed): the same `WelcomeIntro`, landing on the real shell logo (the top bar's or sidebar's wordmark, or the rail's mark; hidden meanwhile by `html.wi-replay`), then you are back on Settings. It only plays: it reads the welcome pictures and saves nothing, so no account or onboarding data changes and the intake steps never run. Escape and reduced motion behave as in onboarding. `helloMedia.ts` finds the video and poster for both pages at build time.

**The club's own pictures.** Settings › Welcome pictures (`WelcomePicturesPanel.tsx`) holds up to 12 PNG, JPG or WebP files of up to 10 MiB each. `WelcomePictures.tsx` lays them over the stand-in or video and under the scrim and the words: the first fades in once it has loaded, and the next one every three languages, by opacity only, so reduced motion keeps it. A picture is shown only when it is decoded, and the next is fetched ahead. They are darkened evenly, because a club's photo can be any brightness. With none, with Save-Data, or when they can't be read, the screen is as described above. The picture on top has its alt text; everything else in the backdrop is hidden from screen readers.

### Dashboard tour

Six stops, each on its own page: Home, Calendar, Events, People (`/members`), Requests & Finance and Settings (the gear, back on Home). The words and the controls pointed at are in `src/ui/tour/steps.ts`.

- **When.** Once for each officer, the next time they open Home. The server keeps the newest tour each officer finished or skipped (`user_prefs.tour_version`); bump `store.TourVersion` to show everyone a new one. Skip, Escape and Finish all end it for good, on every device. Leaving halfway for another page doesn't: Home offers it again. Settings › Tour and intro plays it again (`startTour()`, or `/?tutorial=1`). Finished on another device or in another tab, it neither goes on nor starts here.
- **How.** `TourHost.tsx` is on every page with the side menu. It keeps the running tour in `sessionStorage` between pages, so the browser's Back works too, and loads `Tour.tsx` only when there is a stop to show.
- **It waits** (`calm.ts`) while a pop-up, a menu, the hello screen or Home's editing is open, a text field has the focus or text in it, or the tab is in the background. The first stop waits as long as it takes; a later one shows after 4 seconds, over whatever is there, so a tour under way never just stops.
- **What fails is passed over.** A page is asked for before the tour leaves for it, and a control gets 8 seconds to appear. Until it does, the page isn't dimmed and Skip works. The count and the dots leave out what was passed over.
- **Permissions.** Every officer may use every control pointed at. Those with Approve purchases or Organization settings get other words at the last two stops.

Tests: `tests/tour.spec.ts`.

### Hello screen video (drop-in file)

Put `hello-loop.mp4` (one short, silent, landscape loop: H.264, under about 8 s and 3 MB) and its first frame as `hello-poster.webp` (or `.jpg`) in `web/public/media/`. `src/ui/onboarding/helloMedia.ts` looks for them when the site is built (for onboarding and the Settings replay), so they appear **after the next build or deploy**, and a missing file never costs a 404. The video is cropped to fill any screen (`object-fit: cover`, centred), muted, looped, inline and silent. It is only added for full motion (not with reduced motion or Save-Data) and shows once it is actually playing, over the poster or the stand-in, so there is never a black frame. If it fails to load or autoplay is refused, the poster or the stand-in (a calm drifting gradient in the same layer) simply stays. It pauses once the greeting has melted. The Go server serves `.mp4` as `video/mp4` with byte ranges.

## Brand marks

The full logo is the `cseed-wordmark` images (ink on light, white on dark). The single-item mark is the sapling from `public/favicon.svg`, as an inline SVG: `Sapling` in `src/ui/brand/Sapling.tsx` (it renders statically from Astro too) and `saplingSvg()` in `src/ui/brand/saplingMarkup.ts` (a different name from `Sapling.tsx`, not just a different case, so case-insensitive file systems never mix them up) for markup built as a string. Its colours are `--sapling-leaf` / `--sapling-stem` in tokens.css, with lighter greens in dark. It is used inside `.wordmark-mark` on the sidebar rail, the sign-in and 404 cards, the onboarding logo ghost, and as the club-website chip in the Links widget, unless the club gave that link an icon (`LinkIcon.tsx`, with the built-in ones in `public/link-icons/`, each in its brand’s colour from `lib/linkIcons.ts`, or the text’s). There is no "C" monogram any more.

## Rich text

Long text fields use `<RichText>` and `<RichTextView>` from `src/ui/richtext/` (Markdown, a slash
menu, lazy-loaded) and `src/lib/live.ts` for live typing; see
[Rich text and live typing](live-typing.md). `richtext.spec.ts` holds its node-side unit tests,
`live-typing.spec.ts` its browser tests: the line handle, and two officers typing at once.

## Resizable sidebar

Desktop and tablet users can drag the sidebar's right edge (`SidebarResizer`, a focusable
`role="separator"`; arrows, Home/End, Enter and double-click also work) between 64px (icons
only, labels hidden, tooltips via `title`) and 320px. Dragging below 120px snaps to icons only.
The width is the `sidebarWidth` pref (`PUT /api/me/prefs`, 0 = never resized, else 64 to 320), so
it follows the user across devices. `lib/sidebar.ts` mirrors it into localStorage
(`cseed-sidebar`) and the inline PREPAINT script in `AppLayout` sets `<html data-sidebar>` and
`--sidebar` before first paint. A cached local width stays on the current page; a later server
value applies on the next navigation (`__cseedSidebarLate`). A new or cleared device waits for
`/api/me/prefs`, capped at 300 ms. Phones keep the menu sheet and have no handle.

**Directory.** Board Members (`/officers`) has three sub-sections under one search: *Officers* (active accounts), *Club Support Contacts* (external contacts with `clubSupport`, managed from `/contacts`; migration `0021_contact_club_support.sql`) and *Ex-Officers* (deactivated accounts; only officers with **Edit officers** receive those from `/api/officers`). Members (`/members`) also lists current officers with an Officer badge: `GET /api/members` returns `officers` (active users, with `memberId` when a member row shares one of their account's emails, saved profile or not), and the page shows only the unmatched ones as extra first-page rows and badges the matched member rows. Display only: no member record is written.

**People pages and PersonDrawer.** Board Members, Members and External Contacts each show one card with the toolbar inside it over a Tidy table (`DataTable compact="people"`, `styles/tidy-people.css`; the name cell, chips and sorting are in `components/PeopleTable.tsx`), whose rows are 48px with a 32px avatar (64px and 36px on phones, in two lines). Board Members keeps its club support contacts in a second card, beside the officers when the page has room for every column and under them otherwise. Clicking a person opens `components/PersonDrawer.tsx` instead of navigating: a modal `Drawer` in `bare` mode with a hero (band in the person's colour, avatar, chips, quick actions, up to three stats) and Overview / Activity / Manage tabs that the page supplies. `usePersonParam()` keeps the open person in `?person=` (Back closes a drawer opened from the list; a deep link closes in place). Officer stats and activity come from `GET /api/officers/{id}/activity` (events hosted, open design requests, purchases in flight, recent items), computed from existing rows only. An officer listed on Members without a membership record opens there as a read-only officer summary (stats, activity, a link to their Board Members profile). Buildspace can reuse the drawer by passing its own tabs.

**A person's profile.** `/members/<id>` is a page of its own, not the drawer laid out wide: `views/MemberProfile.tsx`, from `GET /api/people/{id}`. It serves members, removed members while their name is known, and attendees who are not members: figures, one timeline by term, and a folded About with their emails and the Undo for "It's them". Names still open the quick drawer first; its "Open profile" goes there, and the guests under Needs review link to theirs. The drawer passes `ownPage` to `Drawer`, so going to the profile asks about unsaved edits. An officer with no member record has no profile: at that address they get the officer summary, as before. A deleted person's address says there is no profile.
