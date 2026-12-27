import { useLayoutEffect, useRef } from 'preact/hooks';
import { normalizeAccessEmail } from '../../../lib/accessEmail';
import { isEmail } from '../../../lib/profileRules';
import { effectiveTimezone, zoneName } from '../../../lib/timezone';
import { Icon } from '../../components/Icon';
import { describe, Field } from '../../components/kit';
import { EXPIRY_DAYS, type Expiry, type ExpiryChoice } from './groups';

export interface PersonRow {
  key: number;
  name: string;
  email: string;
}
let made = 0;
export const newRow = (): PersonRow => ({ key: ++made, name: '', email: '' });
export const typed = (r: PersonRow) => !!(r.name.trim() || r.email.trim());
type Errors = Record<string, string>;
const field = (r: PersonRow, what: 'name' | 'email') => `group-${what}-${r.key}`;

/** The rows as the server takes them, and what is wrong with them, by row key (`3.email`). Empty rows are left out. */
export function readRows(rows: PersonRow[]): { people: { name: string; email: string }[]; keys: number[]; errors: Errors } {
  const errors: Errors = {};
  const used = rows.filter(typed);
  const seen = new Set<string>();
  for (const r of used) {
    const email = normalizeAccessEmail(r.email);
    if (!r.name.trim()) errors[`${r.key}.name`] = 'Enter their full name';
    if (!email) errors[`${r.key}.email`] = 'Enter their school email';
    else if (!isEmail(email)) errors[`${r.key}.email`] = 'That isn’t an email address';
    else if (seen.has(email)) errors[`${r.key}.email`] = 'This email is already in the list';
    if (email) seen.add(email);
  }
  if (!used.length && rows[0]) errors[`${rows[0].key}.name`] = 'Add at least one person';
  return { people: used.map((r) => ({ name: r.name.trim(), email: normalizeAccessEmail(r.email) ?? '' })), keys: used.map((r) => r.key), errors };
}

/** The server's errors (`people.0.email`) by row key. */
export function rowErrors(server: Errors, keys: number[]): Errors {
  const out: Errors = {};
  for (const [k, text] of Object.entries(server)) {
    const m = /^people\.(\d+)\.(name|email)$/.exec(k);
    const key = m && keys[Number(m[1])];
    if (key) out[`${key}.${m[2]}`] = text;
    else out[k] = text;
  }
  return out;
}

/** Names and emails, one person per row. Enter goes to the next field, and from the last one to a new row. */
export function PersonRows({ rows, setRows, errors, max }: { rows: PersonRow[]; setRows: (next: PersonRow[] | ((rows: PersonRow[]) => PersonRow[])) => void; errors: Errors; max: number }) {
  const focus = useRef<string | null>(null);
  const add = useRef<HTMLButtonElement>(null);
  // With the new row, not a paint later: the effect of the last key typed would look for it too soon.
  useLayoutEffect(() => {
    if (!focus.current) return;
    (document.getElementById(focus.current) ?? add.current)?.focus();
    focus.current = null;
  }, [rows]);
  const full = rows.length >= max;
  const append = () => {
    const row = newRow();
    focus.current = field(row, 'name');
    setRows((all) => [...all, row]);
  };
  const remove = (i: number) => {
    const left = rows.filter((_, n) => n !== i);
    const next = left.length ? left : [newRow()];
    focus.current = field(next[Math.min(i, next.length - 1)]!, 'name');
    setRows(next);
  };
  const enter = (e: KeyboardEvent, i: number, what: 'name' | 'email') => {
    if (e.key !== 'Enter' || e.isComposing || e.ctrlKey || e.metaKey) return;
    e.preventDefault();
    if (what === 'name') document.getElementById(field(rows[i]!, 'email'))?.focus();
    else if (rows[i + 1]) document.getElementById(field(rows[i + 1]!, 'name'))?.focus();
    else if (!full && typed(rows[i]!)) append();
  };
  const input = (r: PersonRow, i: number, what: 'name' | 'email') => {
    const id = field(r, what);
    const error = errors[`${r.key}.${what}`];
    return (
      <div class={`field${error ? ' field--error' : ''}`}>
        <label class="field-label" for={id}>
          {what === 'name' ? 'Full name' : 'School email'}
          <span class="visually-hidden"> of person {i + 1}</span>
        </label>
        <input
          class="input"
          {...describe(id, error)}
          {...(what === 'email' ? { type: 'email' as const } : { type: 'text' as const })}
          maxLength={what === 'email' ? 254 : 100}
          autocomplete="off"
          enterkeyhint="next"
          value={r[what]}
          onKeyDown={(e) => enter(e, i, what)}
          onInput={(e) => {
            const value = e.currentTarget.value;
            setRows((all) => all.map((x) => (x.key === r.key ? { ...x, [what]: value } : x)));
          }}
        />
        {error && <p class="field-error" id={`${id}-error`}>{error}</p>}
      </div>
    );
  };
  return (
    <fieldset class="fieldset group-rows" data-group-rows>
      <legend class="field-label">People</legend>
      {rows.map((r, i) => (
        <div class="group-row" key={r.key} role="group" aria-label={`Person ${i + 1}`} data-group-row>
          {input(r, i, 'name')}
          {input(r, i, 'email')}
          <button type="button" class="icon-btn" aria-label={`Remove person ${i + 1}${r.name.trim() ? `, ${r.name.trim()}` : ''}`} title="Remove" disabled={rows.length === 1 && !typed(r)} onClick={() => remove(i)}>
            <Icon name="close" size={16} />
          </button>
        </div>
      ))}
      <div class="group-rows-foot">
        <button type="button" class="btn btn--small" ref={add} disabled={full} onClick={append} data-group-add-row>
          <Icon name="plus" size={14} /> Add a person
        </button>
        <span class="field-hint">{full ? 'That is as many as this group can have.' : 'Enter goes to the next field.'}</span>
      </div>
    </fieldset>
  );
}

const DAY_LABEL = (d: number) => (d === 1 ? '1 day' : `${d} days`);

export function ExpiryField({ id, value, onChange, error }: { id: string; value: Expiry; onChange: (e: Expiry) => void; error?: string }) {
  const own = value.choice === 'own';
  return (
    <div class="fields-2">
      <Field id={id} label="The link works for">
        <select class="select" id={id} value={value.choice} onChange={(e) => onChange({ ...value, choice: e.currentTarget.value as ExpiryChoice })} data-group-expiry>
          {EXPIRY_DAYS.map((d) => <option key={d} value={String(d)}>{DAY_LABEL(d)}</option>)}
          <option value="own">Until a date and time</option>
        </select>
      </Field>
      {own && (
        <Field id={`${id}-at`} label="Until" error={error} hint={`${zoneName(effectiveTimezone())}. At most 30 days from now.`}>
          <input class="input" type="datetime-local" {...describe(`${id}-at`, error, true)} value={value.at} onInput={(e) => onChange({ ...value, at: e.currentTarget.value })} data-group-expiry-at />
        </Field>
      )}
    </div>
  );
}
