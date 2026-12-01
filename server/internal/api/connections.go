package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"officerdashboard/internal/calendar"
	"officerdashboard/internal/files"
	"officerdashboard/internal/managed"
	"officerdashboard/internal/store"
)

// Settings, Connections: an owner pastes the Discord bot token, the notification webhook,
// the Google OAuth client and the Google service account here instead of editing host
// files. Each value is saved as a file in the managed secrets directory (managed.Dir),
// wins over the host's value, and takes effect at once. No route returns a saved secret.
//
// Discord sign-in, Cloudflare, SMTP, backup and tunnel keys are not here on purpose: a
// wrong sign-in secret would lock every officer out, and the others belong to the host.

const (
	connDiscordBot     = "discord-bot"
	connDiscordWebhook = "discord-webhook"
	connGoogleOAuth    = "google-oauth"
	connGoogleService  = "google-service-account"

	// connectionTestsPerMinute bounds, per owner, the calls that make the dashboard contact
	// Discord or Google with a pasted value (test and save).
	connectionTestsPerMinute = 20
	// connectionBodyLimit fits the largest value (a service account key file) with room.
	connectionBodyLimit = 300 << 10
)

// connEnableCommands turn the page from read-only to writable on an install made before
// the managed directory existed (docs/configuration.md, "Keys saved in the dashboard").
var connEnableCommands = []string{
	"cd <install-dir> && git pull --ff-only",
	"scripts/setup host --yes",
	"cd server/deploy && docker compose --env-file .env --env-file prod-image.env -f compose.cloudflare.yml up -d dashboard",
}

const connReadOnly = "This install cannot save keys from the dashboard yet. On the host, as root, run the commands shown, then reload this page. Until then keys stay in the host secret files."

type connField struct {
	Name, Key, Label string
	Secret           bool
}

type connDef struct {
	Name, Label, Purpose, Note, TestNote string
	Fields                               []connField
}

var connDefs = []connDef{
	{Name: connDiscordBot, Label: "Discord bot", Purpose: "Sends invitation links to new officers as Discord direct messages.",
		TestNote: "The test asks Discord who the token belongs to. Nothing is sent.",
		Fields:   []connField{{Name: "token", Key: managed.DiscordBotToken, Label: "Bot token", Secret: true}}},
	{Name: connDiscordWebhook, Label: "Discord notifications", Purpose: "Posts purchase request notifications and operational alerts to a Discord channel.",
		Note:     "Backup and update notifications are sent from the host and keep using the host's webhook file. To set it when there is none, run scripts/setup discord connect on the host. To replace it, run scripts/setup host --yes --rotate discord-webhook-url --rotate backup-discord-webhook-url --secret discord-webhook-url=FILE --secret backup-discord-webhook-url=FILE.",
		TestNote: "The test asks Discord whether the webhook exists. Nothing is posted.",
		Fields:   []connField{{Name: "url", Key: managed.DiscordWebhookURL, Label: "Webhook URL", Secret: true}}},
	{Name: connGoogleOAuth, Label: "Google OAuth client", Purpose: "Lets officers connect Google Calendar, and owners connect the organization calendar and Google Drive.",
		Note:     "Google accounts that are already connected stay connected when the client secret is replaced. A client ID from another Google Cloud project requires each account to reconnect.",
		TestNote: "Only the format is checked. Google verifies these values when an account connects: reconnect a Google account to confirm them.",
		Fields: []connField{
			{Name: "clientId", Key: managed.GoogleClientID, Label: "Client ID"},
			{Name: "clientSecret", Key: managed.GoogleClientSecret, Label: "Client secret", Secret: true},
		}},
	{Name: connGoogleService, Label: "Google service account", Purpose: "Stores uploaded files in Google Drive when no Google account is connected for Drive.",
		Note:     "The Drive root folder ID set here also replaces the folder chosen for a connected Google account.",
		TestNote: "The test requests one access token from Google with the key. No file is read or written.",
		Fields: []connField{
			{Name: "key", Key: managed.GoogleServiceAcct, Label: "Key file (JSON)", Secret: true},
			{Name: "driveRootFolderId", Key: managed.DriveRootFolderID, Label: "Drive root folder ID"},
		}},
}

