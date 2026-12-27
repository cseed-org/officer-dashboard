package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/calendar"
	"officerdashboard/internal/luma"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Group invites: one link for up to 50 named people (docs/api.md). This file is what someone with
// Invite and add officers does with a group in the browser; invite_group_join.go is joining and
// the end of a group. The link is a credential, so no agent creates, changes or reads a group,
// and it is never audited or logged.

const (
	inviteGroupMax    = 50                  // people in one group, joined ones included
	inviteGroupMaxTTL = 30 * 24 * time.Hour // the furthest a link's end may be from now
	// inviteGroupShown is how long a group stays listed after it ended.
	inviteGroupShown = 7 * 24 * time.Hour
)

// InviteGroupDTO is a group as someone with Invite and add officers sees it, without its link.
type InviteGroupDTO struct {
	ID        string                 `json:"id"`
	Status    string                 `json:"status"` // open | expired | turned_off
	Subteams  []SubteamDTO           `json:"subteams"`
	CreatedBy *UserSummary           `json:"createdBy"`
	CreatedAt string                 `json:"createdAt"`
	ExpiresAt string                 `json:"expiresAt"`
	EndedAt   *string                `json:"endedAt"`
	People    []InviteGroupPersonDTO `json:"people"`
	// NeverJoined is how many people still waited when the group ended.
	NeverJoined int `json:"neverJoined"`
}

// InviteGroupPersonDTO is waiting (with Email and Access) or has joined (with JoinedAt and UserID).
type InviteGroupPersonDTO struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Email    *string         `json:"email"`
	JoinedAt *string         `json:"joinedAt"`
	UserID   *string         `json:"userId"`
	Access   *AccessStateDTO `json:"access,omitempty"`
}

// InviteGroupSkippedDTO is someone who wasn't added, and why.
type InviteGroupSkippedDTO struct {
	Name   string `json:"name"`
	Email  string `json:"email"`
	Reason string `json:"reason"`
}

// Why someone was skipped, besides store.TakenByOfficer and the others.
const (
	skippedRepeated    = "repeated"       // the same email is earlier in the list
	skippedInThisGroup = "in_this_group"  // already waiting in this group
	skippedMarked      = "former_member"  // no account, but a member marked as a former officer
	skippedFormer      = "former_officer" // only Edit officers is told; others get account_off
)

// InviteGroupChangeDTO answers every change to a group.
type InviteGroupChangeDTO struct {
	Group   *InviteGroupDTO         `json:"group"` // null when nobody could be added, so none was made
	Link    *string                 `json:"link"`  // only from creating it
	Skipped []InviteGroupSkippedDTO `json:"skipped"`
	// Access is what the added people wait for in Cloudflare: "off" without the sync, one of the
	// accesssync.Group* states, or null when nobody was added.
	Access *string `json:"access"`
}

type groupEntry struct{ Name, Email string }

// groupInviter is who may use group invites: Invite and add officers, in the browser.
func (c *Ctx) groupInviter(q *store.Queries) (*store.User, error) {
	u, err := c.canIn(q, auth.InviteOfficers)
	if err != nil {
		return nil, err
	}
	if c.Agent != "" {
		return nil, forbidden("Group invites can only be managed in the dashboard, not through an agent")
	}
	return u, nil
}

// groupInviteMissing is what has to be set up before a group can be invited: nobody could join
// without the email Cloudflare verified, and the link could not be stored.
func (c *Ctx) groupInviteMissing() []string {
	missing := []string{}
	if c.S.cfg.Access == nil {
		missing = append(missing, "verification")
	} else if c.verifiedEmail() == "" {
		missing = append(missing, "verified_email")
	}
	if c.S.sealer() == nil || c.S.sealingMismatch.Load() {
		missing = append(missing, "sealing_key")
	}
	return missing
}

func (c *Ctx) groupInviteAvailable() error {
	if len(c.groupInviteMissing()) == 0 {
		return nil
	}
	return fail(409, "not_configured", "Group invites aren't set up on this server. The Officers page says what is missing.")
}

// verifiedEmail is the email of this request's verified Cloudflare Access assertion ("" for none, or
// for one that had other characters than ASCII before it was lowered).
func (c *Ctx) verifiedEmail() string {
	email, _ := c.R.Context().Value(accessASCIIEmailKey{}).(string)
	return email
}

