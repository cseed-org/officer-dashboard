import type { FormerPerson, Officer } from '../../../lib/contracts';
import { ContactLinks, PersonCell } from '../../components/PeopleTable';
import { Dash, type Column } from '../../components/kit';

/** One line of the directory: an officer, or somebody under Former officers, who may have no account. */
export interface DirectoryRow {
  id: string;
  name: string;
  officer?: Officer;
  former?: FormerPerson;
}

const REASON: Record<FormerPerson['reason'], string> = { former: 'Former officer', account_off: 'Account off', marked: 'Marked as former officer' };
/** Why somebody is under Former officers, and how many accounts the line stands for. */
const why = (p: FormerPerson) => [REASON[p.reason], p.accounts.length > 1 && `${p.accounts.length} accounts`].filter(Boolean).join(' · ');

export const officerRow = (o: Officer): DirectoryRow => ({ id: o.id, name: o.name, officer: o });

/** The lines under Former officers that a search and a team leave. `shown`: whether they leave an account. */
export function formerRows(people: FormerPerson[], officers: Officer[], shown: (o: Officer) => boolean, needle: string, team: string): DirectoryRow[] {
  const byId = new Map(officers.map((o) => [o.id, o]));
  return people.flatMap((p) => {
    const accounts = p.accounts.flatMap((id) => byId.get(id) ?? []);
    const found = accounts.length ? accounts.some(shown) : !team && [p.name, p.preferredName ?? '', p.email ?? ''].some((v) => v.toLowerCase().includes(needle));
    return found ? [{ id: accounts[0]?.id ?? p.memberId!, name: p.name, officer: accounts[0], former: p }] : [];
  });
}

/** The officers' columns for lines that may have no account. */
export function directoryColumns(columns: Column<Officer>[], open: (row: DirectoryRow) => void): Column<DirectoryRow>[] {
  return columns.map((c) => ({
    ...c,
    title: ({ officer: o, former: p }) => (o ? c.title?.(o) : c.key === 'name' ? p?.name : c.key === 'email' ? (p?.email ?? undefined) : undefined),
    render: (row) => {
      const { officer: o, former: p } = row;
      if (p && c.key === 'name') {
        return (
          <span class="tidy-person-name" data-former-reason={p.reason}>
            <PersonCell id={row.id} name={p.name} avatarUrl={o?.avatarUrl} sub={<>{why(p)}{o?.title && <span class="former-title"> · {o.title}</span>}</>} onOpen={() => open(row)} />
          </span>
        );
      }
      if (o) return c.render(o);
      if (c.key === 'email' && p?.email) return <a class="tt-email" href={'mailto:' + p.email}>{p.email}</a>;
      if (c.key === 'contact') return <ContactLinks email={p?.email ?? null} discordId={null} linkedin={null} />;
      return <Dash />;
    },
  }));
}