func connByName(name string) (connDef, bool) {
	for _, d := range connDefs {
		if d.Name == name {
			return d, true
		}
	}
	return connDef{}, false
}

func (d connDef) keys() []string {
	out := make([]string, len(d.Fields))
	for i, f := range d.Fields {
		out[i] = f.Key
	}
	return out
}

type connFieldDTO struct {
	Name   string  `json:"name"`
	Label  string  `json:"label"`
	Secret bool    `json:"secret"`
	Set    bool    `json:"set"`
	Value  *string `json:"value"` // never set for a secret
}

type connDTO struct {
	Name      string         `json:"name"`
	Label     string         `json:"label"`
	Purpose   string         `json:"purpose"`
	Note      string         `json:"note"`
	TestNote  string         `json:"testNote"`
	State     string         `json:"state"`  // active | incomplete | unset
	Source    string         `json:"source"` // dashboard | host | none
	UpdatedAt *string        `json:"updatedAt"`
	UpdatedBy *string        `json:"updatedBy"`
	Fields    []connFieldDTO `json:"fields"`
}

type connTest struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// connection describes one connection as the page shows it: where its values come from,
// when a saved one last changed and who changed it. Secrets are reported as set or not.
func (s *Server) connection(ctx context.Context, q *store.Queries, d connDef) (connDTO, error) {
	values, saved := s.connValues()
	out := connDTO{Name: d.Name, Label: d.Label, Purpose: d.Purpose, Note: d.Note, TestNote: d.TestNote, State: "unset", Source: "none", Fields: []connFieldDTO{}}
	set, fromDashboard := 0, false
	var changed time.Time
	for _, f := range d.Fields {
		v := values[f.Key]
		dto := connFieldDTO{Name: f.Name, Label: f.Label, Secret: f.Secret, Set: v != ""}
		if v != "" {
			set++
			if !f.Secret {
				dto.Value = &v
			}
		}
		if at, ok := saved[f.Key]; ok {
			fromDashboard = true
			if at.After(changed) {
				changed = at
			}
		}
		out.Fields = append(out.Fields, dto)
	}
	switch {
	case set == len(d.Fields):
		out.State = "active"
	case set > 0:
		out.State = "incomplete"
	}
	switch {
	case fromDashboard:
		out.Source = "dashboard"
		at := isoMs(changed.UnixMilli())
		out.UpdatedAt = &at
		rows, err := q.Audit(ctx, store.AuditFilter{EntityType: "connection", EntityID: d.Name, Limit: 1})
		if err != nil {
			return out, err
		}
		if len(rows) == 1 && rows[0].ActorUserID != nil {
			if u, err := q.UserByID(ctx, *rows[0].ActorUserID); err == nil {
				out.UpdatedBy = &u.Name
			}
		}
	case set > 0:
		out.Source = "host"
	}
	return out, nil
}

// connectionOwner admits a signed-in owner using the dashboard directly. An agent acting
// for an owner and a service token are refused: a key is pasted by a person.
func (c *Ctx) connectionOwner() error {
	if c.Agent != "" {
		return forbidden("Connections cannot be managed through an agent")
	}
	_, err := c.ownerIn(c.S.db.Read())
	return err
}

func (c *Ctx) connectionsWritable() (bool, string) {
	cn := c.S.cfg.Connections
	if cn == nil || cn.Dir.Writable() != nil {
		return false, connReadOnly
	}
	return true, ""
}

func (c *Ctx) connectionsList() error {
	if err := c.connectionOwner(); err != nil {
		return err
	}
	out := []connDTO{}
	for _, d := range connDefs {
		dto, err := c.S.connection(c.Context(), c.S.db.Read(), d)
		if err != nil {
			return err
		}
		out = append(out, dto)
	}
	writable, reason := c.connectionsWritable()
	body := map[string]any{"writable": writable, "readOnlyReason": nil, "enableCommands": []string{}, "connections": out}
	if !writable {
		body["readOnlyReason"], body["enableCommands"] = reason, connEnableCommands
	}
	writeJSON(c.W, http.StatusOK, body)
	return nil
}

