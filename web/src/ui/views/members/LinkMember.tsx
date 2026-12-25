import { useEffect, useRef, useState } from 'preact/hooks';
import type { Member } from '../../../lib/contracts';
import { useApi, useLastData } from '../../../lib/api/useApi';
import { can, useMe } from '../../../lib/session';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { DrawerBody, DrawerFoot } from '../../components/Drawer';
import { MemberPicker } from '../../components/MemberPicker';
import { LinkOfficer, ownersOnly } from '../../components/OfficerLink';
import { claimed, ConflictLines, WhyPaused } from '../../components/OfficerLinkReviews';
import { PersonSection } from '../../components/PersonDrawer';
import { ErrorState } from '../../components/states';

/**
 * In the officer's panel: linking them to a member that nothing suggested, or why that isn't possible.
 * While an email names a member the server refuses every link, so there is no button then.
 */
export function LinkMember({ officer, onLinked, onStale }: { officer: { id: string; name: string; isOwner: boolean }; onLinked: (message: string) => void; onStale: () => void }) {
  const me = useMe();
  const links = useApi('officerLinksList', {}, null, me.status === 'ready' && can(me.user, 'edit_officers'));
  const lists = useLastData(links);
  const [step, setStep] = useState<'' | 'choose' | 'confirm'>('');
  const [member, setMember] = useState<Member | null>(null);
  const button = useRef<HTMLButtonElement>(null);
  const opened = useRef(false);
  // The second dialog opens from the first, so it can't give the focus back itself.
  useEffect(() => {
    if (step) opened.current = true;
    else if (opened.current) button.current?.focus();
  }, [step]);
  if (me.status !== 'ready' || !can(me.user, 'edit_officers'))
    return (
      <p class="muted small" data-no-member-record>
        No single membership record matches this officer’s emails. Edit officer details on the Officers page.
      </p>
    );
  const close = () => {
    setStep('');
    setMember(null);
  };
  const may = me.user.isOwner || !officer.isOwner;
  const name = member ? `${member.first_name} ${member.last_name}`.trim() : '';
  const title = `Link ${officer.name} to a member`;
  const review = lists && [...lists.conflicts, ...lists.paused].find((o) => o.id === officer.id);
  const known = claimed(review ?? { claims: [] });
  return (
    <PersonSection title="Member record">
      {known.length > 1 ? (
        <div data-no-member-record>
          <p class="muted small">This officer’s emails point to two member records, so they can’t be linked by hand.</p>
          <ConflictLines o={review!} />
        </div>
      ) : review?.link ? (
        <div data-no-member-record>
          <p class="muted small">The link to their member record is paused.</p>
          <ul class="dup-people"><WhyPaused o={review} /></ul>
          <p class="muted small">{known.length ? 'Correct the email that is wrong, or end the link under Needs review on the Members page.' : 'It can be ended under Needs review on the Members page.'}</p>
        </div>
      ) : links.status === 'error' && !lists ? (
        <ErrorState error={links.error} onRetry={links.reload} title="Couldn't load the links between officers and members" />
      ) : (
        <p class="muted small" data-no-member-record>
          {!lists ? 'Looking for their member record…' : may ? 'No single member record matches this officer’s emails. If they registered with another one, link it here.' : `No single member record matches this officer’s emails. ${ownersOnly('link it')}`}
        </p>
      )}
      {lists && may && !known.length && <p><button ref={button} type="button" class="btn btn--small" onClick={() => setStep('choose')}>Link to a member…</button></p>}
      {step === 'choose' && (
        <ConfirmDialog label={title} title={title} busy={false} onClose={close}>
          <DrawerBody>
            <div class="link-body">
              <MemberPicker initial={member?.person_id} onPick={setMember} accounts />
              <p class="small muted">Nothing is linked yet: the next step shows both and what changes.</p>
            </div>
          </DrawerBody>
          <DrawerFoot>
            <button type="button" class="btn" onClick={close}>Cancel</button>
            <button type="button" class="btn btn--primary" disabled={!member} onClick={() => setStep('confirm')}>Continue</button>
          </DrawerFoot>
        </ConfirmDialog>
      )}
      {step === 'confirm' && member && (
        <LinkOfficer
          officer={officer}
          member={{ id: member.person_id, name }}
          chosen
          onBack={() => setStep('choose')}
          onClose={close}
          onStale={() => {
            links.reload();
            onStale();
          }}
          onDone={(as) => {
            close();
            onLinked(`${as.officer} is linked to ${as.member}. You can unlink them on the member’s profile.`);
          }}
        />
      )}
    </PersonSection>
  );
}
