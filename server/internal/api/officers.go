package api

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"officerdashboard/internal/accesssync"
	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// OfficerDTO is one row of the Officers directory. Phone is present only for director+
// viewers (and on your own profile); birthday is month-day and visible to every officer.
type OfficerDTO struct {
	UserSummary
	DiscordID string  `json:"discordId"`
	Role      string  `json:"role"`
	IsOwner   bool    `json:"isOwner"`
	Active    bool    `json:"active"`
	Title     *string `json:"title"`
	// Subteams are the person's teams: from their profile, or from their invite until one exists.
	Subteams      []SubteamDTO `json:"subteams"`
	PreferredName *string      `json:"preferredName"`
	Pronouns      *string      `json:"pronouns"`
	Birthday      *string      `json:"birthday"`
	PersonalEmail *string      `json:"personalEmail"`
	SchoolEmail   *string      `json:"schoolEmail"`
	GradDate      *string      `json:"gradDate"`
	StartTerm     *string      `json:"startTerm"`
	// Team is deprecated free text ("Team or committee"); the web app no longer shows or writes it.
	Team            *string `json:"team"`
	LinkedIn        *string `json:"linkedin"`
	Phone           *string `json:"phone,omitempty"`
	ProfileComplete bool    `json:"profileComplete"`
	Onboarding      string  `json:"onboarding"` // none | pending | done
	LastLoginAt     *string `json:"lastLoginAt,omitempty"`
	// AccessEmail is their sign-in email: the school email, or the personal email when
	// SignInUses is "personal". Both are present only for a director+ in the browser (never
	// an agent, never another officer), and only when the person has a sign-in email.
	AccessEmail *string `json:"accessEmail,omitempty"`
	SignInUses  *string `json:"signInUses,omitempty"`
	// Access is their Cloudflare access state, under the same rule as AccessEmail.
	Access *AccessStateDTO `json:"access,omitempty"`
}

func officerDTO(u *store.User, p *store.Profile, people *peopleIndex, inv *store.Invite, privileged, showAccess bool) OfficerDTO {
	o := OfficerDTO{UserSummary: userSummary(u), DiscordID: u.DiscordID, Role: u.Role, IsOwner: u.IsOwner, Active: u.Active, Title: u.Title, Onboarding: "none", Subteams: []SubteamDTO{}}
	if inv != nil {
		o.Onboarding = "pending"
		if inv.OnboardedAt != nil {
			o.Onboarding = "done"
		}
	}
	if p != nil {
		o.ProfileComplete = true
		o.Subteams = people.teams(p.SubteamIDs)
		o.PreferredName, o.Pronouns = p.PreferredName, p.Pronouns
		o.GradDate, o.StartTerm, o.LinkedIn, o.Team = p.GradDate, p.StartTerm, p.LinkedIn, p.Team
		b := p.Birthday
		o.Birthday = &b
		if privileged {
			ph := p.Phone
			o.Phone = &ph
		}
	} else if inv != nil {
		o.Subteams = people.teams(inv.SubteamIDs)
	}
	// The emails live on the account, so admins see them before a profile exists (an invite
	// or the Add person dialog set them). Other officers see them once there is a profile,
	// as before.
	if p != nil || privileged {
		o.PersonalEmail, o.SchoolEmail = u.PersonalEmail, u.SchoolEmail
	}
	if privileged {
		o.LastLoginAt = isoPtr(u.LastLoginAt)
	}
	if privileged && showAccess {
		o.AccessEmail = u.AccessEmail
		if uses := signInUses(userEmails(u)); uses != "" {
			o.SignInUses = &uses
		}
	}
	return o
}

func (c *Ctx) officerInvites(ctx context.Context, q *store.Queries) (map[string]*store.Invite, error) {
	rows, err := q.Invites(ctx, 100000)
	if err != nil {
		return nil, err
	}
	out := map[string]*store.Invite{}
	for i := range rows {
		if rows[i].UserID != nil {
			if _, seen := out[*rows[i].UserID]; !seen {
				out[*rows[i].UserID] = &rows[i]
			}
		}
	}
	return out, nil
}

