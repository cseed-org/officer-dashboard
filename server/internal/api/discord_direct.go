package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
)

func (s *Server) sendOptionalDM(ctx context.Context, id, recipient, content string) {
	dm := s.dm()
	ctx = context.WithoutCancel(ctx)
	if dm == nil || recipient == "" || !s.discordEnabled(ctx, id) {
		return
	}
	if err := dm.SendDM(ctx, recipient, content); err != nil {
		var de *notify.DMError
		if errors.As(err, &de) {
			s.log.Warn("optional Discord DM failed", "message_id", id, "status", de.Status, "code", de.Code)
		} else {
			s.log.Warn("optional Discord DM failed", "message_id", id)
		}
	}
}

func (c *Ctx) purchaseDecisionDM(r *store.Request, id, decision string) {
	if c.S.dm() == nil || c.User != nil && c.User.ID == r.RequesterID {
		// Nobody needs a DM about a decision they made on their own request.
		return
	}
	ctx := context.WithoutCancel(c.Context())
	requester, err := c.S.db.Read().UserByID(ctx, r.RequesterID)
	if err != nil || !requester.Active {
		return
	}
	link := c.S.link(requestPage(r.ID), c.R)
	c.deliverDiscordDMs([]optionalDM{{id, requester.DiscordID, "Your purchase request " + r.Number + " was " + decision + ".\n" + link}})
}

// inviteAcceptedDM is called only after a new account and its accepted invite commit.
func (c *Ctx) inviteAcceptedDM(userID string) {
	if userID == "" || c.S.dm() == nil {
		return
	}
	ctx := context.WithoutCancel(c.Context())
	q := c.S.db.Read()
	inv, err := q.InviteForUser(ctx, userID)
	if err != nil {
		return
	}
	inviter, err := q.UserByID(ctx, inv.InvitedBy)
	if err != nil || !inviter.Active {
		return
	}
	link := c.S.link("/officers", c.R)
	c.deliverDiscordDMs([]optionalDM{{discordInviteAccepted, inviter.DiscordID, inv.Name + " accepted your officer invitation.\n" + link}})
}

type optionalDM struct{ id, recipient, content string }

func (c *Ctx) deliverDiscordDMs(messages []optionalDM) {
	if len(messages) == 0 || c.S.dm() == nil {
		return
	}
	s := c.S
	s.bg.Go(func() {
		for _, m := range messages {
			s.sendOptionalDM(context.Background(), m.id, m.recipient, m.content)
		}
	})
}

func (c *Ctx) deletedTeamDMs(q *store.Queries, id, reassignTo string) []optionalDM {
	if c.S.dm() == nil {
		return nil
	}
	ctx := c.Context()
	removed, _ := q.DiscordMessageEnabled(ctx, discordTeamRemoved, false)
	added, _ := q.DiscordMessageEnabled(ctx, discordTeamAdded, false)
	if !removed && !added {
		return nil
	}
	members, err := q.DiscordTeamMembers(ctx, id)
	if err != nil {
		return nil
	}
	var messages []optionalDM
	for _, member := range members {
		var next []string
		if member.OnlyTeam && reassignTo != "" {
			next = []string{reassignTo}
		}
		messages = append(messages, c.teamChangeDMs(q, member.DiscordID, []string{id}, next)...)
	}
	return messages
}

// Use the display names of the permissions granted by the team. An officer can
// still have the same permissions through other teams or ownership.
var discordPermissionNames = map[auth.Permission]string{
	auth.InviteOfficers:       "invite and add officers",
	auth.EditOfficers:         "edit officers",
	auth.DeactivateAccounts:   "deactivate accounts",
	auth.ManageTeams:          "manage teams",
	auth.OrganizationSettings: "manage organization settings",
	auth.ApprovePurchases:     "approve purchases",
	auth.ManageLaunchpad:      "manage Launchpad",
	auth.AuditLogAndTokens:    "read the audit log and manage service tokens",
	auth.ManageConnections:    "manage connections",
	auth.ApproveSignInChanges: "approve sign-in changes",
	auth.Admin:                "grant and revoke team permissions",
	auth.HandlesDesign:        "handle design requests",
}

// savedTeamDMs compares next with the user's stored team memberships.
func (c *Ctx) savedTeamDMs(q *store.Queries, u *store.User, next []string) ([]optionalDM, error) {
	had, err := q.UserSubteams(c.Context(), u.ID)
	if err != nil {
		return nil, err
	}
	return c.teamChangeDMs(q, u.DiscordID, had, next), nil
}

// teamChangeDMs captures actual membership changes and the permissions of each
// affected team. Build inside the transaction (before a team is deleted), then
// deliver only after commit. Failures to build a DM do not prevent the write.
func (c *Ctx) teamChangeDMs(q *store.Queries, recipient string, before, after []string) []optionalDM {
	if recipient == "" || sameTeams(before, after) || c.S.dm() == nil {
		return nil
	}
	if c.User != nil && c.User.DiscordID == recipient {
		// Nobody needs a DM about a change they made themselves.
		return nil
	}
	ctx := c.Context()
	link := c.S.link("/settings#profile", c.R)
	var messages []optionalDM
	add := func(id, heading string, from, to []string) {
		enabled, err := q.DiscordMessageEnabled(ctx, id, false)
		if err != nil || !enabled {
			return
		}
		var details []string
		for _, teamID := range from {
			if slices.Contains(to, teamID) {
				continue
			}
			team, err := q.SubteamByID(ctx, teamID)
			if err != nil {
				continue
			}
			permissions, err := q.TeamPermissions(ctx, teamID)
			if err != nil {
				continue
			}
			names := make([]string, 0, len(permissions))
			for _, p := range permissions {
				names = append(names, discordPermissionNames[p])
			}
			allowed := "no additional permissions"
			if len(names) > 0 {
				allowed = strings.Join(names, ", ")
			}
			details = append(details, fmt.Sprintf("%s (%s)", team.Name, allowed))
		}
		if len(details) > 0 {
			for _, detail := range details {
				messages = append(messages, optionalDM{id, recipient, heading + " " + detail + ".\n" + link})
			}
		}
	}
	add(discordTeamAdded, "You were added to", after, before)
	add(discordTeamRemoved, "You were removed from", before, after)
	return messages
}
