package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
	"strings"
	"time"
)

// The OAuth callbacks of the org calendar and Drive connections.
const (
	orgGoogleCallback   = "/auth/org-google/callback"
	driveGoogleCallback = "/auth/drive-google/callback"
)

// googleRedirectURI is the callback URI Google must have registered: the public origin
// base (Ctx.baseURL in a request: APP_URL, else the request's own host) plus the callback
// path. Consent, the code exchange and the Settings status all build it here, so the URI
// Settings shows is the one Google receives.
func googleRedirectURI(base, callback string) string {
	return strings.TrimRight(base, "/") + callback
}

// googleAt is the OAuth client of the org calendar or the Drive connection, its callback under
// base. Token refresh and revoke send no redirect URI, so callers outside a request pass cfg.AppURL.
func (s *Server) googleAt(base, callback string) *calendar.Google {
	cur := s.google() // read once: the client can be removed at any moment
	if cur == nil {
		return nil
	}
	g := *cur
	g.RedirectURL = googleRedirectURI(base, callback)
	return &g
}

// orgGoogleState reports the org account (nil email when none is connected), whether
// Google revoked its access, and the last recorded pass error ("" when none).
func (c *Ctx) orgGoogleState() (email *string, reconnect bool, lastErr string, err error) {
	a, err := c.S.db.Read().OrgGoogleAccount(c.Context())
	stale := false
	if err == nil {
		email = &a.Email
		stale = !grantBound(a.ClientID, c.S.google()) // issued by another OAuth client
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, false, "", err
	}
	if email == nil {
		return nil, false, "", nil
	}
	c.S.orgRunMu.Lock()
	defer c.S.orgRunMu.Unlock()
	return email, c.S.orgNeedsReauth || stale, c.S.orgLastError, nil
}
func (c *Ctx) orgGoogleStatus() error { return c.orgGoogleAnswer(false) }

