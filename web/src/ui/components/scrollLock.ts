/**
 * The page behind stays still while a modal dialog is open. Every component that owns one calls
 * this when it opens, closes or leaves the page (another may still be open); `leaving` is one about to be
 * taken out.
 */
export function syncScrollLock(leaving?: Element | null) {
  const open = [...document.querySelectorAll('dialog:modal')].some((d) => d !== leaving);
  document.documentElement.classList.toggle('has-modal', open);
}
