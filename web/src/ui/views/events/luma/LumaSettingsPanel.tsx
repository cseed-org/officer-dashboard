import { useEffect, useState } from 'preact/hooks';
import { api } from '../../../../lib/api/client';
import { useApi } from '../../../../lib/api/useApi';
import type { LumaPlan, LumaSettings } from '../../../../lib/contracts';
import { fmtDate } from '../../../../lib/format';
import { errorMessage, ErrorState, Loading } from '../../../components/states';

const PLANS: { key: LumaPlan; label: string; sub: string }[] = [
  { key: 'none', label: 'No Luma', sub: 'events have no Luma page' },
  { key: 'free', label: 'Luma Free', sub: 'paste each link; status from the public page' },
  { key: 'plus', label: 'Luma Plus', sub: 'publish, sync and guest lists through the API' },
];

export const lumaPlanLabel = (plan: LumaPlan) => PLANS.find((p) => p.key === plan)?.label ?? plan;

/** Why the plan in force differs from a plain choice, or ''. */
const lumaPlanWhy = (s: LumaSettings) =>
  s.planReason === 'default' ? 'no plan has been chosen yet' : s.planReason === 'no_key' ? "Luma Plus isn't connected yet" : '';

/** The plan in force and why, for the section summary. */
export const lumaPlanInUse = (s: LumaSettings) =>
  lumaPlanLabel(s.effectivePlan) + (s.planReason === 'default' ? ' (default)' : s.planReason === 'no_key' ? ' (Plus not connected)' : '');

