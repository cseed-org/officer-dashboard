import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { changes, GIVEN_OUT, ID_FIELDS, LABELS, LIST_FIELDS, readForm, toForm, warnings, type BotErrors, type BotForm, type IdField, type ListChoice, type ListField } from '../../../lib/botSettings';
import type { BotSettings, DiscordBotSettings } from '../../../lib/contracts';
import { fmtDateTime } from '../../../lib/format';
import { useAsk } from '../../components/ask';
import { describe, Field } from '../../components/kit';
import { errorMessage, ErrorState, Loading, Notice } from '../../components/states';
import { useSettingsForm } from '../form';
import { PanelHeading } from '../parts';

const FROM_SETUP = 'Uses the value from setup';
const ROLE_HINT = 'Server Settings → Roles, right-click the role, Copy Role ID.';
const HINTS: Record<IdField | ListField, string> = {
  memberRoleId: `${ROLE_HINT} ${GIVEN_OUT.memberRoleId}`,
  builderRoleId: `${ROLE_HINT} ${GIVEN_OUT.builderRoleId}`,
  mentorRoleId: `${ROLE_HINT} ${GIVEN_OUT.mentorRoleId}`,
  officerRoleId: ROLE_HINT,
  officerChannelId: 'Right-click the channel, Copy Channel ID. It must be private.',
  officerChannelViewerIds: 'IDs of roles or people besides the officer role, one per line. The bot uses the channel only if nobody else can see it.',
  mentionChannelIds: 'Channel IDs, one per line. The bot answers publicly there.',
};

/** Settings > Discord bot: what an owner changes for the club's server bot. It can't show the values from the bot's setup. */
export function BotSettingsPanel() {
  const state = useApi('discordBotSettingsGet');
  const [note, setNote] = useState('');
  if (state.status === 'loading') return <Loading rows={4} label="Loading the bot’s settings" />;
  if (state.status === 'error') return <ErrorState error={state.error} onRetry={state.reload} />;
  const saved = (next: DiscordBotSettings, text: string) => {
    state.set(next);
    setNote(text);
  };
  return (
    <div data-bot-settings>
      <p class="snote">
        An empty setting uses the value from the bot’s setup, which this page can’t show. The server and the bot’s keys are part of the setup and can’t be changed here.
      </p>
      <p class="snote">
        The bot uses a change within about 5 minutes, and checks it in Discord first. If something isn’t safe there, it refuses the change, keeps the settings it had and tells the officers in their Discord channel. This page doesn’t show whether the bot refused a change or uses it yet.
      </p>
      <p class="snote">To copy IDs, turn on Developer Mode in Discord: User Settings → Advanced.</p>
      {note && <Notice tone="positive">{note}</Notice>}
      <BotSettingsForm key={state.data.revision} saved={state.data} onSaved={saved} onTyping={() => setNote('')} onReload={state.reload} />
    </div>
  );
}

