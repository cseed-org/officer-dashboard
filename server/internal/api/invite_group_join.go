package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
)

// Joining through a group's link (invite_groups.go): the link, the email Cloudflare Access verified
// for this browser, and a Discord sign-in. The email decides who someone is. It comes only from the
// verified assertion of the request itself (access.go), never from anything else the browser sends.

// Why a join was refused, as /join?error= has it. joinUnavailable covers a wrong, expired or
// turned-off link, no verified email and an email that isn't waiting: the page must not tell which.
const (
	joinUnavailable = "unavailable"
	joinOwnInvite   = "own_invite" // the Discord account has an invite of its own
)

// joinCookieName carries the link's token through Discord sign-in, as inviteCookieName does.
const joinCookieName = "cseed_join"

// joinPreview tells the join page whether the link works for the email this browser is verified
// with. email is the caller's own address and is the same whatever the answer is.
func (c *Ctx) joinPreview() error {
	token := c.R.URL.Query().Get("token")
	if token == "" || len(token) > 128 {
		return badRequest("Invalid invite link")
	}
	email := c.verifiedEmail()
	_, _, err := groupPersonFor(c.Context(), c.S.db.Read(), auth.SHA256Hex(token), email, c.S.nowMs())
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	var shown *string
	if email != "" {
		shown = &email
	}
	writeJSON(c.W, 200, map[string]any{"valid": err == nil, "email": shown})
	return nil
}

// groupPersonFor finds who a verified email is in the group a link belongs to. Every refusal is
// store.ErrNotFound.
func groupPersonFor(ctx context.Context, q *store.Queries, tokenHash, email string, now int64) (*store.InviteGroup, *store.GroupPerson, error) {
	g, err := q.InviteGroupByToken(ctx, tokenHash)
	if err != nil {
		return nil, nil, err
	}
	// A link never makes an officer with no team: those can only be gone if they were deleted.
	if email == "" || !g.Live(now) || len(g.SubteamIDs) == 0 {
		return nil, nil, store.ErrNotFound
	}
	i := slices.IndexFunc(g.People, func(p store.GroupPerson) bool { return p.JoinedAt == nil && deref(p.Email) == email })
	if i < 0 {
		return nil, nil, store.ErrNotFound
	}
	return g, &g.People[i], nil
}

// joinGroup runs inside the sign-in transaction for a Discord account with no user row that came
// through a group's link. It makes the officer with the listed name, the verified school email and
// the group's teams. As with a single invite, it doesn't matter whether the teams got more
// permissions since or whether who invited them left.
func (s *Server) joinGroup(ctx context.Context, q *store.Queries, discordID string, avatar *string, tokenHash, email string) (userID, reason string, err error) {
	now := s.nowMs()
	g, person, err := groupPersonFor(ctx, q, tokenHash, email, now)
	if errors.Is(err, store.ErrNotFound) {
		return "", joinUnavailable, nil
	}
	if err != nil {
		return "", "", err
	}
	// Their own invite may name other teams, so it isn't used up or dropped for them. An expired one
	// makes room, as when the account is added by hand (adminUserCreate).
	own, err := q.PendingInviteByDiscordID(ctx, discordID)
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return "", "", err
	case own.ExpiresAt == nil || *own.ExpiresAt > now:
		return "", joinOwnInvite, nil
	default:
		if err := q.DeletePendingInvite(ctx, own.ID); err != nil {
			return "", "", err
		}
	}
	if err := q.ClaimGroupPerson(ctx, person.ID, now); err != nil {
		return "", "", err
	}
	id := auth.UUID()
	// The accepted invite row puts them through the same setup as every invitee.
	inv := store.Invite{ID: auth.UUID(), Name: person.Name, DiscordID: discordID, SubteamIDs: g.SubteamIDs, InvitedBy: g.CreatedBy, Method: "link",
		TokenHash: auth.SHA256Hex(auth.RandomToken(32)), SchoolEmail: &email, AccessEmail: &email}
	if err := q.InsertInvite(ctx, inv, now); err != nil {
		return "", "", err
	}
	if err := q.InsertUser(ctx, store.User{ID: id, DiscordID: discordID, Name: person.Name, AvatarURL: avatar, Role: auth.RoleOfficer, Active: true,
		SchoolEmail: &email, CreatedAt: store.Ms(now), UpdatedAt: store.Ms(now)}); err != nil {
		return "", "", err
	}
	if err := q.AcceptInvite(ctx, inv.ID, id, now); err != nil {
		return "", "", err
	}
	if err := q.SetGroupPersonUser(ctx, person.ID, id); err != nil {
		return "", "", err
	}
	// An account's email from here on, for the Access sync's hold on removals (see acceptInvite).
	if err := q.SetAccessMemberSource(ctx, email, "account"); err != nil {
		return "", "", err
	}
	if err := auditGroup(ctx, q, &id, now, "user.created", "user", id, map[string]any{"discordId": discordID, "name": person.Name, "role": auth.RoleOfficer,
		"schoolEmail": email, "accessEmail": email, "subteamIds": g.SubteamIDs, "via": "invite group", "inviteGroupId": g.ID, "inviteId": inv.ID}); err != nil {
		return "", "", err
	}
	return id, "", auditGroup(ctx, q, &id, now, "invite_group.joined", "invite_group", g.ID, map[string]any{"userId": id, "name": person.Name, "email": email, "waiting": len(g.Waiting()) - 1})
}

