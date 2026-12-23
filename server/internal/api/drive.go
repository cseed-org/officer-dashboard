package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/files"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// The dashboard stores receipts and design files in a Google Shared Drive, reached as a
// member Google account an owner connects in Settings (OAuth, the org-calendar client).
// Without a connection it falls back to the configured store: a service-account Drive
// (GOOGLE_SERVICE_ACCOUNT_JSON_FILE), local disk, or none (uploads answer 503).

const driveScope = "https://www.googleapis.com/auth/drive"

// driveConsentScope is what the connect flow asks for: the account email for display,
// and full Drive access (the drive.file scope cannot see a shared drive made by someone else).
const driveConsentScope = "openid email " + driveScope

// defaultDriveQuota is DRIVE_QUOTA_BYTES when unset: 100 GB.
const defaultDriveQuota = int64(100e9)

// driveQuotaAlertPercent is the daily check's warning threshold.
const driveQuotaAlertPercent = 70

func (s *Server) driveQuota() int64 {
	if s.cfg.DriveQuotaBytes > 0 {
		return s.cfg.DriveQuotaBytes
	}
	return defaultDriveQuota
}

// storeSwitch is cfg.Files when the OAuth client is configured: each call uses the connected
// account's Drive when there is one (and a root folder), else the fallback store.
type storeSwitch struct {
	s        *Server
	fallback files.Store

	mu    sync.Mutex
	key   string
	drive *files.Drive
}

// errDriveNoRoot: an account is connected but no root folder is chosen yet.
var errDriveNoRoot = fail(503, "not_configured", "Choose the Google Drive folder for dashboard files in Settings.")

func fallbackIsUnavailable(f files.Store) bool {
	_, ok := f.(files.Unavailable)
	return ok
}

