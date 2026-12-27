package lumasync

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/lumasync/plus"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

// Settings is Settings → Luma. The key itself is never in it.
type Settings struct {
	Plan              string  `json:"plan"` // the owner's choice; Free when none was saved
	EffectivePlan     string  `json:"effectivePlan"`
	PlanReason        string  `json:"planReason"` // chosen | default | no_key
	KeySaved          bool    `json:"keySaved"`
	KeySavedAt        *int64  `json:"keySavedAt"`
	KeyFromHost       bool    `json:"keyFromHost"`
	CanSaveKey        bool    `json:"canSaveKey"`
	WebhookRegistered bool    `json:"webhookRegistered"`
	WebhookURL        string  `json:"webhookUrl"`
	UpdatedAt         *int64  `json:"updatedAt"`
	UpdatedBy         *string `json:"updatedBy"`
}

func (s *Service) Settings(ctx context.Context, q *store.Queries) (Settings, error) {
	var out Settings
	var webhook *string
	err := q.Conn().QueryRowContext(ctx, `SELECT webhook_id, updated_at, updated_by FROM luma_settings WHERE id = 1`).Scan(&webhook, &out.UpdatedAt, &out.UpdatedBy)
	if err != nil {
		return out, err
	}
	if out.Plan, out.EffectivePlan, out.PlanReason, err = s.effectivePlan(ctx, q); err != nil {
		return out, err
	}
	if _, changed, ok, _ := s.d.Dir.Read(managed.LumaAPIKey); ok {
		out.KeySaved = true
		ms := changed.UnixMilli()
		out.KeySavedAt = &ms
	} else if strings.TrimSpace(s.d.Host(managed.LumaAPIKey)) != "" {
		out.KeySaved, out.KeyFromHost = true, true
	}
	out.CanSaveKey = s.d.Dir.Writable() == nil
	out.WebhookRegistered = webhook != nil
	out.WebhookURL = strings.TrimRight(s.d.AppURL, "/") + HookPath
	return out, nil
}

// SetPlan saves the plan inside the caller's transaction and returns the previous choice.
func (s *Service) SetPlan(ctx context.Context, w *store.Queries, plan, by string) (string, error) {
	if !slices.Contains(Plans, plan) {
		return "", errors.New("unknown plan")
	}
	old, before, _, err := s.effectivePlan(ctx, w)
	if err != nil {
		return "", err
	}
	if _, err := w.Conn().ExecContext(ctx, `UPDATE luma_settings SET plan_in_use = ?, updated_at = ?, updated_by = nullif(?, '') WHERE id = 1`, plan, s.ms(), by); err != nil {
		return "", err
	}
	return old, s.entered(ctx, w, before)
}

// entered queues what the plan in force needs when it changes from before. Free schedules a
// status read of every recent event with a link; Plus adopts the upcoming published events
// that already link to Luma, by their Luma id.
func (s *Service) entered(ctx context.Context, w *store.Queries, before string) error {
	plan, err := s.planOf(ctx, w)
	if err != nil || plan == before {
		return err
	}
	now := s.now()
	switch plan {
	case PlanFree:
		err = queueFree(ctx, w, now, true)
	case PlanPlus:
		_, err = w.Conn().ExecContext(ctx, `INSERT INTO luma_links(event_id, push_pending)
			SELECT e.id, 1 FROM events e LEFT JOIN luma_links l ON l.event_id = e.id
			WHERE e.status = 'published' AND e.starts_at IS NOT NULL AND e.starts_at_ms >= ? AND (e.luma_url IS NOT NULL OR e.luma_id IS NOT NULL)
			  AND coalesce(l.no_luma, 0) = 0 AND l.luma_event_id IS NULL
			ON CONFLICT(event_id) DO UPDATE SET push_pending = 1, pushed_at = NULL`, now.UnixMilli())
	}
	return err
}

