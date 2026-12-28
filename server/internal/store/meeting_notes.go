package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"
)

// Meeting notes (docs/meeting-notes.md). meetingReadable says who may read one; everything that
// shows any of a meeting's text goes through it, or through shared notes only.

// MeetingDraftDays is how long a draft that nobody shares is kept.
const MeetingDraftDays = 30

const (
	MeetingDraft   = "draft"
	MeetingShared  = "shared"
	MeetingPrivate = "private"
)

// MeetingRef names an event or a project that notes are about.
type MeetingRef struct{ ID, Name string }

// MeetingItem is one decision, update or task.
type MeetingItem struct {
	ID, Kind, Certainty, Text string
	Owner, Due                *string
	Done                      bool
	Events, Projects          []MeetingRef
}

// MeetingNote is a meeting with everything in it. A list has it without Summary, Gaps and Items.
type MeetingNote struct {
	ID, Title        string
	StartsAt         int64
	EndsAt           *int64
	Kind, RecorderID string
	Event            *MeetingRef
	Summary          string
	Gaps             []string
	Status           string
	Restricted       bool
	Recording        *string
	RecordingReason  *string
	RecordingAt      *int64 // when Dobby last said how far it is
	TextEdited       bool   // an officer wrote in the summary, items or gaps
	OfficerStart     bool   // an officer changed the start, and so on
	OfficerEnd       bool
	OfficerAttendees bool
	Version          int64
	CreatedAt        int64
	UpdatedAt        int64
	UpdatedBy        *string
	Attendees        []string // user IDs
	Items            []MeetingItem

	// In a list: the events its items are about, and how many tasks are open.
	Events    []MeetingRef
	OpenTasks int
}

// ReadableBy is meetingReadable for one that is loaded.
func (m *MeetingNote) ReadableBy(userID string) bool {
	return m.RecorderID == userID || m.Status == MeetingShared || m.Status == MeetingPrivate && slices.Contains(m.Attendees, userID)
}

// DeletesAt is when an unshared draft goes, or nil.
func (m *MeetingNote) DeletesAt() *int64 {
	if m.Status != MeetingDraft {
		return nil
	}
	at := m.CreatedAt + int64(MeetingDraftDays*24*time.Hour/time.Millisecond)
	return &at
}

// MeetingSilence is how long Dobby may say nothing about a meeting it records or writes up.
const MeetingSilence = 28 * time.Hour

const meetingNoWord = "Dobby hasn't said anything for 28 hours"

// Progress is how far Dobby is, and why it failed. One it has gone quiet about counts as failed.
func (m *MeetingNote) Progress(now int64) (state, reason *string) {
	if m.DobbyBusy() && m.RecordingAt != nil && now-*m.RecordingAt >= MeetingSilence.Milliseconds() {
		failed, why := "failed", meetingNoWord
		return &failed, &why
	}
	return m.Recording, m.RecordingReason
}

// DobbyBusy: Dobby said last that it records or writes up this meeting.
func (m *MeetingNote) DobbyBusy() bool {
	return m.Recording != nil && (*m.Recording == "recording" || *m.Recording == "processing")
}

// meetingReadable is the condition on meeting_notes m under which the user in ?1 may read it. The
// caller has checked that the user is an active officer.
const meetingReadable = `(m.recorder_id = ?1 OR m.status = 'shared' OR m.status = 'private'
 AND EXISTS (SELECT 1 FROM meeting_note_attendees a WHERE a.meeting_id = m.id AND a.user_id = ?1))`

const meetingColumns = `m.id, m.title, m.starts_at, m.ends_at, m.kind, m.recorder_id, m.event_id, e.name, m.status, m.restricted, m.recording,
 m.recording_reason, m.recording_at, m.text_edited, m.officer_start, m.officer_end, m.officer_attendees, m.version, m.created_at, m.updated_at, m.updated_by`

