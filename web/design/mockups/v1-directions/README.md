# V1 design directions, round 1

**Status: options for feedback, nothing approved.** Mock-ups only; no product code uses these files.

Open `index.html` in a browser (a `file://` address works; nothing loads from the network). Pick a direction, a screen, light or dark, and desktop or phone. **Compare** shows all three side by side. The Feedback panel collects likes, dislikes and notes, builds a mix from parts of each direction, and copies a summary.

| | Borrows | Typeface | Colour | New event form |
|---|---|---|---|---|
| **A, Margin** | chester.how: light serif titles, ink against grey, very little chrome. Notion: plain property lines. | Newsreader titles, Instrument Sans text | White, one deep green | One page: title, label and value lines, sections, then the description |
| **B, Workbench** | Figma: canvas beside an inspector. Notion databases: column rules, filter tokens. | Geist | Cool greys, one blue | Two panes: title and description on the left, filled fields and sections on the right |
| **C, Stone** | The Jony Ive style: one material, soft edges, one signal colour. | Figtree | Stone and graphite, CSEED yellow | Essentials as one tile of four cells, sections as a grouped list |

## Files

- `index.html`, `shell.css`, `shell.js`: the control page.
- `screen.html`, `screen.js`: one previewed screen, shared by all three directions.
- `tokens.css` (font, colour, density, feel), `table.css`, `form.css`: one block per direction, set by `data-*` attributes so parts can be mixed. `base.css` is the shared layout.
- `fonts.css`: Latin subsets embedded as woff2.

## Fonts

All four are free under the SIL Open Font License 1.1, which allows self-hosting. The files come from the Fontsource 5.3.1 packages; the licence texts are in `licenses/`.

## Illustrative, not decided

People, events, amounts, the budget line items and the list of design pieces are made up. The current event editor has no budget or design request fields of this kind, so those sections show structure, not agreed fields.
