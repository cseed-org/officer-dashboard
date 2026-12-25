import { fmtDate } from "../../../lib/format";
import { PeopleChip, PersonCell } from "../../components/PeopleTable";
import { Dash, type Column } from "../../components/kit";
import type { ResponseOf } from "../../../lib/api/client";
import type { Member } from "../../../lib/contracts";
import { RowMenu } from "../../components/people";
import { OfficerCount } from "./PersonChips";
import { removalLine, type useMemberAdmin } from "./MemberAdmin";

export const fullName = (m: Pick<Member, "first_name" | "last_name">) => `${m.first_name} ${m.last_name}`;

export type MembersData = ResponseOf<"membersList">;
/** One line of the directory: a member, or an officer with no member record. */
export type Row = { id: string; name: string; officer?: MembersData["officerRows"][number]; member?: Member };

/** Officers are club members: current officers are listed too (display only). One who is a member badges that row instead of adding a second line. */
export function officersByMember(data: MembersData | null) {
  const out = new Map<string, MembersData["officers"]>();
  for (const o of data?.officers ?? []) if (o.memberId) out.set(o.memberId, [...(out.get(o.memberId) ?? []), o]);
  return out;
}

export function memberColumns({ data, showingRemoved, admin, open }: {
  data: MembersData | null;
  showingRemoved: boolean;
  admin: ReturnType<typeof useMemberAdmin>;
  open: (id: string) => void;
}): Column<Row>[] {
  const officerOf = officersByMember(data);
  const removals = new Map((data?.removals ?? []).map((r) => [r.personId, r]));
  const alums = new Set(data?.potentialAlums ?? []);
  const goesBy = (m: Member) => m.preferred_name && m.preferred_name !== m.first_name && `Goes by ${m.preferred_name}`;
  const officerChip = ({ officer, member: m }: Row) =>
    officer || (m && officerOf.has(m.person_id)) ? (
      <PeopleChip hue="blue" data={{ "data-officer-badge": "" }}><OfficerCount n={officer || !m ? 1 : officerOf.get(m.person_id)!.length} /></PeopleChip>
    ) : m?.has_been_cseed_officer ? (
      <PeopleChip ghost>Former</PeopleChip>
    ) : null;
  const removal = (r: Row) => removalLine(removals.get(r.id)) || "";
  return [
    {
      key: "name",
      label: "Name",
      primary: true,
      width: "26%",
      title: ({ name, member: m }) => [name, m && goesBy(m), m?.pronouns].filter(Boolean).join(" · "),
      // On phones the line under the name stands in for the other columns. Wider, it has only what no column says.
      render: ({ id, name, officer, member: m }) => (
        <PersonCell
          id={id}
          name={name}
          onOpen={() => open(id)}
          sub={
            officer ? (
              <span class="members-phone members-major">{[officer.title, officer.subteams.join(", ")].filter(Boolean).join(" · ") || "Officer"}</span>
            ) : (
              m && (
                <>
                  {showingRemoved ? (
                    <span class="members-phone">{removalLine(removals.get(id))}</span>
                  ) : (
                    <>
                      <span class="members-phone members-major">{m.major}</span>
                      <span class="members-phone">{m.grad_year && `${m.major ? ", " : ""}${m.grad_year}`}</span>
                      {goesBy(m) && <span class="members-goes">{goesBy(m)}</span>}
                    </>
                  )}
                  {alums.has(id) && <span class="members-mark">Potential alum</span>}
                </>
              )
            )
          }
        />
      ),
    },
    { key: "email", label: "UW email", width: "25%", hideUnder: 620, title: (r) => r.officer?.email || r.member?.uw_email || undefined, render: (r) => r.officer?.email || r.member?.uw_email || <Dash /> },
    ...(showingRemoved
      ? [{ key: "removal", label: "Removed", width: "40%", title: removal, render: removal } satisfies Column<Row>]
      : ([
          { key: "major", label: "Major", width: "19%", title: (r) => r.member?.major || undefined, render: (r) => r.member?.major || <Dash /> },
          { key: "year", label: "Grad year", width: "9%", render: (r) => r.member?.grad_year || <Dash /> },
          { key: "campus", label: "Campus", width: "9%", hideUnder: 760, title: (r) => r.member?.campus || undefined, render: (r) => r.member?.campus || <Dash /> },
          { key: "joined", label: "Joined", width: "11%", hideUnder: 1000, render: (r) => (r.member ? fmtDate(r.member.join_date.slice(0, 10)) : <Dash />) },
        ] satisfies Column<Row>[])),
    { key: "officer", label: "Officer", width: "96px", phone: "status", render: officerChip },
    ...(admin.enabled
      ? [
          {
            key: "menu",
            label: <span class="visually-hidden">Actions</span>,
            width: "48px",
            render: ({ name, member: m }: Row) =>
              m && <RowMenu label={`Actions for ${name}`} floating items={admin.items({ member: m, removal: removals.get(m.person_id) ?? null, alum: alums.has(m.person_id) })} />,
          },
        ]
      : []),
  ];
}
