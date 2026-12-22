package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// CalendarSettings is where the org calendar invites the signed-in officer (#188). The
// personal Google sync and .ics delivery were retired in 0.21: meetings, programs and
// Events come as Google Calendar invitations from the org account instead.
type CalendarSettings struct {
	Mode          string `json:"mode"`
	CalendarState string `json:"calendarState"`
	// CalendarModeAvailable is false until ORG_CALENDAR_PERSONAL_MODE=1: Settings and
	// setup then offer only invites.
	CalendarModeAvailable bool `json:"calendarModeAvailable"`
	// AccountEmail is the person's account email; CalendarEmail the optional address for
	// calendar invites; EffectiveEmail the one the org calendar invites.
	AccountEmail   *string `json:"accountEmail"`
	CalendarEmail  *string `json:"calendarEmail"`
	EffectiveEmail *string `json:"effectiveEmail"`
	// RetiredGoogle is set for people whose personal Google Calendar connection the
	// upgrade removed, for a one-time notice; null otherwise.
	RetiredGoogle *RetiredGoogle `json:"retiredGoogle"`
}

// RetiredGoogle names the disconnected account and when.
type RetiredGoogle struct {
	AccountEmail *string `json:"accountEmail"`
	RetiredAt    string  `json:"retiredAt"`
}

func (c *Ctx) calendarSettings(ctx context.Context, q *store.Queries, userID string) (*CalendarSettings, error) {
	out := &CalendarSettings{}
	pc, err := q.OfficerCalendar(ctx, userID)
	if err != nil {
		return nil, err
	}
	out.Mode, out.CalendarState, out.CalendarModeAvailable = pc.Mode, pc.State, c.S.cfg.OrgCalendarPersonalMode
	u, err := q.UserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.Email != nil && strings.Contains(*u.Email, "@") {
		v := strings.ToLower(strings.TrimSpace(*u.Email))
		out.AccountEmail, out.EffectiveEmail = &v, &v
	}
	if out.CalendarEmail, err = q.UserCalendarEmail(ctx, userID); err != nil {
		return nil, err
	}
	if out.CalendarEmail != nil {
		out.EffectiveEmail = out.CalendarEmail
	}
	r, err := q.LatestGoogleRetired(ctx, userID)
	if err != nil {
		return nil, err
	}
	if r != nil {
		out.RetiredGoogle = &RetiredGoogle{AccountEmail: r.AccountEmail, RetiredAt: isoMs(r.At)}
	}
	return out, nil
}

func (c *Ctx) calendarGet() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	out, err := c.calendarSettings(c.Context(), c.S.db.Read(), u.ID)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, out)
	return nil
}

// calendarPut sets or clears the address the org calendar invites. Null or the account
// email itself means "use my account email".
func (c *Ctx) calendarPut() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	var email, mode validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) {
		email = r.Str("calendarEmail", validate.S{Null: true, Trim: true, Format: "email", Max: 254})
		mode = r.Str("mode", validate.S{Enum: []string{"invites", "calendar"}})
	}); err != nil {
		return err
	}
	ctx := c.Context()
	if !email.Set && !mode.Set {
		return badRequest("Choose a mode or calendar email")
	}
	var next *string
	if !email.Null && email.V != "" {
		v := strings.ToLower(email.V)
		next = &v
	}
	var out *CalendarSettings
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		old, err := q.OfficerCalendar(ctx, u.ID)
		if err != nil {
			return err
		}
		if mode.Set && mode.V != old.Mode {
			if mode.V == "calendar" && !c.S.cfg.OrgCalendarPersonalMode {
				return conflict("CSEED calendar delivery isn't available yet. Keep email invites.")
			}
			if err = q.SetCalendarMode(ctx, u.ID, mode.V); err != nil {
				return err
			}
			if err = c.S.queueOfficerSwaps(ctx, q, *old); err != nil {
				return err
			}
			if err = c.audit(ctx, q, "calendar.mode_changed", "user", u.ID, map[string]any{"mode": old.Mode}, map[string]any{"mode": mode.V}); err != nil {
				return err
			}
		}
		before, err := q.UserCalendarEmail(ctx, u.ID)
		if err != nil {
			return err
		}
		if email.Set {
			if next != nil && !personalGuest.Attends(*next) {
				return badRequest("Use an address that can receive invitations.")
			}
			if next != nil && (before == nil || *before != *next) {
				taken, err := q.CalendarEmailTaken(ctx, u.ID, *next)
				if err != nil {
					return err
				}
				if taken {
					return conflict("That address belongs to another officer. Use one of your own.")
				}
			}
			if err = q.SetCalendarEmail(ctx, u.ID, next); err != nil {
				return err
			}
		}
		after, err := q.UserCalendarEmail(ctx, u.ID)
		if err != nil {
			return err
		}
		if (before == nil) != (after == nil) || (before != nil && *before != *after) {
			if err = c.audit(ctx, q, "calendar.email_changed", "user", u.ID, map[string]any{"calendarEmail": before}, map[string]any{"calendarEmail": after}); err != nil {
				return err
			}
		}
		out, err = c.calendarSettings(ctx, q, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, out)
	return nil
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// googleCallback was the personal Google Calendar consent's return address. It stays for
// one release so a consent tab left open lands on Settings, which explains the change.
func (c *Ctx) googleCallback() error {
	for _, n := range []string{googleStateName, googleVerifier, googleNextName, googleClientName} {
		c.S.clearCookie(c.W, c.S.hostPrefixed(n))
	}
	http.Redirect(c.W, c.R, "/settings?google=retired", http.StatusFound)
	return nil
}