// queueFree schedules a status read now of every recent event with a link: all of them, or
// only those never read.
func queueFree(ctx context.Context, w *store.Queries, now time.Time, all bool) error {
	cutoff := now.Add(-afterFor).UnixMilli()
	conflict := "DO NOTHING"
	if all {
		conflict = "DO UPDATE SET next_check_at = excluded.next_check_at"
	}
	_, err := w.Conn().ExecContext(ctx, `INSERT INTO luma_status(event_id, next_check_at)
		SELECT e.id, ? FROM events e LEFT JOIN luma_links l ON l.event_id = e.id
		WHERE e.luma_url IS NOT NULL AND coalesce(l.no_luma, 0) = 0
		  AND ((e.starts_at IS NOT NULL AND e.starts_at_ms >= ?) OR (e.starts_at IS NULL AND e.updated_at > ?))
		ON CONFLICT(event_id) `+conflict, now.UnixMilli(), cutoff, cutoff)
	return err
}

// olderPlanOff runs at start. A plan chosen while an older version ran stays in the column it reads,
// and would send the notes to Luma at once when that version runs again (migration 0073).
func (s *Service) olderPlanOff(ctx context.Context) error {
	return s.d.DB.Write(ctx, func(w *store.Queries) error {
		return w.Exec(ctx, `UPDATE luma_settings SET plan = 'none' WHERE plan <> 'none'`)
	})
}

// queueUnread runs at start. A Free plan nobody chose was never switched to, so on Free it
// queues the recent linked events never read.
func (s *Service) queueUnread(ctx context.Context) error {
	return s.d.DB.Write(ctx, func(w *store.Queries) error {
		plan, err := s.planOf(ctx, w)
		if err != nil || plan != PlanFree {
			return err
		}
		return queueFree(ctx, w, s.now(), false)
	})
}

// ErrBadKey means what was pasted cannot be a key.
var ErrBadKey = errors.New("not a Luma API key")

// SaveKey saves the Plus API key as a file in the managed directory. It is never read back
// out, logged or put in a backup. When Plus was waiting for a key, Plus starts. commit is
// the caller's permission check and audit row (see keyChange).
func (s *Service) SaveKey(ctx context.Context, key string, commit func(w *store.Queries) error) error {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 500 || strings.ContainsAny(key, " \t\r\n") {
		return ErrBadKey
	}
	return s.keyChange(ctx, func(w *store.Queries) error {
		if err := commit(w); err != nil {
			return err
		}
		// Luma may have refused these for the old key's calendar.
		return w.Exec(ctx, `UPDATE luma_links SET push_pending = 1, pushed_at = NULL WHERE sync_error IS NOT NULL`)
	}, func() (func() error, error) {
		return s.d.Dir.Write(map[string]string{managed.LumaAPIKey: key})
	})
}

// RemoveKey removes the saved key. A chosen Plus then runs as Free.
func (s *Service) RemoveKey(ctx context.Context, commit func(w *store.Queries) error) error {
	return s.keyChange(ctx, commit, func() (func() error, error) {
		return s.d.Dir.Remove(managed.LumaAPIKey)
	})
}

// keyChange saves or removes the key, then queues what the plan in force now needs. It runs
// inside a write transaction, so it is serialized with other key changes and SetPlan. commit
// runs first in it, so a refusal changes nothing. The key file is not part of the
// transaction: when the transaction fails after the file changed, change's undo puts the
// file back, so a retry still sees the plan change and queues its work.
func (s *Service) keyChange(ctx context.Context, commit func(w *store.Queries) error, change func() (undo func() error, err error)) error {
	var undo func() error
	err := s.d.DB.Write(ctx, func(w *store.Queries) error {
		if err := commit(w); err != nil {
			return err
		}
		before, err := s.planOf(ctx, w)
		if err != nil {
			return err
		}
		if undo, err = change(); err != nil {
			return err
		}
		return s.entered(ctx, w, before)
	})
	if err != nil && undo != nil {
		err = errors.Join(err, undo())
	}
	return err
}

