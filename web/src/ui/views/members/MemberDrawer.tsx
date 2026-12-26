import { can } from "../../../lib/session";
import { fmtDate } from "../../../lib/format";
import { useEffect, useRef, useState } from "preact/hooks";
import { PersonDrawer, PersonFacts, PersonSection, type usePersonParam } from "../../components/PersonDrawer";
import { PeopleChip } from "../../components/PeopleTable";
import { api, type ResponseOf } from "../../../lib/api/client";
import type { CurrentUser } from "../../../lib/contracts";
import { href } from "../../../lib/routes";
import { ErrorState, Loading } from "../../components/states";
import { RemovalFacts, type useMemberAdmin } from "./MemberAdmin";
import { fullName, type MembersData, officersByMember } from "./columns";
import { OfficerCount, officerLinks } from "./PersonChips";
import { FormerMark } from "./FormerMark";
import { fields, type MemberEdit, changedFields, MemberEditor } from "./MemberEditor";

/** The open member's record, and what is typed on the Manage tab. `officerId`: it is an officer without a record. */
export function useMemberRecord(detailId: string | null, data: MembersData | null, officerId: string | undefined, onManaged: () => void) {
  const [detail, setDetail] = useState<ResponseOf<"memberDetail"> | null>(null),
    [detailError, setDetailError] = useState<unknown>(null),
    [detailTry, setDetailTry] = useState(0);
  const member = detail?.member ?? null;
  const shown = useRef(detail);
  shown.current = detail;
  const [edit, setEdit] = useState<MemberEdit | null>(null),
    [saving, setSaving] = useState(false);
  const unsaved = !!member && !!edit && (changedFields(edit.draft, member).length > 0 || !!edit.note.trim());
  useEffect(() => {
    setDetail(null);
    setDetailError(null);
    setEdit(null);
    if (!detailId) onManaged();
    // Wait for the list so an officer id is not looked up as a member.
    if (!detailId || !data || officerId) return;
    const controller = new AbortController();
    api("memberDetail", {
      params: { id: detailId },
      signal: controller.signal,
    }).then(
      setDetail,
      (e) => {
        if (e.name !== "AbortError") setDetailError(e);
      },
    );
    return () => controller.abort();
  }, [detailId, !!data, officerId, detailTry]);
  const retry = () => setDetailTry((t) => t + 1);
  /** Shows a newer record of the open member. What is typed stays, on top of it. */
  const renew = (now: Pick<ResponseOf<"memberDetail">, "member"> & Partial<ResponseOf<"memberDetail">>) => {
    const old = shown.current;
    if (old?.member.person_id !== now.member.person_id) return;
    setEdit((e) => e && { ...e, draft: { ...now.member, ...Object.fromEntries(changedFields(e.draft, old.member).map(([key]) => [key, e.draft[key]])) } });
    setDetail({ ...old, ...now });
  };
  return { detail, setDetail, renew, detailError, retry, member, edit, setEdit, unsaved, saving, setSaving };
}
export type MemberRecord = ReturnType<typeof useMemberRecord>;