func (c *Ctx) inviteGroupDTO(g *store.InviteGroup, people *peopleIndex, access *accesssync.StateIndex) InviteGroupDTO {
	now := c.S.nowMs()
	d := InviteGroupDTO{ID: g.ID, Status: "open", Subteams: people.teams(g.SubteamIDs), CreatedAt: isoMs(g.CreatedAt), ExpiresAt: isoMs(g.ExpiresAt),
		EndedAt: isoPtr(g.EndedAt), NeverJoined: g.NeverJoined, People: []InviteGroupPersonDTO{}}
	if g.EndReason != nil {
		d.Status = *g.EndReason
	} else if !g.Live(now) {
		d.Status = "expired"
	}
	if u, ok := people.users[g.CreatedBy]; ok {
		s := userSummary(u)
		d.CreatedBy = &s
	}
	for _, p := range g.People {
		x := InviteGroupPersonDTO{ID: p.ID, Name: p.Name, Email: p.Email, JoinedAt: isoPtr(p.JoinedAt), UserID: p.UserID}
		if p.JoinedAt == nil {
			x.Access = accessState(access, p.Email, g.Live(now))
		}
		d.People = append(d.People, x)
	}
	return d
}

func (c *Ctx) inviteGroupsList() error {
	q := c.S.db.Read()
	if _, err := c.groupInviter(q); err != nil {
		return err
	}
	ctx := c.Context()
	groups, err := q.InviteGroups(ctx, c.S.nowMs()-inviteGroupShown.Milliseconds())
	if err != nil {
		return err
	}
	people, err := loadPeople(ctx, q)
	if err != nil {
		return err
	}
	access, err := c.accessIndex(ctx, q)
	if err != nil {
		return err
	}
	out := make([]InviteGroupDTO, len(groups))
	for i := range groups {
		out[i] = c.inviteGroupDTO(&groups[i], people, access)
	}
	missing := c.groupInviteMissing()
	writeJSON(c.W, 200, map[string]any{"groups": out, "available": len(missing) == 0, "missing": missing, "accessSync": c.S.cfg.AccessSync != nil})
	return nil
}

// groupPeopleField reads the rows of a request. Errors are keyed by row, like people.0.email.
func groupPeopleField(r *validate.Reader) []groupEntry {
	out := []groupEntry{}
	r.Objects("people", true, inviteGroupMax, func(i int, sub *validate.Reader) {
		name := sub.Str("name", validate.S{Req: true, Trim: true, Min: 1, Max: 100}).V
		email := emailField(sub, "email")
		if !email.Has() {
			r.Issues.Add(fmt.Sprintf("people.%d.email", i), "Enter their school email")
		}
		out = append(out, groupEntry{Name: name, Email: email.V})
	})
	if len(out) == 0 && !r.Issues.Any() {
		r.Issues.Add("people", "Add at least one person")
	}
	return out
}

// groupExpiryField reads when the link ends: expiresInDays (1, 3, 7, 14 or 30) or expiresAt, a
// time in the future and at most 30 days ahead.
func (c *Ctx) groupExpiryField(r *validate.Reader) int64 {
	days := r.Int("expiresInDays", validate.I{})
	at := r.Str("expiresAt", validate.S{Format: "datetime"})
	now := c.S.now()
	switch {
	case days.Set == at.Set:
		r.Issues.Add("expiresAt", "Choose when the link expires")
	case days.Set:
		switch days.V {
		case 1, 3, 7, 14, 30:
			return now.Add(time.Duration(days.V) * 24 * time.Hour).UnixMilli()
		}
		r.Issues.Add("expiresInDays", "Choose 1, 3, 7, 14 or 30 days")
	default:
		t, err := luma.ParseInstant(at.V)
		switch {
		case err != nil: // the format check said so
		case !t.After(now):
			r.Issues.Add("expiresAt", "Choose a time in the future")
		case t.Sub(now) > inviteGroupMaxTTL:
			r.Issues.Add("expiresAt", "A link can work for at most 30 days")
		default:
			return t.UnixMilli()
		}
	}
	return 0
}

