import { useState } from 'preact/hooks';
import { api } from '../../../../lib/api/client';
import { useApi } from '../../../../lib/api/useApi';
import type { LumaPlan, LumaSettings } from '../../../../lib/contracts';
import { fmtDate } from '../../../../lib/format';
import { useAsk } from '../../../components/ask';
import { errorMessage, ErrorState, Loading } from '../../../components/states';
import { useSettingsForm } from '../../../settings/form';
import { PanelHeading, SettingRow } from '../../../settings/parts';

const PLANS: { key: LumaPlan; label: string; sub: string }[] = [
  { key: 'none', label: 'No Luma', sub: 'Events have no Luma page.' },
  { key: 'free', label: 'Luma Free', sub: 'Paste each link. The status comes from the public page.' },
  { key: 'plus', label: 'Luma Plus', sub: 'Publish, sync and read guest lists through the API.' },
];

export const lumaPlanLabel = (plan: LumaPlan) => PLANS.find((p) => p.key === plan)?.label ?? plan;

/** Why the plan in force differs from a plain choice, or ''. */
const lumaPlanWhy = (s: LumaSettings) =>
  s.planReason === 'default' ? 'No plan has been chosen yet.' : s.planReason === 'no_key' ? "Luma Plus isn't connected yet." : '';

/** Settings > Luma (Manage connections): the plan, the Plus API key (an owner's to change), Test and the webhook. */
export function LumaSettingsPanel({ isOwner }: { isOwner: boolean }) {
  const res = useApi('lumaSettingsGet');
  const [plan, setPlan] = useState<LumaPlan | null>(null);
  const [key, setKey] = useState('');
  const [busy, setBusy] = useState<string | null>(null);
  const [note, setNote] = useState<{ error: boolean; text: string } | null>(null);
  const s = res.status === 'ready' ? res.data.settings : null;
  const ask = useAsk([s?.keySaved, s?.keySavedAt]);
  const chosen = plan ?? s?.plan ?? 'none';
  const { props } = useSettingsForm(!!s && chosen !== s.plan, busy === 'plan');
  if (res.status === 'loading') return <Loading rows={4} label="Loading Luma settings" />;
  if (res.status === 'error') return <ErrorState error={res.error} onRetry={res.reload} />;
  if (!s) return null;
  const canSaveKey = isOwner && s.canSaveKey;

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
      if (what === 'webhook') res.reload(); // the old one may be gone
    } finally {
      setBusy(null);
    }
  }
  const savePlan = () => run('plan', () => api('lumaSettingsPut', { body: { plan: chosen } }), `Plan saved: ${lumaPlanLabel(chosen)}.`);

  return (
    <div data-luma-settings>
      <form {...props} onSubmit={(e) => { e.preventDefault(); void savePlan(); }}>
        <fieldset class="fieldset" disabled={busy === 'plan'}>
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
        {chosen === 'plus' && s.plan !== 'plus' && <p class="snote">Upcoming events that already link to Luma are adopted by their Luma id.</p>}
      </form>
      <SettingRow title={<>In use: {lumaPlanLabel(s.effectivePlan)}</>} sub={lumaPlanWhy(s)} data-luma-plan-in-use>
        {s.planReason === 'default' && chosen === s.plan && (
          <button type="button" class="btn btn--small" disabled={busy !== null} onClick={() => void savePlan()}>
            {busy === 'plan' ? 'Saving…' : 'Keep this plan'}
          </button>
        )}
      </SettingRow>
      {s.planReason === 'no_key' && (
        <p class="notice notice--attention" data-luma-no-key>
          Luma Plus is chosen but not connected, so events use Luma Free: paste each event's Luma link.{' '}
          {canSaveKey ? 'Add the Plus API key below to switch.' : s.canSaveKey ? 'An owner can add the Plus API key here.' : 'An owner can see how to add the Plus API key in Settings > Connections.'}
        </p>
      )}

      {(chosen === 'plus' || s.keySaved) && (
        <section aria-labelledby="luma-plus">
          <PanelHeading id="luma-plus">Luma Plus</PanelHeading>
          <SettingRow
            title="API key"
            sub={<span data-luma-key-state>{s.keyFromHost ? 'A key is set on the host (LUMA_API_KEY_FILE).' : s.keySaved ? `A key is saved${s.keySavedAt ? ` (${fmtDate(new Date(s.keySavedAt).toISOString())})` : ''}. It is never shown again.` : 'No key is saved.'} Test asks Luma which calendar it reaches.</span>}
          >
            <button class="btn btn--small" type="button" disabled={busy !== null || !s.keySaved} onClick={() => void run('test', () => api('lumaTest', {}))} data-luma-test>
              {busy === 'test' ? 'Testing…' : 'Test'}
            </button>
            {canSaveKey && s.keySaved && !s.keyFromHost && (
              <button class="btn btn--small btn--danger" type="button" disabled={busy !== null} onClick={async () => {
                if (await ask({ title: 'Remove the saved Luma key?', body: 'It can’t be shown again: to use Luma Plus later, paste a key from Luma.', confirm: 'Remove key', danger: true })) void run('remove', () => api('lumaKeyDelete', {}), 'Key removed.');
              }}>
                Remove key
              </button>
            )}
          </SettingRow>
          {canSaveKey ? (
            <form
              class="sadd"
              onSubmit={(ev) => {
                ev.preventDefault();
                if (key.trim()) void run('key', async () => {
                  const saved = await api('lumaKeyPut', { body: { apiKey: key.trim() } });
                  setKey('');
                  return saved;
                }, 'Key saved.');
              }}
            >
              <label class="visually-hidden" for="luma-key">
                Luma API key
              </label>
              <input class="input" id="luma-key" type="password" autocomplete="off" spellcheck={false} placeholder="Paste the key from Luma" value={key} onInput={(e) => setKey(e.currentTarget.value)} />
              <button class="btn" type="submit" disabled={busy !== null || !key.trim()}>
                {busy === 'key' ? 'Saving…' : s.keySaved && !s.keyFromHost ? 'Replace key' : 'Save key'}
              </button>
            </form>
          ) : (
            <p class="field-hint">{s.canSaveKey ? 'Only an owner can change the key.' : 'This install cannot save keys from the dashboard yet. An owner can see how to fix it in Settings > Connections.'}</p>
          )}
          <SettingRow
            title="Webhook"
            sub={<span data-luma-webhook-state>{s.webhookRegistered ? 'Registered: Luma sends event and guest changes to ' : 'Not registered. Luma will send event and guest changes to '}<code>{s.webhookUrl}</code></span>}
          >
            <button class="btn btn--small" type="button" disabled={busy !== null || !s.keySaved} onClick={() => void run('webhook', () => api('lumaWebhook', {}), 'Webhook registered.')}>
              {busy === 'webhook' ? 'Registering…' : s.webhookRegistered ? 'Register again' : 'Register webhook'}
            </button>
          </SettingRow>
          <p class="snote">Cloudflare Access must let this path through without a sign-in, like /api/hooks/google-calendar. Luma signs every delivery.</p>
        </section>
      )}
      <p class={`snote${note?.error ? ' field-error' : ''}`} role="status" data-luma-settings-note>
        {note?.text}
      </p>
    </div>
  );
}
