import { useEffect, useRef, useState } from 'preact/hooks';
import { api, fieldErrors } from '../../../lib/api/client';
import type { InviteGroupChange, InviteGroupsResponse, Team } from '../../../lib/contracts';
import type { CurrentUser } from '../../../lib/session';
import { teamAssignmentReason } from '../../../lib/teamPermissions';
import { Drawer, DrawerBody, DrawerFoot, useDrawerForm } from '../../components/Drawer';
import { FootError } from '../../components/FormNote';
import { useFirstMistake } from '../../components/forms';
import { TeamPicker } from '../../components/TeamPicker';
import { errText } from './errors';
import { ExpiryField, newRow, PersonRows, type PersonRow, readRows, rowErrors, typed } from './GroupFields';
import { type Expiry, GROUP_MAX, MISSING, readExpiry, SKIP_REASON, WEEK_EXPIRY } from './groups';

const GUIDE = 'https://github.com/cseed-org/officer-dashboard/blob/main/docs/deploy/';

/** One link for several people, who all get the same teams. */
export function InviteGroupDialog({ me, open, setup, subteams, onClose, onCreated }: {
  me: CurrentUser;
  open: boolean;
  setup: Pick<InviteGroupsResponse, 'available' | 'missing'>;
  subteams: Team[];
  onClose: () => void;
  onCreated: (r: InviteGroupChange) => void;
}) {
  return (
    <Drawer open={open} onClose={onClose} id="invite-group" popup flush title="Invite a group">
      {!open ? null : setup.available ? <GroupForm me={me} subteams={subteams} onCreated={onCreated} /> : <NotSetUp missing={setup.missing} />}
    </Drawer>
  );
}

function NotSetUp({ missing }: { missing: InviteGroupsResponse['missing'] }) {
  const { close } = useDrawerForm(false);
  return (
    <div class="drawer-form" data-group-unavailable>
      <DrawerBody>
        <div class="stack">
          <p class="flush">Group invites need {missing.length === 1 ? 'one more thing' : 'a few more things'} on this server. Until then, use <strong>Invite officer</strong> for each person.</p>
          <ul class="group-missing">
            {missing.map((m) => (
              <li key={m} data-group-missing={m}>
                <strong>{MISSING[m].title}</strong>
                <span class="muted">{MISSING[m].text}</span>
                <a href={new URL(MISSING[m].guide, GUIDE).href} target="_blank" rel="noreferrer">Setup guide</a>
              </li>
            ))}
          </ul>
        </div>
      </DrawerBody>
      <DrawerFoot>
        <span class="drawer-foot-note" />
        <button type="button" class="btn" onClick={close}>Close</button>
      </DrawerFoot>
    </div>
  );
}

function GroupForm({ me, subteams, onCreated }: { me: CurrentUser; subteams: Team[]; onCreated: (r: InviteGroupChange) => void }) {
  const [rows, setRows] = useState<PersonRow[]>(() => [newRow(), newRow(), newRow()]);
  const only = subteams.length === 1 && !teamAssignmentReason(me, subteams[0]!) ? [subteams[0]!.id] : [];
  const [subteamIds, setSubteamIds] = useState<string[]>(only);
  const [expiry, setExpiry] = useState<Expiry>(WEEK_EXPIRY);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState<InviteGroupChange | null>(null);
  const { form, refuse } = useFirstMistake();
  const dirty = !done && (rows.some(typed) || subteamIds.length > only.length || expiry.choice !== WEEK_EXPIRY.choice);
  const { close } = useDrawerForm(dirty, busy);
  // Once the form no longer counts as unsaved, or opening the group would ask about it.
  const created = useRef(onCreated);
  created.current = onCreated;
  useEffect(() => {
    if (done) created.current(done);
  }, [done]);

  const create = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    const read = readRows(rows);
    const errs = { ...read.errors };
    if (!subteamIds.length) errs.subteamIds = 'Choose at least one team';
    const until = readExpiry(expiry);
    if ('error' in until) errs.expiresAt = until.error;
    setErrors(errs);
    setError(null);
    if (Object.keys(errs).length || 'error' in until) return refuse();
    setBusy(true);
    try {
      const r = await api('inviteGroupCreate', { body: { people: read.people, subteamIds, ...until.value } });
      if (r.group) return setDone(r);
      // Nobody could be added: each row says why, and what was typed stays.
      setErrors(Object.fromEntries(r.skipped.map((s, i) => [`${read.keys[i]}.email`, SKIP_REASON[s.reason]])));
      setError('Nobody in this list can be invited, so no link was made.');
      refuse();
    } catch (err) {
      const fe = rowErrors(fieldErrors(err), read.keys);
      setErrors(fe);
      setError(Object.keys(fe).length ? fe.people ?? null : errText(err, 'The group could not be invited.'));
      if (Object.keys(fe).length) refuse();
    } finally {
      setBusy(false);
    }
  };
  return (
    <form class="drawer-form" ref={form} onSubmit={create} noValidate data-group-form>
      <DrawerBody inert={busy}>
        <div class="fields">
          <p class="flush muted">Everyone gets the same link. Each person joins with their own school email and any Discord account.</p>
          <PersonRows rows={rows} setRows={setRows} errors={errors} max={GROUP_MAX} />
          <TeamPicker chips id="group-team" label="Teams for everyone" teams={subteams} value={subteamIds} blockedReason={(team) => teamAssignmentReason(me, team)} error={errors.subteamIds} onChange={setSubteamIds} />
          <ExpiryField id="group-expiry" value={expiry} onChange={setExpiry} error={errors.expiresAt} />
        </div>
      </DrawerBody>
      <DrawerFoot>
        {error ? <FootError>{error}</FootError> : <p class="drawer-foot-note">Whoever hasn’t joined when the link ends is removed.</p>}
        <button type="button" class="btn" disabled={busy} onClick={close}>Cancel</button>
        <button type="submit" class="btn btn--primary" disabled={busy} data-group-create>{busy ? 'Creating…' : 'Create link'}</button>
      </DrawerFoot>
    </form>
  );
}