func (c *Ctx) inviteGroupCreate() error {
	if _, err := c.groupInviter(c.S.db.Read()); err != nil {
		return err
	}
	var people []groupEntry
	g := store.InviteGroup{ID: auth.UUID(), CreatedBy: c.User.ID}
	if err := c.jsonBody(func(r *validate.Reader) {
		people = groupPeopleField(r)
		g.SubteamIDs, _ = teamIDsField(r, true)
		g.ExpiresAt = c.groupExpiryField(r)
	}); err != nil {
		return err
	}
	if err := c.groupInviteAvailable(); err != nil {
		return err
	}
	token := auth.RandomToken(32)
	var fresh []store.GroupPerson
	var skipped []InviteGroupSkippedDTO
	ctx := c.Context()
	err := c.S.sealedWrite(ctx, func(sl *calendar.Sealer, q *store.Queries) error {
		me, err := c.groupInviter(q)
		if err != nil {
			return err
		}
		if err := requireOrgSetup(ctx, q); err != nil {
			return err
		}
		if err := teamsExist(ctx, q, g.SubteamIDs); err != nil {
			return err
		}
		if err := canAssignTeams(ctx, q, me, nil, g.SubteamIDs); err != nil {
			return err
		}
		// People of a group that ran out a moment ago can be invited again.
		if _, err := c.S.endOverdueGroups(ctx, q); err != nil {
			return err
		}
		if fresh, skipped, err = c.sortGroupPeople(ctx, q, g.ID, people); err != nil || len(fresh) == 0 {
			return err
		}
		g.CreatedAt = c.S.nowMs()
		if err := q.InsertInviteGroup(ctx, g, auth.SHA256Hex(token), sl.Seal(token)); err != nil {
			return err
		}
		if err := addGroupPeople(ctx, q, g.ID, fresh); err != nil {
			return err
		}
		return c.audit(ctx, q, "invite_group.created", "invite_group", g.ID, nil, map[string]any{"subteamIds": g.SubteamIDs, "expiresAt": isoMs(g.ExpiresAt),
			"added": len(fresh), "skipped": len(skipped), "personIds": personIDs(fresh)})
	})
	if err != nil {
		return err
	}
	if len(fresh) == 0 {
		writeJSON(c.W, 200, InviteGroupChangeDTO{Skipped: skipped})
		return nil
	}
	link := c.S.groupLink(token, c)
	return c.groupChanged(g.ID, InviteGroupChangeDTO{Link: &link, Skipped: skipped}, groupEmails(fresh))
}

// sortGroupPeople splits the rows of a request into who can be added to a group and who is skipped.
func (c *Ctx) sortGroupPeople(ctx context.Context, q *store.Queries, groupID string, people []groupEntry) ([]store.GroupPerson, []InviteGroupSkippedDTO, error) {
	fresh, skipped, seen := []store.GroupPerson{}, []InviteGroupSkippedDTO{}, map[string]bool{}
	for _, p := range people {
		reason := skippedRepeated
		if !seen[p.Email] {
			var err error
			if reason, err = c.groupEmailTaken(ctx, q, groupID, p.Email, ""); err != nil {
				return nil, nil, err
			}
		}
		seen[p.Email] = true
		if reason != "" {
			skipped = append(skipped, InviteGroupSkippedDTO{Name: p.Name, Email: p.Email, Reason: reason})
			continue
		}
		email := p.Email
		fresh = append(fresh, store.GroupPerson{ID: auth.UUID(), Name: p.Name, Email: &email, CreatedAt: c.S.nowMs()})
	}
	return fresh, skipped, nil
}

// groupEmailTaken is why an email can't wait in a group ("" when it can). Whether an account that
// is off is a former officer's is only for Edit officers, as in hasAccount.
func (c *Ctx) groupEmailTaken(ctx context.Context, q *store.Queries, groupID, email, exceptID string) (string, error) {
	t, err := q.GroupEmailTaken(ctx, email, exceptID)
	if err != nil {
		return "", err
	}
	if t == nil {
		marked, err := c.markedFormer(ctx, q, email)
		if err != nil || !marked {
			return "", err
		}
		return skippedMarked, nil
	}
	switch {
	case t.Kind == store.TakenByGroup && t.GroupID == groupID:
		return skippedInThisGroup, nil
	case t.Kind == store.TakenByAccountOff && c.hasIn(q, auth.EditOfficers):
		var ae *APIError
		if err := notFormer(ctx, q, &store.User{ID: t.UserID}); errors.As(err, &ae) {
			return skippedFormer, nil
		} else if err != nil {
			return "", err
		}
	}
	return t.Kind, nil
}

