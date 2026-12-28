import { useEffect, useRef, useState } from 'preact/hooks';
import { api, ApiCallError } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { changes, fateOf, GIVEN_OUT, ID_FIELDS, LABELS, LIST_FIELDS, overdue, practiceGoesOff, readForm, refusal, say, toForm, warnings, type BotErrors, type BotForm, type Field as Setting, type IdField, type ListChoice, type ListField } from '../../../lib/botSettings';
import type { BotSettings, DiscordBotSettings } from '../../../lib/contracts';
import { fmtDateTime } from '../../../lib/format';
import { useAsk } from '../../components/ask';
import { Badge, describe, Field } from '../../components/kit';
import { errorMessage, ErrorState, Loading, Notice } from '../../components/states';
import { useSettingsForm } from '../form';
import { PanelHeading } from '../parts';

const FROM_SETUP = 'Uses the value from setup';
const ROLE_HINT = 'Server Settings → Roles, right-click the role, Copy Role ID.';
const NOT_GIVEN_OUT = ' A role that the bot gives out, or once gave out, can’t be used here.';
const HINTS: Record<IdField | ListField, string> = {
  memberRoleId: `${ROLE_HINT} ${GIVEN_OUT.memberRoleId}`,
  builderRoleId: `${ROLE_HINT} ${GIVEN_OUT.builderRoleId}`,
  mentorRoleId: `${ROLE_HINT} ${GIVEN_OUT.mentorRoleId}`,
  officerRoleId: ROLE_HINT + NOT_GIVEN_OUT,
  officerChannelId: 'Right-click the channel, Copy Channel ID. It must be private.',
  officerChannelViewerIds: 'IDs of roles or people besides the officer role, one per line. The bot uses the channel only if nobody else can see it.' + NOT_GIVEN_OUT,
  mentionChannelIds: 'Channel IDs, one per line. The bot answers publicly there.',
};

const REFRESH_MS = 60_000;
const USE = { waiting: ['attention', 'Not picked up yet'], refused: ['negative', 'Refused'], held: ['neutral', 'Not in use'] } as const;

/** Settings > Discord bot: what an owner changes for the club's server bot, and what the bot says it uses. */
export function BotSettingsPanel() {
  const state = useApi('discordBotSettingsGet');
  const [note, setNote] = useState('');
  if (state.status === 'loading') return <Loading rows={4} label="Loading the bot’s settings" />;
  if (state.status === 'error') return <ErrorState error={state.error} onRetry={state.reload} />;
  const { current: now } = state.data;
  const refused = refusal(state.data);
  const late = overdue(state.data, Date.now());
  // What someone typed belongs to the revision it was typed over: a newer one then waits, and a save is refused.
  const fresh = (next: DiscordBotSettings, typed: boolean) =>
    state.set((old) => (next.revision === old.revision || (!typed && next.revision > old.revision) ? next : old));
  const saved = (next: DiscordBotSettings, text: string) => {
    state.set(next);
    setNote(text);
  };
  return (
    <div data-bot-settings>
      <p class="snote">
        An empty setting uses the value from the bot’s setup{!now && ', which this page can’t show'}. The server and the bot’s keys are part of the setup and can’t be changed here.
      </p>
      <p class="snote">
        The bot uses a change within about 5 minutes, and checks it in Discord first. If something isn’t safe there, it refuses the change and keeps the settings it had.{!now && ' This page doesn’t show whether the bot refused a change or uses it yet.'}
      </p>
      {now && <p class="snote">The bot’s last report came {fmtDateTime(now.reportedAt)}. It reports after a start and after each change, so while it is off, this can be out of date.</p>}
      <p class="snote">To copy IDs, turn on Developer Mode in Discord: User Settings → Advanced.</p>
      {refused && <Notice tone="negative">The bot refused the last change because of {refused.setting ? `“${LABELS[refused.setting]}”` : 'a setting'}. Each setting shows what it used at its last report.</Notice>}
      {late && <Notice tone="attention">{late}</Notice>}
      {note && <Notice tone="positive">{note}</Notice>}
      <BotSettingsForm key={state.data.revision} saved={state.data} onSaved={saved} onTyping={() => setNote('')} onReload={state.reload} onFresh={fresh} />
    </div>
  );
}

interface FormProps {
  saved: DiscordBotSettings;
  onSaved: (next: DiscordBotSettings, text: string) => void;
  onTyping: () => void;
  onReload: () => void;
  onFresh: (next: DiscordBotSettings, typed: boolean) => void;
}

