package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/notify"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// inviteTTL is how long an invite link and its Discord ID match stay valid.
const inviteTTL = 7 * 24 * time.Hour

// InviteDTO is an invite as someone with Invite and add officers sees it. The token is never part of it.
type InviteDTO struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	DiscordID   string       `json:"discordId"`
	Subteams    []SubteamDTO `json:"subteams"`
	InvitedBy   *UserSummary `json:"invitedBy"`
	Method      string       `json:"method"`
	Status      string       `json:"status"` // pending | expired | accepted | onboarded
	DMSentAt    *string      `json:"dmSentAt"`
	DMError     *string      `json:"dmError"`
	CreatedAt   string       `json:"createdAt"`
	ExpiresAt   *string      `json:"expiresAt"`
	AcceptedAt  *string      `json:"acceptedAt"`
	OnboardedAt *string      `json:"onboardedAt"`
	UserID      *string      `json:"userId"`
	// The invitee's school and personal email, and whether the personal one is used for
	// sign-in. AccessEmail is the result: where their Cloudflare sign-in PIN will go.
	// Read-only.
	SchoolEmail      *string `json:"schoolEmail"`
	PersonalEmail    *string `json:"personalEmail"`
	UsePersonalEmail bool    `json:"usePersonalEmail"`
	AccessEmail      *string `json:"accessEmail"`
	// Access is the invite's Cloudflare access state (set when the list is read).
	Access *AccessStateDTO `json:"access,omitempty"`
}

type SubteamDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DMResult says what happened to the Discord DM for this invite.
type DMResult struct {
	Status  string  `json:"status"` // sent | failed | not_configured | skipped
	SentAt  *string `json:"sentAt"`
	Message *string `json:"message"`
}

func inviteStatus(i *store.Invite, now int64) string {
	switch {
	case i.OnboardedAt != nil:
		return "onboarded"
	case i.AcceptedAt != nil:
		return "accepted"
	case i.ExpiresAt != nil && *i.ExpiresAt <= now:
		return "expired"
	}
	return "pending"
}

type peopleIndex struct {
	users    map[string]*store.User
	subteams map[string]store.Subteam
}

func loadPeople(ctx context.Context, q *store.Queries) (*peopleIndex, error) {
	users, err := q.Users(ctx)
	if err != nil {
		return nil, err
	}
	teams, err := q.Subteams(ctx)
	if err != nil {
		return nil, err
	}
	p := &peopleIndex{users: map[string]*store.User{}, subteams: map[string]store.Subteam{}}
	for i := range users {
		p.users[users[i].ID] = &users[i]
	}
	for _, t := range teams {
		p.subteams[t.ID] = t
	}
	return p, nil
}

func (p *peopleIndex) subteam(id string) *SubteamDTO {
	if t, ok := p.subteams[id]; ok {
		return &SubteamDTO{ID: t.ID, Name: t.Name}
	}
	return nil
}

// teams resolves team ids to their names, skipping any that no longer exist. Never nil.
func (p *peopleIndex) teams(ids []string) []SubteamDTO {
	out := make([]SubteamDTO, 0, len(ids))
	for _, id := range ids {
		if t := p.subteam(id); t != nil {
			out = append(out, *t)
		}
	}
	return out
}

func (p *peopleIndex) invite(i *store.Invite, now int64) InviteDTO {
	d := InviteDTO{ID: i.ID, Name: i.Name, DiscordID: i.DiscordID, Subteams: p.teams(i.SubteamIDs), Method: i.Method,
		Status: inviteStatus(i, now), DMSentAt: isoPtr(i.DMSentAt), DMError: i.DMError, CreatedAt: isoMs(i.CreatedAt),
		ExpiresAt: isoPtr(i.ExpiresAt), AcceptedAt: isoPtr(i.AcceptedAt), OnboardedAt: isoPtr(i.OnboardedAt), UserID: i.UserID, SchoolEmail: i.SchoolEmail, PersonalEmail: i.PersonalEmail, UsePersonalEmail: i.AccessUsePersonal, AccessEmail: i.AccessEmail}
	if u, ok := p.users[i.InvitedBy]; ok {
		s := userSummary(u)
		d.InvitedBy = &s
	}
	return d
}

