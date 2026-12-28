import { useEffect } from 'preact/hooks';
import { useApi } from '../../../lib/api/useApi';
import { BOTS, checkLines, keyHints, keyStopped, STATES } from '../../../lib/bots';
import type { BotKey, BotView } from '../../../lib/contracts';
import { fmtDate, fmtDateTime, relative } from '../../../lib/format';
import { Badge } from '../../components/kit';
import { Async, Loading } from '../../components/states';
import { PanelHeading, SettingFold } from '../parts';
import './bots-panel.css';

/** Settings > Bots: is each bot running, what does it say about itself, and which keys does it have. */
export function BotsPanel({ isOwner }: { isOwner: boolean }) {
  const state = useApi('settingsBots');
  const { reload } = state;
  // The bots report every minute.
  useEffect(() => {
    const timer = setInterval(() => document.visibilityState === 'visible' && reload(), 60_000);
    return () => clearInterval(timer);
  }, [reload]);
  return (
    <div data-bots>
      <Async state={state} loading={<Loading rows={4} label="Loading the bots" />}>
        {(d) => (
          <>
            {d.bots.map((b) => <BotSection key={b.bot} bot={b} isOwner={isOwner} />)}
            <div class="folds"><ReplaceKey /></div>
            <p class="snote">
              After 15 minutes of silence the club’s Discord channel gets one message, and one when the bot is back. The messages the dashboard itself sends come from another bot, set up in Connections.
            </p>
          </>
        )}
      </Async>
    </div>
  );
}

function BotSection({ bot, isOwner }: { bot: BotView; isOwner: boolean }) {
  const { name, about } = BOTS[bot.bot];
  const state = STATES[bot.state];
  const heard = bot.lastSeenAt !== null;
  const past = bot.state === 'offline' || bot.state === 'waiting';
  return (
    <section class="bot" aria-labelledby={`bot-${bot.bot}`} data-bot={bot.bot} data-bot-state={bot.state}>
      <PanelHeading id={`bot-${bot.bot}`} aside={<Badge tone={state.tone}>{state.label}</Badge>}>{name}</PanelHeading>
      <p class="snote">
        {about}{bot.bot === 'public' && isOwner && <> Its roles, channels and practice mode are in <a href="/settings#bot-settings">Settings › Discord bot</a>.</>}
      </p>
      <p class="bot-says">{state.says}</p>
      {heard && (
        <dl class="st-facts">
          <div><dt>Last seen</dt><dd title={fmtDateTime(bot.lastSeenAt)}>{relative(bot.lastSeenAt)}</dd></div>
          <div><dt>Version</dt><dd>{bot.version}, started {fmtDateTime(bot.startedAt)}</dd></div>
          {bot.practiceMode !== null && <div><dt>Practice mode</dt><dd>{bot.practiceMode ? 'On: it sends no messages and changes no roles' : 'Off'}</dd></div>}
        </dl>
      )}
      {heard && past && <h4 class="bot-keys">When it last reported</h4>}
      {heard && (
        <ul class="bot-checks" aria-label={past ? `What ${name} last reported` : `What ${name} reports`}>
          {checkLines(bot).map((c) => (
            <li key={c.name} data-check={c.name}>
              <span>{c.label}</span>
              <Badge tone={past || c.ok === null ? 'neutral' : c.ok ? 'positive' : 'negative'}>
                {c.ok === null ? 'Not known yet' : past ? (c.ok ? 'Worked' : 'Didn’t work') : c.ok ? 'Works' : 'Doesn’t work'}
              </Badge>
            </li>
          ))}
        </ul>
      )}
      <h4 class="bot-keys">Keys</h4>
      {bot.keys.length ? (
        <ul class="sl" aria-label={`Keys of ${name}`}>
          {bot.keys.map((k) => <KeyRow key={k.id} bot={bot} value={k} past={past} />)}
        </ul>
      ) : (
        <p class="st-empty">No key of its own.</p>
      )}
    </section>
  );
}

function KeyRow({ bot, value: k, past }: { bot: BotView; value: BotKey; past: boolean }) {
  const stopped = keyStopped(k) !== null;
  return (
    <li class={stopped ? 'is-inactive' : undefined} data-bot-key={k.name}>
      <span class="sl-m">
        <b>
          {k.name} {stopped ? <Badge tone="negative">Stopped</Badge> : bot.keyId === k.id && (
            <Badge tone={past ? 'neutral' : 'positive'}>{past ? 'Last used' : 'In use'}</Badge>
          )}
        </b>
        <span><span class="mono">{k.prefix}…</span> made by {k.createdBy}, {fmtDate(k.createdAt)}.{!stopped && ` Stops working if ${k.createdBy} leaves.`}</span>
        {keyHints(bot, k).map((hint) => <span class="bot-hint" key={hint}>{hint}</span>)}
      </span>
      <span class="sl-t">
        <span title={k.lastUsedAt ? fmtDateTime(k.lastUsedAt) : undefined}>{k.lastUsedAt ? `Used ${relative(k.lastUsedAt)}` : 'Never used'}</span>
        <br />
        {k.expiresAt ? `${new Date(k.expiresAt) <= new Date() ? 'Ended' : 'Ends'} ${fmtDate(k.expiresAt)}` : 'Never ends'}
      </span>
    </li>
  );
}

function ReplaceKey() {
  return (
    <SettingFold title="Replace a key" sub="Before whoever made it leaves, before it ends, or when someone else may have seen it" level={3} data-replace-key>
      <ol class="bot-steps">
        <li><b>Make a new key.</b> Someone who stays an officer does this, because a key stops as soon as the person who made it leaves. In <a href="/settings?new=1#service-tokens">Service tokens</a>, create a token with the same permissions as the old one and choose when it ends. Copy it: it is shown only once.</li>
        <li><b>Give it to the bot.</b> Whoever looks after the bot’s computer puts the new key on that computer, then restarts the bot. It reads the key only when it starts.</li>
        <li><b>Check it here.</b> Within a few minutes the new key says “In use”. Both keys work until then, so nothing stops.</li>
        <li><b>Revoke the old key</b> in <a href="/settings#service-tokens">Service tokens</a>. If someone else may have seen it, do this first: the bot then stops until it has the new key.</li>
      </ol>
      <p class="snote">If Cloudflare guards the dashboard, the bot has a second key there, with its own end date. That one is replaced in Cloudflare.</p>
    </SettingFold>
  );
}
