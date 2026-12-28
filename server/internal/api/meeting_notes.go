package api

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/meetingnotes"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Meeting notes (docs/meeting-notes.md): an officer's browser session only, never an agent. A meeting
// the caller may not read is a 404, whoever they are. What Share does is in meeting_share.go, and what
// Dobby may do in dobby_meeting_notes.go.

const (
	meetingTitleMax   = 200
	meetingSummaryMax = 4000
	meetingItemMax    = 500 // characters in an item's text
	meetingWordsMax   = 100 // in who does it and by when
	meetingGapMax     = 300
	// Dobby's first result goes below what an officer wrote, so together they can be twice Dobby's limit.
	// An officer's save may keep what is there and never go past it.
	meetingItemsMax, dobbyItemsMax = 200, 100
	meetingGapsMax, dobbyGapsMax   = 40, 20
	meetingRefsMax                 = 20 // events, and projects, of one item
	meetingPeopleMax               = 200
	meetingLongest                 = 24 * time.Hour
)

type meetingRefDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type meetingItemDTO struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Certainty string          `json:"certainty"`
	Text      string          `json:"text"`
	Owner     *string         `json:"owner"`
	Due       *string         `json:"due"`
	Done      bool            `json:"done"`
	Events    []meetingRefDTO `json:"events"`
	Projects  []meetingRefDTO `json:"projects"`
}

// meetingListItem is a meeting in the list. Mine: the caller is its recorder.
type meetingListItem struct {
	ID              string          `json:"id"`
	Title           string          `json:"title"`
	StartsAt        string          `json:"startsAt"`
	EndsAt          *string         `json:"endsAt"`
	Kind            string          `json:"kind"`
	Status          string          `json:"status"`
	Mine            bool            `json:"mine"`
	Recorder        UserSummary     `json:"recorder"`
	Events          []meetingRefDTO `json:"events"`
	OpenTasks       int             `json:"openTasks"`
	Restricted      bool            `json:"restricted"`
	Recording       *string         `json:"recording"`
	RecordingReason *string         `json:"recordingReason"`
	DeletesAt       *string         `json:"deletesAt"`
}

type meetingDetail struct {
	ReadOnly bool `json:"readOnly"`
	meetingListItem
	Event     *meetingRefDTO   `json:"event"`
	Attendees []UserSummary    `json:"attendees"`
	Summary   string           `json:"summary"`
	Gaps      []string         `json:"gaps"`
	Items     []meetingItemDTO `json:"items"`
	Version   int64            `json:"version"`
	CreatedAt string           `json:"createdAt"`
	UpdatedAt string           `json:"updatedAt"`
	UpdatedBy *UserSummary     `json:"updatedBy"`
}

func meetingRefs(refs []store.MeetingRef) []meetingRefDTO {
	out := make([]meetingRefDTO, len(refs))
	for i, r := range refs {
		out[i] = meetingRefDTO(r)
	}
	return out
}

// person is somebody as other officers see them; an account that is gone has no name.
func (p *peopleIndex) person(id string) UserSummary {
	if u := p.users[id]; u != nil {
		return userSummary(u)
	}
	return UserSummary{ID: id, Name: "Unknown"}
}

func (c *Ctx) meetingListView(people *peopleIndex, m *store.MeetingNote) meetingListItem {
	state, reason := m.Progress(c.S.nowMs())
	return meetingListItem{ID: m.ID, Title: m.Title, StartsAt: isoMs(m.StartsAt), EndsAt: isoPtr(m.EndsAt), Kind: m.Kind, Status: m.Status,
		Mine: m.RecorderID == c.User.ID, Recorder: people.person(m.RecorderID), Events: meetingRefs(m.Events), OpenTasks: m.OpenTasks,
		Restricted: m.Restricted, Recording: state, RecordingReason: reason, DeletesAt: isoPtr(m.DeletesAt())}
}