// auditGroup audits what happens outside a signed-in request: actor is who joined, nil for the server.
func auditGroup(ctx context.Context, q *store.Queries, actor *string, now int64, action, entity, id string, after any) error {
	return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), Action: action, EntityType: entity, EntityID: &id, ActorUserID: actor, AfterJSON: snapshot(after), CreatedAt: store.Ms(now)})
}

// joinRefused sends a refused join back to the page of the link.
func (c *Ctx) joinRefused(reason string) error {
	http.Redirect(c.W, c.R, "/join?error="+reason, http.StatusFound)
	return nil
}

// endOverdueGroups ends every group whose time is over, removing whoever still waits. A link stops
// working at its time without this; it frees the emails and erases the link.
func (s *Server) endOverdueGroups(ctx context.Context, q *store.Queries) (int, error) {
	now := s.nowMs()
	groups, err := q.OverdueInviteGroups(ctx, now)
	if err != nil {
		return 0, err
	}
	for i := range groups {
		g := &groups[i]
		if err := q.EndInviteGroup(ctx, g.ID, "expired", now); err != nil {
			return 0, err
		}
		waiting := g.Waiting()
		if err := auditGroup(ctx, q, nil, now, "invite_group.expired", "invite_group", g.ID, map[string]any{"joined": len(g.People) - len(waiting), "removed": len(waiting), "people": groupPeopleAudit(waiting)}); err != nil {
			return 0, err
		}
	}
	return len(groups), nil
}

// EndInviteGroups is one run of StartInviteGroups.
func (s *Server) EndInviteGroups(ctx context.Context) {
	overdue, err := s.db.Read().OverdueInviteGroups(ctx, s.nowMs())
	if err == nil && len(overdue) == 0 {
		return
	}
	n := 0
	if err == nil {
		err = s.db.Write(ctx, func(q *store.Queries) error {
			var err error
			n, err = s.endOverdueGroups(ctx, q)
			return err
		})
	}
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("ending expired group invites failed", "error", err)
		}
		return
	}
	if n > 0 {
		s.kickAccessSync()
	}
}

// StartInviteGroups ends expired group invites now and every minute until ctx ends.
// WaitBackgroundFor waits for it.
func (s *Server) StartInviteGroups(ctx context.Context) {
	s.bg.Go(func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			s.EndInviteGroups(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
}