func (c *Ctx) invitesList() error {
	if _, err := c.can(auth.InviteOfficers); err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	people, err := loadPeople(ctx, q)
	if err != nil {
		return err
	}
	rows, err := q.Invites(ctx, 200)
	if err != nil {
		return err
	}
	access, err := c.accessIndex(ctx, q)
	if err != nil {
		return err
	}
	out := make([]InviteDTO, len(rows))
	for i := range rows {
		out[i] = people.invite(&rows[i], c.S.nowMs())
		if rows[i].AcceptedAt == nil {
			out[i].Access = accessState(access, rows[i].AccessEmail, inviteWanted(&rows[i], c.S.nowMs()))
		}
	}
	writeJSON(c.W, 200, map[string]any{"invites": out, "dmConfigured": c.S.dm() != nil, "accessSync": c.S.cfg.AccessSync != nil})
	return nil
}

// hasAccount refuses an invite for someone who has an account, and says what to do instead. Whether
// an account that is off is a former officer's is only for Edit officers.
func (c *Ctx) hasAccount(ctx context.Context, q *store.Queries, owner *store.User) error {
	if owner.Active {
		return conflict(fmt.Sprintf("That Discord account already belongs to %s. They can sign in now.", owner.Name))
	}
	if _, err := c.canIn(q, auth.EditOfficers); err != nil || c.Agent != "" {
		return conflict(fmt.Sprintf("That Discord account belongs to %s, whose account is off. Ask someone with Edit officers and Deactivate accounts to bring them back instead of inviting.", owner.Name))
	}
	if err := notFormer(ctx, q, owner); err != nil {
		return err
	}
	return conflict(fmt.Sprintf("That Discord account belongs to %s, who is deactivated. Reactivate them on the Officers page instead of inviting.", owner.Name))
}