func scanMeeting(row interface{ Scan(...any) error }, more ...any) (*MeetingNote, error) {
	var m MeetingNote
	var eventID, eventName *string
	err := row.Scan(append([]any{&m.ID, &m.Title, &m.StartsAt, &m.EndsAt, &m.Kind, &m.RecorderID, &eventID, &eventName, &m.Status, &m.Restricted, &m.Recording,
		&m.RecordingReason, &m.RecordingAt, &m.TextEdited, &m.OfficerStart, &m.OfficerEnd, &m.OfficerAttendees, &m.Version, &m.CreatedAt, &m.UpdatedAt, &m.UpdatedBy}, more...)...)
	if err != nil {
		return nil, notFound(err)
	}
	if eventID != nil && eventName != nil {
		m.Event = &MeetingRef{*eventID, *eventName}
	}
	return &m, nil
}

// MeetingNote reads a meeting, whoever asks: check ReadableBy before showing any of it.
func (q *Queries) MeetingNote(ctx context.Context, id string) (*MeetingNote, error) {
	var summary, gaps string
	m, err := scanMeeting(q.q.QueryRowContext(ctx, `SELECT `+meetingColumns+`, m.summary, m.gaps FROM meeting_notes m LEFT JOIN events e ON e.id = m.event_id WHERE m.id = ?`, id), &summary, &gaps)
	if err != nil {
		return nil, err
	}
	m.Summary = summary
	if err := json.Unmarshal([]byte(gaps), &m.Gaps); err != nil {
		return nil, err
	}
	if err := iter(q.q.QueryContext(ctx, `SELECT user_id FROM meeting_note_attendees WHERE meeting_id = ?`, id)).each(func(rows *sql.Rows) error {
		var user string
		err := rows.Scan(&user)
		m.Attendees = append(m.Attendees, user)
		return err
	}); err != nil {
		return nil, err
	}
	at := map[string]int{}
	if err := iter(q.q.QueryContext(ctx, `SELECT i.id, i.kind, i.certainty, i.text, i.owner, i.due, i.done FROM meeting_note_items i WHERE i.meeting_id = ? ORDER BY i.position`, id)).each(func(rows *sql.Rows) error {
		var i MeetingItem
		if err := rows.Scan(&i.ID, &i.Kind, &i.Certainty, &i.Text, &i.Owner, &i.Due, &i.Done); err != nil {
			return err
		}
		at[i.ID] = len(m.Items)
		m.Items = append(m.Items, i)
		return nil
	}); err != nil {
		return nil, err
	}
	refs := func(query string, add func(i *MeetingItem, ref MeetingRef)) error {
		return iter(q.q.QueryContext(ctx, query, id)).each(func(rows *sql.Rows) error {
			var item string
			var ref MeetingRef
			if err := rows.Scan(&item, &ref.ID, &ref.Name); err != nil {
				return err
			}
			add(&m.Items[at[item]], ref)
			return nil
		})
	}
	if err := refs(`SELECT x.item_id, e.id, e.name FROM meeting_note_items i JOIN meeting_note_item_events x ON x.item_id = i.id
 JOIN events e ON e.id = x.event_id WHERE i.meeting_id = ? ORDER BY e.name, e.id`, func(i *MeetingItem, ref MeetingRef) { i.Events = append(i.Events, ref) }); err != nil {
		return nil, err
	}
	return m, refs(`SELECT x.item_id, p.id, p.name FROM meeting_note_items i JOIN meeting_note_item_projects x ON x.item_id = i.id
 JOIN buildspace_launchpad_projects p ON p.id = x.project_id WHERE i.meeting_id = ? ORDER BY p.name, p.id`, func(i *MeetingItem, ref MeetingRef) { i.Projects = append(i.Projects, ref) })
}

// MeetingCursor is where a page of the list ended.
type MeetingCursor struct {
	StartsAt int64
	ID       string
}

