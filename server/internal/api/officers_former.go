package api

import (
	"context"
	"errors"
	"slices"

	"officerdashboard/internal/auth"
	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Making someone a former officer, and an officer again. Both need Edit officers and Deactivate
// accounts, in the browser. The former_officers row is the status: while it is there, nothing else
// turns the account on or gives the person a team.

// FormerOfficerDTO says since when someone is a former officer, who made them one and which of the
// teams they had still exist.
type FormerOfficerDTO struct {
	Since    string       `json:"since"`
	By       *UserSummary `json:"by"`
	Subteams []SubteamDTO `json:"subteams"`
}

func formerOfficerDTO(f *store.FormerRecord, people *peopleIndex) *FormerOfficerDTO {
	if f == nil {
		return nil
	}
	d := &FormerOfficerDTO{Since: isoMs(f.MadeAt), Subteams: people.teams(f.SubteamIDs)}
	if f.MadeBy != nil {
		if u, ok := people.users[*f.MadeBy]; ok {
			by := userSummary(u)
			d.By = &by
		}
	}
	return d
}

// notFormer refuses a change that would give a former officer their account or a team back.
func notFormer(ctx context.Context, q *store.Queries, u *store.User) error {
	former, err := q.IsFormerOfficer(ctx, u.ID)
	if err == nil && former {
		return conflict(u.Name + " is a former officer. Use “Make officer again” on the Officers page.")
	}
	return err
}

// canChangeFormer reads the caller's rights again on the writer.
func (c *Ctx) canChangeFormer(q *store.Queries) (*store.User, error) {
	if _, err := c.canIn(q, auth.DeactivateAccounts); err != nil {
		return nil, err
	}
	return c.canIn(q, auth.EditOfficers)
}

// canAskFormer is the check before the body is read.
func (c *Ctx) canAskFormer() error {
	if _, err := c.can(auth.EditOfficers); err != nil {
		return err
	}
	if c.Agent != "" {
		return forbidden("Former officers are changed in the dashboard, not through an agent")
	}
	return nil
}

func dtoTeamIDs(teams []SubteamDTO) []string {
	ids := make([]string, len(teams))
	for i, t := range teams {
		ids[i] = t.ID
	}
	return ids
}

// storeTeams saves someone's teams where they are read from: the invite until setup is finished,
// and the account. Before a first profile the invite alone holds them, as in inviteUpdate.
func storeTeams(ctx context.Context, q *store.Queries, userID string, hasProfile bool, teams []string) error {
	inv, err := q.InviteForUser(ctx, userID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err == nil && inv.OnboardedAt == nil {
		if err := q.UpdateInviteDetails(ctx, inv.ID, inv.Name, teams); err != nil {
			return err
		}
		if !hasProfile {
			teams = nil
		}
	}
	return q.SetUserSubteams(ctx, userID, teams)
}

// seenOfficer is what the caller's page showed when they confirmed.
type seenOfficer struct {
	teams           []string
	active, isOwner bool
}

// refuseMakeFormer checks who is asked about, and that they are still as the caller saw them.
func (c *Ctx) refuseMakeFormer(q *store.Queries, me, target *store.User, before *OfficerDTO, seen seenOfficer) error {
	if target.ID == me.ID {
		// They would be signed out at once, with nobody left to undo it.
		return conflict("You can't make yourself a former officer. Ask another officer to do it.")
	}
	if target.IsOwner {
		if _, err := c.ownerIn(q); err != nil {
			return err
		}
	}
	if before.Former != nil {
		return conflict(target.Name + " is already a former officer.")
	}
	if target.Active != seen.active || target.IsOwner != seen.isOwner || !sameTeams(dtoTeamIDs(before.Subteams), seen.teams) {
		return conflict(target.Name + "’s teams, account or ownership changed since you looked. Close this, look again and confirm again.")
	}
	return nil
}

// officerMakeFormer takes someone off every team, turns their account off and records them as a
// former officer. The body carries the teams, account state and ownership the caller saw when they confirmed.
func (c *Ctx) officerMakeFormer() error {
	if err := c.canAskFormer(); err != nil {
		return err
	}
	directorWriteHook()
	var seen seenOfficer
	if err := c.jsonBody(func(r *validate.Reader) {
		seen.teams = r.Strings("subteamIds", true, 0, maxTeamsPerPerson, nil, 64)
		active, isOwner := r.BoolField("active"), r.BoolField("isOwner")
		if !active.Set {
			r.Issues.Add("active", "Say whether their account was on")
		}
		if !isOwner.Set {
			r.Issues.Add("isOwner", "Say whether they were an owner")
		}
		seen.active, seen.isOwner = active.V, isOwner.V
	}); err != nil {
		return err
	}
	ctx := c.Context()
	var out *OfficerDTO
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		me, err := c.canChangeFormer(q)
		if err != nil {
			return err
		}
		before, err := c.loadOfficer(ctx, q, c.R.PathValue("id"), true)
		if err != nil {
			return err
		}
		target, err := q.UserByID(ctx, before.ID)
		if err != nil {
			return err
		}
		if err := c.refuseMakeFormer(q, me, target, before, seen); err != nil {
			return err
		}
		had, err := q.UserSubteams(ctx, target.ID)
		if err != nil {
			return err
		}
		for _, id := range dtoTeamIDs(before.Subteams) {
			if !slices.Contains(had, id) {
				had = append(had, id)
			}
		}
		if err := storeTeams(ctx, q, target.ID, before.ProfileComplete, nil); err != nil {
			return err
		}
		if target.Active {
			if err := c.deactivateAccount(ctx, q, target); err != nil {
				return err
			}
		}
		// From here on only officerMakeAgain gives anything back, also after they are an officer again.
		if err := q.EndAccountUndo(ctx, target.ID); err != nil {
			return err
		}
		if err := q.InsertFormerRecord(ctx, store.FormerRecord{UserID: target.ID, MadeAt: c.S.nowMs(), MadeBy: &me.ID, SubteamIDs: had}); err != nil {
			return err
		}
		if out, err = c.loadOfficer(ctx, q, target.ID, true); err != nil {
			return err
		}
		return c.audit(ctx, q, "officer.made_former", "user", target.ID,
			map[string]any{"name": target.Name, "active": target.Active, "isOwner": target.IsOwner, "subteamIds": had},
			map[string]any{"name": target.Name, "active": false, "isOwner": false, "subteamIds": []string{}})
	})
	if err != nil {
		return err
	}
	// No "you left the team" messages: the page they link to no longer opens for them.
	c.kickMemberAccess()
	writeJSON(c.W, 200, map[string]any{"officer": out})
	return nil
}

