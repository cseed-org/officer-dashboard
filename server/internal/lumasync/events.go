package lumasync

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
)

// View is the Luma block of an event's detail.
type View struct {
	Plan             string       `json:"plan"`
	NoLuma           bool         `json:"noLuma"`
	URL              *string      `json:"url"`
	LumaEventID      *string      `json:"lumaEventId"`
	Registered       *int         `json:"registered"`
	Capacity         *int         `json:"capacity"`
	Registration     *string      `json:"registration"`
	ApprovalRequired *bool        `json:"approvalRequired"`
	Phase            *string      `json:"phase"`
	CheckedAt        *int64       `json:"checkedAt"`
	OkAt             *int64       `json:"okAt"`
	Unavailable      bool         `json:"unavailable"`
	SyncError        *string      `json:"syncError"`
	GuestsError      *string      `json:"guestsError"`
	Guests           *GuestCounts `json:"guests"`
}

// GuestCounts are a Plus event's guests by status. Registered is the guests holding a spot
// (approved, including checked in), the same meaning as View.Registered.
type GuestCounts struct {
	Registered int `json:"registered"`
	Approved   int `json:"approved"`
	Pending    int `json:"pending"`
	Waitlist   int `json:"waitlist"`
	Declined   int `json:"declined"`
	CheckedIn  int `json:"checkedIn"`
}

// CheckNew returns a problem with a new event, for the lumaUrl field, or "". On Free it needs its
// Luma link unless it is No Luma.
func (s *Service) CheckNew(ctx context.Context, q *store.Queries, noLuma bool, lumaURL string) (string, error) {
	plan, err := s.planOf(ctx, q)
	if err != nil || plan != PlanFree || noLuma || lumaURL != "" {
		return "", err
	}
	return "Paste the event's Luma link, or choose No Luma", nil
}

// Saved records the No Luma choice and queues Luma work, inside the save's transaction.
// The caller runs Kick once it commits.
func (s *Service) Saved(ctx context.Context, w *store.Queries, eventID string, noLuma *bool) error {
	db := w.Conn()
	if noLuma != nil {
		if _, err := db.ExecContext(ctx, `INSERT INTO luma_links(event_id, no_luma) VALUES(?, ?)
			ON CONFLICT(event_id) DO UPDATE SET no_luma = excluded.no_luma`, eventID, boolInt(*noLuma)); err != nil {
			return err
		}
	}
	plan, err := s.planOf(ctx, w)
	if err != nil || plan == PlanNone {
		return err
	}
	e, err := w.EventByID(ctx, eventID)
	if err != nil {
		return err
	}
	l, err := linkOf(ctx, w, eventID)
	if err != nil || l.noLuma {
		return err
	}
	now := s.ms()
	if plan == PlanPlus {
		if !wantsPush(e, l) {
			err = unqueue(ctx, w, eventID)
		} else {
			// Linking keeps Luma's details, so an edit saved while the event waits for its link has to
			// follow: an empty url says so to push.
			edit := (l.pending || l.syncError != nil) && l.lumaID == "" && (e.LumaURL != nil || e.LumaID != nil)
			_, err = db.ExecContext(ctx, `INSERT INTO luma_links(event_id, push_pending) VALUES(?, 1)
				ON CONFLICT(event_id) DO UPDATE SET push_pending = 1, pushed_at = NULL, url = iif(?, '', url)`, eventID, edit)
		}
		if err != nil {
			return err
		}
	}
	if plan == PlanFree && (e.LumaURL != nil || l.url != "") || plan == PlanPlus && l.lumaID != "" {
		return checkSoon(ctx, w, eventID, now)
	}
	return nil
}

