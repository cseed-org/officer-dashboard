package store

import "context"

func (q *Queries) ScanOfficerTeam(ctx context.Context, user, team string, n *int) error {
	return q.q.QueryRowContext(ctx, `SELECT count(*) FROM officer_subteams WHERE user_id=? AND subteam_id=?`, user, team).Scan(n)
}

type OfficerCalendar struct {
	UserID           string  `json:"userId"`
	Name             string  `json:"name"`
	Mode             string  `json:"mode"`
	Active           bool    `json:"active"`
	Email            *string `json:"email"`
	GoogleCalendarID *string `json:"googleCalendarId"`
	ACLRuleID        *string `json:"-"`
	SharedTo         *string `json:"sharedTo"`
	CalendarName     string  `json:"-"`
	OwnerSubject     string  `json:"-"`
	State            string  `json:"state"`
	OffboardedAt     *int64  `json:"offboardedAt"`
	DeleteAfter      *int64  `json:"deleteAfter"`
	NextAttempt      int64   `json:"-"`
	Attempts         int     `json:"-"`
}

func (q *Queries) OfficerCalendars(ctx context.Context) ([]OfficerCalendar, error) {
	return q.officerCalendars(ctx, "")
}
func (q *Queries) officerCalendars(ctx context.Context, where string, args ...any) ([]OfficerCalendar, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT u.id,u.name,u.calendar_mode,u.active,coalesce(u.calendar_email,lower(trim(u.email))),c.google_calendar_id,c.acl_rule_id,c.shared_to,coalesce(c.name,''),coalesce(c.owner_subject,''),coalesce(c.state,'creating'),c.offboarded_at,c.delete_after,coalesce(c.next_attempt_at,0),coalesce(c.attempts,0) FROM users u LEFT JOIN officer_calendars c ON c.user_id=u.id `+where+` ORDER BY u.name,u.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OfficerCalendar{}
	for rows.Next() {
		var c OfficerCalendar
		if err = rows.Scan(&c.UserID, &c.Name, &c.Mode, &c.Active, &c.Email, &c.GoogleCalendarID, &c.ACLRuleID, &c.SharedTo, &c.CalendarName, &c.OwnerSubject, &c.State, &c.OffboardedAt, &c.DeleteAfter, &c.NextAttempt, &c.Attempts); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (q *Queries) OfficerCalendar(ctx context.Context, id string) (*OfficerCalendar, error) {
	found, err := q.officerCalendars(ctx, "WHERE u.id=?", id)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	return &found[0], nil
}
func (q *Queries) SaveOfficerCalendar(ctx context.Context, c OfficerCalendar) error {
	// A roster edit may commit while Google is in flight. Do not hide its reconcile
	// request behind the completed pass's daily deadline.
	current, err := q.OfficerCalendar(ctx, c.UserID)
	if err != nil {
		return err
	}
	if current.Active != c.Active || current.Name != c.Name || current.Mode != c.Mode || deref(current.Email) != deref(c.Email) {
		c.NextAttempt = 0
	}
	return q.Exec(ctx, `INSERT INTO officer_calendars(user_id,google_calendar_id,acl_rule_id,shared_to,name,owner_subject,state,offboarded_at,delete_after,next_attempt_at,attempts) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(user_id) DO UPDATE SET google_calendar_id=excluded.google_calendar_id,acl_rule_id=excluded.acl_rule_id,shared_to=excluded.shared_to,name=excluded.name,owner_subject=excluded.owner_subject,state=excluded.state,offboarded_at=excluded.offboarded_at,delete_after=excluded.delete_after,next_attempt_at=excluded.next_attempt_at,attempts=excluded.attempts`, c.UserID, c.GoogleCalendarID, c.ACLRuleID, c.SharedTo, c.CalendarName, c.OwnerSubject, c.State, c.OffboardedAt, c.DeleteAfter, c.NextAttempt, c.Attempts)
}
func (q *Queries) SetCalendarMode(ctx context.Context, id, mode string) error {
	return q.Exec(ctx, `UPDATE users SET calendar_mode=? WHERE id=?`, mode, id)
}

type OrgGuestChange struct {
	UserID, OldAddress string
	Status             *string
	Revision           int64
}

func (q *Queries) OrgGuestChanges(ctx context.Context, id string) ([]OrgGuestChange, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT user_id,old_address,status,revision FROM org_cal_guest_changes WHERE event_id=?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrgGuestChange{}
	for rows.Next() {
		var c OrgGuestChange
		if err = rows.Scan(&c.UserID, &c.OldAddress, &c.Status, &c.Revision); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (q *Queries) QueueOrgGuestChange(ctx context.Context, event, user, old string, status *string) error {
	if err := q.Exec(ctx, `UPDATE org_cal_events SET revision=revision+1 WHERE id=?`, event); err != nil {
		return err
	}
	if err := q.EnqueueOrgEvent(ctx, event); err != nil {
		return err
	}
	return q.Exec(ctx, `INSERT INTO org_cal_guest_changes(event_id,user_id,old_address,status,revision) SELECT id,?,?,?,revision FROM org_cal_events WHERE id=? ON CONFLICT(event_id,user_id) DO UPDATE SET status=coalesce(excluded.status,org_cal_guest_changes.status),revision=excluded.revision`, user, old, status, event)
}

// OfficerCopy is one event (or moved occurrence) copied onto an officer's CSEED calendar.
type OfficerCopy struct {
	EventID, Occurrence, UserID, CalendarID, CopyID, Hash string
}

func (q *Queries) OfficerCopies(ctx context.Context) ([]OfficerCopy, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT event_id,occurrence,user_id,calendar_id,copy_id,hash FROM org_cal_copies ORDER BY event_id,user_id,occurrence`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OfficerCopy{}
	for rows.Next() {
		var c OfficerCopy
		if err = rows.Scan(&c.EventID, &c.Occurrence, &c.UserID, &c.CalendarID, &c.CopyID, &c.Hash); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (q *Queries) SaveOfficerCopy(ctx context.Context, c OfficerCopy) error {
	return q.Exec(ctx, `INSERT INTO org_cal_copies(event_id,occurrence,user_id,calendar_id,copy_id,hash) VALUES(?,?,?,?,?,?) ON CONFLICT(event_id,occurrence,user_id) DO UPDATE SET calendar_id=excluded.calendar_id,copy_id=excluded.copy_id,hash=excluded.hash`, c.EventID, c.Occurrence, c.UserID, c.CalendarID, c.CopyID, c.Hash)
}
func (q *Queries) DeleteOfficerCopy(ctx context.Context, c OfficerCopy) error {
	return q.Exec(ctx, `DELETE FROM org_cal_copies WHERE event_id=? AND occurrence=? AND user_id=?`, c.EventID, c.Occurrence, c.UserID)
}
