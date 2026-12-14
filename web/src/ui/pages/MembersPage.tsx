import { can } from '../../lib/session';
import { fmtDate, fmtDateTime, fmtShort, fmtTime, plural, todayPacific } from '../../lib/format';
import { useEffect, useRef, useState } from "preact/hooks";
import { Gate } from "../shell/Gate";
import { PERSON_MARK, PersonDrawer, PersonFacts, PersonSection, usePersonParam } from "../components/PersonDrawer";
import { PeopleChip, PersonCell } from "../components/PeopleTable";
import { DataTable, PageActions, type Column } from "../components/kit";
import { Toolbar, ToolbarSearch, ToolbarSelect } from "../components/Toolbar";
import { api, endpointUrl, fieldErrors } from "../../lib/api/client";
import type { BodyOf, ResponseOf } from "../../lib/api/client";
import { useApi } from "../../lib/api/useApi";
import type { CurrentUser, Member } from "../../lib/contracts";
import { navigate, useSearch } from "../../lib/nav";
import { recordAt } from "../../lib/records";
import { href } from "../../lib/routes";
import { ErrorState, Loading } from "../components/states";
import { StatRow } from "../components/StatRow";
import { RowMenu } from "../components/people";
import { ConfirmDialog, PastRemovals, removalLine, RemovalFacts, useMemberAdmin } from "../views/MemberAdmin";
import { listHref, termLabel, termOf } from "../views/analytics/lists";
import { MemberProfile } from "../views/MemberProfile";
import { OfficerSummaryDrawer } from "../views/OfficerSummary";
import { NeedsReview } from "../components/PeopleReviews";
import "../../styles/tidy-people.css";
import "../../styles/members.css";
import { usePresence } from "../../lib/live";
import { RichText } from "../richtext/RichText";
import { RichTextView } from "../richtext/RichTextView";

type Filters = {
  q: string;
  campus: string;
  gradYear: string;
  officer: "" | "yes" | "no";
  /** Members removed in the last 30 days, instead of the directory. */
  removed: "" | "yes";
};
const EMPTY: Filters = { q: "", campus: "", gradYear: "", officer: "", removed: "" };
const fields = [
  ["first_name", "First name"],
  ["last_name", "Last name"],
  ["preferred_name", "Preferred name"],
  ["uw_email", "UW email"],
  ["cs_email", "CS email"],
  ["personal_email", "Personal email"],
  ["major", "Major"],
  ["grad_year", "Graduation year"],
  ["campus", "Campus"],
  ["pronouns", "Pronouns"],
] as const;
/** "Dec 9, 6:00 AM", with the year when it isn't this one. */
const stamp = (n: number) => {
  const at = new Date(n).toISOString();
  return todayPacific(new Date(n)).slice(0, 4) === todayPacific().slice(0, 4) ? `${fmtShort(at)}, ${fmtTime(at)}` : fmtDateTime(at);
};
/** Synced daily: past this, the list may be out of date. */
const STALE = 36 * 3600_000;
export default function MembersPage() {
  // The list's four boxes. A profile's address hides them (members.css).
  return <Gate label="members" tiles={4}>{(me) => <Members me={me} />}</Gate>;
}
const fullName = (m: Pick<Member, "first_name" | "last_name">) => `${m.first_name} ${m.last_name}`;

type MembersData = ResponseOf<"membersList">;
/** One line of the directory: a member, or an officer with no member record. */
type Row = { id: string; name: string; officer?: MembersData["officerRows"][number]; member?: Member };
interface ListState {
  filters: Filters;
  offset: number;
}

/** `/members` is the directory with its quick drawer (`?person=`); `/members/<id>` is that person's profile. */
function Members({ me }: { me: CurrentUser }) {
  useSearch();
  // Kept here, so the way back from a profile finds the list as it was.
  const [list, setList] = useState<ListState>({ filters: EMPTY, offset: 0 });
  /** The member whose Manage tab the profile's "Edit details" opens. */
  const [managing, setManaging] = useState<string | null>(null);
  const at = recordAt(location.pathname);
  if (at?.route.list === "/members")
    return (
      <MemberProfile
        key={at.id}
        me={me}
        id={at.id}
        onEdit={(id) => {
          setManaging(id);
          navigate(`/members?person=${encodeURIComponent(id)}`);
          // Closing the drawer goes back to the profile.
          history.replaceState({ ...(history.state ?? {}), [PERSON_MARK]: true }, "", location.href);
        }}
      />
    );
  return <Directory me={me} list={list} onList={setList} managing={managing} onManaged={() => setManaging(null)} />;
}

