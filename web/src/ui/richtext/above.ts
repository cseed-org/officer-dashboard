/**
 * What a save put above text this editor knows, for a field that takes entries on top (notes). null:
 * something else changed too. '': the record holds just that text. Of several that fit, the longest
 * counts: a shorter one would take the officer's own words, or ones they removed, for someone else's.
 */
export function aboveKnown(text: string, known: string[]): string | null {
  let best: string | null = null;
  for (const t of known) {
    const above = text === t ? '' : !t ? text : text.endsWith(`\n\n${t}`) ? text.slice(0, -t.length - 2) : null;
    if (above !== null && (best === null || above.length < best.length)) best = above;
  }
  return best;
}