// MeetingNotesFor lists what a user may read, the latest meeting first.
func (q *Queries) MeetingNotesFor(ctx context.Context, userID string, after *MeetingCursor, limit int) ([]MeetingNote, error) {
	args := []any{userID, limit}
	where := meetingReadable
	if after != nil {
		where += ` AND (m.starts_at, m.id) < (?3, ?4)`
		args = append(args, after.StartsAt, after.ID)
	}
	var out []MeetingNote
	at := map[string]int{}
	var ids []string
	if err := iter(q.q.QueryContext(ctx, `SELECT `+meetingColumns+`,
 (SELECT count(*) FROM meeting_note_items t WHERE t.meeting_id = m.id AND t.kind = 'task' AND t.done = 0)
 FROM meeting_notes m LEFT JOIN events e ON e.id = m.event_id WHERE `+where+` ORDER BY m.starts_at DESC, m.id DESC LIMIT ?2`, args...)).each(func(rows *sql.Rows) error {
		var open int
		m, err := scanMeeting(rows, &open)
		if err != nil {
			return err
		}
		m.OpenTasks = open
		at[m.ID] = len(out)
		ids, out = append(ids, m.ID), append(out, *m)
		return nil
	}); err != nil || len(out) == 0 {
		return out, err
	}
	err := iter(q.q.QueryContext(ctx, `SELECT DISTINCT i.meeting_id, e.id, e.name FROM meeting_note_items i JOIN meeting_note_item_events x ON x.item_id = i.id
 JOIN events e ON e.id = x.event_id WHERE i.meeting_id IN (SELECT value FROM json_each(?)) ORDER BY e.name, e.id`, jsonList(ids))).each(func(rows *sql.Rows) error {
		var meeting string
		var ref MeetingRef
		if err := rows.Scan(&meeting, &ref.ID, &ref.Name); err != nil {
			return err
		}
		m := &out[at[meeting]]
		m.Events = append(m.Events, ref)
		return nil
	})
	return out, err
}

// EventMeetingItem is an item of shared notes about one event.
type EventMeetingItem struct {
	Event            MeetingRef
	EventStartsAt    *string
	MeetingID, Title string
	MeetingAt        int64
	Kind, Certainty  string
	Text             string
	Owner, Due       *string
	Done             bool
}

// SharedEventItems lists what shared notes say about each event, the latest meeting first and in the
// order of the notes. Drafts and private notes are never in it, whoever asks.
func (q *Queries) SharedEventItems(ctx context.Context) ([]EventMeetingItem, error) {
	var out []EventMeetingItem
	err := iter(q.q.QueryContext(ctx, `SELECT e.id, e.name, e.starts_at, m.id, m.title, m.starts_at, i.kind, i.certainty, i.text, i.owner, i.due, i.done
 FROM meeting_note_item_events x JOIN meeting_note_items i ON i.id = x.item_id JOIN meeting_notes m ON m.id = i.meeting_id JOIN events e ON e.id = x.event_id
 WHERE m.status = 'shared' ORDER BY m.starts_at DESC, m.id DESC, i.position`)).each(func(rows *sql.Rows) error {
		var i EventMeetingItem
		err := rows.Scan(&i.Event.ID, &i.Event.Name, &i.EventStartsAt, &i.MeetingID, &i.Title, &i.MeetingAt, &i.Kind, &i.Certainty, &i.Text, &i.Owner, &i.Due, &i.Done)
		out = append(out, i)
		return err
	})
	return out, err
}

// InsertMeetingNote stores a new meeting with its attendees and items.
func (q *Queries) InsertMeetingNote(ctx context.Context, m *MeetingNote) error {
	gaps := jsonList(append([]string{}, m.Gaps...))
	if err := q.Exec(ctx, `INSERT INTO meeting_notes(id, title, starts_at, ends_at, kind, recorder_id, event_id, summary, gaps, status, restricted, recording, recording_reason,
 recording_at, text_edited, officer_start, officer_end, officer_attendees, version, created_at, updated_at, updated_by)
 VALUES(?,?,?,?,?,?,(SELECT id FROM events WHERE id = ?),?,?,?,?,?,?,?,?,?,?,?,1,?,?,?)`,
		m.ID, m.Title, m.StartsAt, m.EndsAt, m.Kind, m.RecorderID, refID(m.Event), m.Summary, gaps, m.Status, m.Restricted, m.Recording, m.RecordingReason,
		m.RecordingAt, m.TextEdited, m.OfficerStart, m.OfficerEnd, m.OfficerAttendees, m.CreatedAt, m.UpdatedAt, m.UpdatedBy); err != nil {
		return err
	}
	return q.putMeetingLists(ctx, m)
}

