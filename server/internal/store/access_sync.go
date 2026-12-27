package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// The Cloudflare Access sync's tables. The rules live in internal/accesssync; these are only
// its reads and writes.

// AccessPerson is an account with an access email.
type AccessPerson struct {
	UserID, Name, Email string
	Active, IsOwner     bool
	// FromExpiredInvite: the account was added over an expired invite and kept the email
	// typed on that invite (user.created recorded accessEmailFrom).
	FromExpiredInvite bool
}

// AccessInvite is a not-yet-accepted invite with an access email (expired ones included), or
// someone waiting in an open group invite.
type AccessInvite struct {
	GroupID, PersonID                string // the group invite and who they are in it; then InviteID is empty
	InviteID, Name, Email, InvitedBy string
	InvitedByName                    *string
	ExpiresAt                        *int64
	CreatedAt                        int64
}

// AccessMember is an access_sync_members row: an email the dashboard put in its group.
type AccessMember struct {
	Email   string
	State   string // adding | added | removing | missing
	AddedAt *int64
	// Source is where the email came from when the dashboard added it: "account" or "invite";
	// nil for rows from before it was recorded (treated as an account's).
	Source *string
	// TakenOverAt and TakenOverBy (a user id) are set when an owner took over an email that was
	// already in the group with no record (migration 0042); nil otherwise.
	TakenOverAt *int64
	TakenOverBy *string
	// Group is the person of a group invite the email was last added for, and GroupApproved whether
	// someone approved that; nil for any other email.
	Group         *GroupRef
	GroupApproved bool
}

// GroupRef is someone in a group invite by ids alone: the audit log never has their name or email.
type GroupRef struct {
	GroupID  string `json:"groupId"`
	PersonID string `json:"personId"`
}

func groupRef(groupID, personID *string) *GroupRef {
	if groupID == nil {
		return nil
	}
	r := &GroupRef{GroupID: *groupID}
	if personID != nil {
		r.PersonID = *personID
	}
	return r
}

func (r *GroupRef) ids() (groupID, personID *string) {
	if r == nil {
		return nil, nil
	}
	return &r.GroupID, &r.PersonID
}

// AccessRevocation is a session revoke still to send.
type AccessRevocation struct {
	Email         string
	Attempts      int
	NextAttemptAt int64
	LastError     *string
	Group         *GroupRef // of a group invite's person, who may be deleted by now
}

// AccessSyncState is the single access_sync_state row.
type AccessSyncState struct {
	Generation          int64
	Paused              bool
	PausedReason        *string
	GroupID             *string // the group the sync started on (the switch-on preview was approved)
	GroupName           *string
	GroupFingerprint    *string
	PendingFingerprint  *string
	DriftAt             *int64
	LastSuccessAt       *int64
	LastError           *string
	Failures            int
	FailingSince        *int64
	HeldPlan            *string
	HeldReason          *string
	HeldAt              *int64
	ApprovedFingerprint *string
}

// AccessSnapshot is everything the planner reads from the database, from one read transaction.
type AccessSnapshot struct {
	People  []AccessPerson
	Invites []AccessInvite
	// FormerOwnerEmails are every sign-in email today's owners have had (owner_access_emails,
	// kept by triggers whatever made the change): the sync keeps those too.
	FormerOwnerEmails         []string
	Members                   []AccessMember
	ActiveUsers, ActiveOwners int
	// RecentRemovals is how many account emails the sync removed since the time AccessSnapshot was given.
	RecentRemovals int
	// RecentGroupAdds is how many emails of group invites it added since then without an approval.
	RecentGroupAdds int
	// QueuedRevocations is how many session endings are still queued.
	QueuedRevocations int
	State             AccessSyncState
}

const accessStateCols = `generation,paused,paused_reason,group_id,group_name,group_fingerprint,pending_fingerprint,drift_at,last_success_at,last_error,failures,failing_since,held_plan,held_reason,held_at,approved_fingerprint`

func scanAccessState(s interface{ Scan(...any) error }) (AccessSyncState, error) {
	var st AccessSyncState
	err := s.Scan(&st.Generation, &st.Paused, &st.PausedReason, &st.GroupID, &st.GroupName, &st.GroupFingerprint, &st.PendingFingerprint, &st.DriftAt,
		&st.LastSuccessAt, &st.LastError, &st.Failures, &st.FailingSince, &st.HeldPlan, &st.HeldReason, &st.HeldAt, &st.ApprovedFingerprint)
	return st, err
}