func (c *Ctx) meetingView(ctx context.Context, q *store.Queries, m *store.MeetingNote) (*meetingDetail, error) {
	people, err := loadPeople(ctx, q)
	if err != nil {
		return nil, err
	}
	out := &meetingDetail{meetingListItem: c.meetingListView(people, m), Attendees: []UserSummary{}, Summary: m.Summary, Gaps: append([]string{}, m.Gaps...),
		Items: []meetingItemDTO{}, Version: m.Version, CreatedAt: isoMs(m.CreatedAt), UpdatedAt: isoMs(m.UpdatedAt)}
	if m.Status == store.MeetingPrivate {
		recorder := people.users[m.RecorderID]
		out.ReadOnly = recorder == nil || !recorder.Active
	}
	if m.Event != nil {
		ref := meetingRefDTO(*m.Event)
		out.Event = &ref
	}
	for _, id := range m.Attendees {
		out.Attendees = append(out.Attendees, people.person(id))
	}
	slices.SortFunc(out.Attendees, func(a, b UserSummary) int {
		return cmp.Or(strings.Compare(store.Fold(a.Name), store.Fold(b.Name)), strings.Compare(a.ID, b.ID))
	})
	if m.UpdatedBy != nil {
		by := people.person(*m.UpdatedBy)
		out.UpdatedBy = &by
	}
	seen := map[string]bool{}
	for _, i := range m.Items {
		out.Items = append(out.Items, meetingItemDTO{ID: i.ID, Kind: i.Kind, Certainty: i.Certainty, Text: i.Text, Owner: i.Owner, Due: i.Due, Done: i.Done,
			Events: meetingRefs(i.Events), Projects: meetingRefs(i.Projects)})
		if i.Kind == "task" && !i.Done {
			out.OpenTasks++
		}
		for _, e := range i.Events {
			if !seen[e.ID] {
				seen[e.ID] = true
				out.Events = append(out.Events, meetingRefDTO(e))
			}
		}
	}
	return out, nil
}

// notesOfficer is the caller: a signed-in officer, not an agent acting for one.
func (c *Ctx) notesOfficer() (*store.User, error) {
	if c.Agent != "" {
		return nil, forbidden("Meeting notes are read and written in the dashboard, not by an agent")
	}
	return c.officer()
}

// meetingIn reads a meeting for the caller. One they may not read is as good as missing.
func (c *Ctx) meetingIn(q *store.Queries, id string) (*store.MeetingNote, error) {
	m, err := q.MeetingNote(c.Context(), id)
	if err == nil && !m.ReadableBy(c.User.ID) {
		return nil, store.ErrNotFound
	}
	return m, err
}

// refusedMeeting is a 409 that says in details.reason what is in the way.
func refusedMeeting(reason, message string) *APIError {
	return &APIError{Status: 409, Code: "conflict", Message: message, Details: map[string]any{"reason": reason}}
}

func (c *Ctx) meetingNotesList() error {
	u, err := c.notesOfficer()
	if err != nil {
		return err
	}
	var cursor string
	var limit int
	if err := c.query(func(r *validate.Reader) { cursor, limit = pageQuery(r) }); err != nil {
		return err
	}
	var after *store.MeetingCursor
	if cursor != "" {
		at, id, err := parseCursor(cursor)
		if err != nil {
			return err
		}
		after = &store.MeetingCursor{StartsAt: at, ID: id}
	}
	q := c.S.db.Read()
	list, err := q.MeetingNotesFor(c.Context(), u.ID, after, limit+1)
	if err != nil {
		return err
	}
	people, err := loadPeople(c.Context(), q)
	if err != nil {
		return err
	}
	out := page[meetingListItem]{Items: []meetingListItem{}}
	if len(list) > limit {
		list = list[:limit]
		next := cursorKey(list[limit-1].StartsAt, list[limit-1].ID)
		out.NextCursor = &next
	}
	for i := range list {
		out.Items = append(out.Items, c.meetingListView(people, &list[i]))
	}
	writeJSON(c.W, 200, out)
	return nil
}