// connectionBody reads {values, force}. It parses the body itself rather than through the
// shared reader, and its errors name fields only: a pasted key must never reach an error
// message, a log line or the audit log.
func (c *Ctx) connectionBody(d connDef, required bool) (values map[string]string, force bool, err error) {
	raw, err := readBody(c, connectionBodyLimit)
	if err != nil {
		return nil, false, err
	}
	var body struct {
		Values map[string]string `json:"values"`
		Force  bool              `json:"force"`
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if json.Unmarshal(raw, &body) != nil {
			return nil, false, badRequest("Expected a JSON body with values")
		}
	}
	if len(body.Values) == 0 {
		if required {
			return nil, false, badRequest("Expected a JSON body with values")
		}
		return nil, false, nil
	}
	values = map[string]string{}
	for _, f := range d.Fields {
		v := strings.TrimSpace(body.Values[f.Name])
		if v == "" {
			return nil, false, badRequest(f.Label + " is required")
		}
		values[f.Key] = v
	}
	if len(body.Values) != len(d.Fields) {
		return nil, false, badRequest("Unknown field in values")
	}
	if msg := validateConnection(d.Name, values); msg != "" {
		return nil, false, badRequest(msg)
	}
	return values, body.Force, nil
}

func (c *Ctx) connectionLimit() error {
	if ok, wait := c.S.connLimit.allow(c.User.ID); !ok {
		c.W.Header().Set("Retry-After", strconv.Itoa(retryAfter(wait)))
		return fail(http.StatusTooManyRequests, "rate_limited", "Too many connection checks; try again in a minute")
	}
	return nil
}

func (c *Ctx) connectionTest() error {
	if err := c.connectionOwner(); err != nil {
		return err
	}
	d, ok := connByName(c.R.PathValue("name"))
	if !ok {
		return notFoundErr("Connection not found")
	}
	if err := c.connectionLimit(); err != nil {
		return err
	}
	values, _, err := c.connectionBody(d, false)
	if err != nil {
		return err
	}
	if values == nil {
		// No candidate: test what is in effect.
		all, _ := c.S.connValues()
		values = map[string]string{}
		for _, f := range d.Fields {
			if all[f.Key] == "" {
				writeJSON(c.W, http.StatusOK, connTest{false, d.Label + " is not set."})
				return nil
			}
			values[f.Key] = all[f.Key]
		}
		if msg := validateConnection(d.Name, values); msg != "" {
			writeJSON(c.W, http.StatusOK, connTest{false, msg})
			return nil
		}
	}
	writeJSON(c.W, http.StatusOK, c.S.testConnection(c.Context(), d.Name, values))
	return nil
}

func (c *Ctx) connectionPut() error {
	if err := c.connectionOwner(); err != nil {
		return err
	}
	d, ok := connByName(c.R.PathValue("name"))
	if !ok {
		return notFoundErr("Connection not found")
	}
	if err := c.connectionLimit(); err != nil {
		return err
	}
	values, force, err := c.connectionBody(d, true)
	if err != nil {
		return err
	}
	if ok, reason := c.connectionsWritable(); !ok {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "not_configured", Message: reason, Details: map[string]any{"enableCommands": connEnableCommands}}
	}
	test := c.S.testConnection(c.Context(), d.Name, values)
	if !test.OK && !force {
		return &APIError{Status: http.StatusConflict, Code: "conflict", Message: "The test failed, so nothing was saved: " + test.Message,
			Details: map[string]any{"reason": "test_failed", "test": test}}
	}
	dto, err := c.connectionChange(d, values, !test.OK)
	if err != nil {
		return err
	}
	writeJSON(c.W, http.StatusOK, map[string]any{"connection": dto, "test": test})
	return nil
}

func (c *Ctx) connectionDelete() error {
	if err := c.connectionOwner(); err != nil {
		return err
	}
	d, ok := connByName(c.R.PathValue("name"))
	if !ok {
		return notFoundErr("Connection not found")
	}
	if ok, reason := c.connectionsWritable(); !ok {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "not_configured", Message: reason, Details: map[string]any{"enableCommands": connEnableCommands}}
	}
	dto, err := c.connectionChange(d, nil, false)
	if err != nil {
		return err
	}
	writeJSON(c.W, http.StatusOK, map[string]any{"connection": dto})
	return nil
}

