# Officer calendar delivery evidence

Captured against a disposable, seeded Go dev server on this Pane's port, using the built
web site. No Google account was connected: Creating is the actual queued state. The
local coordinator fixture had Manage connections for admin coverage. No production
requests were made.

The new `web/tests/calendar-mode.spec.ts` passes all 12 cases on desktop and phone.
It covers saving both choices, persistence, onboarding, dashboard RSVP and the admin
repair action. Fake Google integration tests cover Ready, errors and lifecycle behavior.

Pane browser was used for UI inspection. Playwright supplied the viewport captures
because Pane's browser tools have no viewport resizing operation. Phone captures have
390 CSS pixels at device scale 2; desktop captures have 1440 CSS pixels at scale 1.

| Surface | Desktop light | Desktop dark | Phone light | Phone dark |
| --- | --- | --- | --- | --- |
| Settings | [1440 light](settings-1440-light.png) | [1440 dark](settings-1440-dark.png) | [390 light](settings-390-light.png) | [390 dark](settings-390-dark.png) |
| Onboarding | [1440 light](onboarding-1440-light.png) | [1440 dark](onboarding-1440-dark.png) | [390 light](onboarding-390-light.png) | [390 dark](onboarding-390-dark.png) |
| Rsvp | [1440 light](rsvp-1440-light.png) | [1440 dark](rsvp-1440-dark.png) | [390 light](rsvp-390-light.png) | [390 dark](rsvp-390-dark.png) |
| Admin | [1440 light](admin-1440-light.png) | [1440 dark](admin-1440-dark.png) | [390 light](admin-390-light.png) | [390 dark](admin-390-dark.png) |
