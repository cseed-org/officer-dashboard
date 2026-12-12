# CSEED V1, Tidy: settings, officers, contacts, design

Open `index.html` in a browser. It needs no server and loads nothing from the internet.

Switch between **Today** and **Tidy** (or press 0 and 1), pick a screen, and use **Beside today** to see both.
**As an officer** shows Settings without the Organization and Admin groups. **Copy my feedback** puts your picks
and notes on the clipboard. Members, Finance, the event form, Calendar and Home are in `../v1-round2/`.

- `officers.html`, `contacts.html`, `design.html`, `settings.html`: today's pages, taken from the running app with
  sample data. `pages.js` and `pages.css` redraw the page area in Tidy from the same data (`data.js`).
- `settings.js`, `settings.css`: the settings pop-up and the gear that opens it.
- `tidy.css`: round 2's Tidy styles. `today/`: the app's own built stylesheets.
- `kit.js`: icons, menus, the notes editor, dates. `icons.js`: the app's icon paths. `frame.js`: theme and phone menu.
- `shell.js`, `shell.css`: the control page.

Sizes, and where each settings panel goes, are in `../../tidy-spec.md`, sections 11 to 15.
This is a mock-up: no product code uses these files.
