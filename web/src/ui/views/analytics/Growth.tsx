import type { AnalyticsGrowthResponse } from '../../../lib/contracts';
import { fmtDate, fmtShort, plural } from '../../../lib/format';
import { can, type CurrentUser } from '../../../lib/session';
import { Empty } from '../../components/states';
import { Card, Columns, Figures, Num, Points } from './charts';
import { dates, listHref, shareText } from './lists';

/** A round top for the axis, at least `max` and even, so that its half is whole. */
function roundTop(max: number): number {
  const ten = 10 ** Math.floor(Math.log10(Math.max(1, max)));
  return Math.max(2, [1, 2, 3, 4, 6, 8, 10].map((k) => k * ten).find((v) => v >= max && v % 2 === 0) ?? 10 * ten);
}

/** Says which columns are not a whole month: the period starts and ends on its own day. */
function partMonths(months: AnalyticsGrowthResponse['months'], name: (day: string) => string): string {
  const [first, last] = [months[0]!, months.at(-1)!];
  const ends = new Date(Date.parse(last.to) + 864e5).toISOString().endsWith('-01T00:00:00.000Z');
  const parts = [
    !first.from.endsWith('-01') && `${name(first.from)} counts from ${fmtShort(first.from)}`,
    !ends && `${name(last.to)} counts up to ${fmtShort(last.to)}`,
  ].filter(Boolean);
  return parts.length ? `${parts.join(', ')}.` : '';
}

export function Growth({ d, me, search }: { d: AnalyticsGrowthResponse; me: CurrentUser; search: URLSearchParams }) {
  const { scope, months, neverCame: never } = d;
  if (!d.members)
    return (
      <Empty title="No members yet" action={<a class="btn" href="/members">Open Members</a>}>
        {can(me, 'edit_officers')
          ? 'Members come from the member sync. The Members page says whether it is connected, and Sync now there runs it.'
          : 'Members come from the member sync. The Members page says whether it is connected.'}
      </Empty>
    );
  const to = (params: Parameters<typeof listHref>[1]) => listHref(search, params);
  const span = (m: { from: string; to: string }) => dates(m.from, m.to);
  // Columns are calendar months. Over a year a month needs its year.
  const tick = (v: string) => `${fmtShort(v).split(' ')[0]}${months.length > 11 ? ` ’${v.slice(2, 4)}` : ''}`;
  const partial = partMonths(months, tick);
  // Everybody who joined before the period is one row in the table.
  const start = months[0]!;
  const inPeriod = months.reduce((s, m) => s + m.neverCame, 0);
  const earlier = { never: never.n - inPeriod - d.neverCameNoDate, joined: start.members - start.newMembers };
  const dayBefore = new Date(Date.parse(start.from) - 864e5).toISOString().slice(0, 10);
  return (
    <div class="ana-grid">
      <Card
        title="Members over time"
        note="Current members by join date, for each month of the period. Removed members are left out."
        aside={<a href={to({ list: 'members' })}>{plural(d.members - d.noJoinDate, 'member')}</a>}
        table={
          <Figures
            caption="Members over time"
            head={['Month', 'New', 'Members']}
            rows={[...months].reverse().map((m) => ({
              key: m.from,
              cells: [span(m), <Num n={m.newMembers} href={to({ list: 'joined', from: m.from, to: m.to })} />, <Num n={m.members} href={to({ list: 'members', to: m.to })} />],
            }))}
          />
        }
      >
        <p class="ana-sub">All members at the end of the month</p>
        <Points
          label="Members at the end of each month"
          height={132}
          max={roundTop(Math.max(...months.map((m) => m.members)))}
          format={String}
          series={[{ hue: 'blue' }]}
          points={months.map((m) => ({ key: m.from, label: tick(m.to), title: `By ${fmtDate(m.to)}`, detail: plural(m.members, 'member'), values: [m.members], href: m.members ? to({ list: 'members', to: m.to }) : null }))}
        />
        <p class="ana-sub">New members per month{partial && `. ${partial}`}</p>
        <Columns
          low
          label="New members per month"
          marks={months.map((m) => ({
            key: m.from,
            label: tick(m.from),
            title: span(m),
            text: String(m.newMembers),
            detail: plural(m.newMembers, 'new member'),
            parts: [{ hue: 'blue', value: m.newMembers }],
            href: m.newMembers ? to({ list: 'joined', from: m.from, to: m.to }) : null,
          }))}
        />
      </Card>

      <Card
        title="Members who never came"
        note={scope.firstCheckInOn ? `Of all current members. The columns are those who joined in the period, by month.${partial && ` ${partial}`}` : undefined}
        table={
          scope.firstCheckInOn &&
          never.n > 0 && (
            <Figures
              caption="Members who never came, by the month they joined"
              head={['Joined', 'Never came', 'New members']}
              rows={[
                ...[...months].reverse().map((m) => ({
                  key: m.from,
                  cells: [span(m), <Num n={m.neverCame} href={to({ list: 'never-came', from: m.from, to: m.to })} />, <Num n={m.newMembers} href={to({ list: 'joined', from: m.from, to: m.to })} />],
                })),
                { key: 'earlier', cells: [`Before ${fmtDate(start.from)}`, <Num n={earlier.never} href={to({ list: 'never-came', to: dayBefore })} />, <Num n={earlier.joined} href={to({ list: 'members', to: dayBefore })} />] },
                ...(d.neverCameNoDate ? [{ key: 'unknown', cells: ['Not known', <Num n={d.neverCameNoDate} href={to({ list: 'never-came', joined: 'unknown' })} />, d.noJoinDate] }] : []),
              ]}
            />
          )
        }
      >
        {!scope.firstCheckInOn ? (
          <p class="ana-none">Not known: there are no check-ins yet.</p>
        ) : (
          <>
            <p class="ana-figure">
              <Num n={never.n} href={to({ list: 'never-came' })} text={shareText(never)} />
              <span>{never.rate !== null ? `${never.n} of ${plural(never.of, 'member')}` : 'members'}</span>
            </p>
            {inPeriod > 0 ? (
              <Columns
                low
                label="Members who never came, by the month they joined"
                marks={months.map((m) => ({
                  key: m.from,
                  label: tick(m.from),
                  title: `Joined ${span(m)}`,
                  text: String(m.neverCame),
                  detail: `${m.neverCame} of ${plural(m.newMembers, 'new member')} never came`,
                  parts: [{ hue: 'violet', value: m.neverCame }],
                  href: m.neverCame ? to({ list: 'never-came', from: m.from, to: m.to }) : null,
                }))}
              />
            ) : (
              never.n > 0 && <p class="tidy-note">None of them joined in the period.</p>
            )}
          </>
        )}
      </Card>
    </div>
  );
}
