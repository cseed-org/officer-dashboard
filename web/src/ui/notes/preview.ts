/** How much of a record's notes shows before "Show all notes": the latest entry, or the first lines. */
const ENTRY = /^### Discussed /;
const LIMIT = 600;

/** Cut between lines, never inside a code block; the text itself when there is little more of it. */
export function preview(md: string): string {
  const text = md.trim();
  const lines = text.split('\n');
  let fence = '';
  let size = 0;
  for (const [i, line] of lines.entries()) {
    if (!fence && i > 0 && (ENTRY.test(line) || (size + line.length > LIMIT && line.trim()))) return lines.slice(0, i).join('\n').trimEnd();
    const mark = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
    if (mark) {
      const [, run = '', rest = ''] = mark;
      if (!fence) fence = run[0] === '`' && rest.includes('`') ? '' : run;
      else if (run[0] === fence[0] && run.length >= fence.length && !rest.trim()) fence = '';
    }
    size += line.length + 1;
  }
  return text;
}
