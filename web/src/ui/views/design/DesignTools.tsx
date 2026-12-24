import { DESIGN_FILTERS, FILTER_LABEL, TYPE_LABEL, type DesignFilter } from '../../../lib/design';
import { DESIGN_TYPES, type DesignType } from '../../../lib/contracts';
import { setParams } from '../../../lib/nav';
import { Toolbar, ToolbarSearch } from '../../components/Toolbar';

export type View = 'board' | 'list' | 'mine';
const VIEW_LABEL: Record<View, string> = {
  board: 'Board',
  list: 'List',
  mine: 'My work',
};
/** The "All designers" filter's value for requests nobody has taken. */
export const NOBODY = 'none';

/** The row above the requests: search, filters (My work has none) and the view switch. */
export function DesignTools({ view, filter, type, designer, people, q, setQ, clear }: {
  view: View;
  filter: DesignFilter;
  type: DesignType | null;
  designer: string;
  /** Who can be picked as the designer: id and name. */
  people: Iterable<[string, string]>;
  q: string;
  setQ: (q: string) => void;
  /** Given while there is something to clear. */
  clear: (() => void) | undefined;
}) {
  return (
    <Toolbar
      filters={view === 'mine' ? undefined : { id: 'design-filters', on: Number(filter !== 'all') + Number(!!type) + Number(!!designer), clear, controls: (
        <>
          <div class="segmented" role="group" aria-label="Show">
            {DESIGN_FILTERS.map((k) => (
              <button type="button" class="segment" key={k} aria-pressed={filter === k} data-filter={k} onClick={() => setParams({ filter: k === 'all' ? null : k }, { replace: true })}>
                {FILTER_LABEL[k]}
              </button>
            ))}
          </div>
          <select class="select tools-pick" aria-label="Type" value={type ?? ''} data-filter-set={type ? '' : undefined} data-type-filter onChange={(e) => setParams({ type: e.currentTarget.value || null }, { replace: true })}>
            <option value="">All types</option>
            {DESIGN_TYPES.map((k) => (
              <option value={k} key={k}>
                {TYPE_LABEL[k]}
              </option>
            ))}
          </select>
          <select class="select tools-pick" aria-label="Designer" value={designer} data-filter-set={designer ? '' : undefined} onChange={(e) => setParams({ designer: e.currentTarget.value || null }, { replace: true })}>
            <option value="">All designers</option>
            {[...people].map(([id, name]) => (
              <option value={id} key={id}>
                {name}
              </option>
            ))}
            <option value={NOBODY}>Nobody yet</option>
          </select>
        </>
      ) }}
      end={
        <div class="segmented tools-views design-views" role="group" aria-label="View">
          {(['board', 'list', 'mine'] as const).map((k) => (
            <button type="button" class="segment" key={k} aria-pressed={view === k} data-view={k} onClick={() => setParams({ view: k }, { replace: true })}>
              {VIEW_LABEL[k]}
            </button>
          ))}
        </div>
      }
    >
      <ToolbarSearch id="design-search" label="Search requests" placeholder="Title, event or program" value={q} onInput={setQ} />
      {view === 'mine' && q.trim() && (
        <button type="button" class="linkish tools-clear" onClick={() => setQ('')}>
          Clear search
        </button>
      )}
    </Toolbar>
  );
}
