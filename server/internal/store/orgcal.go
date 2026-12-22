package store

import (
	"context"
	"encoding/json"
	"net/url"
)

type OrgCalendar struct {
	Key              string  `json:"key"`
	Name             string  `json:"name"`
	GoogleCalendarID *string `json:"googleCalendarId"`
	Hue              string  `json:"hue"`
	Locked           bool    `json:"locked"`
	// TitlePrefix leads the Google title ("[Internal] Weekly sync"). Never shown in the dashboard.
	TitlePrefix string `json:"-"`
}
type OrgInvitee struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
}
type OrgReminder struct {
	Method  string `json:"method"`
	Minutes int    `json:"minutes"`
}
type OrgEvent struct {
	ID            string  `json:"id"`
	CalendarKey   string  `json:"calendarKey"`
	Title         string  `json:"title"`
	Description   string  `json:"description"`
	Location      string  `json:"location"`
	StartsAt      *string `json:"startsAt"`
	EndsAt        *string `json:"endsAt"`
	AllDay        bool    `json:"allDay"`
	TentativeFrom *string `json:"tentativeFrom"`
	TentativeTo   *string `json:"tentativeTo"`
	RRule         *string `json:"rrule"`
	// SeriesStartsAt/SeriesEndsAt are the recurring master's DTSTART/DTEND on every listed
	// occurrence (null when not recurring). Response-only; never stored.
	SeriesStartsAt *string       `json:"seriesStartsAt"`
	SeriesEndsAt   *string       `json:"seriesEndsAt"`
	Reminders      []OrgReminder `json:"reminders"`
	SendInvites    bool          `json:"sendInvites"`
	Invitees       []OrgInvitee  `json:"invitees"`
	SourceKind     string        `json:"sourceKind"`
	SourceID       *string       `json:"sourceId"`
	SourceHref     *string       `json:"sourceHref"`
	GoogleEventID  *string       `json:"googleEventId"`
	GoogleETag     *string       `json:"googleEtag"`
	CreatedBy      *string       `json:"createdBy"`
	UpdatedBy      *string       `json:"updatedBy"`
	CreatedAt      int64         `json:"createdAt"`
	UpdatedAt      int64         `json:"updatedAt"`
	DeletedAt      *int64        `json:"-"`
	Revision       int64         `json:"-"`
	Recurrence     []string      `json:"-"`
	TimeZone       string        `json:"-"`
	// AttendeeStatus is the last pulled responseStatus by lower-case email. nil on save
	// keeps the stored value (projections and UI writes do not know it).
	AttendeeStatus map[string]string `json:"-"`
	// GoogleCalendarKey is where the Google copy lives now; it differs from CalendarKey
	// while a move between Internal and External is pending. Written by the sync only.
	GoogleCalendarKey *string `json:"-"`
	// PushedHash fingerprints everything the dashboard owns as last pushed (drift and roster
	// requeue); InviteHash the material fields the guests were last told about.
	PushedHash *string `json:"-"`
	InviteHash *string `json:"-"`
	// Origin is "dashboard", or "inbound" for an invite someone else sent the org account.
	Origin          string  `json:"origin"`
	InboundGoogleID *string `json:"-"`
	OrganizerEmail  *string `json:"organizerEmail"`
	// GuestsCanInvite: the outside organizer lets guests add people (inbound only).
	GuestsCanInvite bool `json:"guestsCanInvite"`
	// Kind is "meeting", or "deadline" for a task due on one all-day date.
	Kind string `json:"kind"`
	Done bool   `json:"done"`
	// Attendees and MyStatus are response-only: who the invitees expand to, with RSVPs.
	Attendees []OrgAttendee `json:"attendees"`
	MyStatus  *string       `json:"myStatus"`
}

// OrgAttendee is one Google guest: an officer (UserID and Name set) or an outside address.
type OrgAttendee struct {
	Email  string  `json:"email"`
	UserID *string `json:"userId"`
	Name   *string `json:"name"`
	// Status is Google's responseStatus: needsAction, accepted, tentative or declined.
	Status string `json:"status"`
	// RealEmail is the officer's calendar or account email. It differs from Email only for
	// an officer in CSEED calendar mode, whose Email is a dashboard-only key; never shown.
	RealEmail string `json:"-"`
}

