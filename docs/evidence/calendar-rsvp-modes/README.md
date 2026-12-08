# Calendar RSVP and delivery modes (#238)

Seeded Docker dev stack with `ORG_CALENDAR_PERSONAL_MODE=1`, no Google connection.
*Before* is the code before this PR. In the RSVP shots Going is clicked and the page reloads at once: before, the answer was never saved (No reply). *After*, the label reads Saving… with a spinner in the button until the save returns, then Going shows as pressed and survives the reload. A failed save keeps the saved answer and shows the reason.
After, the picker says **Email invites** and **Your own CSEED calendar**, the onboarding stage is headed Calendar and widgets, and unselected radios have a `--control` ring.
Phone captures are 390 CSS pixels at scale 2; desktop captures are 1440 at scale 1. Settings captures are the Calendar section; `settings-page-after-390-*` is the full phone viewport.

| Surface | | 1440 light | 1440 dark | 390 light | 390 dark |
| --- | --- | --- | --- | --- | --- |
| RSVP: click Going, reload at once | Before | [1440 light](rsvp-after-reload-before-1440-light.png) | [1440 dark](rsvp-after-reload-before-1440-dark.png) | [390 light](rsvp-after-reload-before-390-light.png) | [390 dark](rsvp-after-reload-before-390-dark.png) |
| RSVP: click Going, reload at once | After | [1440 light](rsvp-after-reload-after-1440-light.png) | [1440 dark](rsvp-after-reload-after-1440-dark.png) | [390 light](rsvp-after-reload-after-390-light.png) | [390 dark](rsvp-after-reload-after-390-dark.png) |
| RSVP: while saving | After | [1440 light](rsvp-saving-after-1440-light.png) | [1440 dark](rsvp-saving-after-1440-dark.png) | [390 light](rsvp-saving-after-390-light.png) | [390 dark](rsvp-saving-after-390-dark.png) |
| RSVP: a failed save (Maybe) | After | [1440 light](rsvp-error-after-1440-light.png) | [1440 dark](rsvp-error-after-1440-dark.png) | [390 light](rsvp-error-after-390-light.png) | [390 dark](rsvp-error-after-390-dark.png) |
| Settings > Calendar, CSEED calendar chosen | Before | [1440 light](settings-picker-before-1440-light.png) | [1440 dark](settings-picker-before-1440-dark.png) | [390 light](settings-picker-before-390-light.png) | [390 dark](settings-picker-before-390-dark.png) |
| Settings > Calendar, CSEED calendar chosen | After | [1440 light](settings-picker-after-1440-light.png) | [1440 dark](settings-picker-after-1440-dark.png) | [390 light](settings-picker-after-390-light.png) | [390 dark](settings-picker-after-390-dark.png) |
| Settings > Calendar, Email invites chosen | After | [1440 light](settings-picker-invites-after-1440-light.png) | [1440 dark](settings-picker-invites-after-1440-dark.png) | [390 light](settings-picker-invites-after-390-light.png) | [390 dark](settings-picker-invites-after-390-dark.png) |
| Onboarding, Email invites chosen | Before | [1440 light](onboarding-picker-before-1440-light.png) | [1440 dark](onboarding-picker-before-1440-dark.png) | [390 light](onboarding-picker-before-390-light.png) | [390 dark](onboarding-picker-before-390-dark.png) |
| Onboarding, Email invites chosen | After | [1440 light](onboarding-picker-after-1440-light.png) | [1440 dark](onboarding-picker-after-1440-dark.png) | [390 light](onboarding-picker-after-390-light.png) | [390 dark](onboarding-picker-after-390-dark.png) |
| Onboarding, CSEED calendar chosen | After | [1440 light](onboarding-picker-calendar-after-1440-light.png) | [1440 dark](onboarding-picker-calendar-after-1440-dark.png) | [390 light](onboarding-picker-calendar-after-390-light.png) | [390 dark](onboarding-picker-calendar-after-390-dark.png) |
| Settings, full phone viewport | After | | | [390 light](settings-page-after-390-light.png) | [390 dark](settings-page-after-390-dark.png) |
