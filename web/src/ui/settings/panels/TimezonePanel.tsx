import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ClubSettings } from '../../../lib/contracts';
import { api, fieldErrors } from '../../../lib/api/client';
import { applyTimezone, browserTimezone, dateTimeFormatter, effectiveTimezone, refreshTimezone, timezoneOptions, timezoneSnapshot, zoneName } from '../../../lib/timezone';
import { Field, describe } from '../../components/kit';
import { useSettingsForm } from '../form';

function TimezoneClock() {
  const [now, setNow] = useState(new Date());
  useEffect(() => { const timer = window.setInterval(() => setNow(new Date()), 30_000); return () => clearInterval(timer); }, []);
  return <time data-timezone-preview>{dateTimeFormatter({ dateStyle: 'medium', timeStyle: 'short' }).format(now)} · {zoneName(effectiveTimezone())}</time>;
}

function Zones() {
  const zones = useMemo(timezoneOptions, []);
  return <datalist id="iana-timezones">{zones.map((z) => <option key={z} value={z} />)}</datalist>;
}

/**
 * Text fields over settings that can change under the form (another tab, a refresh on focus):
 * a field the person has not touched follows the saved value; one they have keeps their text.
 */
function useFields<F extends Record<string, string>>(read: () => F) {
  const [values, setValues] = useState<F>(read);
  const applied = useRef<F>(values);
  const current = useRef(values);
  current.current = values;
  const put = (next: F) => { current.current = next; setValues(next); };
  const follow = () => {
    const before = applied.current;
    const latest = read();
    applied.current = latest;
    put(Object.fromEntries(Object.entries(latest).map(([k, v]) => [k, current.current[k] === before[k] ? v : current.current[k]])) as F);
  };
  useEffect(() => {
    window.addEventListener('cseed-timezone-snapshot', follow);
    return () => window.removeEventListener('cseed-timezone-snapshot', follow);
  }, []);
  return {
    values,
    set: (k: keyof F, v: string) => put({ ...current.current, [k]: v }),
    dirty: Object.keys(values).some((k) => values[k] !== applied.current[k]),
    changed: Object.fromEntries(Object.entries(values).filter(([k, x]) => x !== applied.current[k]).map(([k, x]) => [k, x.trim()])) as Partial<F>,
    /** What was saved is what the form shows now. */
    saved: (next: F) => { applied.current = next; put(next); },
  };
}

function useSave(form: { run: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [failed, setFailed] = useState('');
  const submit = async (e: Event) => {
    e.preventDefault();
    setBusy(true); setErrors({}); setFailed('');
    try { await form.run(); } catch (err) {
      const fe = fieldErrors(err);
      setErrors(fe);
      setFailed(Object.keys(fe).length ? 'Check the highlighted field.' : (err as Error).message);
    } finally { setBusy(false); }
  };
  return { busy, errors, submit, alert: failed && <p class="notice notice--negative" role="alert">{failed}</p> };
}

/** Settings > Time zone: which zone times are shown in, for this person. */
export function TimezonePanel() {
  const club = timezoneSnapshot().club;
  const read = () => {
    const { prefs } = timezoneSnapshot();
    return { mode: prefs?.timezoneMode ?? 'club', manual: prefs?.timezone || effectiveTimezone() };
  };
  const { values: v, set, dirty, saved } = useFields<{ mode: string; manual: string }>(read);
  const mode = v.mode as 'auto' | 'club' | 'manual';
  const changed = dirty && (mode === 'manual' || mode !== (timezoneSnapshot().prefs?.timezoneMode ?? 'club'));
  const { busy, errors, submit, alert } = useSave({ run: async () => {
    const p = await api('prefsPut', { body: { timezoneMode: mode, timezone: mode === 'auto' ? browserTimezone() : mode === 'manual' ? v.manual.trim() : '' } });
    applyTimezone(p);
    saved({ mode: p.timezoneMode, manual: p.timezone || effectiveTimezone() });
  } });
  const { props } = useSettingsForm(changed, busy);
  return (
    <form class="form" {...props} onSubmit={submit}>
      <Zones />
      <fieldset class="fieldset" disabled={busy}>
        <legend class="visually-hidden">Show times in</legend>
        <div class="choice-row">
          {([
            ['auto', 'Automatic', 'Follow this device.'],
            ['club', 'Club default', club ? zoneName(club.clubTimezone) : 'The club’s time zone'],
            ['manual', 'Choose one', 'Keep the same time zone wherever you are.'],
          ] as const).map(([value, label, sub]) => <label class="choice" key={value}>
            <input type="radio" name="timezone-mode" value={value} checked={mode === value} onChange={() => set('mode', value)} />
            <span class="choice-title">{label}</span><span class="choice-sub">{sub}</span>
          </label>)}
        </div>
      </fieldset>
      {mode === 'manual' && <Field id="manual-timezone" label="Time zone" error={errors.timezone} hint="Search by region or city, for example Asia/Tokyo.">
        <input {...describe('manual-timezone', errors.timezone, true)} class="input" list="iana-timezones" value={v.manual} onInput={(e) => set('manual', e.currentTarget.value)} required disabled={busy} />
      </Field>}
      <p class="snote">Current time: <TimezoneClock /></p>
      {alert}
    </form>
  );
}

/** Settings > Club details: the name, location and default time zone every officer shares. */
export function ClubDetailsPanel() {
  const read = () => {
    const club = timezoneSnapshot().club;
    return { orgName: club?.orgName ?? '', location: club?.location ?? '', clubTimezone: club?.clubTimezone ?? effectiveTimezone() };
  };
  const { values: v, set, dirty, changed, saved } = useFields<{ orgName: string; location: string; clubTimezone: string }>(read);
  const { busy, errors, submit, alert } = useSave({ run: async () => {
    const c: ClubSettings = await api('clubSettingsPut', { body: changed });
    saved({ orgName: c.orgName, location: c.location, clubTimezone: c.clubTimezone });
    await refreshTimezone();
  } });
  const { props } = useSettingsForm(dirty, busy);
  return (
    <form class="form" {...props} onSubmit={submit}>
      <Zones />
      <Field id="club-org-name" label="Organization name" error={errors.orgName} hint="Shown on invitations and during officer setup."><input {...describe('club-org-name', errors.orgName, true)} class="input" value={v.orgName} onInput={(e) => set('orgName', e.currentTarget.value)} maxLength={80} required disabled={busy} /></Field>
      <div class="st-2">
        <Field id="club-location-label" label="Club location" error={errors.location}><input {...describe('club-location-label', errors.location)} class="input" value={v.location} onInput={(e) => set('location', e.currentTarget.value)} maxLength={200} required disabled={busy} /></Field>
        <Field id="club-timezone" label="Club time zone" error={errors.clubTimezone} hint="Used by everyone who chose Club default."><input {...describe('club-timezone', errors.clubTimezone, true)} class="input" list="iana-timezones" value={v.clubTimezone} onInput={(e) => set('clubTimezone', e.currentTarget.value)} required disabled={busy} /></Field>
      </div>
      {alert}
    </form>
  );
}