func (q *Queries) OrgCalendars(ctx context.Context) ([]OrgCalendar, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT key,name,google_calendar_id,hue,locked,title_prefix FROM org_calendars ORDER BY CASE key WHEN 'internal' THEN 0 WHEN 'external' THEN 1 WHEN 'programs' THEN 2 ELSE 3 END`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrgCalendar{}
	for rows.Next() {
		var c OrgCalendar
		if err := rows.Scan(&c.Key, &c.Name, &c.GoogleCalendarID, &c.Hue, &c.Locked, &c.TitlePrefix); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

const orgEventCols = `id,calendar_key,title,description,location,starts_at,ends_at,all_day,tentative_from,tentative_to,rrule,reminders,send_invites,source_kind,source_id,google_event_id,google_etag,created_by,updated_by,created_at,updated_at,deleted_at,revision,recurrence,timezone,google_calendar_key,pushed_hash,invite_hash,origin,inbound_google_id,organizer_email,guests_can_invite,kind,done`

func scanOrgEvent(s interface{ Scan(...any) error }) (*OrgEvent, error) {
	var e OrgEvent
	var rem, rec, status string
	err := s.Scan(&e.ID, &e.CalendarKey, &e.Title, &e.Description, &e.Location, &e.StartsAt, &e.EndsAt, &e.AllDay, &e.TentativeFrom, &e.TentativeTo, &e.RRule, &rem, &e.SendInvites, &e.SourceKind, &e.SourceID, &e.GoogleEventID, &e.GoogleETag, &e.CreatedBy, &e.UpdatedBy, &e.CreatedAt, &e.UpdatedAt, &e.DeletedAt, &e.Revision, &rec, &e.TimeZone, &e.GoogleCalendarKey, &e.PushedHash, &e.InviteHash, &e.Origin, &e.InboundGoogleID, &e.OrganizerEmail, &e.GuestsCanInvite, &e.Kind, &e.Done, &status)
	if err != nil {
		return nil, err
	}
	e.AttendeeStatus = map[string]string{}
	_ = json.Unmarshal([]byte(status), &e.AttendeeStatus)
	if e.Kind != "deadline" {
		e.Done = false
	}
	if err = json.Unmarshal([]byte(rec), &e.Recurrence); err != nil {
		return nil, err
	}
	e.Reminders = []OrgReminder{}
	if err = json.Unmarshal([]byte(rem), &e.Reminders); err != nil {
		return nil, err
	}
	e.Invitees = []OrgInvitee{}
	e.Attendees = []OrgAttendee{}
	if e.SourceID != nil {
		href := ""
		if e.SourceKind == "event" {
			href = "/events?id=" + url.QueryEscape(*e.SourceID) // web href.event
		}
		if e.SourceKind == "program" {
			href = "/buildspace-launchpad?tab=programs&program=" + url.QueryEscape(*e.SourceID)
		}
		if href != "" {
			e.SourceHref = &href
		}
	}
	return &e, nil
}
func (q *Queries) OrgEvent(ctx context.Context, id string) (*OrgEvent, error) {
	list, err := q.orgEvents(ctx, `id=?`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}
func (q *Queries) OrgEvents(ctx context.Context) ([]OrgEvent, error) {
	return q.orgEvents(ctx, `deleted_at IS NULL`)
}

// OrgEventsNear is OrgEvents without the single events well outside from..to (dates). The two
// days around them cover every time zone; series and programs are all returned.
func (q *Queries) OrgEventsNear(ctx context.Context, from, to string) ([]OrgEvent, error) {
	return q.orgEvents(ctx, `deleted_at IS NULL AND (rrule IS NOT NULL OR source_kind='program'
 OR (substr(coalesce(starts_at,tentative_from),1,10)<=date(?,'+2 days') AND substr(coalesce(ends_at,tentative_to),1,10)>=date(?,'-2 days')))`, to, from)
}

func (q *Queries) orgEvents(ctx context.Context, where string, args ...any) ([]OrgEvent, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT `+orgEventCols+`,attendee_status FROM org_cal_events WHERE `+where+` ORDER BY coalesce(starts_at,tentative_from),id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, at := []OrgEvent{}, map[string]int{}
	for rows.Next() {
		e, err := scanOrgEvent(rows)
		if err != nil {
			return nil, err
		}
		at[e.ID] = len(out)
		out = append(out, *e)
	}
	if err = closeRows(rows); err != nil {
		return nil, err
	}
	rows, err = q.q.QueryContext(ctx, `SELECT event_id,kind,ref FROM org_cal_invitees WHERE event_id IN (SELECT id FROM org_cal_events WHERE `+where+`) ORDER BY event_id,kind,ref`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var v OrgInvitee
		if err = rows.Scan(&id, &v.Kind, &v.Ref); err != nil {
			return nil, err
		}
		if i, ok := at[id]; ok {
			out[i].Invitees = append(out[i].Invitees, v)
		}
	}
	return out, rows.Err()
}

// Completion is local. Changing revision would replay a Google push already in flight.
func (q *Queries) SetOrgEventDone(ctx context.Context, e OrgEvent) error {
	return q.Exec(ctx, `UPDATE org_cal_events SET done=?,updated_by=?,updated_at=? WHERE id=?`, e.Done, e.UpdatedBy, e.UpdatedAt, e.ID)
}

func (q *Queries) SaveOrgEvent(ctx context.Context, e OrgEvent, enqueue bool) error {
	if e.Reminders == nil {
		e.Reminders = []OrgReminder{}
	}
	raw, err := json.Marshal(e.Reminders)
	if err != nil {
		return err
	}
	if e.Recurrence == nil {
		e.Recurrence = []string{}
	}
	rec, _ := json.Marshal(e.Recurrence)
	if e.TimeZone == "" {
		e.TimeZone = DefaultTimezone
	}
	if e.Origin == "" {
		e.Origin = "dashboard"
	}
	if e.Kind == "" {
		e.Kind = "meeting"
	}
	// google_calendar_key, pushed_hash and invite_hash belong to the sync (FinishOrgJob): a
	// save keeps them, except that a row with no Google copy has no Google calendar either. Only
	// a new row imported from Google brings its pushed_hash.
	_, err = q.q.ExecContext(ctx, `INSERT INTO org_cal_events (`+orgEventCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,?,?,?,?,NULL,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET calendar_key=excluded.calendar_key,title=excluded.title,description=excluded.description,location=excluded.location,starts_at=excluded.starts_at,ends_at=excluded.ends_at,all_day=excluded.all_day,tentative_from=excluded.tentative_from,tentative_to=excluded.tentative_to,rrule=excluded.rrule,reminders=excluded.reminders,send_invites=excluded.send_invites,source_kind=excluded.source_kind,source_id=excluded.source_id,google_event_id=excluded.google_event_id,google_etag=excluded.google_etag,updated_by=excluded.updated_by,updated_at=excluded.updated_at,deleted_at=excluded.deleted_at,revision=org_cal_events.revision+1,recurrence=excluded.recurrence,timezone=excluded.timezone,
 google_calendar_key=CASE WHEN excluded.google_event_id IS NULL THEN NULL ELSE coalesce(excluded.google_calendar_key,org_cal_events.google_calendar_key,excluded.calendar_key) END,
 origin=excluded.origin,inbound_google_id=excluded.inbound_google_id,organizer_email=excluded.organizer_email,guests_can_invite=excluded.guests_can_invite,kind=excluded.kind,done=excluded.done`,
		e.ID, e.CalendarKey, e.Title, e.Description, e.Location, e.StartsAt, e.EndsAt, e.AllDay, e.TentativeFrom, e.TentativeTo, e.RRule, string(raw), e.SendInvites, e.SourceKind, e.SourceID, e.GoogleEventID, e.GoogleETag, e.CreatedBy, e.UpdatedBy, e.CreatedAt, e.UpdatedAt, e.DeletedAt, string(rec), e.TimeZone, e.GoogleCalendarKey, e.PushedHash, e.Origin, e.InboundGoogleID, e.OrganizerEmail, e.GuestsCanInvite, e.Kind, e.Done)
	if err != nil {
		return err
	}
	if _, err = q.q.ExecContext(ctx, `UPDATE org_cal_events SET google_calendar_key=calendar_key WHERE id=? AND google_event_id IS NOT NULL AND google_calendar_key IS NULL`, e.ID); err != nil {
		return err
	}
	if _, err = q.q.ExecContext(ctx, `DELETE FROM org_cal_invitees WHERE event_id=?`, e.ID); err != nil {
		return err
	}
	for _, v := range e.Invitees {
		if _, err = q.q.ExecContext(ctx, `INSERT OR IGNORE INTO org_cal_invitees VALUES(?,?,?)`, e.ID, v.Kind, v.Ref); err != nil {
			return err
		}
	}
	if e.AttendeeStatus != nil {
		raw, _ := json.Marshal(e.AttendeeStatus)
		if _, err = q.q.ExecContext(ctx, `UPDATE org_cal_events SET attendee_status=? WHERE id=?`, string(raw), e.ID); err != nil {
			return err
		}
	}
	if enqueue {
		return q.EnqueueOrgEvent(ctx, e.ID)
	}
	return q.MatchOrgJob(ctx, e.ID)
}