// resealGrace is how long after a client secret change the stored tokens are swept once
// more, for a token refresh that began under the old secret and was saved after the change.
var resealGrace = 30 * time.Second

// connectionChange saves values for a connection (or removes its saved files when values
// is nil), then swaps the affected clients in. One database transaction holds the owner
// check, the audit row and, when the Google client secret changes, the re-sealing of every
// stored Google token under the key derived from the new secret; the files are written as
// its last step. If any part fails nothing changes: the transaction rolls back, and a
// commit that fails after the files were written puts the files back.
func (c *Ctx) connectionChange(d connDef, values map[string]string, forced bool) (connDTO, error) {
	s := c.S
	s.connMu.Lock()
	defer s.connMu.Unlock()
	ctx := c.Context()
	dir := s.cfg.Connections.Dir
	before, _ := s.connValues()

	// The values in effect once the change is made.
	after := map[string]string{}
	for k, v := range before {
		after[k] = v
	}
	for _, f := range d.Fields {
		if values != nil {
			after[f.Key] = values[f.Key]
		} else {
			after[f.Key] = strings.TrimSpace(s.cfg.Connections.Host[f.Key])
		}
	}
	var sealer *calendar.Sealer
	if d.Name == connGoogleOAuth && after[managed.GoogleClientSecret] != "" && after[managed.GoogleClientID] != "" {
		sealer = calendar.NewSealer(after[managed.GoogleClientSecret])
		if before[managed.GoogleClientSecret] != after[managed.GoogleClientSecret] {
			sealer = sealer.WithEarlier(s.sealer())
			if old := before[managed.GoogleClientSecret]; old != "" {
				sealer = sealer.WithEarlier(calendar.NewSealer(old))
			}
		} else if cur := s.sealer(); cur != nil {
			sealer = cur
		}
	}

	var undo func() error
	var dto connDTO
	action := "connection.updated"
	if values == nil {
		action = "connection.cleared"
	}
	err := s.db.Write(ctx, func(q *store.Queries) error {
		undo = nil
		if _, err := c.ownerIn(q); err != nil {
			return err
		}
		was, err := s.connection(ctx, q, d)
		if err != nil {
			return err
		}
		if sealer != nil {
			if _, err := q.ResealGoogleTokens(ctx, sealer.Reseal); err != nil {
				return err
			}
		}
		now := connSnapshot(d, after, values != nil)
		if forced {
			now["savedAfterFailedTest"] = true
		}
		if err := c.audit(ctx, q, action, "connection", d.Name, connSnapshotDTO(was), now); err != nil {
			return err
		}
		if values != nil {
			undo, err = dir.Write(values)
		} else {
			undo, err = dir.Remove(d.keys()...)
		}
		if err != nil {
			s.log.Error("connection files could not be changed", "connection", d.Name, "error", err)
			return fail(http.StatusInternalServerError, "internal", "The key could not be saved on the host: "+err.Error())
		}
		dto, err = s.connection(ctx, q, d)
		if err != nil {
			_ = undo()
			undo = nil
		}
		return err
	})
	if err != nil {
		if undo != nil {
			if uerr := undo(); uerr != nil {
				s.log.Error("connection files could not be put back after a failed save", "connection", d.Name, "error", uerr)
			}
		}
		return connDTO{}, err
	}
	s.applyConnection(d.Name, after, sealer)
	if sealer != nil && before[managed.GoogleClientSecret] != after[managed.GoogleClientSecret] {
		time.AfterFunc(resealGrace, func() { s.resealSweep(sealer) })
	}
	s.log.Info("connection changed", "connection", d.Name, "action", action, "by", c.User.ID)
	return dto, nil
}

