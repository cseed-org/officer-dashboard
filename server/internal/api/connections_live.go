package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/files"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
)

// Connections is what the server needs to let an owner replace the Discord and Google
// keys in Settings: the writable directory the keys are saved in, and what the host sets
// for each key, which a removed key falls back to.
type Connections struct {
	Dir managed.Dir
	// Host maps each managed key (managed.Keys) to the host's value, "" when unset.
	Host map[string]string
	// BaseFiles stores files when no service account is set: local disk, or nil for none.
	BaseFiles files.Store
	// HTTP carries the key tests and the rebuilt Discord and Google clients; nil uses
	// default clients. DiscordAPI and GoogleTokenURL replace Discord's API base and Google's
	// token endpoint. Tests set these.
	HTTP           *http.Client
	DiscordAPI     string
	GoogleTokenURL string
}

// liveClients are the clients built from keys an owner can replace at runtime. A value is
// never changed after it is stored: a save builds a new one and swaps the pointer, so a
// request sees one consistent set.
type liveClients struct {
	google    *calendar.Google
	sealer    *calendar.Sealer
	notifier  notify.Notifier
	dm        notify.DirectMessenger
	driveRoot string // DRIVE_ROOT_FOLDER_ID in effect; wins over the folder chosen in Settings
	webhook   bool   // a notification webhook is set
}

// google is the OAuth client for Google Calendar and Drive; nil when it is not configured.
func (s *Server) google() *calendar.Google { return s.live.Load().google }

// sealer seals stored Google tokens; nil when the OAuth client is not configured (its
// methods are safe on nil).
func (s *Server) sealer() *calendar.Sealer { return s.live.Load().sealer }

// notifier posts purchase request notifications: Discord, or the log without a webhook.
func (s *Server) notifier() notify.Notifier { return s.live.Load().notifier }

// dm sends invite DMs through the Discord bot; nil without a bot token.
func (s *Server) dm() notify.DirectMessenger { return s.live.Load().dm }

// errGoogleNotConfigured is returned when the OAuth client was removed while a Google
// operation was under way.
var errGoogleNotConfigured = errors.New("the Google OAuth client is not configured")

// sealedWrite runs fn in one write transaction with the sealer in use, for every write of
// a sealed Google token. Without a sealer nothing is written.
func (s *Server) sealedWrite(ctx context.Context, fn func(sl *calendar.Sealer, q *store.Queries) error) error {
	sl := s.sealer()
	if sl == nil {
		return errGoogleNotConfigured
	}
	if s.sealingMismatch.Load() {
		return errSealingKeyMismatch // it would seal under a key the stored tokens do not use
	}
	return s.db.Write(ctx, func(q *store.Queries) error { return fn(sl, q) })
}

// sealerFor is the token sealer for a client secret ("" when no client is configured):
// keyed when the install has a token sealing key, else derived from the secret (nil
// without one).
func (s *Server) sealerFor(secret string) *calendar.Sealer {
	if key := s.cfg.SealingKey; len(key) > 0 {
		return calendar.NewKeyedSealer(key, secret)
	}
	if secret == "" {
		return nil
	}
	return calendar.NewSealer(secret)
}

// openToken opens a stored token. One still sealed under the legacy client-secret key is
// moved to the token sealing key in place, so rows migrate as they are read. Not for use
// inside a write transaction.
func (s *Server) openToken(ctx context.Context, sl *calendar.Sealer, sealed string) (string, error) {
	plain, resealed, err := sl.OpenMigrating(sealed)
	if err == nil && resealed != "" && !s.sealingMismatch.Load() {
		werr := s.db.Write(ctx, func(q *store.Queries) error {
			_, err := q.ReplaceSealedToken(ctx, sealed, resealed)
			return err
		})
		if werr != nil {
			s.log.Warn("a stored Google token could not be moved to the token sealing key; it moves at its next use", "error", werr)
		}
	}
	return plain, err
}

// errClientChanged refuses a Google grant whose consent began under an OAuth client that
// is no longer the one in effect: that client issued it, and Google accepts it from no other.
var errClientChanged = errors.New("the Google OAuth client changed while the account was being connected")