// MatchOrgJob moves a waiting push, if there is one, to the event's current revision. Its
// attempts, retry time and error stay: there is nothing new to send, only the same work for
// a newer row.
func (q *Queries) MatchOrgJob(ctx context.Context, id string) error {
	_, err := q.q.ExecContext(ctx, `UPDATE org_cal_outbox SET revision=(SELECT revision FROM org_cal_events WHERE id=event_id) WHERE event_id=?`, id)
	return err
}

// DropOrgJob forgets a waiting push that has nothing left to send.
func (q *Queries) DropOrgJob(ctx context.Context, id string) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM org_cal_outbox WHERE event_id=?`, id)
	return err
}
func (q *Queries) EnqueueOrgEvent(ctx context.Context, id string) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO org_cal_outbox(event_id,revision) SELECT id,revision FROM org_cal_events WHERE id=? ON CONFLICT(event_id) DO UPDATE SET revision=excluded.revision,attempts=0,next_attempt_at=0,last_error=NULL`, id)
	return err
}

// orgRefreshMark starts last_error of a job that only refreshes the guest list: nothing on the
// dashboard waits to be sent, so an edit made in Google meanwhile wins. EnqueueOrgEvent clears it.
const orgRefreshMark = "guest list refresh"

// orgIsRefresh matches the outbox rows that carry orgRefreshMark.
const orgIsRefresh = `coalesce(org_cal_outbox.last_error,'') LIKE '` + orgRefreshMark + `%'`

