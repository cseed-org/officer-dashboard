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
// a sealed Google token. It holds sealMu for reading from sealing to commit, so a change
// of the client secret (which holds it for writing) either re-seals what fn wrote or
// happens before fn seals: a token is never written under a key that was just replaced.
// Without a sealer nothing is written.
func (s *Server) sealedWrite(ctx context.Context, fn func(sl *calendar.Sealer, q *store.Queries) error) error {
	s.sealMu.RLock()
	defer s.sealMu.RUnlock()
	sl := s.sealer()
	if sl == nil {
		return errGoogleNotConfigured
	}
	return s.db.Write(ctx, func(q *store.Queries) error { return fn(sl, q) })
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
// effect after a save or a removal) and swaps them in. sealer, when not nil, replaces the
// token sealer (the caller made it while it sealed the stored tokens again).
func (s *Server) applyConnection(name string, values map[string]string, sealer *calendar.Sealer) {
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
		next.google, next.sealer = nil, nil
		if id != "" && secret != "" {
			g := calendar.NewGoogle(id, secret, strings.TrimRight(s.cfg.AppURL, "/")+"/auth/google/callback")
			if cn != nil && cn.HTTP != nil {
				g.HTTP = &http.Client{Timeout: 10 * time.Second, Transport: cn.HTTP.Transport}
			}
			next.google = g
			if next.sealer = sealer; sealer == nil {
				next.sealer = calendar.NewSealer(secret)
			}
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