func (c *Ctx) meetingNoteGet() error {
	if _, err := c.notesOfficer(); err != nil {
		return err
	}
	q := c.S.db.Read()
	m, err := c.meetingIn(q, c.R.PathValue("id"))
	if err != nil {
		return err
	}
	return c.writeMeeting(q, m)
}

func (c *Ctx) writeMeeting(q *store.Queries, m *store.MeetingNote) error {
	out, err := c.meetingView(c.Context(), q, m)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"meeting": out})
	return nil
}

// meetingInput is what an officer writes in the form: all of it, every time.
type meetingInput struct {
	title, kind, summary, eventID string
	startsAt                      int64
	endsAt                        *int64
	attendees, gaps               []string
	items                         []store.MeetingItem
	version                       int64
}

func instant(s string) int64 {
	t, _ := luma.ParseInstant(s) // the reader checked its form
	return t.UnixMilli()
}

// readMeetingTimes reads startsAt and endsAt, nil when they aren't sent.
func readMeetingTimes(r *validate.Reader, req bool) (startsAt, endsAt *int64) {
	if at := r.Str("startsAt", validate.S{Req: req, Format: "datetime"}); at.V != "" {
		ms := instant(at.V)
		startsAt = &ms
	}
	if at := r.Str("endsAt", validate.S{Null: true, Format: "datetime"}); at.Has() && at.V != "" {
		ms := instant(at.V)
		endsAt = &ms
	}
	return startsAt, endsAt
}

func meetingTimesFit(startsAt int64, endsAt *int64) bool {
	return endsAt == nil || *endsAt >= startsAt && *endsAt-startsAt <= meetingLongest.Milliseconds()
}

func readMeetingTitle(r *validate.Reader) string {
	t := r.Str("title", validate.S{Req: true, Trim: true, Min: 1, Max: meetingTitleMax})
	line := meetingnotes.OneLine(t.V)
	if line == "" && t.V != "" {
		r.Issues.Add("title", "Write a title")
	}
	return line
}

func readMeetingItems(r *validate.Reader, max int, officer bool) []store.MeetingItem {
	out := []store.MeetingItem{}
	r.Objects("items", true, max, func(n int, sub *validate.Reader) {
		i := store.MeetingItem{ID: auth.UUID()}
		if officer {
			i.ID = cmp.Or(sub.Str("id", validate.S{Max: 64}).V, i.ID)
			i.Done = sub.Bool("done", false)
		}
		i.Kind = sub.Str("kind", validate.S{Req: true, Enum: []string{"decision", "update", "task"}}).V
		i.Certainty = sub.Str("certainty", validate.S{Req: true, Enum: []string{"decided", "proposed", "unclear"}}).V
		plain := meetingnotes.OneLine
		if !officer { // a link said in Discord would stand in an event's notes for everyone to click
			plain = meetingnotes.WithoutAddresses
		}
		text := sub.Str("text", validate.S{Req: true, Trim: true, Min: 1, Max: meetingItemMax}).V
		if i.Text = plain(text); i.Text == "" && meetingnotes.OneLine(text) != "" {
			i.Text = "(web address)"
		}
		words := func(key string) *string {
			if v := plain(sub.Str(key, validate.S{Null: true, Max: meetingWordsMax}).V); v != "" {
				return &v
			}
			return nil
		}
		i.Owner, i.Due = words("owner"), words("due")
		i.Done = i.Done && i.Kind == "task"
		refs := func(key string) (out []store.MeetingRef) {
			for _, id := range sub.Strings(key, false, 0, meetingRefsMax, nil, 64) {
				out = append(out, store.MeetingRef{ID: id})
			}
			return out
		}
		i.Events, i.Projects = refs("eventIds"), refs("projectIds")
		if i.Text == "" { // control characters only, or refused above
			i.Text = "-"
		}
		out = append(out, i)
	})
	return out
}