// resealSweep seals again any token written under the previous client secret after the
// change was committed. It only acts while sealer is still the one in use.
func (s *Server) resealSweep(sealer *calendar.Sealer) {
	if s.sealer() != sealer {
		return
	}
	err := s.db.Write(context.Background(), func(q *store.Queries) error {
		_, err := q.ResealGoogleTokens(context.Background(), sealer.Reseal)
		return err
	})
	if err != nil {
		s.log.Warn("stored Google tokens could not be checked after the client secret changed", "error", err)
	}
}

// connSnapshot and connSnapshotDTO are the audit record of a change: where the values
// come from and the values that are not secret. A secret is recorded as set or not.
func connSnapshot(d connDef, values map[string]string, saved bool) map[string]any {
	fields := map[string]any{}
	set := 0
	for _, f := range d.Fields {
		v := values[f.Key]
		if v != "" {
			set++
		}
		if f.Secret {
			fields[f.Name] = map[string]any{"set": v != ""}
		} else {
			fields[f.Name] = v
		}
	}
	source := "none"
	switch {
	case saved:
		source = "dashboard"
	case set > 0:
		source = "host"
	}
	return map[string]any{"source": source, "fields": fields}
}

func connSnapshotDTO(dto connDTO) map[string]any {
	fields := map[string]any{}
	for _, f := range dto.Fields {
		if f.Secret {
			fields[f.Name] = map[string]any{"set": f.Set}
		} else if f.Value != nil {
			fields[f.Name] = *f.Value
		} else {
			fields[f.Name] = ""
		}
	}
	return map[string]any{"source": dto.Source, "fields": fields}
}

var (
	// A Discord bot token is three base64url parts: the bot's ID, a timestamp and a signature.
	botTokenRE = regexp.MustCompile(`^[A-Za-z0-9_-]{17,40}\.[A-Za-z0-9_-]{5,10}\.[A-Za-z0-9_-]{25,90}$`)
	// https://discord.com/api/webhooks/<id>/<token>, optionally versioned (/api/v10/...).
	webhookPathRE  = regexp.MustCompile(`^/api(/v[0-9]{1,2})?/webhooks/[0-9]{15,22}/[A-Za-z0-9_-]{40,100}$`)
	googleClientRE = regexp.MustCompile(`^[0-9]{6,20}-[a-z0-9]{8,64}\.apps\.googleusercontent\.com$`)
	googleSecretRE = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
	driveFolderRE  = regexp.MustCompile(`^[A-Za-z0-9_-]{10,128}$`)
	serviceEmailRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{2,80}@[a-z0-9.-]{2,80}\.gserviceaccount\.com$`)
)

// discordWebhookHosts are the hosts Discord serves webhooks on.
var discordWebhookHosts = map[string]bool{"discord.com": true, "discordapp.com": true, "canary.discord.com": true, "ptb.discord.com": true}

const googleTokenURI = "https://oauth2.googleapis.com/token"

// validateConnection checks the shape of each value and returns what is wrong, in words
// that never repeat the value, or "" when the values are well formed.
func validateConnection(name string, values map[string]string) string {
	switch name {
	case connDiscordBot:
		if !botTokenRE.MatchString(values[managed.DiscordBotToken]) {
			return "This is not a Discord bot token. Copy it from the Developer Portal: your application, Bot, Reset Token."
		}
	case connDiscordWebhook:
		if !validWebhookURL(values[managed.DiscordWebhookURL]) {
			return "This is not a Discord webhook URL. It starts with https://discord.com/api/webhooks/ followed by the webhook's ID and token."
		}
	case connGoogleOAuth:
		if !googleClientRE.MatchString(values[managed.GoogleClientID]) {
			return "This is not a Google OAuth client ID. It ends in .apps.googleusercontent.com."
		}
		if !googleSecretRE.MatchString(values[managed.GoogleClientSecret]) {
			return "This is not a Google OAuth client secret. Copy it from the client's page in the Google Cloud console."
		}
	case connGoogleService:
		if msg := validServiceAccount(values[managed.GoogleServiceAcct]); msg != "" {
			return msg
		}
		if !driveFolderRE.MatchString(values[managed.DriveRootFolderID]) {
			return "This is not a Drive folder ID. It is the last part of the folder's address in Google Drive."
		}
	}
	return ""
}

func validWebhookURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.RawQuery != "" {
		return false
	}
	return discordWebhookHosts[u.Host] && webhookPathRE.MatchString(u.Path) && u.Path == u.EscapedPath()
}

func validServiceAccount(raw string) string {
	const notKey = "This is not a Google service account key. Paste the whole JSON key file downloaded from the Google Cloud console."
	var key struct {
		Type        string `json:"type"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
		TokenURI    string `json:"token_uri"`
	}
	if json.Unmarshal([]byte(raw), &key) != nil || key.Type != "service_account" {
		return notKey
	}
	if !serviceEmailRE.MatchString(key.ClientEmail) {
		return notKey
	}
	// The key is only ever exchanged at Google's token endpoint.
	if key.TokenURI != "" && key.TokenURI != googleTokenURI {
		return "The key file names a token address that is not Google's. Download a new key from the Google Cloud console."
	}
	if _, err := files.SignJWT(files.ServiceAccount{ClientEmail: key.ClientEmail, PrivateKey: key.PrivateKey}, 0); err != nil {
		return "The private key in the key file cannot be read. Download a new key from the Google Cloud console."
	}
	return ""
}

