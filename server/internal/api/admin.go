package api

import (
	"context"
	"errors"
	"strings"
	"time"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

var serviceScopes = []string{"ingest:luma", "ingest:buildspace", "bot:launchpad-roles", "bot:settings", "agent:jobs", "calendar:read", "calendar:write", "dobby:read", "dobby:write", "dobby:requests"}

func (c *Ctx) adminUsers() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	if !c.has(auth.EditOfficers) && !c.has(auth.DeactivateAccounts) {
		return forbidden("Requires permission to edit or deactivate officers")
	}
	users, err := c.S.db.Read().Users(c.Context())
	if err != nil {
		return err
	}
	former := map[string]*store.FormerRecord{}
	if _, err := c.can(auth.EditOfficers); err == nil && c.Agent == "" {
		if former, err = c.S.db.Read().FormerRecords(c.Context()); err != nil {
			return err
		}
	}
	out := make([]AdminUser, len(users))
	for i := range users {
		out[i] = adminUser(&users[i])
		out[i].Former = former[users[i].ID] != nil
	}
	writeJSON(c.W, 200, map[string]any{"users": out})
	return nil
}

func (c *Ctx) adminUserCreate() error {
	if _, err := c.can(auth.InviteOfficers); err != nil {
		return err
	}
	var discordID, name string
	var subteamIDs []string
	var title, email validate.Field[string]
	var emails emailChange
	if err := c.jsonBody(func(r *validate.Reader) {
		if r.Has("role") {
			r.Issues.Add("role", "Assign permissions through teams")
		}
		discordID = r.Str("discordId", validate.S{Req: true, Format: "discord"}).V
		name = r.Str("name", validate.S{Req: true, Trim: true, Min: 1, Max: 100}).V
		subteamIDs, _ = teamIDsField(r, true)

		title = r.Str("title", validate.S{Null: true, Trim: true, Max: 100})
		email = r.Str("email", validate.S{Null: true, Format: "email"})
		emails = emailChangeFields(r)
	}); err != nil {
		return err
	}
	ctx := c.Context()
	id := auth.UUID()
	var out AdminUser
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		caller, err := c.canIn(w, auth.InviteOfficers)
		if err != nil {
			return err
		}

		if err := requireOrgSetup(ctx, w); err != nil {
			return err
		}
		if err := teamsExist(ctx, w, subteamIDs); err != nil {
			return err
		}
		if err := canAssignTeams(ctx, w, caller, nil, subteamIDs); err != nil {
			return err
		}

		// An expired invite can't be accepted any more, so it doesn't block adding the account.
		pending, err := w.PendingInviteByDiscordID(ctx, discordID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil && (pending.ExpiresAt == nil || *pending.ExpiresAt > c.S.nowMs()) {
			return conflict("That Discord account has a pending invite. Revoke it on the Officers page first, or let them accept it.")
		}
		var carried signInEmails
		accessFrom := any(nil)
		if err == nil {
			// Expired: clear it (as revoking would) so this account's own invite row can take its place.
			if err := w.DeletePendingInvite(ctx, pending.ID); err != nil {
				return err
			}
			// Someone typed those emails for this same Discord account: keep them, unless
			// this request sets its own school email.
			if !emails.School.Set && pending.SchoolEmail != nil {
				carried, accessFrom = inviteEmails(pending), "expired invite"
			}
		}
		set, _ := emails.apply(carried)
		if _, err := w.UserByDiscordID(ctx, discordID); err == nil {
			return conflict("That Discord account already has a dashboard account.")
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		// Nobody is added without a school email: their sign-in code goes there, unless the
		// request also says to use their personal email.
		if set.School == nil {
			return fieldIssue("schoolEmail", schoolEmailRequiredMsg)
		}
		if err := emails.check(carried, set, true); err != nil {
			return err
		}
		if err := checkAccessEmailFree(ctx, w, set.effective(), discordID); err != nil {
			return err
		}
		now := store.Ms(c.S.nowMs())
		// An accepted invite row puts admin-created accounts through the same setup as
		// invitees (profile, calendar, widgets) before the rest of the API opens up.
		inv := store.Invite{ID: auth.UUID(), Name: name, DiscordID: discordID, SubteamIDs: subteamIDs, InvitedBy: c.User.ID, Method: "link", TokenHash: auth.SHA256Hex(auth.RandomToken(32))}
		if err := w.InsertInvite(ctx, inv, int64(now)); err != nil {
			return err
		}
		u := store.User{ID: id, DiscordID: discordID, Name: name, Role: auth.RoleOfficer, Active: true, Title: ptrIf(title), Email: ptrIf(email), SchoolEmail: set.School, PersonalEmail: set.Personal, AccessUsePersonal: set.UsePersonal, CreatedAt: now, UpdatedAt: now}
		if err := w.InsertUser(ctx, u); err != nil {
			return err
		}
		if err := w.AcceptInvite(ctx, inv.ID, id, int64(now)); err != nil {
			return err
		}
		if err := c.audit(ctx, w, "user.created", "user", id, nil, map[string]any{"discordId": discordID, "name": name, "title": u.Title, "email": u.Email, "schoolEmail": set.School, "personalEmail": set.Personal, "usePersonalEmail": set.UsePersonal, "accessEmail": set.effective(), "accessEmailFrom": accessFrom, "subteamIds": subteamIDs, "inviteId": inv.ID}); err != nil {
			return err
		}
		got, err := w.UserByID(ctx, id)
		if err != nil {
			return err
		}
		out = adminUser(got)
		return nil
	})
	if err != nil {
		return err
	}
	c.S.kickAccessSync()
	writeJSON(c.W, 200, map[string]any{"user": out})
	return nil
}

