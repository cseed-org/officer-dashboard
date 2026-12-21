package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"officerdashboard/internal/lumasync"
	"officerdashboard/internal/lumasync/plus"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// newLuma builds the Luma integration. Its plan is read from the database each time, so
// Settings can switch it without a restart.
func (s *Server) newLuma() *lumasync.Service {
	d := lumasync.Deps{DB: s.db, Alerts: s.cfg.Alerts, Log: s.log, Now: s.cfg.Now, AppURL: s.cfg.AppURL,
		Provider: s.cfg.LumaProvider, PlusBase: s.cfg.LumaPlusBase, PlusHTTP: s.cfg.LumaHTTP, FreeHTTP: s.cfg.LumaHTTP,
		TimeZone: func(ctx context.Context) string { return s.clubZone(ctx).String() },
		Changed: func(ctx context.Context, w *store.Queries, id string) error {
			if err := s.projectOrgEvent(ctx, w, id); err != nil {
				return err
			}
			s.kickOrgCalendar()
			return nil
		}}
	if cn := s.cfg.Connections; cn != nil {
		d.Dir = cn.Dir
		d.Host = func(key string) string { return cn.Host[key] }
	}
	return lumasync.New(d)
}

// StartLuma runs the Luma worker (status reads, Plus sync, milestone alerts) until ctx ends.
// WaitBackgroundFor waits for it.
func (s *Server) StartLuma(ctx context.Context) {
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		s.luma.Run(ctx)
	}()
}

// lumaFail turns a Luma error into an answer the officer can act on.
func lumaFail(err error) error {
	var pe *plus.Error
	switch {
	case errors.Is(err, lumasync.ErrOff):
		return conflict("The Luma plan in Settings does not include this")
	case errors.Is(err, lumasync.ErrNoGuest):
		return notFoundErr("That guest is not on this event")
	case errors.Is(err, lumasync.ErrTooSoon):
		return fail(http.StatusTooManyRequests, "rate_limited", "Refreshed less than a minute ago")
	case errors.Is(err, lumasync.ErrNoKey), errors.Is(err, lumasync.ErrNoPublicURL):
		return badRequest(err.Error())
	case errors.As(err, &pe):
		return fail(http.StatusBadGateway, "internal", pe.Error())
	}
	return err
}

func (c *Ctx) lumaSettings(q *store.Queries) error {
	st, err := c.S.luma.Settings(c.Context(), q)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"settings": st})
	return nil
}

func (c *Ctx) lumaSettingsGet() error {
	q := c.S.db.Read()
	if _, err := c.canManageConnections(q); err != nil {
		return err
	}
	return c.lumaSettings(q)
}

func (c *Ctx) lumaSettingsPut() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	var plan validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) {
		plan = r.Str("plan", validate.S{Req: true, Enum: lumasync.Plans})
	}); err != nil {
		return err
	}
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.canManageConnections(w); err != nil {
			return err
		}
		old, err := c.S.luma.SetPlan(ctx, w, plan.V, c.User.ID)
		if err != nil || old == plan.V {
			return err
		}
		return c.audit(ctx, w, "luma.plan", "settings", "luma", map[string]any{"plan": old}, map[string]any{"plan": plan.V})
	})
	if err != nil {
		return err
	}
	c.S.luma.Kick()
	return c.lumaSettings(c.S.db.Read())
}

// lumaKeyPut saves the Plus API key. The answer and the audit log never contain it.
func (c *Ctx) lumaKeyPut() error {
	if err := c.lumaKeyOwner(c.S.db.Read()); err != nil {
		return err
	}
	var key validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) {
		key = r.Str("apiKey", validate.S{Req: true, Trim: true, Min: 1, Max: 500})
	}); err != nil {
		return err
	}
	if c.S.cfg.Connections == nil || !c.S.cfg.Connections.Dir.Configured() {
		return conflict("This install cannot save keys: MANAGED_SECRETS_DIR is not set. Set LUMA_API_KEY_FILE on the host instead")
	}
	if err := c.S.luma.SaveKey(c.Context(), key.V, c.lumaKeyCommit("luma.key_saved", nil, map[string]any{"key": "saved"})); err != nil {
		if strings.HasPrefix(err.Error(), "Paste") {
			return badRequest(err.Error())
		}
		return err
	}
	c.S.luma.Kick()
	return c.lumaSettings(c.S.db.Read())
}

// lumaCommit is what a Luma settings change runs in its write transaction before anything
// else: the permission check, again, and the audit row.
func (c *Ctx) lumaCommit(action string, before, after any) func(w *store.Queries) error {
	return func(w *store.Queries) error {
		if _, err := c.canManageConnections(w); err != nil {
			return err
		}
		return c.audit(c.Context(), w, action, "settings", "luma", before, after)
	}
}

// lumaKeyOwner admits an owner in a browser session: like the keys in Settings → Connections,
// the Luma key is pasted and removed by an owner only.
func (c *Ctx) lumaKeyOwner(q *store.Queries) error {
	if _, err := c.canManageConnections(q); err != nil {
		return err
	}
	_, err := c.ownerIn(q)
	return err
}