/** What is typed on the Manage tab: kept here, so another tab or a failed save never loses it. */
interface MemberEdit {
  draft: Member;
  note: string;
}
const changedFields = (draft: Member, member: Member) => fields.filter(([key]) => (draft[key] || null) !== (member[key] || null));

/** The four figures above the list: the club's, whatever the list is filtered to. Each counts by itself, so one that fails leaves the others. `officers` comes with the list: undefined until then, null when it failed. */
function Figures({ officers, version }: { officers: number | null | undefined; version: number }) {
  const today = todayPacific();
  const { key, from } = termOf(today);
  const growth = useApi("analyticsGrowth", { query: { months: 1 } });
  const joined = useApi("analyticsPeople", { query: { list: "joined", from, to: today, limit: 1 } });
  const attendance = useApi("analyticsAttendance", { query: { months: 1 } });
  // After a sync, a removal or an undo.
  useEffect(() => {
    if (version) for (const s of [growth, joined, attendance]) s.reload();
  }, [version]);
  const term = termLabel(key);
  const tile = (state: { status: string }, value: number | undefined, sub: string, to?: string) =>
    state.status === "loading" ? { value: "", loading: true } : value === undefined ? { value: "–", sub: "couldn't load" } : { value, sub, href: value ? to : undefined };
  const list = (params: Parameters<typeof listHref>[1]) => listHref(new URLSearchParams(), params);
  return (
    <StatRow
      label="Members summary"
      tiles={[
        { label: "Members", icon: "users", hue: "blue", ...tile(growth, growth.data?.members, "in the club today") },
        { label: "New this term", icon: "user", hue: "violet", ...tile(joined, joined.data?.total, `joined in ${term}`, list({ list: "joined", from, to: today })) },
        { label: "Active this term", icon: "check", hue: "green", ...tile(attendance, attendance.data?.terms.find((t) => t.term === key)?.members ?? (attendance.data && 0), "came to an event", list({ list: "active", in: key, kind: "member" })) },
        { label: "Officers", icon: "badge", hue: "amber", ...(officers === undefined ? { value: "", loading: true } : officers === null ? { value: "–", sub: "couldn't load" } : { value: officers, sub: "on the board now", href: "/officers" }) },
      ]}
    />
  );
}

