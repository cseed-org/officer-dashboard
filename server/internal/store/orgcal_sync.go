package store

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
)

type OrgGoogleAccount struct {
	Subject, Email, SealedRefresh, SealedAccess string
	ExpiresAt                                   int64
	ConnectedBy                                 *string
	ClientID                                    *string // the OAuth client that issued the grant
}

func (q *Queries) OrgGoogleAccount(ctx context.Context) (*OrgGoogleAccount, error) {
	var a OrgGoogleAccount
	err := q.q.QueryRowContext(ctx, `SELECT subject,email,sealed_refresh,sealed_access,expires_at,connected_by,oauth_client_id FROM org_google_account WHERE id=1 AND sealed_refresh<>''`).Scan(&a.Subject, &a.Email, &a.SealedRefresh, &a.SealedAccess, &a.ExpiresAt, &a.ConnectedBy, &a.ClientID)
	return &a, notFound(err)
}
func (q *Queries) SaveOrgGoogleAccount(ctx context.Context, a OrgGoogleAccount) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO org_google_account(id,subject,email,sealed_refresh,sealed_access,expires_at,connected_by,oauth_client_id) VALUES(1,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET subject=excluded.subject,email=excluded.email,sealed_refresh=excluded.sealed_refresh,sealed_access=excluded.sealed_access,expires_at=excluded.expires_at,connected_by=excluded.connected_by,oauth_client_id=excluded.oauth_client_id`, a.Subject, a.Email, a.SealedRefresh, a.SealedAccess, a.ExpiresAt, a.ConnectedBy, a.ClientID)
	return err
}

// OrgGoogleSubject is Google's id of the account connected last, also after a disconnect ("": none).
func (q *Queries) OrgGoogleSubject(ctx context.Context) (string, error) {
	var subject string
	err := q.q.QueryRowContext(ctx, `SELECT coalesce(max(subject),'') FROM org_google_account`).Scan(&subject)
	return subject, err
}

// DisconnectOrgGoogle forgets the account except its id: connecting it again finds its calendars.
func (q *Queries) DisconnectOrgGoogle(ctx context.Context) error {
	_, err := q.q.ExecContext(ctx, `UPDATE org_google_account SET email='',sealed_refresh='',sealed_access='',expires_at=0,connected_by=NULL,oauth_client_id=NULL; DELETE FROM org_cal_channels; DELETE FROM org_cal_old_channels;`)
	return err
}
func (q *Queries) ResetOrgGoogle(ctx context.Context) error {
	if err := q.Exec(ctx, `UPDATE officer_calendars SET next_attempt_at=0`); err != nil {
		return err
	}
	_, err := q.q.ExecContext(ctx, `UPDATE org_calendars SET google_calendar_id=NULL; DELETE FROM org_cal_sync_state; DELETE FROM org_cal_overrides; UPDATE org_cal_events SET google_event_id=NULL,google_etag=NULL,google_calendar_key=NULL,pushed_hash=NULL,invite_hash=NULL WHERE origin='dashboard'; UPDATE org_cal_events SET deleted_at=coalesce(deleted_at,CAST(unixepoch('subsec')*1000 AS INTEGER)) WHERE origin='inbound'; DELETE FROM org_cal_channels; DELETE FROM org_cal_old_channels; UPDATE org_cal_inbox_state SET sync_token=NULL; INSERT INTO org_cal_outbox(event_id,revision) SELECT id,revision FROM org_cal_events WHERE deleted_at IS NULL AND origin='dashboard' ON CONFLICT(event_id) DO UPDATE SET revision=excluded.revision,attempts=0,next_attempt_at=0,last_error=NULL;`)
	return err
}

// ResetOrgCalendar forgets the deleted Google calendar id and queues its meetings: the next pass
// creates both again. Nothing happens when key has another calendar by now.
func (q *Queries) ResetOrgCalendar(ctx context.Context, key, id string, now int64) error {
	res, err := q.q.ExecContext(ctx, `UPDATE org_calendars SET google_calendar_id=NULL WHERE key=? AND google_calendar_id=?`, key, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := q.ClearOrgOverrides(ctx, key); err != nil {
		return err
	}
	if err := q.RetireOrgChannel(ctx, key, now); err != nil {
		return err
	}
	const here = ` WHERE origin='dashboard' AND coalesce(google_calendar_key,calendar_key)=?`
	if err := q.Exec(ctx, `INSERT INTO org_cal_outbox(event_id,revision) SELECT id,revision FROM org_cal_events`+here+` AND deleted_at IS NULL ON CONFLICT(event_id) DO UPDATE SET revision=excluded.revision,attempts=0,next_attempt_at=0,last_error=NULL`, key); err != nil {
		return err
	}
	if err := q.Exec(ctx, `UPDATE org_cal_events SET google_event_id=NULL,google_etag=NULL,google_calendar_key=NULL,pushed_hash=NULL,invite_hash=NULL`+here, key); err != nil {
		return err
	}
	return q.Exec(ctx, `DELETE FROM org_cal_sync_state WHERE calendar_key=?`, key)
}

type OrgRemoteOverride struct{ ID, MasterID, OriginalStart, Payload string }

func (q *Queries) ClearOrgOverrides(ctx context.Context, key string) error {
	// An imported series' overrides come from the org account's own calendar, not this one.
	_, err := q.q.ExecContext(ctx, `DELETE FROM org_cal_overrides WHERE calendar_key=? AND master_google_id NOT IN (SELECT inbound_google_id FROM org_cal_events WHERE inbound_google_id IS NOT NULL)`, key)
	return err
}
func (q *Queries) SaveOrgOverride(ctx context.Context, key string, o OrgRemoteOverride) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO org_cal_overrides VALUES(?,?,?,?,?) ON CONFLICT(calendar_key,google_event_id) DO UPDATE SET master_google_id=excluded.master_google_id,original_start=excluded.original_start,payload=excluded.payload`, key, o.ID, o.MasterID, o.OriginalStart, o.Payload)
	return err
}
func (q *Queries) OrgOverrides(ctx context.Context, key, master string) ([]OrgRemoteOverride, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT google_event_id,master_google_id,original_start,payload FROM org_cal_overrides WHERE calendar_key=? AND master_google_id=?`, key, master)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrgRemoteOverride{}
	for rows.Next() {
		var o OrgRemoteOverride
		if err = rows.Scan(&o.ID, &o.MasterID, &o.OriginalStart, &o.Payload); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
func (q *Queries) SetOrgCalendarID(ctx context.Context, key, id string) error {
	_, err := q.q.ExecContext(ctx, `UPDATE org_calendars SET google_calendar_id=? WHERE key=?`, id, key)
	return err
}

type OrgCalendarJob struct {
	EventID  string
	Revision int64
	Attempts int
}

func (q *Queries) RetryOrgJobs(ctx context.Context) error {
	_, err := q.q.ExecContext(ctx, `UPDATE org_cal_outbox SET next_attempt_at=0`)
	return err
}

func (q *Queries) OrgCalendarJobs(ctx context.Context, now int64) ([]OrgCalendarJob, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT event_id,revision,attempts FROM org_cal_outbox WHERE next_attempt_at<=? ORDER BY next_attempt_at,event_id LIMIT 100`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrgCalendarJob{}
	for rows.Next() {
		var j OrgCalendarJob
		if err = rows.Scan(&j.EventID, &j.Revision, &j.Attempts); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// OrgPushResult is what a successful job leaves on the row: the Google id and etag, the
// calendar the copy lives on, and the fingerprints of what was sent. A nil InviteHash keeps
// the stored one (the write emailed nobody).
type OrgPushResult struct {
	ID, ETag, CalendarKey, PushedHash string
	InviteHash                        *string
}

// SaveOrgPush records what was sent and keeps the job queued.
func (q *Queries) SaveOrgPush(ctx context.Context, j OrgCalendarJob, r OrgPushResult) error {
	if err := q.Exec(ctx, `DELETE FROM org_cal_guest_changes WHERE event_id=? AND revision<=?`, j.EventID, j.Revision); err != nil {
		return err
	}
	// Metadata may be recorded after a concurrent edit; acknowledge only the sent revision.
	if r.ID != "" {
		if _, err := q.q.ExecContext(ctx, `UPDATE org_cal_events SET google_event_id=?,google_etag=?,google_calendar_key=coalesce(nullif(?,''),google_calendar_key,calendar_key),pushed_hash=nullif(?,''),invite_hash=coalesce(?,invite_hash) WHERE id=?`, r.ID, r.ETag, r.CalendarKey, r.PushedHash, r.InviteHash, j.EventID); err != nil {
			return err
		}
	}
	return nil
}

func (q *Queries) FinishOrgJob(ctx context.Context, j OrgCalendarJob, r OrgPushResult) error {
	if err := q.SaveOrgPush(ctx, j, r); err != nil {
		return err
	}
	_, err := q.q.ExecContext(ctx, `DELETE FROM org_cal_outbox WHERE event_id=? AND revision=?`, j.EventID, j.Revision)
	return err
}
func (q *Queries) FailOrgJob(ctx context.Context, j OrgCalendarJob, next int64, message string) error {
	_, err := q.q.ExecContext(ctx, `UPDATE org_cal_outbox SET attempts=attempts+1,next_attempt_at=?,last_error=CASE WHEN `+orgIsRefresh+` THEN '`+orgRefreshMark+`: ' ELSE '' END||? WHERE event_id=? AND revision=?`, next, message, j.EventID, j.Revision)
	return err
}
func (q *Queries) OrgSyncToken(ctx context.Context, key string) (string, error) {
	var token *string
	err := q.q.QueryRowContext(ctx, `SELECT sync_token FROM org_cal_sync_state WHERE calendar_key=?`, key).Scan(&token)
	if notFound(err) == ErrNotFound {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if token == nil {
		return "", nil
	}
	return *token, nil
}
func (q *Queries) SetOrgSyncToken(ctx context.Context, key, token string) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO org_cal_sync_state VALUES(?,?) ON CONFLICT(calendar_key) DO UPDATE SET sync_token=excluded.sync_token`, key, token)
	return err
}

// OrgEventByGoogle finds the row whose Google copy is event id on calendar key: where the
// copy lives now, which differs from calendar_key while a move is pending. An unconfirmed
// copy of a waiting push may be on any calendar; an exact match comes first.
func (q *Queries) OrgEventByGoogle(ctx context.Context, key, id string) (*OrgEvent, error) {
	var local string
	err := q.q.QueryRowContext(ctx, `SELECT id FROM org_cal_events WHERE (coalesce(google_calendar_key,calendar_key)=?1 OR google_etag IS NULL AND id IN (SELECT event_id FROM org_cal_outbox)) AND google_event_id=?2 AND origin='dashboard' ORDER BY coalesce(google_calendar_key,calendar_key)=?1 DESC,deleted_at IS NOT NULL LIMIT 1`, key, id).Scan(&local)
	if err != nil {
		return nil, notFound(err)
	}
	return q.OrgEvent(ctx, local)
}

// OrgEventPending reports whether a dashboard edit waits to be sent; a guest list refresh isn't one.
func (q *Queries) OrgEventPending(ctx context.Context, id string) (bool, error) {
	var n int
	err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM org_cal_outbox WHERE event_id=? AND NOT `+orgIsRefresh, id).Scan(&n)
	return n > 0, err
}
func (q *Queries) OrgACLGeneration(ctx context.Context) (int64, error) {
	var n int64
	err := q.q.QueryRowContext(ctx, `SELECT generation FROM org_cal_acl_state WHERE id=1`).Scan(&n)
	return n, err
}

// orgInviteeJoin matches an invitee row to the active officers it names. Kind 'all' is every
// active user (the WHERE clause keeps only active users with an address).
const orgInviteeJoin = `(i.kind='user' AND i.ref=u.id) OR (i.kind='subteam' AND EXISTS(SELECT 1 FROM officer_subteams p WHERE p.user_id=u.id AND p.subteam_id=i.ref)) OR i.kind='all'`

// orgInviteAddress is where an officer's invites go: their calendar email, else their account
// email. A CSEED-calendar officer gets a dashboard-only key (OfficerCopyAddress) instead: they
// get copies, never a Google invitation.
const orgInviteAddress = `CASE WHEN u.calendar_mode='calendar' THEN u.id||'` + OfficerCopyDomain + `' ELSE coalesce(u.calendar_email, lower(trim(u.email))) END`

// OfficerCopyDomain ends the dashboard-only address of an officer in CSEED calendar mode.
// Their answers are stored under it; it never goes to Google.
const OfficerCopyDomain = "@officer-calendar.invalid"

// OrgInviteeEmails expands invitees against the live roster when a job is sent: each
// officer's invite address plus the plain email rows, sorted and unique.
func (q *Queries) OrgInviteeEmails(ctx context.Context, id string) ([]string, error) {
	people, err := q.OrgInviteePeople(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(people))
	for _, p := range people {
		out = append(out, p.Email)
	}
	return out, nil
}

// OrgInviteePeople is OrgInviteeEmails with the officer behind each address (when there is
// one), sorted by address. Status is left empty.
func (q *Queries) OrgInviteePeople(ctx context.Context, id string) ([]OrgAttendee, error) {
	all, err := q.OrgInviteePeopleOf(ctx, []string{id})
	return all[id], err
}

// OrgInviteePeopleOf is OrgInviteePeople for each of the events.
func (q *Queries) OrgInviteePeopleOf(ctx context.Context, ids []string) (map[string][]OrgAttendee, error) {
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := q.q.QueryContext(ctx, `SELECT DISTINCT i.event_id, u.id, u.name, `+orgInviteAddress+`, coalesce(u.calendar_email, lower(trim(u.email))) FROM org_cal_invitees i JOIN users u ON `+orgInviteeJoin+`
 WHERE i.event_id IN (SELECT value FROM json_each(?)) AND u.active=1 AND coalesce(u.calendar_email,u.email) IS NOT NULL`, string(raw))
	if err != nil {
		return nil, err
	}
	byEmail := map[string]map[string]OrgAttendee{}
	for _, id := range ids {
		byEmail[id] = map[string]OrgAttendee{}
	}
	for rows.Next() {
		var id, uid, name, email, real string
		if err = rows.Scan(&id, &uid, &name, &email, &real); err != nil {
			rows.Close()
			return nil, err
		}
		if strings.Contains(email, "@") {
			byEmail[id][email] = OrgAttendee{Email: email, UserID: &uid, Name: &name, RealEmail: real}
		}
	}
	if err = closeRows(rows); err != nil {
		return nil, err
	}
	rows, err = q.q.QueryContext(ctx, `SELECT event_id,lower(trim(ref)) FROM org_cal_invitees WHERE event_id IN (SELECT value FROM json_each(?)) AND kind='email'`, string(raw))
	if err != nil {
		return nil, err
	}
	extra := [][2]string{}
	for rows.Next() {
		var id, email string
		if err = rows.Scan(&id, &email); err != nil {
			rows.Close()
			return nil, err
		}
		if _, ok := byEmail[id][email]; !ok && strings.Contains(email, "@") {
			extra = append(extra, [2]string{id, email})
		}
	}
	if err = closeRows(rows); err != nil {
		return nil, err
	}
	if len(extra) > 0 {
		index, err := q.OfficerEmailIndex(ctx)
		if err != nil {
			return nil, err
		}
		for _, x := range extra {
			id, email := x[0], x[1]
			a := OrgAttendee{Email: email}
			if o, ok := index[email]; ok {
				a.UserID, a.Name = &o.UserID, &o.Name
			}
			byEmail[id][email] = a
		}
	}
	out := map[string][]OrgAttendee{}
	for id, people := range byEmail {
		list := make([]OrgAttendee, 0, len(people))
		for _, a := range people {
			list = append(list, a)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Email < list[j].Email })
		out[id] = list
	}
	return out, nil
}

