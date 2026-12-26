import { api } from '../../../lib/api/client';
import type { Member } from '../../../lib/contracts';
import { useAsk } from '../../components/ask';

/** On a member's Manage tab: the mark that they were an officer. It is about the past, and changes no account. */
export function FormerMark({ member: m, connected, current, onChanged, onStale }: {
  member: Member;
  connected: boolean;
  /** They have an officer account that is on. */
  current: boolean;
  onChanged: (member: Member, message: string) => void;
  /** It didn't work, so what is shown may be out of date. */
  onStale: () => void;
}) {
  const marked = !!m.has_been_cseed_officer;
  const ask = useAsk(marked);
  const name = `${m.first_name} ${m.last_name}`;
  const question = () =>
    ask({
      audited: true,
      title: marked ? `Remove the former officer mark from ${name}?` : `Mark ${name} as a former officer?`,
      body: marked
        ? 'This doesn’t bring back an officer account or any access. If they have an account that is off, they stay under Former officers because of it.\n\nIt is saved on their record in Cloudflare.'
        : 'They are listed under Former officers on the Officers page. They get no account and no access. Every officer sees it in Members.\n\nIt is saved on their record in Cloudflare.',
      confirm: marked ? 'Remove the mark' : 'Mark as former officer',
      run: async () => {
        try {
          const r = await api(marked ? 'memberFormerClear' : 'memberFormerMark', { params: { id: m.person_id } });
          onChanged(r.member, marked ? `${name} is no longer marked as a former officer.` : `${name} is marked as a former officer.`);
        } catch (e) {
          onStale();
          throw e;
        }
      },
    });
  return (
    <section class="stack stack--tight" data-former-mark={marked ? 'on' : 'off'}>
      <h3>Former officer</h3>
      <p class="small" role="status">
        {current ? 'They have an officer account that is on, so they are a current officer.' : marked ? 'Marked as a former officer.' : 'Not marked as a former officer.'}
      </p>
      {!current && (
        <div class="action-row">
          <button type="button" class="btn" disabled={!connected} onClick={() => void question()}>
            {marked ? 'Remove the mark' : 'Mark as former officer'}
          </button>
        </div>
      )}
    </section>
  );
}