// inviteCreate records an invite and delivers it by Discord DM, copy link, or both.
// A Discord ID that already belongs to an account is refused (reactivate them instead);
// a Discord ID with a pending invite is re-invited: new token, details and expiry.
func (c *Ctx) inviteCreate() error {
	u, err := c.can(auth.InviteOfficers)
	if err != nil {
		return err
	}
	i := store.Invite{InvitedBy: u.ID}
	var emails emailChange
	var teamsSet bool
	if err := c.jsonBody(func(r *validate.Reader) {
		i.Name = r.Str("name", validate.S{Req: true, Trim: true, Min: 1, Max: 100}).V
		i.DiscordID = r.Str("discordId", validate.S{Req: true, Trim: true, Format: "discord"}).V
		i.SubteamIDs, teamsSet = teamIDsField(r, false)
		i.Method = r.Str("method", validate.S{Enum: []string{"dm", "link", "both"}, HasDef: true, Default: "link"}).V
		emails = emailChangeFields(r)
	}); err != nil {
		return err
	}
	token := auth.RandomToken(32)
	i.TokenHash = auth.SHA256Hex(token)
	now := c.S.nowMs()
	exp := now + inviteTTL.Milliseconds()
	i.ExpiresAt = &exp
	ctx := c.Context()
	reinvited := false
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		me, err := c.canIn(q, auth.InviteOfficers)
		if err != nil {
			return err
		}
		if err := requireOrgSetup(ctx, q); err != nil {
			return err
		}
		if err := teamsExist(ctx, q, i.SubteamIDs); err != nil {
			return err
		}
		if owner, err := q.UserByDiscordID(ctx, i.DiscordID); err == nil {
			return c.hasAccount(ctx, q, owner)
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		prior, err := q.PendingInviteByDiscordID(ctx, i.DiscordID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		// A re-invite that leaves the teams out keeps the invite's teams (a resend only
		// rotates the link); a new invite needs them.
		if !teamsSet && err == nil {
			i.SubteamIDs = prior.SubteamIDs
		}
		// A new invite, or a stored one with no team rows, never goes out with no team.
		if !teamsSet && len(i.SubteamIDs) == 0 {
			issues := &validate.Issues{}
			issues.Add("subteamIds", "Choose at least one team")
			return validationError(issues)
		}
		if assignErr := canAssignTeams(ctx, q, me, nil, i.SubteamIDs); assignErr != nil {
			return assignErr
		}

		// A re-invite keeps each email (and the flag) the invite already has, unless this
		// request sets it.
		var had signInEmails
		if err == nil {
			had = inviteEmails(prior)
		}
		set, _ := emails.apply(had)
		// Every invite carries the invitee's school email, whether or not the Access sync is
		// on: their sign-in code goes there, and it moves to the account when they accept.
		if set.School == nil {
			return fieldIssue("schoolEmail", schoolEmailRequiredMsg)
		}
		if err := emails.check(had, set, true); err != nil {
			return err
		}
		i.SchoolEmail, i.PersonalEmail, i.AccessUsePersonal, i.AccessEmail = set.School, set.Personal, set.UsePersonal, set.effective()
		if err := checkAccessEmailFree(ctx, q, i.AccessEmail, i.DiscordID); err != nil {
			return err
		}
		switch {
		case err == nil:
			reinvited = true
			i.ID = prior.ID
			if err := q.ReissueInvite(ctx, i, now); err != nil {
				return err
			}
			// While the Access sync is on, a reissue keeps the invite's email in Cloudflare for
			// another week: audit that as extending the grant (PR 1 review F-5).
			if c.S.cfg.AccessSync != nil && i.AccessEmail != nil {
				if err := c.audit(ctx, q, "access.grant_extended", "access_sync", *i.AccessEmail, nil, map[string]any{"email": *i.AccessEmail, "inviteId": i.ID, "invitedBy": u.ID, "expiresAt": isoPtr(i.ExpiresAt)}); err != nil {
					return err
				}
			}
			return c.audit(ctx, q, "invite.reissued", "invite", i.ID, prior, i)
		case errors.Is(err, store.ErrNotFound):
			i.ID = auth.UUID()
			if err := q.InsertInvite(ctx, i, now); err != nil {
				return err
			}
			return c.audit(ctx, q, "invite.created", "invite", i.ID, nil, i)
		default:
			return err
		}
	})
	if err != nil {
		return err
	}
	link := c.S.link("/login?invite="+token, c.R)
	dm := DMResult{Status: "skipped"}
	if i.Method != "link" {
		dm = c.sendInviteDM(&i, u, link)
	}
	ctx = context.WithoutCancel(ctx)
	var out InviteDTO
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		if dm.Status == "sent" || dm.Status == "failed" || dm.Status == "not_configured" {
			var sentAt *int64
			if dm.Status == "sent" {
				t := c.S.nowMs()
				sentAt = &t
			}
			if err := q.SetInviteDM(ctx, i.ID, sentAt, dm.Message); err != nil {
				return err
			}
			if err := c.audit(ctx, q, "invite.dm", "invite", i.ID, nil, map[string]any{"status": dm.Status, "message": dm.Message}); err != nil {
				return err
			}
		}
		got, err := q.InviteByID(ctx, i.ID)
		if err != nil {
			return err
		}
		people, err := loadPeople(ctx, q)
		if err != nil {
			return err
		}
		out = people.invite(got, c.S.nowMs())
		// The sign-in list state, so the dialog can say whether they get a code yet.
		access, err := c.accessIndex(ctx, q)
		if err != nil {
			return err
		}
		out.Access = accessState(access, got.AccessEmail, inviteWanted(got, c.S.nowMs()))
		return nil
	})
	if err != nil {
		return err
	}
	c.S.kickAccessSync()
	// The link is always returned so a failed or unconfigured DM can fall back to copy-link.
	writeJSON(c.W, 200, map[string]any{"invite": out, "token": token, "link": link, "reinvited": reinvited, "dm": dm})
	return nil
}

