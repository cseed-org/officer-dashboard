package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
)

const (
	discordInvite         = "invite.dm"
	discordInviteAccepted = "invite.accepted.dm"
	discordPurchaseOK     = "request.approved.dm"
	discordPurchaseNo     = "request.denied.dm"
	discordTeamAdded      = "team.added.dm"
	discordTeamRemoved    = "team.removed.dm"

	hostBackup = "Sent by the backup service using its host webhook, including when the dashboard is unavailable."
	hostUpdate = "Sent by the updater using its host webhook, including when the dashboard is unavailable."
	hostWorker = "Sent by the backup storage Worker using its own webhook, independent of the dashboard."
	hostTest   = "Sent only when an operator runs a delivery check."

	prunedAlways = "From Worker revision 7, an alert about unusual removals is sent even when this is off. "

	tamper = "Disabling this alert can hide sign-in tampering."
)

type discordMessage struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Destination string `json:"destination"`
	Enabled     bool   `json:"enabled"`
	Sensitive   bool   `json:"sensitive"`
	Warning     string `json:"warning"`
}

var discordMessages = []discordMessage{
	{"request.submitted", "Purchase submitted", "A purchase request is submitted for review.", "channel", true, false, ""},
	{"request.approved", "Purchase approved", "A reviewer approves a purchase request or moves it back to approved.", "channel", true, false, ""},
	{"request.denied", "Purchase declined", "A reviewer declines a purchase request.", "channel", true, false, ""},
	{"request.fulfilled", "Purchase fulfilled", "A purchase is marked fulfilled, including by a purchasing agent.", "channel", true, false, ""},
	{"request.reimbursed", "Purchase reimbursed", "A reimbursement is recorded.", "channel", true, false, ""},
	{"request.held", "Purchase held", "A purchasing agent's reported total needs review.", "channel", true, false, ""},
	{"access-sync-unmanaged", "Unmanaged sign-in entries", "Cloudflare Access contains entries managed outside the dashboard.", "channel", true, true, "Entries added outside the dashboard can grant sign-in access. " + tamper},
	{"access-sync-drift", "Sign-in group changed", "Changes to the Cloudflare Access group hold further removals.", "channel", true, true, "Someone changed the sign-in group outside the dashboard. " + tamper},
	{"access-sync-removed", "Manual sign-in removals", "Someone removed people from the Cloudflare Access group by hand.", "channel", true, true, "Manual removals bypass the dashboard. " + tamper},
	{"access-sync-held", "Sign-in changes held", "Sign-in changes are waiting for approval.", "channel", true, false, ""},
	{"access-sync-group-changing", "Sign-in group keeps changing", "The dashboard skipped a write because the Cloudflare Access group kept changing.", "channel", true, false, ""},
	{"access-sync-quick-removal", "Recent sign-in access removed", "An entry was removed within ten minutes of being added.", "channel", true, true, "Short-lived access can hide misuse. " + tamper},
	{"access-sync-paused", "Sign-in sync paused after an error", "The sync paused after an internal error.", "channel", true, true, "An operator must resume sign-in sync."},
	{"access-sync-write-refused", "Sign-in write refused", "Cloudflare refused a write and the sync paused.", "channel", true, true, "An operator must resume sign-in sync."},
	{"access-sync-invalid-response", "Unexpected sign-in sync response", "Cloudflare returned an unexpected answer and the sync paused.", "channel", true, true, "An operator must resume sign-in sync."},
	{"access-sync-readback", "Sign-in changes could not be verified", "A write did not read back as expected and the sync paused.", "channel", true, true, "An operator must verify sign-in access and resume the sync."},
	{"access-group-missing", "Sign-in group missing", "The Cloudflare Access group is missing and the sync paused.", "channel", true, true, "An operator must restore the group before sign-in sync can resume."},
	{"access-token-rejected", "Sign-in sync token rejected", "Cloudflare rejected the sync credential.", "channel", true, true, "An operator must replace the credential to restore sign-in sync."},
	{"access-sync-failing", "Sign-in sync repeatedly failing", "Several consecutive sync attempts failed.", "channel", true, false, ""},
	{"access-revoke-failed", "Sign-in session revocation failed", "Cloudflare repeatedly refused to end a removed officer's session.", "channel", true, true, "An operator needs to know when a removed officer can still use an active session."},
	{"access-token-expiring", "Sign-in sync token expiring", "The Cloudflare sync credential expires within 30 days.", "channel", true, true, "Without the credential, the dashboard cannot detect sign-in tampering. " + tamper},
	{"access-sync-taken-over", "Sign-in emails taken over", "An owner recorded emails already in the Cloudflare Access group as the dashboard's own.", "channel", true, true, "Taking over emails changes who can sign in. " + tamper},
	{"access-sync-restored", "Sign-in access restored", "An authorized officer requested restoration of manually removed sign-in access.", "channel", true, true, "Restoring access reverses a manual removal. " + tamper},
	{"member-removal-unfinished", "Member removal not finished", "A member removal, or its undo, isn't finished: Cloudflare and the dashboard disagree. Sent once a day until it is.", "channel", true, true, "Until it is finished, the member's officer account may be on or off when it shouldn't be."},
	{"luma.half-full", "Luma event half full", "A Luma event reaches half of its capacity. Sent once per event.", "channel", true, false, ""},
	{"luma.sold-out", "Luma event sold out", "A Luma event fills up. Sent once per event.", "channel", true, false, ""},
	{"luma.waitlist", "Luma waitlist opened", "A full Luma event starts a waitlist. Sent once per event.", "channel", true, false, ""},
	{discordBotOffline, "Bot offline and back", "Dobby or the Discord bot hasn't reported to the dashboard for 15 minutes, and when it does again.", "channel", true, false, ""},
	{"drive-revoked", "Drive connection expired", "Drive access was revoked or expired and uploads paused.", "channel", true, false, ""},
	{"drive-quota", "Drive storage warning", "Drive storage crossed the dashboard's warning threshold.", "channel", true, false, ""},
	{"drive-quota-full", "Drive upload out of storage", "A dashboard upload failed because Drive is full.", "channel", true, false, ""},
	{"drive-rate-limited", "Drive upload rate limited", "A dashboard upload failed after rate-limit retries.", "channel", true, false, ""},
	{"drive-export", "Drive export failed", "The readable event and program export failed.", "channel", true, false, ""},
	{"drive-export-timeout", "Drive export timed out", "The readable export reached its time limit.", "channel", true, false, ""},
	{"drive-export-quota", "Drive export out of storage", "Drive storage is full and the readable export could not finish.", "channel", true, false, ""},
	{"drive-export-rate", "Drive export rate limited", "The readable export failed after rate-limit retries.", "channel", true, false, ""},
	{"drive-backup-scan", "Drive backup scan failed", "The dashboard could not read the backup outbox.", "channel", true, true, "An operator must investigate interruptions to backup uploads."},
	{"drive-backup-stuck", "Drive backup waiting over 36 hours", "A snapshot has waited more than 36 hours for upload.", "channel", true, true, "An operator must investigate interruptions to backup uploads."},
	{"drive-backup-upload", "Drive backup upload failed", "A snapshot could not be uploaded to Drive.", "channel", true, true, "An operator must investigate interruptions to backup uploads."},
	{"drive-backup-retention", "Drive backup retention failed", "The dashboard could not clean up Drive backups.", "channel", true, false, ""},
	{discordInvite, "Officer invitation", "Sends the sign-in link when an inviter chooses Discord delivery.", "dm", true, false, ""},
	{discordPurchaseOK, "Your purchase approved", "Tells the requester their purchase was approved.", "dm", false, false, ""},
	{discordPurchaseNo, "Your purchase declined", "Tells the requester their purchase was declined.", "dm", false, false, ""},
	{discordTeamAdded, "Added to a team", "Tells the officer which team they joined and what it allows.", "dm", false, false, ""},
	{discordTeamRemoved, "Removed from a team", "Tells the officer which team they left and what it allowed.", "dm", false, false, ""},
	{discordInviteAccepted, "Your invite accepted", "Tells the inviter when the new officer first signs in.", "dm", false, false, ""},
	{"host.backup.pressure", "Backup storage pressure", "Backups fell back to keeping 24 hourly snapshots.", "host", true, false, hostBackup},
	{"host.backup.budget", "Backup usage warning", "Backup usage reached 70% of a free-tier limit.", "host", true, false, hostBackup},
	{"host.backup.blocked", "Backup blocked", "Backup could not reserve storage or exceeded the daily budget.", "host", true, true, "An operator must restore backup capacity. " + hostBackup},
	{"host.backup.outbox-failed", "Backup outbox publish failed", "A snapshot could not be queued for Drive upload.", "host", true, false, hostBackup},
	{"host.backup.outbox-dropped", "Drive backup dropped from outbox", "The backup service dropped a snapshot that was still awaiting Drive upload.", "host", true, false, hostBackup},
	{"host.backup.failed", "Backup operation failed", "A scheduled backup or a backup command failed or was skipped.", "host", true, false, hostBackup},
	{"host.backup.paused", "Backups paused during shutdown", "The backup service is stopping and resumes on its next start.", "host", true, false, hostBackup},
	{"host.backup.stopped", "Backup command interrupted", "Host shutdown interrupted a backup command.", "host", true, false, hostBackup},
	{"host.backup.worker-revision", "Backup Worker needs redeploy", "The backup storage Worker runs an older revision than this release needs. Sent once per revision pair.", "host", true, false, hostBackup},
	{"host.update.blocked", "Update blocked for recovery", "A previous update needs operator recovery before another update can start.", "host", true, false, hostUpdate},
	{"host.update.preflight", "Update did not start", "Update preflight failed.", "host", true, false, hostUpdate},
	{"host.update.cleanup", "Update cleanup needs attention", "The dashboard is healthy and temporary update files need attention.", "host", true, false, hostUpdate},
	{"host.update.success", "Update succeeded", "The candidate version is healthy.", "host", true, false, hostUpdate},
	{"host.update.reverted", "Update rolled back", "The update failed and the previous version is running.", "host", true, false, hostUpdate},
	{"host.update.rollback-failed", "Production rollback failed", "The updater could not restore a healthy previous version.", "host", true, true, "An operator must recover production. " + hostUpdate},
	{"host.update.failed", "Update failed before stopping the dashboard", "The updater failed while the dashboard was still running, or could not record an update that is live.", "host", true, false, hostUpdate},
	{"host.worker.rejected", "Backup storage rejected access", "The backup storage Worker rejected one or more unauthenticated requests.", "host", true, true, "Disabling this alert can hide attempts to access backups without authorization. " + hostWorker},
	{"host.worker.pruned", "Backup storage pruned snapshots", "The backup storage Worker deleted more than three old snapshots at once, as after a change of schedule.", "host", true, false, prunedAlways + hostWorker},
	{"host.worker.read", "Backup snapshot read", "The backup storage Worker served a snapshot.", "host", true, true, "Disabling this alert hides notifications when backup snapshots are read. " + hostWorker},
	{"host.test.purchase", "Purchase channel delivery check", "A dashboard command sends a test purchase notification.", "host", true, false, hostTest},
	{"host.test.ops", "Operations channel delivery check", "A dashboard command sends a test operations alert.", "host", true, false, hostTest},
	{"host.test.backup", "Backup service delivery check", "A backup service command sends a test alert.", "host", true, false, hostTest},
	{"host.test.worker", "Backup storage delivery check", "The backup storage Worker sends a test alert.", "host", true, false, hostTest},
	{"host.test.update", "Updater delivery check", "The updater sends a test alert.", "host", true, false, hostTest},
}

