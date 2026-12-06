import { useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { DiscordMessageSetting } from '../../lib/contracts';
import { Drawer } from '../components/Drawer';
import { Switch } from '../components/SetupShell';
import { errorMessage, ErrorState, Loading } from '../components/states';

const DESTINATIONS = [
  { id: 'channel', label: 'Dashboard channel' },
  { id: 'dm', label: 'Direct messages' },
  { id: 'host', label: 'Host and backup storage' },
] as const;

/** The collapsed Discord section's summary: muted channel messages and DMs turned on. */
export function discordSummary(messages: DiscordMessageSetting[]): string {
  const muted = messages.filter((m) => m.destination === 'channel' && !m.enabled).length;
  const dms = messages.filter((m) => m.destination === 'dm');
  const dmsOn = dms.filter((m) => m.enabled).length;
  return `${muted ? `${muted} channel ${muted === 1 ? 'message' : 'messages'} off` : 'All channel messages on'} · ${dmsOn} of ${dms.length} DMs on`;
}

export function DiscordPanel({ onChange }: { onChange?: (messages: DiscordMessageSetting[]) => void }) {
  const settings = useApi('discordMessagesGet');
  const [confirm, setConfirm] = useState<DiscordMessageSetting | null>(null);
  const [busy, setBusy] = useState<{ id: string; enabled?: boolean } | null>(null);
  const [notice, setNotice] = useState<{ id: string; error: boolean; text: string } | null>(null);

  if (settings.status === 'loading') return <Loading rows={3} label="Loading Discord settings" />;
  if (settings.status === 'error') return <ErrorState error={settings.error} onRetry={settings.reload} />;

  const change = async (message: DiscordMessageSetting, enabled: boolean) => {
    setBusy({ id: message.id, enabled });
    setNotice(null);
    try {
      const saved = await api('discordMessagesPut', { body: { messages: { [message.id]: enabled } } });
      settings.set(saved);
      onChange?.(saved.messages);
      setNotice({ id: message.id, error: false, text: 'Saved.' });
    } catch (err) {
      setNotice({ id: message.id, error: true, text: errorMessage(err) });
    } finally {
      setBusy(null);
    }
  };

  const test = async (message: DiscordMessageSetting) => {
    setBusy({ id: message.id });
    setNotice(null);
    try {
      const result = await api('discordMessageTest', { params: { id: message.id } });
      setNotice({ id: message.id, error: !result.ok, text: result.message });
    } catch (err) {
      setNotice({ id: message.id, error: true, text: errorMessage(err) });
    } finally {
      setBusy(null);
    }
  };

  return (
    <div class="stack stack--tight">
      <p class="small muted">Choose which dashboard, direct and host messages to send to Discord. Send test posts a labeled sample to the channel.</p>
      {DESTINATIONS.map(({ id, label }) => (
        <details class="team-permissions" key={id}>
          <summary>{label}</summary>
          {id === 'host' && <p class="small muted">Backup storage switches can take up to one minute to apply. Host alerts resume if their settings become unavailable.</p>}
          <ul class="team-permission-list">
            {settings.data.messages.filter((message) => message.destination === id).map((message) => {
              const detailId = `discord-message-${message.id}`;
              const checked = (busy?.id === message.id ? busy.enabled : undefined) ?? message.enabled;
              return (
                <li key={message.id} class="team-permission">
                  <div>
                    <span class="cell-title">{message.label}</span>
                    <div id={detailId} class="cell-sub">
                      {message.description}
                      {message.warning && <div>{message.warning}</div>}
                    </div>
                    {notice?.id === message.id && (
                      <span class={notice.error ? 'field-error' : 'cell-sub'} role={notice.error ? 'alert' : 'status'}>{notice.text}</span>
                    )}
                  </div>
                  <div class="team-permission-state">
                    <Switch
                      checked={checked}
                      label={message.label}
                      describedBy={detailId}
                      disabled={!!busy}
                      onChange={(enabled) => {
                        if (!enabled && message.sensitive) setConfirm(message);
                        else void change(message, enabled);
                      }}
                    />
                    {id === 'channel' && (
                      <button type="button" class="btn btn--sm" disabled={!!busy} aria-label={`Send test for ${message.label}`} onClick={() => void test(message)}>
                        {busy?.id === message.id && busy.enabled === undefined ? 'Sending…' : 'Send test'}
                      </button>
                    )}
                  </div>
                </li>
              );
            })}
          </ul>
        </details>
      ))}
      <Drawer open={!!confirm} onClose={() => setConfirm(null)} title={`Turn off ${confirm?.label ?? 'alert'}?`} id="discord-mute-confirm" kind="dialog">
        <p>{confirm?.warning}</p>
        <p>You will stop receiving this alert in Discord. Problems may go unnoticed until someone checks the dashboard or host logs.</p>
        <div class="row-actions">
          <button type="button" class="btn" onClick={() => setConfirm(null)}>Keep on</button>
          <button type="button" class="btn btn--danger" onClick={() => { const message = confirm; setConfirm(null); if (message) void change(message, false); }}>Turn off alert</button>
        </div>
      </Drawer>
    </div>
  );
}
