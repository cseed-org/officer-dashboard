package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/backupstatus"
	"officerdashboard/internal/drivebackup"
)

// setupStep is one step of installing with scripts/setup, as far as the dashboard can tell
// by itself: from its settings, its database and the backup service's note in the data
// volume. It never calls Cloudflare or Discord and never names a credential or a path.
// State is done, todo or unknown; Command is what to run on the host for it.
type setupStep struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	State   string `json:"state"`
	Detail  string `json:"detail"`
	Command string `json:"command"`
}

// setupBackupMaxAge is how old the last backup may be: the backup service runs hourly.
const setupBackupMaxAge = 3 * time.Hour

// SetupConfig records integration presence and the public documentation URL, never credentials or secret file paths.
type SetupConfig struct {
	BootstrapOwner, DiscordWebhook bool
	DocsURL                        string
}

type setupIntegration struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Action string `json:"action"`
	Docs   string `json:"docs"`
}

const setupDocs = "https://github.com/cseed-org/officer-dashboard/blob/main/docs/configuration.md"

func (c *Ctx) setupStatus() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	s := c.S
	docsURL := strings.TrimSpace(s.cfg.Setup.DocsURL)
	if docsURL == "" {
		docsURL = setupDocs
	}
	history, err := s.db.Read().SetupHistory(c.Context())
	if err != nil {
		return err
	}
	entries := []setupIntegration{}
	add := func(key, label string, present bool, hint string) {
		state := "missing"
		if present {
			state = "configured"
		}
		entries = append(entries, setupIntegration{key, label, state, hint, "env", docsURL})
	}
	drive := s.driveStatusBody(c.Context(), false)
	driveEmail, _ := drive["email"].(string)
	if strings.TrimSpace(driveEmail) == "" {
		driveEmail = "the connected Google account"
	}
	state, detail := "missing", "Connect a Google account and choose a shared drive folder."
	if drive["connected"] == true {
		detail = fmt.Sprintf("Connected as %s. Choose a root folder.", driveEmail)
		if drive["rootReachable"] == true && drive["canWrite"] == true {
			state, detail = "connected", fmt.Sprintf("%s ; %s", driveEmail, drive["rootName"])
		} else if drive["rootFolderId"] != "" {
			state, detail = "error", "Root folder is unreachable or cannot accept files. Check Drive access below."
		}
	} else if drive["storage"] == "drive" {
		// No connected account, but the server's service account stores files in Drive.
		if drive["rootReachable"] == true && drive["canWrite"] == true {
			rootName, _ := drive["rootName"].(string)
			state, detail = "configured", "Stored with the server's service account ; "+rootName
		} else {
			state, detail = "error", "The service account's root folder is unreachable or cannot accept files. Check Drive access below."
		}
	}
	if drive["needsReconnect"] == true {
		state, detail = "error", "Google Drive access expired or was revoked. Reconnect below."
	}
	if drive["configured"] != true && drive["connected"] == true {
		state, detail = "error", "The Google OAuth client is missing. Add it in Settings, Connections to use this account."
	}
	if usage, ok := drive["usage"].(map[string]any); ok {
		detail += fmt.Sprintf(" ; %v%% of DRIVE_QUOTA_BYTES used", usage["percent"])
	}
	lastExport := "no export yet"
	if history.LastExport != 0 {
		lastExport = setupRun(history.LastExport)
	}
	detail += " ; Last export: " + lastExport
	// The uploader verifies uploads but does not persist their timestamps.
	detail += " ; Last verified backup upload: managed by the backup container ; " + setupOutbox(drivebackup.OutboxDir(s.db.Path))
	entries = append(entries, setupIntegration{"drive", "Google Drive", state, detail, "connect", docsURL})
	email, reconnect, last, err := c.orgGoogleState()
	if err != nil {
		return err
	}
	state, detail = "missing", "Connect the organization's Google account."
	if email != nil {
		accountEmail := *email
		if strings.TrimSpace(accountEmail) == "" {
			accountEmail = "the connected Google account"
		}
		state, detail = "connected", "Connected as "+accountEmail
	}
	if reconnect || last != "" {
		state, detail = "error", "Calendar sync needs attention. Reconnect or retry below."
	}
	if s.google() == nil {
		if email != nil || reconnect || last != "" {
			state, detail = "error", "The Google OAuth client is missing. Add it in Settings, Connections to use this account."
		} else {
			state, detail = "missing", "Add the Google OAuth client in Settings, Connections."
		}
	}
	entries = append(entries, setupIntegration{"org-calendar", "Org Google Calendar", state, detail, "connect", docsURL})
	add("discord-login", "Discord login", s.cfg.Discord != nil, "Set DISCORD_CLIENT_ID and DISCORD_CLIENT_SECRET_FILE in host configuration.")
	add("discord-bot", "Discord bot", s.dm() != nil, "Add the bot token in Settings, Connections.")
	add("discord-webhook", "Discord notifications", s.webhookSet(), "Add the webhook URL in Settings, Connections.")
	add("smtp", "SMTP email", s.cfg.Mailer != nil, "Set SMTP_HOST and SMTP_FROM; use SMTP_USERNAME_FILE and SMTP_PASSWORD_FILE in host secrets.")
	cf := s.cfg.Cloudflare != nil && s.cfg.Cloudflare.Client != nil && s.cfg.Cloudflare.Client.Config.Token != ""
	add("cloudflare", "Cloudflare sync", cf, "Set CLOUDFLARE_API_TOKEN_FILE in host secrets and the account/resource IDs. Last sync: "+setupRun(history.LastCloudflare))
	entries = append(entries, setupIntegration{"d1-backups", "D1 backups", "configured", "Managed by the backup container. Last D1 upload: unavailable in dashboard status.", "none", docsURL})
	add("bootstrap-owner", "Bootstrap owner", s.cfg.Setup.BootstrapOwner, "Set BOOTSTRAP_OWNER_DISCORD_ID and BOOTSTRAP_OWNER_NAME in host configuration. Existing ownership survives restarts.")
	if s.sealingMismatch.Load() {
		entries = append(entries, setupIntegration{"sealing-key", "Token sealing key", "error",
			"The token sealing key on this host does not match the one the stored Google tokens were sealed with. Nothing was rewritten; Google connections and changes of the Google OAuth client are paused. " + sealingKeyMismatchFix,
			"env", docsURL})
	} else {
		add("sealing-key", "Token sealing key", len(s.cfg.SealingKey) > 0, "Run scripts/setup host --yes on the host and recreate the dashboard container: it creates secrets/app/token-sealing-key, which stored Google tokens are sealed with. Until then they are sealed with the Google OAuth client secret, which cannot be changed in Settings, Connections.")
	}
	steps, err := c.setupSteps()
	if err != nil {
		return err
	}
	c.W.Header().Set("Cache-Control", "no-store")
	writeJSON(c.W, http.StatusOK, map[string]any{"integrations": entries, "steps": steps})
	return nil
}

