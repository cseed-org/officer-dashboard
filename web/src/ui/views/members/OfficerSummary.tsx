import type { ResponseOf } from '../../../lib/api/client';
import { useApi } from '../../../lib/api/useApi';
import { PeopleChip } from '../../components/PeopleTable';
import { ActivityList, PersonDrawer, PersonFacts, PersonSection } from '../../components/PersonDrawer';
import { ErrorState, Loading } from '../../components/states';
import { LinkMember } from './LinkMember';

/** An officer without a membership record, opened from Members: edits stay on Officers, except the link to their record. */
export function OfficerSummaryDrawer({ officer: o, onClose, onLinked, onStale }: { officer: ResponseOf<"membersList">["officers"][number]; onClose: () => void; onLinked: (message: string) => void; onStale: () => void }) {
  const { data: activity, error, reload } = useApi("officerActivity", { params: { id: o.id } });
  const num = (n: number | undefined) => (n === undefined ? (error ? "—" : "…") : String(n));
  const profile = `/officers?person=${encodeURIComponent(o.id)}`;
  return (
    <PersonDrawer
      open
      compact
      onClose={onClose}
      id="member-detail"
      personKey={o.id}
      name={o.name}
      eyebrow="officer"
      subtitle={[o.title, o.subteams.join(", ")].filter(Boolean).join(" · ") || undefined}
      chips={<PeopleChip hue="blue">Officer</PeopleChip>}
      actions={[
        ...(o.email ? [{ label: "Email", icon: "mail" as const, href: `mailto:${o.email}`, primary: true }] : []),
        { label: "Officer profile", icon: "user" as const, href: profile },
      ]}
      stats={[
        { label: "Events hosted", value: num(activity?.stats.eventsHosted) },
        { label: "Open design requests", value: num(activity?.stats.openDesign) },
        { label: "Open purchases", value: num(activity?.stats.openPurchases) },
      ]}
      tabs={[
        {
          key: "overview",
          label: "Overview",
          render: () => (
            <>
              <PersonSection title="Officer">
                <PersonFacts
                  facts={[
                    ["Title", o.title],
                    ["Teams", o.subteams.join(", ")],
                    ["Email", o.email],
                  ]}
                />
              </PersonSection>
              <LinkMember officer={o} onLinked={onLinked} onStale={onStale} />
            </>
          ),
        },
        {
          key: "activity",
          label: "Activity",
          render: () => (activity ? <ActivityList items={activity.items} /> : error ? <ErrorState error={error} onRetry={reload} /> : <Loading rows={3} />),
        },
      ]}
    />
  );
}
