package lumasync

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"officerdashboard/internal/luma"
	"officerdashboard/internal/lumasync/plus"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

const maxHook = 1 << 20

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func writeHook(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"result": msg})
}

// hook receives Luma's webhook (POST /api/hooks/luma). Each delivery is signed with the
// secret saved when Settings registered the webhook; anything unsigned is refused.
func (s *Service) hook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxHook+1))
	if err != nil || len(body) > maxHook {
		writeHook(w, http.StatusRequestEntityTooLarge, "too large")
		return
	}
	secret, _, _, _ := s.d.Dir.Read(managed.LumaWebhookSecret)
	if secret == "" {
		secret = s.d.Host(managed.LumaWebhookSecret)
	}
	at, err := plus.Verify(strings.TrimSpace(secret), r.Header.Get(plus.SignatureHeader), body, s.now())
	if err != nil {
		writeHook(w, http.StatusUnauthorized, "bad signature")
		return
	}
	id := strings.TrimSpace(r.Header.Get("Webhook-Id"))
	if id == "" || len(id) > 200 {
		sum := sha256.Sum256([]byte(r.Header.Get(plus.SignatureHeader)))
		id = "sig-" + hex.EncodeToString(sum[:12])
	}
	var env struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil || env.Type == "" {
		writeHook(w, http.StatusBadRequest, "not a Luma webhook")
		return
	}
	outcome, err := s.Apply(r.Context(), id, env.Type, env.Data, at)
	if err != nil {
		s.d.Log.Error("luma: webhook failed", "type", env.Type, "error", err)
		writeHook(w, http.StatusInternalServerError, "failed")
		return
	}
	s.Kick()
	writeHook(w, http.StatusOK, outcome)
}

// hookEvent is the part of a webhook's event the dashboard reads.
type hookEvent struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	StartAt       string   `json:"start_at"`
	EndAt         string   `json:"end_at"`
	DescriptionMD *string  `json:"description_md"`
	MaxCapacity   *float64 `json:"max_capacity"`
	GeoAddress    *struct {
		Address     string  `json:"address"`
		FullAddress *string `json:"full_address"`
	} `json:"geo_address_json"`
}