func (c *Ctx) officersList() error {
	me, err := c.officer()
	if err != nil {
		return err
	}
	privileged := auth.HasRole(me.Role, auth.RoleDirector)
	ctx := c.Context()
	q := c.S.db.Read()
	people, err := loadPeople(ctx, q)
	if err != nil {
		return err
	}
	profiles, err := q.Profiles(ctx)
	if err != nil {
		return err
	}
	invites, err := c.officerInvites(ctx, q)
	if err != nil {
		return err
	}
	users, err := q.Users(ctx)
	if err != nil {
		return err
	}
	out := []OfficerDTO{}
	var access *accesssync.StateIndex
	if privileged && c.Agent == "" {
		if access, err = c.accessIndex(ctx, q); err != nil {
			return err
		}
	}
	for i := range users {
		u := &users[i]
		// Officers see the active team; directors also see deactivated accounts.
		if !u.Active && !privileged {
			continue
		}
		var p *store.Profile
		if v, ok := profiles[u.ID]; ok {
			p = &v
		}
		o := officerDTO(u, p, people, invites[u.ID], privileged, c.Agent == "")
		if access != nil {
			o.Access = accessState(access, u.AccessEmail, u.Active)
		}
		out = append(out, o)
	}
	teams, err := q.Subteams(ctx)
	if err != nil {
		return err
	}
	res := map[string]any{"officers": out, "subteams": teams, "canManage": privileged, "canChangeRoles": auth.HasRole(me.Role, auth.RoleLeadership)}
	// Leadership, in the browser, also gets the short list of people who cannot be sent a
	// sign-in code: anyone active with no sign-in email, or with a conflict to settle.
	if auth.HasRole(me.Role, auth.RoleLeadership) && c.Agent == "" {
		attention, err := signInAttention(ctx, q, users)
		if err != nil {
			return err
		}
		res["signInAttention"] = attention
	}
	writeJSON(c.W, 200, res)
	return nil
}

// SignInAttentionDTO is one active person whose sign-in email needs a look. Kind "missing":
// they have none yet. Kind "unconfirmed": they have no sign-in address, and Email is the
// address on record (typed by themself) that an admin confirms or a verified sign-in proves. Kind "conflict": Email could not become their sign-in email, or they
// signed in to Cloudflare with Email although their sign-in email is another address. Source
// says where Email came from: "cloudflare_access" (they signed in to Cloudflare with it) or
// "migration" (it is their school email). HeldByName (an account, or an open invite when
// HeldBy is "invite") already has it; HeldBy is empty when they signed in with an address
// that is neither their school nor their personal email.
type SignInAttentionDTO struct {
	UserID     string  `json:"userId"`
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	Email      *string `json:"email"`
	HeldBy     *string `json:"heldBy"`
	HeldByName *string `json:"heldByName"`
	Source     *string `json:"source"`
}

func signInAttention(ctx context.Context, q *store.Queries, users []store.User) ([]SignInAttentionDTO, error) {
	conflicts, err := q.AccessEmailConflicts(ctx)
	if err != nil {
		return nil, err
	}
	byUser := map[string]store.AccessEmailConflict{}
	for _, c := range conflicts {
		byUser[c.UserID] = c
	}
	out := []SignInAttentionDTO{}
	for i := range users {
		u := &users[i]
		// Everyone active with no sign-in email, and anyone with an open conflict: an
		// address they signed in with that is not their sign-in email.
		if _, conflict := byUser[u.ID]; !u.Active || (u.AccessEmail != nil && !conflict) {
			continue
		}
		a := SignInAttentionDTO{UserID: u.ID, Name: u.Name, Kind: "missing"}
		// A school email on record that nobody confirmed (the person typed it themself, before
		// this release): an admin confirms it, or a verified Cloudflare sign-in with it does.
		if eff := userEmails(u).effective(); u.AccessEmail == nil && eff != nil {
			a.Kind, a.Email = "unconfirmed", eff
		}
		if c, ok := byUser[u.ID]; ok {
			c := c
			a.Kind, a.Email, a.HeldBy, a.HeldByName, a.Source = "conflict", &c.Email, &c.HeldBy, &c.HeldByName, &c.Source
		}
		out = append(out, a)
	}
	return out, nil
}

func (c *Ctx) loadOfficer(ctx context.Context, q *store.Queries, id string, privileged bool) (*OfficerDTO, error) {
	u, err := q.UserByID(ctx, id)
	if err != nil {
		return nil, notFoundErr("Officer not found")
	}
	if !u.Active && !privileged {
		return nil, notFoundErr("Officer not found")
	}
	p, err := q.ProfileByUser(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	people, err := loadPeople(ctx, q)
	if err != nil {
		return nil, err
	}
	inv, err := q.InviteForUser(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	o := officerDTO(u, p, people, inv, privileged, c.Agent == "")
	if privileged && c.Agent == "" {
		access, err := c.accessIndex(ctx, q)
		if err != nil {
			return nil, err
		}
		o.Access = accessState(access, u.AccessEmail, u.Active)
	}
	return &o, nil
}

func (c *Ctx) officerDetail() error {
	me, err := c.officer()
	if err != nil {
		return err
	}
	o, err := c.loadOfficer(c.Context(), c.S.db.Read(), c.R.PathValue("id"), auth.HasRole(me.Role, auth.RoleDirector))
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"officer": o})
	return nil
}

