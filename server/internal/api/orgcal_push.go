package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/orgcal"
	"officerdashboard/internal/store"
	"sort"
	"strings"
	"time"
)

// Google push notifications for the org calendars (design §9). Google POSTs an empty
// message to the hook when a watched calendar changes; the hook only marks that calendar
// dirty and the sync loop pulls it. The pull is the truth: the five-minute pull still runs,
// and covers any message Google drops.
const (
	orgHookPath = "/api/hooks/google-calendar"
	// orgChannelTTL is the lifetime asked for (Google's maximum); a channel is renewed with
	// less than orgChannelRenew left, and the old one stopped orgChannelOverlap later.
	orgChannelTTL     = 7 * 24 * time.Hour
	orgChannelRenew   = 24 * time.Hour
	orgChannelOverlap = 5 * time.Minute
	// orgOldChannelGiveUp drops a replaced channel Google keeps refusing to stop: it has
	// expired by then.
	orgOldChannelGiveUp = 8 * 24 * time.Hour
)

// robotsTxt lets Google's push sender (APIs-Google, which reads robots.txt) reach the hook
// and asks every crawler to stay out of the rest.
const robotsTxt = "User-agent: APIs-Google\nAllow: " + orgHookPath + "\n\nUser-agent: *\nDisallow: /\n"

func (c *Ctx) robots() error {
	c.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
	c.W.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = c.W.Write([]byte(robotsTxt))
	return nil
}

// googleCalendarHook receives Google's push messages. It needs no session (Google has
// none) and reads no body (Google sends none). Every request that names a channel gets 204,
// verified or not, so probing it learns nothing; a forged one changes nothing and never
// reaches Google.
func (c *Ctx) googleCalendarHook() error {
	if c.R.Method != http.MethodPost {
		c.W.Header().Set("Allow", http.MethodPost)
		return fail(405, "bad_request", "Use POST")
	}
	c.R.Body = http.MaxBytesReader(c.W, c.R.Body, 0)
	_ = c.R.Body.Close()
	h := c.R.Header
	id := h.Get("X-Goog-Channel-ID")
	if id == "" {
		return badRequest("Missing X-Goog-Channel-ID")
	}
	if !c.S.orgHookAccept(c.Context(), id, h.Get("X-Goog-Resource-ID"), h.Get("X-Goog-Channel-Token"), h.Get("X-Goog-Resource-State")) {
		c.S.orgHookWarn()
	}
	c.W.WriteHeader(http.StatusNoContent)
	return nil
}

// orgHookAccept verifies a message against the stored channels (current, or replaced and
// still in their overlap) and acts on it: "sync" confirms the channel, "exists" marks its
// calendar dirty. It reports whether the message verified.
func (s *Server) orgHookAccept(ctx context.Context, id, resource, token, state string) bool {
	if token == "" || resource == "" {
		return false
	}
	ref, wantResource, hash, err := s.db.Read().OrgChannelByID(ctx, id)
	if err != nil {
		return false
	}
	okResource := subtle.ConstantTimeCompare([]byte(resource), []byte(wantResource)) == 1
	okToken := subtle.ConstantTimeCompare([]byte(auth.SHA256Hex(token)), []byte(hash)) == 1
	if !okResource || !okToken {
		return false
	}
	switch state {
	case "sync":
		_ = s.db.Write(ctx, func(q *store.Queries) error { return q.MarkOrgChannel(ctx, id, true, s.nowMs()) })
	case "exists":
		_ = s.db.Write(ctx, func(q *store.Queries) error { return q.MarkOrgChannel(ctx, id, false, s.nowMs()) })
		s.orgMarkDirty(ref)
	}
	return true
}

// orgHookWarn logs a refused message at most once a minute, without its header values.
func (s *Server) orgHookWarn() {
	s.orgRunMu.Lock()
	defer s.orgRunMu.Unlock()
	if now := s.now(); now.Sub(s.orgHookWarnAt) >= time.Minute {
		s.orgHookWarnAt = now
		s.log.Warn("google calendar push message did not verify; ignored")
	}
}

// orgMarkDirty asks the loop to pull a calendar soon. Messages within the debounce window
// share one pass.
func (s *Server) orgMarkDirty(ref string) {
	s.orgRunMu.Lock()
	if s.orgDirty == nil {
		s.orgDirty = map[string]bool{}
	}
	s.orgDirty[ref] = true
	if s.orgHookPending {
		s.orgRunMu.Unlock()
		return
	}
	s.orgHookPending = true
	s.bg.Add(1)
	s.orgRunMu.Unlock()
	time.AfterFunc(s.orgHookDebounce, func() {
		defer s.bg.Done()
		s.orgRunMu.Lock()
		s.orgHookPending = false
		s.orgRunMu.Unlock()
		s.kickOrgCalendar()
	})
}

// takeOrgDirty returns and clears the calendars push messages marked dirty.
func (s *Server) takeOrgDirty() map[string]bool {
	s.orgRunMu.Lock()
	defer s.orgRunMu.Unlock()
	d := s.orgDirty
	s.orgDirty = nil
	return d
}

// orgPushAddress is the hook URL Google is given, or why push is off: "off"
// (ORG_CALENDAR_PUSH=off) or "local" (APP_URL is not a public https origin, which Google
// cannot reach).
func (s *Server) orgPushAddress() (address, reason string) {
	if s.cfg.OrgCalendarPushOff {
		return "", "off"
	}
	u, err := url.Parse(s.cfg.AppURL)
	if err != nil || u.Scheme != "https" || localHost(u.Hostname()) {
		return "", "local"
	}
	return strings.TrimRight(s.cfg.AppURL, "/") + orgHookPath, ""
}