// SaveMeetingNote stores a changed meeting under the next version. Everything but the ID, the
// recorder and created_at is replaced.
func (q *Queries) SaveMeetingNote(ctx context.Context, m *MeetingNote) error {
	gaps := jsonList(append([]string{}, m.Gaps...))
	if err := q.Exec(ctx, `UPDATE meeting_notes SET title=?, starts_at=?, ends_at=?, kind=?, event_id=(SELECT id FROM events WHERE id = ?), summary=?, gaps=?, status=?, restricted=?,
 recording=?, recording_reason=?, recording_at=?, text_edited=?, officer_start=?, officer_end=?, officer_attendees=?, version=version+1, updated_at=?, updated_by=? WHERE id=?`,
		m.Title, m.StartsAt, m.EndsAt, m.Kind, refID(m.Event), m.Summary, gaps, m.Status, m.Restricted,
		m.Recording, m.RecordingReason, m.RecordingAt, m.TextEdited, m.OfficerStart, m.OfficerEnd, m.OfficerAttendees, m.UpdatedAt, m.UpdatedBy, m.ID); err != nil {
		return err
	}
	if err := q.Exec(ctx, `DELETE FROM meeting_note_attendees WHERE meeting_id = ?`, m.ID); err != nil {
		return err
	}
	if err := q.Exec(ctx, `DELETE FROM meeting_note_items WHERE meeting_id = ?`, m.ID); err != nil {
		return err
	}
	return q.putMeetingLists(ctx, m)
}

func refID(r *MeetingRef) *string {
	if r == nil {
		return nil
	}
	return &r.ID
}

func refIDs(refs []MeetingRef) string {
	ids := make([]string, len(refs))
	for n, r := range refs {
		ids[n] = r.ID
	}
	return jsonList(ids)
}

// putMeetingLists adds the attendees and items. An event or project that is gone is left off its item.
func (q *Queries) putMeetingLists(ctx context.Context, m *MeetingNote) error {
	if err := q.Exec(ctx, `INSERT OR IGNORE INTO meeting_note_attendees(meeting_id, user_id) SELECT ?, id FROM users WHERE id IN (SELECT value FROM json_each(?))`, m.ID, jsonList(m.Attendees)); err != nil {
		return err
	}
	for n, i := range m.Items {
		if err := q.Exec(ctx, `INSERT INTO meeting_note_items(id, meeting_id, position, kind, certainty, text, owner, due, done) VALUES(?,?,?,?,?,?,?,?,?)`, i.ID, m.ID, n, i.Kind, i.Certainty, i.Text, i.Owner, i.Due, i.Done); err != nil {
			return err
		}
		if err := q.Exec(ctx, `INSERT INTO meeting_note_item_events(item_id, event_id) SELECT ?, id FROM events WHERE id IN (SELECT value FROM json_each(?))`, i.ID, refIDs(i.Events)); err != nil {
			return err
		}
		if err := q.Exec(ctx, `INSERT INTO meeting_note_item_projects(item_id, project_id) SELECT ?, id FROM buildspace_launchpad_projects WHERE id IN (SELECT value FROM json_each(?))`, i.ID, refIDs(i.Projects)); err != nil {
			return err
		}
	}
	return nil
}

// DeleteMeetingNote deletes a meeting with all that belongs to it.
func (q *Queries) DeleteMeetingNote(ctx context.Context, id string) error {
	return q.Exec(ctx, `DELETE FROM meeting_notes WHERE id = ?`, id)
}

// PurgeMeetingDrafts deletes the drafts that nobody shared in time and says how many.
func (q *Queries) PurgeMeetingDrafts(ctx context.Context, now int64) (int, error) {
	return q.execCount(ctx, `DELETE FROM meeting_notes WHERE status = 'draft' AND created_at <= ?`, now-int64(MeetingDraftDays*24*time.Hour/time.Millisecond))
}

