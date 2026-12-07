# Calendar RSVP and delivery modes (#238)

Seeded Docker dev stack with `ORG_CALENDAR_PERSONAL_MODE=1`, no Google connection. The officer is in CSEED calendar mode for the RSVP and Settings shots.
*Before* is the code before the fix: Going is clicked, the page reloads at once, and the answer was never saved (No reply). *After*: the clicked answer has a ring while it saves, then shows as pressed, and it survives the reload. The mode picker is unchanged: both choices are offered.
Phone captures are 390 CSS pixels at scale 2; desktop captures are 1440 at scale 1.

| Surface | | 1440 light | 1440 dark | 390 light | 390 dark |
| --- | --- | --- | --- | --- | --- |
| RSVP: click Going, reload at once | Before | [1440 light](rsvp-after-reload-before-1440-light.png) | [1440 dark](rsvp-after-reload-before-1440-dark.png) | [390 light](rsvp-after-reload-before-390-light.png) | [390 dark](rsvp-after-reload-before-390-dark.png) |
| RSVP: click Going, reload at once | After | [1440 light](rsvp-after-reload-after-1440-light.png) | [1440 dark](rsvp-after-reload-after-1440-dark.png) | [390 light](rsvp-after-reload-after-390-light.png) | [390 dark](rsvp-after-reload-after-390-dark.png) |
| RSVP: while saving (after only) | After | [1440 light](rsvp-saving-after-1440-light.png) | [1440 dark](rsvp-saving-after-1440-dark.png) | [390 light](rsvp-saving-after-390-light.png) | [390 dark](rsvp-saving-after-390-dark.png) |
| Settings > Calendar | Before | [1440 light](settings-picker-before-1440-light.png) | [1440 dark](settings-picker-before-1440-dark.png) | [390 light](settings-picker-before-390-light.png) | [390 dark](settings-picker-before-390-dark.png) |
| Settings > Calendar | After | [1440 light](settings-picker-after-1440-light.png) | [1440 dark](settings-picker-after-1440-dark.png) | [390 light](settings-picker-after-390-light.png) | [390 dark](settings-picker-after-390-dark.png) |
| Onboarding, Home widgets stage | Before | [1440 light](onboarding-picker-before-1440-light.png) | [1440 dark](onboarding-picker-before-1440-dark.png) | [390 light](onboarding-picker-before-390-light.png) | [390 dark](onboarding-picker-before-390-dark.png) |
| Onboarding, Home widgets stage | After | [1440 light](onboarding-picker-after-1440-light.png) | [1440 dark](onboarding-picker-after-1440-dark.png) | [390 light](onboarding-picker-after-390-light.png) | [390 dark](onboarding-picker-after-390-dark.png) |
