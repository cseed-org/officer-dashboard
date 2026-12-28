package api

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// The club's two Discord bots call POST /api/bot/status every minute (docs/integrations.md#bots).
// The dashboard never calls a bot: it only notices that one went silent.

const (
	botDobby  = "dobby"  // the officers' assistant
	botPublic = "public" // the bot in the club's Discord server

	botCallsPerMinute = 10 // per token
	botChecksMax      = 10
	// botSaveEvery is how often an unchanged status is stored again. In between it is in memory.
	botSaveEvery = 5 * time.Minute
	// botOfflineAfter is the silence after which Settings calls a bot offline, and botAlertAfter the
	// one after which Discord is told.
	botOfflineAfter = 5 * time.Minute
	botAlertAfter   = 15 * time.Minute
	// botGrace is how long a new process waits for the bots to call before it judges their silence.
	botGrace = 5 * time.Minute

	discordBotOffline = "bot-offline"
)

// botAPIVersion goes up only when an answer to a bot changes in a way that breaks it: never, by plan.
const botAPIVersion = 1

// botFeatures are the words for what this dashboard has for bots. A new bot route adds its word; none
// is ever taken away while an older bot may look for it.
var botFeatures = []string{"launchpad-roles", "dobby", "settings", "officers-check", "meeting-guests", "meeting-notes"}

var botCheckRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// botOf names the bot that a token with these scopes belongs to; "" when it is no bot's, or not only one's.
func botOf(scopes []string) string {
	bot := ""
	for i, scope := range scopes {
		of := ""
		switch {
		case strings.HasPrefix(scope, "dobby:"):
			of = botDobby
		case strings.HasPrefix(scope, "bot:"):
			of = botPublic
		}
		if of == "" || i > 0 && of != bot {
			return ""
		}
		bot = of
	}
	return bot
}

// mixesBots: the scopes hold a bot's together with others, so that nobody could tell whose key it is.
func mixesBots(scopes []string) bool {
	return botOf(scopes) == "" && slices.ContainsFunc(scopes, func(s string) bool { return botOf([]string{s}) != "" })
}

// botScopes are the scopes of either bot.
func botScopes() (out []string) {
	for _, s := range serviceScopes {
		if botOf([]string{s}) != "" {
			out = append(out, s)
		}
	}
	return out
}

// botWatch holds the last call of each bot since this process started.
type botWatch struct {
	limit  *rateLimiter // keyed by token ID
	mu     sync.Mutex
	calls  map[string]botCall
	future map[string]int64 // stored timestamps observed ahead of the clock
}

type botCall struct {
	status store.BotStatus
	at     time.Time // from s.now(): a clock that is set in between doesn't make a bot look silent
	saved  time.Time
}

func newBotWatch(now func() time.Time) *botWatch {
	return &botWatch{limit: newRateLimiter(botCallsPerMinute, now), calls: map[string]botCall{}, future: map[string]int64{}}
}

// Crossing an old timestamp must not make a silent bot look active again.
func (w *botWatch) fromFuture(b store.BotStatus, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if b.LastSeenAt > now.UnixMilli() {
		w.future[b.Bot] = b.LastSeenAt
	}
	stamp, ok := w.future[b.Bot]
	return ok && stamp == b.LastSeenAt
}

func (w *botWatch) last(bot string) (botCall, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	call, ok := w.calls[bot]
	return call, ok
}

func (w *botWatch) note(call botCall) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls[call.status.Bot] = call
}