// orgGoogleAnswer writes the status. grantKept is for a disconnect whose grant may remain at Google.
func (c *Ctx) orgGoogleAnswer(grantKept bool) error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	email, reconnect, last, err := c.orgGoogleState()
	if err != nil {
		return err
	}
	var lastErr any
	if last != "" {
		lastErr = last
	}
	push, err := c.S.orgPushStatus(c.Context())
	if err != nil {
		return err
	}
	lastImport, err := c.S.db.Read().OrgInboxLastImport(c.Context())
	if err != nil {
		return err
	}
	var quota any
	c.S.orgRunMu.Lock()
	if c.S.orgQuotaUntil.After(c.S.now()) {
		quota = c.S.orgQuotaUntil.UnixMilli()
	}
	c.S.orgRunMu.Unlock()
	writeJSON(c.W, 200, map[string]any{"configured": c.S.google() != nil, "connected": email != nil, "email": email, "needsReconnect": reconnect, "lastSyncError": lastErr, "redirectUri": googleRedirectURI(c.baseURL(), orgGoogleCallback),
		"push": push, "inbox": map[string]any{"lastImportAt": lastImport}, "quotaLimitedUntil": quota, "grantKept": grantKept})
	return nil
}
func (c *Ctx) orgGoogleConnect() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	g := c.S.googleAt(c.baseURL(), orgGoogleCallback)
	if g == nil {
		return fail(503, "not_configured", "Google Calendar OAuth is not configured")
	}
	state, verifier := auth.RandomToken(32), auth.RandomToken(32)
	for name, v := range map[string]string{"org_google_state": state, "org_google_verifier": verifier, "org_google_user": c.User.ID, "org_google_client": g.ClientID} {
		c.S.setCookie(c.W, c.S.hostPrefixed(name), v, c.S.now().Add(10*time.Minute), 600)
	}
	http.Redirect(c.W, c.R, (orgcal.Client{OAuth: g}).ConsentURL(state, auth.Challenge(verifier)), http.StatusFound)
	return nil
}
func (c *Ctx) orgGoogleCallback() error {
	stored := c.cookie(c.S.hostPrefixed("org_google_state"))
	verifier := c.cookie(c.S.hostPrefixed("org_google_verifier"))
	user := c.cookie(c.S.hostPrefixed("org_google_user"))
	startedWith := c.cookie(c.S.hostPrefixed("org_google_client"))
	for _, n := range []string{"org_google_state", "org_google_verifier", "org_google_user", "org_google_client"} {
		c.S.clearCookie(c.W, c.S.hostPrefixed(n))
	}
	back := func(reason string) error {
		http.Redirect(c.W, c.R, "/settings?orgGoogle="+reason, http.StatusFound)
		return nil
	}
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	if c.User.ID != user {
		return back("failed")
	}
	v := c.R.URL.Query()
	state := v.Get("state")
	if state == "" || stored == "" || verifier == "" || subtle.ConstantTimeCompare([]byte(state), []byte(stored)) != 1 || v.Get("code") == "" {
		return back("failed")
	}
	g := c.S.googleAt(c.baseURL(), orgGoogleCallback)
	if g == nil {
		return back("not_configured")
	}
	if c.S.bindsClient(startedWith, g) != nil {
		return back("failed") // began under a client that was replaced since
	}
	tok, err := g.Exchange(c.Context(), v.Get("code"), verifier)
	if err != nil {
		return back("failed")
	}
	account := calendar.AccountFromIDToken(tok.IDToken)
	if tok.RefreshToken == "" || account.Sub == "" || account.Email == "" {
		return back("failed")
	}
	hasScope := false
	for _, scope := range strings.Fields(tok.Scope) {
		hasScope = hasScope || scope == "https://www.googleapis.com/auth/calendar"
	}
	if !hasScope {
		return back("scope_required" + c.S.revokeGrant(c.Context(), g, account.Sub, tok.RefreshToken))
	}
	// Calendars deleted in Google are created again, but only here, where a person asked.
	cals, err := c.S.db.Read().OrgCalendars(c.Context())
	if err != nil {
		return err
	}
	missing := map[string]string{}
	for _, cal := range cals {
		if cal.GoogleCalendarID != nil && orgcal.IsStatus((orgcal.Client{OAuth: g}).Request(c.Context(), tok.AccessToken, "GET", orgcal.CalendarPath(*cal.GoogleCalendarID), nil, nil), 404) {
			missing[cal.Key] = *cal.GoogleCalendarID
		}
	}
	c.S.cancelOrgPass()
	c.S.orgMu.Lock()
	if old, err := c.S.db.Read().OrgGoogleSubject(c.Context()); err == nil && old != account.Sub {
		c.S.orgStopChannels(c.Context()) // only the account being replaced can stop its channels
	}
	a := store.OrgGoogleAccount{Subject: account.Sub, Email: account.Email, ExpiresAt: c.S.nowMs() + tok.ExpiresIn*1000, ConnectedBy: &c.User.ID, ClientID: &g.ClientID}
	another, replaced := false, "" // the refresh token of the other account it replaces
	var old string
	err = c.S.sealedWrite(c.Context(), func(sl *calendar.Sealer, q *store.Queries) error {
		if err := c.S.bindsClient(startedWith, g); err != nil {
			return err
		}
		a.SealedRefresh, a.SealedAccess = sl.Seal(tok.RefreshToken), sl.Seal(tok.AccessToken)
		if _, err := c.canManageConnections(q); err != nil {
			return err
		}
		prev, err := q.OrgGoogleAccount(c.Context())
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if old, err = q.OrgGoogleSubject(c.Context()); err != nil {
			return err
		}
		if another = old != a.Subject; another {
			replaced = prev.SealedRefresh
			if err = q.ResetOrgGoogle(c.Context()); err != nil {
				return err
			}
		} else {
			for key, id := range missing {
				if err = q.ResetOrgCalendar(c.Context(), key, id, c.S.nowMs()); err != nil {
					return err
				}
			}
		}
		if err = q.SaveOrgGoogleAccount(c.Context(), a); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "orgcal.google_connected", "org_google_account", "1", nil, map[string]any{"email": a.Email})
	})
	if err != nil {
		c.S.orgMu.Unlock()
		return err
	}
	c.S.orgNextACL = time.Time{}
	c.S.orgNextPull = time.Time{}
	c.S.orgRetryAt = time.Time{}
	if another { // the usage limit was the other account's
		c.S.orgRunMu.Lock()
		c.S.orgQuotaUntil = time.Time{}
		c.S.orgRunMu.Unlock()
	}
	c.S.orgMu.Unlock()
	c.S.recordOrgSync(nil)
	c.S.kickOrgCalendar()
	if replaced == "" {
		return back("connected")
	}
	refresh, _ := c.S.sealer().Open(replaced) // "" when it can't be opened
	return back("connected" + c.S.revokeGrant(c.Context(), g, old, refresh))
}
func (c *Ctx) orgGoogleDisconnect() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	c.S.cancelOrgPass()
	c.S.orgMu.Lock()
	c.S.orgStopChannels(c.Context()) // only the connected account can stop its channels
	var a *store.OrgGoogleAccount
	err := c.S.db.Write(c.Context(), func(q *store.Queries) error {
		if _, err := c.canManageConnections(q); err != nil {
			return err
		}
		var err error
		if a, err = q.OrgGoogleAccount(c.Context()); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := q.DisconnectOrgGoogle(c.Context()); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "orgcal.google_disconnected", "org_google_account", "1", nil, nil)
	})
	c.S.orgMu.Unlock()
	if err != nil {
		return err
	}
	c.S.recordOrgSync(nil)
	refresh, _ := c.S.sealer().Open(a.SealedRefresh) // "" when it can't be opened
	return c.orgGoogleAnswer(a.SealedRefresh != "" && c.S.revokeGrant(c.Context(), c.S.google(), a.Subject, refresh) != grantGone)
}