// markedFormer reports whether a member with this email is marked as a former officer, by the rule of
// the list under Former officers: someone whose account is on is a current officer.
func (c *Ctx) markedFormer(ctx context.Context, q *store.Queries, email string) (bool, error) {
	marked, err := q.MarkedMembersWithEmail(ctx, email)
	if err != nil || len(marked) == 0 {
		return false, err
	}
	users, err := q.Users(ctx)
	if err != nil {
		return false, err
	}
	matches, err := c.officerMatches(ctx, q, users)
	if err != nil {
		return false, err
	}
	current, err := c.currentOfficerMembers(ctx, q, users, matches)
	return slices.ContainsFunc(marked, func(id string) bool { return !current[id] }), err
}

func groupEmails(people []store.GroupPerson) []string {
	out := []string{}
	for _, p := range people {
		out = append(out, deref(p.Email))
	}
	return out
}

func addGroupPeople(ctx context.Context, q *store.Queries, groupID string, people []store.GroupPerson) error {
	for _, p := range people {
		if err := q.AddGroupPerson(ctx, groupID, p); err != nil {
			return err
		}
	}
	return nil
}

// personIDs is how the audit log names people of a group. Whoever never joins is deleted, and audit
// entries stay, so those of a group have ids and counts, never a name or an email.
func personIDs(people []store.GroupPerson) []string {
	out := []string{}
	for _, p := range people {
		out = append(out, p.ID)
	}
	return out
}

// openGroup is the group of the path, for a change to it: 409 once its link has stopped working.
func (c *Ctx) openGroup(ctx context.Context, q *store.Queries) (*store.InviteGroup, error) {
	g, err := q.InviteGroupByID(ctx, c.R.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		return nil, notFoundErr("Group invite not found")
	}
	if err != nil {
		return nil, err
	}
	if !g.Live(c.S.nowMs()) {
		return nil, conflict("This group invite has ended. Invite a new group instead.")
	}
	return g, nil
}

// groupWaiting is the person of the path, while they wait.
func (c *Ctx) groupWaiting(g *store.InviteGroup) (*store.GroupPerson, error) {
	for i := range g.People {
		if p := &g.People[i]; p.ID == c.R.PathValue("personId") {
			if p.JoinedAt != nil {
				return nil, conflict(p.Name + " has joined. Change them on the Officers page instead.")
			}
			return p, nil
		}
	}
	return nil, notFoundErr("That person isn't in this group any more")
}

// groupLink is the link people join with. Its token goes in the query, which the access log never
// has (accesslog.go).
func (s *Server) groupLink(token string, c *Ctx) string {
	return s.link("/join?invite="+token, c.R)
}

func (c *Ctx) inviteGroupLink() error {
	q := c.S.db.Read()
	if _, err := c.groupInviter(q); err != nil {
		return err
	}
	ctx := c.Context()
	g, err := c.openGroup(ctx, q)
	if err != nil {
		return err
	}
	sealed, err := q.SealedGroupToken(ctx, g.ID)
	if err != nil {
		return err
	}
	token, err := c.S.sealer().Open(sealed)
	if err != nil { // the sealing key is another one than when the group was made
		c.S.log.Warn("a group invite's link could not be opened", "group", g.ID)
		return conflict("This link can't be shown again because the server's sealing key changed. It still works for whoever has it. To get a new one, turn this link off and invite the group again.")
	}
	writeJSON(c.W, 200, map[string]any{"link": c.S.groupLink(token, c)})
	return nil
}