func localHost(h string) bool {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast()
	}
	return false
}

// orgSyncChannels keeps one push channel open on each watched calendar: it opens missing
// ones, renews those near expiry or pointing at an old address, and stops replaced ones
// once their overlap ends. It is best effort: a failure is reported in Settings and retried
// with backoff, and never stops delivery or the pull.
func (s *Server) orgSyncChannels(ctx context.Context, client orgcal.Client, token string, targets map[string]string) {
	address, reason := s.orgPushAddress()
	now := s.now()
	chans, err := s.db.Read().OrgChannels(ctx)
	if err != nil {
		return
	}
	if reason != "" {
		targets = nil
	}
	have := map[string]store.OrgChannel{}
	for _, ch := range chans {
		if _, ok := targets[ch.CalendarRef]; !ok {
			// No longer watched (push turned off, or the calendar is gone): stop it now.
			if err := s.db.Write(ctx, func(q *store.Queries) error { return q.RetireOrgChannel(ctx, ch.CalendarRef, now.UnixMilli()) }); err != nil {
				return
			}
			continue
		}
		have[ch.CalendarRef] = ch
	}
	refs := make([]string, 0, len(targets))
	for ref := range targets {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	var failure error
	if reason == "" && !now.Before(s.orgPushNextTry) {
		for _, ref := range refs {
			if ch, ok := have[ref]; ok && ch.Address == address && ch.ExpiresAt-now.UnixMilli() > orgChannelRenew.Milliseconds() {
				continue
			}
			id, secret := "odcal-"+auth.RandomToken(18), auth.RandomToken(32)
			got, err := client.Watch(ctx, token, targets[ref], id, address, secret, orgChannelTTL)
			if err != nil {
				failure = err
				break
			}
			ch := store.OrgChannel{CalendarRef: ref, ChannelID: id, ResourceID: got.ResourceID, TokenHash: auth.SHA256Hex(secret), Address: address, ExpiresAt: got.ExpiresAt, CreatedAt: now.UnixMilli()}
			if err := s.db.Write(ctx, func(q *store.Queries) error {
				return q.ReplaceOrgChannel(ctx, ch, now.Add(orgChannelOverlap).UnixMilli())
			}); err != nil {
				failure = err
				break
			}
		}
		s.orgRunMu.Lock()
		switch {
		case failure == nil:
			s.orgPushFailures, s.orgPushNextTry, s.orgPushReason = 0, time.Time{}, ""
		case ctx.Err() != nil:
		default:
			s.orgPushFailures++
			s.orgPushNextTry = now.Add(calendarBackoff(s.orgPushFailures))
			s.orgPushReason = "failing"
			if orgcal.IsReason(failure, "push.webhookUrlUnauthorized") || strings.Contains(failure.Error(), "Unauthorized WebHook") {
				s.orgPushReason = "unverified_domain"
			}
			s.log.Warn("google calendar push channel not opened; the five-minute pull continues", "error", failure, "failures", s.orgPushFailures)
		}
		s.orgRunMu.Unlock()
	} else if reason != "" {
		s.orgRunMu.Lock()
		s.orgPushReason = reason
		s.orgRunMu.Unlock()
	}
	old, err := s.db.Read().DueOrgOldChannels(ctx, now.UnixMilli())
	if err != nil {
		return
	}
	for _, ch := range old {
		err := client.StopChannel(ctx, token, ch.ChannelID, ch.ResourceID)
		if err != nil && now.Before(time.UnixMilli(ch.StopAfter).Add(orgOldChannelGiveUp)) {
			continue // retried next pass
		}
		_ = s.db.Write(ctx, func(q *store.Queries) error { return q.DeleteOrgOldChannel(ctx, ch.ChannelID) })
	}
}

// orgStopChannels stops every channel at Google before the account is disconnected or replaced (a
// channel can only be stopped with the account that opened it). Best effort.
func (s *Server) orgStopChannels(ctx context.Context) {
	chans, err := s.db.Read().OrgAllChannels(ctx)
	if err != nil || len(chans) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	token, err := s.orgAccess(ctx)
	if err != nil {
		return
	}
	g := s.googleAt(s.cfg.AppURL, orgGoogleCallback)
	if g == nil {
		return
	}
	client := orgcal.Client{OAuth: g}
	for _, ch := range chans {
		if err := client.StopChannel(ctx, token, ch.ChannelID, ch.ResourceID); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			s.log.Warn("google calendar push channel of the old account not stopped; it expires by itself", "calendar", ch.CalendarRef)
		}
	}
}

// orgPushStatus is the push part of GET /api/settings/org-google/status.
func (s *Server) orgPushStatus(ctx context.Context) (map[string]any, error) {
	address, reason := s.orgPushAddress()
	chans, err := s.db.Read().OrgChannels(ctx)
	if err != nil {
		return nil, err
	}
	list := []map[string]any{}
	for _, ch := range chans {
		list = append(list, map[string]any{"calendar": ch.CalendarRef, "expiresAt": ch.ExpiresAt, "confirmed": ch.ConfirmedAt != nil, "lastMessageAt": ch.LastMessageAt})
	}
	if reason == "" {
		s.orgRunMu.Lock()
		reason = s.orgPushReason
		s.orgRunMu.Unlock()
	}
	var r any
	if reason != "" {
		r = reason
	}
	return map[string]any{"enabled": address != "", "reason": r, "channels": list}, nil
}