function BotSettingsForm({ saved, onSaved, onTyping, onReload, onFresh }: FormProps) {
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
  // No refresh from a question until its save is done, or while a refused save waits for its button.
  const saving = useRef(false);
  const live = useRef({ dirty, outdated: false, onFresh });
  live.current = { dirty, outdated: !!failure?.outdated, onFresh };
  useEffect(() => {
    const ctrl = new AbortController();
    const hold = () => saving.current || live.current.outdated;
    const refresh = async () => {
      if (document.hidden || hold()) return;
      const next = await api('discordBotSettingsGet', { signal: ctrl.signal }).catch(() => null); // the next one may work
      if (next && !ctrl.signal.aborted && !hold()) live.current.onFresh(next, live.current.dirty);
    };
    const timer = setInterval(() => void refresh(), REFRESH_MS);
    const seen = () => void refresh();
    document.addEventListener('visibilitychange', seen);
    return () => {
      ctrl.abort();
      clearInterval(timer);
      document.removeEventListener('visibilitychange', seen);
    };
  }, []);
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

  const askThenSend = async (question: Parameters<typeof ask>[0], settings: BotSettings, text: string) => {
    saving.current = true;
    try {
      if (await ask(question)) await send(settings, text);
    } finally {
      saving.current = false;
    }
  };

  const now = saved.current;
  /** Under a setting: what the bot uses, what its setup says if the field is empty, and what became of the saved value. */
  const inUse = (key: Setting, empty: boolean) => {
    const use = fateOf(key, saved);
    return now && (
      <p class="snote" id={`bot-${key}-now`} data-in-use={key}>
        In use at the last report: {say(now.settings[key])}.{empty && ` From setup: ${say(now.setupSettings[key])}.`} {use && <Badge tone={USE[use][0]}>{USE[use][1]}</Badge>}
      </p>
    );
  };
  const about = (key: Setting, id?: string) => [id, now && `bot-${key}-now`].filter(Boolean).join(' ') || undefined;
  const described = (key: Setting, error?: string) => {
    const props = describe(`bot-${key}`, error, true);
    return { ...props, 'aria-describedby': about(key, props['aria-describedby']) };
  };

  const save = async (event: Event) => {
    event.preventDefault();
    if (!dirty || busy) return;
    const { settings, errors: wrong } = readForm(form);
    setErrors(wrong);
    const first = [...ID_FIELDS, ...LIST_FIELDS].find((k) => wrong[k]);
    if (first) return document.getElementById(`bot-${first}`)?.focus();
    const list = changes(saved.settings, settings, now);
    // Only spaces or the like were typed: there is nothing to save.
    if (!list.length) return setForm(toForm(saved.settings));
    const practiceOff = practiceGoesOff(saved.settings, settings, now);
    await askThenSend({
      title: practiceOff ? 'Turn off practice mode and save?' : 'Save these changes for the bot?',
      body: [...list, ...warnings(saved.settings, settings, now)].join('\n\n'),
      confirm: practiceOff ? 'Turn off and save' : 'Save changes',
      danger: practiceOff,
      audited: true,
    }, settings, 'Saved. The bot uses this within about 5 minutes.');
  };

  const back = () => askThenSend(
    {
      title: 'Go back to the values from setup?',
      body: [...changes(saved.settings, {}, now), ...warnings(saved.settings, {}, now), ...(dirty ? ['What you typed and didn’t save is dropped too.'] : [])].join('\n\n'),
      confirm: 'Use the values from setup',
      danger: true,
      audited: true,
    },
    {},
    'Saved. The bot goes back to the values from its setup within about 5 minutes.',
  );

  const idField = (key: IdField) => (
    <Field key={key} id={`bot-${key}`} label={`${LABELS[key]} ID`} hint={HINTS[key]} error={errors[key]}>
      <input class="input" {...described(key, errors[key])} inputMode="numeric" autoComplete="off" placeholder={FROM_SETUP} value={form[key]} disabled={busy} onInput={(e) => set({ [key]: e.currentTarget.value })} />
      {inUse(key, !form[key].trim())}
    </Field>
  );
  const listField = (key: ListField) => {
    const { choice, text } = form[key];
    const chosen = choice === 'list';
    return (
      <div class="field" key={key}>
        <label class="field-label" for={`bot-${key}-choice`}>{LABELS[key]}</label>
        <select class="select" id={`bot-${key}-choice`} value={choice} disabled={busy} aria-describedby={about(key, chosen ? undefined : `bot-${key}-about`)} onChange={(e) => set({ [key]: { choice: e.currentTarget.value as ListChoice, text } })}>
          <option value="setup">{FROM_SETUP}</option>
          <option value="none">None</option>
          <option value="list">These IDs</option>
        </select>
        {inUse(key, choice === 'setup')}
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
        <select class="select" {...described('practiceMode')} value={form.practiceMode} disabled={busy} onChange={(e) => set({ practiceMode: e.currentTarget.value as BotForm['practiceMode'] })}>
          <option value="setup">{FROM_SETUP}</option>
          <option value="on">On</option>
          <option value="off">Off</option>
        </select>
        {inUse('practiceMode', form.practiceMode === 'setup')}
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
