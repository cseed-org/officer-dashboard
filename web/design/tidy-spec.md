# Tidy: build spec

Approved version 1 ("Tidy") of `web/design/mockups/v1-round2/index.html`. Open it, pick **1**, and press
**Beside today** to compare. The exact mock-up rules are in `mockups/v1-round2/versions.css` ("Shared by all
three" and "1. Tidy"; ignore the `data-v="2"` and `"3"` rules).

Nothing here changes the font, colours, radii, sidebar, logo, page titles, Home or Calendar. Every colour
below is an existing token, so light and dark both work without new values.

## 0. New tokens

Add to `:root` in `web/src/styles/tokens.css`:

| Token | Value | Phone (≤767px) | Used by |
|---|---|---|---|
| `--ctl-tool` | `32px` | `40px` | search, selects, segmented controls in a toolbar |
| `--ctl-form` | `36px` | `44px` | fields inside forms (today's height) |
| `--row-h` | `38px` | two-line row, min `56px` | compact table rows |
| `--row-head-h` | `32px` | header hidden | compact table header |

Phone rules below use `max-width: 767px` (today's table and people breakpoints are 600 and 640).

## 1. Page header: `PageHead` (`kit.tsx`), `.page-header` (`components.css:27`)

- `margin-bottom`: 32px → **16px** (phone 12px).
- Page actions sit in the header row, right aligned, 8px apart. On Requests & Finance this moves
  "new request" up from the tabs row.
- Labels are in sentence case everywhere: Requests & Finance still has "new request", "any status",
  "needed by". Write "New request", "Any status", "Needed by".
- Phone: buttons 40px high, 12px side padding; secondary actions that don't fit (Import CSV) are hidden.

## 2. Tabs: `Tabs` (`kit.tsx`), `.tabs/.tab` (`components.css:74-76`, `484-487`)

- Tab 36px high (phone 42px), `padding: 0 12px`, 13px text. Keep `.tab-indicator`.
- The line under the tabs runs the full page width; 16px below it (phone 12px).
- Hover: text goes from `--muted` to `--text`. Phone: the row scrolls sideways to the screen edges.

## 3. Figures row: `StatRow`, `StatTile` (`StatRow.tsx`), `.stat-tiles` (`components.css:684`)

| | Today | Tidy |
|---|---|---|
| Height | about 124px | **56px** |
| Gap between tiles | `--gap` 24px | **12px** (phone 8px) |
| Space below | 24-32px | **16px** (phone 12px) |
| Padding | 16px | **10px 14px** (phone 9px 12px) |
| Radius | 16px | `--radius-card` (12px) |

- Grid in each tile: `24px chip | label over small print | number`, 10px column gap, no row gap.
- Label 13px/18px, weight 600. Small print 12px/16px, `--muted`, one line.
- Number 22px, weight 500, `letter-spacing: -.03em`, tabular figures, right aligned and centred on both
  lines. Alert number uses `--negative`, as today.
- At 1400px and below, the number sits on the label's line (line-height 18px) and the small print runs
  underneath it, so "$794.90 of $14,300.00" is never cut.
- Phone: 2 × 2, no chip, number 20px. Three tiles: the last one spans both columns, as today.
- Keep: link tiles, pressed state, loading skeleton, count-up, hover.
- `StatRow` is shared by Finance, Events, Design, Buildspace and Settings, so all five change at once.
  Home's own tiles must not change: scope to `.stat-tiles .stat-tile`, not `.wc`.

## 4. Toolbar

Replaces `.people-tools` (`people.css:19`), Finance's filter rows and the Events search block. One
component, one row: **search, filters, then sort or note at the right**. `display: flex; flex-wrap: wrap;
align-items: center; gap: 8px`.

- **All controls are 32px high** (`--ctl-tool`), 13px text, `--radius-control`, border `--line`. Hover:
  border `--control`. In forms the border stays `--control`.
- **Search** (`PeopleSearch`): 240px wide, 14px search icon 10px from the left, text starts at 30px.
  No visible label: keep the label as `.visually-hidden`. Placeholders: "Name or email", "Title, vendor or #",
  "Name or location".
- **Select**: today's `.select--quiet` size with a 12px chevron icon 10px from the right. No label above;
  the first option names the filter ("All campuses", "All years", "Everyone") and the real label is
  `.visually-hidden`. When a filter is set: border `--text`, weight 500.
- **Segmented** (`.segmented/.segment`): 32px outside, 26px segments, 12px side padding.
- **Clear filters**: a `.linkish` button, only there while something is set.
- **Right side**: sort select (Finance), or 12px muted text. The Members sync status ("D1 membership mirror,
  Synced daily, last…") becomes "Synced Dec 9, 6:00 AM" here, replacing `.people-status`. A failed or stale
  sync still needs its full notice above the list.
- **Inside a card** (Members): `padding: 10px 12px` with a `--line` border below. **Not in a card** (Finance,
  Events): 10px between toolbar, chips and table.
- **Status chips** (`.chip`): own row below the toolbar, 28px high, 10px side padding, 6px apart.
- **Phone**: search plus a "Filters" button (`sliders` icon, 40px) on one row. Filters opens a two-column
  grid of the selects under it (`aria-expanded`, `aria-controls`). Search text is 16px so iOS doesn't zoom.
  Chips are 34px and scroll sideways to the screen edges.

## 5. Compact table

Replaces both `.people-table` (`people.css:40-59`) and `.bs-table` (`bs-table.css`). Change the two
stylesheets in place, or move `DataTable bs` and `PeopleGroup` onto one class.

| | `.bs-table` today | `.people-table` today | Tidy |
|---|---|---|---|
| Row height | 80px | 53-63px | **38px** |
| Header | 12px 14px, 11px text | sortable, 13px | **32px, 12px text, weight 500, `--muted`** |
| Cell padding | 16px 14px | 10px 12px | **0 10px** (0 8px when the list is under 1000px wide) |
| Text | 12px | 14px | **13px** |
| Avatar | none | 32px | **24px, 10px initials, 10px gap** |
| Layout | auto | fixed | **fixed, with column widths** |

- **One line per row**: `white-space: nowrap`, ellipsis, full text in `title`. Row line is `--line` at 70%.
- **First and last cell** line up with the toolbar: 16px in a card, 10px when not in a card.
- **First column** is the record's name as a button or link: weight 500, underline on hover.
- **Numbers** right aligned, tabular figures, never shortened.
- **Hover**: row background `--sunken`, `--dur-1`. Drop the rounded hover ends in `people.css:57-58`. The whole
  row still opens the record.
- **Header** is sticky. Keep the sort buttons (`.people-sort`) and `aria-sort`; the mock-up doesn't draw them.
- **Footer** (`.people-foot`): 44px, 12px muted. Left: "1–25 of 214" or "14 requests · $2,184.53 total".
  Right: Previous and Next as `.btn--small`. The "Members 214" group heading goes; keep headings where a page
  really has several groups.
- **Nothing found**: "No members match." and a small "Clear filters" button, 48px padding.

**Columns** (share of width):

- Members: Name 26, UW email 25, Major 19, Grad year 9 (number), Campus 9, Joined 11, Officer 96px. An empty
  Officer cell is blank, not "—". Fixed widths also stop the Officer chip being cut off, which today's
  page does at 1440.
- Requests: Request 23.5, Vendor 11, Requester 9.5, Category · fund 22.5, Status 13, Needed by 13, Total 7.5.
  Under 1000px: 22.8, 11.3, 10, 21, 13.2, 12.9, 8.8.
  - Today's second line is split up. Vendor gets a column. "Reimbursement" is a 12px muted word after the
    title; a normal purchase shows nothing. The number (#2027-0034) moves to the title's tooltip and the
    detail view, and search still finds it.
  - "approved for payout — awaiting payment" shows as "Awaiting payment", the name its filter chip uses, with
    the full text in `title`.
  - "due in 7 days" becomes "in 7 days"; same colours for soon and overdue.
- Events: Event 27, When 20, Place 17, Host 17, Status 10, Registered 96px (number), Handoff 13.

**Narrow lists** (container queries on the table's wrapper): under 1000px hide Joined, Handoff and the
Reimbursement word; Requests hides Vendor between 800 and 920px, then Category instead under 800px; under 760px hide Campus, Place and Vendor; under
620px hide UW email.

**Phone**: no header or column labels. Each row is two lines, at least 56px, 7px padding. Left: name (14px)
over a 12px muted line. Right: the figure or chip, with status below it.

- Members: 32px avatar; "Informatics, 2026" below the name; Officer chip centred at the right.
- Requests: "Costco · Priya Shah · by Dec 16"; total over status.
- Events: "Dec 18 · 6–9 PM · Maple Commons"; registered over status.

## 6. Fields: `Field` (`kit.tsx`), `.field/.input/.select` (`components.css:155-167`)

- 36px high (phone 44px with 16px text). Border `--control`, 4px between label and field.
- Label 12px, weight 500 (today 600). Selects use the same 12px chevron as the toolbar.
- 12px between fields, both ways (today 16-24px).
- Don't write "(optional)" beside every field. The only required ones are name, date, lead and host team,
  and saving says so.
- Hint text only where someone can't guess. Remove "Any officer can lead…", "Pick at least one.",
  "Plan with a date range…".
- Error: border `--negative`, 12px `--negative` text below, `aria-invalid`, focus moves to the first one.
- Focus ring: unchanged everywhere.

## 7. Pop-up form: `Drawer` (`Drawer.tsx`), `EventEditor.tsx`

Form length with sample data: 1,625px today, **609px** here with sections closed (phone 1,810 → about 816).

**Shell**

| | Centred (default) | Side | Phone |
|---|---|---|---|
| Component | `Drawer kind="dialog"` | `Drawer kind="drawer"` | both |
| Width | `min(680px, 100vw)` | `min(560px, 100vw)` | full screen |
| Height | fits its content, up to `min(860px, 100dvh - 48px)` | `100dvh` | `100dvh` |
| Radius | `--radius-overlay` | same, left corners only | 0 |
| Opens | fade and 6px rise, `--dur-2` | fade and 24px slide, `--dur-2` | none |

- Header: `padding: 12px 12px 8px 20px`. Title 1.25rem. Then two 32px icon buttons, "In the centre" and "At
  the side" (`aria-pressed`, chosen one on `--sunken`), a hairline, and close. Remember the choice in this
  browser, next to the saved drawer width. Phone: only close, 40px.
- Switching view keeps what was typed. Esc closes an open menu first, then the form.
- Side view keeps today's drag-to-resize and, for a saved event, "Open as full page".
- Body: `padding: 4px 20px 16px` (phone 16px sides), the only part that scrolls.
- Footer: always visible, `padding: 10px 20px`, `--line` above. Left, 12px muted: "Draft. Only saved here until
  you publish in Luma." (replaces the `Notice` box; use the matching line for Plus, published and
  cancelled). Right: Cancel, then Save draft, 34px. Phone: both 44px and full width, no note.

**Order of fields**

1. Event name.
2. Date, Starts, Ends in one row (2 : 1 : 1; phone: date on its own row). "No set date yet" below, which
   swaps the row for Earliest date and Latest date.
3. Location and Lead, side by side (phone 3 : 2).
4. Host teams as toggle chips, 30px (phone 38px). Chosen: `--accent` with `--accent-ink`, `aria-pressed`.
5. Section rows: Details, Budget, Design request.
6. Description.

**Section rows** (new component; `SettingsSection.tsx` is the closest thing today)

- A full-width button in an `h3`, 40px (phone 48px), 13px weight 600. A 14px chevron turns 90° when open
  (`--dur-2`). Hairlines between rows, 14px above and below the group. Hover `--sunken`.
- At the right, 12px muted, what is inside: "2 co-hosts, 80 people", "None yet", "1 piece, by Jan 7".
- Content indented 22px, 12px gaps, opens by animating `grid-template-rows` 0fr → 1fr over `--dur-2`.
- **A section with an error opens itself** and its field takes focus.

| Section | Holds | Today |
|---|---|---|
| Details | Co-hosts (menu with ticks that stays open), Capacity, Cover image, Status when editing | `OfficerPicker`, `ev-capacity`, `ev-cover`, `ev-status` |
| Budget | Estimated cost, Fund | **nothing: needs a decision, see below** |
| Design request | Needs design; then Pieces and Needed by | only `ev-design`; the rest is in `DesignRequestForm` |

**Description**: `RichText`, no box, as today. Only the handle changes:

- `.rt-grip` (`richtext.css:62`): the `grip` icon from `Icon.tsx` at 15px in a 16px-wide button, `--control`,
  replacing the "⠿" character. Level with the first line, 18px left of the text, so text never moves.
- Shows on hover and on keyboard focus. Hover: `--hover` background, `--text`.
- Drag: the line fades to 35%, a small label follows the pointer, a 2px `--text` line shows where it lands.
- Click, Enter or Space opens a menu: Move up, Move down, Duplicate, Delete, then Turn into. (Today a click
  adds a line below; typing Enter already does that.) Alt+↑ and Alt+↓ move the line.

**Not in the mock-up, keep working**

- Luma (`LumaSlot`): on the Free plan a new event must have a link or "No Luma", so put it directly under
  Location, **not** in a closed section. On other plans it goes at the end of Details.
- Ends is optional. An end earlier than the start means the next day: show "Ends next day" below. If a saved
  event runs longer than that, show an end date field as well.
- Time zone: 12px muted at the right end of the "No set date yet" line, not in both labels.
- Editing: the same form. Footer note shows the status; Open handoff kit, Request design and Delete event go in
  a `RowMenu` in the header; Save draft becomes Save changes.
- The disabled Lead and Needs design states keep their reasons in `title` and `aria-describedby`.

## 8. Rules that apply throughout

- Reduced motion: no transitions or animations (`base.css` already does this).
- Contrast: 14,374 text samples at six widths, light and dark, all at least 4.5:1. The one exception is today's
  avatar initials (about 3.2 to 4.3), which are unchanged and always beside the full name.
- Touch targets on phones: 40px or more for buttons and fields; chips 34-38px with 6px gaps.

## 9. Decisions needed before building

1. **Budget on an event.** Events have no budget today. Ship the form without the section until someone decides
   whether it saves an estimate or starts a purchase request.
2. **Pieces and Needed by** in Design request. These belong to the separate design request form. The small first
   step is the "Needs design" tick alone in this section.
3. **Request numbers.** Tidy moves #2027-0034 out of the list. If officers quote numbers to each other, add a
   70px "#" column and let Category shorten sooner.

## 10. Suggested order

Tokens and toolbar controls; figures row; compact table on Members, then Requests, then Events; `Drawer` centred
and side view; section rows and the event form; the drag handle.