func (c *Ctx) adminUserUpdate() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	if !c.has(auth.EditOfficers) && !c.has(auth.DeactivateAccounts) {
		return forbidden("Requires permission to edit or deactivate officers")
	}
	directorWriteHook()
	var name validate.Field[string]
	var active validate.Field[bool]
	var title, email validate.Field[string]
	var emails emailChange
	if err := c.jsonBody(func(r *validate.Reader) {
		if r.Has("role") {
			r.Issues.Add("role", "Assign permissions through teams")
		}
		name = r.Str("name", validate.S{Trim: true, Min: 1, Max: 100})

		active = r.BoolField("active")
		title = r.Str("title", validate.S{Null: true, Trim: true, Max: 100})
		email = r.Str("email", validate.S{Null: true, Format: "email"})
		emails = emailChangeFields(r)
	}); err != nil {
		return err
	}
	edit := !active.Set || name.Set || title.Set || email.Set || emails.School.Set || emails.Personal.Set || emails.UsePersonal.Set

	ctx := c.Context()
	var out AdminUser
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if edit {
			if _, err := c.canIn(w, auth.EditOfficers); err != nil {
				return err
			}
		}
		if active.Set {
			if _, err := c.canIn(w, auth.DeactivateAccounts); err != nil {
				return err
			}
		}

		before, err := w.UserByID(ctx, c.R.PathValue("id"))
		if err != nil {
			return err
		}
		if before.IsOwner {
			if _, err := c.ownerIn(w); err != nil {
				return err
			}
			if active.Set && !active.V {
				if err := w.SetOwner(ctx, before.ID, false, c.S.nowMs()); err != nil {
					return err
				}
			}
		}
		if active.Set && active.V {
			if err := c.notFormerHere(ctx, w, before); err != nil {
				return err
			}
		}
		patch := store.UserPatch{Name: optOf(name), Active: optOf(active), Title: optOf(title), Email: optOf(email)}

		// An active person always has a school email: it can be changed, not emptied, and a
		// deactivated person without one needs it before they are turned back on.
		nowActive := before.Active
		if active.Set {
			nowActive = active.V
		}
		if after, _ := emails.apply(userEmails(before)); nowActive && !before.Active && after.School == nil {
			return fieldIssue("schoolEmail", "Give them a school email before turning them back on: it is where their one-time code goes")
		}
		emailPatch, emailsChanged, err := c.userEmailPatch(ctx, w, before, emails, nowActive)
		if err != nil {
			return err
		}
		if emailsChanged {
			patch.SchoolEmail, patch.PersonalEmail, patch.AccessUsePersonal, patch.Enrol = emailPatch.SchoolEmail, emailPatch.PersonalEmail, emailPatch.AccessUsePersonal, emailPatch.Enrol
		}
		got, err := c.saveUser(ctx, w, before, patch)
		if err != nil {
			return err
		}
		out = adminUser(got)
		return nil
	})
	if err != nil {
		return err
	}
	c.S.kickAccessSync()
	c.S.kickOrgCalendar()
	writeJSON(c.W, 200, map[string]any{"user": out})
	return nil
}

// endUserAccess signs a deactivated person out everywhere, disconnects their agents and revokes
// their service tokens. Call it in the transaction that turns the account off.
func (c *Ctx) endUserAccess(ctx context.Context, w *store.Queries, userID string) error {
	agents, err := w.DeleteUserSessions(ctx, userID, c.S.nowMs())
	if err != nil {
		return err
	}
	if agents > 0 {
		if err := c.audit(ctx, w, "agent.revoked_with_user", "user", userID, nil, map[string]any{"count": agents}); err != nil {
			return err
		}
	}
	n, err := w.RevokeUserTokens(ctx, userID, c.S.nowMs())
	if err != nil {
		return err
	}
	if n > 0 {
		return c.audit(ctx, w, "token.revoked_with_user", "user", userID, nil, map[string]any{"count": n})
	}
	return nil
}