// Edited is Saved after a change of an event: it queues work only when the save changed something Luma
// gets, or No Luma or the status. Saving the officers' notes sends nothing, so it can't put older
// values back over a change made on Luma that hasn't arrived here. Any save queues again what Luma
// refused, and an event it never got that isn't over. was is the event before the save.
func (s *Service) Edited(ctx context.Context, w *store.Queries, was *store.Event, noLuma *bool) error {
	e, err := w.EventByID(ctx, was.ID)
	if err != nil {
		return err
	}
	l, err := linkOf(ctx, w, was.ID)
	if err != nil {
		return err
	}
	if noLuma != nil && *noLuma != l.noLuma || lumaDiffers(was, e) {
		return s.Saved(ctx, w, was.ID, noLuma)
	}
	plan, err := s.planOf(ctx, w)
	if err != nil {
		return err
	}
	if plan == PlanPlus && !l.noLuma && wantsPush(e, l) {
		_, end := eventTimes(e)
		switch {
		case l.lumaID == "" && !s.now().Before(end): // notes on a past event make no new Luma event
		case l.lumaID == "" || l.syncError != nil:
			// Not Saved: it says an edit has to follow the link, and Luma's details are to stay. One that
			// waits is left as it is: queued anew during its try, it would be sent again after the link.
			if _, err := w.Conn().ExecContext(ctx, `INSERT INTO luma_links(event_id, push_pending) VALUES(?, 1)
				ON CONFLICT(event_id) DO UPDATE SET push_pending = 1, pushed_at = NULL WHERE push_pending = 0`, was.ID); err != nil {
				return err
			}
		default:
			s.retryCover(e)
		}
	}
	_, err = w.Conn().ExecContext(ctx, `UPDATE luma_links SET edited_at = ?, notes_at = ? WHERE event_id = ?`, editedAt(was, l), int64(e.UpdatedAt), was.ID)
	return err
}

// lumaDiffers says whether two versions of an event differ in what Luma gets of it, in its link or
// in its status.
func lumaDiffers(a, b *store.Event) bool {
	aStart, aEnd := eventTimes(a)
	bStart, bEnd := eventTimes(b)
	return a.Name != b.Name || !aStart.Equal(bStart) || !aEnd.Equal(bEnd) || deref(a.Location) != deref(b.Location) || a.Status != b.Status ||
		!same(a.Capacity, b.Capacity) || !same(a.CoverUpdatedAt, b.CoverUpdatedAt) || !same(a.LumaDescription, b.LumaDescription) ||
		!same(a.LumaURL, b.LumaURL) || !same(a.LumaID, b.LumaID)
}

