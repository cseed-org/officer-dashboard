import { useState } from 'preact/hooks';
import { api } from '../../lib/api/client';
import { useApi } from '../../lib/api/useApi';
import type { DiscordMessageSetting } from '../../lib/contracts';
import { Drawer } from '../components/Drawer';
import { Switch } from '../components/SetupShell';
import { errorMessage, ErrorState, Loading } from '../components/states';
import { SettingFold } from '../settings/parts';
import { usePlace } from '../settings/place';

type Destination = DiscordMessageSetting['destination'];
const DESTINATIONS: readonly (readonly [Destination, label: string, about: string])[] = [
  ['channel', 'Channel', 'Posted in the dashboard channel. Send test posts a labelled sample there.'],
  ['dm', 'Direct messages', 'Sent to one officer by the club bot. This is one choice for the whole club.'],
  ['host', 'Server alerts', 'From the server and the backup storage. A change can take a minute to apply, and these alerts start again if their settings can’t be read.'],
];
/** What a message is about, from the start of its id (server/internal/api/discord_messages.go). */
const TOPICS: readonly (readonly [prefix: string, topic: string])[] = [
  ['request.', 'Purchases'], ['luma.', 'Luma'], ['access-', 'Sign-in list'], ['member-', 'Members'], ['drive-', 'Google Drive'],
  ['host.backup.', 'Backups'], ['host.worker.', 'Backups'], ['host.update.', 'Updates'], ['host.test.', 'Delivery checks'],
];
const topicOf = (m: DiscordMessageSetting) => m.destination === 'dm' ? 'Direct messages' : (TOPICS.find(([prefix]) => m.id.startsWith(prefix))?.[1] ?? 'Other');

/** Settings > Discord messages: each message on or off, saved as it is switched. */
export function DiscordPanel() {
  const settings = useApi('discordMessagesGet');
  const { word } = usePlace();
  const [chosen, setChosen] = useState<Destination | null>(null);
  const [confirm, setConfirm] = useState<DiscordMessageSetting | null>(null);
  const [busy, setBusy] = useState<{ id: string; enabled?: boolean } | null>(null);
  const [notice, setNotice] = useState<{ id: string; error: boolean; text: string } | null>(null);

  if (settings.status === 'loading') return <Loading rows={3} label="Loading Discord settings" />;
  if (settings.status === 'error') return <ErrorState error={settings.error} onRetry={settings.reload} />;
  const messages = settings.data.messages;
  // The search can ask for one message: start on the tab it is in.
  const where = chosen ?? messages.find((m) => m.label === word)?.destination ?? 'channel';

  const change = async (message: DiscordMessageSetting, enabled: boolean) => {
    setBusy({ id: message.id, enabled });
    setNotice(null);
    try {
      settings.set(await api('discordMessagesPut', { body: { messages: { [message.id]: enabled } } }));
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

  const row = (message: DiscordMessageSetting) => {
    const detailId = `discord-message-${message.id}`;
    return (
      <li key={message.id} data-discord-message={message.id}>
        <span class="sl-m">
          <span class="sl-l">{message.label}</span>
          <span id={detailId}>{message.description}{message.warning && ` ${message.warning}`}</span>
          {notice?.id === message.id && <span class={notice.error ? 'is-error' : 'is-said'} role={notice.error ? 'alert' : 'status'}>{notice.text}</span>}
        </span>
        {message.destination === 'channel' && (
          <button type="button" class="linkish" disabled={!!busy} aria-label={`Send test for ${message.label}`} onClick={() => void test(message)}>
            {busy?.id === message.id && busy.enabled === undefined ? 'Sending…' : 'Send test'}
          </button>
        )}
        <Switch
          checked={(busy?.id === message.id ? busy.enabled : undefined) ?? message.enabled}
          label={message.label}
          describedBy={detailId}
          disabled={!!busy}
          onChange={(enabled) => {
            if (!enabled && message.sensitive) setConfirm(message);
            else void change(message, enabled);
          }}
        />
      </li>
    );
  };

  const here = messages.filter((m) => m.destination === where);
  const topics = [...new Set(here.map(topicOf))];
  return (
    <div data-discord-settings>
      <div class="segmented sseg" role="group" aria-label="Where messages go">
        {DESTINATIONS.map(([id, label]) => (
          <button type="button" class="segment" key={id} aria-pressed={where === id} data-discord-where={id} onClick={() => setChosen(id)}>
            {label}
          </button>
        ))}
      </div>
      <p class="snote">{DESTINATIONS.find(([id]) => id === where)![2]}</p>
      <div class="folds">
        {topics.map((topic, i) => {
          const own = here.filter((m) => topicOf(m) === topic);
          return (
            <SettingFold key={`${where}-${topic}`} level={3} title={topic} start={i === 0} aside={`${own.filter((m) => m.enabled).length} of ${own.length} on`} data-discord-topic={topic}>
              <ul class="sl sl--tight">{own.map(row)}</ul>
            </SettingFold>
          );
        })}
      </div>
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