// testConnection checks well-formed values against Discord or Google. Its messages never
// repeat a value or a transport error (which can carry the address that was called).
func (s *Server) testConnection(ctx context.Context, name string, values map[string]string) connTest {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cn := s.cfg.Connections
	client := s.connHTTP(8 * time.Second)
	switch name {
	case connDiscordBot:
		base := "https://discord.com/api/v10"
		if cn != nil && cn.DiscordAPI != "" {
			base = cn.DiscordAPI
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/users/@me", nil)
		if err != nil {
			return connTest{false, "Discord could not be reached."}
		}
		req.Header.Set("Authorization", "Bot "+values[managed.DiscordBotToken])
		return discordAnswer(client, req, "Discord accepted the bot token.", "Discord rejected the bot token. Reset it in the Developer Portal and paste the new one.")
	case connDiscordWebhook:
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, values[managed.DiscordWebhookURL], nil)
		if err != nil {
			return connTest{false, "Discord could not be reached."}
		}
		return discordAnswer(client, req, "Discord recognizes the webhook. Nothing was posted.", "Discord does not recognize this webhook. It may have been deleted; create a new one in the channel's settings.")
	case connGoogleOAuth:
		return connTest{true, "The client ID and secret have the expected format. Google verifies them when an account connects: reconnect a Google account to confirm."}
	case connGoogleService:
		var acct files.ServiceAccount
		if json.Unmarshal([]byte(values[managed.GoogleServiceAcct]), &acct) != nil {
			return connTest{false, "The key file cannot be read."}
		}
		src := &files.ServiceAccountSource{Account: acct, HTTP: client}
		if cn != nil {
			src.URL = cn.GoogleTokenURL
		}
		if _, _, err := src.Token(ctx); err != nil {
			if strings.Contains(err.Error(), "Drive token failed") {
				return connTest{false, "Google rejected the service account key. It may have been deleted or disabled; create a new key in the Google Cloud console."}
			}
			return connTest{false, "Google could not be reached to check the key."}
		}
		return connTest{true, "Google issued an access token for the service account."}
	}
	return connTest{false, "Unknown connection."}
}

func discordAnswer(client *http.Client, req *http.Request, accepted, rejected string) connTest {
	req.Header.Set("User-Agent", "officer-dashboard (connection test)")
	res, err := client.Do(req)
	if err != nil {
		return connTest{false, "Discord could not be reached."}
	}
	res.Body.Close()
	switch {
	case res.StatusCode == http.StatusOK:
		return connTest{true, accepted}
	case res.StatusCode == http.StatusUnauthorized, res.StatusCode == http.StatusForbidden, res.StatusCode == http.StatusNotFound:
		return connTest{false, rejected}
	case res.StatusCode == http.StatusTooManyRequests:
		return connTest{false, "Discord is rate limiting the dashboard. Wait a minute and test again."}
	}
	return connTest{false, "Discord answered with an unexpected status (" + strconv.Itoa(res.StatusCode) + ")."}
}
