package lumasync

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/lumasync/plus"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

// Settings is Settings → Integrations → Luma. The key itself is never in it.
type Settings struct {
	Plan              string  `json:"plan"`
	KeySaved          bool    `json:"keySaved"`
	KeySavedAt        *int64  `json:"keySavedAt"`
	KeyFromHost       bool    `json:"keyFromHost"`
	CanSaveKey        bool    `json:"canSaveKey"`
	WebhookRegistered bool    `json:"webhookRegistered"`
	WebhookURL        string  `json:"webhookUrl"`
	UpdatedAt         *int64  `json:"updatedAt"`
	UpdatedBy         *string `json:"updatedBy"`
}

// Settings reads the settings.
func (s *Service) Settings(ctx context.Context, q *store.Queries) (Settings, error) {
	var out Settings
	var webhook *string
	err := q.Conn().QueryRowContext(ctx, `SELECT plan, webhook_id, updated_at, updated_by FROM luma_settings WHERE id = 1`).Scan(&out.Plan, &webhook, &out.UpdatedAt, &out.UpdatedBy)
	if err != nil {
		return out, err
	}
	if _, changed, ok, _ := s.d.Dir.Read(managed.LumaAPIKey); ok {
		out.KeySaved = true
		ms := changed.UnixMilli()
		out.KeySavedAt = &ms
	} else if strings.TrimSpace(s.d.Host(managed.LumaAPIKey)) != "" {
		out.KeySaved, out.KeyFromHost = true, true
	}
	out.CanSaveKey = s.d.Dir.Configured()
	out.WebhookRegistered = webhook != nil
	out.WebhookURL = strings.TrimRight(s.d.AppURL, "/") + HookPath
	return out, nil
}

// SetPlan saves the plan inside the caller's transaction and returns the previous one.
// Switching to Free schedules a status read of every recent event with a link; switching to
// Plus adopts the upcoming published events that already link to Luma, by their Luma id.
func (s *Service) SetPlan(ctx context.Context, w *store.Queries, plan, by string) (string, error) {
	if !slices.Contains(Plans, plan) {
		return "", errors.New("unknown plan")
	}
	old, err := planOf(ctx, w)
	if err != nil {
		return "", err
	}
	db := w.Conn()
	now := s.now()
	if _, err := db.ExecContext(ctx, `UPDATE luma_settings SET plan = ?, updated_at = ?, updated_by = nullif(?, '') WHERE id = 1`, plan, now.UnixMilli(), by); err != nil {
		return "", err
	}
	if plan == old {
		return old, nil
	}
	since := now.Add(-afterFor).UTC().Format(time.RFC3339)
	switch plan {
	case PlanFree:
		_, err = db.ExecContext(ctx, `INSERT INTO luma_status(event_id, next_check_at)
			SELECT e.id, ? FROM events e LEFT JOIN luma_links l ON l.event_id = e.id
			WHERE e.luma_url IS NOT NULL AND coalesce(l.no_luma, 0) = 0 AND e.starts_at >= ?
			ON CONFLICT(event_id) DO UPDATE SET next_check_at = excluded.next_check_at`, now.UnixMilli(), since)
	case PlanPlus:
		_, err = db.ExecContext(ctx, `INSERT INTO luma_links(event_id, push_pending)
			SELECT e.id, 1 FROM events e LEFT JOIN luma_links l ON l.event_id = e.id
			WHERE e.status = 'published' AND e.starts_at >= ? AND (e.luma_url IS NOT NULL OR e.luma_id IS NOT NULL)
			  AND coalesce(l.no_luma, 0) = 0 AND l.luma_event_id IS NULL
			ON CONFLICT(event_id) DO UPDATE SET push_pending = 1, pushed_at = NULL`, now.UTC().Format(time.RFC3339))
	}
	return old, err
}

// SaveKey saves the Plus API key as a file in the managed directory. It is never read back
// out, logged or put in a backup.
func (s *Service) SaveKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 500 || strings.ContainsAny(key, " \t\r\n") {
		return errors.New("Paste the API key from Luma (Calendar → Settings → Developer)")
	}
	_, err := s.d.Dir.Write(map[string]string{managed.LumaAPIKey: key})
	return err
}

// RemoveKey removes the saved key.
func (s *Service) RemoveKey() error {
	_, err := s.d.Dir.Remove(managed.LumaAPIKey)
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

// RegisterWebhook creates the Luma webhook to this dashboard and saves its signing secret.
func (s *Service) RegisterWebhook(ctx context.Context, by string) error {
	c := s.client()
	if c.Key == "" {
		return errors.New("Save the Luma API key first")
	}
	if !strings.HasPrefix(s.d.AppURL, "https://") {
		return errors.New("Luma can only reach a dashboard with a public https APP_URL")
	}
	address := strings.TrimRight(s.d.AppURL, "/") + HookPath
	// Registering again replaces the webhook: remove every one that already points here,
	// including one whose id was never saved, so Luma never delivers twice.
	hooks, err := c.WebhookURLs(ctx)
	if err != nil {
		return err
	}
	for id, u := range hooks {
		if u == address {
			if err := c.DeleteWebhook(ctx, id); err != nil {
				return err
			}
		}
	}
	hook, err := c.CreateWebhook(ctx, address)
	if err != nil {
		return err
	}
	if _, err := s.d.Dir.Write(map[string]string{managed.LumaWebhookSecret: hook.Secret}); err != nil {
		return err
	}
	return s.d.DB.Write(ctx, func(w *store.Queries) error {
		_, err := w.Conn().ExecContext(ctx, `UPDATE luma_settings SET webhook_id = ?, updated_at = ?, updated_by = nullif(?, '') WHERE id = 1`, hook.ID, s.ms(), by)
		return err
	})
}
