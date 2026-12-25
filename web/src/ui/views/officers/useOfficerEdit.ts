import { useEffect, useState } from 'preact/hooks';
import { api } from '../../../lib/api/client';
import type { Officer } from '../../../lib/contracts';
import { normalizeAccessEmail } from '../../../lib/accessEmail';
import { isEmail } from '../../../lib/profileRules';
import type { Ask } from '../../components/ask';
import { sameTeamIds } from '../../components/TeamPicker';
import { restoreQuestion } from './SignInIssues';
import { errText } from './errors';

/** What the Manage tab's fields hold for a person. */
const manageValues = (o: Officer | null) => ({
  id: o?.id,
  former: !!o?.former,
  // A former officer is offered the teams they had.
  team: (o?.former ?? o)?.subteams.map((t) => t.id) ?? [],
  title: o?.title ?? '',
  term: o?.startTerm ?? '',
  schoolEmail: o?.schoolEmail ?? '',
  personalEmail: o?.personalEmail ?? '',
  usePersonal: o?.signInUses === 'personal',
});

/** The Manage tab's fields: what is typed, what each save sends and how it went. */
export function useOfficerEdit(o: Officer | null, { syncOn, syncPhase, ask, onChanged }: {
  syncOn: boolean;
  syncPhase: 'off' | 'paused' | 'not_started' | 'held' | 'running';
  ask: Ask;
  onChanged: () => void;
}) {
  const [typed, setTyped] = useState(() => manageValues(null));
  const { team, title, term, schoolEmail, personalEmail, usePersonal } = typed;
  const type = (change: Partial<typeof typed>) => setTyped((v) => ({ ...v, ...change }));
  const [accessNote, setAccessNote] = useState<{ ok: boolean; text: string } | null>(null);
  const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  /** The fields as last loaded or saved: one that differs was changed here. */
  const [base, setBase] = useState(() => manageValues(null));
  // The list came again, perhaps while someone types: only fields not changed here take its values, and of the teams both changes count.
  useEffect(() => {
    const now = manageValues(o);
    const edits = (v: typeof typed) => Object.fromEntries(Object.entries(v).filter(([k, x]) => x !== base[k as keyof typeof v]));
    setTyped((v) => (base.id !== now.id || base.former !== now.former ? now : { ...now, ...edits(v), team: [...new Set([...now.team, ...v.team])].filter((id) => !base.team.includes(id) || (now.team.includes(id) && v.team.includes(id))) }));
    setBase(now);
  }, [o]);
  // "Saved ✓" survives the list refresh that the save triggers; a different person clears it.
  useEffect(() => {
    setNote(null);
    setAccessNote(null);
  }, [o?.id]);

  const nextSchool = normalizeAccessEmail(schoolEmail);
  const nextPersonal = normalizeAccessEmail(personalEmail);
  const schoolChanged = nextSchool !== normalizeAccessEmail(base.schoolEmail);
  const personalChanged = nextPersonal !== normalizeAccessEmail(base.personalEmail);
  const emailsChanged = schoolChanged || personalChanged || usePersonal !== base.usePersonal;
  const saveAccess = async () => {
    if (!o) return;
    if ((schoolChanged && nextSchool && !isEmail(nextSchool)) || (personalChanged && nextPersonal && !isEmail(nextPersonal))) {
      setAccessNote({ ok: false, text: 'That isn’t an email address.' });
      return;
    }
    // An active person always has a school email: it is where their one-time code goes.
    if (!nextSchool && o.active && o.schoolEmail) {
      setAccessNote({ ok: false, text: 'A school email can be changed but not removed: it is where their one-time code goes.' });
      return;
    }
    if (usePersonal && !nextPersonal) {
      setAccessNote({ ok: false, text: 'Add a personal email before using it for sign-in.' });
      return;
    }
    setBusy(true);
    setAccessNote(null);
    try {
      // Only what changed is sent, so a save never puts back what another admin changed.
      const body = {
        ...(schoolChanged ? { schoolEmail: nextSchool } : {}),
        ...(personalChanged ? { personalEmail: nextPersonal } : {}),
        ...(usePersonal !== base.usePersonal ? { usePersonalEmail: usePersonal } : {}),
      };
      await api('adminUserUpdate', { params: { id: o.id }, body });
      setBase((b) => ({ ...b, ...(schoolChanged ? { schoolEmail } : {}), ...(personalChanged ? { personalEmail } : {}), usePersonal: body.usePersonalEmail ?? b.usePersonal }));
      setAccessNote({
        ok: true,
        text: syncOn
          ? syncPhase === 'paused'
            ? 'Saved ✓ Cloudflare changes when someone with Approve sign-in changes resumes the paused sync.'
            : syncPhase === 'not_started'
              ? 'Saved ✓ Cloudflare changes once someone with Approve sign-in changes starts the sync.'
              : syncPhase === 'held'
                ? 'Saved ✓ Cloudflare changes wait for someone with Approve sign-in changes; the chip shows where this one stands.'
                : 'Saved ✓ Cloudflare changes when the sync next runs, usually within seconds; the chip shows where it stands.'
          : 'Saved ✓ Nothing changed in Cloudflare.',
      });
      onChanged();
    } catch (e) {
      setAccessNote({ ok: false, text: errText(e, 'Could not save.') });
    } finally {
      setBusy(false);
    }
  };

  // A school email on record that the person typed themself becomes their sign-in address
  // only when an admin confirms it (or a verified Cloudflare sign-in proves it).
  const confirmAccess = async () => {
    if (!o?.schoolEmail) return;
    setBusy(true);
    setAccessNote(null);
    try {
      await api('adminUserUpdate', { params: { id: o.id }, body: { schoolEmail: o.schoolEmail } });
      setAccessNote({ ok: true, text: 'Confirmed ✓' });
      onChanged();
    } catch (e) {
      setAccessNote({ ok: false, text: errText(e, 'Could not confirm.') });
    } finally {
      setBusy(false);
    }
  };

  const restoreAccess = () => {
    if (!o?.accessEmail) return;
    const email = o.accessEmail;
    void ask(restoreQuestion(email, () => doRestore(email)));
  };
  const doRestore = async (email: string) => {
    setBusy(true);
    setAccessNote(null);
    try {
      await api('accessSyncRestore', { body: { accessEmail: email } });
      setAccessNote({ ok: true, text: 'Restoring ✓ The dashboard puts the email back in its Cloudflare group in a few seconds.' });
      onChanged();
    } catch (e) {
      setAccessNote({ ok: false, text: errText(e, 'Could not restore access.') });
    } finally {
      setBusy(false);
    }
  };

  const teamsChanged = !sameTeamIds(team, base.team);
  const titleChanged = title.trim() !== base.title.trim();
  const termChanged = term.trim() !== base.term.trim();
  const roleChanged = teamsChanged || titleChanged || termChanged;
  const dirty = base.id === o?.id && (roleChanged || emailsChanged);
  /** The title and start term alone, before someone whose last team was unticked becomes a former officer. */
  const saveBeforeFormer = async () => {
    if (o && (titleChanged || termChanged)) {
      await api('officerUpdate', { params: { id: o.id }, body: { ...(titleChanged ? { title: title.trim() || null } : {}), ...(termChanged ? { startTerm: term.trim() || null } : {}) } });
      setBase((b) => ({ ...b, title, term }));
    }
  };
  const saveTeam = async () => {
    if (!o) return;
    setBusy(true);
    setNote(null);
    try {
      await api('officerUpdate', { params: { id: o.id }, body: { ...(teamsChanged ? { subteamIds: team } : {}), ...(titleChanged ? { title: title.trim() || null } : {}), ...(termChanged ? { startTerm: term.trim() || null } : {}) } });
      setBase((b) => ({ ...b, ...(teamsChanged ? { team } : {}), ...(titleChanged ? { title } : {}), ...(termChanged ? { term } : {}) }));
      setNote({ ok: true, text: 'Saved ✓' });
      onChanged();
    } catch (e) {
      setNote({ ok: false, text: errText(e, 'Could not save.') });
    } finally {
      setBusy(false);
    }
  };

  return { typed, type, busy, note, accessNote, roleChanged, emailsChanged, dirty, saveTeam, saveBeforeFormer, saveAccess, confirmAccess, restoreAccess };
}
export type OfficerEdit = ReturnType<typeof useOfficerEdit>;