func readMeetingGaps(r *validate.Reader, max int) []string {
	out := []string{}
	for _, g := range r.Strings("gaps", false, 0, max, nil, meetingGapMax) {
		if g = meetingnotes.OneLine(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

func readMeeting(r *validate.Reader, create bool) meetingInput {
	in := meetingInput{title: readMeetingTitle(r), kind: r.Str("kind", validate.S{Req: true, Enum: []string{"in_person", "discord", "written"}}).V,
		summary: strings.TrimSpace(r.Str("summary", validate.S{HasDef: true, Max: meetingSummaryMax}).V),
		eventID: r.Str("eventId", validate.S{Null: true, Max: 64}).V, attendees: r.Strings("attendeeIds", true, 0, meetingPeopleMax, nil, 64),
		gaps: readMeetingGaps(r, meetingGapsMax+dobbyGapsMax), items: readMeetingItems(r, meetingItemsMax+dobbyItemsMax, true)}
	startsAt, endsAt := readMeetingTimes(r, true)
	if startsAt != nil {
		in.startsAt, in.endsAt = *startsAt, endsAt
		if !meetingTimesFit(in.startsAt, endsAt) {
			r.Issues.Add("endsAt", "The end is before the start, or more than 24 hours after it")
		}
	}
	if !create {
		in.version = r.Int("version", validate.I{Req: true, Min: validate.Lo(1)}).V
	}
	slices.Sort(in.attendees)
	in.attendees = slices.Compact(in.attendees)
	return in
}

// fits refuses more items or gaps than notes may have, when the officer added some.
func (in meetingInput) fits(m *store.MeetingNote) error {
	if len(in.items) > max(meetingItemsMax, len(m.Items)) || len(in.gaps) > max(meetingGapsMax, len(m.Gaps)) {
		return badRequest("Notes hold at most 200 items and 40 gaps")
	}
	return nil
}

// apply puts what the officer wrote into m, and remembers what is theirs from now on.
func (in meetingInput) apply(m *store.MeetingNote) {
	ids := map[string]bool{}
	for _, i := range m.Items {
		ids[i.ID] = true
	}
	for n := range in.items { // an ID names an item of this meeting, once, or it is a new one
		if id := in.items[n].ID; !ids[id] {
			in.items[n].ID = auth.UUID()
		} else {
			ids[id] = false
		}
	}
	if in.summary != m.Summary || !slices.Equal(in.gaps, m.Gaps) || !sameItems(in.items, m.Items) {
		m.TextEdited = true
	}
	m.OfficerStart = m.OfficerStart || in.startsAt != m.StartsAt
	m.OfficerEnd = m.OfficerEnd || !samePtr(in.endsAt, m.EndsAt)
	m.OfficerAttendees = m.OfficerAttendees || !sameSet(in.attendees, m.Attendees)
	m.Title, m.Kind, m.Summary, m.StartsAt, m.EndsAt, m.Attendees, m.Gaps, m.Items = in.title, in.kind, in.summary, in.startsAt, in.endsAt, in.attendees, in.gaps, in.items
	m.Event = nil
	if in.eventID != "" {
		m.Event = &store.MeetingRef{ID: in.eventID}
	}
}

func samePtr[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func refIDs(refs []store.MeetingRef) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.ID
	}
	return out
}

func sameItems(a, b []store.MeetingItem) bool {
	return slices.EqualFunc(a, b, func(a, b store.MeetingItem) bool {
		return a.Kind == b.Kind && a.Certainty == b.Certainty && a.Text == b.Text && a.Done == b.Done && samePtr(a.Owner, b.Owner) && samePtr(a.Due, b.Due) &&
			sameSet(refIDs(a.Events), refIDs(b.Events)) && sameSet(refIDs(a.Projects), refIDs(b.Projects))
	})
}

// meetingPeopleOK refuses attendees who aren't active officers. Those already on the meeting may stay.
func (c *Ctx) meetingPeopleOK(q *store.Queries, ids, already []string) error {
	for _, id := range ids {
		if slices.Contains(already, id) {
			continue
		}
		u, err := q.UserByID(c.Context(), id)
		if errors.Is(err, store.ErrNotFound) || err == nil && !u.Active {
			return badRequest("Someone you added isn't an active officer")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *Ctx) meetingNoteCreate() error {
	u, err := c.notesOfficer()
	if err != nil {
		return err
	}
	var in meetingInput
	if err := c.jsonBody(func(r *validate.Reader) { in = readMeeting(r, true) }); err != nil {
		return err
	}
	if in.kind == "discord" {
		return badRequest("Only Dobby adds meetings from Discord")
	}
	now := c.S.nowMs()
	m := &store.MeetingNote{ID: auth.UUID(), RecorderID: u.ID, Status: store.MeetingDraft, CreatedAt: now, UpdatedAt: now, UpdatedBy: &u.ID}
	if err := in.fits(m); err != nil {
		return err
	}
	in.apply(m)
	// An empty in-person draft waits for its recording, maybe for days: Dobby then says when it really began.
	if m.Kind == "in_person" && m.EndsAt == nil && !m.TextEdited {
		m.OfficerStart = false
	}
	// No audit entry: nobody but its recorder learns that a draft exists.
	if err := c.officerWrite(func(w *store.Queries) error {
		if err := c.meetingPeopleOK(w, m.Attendees, nil); err != nil {
			return err
		}
		return w.InsertMeetingNote(c.Context(), m)
	}); err != nil {
		return err
	}
	return c.writeMeetingByID(m.ID)
}

func (c *Ctx) writeMeetingByID(id string) error {
	q := c.S.db.Read()
	m, err := c.meetingIn(q, id)
	if err != nil {
		return err
	}
	return c.writeMeeting(q, m)
}

const meetingChanged = "Someone changed these notes since you opened them"

func (c *Ctx) meetingNoteSave() error {
	if _, err := c.notesOfficer(); err != nil {
		return err
	}
	var in meetingInput
	if err := c.jsonBody(func(r *validate.Reader) { in = readMeeting(r, false) }); err != nil {
		return err
	}
	id := c.R.PathValue("id")
	readers := false
	if err := c.officerWrite(func(w *store.Queries) error {
		m, err := c.meetingIn(w, id)
		if err != nil {
			return err
		}
		if m.Status == store.MeetingPrivate {
			recorder, err := w.UserByID(c.Context(), m.RecorderID)
			if err != nil {
				return err
			}
			if !recorder.Active {
				return forbidden("These private notes are read-only")
			}
		}
		if m.Version != in.version {
			return refusedMeeting("changed", meetingChanged)
		}
		if in.kind != m.Kind && (in.kind == "discord" || m.Kind == "discord") {
			return badRequest("A meeting from Discord stays one")
		}
		if err := in.fits(m); err != nil {
			return err
		}
		before := *m
		if m.Status == store.MeetingPrivate && !sameSet(in.attendees, m.Attendees) {
			if m.RecorderID != c.User.ID {
				return forbidden("Only who wrote these notes can change who reads them")
			}
			readers = true
		}
		if err := c.meetingPeopleOK(w, in.attendees, m.Attendees); err != nil {
			return err
		}
		in.apply(m)
		m.UpdatedAt, m.UpdatedBy = c.S.nowMs(), &c.User.ID
		if err := w.SaveMeetingNote(c.Context(), m); err != nil {
			return err
		}
		return c.auditMeetingSave(w, &before, m, readers)
	}); err != nil {
		return err
	}
	if readers {
		c.S.meetingReadersChanged(id)
	}
	return c.writeMeetingByID(id)
}

// auditMeetingSave records a save of shared or private notes: sizes, never text, and for private ones
// who was let in or shut out.
func (c *Ctx) auditMeetingSave(w *store.Queries, before, after *store.MeetingNote, readers bool) error {
	if after.Status == store.MeetingDraft {
		return nil
	}
	if readers {
		slices.Sort(before.Attendees)
		if err := c.audit(c.Context(), w, "meeting_note.readers_changed", "meeting_note", after.ID, map[string]any{"attendeeIds": before.Attendees}, map[string]any{"attendeeIds": after.Attendees}); err != nil {
			return err
		}
	}
	return c.audit(c.Context(), w, "meeting_note.updated", "meeting_note", after.ID, meetingSnapshot(before), meetingSnapshot(after))
}

func meetingSnapshot(m *store.MeetingNote) map[string]any {
	return map[string]any{"status": m.Status, "items": len(m.Items), "attendees": len(m.Attendees)}
}

// meetingReadersChanged takes a meeting away at once from open tabs whose person may no longer read it.
func (s *Server) meetingReadersChanged(id string) {
	if s.typing != nil {
		s.typing.Recheck("note:" + id)
	}
}

type eventMeetingLine struct {
	Kind      string  `json:"kind"`
	Certainty string  `json:"certainty"`
	Text      string  `json:"text"`
	Owner     *string `json:"owner"`
	Due       *string `json:"due"`
	MeetingID string  `json:"meetingId"`
	Title     string  `json:"title"`
	At        string  `json:"at"`
}

type eventMeetings struct {
	Event    meetingRefDTO `json:"event"`
	StartsAt *string       `json:"startsAt"`
	// Updates are the latest decisions and updates, without the one in Decision.
	Updates       []eventMeetingLine `json:"updates"`
	Decision      *eventMeetingLine  `json:"decision"`
	OpenTasks     []eventMeetingLine `json:"openTasks"`
	OpenTaskCount int                `json:"openTaskCount"`
}

const (
	eventUpdatesShown = 3
	eventTasksShown   = 20
)

// meetingNoteEvents sums up each event that shared notes talk about. It is a query over those notes:
// nothing is written for it, and drafts and private notes are never in it.
func (c *Ctx) meetingNoteEvents() error {
	if _, err := c.notesOfficer(); err != nil {
		return err
	}
	rows, err := c.S.db.Read().SharedEventItems(c.Context())
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"events": eventSummaries(rows)})
	return nil
}

// eventSummaries takes rows from the latest meeting to the oldest. Within a meeting, what was said
// later counts as newer.
func eventSummaries(rows []store.EventMeetingItem) []*eventMeetings {
	out := []*eventMeetings{}
	byID := map[string]*eventMeetings{}
	for start := 0; start < len(rows); {
		end := start
		for end < len(rows) && rows[end].MeetingID == rows[start].MeetingID {
			end++
		}
		for n := end - 1; n >= start; n-- {
			r := rows[n]
			e := byID[r.Event.ID]
			if e == nil {
				e = &eventMeetings{Event: meetingRefDTO(r.Event), StartsAt: r.EventStartsAt, Updates: []eventMeetingLine{}, OpenTasks: []eventMeetingLine{}}
				byID[r.Event.ID], out = e, append(out, e)
			}
			line := eventMeetingLine{r.Kind, r.Certainty, r.Text, r.Owner, r.Due, r.MeetingID, r.Title, isoMs(r.MeetingAt)}
			switch {
			case r.Kind == "task":
				if r.Done {
					continue
				}
				if e.OpenTaskCount++; len(e.OpenTasks) < eventTasksShown {
					e.OpenTasks = append(e.OpenTasks, line)
				}
			case r.Kind == "decision" && r.Certainty == "decided" && e.Decision == nil:
				e.Decision = &line
			case len(e.Updates) < eventUpdatesShown:
				e.Updates = append(e.Updates, line)
			}
		}
		start = end
	}
	return out
}

// PurgeMeetingDrafts deletes the drafts that nobody shared within 30 days.
func (s *Server) PurgeMeetingDrafts(ctx context.Context) error {
	return s.db.Write(ctx, func(w *store.Queries) error {
		n, err := w.PurgeMeetingDrafts(ctx, s.nowMs())
		if err == nil && n > 0 {
			s.log.Info("deleted meeting drafts nobody shared", "count", n)
		}
		return err
	})
}

// MeetingDraftsHourly runs PurgeMeetingDrafts now and every hour until ctx ends.
func (s *Server) MeetingDraftsHourly(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := s.PurgeMeetingDrafts(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("deleting old meeting drafts failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