export function MemberDrawer({ me, person, record, list: { data, error, reload }, admin, managing, onSaved }: {
  me: CurrentUser;
  person: ReturnType<typeof usePersonParam>;
  record: MemberRecord;
  list: { data: MembersData | null; error: unknown; reload: () => void };
  admin: ReturnType<typeof useMemberAdmin>;
  /** The member whose drawer opens on Manage. */
  managing: string | null;
  onSaved: (message: string) => void;
}) {
  const { detail, setDetail, renew, detailError, retry, member, edit, setEdit, unsaved, saving, setSaving } = record;
  const detailId = person.personId;
  const canEditMembers = can(me, 'edit_officers');
  const officersOfOpen = (member && officersByMember(data).get(member.person_id)) || [];
  return (
    <PersonDrawer
      open={detailId !== null}
      onClose={person.close}
      id="member-detail"
      compact
      ownPage
      startTab={managing && managing === detailId ? "manage" : undefined}
      dirty={unsaved}
      saving={saving}
      personKey={detailId ?? ""}
      name={member ? fullName(member) : "Member"}
      eyebrow="member"
      subtitle={member ? [member.preferred_name && member.preferred_name !== member.first_name ? `Goes by ${member.preferred_name}` : null, member.pronouns, member.major].filter(Boolean).join(" · ") || undefined : undefined}
      chips={
        member && (
          <>
            {detail?.removal ? (
              <PeopleChip hue="coral">{{ removed: "Removed", removing: "Removal not confirmed", restored: "Undo not finished" }[detail.removal.state]}</PeopleChip>
            ) : officersOfOpen.length ? (
              <PeopleChip hue="blue"><OfficerCount n={officersOfOpen.length} /></PeopleChip>
            ) : member.has_been_cseed_officer ? (
              <PeopleChip>Former officer</PeopleChip>
            ) : (
              <PeopleChip hue="green">Member</PeopleChip>
            )}
            {detail?.potentialAlum && <PeopleChip hue="violet">Potential alum</PeopleChip>}
          </>
        )
      }
      more={member ? admin.items({ member, removal: detail?.removal ?? null, alum: !!detail?.potentialAlum }) : []}
      actions={
        member
          ? [
              { label: "Open profile", icon: "arrow-right" as const, href: href.person(member.person_id), primary: true, data: "open-profile" },
              ...(member.uw_email || member.personal_email
                ? [{ label: "Email", icon: "mail" as const, href: `mailto:${member.uw_email || member.personal_email}` }]
                : []),
              ...officerLinks(officersOfOpen),
            ]
          : []
      }
      stats={
        member
          ? [
              { label: "Joined", value: fmtDate(member.join_date.slice(0, 10)) },
              { label: "Graduation year", value: member.grad_year || "—" },
              { label: "Campus", value: member.campus || "—" },
            ]
          : []
      }
      status={detailError ? <div class="person-body"><ErrorState error={detailError} onRetry={retry} /></div> : !!error && !data ? <div class="person-body"><ErrorState error={error} onRetry={reload} /></div> : !member ? <div class="person-body"><Loading rows={6} /></div> : undefined}
      tabs={
        member
          ? [
              {
                key: "overview",
                label: "Overview",
                render: () => (
                  <>
                    {detail?.removal && <RemovalFacts removal={detail.removal} />}
                    {detail?.potentialAlum && (
                      <PersonSection title="Potential alum">
                        <PersonFacts
                          facts={[
                            ["Marked", fmtDate(detail.potentialAlum.markedAt)],
                            ["Marked by", detail.potentialAlum.markedBy || "Unknown"],
                            ...(detail.potentialAlum.note ? [["Note", detail.potentialAlum.note] as [string, string]] : []),
                          ]}
                        />
                      </PersonSection>
                    )}
                    <PersonSection title="Membership record">
                      <PersonFacts
                        facts={[
                          ["Person ID", <span class="mono">{member.person_id}</span>],
                          ["Join date", fmtDate(member.join_date.slice(0, 10))],
                          ["Has been officer", member.has_been_cseed_officer ? "Yes" : "No"],
                        ]}
                      />
                    </PersonSection>
                    <PersonSection title="Contact and profile">
                      <PersonFacts facts={fields.map(([key, label]) => [label, member[key], key])} />
                    </PersonSection>
                    {!canEditMembers && <p class="muted small">Editing member records requires the “Edit officers” permission.</p>}
                  </>
                ),
              },
              ...(canEditMembers && !detail?.removal
                ? [
                    {
                      key: "manage",
                      label: "Manage",
                      render: () => (
                        <div class="stack">
                        <MemberEditor
                          key={member.person_id}
                          member={member}
                          actorName={me.name}
                          connected={data?.connected ?? false}
                          edit={edit ?? { draft: member, note: "" }}
                          onEdit={setEdit}
                          onBusy={setSaving}
                          onSaved={(p, message) => {
                            setDetail((d) => d && { ...d, member: p });
                            setEdit(null);
                            reload();
                            onSaved(message);
                          }}
                        />
                        <FormerMark
                          member={member}
                          connected={data?.connected ?? false}
                          current={officersOfOpen.length > 0}
                          onChanged={(p, message) => {
                            renew({ member: p });
                            reload();
                            onSaved(message);
                          }}
                          onStale={() => {
                            reload();
                            // Read again under what is typed above, which retry would drop.
                            void api("memberDetail", { params: { id: member.person_id } }).then(renew, () => {});
                          }}
                        />
                        </div>
                      ),
                    },
                  ]
                : []),
            ]
          : []
      }
    />
  );
}