// googleAccess returns a live access token for a personal grant, refreshing and
// re-sealing it when needed. Nothing delivers with it since 0.21; it stays, with the
// google_calendar_tokens table and the token sealing tests that read through it, until
// the legacy tables are dropped.
func (s *Server) googleAccess(ctx context.Context, userID string) (string, error) {
	t, err := s.db.Read().GoogleTokenFor(ctx, userID)
	if err != nil {
		return "", err
	}
	now := s.nowMs()
	sl, g := s.sealer(), s.google() // each read once: an owner can replace or remove them
	if !grantBound(t.ClientID, g) {
		return "", calendar.ErrGoogleRevoked // issued by another OAuth client: reconnect
	}
	if t.SealedAccess != nil && t.AccessExpires != nil && *t.AccessExpires-60_000 > now {
		if a, err := s.openToken(ctx, sl, *t.SealedAccess); err == nil {
			return a, nil
		}
	}
	refresh, err := s.openToken(ctx, sl, t.SealedRefresh)
	if err != nil {
		return "", err
	}
	if g == nil {
		return "", errGoogleNotConfigured
	}
	tok, err := g.Refresh(ctx, refresh)
	if err != nil {
		return "", err
	}
	exp := now + tok.ExpiresIn*1000
	err = s.sealedWrite(ctx, func(sl *calendar.Sealer, q *store.Queries) error {
		return q.UpdateGoogleAccess(ctx, userID, sl.Seal(tok.AccessToken), exp)
	})
	return tok.AccessToken, err
}

const (
	calendarRetryMin = time.Minute
	calendarRetryMax = time.Hour
)

// calendarBackoff is how long work that has failed attempts times waits before it is
// retried: 1, 2, 4 … minutes, at most an hour.
func calendarBackoff(attempts int) time.Duration {
	d := calendarRetryMin
	for i := 1; i < attempts && d < calendarRetryMax; i++ {
		d *= 2
	}
	return min(d, calendarRetryMax)
}

// ResumeCalendar runs at startup and hourly: the org calendar sync in full, and the job
// that retires the personal Google Calendar grants.
func (s *Server) ResumeCalendar() {
	s.resumeOrgCalendar()
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		s.retirePersonalGoogle(context.Background())
	}()
}

// ─── personal Google Calendar retirement ───
//
// Each stored personal grant is revoked at Google, then its row is deleted and the
// officer's audit trail gets calendar.google_retired {accountEmail, revoked}, which
// GET /api/me/calendar reads for a one-time notice. A failed revoke keeps the row for the
// next hourly run; after a week of failures the row is deleted anyway (revoked: false).
// Nothing on the officers' calendars is deleted and no cancellations are sent, so copies
// of upcoming Events made by the old sync stay until their dates pass.

const (
	retireFailedAction  = "calendar.google_retire_failed"
	retiredAction       = "calendar.google_retired"
	retireGiveUpAfter   = 7 * 24 * time.Hour
	retireRevokeTimeout = 10 * time.Second
)

func (s *Server) retirePersonalGoogle(ctx context.Context) {
	s.retireMu.Lock()
	defer s.retireMu.Unlock()
	toks, err := s.db.Read().GoogleTokens(ctx)
	if err != nil {
		s.log.Error("retire personal Google Calendar grants: read", "error", err)
		return
	}
	for _, t := range toks {
		revokeErr := s.revokePersonalGoogle(ctx, t)
		if revokeErr != nil {
			first, err := s.db.Read().FirstAuditAt(ctx, retireFailedAction, t.UserID)
			if err != nil {
				s.log.Error("retire personal Google Calendar grants: read", "error", err)
				continue
			}
			if first == nil {
				s.log.Warn("could not revoke a personal Google Calendar grant; retrying hourly for a week", "user", t.UserID, "error", revokeErr)
				s.retireAudit(ctx, retireFailedAction, t, map[string]any{"accountEmail": t.AccountEmail, "error": revokeErr.Error()}, false)
				continue
			}
			if s.nowMs()-*first < retireGiveUpAfter.Milliseconds() {
				continue
			}
			s.log.Warn("giving up revoking a personal Google Calendar grant; deleting it", "user", t.UserID, "error", revokeErr)
		}
		s.retireAudit(ctx, retiredAction, t, map[string]any{"accountEmail": t.AccountEmail, "revoked": revokeErr == nil}, true)
	}
}

// revokePersonalGoogle revokes one grant's refresh token. A token that can't be opened
// (sealed under a key this run doesn't have) or a missing OAuth client is a failure, so
// the row waits out the week's retries in case the configuration comes back.
func (s *Server) revokePersonalGoogle(ctx context.Context, t store.GoogleToken) error {
	g := s.google()
	if g == nil {
		return errGoogleNotConfigured
	}
	refresh, _, err := s.sealer().OpenMigrating(t.SealedRefresh)
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, retireRevokeTimeout)
	defer cancel()
	return g.Revoke(rctx, refresh)
}

// retireAudit records a retirement step on the officer's audit trail, deleting the grant
// in the same write when remove is set.
func (s *Server) retireAudit(ctx context.Context, action string, t store.GoogleToken, after map[string]any, remove bool) {
	err := s.db.Write(ctx, func(q *store.Queries) error {
		if remove {
			if err := q.DeleteGoogleToken(ctx, t.UserID); err != nil {
				return err
			}
		}
		id := t.UserID
		return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), Action: action, EntityType: "user", EntityID: &id, AfterJSON: snapshot(after), CreatedAt: store.Ms(s.nowMs())})
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		s.log.Error("retire personal Google Calendar grants: write", "user", t.UserID, "error", err)
	}
}
