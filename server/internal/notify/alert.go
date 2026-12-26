package notify

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Alerter posts short operational alerts (storage full, Drive disconnected) as plain
// Discord webhook `content`, at most one per key per Every (an hour by default). With no
// webhook it logs instead. One that Discord does not take is tried again for a few
// minutes. Messages must carry no names, emails or tokens.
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
	// waiting holds the alerts Discord did not take. While there are any, retry is due within retryEvery.
	waiting []waitingAlert
	timer   *time.Timer   // starts the next retry
	retried chan struct{} // closed when the running retry ends; nil while none runs
	stopped bool
}

type waitingAlert struct {
	id, key, msg string
	since        time.Time
}

const (
	retryEvery = time.Minute
	// giveUpAfter also bounds how often Discord can repeat an alert it took without answering in
	// time, how many can wait, and how old one is when a new webhook gets it.
	giveUpAfter = 5 * time.Minute
)

// NewAlerter builds an alerter for a webhook URL ("" for console only).
func NewAlerter(url string, log *slog.Logger) *Alerter {
	return &Alerter{URL: url, HTTP: &http.Client{Timeout: 5 * time.Second}, Log: log}
}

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

// Alert sends msg unless an alert with the same key was raised within Every. It reports
// whether this call raised the alert: sent it, only logged it (no webhook, or muted), or
// queued it for another try after Discord did not take it. A nil Alerter does nothing.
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
	url, behind := a.URL, len(a.waiting) > 0 && !a.stopped
	a.mu.Unlock()
	log := a.log()
	if !enabled {
		// Muted in Settings: record the alert without implying it was delivered.
		log.Warn("ops alert", "key", key, "message_id", id, "message", msg, "webhook_configured", url != "", "muted", true)
		return true
	}
	log.Warn("ops alert", "key", key, "message", msg, "webhook_configured", url != "")
	if url == "" {
		return true
	}
	if !behind {
		err := a.deliver(ctx, url, msg)
		if err == nil {
			return true
		}
		log.Warn("ops alert delivery failed", "key", key, "error", err)
		if errors.Is(err, errUnconfirmed) {
			return true // Discord took it: sending it again would repeat it
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		log.Warn("ops alert given up: the server is stopping", "key", key)
		return true
	}
	log.Warn("ops alert waiting for another try", "key", key)
	a.waiting = append(a.waiting, waitingAlert{id, key, msg, time.Now()})
	if len(a.waiting) == 1 {
		a.timer = time.AfterFunc(retryEvery, a.retry)
	}
	return true
}

func (a *Alerter) log() *slog.Logger {
	if a.Log == nil {
		return slog.Default()
	}
	return a.Log
}

// retry sends the waiting alerts. The first that fails goes to the back and ends the round, so a
// broken webhook is tried once per retryEvery however many wait.
func (a *Alerter) retry() {
	a.mu.Lock()
	if a.stopped {
		a.mu.Unlock()
		return
	}
	done := make(chan struct{})
	a.retried = done
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.retried == done {
			a.retried = nil
		}
		a.mu.Unlock()
		close(done)
	}()
	ctx := context.Background()
	for more := true; more; {
		a.mu.Lock()
		w, url := a.waiting[0], a.URL
		a.mu.Unlock()
		// The webhook may have been removed or the message muted since.
		if url != "" && (a.DiscordEnabled == nil || a.DiscordEnabled(ctx, w.id)) {
			if err := a.deliver(ctx, url, w.msg); err != nil && !errors.Is(err, errUnconfirmed) {
				a.mu.Lock()
				defer a.mu.Unlock()
				a.waiting = slices.DeleteFunc(append(a.waiting[1:], w), func(w waitingAlert) bool {
					late := a.stopped || time.Since(w.since) >= giveUpAfter
					if late {
						a.log().Warn("ops alert given up", "key", w.key, "error", err)
					}
					return late
				})
				if len(a.waiting) > 0 {
					a.timer = time.AfterFunc(retryEvery, a.retry)
				}
				return
			}
		}
		a.mu.Lock()
		a.waiting = a.waiting[1:]
		if a.stopped {
			a.giveUpLocked()
		}
		more = len(a.waiting) > 0 // under the lock: from here the next alert to wait starts a retry of its own
		a.mu.Unlock()
	}
}

// Stop ends the retries when the server stops, and logs the alerts that were still waiting. It waits
// at most d for a retry that is running, and reports whether it ended.
func (a *Alerter) Stop(d time.Duration) bool {
	a.mu.Lock()
	a.stopped = true
	if a.timer != nil {
		a.timer.Stop()
	}
	running := a.retried
	if running == nil {
		a.giveUpLocked()
	}
	a.mu.Unlock()
	if running == nil {
		return true
	}
	select {
	case <-running:
		// It may have failed and planned another try just before it saw the stop.
		a.mu.Lock()
		defer a.mu.Unlock()
		a.giveUpLocked()
		return true
	case <-time.After(d):
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, w := range a.waiting {
		a.log().Warn("ops alert not confirmed before the server stopped", "key", w.key)
	}
	return false
}

func (a *Alerter) giveUpLocked() {
	for _, w := range a.waiting {
		a.log().Warn("ops alert given up: the server is stopping", "key", w.key)
	}
	a.waiting = nil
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