// account reads the Drive account row; nil when there has never been one.
func (s *Server) driveAccount(ctx context.Context) (*store.DriveGoogleAccount, error) {
	a, err := s.db.Read().DriveGoogleAccount(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return a, err
}

func (s *Server) driveRoot(a *store.DriveGoogleAccount) (root string, fromEnv bool) {
	if s.driveRootEnv() != "" {
		return s.driveRootEnv(), true
	}
	if a != nil {
		return a.RootFolderID, false
	}
	return "", false
}

// current picks the store for one call. Its error explains why nothing can store files.
func (w *storeSwitch) current(ctx context.Context) (files.Store, error) {
	fallback := w.fb()
	if w.s.google() == nil {
		return fallback, nil // no OAuth client: no connected account can be used
	}
	a, err := w.s.driveAccount(ctx)
	if err != nil {
		return nil, err
	}
	root, _ := w.s.driveRoot(a)
	if a != nil && a.Connected() {
		if root == "" {
			if fallbackIsUnavailable(fallback) {
				return nil, errDriveNoRoot
			}
			return fallback, nil
		}
		return w.accountDrive(a, root), nil
	}
	if fallbackIsUnavailable(fallback) {
		if a != nil && a.RevokedAt != nil {
			return nil, files.ErrReconnect
		}
		return nil, files.ErrNotConnected
	}
	return fallback, nil
}

// accountDrive returns the cached Drive for this grant and root, building one when either changed.
func (w *storeSwitch) accountDrive(a *store.DriveGoogleAccount, root string) *files.Drive {
	key := a.Subject + "\x00" + strconv.FormatInt(a.ConnectedAt, 10) + "\x00" + root
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.drive == nil || w.key != key {
		w.drive, w.key = w.s.newAccountDrive(a, root), key
	}
	return w.drive
}

// fb is the store used when no Google account is connected. Saving or removing the
// service account in Settings replaces it (setFallback).
func (w *storeSwitch) fb() files.Store {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.fallback
}

func (w *storeSwitch) setFallback(f files.Store) {
	w.mu.Lock()
	w.fallback = f
	w.mu.Unlock()
}

func (w *storeSwitch) forget() {
	w.mu.Lock()
	w.drive, w.key = nil, ""
	w.mu.Unlock()
}

func (w *storeSwitch) Put(ctx context.Context, in files.PutInput) (files.Stored, error) {
	st, err := w.current(ctx)
	if err != nil {
		return files.Stored{}, err
	}
	return st.Put(ctx, in)
}

func (w *storeSwitch) Get(ctx context.Context, key string) (*files.File, error) {
	st, err := w.current(ctx)
	if err != nil {
		return nil, err
	}
	return st.Get(ctx, key)
}

func (w *storeSwitch) Delete(ctx context.Context, key string) error {
	st, err := w.current(ctx)
	if err != nil {
		return err
	}
	return st.Delete(ctx, key)
}

func (s *Server) driveHTTP() files.Doer {
	if s.cfg.DriveHTTP != nil {
		return s.cfg.DriveHTTP
	}
	return nil
}

func (s *Server) newAccountDrive(a *store.DriveGoogleAccount, root string) *files.Drive {
	return files.NewDriveWithTokens(&driveTokens{s: s, subject: a.Subject, connectedAt: a.ConnectedAt}, root, s.driveHTTP())
}

// driveTokens is the connected account's TokenSource: the sealed access token while it is
// fresh, else a refresh-token grant whose result is sealed back into the row.
type driveTokens struct {
	s           *Server
	subject     string
	connectedAt int64
}

func (t *driveTokens) Token(ctx context.Context) (string, time.Time, error) {
	s := t.s
	a, err := s.driveAccount(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	if a == nil || a.Subject != t.subject || a.ConnectedAt != t.connectedAt {
		return "", time.Time{}, files.ErrNotConnected // disconnected or replaced since this Drive was built
	}
	if a.RevokedAt != nil {
		return "", time.Time{}, files.ErrReconnect
	}
	if !a.Connected() {
		return "", time.Time{}, files.ErrNotConnected
	}
	sl, g := s.sealer(), s.googleAt(s.cfg.AppURL, driveGoogleCallback)
	if g == nil {
		return "", time.Time{}, files.ErrNotConnected
	}
	if !grantBound(a.ClientID, g) {
		return "", time.Time{}, files.ErrReconnect // issued by another OAuth client
	}
	if a.ExpiresAt > s.nowMs()+60_000 {
		if access, err := s.openToken(ctx, sl, a.SealedAccess); err == nil && access != "" {
			return access, time.UnixMilli(a.ExpiresAt), nil
		}
	}
	src := &files.OAuthRefreshSource{
		ClientID: g.ClientID, ClientSecret: g.ClientSecret, URL: g.TokenURL, HTTP: g.HTTP, Now: s.now,
		RefreshToken: func(ctx context.Context) (string, error) { return s.openToken(ctx, sl, a.SealedRefresh) },
		Saved: func(ctx context.Context, tok files.OAuthToken) error {
			return s.sealedWrite(ctx, func(sl *calendar.Sealer, q *store.Queries) error {
				refresh := ""
				if tok.Refresh != "" {
					refresh = sl.Seal(tok.Refresh)
				}
				_, err := q.SaveDriveAccess(ctx, t.subject, t.connectedAt, sl.Seal(tok.Access), tok.Expiry.UnixMilli(), refresh)
				return err
			})
		},
		Revoked: func(ctx context.Context) { s.driveRevoked(ctx, t.subject, t.connectedAt) },
	}
	if g.HTTP == nil {
		src.HTTP = http.DefaultClient
	}
	return src.Token(ctx)
}

// driveRevoked marks the grant Google refused as disconnected and alerts once.
func (s *Server) driveRevoked(ctx context.Context, subject string, connectedAt int64) {
	var changed bool
	err := s.db.Write(context.WithoutCancel(ctx), func(q *store.Queries) error {
		var err error
		changed, err = q.MarkDriveGoogleRevoked(ctx, subject, connectedAt, s.nowMs())
		return err
	})
	if err != nil {
		s.log.Error("could not record the Drive revocation", "error", err)
		return
	}
	if changed {
		s.log.Warn("Google refused the Drive refresh token; Drive is disconnected until someone with Manage connections reconnects it")
		s.cfg.Alerts.Alert(ctx, "drive-revoked", "Google Drive access was revoked or expired. Uploads are paused until someone with Manage connections reconnects it in Settings > Google accounts.")
	}
}

// Drive returns the Drive the dashboard currently stores files in (the connected account's,
// or the service-account fallback). It fails with files.ErrNotConnected, files.ErrReconnect
// or a 503 APIError when there is none. The event export and quota check use it.
func (s *Server) Drive(ctx context.Context) (*files.Drive, error) {
	st := s.cfg.Files
	if w, ok := st.(*storeSwitch); ok {
		cur, err := w.current(ctx)
		if err != nil {
			return nil, err
		}
		st = cur
	}
	if d, ok := st.(*files.Drive); ok {
		return d, nil
	}
	if a, err := s.driveAccount(ctx); err != nil {
		return nil, err
	} else if a != nil && a.RevokedAt != nil {
		return nil, files.ErrReconnect
	}
	return nil, files.ErrNotConnected
}

// Alerts is the server's ops alerter (one per key per hour), for loops started beside it
// such as the Drive event export.
func (s *Server) Alerts() *notify.Alerter { return s.cfg.Alerts }

// storeFile uploads through cfg.Files and alerts when Drive is full or throttling us; the
// API then answers 507 storage_quota (toAPIError), so the upload is never lost silently.
// It also returns the store that took the file, to remove it again if its row can't be saved.
func (s *Server) storeFile(ctx context.Context, in files.PutInput) (files.Stored, files.Store, error) {
	st := s.cfg.Files
	if w, ok := st.(*storeSwitch); ok {
		cur, err := w.current(ctx)
		if err != nil {
			return files.Stored{}, nil, err
		}
		st = cur
	}
	stored, err := st.Put(ctx, in)
	switch {
	case errors.Is(err, files.ErrQuota):
		s.cfg.Alerts.Alert(ctx, "drive-quota-full", "Google Drive is out of storage, so uploads fail. Free space or raise the shared drive's limit.")
	case errors.Is(err, files.ErrRateLimited):
		s.cfg.Alerts.Alert(ctx, "drive-rate-limited", "Google Drive is rate limiting the dashboard; an upload failed after retries.")
	}
	return stored, st, err
}

// storageKind names the backend files are stored in now, as the storage column records it.
func (s *Server) storageKind(ctx context.Context) string {
	st := s.cfg.Files
	if w, ok := st.(*storeSwitch); ok {
		cur, err := w.current(ctx)
		if err != nil {
			return ""
		}
		st = cur
	}
	return kindOf(st)
}

func kindOf(st files.Store) string {
	switch st.(type) {
	case files.Local, *files.Local:
		return "local"
	case *files.Drive:
		return "drive"
	}
	return ""
}

// storedFile reads a file recorded with `storage`. The current store and the fallback can both
// be a Drive, and the row doesn't say which: one without the file passes the question on.
func (s *Server) storedFile(ctx context.Context, storage, key string) (*files.File, error) {
	sts := s.storesFor(ctx, storage)
	if len(sts) == 0 {
		if storage == "drive" {
			if _, err := s.Drive(ctx); err != nil {
				return nil, err
			}
		}
		return nil, fail(503, "not_configured", "The place this file was stored in is no longer set up. Ask an owner to set it up again.")
	}
	for _, st := range sts {
		if f, err := st.Get(ctx, key); f != nil || err != nil {
			return f, err
		}
	}
	return nil, nil
}

// serveStored answers with a stored file as a download. The caller has checked who may open it.
func (c *Ctx) serveStored(storage, key, filename string) error {
	file, err := c.S.storedFile(c.Context(), storage, key)
	if err != nil {
		return err
	}
	if file == nil {
		return notFoundErr("Record not found")
	}
	h := c.W.Header()
	h.Set("Content-Type", file.MimeType)
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+encodeRFC5987(filename))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	_, _ = c.W.Write(file.Body)
	return nil
}

// storesFor returns the stores for files recorded with `storage` ("drive" or "local"),
// whether or not it is the current backend: the current store, then the fallback behind
// the switch (a service-account Drive or local disk). None when none is configured, e.g.
// Drive files while the connected account is disconnected and there is no service account.
func (s *Server) storesFor(ctx context.Context, storage string) (sts []files.Store) {
	cands := []files.Store{s.cfg.Files}
	if w, ok := s.cfg.Files.(*storeSwitch); ok {
		cands = []files.Store{w.fb()}
		if cur, err := w.current(ctx); err == nil {
			cands = []files.Store{cur, w.fb()}
		}
	}
	for _, st := range cands {
		if storage != "" && kindOf(st) == storage && !slices.Contains(sts, st) {
			sts = append(sts, st)
		}
	}
	return sts
}

// DriveQuotaDaily checks Drive usage against DRIVE_QUOTA_BYTES once a day until ctx ends,
// alerting at 70%.
func (s *Server) DriveQuotaDaily(ctx context.Context) {
	wait := 5 * time.Minute // let startup settle; then daily
	for {
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		s.bg.Add(1)
		s.checkDriveQuota(ctx)
		s.bg.Done()
		wait = 24 * time.Hour
	}
}

// driveUsageMaxAge is how long a measured usage figure serves the Settings status: About
// lists every file in the shared drive, so it runs daily or on an owner's explicit refresh.
const driveUsageMaxAge = 24 * time.Hour

type driveUsageSnap struct {
	root string
	u    files.Usage
	at   time.Time
}

// measureDrive runs About and caches the result for the status view.
func (s *Server) measureDrive(ctx context.Context, d *files.Drive) (driveUsageSnap, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	u, err := d.About(ctx)
	if err != nil {
		return driveUsageSnap{}, err
	}
	snap := driveUsageSnap{root: d.RootID(), u: u, at: s.now()}
	s.driveUsageMu.Lock()
	s.driveUsage = &snap
	s.driveUsageMu.Unlock()
	return snap, nil
}

// cachedDriveUsage is the last measurement of this root, when it is younger than a day.
func (s *Server) cachedDriveUsage(root string) (driveUsageSnap, bool) {
	s.driveUsageMu.Lock()
	defer s.driveUsageMu.Unlock()
	if s.driveUsage == nil || s.driveUsage.root != root || s.now().Sub(s.driveUsage.at) >= driveUsageMaxAge {
		return driveUsageSnap{}, false
	}
	return *s.driveUsage, true
}

// checkDriveQuota measures usage once; it returns the percent used (-1 when not measured).
func (s *Server) checkDriveQuota(ctx context.Context) int64 {
	d, err := s.Drive(ctx)
	if err != nil {
		return -1
	}
	snap, err := s.measureDrive(ctx, d)
	if err != nil {
		s.log.Warn("Drive quota check failed", "error", err)
		return -1
	}
	u := snap.u
	quota := s.driveQuota()
	pct := u.UsedBytes * 100 / quota
	if pct >= driveQuotaAlertPercent {
		s.cfg.Alerts.Alert(ctx, "drive-quota", fmt.Sprintf("Google Drive storage is at %d%% of the dashboard's %s limit (%s used). Free space or raise DRIVE_QUOTA_BYTES before uploads fail.", pct, gb(quota), gb(u.UsedBytes)))
	}
	return pct
}

func gb(n int64) string { return fmt.Sprintf("%.1f GB", float64(n)/1e9) }

// ─── owner endpoints: GET status, connect, callback, DELETE, PUT root ───

func (c *Ctx) driveOwner() error {
	_, err := c.canManageConnections(c.S.db.Read())
	return err
}

func (c *Ctx) driveStatus() error {
	if err := c.driveOwner(); err != nil {
		return err
	}
	writeJSON(c.W, 200, c.S.driveStatusBody(c.Context(), c.baseURL(), c.R.URL.Query().Get("refresh") == "1"))
	return nil
}

// driveStatusBody is the Settings view of Drive. It never carries tokens. Usage comes from
// the last measurement (daily check, or earlier today); refresh measures it again.
func (s *Server) driveStatusBody(ctx context.Context, base string, refresh bool) map[string]any {
	a, _ := s.driveAccount(ctx)
	root, fromEnv := s.driveRoot(a)
	out := map[string]any{
		"configured": s.google() != nil, "connected": a != nil && a.Connected(), "email": nil,
		"needsReconnect": a != nil && (a.RevokedAt != nil || (a.Connected() && !grantBound(a.ClientID, s.google()))), "rootFolderId": root, "rootFromEnv": fromEnv,
		"rootReachable": false, "rootName": nil, "sharedDrive": false, "canWrite": false,
		"storage": s.storageKind(ctx), "usage": nil, "error": nil,
		"redirectUri": googleRedirectURI(base, driveGoogleCallback),
	}
	if a != nil && a.Email != "" {
		out["email"] = a.Email
	}
	d, err := s.Drive(ctx)
	if err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	info, err := d.CheckRoot(ctx)
	if err != nil {
		out["error"] = driveProblem(err)
		return out
	}
	out["rootReachable"], out["rootName"], out["sharedDrive"], out["canWrite"] = true, info.Name, info.DriveID != "", info.CanAddChildren
	snap, ok := s.cachedDriveUsage(d.RootID())
	if refresh || !ok {
		var err error
		if snap, err = s.measureDrive(ctx, d); err != nil {
			return out
		}
	}
	out["usage"] = map[string]any{"usedBytes": snap.u.UsedBytes, "quotaBytes": s.driveQuota(), "percent": snap.u.UsedBytes * 100 / s.driveQuota(), "measuredAt": isoMs(snap.at.UnixMilli())}
	return out
}

// driveProblem is a short, token-free explanation of a Drive failure for Settings.
func driveProblem(err error) string {
	switch {
	case errors.Is(err, files.ErrReconnect):
		return files.ErrReconnect.Error()
	case errors.Is(err, files.ErrNotFound):
		return "The connected account can't see that folder. Check the folder ID and that the account is in the shared drive."
	case errors.Is(err, files.ErrQuota):
		return files.ErrQuota.Error()
	case errors.Is(err, files.ErrRateLimited):
		return files.ErrRateLimited.Error()
	}
	var ae *files.APIError
	if errors.As(err, &ae) {
		return ae.Error()
	}
	return "Google Drive could not be reached."
}

func (c *Ctx) driveConnect() error {
	if err := c.driveOwner(); err != nil {
		return err
	}
	g := c.S.googleAt(c.baseURL(), driveGoogleCallback)
	if g == nil {
		return fail(503, "not_configured", "Google OAuth isn't configured on this dashboard.")
	}
	state, verifier := auth.RandomToken(32), auth.RandomToken(32)
	for name, v := range map[string]string{"drive_google_state": state, "drive_google_verifier": verifier, "drive_google_user": c.User.ID, "drive_google_client": g.ClientID} {
		c.S.setCookie(c.W, c.S.hostPrefixed(name), v, c.S.now().Add(10*time.Minute), 600)
	}
	consent, err := url.Parse(g.ConsentURL(state, auth.Challenge(verifier)))
	if err != nil {
		return err
	}
	q := consent.Query()
	q.Set("scope", driveConsentScope)
	q.Del("include_granted_scopes") // this grant carries Drive only, never the calendar scopes
	consent.RawQuery = q.Encode()
	http.Redirect(c.W, c.R, consent.String(), http.StatusFound)
	return nil
}

func (c *Ctx) driveCallback() error {
	stored := c.cookie(c.S.hostPrefixed("drive_google_state"))
	verifier := c.cookie(c.S.hostPrefixed("drive_google_verifier"))
	user := c.cookie(c.S.hostPrefixed("drive_google_user"))
	startedWith := c.cookie(c.S.hostPrefixed("drive_google_client"))
	for _, n := range []string{"drive_google_state", "drive_google_verifier", "drive_google_user", "drive_google_client"} {
		c.S.clearCookie(c.W, c.S.hostPrefixed(n))
	}
	back := func(reason string) error {
		http.Redirect(c.W, c.R, "/settings?drive="+reason, http.StatusFound)
		return nil
	}
	if err := c.driveOwner(); err != nil {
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
	g := c.S.googleAt(c.baseURL(), driveGoogleCallback)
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
		hasScope = hasScope || scope == driveScope
	}
	if !hasScope {
		return back("scope_required" + c.revokeDrive(g, account.Sub, tok.RefreshToken))
	}
	a := store.DriveGoogleAccount{Subject: account.Sub, Email: account.Email, ExpiresAt: c.S.nowMs() + tok.ExpiresIn*1000, ConnectedBy: &c.User.ID, ConnectedAt: c.S.nowMs(), ClientID: &g.ClientID}
	var old *store.DriveGoogleAccount
	err = c.S.sealedWrite(c.Context(), func(sl *calendar.Sealer, q *store.Queries) error {
		if err := c.S.bindsClient(startedWith, g); err != nil {
			return err
		}
		a.SealedRefresh, a.SealedAccess = sl.Seal(tok.RefreshToken), sl.Seal(tok.AccessToken)
		if _, err := c.canManageConnections(q); err != nil {
			return err
		}
		var err error
		if old, err = q.DriveGoogleAccount(c.Context()); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := q.ConnectDriveGoogle(c.Context(), a); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "drive.google_connected", "drive_google_account", "1", nil, map[string]any{"email": a.Email})
	})
	if err != nil {
		return err
	}
	if w, ok := c.S.cfg.Files.(*storeSwitch); ok {
		w.forget()
	}
	if old.SealedRefresh == "" || old.Subject == a.Subject {
		return back("connected")
	}
	refresh, _ := c.S.sealer().Open(old.SealedRefresh) // "" when it can't be opened
	return back("connected" + c.revokeDrive(g, old.Subject, refresh))
}