// officerUpdate lets director+ change someone's teams and title. Role and active go
// through PATCH /api/admin/users/:id, which holds the leadership and owner rules.
func (c *Ctx) officerUpdate() error {
	if _, err := c.director(); err != nil {
		return err
	}
	var title, startTerm validate.Field[string]
	var teams []string
	var teamsSet bool
	if err := c.jsonBody(func(r *validate.Reader) {
		teams, teamsSet = teamIDsField(r, false)
		title = r.Str("title", validate.S{Null: true, Trim: true, Max: 100})
		startTerm = r.Str("startTerm", validate.S{Null: true, Trim: true, Max: 40})
	}); err != nil {
		return err
	}
	ctx := c.Context()
	var out *OfficerDTO
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		me, err := c.directorIn(q)
		if err != nil {
			return err
		}
		before, err := c.loadOfficer(ctx, q, c.R.PathValue("id"), true)
		if err != nil {
			return err
		}
		if before.Role == auth.RoleLeadership {
			if _, err := c.requireLeadershipIn(q); err != nil {
				return err
			}
		}
		if teamsSet {
			if err := teamsExist(ctx, q, teams); err != nil {
				return err
			}
			if !before.ProfileComplete {
				return conflict(before.Name + " hasn't filled in their profile yet, so there are no teams to change.")
			}
			had := make([]string, len(before.Subteams))
			for i, t := range before.Subteams {
				had[i] = t.ID
			}
			if err := refuseDesignSelfAdd(ctx, q, me, before.ID, had, teams); err != nil {
				return err
			}
		}
		if title.Set {
			if err := q.UpdateUser(ctx, before.ID, store.UserPatch{Title: optOf(title)}, c.S.nowMs()); err != nil {
				return err
			}
		}
		patch := store.ProfilePatch{}
		// Until setup is finished the invite holds the teams (each setup save copies them back),
		// so a director's change goes on the invite too or the next save would undo it.
		if teamsSet {
			if inv, err := q.InviteForUser(ctx, before.ID); err == nil && inv.OnboardedAt == nil && !sameTeams(inv.SubteamIDs, teams) {
				if err := q.UpdateInviteDetails(ctx, inv.ID, inv.Name, teams); err != nil {
					return err
				}
			} else if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if err := q.SetUserSubteams(ctx, before.ID, teams); err != nil {
				return err
			}
		}
		if before.ProfileComplete {
			patch.Title = optOf(title)
		}
		if startTerm.Set {
			// Only admins reach this handler; officers never edit their own start term.
			if !before.ProfileComplete {
				return conflict(before.Name + " hasn't filled in their profile yet, so there's no start term to change.")
			}
			var term *string
			if startTerm.V != "" {
				term = &startTerm.V
			}
			if err := q.SetStartTerm(ctx, before.ID, term); err != nil {
				return err
			}
		}
		if err := q.PatchProfile(ctx, before.ID, patch); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		out, err = c.loadOfficer(ctx, q, before.ID, true)
		if err != nil {
			return err
		}
		// Only the editable fields: the full DTO carries phone, which stays out of the log.
		snap := func(o *OfficerDTO) map[string]any {
			ids := make([]string, len(o.Subteams))
			for i, t := range o.Subteams {
				ids[i] = t.ID
			}
			return map[string]any{"subteamIds": ids, "title": o.Title, "startTerm": o.StartTerm}
		}
		return c.audit(ctx, q, "officer.updated", "user", before.ID, snap(before), snap(out))
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"officer": out})
	return nil
}

// ─── my profile ───