// saveUser writes a checked change to an account, ends its access when that turns it off, and
// records it.
func (c *Ctx) saveUser(ctx context.Context, w *store.Queries, before *store.User, patch store.UserPatch) (*store.User, error) {
	if err := w.UpdateUser(ctx, before.ID, patch, c.S.nowMs()); err != nil {
		return nil, err
	}
	if patch.Active.Set && !patch.Active.V {
		if err := c.endUserAccess(ctx, w, before.ID); err != nil {
			return nil, err
		}
	}
	after, err := w.UserByID(ctx, before.ID)
	if err != nil {
		return nil, err
	}
	return after, c.audit(ctx, w, "user.updated", "user", before.ID, userSnapshot(before), userSnapshot(after))
}

// deactivateAccount turns an account off as PATCH /api/admin/users/{id} does. The caller has
// checked Deactivate accounts, and ownership for an owner, in this transaction.
func (c *Ctx) deactivateAccount(ctx context.Context, w *store.Queries, before *store.User) error {
	if before.IsOwner {
		if err := w.SetOwner(ctx, before.ID, false, c.S.nowMs()); err != nil {
			return err
		}
	}
	_, err := c.saveUser(ctx, w, before, store.UserPatch{Active: store.Set(false)})
	return err
}

func tokenView(cat *catalog, t *store.ServiceToken) (ServiceTokenDTO, error) {
	by, err := cat.user(t.CreatedBy)
	if err != nil {
		return ServiceTokenDTO{}, err
	}
	scopes := t.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	return ServiceTokenDTO{ID: t.ID, Name: t.Name, Prefix: t.Prefix, Scopes: scopes, CreatedBy: userSummary(by), CreatedAt: isoMs(int64(t.CreatedAt)),
		LastUsedAt: isoPtr(t.LastUsedAt), ExpiresAt: isoPtr(t.ExpiresAt), RevokedAt: isoPtr(t.RevokedAt)}, nil
}

func (c *Ctx) adminTokens() error {
	if _, err := c.can(auth.AuditLogAndTokens); err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	cat, err := loadCatalog(ctx, q, false)
	if err != nil {
		return err
	}
	toks, err := q.Tokens(ctx)
	if err != nil {
		return err
	}
	out := make([]ServiceTokenDTO, len(toks))
	for i := range toks {
		if out[i], err = tokenView(cat, &toks[i]); err != nil {
			return err
		}
	}
	writeJSON(c.W, 200, map[string]any{"tokens": out})
	return nil
}

func (c *Ctx) adminTokenCreate() error {
	if _, err := c.can(auth.AuditLogAndTokens); err != nil {
		return err
	}
	directorWriteHook()
	var name string
	var scopes []string
	var days validate.Field[int64]
	if err := c.jsonBody(func(r *validate.Reader) {
		name = r.Str("name", validate.S{Req: true, Trim: true, Min: 1, Max: 100}).V
		scopes = r.Strings("scopes", true, 1, 0, serviceScopes, 0)
		days = r.Int("expiresInDays", validate.I{Null: true, Min: validate.Lo(1), Max: validate.Lo(365), HasDef: true, Def: 90})
	}); err != nil {
		return err
	}
	seen := map[string]bool{}
	var uniq []string
	for _, s := range scopes {
		if !seen[s] {
			seen[s] = true
			uniq = append(uniq, s)
		}
	}
	if mixesBots(uniq) {
		return badRequest("A bot's token can't hold other permissions as well. Create one token for each.")
	}
	plaintext := "cseed_" + auth.RandomToken(32)
	id := auth.UUID()
	ctx := c.Context()
	var out ServiceTokenDTO
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		caller, err := c.canIn(w, auth.AuditLogAndTokens)
		if err != nil {
			return err
		}
		for _, scope := range uniq {
			if permission := serviceScopePermission(scope); permission != "" {
				if _, err := checkPermission(ctx, w, caller, permission); err != nil {
					return err
				}
			}
		}
		t := store.ServiceToken{ID: id, Name: name, TokenHash: auth.SHA256Hex(plaintext), Prefix: plaintext[:12], Scopes: uniq, CreatedBy: caller.ID, CreatedAt: store.Ms(c.S.nowMs())}
		if !days.Null {
			exp := time.UnixMilli(c.S.nowMs()).Add(time.Duration(days.V) * 24 * time.Hour).UnixMilli()
			t.ExpiresAt = &exp
		}
		if err := w.InsertToken(ctx, t); err != nil {
			return err
		}
		if err := c.audit(ctx, w, "token.created", "service_token", id, nil, map[string]any{"name": name, "scopes": uniq, "prefix": t.Prefix, "expiresAt": isoPtr(t.ExpiresAt)}); err != nil {
			return err
		}
		cat, err := loadCatalog(ctx, w, false)
		if err != nil {
			return err
		}
		got, err := w.TokenByID(ctx, id)
		if err != nil {
			return err
		}
		out, err = tokenView(cat, got)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"token": out, "plaintext": plaintext})
	return nil
}