func (c *Ctx) inviteGroupAddPeople() error {
	if _, err := c.groupInviter(c.S.db.Read()); err != nil {
		return err
	}
	var people []groupEntry
	if err := c.jsonBody(func(r *validate.Reader) { people = groupPeopleField(r) }); err != nil {
		return err
	}
	if err := c.groupInviteAvailable(); err != nil {
		return err
	}
	var fresh []store.GroupPerson
	var skipped []InviteGroupSkippedDTO
	ctx := c.Context()
	err := c.groupWrite(func(q *store.Queries, g *store.InviteGroup) error {
		if err := requireOrgSetup(ctx, q); err != nil {
			return err
		}
		if _, err := c.S.endOverdueGroups(ctx, q); err != nil {
			return err
		}
		var err error
		if fresh, skipped, err = c.sortGroupPeople(ctx, q, g.ID, people); err != nil || len(fresh) == 0 {
			return err
		}
		if n := len(g.People); n+len(fresh) > inviteGroupMax {
			return conflict(fmt.Sprintf("A group can have at most %d people. This one has %d.", inviteGroupMax, n))
		}
		if err := addGroupPeople(ctx, q, g.ID, fresh); err != nil {
			return err
		}
		return c.audit(ctx, q, "invite_group.people_added", "invite_group", g.ID, nil, map[string]any{"added": len(fresh), "skipped": len(skipped), "personIds": personIDs(fresh)})
	})
	if err != nil {
		return err
	}
	return c.groupChanged(c.R.PathValue("id"), InviteGroupChangeDTO{Skipped: skipped}, groupEmails(fresh))
}

// groupWrite runs a change that keeps people coming in: the caller must still be allowed to give
// the group's teams. Removing someone and turning the link off don't need that.
func (c *Ctx) groupWrite(fn func(q *store.Queries, g *store.InviteGroup) error) error {
	directorWriteHook()
	ctx := c.Context()
	return c.S.db.Write(ctx, func(q *store.Queries) error {
		me, err := c.groupInviter(q)
		if err != nil {
			return err
		}
		g, err := c.openGroup(ctx, q)
		if err != nil {
			return err
		}
		if err := canAssignTeams(ctx, q, me, nil, g.SubteamIDs); err != nil {
			return err
		}
		return fn(q, g)
	})
}

func (c *Ctx) inviteGroupUpdate() error {
	if _, err := c.groupInviter(c.S.db.Read()); err != nil {
		return err
	}
	var expires int64
	if err := c.jsonBody(func(r *validate.Reader) { expires = c.groupExpiryField(r) }); err != nil {
		return err
	}
	ctx := c.Context()
	if err := c.groupWrite(func(q *store.Queries, g *store.InviteGroup) error {
		if err := q.SetGroupExpiry(ctx, g.ID, expires); err != nil {
			return err
		}
		return c.audit(ctx, q, "invite_group.expiry_changed", "invite_group", g.ID, map[string]any{"expiresAt": isoMs(g.ExpiresAt)}, map[string]any{"expiresAt": isoMs(expires), "waiting": len(g.Waiting())})
	}); err != nil {
		return err
	}
	return c.groupChanged(c.R.PathValue("id"), InviteGroupChangeDTO{}, nil)
}

func (c *Ctx) inviteGroupPersonUpdate() error {
	if _, err := c.groupInviter(c.S.db.Read()); err != nil {
		return err
	}
	var name, email validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) {
		name = r.Str("name", validate.S{Trim: true, Min: 1, Max: 100})
		if email = emailField(r, "email"); email.Null {
			r.Issues.Add("email", "Enter their school email")
		}
	}); err != nil {
		return err
	}
	var moved []string
	ctx := c.Context()
	if err := c.groupWrite(func(q *store.Queries, g *store.InviteGroup) error {
		p, err := c.groupWaiting(g)
		if err != nil {
			return err
		}
		after := groupEntry{Name: p.Name, Email: deref(p.Email)}
		if name.Set {
			after.Name = name.V
		}
		if email.Set {
			after.Email = email.V
		}
		if after.Email != deref(p.Email) {
			moved = []string{after.Email}
			reason, err := c.groupEmailTaken(ctx, q, g.ID, after.Email, p.ID)
			if err != nil {
				return err
			}
			if reason != "" {
				return fieldIssue("email", groupTakenMsg[reason])
			}
		}
		if err := q.UpdateGroupPerson(ctx, g.ID, p.ID, after.Name, after.Email); err != nil {
			return err
		}
		changed := []string{}
		if after.Name != p.Name {
			changed = append(changed, "name")
		}
		if after.Email != deref(p.Email) {
			changed = append(changed, "email")
		}
		return c.audit(ctx, q, "invite_group.person_updated", "invite_group", g.ID, nil, map[string]any{"personId": p.ID, "changed": changed})
	}); err != nil {
		return err
	}
	return c.groupChanged(c.R.PathValue("id"), InviteGroupChangeDTO{}, moved)
}