// MyProfile is the signed-in officer's own profile, phone included.
type MyProfile struct {
	Subteams      []SubteamDTO `json:"subteams"`
	Phone         string       `json:"phone"`
	Birthday      string       `json:"birthday"`
	PreferredName *string      `json:"preferredName"`
	Pronouns      *string      `json:"pronouns"`
	PersonalEmail *string      `json:"personalEmail"`
	SchoolEmail   *string      `json:"schoolEmail"`
	GradDate      *string      `json:"gradDate"`
	Title         *string      `json:"title"`
	StartTerm     *string      `json:"startTerm"`
	// Team is deprecated free text; the web app no longer shows or writes it.
	Team                 *string `json:"team"`
	LinkedIn             *string `json:"linkedin"`
	CalendarDeliveryMode string  `json:"calendarDeliveryMode"`
}

func myProfile(p *store.Profile, u *store.User, people *peopleIndex) *MyProfile {
	if p == nil {
		return nil
	}
	return &MyProfile{Subteams: people.teams(p.SubteamIDs), Phone: p.Phone, Birthday: p.Birthday, PreferredName: p.PreferredName, Pronouns: p.Pronouns,
		PersonalEmail: u.PersonalEmail, SchoolEmail: u.SchoolEmail, GradDate: p.GradDate, Title: p.Title, StartTerm: p.StartTerm, Team: p.Team, LinkedIn: p.LinkedIn,
		CalendarDeliveryMode: p.DeliveryMode}
}

func (c *Ctx) profileResponse(ctx context.Context, q *store.Queries, userID string) (map[string]any, error) {
	p, err := q.ProfileByUser(ctx, userID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	people, err := loadPeople(ctx, q)
	if err != nil {
		return nil, err
	}
	teams, err := q.Subteams(ctx)
	if err != nil {
		return nil, err
	}
	// Leadership and owners choose their own teams at any time. Anyone else has theirs from
	// their invite or their profile and cannot change them; only an account with neither
	// picks, once.
	u, err := q.UserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	free := choosesOwnTeams(u)
	emails := myEmails(u)
	if inv, err := q.InviteForUser(ctx, userID); err == nil && p == nil {
		return map[string]any{"profile": nil, "subteams": teams, "subteamLocked": !free, "defaultSubteams": people.teams(inv.SubteamIDs), "emails": emails}, nil
	}
	locked := !free && p != nil && len(p.SubteamIDs) > 0
	return map[string]any{"profile": myProfile(p, u, people), "subteams": teams, "subteamLocked": locked, "defaultSubteams": []SubteamDTO{}, "emails": emails}, nil
}

// MyEmails are the caller's own school and personal email, present before a profile exists
// (their invite carried them, so they are not typed again). SignInUses names the one that
// is their sign-in email ("school", "personal" or "" for none yet). Locked names the one
// they cannot change themselves: the one that decides their sign-in address, which is the
// school email unless an administrator ticked "Use personal email for sign-in". It is locked
// even while they have no sign-in address, so nobody chooses their own.
type MyEmails struct {
	SchoolEmail   *string `json:"schoolEmail"`
	PersonalEmail *string `json:"personalEmail"`
	SignInUses    string  `json:"signInUses"`
	Locked        string  `json:"locked"`
}

// lockedEmail is "personal" when the personal email decides the sign-in address, and
// "school" otherwise.
func lockedEmail(e signInEmails) string {
	if e.UsePersonal {
		return "personal"
	}
	return "school"
}

func myEmails(u *store.User) MyEmails {
	e := userEmails(u)
	return MyEmails{SchoolEmail: u.SchoolEmail, PersonalEmail: u.PersonalEmail, SignInUses: signInUses(e), Locked: lockedEmail(e)}
}

// ownEmailLockedMsg is what someone with no sign-in address yet is told about their own
// school email.
const ownEmailLockedMsg = "Your sign-in email is set by an admin. Ask one to add or confirm your school email."

// ownEmails applies what a person sent for their own school and personal email. The one
// that decides their sign-in address is locked: only an administrator (or, for an account
// with no sign-in address, a verified Cloudflare sign-in) changes it. The other one is theirs
// to edit.
func ownEmails(cur *store.User, school, personal validate.Field[string]) (signInEmails, error) {
	before := userEmails(cur)
	after := before
	locked := lockedEmail(before)
	msg := ownSignInEmailMsg
	if cur.AccessEmail == nil {
		msg = ownEmailLockedMsg
	}
	set := func(key string, f validate.Field[string], stored **string, isLocked bool) error {
		if !f.Set {
			return nil
		}
		v := emailPtr(f)
		switch {
		case sameEmail(v, *stored):
		case isLocked:
			return fieldIssue(key, msg)
		default:
			*stored = v
		}
		return nil
	}
	if err := set("schoolEmail", school, &after.School, locked == "school"); err != nil {
		return after, err
	}
	if err := set("personalEmail", personal, &after.Personal, locked == "personal"); err != nil {
		return after, err
	}
	if before.School != nil && after.School == nil {
		return after, fieldIssue("schoolEmail", "Your school email can be changed but not removed")
	}
	return after, nil
}

// choosesOwnTeams: leadership and owners set their own teams, including ones that handle
// design requests.
func choosesOwnTeams(u *store.User) bool {
	return u.IsOwner || auth.HasRole(u.Role, auth.RoleLeadership)
}

func (c *Ctx) profileGet() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	resp, err := c.profileResponse(c.Context(), c.S.db.Read(), u.ID)
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, resp)
	return nil
}

