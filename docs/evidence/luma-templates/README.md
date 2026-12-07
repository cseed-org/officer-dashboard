# Luma templates evidence

Captured with `LUMA_SHOTS=<dir> npx playwright test tests/luma-templates.spec.ts --project=desktop`
against a disposable, seeded Go dev server built from this branch. No Luma account was
used: the status read and the Plus guest list on the event page are test data served by
Playwright (`page.route`), because the dev server cannot reach Luma. The editors are live.
The avatar row is shown open (clicked). Width 1440 and 390 CSS pixels, scale 1.

| Surface | Desktop light | Desktop dark | Phone light | Phone dark |
| --- | --- | --- | --- | --- |
| Editor, Luma Free | [1440 light](editor-free-1440-light.png) | [1440 dark](editor-free-1440-dark.png) | [390 light](editor-free-390-light.png) | [390 dark](editor-free-390-dark.png) |
| Editor, Luma Plus | [1440 light](editor-plus-1440-light.png) | [1440 dark](editor-plus-1440-dark.png) | [390 light](editor-plus-390-light.png) | [390 dark](editor-plus-390-dark.png) |
| Event, Free: status card and hosts open | [1440 light](event-free-1440-light.png) | [1440 dark](event-free-1440-dark.png) | [390 light](event-free-390-light.png) | [390 dark](event-free-390-dark.png) |
| Event, Free: status card | [1440 light](event-free-luma-1440-light.png) | [1440 dark](event-free-luma-1440-dark.png) | [390 light](event-free-luma-390-light.png) | [390 dark](event-free-luma-390-dark.png) |
| Event, Plus: status, hosts open | [1440 light](event-plus-1440-light.png) | [1440 dark](event-plus-1440-dark.png) | [390 light](event-plus-390-light.png) | [390 dark](event-plus-390-dark.png) |
| Event, Plus: guests | [1440 light](event-plus-luma-1440-light.png) | [1440 dark](event-plus-luma-1440-dark.png) | [390 light](event-plus-luma-390-light.png) | [390 dark](event-plus-luma-390-dark.png) |