// OrgRefreshQueued reports whether the event's queued job only refreshes the guest list.
func (q *Queries) OrgRefreshQueued(ctx context.Context, id string) (bool, error) {
	var n int
	err := q.q.QueryRowContext(ctx, `SELECT count(*) FROM org_cal_outbox WHERE event_id=? AND `+orgIsRefresh, id).Scan(&n)
	return n > 0, err
}

// DelayOrgRefresh puts a running guest list refresh off until at (ms). Out of step with its
// event, it outlives FinishOrgJob; MatchOrgJob brings it back.
func (q *Queries) DelayOrgRefresh(ctx context.Context, id string, revision, at int64) error {
	return q.Exec(ctx, `UPDATE org_cal_outbox SET revision=revision+1,next_attempt_at=? WHERE event_id=? AND revision=?`, at, id, revision)
}

// EnqueueOrgEventAt queues a delayed guest-list refresh no sooner than at (ms); it only
// follows new answers. An entry already due earlier keeps its time, so a refresh never
// postpones a real change. An entry in failure backoff (attempts > 0) for the same
// revision keeps its schedule, attempts and error, so a stream of answers during an
// outage or the quota holdback can't re-arm it every few minutes (the refresh rides that
// retry). Only a changed revision resets the schedule and attempts. At 0 it is a repair of a
// locked calendar's Google copy, not a refresh.
func (q *Queries) EnqueueOrgEventAt(ctx context.Context, id string, at int64) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO org_cal_outbox(event_id,revision,next_attempt_at,last_error) SELECT id,revision,?1,CASE WHEN ?1>0 THEN '`+orgRefreshMark+`' END FROM org_cal_events WHERE id=?2 ON CONFLICT(event_id) DO UPDATE SET
		next_attempt_at=CASE WHEN org_cal_outbox.attempts=0 THEN min(org_cal_outbox.next_attempt_at,excluded.next_attempt_at) WHEN org_cal_outbox.revision=excluded.revision THEN org_cal_outbox.next_attempt_at ELSE excluded.next_attempt_at END,
		attempts=CASE WHEN org_cal_outbox.revision=excluded.revision THEN org_cal_outbox.attempts ELSE 0 END,
		last_error=CASE WHEN org_cal_outbox.revision=excluded.revision AND NOT (?1=0 AND `+orgIsRefresh+`) THEN org_cal_outbox.last_error END,
		revision=excluded.revision`, at, id)
	return err
}

// SetOrgCopyUnconfirmed records where an event's Google copy is expected before an insert or
// move is sent. It has no etag until FinishOrgJob: the next push then looks for the copy.
func (q *Queries) SetOrgCopyUnconfirmed(ctx context.Context, id, googleID, key string) error {
	_, err := q.q.ExecContext(ctx, `UPDATE org_cal_events SET google_event_id=?,google_calendar_key=?,google_etag=NULL WHERE id=?`, googleID, key, id)
	return err
}

// OrgJobsFailing reports whether a queued meeting failed its last try.
func (q *Queries) OrgJobsFailing(ctx context.Context) (bool, error) {
	var failing bool
	err := q.q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM org_cal_outbox WHERE attempts>0)`).Scan(&failing)
	return failing, err
}
func (q *Queries) DeleteOrgSource(ctx context.Context, kind, id string, now int64) error {
	_, err := q.q.ExecContext(ctx, `UPDATE org_cal_events SET deleted_at=?,updated_at=?,revision=revision+1 WHERE source_kind=? AND source_id=?`, now, now, kind, id)
	if err != nil {
		return err
	}
	_, err = q.q.ExecContext(ctx, `INSERT INTO org_cal_outbox(event_id,revision) SELECT id,revision FROM org_cal_events WHERE source_kind=? AND source_id=? ON CONFLICT(event_id) DO UPDATE SET revision=excluded.revision,attempts=0,next_attempt_at=0`, kind, id)
	return err
}