var (
	phoneCharsRE = regexp.MustCompile(`^[+0-9 ().\-]+$`)
	monthDayRE   = regexp.MustCompile(`^(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])$`)
	gradDateRE   = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)
)

// IsMonthDay accepts MM-DD for a real calendar day, Feb 29 included.
func isMonthDay(s string) bool {
	if !monthDayRE.MatchString(s) {
		return false
	}
	_, err := time.Parse("2006-01-02", "2000-"+s) // 2000 is a leap year
	return err == nil
}

func isLinkedIn(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "linkedin.com" || strings.HasSuffix(h, ".linkedin.com")
}

func (c *Ctx) profilePut() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	var p store.Profile
	keepTeamText := false
	var mode validate.Field[string]
	var teams []string
	var teamsSet bool
	var personalEmail, schoolEmail validate.Field[string]
	if err := c.jsonBody(func(r *validate.Reader) {
		phone := r.Str("phone", validate.S{Req: true, Trim: true, Min: 1, Max: 32})
		if phone.Has() {
			digits := 0
			for _, ch := range phone.V {
				if ch >= '0' && ch <= '9' {
					digits++
				}
			}
			if !phoneCharsRE.MatchString(phone.V) || digits < 7 || digits > 15 {
				r.Issues.Add("phone", "Enter a phone number with at least 7 digits")
			}
		}
		p.Phone = phone.V
		bday := r.Str("birthday", validate.S{Req: true, Trim: true})
		if bday.Has() && !isMonthDay(bday.V) {
			r.Issues.Add("birthday", "Enter a month and day, like 04-21")
		}
		p.Birthday = bday.V
		opt := func(key string, s validate.S) *string {
			s.Null, s.Trim = true, true
			if s.Max == 0 {
				s.Max = 100
			}
			f := r.Str(key, s)
			if !f.Has() || f.V == "" {
				return nil
			}
			return &f.V
		}
		p.PreferredName = opt("preferredName", validate.S{Max: 60})
		p.Pronouns = opt("pronouns", validate.S{Max: 40})
		// An empty value means none; leaving a field out keeps what is stored.
		personalEmail, schoolEmail = emailField(r, "personalEmail"), emailField(r, "schoolEmail")
		p.GradDate = opt("gradDate", validate.S{Max: 7})
		if p.GradDate != nil && !gradDateRE.MatchString(*p.GradDate) {
			r.Issues.Add("gradDate", "Enter a month, like 2028-05")
		}
		p.Title = opt("title", validate.S{Max: 100})
		// Deprecated free text: still accepted, so an older client's save doesn't fail. A save
		// that leaves it out keeps what is stored.
		teamText := r.Has("team")
		p.Team = opt("team", validate.S{Max: 60})
		keepTeamText = !teamText
		p.LinkedIn = opt("linkedin", validate.S{Max: 300})
		if p.LinkedIn != nil && !isLinkedIn(*p.LinkedIn) {
			r.Issues.Add("linkedin", "Use your https://linkedin.com/in/… address")
		}
		teams, teamsSet = teamIDsField(r, false)
		mode = r.Str("calendarDeliveryMode", validate.S{Enum: []string{"ics", "google"}})
	}); err != nil {
		return err
	}
	p.UserID = u.ID
	ctx := c.Context()
	var resp map[string]any
	created, modeChanged := false, false
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		before, err := q.ProfileByUser(ctx, u.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		created = before == nil
		// A director may have titled the account (Officers → Access) before the person ever
		// saved a profile. Setup's first stage doesn't show the title field, so a new profile
		// without one keeps that title instead of erasing it.
		if before == nil && p.Title == nil {
			cur, err := q.UserByID(ctx, u.ID)
			if err != nil {
				return err
			}
			if cur.Title != nil && strings.TrimSpace(*cur.Title) != "" {
				p.Title = cur.Title
			}
		}
		if before != nil && keepTeamText {
			p.Team = before.Team
		}
		cur, err := q.UserByID(ctx, u.ID)
		if err != nil {
			return err
		}
		inv, invErr := q.InviteForUser(ctx, u.ID)
		if invErr != nil && !errors.Is(invErr, store.ErrNotFound) {
			return invErr
		}
		onboarding := invErr == nil && inv.OnboardedAt == nil
		p.DeliveryMode = "ics"
		if before != nil {
			p.DeliveryMode = before.DeliveryMode
		}
		// The role is re-read above: a demotion committed mid-request is honoured.
		switch {
		case choosesOwnTeams(cur):
			// Leadership and owners choose their own teams; leaving them out keeps what they have.
			switch {
			case teamsSet:
				if err := teamsExist(ctx, q, teams); err != nil {
					return err
				}
				p.SubteamIDs = teams
			case before != nil && len(before.SubteamIDs) > 0:
				p.SubteamIDs = before.SubteamIDs
			case invErr == nil && len(inv.SubteamIDs) > 0:
				p.SubteamIDs = inv.SubteamIDs
			default:
				issues := &validate.Issues{}
				issues.Add("subteamIds", "Choose at least one team")
				return validationError(issues)
			}
			// Until setup is finished the invite holds the teams, so it follows the choice.
			if onboarding && !sameTeams(inv.SubteamIDs, p.SubteamIDs) {
				if err := q.UpdateInviteDetails(ctx, inv.ID, inv.Name, p.SubteamIDs); err != nil {
					return err
				}
			}
		case onboarding || (before == nil && invErr == nil):
			// The invite holds the teams (during setup, an inviter's fix changes them there).
			if teamsSet && !sameTeams(teams, inv.SubteamIDs) {
				return forbidden("Your teams were set by your invite. Ask your inviter to change them.")
			}
			p.SubteamIDs = inv.SubteamIDs
		case before != nil && len(before.SubteamIDs) > 0:
			if teamsSet && !sameTeams(teams, before.SubteamIDs) {
				return forbidden("Ask a director to change your teams")
			}
			p.SubteamIDs = before.SubteamIDs
		default:
			// No invite and no teams yet: they pick, once.
			if !teamsSet {
				issues := &validate.Issues{}
				issues.Add("subteamIds", "Choose at least one team")
				return validationError(issues)
			}
			if err := teamsExist(ctx, q, teams); err != nil {
				return err
			}
			// A team that handles design requests carries design-desk powers, so nobody
			// without leadership adds themselves to one.
			all, err := q.Subteams(ctx)
			if err != nil {
				return err
			}
			for _, team := range all {
				if team.HandlesDesign && slices.Contains(teams, team.ID) {
					return forbidden("Ask a director to add you to " + team.Name + ": it handles design requests")
				}
			}
			p.SubteamIDs = teams
		}
		if mode.Set {
			if mode.V == "google" {
				if _, err := q.GoogleTokenFor(ctx, u.ID); err != nil {
					return conflict("Connect Google Calendar before choosing Google sync")
				}
			}
			p.DeliveryMode = mode.V
		}
		// The start term is never typed by the officer: a new profile gets the current term, and
		// an existing one keeps its value (admins change it from the officer view).
		if before != nil && before.StartTerm != nil {
			p.StartTerm = before.StartTerm
		} else {
			// New profile, or an older one that never had a term: the intake showed this exact value.
			t := c.S.clubTerm(ctx, q)
			p.StartTerm = &t
		}
		modeChanged = before != nil && before.DeliveryMode != p.DeliveryMode
		if err := q.SaveProfile(ctx, p); err != nil {
			return err
		}
		if err := q.SetUserSubteams(ctx, u.ID, p.SubteamIDs); err != nil {
			return err
		}
		// The profile title is the officer's display title too.
		patch := store.UserPatch{Title: store.Opt[string]{Set: true, Null: p.Title == nil, V: deref(p.Title)}}
		// Their own emails: the one that is their sign-in email is locked (ownEmails).
		had := userEmails(cur)
		emails, err := ownEmails(cur, schoolEmail, personalEmail)
		if err != nil {
			return err
		}
		emailsChanged := !sameEmail(emails.School, had.School) || !sameEmail(emails.Personal, had.Personal)
		if emailsChanged {
			// The locked email is the only one that decides the sign-in address, so a change
			// that reaches here never moves it.
			if !sameEmail(emails.effective(), had.effective()) {
				return fieldIssue("schoolEmail", ownEmailLockedMsg)
			}
			patch.SchoolEmail = store.Opt[string]{Set: true, Null: emails.School == nil, V: deref(emails.School)}
			patch.PersonalEmail = store.Opt[string]{Set: true, Null: emails.Personal == nil, V: deref(emails.Personal)}
		}
		if err := q.UpdateUser(ctx, u.ID, patch, c.S.nowMs()); err != nil {
			return err
		}
		if err := c.audit(ctx, q, "profile.updated", "officer_profile", u.ID, redactProfile(before), redactProfile(&p)); err != nil {
			return err
		}
		if emailsChanged {
			snap := func(e signInEmails) map[string]any {
				return map[string]any{"schoolEmail": e.School, "personalEmail": e.Personal, "accessEmail": e.effective()}
			}
			if err := c.audit(ctx, q, "profile.emails_updated", "user", u.ID, snap(had), snap(emails)); err != nil {
				return err
			}
		}
		// A new recipient, or one whose delivery mode just changed, needs the upcoming events
		// sent to the destination they now use.
		if created || modeChanged {
			if err := c.S.queueBackfill(ctx, q, u.ID); err != nil {
				return err
			}
		}
		resp, err = c.profileResponse(ctx, q, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	if created || modeChanged {
		c.S.kickCalendar()
	}
	writeJSON(c.W, 200, resp)
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// redactProfile keeps phone out of the audit log, which every director can read in full.
func redactProfile(p *store.Profile) any {
	if p == nil {
		return nil
	}
	cp := *p
	if cp.Phone != "" {
		cp.Phone = "[redacted]"
	}
	return cp
}

// ─── onboarding ───

// OnboardingVersion is the current intro + intake flow (see store.OnboardingVersion).
const OnboardingVersion = store.OnboardingVersion

// currentTerm names the academic term a date falls in, like "Fall 2026".
func currentTerm(t time.Time) string {
	switch m := t.Month(); {
	case m <= time.May:
		return fmt.Sprintf("Spring %d", t.Year())
	case m <= time.August:
		return fmt.Sprintf("Summer %d", t.Year())
	default:
		return fmt.Sprintf("Fall %d", t.Year())
	}
}

// clubTerm is the current term by the club's calendar, not UTC's.
func (s *Server) clubTerm(ctx context.Context, q *store.Queries) string {
	loc, _ := time.LoadLocation(store.DefaultTimezone)
	if cs, err := q.ClubSettings(ctx); err == nil {
		if l, err := time.LoadLocation(cs.ClubTimezone); err == nil {
			loc = l
		}
	}
	if loc == nil {
		loc = time.UTC
	}
	return currentTerm(s.now().In(loc))
}

// OnboardingState is present on /api/me while the account still has the intro + intake ahead.
type OnboardingState struct {
	Step       int          `json:"step"`
	Name       string       `json:"name"`
	Subteams   []SubteamDTO `json:"subteams"`
	HasProfile bool         `json:"hasProfile"`
	// Returning: an existing account seeing the flow once (it has no unfinished invite).
	Returning bool `json:"returning"`
	// StartTerm is the term the profile has (or will get), shown read-only.
	StartTerm string `json:"startTerm"`
}

func (s *Server) onboardingState(ctx context.Context, q *store.Queries, userID string) (*OnboardingState, error) {
	version, step, err := q.OnboardingProgress(ctx, userID)
	if err != nil {
		return nil, err
	}
	inv, err := q.InviteForUser(ctx, userID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	invited := err == nil
	invPending := invited && inv.OnboardedAt == nil
	if version >= OnboardingVersion && !invPending {
		return nil, nil
	}
	people, err := loadPeople(ctx, q)
	if err != nil {
		return nil, err
	}
	if step < 1 || step > 5 {
		step = 1
	}
	st := &OnboardingState{Step: step, Returning: !invPending, StartTerm: s.clubTerm(ctx, q), Subteams: []SubteamDTO{}}
	if u, ok := people.users[userID]; ok {
		st.Name = u.Name
	}
	if invited {
		st.Subteams = people.teams(inv.SubteamIDs)
	}
	if p, err := q.ProfileByUser(ctx, userID); err == nil {
		st.HasProfile = true
		st.Subteams = people.teams(p.SubteamIDs)
		if p.StartTerm != nil {
			st.StartTerm = *p.StartTerm
		}
	}
	return st, nil
}

// onboardingSave records the step to resume at ("Finish later" and each step change).
func (c *Ctx) onboardingSave() error {
	if _, err := c.officer(); err != nil {
		return err
	}
	var step int64
	if err := c.jsonBody(func(r *validate.Reader) {
		step = r.Int("step", validate.I{Req: true, Min: validate.Lo(1), Max: validate.Lo(5)}).V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	var st *OnboardingState
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		cur, err := c.S.onboardingState(ctx, q, c.User.ID)
		if err != nil {
			return err
		}
		if cur == nil {
			return conflict("You've already finished setup")
		}
		if err := q.SetUserOnboardingStep(ctx, c.User.ID, int(step)); err != nil {
			return err
		}
		st, err = c.S.onboardingState(ctx, q, c.User.ID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(c.W, 200, map[string]any{"onboarding": st})
	return nil
}

// onboardingComplete finishes setup once the required profile is saved. Repeating it
// after success is harmless.
func (c *Ctx) onboardingComplete() error {
	u, err := c.officer()
	if err != nil {
		return err
	}
	ctx := c.Context()
	err = c.S.db.Write(ctx, func(q *store.Queries) error {
		version, _, err := q.OnboardingProgress(ctx, u.ID)
		if err != nil {
			return err
		}
		// A finished officer receives the upcoming events (queued with the change, so a
		// restart can't lose it; rolled back with it when finishing is refused).
		if err := c.S.queueBackfill(ctx, q, u.ID); err != nil {
			return err
		}
		inv, invErr := q.InviteForUser(ctx, u.ID)
		invPending := invErr == nil && inv.OnboardedAt == nil
		if version >= OnboardingVersion && !invPending {
			return nil
		}
		if _, err := q.ProfileByUser(ctx, u.ID); err != nil {
			return conflict("Add your phone and birthday before finishing")
		}
		if err := q.SetOnboardingVersion(ctx, u.ID, OnboardingVersion); err != nil {
			return err
		}
		if invPending {
			if err := q.MarkOnboarded(ctx, inv.ID, c.S.nowMs()); err != nil {
				return err
			}
			return c.audit(ctx, q, "onboarding.completed", "invite", inv.ID, nil, map[string]any{"userId": u.ID})
		}
		return c.audit(ctx, q, "onboarding.completed", "user", u.ID, nil, map[string]any{"version": OnboardingVersion})
	})
	if err != nil {
		return err
	}
	c.S.kickCalendar()
	writeJSON(c.W, 200, map[string]any{"user": currentUser(u), "onboarding": nil})
	return nil
}

// officerActivity serves a person drawer's hero stats and recent activity for one officer:
// events they host, design requests they requested or design, and purchase requests they
// submitted. Every officer can already see these rows on the Events, Design and Finance pages;
// ex-officers stay director-only, like GET /api/officers/{id}.
func (c *Ctx) officerActivity() error {
	me, err := c.officer()
	if err != nil {
		return err
	}
	ctx := c.Context()
	q := c.S.db.Read()
	o, err := c.loadOfficer(ctx, q, c.R.PathValue("id"), auth.HasRole(me.Role, auth.RoleDirector))
	if err != nil {
		return err
	}
	s, items, err := q.PersonActivity(ctx, o.ID, c.S.now().UnixMilli(), 8)
	if err != nil {
		return err
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		href := ""
		switch it.Kind {
		case "event":
			href = "/events?id=" + url.QueryEscape(it.ID)
		case "design":
			href = "/design?id=" + url.QueryEscape(it.ID)
		case "purchase":
			href = "/finance?id=" + url.QueryEscape(it.ID)
		}
		var role any
		if it.Role != "" {
			role = it.Role
		}
		// A tentative event follows EventListItem: "at" is "" and the range is set.
		at := it.At.UTC().Format(time.RFC3339)
		if it.TentativeFrom != nil {
			at = ""
		}
		out = append(out, map[string]any{"kind": it.Kind, "id": it.ID, "title": it.Title, "status": it.Status, "role": role, "at": at, "tentativeFrom": it.TentativeFrom, "tentativeTo": it.TentativeTo, "href": href})
	}
	writeJSON(c.W, 200, map[string]any{
		"stats": map[string]any{"eventsHosted": s.EventsHosted, "openDesign": s.OpenDesign, "openPurchases": s.OpenPurchases},
		"items": out,
	})
	return nil
}