// botStatus takes a bot's sign of life. Fields it doesn't know are ignored and never stored, so a newer
// bot works with an older dashboard.
func (c *Ctx) botStatus() error {
	t, bot, err := c.botTokenIn(c.S.db.Read())
	if err != nil {
		return err
	}
	c.Token, c.User = t, nil
	watch := c.S.bots
	if ok, wait := watch.limit.allow(t.ID); !ok {
		c.W.Header().Set("Retry-After", strconv.Itoa(retryAfter(wait)))
		return fail(http.StatusTooManyRequests, "rate_limited", "Too many requests; try again in a minute")
	}
	raw, err := readBody(c, 16<<10)
	if err != nil {
		return err
	}
	b := store.BotStatus{Bot: bot, TokenID: t.ID}
	if err := c.jsonBodyFrom(raw, func(r *validate.Reader) { readBotStatus(r, &b) }); err != nil {
		return err
	}
	ctx, now := c.Context(), c.S.now()
	call := botCall{status: b, at: now, saved: now}
	if last, ok := watch.last(bot); ok && now.Sub(last.saved) < botSaveEvery && reflect.DeepEqual(last.status, b) {
		call.saved = last.saved
	} else if err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, _, err := c.botTokenIn(w); err != nil {
			return err
		}
		if err := w.TouchToken(ctx, t.ID, now.UnixMilli()); err != nil {
			return err
		}
		stored := b
		stored.LastSeenAt = now.UnixMilli()
		return w.SaveBotStatus(ctx, stored)
	}); err != nil {
		return err
	}
	watch.note(call)
	club, err := c.S.db.Read().ClubSettings(ctx)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"apiVersion": botAPIVersion, "features": botFeatures, "clubTimezone": club.ClubTimezone,
		"now": isoMs(now.UnixMilli()), "key": map[string]any{"expiresAt": isoPtr(t.ExpiresAt)}})
	return nil
}

func readBotStatus(r *validate.Reader, b *store.BotStatus) {
	b.Version = r.Str("version", validate.S{Req: true, Min: 1, Max: 50}).V
	started := r.Str("startedAt", validate.S{Req: true, Format: "datetime"}).V
	if at, err := luma.ParseInstant(started); err == nil {
		b.StartedAt = at.UnixMilli()
	}
	if r.Has("practiceMode") && string(r.Raw("practiceMode")) != "null" {
		on := r.BoolField("practiceMode").V
		b.PracticeMode = &on
	}
	b.Checks = []store.BotCheck{}
	r.Objects("checks", true, botChecksMax, func(i int, sub *validate.Reader) {
		name := sub.Str("name", validate.S{Req: true})
		if name.Set && !botCheckRE.MatchString(name.V) {
			r.Issues.Add(fmt.Sprintf("checks.%d.name", i), "Invalid name: lower-case letters, digits, _ and -, at most 32")
		}
		ok := sub.BoolField("ok")
		if !ok.Set {
			r.Issues.Add(fmt.Sprintf("checks.%d.ok", i), "Invalid input: expected boolean, received undefined")
		}
		b.Checks = append(b.Checks, store.BotCheck{Name: name.V, OK: ok.V})
	})
}

// botNow is a bot as it is now: what is stored, with what this process heard since.
type botNow struct {
	store.BotStatus
	silent    time.Duration
	heardHere bool
	// waiting: this process started so recently that the silence may be its own.
	waiting bool
}

