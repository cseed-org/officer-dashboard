/** The pieces the lists of people share: the name cell, chips, contact links and sorting. The table is DataTable `compact="people"`. */
import type { ComponentChildren } from 'preact';
import type { Hue } from '../../lib/colors';
import { Icon } from './Icon';
import { Avatar } from './people';
import '../../styles/people.css';

export type SortDir = 'asc' | 'desc';
export interface Sort<K extends string> {
  key: K;
  dir: SortDir;
}
/** Toggle a column's sort: off → ascending → descending → off (back to the server order). */
export function nextSort<K extends string>(cur: Sort<K> | null, key: K): Sort<K> | null {
  if (!cur || cur.key !== key) return { key, dir: 'asc' };
  return cur.dir === 'asc' ? { key, dir: 'desc' } : null;
}

/** A column's heading as the button that sorts by it. */
export const sortHeaders = <K extends string>(sort: Sort<K> | null, setSort: (sort: Sort<K> | null) => void) => (key: K, title: string) => ({
  sortDirection: sort?.key === key ? (sort.dir === 'asc' ? 'ascending' as const : 'descending' as const) : 'none' as const,
  label: <button type="button" class="people-sort" data-dir={sort?.key === key ? sort.dir : undefined} onClick={() => setSort(nextSort(sort, key))}>
    {title}<Icon name={sort?.key === key ? 'chevron-down' : 'chevrons-up-down'} size={12} />
  </button>,
});

export function sortBy<T, K extends string>(rows: T[], sort: Sort<K> | null, value: (row: T, key: K) => string | number | null | undefined): T[] {
  if (!sort) return rows;
  const mul = sort.dir === 'asc' ? 1 : -1;
  return [...rows].sort((a, b) => {
    const x = value(a, sort.key);
    const y = value(b, sort.key);
    if (x === y) return 0;
    if (x === null || x === undefined || x === '') return 1; // blanks last either way
    if (y === null || y === undefined || y === '') return -1;
    return (typeof x === 'number' && typeof y === 'number' ? x - y : String(x).localeCompare(String(y), undefined, { sensitivity: 'base', numeric: true })) * mul;
  });
}

/** A tinted chip with a dot (role, contact type, status). */
export function PeopleChip({ hue, children, ghost, data }: { hue?: Hue | null; children: ComponentChildren; ghost?: boolean; data?: Record<string, string> }) {
  return (
    <span class={`people-chip${ghost ? ' people-chip--ghost' : ''}`} data-hue={hue ?? undefined} {...data}>
      {children}
    </span>
  );
}

/** Avatar, a name button that opens the drawer, and one muted line under it. */
export function PersonCell({ id, name, avatarUrl, sub, onOpen }: { id: string; name: string; avatarUrl?: string | null; sub?: ComponentChildren; onOpen?: () => void }) {
  return (
    <span class="person-cell">
      <Avatar name={name} id={id} src={avatarUrl} />
      <span class="person-cell-text">
        <button type="button" class="person-name" onClick={onOpen}>
          {name}
        </button>
        {sub && <span class="person-sub">{sub}</span>}
      </span>
    </span>
  );
}

/** Email / Discord / LinkedIn as small icon links; each is named by what it opens. */
export function ContactLinks({ email, discordId, linkedin }: { email?: string | null; discordId?: string | null; linkedin?: string | null }) {
  if (!email && !discordId && !linkedin) return <span class="muted">—</span>;
  return (
    <span class="people-contact">
      {email && (
        <a href={`mailto:${email}`} aria-label={email} title={email}>
          <Icon name="mail" size={16} />
        </a>
      )}
      {discordId && (
        <a href={`https://discord.com/users/${encodeURIComponent(discordId)}`} target="_blank" rel="noopener noreferrer" aria-label="Discord profile" title="Discord profile">
          <Icon name="message" size={16} />
        </a>
      )}
      {linkedin && (
        <a href={linkedin} target="_blank" rel="noopener noreferrer" aria-label="LinkedIn profile" title="LinkedIn profile">
          <Icon name="link" size={16} />
        </a>
      )}
    </span>
  );
}
