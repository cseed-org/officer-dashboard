/**
 * Markdown → one line of plain text, for clamped previews (cards, table cells) where blocks
 * would not fit. Cheap and approximate on purpose: it never loads the parser.
 */
export function plainText(md: string | null | undefined): string {
  if (!md) return '';
  return md
    .replace(/^```[^\n]*$/gm, '')
    .replace(/^\s{0,3}(#{1,6}\s+|>\s?|[-*+]\s+(\[[ xX]\]\s+)?|\d+[.)]\s+)/gm, '')
    .replace(/^\s*([-*_])\1{2,}\s*$/gm, '')
    .replace(/\[([^\]\n]+)\]\((?:[^()\s]|\([^)]*\))+(?:\s+"[^"]*")?\)/g, '$1')
    .replace(/(\*\*|__)(?=\S)([^\n]*?\S)\1/g, '$2')
    .replace(/(^|[^\w*])[*_](?=\S)([^*_\n]*?\S)[*_](?!\w)/g, '$1$2')
    .replace(/`([^`\n]+)`/g, '$1')
    .replace(/\\([\\`*_[\]{}()#+\-.!>~|&=])/g, '$1')
    .replace(/^&#(?:32|9);/gm, '')
    .replace(/\s*\n+\s*/g, ' ')
    .trim();
}