func same[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

// editedAt is when the event last changed for Luma, in milliseconds: its last save, or the one
// before when only the notes were saved since.
func editedAt(e *store.Event, l link) int64 {
	if l.editedAt != nil && l.notesAt != nil && *l.notesAt == int64(e.UpdatedAt) {
		return *l.editedAt
	}
	return int64(e.UpdatedAt)
}

// Relinked drops what waits for the event's old link when the save changed the link, so no edit
// goes to the other Luma event, and the figures read from the old page, unless Plus reads a linked
// Luma event. Milestones stay: each is sent once per event. was is the event before the save. Call
// it before Saved.
func (s *Service) Relinked(ctx context.Context, w *store.Queries, was *store.Event) error {
	if _, err := w.Conn().ExecContext(ctx, `UPDATE luma_links SET push_pending = 0, url = NULL, sync_error = NULL WHERE event_id = ? AND luma_event_id IS NULL
		AND EXISTS(SELECT 1 FROM events WHERE id = luma_links.event_id AND (luma_url IS NOT ? OR luma_id IS NOT ?))`, was.ID, was.LumaURL, was.LumaID); err != nil {
		return err
	}
	plan, err := s.planOf(ctx, w)
	if err != nil {
		return err
	}
	_, err = w.Conn().ExecContext(ctx, `DELETE FROM luma_status WHERE event_id = ?1 AND EXISTS(SELECT 1 FROM events WHERE id = ?1 AND luma_url IS NOT ?2)
		AND NOT (?3 AND EXISTS(SELECT 1 FROM luma_links WHERE event_id = ?1 AND luma_event_id IS NOT NULL))`, was.ID, was.LumaURL, plan == PlanPlus)
	return err
}

// wantsPush says whether Plus sends the event to Luma: a published event, or one that is on Luma
// already. Never one without a date, and never a cancelled one: what is on Luma then stays up until
// an officer cancels it there.
func wantsPush(e *store.Event, l link) bool {
	return e.StartsAt != "" && e.Status != "cancelled" && (e.Status == "published" || l.lumaID != "")
}

// unqueue drops a push that waits or was refused, with the error of its last try.
func unqueue(ctx context.Context, w *store.Queries, eventID string) error {
	_, err := w.Conn().ExecContext(ctx, `UPDATE luma_links SET push_pending = 0, sync_error = NULL WHERE event_id = ?`, eventID)
	return err
}

// UnlinkPublishes reports whether taking out the event's pasted link makes Luma Plus publish a new
// Luma event: Saved queues a published event, and without a link or an id there is none to adopt.
func (s *Service) UnlinkPublishes(ctx context.Context, q *store.Queries, e *store.Event) (bool, error) {
	plan, err := s.planOf(ctx, q)
	if err != nil || plan != PlanPlus || e.Status != "published" || e.StartsAt == "" || e.LumaID != nil {
		return false, err
	}
	l, err := linkOf(ctx, q, e.ID)
	return err == nil && !l.noLuma && l.lumaID == "", err
}

func checkSoon(ctx context.Context, w *store.Queries, eventID string, now int64) error {
	_, err := w.Conn().ExecContext(ctx, `INSERT INTO luma_status(event_id, next_check_at) VALUES(?, ?)
		ON CONFLICT(event_id) DO UPDATE SET next_check_at = excluded.next_check_at`, eventID, now)
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

type link struct {
	noLuma      bool
	lumaID, url string
	pending     bool
	syncError   *string
	pushedAt    *int64
	// notesAt is the last save that changed nothing for Luma, editedAt the save before it (editedAt).
	editedAt, notesAt *int64
	found             bool
}

func linkOf(ctx context.Context, q *store.Queries, eventID string) (link, error) {
	var l link
	var id, u sql.NullString
	var pending int
	err := q.Conn().QueryRowContext(ctx, `SELECT no_luma, luma_event_id, url, push_pending, sync_error, pushed_at, edited_at, notes_at FROM luma_links WHERE event_id = ?`, eventID).
		Scan(&l.noLuma, &id, &u, &pending, &l.syncError, &l.pushedAt, &l.editedAt, &l.notesAt)
	if errors.Is(err, sql.ErrNoRows) {
		return l, nil
	}
	l.lumaID, l.url, l.pending, l.found = id.String, u.String, pending == 1, true
	return l, err
}

// View is the event's Luma block.
func (s *Service) View(ctx context.Context, q *store.Queries, e *store.Event) (*View, error) {
	plan, err := s.planOf(ctx, q)
	if err != nil {
		return nil, err
	}
	v := &View{Plan: plan}
	l, err := linkOf(ctx, q, e.ID)
	if err != nil {
		return nil, err
	}
	v.NoLuma, v.SyncError = l.noLuma, l.syncError
	// On Free the card links the pasted page, the one that is read.
	switch {
	case plan == PlanFree && e.LumaURL != nil, l.url == "":
		v.URL = e.LumaURL
	default:
		v.URL = &l.url
	}
	if l.lumaID != "" {
		v.LumaEventID = &l.lumaID
	}
	if plan == PlanNone || l.noLuma {
		return v, nil
	}
	if c := s.cover(e.ID); plan == PlanPlus && l.syncError == nil && !l.pending && wantsPush(e, l) && c.problem != "" && e.CoverUpdatedAt != nil && c.at == *e.CoverUpdatedAt {
		v.SyncError = &c.problem
	}
	var reg, phaseStart, phaseEnd, lastErr, guestsErr sql.NullString
	var registered, capacity, approval sql.NullInt64
	err = q.Conn().QueryRowContext(ctx, `SELECT registered, capacity, registration, approval_required, starts_at, ends_at, ok_at, checked_at, error, guests_error FROM luma_status WHERE event_id = ?`, e.ID).
		Scan(&registered, &capacity, &reg, &approval, &phaseStart, &phaseEnd, &v.OkAt, &v.CheckedAt, &lastErr, &guestsErr)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if registered.Valid {
		n := int(registered.Int64)
		v.Registered = &n
	}
	if capacity.Valid {
		n := int(capacity.Int64)
		v.Capacity = &n
	}
	if reg.Valid {
		v.Registration = &reg.String
	}
	if approval.Valid {
		b := approval.Int64 == 1
		v.ApprovalRequired = &b
	}
	v.Unavailable = lastErr.Valid
	if guestsErr.Valid {
		v.GuestsError = &guestsErr.String
	}
	start, end := eventTimes(e)
	if t, err := time.Parse(time.RFC3339, phaseStart.String); err == nil {
		start = t
	}
	if t, err := time.Parse(time.RFC3339, phaseEnd.String); err == nil {
		end = t
	}
	if !start.IsZero() {
		p := phase(s.now(), start, end)
		v.Phase = &p
	}
	if plan == PlanPlus && l.lumaID != "" {
		c, err := guestCounts(ctx, q, e.ID)
		if err != nil {
			return nil, err
		}
		v.Guests = c
	}
	return v, nil
}

// eventTimes are the dashboard's start and end (end: start plus two hours when unset).
func eventTimes(e *store.Event) (start, end time.Time) {
	if e.StartsAt == "" {
		return
	}
	start, _ = luma.ParseInstant(e.StartsAt)
	if e.EndsAt != nil {
		end, _ = luma.ParseInstant(*e.EndsAt)
	}
	if end.IsZero() && !start.IsZero() {
		end = start.Add(2 * time.Hour)
	}
	return
}

func phase(now, start, end time.Time) string {
	switch {
	case now.Before(start):
		return "upcoming"
	case now.Before(end):
		return "live"
	}
	return "ended"
}

func guestCounts(ctx context.Context, q *store.Queries, eventID string) (*GuestCounts, error) {
	rows, err := q.Conn().QueryContext(ctx, `SELECT status, checked_in_at IS NOT NULL, count(*) FROM luma_guests WHERE event_id = ? GROUP BY 1, 2`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	c := &GuestCounts{}
	for rows.Next() {
		var status string
		var in bool
		var n int
		if err := rows.Scan(&status, &in, &n); err != nil {
			return nil, err
		}
		switch status {
		case "approved":
			c.Approved += n
		case "pending_approval":
			c.Pending += n
		case "waitlist":
			c.Waitlist += n
		case "declined":
			c.Declined += n
		}
		if in {
			c.CheckedIn += n
		}
	}
	// Registered means holding a spot, as on the status card: approved, checked in or not.
	c.Registered = c.Approved
	return c, rows.Err()
}

// GuestRow is one guest in the Plus guest panel.
type GuestRow struct {
	ID           string  `json:"id"`
	Email        string  `json:"email"`
	Name         *string `json:"name"`
	Status       string  `json:"status"`
	RegisteredAt *string `json:"registeredAt"`
	CheckedInAt  *string `json:"checkedInAt"`
	MemberID     *string `json:"memberId"`
}

// Guests lists a Plus event's guests as last synced. An event with No Luma has none, also when it
// was on Luma before.
func (s *Service) Guests(ctx context.Context, q *store.Queries, eventID string) ([]GuestRow, *GuestCounts, error) {
	plan, err := s.planOf(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	l, err := linkOf(ctx, q, eventID)
	if err != nil {
		return nil, nil, err
	}
	if plan != PlanPlus || l.noLuma || l.lumaID == "" {
		return nil, nil, ErrOff
	}
	rows, err := q.Conn().QueryContext(ctx, `SELECT guest_id, email, name, status, registered_at, checked_in_at, member_id FROM luma_guests
		WHERE event_id = ? ORDER BY CASE status WHEN 'pending_approval' THEN 0 WHEN 'waitlist' THEN 1 WHEN 'approved' THEN 2 ELSE 3 END, registered_at, email`, eventID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := []GuestRow{}
	for rows.Next() {
		var g GuestRow
		if err := rows.Scan(&g.ID, &g.Email, &g.Name, &g.Status, &g.RegisteredAt, &g.CheckedInAt, &g.MemberID); err != nil {
			return nil, nil, err
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	c, err := guestCounts(ctx, q, eventID)
	return out, c, err
}

// ErrNoGuest means the guest is not on the event.
var ErrNoGuest = errors.New("that guest is not on this event")

// SetGuest approves or declines a guest on Luma, then saves the new status. request is the
// caller's check and audit row, written right before the call: Luma emails the guest.
func (s *Service) SetGuest(ctx context.Context, eventID, guestID, status string, request func(w *store.Queries) error) error {
	q := s.d.DB.Read()
	plan, err := s.planOf(ctx, q)
	if err != nil {
		return err
	}
	l, err := linkOf(ctx, q, eventID)
	if err != nil {
		return err
	}
	if plan != PlanPlus || l.noLuma || l.lumaID == "" {
		return ErrOff
	}
	var n int
	if err := q.Conn().QueryRowContext(ctx, `SELECT count(*) FROM luma_guests WHERE event_id = ? AND guest_id = ?`, eventID, guestID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNoGuest
	}
	if err := s.d.DB.Write(ctx, request); err != nil {
		return err
	}
	if err := s.provider(plan).SetGuest(ctx, Link{EventID: eventID, LumaEventID: l.lumaID}, guestID, status); err != nil {
		return err
	}
	return s.d.DB.Write(ctx, func(w *store.Queries) error {
		now := s.ms()
		db := w.Conn()
		// Registered counts the approved guests: it moves with the decision until the next read.
		if _, err := db.ExecContext(ctx, `UPDATE luma_status SET registered = registered + ?1 - (SELECT status = 'approved' FROM luma_guests WHERE event_id = ?2 AND guest_id = ?3) WHERE event_id = ?2`,
			boolInt(status == "approved"), eventID, guestID); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `UPDATE luma_guests SET status = ?, updated_at = ? WHERE event_id = ? AND guest_id = ?`, status, now, eventID, guestID); err != nil {
			return err
		}
		// The attendance copy (event_guests) changes with it, as a webhook would.
		g := Guest{ID: guestID, Status: status}
		var name, registered, checkedIn sql.NullString
		if err := db.QueryRowContext(ctx, `SELECT email, name, registered_at, checked_in_at FROM luma_guests WHERE event_id = ? AND guest_id = ?`, eventID, guestID).
			Scan(&g.Email, &name, &registered, &checkedIn); err != nil {
			return err
		}
		g.Name, g.RegisteredAt, g.CheckedInAt = name.String, registered.String, checkedIn.String
		return attachGuests(ctx, w, eventID, []Guest{g}, nil, now)
	})
}

// ErrTooSoon means the event was refreshed less than a minute ago.
var ErrTooSoon = errors.New("refreshed less than a minute ago")

// Refresh reads the event's status now (the Refresh button), at most once a minute.
func (s *Service) Refresh(ctx context.Context, eventID string) error {
	s.refreshMu.Lock()
	now := s.now()
	if t, ok := s.refreshed[eventID]; ok && now.Sub(t) < time.Minute {
		s.refreshMu.Unlock()
		return ErrTooSoon
	}
	// Entries only matter for a minute: drop the old ones so the map stays small.
	for id, t := range s.refreshed {
		if now.Sub(t) >= time.Minute {
			delete(s.refreshed, id)
		}
	}
	s.refreshed[eventID] = now
	s.refreshMu.Unlock()
	return s.check(ctx, eventID)
}
