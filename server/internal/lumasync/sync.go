package lumasync

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"officerdashboard/internal/luma"
	"officerdashboard/internal/lumasync/plus"
	"officerdashboard/internal/pictures"
	"officerdashboard/internal/store"
)

// Refresh schedule: every 30 minutes until the event ends, then daily for 30 days.
const (
	liveEvery  = 30 * time.Minute
	afterEvery = 24 * time.Hour
	afterFor   = 30 * 24 * time.Hour
	retryPush  = 10 * time.Minute
	passEvery  = time.Minute
	perPass    = 20
	// keepHooks is how long a webhook delivery is remembered: far past the 5 minutes a signature
	// is good for, as Luma may send a delivery again with a new signature.
	keepHooks = 7 * 24 * time.Hour
)

// NextCheck is when to read an event again, or zero to stop.
func NextCheck(now, end time.Time) time.Time {
	switch {
	case now.Before(end):
		return now.Add(liveEvery)
	case now.Before(end.Add(afterFor)):
		return now.Add(afterEvery)
	}
	return time.Time{}
}

// NextCheckTentative is NextCheck for an event with no date yet: daily for 30 days after it
// was last edited (setting a date or the link starts the window again), then zero.
func NextCheckTentative(now, edited time.Time) time.Time {
	if now.Before(edited.Add(afterFor)) {
		return now.Add(afterEvery)
	}
	return time.Time{}
}

func (s *Service) run(ctx context.Context) {
	t := time.NewTicker(passEvery)
	defer t.Stop()
	for {
		s.Pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.kick:
		}
	}
}

// Pass sends pending Plus changes, reads the statuses that are due and forgets old deliveries.
func (s *Service) Pass(ctx context.Context) {
	if err := s.d.DB.Write(ctx, func(w *store.Queries) error {
		return w.Exec(ctx, `DELETE FROM luma_webhook_events WHERE received_at < ?`, s.ms()-keepHooks.Milliseconds())
	}); err != nil {
		s.d.Log.Warn("luma: deleting old webhook deliveries failed", "error", err)
	}
	plan, err := s.Plan(ctx)
	if err != nil || plan == PlanNone {
		return
	}
	now := s.ms()
	if plan == PlanPlus {
		for _, id := range s.ids(ctx, `SELECT event_id FROM luma_links WHERE push_pending = 1 AND no_luma = 0 AND (pushed_at IS NULL OR pushed_at < ?) LIMIT ?`, now-retryPush.Milliseconds(), perPass) {
			if err := s.push(ctx, id); err != nil {
				s.d.Log.Warn("luma: sending an event failed", "event", id, "error", err)
			}
		}
		s.covers.Range(func(id, v any) bool {
			if c := v.(cover); c.retry != 0 && c.retry <= now {
				if err := s.resendCover(ctx, id.(string)); err != nil {
					s.d.Log.Warn("luma: reading an event failed", "event", id, "error", err)
				}
			}
			return true
		})
	}
	for _, id := range s.ids(ctx, `SELECT event_id FROM luma_status WHERE next_check_at <= ? ORDER BY next_check_at LIMIT ?`, now, perPass) {
		if err := s.check(ctx, id); err != nil && !errors.Is(err, ErrOff) {
			s.d.Log.Info("luma: status unavailable", "event", id, "error", err)
		}
	}
}