function Directory({ me, list, onList, managing, onManaged }: { me: CurrentUser; list: ListState; onList: (l: ListState) => void; managing: string | null; onManaged: () => void }) {
  const canEditMembers = can(me, 'edit_officers');
  const [filters, setFilters] = useState<Filters>(list.filters),
    [search, setSearch] = useState(list.filters.q),
    [offset, setOffset] = useState(list.offset),
    [tick, setTick] = useState(0);
  useEffect(() => onList({ filters, offset }), [filters, offset]);
  useEffect(() => onManaged, []);
  const [data, setData] = useState<ResponseOf<"membersList"> | null>(null),
    [loading, setLoading] = useState(true),
    [error, setError] = useState(""),
    [status, setStatus] = useState(""),
    [syncFailure, setSyncFailure] = useState(""),
    [syncing, setSyncing] = useState(false);
  const person = usePersonParam("id");
  const detailId = person.personId;
  const [detail, setDetail] = useState<ResponseOf<"memberDetail"> | null>(null),
    [detailError, setDetailError] = useState<unknown>(null);
  const member = detail?.member ?? null;
  const [edit, setEdit] = useState<MemberEdit | null>(null),
    [saving, setSaving] = useState(false);
  const unsaved = !!member && !!edit && (changedFields(edit.draft, member).length > 0 || !!edit.note.trim());
  const admin = useMemberAdmin(me, {
    onChanged: () => setTick((t) => t + 1),
    onMarked: (id, potentialAlum) => setDetail((d) => (d?.member.person_id === id ? { ...d, potentialAlum } : d)),
    // Everything but a saved mark is reported on the page, so the drawer gets out of its way.
    onOutcome: () => {
      setEdit(null);
      person.close();
    },
  });
  const limit = 25;
  // An officer with no membership record opens here too, as a read-only officer summary.
  const openOfficer = detailId
    ? (data?.officerRows.find((o) => o.id === detailId) ??
      data?.officers.find((o) => o.id === detailId && !o.memberId))
    : undefined;
  useEffect(() => {
    if (filters.q === search) return;
    const timer = setTimeout(() => {
      setFilters((f) => (f.q === search ? f : { ...f, q: search }));
      setOffset(0);
    }, 250);
    return () => clearTimeout(timer);
  }, [search]);
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    api("membersList", {
      query: {
        ...filters,
        officer: filters.officer || undefined,
        removed: filters.removed || undefined,
        limit,
        offset,
      },
      signal: controller.signal,
    }).then(
      (d) => {
        // The last rows of the last page are gone: go to the page that is last now.
        if (offset && d.total <= offset) return setOffset(Math.max(0, Math.ceil(d.total / limit) - 1) * limit);
        setData(d);
        setLoading(false);
      },
      (e) => {
        if (e.name !== "AbortError") {
          setError(e.message);
          setLoading(false);
        }
      },
    );
    return () => controller.abort();
  }, [filters, offset, tick]);
  useEffect(() => {
    setDetail(null);
    setDetailError(null);
    setEdit(null);
    if (!detailId) onManaged();
    // Wait for the list so an officer id is not looked up as a member.
    if (!detailId || !data || openOfficer) return;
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
  }, [detailId, !!data, openOfficer?.id]);
  // Officers are club members: current officers are listed too (display only). One that shares an
  // email with a member row badges that row instead of adding a second line.
  const officers = data?.officers ?? [];
  const officerOf = new Map(officers.flatMap((o) => (o.memberId ? [[o.memberId, o] as const] : [])));
  // Officer-only rows are part of the paged directory: the server counts and pages them with the members.
  const extras = data?.officerRows ?? [];
  const showingRemoved = filters.removed === "yes";
  const removals = new Map((data?.removals ?? []).map((r) => [r.personId, r]));
  const alums = new Set(data?.potentialAlums ?? []);
  const filtered = !!(search || filters.q || filters.campus || filters.gradYear || filters.officer);
  const clearFilters = () => {
    setFilters(EMPTY);
    setSearch("");
    setOffset(0);
  };
  const rows: Row[] = [
    ...extras.map((officer) => ({ id: officer.id, name: officer.name, officer })),
    ...(data?.items ?? []).map((member) => ({ id: member.person_id, name: fullName(member), member })),
  ];
  const goesBy = (m: Member) => m.preferred_name && m.preferred_name !== m.first_name && `Goes by ${m.preferred_name}`;
  const officerChip = ({ officer, member: m }: Row) =>
    officer || (m && officerOf.has(m.person_id)) ? (
      <PeopleChip hue="blue" data={{ "data-officer-badge": "" }}>Officer</PeopleChip>
    ) : m?.has_been_cseed_officer ? (
      <PeopleChip ghost>Former</PeopleChip>
    ) : null;
  const removal = (r: Row) => removalLine(removals.get(r.id)) || "";
  const columns: Column<Row>[] = [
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
          onOpen={() => person.open(id)}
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
    { key: "email", label: "UW email", width: "25%", hideUnder: 620, title: (r) => r.officer?.email || r.member?.uw_email || undefined, render: (r) => r.officer?.email || r.member?.uw_email || <span class="muted">—</span> },
    ...(showingRemoved
      ? [{ key: "removal", label: "Removed", width: "40%", title: removal, render: removal } satisfies Column<Row>]
      : ([
          { key: "major", label: "Major", width: "19%", title: (r) => r.member?.major || undefined, render: (r) => r.member?.major || <span class="muted">—</span> },
          { key: "year", label: "Grad year", width: "9%", render: (r) => r.member?.grad_year || <span class="muted">—</span> },
          { key: "campus", label: "Campus", width: "9%", hideUnder: 760, title: (r) => r.member?.campus || undefined, render: (r) => r.member?.campus || <span class="muted">—</span> },
          { key: "joined", label: "Joined", width: "11%", hideUnder: 1000, render: (r) => (r.member ? fmtDate(r.member.join_date.slice(0, 10)) : <span class="muted">—</span>) },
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
  const synced = !data ? "" : !data.connected ? "Not connected" : data.lastSync ? `Synced ${stamp(data.lastSync)}` : "Not synced yet";
  const stale = !!data?.connected && !data.syncError && !!data.lastSync && Date.now() - data.lastSync > STALE;
  const change = (key: keyof Filters, value: string) => {
    setFilters({ ...filters, [key]: value });
    setOffset(0);
  };
  async function sync() {
    setSyncing(true);
    setStatus("");
    setSyncFailure("");
    try {
      const d = await api("cloudflareSync");
      setStatus(
        d.connected ? "Sync complete." : "Server credentials are not set.",
      );
      setTick((t) => t + 1);
    } catch (e) {
      setSyncFailure((e as Error).message);
      setTick((t) => t + 1);
    } finally {
      setSyncing(false);
    }
  }
  // Connection state can insert a notice and change the status width. Commit the
  // initial directory with that state known, rather than moving a painted table.
  // The boxes are there from the first paint: the same <Figures> in both, so it isn't made twice.
  const waiting = !data && loading;
  const officerOfOpen = member ? officerOf.get(member.person_id) : undefined;
  return (
    <>
      <PageActions>
        {canEditMembers && !waiting && (
          <>
            {!showingRemoved && (
              <a
                class="btn"
                href={endpointUrl("membersExport", {
                  query: { q: filters.q, campus: filters.campus, gradYear: filters.gradYear, officer: filters.officer || undefined },
                })}
              >
                Export CSV
              </a>
            )}
            <button class="btn" disabled={syncing} onClick={sync}>
              {syncing ? "Syncing…" : "Sync now"}
            </button>
          </>
        )}
      </PageActions>
      <div class="members-page tidy tidy-people">
      <Figures officers={data ? data.officers.length : waiting ? undefined : null} version={tick} />
      {waiting ? <Loading rows={6} label="Loading members" /> : <>
      {status && (
        <p role="status" class="notice members-notice">
          {status}
        </p>
      )}
      {syncFailure && (
        <p role="alert" class="notice notice--negative members-notice">
          {syncFailure}
        </p>
      )}
      {admin.notice}
      {!!data?.unfinishedRemovals && !admin.notice && (
        <div class="notice notice--attention members-notice members-outcome" data-unfinished-removals>
          <span>
            {data.unfinishedRemovals === 1 ? "A removal or its undo isn’t" : `${data.unfinishedRemovals} removals or undos aren’t`} finished: Cloudflare and the dashboard disagree, so an officer account may be on or
            off when it shouldn’t be. Open each one under Show removed to finish it.
          </span>
          {!showingRemoved && (
            <button type="button" class="btn btn--small" onClick={() => change("removed", "yes")}>
              Show removed
            </button>
          )}
        </div>
      )}
      <NeedsReview version={tick} />
      {data && !data.connected && (
        <p class="notice members-notice" data-sync-notice>
          <strong>Not connected.</strong> Membership sync is set up in the server configuration: once whoever runs the server adds the Cloudflare credentials, daily sync begins.
        </p>
      )}
      {data?.syncError && (
        <p role="status" class="notice notice--attention members-notice" data-sync-notice>
          The latest sync failed. Showing the last successful mirror{data.lastSync ? `, from ${stamp(data.lastSync)}` : ""}.
        </p>
      )}
      {stale && (
        <p role="status" class="notice notice--attention members-notice" data-sync-notice>
          The last sync was {stamp(data!.lastSync!)}. It should run every day, so this list may be out of date.
        </p>
      )}
      <section class="tidy-people-card" aria-label="Member directory" aria-busy={loading || undefined} data-people-card="members">
        <div class="tidy-people-tools">
          <Toolbar
            note={<span data-members-sync>{synced}</span>}
            filters={{
              id: "member-filters",
              controls: (
                <>
                  <ToolbarSelect aria-label="Campus" data-filter-set={filters.campus || undefined} value={filters.campus} onChange={(e) => change("campus", e.currentTarget.value)}>
                    <option value="">All campuses</option>
                    {data?.facets.campus.map((v) => <option key={v}>{v}</option>)}
                  </ToolbarSelect>
                  <ToolbarSelect aria-label="Graduation year" data-filter-set={filters.gradYear || undefined} value={filters.gradYear} onChange={(e) => change("gradYear", e.currentTarget.value)}>
                    <option value="">All years</option>
                    {data?.facets.grad_year.map((v) => <option key={v}>{v}</option>)}
                  </ToolbarSelect>
                  <ToolbarSelect aria-label="Has been officer" data-filter-set={filters.officer || undefined} value={filters.officer} onChange={(e) => change("officer", e.currentTarget.value)}>
                    <option value="">Everyone</option>
                    <option value="yes">Has been officer</option>
                    <option value="no">Never officer</option>
                  </ToolbarSelect>
                  {admin.enabled && (
                    <label class="members-removed">
                      <input type="checkbox" checked={showingRemoved} onChange={(e) => change("removed", e.currentTarget.checked ? "yes" : "")} />
                      Show removed
                    </label>
                  )}
                  {(filtered || showingRemoved) && <button type="button" class="linkish" onClick={clearFilters}>Clear filters</button>}
                </>
              ),
            }}
          >
            <ToolbarSearch id="member-search" label="Search members" value={search} placeholder="Name or email" onInput={setSearch} />
          </Toolbar>
        </div>
        {error && (
          <p role="alert" class="notice members-notice">
            {error}{" "}
            <button class="btn" onClick={() => setTick((t) => t + 1)}>
              Retry
            </button>
          </p>
        )}
        {data && (
            <>
              {rows.length ? (
                <DataTable
                  compact="people"
                  caption="CSEED membership directory"
                  rows={rows}
                  columns={columns}
                  rowKey={(r) => r.id}
                  rowData={(r) => ({ "data-person-row": r.id, ...(r.officer ? { "data-officer-row": r.id } : {}), ...(showingRemoved ? { "data-removed": "" } : {}) })}
                  onOpen={(r) => person.open(r.id)}
                />
              ) : (
                <div class="state people-empty">
                  <p class="state-title">
                    {filtered ? "No members match." : showingRemoved ? "No removed members" : data.connected ? "No members yet" : "Waiting for Cloudflare"}
                  </p>
                  {filtered ? (
                    <button type="button" class="btn btn--small" onClick={clearFilters}>Clear filters</button>
                  ) : (
                    <p class="muted">{showingRemoved ? "Members removed in the last 30 days are listed here, so you can undo it." : "Your directory will appear after the first sync."}</p>
                  )}
                </div>
              )}
              <nav class="list-foot members-pagination" aria-label="Member pagination">
                <span>
                  <span role="status">
                    {data.total === 0
                      ? `0 ${showingRemoved ? "removed " : ""}members`
                      : `${data.offset + 1}–${Math.min(data.offset + data.limit, data.total)} of ${data.total.toLocaleString()}${showingRemoved ? " removed" : ""}`}
                  </span>
                  <span class="members-synced">{synced}</span>
                </span>
                <div class="action-row">
                  <button
                    type="button"
                    class="btn btn--small"
                    disabled={offset === 0}
                    aria-disabled={loading ? "true" : undefined}
                    onClick={() => {
                      if (!loading) setOffset(Math.max(0, offset - limit));
                    }}
                  >
                    Previous
                  </button>
                  <button
                    type="button"
                    class="btn btn--small"
                    disabled={offset + limit >= data.total}
                    aria-disabled={loading ? "true" : undefined}
                    onClick={() => {
                      if (!loading) setOffset(offset + limit);
                    }}
                  >
                    Next
                  </button>
                </div>
              </nav>
              <PastRemovals items={data.pastRemovals ?? []} menu={admin.pastItems} />
            </>
        )}
      </section>
      </>}
      </div>
      {waiting ? null : openOfficer ? (
        <OfficerSummaryDrawer officer={openOfficer} onClose={person.close} />
      ) : (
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
              ) : officerOfOpen ? (
                <PeopleChip hue="blue">Officer</PeopleChip>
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
                ...(officerOfOpen ? [{ label: "Officer profile", icon: "user" as const, href: `/officers?person=${encodeURIComponent(officerOfOpen.id)}` }] : []),
              ]
            : []
        }
        stats={
          member
            ? [
                { label: "Joined", value: member.join_date.slice(0, 10) },
                { label: "Graduation year", value: member.grad_year || "—" },
                { label: "Campus", value: member.campus || "—" },
              ]
            : []
        }
        status={detailError ? <div class="person-body"><ErrorState error={detailError} /></div> : error && !data ? <div class="person-body"><ErrorState error={new Error(error)} onRetry={() => setTick((t) => t + 1)} /></div> : !member ? <div class="person-body"><Loading rows={6} /></div> : undefined}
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
                            ["Join date", member.join_date.slice(0, 10)],
                            ["Has been officer", member.has_been_cseed_officer ? "Yes" : "No"],
                          ]}
                        />
                      </PersonSection>
                      <PersonSection title="Contact and profile">
                        <PersonFacts facts={fields.map(([key, label]) => [label, member[key] || "Not provided", key])} />
                      </PersonSection>
                      {!canEditMembers && <p class="muted small">Editing member records requires Edit officers.</p>}
                    </>
                  ),
                },
                ...(canEditMembers && !detail?.removal
                  ? [
                      {
                        key: "manage",
                        label: "Manage",
                        render: () => (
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
                              setTick((t) => t + 1);
                              setStatus(message);
                            }}
                          />
                        ),
                      },
                    ]
                  : []),
              ]
            : []
        }
      />
      )}
      {admin.dialog}
    </>
  );
}
function MemberEditor({
  member,
  connected,
  actorName,
  edit: { draft, note },
  onEdit,
  onBusy,
  onSaved,
}: {
  member: Member;
  connected: boolean;
  actorName: string;
  edit: MemberEdit;
  onEdit: (e: MemberEdit) => void;
  onBusy: (busy: boolean) => void;
  onSaved: (p: Member, message: string) => void;
}) {
  const setDraft = (next: Member) => onEdit({ draft: next, note });
  const setNote = (next: string) => onEdit({ draft, note: next });
  const [review, setReview] = useState(false),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    // Shown here too: the drawer covers the page's own status line.
    [saved, setSaved] = useState(""),
    [issues, setIssues] = useState<Record<string, string>>({});
  // The message lands under the form, where it would start below the edge of the drawer.
  const savedRef = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (saved) savedRef.current?.scrollIntoView({ block: "center" });
  }, [saved]);
  const noteLive = usePresence(`member:${member.person_id}`, "auditNote", { overwrites: false });
  const changed = changedFields(draft, member);
  async function save() {
    setBusy(true);
    onBusy(true);
    setError("");
    setIssues({});
    const body: BodyOf<"memberUpdate"> = { auditNote: note };
    for (const [key] of changed) {
      if (key === "first_name" || key === "last_name") body[key] = draft[key];
      else body[key] = draft[key] || null;
    }
    try {
      const d = await api("memberUpdate", {
        params: { id: member.person_id },
        body,
      });
      const { first_name: name } = d.member;
      const message = [
        "Member saved to Cloudflare D1.",
        d.eventsMoved && `${plural(d.eventsMoved, "event")} moved with the email address.`,
        d.eventsKept &&
          `${plural(d.eventsKept, "event")} under the removed email ${d.eventsKept === 1 ? "stays" : "stay"} with ${name}, and will move only if that email is added to another member.`,
        ...d.emailsShared.map((s) => `${s.email} is also on ${s.member}'s record. Until only one of them has it, its events may show under the wrong member.`),
      ]
        .filter(Boolean)
        .join(" ");
      setSaved(message);
      onSaved(d.member, message);
      setReview(false);
    } catch (e) {
      setError((e as Error).message);
      const errors = fieldErrors(e);
      setIssues(errors);
      if (Object.keys(errors).length) setReview(false);
    } finally {
      setBusy(false);
      onBusy(false);
    }
  }
  return (
    <div class="stack">
        <form
          class="stack"
          onSubmit={(e) => {
            e.preventDefault();
            setSaved("");
            setReview(true);
          }}
        >
          <h3>Edit website record</h3>
          <p class="notice">
            Saving writes to Cloudflare D1, the source for the public membership
            site.
          </p>
          <fieldset
            disabled={busy || !connected || review}
            class="members-edit-fields"
          >
            {fields.map(([key, label]) => (
              <label class="field" key={key}>
                <span class="field-label">{label}</span>
                <input
                  class="input"
                  type="text"
                  inputMode={key.endsWith("email") ? "email" : "text"}
                  maxLength={254}
                  required={key === "first_name" || key === "last_name"}
                  value={draft[key] ?? ""}
                  onInput={(e) =>
                    setDraft({ ...draft, [key]: e.currentTarget.value })
                  }
                  aria-invalid={issues[key] ? "true" : "false"}
                  aria-describedby={
                    issues[key] ? "member-" + key + "-error" : undefined
                  }
                />
                {issues[key] && (
                  <span id={"member-" + key + "-error"} role="alert">
                    {issues[key]}
                  </span>
                )}
              </label>
            ))}
            <label class="field members-audit">
              <span class="field-label">Audit note</span>
              <RichText
                size="short"
                required
                maxLength={2000}
                value={note}
                onChange={setNote}
                placeholder="Why is this record changing?"
                disabled={busy || !connected || review}
                presence={noteLive}
              />
              <span class="field-hint">
                Required. Saved with your name and the changed fields.
              </span>
            </label>
          </fieldset>
          {!connected && (
            <p class="notice">
              Not connected. Editing is available after Cloudflare is
              configured.
            </p>
          )}
          {saved && (
            <p role="status" class="notice" ref={savedRef}>
              {saved}
            </p>
          )}
          {error && !review && (
            <p role="alert" class="notice">
              {error}
            </p>
          )}
          {review ? (
            <ConfirmDialog label="Confirm D1 update" busy={busy} onClose={() => setReview(false)}>
              <div class="stack">
                <h3 tabIndex={-1}>Confirm D1 update</h3>
                <p>
                  {member.first_name} {member.last_name} · {member.person_id}
                </p>
                <div class="table-wrap">
                  <table class="dt">
                    <caption class="visually-hidden">
                      Fields that will change
                    </caption>
                    <thead>
                      <tr>
                        <th scope="col">Field</th>
                        <th scope="col">Current</th>
                        <th scope="col">New</th>
                      </tr>
                    </thead>
                    <tbody>
                      {changed.map(([key, label]) => (
                        <tr key={key}>
                          <td class="dt-primary" data-label="Field">
                            {label}
                          </td>
                          <td data-label="Current">
                            {member[key] || "Not provided"}
                          </td>
                          <td data-label="New">
                            {draft[key] || "Not provided"}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                <p class="field-hint">Changing this record as {actorName}.</p>
                {error && (
                  <p class="notice" role="alert">
                    {error}
                  </p>
                )}
                <div>Audit note: <RichTextView value={note} /></div>
                <div class="action-row">
                  <button
                    class="btn btn--primary"
                    type="button"
                    disabled={busy}
                    onClick={save}
                  >
                    {busy ? "Saving…" : "Confirm and write to D1"}
                  </button>
                  <button
                    class="btn"
                    type="button"
                    disabled={busy}
                    onClick={() => setReview(false)}
                  >
                    Back to edit
                  </button>
                </div>
              </div>
            </ConfirmDialog>
          ) : (
            <button
              class="btn btn--primary"
              type="submit"
              disabled={!connected || !changed.length || !note.trim()}
            >
              Review changes
            </button>
          )}
        </form>
    </div>
  );
}
