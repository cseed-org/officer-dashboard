import type { ComponentChildren } from 'preact';
import { useApi } from '../../../lib/api/useApi';
import type { PersonProfile } from '../../../lib/contracts';
import { fmtDate, pct } from '../../../lib/format';
import { plainClick } from '../../../lib/nav';
import { href } from '../../../lib/routes';
import { PersonDrawer, PersonFacts, PersonSection, usePersonParam } from '../../components/PersonDrawer';
import { ErrorState, Loading } from '../../components/states';
import { PersonChips } from '../members/PersonChips';

/** A person's name: a click opens the quick panel (`?person=`), and a new tab their profile. */
export function PersonLink({ id, className, children }: { id: string; className: string; children: ComponentChildren }) {
  const person = usePersonParam();
  return (
    <a
      class={className}
      href={href.person(id)}
      onClick={(e) => {
        if (!plainClick(e)) return;
        e.preventDefault();
        person.open(id);
      }}
    >
      {children}
    </a>
  );
}

/** The person behind a name on Analytics, over the list it was in: a member or an attendee. */
export function PersonPanel() {
  const person = usePersonParam();
  return person.personId ? <Panel key={person.personId} id={person.personId} onClose={person.close} /> : null;
}

function Panel({ id, onClose }: { id: string; onClose: () => void }) {
  const state = useApi('personProfile', { params: { id } });
  const p = state.status === 'ready' ? state.data : null;
  const m = p?.member;
  const email = m ? m.uw_email || m.personal_email : p?.emails[0]?.email;
  return (
    <PersonDrawer
      open
      compact
      onClose={onClose}
      id="analytics-person"
      personKey={id}
      name={p?.name ?? 'Person'}
      eyebrow={p ? (p.kind === 'attendee' ? 'attendee' : 'member') : undefined}
      subtitle={[m?.preferred_name && m.preferred_name !== m.first_name && `Goes by ${m.preferred_name}`, m?.pronouns, m?.major].filter(Boolean).join(' · ') || undefined}
      chips={p && <PersonChips p={p} />}
      actions={
        p
          ? [
              { label: 'Open profile', icon: 'arrow-right', href: href.person(p.id), primary: true, data: 'open-profile' },
              ...(email ? [{ label: 'Email', icon: 'mail' as const, href: `mailto:${email}` }] : []),
              ...(p.officer ? [{ label: 'Officer profile', icon: 'user' as const, href: `/officers?person=${encodeURIComponent(p.officer.id)}` }] : []),
            ]
          : []
      }
      stats={
        p
          ? [
              { label: "RSVP'd", value: p.figures.rsvp },
              { label: 'Attended', value: p.figures.attended },
              { label: 'Attendance rate', value: p.figures.rate.of ? pct(p.figures.rate.attended / p.figures.rate.of) : '—' },
            ]
          : []
      }
      status={state.status === 'error' ? <div class="person-body"><ErrorState error={state.error} onRetry={state.reload} /></div> : !p ? <div class="person-body"><Loading rows={6} /></div> : undefined}
      tabs={p ? [{ key: 'overview', label: 'Overview', render: () => <Overview p={p} /> }] : []}
    />
  );
}

function Overview({ p }: { p: PersonProfile }) {
  const m = p.member;
  const last = p.events.find((e) => e.attended && !e.cancelled); // newest first
  return (
    <PersonSection title="Details">
      <PersonFacts
        facts={[
          ['Last attended', last && `${last.name}, ${fmtDate(last.startsAt)}`],
          ...((m
            ? [['Joined', fmtDate(m.join_date.slice(0, 10))], ['Graduation year', m.grad_year], ['Campus', m.campus]]
            : [['First seen', p.firstSeenAt && fmtDate(p.firstSeenAt)]]) as [string, string | null][]),
          ['Emails', p.emails.map((e) => e.email).join(', ')],
        ]}
      />
    </PersonSection>
  );
}