// AccessSyncState reads the state row (0040 inserts it).
func (q *Queries) AccessSyncState(ctx context.Context) (AccessSyncState, error) {
	st, err := scanAccessState(q.q.QueryRowContext(ctx, `SELECT `+accessStateCols+` FROM access_sync_state WHERE id=1`))
	return st, notFound(err)
}

// accessPeopleSQL reads every account with an access email. The expired-invite check filters
// on entity_type so it uses audit_entity_idx instead of scanning the audit log (F-9).
const accessPeopleSQL = `SELECT u.id, u.name, u.access_email, u.active, u.is_owner,
 EXISTS(SELECT 1 FROM audit_log a WHERE a.entity_type='user' AND a.entity_id=u.id AND a.action='user.created'
  AND json_extract(a.after_json,'$.accessEmailFrom')='expired invite' AND json_extract(a.after_json,'$.accessEmail')=u.access_email)
 FROM users u WHERE u.access_email IS NOT NULL ORDER BY u.rowid`

// AccessSnapshot reads the people, invites, members, counts and state the planner needs;
// since bounds RecentRemovals and RecentGroupAdds. Run it inside ReadTx so every part comes from the same snapshot.
func (q *Queries) AccessSnapshot(ctx context.Context, since int64) (*AccessSnapshot, error) {
	out := &AccessSnapshot{People: []AccessPerson{}, Invites: []AccessInvite{}, Members: []AccessMember{}}
	if err := iter(q.q.QueryContext(ctx, accessPeopleSQL)).each(func(rows *sql.Rows) error {
		var p AccessPerson
		err := rows.Scan(&p.UserID, &p.Name, &p.Email, &p.Active, &p.IsOwner, &p.FromExpiredInvite)
		out.People = append(out.People, p)
		return err
	}); err != nil {
		return nil, err
	}
	if err := iter(q.q.QueryContext(ctx, `SELECT i.id, i.name, i.access_email, i.invited_by, u.name, i.expires_at, i.created_at FROM invites i LEFT JOIN users u ON u.id=i.invited_by
 WHERE i.accepted_at IS NULL AND i.access_email IS NOT NULL ORDER BY i.created_at, i.id`)).each(func(rows *sql.Rows) error {
		var i AccessInvite
		var exp *Ms
		var created Ms
		if err := rows.Scan(&i.InviteID, &i.Name, &i.Email, &i.InvitedBy, &i.InvitedByName, &exp, &created); err != nil {
			return err
		}
		i.ExpiresAt, i.CreatedAt = msPtr(exp), int64(created)
		out.Invites = append(out.Invites, i)
		return nil
	}); err != nil {
		return nil, err
	}
	waiting, err := q.accessGroupPeople(ctx)
	if err != nil {
		return nil, err
	}
	out.Invites = append(out.Invites, waiting...)
	if out.Members, err = q.AccessMembers(ctx); err != nil {
		return nil, err
	}
	// Every address today's owners have had, however it changed (triggers of migration 0046
	// record it), so a capture or a flag switch never lets the sync remove one.
	if err := iter(q.q.QueryContext(ctx, `SELECT DISTINCT e.email FROM owner_access_emails e JOIN users u ON u.id=e.user_id
 WHERE u.is_owner=1 ORDER BY 1`)).each(func(rows *sql.Rows) error {
		var email string
		err := rows.Scan(&email)
		out.FormerOwnerEmails = append(out.FormerOwnerEmails, email)
		return err
	}); err != nil {
		return nil, err
	}
	if err := q.q.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(is_owner),0) FROM users WHERE active=1`).Scan(&out.ActiveUsers, &out.ActiveOwners); err != nil {
		return nil, err
	}
	if err := q.q.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE action='access.removed' AND json_extract(after_json,'$.account')=1),
 count(*) FILTER (WHERE action='access.added' AND json_extract(after_json,'$.groupId') IS NOT NULL AND json_extract(after_json,'$.approved') IS NULL)
 FROM audit_log WHERE entity_type='access_sync' AND action IN ('access.removed','access.added') AND created_at>?`, since).Scan(&out.RecentRemovals, &out.RecentGroupAdds); err != nil {
		return nil, err
	}
	if err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM access_sync_revocations`).Scan(&out.QueuedRevocations); err != nil {
		return nil, err
	}
	if out.State, err = q.AccessSyncState(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

// AccessMembers lists every email the dashboard recorded as its own.
func (q *Queries) AccessMembers(ctx context.Context) ([]AccessMember, error) {
	out := []AccessMember{}
	err := iter(q.q.QueryContext(ctx, `SELECT email,state,added_at,source,taken_over_at,taken_over_by,invite_group_id,invite_person_id,group_approved FROM access_sync_members ORDER BY email`)).each(func(rows *sql.Rows) error {
		var m AccessMember
		var group, person *string
		err := rows.Scan(&m.Email, &m.State, &m.AddedAt, &m.Source, &m.TakenOverAt, &m.TakenOverBy, &group, &person, &m.GroupApproved)
		m.Group = groupRef(group, person)
		out = append(out, m)
		return err
	})
	return out, err
}

// SetAccessMember records an email's state. addedAt and source are kept when nil.
func (q *Queries) SetAccessMember(ctx context.Context, email, state string, addedAt *int64, note, source *string, now int64) error {
	return q.Exec(ctx, `INSERT INTO access_sync_members(email,state,added_at,changed_at,note,source) VALUES(?,?,?,?,?,?)
 ON CONFLICT(email) DO UPDATE SET state=excluded.state, added_at=coalesce(excluded.added_at, access_sync_members.added_at), changed_at=excluded.changed_at, note=excluded.note,
 source=coalesce(excluded.source, access_sync_members.source)`,
		email, state, addedAt, now, note, source)
}

// SetAccessMemberSource records where a recorded email now comes from (an accepted invite's
// email becomes an account's). It does nothing when the email isn't recorded.
func (q *Queries) SetAccessMemberSource(ctx context.Context, email, source string) error {
	return q.Exec(ctx, `UPDATE access_sync_members SET source=? WHERE email=?`, source, email)
}

// SetAccessMemberGroup records whom of a group invite an email is added for (nil: nobody), and
// whether someone approved that.
func (q *Queries) SetAccessMemberGroup(ctx context.Context, email string, ref *GroupRef, approved bool) error {
	group, person := ref.ids()
	return q.Exec(ctx, `UPDATE access_sync_members SET invite_group_id=?, invite_person_id=?, group_approved=? WHERE email=?`, group, person, approved, email)
}

// GroupRefs finds the emails of people in group invites: who waits, and whom the sync still has.
func (q *Queries) GroupRefs(ctx context.Context) (map[string]*GroupRef, error) {
	out := map[string]*GroupRef{}
	err := iter(q.q.QueryContext(ctx, `SELECT email, invite_group_id, invite_person_id FROM access_sync_members WHERE invite_group_id IS NOT NULL
 UNION ALL SELECT email, group_id, id FROM invite_group_people WHERE joined_at IS NULL`)).each(func(rows *sql.Rows) error {
		var email string
		var group, person *string
		err := rows.Scan(&email, &group, &person)
		out[email] = groupRef(group, person)
		return err
	})
	return out, err
}

// TakeOverAccessMember records an email an owner took over as the dashboard's own: added, from an
// account (so its removal counts toward the hold), with no known add time, and who took it over
// and when. Only an email with no row, or one marked removed by hand, can be taken over; it
// reports false when the email is already the dashboard's (adding, added or removing).
func (q *Queries) TakeOverAccessMember(ctx context.Context, email, by string, now int64) (bool, error) {
	res, err := q.q.ExecContext(ctx, `INSERT INTO access_sync_members(email,state,added_at,changed_at,note,source,taken_over_at,taken_over_by) VALUES(?,'added',NULL,?,NULL,'account',?,?)
 ON CONFLICT(email) DO UPDATE SET state='added', added_at=NULL, changed_at=excluded.changed_at, note=NULL, source='account', taken_over_at=excluded.taken_over_at, taken_over_by=excluded.taken_over_by
 WHERE access_sync_members.state='missing'`, email, now, now, by)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ReleaseAccessMember forgets a taken-over email while it is still only recorded ('added', with no
// add time: the dashboard hasn't added it itself since), so it is back to "not recorded by the
// dashboard". It reports false for any other row: not taken over, being removed, gone, or added
// by the dashboard since (review F-5).
func (q *Queries) ReleaseAccessMember(ctx context.Context, email string) (bool, error) {
	res, err := q.q.ExecContext(ctx, `DELETE FROM access_sync_members WHERE email=? AND state='added' AND taken_over_at IS NOT NULL AND added_at IS NULL`, email)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// AccessTakeOverRemoval is a taken-over email the sync has since removed from its group.
type AccessTakeOverRemoval struct {
	Email     string
	RemovedAt int64
}

// AccessTakenOverRemovals lists the taken-over emails the sync removed since a time, newest first,
// from their access.removed audit rows.
func (q *Queries) AccessTakenOverRemovals(ctx context.Context, since int64) ([]AccessTakeOverRemoval, error) {
	out := []AccessTakeOverRemoval{}
	err := iter(q.q.QueryContext(ctx, `SELECT entity_id, created_at FROM audit_log WHERE entity_type='access_sync' AND action='access.removed' AND created_at>?
 AND json_extract(after_json,'$.takenOver')=1 ORDER BY created_at DESC, rowid DESC`, since)).each(func(rows *sql.Rows) error {
		var r AccessTakeOverRemoval
		var at Ms
		if err := rows.Scan(&r.Email, &at); err != nil {
			return err
		}
		r.RemovedAt = int64(at)
		out = append(out, r)
		return nil
	})
	return out, err
}

// DeleteAccessMember forgets an email (it left the group, or was never there).
func (q *Queries) DeleteAccessMember(ctx context.Context, email string) error {
	return q.Exec(ctx, `DELETE FROM access_sync_members WHERE email=?`, email)
}

// DeleteMissingAccessMember forgets an email marked removed-by-hand, so the next pass may add
// it again ("Restore access"). It reports whether such a row existed.
func (q *Queries) DeleteMissingAccessMember(ctx context.Context, email string) (bool, error) {
	res, err := q.q.ExecContext(ctx, `DELETE FROM access_sync_members WHERE email=? AND state='missing'`, email)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// QueueAccessRevocation queues a session revoke for an email the dashboard removed.
func (q *Queries) QueueAccessRevocation(ctx context.Context, email string, now int64) error {
	return q.Exec(ctx, `INSERT INTO access_sync_revocations(email,queued_at) VALUES(?,?)
 ON CONFLICT(email) DO UPDATE SET queued_at=excluded.queued_at, attempts=0, next_attempt_at=0, last_error=NULL, invite_group_id=NULL, invite_person_id=NULL`, email, now)
}

// SetAccessRevocationGroup keeps whose email of a group invite a queued revoke is for.
func (q *Queries) SetAccessRevocationGroup(ctx context.Context, email string, ref *GroupRef) error {
	group, person := ref.ids()
	return q.Exec(ctx, `UPDATE access_sync_revocations SET invite_group_id=?, invite_person_id=? WHERE email=?`, group, person, email)
}

// AccessRevocations lists the queued revokes, oldest first.
func (q *Queries) AccessRevocations(ctx context.Context) ([]AccessRevocation, error) {
	out := []AccessRevocation{}
	err := iter(q.q.QueryContext(ctx, `SELECT email,attempts,next_attempt_at,last_error,invite_group_id,invite_person_id FROM access_sync_revocations ORDER BY queued_at, email`)).each(func(rows *sql.Rows) error {
		var r AccessRevocation
		var group, person *string
		err := rows.Scan(&r.Email, &r.Attempts, &r.NextAttemptAt, &r.LastError, &group, &person)
		r.Group = groupRef(group, person)
		out = append(out, r)
		return err
	})
	return out, err
}

// DeleteAccessRevocation drops a revoke that was sent, skipped or cancelled.
func (q *Queries) DeleteAccessRevocation(ctx context.Context, email string) error {
	return q.Exec(ctx, `DELETE FROM access_sync_revocations WHERE email=?`, email)
}

// AccessRevocationFailed records a failed attempt and when to try again. lastError carries
// no email or token: an HTTP status and a short reason only.
func (q *Queries) AccessRevocationFailed(ctx context.Context, email string, next int64, lastError string) error {
	return q.Exec(ctx, `UPDATE access_sync_revocations SET attempts=attempts+1, next_attempt_at=?, last_error=? WHERE email=?`, next, lastError, email)
}

// AccessStatePatch sets the given state columns; a nil field is left alone and a Clear
// field is set to NULL.
type AccessStatePatch struct {
	Paused                                                    *bool
	PausedReason, GroupID, GroupName                          Opt[string]
	GroupFingerprint, PendingFingerprint, LastError, HeldPlan Opt[string]
	HeldReason, ApprovedFingerprint                           Opt[string]
	DriftAt, LastSuccessAt, FailingSince, HeldAt              Opt[int64]
	Failures                                                  *int
}

// PatchAccessSyncState applies a patch to the state row.
func (q *Queries) PatchAccessSyncState(ctx context.Context, p AccessStatePatch) error {
	sets, args := []string{}, []any{}
	add := func(col string, set bool, v any) {
		if set {
			sets = append(sets, col+"=?")
			args = append(args, v)
		}
	}
	if p.Paused != nil {
		sets = append(sets, "paused=?")
		args = append(args, *p.Paused)
	}
	if p.Failures != nil {
		sets = append(sets, "failures=?")
		args = append(args, *p.Failures)
	}
	add("paused_reason", p.PausedReason.Set, p.PausedReason.val())
	add("group_id", p.GroupID.Set, p.GroupID.val())
	add("group_name", p.GroupName.Set, p.GroupName.val())
	add("group_fingerprint", p.GroupFingerprint.Set, p.GroupFingerprint.val())
	add("pending_fingerprint", p.PendingFingerprint.Set, p.PendingFingerprint.val())
	add("last_error", p.LastError.Set, p.LastError.val())
	add("held_plan", p.HeldPlan.Set, p.HeldPlan.val())
	add("held_reason", p.HeldReason.Set, p.HeldReason.val())
	add("approved_fingerprint", p.ApprovedFingerprint.Set, p.ApprovedFingerprint.val())
	add("drift_at", p.DriftAt.Set, p.DriftAt.val())
	add("last_success_at", p.LastSuccessAt.Set, p.LastSuccessAt.val())
	add("failing_since", p.FailingSince.Set, p.FailingSince.val())
	add("held_at", p.HeldAt.Set, p.HeldAt.val())
	if len(sets) == 0 {
		return nil
	}
	res, err := q.q.ExecContext(ctx, `UPDATE access_sync_state SET `+strings.Join(sets, ",")+` WHERE id=1`, args...)
	return oneRow(res, err)
}

// Set and Clear build patch values.
func Set[T any](v T) Opt[T] { return Opt[T]{V: v, Set: true} }
func Clear[T any]() Opt[T]  { return Opt[T]{Set: true, Null: true} }

// AccessSyncGeneration is the roster change counter.
func (q *Queries) AccessSyncGeneration(ctx context.Context) (int64, error) {
	var g int64
	err := q.q.QueryRowContext(ctx, `SELECT generation FROM access_sync_state WHERE id=1`).Scan(&g)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return g, err
}

// AccessInviteGrant is a pending invite whose email the dashboard put in its group.
type AccessInviteGrant struct {
	InviteID, Name, Email string
	GroupID               string // set for someone waiting in a group invite; InviteID is their entry in it
	InvitedByName         *string
	ExpiresAt             *int64
	FirstSentAt           int64 // the earliest of the invite's created and reissued audit entries
	Reissues              int
}

// AccessInviteGrants lists every not-yet-accepted invite, and everyone waiting in a group invite,
// whose email the dashboard recorded as added (or adding) to its group, with when it was first
// sent and how often it was reissued.
func (q *Queries) AccessInviteGrants(ctx context.Context) ([]AccessInviteGrant, error) {
	out := []AccessInviteGrant{}
	err := iter(q.q.QueryContext(ctx, `SELECT i.id, i.name, i.access_email, u.name, i.expires_at, i.created_at,
 (SELECT min(a.created_at) FROM audit_log a WHERE a.entity_type='invite' AND a.entity_id=i.id AND a.action IN ('invite.created','invite.reissued')),
 (SELECT count(*) FROM audit_log a WHERE a.entity_type='invite' AND a.entity_id=i.id AND a.action='invite.reissued')
 FROM invites i JOIN access_sync_members m ON m.email=i.access_email AND m.state IN ('added','adding')
 LEFT JOIN users u ON u.id=i.invited_by
 WHERE i.accepted_at IS NULL ORDER BY i.created_at, i.id`)).each(func(rows *sql.Rows) error {
		var g AccessInviteGrant
		var exp, first *Ms
		var created Ms
		if err := rows.Scan(&g.InviteID, &g.Name, &g.Email, &g.InvitedByName, &exp, &created, &first, &g.Reissues); err != nil {
			return err
		}
		g.ExpiresAt, g.FirstSentAt = msPtr(exp), int64(created)
		if first != nil && int64(*first) < g.FirstSentAt {
			g.FirstSentAt = int64(*first)
		}
		out = append(out, g)
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = iter(q.q.QueryContext(ctx, `SELECT p.id, p.group_id, p.name, p.email, u.name, g.expires_at, p.created_at
 FROM invite_group_people p JOIN invite_groups g ON g.id=p.group_id JOIN access_sync_members m ON m.email=p.email AND m.state IN ('added','adding')
 LEFT JOIN users u ON u.id=g.created_by WHERE p.joined_at IS NULL ORDER BY p.created_at, p.id`)).each(func(rows *sql.Rows) error {
		var g AccessInviteGrant
		err := rows.Scan(&g.InviteID, &g.GroupID, &g.Name, &g.Email, &g.InvitedByName, &g.ExpiresAt, &g.FirstSentAt)
		out = append(out, g)
		return err
	})
	return out, err
}

// ResetAccessMembers forgets every recorded email and queued revoke: the sync was started
// for a different group, so the old records say nothing about the new one.
func (q *Queries) ResetAccessMembers(ctx context.Context) error {
	if _, err := q.q.ExecContext(ctx, `DELETE FROM access_sync_members`); err != nil {
		return err
	}
	_, err := q.q.ExecContext(ctx, `DELETE FROM access_sync_revocations`)
	return err
}

// AccessEmailConflict is an active account with an address that could not become, or does
// not match, its sign-in email (audit action access_email.conflict).
type AccessEmailConflict struct {
	UserID, Email string
	// HeldBy is "user", "invite" or "group", and HeldByName that account's or invite's name, when
	// someone else already has Email. Both are empty when the person signed in to Cloudflare
	// with an address that is neither their school nor their personal email.
	HeldBy, HeldByName string
	// Source is "cloudflare_access" (Email is what they signed in with) or "migration"
	// (Email is their school email, which migration 0046 could not use).
	Source string
}

// settledSQL is the newest audit entry that changed person u's emails or the
// personal-email choice: an administrator's edit or a capture. A conflict older than it has
// been dealt with. A person's own profile edit never settles one: it cannot change their
// sign-in address.
const settledSQL = `coalesce((SELECT max(s.rowid) FROM audit_log s WHERE s.entity_type='user' AND s.entity_id=u.id AND (
 s.action='access_email.captured' OR (s.action='user.updated' AND (
  json_extract(s.before_json,'$.schoolEmail') IS NOT json_extract(s.after_json,'$.schoolEmail')
  OR json_extract(s.before_json,'$.personalEmail') IS NOT json_extract(s.after_json,'$.personalEmail')
  OR json_extract(s.before_json,'$.usePersonalEmail') IS NOT json_extract(s.after_json,'$.usePersonalEmail'))))), 0)`

// AccessEmailConflictReported reports whether that conflict is already in the audit log and
// not yet dealt with.
func (q *Queries) AccessEmailConflictReported(ctx context.Context, userID, email string) (bool, error) {
	return q.exists(ctx, `users u JOIN audit_log a ON a.entity_type='user' AND a.entity_id=u.id AND a.action='access_email.conflict'
 WHERE u.id=? AND json_extract(a.after_json,'$.accessEmail')=? AND a.rowid > `+settledSQL, userID, email)
}

// AccessEmailConflicts lists the latest open conflict of each active account: one newer than
// any change to the person's emails, for an address that is not their sign-in email. People
// without a sign-in email and people who have one are both listed.
func (q *Queries) AccessEmailConflicts(ctx context.Context) ([]AccessEmailConflict, error) {
	out := []AccessEmailConflict{}
	err := iter(q.q.QueryContext(ctx, `SELECT u.id, coalesce(json_extract(a.after_json,'$.accessEmail'),''), coalesce(json_extract(a.after_json,'$.heldBy'),''),
 coalesce(json_extract(a.after_json,'$.heldByName'),''), coalesce(json_extract(a.after_json,'$.source'),'cloudflare_access')
 FROM users u JOIN audit_log a ON a.entity_type='user' AND a.entity_id=u.id AND a.action='access_email.conflict'
 WHERE u.active=1
 AND a.rowid=(SELECT max(b.rowid) FROM audit_log b WHERE b.entity_type='user' AND b.entity_id=u.id AND b.action='access_email.conflict')
 AND a.rowid > `+settledSQL+`
 AND json_extract(a.after_json,'$.accessEmail') IS NOT u.access_email
 ORDER BY u.rowid`)).each(func(rows *sql.Rows) error {
		var c AccessEmailConflict
		err := rows.Scan(&c.UserID, &c.Email, &c.HeldBy, &c.HeldByName, &c.Source)
		out = append(out, c)
		return err
	})
	return out, err
}
