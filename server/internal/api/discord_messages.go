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

	tamper = "This is a tampering signal, so operators always receive it."
)

type discordMessage struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Destination string `json:"destination"`
	Enabled     bool   `json:"enabled"`
	Locked      string `json:"lockedReason"`
}

var discordMessages = []discordMessage{
	{"request.submitted", "Purchase submitted", "A purchase request is submitted for review.", "channel", true, ""},
	{"request.approved", "Purchase approved", "A reviewer approves a purchase request or moves it back to approved.", "channel", true, ""},
	{"request.denied", "Purchase declined", "A reviewer declines a purchase request.", "channel", true, ""},
	{"request.fulfilled", "Purchase fulfilled", "A purchase is marked fulfilled, including by a purchasing agent.", "channel", true, ""},
	{"request.reimbursed", "Purchase reimbursed", "A reimbursement is recorded.", "channel", true, ""},
	{"request.held", "Purchase held", "A purchasing agent's reported total needs review.", "channel", true, ""},
	{"access-sync-unmanaged", "Unmanaged sign-in entries", "Cloudflare Access contains entries managed outside the dashboard.", "channel", true, "Entries added outside the dashboard can grant sign-in access. " + tamper},
	{"access-sync-drift", "Sign-in group changed", "Changes to the Cloudflare Access group hold further removals.", "channel", true, "Someone changed the sign-in group outside the dashboard. " + tamper},
	{"access-sync-removed", "Manual sign-in removals", "Someone removed people from the Cloudflare Access group by hand.", "channel", true, "Manual removals bypass the dashboard. " + tamper},
	{"access-sync-held", "Sign-in changes held", "Sign-in changes are waiting for approval.", "channel", true, ""},
	{"access-sync-group-changing", "Sign-in group keeps changing", "The dashboard skipped a write because the Cloudflare Access group kept changing.", "channel", true, ""},
	{"access-sync-quick-removal", "Recent sign-in access removed", "An entry was removed within ten minutes of being added.", "channel", true, "Short-lived access can hide misuse. " + tamper},
	{"access-sync-paused", "Sign-in sync paused after an error", "The sync paused after an internal error.", "channel", true, "An operator must resume sign-in sync."},
	{"access-sync-write-refused", "Sign-in write refused", "Cloudflare refused a write and the sync paused.", "channel", true, "An operator must resume sign-in sync."},
	{"access-sync-invalid-response", "Unexpected sign-in sync response", "Cloudflare returned an unexpected answer and the sync paused.", "channel", true, "An operator must resume sign-in sync."},
	{"access-sync-readback", "Sign-in changes could not be verified", "A write did not read back as expected and the sync paused.", "channel", true, "An operator must verify sign-in access and resume the sync."},
	{"access-group-missing", "Sign-in group missing", "The Cloudflare Access group is missing and the sync paused.", "channel", true, "An operator must restore the group before sign-in sync can resume."},
	{"access-token-rejected", "Sign-in sync token rejected", "Cloudflare rejected the sync credential.", "channel", true, "An operator must replace the credential to restore sign-in sync."},
	{"access-sync-failing", "Sign-in sync repeatedly failing", "Several consecutive sync attempts failed.", "channel", true, ""},
	{"access-revoke-refused", "Sign-in session could not be revoked", "A removed officer's session stays active until it expires.", "channel", true, "An operator needs to know when a removed officer can still use an active session."},
	{"access-revoke-failed", "Sign-in session revocation failed", "Cloudflare repeatedly refused to end a removed officer's session.", "channel", true, "An operator needs to know when a removed officer can still use an active session."},
	{"access-token-expiring", "Sign-in sync token expiring", "The Cloudflare sync credential expires within 30 days.", "channel", true, "Without the credential, the dashboard cannot detect sign-in tampering. " + tamper},
	{"access-sync-taken-over", "Sign-in sync took over a group", "The dashboard took over the configured Cloudflare Access group.", "channel", true, "Taking over a group changes who can sign in. " + tamper},
	{"access-sync-restored", "Sign-in access restored", "An authorized officer requested restoration of manually removed sign-in access.", "channel", true, "Restoring access reverses a manual removal. " + tamper},
	{"drive-revoked", "Drive connection expired", "Drive access was revoked or expired and uploads paused.", "channel", true, ""},
	{"drive-quota", "Drive storage warning", "Drive storage crossed the dashboard's warning threshold.", "channel", true, ""},
	{"drive-quota-full", "Drive upload out of storage", "A dashboard upload failed because Drive is full.", "channel", true, ""},
	{"drive-rate-limited", "Drive upload rate limited", "A dashboard upload failed after rate-limit retries.", "channel", true, ""},
	{"drive-export", "Drive export failed", "The readable event and program export failed.", "channel", true, ""},
	{"drive-export-timeout", "Drive export timed out", "The readable export reached its time limit.", "channel", true, ""},
	{"drive-export-quota", "Drive export out of storage", "Drive storage is full and the readable export could not finish.", "channel", true, ""},
	{"drive-export-rate", "Drive export rate limited", "The readable export failed after rate-limit retries.", "channel", true, ""},
	{"drive-backup-scan", "Drive backup scan failed", "The dashboard could not read the backup outbox.", "channel", true, "An operator must investigate interruptions to backup uploads."},
	{"drive-backup-stuck", "Drive backup waiting over 36 hours", "A snapshot has waited more than 36 hours for upload.", "channel", true, "An operator must investigate interruptions to backup uploads."},
	{"drive-backup-upload", "Drive backup upload failed", "A snapshot could not be uploaded to Drive.", "channel", true, "An operator must investigate interruptions to backup uploads."},
	{"drive-backup-retention", "Drive backup retention failed", "The dashboard could not clean up Drive backups.", "channel", true, ""},
	{discordInvite, "Officer invitation", "Sends the sign-in link when an inviter chooses Discord delivery.", "dm", true, "The inviter chooses Discord or link delivery for each invite on the Officers page."},
	{discordPurchaseOK, "Your purchase approved", "Tells the requester their purchase was approved.", "dm", false, ""},
	{discordPurchaseNo, "Your purchase declined", "Tells the requester their purchase was declined.", "dm", false, ""},
	{discordTeamAdded, "Added to a team", "Tells the officer which team they joined and what it allows.", "dm", false, ""},
	{discordTeamRemoved, "Removed from a team", "Tells the officer which team they left and what it allowed.", "dm", false, ""},
	{discordInviteAccepted, "Your invite accepted", "Tells the inviter when the new officer first signs in.", "dm", false, ""},
	{"host.backup.pressure", "Backup storage pressure", "Backups fell back to keeping 24 hourly snapshots.", "host", true, hostBackup},
	{"host.backup.budget", "Backup usage warning", "Backup usage reached 70% of a free-tier limit.", "host", true, hostBackup},
	{"host.backup.blocked", "Backup blocked", "Backup could not reserve storage or exceeded the daily budget.", "host", true, "An operator must restore backup capacity. " + hostBackup},
	{"host.backup.outbox-failed", "Backup outbox publish failed", "A snapshot could not be queued for Drive upload.", "host", true, hostBackup},
	{"host.backup.outbox-dropped", "Drive backup dropped from outbox", "The backup service dropped a snapshot that was still awaiting Drive upload.", "host", true, hostBackup},
	{"host.backup.failed", "Backup operation failed", "A scheduled backup or a backup command failed or was skipped.", "host", true, hostBackup},
	{"host.backup.paused", "Backups paused during shutdown", "The backup service is stopping and resumes on its next start.", "host", true, hostBackup},
	{"host.backup.stopped", "Backup command interrupted", "Host shutdown interrupted a backup command.", "host", true, hostBackup},
	{"host.update.blocked", "Update blocked for recovery", "A previous update needs operator recovery before another update can start.", "host", true, hostUpdate},
	{"host.update.preflight", "Update did not start", "Update preflight failed.", "host", true, hostUpdate},
	{"host.update.cleanup", "Update cleanup needs attention", "The dashboard is healthy and temporary update files need attention.", "host", true, hostUpdate},
	{"host.update.success", "Update succeeded", "The candidate version is healthy.", "host", true, hostUpdate},
	{"host.update.reverted", "Update rolled back", "The update failed and the previous version is running.", "host", true, hostUpdate},
	{"host.update.rollback-failed", "Production rollback failed", "The updater could not restore a healthy previous version.", "host", true, "An operator must recover production. " + hostUpdate},
	{"host.update.failed", "Update failed before stopping the dashboard", "The updater failed while the dashboard was still running.", "host", true, hostUpdate},
	{"host.worker.rejected", "Backup storage rejected access", "The backup storage Worker rejected one or more unauthenticated requests.", "host", true, hostWorker},
	{"host.worker.pruned", "Backup storage pruned snapshots", "The backup storage Worker deleted old snapshots.", "host", true, hostWorker},
	{"host.worker.read", "Backup snapshot read", "The backup storage Worker served a snapshot.", "host", true, hostWorker},
	{"host.test.purchase", "Purchase channel delivery check", "A dashboard command sends a test purchase notification.", "host", true, hostTest},
	{"host.test.ops", "Operations channel delivery check", "A dashboard command sends a test operations alert.", "host", true, hostTest},
	{"host.test.backup", "Backup service delivery check", "A backup service command sends a test alert.", "host", true, hostTest},
	{"host.test.worker", "Backup storage delivery check", "The backup storage Worker sends a test alert.", "host", true, hostTest},
	{"host.test.update", "Updater delivery check", "The updater sends a test alert.", "host", true, hostTest},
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
	if m.Locked != "" {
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
		if m.Locked == "" {
			on, err := q.DiscordMessageEnabled(ctx, m.ID, m.Enabled)
			if err != nil {
				return nil, err
			}
			out[i].Enabled = on
		}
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
		m, ok := discordMessageByID(id)
		if !ok || enabled == nil {
			return badRequest("Unknown Discord message or invalid setting")
		}
		if m.Locked != "" && !*enabled {
			return badRequest("This Discord message is always on")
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
				map[string]bool{"enabled": m.Enabled}, map[string]bool{"enabled": *next}); err != nil {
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
