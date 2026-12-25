import { useEffect, useRef, useState } from 'preact/hooks';
import type { Member } from '../../../lib/contracts';
import { can, useMe } from '../../../lib/session';
import { ConfirmDialog } from '../../components/ConfirmDialog';
import { DrawerBody, DrawerFoot } from '../../components/Drawer';
import { MemberPicker } from '../../components/MemberPicker';
import { LinkOfficer, ownersOnly } from '../../components/OfficerLink';
import { PersonSection } from '../../components/PersonDrawer';

/** In the officer's panel: linking them to a member that nothing suggested. */
export function LinkMember({ officer, onLinked }: { officer: { id: string; name: string; isOwner: boolean }; onLinked: (message: string) => void }) {
  const me = useMe();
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
  return (
    <PersonSection title="Member record">
      <p class="muted small" data-no-member-record>
        {may ? 'No member record matches this officer’s emails. If they registered with another one, link it here.' : `No member record matches this officer’s emails. ${ownersOnly('link it')}`}
      </p>
      {may && <p><button ref={button} type="button" class="btn btn--small" onClick={() => setStep('choose')}>Link to a member…</button></p>}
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
          onDone={() => {
            close();
            onLinked(`${officer.name} is linked to ${name}. You can unlink them on the member’s profile.`);
          }}
        />
      )}
    </PersonSection>
  );
}