// searchMeetings finds meetings by title among those the viewer may read.
func (q *Queries) searchMeetings(ctx context.Context, viewerID, contains, prefix string, limit int, score func(string) int) ([]SearchHit, error) {
	var out []SearchHit
	// ?1 is the viewer in meetingReadable, so the pattern numbers differ from rankSQL's.
	title := folded("m.title")
	err := iter(q.q.QueryContext(ctx, `SELECT m.id, m.title, m.starts_at, m.status FROM meeting_notes m WHERE `+title+` LIKE ?2 ESCAPE '\' AND `+meetingReadable+`
 ORDER BY CASE WHEN `+title+` LIKE ?3 ESCAPE '\' THEN 0 ELSE 1 END, m.starts_at DESC, m.id LIMIT ?4`, viewerID, contains, prefix, limit)).each(func(rows *sql.Rows) error {
		h := SearchHit{Kind: "meeting"}
		if err := rows.Scan(&h.ID, &h.Primary, &h.Sort, &h.A); err != nil {
			return err
		}
		h.Score = score(h.Primary)
		out = append(out, h)
		return nil
	})
	return out, err
}

// MeetingPart is a part that Share wrote into an event's notes.
type MeetingPart struct{ EventID, SHA string }

func (q *Queries) MeetingParts(ctx context.Context, meetingID string) ([]MeetingPart, error) {
	var out []MeetingPart
	err := iter(q.q.QueryContext(ctx, `SELECT event_id, part_sha FROM meeting_note_parts WHERE meeting_id = ? ORDER BY added_at, event_id`, meetingID)).each(func(rows *sql.Rows) error {
		var p MeetingPart
		err := rows.Scan(&p.EventID, &p.SHA)
		out = append(out, p)
		return err
	})
	return out, err
}

func (q *Queries) AddMeetingPart(ctx context.Context, meetingID, eventID, sha string, now int64) error {
	return q.Exec(ctx, `INSERT INTO meeting_note_parts(meeting_id, event_id, part_sha, added_at) VALUES(?,?,?,?)`, meetingID, eventID, sha, now)
}

func (q *Queries) RemoveMeetingPart(ctx context.Context, meetingID, eventID string) error {
	return q.Exec(ctx, `DELETE FROM meeting_note_parts WHERE meeting_id = ? AND event_id = ?`, meetingID, eventID)
}

// LaterMeetings are the meetings after one that started at startsAt, among those with a part in the
// event's notes.
func (q *Queries) LaterMeetings(ctx context.Context, eventID string, startsAt int64) ([]string, error) {
	var out []string
	err := iter(q.q.QueryContext(ctx, `SELECT m.id FROM meeting_note_parts p JOIN meeting_notes m ON m.id = p.meeting_id WHERE p.event_id = ? AND m.starts_at > ?`, eventID, startsAt)).each(func(rows *sql.Rows) error {
		var id string
		err := rows.Scan(&id)
		out = append(out, id)
		return err
	})
	return out, err
}

// SetMeetingProgress records how far Dobby is. The version stays: it changes nothing an officer edits.
func (q *Queries) SetMeetingProgress(ctx context.Context, id, state string, reason *string, now int64) error {
	return q.Exec(ctx, `UPDATE meeting_notes SET recording = ?, recording_reason = ?, recording_at = ?, updated_at = ? WHERE id = ?`, state, reason, now, now, id)
}

// FormerMeeting holds only what an owner needs to identify and delete notes.
type FormerMeeting struct {
	ID, RecorderID, Name, Status string
	StartsAt                     int64
}

const formerMeetings = `SELECT m.id, m.recorder_id, u.name, m.status, m.starts_at
 FROM meeting_notes m JOIN users u ON u.id = m.recorder_id WHERE u.active = 0`

func (q *Queries) FormerMeetings(ctx context.Context) ([]FormerMeeting, error) {
	var out []FormerMeeting
	err := iter(q.q.QueryContext(ctx, formerMeetings+` ORDER BY m.starts_at DESC, m.id DESC`)).each(func(rows *sql.Rows) error {
		var m FormerMeeting
		if err := rows.Scan(&m.ID, &m.RecorderID, &m.Name, &m.Status, &m.StartsAt); err != nil {
			return err
		}
		out = append(out, m)
		return nil
	})
	return out, err
}

func (q *Queries) FormerMeeting(ctx context.Context, id string) (*FormerMeeting, error) {
	var m FormerMeeting
	err := q.q.QueryRowContext(ctx, formerMeetings+` AND m.id = ?`, id).Scan(&m.ID, &m.RecorderID, &m.Name, &m.Status, &m.StartsAt)
	return &m, notFound(err)
}
