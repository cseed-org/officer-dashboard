import { can } from "../../../lib/session";
import { fmtDateTime, fmtShort, fmtTime, todayPacific } from "../../../lib/format";
import { useEffect, useState } from "preact/hooks";
import { usePersonParam } from "../../components/PersonDrawer";
import { DataTable, PageActions } from "../../components/kit";
import { Toolbar, ToolbarSearch, ToolbarSelect } from "../../components/Toolbar";
import { api, endpointUrl, type ResponseOf } from "../../../lib/api/client";
import { setParams } from "../../../lib/nav";
import { useApi } from "../../../lib/api/useApi";
import type { CurrentUser } from "../../../lib/contracts";
import { errorMessage, ErrorState, Loading } from "../../components/states";
import { StatRow } from "../../components/StatRow";
import { PastRemovals, useMemberAdmin } from "./MemberAdmin";
import { listHref, termLabel, termOf } from "../analytics/lists";
import { StuckMerges } from "./MergeWith";
import { OfficerSummaryDrawer } from "./OfficerSummary";
import { NeedsReview } from "../../components/PeopleReviews";
import { fullName, type Row, memberColumns } from "./columns";
import { useMemberRecord, MemberDrawer } from "./MemberDrawer";
import "./members.css";

type Filters = {
  q: string;
  campus: string;
  gradYear: string;
  officer: "" | "yes" | "no";
  /** Members removed in the last 30 days, instead of the directory. */
  removed: "" | "yes";
};
export const EMPTY: Filters = { q: "", campus: "", gradYear: "", officer: "", removed: "" };
export interface ListState {
  filters: Filters;
  offset: number;
}

/** "Dec 9, 6:00 AM", with the year when it isn't this one. */
const stamp = (n: number) => {
  const at = new Date(n).toISOString();
  return todayPacific(new Date(n)).slice(0, 4) === todayPacific().slice(0, 4) ? `${fmtShort(at)}, ${fmtTime(at)}` : fmtDateTime(at);
};
/** Synced daily: past this, the list may be out of date. */
const STALE = 36 * 3600_000;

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

export function MemberDirectory({ me, list, onList, managing, onManaged }: { me: CurrentUser; list: ListState; onList: (l: ListState) => void; managing: string | null; onManaged: () => void }) {
  const canEditMembers = can(me, 'edit_officers');
  const [filters, setFilters] = useState<Filters>(list.filters),
    [search, setSearch] = useState(list.filters.q),
    [offset, setOffset] = useState(list.offset),
    [tick, setTick] = useState(0);
  useEffect(() => onList({ filters, offset }), [filters, offset]);
  useEffect(() => onManaged, []);
  const [data, setData] = useState<ResponseOf<"membersList"> | null>(null),
    [loading, setLoading] = useState(true),
    [error, setError] = useState<unknown>(null),
    [status, setStatus] = useState(""),
    [syncFailure, setSyncFailure] = useState(""),
    [syncing, setSyncing] = useState(false);
  const person = usePersonParam("id");
  const detailId = person.personId;
  const limit = 25;
  // An officer with no membership record opens here too, as a read-only officer summary.
  const openOfficer = detailId
    ? (data?.officerRows.find((o) => o.id === detailId) ??
      data?.officers.find((o) => o.id === detailId && !o.memberId))
    : undefined;
  // An old link to an officer who is a member opens the member.
  const isMember = data?.officers.find((o) => o.id === detailId)?.memberId;
  useEffect(() => {
    if (isMember) setParams({ person: isMember }, { replace: true });
  }, [isMember]);
  const record = useMemberRecord(detailId, data, isMember ? detailId! : openOfficer?.id, onManaged);
  const { setDetail, setEdit } = record;
  const retry = () => setTick((t) => t + 1);
  const admin = useMemberAdmin(me, {
    onChanged: retry,
    onMarked: (id, potentialAlum) => setDetail((d) => (d?.member.person_id === id ? { ...d, potentialAlum } : d)),
    // Everything but a saved mark is reported on the page, so the drawer gets out of its way.
    onOutcome: () => {
      setEdit(null);
      person.close();
    },
  });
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
    setError(null);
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
          setError(e);
          setLoading(false);
        }
      },
    );
    return () => controller.abort();
  }, [filters, offset, tick]);
  // Officer-only rows are part of the paged directory: the server counts and pages them with the members.
  const extras = data?.officerRows ?? [];
  const showingRemoved = filters.removed === "yes";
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
  const columns = memberColumns({ data, showingRemoved, admin, open: person.open });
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
    } catch (e) {
      setSyncFailure((e as Error).message);
    } finally {
      setTick((t) => t + 1);
      setSyncing(false);
    }
  }
  // Connection state can insert a notice and change the status width. Commit the
  // initial directory with that state known, rather than moving a painted table.
  // The boxes are there from the first paint: the same <Figures> in both, so it isn't made twice.
  const waiting = !data && loading;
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
      {status && <p role="status" class="notice members-notice">{status}</p>}
      {syncFailure && <p role="alert" class="notice notice--negative members-notice">{syncFailure}</p>}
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
      {!!data?.stuckMerges.length && <StuckMerges members={data.stuckMerges} />}
      <NeedsReview version={tick} onLinks={retry} />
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
      {!data ? <ErrorState error={error} onRetry={retry} /> : <section class="tidy-card" aria-label="Member directory" aria-busy={loading || undefined} data-people-card="members">
        <div class="tidy-card-tools">
          <Toolbar
            note={<span data-members-sync>{synced}</span>}
            filters={{
              id: "member-filters",
              on: [filters.campus, filters.gradYear, filters.officer, showingRemoved].filter(Boolean).length,
              clear: filtered || showingRemoved ? clearFilters : undefined,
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
                  <ToolbarSelect wide aria-label="Has been officer" data-filter-set={filters.officer || undefined} value={filters.officer} onChange={(e) => change("officer", e.currentTarget.value)}>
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
                </>
              ),
            }}
          >
            <ToolbarSearch id="member-search" label="Search members" value={search} placeholder="Name, email or Discord name" onInput={setSearch} />
          </Toolbar>
        </div>
        {!!error && (
          <p role="alert" class="notice notice--negative members-notice">
            {errorMessage(error)}{" "}
            <button type="button" class="btn btn--small" onClick={retry}>Try again</button>
          </p>
        )}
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
      </section>}
      </>}
      </div>
      {waiting ? null : openOfficer ? (
        <OfficerSummaryDrawer
          officer={openOfficer}
          onClose={person.close}
          onStale={retry}
          // The list as it is now has them on the member's line, and the member opens instead.
          onLinked={(message) => {
            setStatus(message);
            retry();
          }}
        />
      ) : (
        <MemberDrawer
          me={me}
          person={person}
          record={record}
          list={{ data, error, reload: retry }}
          admin={admin}
          managing={managing}
          onSaved={setStatus}
        />
      )}
      {admin.dialog}
    </>
  );
}
