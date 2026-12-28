import { flattenError } from 'zod';
import { useState } from 'preact/hooks';
import { ServiceTokenCreateRequest, type ServiceToken } from '../../../lib/contracts';
import { SERVICE_TOKEN_SCOPES, type ServiceTokenScope } from '../../../lib/domain';
import { api } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { copyText } from '../../../lib/clipboard';
import { SCOPE_HUE } from '../../../lib/colors';
import { fmtDate, fmtDateTime, relative } from '../../../lib/format';
import { useAsk } from '../../components/ask';
import { Drawer, useDrawerForm } from '../../components/Drawer';
import { Badge, describe, Field } from '../../components/kit';
import { Icon } from '../../components/Icon';
import { DotLabel } from '../../components/people';
import { Async, errorMessage, Loading, Notice } from '../../components/states';
import { useSettingsStep } from '../form';
import { usePlace } from '../place';
import './admin-tokens.css';

const SCOPE_INFO: Record<ServiceTokenScope, string> = {
  'ingest:buildspace': 'post builder weekly check-ins (Discord bot)',
  'bot:launchpad-roles': 'see which Discord accounts are Launchpad builders and mentors (Discord bot)',
  'bot:settings': 'read the settings that owners change on the Discord bot page (Discord bot)',
  'ingest:luma': 'push Luma events and guests (scraper)',
  'agent:jobs': 'claim and complete approved purchases (buying agent)',
  'calendar:read': 'read the organization calendar (agents)',
  'calendar:write': 'create, edit and delete Internal/External meetings (agents)',
  'dobby:read': 'read events and what they still need, programs, projects, the club calendar, and officers’ names, teams and Discord IDs; check whether an address is an officer’s (Dobby)',
  'dobby:write': 'change events, projects and single meetings, and read and change the officer’s own calendar email, and put meeting notes in the officer’s drafts, for the officer who asks Dobby and within what they may do',
  'dobby:requests': 'create, submit and follow the asking officer’s own purchase and design requests; never approve or pay (Dobby)',
};

const tokenState = (t: ServiceToken) =>
  t.revokedAt
    ? { tone: 'neutral' as const, label: 'revoked' }
    : t.expiresAt && new Date(t.expiresAt) < new Date()
      ? { tone: 'negative' as const, label: 'expired' }
      : { tone: 'positive' as const, label: 'active' };

/** Settings > Service tokens: each with its permissions; create in a drawer; the secret once, in a copy panel. */
export default function AdminTokensView() {
  const { create } = usePlace();
  const [creating, setCreating] = useState(!!create);
  const onCloseCreate = () => setCreating(false);
  const state = useApi('adminTokens');
  const [created, setCreated] = useState<{ id: string; name: string; plaintext: string } | null>(null);
  const [notice, setNotice] = useState<{ tone: 'positive' | 'negative'; text: string } | null>(null);
  // The secret can't be shown again, so nothing closes the panel until the person says they have it.
  useSettingsStep(created && { say: 'Copy the new token first. It isn’t shown again.', button: 'Done', done: () => setCreated(null) });

  const ask = useAsk();
  const revoke = async (t: ServiceToken) => {
    if (!(await ask({ title: `Revoke “${t.name}”?`, body: 'Anything using it stops working immediately.', confirm: 'Revoke token', danger: true }))) return;
    try {
      await api('adminTokenRevoke', { params: { id: t.id } });
      state.set((d) => ({ tokens: d.tokens.map((x) => (x.id === t.id ? { ...x, revokedAt: new Date().toISOString() } : x)) }));
      // A revoked token's secret must not stay on screen.
      setCreated((c) => (c?.id === t.id ? null : c));
      setNotice({ tone: 'positive', text: `“${t.name}” is revoked.` });
    } catch (e) {
      setNotice({ tone: 'negative', text: errorMessage(e) });
    }
  };

  return (
    <div data-service-tokens>
      <div class="sadd sadd--end">
        <button type="button" class="btn btn--primary" data-admin-create onClick={() => setCreating(true)}>
          <Icon name="plus" size={16} /> Create token
        </button>
      </div>
      {created && <NewSecret name={created.name} plaintext={created.plaintext} onDone={() => setCreated(null)} />}
      {notice && <Notice tone={notice.tone}>{notice.text}</Notice>}
      <Async state={state} loading={<Loading rows={3} label="Loading tokens" />}>
        {(d) => {
          if (d.tokens.length === 0) return <p class="st-empty">No service tokens yet. Create one when you set up the Luma scraper or the purchasing agent.</p>;
          const live = d.tokens.filter((t) => tokenState(t).label === 'active').length;
          return (
            <>
              <ul class="sl" aria-label="Service tokens" data-tokens>
                {d.tokens.map((t) => {
                  const st = tokenState(t);
                  return (
                    <li key={t.id} class={st.label === 'active' ? undefined : 'is-inactive'} data-token={t.name}>
                      <span class="sl-m">
                        <b>
                          {t.name} <Badge tone={st.tone}>{st.label[0]!.toUpperCase() + st.label.slice(1)}</Badge>
                        </b>
                        <span class="dot-labels">
                          {t.scopes.map((s) => (
                            <DotLabel hue={SCOPE_HUE[s] ?? 'blue'} key={s}>
                              <span class="mono">{s}</span>
                            </DotLabel>
                          ))}
                        </span>
                        <span>
                          <span class="mono">{t.prefix}…</span> created by {t.createdBy.name}, {fmtDate(t.createdAt)}
                        </span>
                      </span>
                      <span class="sl-t">
                        <span title={t.lastUsedAt ? fmtDateTime(t.lastUsedAt) : undefined}>{t.lastUsedAt ? `Used ${relative(t.lastUsedAt)}` : 'Never used'}</span>
                        <br />
                        {t.expiresAt ? `Expires ${fmtDate(t.expiresAt)}` : 'Never expires'}
                      </span>
                      {!t.revokedAt && (
                        <button type="button" class="btn btn--small btn--danger" aria-label={`Revoke ${t.name}`} onClick={() => void revoke(t)}>
                          Revoke
                        </button>
                      )}
                    </li>
                  );
                })}
              </ul>
              <p class="snote">
                {live} active token{live === 1 ? '' : 's'}
                {d.tokens.length > live && `, ${d.tokens.length - live} revoked or expired`}. A token is shown once, when you create it.
              </p>
            </>
          );
        }}
      </Async>

      <Drawer
        id="create-token" open={creating} title="Create a service token"
        onClose={() => {
          onCloseCreate();
          if (created) document.getElementById('secret-h')?.focus();
        }}
      >
        <CreateToken
          onCreated={(t, plaintext) => {
            if (state.status === 'ready') state.set({ tokens: [t, ...state.data.tokens] });
            setCreated({ id: t.id, name: t.name, plaintext });
            setNotice(null);
            onCloseCreate();
            // The drawer close event moves focus to the one-time secret after restoring its opener.
          }}
        />
      </Drawer>
    </div>
  );
}

