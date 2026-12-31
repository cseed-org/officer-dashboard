# Front-end reference

A static Astro site with Preact islands. There is no server code here: every page is plain HTML from
`npm run build` (`web/dist`), and all data comes from `/api/*` at runtime, same origin, with the session
cookie. The Go backend serves `web/dist`.

- Contract: `src/lib/contracts.ts` re-exports `../src/core/contracts.ts`, the only copy. Every response is
  validated with its zod schema (`src/lib/api/client.ts`); drift shows as a "did not match the API contract"
  error, not a blank page. `api()` sends requests from `src/lib/endpoints.generated.ts` (method and path
  only, rewritten from `ENDPOINTS` by every `npm run build`/`npm run dev`; commit it with contract changes).
  Only Events, Design and Organization setup have the zod contract in their first JavaScript; elsewhere the
  schemas load in the background. Reads that arrive before the schemas load render at once and are validated
  when they load (a mismatch replaces the page with the same error); writes and later reads are validated
  before they return.
- Early reads: signed-in pages start `/api/me`, `/api/me/prefs` and `/api/club/settings` (Home also
  `/api/overview` and `/api/cloudflare/widgets`) from an inline head script (`src/lib/early.ts`); `api()`
  uses each response once. The build adds low-priority `modulepreload` links for each page's island modules
  (`integrations/modulepreload.mjs`).
- Auth: each page calls `GET /api/me`; a 401 sends the browser to `/login?next=<here>`. UI that needs a
  permission is hidden from officers who lack it (`can(me, permission)` in `src/lib/session.ts`: owners hold
  every permission); the server still enforces every rule.
- Styles: `src/styles/` holds the shared sheets; `core.css` lists those of both layouts and `app.css` adds the
  dashboard's. Everything else is beside the component that draws it. Markup uses the class contract in
  `design/spec.md`.

Paths in this guide are relative to `web/` unless stated otherwise.

## Develop

The default proxy origin is `http://localhost:8090`, matching the Go server's default `APP_URL`. If you
override `API_ORIGIN`, set the backend's `APP_URL` to the same origin.

```sh
cd web
npm ci
API_ORIGIN=http://localhost:8090 npm run dev            # http://127.0.0.1:4340
```

The Vite dev server proxies `/api` and `/auth` to `API_ORIGIN`.