func (s *Server) botsNow(ctx context.Context, q *store.Queries) ([]botNow, error) {
	stored, err := q.BotStatuses(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	up := now.Sub(s.startedAt)
	out := make([]botNow, len(stored))
	for i, b := range stored {
		if call, ok := s.bots.last(b.Bot); ok {
			alerted := b.AlertedAt
			b = call.status
			b.LastSeenAt, b.AlertedAt = call.at.UnixMilli(), alerted
			out[i] = botNow{BotStatus: b, silent: now.Sub(call.at), heardHere: true}
			continue
		}
		silent := now.Sub(time.UnixMilli(b.LastSeenAt))
		if s.bots.fromFuture(b, now) {
			// The clock moved back. Only this process's uptime is reliable.
			silent = up
		}
		out[i] = botNow{BotStatus: b, silent: silent, waiting: up < botGrace && b.AlertedAt == nil}
	}
	return out, nil
}

func (b botNow) state() string {
	switch {
	case b.silent >= botOfflineAfter && b.waiting:
		return "waiting"
	case b.silent >= botOfflineAfter:
		return "offline"
	case slices.ContainsFunc(b.Checks, func(check store.BotCheck) bool { return !check.OK }):
		return "degraded"
	}
	return "ok"
}

// BotDTO is a bot in Settings > Bots.
type BotDTO struct {
	Bot          string           `json:"bot"`
	State        string           `json:"state"`
	LastSeenAt   *string          `json:"lastSeenAt"`
	Version      *string          `json:"version"`
	StartedAt    *string          `json:"startedAt"`
	PracticeMode *bool            `json:"practiceMode"`
	Checks       []store.BotCheck `json:"checks"`
	// KeyID is the key it last called with, which may be revoked since.
	KeyID *string     `json:"keyId"`
	Keys  []BotKeyDTO `json:"keys"`
}

// BotKeyDTO is a service token of a bot: each that isn't revoked, and the one it last called with even if it is.
type BotKeyDTO struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Prefix    string   `json:"prefix"`
	Scopes    []string `json:"scopes"`
	CreatedBy string   `json:"createdBy"`
	// CreatorActive: their account is on. CreatorAllowed: they also still hold what the key's scopes
	// need; without that the dashboard refuses the key.
	CreatorActive  bool    `json:"creatorActive"`
	CreatorAllowed bool    `json:"creatorAllowed"`
	CreatedAt      string  `json:"createdAt"`
	LastUsedAt     *string `json:"lastUsedAt"`
	ExpiresAt      *string `json:"expiresAt"`
	RevokedAt      *string `json:"revokedAt"`
}

// settingsBots shows both bots and their keys to someone using the dashboard directly, not to an agent.
func (c *Ctx) settingsBots() error {
	if c.Agent != "" || c.Token != nil {
		return forbidden("The bots and their keys can only be seen in the dashboard itself")
	}
	ctx := c.Context()
	out := []BotDTO{{Bot: botDobby}, {Bot: botPublic}}
	if err := c.S.db.ReadTx(ctx, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.AuditLogAndTokens); err != nil {
			return err
		}
		bots, err := c.S.botsNow(ctx, q)
		if err != nil {
			return err
		}
		tokens, err := q.Tokens(ctx)
		if err != nil {
			return err
		}
		for i := range out {
			dto := &out[i]
			dto.State, dto.Checks, dto.Keys = "never", []store.BotCheck{}, []BotKeyDTO{}
			for _, b := range bots {
				if b.Bot == dto.Bot {
					dto.State, dto.Checks, dto.PracticeMode = b.state(), b.Checks, b.PracticeMode
					dto.LastSeenAt, dto.StartedAt = isoPtr(&b.LastSeenAt), isoPtr(&b.StartedAt)
					dto.Version, dto.KeyID = &b.Version, &b.TokenID
				}
			}
			for _, t := range tokens {
				if botOf(t.Scopes) != dto.Bot || (t.RevokedAt != nil && (dto.KeyID == nil || *dto.KeyID != t.ID)) {
					continue
				}
				key, err := botKey(ctx, q, t)
				if err != nil {
					return err
				}
				dto.Keys = append(dto.Keys, key)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"bots": out})
	return nil
}

func botKey(ctx context.Context, q *store.Queries, t store.ServiceToken) (BotKeyDTO, error) {
	by, err := q.UserByID(ctx, t.CreatedBy)
	if err != nil {
		return BotKeyDTO{}, err
	}
	held, err := q.UserPermissions(ctx, by)
	if err != nil {
		return BotKeyDTO{}, err
	}
	allowed := by.Active && slices.Contains(held, auth.AuditLogAndTokens)
	for _, scope := range t.Scopes {
		if permission := serviceScopePermission(scope); permission != "" && !slices.Contains(held, permission) {
			allowed = false
		}
	}
	return BotKeyDTO{ID: t.ID, Name: t.Name, Prefix: t.Prefix, Scopes: t.Scopes, CreatedBy: by.Name, CreatorActive: by.Active, CreatorAllowed: allowed,
		CreatedAt: isoMs(int64(t.CreatedAt)), LastUsedAt: isoPtr(t.LastUsedAt), ExpiresAt: isoPtr(t.ExpiresAt), RevokedAt: isoPtr(t.RevokedAt)}, nil
}