type ProgramTrack struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
	Hue  string `json:"hue"`
}
type ProgramException struct {
	ProgramID   string  `json:"programId"`
	OnDate      string  `json:"onDate"`
	Kind        string  `json:"kind"`
	NewStartsAt *string `json:"newStartsAt"`
	NewEndsAt   *string `json:"newEndsAt"`
	NewLocation *string `json:"newLocation"`
}
type Program struct {
	ID          string             `json:"id"`
	TrackID     string             `json:"trackId"`
	Name        string             `json:"name"`
	Weekday     int                `json:"weekday"`
	StartTime   string             `json:"startTime"`
	DurationMin int                `json:"durationMin"`
	Location    string             `json:"location"`
	StartsOn    string             `json:"startsOn"`
	EndsOn      string             `json:"endsOn"`
	Description string             `json:"description"`
	CreatedAt   int64              `json:"createdAt"`
	UpdatedAt   int64              `json:"updatedAt"`
	Exceptions  []ProgramException `json:"exceptions"`
}

func (q *Queries) ProgramTracks(ctx context.Context) ([]ProgramTrack, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT id,key,name,hue FROM program_tracks ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProgramTrack{}
	for rows.Next() {
		var v ProgramTrack
		if err = rows.Scan(&v.ID, &v.Key, &v.Name, &v.Hue); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (q *Queries) SaveProgramTrack(ctx context.Context, t ProgramTrack) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO program_tracks VALUES(?,?,?,?)`, t.ID, t.Key, t.Name, t.Hue)
	return err
}
func (q *Queries) Programs(ctx context.Context) ([]Program, error) {
	return q.programs(ctx, "")
}
func (q *Queries) programs(ctx context.Context, where string, args ...any) ([]Program, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT id,track_id,name,weekday,start_time,duration_min,location,starts_on,ends_on,description,created_at,updated_at FROM programs `+where+` ORDER BY starts_on,name`, args...)
	if err != nil {
		return nil, err
	}
	out := []Program{}
	for rows.Next() {
		var v Program
		v.Exceptions = []ProgramException{}
		if err = rows.Scan(&v.ID, &v.TrackID, &v.Name, &v.Weekday, &v.StartTime, &v.DurationMin, &v.Location, &v.StartsOn, &v.EndsOn, &v.Description, &v.CreatedAt, &v.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, v)
	}
	if err = closeRows(rows); err != nil {
		return nil, err
	}
	for i := range out {
		ex, err := q.ProgramExceptions(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Exceptions = ex
	}
	return out, nil
}
func (q *Queries) Program(ctx context.Context, id string) (*Program, error) {
	list, err := q.programs(ctx, `WHERE id=?`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}
func (q *Queries) SaveProgram(ctx context.Context, p Program) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO programs VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET track_id=excluded.track_id,name=excluded.name,weekday=excluded.weekday,start_time=excluded.start_time,duration_min=excluded.duration_min,location=excluded.location,starts_on=excluded.starts_on,ends_on=excluded.ends_on,description=excluded.description,updated_at=excluded.updated_at`, p.ID, p.TrackID, p.Name, p.Weekday, p.StartTime, p.DurationMin, p.Location, p.StartsOn, p.EndsOn, p.Description, p.CreatedAt, p.UpdatedAt)
	return err
}
func (q *Queries) DeleteProgram(ctx context.Context, id string) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM programs WHERE id=?`, id)
	return err
}