The proxy rewrites `Origin` to the backend (its CSRF check), strips any cookie `Domain` and keeps redirects
on :4340, so dev sign-in works: open `/login` and use the **Developer mode** panel (see
[development](development.md#developer-mode-on-a-test-deployment)).

## Routes (for the Go server)

**Design board.** `/design` shows four lanes over the five stages: To do (`new` + `accepted`; `new` cards
carry a "Needs approval" chip), Doing (`in-progress`), Review (`in-review`), Done (`delivered`, a gallery).
Query: `?view=board|list|mine`, `?filter=mine|waiting|unassigned|due`, `?type=`, `?id=<request>` (detail),
`?new=1[&eventId=]`, and `?lane=doing|review|done`, the lane a phone shows (stage tabs up to 767px). A drop
on a lane sets its stage only when `laneTarget` in `lib/design.ts` allows it (it mirrors the server's move
rules); refused lanes fade while dragging. Keyboard: Space picks up, arrows choose a lane, Space drops,
Escape cancels, Enter opens.

Each page is a static file. Details, drawers, tabs and filters live in the query string, so **no SPA
fallback is needed**: serve `<path>/index.html` for `<path>` and `<path>/` (Astro
`build.format: 'directory'`), static assets as files, the list page for a record's full-page link (below),
and `404.html` for anything else (status 404).

| URL | File in `dist/` | Notes |
| --- | --- | --- |
| `/` | `index.html` | Home: KPIs, calendar, recent events, my action queue, budget vs actual, activity |
| `/events` | `events/index.html` | `?view=month\|week` (else the list), `?m=YYYY-MM`, `?w=<Monday>`, `?q=`; `?new=1`, `?edit=<id>`, `?delete=<id>` and `?kit=<id>` (the Luma kit) open their dialogs |
| `/events?id=<eventId>` | `events/index.html` | event detail pop-up |
| `/events?import=1` | `events/index.html` | CSV import dialog; `?import=<eventId>` opens it with that event chosen |
| `/calendar` | `calendar/index.html` | Organization calendar. `?view=week\|month\|agenda` (else the last view chosen, else week), `?m=YYYY-MM`, `?w=<Monday>`, `?id=<item>[&at=<occurrence>]` (item card), `?new=1\|<date>\|<date>T<HH:MM>[-<HH:MM>]` (new meeting draft), `?edit=<id>`, `?delete=<id>` |
| `/finance` | `finance/index.html` | requests tab; `?scope=mine\|all`, `?status=` |
| `/finance?id=<requestId>` | `finance/index.html` | request detail pop-up (works with any tab) |
| `/finance?new=1[&eventId=]` | `finance/index.html` | new request pop-up |
| `/finance?tab=budgets\|reports\|periods` | `finance/index.html` | `&fy=`, `&fund=`, `&report=<FINANCE_REPORTS key>` |
| `/members` | `members/index.html` | Members directory; `?person=<personId\|userId>` opens the person drawer; `/members/<id>` is a person's profile |
| `/analytics` | `analytics/index.html` | Analytics: `?tab=growth\|events` (else attendance), `?months=1` to `24` (else 3), `?officers=out`, `?sort=[-]<column>` (event scorecard). A number opens its people: `?list=<list>` with `in` (a term), `kind`, `visits`, `from` and `to` (join dates), `joined` or `event` (`ui/views/analytics/lists.ts`). A name opens the quick panel (`?person=<id>`) over it, and that the profile |
| `/dobby` | `dobby/index.html` | [Dobby's page](integrations.md#dobbys-page) in a frame. Only with `DOBBY_URL`: without it the server answers 404 and the menu has no link |
| `/officers` | `officers/index.html` | Officers: the directory for everyone (Officers, Club support contacts, Former officers) and `?tab=invites` (needs **Invite and add officers**). `?invite=new` opens the invite form, `?invite=<inviteId>` fills it from that invite, `?group=new` opens Invite a group, `?group=<groupId>` a group invite, `?profile=me` opens My profile. `?tab=access\|tokens\|audit` go to the Settings panels. With **Approve sign-in changes**, a notice names who gets no sign-in code and whose sign-in email needs a look, and one red line links to Settings → Sign-in list while the sync is paused, waiting for approval, failing or its token expires within 30 days |
| `/officers?person=<userId\|contactId>` · `/contacts?person=<contactId>` | (same pages) | person drawer; old `?id=` detail links on Members and Contacts are rewritten to `?person=` |
| `/contacts` | `contacts/index.html` | External Contacts: `?tab=speakers\|mentors\|support` for the built-in types, `?tab=<typeId>` for the others (else Everyone), speaking history and outreach. `?new=1` opens the Add contact form |
| `/meeting-notes` | `meeting-notes/index.html` | [Meeting notes](meeting-notes.md): the meetings, or `?tab=events` for the latest on each event. `?new=1` opens the form, `?id=<id>` the notes |
| `/design` | `design/index.html` | Design board; query parameters select views, filters, requests and the new-request form |
| `/onboarding` | `onboarding/index.html` | Officer welcome, four steps and a review |
| `/org-setup` | `org-setup/index.html` | [Organization setup](api.md#organization-setup-and-teams), for the owner of a new install; `?step=`, `?return=review` |
| `/buildspace-launchpad` | `buildspace-launchpad/index.html` | Builder register, projects, mentors, cohorts and accounts; `?tab=programs[&program=<id>]` weekly programs ([programs](programs.md)) |
| `/launchpad/` | `launchpad/index.html` | Launchpad builder/mentor portal; portal session |
| `/launchpad/join` | `launchpad/join/index.html` | Public invite acceptance; `?token=` |
| `/launchpad/login` | `launchpad/login/index.html` | Public Launchpad portal sign-in |
| `/admin` | `admin/index.html` | Redirects to **Settings** → **Accounts** (`/settings#accounts`); query/hash tabs and legacy subpaths go to Service tokens and Audit log |
| `/settings` | `settings/index.html` | The [Settings pop-up](#settings-pop-up) over an empty page; closing it goes to Home. `#<panel>` opens a panel |
| `/setup` | `setup/index.html` | Redirects to **Settings** → **Connections**, keeping the query and the `#fragment` of a panel or row |
| `/login` | `login/index.html` | `?next=`, `?error=not_allowlisted\|inactive\|state\|discord\|invite_unavailable` |
| `/join` | `join/index.html` | Where a [group invite](api.md#group-invites)'s link lands: `?invite=<token>`, `?error=unavailable\|own_invite\|state\|discord` |
| `/speakers` | Go redirect | 308 to `/contacts?tab=speakers`, keeping the rest of the query string |
| `/buildspace` | Go redirect | 301 to `/buildspace-launchpad`, preserving the query string |
| `/events/<id>` · `/requests/<id>` · `/design/<id>` · `/meeting-notes/<id>` · `/members/<id>` · `/officers/<id>` · `/contacts/<id>` · `/buildspace/<personId>` · `/buildspace/projects/<id>` · `/buildspace/programs/<id>` | the list page (`events/`, `finance/`, `design/`, `meeting-notes/`, `members/`, `officers/`, `contacts/`, `buildspace-launchpad/` `index.html`) | A record's full page (see Side panels below), status 200. `/events/import` and `/requests/new` are not records |
| anything else | `404.html` | |

`/api/*` and `/auth/*` are the backend's. Sign-out is a form `POST /auth/logout`.

**Search hrefs.** `GET /api/search` returns the URLs listed in [Search](api.md#search). The palette also
maps legacy paths (`/requests/:id`, `/events/:id`, `/requests/new`, `/events/import`, `/admin/users|tokens`)
through `normalizeHref` in `src/lib/routes.ts`.

**Side panels.** A `Drawer` with `popup` opens in the centre, or at the side if the person last chose that.
At the side, every `kind="drawer"` `Drawer` resizes from its left edge on desktop and tablet: drag the
handle, or focus it and use Left/Right (Shift for 64px steps, Home/End for the limits, double-click for the
default). The width runs from 380px to 85% of the window and is saved per panel `id` in `localStorage`
(`cseed-drawer-w:<id>`). Phones keep full-screen sheets. A drawer given `record` (the query parameter naming
its record: `id`, `person`, `project`, `program`) also opens as a full page at the record's own link: the
expand button in its header, Ctrl/Cmd+Enter, or a drag past 85%. `src/lib/records.ts` maps each link to its
list page and parameter; `lib/nav.ts` reads the id back into the query, so the page sees `/events/<id>` as
`/events?id=<id>` and moves between the two with `pushState` (Back returns to the panel). On the link the
same dialog shows in the page, non-modal and 880px wide, and the rest of `#main` is hidden (never an open
dialog or what holds one, so a confirm step opened from the page shows). Every record page has one bar above
its title: "Back to <list>" (the route's `label`) in place of the close button, and Copy link and Open in
side panel, labelled from 640px. The title is 28px, below 640px 21.6px. Charts draw at their measured width
and a fixed height, so they reflow when a panel is resized instead of zooming. The page uses the panel's API calls, so
permissions and live typing are the same. The Go server (`internal/web`) and the dev server
(`integrations/records.mjs`) serve the list page for these paths; sign-in keeps them as `?next=`.

### Settings pop-up

`ui/settings/` and `lib/settingsPanels.ts`. The gear beside the profile name, Ctrl/Cmd + comma and any
`/settings#<panel>` link inside the dashboard open it over the current page.

- **History.** Opening adds one history entry (`ui/settings/history.ts`), so Back closes it, and on a phone
  goes from panel to list first. A pop-up open inside it (Add officer, Create token) closes before either,
  and asks when something is typed in it. Closing it any other way removes the entry.
- **Panels** are grouped: **My account**, **Appearance**, **Notifications**, **Organization** and **Admin**.
  A panel shows only to someone who can use it, a group only when it has a panel, and a link to a panel the
  person lacks says so. While organization setup is unfinished the owner sees only Sign-in list,
  Connections, Google accounts, Backups and Install steps.
- **Dobby**'s panel is a frame, which only the policy of `/settings` allows. Chosen over any other page, it loads
  `/settings#dobby` as a new page.
- **Search** covers panel names and the settings inside them, and marks the setting. Words that only name an
  action (Deactivate, in a row's menu) have `null` for a label in `settingsPanels.ts` and open the panel
  without a mark.
- **Saving.** Text fields share one bar with Discard and Save, and unsaved text (or a new service token not
  yet copied) holds every way out, Back included. Switches and choices save at once.
- **Attention.** A connection in error, backups overdue, or the sign-in sync paused, waiting for approval,
  failing or with a token expiring within 30 days shows as a red dot on the gear and a red count beside the
  panel. Install steps still to do get a grey count.
- **Old addresses** still land: `#organization`, `#advanced`, `#discord-connectors`, `#google-connectors`,
  `#cloudflare-connectors`, `#managed-on-server`, `#discord-bot`, `#discord-webhook`, each row's `#key`,
  `#drive`, `#org-calendar` and `#install-steps`.

## Preferences

Theme (`cseed-theme`: `light` default, `dark`, `system`) and density (`cseed-density`: `comfortable`,
`compact`) are in `localStorage` and applied to `<html data-theme data-density>` by an inline script in
`<head>` before first paint. No permission is cached: anything marked `data-manage-connections-only` stays
hidden until `/api/me` confirms **Manage connections** (`<html data-manage-connections>`).

## Check and test

```sh
npm run lint           # hooks rules, import boundaries and style values
npm run check          # astro check, 0 errors
npx playwright test    # phone 390×844, tablet 820×1180, desktop 1440×900; light + dark
SHOTS=1 npx playwright test tests/shots.spec.ts --project=desktop --project=phone   # tmp/shots/<set>/*.png
```

`SHOTS=1` takes every screenshot set, `SHOTS=<set>` one (`SHOTS=admin`). For a set in another spec, run that
spec: `SHOTS=calendar-redesign npx playwright test tests/calendar.spec.ts`. Pictures go to
`web/tmp/shots/<set>/`, which is git-ignored.

To see what a change does to every page, run `SHOTS=looks-before npx playwright test tests/looks.spec.ts` on the old
build and `SHOTS=looks-after AGAINST=looks-before npx playwright test tests/looks.spec.ts` on yours (`-g finance` for one
page). The second lists each changed style and needs no backend: `npm run build`, `npm run preview`, `--workers=3`.

Playwright reuses a dev server already on :4340 (otherwise it starts one). The backend behind it needs seed
data; the lifecycle tests create new requests titled `agent-e2e-…`.

## Layout

```
src/lib/           contract re-export, API client + useApi, routes, same-page router, session, prefs
src/layouts/       AppLayout.astro: pre-paint script, sidebar / top bar, palette
src/pages/         page routes + login + 404 (each mounts one island)
src/ui/pages/      page islands (auth gate + view)
src/ui/views/      page bodies, by feature
src/ui/components/ kit, states, charts, drawer, icons, CSV import, people tables
src/ui/shell/      command palette, user chip, auth gate, sidebar resizer
src/ui/settings/   the Settings pop-up, its panels in panels/
src/ui/widgets/    Home widgets: catalog (sizes) and default layout
src/ui/onboarding/ hello screen
src/ui/tour/       dashboard tour
src/ui/portal/     Launchpad builder and mentor portal
src/ui/richtext/   Markdown editor and view
src/ui/brand/      sapling mark
integrations/      build and dev-server plug-ins: endpoints, module preloads, record pages
tests/             Playwright
```

## Onboarding hello screen

`src/ui/onboarding/WelcomeIntro.tsx` is the first step of onboarding: a glass "Hello, welcome to cseed" over
a looping background, cycling through 15 languages (`greetings.ts`; `cseed` is always lowercase Latin).

- **Input.** There are no buttons or hints. A click, a tap, a swipe or a printable key, Enter, Space or an
  arrow starts it. F-keys, Tab, modifiers, media keys and browser shortcuts are left to the browser. Escape
  skips, and a second press fast-forwards. A press within 650 ms of the first and key auto-repeat count as
  the same press, so the intro is never skipped by accident.
- **Motion.** The sentence melts away while the word **cseed** glides into the logo's corner and becomes the
  real wordmark, in about 1.5 s. `introPlan.ts` is the pure timeline; the screen draws only what
  `sampleAt(plan, ms)` returns, by `transform` and `opacity`. Playback, fast-forward, Escape and resize all
  go through it. The page logo stays hidden (`.onb--intro .onb-shell-logo`) until the overlay unmounts in
  the same frame, so the two are never drawn at once.
- **First paint.** The overlay is server-rendered. The inline `introEarly.ts` keeps a press made before the
  page's script has run, and hides the overlay (`html.wi-off`) on the unavailable page or when this browser
  has seen the intro (`localStorage['cseed:hello-seen']`, the user ids that finished or resumed it).
- **Glass.** Phrases are translucent letter shapes (`.wi-face`) over a fixed contrast scrim, with one moving
  band of light (`.wi-sheen`). Don't add an SVG lighting filter, a large blurred shadow or
  `backdrop-filter`: the first two stall frames in software rendering. With `prefers-contrast: more`,
  `prefers-reduced-transparency: reduce` or `forced-colors`, the type is solid.
- **Reduced motion.** No video, centring or glide: the languages cross-fade slowly and a press fades to the
  logo.
- **Replay.** Settings › Tour and intro › *Replay welcome intro* plays it over Settings (`ReplayIntro.tsx`)
  and saves nothing.
- **The club's own pictures** (Settings › Welcome pictures, [limits](api.md#club-settings-and-pictures)) lie
  over the video or stand-in and under the scrim (`WelcomePictures.tsx`), changing every three languages by
  opacity only. With none, with Save-Data, or when they can't be read, the screen is as without them. The
  picture on top has its alt text; the rest of the backdrop is hidden from screen readers.

**Fonts.** `public/fonts/hello/` holds subsets with exactly the glyphs of the 15 greetings: Poppins for
Latin, Vietnamese and Devanagari; Montserrat for Cyrillic; Noto Kufi Arabic; and Noto Sans SC, JP and KR.
They are one family (`cseed Hello`, weight 500, no synthesis) split by `unicode-range`. If you change a
greeting, regenerate them with Google Fonts' `text=` subsetting
(`https://fonts.googleapis.com/css2?family=<Family>:wght@500&text=<characters>`; all OFL). "bem-vindo" has a
word joiner after its hyphen so it never breaks.

Tests: `onboarding-intro.spec.ts` (`SHOTS=onboarding-intro` saves frame strips),
`onboarding-intro-frames.spec.ts` (work per frame; runs without tracing), `onboarding-plan.spec.ts`,
`csp.spec.ts`, `settings-replay-intro.spec.ts` and `welcome-pictures.spec.ts`, all in `tests/`.

### Hello screen video (drop-in file)

Put `hello-loop.mp4` (one short, silent, landscape loop: H.264, under about 8 s and 3 MB) and its first
frame as `hello-poster.webp` (or `.jpg`) in `web/public/media/`. `src/ui/onboarding/helloMedia.ts` looks for
them when the site is built, so they appear **after the next build or deploy**, and a missing file never
costs a 404. The video is cropped to fill the screen, muted, looped and inline. It is added only for full
motion (not with reduced motion or Save-Data) and shows once it is playing. If it fails to load or autoplay
is refused, the poster or the stand-in (a drifting gradient) stays.

## Dashboard tour

Six stops, each on its own page: Home, Calendar, Events, People (`/members`), Requests & Finance and
Settings (the gear, back on Home). The words and the controls pointed at are in `src/ui/tour/steps.ts`; the
tests are `tests/tour.spec.ts`.

- **When.** Once for each officer, the next time they open Home. The server keeps the newest tour each
  officer finished or skipped (`user_prefs.tour_version`); bump `store.TourVersion` to show everyone another
  one. Skip, Escape and Finish end it for good, on every device. After leaving halfway, Home offers it
  again. Settings › Tour and intro plays it again (`startTour()`, or `/?tutorial=1`).
- **How.** `TourHost.tsx` is on every page with the side menu. It keeps the running tour in `sessionStorage`
  between pages and loads `Tour.tsx` only when there is a stop to show.
- **It waits** (`calm.ts`) while a pop-up, a menu, the hello screen or Home's editing is open, a text field
  has the focus or text in it, or the tab is in the background. The first stop waits as long as it takes; a
  later one shows after 4 seconds.
- **What fails is passed over.** A control gets 8 seconds to appear. Until it does, the page isn't dimmed
  and Skip works. The count and the dots leave out what was passed over.
- **Permissions.** Every officer may use every control pointed at. Those with Approve purchases or
  Organization settings get other words at the last two stops.
- **Seen elsewhere.** Whether the officer has finished or skipped it is checked before it starts by itself
  and when a page of a running tour loads. A replay skips the check.

## Brand marks

The full logo is the `cseed-wordmark` images (ink on light, white on dark). The mark is the sapling from
`public/favicon.svg`: `Sapling` in `src/ui/brand/Sapling.tsx`, and `saplingSvg()` in `saplingMarkup.ts`
beside it for markup built as a string. Its colours are `--sapling-leaf` and `--sapling-stem` in
`tokens.css`. Links on Home use the club's own icon when it has one (`LinkIcon.tsx`, built-in ones in
`public/link-icons/`).

## Rich text

Long text fields use `<RichText>` and `<RichTextView>` from `src/ui/richtext/` (Markdown, a slash menu,
lazy-loaded) and `src/lib/live.ts` for live typing; see [Rich text and live typing](live-typing.md).
`richtext.spec.ts` holds its node-side unit tests, `live-typing.spec.ts` its browser tests: the line handle,
and two officers typing at once.

## Resizable sidebar

Desktop and tablet users can drag the sidebar's right edge (`SidebarResizer`, a focusable
`role="separator"`; arrows, Home/End, Enter and double-click also work) between 64px (icons only, labels
hidden, tooltips via `title`) and 320px. Dragging below 120px snaps to icons only. The width is the
`sidebarWidth` pref (`PUT /api/me/prefs`, 0 = never resized, else 64 to 320), so it follows the user across
devices. `lib/sidebar.ts` mirrors it into localStorage (`cseed-sidebar`) and the inline PREPAINT script in
`AppLayout` sets `<html data-sidebar>` and `--sidebar` before first paint. A later server value applies on
the next navigation. A new or cleared device waits for `/api/me/prefs`, capped at 300 ms. Phones keep the
menu sheet and have no handle.

## People pages

**Directory.** Officers (`/officers`) has three groups under one search: *Officers* (active accounts), *Club
Support Contacts* (external contacts with the type `club_support`, under the name that type has now, managed from `/contacts`) and *Former officers*
(one line per person whose account is off, was [made former](api.md#former-officers), or whose member record has
the former officer mark, with the reason on the line; only for **Edit officers**). A marked member without an
account opens in Members. Members (`/members`) also
lists officers without a member record, first and paged together with the members, and badges the member
rows of current officers, with their number when one member has several accounts. An officer whose emails
name two different members keeps a line of their own. Display only: no member record is written.

**External Contacts** (`/contacts`) has Everyone and a tab for each contact type (`views/contacts/`). The bar
scrolls when they don't fit. Beside it, a pencil edits the open type and `+` adds one (`TypeEditor.tsx`); the
contact form's Type field can also make one. The page has speaking-history and topic filters, and an editable "Has spoken for CSEED before" checkbox.

**Tables and drawer.** The three pages share `DataTable compact="people"` (`styles/people-list.css`,
`components/PeopleTable.tsx`). Clicking a person opens `components/PersonDrawer.tsx`: a modal `Drawer` in
`bare` mode with a hero and the Overview / Activity / Manage tabs the page supplies. `usePersonParam()`
keeps the open person in `?person=` (Back closes a drawer opened from the list; a deep link closes in
place). Officer stats and activity come from `GET /api/officers/:id/activity`. An officer without a member
record opens on Members as a read-only summary.

**A person's profile.** `/members/<id>` is a page of its own, not the drawer laid out wide:
`views/members/MemberProfile.tsx`, from `GET /api/people/:id`. It serves members, removed members while their name
is known, and attendees who are not members: figures, one timeline by term, and a folded About with their
emails and the Undo for "It's them". Names open the quick drawer first; its "Open profile" goes there. The
drawer passes `ownPage` to `Drawer`, so going to the profile asks about unsaved edits. An officer with no
member record gets the officer summary at that address. A deleted person's address says there is no profile.