func discordMessageByID(id string) (discordMessage, bool) {
	i := slices.IndexFunc(discordMessages, func(m discordMessage) bool { return m.ID == id })
	if i < 0 {
		return discordMessage{}, false
	}
	return discordMessages[i], true
}

func (s *Server) discordEnabled(ctx context.Context, id string) bool {
	m, ok := discordMessageByID(id)
	if !ok {
		// Preserve delivery for callers outside the catalog, such as diagnostics.
		return true
	}
	on, err := s.db.Read().DiscordMessageEnabled(ctx, id, m.Enabled)
	if err != nil {
		// Fall back to the catalog default: a read failure must neither mute a
		// default-on alert nor opt anyone in to an optional message.
		s.log.Warn("could not read Discord message setting; using its default", "message_id", id, "default", m.Enabled, "err", err)
		return m.Enabled
	}
	return on
}

func readDiscordMessages(ctx context.Context, q *store.Queries) ([]discordMessage, error) {
	out := slices.Clone(discordMessages)
	for i, m := range out {
		on, err := q.DiscordMessageEnabled(ctx, m.ID, m.Enabled)
		if err != nil {
			return nil, err
		}
		out[i].Enabled = on
	}
	return out, nil
}

func (c *Ctx) discordMessagesGet() error {
	ctx := c.Context()
	var out []discordMessage
	err := c.S.db.ReadTx(ctx, func(q *store.Queries) error {
		if _, err := c.canManageConnections(q); err != nil {
			return err
		}
		var err error
		out, err = readDiscordMessages(ctx, q)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, http.StatusOK, map[string]any{"messages": out})
	return nil
}

func (c *Ctx) discordMessagesPut() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	raw, err := readBody(c, 8<<10)
	if err != nil {
		return err
	}
	var body struct {
		Messages map[string]*bool `json:"messages"`
	}
	if json.Unmarshal(raw, &body) != nil || len(body.Messages) == 0 {
		return badRequest("Expected a map of Discord message settings")
	}
	for id, enabled := range body.Messages {
		_, ok := discordMessageByID(id)
		if !ok || enabled == nil {
			return badRequest("Unknown Discord message or invalid setting")
		}
	}

	ctx := c.Context()
	var out []discordMessage
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.canManageConnections(q); err != nil {
			return err
		}
		var err error
		out, err = readDiscordMessages(ctx, q)
		if err != nil {
			return err
		}
		for i, m := range out {
			next, ok := body.Messages[m.ID]
			if !ok || *next == m.Enabled {
				continue
			}
			if err := q.SetDiscordMessage(ctx, m.ID, *next); err != nil {
				return err
			}
			if err := c.audit(ctx, q, "discord_message.updated", "discord_message", m.ID,
				map[string]any{"name": m.Label, "enabled": m.Enabled}, map[string]any{"name": m.Label, "enabled": *next}); err != nil {
				return err
			}
			out[i].Enabled = *next
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, http.StatusOK, map[string]any{"messages": out})
	return nil
}

func (c *Ctx) discordMessageTest() error {
	if _, err := c.canManageConnections(c.S.db.Read()); err != nil {
		return err
	}
	m, ok := discordMessageByID(c.R.PathValue("id"))
	if !ok || m.Destination != "channel" {
		return notFoundErr("Discord channel message not found")
	}
	if err := c.connectionLimit(); err != nil {
		return err
	}
	result := connTest{Message: "Discord test message delivered."}
	err := c.S.Alerts().Test(c.Context(), "TEST: "+m.Label+". "+m.Description)
	if err == nil {
		result.OK = true
	} else {
		result.Message = err.Error()
	}
	writeJSON(c.W, http.StatusOK, result)
	return nil
}

func (s *Server) sendPurchaseNotice(ctx context.Context, id string, e notify.Event, link string) {
	n := s.notifier()
	if s.discordEnabled(ctx, id) {
		n.Notify(ctx, e, link)
		return
	}
	// Turned off in Settings: leave a trace like a muted ops alert.
	s.log.Info("purchase notice not sent", "message_id", id, "event", e.Type, "muted", true)
	if _, ok := n.(notify.Console); ok {
		n.Notify(ctx, e, link)
	}
}