// What became of a grant at Google; after "scope_required" or "connected" also the reason a sign-in returns with.
const (
	grantGone   = ""
	grantKept   = "_kept"   // Google didn't confirm
	grantShared = "_shared" // not asked
)

// googleAccountInUse: the club calendar or Drive uses the Google account subject, or that can't be
// read. Revoking ends every grant that account gave this OAuth project, so ask this first. A
// disconnect removes its own account first. A sign-in under way at that moment is not seen.
func (s *Server) googleAccountInUse(ctx context.Context, subject string) bool {
	org, orgErr := s.db.Read().OrgGoogleAccount(ctx)
	drive, err := s.driveAccount(ctx)
	return err != nil || orgErr != nil && !errors.Is(orgErr, store.ErrNotFound) ||
		org.Subject == subject || drive != nil && drive.Connected() && drive.Subject == subject
}

// revokeGrant asks Google to forget the grant of account subject, unless the account is in use.
func (s *Server) revokeGrant(ctx context.Context, g *calendar.Google, subject, refresh string) string {
	ctx = context.WithoutCancel(ctx)
	if s.googleAccountInUse(ctx, subject) {
		return grantShared
	}
	if g == nil || refresh == "" || g.Revoke(ctx, refresh) != nil {
		return grantKept
	}
	return grantGone
}

// orgMu serializes token refresh with account replacement/disconnect. The OAuth client
// and the sealer are each read once: an owner can remove or replace them meanwhile.
func (s *Server) orgAccess(ctx context.Context) (string, error) {
	a, err := s.db.Read().OrgGoogleAccount(ctx)
	if err != nil {
		return "", err
	}
	sl, g := s.sealer(), s.googleAt(s.cfg.AppURL, orgGoogleCallback)
	if g == nil {
		return "", errGoogleNotConfigured
	}
	if !grantBound(a.ClientID, g) {
		return "", calendar.ErrGoogleRevoked // issued by another OAuth client: reconnect
	}
	if a.ExpiresAt > s.nowMs()+60000 {
		return s.openToken(ctx, sl, a.SealedAccess)
	}
	refresh, err := s.openToken(ctx, sl, a.SealedRefresh)
	if err != nil {
		return "", err
	}
	tok, err := g.Refresh(ctx, refresh)
	if err != nil {
		return "", err
	}
	// Only what the refresh produced is written, onto the row as it is now: a client
	// secret change that committed meanwhile re-sealed the stored refresh token, and the
	// copy read above must not overwrite it.
	err = s.sealedWrite(ctx, func(sl *calendar.Sealer, q *store.Queries) error {
		cur, err := q.OrgGoogleAccount(ctx)
		if err != nil {
			return err
		}
		if cur.Subject != a.Subject {
			return nil // replaced meanwhile; the new account has its own tokens
		}
		cur.SealedAccess = sl.Seal(tok.AccessToken)
		cur.ExpiresAt = s.nowMs() + tok.ExpiresIn*1000
		if tok.RefreshToken != "" {
			cur.SealedRefresh = sl.Seal(tok.RefreshToken)
		}
		return q.SaveOrgGoogleAccount(ctx, *cur)
	})
	return tok.AccessToken, err
}