// OfficerRef is the user an email address belongs to.
type OfficerRef struct {
	UserID, Name string
	Active       bool
}

// OfficerEmailIndex maps every address a user is known by (account, calendar, school,
// personal and sign-in email; lower-case) to that user. An active user wins a shared address.
func (q *Queries) OfficerEmailIndex(ctx context.Context) (map[string]OfficerRef, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT id,name,active,email,calendar_email,school_email,personal_email,access_email FROM users ORDER BY active,rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]OfficerRef{}
	for rows.Next() {
		var r OfficerRef
		var emails [5]*string
		if err = rows.Scan(&r.UserID, &r.Name, &r.Active, &emails[0], &emails[1], &emails[2], &emails[3], &emails[4]); err != nil {
			return nil, err
		}
		for _, e := range emails {
			if e != nil {
				if v := strings.ToLower(strings.TrimSpace(*e)); strings.Contains(v, "@") {
					out[v] = r
				}
			}
		}
	}
	return out, rows.Err()
}

// CalendarEmailTaken reports whether email is another active user's account or calendar email:
// two officers sharing an invite address are one guest, so one of them loses their answer. The
// user's own account email is never taken.
func (q *Queries) CalendarEmailTaken(ctx context.Context, id, email string) (bool, error) {
	var taken bool
	err := q.q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id<>? AND active=1 AND (lower(trim(email))=? OR calendar_email=?))
	 AND NOT EXISTS(SELECT 1 FROM users WHERE id=? AND lower(trim(email))=?)`, id, email, email, id, email).Scan(&taken)
	return taken, err
}

// OrgInviteGeneration moves whenever an invitee could expand to different people or
// addresses: a user's email, calendar email or active flag, a team membership, a profile.
func (q *Queries) OrgInviteGeneration(ctx context.Context) (int64, error) {
	var n int64
	err := q.q.QueryRowContext(ctx, `SELECT generation FROM org_cal_invite_state WHERE id=1`).Scan(&n)
	return n, err
}

// OrgRosterInviteRows lists live dashboard rows whose guests come from the roster (user,
// team or everyone), for the roster requeue.
func (q *Queries) OrgRosterInviteRows(ctx context.Context) ([]string, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT DISTINCT e.id FROM org_cal_events e JOIN org_cal_invitees i ON i.event_id=e.id AND i.kind IN ('user','subteam','all')
 WHERE e.deleted_at IS NULL AND e.origin='dashboard' ORDER BY e.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Full resync removes only Google-origin rows absent remotely. Locally pending writes win; a
// queued guest-list refresh isn't one.
func (q *Queries) OrgFullResync(ctx context.Context, key string, ids []string, now int64) error {
	raw, _ := json.Marshal(ids)
	if err := q.Exec(ctx, `UPDATE org_cal_events SET deleted_at=?,updated_at=? WHERE calendar_key=? AND source_kind='manual' AND google_event_id IS NOT NULL AND google_event_id NOT IN (SELECT value FROM json_each(?)) AND id NOT IN (SELECT event_id FROM org_cal_outbox WHERE NOT `+orgIsRefresh+`)`, now, now, key, string(raw)); err != nil {
		return err
	}
	return q.Exec(ctx, `DELETE FROM org_cal_outbox WHERE `+orgIsRefresh+` AND event_id IN (SELECT id FROM org_cal_events WHERE calendar_key=? AND deleted_at IS NOT NULL)`, key)
}

// OrgInviteeExpansion maps each user/subteam/all invitee ("kind:ref") to the active officer
// invite addresses it expands to at push time. Groups with no active members are absent.
func (q *Queries) OrgInviteeExpansion(ctx context.Context, id string) (map[string][]string, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT i.kind, i.ref, `+orgInviteAddress+` FROM org_cal_invitees i JOIN users u
 ON `+orgInviteeJoin+`
 WHERE i.event_id=? AND u.active=1 AND coalesce(u.calendar_email,u.email) IS NOT NULL`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var kind, ref, email string
		if err = rows.Scan(&kind, &ref, &email); err != nil {
			return nil, err
		}
		if strings.Contains(email, "@") {
			out[kind+":"+ref] = append(out[kind+":"+ref], email)
		}
	}
	return out, rows.Err()
}

// SetOrgInviteHash records what the guests know after an edit made in Google.
func (q *Queries) SetOrgInviteHash(ctx context.Context, id, hash string) error {
	return q.Exec(ctx, `UPDATE org_cal_events SET invite_hash=? WHERE id=?`, hash, id)
}

// SetOrgAttendeeStatus stores Google's answers (lower-case address → responseStatus).
func (q *Queries) SetOrgAttendeeStatus(ctx context.Context, id string, status map[string]string) error {
	raw, _ := json.Marshal(status)
	return q.Exec(ctx, `UPDATE org_cal_events SET attendee_status=? WHERE id=?`, string(raw), id)
}

// SetOrgGoogleETag records the etag of a Google copy that still matches what was pushed.
func (q *Queries) SetOrgGoogleETag(ctx context.Context, id, etag string) error {
	return q.Exec(ctx, `UPDATE org_cal_events SET google_etag=? WHERE id=?`, etag, id)
}
