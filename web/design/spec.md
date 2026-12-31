# Design specification

How the dashboard looks and which shared part does which job. The code is the source of truth: styles are in
`web/src/styles`, components in `web/src/ui`. Paths below are relative to `web/src/` unless they start with
`web/`. Routes, builds, side panels and the Settings pop-up are in
[docs/frontend.md](../../docs/frontend.md).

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
| A short list edited in place | `table.dt.dt--ledger` ([Other shared parts](#other-shared-parts)) | use it for a page of records |
| Status | `Badge`, `StatusBadge` (`kit.tsx`) | fill a capsule with the status colour |
| Money or a category | `MoneyTable` (`views/finance/pieces.tsx`), `CategoryDot`, `Progress` | shorten a figure in a table |
| A record or its form | `<Drawer popup>` (`Drawer.tsx`); a person: `<PersonDrawer>` | open a side panel over another |
| A question before something hard to take back | `useAsk` (`components/ask.tsx`): the button names the action, the safe button has the focus | call `confirm`, `alert` or `prompt` (ESLint) |
| A form in the middle of the page, or an import | `<Drawer kind="dialog">` | open a side panel for a question |
| Form fields | `<Field>` with `describe()` (`kit.tsx`) inside `.fields` | leave an error away from its field |
| Files in a form | `<FileInput>`, `<PickedFiles>` (`forms.tsx`) | hide the input from the keyboard |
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

- **Themes.** The page is always `light` or `dark`, never "system". Dark is its own neutral palette, not an inversion:
  a token that differs in dark goes in the `dark` block.
- **Density.** `data-density="compact"` reduces padding and gaps, never text.
- **Surfaces.** `--bg` is the page, `--surface` a card or panel, `--sunken` a recessed area, `--hover` a hovered row.
  `--line` separates; `--control` is the edge of something you can operate.
- **Text** is `--text` or `--muted`. `--positive`, `--negative`, `--attention` and `--info` carry meaning only.
- **Categorical colour.** `data-hue` sets `--hue` for dots, bars, icons and tints (`--tint`). Text beside a mark keeps
  a text token. Take the hue of a status, budget category or person from `lib/colors.ts`, so the same thing has the
  same colour everywhere. Officers pick the hue of a contact type from `TAG_HUES`, which has four more.
- **Yellow** (`--brand`) marks the current place, a resize handle in use, the inner focus line, a setting that search
  found and the storage meter. Never text, a button fill or the only sign of a state.
- **Type.** System sans, tabular figures in numeric columns, `--mono` only for codes and secrets. Work pages take
  sizes from `--fs-12` to `--fs-28`. New text is 12px or larger; the smaller sizes in use today, mostly in calendars,
  widgets and avatars, stay as they are. Playfair Display (`--font-display`) appears only in `.state--brand`, the
  first-run empty state. No uppercase headings, except the group labels in search.
- **Shape.** `--radius-card`, `--radius-control`, `--radius-overlay` and, on Home, `--radius-widget`. Circles are for
  avatars, dots and round controls.
- **Depth.** Cards have a hairline and the faint `--block-shadow`. Menus, popovers and pop-ups use
  `--overlay-shadow`; something held by the pointer uses `--block-lift`.
- **Spacing** steps: 4, 8, 12, 16, 20, 24, 32 and 40px.
- **Heights.** Buttons `--btn-h`, in a toolbar `--btn-h-tool`, in a list `--btn-h-small`. Controls `--ctl-tool` in a
  toolbar and `--ctl-form` in a form. On phones buttons, tabs and form controls are 44px, those in a toolbar
  or the page's header 40px, and form text is 16px so that iOS does not zoom.

**Contrast.** Text needs 4.5:1 on the surface it sits on (3:1 for large text), and control edges and marks need 3:1.
`scripts/contrast.test.mjs` (`npm run test:scripts`) checks the ratios on the colours in `tokens.css`. Add
the pair when text or a mark goes on another surface. Separators may be fainter, so they are never the only sign of a
control. Disabled controls are exempt, but say in words why something is not available. Avatar initials are below
4.5:1, so an avatar always has the full name beside it or as its label.

**Focus.** One ring everywhere (`:focus-visible` in `base.css`): 2px of ink, 3px out, with a yellow line inside. A
control may move the ring or leave out the yellow line, but not recolour or remove the ink. A row or menu item draws
it inside its edge. A heading or region that takes focus from code may hide it. Text you write straight on the page
shows 2px of ink instead: beside the rich-text editor, under the meeting editor's lines.

**Motion** explains a change and is short: `--dur-1` to `--dur-3`, `--ease-out`. Animate `transform` and `opacity`;
fold rows and hover backgrounds are the exceptions. `base.css` removes CSS motion under `prefers-reduced-motion`;
motion started by a script must check `reducedMotion()` (`components/motion.ts`). No state may depend on an animation
having run.

## Layout

| Window | Shell |
|---|---|
| 1100px and wider | sidebar, which resizes and folds to a rail |
| 768 to 1099px | icon rail until someone widens it; every link keeps its name and tooltip |
| 767px and under | top bar, navigation in a sheet over a scrim |

- `.main` fills the window beside the sidebar and has the page margins. What is read rather than scanned, such as a
  member's profile or a record's own page, keeps a centred column.
- Prefer container queries where the sidebar changes how much room a part has: tables, Home and the board use them.
- Lists are as long as their rows and scroll with the page. Only tabs, boards and scroll panes may scroll sideways.

## Tidy

The shared look of pages that list records, and of the forms that edit them. The styles are in `styles/` (`page-card.css`,
`toolbar.css`, `compact-table.css`, `record-popup.css`, `fields.css`, `folds.css`) and apply only under the classes named here. Home and Calendar do not use it.

The order on a page is header, figures, tabs, toolbar, list. Finance's figures change with the tab and still go above
the tabs.

### Page header

- Buttons every officer has go in the `actions` slot, so they are there before any data; those that depend on the
  person or on loaded data go in `<PageActions>`.
- A button that is only an icon on phones is `.btn--icon-phone`, with its words in a `span`.
- Only Calendar, whose title is the month, and a member's profile draw their own title. Calendar's takes its size and
  place from the `--title-*` tokens, as every page title does.

### Figures row

- Three or four tiles: label, figure, one line of small print. The small print is cut off, not wrapped: keep it to
  about 24 characters.
- A tile may be a link or a filter (`pressed`). `<Loading tiles>` holds the same space while data loads.

### Toolbar

- Search first, then `.segmented` or selects, then what belongs at the right in `end`, such as a view switch.
- The placeholder says what is searched. The first option of a select names the filter ("All years").
- Pass filters as `filters`, not as children, so that phones can fold them, with `clear` while one is on.
- `note` is a short muted line, such as the last sync, hidden on phones. A failed or stale sync also needs a full
  `Notice` above the list.
- Filters, tabs, views and open records live in the query string.

### Compact table

- Give each column a `width` (a share such as `27%`, or a fixed `96px`), a `title` with the full text where a cell may
  be cut short, and the table a `caption`.
- `hideUnder` measures the table, not the window. Hide secondary columns only: an amount or a status stays.
- On phones a row is the `primary` cell over `phoneLine(row)`, with the columns marked `phone: 'figure'` and
  `phone: 'status'` at the right.
- With `onOpen` the whole row takes a click; the name is still a real link or button, for the keyboard.
- Numbers use `num` and are never cut off.
- `.list-foot` holds the count, and paging where there is some. A filtered list with no rows says so and offers to
  clear the filters; a list with no records at all says what to do first.

### Record pop-up

- Give `record`, the query parameter that names the record, when the record has a link of its own (`lib/records.ts`):
  the pop-up then also opens as a full page.
- Set `dismissible` off while something saves.
- `<PersonDrawer>` is the same for a person. Pass `popup` for the centred form.

### Forms

- Add `flush`, and put `<DrawerBody>` (the only part that scrolls) and `<DrawerFoot>` inside
  `<form class="drawer-form">`. `<DrawerTools>` puts an actions menu in the header; `.drawer-foot-note` is the line
  beside the buttons.
- `.fields` stacks fields; `.fields-2` puts two side by side. Labels are always visible.
- Everyday forms do not mark every field as required or optional: saving names what is missing under its field, and the
  first mistake takes the focus (`useFirstMistake`). Setup and profile forms write "(required)" (`.field-req`), never an
  asterisk.
- Write a hint only where someone can't guess. A control that can't be used says why beside it.
- `<Fold>` shows in `summary` what is inside, open or closed. Pass the form's errors as `openOn` while one is in that
  section.

**Unsaved changes.** A form in a pop-up calls `useDrawerForm(dirty, saving)`, so that closing it asks before typed text
is lost. Use its `leave(go)` for anything in the form that goes elsewhere; `setParams()` never asks. Pass `saving` while
a record is being created and make `DrawerBody` `inert`: the form then neither closes nor takes typing. Say "saved" only
while nothing is unsaved. A failed save keeps what was typed.

### Other shared parts

- **Badges.** Pending is attention, approved or settled positive, denied or failed negative, draft neutral.
  `.badge--off` is a hollow ring for "Not set".
- **Chips.** `.chip` is a filter button. `PeopleChip` is a label for a person's role or type.
- **Notices.** Toasts are for results that need no answer, or for Undo. Anything else is a `Notice`.
- **Charts.** One scale for each chart, direct labels, and the same numbers in text or a table. A second line is also
  dashed, so that colour is not the only difference.
- **Ledger table.** `table.dt.dt--ledger` has a hidden caption, scoped headers and `data-label` on every cell, which
  names it on phones. Row actions are `.row-actions` of `.linkish` buttons whose labels name the row. A form opens as
  the next row (`td.dt-panel` > `.ledger-panel`).
- **Commands** for a server are `.cmd`: mono, and they wrap anywhere.

## Home

Files: `ui/widgets/` (`grid/home-grid.css`, `shell/widget.css`), `styles/cards.css`.

**Add a widget** in `widgets/catalog.ts` and its component in `widgets/registry.ts`. Its sizes are
`WidgetBlockSize` values. An `id` is saved in people's layouts, so never rename one. Only a change to the first layout
(`widgets/defaultLayout.ts`) needs the same change in `defaultWidgets` in `server/internal/api/preferences.go`.

**Card.** `WidgetCard` draws the icon chip, title, optional `aside` and `foot`.

- The whole card is one link, stretched from the title. Never wrap a card in an `<a>`: rows and buttons inside sit
  above the link and open their own item.
- A body never scrolls. `FitList` shows the rows that fit and ends with "+n more". Rows (`Row`, `Meta`) have no
  column headings.
- Each size shows more, not larger: 1×1 is one figure and a line, larger sizes add lists, charts and breakdowns.
- An empty widget is its icon and one line. A widget that could not load offers Retry inside the card.
- A synced widget says "Not connected yet", "Waiting for first sync" or "Sync unavailable", without Retry, and marks an
  old snapshot "Stale".
- Accents follow the subject: events blue, finance green, requests amber, people and reflections violet, check-in and
  performance teal, activity and security coral. The icon tells apart widgets that share one.
- Content follows permissions: someone who can't see a widget's usual content gets what they can see, under a title and
  a card link that fit it ("Latest requests" instead of "Recent activity"), or no card link.

**Calendar widget.** It has no controls. The month is fetched once, so a new size never blanks it.

**Edit mode.** Whatever the pointer does, the move handle does by keyboard, and moves are announced. Removing a widget
needs no question, because it offers Undo. Keep a widget the page doesn't know. Loading Home never saves the layout,
except once to convert an old one.

**Entrance.** Once per browser session, and never under reduced motion.

## Events

- The list, month and week share one toolbar, with no figures above them.
- An event that is over waits in "To wrap up" for its guest list, or until someone says it has none.
- Registered, checked in and reflected are separate counts.
- The form keeps what a new event needs in view, above the folds. So on Luma Free the Luma link or No Luma is there; on
  Luma Plus the choice is in Details.
- A linked Luma address means that the address is saved, not that guests sync. The delete question says that the
  event stays on Luma.

## Calendar

`/calendar` has its own look, scoped to `.orgcal`, with its views and sheets in `ui/views/calendar/`.

- An item is a tint of its calendar's hue with a dot and dark text. Overlays are outlined, tentative items dashed, and
  a deadline has a flag instead of the dot.
- Empty time keeps the default cursor, though a click or drag there creates an item; only items show a pointer.
- An item and the meeting form open in a card anchored beside the item (`.oc-pop`), a bottom sheet on phones; never
  a side drawer. An answer shows as chosen only once it is saved.

## Requests & Finance

Files: `ui/views/finance/` (shared parts in `pieces.tsx`, styles in `finance.css`).

- In tables, write amounts with `money()` (`pieces.tsx`): negatives are in brackets and red. The `lead` of a `MoneyTable`
  is the figure that stays beside the name when there is little room.
- A request's number is in hidden text in the list, so search and screen readers find it.
- The request panel shows status and amount, then the decision or next step, then details, files and timeline.
- Closing and then locking a period are final. Both say so and ask first.

## Design board

Files: `ui/views/design/`, with `design-requests.css`. Lanes, keyboard, filters and address parameters are in
[docs/frontend.md](../../docs/frontend.md).

- Order: figures, the week's row (`.thisweek`), toolbar, then board, list or My work, then upcoming events.
- Lanes are as tall as the tallest, so a card can be dropped anywhere in one.
- Every way to move a card (drag, menu, keyboard) follows the same rules (`lib/design.ts`). While dragging, a lane that
  refuses the card says why.
- A move offers Undo when the same person may move the card back.
- The request panel has one next step at the top, then facts, brief, files and comments.

## Officers, contacts and members

Files: `styles/people.css`, `styles/people-list.css`, `ui/components/person-drawer.css`, `ui/views/members/member-profile.css`.
What each page holds is in [docs/frontend.md](../../docs/frontend.md#people-pages).

- **Officers.** Sign-in problems are one line that names each person.
- **Invitations.** Discord message and Copy link are two choices, and at least one stays on. The result says "DM sent ✓",
  or gives the reason and leaves the link to copy.
- **External contacts.** Someone with several types is in each tab. A type's color is one of ten named swatches
  (`TAG_HUES`), never the only sign: the name is always beside it. "Last reached out" comes from the outreach log,
  not from profile edits.
- **Members.** An edit lists each changed field, old and new, before it is saved, and needs an audit note.
- Dangerous changes to a person or an account ask first and name who is affected.

## Buildspace + Launchpad

Files: `ui/views/buildspace/`, `styles/launchpad.css` (what the portal draws too). Behaviour is in
[docs/launchpad-cohorts.md](../../docs/launchpad-cohorts.md).

- Tidy page. Cards are `.bs-card`, the board's stages `.bs-lane`. The track is a small mark with its name, never a
  coloured band.
- The builders' and mentors' portal (`/launchpad`, `ui/portal/`) uses the same tokens in a single column without the
  sidebar. Of the shared sheets it loads only those in `styles/core.css`.

## Analytics

Files: `ui/views/analytics/`, with `analytics.css`.

- Each view is a `<Card>` with a title, a legend and a `table` of the same numbers that folds out under it.
- A mark links to the people it counts and has the same tooltip on hover and focus.
- Members are `--c-blue` and attendees `--c-amber` everywhere: colour-blind readers can tell the pair
  apart in both themes. Do not pair blue with teal: with tritanopia they look almost the same.

## Settings

Files: `ui/settings/` with `settings.css`, `ui/shell/SettingsHost.tsx`. How the pop-up opens, searches, saves and closes
is in [docs/frontend.md](../../docs/frontend.md#settings-pop-up).

- **Add a panel** in `lib/settingsPanels.ts` and `ui/settings/panels.tsx`. Its `id` is its address, so never rename one.
  Give it search words. Offer it only to someone who can use something in it.
- Switches, theme and spacing save at once. Text fields use `useSettingsForm`, so that one bar offers Discard and Save.
  A secret shown once holds the panel with `useSettingsStep`.

## Setup ledger

Organization setup (`/org-setup`) and officer onboarding (`/onboarding`) share `SetupShell.tsx` and
`setup-shell.css` beside it: a top bar, and one column with the stepper, the step and its footer.

- **Steps.** Every step has a name and its state in words. `StepHead` says in one short paragraph what the step is for,
  then what is required. Focus moves to its heading on every step change.
- **Review** lists values in `.review-list`, with "Not provided" or "Not set" for an empty one, and until setup is
  finished an Edit action. It opens that step, whose buttons become "Save and return to review" and "Back to review".
- **`StepFoot`** has Back, "Save and finish later" and one main button, with a note that says where setup resumes.
- **`Switch`** labels name what is switched ("Events: Handles design requests").
- **Leaving.** Progress is saved on the server, so both flows resume on any device, onboarding also after the invitation
  has expired. Never keep a phone number or birthday in browser storage. "Save and finish later" signs the person out;
  in onboarding, a new invitation address or widget choices not yet saved are lost.
- **A failed save** says why, keeps what was typed and lets the person try again.
- **After Finish setup** in organization setup, changes are made in Settings. The install checklist never blocks
  finishing.
- **An invitation that can't be used** has one screen for every reason. It shows nothing about the invited person and
  says to ask for a new link. A group invite's link that can't be used shows only the visitor's own email.
- **Connections.** A saved secret is never shown or pre-filled. A connection managed on the server says how to change it
  there.
- Wording is formal, specific and in sentence case: no jokes, exclamation marks or arrows in button labels.
- The welcome intro before onboarding (`ui/onboarding/`) is the one place with its own look and typeface
  ([docs/frontend.md](../../docs/frontend.md#onboarding-hello-screen)).