// botsStoppedWith are the bots whose key in use this person made: turning the account off revokes it. A bot
// that doesn't report yet is taken to use the key that was used last.
func (s *Server) botsStoppedWith(ctx context.Context, q *store.Queries, userID string) ([]string, error) {
	called, err := q.BotStatuses(ctx)
	if err != nil {
		return nil, err
	}
	tokens, err := q.Tokens(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, bot := range []string{botDobby, botPublic} {
		var inUse *store.ServiceToken
		reports := slices.IndexFunc(called, func(b store.BotStatus) bool { return b.Bot == bot })
		for i := range tokens {
			t := &tokens[i]
			if botOf(t.Scopes) != bot || t.LastUsedAt == nil {
				continue
			}
			if reports >= 0 && called[reports].TokenID == t.ID || reports < 0 && (inUse == nil || *t.LastUsedAt > *inUse.LastUsedAt) {
				inUse = t
			}
		}
		if inUse != nil && inUse.CreatedBy == userID && inUse.RevokedAt == nil && (inUse.ExpiresAt == nil || *inUse.ExpiresAt > s.nowMs()) {
			out = append(out, bot)
		}
	}
	return out, nil
}

// StartBotWatch runs CheckBots every minute until ctx ends. WaitBackgroundFor waits for it.
func (s *Server) StartBotWatch(ctx context.Context) {
	s.bg.Go(func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.CheckBots(ctx)
			}
		}
	})
}

var botAlertNames = map[string]string{botDobby: "Dobby", botPublic: "The Discord bot that checks members and gives roles"}

// CheckBots tells Discord once that a bot went silent, and once that it is back.
func (s *Server) CheckBots(ctx context.Context) {
	up := s.now().Sub(s.startedAt)
	if up < botGrace {
		return
	}
	bots, err := s.botsNow(ctx, s.db.Read())
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("bot status check failed", "error", err)
		}
		return
	}
	for _, b := range bots {
		var key, message string
		var alerted *int64
		switch {
		// A report received here is always younger than this process. For older
		// reports, exclude time the dashboard itself may have been down.
		case b.AlertedAt == nil && up >= botAlertAfter && b.silent >= botAlertAfter:
			now := s.nowMs()
			key, alerted = "bot-offline-"+b.Bot, &now
			message = fmt.Sprintf("%s hasn't reported to the dashboard since <t:%d:f>. It may be off, have no connection, or its key may no longer work. Settings > Bots shows more to people with Audit log and tokens.", botAlertNames[b.Bot], b.LastSeenAt/1000)
		case b.AlertedAt != nil && b.heardHere && b.silent < botOfflineAfter:
			// A key of its own for each return, so the hourly limit can't hold it back.
			key = fmt.Sprintf("bot-back-%s-%d", b.Bot, *b.AlertedAt)
			message = botAlertNames[b.Bot] + " is reporting to the dashboard again."
		default:
			continue
		}
		// Zero records a muted silence across restarts. Clear it quietly on return.
		if !s.discordEnabled(ctx, discordBotOffline) {
			if alerted != nil {
				*alerted = 0
			}
		} else if (b.AlertedAt == nil || *b.AlertedAt != 0) && !s.cfg.Alerts.AlertFor(ctx, discordBotOffline, key, message) {
			// Held back by the hourly limit. Try again at the next check.
			continue
		}
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		if err := s.db.Write(save, func(w *store.Queries) error { return w.SetBotAlerted(save, b.Bot, alerted) }); err != nil {
			s.log.Error("could not record that Discord was told about a bot", "error", err)
		}
		cancel()
	}
}
