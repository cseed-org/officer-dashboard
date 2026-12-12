/* Made-up people, requests and settings. Today's pages were captured with this same data, so both sides match.
   Every address is on example.org. The date everywhere is Wednesday, Dec 9, 2026. */
window.DATA = {
  now: '2026-12-09',
  me: 'Jordan Lee',
  teams: [['Build', 3, []], ['Coordination', 2, ['Invite and add officers', 'Edit officers', 'Deactivate accounts', 'Organization settings', 'Approve purchases', 'Manage Launchpad', 'Audit log and tokens', 'Approve sign-in changes']], ['Design', 2, ['Handles design requests']], ['Events', 4, []], ['Operations', 5, ['Approve purchases']]],
  /* name, title, teams, since, sign-in state, last sign-in, pronouns */
  officers: [
    ['Ava Romero', 'BuildHer Lead', ['Build', 'Events'], 'Fall 2025', 'ok', '2 days ago', 'she/her'],
    ['Elena Vasquez', 'Outreach', ['Events'], 'Winter 2026', 'ok', 'yesterday', ''],
    ['Grace Lim', 'Secretary', ['Coordination'], 'Fall 2025', 'ok', '3 hours ago', 'she/her'],
    ['Jordan Lee', 'Executive Director', ['Coordination', 'Operations'], 'Fall 2024', 'ok', 'this minute', 'they/them'],
    ['Kai Nakamura', 'Workshops', ['Build'], 'Fall 2026', 'adding', 'never', ''],
    ['Lena Fischer', 'Designer', ['Design'], 'Fall 2026', 'ok', '5 days ago', ''],
    ['Marcus Chen', 'Treasurer', ['Operations'], 'Fall 2025', 'ok', '4 hours ago', 'he/him'],
    ['Noor Haddad', 'Event Lead', ['Events'], 'Fall 2026', 'none', 'never', ''],
    ['Omar Diallo', 'Partnerships', ['Operations'], 'Winter 2026', 'ok', 'last week', ''],
    ['Priya Shah', 'VP Events', ['Events'], 'Fall 2025', 'ok', '20 minutes ago', 'she/her'],
    ['Riley Park', 'Design Lead', ['Design'], 'Fall 2025', 'ok', 'yesterday', 'they/them'],
    ['Sam Rivera', 'President', ['Operations'], 'Fall 2024', 'ok', '1 hour ago', 'he/him', 'owner'],
    ['Theo Marsh', 'Build Lead', ['Build'], 'Winter 2026', 'removed', 'last month', ''],
    ['Tomas Novak', 'Web', ['Operations'], 'Fall 2026', 'ok', '6 days ago', ''],
  ],
  ex: [['Hana Kimura', 'VP Finance', ['Operations'], 'Fall 2023'], ['Leo Brandt', 'Build Lead', ['Build'], 'Winter 2024']],
  /* name, teams, sent, how, status, expires */
  invites: [['Mina Sato', ['Design'], 'Dec 8', 'Discord message', 'Pending', 'Dec 15'], ['Felix Adler', ['Events', 'Operations'], 'Dec 7', 'Copied link', 'Pending', 'Dec 14'], ['Ruth Bekele', ['Build'], 'Nov 24', 'Discord message', 'Expired', 'Dec 1']],
  /* name, organization, role, type, topics, club support, events done with us, last reached out [who, when, how, outcome], LinkedIn */
  contacts: [
    ['Amara Okafor', 'Independent', 'Brand designer', 'mentor', ['Storytelling', 'Creative coding'], 0, ['Portfolio Night'], ['Priya Shah', '2026-11-20', 'Email', 'Confirmed'], 1],
    ['Anton Weiss', 'Ridgeline Ventures', 'Partner', 'speaker', ['Fundraising', 'Pitching'], 0, ['Fall Kickoff', 'Founder Stories'], ['Sam Rivera', '2026-12-02', 'LinkedIn', 'Interested'], 1],
    ['Bea Lindqvist', 'Harbor Robotics', 'Hardware lead', 'both', ['Hardware', 'Prototyping'], 0, ['Build Day'], ['Theo Marsh', '2026-10-14', 'Email', 'Awaiting reply'], 1],
    ['Carlos Mendez', 'Student Activities', 'Adviser', 'mentor', ['Event planning'], 1, ['Fall Kickoff'], ['Grace Lim', '2026-12-04', 'In person', 'Confirmed'], 0],
    ['Dana Whitlock', 'Whitlock Legal', 'Founder', 'speaker', ['Company formation'], 0, [], ['Omar Diallo', '2026-11-28', 'Email', 'Follow up'], 1],
    ['Ines Duarte', 'Tidepool Health', 'Product lead', 'speaker', ['User research', 'Product engineering'], 0, ['Founder Stories'], ['Priya Shah', '2026-12-07', 'Email', 'Confirmed'], 1],
    ['Jordan Ellis', 'Campus Makerspace', 'Manager', 'mentor', ['Prototyping', 'Hardware'], 1, ['Build Day', 'Hack Night'], null, 0],
    ['Maya Chen', 'Northline Software', 'Staff engineer', 'both', ['Product engineering', 'Accessibility'], 0, ['Hack Night'], ['Ava Romero', '2026-11-11', 'Discord', 'Interested'], 1],
    ['Nadia Farouk', 'Alder Bank', 'Community manager', 'mentor', ['Finance basics'], 1, [], ['Marcus Chen', '2026-11-30', 'Phone', 'Confirmed'], 0],
    ['Oskar Lund', 'Fieldnotes Studio', 'Photographer', 'speaker', ['Photography'], 0, [], null, 0],
    ['Petra Novotna', 'Lantern Labs', 'Founder', 'speaker', ['Pitching', 'Storytelling'], 0, ['Pitch Practice'], ['Elena Vasquez', '2026-11-05', 'LinkedIn', 'Declined'], 1],
    ['Yusuf Demir', 'Open Orchard', 'Engineer', 'both', ['Climate', 'Data'], 0, [], ['Kai Nakamura', '2026-12-08', 'Email', 'Awaiting reply'], 1],
  ],
  /* id, title, type, sizes, due, high, stage, event, program, from, designer, comments, files */
  design: [
    ['d1', 'Winter Social poster', 'poster', 'A3 print PDF', '2026-12-11', 1, 'in-progress', 'Winter Social', '', 'Priya Shah', 'Riley Park', 4, 2],
    ['d2', 'Winter Social stories', 'social', '1080 × 1920 PNG, set of 3', '2026-12-14', 0, 'accepted', 'Winter Social', '', 'Priya Shah', 'Riley Park', 1, 0],
    ['d3', 'Pitch Practice slides', 'slides', '16:9 PPTX', '2027-01-08', 0, 'new', 'Pitch Practice Night', '', 'Elena Vasquez', '', 0, 1],
    ['d4', 'Demo day banner', 'poster', '24 × 72 in PDF', '2026-12-08', 1, 'in-review', '', 'Launchpad', 'Ava Romero', 'Lena Fischer', 6, 3],
    ['d5', 'Member welcome card', 'other', '4 × 6 in PDF', '2026-12-18', 0, 'accepted', '', 'Membership', 'Grace Lim', 'Lena Fischer', 0, 1],
    ['d6', 'Mentor coffee social', 'social', '1080 × 1350 PNG', '2026-12-16', 0, 'in-progress', '', 'Mentorship', 'Jordan Lee', 'Lena Fischer', 2, 1],
    ['d7', 'Officer hoodie', 'merch', 'Vector, 2 colors', '', 0, 'new', '', 'Officer team', 'Sam Rivera', '', 3, 2],
    ['d8', 'Sponsor one-pager', 'slides', 'Letter PDF', '2026-12-15', 0, 'in-review', '', 'Partnerships', 'Jordan Lee', 'Riley Park', 2, 2],
    ['d9', 'Fall Kickoff recap', 'video', '1:1 MP4, 30 seconds', '2026-11-04', 0, 'delivered', 'Fall Kickoff', '', 'Priya Shah', 'Riley Park', 5, 4],
    ['d10', 'Hack Night poster', 'poster', 'A3 print PDF', '2026-11-06', 0, 'delivered', 'Hack Night', '', 'Ava Romero', 'Lena Fischer', 2, 2],
    ['d11', 'Build Day stickers', 'merch', '3 in vector', '2026-10-20', 0, 'delivered', 'Build Day', '', 'Theo Marsh', 'Riley Park', 1, 2],
  ],
  /* name, starts, team, host, status, design status, request */
  events: [['Winter Social', '2026-12-18T18:00:00-08:00', 'Events', 'Priya Shah', 'published', 'requested', 'd1'], ['Officer retreat', '2027-01-09T10:00:00-08:00', 'Coordination', 'Grace Lim', 'draft', 'not-needed', ''], ['Pitch Practice Night', '2027-01-13T17:30:00-08:00', 'Events', 'Elena Vasquez', 'published', 'requested', 'd3'], ['Resume workshop', '2027-01-19T17:00:00-08:00', 'Operations', 'Omar Diallo', 'draft', 'needs-design', '']],
  past: { 'Fall Kickoff': '2026-09-18', 'Build Day': '2026-10-24', 'Hack Night': '2026-11-13', 'Portfolio Night': '2026-11-18', 'Founder Stories': '2026-11-19', 'Pitch Practice': '2026-10-29' },
  agents: [['Claude Code', 'Nov 12', '2 hours ago', 'Jordan Lee', 'mcp'], ['Cursor', 'Oct 30', '3 weeks ago', 'Jordan Lee', 'mcp'], ['Claude Code', 'Dec 1', 'yesterday', 'Marcus Chen', 'mcp']],
  tokens: [['Weekly check-in bot', ['ingest:buildspace'], 'today', 'Mar 4, 2027'], ['Luma reader', ['ingest:luma'], '20 minutes ago', 'Dec 28, 2026'], ['Calendar agent', ['calendar:read', 'calendar:write'], 'Nov 30', 'Never']],
  audit: [['Grace Lim', 'invited Mina Sato', 'invite.created', '10:12 AM', 'Today'], ['Marcus Chen', 'approved Winter social catering', 'request.approved', '9:48 AM', 'Today'], ['Luma reader', 'updated the guest list for Winter Social', 'event.synced', '9:30 AM', 'Today'], ['Jordan Lee', 'changed the backup schedule', 'backup.settings', '8:05 AM', 'Today'], ['Priya Shah', 'published Winter Social', 'event.published', '6:40 PM', 'Yesterday'], ['Riley Park', 'moved Demo day banner to Review', 'design.moved', '4:22 PM', 'Yesterday'], ['Sam Rivera', 'gave Operations Approve purchases', 'team.permission', '1:15 PM', 'Yesterday'], ['Jordan Lee', 'renamed Outreach to Events', 'team.renamed', '11:02 AM', 'Yesterday'], ['Theo Marsh', 'logged outreach to Bea Lindqvist', 'contact.outreach', '3:37 PM', 'Monday, Dec 7'], ['Grace Lim', 'changed Club links', 'club.links', '2:10 PM', 'Monday, Dec 7']],
};