// setupSteps lists the scripts/setup steps in install order, each with whether it looks
// done and the command that does it.
func (c *Ctx) setupSteps() ([]setupStep, error) {
	s := c.S
	const verify = "scripts/setup verify"
	steps := []setupStep{}
	step := func(key, label, state, detail, command string) {
		steps = append(steps, setupStep{key, label, state, detail, command})
	}
	if s.cfg.Discord != nil {
		step("settings", "Host settings and Discord sign-in", "done", "DISCORD_CLIENT_ID and its client secret are set.", "scripts/setup discord --yes")
	} else {
		step("settings", "Host settings and Discord sign-in", "todo", "Discord sign-in is not configured, so nobody can sign in to the dashboard.",
			"scripts/setup host --yes, then scripts/setup discord --yes")
	}
	owners, err := s.db.Read().Owners(c.Context())
	if err != nil {
		return nil, err
	}
	if len(owners) > 0 {
		n := "1 owner"
		if len(owners) != 1 {
			n = fmt.Sprintf("%d owners", len(owners))
		}
		step("owner", "First owner", "done", n+" in the dashboard.", "scripts/setup discord connect")
	} else {
		step("owner", "First owner", "todo", "No owner yet.", "scripts/setup discord connect")
	}
	if s.webhookSet() {
		step("notifications", "Discord notifications", "done", "A notification webhook is set.", "scripts/setup discord connect")
	} else {
		step("notifications", "Discord notifications", "todo", "No notification webhook, so alerts reach nobody.", "scripts/setup discord connect")
	}
	at := func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
	note, err := backupstatus.Read(filepath.Dir(s.db.Path))
	switch {
	case err != nil:
		step("backups", "Backups", "unknown", "The backup service's status note cannot be read.", verify)
	case note == nil:
		step("backups", "Backups", "unknown", "The backup service has not reported yet. It does after each run: when it starts, then every hour.", verify)
	case !note.RecipientSet:
		step("backups", "Backups", "todo", "BACKUP_AGE_RECIPIENT is not set, so every backup fails. Last attempt "+at(note.LastAttempt)+".",
			"scripts/setup kit --age-recipient age1…")
	case note.LastSuccess.IsZero():
		step("backups", "Backups", "todo", "No backup has succeeded yet. Last attempt "+at(note.LastAttempt)+".", verify)
	case s.now().Sub(note.LastSuccess) > setupBackupMaxAge:
		step("backups", "Backups", "todo", "The last backup succeeded "+at(note.LastSuccess)+", more than 3 hours ago. Last attempt "+at(note.LastAttempt)+".", verify)
	default:
		step("backups", "Backups", "done", "The last backup succeeded "+at(note.LastSuccess)+".", verify)
	}
	// The access sync (the sign-in list): its saved state and the running server's last token check,
	// never a call to Cloudflare.
	sync := s.cfg.AccessSync
	st, err := s.db.Read().AccessSyncState(c.Context())
	if err != nil {
		return nil, err
	}
	var sum accesssync.Summary
	if sync == nil {
		sum = accesssync.Summarize(false, st, "", nil, "", s.now())
	} else {
		info, terr := sync.Token()
		sum = accesssync.Summarize(true, st, sync.GroupID(), info, terr, s.now())
	}
	syncState := map[string]string{accesssync.SummaryOff: "off", accesssync.SummaryRunning: "done"}[sum.State]
	if syncState == "" {
		syncState = "todo"
	}
	where := accesssync.Where
	if sum.State == accesssync.SummaryOff {
		where = "scripts/setup apply --token-file <values-dir>/cloudflare-token --access-sync-token-file <values-dir>/cloudflare-access-sync-token (docs/deploy/updating.md, the one-time sign-in emails step)"
	}
	step("tokens", "Service token expiry", "unknown",
		"The expiry dates are in setup-state.json on the host, which only root can read, so the dashboard cannot check them. The command warns 30 days before a token expires.", verify)
	step("access-sync", "Access sync", syncState, sum.Detail, where)
	return steps, nil
}

func setupRun(ms int64) string {
	if ms == 0 {
		return "never"
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

// setupOutbox reads local metadata only. Never include paths, filenames or raw errors
// in the response. The oldest timestamp shows how long a pending file has waited.
func setupOutbox(dir string) string {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return "Outbox exists: false"
	}
	if err != nil {
		return "Outbox exists: true ; Outbox readable: false"
	}
	var oldest time.Time
	for _, entry := range entries {
		match, _ := filepath.Match("dashboard-????-??-??.db.gz.age", entry.Name())
		if !match || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			continue // The uploader may have just removed a verified snapshot.
		}
		if err != nil {
			return "Outbox exists: true ; Outbox readable: false"
		}
		if oldest.IsZero() || info.ModTime().Before(oldest) {
			oldest = info.ModTime()
		}
	}
	if oldest.IsZero() {
		return "Outbox exists: true ; Pending files: false"
	}
	return "Outbox exists: true ; Pending files: true ; Oldest pending file: " + oldest.UTC().Format(time.RFC3339)
}