func (s *Service) ids(ctx context.Context, query string, args ...any) []string {
	rows, err := s.d.DB.Read().Conn().QueryContext(ctx, query, args...)
	if err != nil {
		s.d.Log.Error("luma: reading the queue failed", "error", err)
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// eventOf is the dashboard event as Luma sees it.
func (s *Service) eventOf(ctx context.Context, e *store.Event) Event {
	start, end := eventTimes(e)
	out := Event{ID: e.ID, Name: e.Name, StartsAt: start, EndsAt: end, TimeZone: s.d.TimeZone(ctx), Capacity: e.Capacity}
	if e.Location != nil {
		out.Location = *e.Location
	}
	if e.Description != nil {
		out.DescriptionMD = *e.Description
	}
	if e.LumaURL != nil {
		out.LumaURL = *e.LumaURL
	}
	if e.LumaID != nil {
		out.LumaID = *e.LumaID
	}
	if e.CoverUpdatedAt != nil {
		id := e.ID
		out.CoverAt = *e.CoverUpdatedAt
		out.CoverFailed = func(err error) {
			err = fmt.Errorf("the cover was not sent (%w)", err)
			c := cover{at: out.CoverAt, problem: short(err)}
			if !final(err) {
				c.retry = s.ms() + retryPush.Milliseconds()
			}
			s.covers.Store(id, c)
			s.d.Log.Warn("luma: sending a cover failed", "event", id, "error", err)
		}
		out.Cover = func(ctx context.Context) (string, []byte, error) {
			c, err := s.d.DB.Read().EventCover(ctx, id)
			if err != nil {
				return "", nil, err
			}
			if c.MimeType != "image/webp" {
				return c.MimeType, c.Bytes, nil
			}
			// Luma takes JPG and PNG only.
			done, err := pictures.Turn(ctx)
			if err != nil {
				return "", nil, err
			}
			defer done()
			p, err := pictures.Photo(c.MimeType, c.Bytes, 1920)
			return p.MIME, p.Bytes, err
		}
	}
	return out
}

// push creates, adopts or updates the event's Luma event. It claims the queued work through
// pushed_at: a save that queues more sets it to NULL, and that work then stays queued.
func (s *Service) push(ctx context.Context, eventID string) error {
	claim := s.ms()
	var e *store.Event
	var l link
	due := false
	if err := s.d.DB.Write(ctx, func(w *store.Queries) error {
		var err error
		if e, err = w.EventByID(ctx, eventID); err != nil {
			return err
		}
		if l, err = linkOf(ctx, w, eventID); err != nil {
			return err
		}
		if due = wantsPush(e, l); !due {
			return unqueue(ctx, w, eventID)
		}
		_, err = w.Conn().ExecContext(ctx, `UPDATE luma_links SET pushed_at = ? WHERE event_id = ?`, claim, eventID)
		return err
	}); err != nil || !due || l.noLuma {
		return err
	}
	q := s.d.DB.Read()
	plan, err := s.planOf(ctx, q)
	if err != nil || plan != PlanPlus {
		return err
	}
	p := s.provider(plan)
	ev := s.eventOf(ctx, e)
	ev.Created = func(lumaID string) error { return s.saveCreated(ctx, eventID, lumaID) }
	if s.cover(eventID).retry != 0 {
		s.covers.Delete(eventID) // this push sends it, or adopts an event that keeps its own
	}
	out := Link{EventID: eventID, LumaEventID: l.lumaID, URL: l.url}
	if l.lumaID != "" {
		ev.LumaID = l.lumaID
		if ev.Capacity == nil {
			// Luma's limit, as last read, is one the event had here: it was cleared here, so take it
			// off. A limit only Luma has stays.
			var limit sql.NullInt64
			if err := q.Conn().QueryRowContext(ctx, `SELECT (SELECT capacity FROM luma_status WHERE event_id = ?)`, eventID).Scan(&limit); err != nil {
				return err
			}
			ours, err := wasHere(ctx, q, eventID, "capacity", limit)
			if err != nil {
				return err
			}
			if ours {
				ev.Capacity = new(int64)
			}
		}
		err = p.Update(ctx, out, ev)
	}
	// Without a URL the event has no Luma event yet, or an earlier try could not read its link.
	if err == nil && out.URL == "" {
		out, err = p.Publish(ctx, ev)
	}
	now := s.ms()
	if err != nil {
		// Keep the failure (the event shows it) and the attempt time, so the next try waits
		// retryPush. A change Luma refuses for good is not tried again: the next save queues it.
		// The write commits; the send error is still returned.
		werr := s.d.DB.Write(ctx, func(w *store.Queries) error {
			_, e := w.Conn().ExecContext(ctx, `UPDATE luma_links SET sync_error = ?, pushed_at = ?, push_pending = ? WHERE event_id = ? AND pushed_at = ? AND push_pending = 1`,
				short(err), now, boolInt(!final(err)), eventID, claim)
			return e
		})
		return errors.Join(err, werr)
	}
	return s.d.DB.Write(ctx, func(w *store.Queries) error {
		cur, err := w.EventByID(ctx, eventID)
		if err != nil {
			return err
		}
		if deref(cur.LumaURL) != deref(e.LumaURL) || deref(cur.LumaID) != deref(e.LumaID) {
			return nil // linked elsewhere or unlinked meanwhile: the next push goes by that
		}
		if _, err := w.Conn().ExecContext(ctx, `UPDATE luma_links SET luma_event_id = ?, url = nullif(?, ''), push_pending = (pushed_at IS NOT ? OR url IS ''), sync_error = NULL WHERE event_id = ?`,
			out.LumaEventID, out.URL, claim, eventID); err != nil {
			return err
		}
		if err := checkSoon(ctx, w, eventID, now); err != nil || ev.Capacity == nil || l.lumaID == "" && (ev.LumaURL != "" || ev.LumaID != "") {
			return err
		}
		// The limit sent is what Luma has now (an adoption sends none), also before a status read.
		_, err = w.Conn().ExecContext(ctx, `UPDATE luma_status SET capacity = nullif(?, 0) WHERE event_id = ?`, *ev.Capacity, eventID)
		return err
	})
}

// resendCover sends a cover that failed for now, and nothing else: an edit made on Luma since stays.
func (s *Service) resendCover(ctx context.Context, eventID string) error {
	q := s.d.DB.Read()
	e, err := q.EventByID(ctx, eventID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	var l link
	if err == nil {
		if l, err = linkOf(ctx, q, eventID); err != nil {
			return err
		}
	}
	if l.lumaID == "" || l.noLuma || l.pending || l.syncError != nil || !wantsPush(e, l) || e.CoverUpdatedAt == nil {
		s.covers.Delete(eventID) // nothing to send, or the next push sends it
		return nil
	}
	ev := s.eventOf(ctx, e)
	ev.CoverOnly = true
	if err := s.provider(PlanPlus).Update(ctx, Link{EventID: eventID, LumaEventID: l.lumaID, URL: l.url}, ev); err != nil {
		ev.CoverFailed(err)
	}
	return nil
}

// final reports a failure that another try of the same change cannot mend.
func final(err error) bool {
	var refused *plus.Error
	var unusable pictures.Error
	return errors.Is(err, errBadLink) || errors.As(err, &unusable) ||
		errors.As(err, &refused) && refused.Status/100 == 4 && !slices.Contains([]int{401, 403, 408, 429}, refused.Status)
}

// saveCreated links the Luma event just made, on disk and even when ctx has ended, unless the
// event was deleted or given another Luma event meanwhile.
func (s *Service) saveCreated(ctx context.Context, eventID, lumaID string) error {
	ctx = context.WithoutCancel(ctx)
	err := s.d.DB.WriteDurable(ctx, func(w *store.Queries) error {
		res, err := w.Conn().ExecContext(ctx, `UPDATE luma_links SET luma_event_id = ? WHERE event_id = ? AND luma_event_id IS NULL
			AND EXISTS(SELECT 1 FROM events WHERE id = luma_links.event_id AND coalesce(luma_url, '') = '' AND coalesce(luma_id, '') = '')`, lumaID, eventID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 1 {
			return err
		}
		return errors.New("the event was deleted or given another Luma event meanwhile")
	})
	if err != nil {
		return fmt.Errorf("Luma made %s but it is not linked here: %w", lumaID, err)
	}
	return nil
}

func short(err error) string {
	return luma.Clip(err.Error(), 300)
}

// clipChars shortens s to at most n characters, as the dashboard's field limits count.
func clipChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// check reads one event's status (and Plus guests), saves it and fires milestones.
func (s *Service) check(ctx context.Context, eventID string) error {
	q := s.d.DB.Read()
	e, err := q.EventByID(ctx, eventID)
	if err != nil {
		return err
	}
	plan, lk, err := s.statusTarget(ctx, q, e)
	if err != nil && !errors.Is(err, ErrOff) {
		return err
	}
	if err != nil {
		return cmp.Or(s.stopReads(ctx, eventID), ErrOff)
	}
	p := s.provider(plan)
	snap, serr := p.Status(ctx, lk)
	// The guest list is a separate, larger read: its failure must not discard a good status.
	var guests []Guest
	var gerr error
	if serr == nil && plan == PlanPlus {
		guests, gerr = p.Guests(ctx, lk)
	}
	now := s.now()
	start, end := eventTimes(e)
	if serr == nil {
		if !snap.StartsAt.IsZero() {
			start = snap.StartsAt
		}
		if !snap.EndsAt.IsZero() {
			end = snap.EndsAt
		}
	}
	// A tentative event (no date on either side) is read daily for 30 days after its last
	// edit, and fires no milestones.
	tentative := start.IsZero() && end.IsZero()
	nextAt := NextCheck(now, end)
	if tentative {
		nextAt = NextCheckTentative(now, time.UnixMilli(int64(e.UpdatedAt)))
	}
	var next any
	if !nextAt.IsZero() {
		next = nextAt.UnixMilli()
	}
	var fired []string
	dropped := false
	err = s.d.DB.Write(ctx, func(w *store.Queries) error {
		// Luma may have been turned off, or the link changed, while the read ran. What it brought is
		// then of no use, and the change queued a read of its own if it needs one.
		cur, err := w.EventByID(ctx, eventID)
		if err != nil {
			return err
		}
		planNow, lkNow, err := s.statusTarget(ctx, w, cur)
		if err != nil && !errors.Is(err, ErrOff) {
			return err
		}
		if dropped = err != nil || planNow != plan || lkNow != lk; dropped {
			return nil
		}
		// A cancelled event is not read on a schedule and sends no alerts; reopening it queues a read.
		cancelled := cur.Status == "cancelled"
		if cancelled {
			next = nil
		}
		db := w.Conn()
		if serr != nil {
			_, err := db.ExecContext(ctx, `INSERT INTO luma_status(event_id, checked_at, error, next_check_at) VALUES(?,?,?,?)
				ON CONFLICT(event_id) DO UPDATE SET checked_at = excluded.checked_at, error = excluded.error, next_check_at = excluded.next_check_at`,
				eventID, now.UnixMilli(), short(serr), next)
			return err
		}
		var approval any
		if snap.ApprovalRequired != nil {
			approval = boolInt(*snap.ApprovalRequired)
		}
		var reg any
		if snap.Registration != "" {
			reg = snap.Registration
		}
		var guestsErr any
		if gerr != nil {
			guestsErr = short(gerr)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO luma_status(event_id, registered, capacity, registration, approval_required, starts_at, ends_at, ok_at, checked_at, error, guests_error, next_check_at)
			VALUES(?,?,?,?,?,?,?,?,?,NULL,?,?)
			ON CONFLICT(event_id) DO UPDATE SET registered = excluded.registered, capacity = excluded.capacity, registration = excluded.registration,
			  approval_required = excluded.approval_required, starts_at = excluded.starts_at, ends_at = excluded.ends_at, ok_at = excluded.ok_at,
			  checked_at = excluded.checked_at, error = NULL, guests_error = excluded.guests_error, next_check_at = excluded.next_check_at`,
			eventID, snap.Registered, snap.Capacity, reg, approval, stamp(snap.StartsAt), stamp(snap.EndsAt), now.UnixMilli(), now.UnixMilli(), guestsErr, next); err != nil {
			return err
		}
		if snap.Hosts != nil {
			if err := w.SetLumaHosts(ctx, eventID, snap.Hosts); err != nil {
				return err
			}
		}
		if plan == PlanPlus && gerr == nil {
			if err := s.saveGuests(ctx, w, eventID, guests); err != nil {
				return err
			}
		}
		if !tentative && !cancelled && now.Before(end) {
			var err error
			fired, err = milestonesHit(ctx, w, eventID, snap, now.UnixMilli())
			return err
		}
		return nil
	})
	if err != nil || dropped {
		return err
	}
	for _, m := range fired {
		s.alert(ctx, e, m, snap)
	}
	if gerr != nil {
		s.d.Log.Warn("luma: guest list unavailable", "event", eventID, "error", gerr)
	}
	if serr != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, serr)
	}
	return nil
}

// ErrUnavailable is a status read Luma failed, saved as such: the event shows the last good values.
var ErrUnavailable = errors.New("luma status unavailable")

// statusTarget is what an event's status is read with: the plan in force, and the page (Free) or
// the Luma event (Plus). It is ErrOff when there is nothing to read.
func (s *Service) statusTarget(ctx context.Context, q *store.Queries, e *store.Event) (string, Link, error) {
	lk := Link{EventID: e.ID}
	plan, err := s.planOf(ctx, q)
	if err != nil {
		return "", lk, err
	}
	l, err := linkOf(ctx, q, e.ID)
	if err != nil {
		return "", lk, err
	}
	switch {
	case plan == PlanPlus:
		lk.LumaEventID = l.lumaID
	case plan == PlanFree && e.LumaURL != nil:
		lk.URL = *e.LumaURL
	case plan == PlanFree:
		lk.URL = l.url
	}
	if l.noLuma || lk.LumaEventID == "" && lk.URL == "" {
		return plan, lk, ErrOff
	}
	return plan, lk, nil
}

// stopReads takes the event's next status read off, unless sync came back on for it meanwhile:
// the read that queued stays.
func (s *Service) stopReads(ctx context.Context, eventID string) error {
	return s.d.DB.Write(ctx, func(w *store.Queries) error {
		cur, err := w.EventByID(ctx, eventID)
		if err != nil {
			return err
		}
		if _, _, err := s.statusTarget(ctx, w, cur); !errors.Is(err, ErrOff) {
			return err
		}
		_, err = w.Conn().ExecContext(ctx, `UPDATE luma_status SET next_check_at = NULL WHERE event_id = ?`, eventID)
		return err
	})
}

func stamp(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// Milestones, each sent once per event.
const (
	MilestoneHalf     = "half_full"
	MilestoneSoldOut  = "sold_out"
	MilestoneWaitlist = "waitlist"
)

// AlertIDs are the Discord message ids of the milestones (Settings → Discord).
var AlertIDs = map[string]string{MilestoneHalf: "luma.half-full", MilestoneSoldOut: "luma.sold-out", MilestoneWaitlist: "luma.waitlist"}

// Reached lists the milestones a snapshot has reached.
func Reached(s *Snapshot) []string {
	var out []string
	reg, capacity := 0, 0
	if s.Registered != nil {
		reg = *s.Registered
	}
	if s.Capacity != nil {
		capacity = *s.Capacity
	}
	if capacity > 0 && reg*2 >= capacity {
		out = append(out, MilestoneHalf)
	}
	if s.Registration == RegSoldOut || s.Registration == RegWaitlist || (capacity > 0 && reg >= capacity) {
		out = append(out, MilestoneSoldOut)
	}
	if s.Registration == RegWaitlist {
		out = append(out, MilestoneWaitlist)
	}
	return out
}

// milestonesHit records the milestones reached for the first time.
func milestonesHit(ctx context.Context, w *store.Queries, eventID string, snap *Snapshot, now int64) ([]string, error) {
	var fired []string
	for _, m := range Reached(snap) {
		res, err := w.Conn().ExecContext(ctx, `INSERT OR IGNORE INTO luma_milestones(event_id, milestone, fired_at) VALUES(?,?,?)`, eventID, m, now)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			fired = append(fired, m)
		}
	}
	return fired, nil
}

func (s *Service) alert(ctx context.Context, e *store.Event, m string, snap *Snapshot) {
	counts := ""
	if snap.Registered != nil && snap.Capacity != nil {
		counts = fmt.Sprintf(" (%d of %d)", *snap.Registered, *snap.Capacity)
	}
	var msg string
	switch m {
	case MilestoneHalf:
		msg = "Luma: " + e.Name + " is half full" + counts + "."
	case MilestoneSoldOut:
		msg = "Luma: " + e.Name + " is sold out" + counts + "."
	case MilestoneWaitlist:
		msg = "Luma: " + e.Name + " opened its waitlist" + counts + "."
	}
	id := AlertIDs[m]
	s.d.Alerts.AlertFor(ctx, id, id+":"+e.ID, msg)
}

// saveGuests replaces the event's Plus guests, matches them to members by email, and
// attaches them to the event's attendance (event_guests) like an import. A guest Delete erased
// keeps counting here, without their name and email.
func (s *Service) saveGuests(ctx context.Context, w *store.Queries, eventID string, guests []Guest) error {
	db := w.Conn()
	members, err := w.MemberMatches(ctx)
	if err != nil {
		return err
	}
	anonymous, err := erasedGuests(ctx, w, eventID, guests)
	if err != nil {
		return err
	}
	undone, err := undoneCheckIns(ctx, w, eventID, guests)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM luma_guests WHERE event_id = ?`, eventID); err != nil {
		return err
	}
	now := s.ms()
	seen := map[string]bool{}
	for _, g := range guests {
		if g.ID == "" || g.Email == "" || seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		if email, ok := anonymous[g.ID]; ok {
			g.Email, g.Name = email, ""
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO luma_guests(event_id, guest_id, email, name, status, registered_at, checked_in_at, member_id, updated_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			eventID, g.ID, g.Email, nullStr(g.Name), g.Status, nullStr(g.RegisteredAt), nullStr(g.CheckedInAt), memberOf(members, g.Email), now); err != nil {
			return err
		}
	}
	return attachGuests(ctx, w, eventID, guests, undone, now)
}

// undoneCheckIns are the ids of the guests Luma had as checked in and no longer does, when the
// attendance has that same check-in. One that came from elsewhere since (a CSV) is not Luma's to
// take back. A guest without tickets keeps the time luma_guests has. Call it before that changes.
func undoneCheckIns(ctx context.Context, w *store.Queries, eventID string, guests []Guest) (map[string]bool, error) {
	out := map[string]bool{}
	for i, g := range guests {
		if g.CheckedInAt != "" {
			continue
		}
		var was sql.NullString
		if err := w.Conn().QueryRowContext(ctx, `SELECT checked_in_at FROM luma_guests WHERE event_id = ? AND guest_id = ?`, eventID, g.ID).Scan(&was); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if g.NoTickets {
			guests[i].CheckedInAt = was.String
			continue
		}
		at := luma.Millis(was.String)
		if at == nil {
			continue
		}
		var same bool
		if err := w.Conn().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM event_guests WHERE event_id = ?1 AND luma_guest_id = ?2 AND checked_in_at = ?3)
			OR EXISTS(SELECT 1 FROM event_guest_addresses WHERE event_id = ?1 AND luma_guest_id = ?2 AND checked_in_at = ?3)`, eventID, g.ID, *at).Scan(&same); err != nil {
			return nil, err
		}
		if same {
			out[g.ID] = true
		}
	}
	return out, nil
}

// erasedGuests maps the guests Delete erased to the address the event's list has for them.
func erasedGuests(ctx context.Context, w *store.Queries, eventID string, guests []Guest) (map[string]string, error) {
	ids := make([]string, 0, len(guests))
	for _, g := range guests {
		ids = append(ids, g.ID)
	}
	erased, err := w.ErasedGuests(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for id := range erased {
		if out[id], err = w.AnonymousLumaEmail(ctx, eventID, id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func memberOf(members map[string]store.MemberMatch, email string) any {
	if m, ok := members[store.Fold(email)]; ok {
		return m.PersonID
	}
	return nil
}

// attachGuests sends Plus guests through the matcher the CSV import uses. undone are the guests
// whose check-in was taken back (undoneCheckIns).
func attachGuests(ctx context.Context, w *store.Queries, eventID string, guests []Guest, undone map[string]bool, now int64) error {
	in := make([]store.GuestIn, 0, len(guests))
	done := map[string]bool{}
	for _, g := range guests {
		if g.Email == "" || done[g.Email] {
			continue
		}
		done[g.Email] = true
		gid, status := g.ID, g.Status
		row := store.GuestIn{Email: g.Email, LumaGuestID: &gid, ApprovalStatus: &status, RegisteredAt: luma.Millis(g.RegisteredAt)}
		if !g.NoTickets {
			row.CheckedInAt = luma.Millis(g.CheckedInAt)
		}
		if g.Name != "" {
			name := g.Name
			row.Name = &name
		}
		if undone[g.ID] {
			row.Clear = []string{"checkedInAt"}
		}
		in = append(in, row)
	}
	_, err := w.AttachGuests(ctx, eventID, in, store.GuestSource{Kind: store.SourceAPI}, now)
	return err
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// history appends an event history entry written by Luma (no officer acted).
func history(ctx context.Context, w *store.Queries, action, eventID string, before, after any, now int64) error {
	b, _ := json.Marshal(before)
	a, _ := json.Marshal(after)
	bs, as := string(b), string(a)
	return w.InsertAudit(ctx, store.AuditEntry{ID: newID(), Action: action, EntityType: "event", EntityID: &eventID, BeforeJSON: &bs, AfterJSON: &as, CreatedAt: store.Ms(now)})
}

// wasHere says whether an event's field had this value here since its link last changed, by the
// event's history.
func wasHere(ctx context.Context, q *store.Queries, eventID, field string, value any) (bool, error) {
	var was bool
	err := q.Conn().QueryRowContext(ctx, `WITH h AS (SELECT rowid AS n, before_json AS b, after_json AS a FROM audit_log WHERE entity_type = 'event' AND entity_id = ? AND action = 'event.updated')
		SELECT EXISTS(SELECT 1 FROM h WHERE json_extract(b, '$.' || ?) = ? AND n > coalesce((SELECT max(n) FROM h
			WHERE json_extract(b, '$.lumaUrl') IS NOT json_extract(a, '$.lumaUrl') OR json_extract(b, '$.lumaId') IS NOT json_extract(a, '$.lumaId')), 0))`, eventID, field, value).Scan(&was)
	return was, err
}
