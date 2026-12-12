import type { AnalyticsAttendanceResponse, AnalyticsShare } from '../../../lib/contracts';
import { pct, plural } from '../../../lib/format';
import { href } from '../../../lib/routes';
import type { CurrentUser } from '../../../lib/session';
import { Empty } from '../../components/states';
import { Card, Columns, Figures, Legend, Num, OneTerm, Points } from './charts';
import { lastMonths, listHref, shareText, termBefore, termLabel as label, termShort as short } from './lists';
import { PersonName, seen, useAlumMarks, type Marks } from './People';

const KINDS = [{ name: 'Members', hue: 'blue' }, { name: 'Attendees', hue: 'amber' }] as const;
const people = (members: number, attendees: number) => `${plural(members, 'member')}, ${plural(attendees, 'attendee')}`;

export function Attendance({ d, me, search, marks }: { d: AnalyticsAttendanceResponse; me: CurrentUser; search: URLSearchParams; marks: Marks }) {
  const { scope } = d;
  const alum = useAlumMarks(me, marks);
  if (!scope.firstCheckInOn)
    return (
      <Empty title="No check-ins yet" action={<a class="btn" href={href.events()}>Open Events</a>}>
        This fills in once an event's guest list has check-ins.
      </Empty>
    );
  const to = (params: Parameters<typeof listHref>[1]) => listHref(search, params);
  // Before the first check-in there is nothing to draw.
  const first = d.terms.findIndex((t) => t.members + t.attendees > 0);
  const terms = first < 0 ? [] : d.terms.slice(first);
  const longer = d.terms.length === 1;
  const visited = d.frequency.reduce((s, f) => s + f.members + f.attendees, 0);
  const share = (s: AnalyticsShare) => (s.of ? `${shareText(s)}${s.rate !== null ? ` (${s.n} of ${s.of})` : ''}` : 'nobody to come back');
  // A term compares with the one before it, which may lie before the period.
  const pairs = d.terms.filter((t) => t.returned.everyone.of);
  const known = pairs.filter((t) => t.returned.everyone.rate !== null);
  const now = d.terms.at(-1)!;
  return (
    <div class="ana-grid">
      <Card
        title="Active people per term"
        note={
          terms.length === 1
            ? `The whole term. The figure at the top of the page is only for check-ins ${lastMonths(scope.months)}.`
            : 'People with at least one check-in, in each term the period touches. Every term counts in full.'
        }
        legend={terms.length > 1 && <Legend items={[...KINDS]} />}
        table={
          terms.length > 0 && <Figures
            caption="Active people per term"
            head={['Term', 'People', 'Members', 'Attendees']}
            rows={[...terms].reverse().map((t) => ({
              key: t.term,
              on: t.term === scope.currentTerm,
              cells: [
                label(t.term),
                <Num n={t.members + t.attendees} href={to({ list: 'active', in: t.term })} />,
                <Num n={t.members} href={to({ list: 'active', in: t.term, kind: 'member' })} />,
                <Num n={t.attendees} href={to({ list: 'active', in: t.term, kind: 'attendee' })} />,
              ],
            }))}
          />
        }
      >
        {terms.length === 0 ? (
          <p class="ana-none">No check-ins in these terms.</p>
        ) : terms.length === 1 ? (
          <OneTerm
            longer={longer}
            items={terms.map((t) => ({ href: to({ list: 'active', in: t.term }), text: String(t.members + t.attendees), label: `in all of ${label(t.term)}${t.term === scope.currentTerm ? ' so far' : ''}: ${people(t.members, t.attendees)}` }))}
          />
        ) : (
          <Columns
            label="Active people per term"
            marks={terms.map((t) => ({
              key: t.term,
              label: short(t.term),
              title: label(t.term),
              text: String(t.members + t.attendees),
              detail: people(t.members, t.attendees),
              parts: [{ hue: 'amber', value: t.attendees }, { hue: 'blue', value: t.members }],
              href: t.members + t.attendees ? to({ list: 'active', in: t.term }) : null,
              on: t.term === scope.currentTerm,
            }))}
          />
        )}
      </Card>

      <Card
        title="Lapsed regulars"
        note="3 or more check-ins ever, none in the last 60 days, whatever the period."
        aside={d.lapsed.total > 0 && <a href={to({ list: 'lapsed' })}>{plural(d.lapsed.total, 'person', 'people')}</a>}
      >
        {alum.notice}
        {d.lapsed.total === 0 ? (
          <p class="ana-none">Nobody has lapsed.</p>
        ) : (
          <ul class="ana-people">
            {d.lapsed.people.map((p) => (
              <li key={`${p.kind}:${p.id}`}>
                <PersonName p={p} marked={alum.marked(p)} />
                <span class="ana-seen">{seen(p)}</span>
                {alum.menu(p)}
              </li>
            ))}
          </ul>
        )}
      </Card>

      <Card
        title="Term-to-term retention"
        note={`Of the people who came in one term, the share who came again in the next. ${label(scope.currentTerm)} isn't over, so its share can still rise.`}
        legend={pairs.length > 1 && known.length > 0 && <Legend items={[{ name: 'Members', hue: 'blue', shape: 'line' }, { name: 'Everyone', hue: 'ink', shape: 'dashed' }]} />}
        table={
          pairs.length > 0 && (
            <Figures
              caption="Term-to-term retention"
              head={['Term', 'Everyone', 'Members', 'Came back', 'Did not']}
              rows={[...pairs].reverse().map((t) => {
                const { everyone: all, members } = t.returned;
                return {
                  key: t.term,
                  on: t.term === scope.currentTerm,
                  cells: [
                    `${short(termBefore(t.term))} to ${short(t.term)}`,
                    <Num n={all.of} text={shareText(all)} href={to({ list: 'returned', in: t.term })} />,
                    <Num n={members.of} text={shareText(members)} href={to({ list: 'returned', in: t.term, kind: 'member' })} />,
                    <Num n={all.n} href={to({ list: 'returned', in: t.term })} />,
                    <Num n={all.of - all.n} href={to({ list: 'not-returned', in: t.term })} />,
                  ],
                };
              })}
            />
          )
        }
      >
        {pairs.length === 0 ? (
          <p class="ana-none">Nobody came in {label(now.from)}, so there is nobody to come back.</p>
        ) : pairs.length === 1 ? (
          <OneTerm
            longer={longer}
            items={(['everyone', 'members'] as const).filter((k) => pairs[0]!.returned[k].of).map((k) => ({
              href: to({ list: pairs[0]!.returned[k].n ? 'returned' : 'not-returned', in: pairs[0]!.term, kind: k === 'members' ? 'member' : undefined }),
              text: shareText(pairs[0]!.returned[k]),
              label: k === 'members' ? 'of members' : `of everyone, ${label(pairs[0]!.from)} to ${label(pairs[0]!.term)}`,
            }))}
          />
        ) : known.length === 0 ? (
          <p class="ana-none">Too few people in each term for a percentage. The table has the counts.</p>
        ) : (
          <Points
            label="Term-to-term retention"
            max={1}
            format={(v) => pct(v)}
            series={[{ hue: 'ink', dashed: true }, { hue: 'blue' }]}
            points={pairs.map((t) => ({
              key: t.term,
              label: short(t.term),
              title: `${label(termBefore(t.term))} to ${label(t.term)}`,
              detail: `everyone ${share(t.returned.everyone)}, members ${share(t.returned.members)}`,
              values: [t.returned.everyone.rate, t.returned.members.rate],
              href: t.returned.everyone.of ? to({ list: t.returned.everyone.n ? 'returned' : 'not-returned', in: t.term }) : null,
              on: t.term === scope.currentTerm,
            }))}
          />
        )}
      </Card>

      <Card
        title="Visit frequency"
        note={`People by their check-ins ${lastMonths(scope.months)}.`}
        legend={visited > 0 && <Legend items={[...KINDS]} />}
        table={
          visited > 0 && (
            <Figures
              caption="Visit frequency"
              head={['Check-ins', 'People', 'Members', 'Attendees']}
              rows={d.frequency.map((f) => ({
                key: f.visits,
                cells: [
                  f.visits.replace('-', ' to ').replace('6+', '6 or more'),
                  <Num n={f.members + f.attendees} href={to({ list: 'visits', visits: f.visits })} />,
                  <Num n={f.members} href={to({ list: 'visits', visits: f.visits, kind: 'member' })} />,
                  <Num n={f.attendees} href={to({ list: 'visits', visits: f.visits, kind: 'attendee' })} />,
                ],
              }))}
            />
          )
        }
      >
        {visited === 0 ? (
          <p class="ana-none">No check-ins {lastMonths(scope.months)}.</p>
        ) : (
          <Columns
            label="Visit frequency"
            marks={d.frequency.map((f) => ({
              key: f.visits,
              label: f.visits === '1' ? '1 visit' : f.visits.replace('-', '–'),
              title: f.visits === '1' ? '1 check-in' : `${f.visits.replace('-', ' to ').replace('6+', '6 or more')} check-ins`,
              text: String(f.members + f.attendees),
              detail: people(f.members, f.attendees),
              parts: [{ hue: 'amber', value: f.attendees }, { hue: 'blue', value: f.members }],
              href: f.members + f.attendees ? to({ list: 'visits', visits: f.visits }) : null,
            }))}
          />
        )}
      </Card>
    </div>
  );
}