func (c *Ctx) sendInviteDM(i *store.Invite, inviter *store.User, link string) DMResult {
	if !c.S.discordEnabled(c.Context(), discordInvite) {
		msg := "Officer invitation DMs are turned off. Copy the invite link instead."
		return DMResult{Status: "skipped", Message: &msg}
	}
	dm := c.S.dm() // read once: an owner can remove the bot token meanwhile
	if dm == nil {
		msg := "Discord DMs aren't set up."
		return DMResult{Status: "not_configured", Message: &msg}
	}
	team := strings.Join(i.SubteamIDs, ", ")
	if people, err := loadPeople(c.Context(), c.S.db.Read()); err == nil {
		names := []string{}
		for _, t := range people.teams(i.SubteamIDs) {
			names = append(names, t.Name)
		}
		if len(names) > 0 {
			// By name, the order every list of a person's teams uses.
			slices.SortFunc(names, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
			team = strings.Join(names, ", ")
		}
	}
	org := "the officer team"
	if cs, err := c.S.db.Read().ClubSettings(c.Context()); err == nil && strings.TrimSpace(cs.OrgName) != "" {
		org = "the " + strings.TrimSpace(cs.OrgName) + " officer team"
	}
	content := fmt.Sprintf("hey %s! %s added you to %s (%s).\n\nSign in to the officer dashboard with this Discord account to set up your profile. It takes about three minutes:\n%s\n\nThis invite expires %s.",
		i.Name, inviter.Name, org, team, link, time.UnixMilli(*i.ExpiresAt).In(c.S.effectiveZone(c.Context(), "")).Format("Mon, Jan 2"))
	if err := dm.SendDM(c.Context(), i.DiscordID, content); err != nil {
		var de *notify.DMError
		msg := "Discord couldn't deliver the invite."
		if errors.As(err, &de) {
			msg = de.Msg
			c.S.log.Warn("invite DM failed", "invite", i.ID, "status", de.Status, "code", de.Code)
		} else {
			c.S.log.Warn("invite DM failed", "invite", i.ID)
		}
		return DMResult{Status: "failed", Message: &msg}
	}
	at := isoMs(c.S.nowMs())
	return DMResult{Status: "sent", SentAt: &at}
}

// inviteUpdate fixes the name or teams of an invite that hasn't finished onboarding:
// a pending invite keeps its link, and an accepted one also renames the account and moves
// a saved profile, so the invitee's Confirm step shows the fix straight away.
func (c *Ctx) inviteUpdate() error {
	_, err := c.can(auth.InviteOfficers)
	if err != nil {
		return err
	}
	var name validate.Field[string]
	var emails emailChange
	var teams []string
	var teamsSet bool
	if err := c.jsonBody(func(r *validate.Reader) {
		name = r.Str("name", validate.S{Trim: true, Min: 1, Max: 100})
		teams, teamsSet = teamIDsField(r, false)
		emails = emailChangeFields(r)
	}); err != nil {
		return err
	}
	ctx := c.Context()
	var out InviteDTO
	var messages []optionalDM
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		me, err := c.canIn(q, auth.InviteOfficers)
		if err != nil {
			return err
		}
		before, err := q.InviteByID(ctx, c.R.PathValue("id"))
		if err != nil {
			return notFoundErr("Invite not found")
		}
		if before.OnboardedAt != nil {
			return conflict("They've finished setup. Edit them on the Officers page instead.")
		}
		// Only an owner edits an owner, as on PATCH /api/officers/:id.
		if before.UserID != nil {
			target, err := q.UserByID(ctx, *before.UserID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if _, err := c.canIn(q, auth.EditOfficers); err != nil {
				return err
			}
			if target != nil && target.IsOwner {
				if _, err := c.ownerIn(q); err != nil {
					return err
				}
			}
		}
		after := *before
		if name.Set {
			after.Name = name.V
		}
		if teamsSet {
			if err := teamsExist(ctx, q, teams); err != nil {
				return err
			}
			if err := canAssignTeams(ctx, q, me, before.SubteamIDs, teams); err != nil {
				return err
			}
			if before.UserID != nil {
				if err := notFormer(ctx, q, &store.User{ID: *before.UserID, Name: before.Name}); err != nil {
					return err
				}
				// The edit also moves a saved profile (below), whose teams may differ from this
				// invite's: check the additions against those too.
				if p, err := q.ProfileByUser(ctx, *before.UserID); err == nil {
					if err := canAssignTeams(ctx, q, me, p.SubteamIDs, teams); err != nil {
						return err
					}
					if u, err := q.UserByID(ctx, *before.UserID); err == nil && u.Active {
						messages = c.teamChangeDMs(q, u.DiscordID, p.SubteamIDs, teams)
					}
				} else if !errors.Is(err, store.ErrNotFound) {
					return err
				}
			}
			after.SubteamIDs = teams
		}
		if err := q.UpdateInviteDetails(ctx, before.ID, after.Name, after.SubteamIDs); err != nil {
			return err
		}
		// An open invite's school email can be changed, never removed: it is how the invitee
		// signs in, unless the invite says to use their personal email.
		if had, set, changed := inviteEmailChange(before, emails); changed {
			// Once accepted, the account holds the emails (copied at sign-in).
			if before.AcceptedAt != nil {
				return conflict("They've accepted this invite, so their emails are on their account now. Change them on the Officers page.")
			}
			if err := emails.check(had, set, true); err != nil {
				return err
			}
			after.SchoolEmail, after.PersonalEmail, after.AccessUsePersonal, after.AccessEmail = set.School, set.Personal, set.UsePersonal, set.effective()
			if !sameEmail(after.AccessEmail, before.AccessEmail) {
				if err := checkAccessEmailFree(ctx, q, after.AccessEmail, before.DiscordID); err != nil {
					return err
				}
			}
			if err := q.SetInviteEmails(ctx, before.ID, store.InviteEmails{SchoolEmail: set.School, PersonalEmail: set.Personal, UsePersonal: set.UsePersonal}); err != nil {
				return err
			}
		}
		if before.UserID != nil {
			if name.Set {
				if err := q.UpdateUser(ctx, *before.UserID, store.UserPatch{Name: optOf(name)}, c.S.nowMs()); err != nil {
					return err
				}
			}
			if teamsSet {
				// A saved profile moves too; before one exists the invite alone holds the teams.
				if _, err := q.ProfileByUser(ctx, *before.UserID); err == nil {
					if err := q.SetUserSubteams(ctx, *before.UserID, teams); err != nil {
						return err
					}
				} else if !errors.Is(err, store.ErrNotFound) {
					return err
				}
			}
		}
		snap := func(i *store.Invite) map[string]any {
			return map[string]any{"name": i.Name, "subteamIds": i.SubteamIDs, "schoolEmail": i.SchoolEmail, "personalEmail": i.PersonalEmail, "usePersonalEmail": i.AccessUsePersonal, "accessEmail": i.AccessEmail}
		}
		if err := c.audit(ctx, q, "invite.updated", "invite", before.ID, snap(before), snap(&after)); err != nil {
			return err
		}
		got, err := q.InviteByID(ctx, before.ID)
		if err != nil {
			return err
		}
		people, err := loadPeople(ctx, q)
		if err != nil {
			return err
		}
		out = people.invite(got, c.S.nowMs())
		return nil
	})
	if err != nil {
		return err
	}
	c.deliverDiscordDMs(messages)
	c.S.kickAccessSync()
	writeJSON(c.W, 200, map[string]any{"invite": out})
	return nil
}

