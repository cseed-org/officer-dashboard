package notify

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// Alerter posts short operational alerts (storage full, Drive disconnected) as plain
// Discord webhook `content`, at most one per key per Every (an hour by default). With no
// webhook it logs instead. Messages must carry no names, emails or tokens.
type Alerter struct {
	URL   string // Discord webhook; "" logs only
	HTTP  *http.Client
	Log   *slog.Logger
	Now   func() time.Time
	Every time.Duration

	// DiscordEnabled is set when the server starts, before any workers use the alerter.
	DiscordEnabled func(context.Context, string) bool

	mu   sync.Mutex
	last map[string]time.Time
}

// NewAlerter builds an alerter for a webhook URL ("" for console only).
func NewAlerter(url string, log *slog.Logger) *Alerter {
	return &Alerter{URL: url, HTTP: &http.Client{Timeout: 5 * time.Second}, Log: log}
}

// Alert sends msg unless an alert with the same key went out within Every. It reports
// whether this call sent (or logged) the alert. A nil Alerter does nothing.
// SetURL changes the webhook alerts go to ("" logs only). The alerter itself stays the same,
// so loops that hold it keep their once-per-hour memory.
func (a *Alerter) SetURL(url string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.URL = url
	a.mu.Unlock()
}

func (a *Alerter) Alert(ctx context.Context, key, msg string) bool {
	return a.AlertFor(ctx, key, key, msg)
}

// AlertFor lets independently configurable messages keep an existing shared cooldown.
func (a *Alerter) AlertFor(ctx context.Context, id, key, msg string) bool {
	if a == nil {
		return false
	}
	ctx = context.WithoutCancel(ctx)
	enabled := a.DiscordEnabled == nil || a.DiscordEnabled(ctx, id)
	cooldownKey := key
	if !enabled {
		// A muted message rate-limits its own log line under a key of its own. Several
		// messages share a cooldown key (one alert per hour for the same condition), so
		// if a muted one used it, it would hold back a different, enabled message that
		// should still reach Discord.
		cooldownKey = "muted:" + id
	}
	now, every := time.Now, a.Every
	if a.Now != nil {
		now = a.Now
	}
	if every <= 0 {
		every = time.Hour
	}
	a.mu.Lock()
	if a.last == nil {
		a.last = map[string]time.Time{}
	}
	if t, ok := a.last[cooldownKey]; ok && now().Sub(t) < every {
		a.mu.Unlock()
		return false
	}
	a.last[cooldownKey] = now()
	url := a.URL
	a.mu.Unlock()
	log := a.Log
	if log == nil {
		log = slog.Default()
	}
	if !enabled {
		// Muted in Settings: record the alert without implying it was delivered.
		log.Warn("ops alert", "key", key, "message_id", id, "message", msg, "webhook_configured", url != "", "muted", true)
		return true
	}
	log.Warn("ops alert", "key", key, "message", msg, "webhook_configured", url != "")
	if url == "" {
		return true
	}
	if err := a.deliver(ctx, url, msg); err != nil {
		log.Warn("ops alert delivery failed", "key", key, "error", err)
	}
	return true
}

// Test sends a labeled test directly to the operations webhook.
func (a *Alerter) Test(ctx context.Context, msg string) error {
	a.mu.Lock()
	url := a.URL
	a.mu.Unlock()
	if url == "" {
		return errors.New("Discord webhook is not configured")
	}
	return a.deliver(ctx, url, msg)
}

func (a *Alerter) deliver(ctx context.Context, url, msg string) error {
	return PostContent(context.WithoutCancel(ctx), a.HTTP, url, msg)
}

// PostContent sends an operations message and checks Discord's acknowledgement.
func PostContent(ctx context.Context, client *http.Client, url, msg string) error {
	payload, _ := json.Marshal(map[string]any{"content": trunc(msg, 1900), "allowed_mentions": map[string]any{"parse": []string{}}})
	return postWebhook(ctx, client, url, payload)
}