// Apply handles one verified delivery once: a repeat of the same Webhook-Id is skipped, and so is
// one of the same signed time and content under another id (the id is not signed).
func (s *Service) Apply(ctx context.Context, deliveryID, typ string, data json.RawMessage, signed time.Time) (string, error) {
	now := s.ms()
	sum := sha256.Sum256(fmt.Appendf(nil, "%d.%s.%s", signed.Unix(), typ, data))
	signedID := "signed-" + hex.EncodeToString(sum[:16])
	outcome := ""
	err := s.d.DB.Write(ctx, func(w *store.Queries) error {
		db := w.Conn()
		var seen int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM luma_webhook_events WHERE id IN (?, ?)`, deliveryID, signedID).Scan(&seen); err != nil {
			return err
		}
		if seen > 0 {
			outcome = "duplicate"
			return nil
		}
		var eventID string
		plan, err := s.planOf(ctx, w)
		if err != nil {
			return err
		}
		switch {
		case plan != PlanPlus:
			outcome = "plan is not Plus"
		case typ == "event.updated" || typ == "event.canceled":
			var ev hookEvent
			if err := json.Unmarshal(data, &ev); err != nil {
				return err
			}
			eventID, outcome, err = s.applyEvent(ctx, w, typ, ev, signed, now)
		case typ == "guest.registered" || typ == "guest.updated":
			var g plus.Guest
			if err := json.Unmarshal(data, &g); err != nil {
				return err
			}
			eventID, outcome, err = s.applyGuest(ctx, w, g, now)
		default:
			outcome = "ignored"
		}
		if err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, `INSERT INTO luma_webhook_events(id, type, event_id, received_at, outcome) VALUES(?1,?3,nullif(?4, ''),?5,?6), (?2,?3,nullif(?4, ''),?5,?6)`,
			deliveryID, signedID, typ, eventID, now, outcome)
		return err
	})
	return outcome, err
}

func eventForLuma(ctx context.Context, w *store.Queries, lumaID string) (string, error) {
	var id string
	err := w.Conn().QueryRowContext(ctx, `SELECT event_id FROM luma_links WHERE luma_event_id = ? AND no_luma = 0`, lumaID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// applyEvent brings a change made on Luma into the dashboard. The later write wins: a
// dashboard edit saved after Luma's change, still waiting to be sent or refused, is kept and sent to
// Luma again. Either way the event's history records it.
func (s *Service) applyEvent(ctx context.Context, w *store.Queries, typ string, ev hookEvent, signed time.Time, now int64) (string, string, error) {
	id, err := eventForLuma(ctx, w, ev.ID)
	if err != nil || id == "" {
		return "", "unknown event", err
	}
	e, err := w.EventByID(ctx, id)
	if err != nil {
		return id, "", err
	}
	if typ == "event.canceled" {
		if e.Status == "cancelled" {
			return id, "unchanged", nil
		}
		if int64(e.UpdatedAt) > signed.UnixMilli() {
			// The dashboard's edit is newer: it keeps its status. There is nothing to send, an update
			// does not bring back an event cancelled on Luma.
			return id, "dashboard newer", history(ctx, w, "event.luma_conflict", id, map[string]any{"status": e.Status}, map[string]any{"status": "cancelled", "source": "luma", "kept": "dashboard"}, now)
		}
		if err := w.UpdateEvent(ctx, id, store.EventPatch{Status: store.Opt[string]{Set: true, V: "cancelled"}}, now); err != nil {
			return id, "", err
		}
		if err := history(ctx, w, "event.updated", id, map[string]any{"status": e.Status}, map[string]any{"status": "cancelled", "source": "luma"}, now); err != nil {
			return id, "", err
		}
		if err := unqueue(ctx, w, id); err != nil {
			return id, "", err
		}
		return id, "cancelled", s.changed(ctx, w, id)
	}
	patch, before, after := diffEvent(e, ev)
	if patch.Location.Set && deref(e.Location) == "" {
		// Luma's API cannot take an address off: one cleared here stays there, and is no change.
		cleared, err := wasHere(ctx, w, id, "location", patch.Location.V)
		if err != nil {
			return id, "", err
		}
		if cleared {
			patch.Location = store.Opt[string]{}
			delete(before, "location")
			delete(after, "location")
		}
	}
	if len(after) == 0 {
		return id, "unchanged", checkSoon(ctx, w, id, now)
	}
	l, err := linkOf(ctx, w, id)
	if err != nil {
		return id, "", err
	}
	if l.pending || l.syncError != nil || int64(e.UpdatedAt) > signed.UnixMilli() {
		// The dashboard's edit is newer, or Luma does not have it yet (it waits, or was refused) and
		// this may be the echo of an earlier one: keep it and send it to Luma again.
		if _, err := w.Conn().ExecContext(ctx, `UPDATE luma_links SET push_pending = 1, pushed_at = NULL WHERE event_id = ? AND push_pending = 0`, id); err != nil {
			return id, "", err
		}
		after["source"], after["kept"] = "luma", "dashboard"
		return id, "dashboard newer", history(ctx, w, "event.luma_conflict", id, before, after, now)
	}
	if err := w.UpdateEvent(ctx, id, patch, now); err != nil {
		return id, "", err
	}
	after["source"] = "luma"
	if err := history(ctx, w, "event.updated", id, before, after, now); err != nil {
		return id, "", err
	}
	if err := checkSoon(ctx, w, id, now); err != nil {
		return id, "", err
	}
	return id, "updated", s.changed(ctx, w, id)
}

func (s *Service) changed(ctx context.Context, w *store.Queries, id string) error {
	if s.d.Changed == nil {
		return nil
	}
	return s.d.Changed(ctx, w, id)
}

// diffEvent is the patch that brings e to Luma's values, with the fields before and after. Luma's text
// goes into the Luma description only, never into the officers' notes.
func diffEvent(e *store.Event, ev hookEvent) (store.EventPatch, map[string]any, map[string]any) {
	var p store.EventPatch
	before, after := map[string]any{}, map[string]any{}
	if name := clipChars(ev.Name, 200); name != "" && name != e.Name {
		p.Name = store.Opt[string]{Set: true, V: name}
		before["name"], after["name"] = e.Name, name
	}
	start, end := eventTimes(e)
	if t, err := time.Parse(time.RFC3339, ev.StartAt); err == nil && !t.Equal(start) {
		v := luma.ISO(t)
		p.StartsAt = store.Opt[string]{Set: true, V: v}
		before["startsAt"], after["startsAt"] = e.StartsAt, v
	}
	if t, err := time.Parse(time.RFC3339, ev.EndAt); err == nil && !t.Equal(end) {
		v := luma.ISO(t)
		p.EndsAt = store.Opt[string]{Set: true, V: v}
		before["endsAt"], after["endsAt"] = e.EndsAt, v
	}
	if ev.DescriptionMD != nil {
		if v := clipChars(*ev.DescriptionMD, 5000); strings.TrimSpace(v) != strings.TrimSpace(deref(e.LumaDescription)) {
			p.LumaDescription = store.Opt[string]{Set: true, V: v}
			before["lumaDescription"], after["lumaDescription"] = e.LumaDescription, v
		}
	}
	if ev.MaxCapacity != nil && *ev.MaxCapacity >= 1 && (e.Capacity == nil || *e.Capacity != int64(*ev.MaxCapacity)) {
		v := int64(*ev.MaxCapacity)
		p.Capacity = store.Opt[int64]{Set: true, V: v}
		before["capacity"], after["capacity"] = e.Capacity, v
	}
	if ev.GeoAddress != nil {
		addr := strings.TrimSpace(ev.GeoAddress.Address)
		if ev.GeoAddress.FullAddress != nil && strings.TrimSpace(*ev.GeoAddress.FullAddress) != "" {
			addr = strings.TrimSpace(*ev.GeoAddress.FullAddress)
		}
		addr = luma.Clip(addr, 200)
		if addr != "" && addr != deref(e.Location) {
			p.Location = store.Opt[string]{Set: true, V: addr}
			before["location"], after["location"] = e.Location, addr
		}
	}
	return p, before, after
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// applyGuest saves one guest's registration or change. Of a guest Delete erased it saves only the
// status and times.
func (s *Service) applyGuest(ctx context.Context, w *store.Queries, g plus.Guest, now int64) (string, string, error) {
	if g.Event == nil || g.ID == "" || g.Email == "" {
		return "", "ignored", nil
	}
	id, err := eventForLuma(ctx, w, g.Event.ID)
	if err != nil || id == "" {
		return "", "unknown event", err
	}
	guest := guestOf(g)
	anonymous, err := erasedGuests(ctx, w, id, []Guest{guest})
	if err != nil {
		return id, "", err
	}
	email, erased := anonymous[guest.ID]
	if erased {
		guest.Email, guest.Name = email, ""
	}
	members, err := w.MemberMatches(ctx)
	if err != nil {
		return id, "", err
	}
	guests := []Guest{guest}
	undone, err := undoneCheckIns(ctx, w, id, guests)
	if err != nil {
		return id, "", err
	}
	guest = guests[0]
	if _, err := w.Conn().ExecContext(ctx, `INSERT INTO luma_guests(event_id, guest_id, email, name, status, registered_at, checked_in_at, member_id, updated_at) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(event_id, guest_id) DO UPDATE SET email = excluded.email, name = excluded.name, status = excluded.status, registered_at = excluded.registered_at,
		  checked_in_at = excluded.checked_in_at, member_id = excluded.member_id, updated_at = excluded.updated_at`,
		id, guest.ID, guest.Email, nullStr(guest.Name), guest.Status, nullStr(guest.RegisteredAt), nullStr(guest.CheckedInAt), memberOf(members, guest.Email), now); err != nil {
		return id, "", err
	}
	if err := attachGuests(ctx, w, id, guests, undone, now); err != nil {
		return id, "", err
	}
	if erased {
		return id, "erased guest", checkSoon(ctx, w, id, now)
	}
	return id, "guest saved", checkSoon(ctx, w, id, now)
}