/** Settings → Luma (Manage connections): the plan, the Plus API key, Test and the webhook. */
export function LumaSettingsPanel({ onChange }: { onChange?: (s: LumaSettings) => void }) {
  const res = useApi('lumaSettingsGet');
  const [plan, setPlan] = useState<LumaPlan | null>(null);
  const [key, setKey] = useState('');
  const [busy, setBusy] = useState<string | null>(null);
  const [note, setNote] = useState<{ error: boolean; text: string } | null>(null);
  // The section summary shows the plan in use: once when it is read, and once after each save.
  const loaded = res.status === 'ready' ? res.data.settings : null;
  useEffect(() => {
    if (loaded) onChange?.(loaded);
  }, [loaded, onChange]);
  if (res.status === 'loading') return <Loading rows={4} label="Loading Luma settings" />;
  if (res.status === 'error') return <ErrorState error={res.error} onRetry={res.reload} />;
  const s = res.data.settings;
  const chosen = plan ?? s.plan;

  async function run(what: string, call: () => Promise<{ settings: LumaSettings } | { ok: boolean; message: string }>, done?: string) {
    setBusy(what);
    setNote(null);
    try {
      const r = await call();
      if ('settings' in r) {
        res.set(r);
        setNote({ error: false, text: done ?? 'Saved.' });
      } else setNote({ error: !r.ok, text: r.message });
    } catch (err) {
      setNote({ error: true, text: errorMessage(err) });
    } finally {
      setBusy(null);
    }
  }

  return (
    <div class="stack" data-luma-settings>
      <p class="small muted">There is one CSEED Luma calendar. Each event can still choose No Luma in its editor.</p>
      <fieldset class="fieldset">
        <legend>Plan</legend>
        <div class="choice-row" data-setting="luma-plan">
          {PLANS.map((p) => (
            <label class="choice" key={p.key}>
              <input type="radio" name="luma-plan" value={p.key} checked={chosen === p.key} onChange={() => setPlan(p.key)} />
              <span class="choice-title">{p.label}</span>
              <span class="choice-sub">{p.sub}</span>
            </label>
          ))}
        </div>
      </fieldset>
      <div class="notice-stack">
        <p class="small" data-luma-plan-in-use>
          In use: <strong>{lumaPlanLabel(s.effectivePlan)}</strong>
          {lumaPlanWhy(s) && <span class="muted"> · {lumaPlanWhy(s)}</span>}
        </p>
        {s.planReason === 'no_key' && (
          <p class="notice notice--attention small" data-luma-no-key>
            Luma Plus is chosen but not connected, so events use Luma Free: paste each event's Luma link.{' '}
            {s.canSaveKey ? 'Add the Plus API key below to switch.' : 'Set LUMA_API_KEY_FILE on the host to switch to Luma Plus.'}
          </p>
        )}
      </div>
      <div class="action-row">
        <button type="button" class="btn btn--primary" disabled={busy !== null || (chosen === s.plan && s.planReason !== 'default')} onClick={() => void run('plan', () => api('lumaSettingsPut', { body: { plan: chosen } }), `Plan saved: ${lumaPlanLabel(chosen)}.`)}>
          {busy === 'plan' ? 'Saving…' : 'Save plan'}
        </button>
        {chosen === 'plus' && s.plan !== 'plus' && <span class="small muted">Upcoming events that already link to Luma are adopted by their Luma id.</span>}
      </div>

      {(chosen === 'plus' || s.keySaved) && (
        <section class="stack" aria-labelledby="luma-key-h">
          <h3 id="luma-key-h" class="subhead">
            Luma Plus API key
          </h3>
          <p class="small" data-luma-key-state>
            {s.keyFromHost ? 'A key is set on the host (LUMA_API_KEY_FILE).' : s.keySaved ? `A key is saved${s.keySavedAt ? ` (${fmtDate(new Date(s.keySavedAt).toISOString())})` : ''}. It is never shown again.` : 'No key is saved.'}
          </p>
          {s.canSaveKey ? (
            <form
              class="action-row"
              onSubmit={(ev) => {
                ev.preventDefault();
                if (key.trim()) void run('key', () => api('lumaKeyPut', { body: { apiKey: key.trim() } }), 'Key saved.').then(() => setKey(''));
              }}
            >
              <label class="visually-hidden" for="luma-key">
                Luma API key
              </label>
              <input class="input" id="luma-key" type="password" autocomplete="off" spellcheck={false} placeholder="Paste the key from Luma" value={key} onInput={(e) => setKey(e.currentTarget.value)} />
              <button class="btn" type="submit" disabled={busy !== null || !key.trim()}>
                {busy === 'key' ? 'Saving…' : s.keySaved && !s.keyFromHost ? 'Replace key' : 'Save key'}
              </button>
              {s.keySaved && !s.keyFromHost && (
                <button class="btn" type="button" disabled={busy !== null} onClick={() => void run('remove', () => api('lumaKeyDelete', {}), 'Key removed.')}>
                  Remove key
                </button>
              )}
            </form>
          ) : (
            <p class="field-hint">This install cannot save keys here. Set LUMA_API_KEY_FILE on the host.</p>
          )}
          <div class="action-row">
            <button class="btn" type="button" disabled={busy !== null || !s.keySaved} onClick={() => void run('test', () => api('lumaTest', {}))} data-luma-test>
              {busy === 'test' ? 'Testing…' : 'Test'}
            </button>
            <span class="small muted">Asks Luma which calendar the key reaches. Nothing changes.</span>
          </div>
          <h3 class="subhead">Webhook</h3>
          <p class="small" data-luma-webhook-state>
            {s.webhookRegistered ? 'Registered: Luma sends event and guest changes to ' : 'Not registered. Luma will send event and guest changes to '}
            <code>{s.webhookUrl}</code>
          </p>
          <p class="field-hint">Cloudflare Access must let this path through without a sign-in, like /api/hooks/google-calendar. Luma signs every delivery.</p>
          <div class="action-row">
            <button class="btn" type="button" disabled={busy !== null || !s.keySaved} onClick={() => void run('webhook', () => api('lumaWebhook', {}), 'Webhook registered.')}>
              {busy === 'webhook' ? 'Registering…' : s.webhookRegistered ? 'Register again' : 'Register webhook'}
            </button>
          </div>
        </section>
      )}
      <p class={`small${note?.error ? ' field-error' : ' muted'}`} role="status" data-luma-settings-note>
        {note?.text}
      </p>
    </div>
  );
}