// bindsClient is the check every OAuth callback makes before storing a grant: the client
// that exchanged the code (started, from the consent's cookie, and g) is still the one in
// effect. Run inside the write transaction that stores the grant.
func (s *Server) bindsClient(started string, g *calendar.Google) error {
	if s.clientChanging.Load() {
		return errClientChanged // a change of the client is being committed or undone
	}
	cur := s.google()
	if g == nil || cur == nil || started == "" || started != g.ClientID || cur.ClientID != g.ClientID {
		return errClientChanged
	}
	return nil
}

// grantBound reports whether a grant issued by clientID (nil: not recorded) works with g.
// Google accepts a grant only from the client that issued it.
func grantBound(clientID *string, g *calendar.Google) bool {
	return clientID == nil || g == nil || *clientID == g.ClientID
}

func (s *Server) driveRootEnv() string { return s.live.Load().driveRoot }
func (s *Server) webhookSet() bool     { return s.live.Load().webhook }

// connValues reads the value in effect for each managed key and whether it comes from a
// file saved in the dashboard. A saved file that cannot be used falls back to the host.
func (s *Server) connValues() (values map[string]string, saved map[string]time.Time) {
	values, saved = map[string]string{}, map[string]time.Time{}
	cn := s.cfg.Connections
	if cn == nil {
		return values, saved
	}
	for _, key := range managed.Keys() {
		if v, changed, ok, _ := cn.Dir.Read(key); ok {
			values[key], saved[key] = v, changed
			continue
		}
		values[key] = strings.TrimSpace(cn.Host[key])
	}
	return values, saved
}

func (s *Server) connHTTP(timeout time.Duration) *http.Client {
	c := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if cn := s.cfg.Connections; cn != nil && cn.HTTP != nil {
		c.Transport = cn.HTTP.Transport
	}
	return c
}

// applyConnection rebuilds the clients of one connection from values (the values in
// effect after a save or a removal) and swaps them in.
func (s *Server) applyConnection(name string, values map[string]string) {
	cn := s.cfg.Connections
	next := *s.live.Load()
	switch name {
	case connDiscordBot:
		next.dm = nil
		if token := values[managed.DiscordBotToken]; token != "" {
			bot := notify.NewDiscordBot(token)
			bot.HTTP = s.connHTTP(5 * time.Second)
			if cn != nil && cn.DiscordAPI != "" {
				bot.BaseURL = cn.DiscordAPI
			}
			next.dm = bot
		}
	case connDiscordWebhook:
		url := values[managed.DiscordWebhookURL]
		next.webhook = url != ""
		if url != "" {
			next.notifier = &notify.Discord{URL: url, HTTP: s.connHTTP(5 * time.Second)}
		} else {
			next.notifier = notify.Console{Log: s.log}
		}
		s.cfg.Alerts.SetURL(url)
	case connGoogleOAuth:
		id, secret := values[managed.GoogleClientID], values[managed.GoogleClientSecret]
		next.google, next.sealer = nil, s.sealerFor("")
		if id != "" && secret != "" {
			g := calendar.NewGoogle(id, secret, strings.TrimRight(s.cfg.AppURL, "/")+"/auth/google/callback")
			if cn != nil && cn.HTTP != nil {
				g.HTTP = &http.Client{Timeout: 10 * time.Second, Transport: cn.HTTP.Transport}
			}
			next.google = g
			next.sealer = s.sealerFor(secret)
		}
	case connGoogleService:
		key, root := values[managed.GoogleServiceAcct], values[managed.DriveRootFolderID]
		next.driveRoot = root
		var fallback files.Store = files.Unavailable{}
		if cn != nil && cn.BaseFiles != nil {
			fallback = cn.BaseFiles
		}
		switch {
		case key != "" && root != "":
			if d, err := files.NewDrive(key, root, s.driveHTTP()); err == nil {
				fallback = d
			} else {
				fallback = files.Unavailable{}
			}
		case key != "":
			fallback = files.Unavailable{} // a key without a root folder is not used
		}
		if w, ok := s.cfg.Files.(*storeSwitch); ok {
			w.setFallback(fallback)
			w.forget()
		}
	}
	s.live.Store(&next)
}