// officerMakeAgain turns a former officer's account on with the teams chosen now, each checked as a
// new grant. Ownership, sessions, agents and tokens don't come back.
func (c *Ctx) officerMakeAgain() error {
	if err := c.canAskFormer(); err != nil {
		return err
	}
	directorWriteHook()
	var teams []string
	if err := c.jsonBody(func(r *validate.Reader) { teams, _ = teamIDsField(r, true) }); err != nil {
		return err
	}
	ctx := c.Context()
	var out *OfficerDTO
	err := c.S.db.Write(ctx, func(q *store.Queries) error {
		me, err := c.canChangeFormer(q)
		if err != nil {
			return err
		}
		before, err := c.loadOfficer(ctx, q, c.R.PathValue("id"), true)
		if err != nil {
			return err
		}
		target, err := q.UserByID(ctx, before.ID)
		if err != nil {
			return err
		}
		if before.Former == nil {
			return conflict(target.Name + " isn't a former officer any more. Look again.")
		}
		if err := teamsExist(ctx, q, teams); err != nil {
			return err
		}
		if err := canAssignTeams(ctx, q, me, nil, teams); err != nil {
			return err
		}
		if target.SchoolEmail == nil {
			return badRequest("Save a school email for " + target.Name + " under Sign-in first.")
		}
		if target.AccessEmail == nil {
			// On record, but nobody confirmed it (userEmailPatch), so no one-time code would reach them.
			return badRequest("Confirm a sign-in email for " + target.Name + " under Sign-in first: it is where their one-time code goes.")
		}
		if err := checkAccessEmailFree(ctx, q, target.AccessEmail, target.DiscordID); err != nil {
			return err
		}
		if err := q.DeleteFormerRecord(ctx, target.ID); err != nil {
			return err
		}
		if err := storeTeams(ctx, q, target.ID, before.ProfileComplete, teams); err != nil {
			return err
		}
		if _, err := c.saveUser(ctx, q, target, store.UserPatch{Active: store.Set(true)}); err != nil {
			return err
		}
		if out, err = c.loadOfficer(ctx, q, target.ID, true); err != nil {
			return err
		}
		return c.audit(ctx, q, "officer.made_again", "user", target.ID,
			map[string]any{"name": target.Name, "active": false, "subteamIds": []string{}},
			map[string]any{"name": target.Name, "active": true, "subteamIds": teams})
	})
	if err != nil {
		return err
	}
	c.kickMemberAccess()
	writeJSON(c.W, 200, map[string]any{"officer": out})
	return nil
}

// notFormerHere is notFormer for Settings, which only needs Deactivate accounts: who is a former
// officer is for Edit officers to know.
func (c *Ctx) notFormerHere(ctx context.Context, q *store.Queries, u *store.User) error {
	former, err := q.IsFormerOfficer(ctx, u.ID)
	if err != nil || !former {
		return err
	}
	if _, err := c.canIn(q, auth.EditOfficers); err != nil {
		return conflict("This account can't be turned on here.")
	}
	return notFormer(ctx, q, u)
}