function NewSecret({ name, plaintext, onDone }: { name: string; plaintext: string; onDone: () => void }) {
  const [copied, setCopied] = useState<boolean | null>(null);
  return (
    <section class="secret-panel" aria-labelledby="secret-h" role="alert">
      <div class="secret-panel-head">
        <h3 id="secret-h" tabIndex={-1}>
          Copy “{name}” now
        </h3>
        <p class="small muted flush">This is the only time the token is shown. Store it in the agent’s secrets; CSEED keeps only a hash.</p>
      </div>
      <div class="secret">
        <code data-secret>{plaintext}</code>
        <button type="button" class="btn btn--primary" onClick={async () => setCopied(await copyText(plaintext))}>
          {copied ? 'Copied' : 'Copy'}
        </button>
        <button type="button" class="btn" onClick={onDone}>
          Done
        </button>
      </div>
      {copied === false && <p class="small flush">That couldn’t be copied. Select it to copy.</p>}
    </section>
  );
}

function CreateToken({ onCreated }: { onCreated: (t: ServiceToken, plaintext: string) => void }) {
  const [name, setName] = useState('');
  const [scopes, setScopes] = useState<ServiceTokenScope[]>([]);
  const [expires, setExpires] = useState('90');
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const { close } = useDrawerForm(name !== '' || scopes.length > 0 || expires !== '90', busy);
  return (
    <form
      class="form form--stack"
      noValidate
      onSubmit={async (e) => {
        e.preventDefault();
        setError(null);
        const parsed = ServiceTokenCreateRequest.safeParse({ name, scopes, expiresInDays: expires === 'never' ? null : Number(expires) });
        if (!parsed.success) {
          const fe = flattenError(parsed.error).fieldErrors as Record<string, string[] | undefined>;
          setErrors({
            ...(fe.name ? { name: 'Name it after what will use it.' } : {}),
            ...(fe.scopes ? { scopes: scopes.length ? fe.scopes[0]! : 'Pick at least one permission.' } : {}),
          });
          document.querySelector<HTMLElement>(fe.name ? '#tk-name' : '#tk-scopes input:not(:disabled)')?.focus();
          return;
        }
        setErrors({});
        setBusy(true);
        try {
          const res = await api('adminTokenCreate', { body: parsed.data });
          onCreated(res.token, res.plaintext);
          setName('');
          setScopes([]);
        } catch (err) {
          setError(errorMessage(err));
        } finally {
          setBusy(false);
        }
      }}
    >
      <Field id="tk-name" label="Name" error={errors.name} hint="What will use it, e.g. Luma scraper (Pi).">
        <input class="input" {...describe('tk-name', errors.name, true)} value={name} maxLength={100} onInput={(e) => setName(e.currentTarget.value)} />
      </Field>
      <fieldset id="tk-scopes" class={`fieldset${errors.scopes ? ' field--error' : ''}`} aria-describedby={errors.scopes ? 'tk-scopes-error' : undefined}>
        <legend class="field-label">Permissions</legend>
        {SERVICE_TOKEN_SCOPES.map((s) => (
          <label class="check" key={s}>
            <input type="checkbox" checked={scopes.includes(s)} onChange={(e) => setScopes(e.currentTarget.checked ? [...scopes, s] : scopes.filter((x) => x !== s))} />
            <span>
              <DotLabel hue={SCOPE_HUE[s] ?? 'blue'}>
                <span class="mono">{s}</span>
              </DotLabel>
              <span class="muted small check-sub">{SCOPE_INFO[s]}</span>
            </span>
          </label>
        ))}
        {errors.scopes && (
          <p class="field-error" id="tk-scopes-error">
            {errors.scopes}
          </p>
        )}
      </fieldset>
      <Field id="tk-exp" label="Expires">
        <select class="select" id="tk-exp" value={expires} onChange={(e) => setExpires(e.currentTarget.value)}>
          <option value="30">In 30 days</option>
          <option value="90">In 90 days</option>
          <option value="365">In a year</option>
          <option value="never">Never</option>
        </select>
      </Field>
      {error && <Notice tone="negative">{error}</Notice>}
      <div class="form-actions">
        <button type="submit" class="btn btn--primary" disabled={busy}>
          {busy ? 'Creating…' : 'Create token'}
        </button>
        <button type="button" class="btn btn--text" onClick={close} disabled={busy}>
          Cancel
        </button>
      </div>
    </form>
  );
}