// groupTakenMsg says why one person's new email can't be used, next to the field.
var groupTakenMsg = map[string]string{
	store.TakenByOfficer:    "An officer already has this email",
	store.TakenByAccountOff: "This email belongs to an account that is off",
	skippedFormer:           "This email belongs to a former officer",
	skippedMarked:           "This email belongs to a member who is marked as a former officer",
	store.TakenByInvite:     "There is already an invite for this email",
	store.TakenByGroup:      "This email is already in another group",
	skippedInThisGroup:      "This email is already in this group",
}

func (c *Ctx) inviteGroupPersonRemove() error {
	if err := c.groupRemoval(func(ctx context.Context, q *store.Queries, g *store.InviteGroup) error {
		p, err := c.groupWaiting(g)
		if err != nil {
			return err
		}
		if err := q.RemoveGroupPerson(ctx, g.ID, p.ID); err != nil {
			return err
		}
		return c.audit(ctx, q, "invite_group.person_removed", "invite_group", g.ID, nil, map[string]any{"personId": p.ID})
	}); err != nil {
		return err
	}
	return c.groupChanged(c.R.PathValue("id"), InviteGroupChangeDTO{}, nil)
}

func (c *Ctx) inviteGroupEnd() error {
	if err := c.groupRemoval(func(ctx context.Context, q *store.Queries, g *store.InviteGroup) error {
		waiting := g.Waiting()
		if err := q.EndInviteGroup(ctx, g.ID, "turned_off", c.S.nowMs()); err != nil {
			return err
		}
		return c.audit(ctx, q, "invite_group.turned_off", "invite_group", g.ID, nil, map[string]any{"joined": len(g.People) - len(waiting), "removed": len(waiting), "personIds": personIDs(waiting)})
	}); err != nil {
		return err
	}
	return c.groupChanged(c.R.PathValue("id"), InviteGroupChangeDTO{}, nil)
}

func (c *Ctx) groupRemoval(fn func(ctx context.Context, q *store.Queries, g *store.InviteGroup) error) error {
	if _, err := c.groupInviter(c.S.db.Read()); err != nil {
		return err
	}
	directorWriteHook()
	ctx := c.Context()
	return c.S.db.Write(ctx, func(q *store.Queries) error {
		if _, err := c.groupInviter(q); err != nil {
			return err
		}
		g, err := c.openGroup(ctx, q)
		if err != nil {
			return err
		}
		return fn(ctx, q, g)
	})
}

// groupChanged tells the Access sync about a saved change and answers with the group as it is now.
// added are the emails this request added or changed: the answer says what those people wait for,
// and an approval covers only them.
func (c *Ctx) groupChanged(id string, out InviteGroupChangeDTO, added []string) error {
	ctx := context.WithoutCancel(c.Context())
	if len(added) > 0 {
		state := "off"
		if svc := c.S.cfg.AccessSync; svc != nil {
			state = svc.AddGroupInvite(ctx, id, added, c.groupApprover)
		}
		out.Access = &state
	}
	c.S.kickAccessSync()
	q := c.S.db.Read()
	g, err := q.InviteGroupByID(ctx, id)
	if err != nil {
		return err
	}
	people, err := loadPeople(ctx, q)
	if err != nil {
		return err
	}
	access, err := c.accessIndex(ctx, q)
	if err != nil {
		return err
	}
	d := c.inviteGroupDTO(g, people, access)
	out.Group = &d
	if out.Skipped == nil {
		out.Skipped = []InviteGroupSkippedDTO{}
	}
	writeJSON(c.W, 200, out)
	return nil
}

// groupApprover is the caller, if they may approve sign-in changes. It runs inside the write that
// stores the approval.
func (c *Ctx) groupApprover(w *store.Queries) (string, error) {
	u, err := c.canIn(w, auth.ApproveSignInChanges)
	var ae *APIError
	if errors.As(err, &ae) {
		return "", accesssync.ErrNotApprover
	}
	if err != nil {
		return "", err
	}
	return u.ID, nil
}
