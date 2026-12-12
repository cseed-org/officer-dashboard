# CSEED V1, round 2

Open `index.html` in a browser. It needs no server and loads nothing from the internet.

Switch between **Today**, **1 Tidy**, **2 Like Home** and **3 Like Calendar** (or press 0 to 3), pick a
screen, and use **Beside today** to see both at once. **Copy my feedback** puts your picks and notes on the
clipboard.

- `members.html`, `finance.html`, `event.html`: today's pages, taken from the running app with sample data.
  `versions.js` and `versions.css` redraw the page area as version 1, 2 or 3 from the same rows.
- `calendar*.html`, `home*.html`: today's calendar and Home, the same in every version. The app lays these
  out with script, so desktop and phone each have their own copy.
- `today/`: the app's own built stylesheets, unchanged except that unused brand font rules are removed.
- `editor.js`: menus and the notes editor. `frame.js`: theme, phone menu, link to the control page.
- `shell.js`, `shell.css`: the control page.

This is a mock-up: no product code uses these files.