func (c *Ctx) adminTokenRevoke() error {
	if _, err := c.can(auth.AuditLogAndTokens); err != nil {
		return err
	}
	directorWriteHook()
	ctx := c.Context()
	err := c.S.db.Write(ctx, func(w *store.Queries) error {
		if _, err := c.canIn(w, auth.AuditLogAndTokens); err != nil {
			return err
		}
		t, err := w.TokenByID(ctx, c.R.PathValue("id"))
		if err != nil {
			return err
		}
		if t.RevokedAt != nil {
			return conflict("Token already revoked")
		}
		if err := w.RevokeToken(ctx, t.ID, c.S.nowMs()); err != nil {
			return err
		}
		return c.audit(ctx, w, "token.revoked", "service_token", t.ID, map[string]any{"name": t.Name}, map[string]any{"revoked": true})
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"ok": true})
	return nil
}

func (c *Ctx) adminAudit() error {
	if _, err := c.can(auth.AuditLogAndTokens); err != nil {
		return err
	}
	var cursor string
	var limit int
	var entityType, entityID validate.Field[string]
	if err := c.query(func(r *validate.Reader) {
		cursor, limit = pageQuery(r)
		entityType = r.Str("entityType", validate.S{})
		entityID = r.Str("entityId", validate.S{Min: 1})
	}); err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	f := store.AuditFilter{EntityType: entityType.V, EntityID: entityID.V, Limit: limit + 1}
	if cursor != "" {
		ms, id, err := parseCursor(cursor)
		if err != nil {
			return err
		}
		f.HasCursor, f.CursorCreatedAt, f.CursorID = true, ms, id
	}
	rows, err := q.Audit(ctx, f)
	if err != nil {
		return err
	}
	cat, err := loadCatalog(ctx, q, false)
	if err != nil {
		return err
	}
	toks, err := q.Tokens(ctx)
	if err != nil {
		return err
	}
	tokenNames := map[string]string{}
	for _, t := range toks {
		tokenNames[t.ID] = t.Name
	}
	var agentIDs []string // only the agents on this page
	for i, a := range rows {
		if i < limit && a.ActorAgent != nil {
			agentIDs = append(agentIDs, *a.ActorAgent)
		}
	}
	agentNames, err := q.AgentNames(ctx, agentIDs)
	if err != nil {
		return err
	}
	type entry struct {
		ID             string       `json:"id"`
		Actor          *UserSummary `json:"actor"`
		ActorTokenName *string      `json:"actorTokenName"`
		ActorAgentName *string      `json:"actorAgentName"`
		Action         string       `json:"action"`
		EntityType     string       `json:"entityType"`
		EntityID       *string      `json:"entityId"`
		Before         any          `json:"before"`
		After          any          `json:"after"`
		CreatedAt      string       `json:"createdAt"`
	}
	out := page[entry]{Items: []entry{}}
	for i, a := range rows {
		if i == limit {
			next := cursorKey(int64(rows[limit-1].CreatedAt), rows[limit-1].ID)
			out.NextCursor = &next
			break
		}
		e := entry{ID: a.ID, Action: a.Action, EntityType: a.EntityType, EntityID: a.EntityID, CreatedAt: isoMs(int64(a.CreatedAt)), Before: rawJSON(a.BeforeJSON), After: rawJSON(a.AfterJSON)}
		if a.ActorUserID != nil {
			if u := cat.users[*a.ActorUserID]; u != nil {
				s := userSummary(u)
				e.Actor = &s
			}
		}
		if a.ActorToken != nil {
			if n, ok := tokenNames[*a.ActorToken]; ok {
				e.ActorTokenName = &n
			}
		}
		if a.ActorAgent != nil {
			if n, ok := agentNames[*a.ActorAgent]; ok {
				e.ActorAgentName = &n
			}
		}
		out.Items = append(out.Items, e)
	}
	writeJSON(c.W, 200, out)
	return nil
}

// rawJSON embeds a stored JSON text as a value (null when absent).
func rawJSON(s *string) any {
	if s == nil {
		return nil
	}
	return jsonRaw(*s)
}

type jsonRaw string

func (j jsonRaw) MarshalJSON() ([]byte, error) {
	if strings.TrimSpace(string(j)) == "" {
		return []byte("null"), nil
	}
	return []byte(j), nil
}
