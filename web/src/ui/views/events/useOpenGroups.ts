import { useEffect, useState } from 'preact/hooks';

export type FoldedGroup = 'completed' | 'cancelled';
const KEY = 'cseed-events-open';

function remembered(): string[] {
  try {
    return (localStorage.getItem(KEY) ?? '').split(' ');
  } catch {
    return [];
  }
}

const NONE: { search: string; groups: string[] } = { search: '', groups: [] };
const flip = (list: string[], group: string) => (list.includes(group) ? list.filter((g) => g !== group) : [...list, group]);

/**
 * Which of the folded groups are open, kept in this browser. A search shows both open; one closed
 * during a search is open again for the next, and what is remembered stays as it was.
 */
export function useOpenGroups(search: string) {
  const [open, setOpen] = useState(remembered);
  const [closed, setClosed] = useState(NONE);
  useEffect(() => setClosed(NONE), [search]);
  const closedNow = closed.search === search ? closed.groups : [];
  return {
    isOpen: (group: FoldedGroup) => (search ? !closedNow.includes(group) : open.includes(group)),
    toggle: (group: FoldedGroup) => {
      if (search) return setClosed({ search, groups: flip(closedNow, group) });
      const next = flip(open, group);
      setOpen(next);
      try {
        localStorage.setItem(KEY, next.filter(Boolean).join(' '));
      } catch {
        /* private mode: this visit only */
      }
    },
  };
}
