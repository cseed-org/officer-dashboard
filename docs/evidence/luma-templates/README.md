# Luma templates evidence

Captured with `LUMA_SHOTS=<dir> npx playwright test tests/luma-templates.spec.ts --project=desktop`
against a disposable, seeded Go dev server built from this branch. No Luma account was
used: the status read and the Plus guest list on the event page are test data served by
Playwright (`page.route`), because the dev server cannot reach Luma. The editors are live.
The avatar row is shown open (clicked). The editor's host officers are empty on Free and five picked on Plus. Width 1440 and 390 CSS pixels, scale 1.

| Surface | Desktop light | Desktop dark | Phone light | Phone dark |
| --- | --- | --- | --- | --- |
| Editor, Luma Free | [1440 light](editor-free-1440-light.png) | [1440 dark](editor-free-1440-dark.png) | [390 light](editor-free-390-light.png) | [390 dark](editor-free-390-dark.png) |
| Editor, Luma Plus | [1440 light](editor-plus-1440-light.png) | [1440 dark](editor-plus-1440-dark.png) | [390 light](editor-plus-390-light.png) | [390 dark](editor-plus-390-dark.png) |
| Editor hosts, Free: required teams, officers closed | [1440 light](editor-hosts-free-1440-light.png) | [1440 dark](editor-hosts-free-1440-dark.png) | [390 light](editor-hosts-free-390-light.png) | [390 dark](editor-hosts-free-390-dark.png) |
| Editor hosts, Free: required teams, officers open | [1440 light](editor-hosts-free-open-1440-light.png) | [1440 dark](editor-hosts-free-open-1440-dark.png) | [390 light](editor-hosts-free-open-390-light.png) | [390 dark](editor-hosts-free-open-390-dark.png) |
| Editor hosts, No Luma ticked | [1440 light](editor-hosts-noluma-1440-light.png) | [1440 dark](editor-hosts-noluma-1440-dark.png) | [390 light](editor-hosts-noluma-390-light.png) | [390 dark](editor-hosts-noluma-390-dark.png) |
| Editor hosts, Plus: required teams, officers closed | [1440 light](editor-hosts-plus-1440-light.png) | [1440 dark](editor-hosts-plus-1440-dark.png) | [390 light](editor-hosts-plus-390-light.png) | [390 dark](editor-hosts-plus-390-dark.png) |
| Editor hosts, Plus: required teams, officers open | [1440 light](editor-hosts-plus-open-1440-light.png) | [1440 dark](editor-hosts-plus-open-1440-dark.png) | [390 light](editor-hosts-plus-open-390-light.png) | [390 dark](editor-hosts-plus-open-390-dark.png) |
| Events list: "Needs a host team" (Luma ingest, no team) | [1440 light](events-needs-team-list-1440-light.png) | – | – | [390 dark](events-needs-team-list-390-dark.png) |
| Event panel: "Needs a host team" | [1440 light](events-needs-team-detail-1440-light.png) | – | – | [390 dark](events-needs-team-detail-390-dark.png) |
| Event, Free: status card, hosts open | [1440 light](event-free-1440-light.png) | [1440 dark](event-free-1440-dark.png) | [390 light](event-free-390-light.png) | [390 dark](event-free-390-dark.png) |
| Event, Free: Luma status unavailable | [1440 light](event-unavailable-1440-light.png) | [1440 dark](event-unavailable-1440-dark.png) | [390 light](event-unavailable-390-light.png) | [390 dark](event-unavailable-390-dark.png) |
| Event, description | [1440 light](event-description-1440-light.png) | [1440 dark](event-description-1440-dark.png) | [390 light](event-description-390-light.png) | [390 dark](event-description-390-dark.png) |
| Event, Plus: status card, hosts open | [1440 light](event-plus-1440-light.png) | [1440 dark](event-plus-1440-dark.png) | [390 light](event-plus-390-light.png) | [390 dark](event-plus-390-dark.png) |
| Event, Plus: guests | [1440 light](event-plus-guests-1440-light.png) | [1440 dark](event-plus-guests-1440-dark.png) | [390 light](event-plus-guests-390-light.png) | [390 dark](event-plus-guests-390-dark.png) |