function BotSettingsForm({ saved, onSaved, onTyping, onReload }: { saved: DiscordBotSettings; onSaved: (next: DiscordBotSettings, text: string) => void; onTyping: () => void; onReload: () => void }) {
  const [form, setForm] = useState(() => toForm(saved.settings));
  const [errors, setErrors] = useState<BotErrors>({});
  const [failure, setFailure] = useState<{ text: string; outdated: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const failed = useRef<HTMLDivElement>(null);
  // The message is at the end of a long form, away from the field that was changed.
  useEffect(() => {
    if (!failure) return;
    failed.current?.scrollIntoView({ block: 'center' });
    failed.current?.querySelector('button')?.focus({ preventScroll: true });
  }, [failure]);
  const ask = useAsk();
  const dirty = JSON.stringify(form) !== JSON.stringify(toForm(saved.settings));
  const { props } = useSettingsForm(dirty, busy);
  const set = (part: Partial<BotForm>) => {
    setForm((f) => ({ ...f, ...part }));
    setErrors({});
    onTyping();
  };

  const send = async (settings: BotSettings, text: string) => {
    setBusy(true);
    setFailure(null);
    try {
      onSaved(await api('discordBotSettingsPut', { body: { revision: saved.revision, settings } }), text);
    } catch (e) {
      setFailure({ text: errorMessage(e), outdated: e instanceof ApiCallError && e.status === 409 });
    } finally {
      setBusy(false);
    }
  };

  const save = async (event: Event) => {
    event.preventDefault();
    if (!dirty || busy) return;
    const { settings, errors: wrong } = readForm(form);
    setErrors(wrong);
    const first = [...ID_FIELDS, ...LIST_FIELDS].find((k) => wrong[k]);
    if (first) return document.getElementById(`bot-${first}`)?.focus();
    const list = changes(saved.settings, settings);
    // Only spaces or the like were typed: there is nothing to save.
    if (!list.length) return setForm(toForm(saved.settings));
    const practiceOff = settings.practiceMode === false && saved.settings.practiceMode !== false;
    const yes = await ask({
      title: practiceOff ? 'Turn off practice mode and save?' : 'Save these changes for the bot?',
      body: [...list, ...warnings(saved.settings, settings)].join('\n\n'),
      confirm: practiceOff ? 'Turn off and save' : 'Save changes',
      danger: practiceOff,
      audited: true,
    });
    if (yes) await send(settings, 'Saved. The bot uses this within about 5 minutes.');
  };

  const back = async () => {
    const yes = await ask({
      title: 'Go back to the values from setup?',
      body: [...changes(saved.settings, {}), ...warnings(saved.settings, {}), ...(dirty ? ['What you typed and didn’t save is dropped too.'] : [])].join('\n\n'),
      confirm: 'Use the values from setup',
      danger: true,
      audited: true,
    });
    if (yes) await send({}, 'Saved. The bot goes back to the values from its setup within about 5 minutes.');
  };

  const idField = (key: IdField) => (
    <Field key={key} id={`bot-${key}`} label={`${LABELS[key]} ID`} hint={HINTS[key]} error={errors[key]}>
      <input class="input" {...describe(`bot-${key}`, errors[key], true)} inputMode="numeric" autoComplete="off" placeholder={FROM_SETUP} value={form[key]} disabled={busy} onInput={(e) => set({ [key]: e.currentTarget.value })} />
    </Field>
  );
  const listField = (key: ListField) => {
    const { choice, text } = form[key];
    const chosen = choice === 'list';
    return (
      <div class="field" key={key}>
        <label class="field-label" for={`bot-${key}-choice`}>{LABELS[key]}</label>
        <select class="select" id={`bot-${key}-choice`} value={choice} disabled={busy} aria-describedby={chosen ? undefined : `bot-${key}-about`} onChange={(e) => set({ [key]: { choice: e.currentTarget.value as ListChoice, text } })}>
          <option value="setup">{FROM_SETUP}</option>
          <option value="none">None</option>
          <option value="list">These IDs</option>
        </select>
        {chosen ? (
          <Field id={`bot-${key}`} label={<span class="visually-hidden">{LABELS[key]}: IDs</span>} hint={HINTS[key]} error={errors[key]}>
            <textarea class="textarea" {...describe(`bot-${key}`, errors[key], true)} rows={3} spellcheck={false} value={text} disabled={busy} onInput={(e) => set({ [key]: { choice, text: e.currentTarget.value } })} />
          </Field>
        ) : (
          <p class="field-hint" id={`bot-${key}-about`}>{HINTS[key]}</p>
        )}
      </div>
    );
  };

  return (
    <form class="form" noValidate {...props} onSubmit={(e) => void save(e)}>
      <PanelHeading>Roles</PanelHeading>
      {ID_FIELDS.filter((k) => k !== 'officerChannelId').map(idField)}
      <PanelHeading>Channels</PanelHeading>
      {idField('officerChannelId')}
      {LIST_FIELDS.map(listField)}
      <PanelHeading>Sending</PanelHeading>
      <Field id="bot-practiceMode" label={LABELS.practiceMode} hint="While it is on, the bot sends no messages and changes no roles.">
        <select class="select" {...describe('bot-practiceMode', undefined, true)} value={form.practiceMode} disabled={busy} onChange={(e) => set({ practiceMode: e.currentTarget.value as BotForm['practiceMode'] })}>
          <option value="setup">{FROM_SETUP}</option>
          <option value="on">On</option>
          <option value="off">Off</option>
        </select>
      </Field>
      {failure && (
        <div class="stack" ref={failed}>
          <Notice tone="negative">{failure.text}</Notice>
          {failure.outdated && (
            <div class="row-actions">
              <button type="button" class="btn" onClick={onReload}>Drop my changes and load the new settings</button>
            </div>
          )}
        </div>
      )}
      {saved.updatedAt && <p class="snote">Last saved {fmtDateTime(saved.updatedAt)}{saved.updatedBy && ` by ${saved.updatedBy}`}.</p>}
      {Object.keys(saved.settings).length > 0 && (
        <div class="row-actions">
          <button type="button" class="btn" disabled={busy} onClick={() => void back()}>Go back to the values from setup</button>
        </div>
      )}
    </form>
  );
}
