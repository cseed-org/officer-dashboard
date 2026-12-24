# The front end

Routes, styles and the dev proxy are in [docs/frontend.md](../docs/frontend.md), the looks in
[design/spec.md](design/spec.md).

- Reach the server with `api()` (`web/src/lib/api/client.ts`) or `useApi()`. `fetch` is only for what
  they can't do: reads before any module loads (`web/src/lib/early.ts`, `web/src/pages/login.astro`),
  the stream in `web/src/lib/live.ts`, the save while a page closes in `web/src/lib/sidebar.ts`, and
  asking whether a page answers in `web/src/ui/tour/TourHost.tsx`.
- `web/src/lib/` imports nothing from `web/src/ui/`; components import no view, page or settings panel;
  views import no page. `npm run lint` checks this and the hooks rules. Counts in
  `web/eslint-suppressions.json` may only go down.
- A file in `web/src/ui/pages/` wraps its view in `Gate` (`web/src/ui/shell/Gate.tsx`), which loads the
  signed-in officer first. `OnboardingFlow` and `OrgSetupView` load it themselves.
- A style sheet sits beside the component that draws what it styles, and only that component imports it.
  Rules that two features need are in `web/src/styles/`, which only the layouts import
  (`scripts/style-sheets.test.mjs`).
- Every sheet is in a layer: `tokens`, `base`, `components` or `features`. A later one wins whatever the
  weight, so a feature overrides a shared part with one class. With `!important` the earlier layer wins.
- Colours, text sizes, radii and shadows come from `web/src/styles/tokens.css`; `npm run lint` names the one to
  use. A line that must differ says why (`stylelint-disable-next-line <rule> -- <reason>`).
- There is no router: an open tab, filter or drawer lives in the query string (`useSearch`, `setParams`
  in `web/src/lib/nav.ts`).
- Preact 11 runs `useEffect` cleanups after the paint that follows an unmount. A "still mounted" guard
  needs `useLayoutEffect`.