func (c *Ctx) driveDisconnect() error {
	if err := c.driveOwner(); err != nil {
		return err
	}
	var a *store.DriveGoogleAccount
	err := c.S.db.Write(c.Context(), func(q *store.Queries) error {
		if _, err := c.canManageConnections(q); err != nil {
			return err
		}
		var err error
		if a, err = q.DriveGoogleAccount(c.Context()); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := q.DisconnectDriveGoogle(c.Context()); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "drive.google_disconnected", "drive_google_account", "1", nil, nil)
	})
	if err != nil {
		return err
	}
	if w, ok := c.S.cfg.Files.(*storeSwitch); ok {
		w.forget()
	}
	// Revoke after the row is gone, best effort: Google forgets the grant too.
	outcome := grantGone
	if a.SealedRefresh != "" {
		refresh, _ := c.S.sealer().Open(a.SealedRefresh) // "" when it can't be opened
		outcome = c.revokeDrive(c.S.googleAt(c.baseURL(), driveGoogleCallback), a.Subject, refresh)
	}
	body := c.S.driveStatusBody(c.Context(), c.baseURL(), false)
	switch outcome {
	case grantKept:
		body["error"] = "Google didn’t confirm that this dashboard’s access was removed. Remove it at myaccount.google.com/connections."
	case grantShared:
		body["error"] = "This dashboard’s access stays at Google: the club calendar uses the same Google account, or that couldn’t be checked."
	}
	writeJSON(c.W, http.StatusOK, body)
	return nil
}