// lumaKeyCommit is lumaCommit for the key: the owner check runs again too.
func (c *Ctx) lumaKeyCommit(action string, before, after any) func(w *store.Queries) error {
	commit := c.lumaCommit(action, before, after)
	return func(w *store.Queries) error {
		if _, err := c.ownerIn(w); err != nil {
			return err
		}
		return commit(w)
	}
}

func (c *Ctx) lumaKeyDelete() error {
	if err := c.lumaKeyOwner(c.S.db.Read()); err != nil {
		return err
	}
	if c.S.cfg.Connections == nil || !c.S.cfg.Connections.Dir.Configured() {
		return conflict("This install has no saved keys")
	}
	if err := c.S.luma.RemoveKey(c.Context(), c.lumaKeyCommit("luma.key_removed", map[string]any{"key": "saved"}, nil)); err != nil {
		return err
	}
	c.S.luma.Kick()
	return c.lumaSettings(c.S.db.Read())
}

// lumaTest is the Test button: one cheap authenticated call to Luma.
func (c *Ctx) lumaTest() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	if err := c.connectionLimit(); err != nil {
		return err
	}
	msg, err := c.S.luma.TestKey(c.Context())
	if err != nil {
		writeJSON(c.W, 200, map[string]any{"ok": false, "message": err.Error()})
		return nil
	}
	writeJSON(c.W, 200, map[string]any{"ok": true, "message": msg})
	return nil
}

// lumaWebhook registers the webhook with Luma and saves its signing secret.
func (c *Ctx) lumaWebhook() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	if err := c.connectionLimit(); err != nil {
		return err
	}
	if c.S.cfg.Connections == nil || !c.S.cfg.Connections.Dir.Configured() {
		return conflict("This install cannot save the webhook secret: MANAGED_SECRETS_DIR is not set")
	}
	if err := c.S.luma.RegisterWebhook(c.Context(), c.User.ID,
		c.lumaCommit("luma.webhook_replacing", map[string]any{"webhook": "registered"}, map[string]any{"webhook": "replacing"}),
		c.lumaCommit("luma.webhook", nil, map[string]any{"webhook": "registered"})); err != nil {
		return lumaFail(err)
	}
	return c.lumaSettings(c.S.db.Read())
}

func (c *Ctx) lumaEvent() (*store.Event, error) {
	if _, err := c.officer(); err != nil {
		return nil, err
	}
	e, err := c.S.db.Read().EventByID(c.Context(), c.R.PathValue("id"))
	if err != nil {
		return nil, notFoundErr("Record not found")
	}
	return e, nil
}

// eventLumaRefresh reads the event's Luma status now. A read that fails still answers 200:
// the block then says "Luma status unavailable" with the last good values.
func (c *Ctx) eventLumaRefresh() error {
	e, err := c.lumaEvent()
	if err != nil {
		return err
	}
	ctx := c.Context()
	if err := c.S.luma.Refresh(ctx, e.ID); err != nil && !errors.Is(err, lumasync.ErrUnavailable) {
		return lumaFail(err)
	}
	q := c.S.db.Read()
	if e, err = q.EventByID(ctx, e.ID); err != nil {
		return err
	}
	v, err := c.S.luma.View(ctx, q, e)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"luma": v})
	return nil
}

func (c *Ctx) eventLumaGuests() error {
	e, err := c.lumaEvent()
	if err != nil {
		return err
	}
	rows, counts, err := c.S.luma.Guests(c.Context(), c.S.db.Read(), e.ID)
	if err != nil {
		return lumaFail(err)
	}
	writeJSON(c.W, 200, map[string]any{"guests": rows, "counts": counts})
	return nil
}

// eventLumaGuestSet approves or declines a guest on Luma. Luma emails the guest.
func (c *Ctx) eventLumaGuestSet() error {
	e, err := c.lumaEvent()
	if err != nil {
		return err
	}
	var status validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) {
		status = r.Str("status", validate.S{Req: true, Enum: []string{"approved", "declined"}})
	}); err != nil {
		return err
	}
	ctx := c.Context()
	guest := c.R.PathValue("guestId")
	if err := c.S.luma.SetGuest(ctx, e.ID, guest, status.V, func(w *store.Queries) error {
		if u, err := w.UserByID(ctx, c.User.ID); err != nil || !u.Active {
			return forbidden("Account inactive")
		}
		return c.audit(ctx, w, "event.luma_guest", "event", e.ID, nil, map[string]any{"guestId": guest, "requested": status.V})
	}); err != nil {
		return lumaFail(err)
	}
	rows, counts, err := c.S.luma.Guests(ctx, c.S.db.Read(), e.ID)
	if err != nil {
		return lumaFail(err)
	}
	writeJSON(c.W, 200, map[string]any{"guests": rows, "counts": counts})
	return nil
}