func (c *Ctx) inviteRevoke() error {
	if _, err := c.can(auth.InviteOfficers); err != nil {
		return err
	}
	directorWriteHook()
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.canIn(q, auth.InviteOfficers); err != nil {
			return err
		}
		before, err := q.InviteByID(ctx, c.R.PathValue("id"))
		if err != nil {
			return notFoundErr("Invite not found")
		}
		if before.AcceptedAt != nil {
			return conflict("This invite was already accepted. Deactivate the officer instead.")
		}
		if err := q.DeletePendingInvite(ctx, before.ID); err != nil {
			return err
		}
		return c.audit(ctx, q, "invite.revoked", "invite", before.ID, before, nil)
	})
	if err != nil {
		return err
	}
	c.S.kickAccessSync()
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

// acceptInvite runs inside the sign-in transaction for a Discord account with no user
// row. It creates the officer from their pending invite. reason is a /login error code.
// tokenHash is the sha256 of the link's token when the sign-in started from an invite
// link: an old link (replaced by a re-invite) no longer works, though signing in
// directly with the invited Discord account still does.
func (s *Server) acceptInvite(ctx context.Context, q *store.Queries, discordID string, avatar *string, tokenHash string) (userID, reason string, err error) {
	inv, err := q.PendingInviteByDiscordID(ctx, discordID)
	if errors.Is(err, store.ErrNotFound) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	now := s.nowMs()
	if inv.ExpiresAt != nil && *inv.ExpiresAt <= now {
		return "", "invite_unavailable", nil
	}
	if tokenHash != "" && tokenHash != inv.TokenHash {
		return "", "invite_unavailable", nil
	}
	id := auth.UUID()
	u := store.User{ID: id, DiscordID: discordID, Name: inv.Name, AvatarURL: avatar, Role: auth.RoleOfficer, Active: true, SchoolEmail: inv.SchoolEmail, PersonalEmail: inv.PersonalEmail, AccessUsePersonal: inv.AccessUsePersonal, CreatedAt: store.Ms(now), UpdatedAt: store.Ms(now)}
	if err := q.InsertUser(ctx, u); err != nil {
		return "", "", err
	}
	if err := q.AcceptInvite(ctx, inv.ID, id, now); err != nil {
		return "", "", err
	}
	// The invite's email is an account's now: removing it later counts toward the Access
	// sync's hold on bulk removals (R-4). Nothing happens when the sync never recorded it.
	if inv.AccessEmail != nil {
		if err := q.SetAccessMemberSource(ctx, *inv.AccessEmail, "account"); err != nil {
			return "", "", err
		}
	}
	entry := func(action, typ, eid string, before, after any) error {
		return q.InsertAudit(ctx, store.AuditEntry{ID: auth.UUID(), Action: action, EntityType: typ, EntityID: &eid, ActorUserID: &id,
			BeforeJSON: snapshot(before), AfterJSON: snapshot(after), CreatedAt: store.Ms(now)})
	}
	if err := entry("user.created", "user", id, nil, map[string]any{"discordId": discordID, "name": inv.Name, "role": auth.RoleOfficer, "schoolEmail": inv.SchoolEmail, "personalEmail": inv.PersonalEmail, "usePersonalEmail": inv.AccessUsePersonal, "accessEmail": inv.AccessEmail, "via": "invite"}); err != nil {
		return "", "", err
	}
	return id, "", entry("invite.accepted", "invite", inv.ID, nil, map[string]any{"userId": id})
}

// inviteEmailChange applies a request's email fields to an invite.
func inviteEmailChange(before *store.Invite, ch emailChange) (had, set signInEmails, changed bool) {
	had = inviteEmails(before)
	set, changed = ch.apply(had)
	return had, set, changed
}