// revokeDrive is revokeGrant for Drive. When Google didn't confirm, the audit log says so,
// without Google's answer.
func (c *Ctx) revokeDrive(g *calendar.Google, subject, refresh string) string {
	ctx := context.WithoutCancel(c.Context())
	outcome := c.S.revokeGrant(ctx, g, subject, refresh)
	if outcome != grantKept {
		return outcome
	}
	if err := c.S.db.Write(ctx, func(q *store.Queries) error {
		return c.audit(ctx, q, "drive.google_revoke_failed", "drive_google_account", "1", nil, nil)
	}); err != nil {
		c.S.log.Error("a failed Drive revoke could not be audited", "error", err)
	}
	return outcome
}

var driveFolderURL = regexp.MustCompile(`^https://drive\.google\.com/(?:drive/(?:u/\d+/)?folders/|open\?id=)([A-Za-z0-9_-]+)`)
var driveFolderID = regexp.MustCompile(`^[A-Za-z0-9_-]{10,200}$`)

// driveRootPut sets the root folder (an id or a drive.google.com folder link) after checking
// that the connected account can add files to it.
func (c *Ctx) driveRootPut() error {
	if err := c.driveOwner(); err != nil {
		return err
	}
	var folder validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) {
		folder = r.Str("folderId", validate.S{Req: true, Trim: true, Min: 1, Max: 2048})
	}); err != nil {
		return err
	}
	if c.S.driveRootEnv() != "" {
		return conflict("DRIVE_ROOT_FOLDER_ID is set on the server, so the folder is chosen there.")
	}
	id := folder.V
	if m := driveFolderURL.FindStringSubmatch(id); m != nil {
		id = m[1]
	}
	if !driveFolderID.MatchString(id) {
		return badRequest("Paste the shared drive folder's link or id.")
	}
	a, err := c.S.driveAccount(c.Context())
	if err != nil {
		return err
	}
	if a == nil || !a.Connected() {
		return conflict("Connect a Google account first.")
	}
	ctx, cancel := context.WithTimeout(c.Context(), 30*time.Second)
	defer cancel()
	info, err := c.S.newAccountDrive(a, id).CheckRoot(ctx)
	if err != nil {
		return badRequest(driveProblem(err))
	}
	if !info.CanAddChildren {
		return badRequest("The connected account can't add files to that folder. Give it Content manager access on the shared drive.")
	}
	err = c.S.db.Write(c.Context(), func(q *store.Queries) error {
		if _, err := c.canManageConnections(q); err != nil {
			return err
		}
		if err := q.SetDriveRoot(c.Context(), id); err != nil {
			return err
		}
		return c.audit(c.Context(), q, "drive.root_set", "drive_google_account", "1", nil, map[string]any{"folderId": id})
	})
	if err != nil {
		return err
	}
	return c.driveStatus()
}
