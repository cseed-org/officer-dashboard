import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { api } from "../../lib/api/client";
import type { Member } from "../../lib/contracts";
import { errorMessage } from "./states";
import "./member-picker.css";

const memberName = (m: Member) => `${m.preferred_name || m.first_name} ${m.last_name}`.trim();

/**
 * Finds a Members record by searching the mirror (name or email) instead of typing an ID. In a form
 * it submits as the `memberId` field; Clear empties it. `onPick` hears of both. With `accounts`, a
 * member who has an officer account is marked.
 */
export function MemberPicker({ initial = null, onPick, accounts }: { initial?: string | null; onPick?: (m: Member | null) => void; accounts?: boolean }) {
  const [id, setId] = useState<string | null>(initial);
  const [label, setLabel] = useState<string>(initial ? "Linked member record" : "");
  const [q, setQ] = useState("");
  /** The answer to `q` as it is now; null while there is none. */
  const [results, setResults] = useState<Member[] | null>(null);
  const [officers, setOfficers] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [active, setActive] = useState(0);
  /** Escape closed the list; the next words open it again. */
  const [dismissed, setDismissed] = useState(false);
  /** The words in the field now, before any render: an answer to other words is dropped. */
  const words = useRef("");
  const field = useRef<HTMLInputElement>(null);
  const clear = useRef<HTMLButtonElement>(null);
  /** Choosing takes the search away and Clear takes itself away: the focus goes to what comes instead. */
  const moved = useRef(false);
  useLayoutEffect(() => {
    if (moved.current) (id ? clear : field).current?.focus();
    moved.current = false;
  }, [id]);
  const listId = useRef(`member-picker-${Math.random().toString(36).slice(2)}`).current;
  useEffect(() => {
    if (!initial) return;
    const ctrl = new AbortController();
    api("memberDetail", { params: { id: initial }, signal: ctrl.signal })
      .then((r) => setLabel(`${memberName(r.member)}${r.member.uw_email ? ` · ${r.member.uw_email}` : ""}`))
      .catch(() => setLabel(`Member ${initial}`));
    return () => ctrl.abort();
  }, [initial]);
  const term = q.trim();
  const shown = dismissed ? null : results;
  const search = (text: string) => {
    setQ(text);
    if (text.trim() === words.current) return;
    words.current = text.trim();
    setDismissed(false);
    setResults(null);
    setError("");
    setFailed(false);
  };
  useEffect(() => {
    if (term.length < 2) return;
    const ctrl = new AbortController();
    const t = setTimeout(() => {
      api("membersList", { query: { q: term, limit: 8, rows: "members" }, signal: ctrl.signal })
        .then((r) => {
          if (ctrl.signal.aborted || words.current !== term) return;
          setResults(r.items);
          setOfficers(r.officers.flatMap((o) => o.memberId ?? []));
          setActive(0);
          setError(r.connected ? "" : "The Members mirror isn't connected, so there is nothing to search yet.");
        })
        .catch((e) => {
          if (ctrl.signal.aborted || words.current !== term) return;
          setError(errorMessage(e));
          setFailed(true);
        });
    }, 200);
    return () => {
      clearTimeout(t);
      ctrl.abort();
    };
  }, [term, attempt]);
  const pick = (m: Member) => {
    moved.current = true;
    setId(m.person_id);
    setLabel(`${memberName(m)}${m.uw_email ? ` · ${m.uw_email}` : ""}`);
    search("");
    onPick?.(m);
  };
  return (
    <div class="lp-member-picker" data-member-picker>
      <input type="hidden" name="memberId" value={id ?? ""} />
      {id ? (
        <div class="lp-picked">
          <span>
            <span class="field-label">Member record</span>
            <strong>{label}</strong>
          </span>
          <button ref={clear} type="button" class="btn btn--small" onClick={() => { moved.current = true; setId(null); setLabel(""); onPick?.(null); }}>
            Clear
          </button>
        </div>
      ) : (
        <label class="field">
          <span class="field-label">
            Member record
          </span>
          <input
            ref={field}
            class="input"
            type="search"
            role="combobox"
            list={undefined}
            aria-expanded={!!shown?.length}
            aria-controls={listId}
            aria-autocomplete="list"
            aria-activedescendant={shown?.length ? `${listId}-${active}` : undefined}
            placeholder="Search members by name or email"
            value={q}
            onInput={(e) => search(e.currentTarget.value)}
            onKeyDown={(e) => {
              // Enter chooses a match. It never saves the form while the search has words in it.
              if (e.key === "Enter" && term) e.preventDefault();
              // Only the list closes, not the form around it.
              if (e.key === "Escape" && shown) { e.preventDefault(); setDismissed(true); }
              if (!shown?.length || words.current !== term) return;
              if (e.key === "ArrowDown") { e.preventDefault(); setActive((a) => Math.min(a + 1, shown.length - 1)); }
              else if (e.key === "ArrowUp") { e.preventDefault(); setActive((a) => Math.max(a - 1, 0)); }
              else if (e.key === "Enter") { pick(shown[active]!); }
            }}
          />
        </label>
      )}
      {!id && shown && (
        <ul class="lp-picker-list" role="listbox" aria-label="Members" id={listId}>
          {shown.length ? (
            shown.map((m, i) => (
              <li
                key={m.person_id}
                id={`${listId}-${i}`}
                role="option"
                aria-selected={i === active}
                onMouseDown={(e) => { e.preventDefault(); pick(m); }}
              >
                <strong>{memberName(m)}</strong>
                <span class="muted small">{[m.uw_email, m.major, m.grad_year, accounts && officers.includes(m.person_id) && "already has an officer account"].filter(Boolean).join(" · ")}</span>
              </li>
            ))
          ) : (
            <li class="muted small" role="option" aria-disabled="true" aria-selected={false}>No members match.</li>
          )}
        </ul>
      )}
      {!id && term.length >= 2 && !results && !error && <p class="field-hint" role="status">Searching…</p>}
      {error && (
        <p class={failed ? "field-error" : "field-hint"} role={failed ? "alert" : "status"}>
          {error}{" "}
          {failed && (
            <button type="button" class="linkish" onClick={() => { setError(""); setFailed(false); setAttempt((n) => n + 1); }}>
              Try again
            </button>
          )}
        </p>
      )}
    </div>
  );
}