// TestKey makes one cheap authenticated call and says which calendar the key reaches.
func (s *Service) TestKey(ctx context.Context) (string, error) {
	c := s.client()
	if c.Key == "" {
		return "", errors.New("No Luma API key is saved")
	}
	self, err := c.KeySelf(ctx)
	if plus.Unauthorized(err) {
		return "", errors.New("Luma refused the key. Check that it is current and belongs to the club's calendar")
	}
	if err != nil {
		return "", err
	}
	if self.Calendar != nil && self.Calendar.Name != "" {
		return "Connected to the Luma calendar " + self.Calendar.Name + ".", nil
	}
	return "Connected to Luma.", nil
}

// What RegisterWebhook needs first, in words for the person.
var (
	ErrNoKey       = errors.New("Save the Luma API key first")
	ErrNoPublicURL = errors.New("Luma can only reach a dashboard with a public https APP_URL")
)

// RegisterWebhook creates the Luma webhook to this dashboard and saves its signing secret.
// replace and commit are the caller's permission check and audit row: replace runs before an
// old webhook is deleted at Luma, commit when the new one is saved. When that fails, the new
// webhook is deleted at Luma. Luma's API does not say whether two webhooks may share an
// address, so the old one goes first, and the dashboard then has none until the end.
func (s *Service) RegisterWebhook(ctx context.Context, by string, replace, commit func(w *store.Queries) error) error {
	c := s.client()
	if c.Key == "" {
		return ErrNoKey
	}
	if !strings.HasPrefix(s.d.AppURL, "https://") {
		return ErrNoPublicURL
	}
	address := strings.TrimRight(s.d.AppURL, "/") + HookPath
	// Registering again replaces the webhook: remove every one that already points here,
	// including one whose id was never saved, so Luma never delivers twice.
	hooks, err := c.WebhookURLs(ctx)
	if err != nil {
		return err
	}
	maps.DeleteFunc(hooks, func(_, u string) bool { return u != address })
	if len(hooks) > 0 {
		if err := s.d.DB.Write(ctx, replace); err != nil {
			return err
		}
	}
	for id := range hooks {
		if err := c.DeleteWebhook(ctx, id); err != nil {
			return err
		}
		kept := context.WithoutCancel(ctx) // the webhook is gone, whoever still waits
		var cleanupErr error
		if err := s.d.DB.Write(kept, func(w *store.Queries) error {
			res, err := w.Conn().ExecContext(kept, `UPDATE luma_settings SET webhook_id = NULL WHERE webhook_id = ?`, id)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				return err // not the saved one: its secret still signs
			}
			_, cleanupErr = s.d.Dir.Remove(managed.LumaWebhookSecret)
			return nil // commit the deletion even if secret cleanup failed
		}); err != nil {
			return err
		}
		if cleanupErr != nil {
			return cleanupErr
		}
	}
	hook, err := c.CreateWebhook(ctx, address)
	if err != nil {
		return err
	}
	var undo func() error
	err = s.d.DB.Write(ctx, func(w *store.Queries) error {
		err := commit(w)
		if err != nil {
			return err
		}
		if _, err = w.Conn().ExecContext(ctx, `UPDATE luma_settings SET webhook_id = ?, updated_at = iif(updated_at IS NULL, NULL, ?),
			updated_by = iif(updated_at IS NULL, NULL, nullif(?, '')) WHERE id = 1`, hook.ID, s.ms(), by); err != nil {
			return err
		}
		undo, err = s.d.Dir.Write(map[string]string{managed.LumaWebhookSecret: hook.Secret})
		return err
	})
	if err == nil {
		return nil
	}
	if undo != nil {
		err = errors.Join(err, undo())
	}
	if derr := c.DeleteWebhook(context.WithoutCancel(ctx), hook.ID); derr != nil {
		s.d.Log.Warn("a Luma webhook that was not saved is still at Luma; delete it there", "webhook", hook.ID)
	}
	return err
}
