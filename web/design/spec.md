# Design specification

How the dashboard looks and which shared part does which job. The code is the source of truth: styles are in
`web/src/styles`, components in `web/src/ui`. Paths below are relative to `web/src/` unless they start with
`web/`. Routes, builds and the dev server are in [docs/frontend.md](../../docs/frontend.md).

## Principles

- A calm working ledger: white ground, structure from spacing, type and one-pixel lines. No ornamental gradients,
  glow, emoji or stock images.
- One filled ink button (`.btn--primary`) for the main task on screen. Other actions are hairline buttons or
  underlined text (`.linkish`).
- Say every state in words: missing figures, empty lists, closed periods, failed syncs. Never show zero for
  something that is unavailable or not connected, and never replace a failed sync with an empty list.
- Never use colour alone. A status is a dot and a written label; a chart has its numbers as text or a table.
- One shared component per job. Add a class only when no shared part does the job.
- Copy is in sentence case, short and specific. A button names its action, without an arrow.
- Every page works in light and dark, at 1440 and 390px, with a keyboard, and without sideways page scroll.

## Which component to use

| To show | Use | Do not |
|---|---|---|
| Page title and its buttons | `AppLayout` with `title`, its `actions` slot, `<PageActions>` (`kit.tsx`) | draw a second `h1` or header |
| A page of records | `.tidy` around the view, `.tidy-card` around a list with its toolbar (`.tidy-card-tools`) and count, `.tidy-list` around views that are no list | add page margins or a width cap |
| Figures at the top | `<StatRow>` (`StatRow.tsx`) | build tiles by hand |
| Sections of a page | `<Tabs>` (`kit.tsx`) | use `.segmented`, which switches a view or filter |
| Search and filters | `<Toolbar>`, `<ToolbarSearch>`, `<ToolbarSelect>` (`Toolbar.tsx`) | put labels above toolbar controls |
| A list | `<DataTable compact>` (`kit.tsx`) | write a `<table>` or let cells wrap |
| A list of people | `<DataTable compact="people">` with `PersonCell`, `PeopleChip`, `ContactLinks` (`PeopleTable.tsx`) | make another person row |
| Status | `Badge`, `StatusBadge` (`kit.tsx`) | fill a capsule with the status colour |
| Money or a category | `MoneyTable` (`views/finance/pieces.tsx`), `CategoryDot`, `Progress` | shorten a figure in a table |
| A record or its form | `<Drawer popup>` (`Drawer.tsx`); a person: `<PersonDrawer>` | open a side panel over another |
| A question before something hard to take back | `useAsk` (`components/ask.tsx`): the button names the action, the safe button has the focus | call `confirm`, `alert` or `prompt` (ESLint) |
| A form in the middle of the page, or an import | `<Drawer kind="dialog">` | open a side panel for a question |
| Form fields | `<Field>` with `describe()` (`kit.tsx`) inside `.fields` | leave an error away from its field |
| Extra fields | `<Folds>` of `<Fold>` (`Fold.tsx`) | hide a field that has an error |
| A setting that saves at once | `<Switch>` (`SetupShell.tsx`) | use it for a choice saved with a form: that is a checkbox |
| Teams | `<TeamPicker>` (`TeamPicker.tsx`) | write another team list |
| More actions on a row | `<RowMenu>` (`people.tsx`) | line up more than a few buttons |
| Loading, empty, error | `<Async>`, or `<Loading>`, `<Empty>`, `<ErrorState>` (`states.tsx`) | show a blank page or a bare spinner |
| A message | `<Notice>` (`states.tsx`); a failed save in a panel: `<Failed>` (`panel.tsx`) | make an error disappear by itself |
| Long text | `<RichText>`, `<RichTextView>` (`richtext/`) | use a plain `textarea` for a description |
| Charts | `components/charts.tsx`, `views/analytics/charts.tsx` | add a chart library or a second scale |
| A Home widget | `<WidgetCard>`, `<WidgetEmpty>`, `<WidgetState>` (`widgets/shell/`) | give a widget its own frame or scrollbar |
| A setup flow | `SetupShell.tsx` ([Setup ledger](#setup-ledger)) | use it for an everyday page |

Components without a folder are in `ui/components/`.

## Tokens and contrast

`AppLayout` loads the shared sheets that `styles/app.css` lists. Every rule is in a layer, and a later layer wins
whatever a rule's weight: `tokens`, `base`, `components`, `features` (`layouts/LayerOrder.astro`). Use tokens
instead of literal colours, sizes, shadows or durations; their values are in `tokens.css`, and the Home grid's own
are in `home-grid.css`. No CSS framework and no fonts from another origin.

- **Themes.** `:root[data-theme]` is `light` or `dark`; the system setting is turned into one of them before the
  first paint and whenever it changes. Dark is its own neutral palette, not an inversion: a token that differs in
  dark goes in the `dark` block.
- **Density.** `data-density="compact"` reduces padding and gaps, never text.
- **Surfaces.** `--bg` is the page, `--surface` a card or panel, `--sunken` a recessed area, `--hover` a hovered row.
  `--line` separates; `--control` is the edge of something you can operate.
- **Text** is `--text` or `--muted`. `--positive`, `--negative`, `--attention` and `--info` carry meaning only.
- **Categorical colour.** `data-hue` sets `--hue` from the `--c-*` palette for dots, bars, icons and tints
  (`--tint`). Text beside a mark keeps a text token. `lib/colors.ts` decides which hue a status, budget category or
  person has, so the same thing has the same colour everywhere.
- **Yellow** (`--brand`) is decoration: the active navigation edge, the inner focus line, resize handles, the current
  setup step, the mark on a setting that search found and the storage meter in Settings. Never text, a button fill or
  the only sign of a state.
- **Type.** System sans, tabular figures in numeric columns, `--mono` only for codes and secrets. Work pages take
  sizes from `--fs-12` to `--fs-28`, page titles `--title-size`. Nothing meant to be read goes under 12px. Playfair
  Display (`--font-display`) appears only in `.state--brand`, the first-run empty state on `--paper`. No uppercase
  headings, except the group labels in search.
- **Shape.** `--radius-card`, `--radius-control`, `--radius-overlay` and, on Home, `--radius-widget`. Circles are for
  avatars, dots and round controls.
- **Depth.** Cards have a hairline and the faint `--block-shadow`. Menus, popovers and pop-ups use
  `--overlay-shadow`; something held by the pointer uses `--block-lift`.
- **Spacing** steps: 4, 8, 12, 16, 20, 24, 32 and 40px.
- **Heights.** Buttons `--btn-h`, in a toolbar `--btn-h-tool`, in a list `--btn-h-small`. Controls `--ctl-tool` in a
  toolbar and `--ctl-form` in a form. On phones the main controls are 44px, toolbar controls 40px, and form text is
  16px so that iOS does not zoom.

**Contrast.** Text needs 4.5:1 on the surface it sits on (3:1 for large text), and control edges and marks need 3:1.
Muted text is the tightest: on `--hover` 4.86:1 in light and 5.94:1 in dark, on a hue tint down to 4.85:1 (light blue)
and 5.67:1 (dark green). Check those first when a neutral or a hue changes. Separators may be fainter, so they are
never the only sign of a control. Disabled controls are exempt, but say in words why something is not available.
Avatar initials are below 4.5:1, so an avatar always has the full name beside it or as its label.

`scripts/contrast.test.mjs` (`npm run test:scripts`) checks the ratios on the colours in `tokens.css`. Add
the pair when text or a mark goes on another surface.

**Focus.** One ring everywhere (`:focus-visible` in `base.css`): 2px of ink, 3px out, with a yellow line inside. A
control may move the ring but not recolour or remove it. A row or menu item draws it inside its edge, without the
yellow line. A heading that takes focus from code may hide it. Text you write straight on the page shows 2px of ink
instead: beside the rich-text editor, under the meeting editor's lines. A rich-text checkbox (`.rt-check`) has the same
ring, and so has the setting that a search in Settings found (`[data-found]`), further out.

**Motion** explains a change and is short: `--dur-1` to `--dur-3`, `--ease-out`. Animate `transform` and `opacity`;
fold rows and hover backgrounds are the exceptions. `base.css` removes every animation and transition under
`prefers-reduced-motion`; motion started by a script must check `reducedMotion()` (`components/motion.ts`). No state
may depend on an animation having run.

## Layout

| Window | Shell |
|---|---|
| 1100px and wider | sidebar, 232px by default; it resizes and folds to a rail |
| 768 to 1099px | 64px icon rail; every link keeps its name and tooltip |
| 767px and under | sticky 52px top bar, navigation in a sheet over a scrim |

- `.main` fills the window beside the sidebar and has the page margins. What is read rather than scanned keeps a
  centred column: a member's profile 760px, a record's own page 880px.
- Prefer container queries where the sidebar changes how much room a part has: tables, Home and the board use them.
- Lists are as long as their rows and scroll with the page. Only tabs, boards and scroll panes may scroll sideways.
- `.skip-link` targets the main content. The active link has `aria-current="page"`.
- Search is a native dialog (`.palette`), opened with Ctrl or Cmd+K.

## Tidy

The shared look of pages that list records, and of the forms that edit them. The styles are in `styles/` (`page-card.css`,
`toolbar.css`, `compact-table.css`, `record-popup.css`, `fields.css`, `folds.css`) and apply only under the classes named here. Home and Calendar do not use it.

The order on a page is header, figures, tabs, toolbar, list. Finance's figures change with the tab and still go above
the tabs.

### Page header

- `AppLayout` draws `header.page-header` from `title`, so the title is there before any data. Buttons every officer
  has go in the `actions` slot; those that depend on the person or on loaded data go in `<PageActions>`.
- The title and the Calendar's month share the `--title-*` tokens: size, weight, spacing and distance from the top.
  Buttons sit on the title's middle line, and go below it only where they don't fit beside it.
- Home's greeting takes the title's place at the same size, or smaller where one line needs it.
- A button that is only an icon on phones is `.btn--icon-phone`, with its words in a `span`.
- Calendar draws its own title with `ownHeader`, because the title is the month. A member's profile has its own too.

### Figures row

- `<StatRow>` takes three or four tiles: label, figure, one line of small print. Four across from 1100px, two by two
  below that; on phones a third tile of three fills the row.
- The small print is cut off, not wrapped: keep it to about 24 characters.
- A tile may be a link or a filter (`pressed`). `<Loading tiles>` holds the same space while data loads.

### Toolbar

- Search first, then `.segmented` or selects, then what belongs at the right in `end`, such as a view switch.
- The search label is visually hidden and the placeholder says what is searched. The first option of a select names
  the filter ("All years").
- Pass filters as `filters={{ id, controls, on, clear, fold }}`: phones put them behind one Filters button that says how
  many are on, and Escape folds them and returns the focus. `clear` draws "Clear filters".
- `note` is a short muted line, such as the last sync, hidden on phones. A failed or stale sync also needs a full
  `Notice` above the list.
- Filters, tabs, views and open records live in the query string.

### Compact table

- `compact` gives one line per cell with an ellipsis, a sticky header and fixed column widths. Rows are `--row-h`;
  lists of people use `compact="people"`, `--row-h-people` and a 32px avatar.
- Give each column a `width` (a share such as `27%`, or a fixed `96px`) and a `title` with the full text. No column
  grows past 480px; room that is left stays empty after the last one.
- `hideUnder` (620, 760 or 1000) measures the table, not the window. Hide secondary columns only: an amount or a
  status stays.
- On phones a row is the `primary` cell over `phoneLine(row)`, with the columns marked `phone: 'figure'` and
  `phone: 'status'` at the right.
- `onOpen` makes the row clickable. The name stays a real link or button, and controls in the row keep their clicks.
- Numbers use `num`: right-aligned, tabular, never cut off. `sortHeaders` and `sortBy` add sorting with `aria-sort`.
- `groups` draws several collapsible lists in one table. Every table has a `caption`.
- `.list-foot` holds the count, and paging where there is some. A filtered list with no rows says so and offers to
  clear the filters; a list with no records at all says what to do first.

### Record pop-up

- `<Drawer popup>` opens in the centre, 680px wide, or 760px with `size="lg"`. Its header has "In the centre" and "At
  the side"; the choice is kept for every pop-up in that browser. Switching keeps what was typed.
- At the side it resizes from 380px to 85% of the window by dragging or with the arrow keys, and each panel remembers
  its width. Double-click resets it.
- With `record`, the query parameter that names the record, it also opens as a full page: from its button, with Ctrl
  or Cmd+Enter, or by dragging past 85%. That page starts with a link back to the list, Copy link and Open in side
  panel.
- Phones show a full-screen sheet without these choices.
- It is a native dialog labelled by its heading. Focus goes in on open and back to the opener on close. Escape and a
  click outside close it, unless `dismissible` is off while something saves.
- `<PersonDrawer>` is the same for a person: name, facts, contact buttons, then tabs. Pass `popup` for the centred form.

### Forms

- Add `flush`, and put `<DrawerBody>` (the only part that scrolls) and `<DrawerFoot>` inside
  `<form class="drawer-form">`. `<DrawerTools>` puts an actions menu in the header; `.drawer-foot-note` is the line
  beside the buttons.
- `.fields` stacks fields; `.fields-2` puts two side by side, `.fields-when` a date with its times. Labels are always
  visible.
- Everyday forms do not mark fields as optional. Saving names what is missing under its field, and the first mistake
  takes the focus (`useFirstMistake`). `describe()` links the hint and the error and sets `aria-invalid`. Setup and
  profile forms write "(required)" (`.field-req`), never an asterisk.
- Write a hint only where someone can't guess. A control that can't be used says why beside it.
- `<Fold>` shows in `summary` what is inside, open or closed. Pass the form's errors as `openOn` while one is in that
  section. A closed section keeps its values and leaves the tab order.
- `<TeamPicker chips>` draws teams as toggles that are still checkboxes. `blockedReason` says why one can't be chosen.
- `.choice` cards are native radios or checkboxes with a title and a line of help. Files use `<FileInput>` and
  `<PickedFiles>`, which keep a real, focusable input.

**Unsaved changes.** `useDrawerForm(dirty, saving)` returns `close` and `leave(go)`. While `dirty`, Close, Escape, a
click outside, Cancel, Back and `navigate()` ask "Leave without saving?", with the focus on Keep editing. Closing the
tab asks in the browser's words. Use `leave` for anything in the form that goes elsewhere; `setParams()` never asks.
Pass `saving` while a record is being created and make `DrawerBody` `inert`: the form then neither closes nor takes
typing. Say "saved" only while nothing is unsaved. A failed save keeps what was typed.

### Other shared parts

- **Badges.** Pending is attention, approved or settled positive, denied or failed negative, draft neutral.
  `.badge--off` is a hollow ring for "Not set".
- **Chips.** `.chip` is a filter button. `PeopleChip` is a tinted label for a person's role or type, with a dot and
  text in the text colour.
- **Notices.** `Notice` is an alert when negative and a polite status otherwise. Toasts are for results that need no
  answer, or for Undo.
- **Charts.** One scale for each chart, direct labels, and the same numbers in text or a table. A second line is also
  dashed, so that colour is not the only difference.
- **Line handle.** An editable `RichText` has a grip beside the current line. Drag it to move the line; click, Enter
  or Space opens its menu. Alt+↑ and Alt+↓ move the line, and Escape puts a dragged line back.
- **Ledger table.** `table.dt.dt--ledger` is for a short list edited in place: a hidden caption, scoped headers and
  `data-label` on every cell. Row actions are `.row-actions` of `.linkish` buttons whose labels name the row. A form
  opens as the next row (`td.dt-panel` > `.ledger-panel`). Below 640px each row is a labelled record.
- **Commands** for a server are `.cmd`: mono, and they wrap anywhere.

## Home

Files: `ui/widgets/` (`grid/home-grid.css`, `shell/widget.css`), `styles/cards.css`.

**Add a widget** in `widgets/catalog.ts` (title, sizes, default size, icon, accent, link) and its component in
`widgets/registry.ts`. The first layout is `widgets/defaultLayout.ts`; it must match the server's default in
`server/internal/api/preferences.go`.

**Grid.** Sizes are blocks, width × height: `1x1`, `2x1`, `1x2`, `2x2`, `4x1` (unused so far), `4x2`. The width of
Home decides the columns: two below 600px, otherwise four to ten. Between 600 and 959px a 2×2 widget takes the full
row and a 1×2 widget becomes 2×1. Later small widgets fill holes. There are no dashed borders on Home.

**Card.** `WidgetCard` draws the icon chip, title, optional `aside` and `foot`.

- The whole card is one link, stretched from the title (`.wc-link::after`). Never wrap a card in an `<a>`: rows and
  buttons inside sit above the link and open their own item. A card without a link is `.wc--nolink`.
- A body never scrolls. `FitList` shows the rows that fit and ends with "+n more". Rows (`Row`, `Meta`) have no
  column headings.
- Each size shows more, not larger: 1×1 is one figure and a line, larger sizes add lists, charts and breakdowns.
- An empty widget is its icon and one line. A widget that could not load offers Retry inside the card.
- Synced widgets have more states, without Retry: "Not connected yet"; "Waiting for first sync"; "Sync unavailable"
  when the sync failed and there is no data; and the last snapshot marked "Stale" when the sync failed or is over 36
  hours old.
- Accents follow the subject: events blue, finance green, requests amber, people and reflections violet, check-in and
  performance teal, activity and security coral. The icon tells apart widgets that share one.
- Content follows permissions. Without `approve_purchases`, My actions is "My open requests". Without
  `audit_log_and_tokens`, Activity is "Latest requests" and links there. Without `organization_settings`, the Links card
  has no card link and leaves out links that are not set; each link still opens.

**Calendar widget.** It shows this week, or this month at 4×2, and has no controls. A chip opens its own item. The
month is fetched once, so a new size never blanks it.

**Edit mode.** The bar has Add widget, Cancel and Done. Contents are inert.

- Drag anywhere on a tile after 4px; the card lifts and the cells it can land on are shown. Escape cancels.
- Edge and corner grips resize to the sizes the widget allows, and neighbours repack.
- By keyboard, the move handle takes the arrow keys, Home and End to move, and Shift with an arrow to resize. Moves are
  announced ("Recent events, position 3 of 10").
- Remove needs no confirmation: "Widget removed" offers Undo.
- Add widget opens `dialog.blk-gallery`. A new widget gets its smallest size in the first free spot and moves nothing.
- Done saves to `PUT /api/me/prefs`. A widget the page doesn't know is kept and shows as
  "Unavailable widget" while editing.
- A layout in the old format (`S`, `M`, `L` or `kpis`) is converted on load and saved once. Any other load writes
  nothing. If that save fails, Home says so: choose Edit home, then Done, to save it again.

**Entrance.** Once per browser session, tiles fade up and figures and charts draw in. `CountUp` renders the final
text first. It never plays under reduced motion.

## Events

- The list, month and week share one toolbar, with no figures above them.
- The list is a timeline of the events ahead, by month, with a mark at today. A draft's dot is open and a date still
  open has a dashed one.
- "To wrap up" and "Not ready yet" stand beside it, above it on tablets. A phone shows only "To wrap up". An empty box
  is not drawn. An event that is over waits in "To wrap up" for its guest list, or until someone says it has none.
- "Completed" and "Cancelled" are folded at first, and each browser remembers what was opened. A search opens the
  groups it finds something in, without changing that.
- Registered, checked in and reflected are separate counts.
- `.cal` (`ui/views/events/calendar-grid.css`) draws month and week. On phones the month shows dots with an agenda below, and the
  week becomes the agenda. A draft is outlined and a tentative range dashed.
- The form puts name, date, place, lead and host teams first, then the folds Details, Budget and Design request, then
  the description. On Luma Free the Luma link or No Luma stays in view, because a new event needs one of
  them. On Luma Plus the choice is in Details, and without a Luma plan there is none.
- An end earlier than the start means the next day, and the form says so. Only the current lead or someone with
  `organization_settings` can change the lead; only the host or someone who handles design requests can say that no
  design is needed. A control that is off for that reason says why.
- An event has no budget figure of its own: Budget lists its purchase requests. An unsaved event says to save first.
- A saved event opens in the pop-up. Edit and the Luma page are buttons; handoff kit, design, purchase, import and
  delete are in its menu.
- A linked Luma address means that the address is saved, not that guests sync. The delete question says that the
  Luma event is separate.
- CSV import shows a preview and its row errors before anything is saved.

## Calendar

`/calendar` has its own look, scoped to `.orgcal`, with its views and sheets in `ui/views/calendar/`.

- The month is the page title, large, with no frame around the grid. The toolbar has Today, ‹ ›, the Week, Month and
  Agenda pill (`ViewSwitch`) and an ink Create button that offers an event or a deadline.
- The left panel is a card with a small month and the calendars; it folds to a rail. Calendars toggle with check
  circles: filled is shown, an empty ring hidden, and an overlay is a coloured ring.
- An item is a tint of its calendar's hue with a dot and dark text. Overlays are outlined, tentative items dashed, and
  a deadline has a flag instead of the dot. Overlapping items cascade.
- Empty time keeps the default cursor, though a click or drag there creates an item; only items show a pointer.
- An item and the meeting form open in a card anchored beside the item (`.oc-pop`), a bottom sheet on phones; never
  a side drawer. An answer shows as chosen only once it is saved.
- Phones open on the agenda until another view is picked. Their month is a grid of days with dots over the chosen
  day's list, and the week scrolls sideways beside fixed hours.

## Requests & Finance

Files: `ui/views/finance/` (shared parts in `pieces.tsx`, styles in `finance.css`).

- Tabs: Requests, Budgets, Reports, Fiscal periods (for purchase approvers). Each has figures, a toolbar and compact
  tables. With 1400px of room `.fin-split` puts two tables side by side.
- `MoneyTable` right-aligns figures and writes negatives in brackets and red. Totals are `tfoot` rows. When narrow, a
  row is its name and `lead` figure over the other figures, each with its column name; a column with `line` gets its
  own line. One- and two-column tables stay tables.
- Only purchase approvers edit budgets. Approvers can't approve their own request, and the panel says so.
- A request's number is in hidden text in the list, so search and screen readers find it.
- The request panel shows status and amount, then the decision or next step, then details, files and timeline.
- The new-request form keeps the total in its footer and the less common fields under "More details". After saving it
  opens the request.
- Closing and then locking a period are final: a closed period cannot reopen. Both say so and ask first, and neither is
  offered before the period has ended.

## Design board

Files: `ui/views/design/`, with `design-requests.css`. Lanes, filters and address parameters are in
[docs/frontend.md](../../docs/frontend.md).

- Order: figures, the week's row (`.thisweek`), toolbar, then board, list or My work, then upcoming events.
- Lanes are as tall as the tallest, so a card can be dropped anywhere in one. They go two by two in a narrow
  container, and phones show one lane at a time under `.board-tabs`.
- A card shows type, title, "High" when urgent, due date, event, designer and comment count. `.kanban-trouble` says
  in words what needs attention.
- Designers and owners move cards. A requester can only send their own card in review back to In progress, or approve
  it in its panel. Right after approving, Undo in the panel takes the approval back and returns the card to In review.
  Moving works by drag, by the drag handle on touch, by the card's menu, and by keyboard: Space picks
  up and drops, arrows choose a lane, Escape cancels, Enter opens. All follow `laneTarget` (`lib/design.ts`). While
  dragging, allowed lanes are outlined and refused ones fade and say why.
- A move offers Undo in its toast when the same person may move the card back. Only an owner can deliver without the
  requester's approval, and is asked first. A delivery shows a short
  burst of confetti, off under reduced motion.
- The request panel has one next step at the top, then facts, brief, files and comments.

## Officers, contacts and members

Files: `styles/people.css`, `styles/people-list.css`, `ui/components/person-drawer.css`, `ui/views/members/member-profile.css`.

- **Officers.** The directory groups officers and former officers in one table. Club support contacts are a card
  beside it from 1400px of room (`.officers-split`) and under it otherwise; the search covers both. Sign-in problems
  are one line that names each person.
- **Invitations.** The form is a pop-up. Discord message and Copy link are two choices, and at least one stays on. The
  result says "DM sent ✓", or gives the reason and leaves the link to copy.
- **External contacts.** Tabs are Everyone, Speakers, Mentors and Club support; someone who is several things is in
  each. The panel starts with Log outreach. "Last reached out" comes from the outreach log, not from profile edits.
- **Members.** Search and filters run on the server. An edit lists each changed field, old and new, before it is
  saved, and needs an audit note. If the sync failed, the last copy stays on screen with its date. While the member
  database is not connected, the page says so and editing is off.
- **Member profile** (`.profile`): one column with a back link, name and facts, a small figures row, a timeline by term
  and a folded About.
- Dangerous changes to a person or an account ask first and name who is affected.

## Buildspace + Launchpad

Files: `ui/views/buildspace/`, `styles/launchpad.css` (what the portal draws too). Behaviour is in
[docs/launchpad-cohorts.md](../../docs/launchpad-cohorts.md).

- Tidy page. People and projects show as Table or Cards, and projects also as Board, chosen at the end of the toolbar.
- `.bs-card` is an avatar or mark beside the name, then chips, then one line per fact. The track is a small mark with
  its name, never a coloured band.
- `.bs-lane` is a sunken column for each stage that reaches the bottom of the window; narrow windows scroll the lanes
  sideways.
- The builders' and mentors' portal (`/launchpad`, `ui/portal/`) uses the same tokens in a single
  1120px column without the sidebar.

## Analytics

Files: `ui/views/analytics/`, with `analytics.css`.

- Each view is a `<Card>` with a title, a legend and a `table` of the same numbers that folds out under it.
- `<Columns>` draws stacked columns, `<Points>` lines or dots. A mark links to the people it counts and has the same
  tooltip on hover and focus. A chart is one Tab stop; arrow keys move between its marks.
- Members are `--c-blue` and attendees `--c-amber` everywhere. The pair passes a colour-blind check on both surfaces;
  blue with teal does not in dark.

## Settings

Files: `ui/settings/` with `settings.css`, `ui/shell/SettingsHost.tsx`. The panels, who has them and what search
finds are in `lib/settingsPanels.ts`.

- Settings is a pop-up over the current page: groups and search on the left, one panel on the right, two screens on a
  phone. The gear, the profile name, Ctrl or Cmd+`,` and any `/settings#<panel>` link open it.
- **Add a panel** in `settingsPanels.ts` and `ui/settings/panels.tsx`. Its `id` is its address, so never rename one.
  Give it search words. A panel shows only to someone who can use something in it.
- Search covers panel names and the settings in them. A result for a setting opens its panel and closed section
  and marks it. A panel's name, or an action found in a menu, list or form ("Deactivate"), only opens the panel.
- Switches, theme and spacing save at once. Text fields use `useSettingsForm`: one bar offers Discard and Save, and
  leaving the panel, Back included, stays there and points at the bar. A secret shown once holds the panel with
  `useSettingsStep`.
- Escape closes an open menu, then clears the search, then on a phone goes back to the list, then closes. Back closes
  only the pop-up on top.
- In Teams, `manage_teams` adds, renames and removes. Changing a team's permission needs `admin` and holding that
  permission yourself.
- Opened by its own address there is no page under it: closing goes to Home.
- The audit log says each action in words (`ui/settings/panels/auditSentence.ts`). `scripts/audit-actions.test.mjs` fails on an
  action without a sentence.

## Setup ledger

Organization setup (`/org-setup`) and officer onboarding (`/onboarding`) share `SetupShell.tsx` and
`setup-shell.css` beside it: a top bar with the logo and the account, and one 760px column with the stepper, the step and its
footer. Only that column scrolls. A skip link goes to the step's heading.

- **Stepper.** Every step has a name and its state in words. A step already reached is a button, in onboarding once
  the required details are saved. Phones name only the current one.
- **`StepHead`** has "Step N of M", the heading, one short paragraph and a "Required:" line. Focus moves to the heading
  on every step change.
- **`StepSection`** is a heading over a hairline, with an optional action. Review steps list values in `.review-list`,
  with "Not provided" or "Not set" for an empty one, and until setup is finished an Edit action. It opens that
  step, whose buttons become "Save and return to review" and "Back to review".
- **`StepFoot`** has Back, "Save and finish later" and one main button, with a note that says where setup resumes. On
  phones the main button is first and full width, and controls are 44px.
- **`Switch`** writes On or Off beside its track. Its label names what is switched ("Events: Handles design requests").
- **Organization setup:** Organization, Teams, Connections (can be skipped), Review, Invite officers. The step shown
  is in the address (`?step=teams`). It resumes at the furthest step reached, or at an earlier one that lacks
  something required.
- **Onboarding:** Details, About you, Your role, Calendar & widgets, Review. The first three are one mounted form, so
  moving between them loses nothing typed. Two or more mistakes also get a summary. The browser's Back goes to an
  earlier step. How meetings arrive saves at once, but a new invitation address needs Save address. Widget choices save
  only on Finish setup; choosing none is valid. Someone who set up before keeps their Home layout unless they change
  the widgets here.
- **Save and finish later** saves progress and signs the person out. A new invitation address or widget choices not yet
  saved are lost. Onboarding left from Review resumes at Calendar & widgets.
- **A failed save** says why, keeps what was typed and lets the person try again.
- **After Finish setup** in organization setup, only the read-only Review and Invite officers stay open, Save and finish
  later is gone. In Review, Organization, Teams and Connections link to Settings for changes; an owner whose own profile
  is not complete sees a message instead of those three links, and goes on to the profile after Invite officers. The
  install checklist always has its own link to Settings, and never blocks finishing. Invite officers lists the
  invitations sent, and uses the same form as the Officers page.
- **Progress is saved on the server.** Both flows resume on any device, onboarding also after the invitation has
  expired. Never keep a phone number or birthday in browser storage.
- **An invitation that can't be used** has one screen for every reason (expired, replaced, another Discord account). It
  shows nothing about the invited person and says to ask for a new link.
- **Teams and connections** are ledger tables. Removing a team that is still in use asks which team takes its place. A
  saved secret is never shown or pre-filled. Only an owner changes connections. Saving tests the value first; Save
  anyway appears when that test fails, not after a failed Test on its own. A connection managed on the server says how
  to change it there.
- Steps never slide; in organization setup each one fades in. Wording is formal, specific and in sentence case: no jokes, exclamation marks or
  arrows in button labels.
- The welcome intro before onboarding (`ui/onboarding/`) is the one place with its own look and typeface. A press,
  a printable key, Enter or an arrow key starts it on its way out, Escape skips it, and other keys do nothing to it. It
  ends on the page's own ground.