func (q *Queries) PruneProgramExceptions(ctx context.Context, p Program) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM program_exceptions WHERE program_id=? AND (on_date<? OR on_date>? OR CAST(strftime('%w',on_date) AS INTEGER)!=?)`, p.ID, p.StartsOn, p.EndsOn, p.Weekday)
	return err
}
func (q *Queries) ProgramExceptions(ctx context.Context, id string) ([]ProgramException, error) {
	rows, err := q.q.QueryContext(ctx, `SELECT program_id,on_date,kind,new_starts_at,new_ends_at,new_location FROM program_exceptions WHERE program_id=? ORDER BY on_date`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProgramException{}
	for rows.Next() {
		var v ProgramException
		if err = rows.Scan(&v.ProgramID, &v.OnDate, &v.Kind, &v.NewStartsAt, &v.NewEndsAt, &v.NewLocation); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (q *Queries) SaveProgramException(ctx context.Context, e ProgramException) error {
	_, err := q.q.ExecContext(ctx, `INSERT INTO program_exceptions VALUES(?,?,?,?,?,?) ON CONFLICT(program_id,on_date) DO UPDATE SET kind=excluded.kind,new_starts_at=excluded.new_starts_at,new_ends_at=excluded.new_ends_at,new_location=excluded.new_location`, e.ProgramID, e.OnDate, e.Kind, e.NewStartsAt, e.NewEndsAt, e.NewLocation)
	return err
}
func (q *Queries) DeleteProgramException(ctx context.Context, id, date string) error {
	_, err := q.q.ExecContext(ctx, `DELETE FROM program_exceptions WHERE program_id=? AND on_date=?`, id, date)
	return err
}
