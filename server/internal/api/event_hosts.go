package api

import (
	"context"
	"slices"

	"officerdashboard/internal/store"
	"officerdashboard/internal/validate"
)

// Event hosts: several host teams, the officers picked as hosts, and a lead. The lead is
// events.host_user_id (hostUserId in the API) and is always one of the host officers.

const (
	maxHostTeams    = 20
	maxHostOfficers = 50
	leadRequired    = "Every event needs a lead"
	leadMissingMsg  = "This event has no lead. Pick one (hostUserId) to save changes: every event needs a lead."
	teamRequired    = "Every event needs a host team"
	teamMissingMsg  = "This event has no host team. Pick one (hostTeamIds) to save changes: every event needs a host team."
)

// leadMissing answers a change to an event with no lead that does not pick one.
func leadMissing() error {
	issues := &validate.Issues{}
	issues.Add("hostUserId", leadRequired)
	e := validationError(issues)
	e.Message = leadMissingMsg
	return e
}

// teamMissing answers a change to an event with no host team that does not pick one (D-48).
func teamMissing() error {
	issues := &validate.Issues{}
	issues.Add("hostTeamIds", teamRequired)
	e := validationError(issues)
	e.Message = teamMissingMsg
	return e
}

// hostInput is the hosts part of an event create or update. A list that is not sent keeps
// what is stored.
type hostInput struct {
	Teams, Officers       []string
	TeamsSet, OfficersSet bool
}

func readHosts(r *validate.Reader) hostInput {
	var h hostInput
	if r.Has("hostTeamIds") {
		h.TeamsSet = true
		h.Teams = uniqueIDs(r.Strings("hostTeamIds", false, 0, maxHostTeams, nil, 64))
	}
	if r.Has("hostOfficerIds") {
		h.OfficersSet = true
		h.Officers = uniqueIDs(r.Strings("hostOfficerIds", false, 0, maxHostOfficers, nil, 64))
	}
	return h
}

func uniqueIDs(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// leadFirst puts the lead at the front of the officers, adding them when missing.
func leadFirst(officers []string, lead *string) []string {
	if lead == nil {
		return officers
	}
	out := []string{*lead}
	for _, id := range officers {
		if id != *lead {
			out = append(out, id)
		}
	}
	return out
}

// planHosts works out the host teams and officers to store. hostSubteamId alone (older
// clients) puts that team first and keeps the others; null clears the teams. cur is nil for a
// new event.
func planHosts(in eventInput, cur *store.EventHosts, lead *string) (teams, officers []string) {
	if cur == nil {
		cur = &store.EventHosts{}
	}
	teams = cur.Teams
	switch {
	case in.Hosts.TeamsSet:
		teams = in.Hosts.Teams
	case in.HostSubteamID.Set && in.HostSubteamID.Null:
		teams = nil
	case in.HostSubteamID.Has():
		teams = leadFirst(cur.Teams, &in.HostSubteamID.V)
	}
	officers = cur.Officers
	if in.Hosts.OfficersSet {
		officers = in.Hosts.Officers
	}
	return teams, leadFirst(officers, lead)
}

// hostsOK checks the picked teams exist and the officers are active, or were already hosts
// of this event (so an event whose host left can still be edited).
func hostsOK(cat *catalog, teams, officers []string, cur *store.EventHosts) error {
	for _, id := range teams {
		if cat.teamByID[id] == nil {
			return badRequest("Invalid host team")
		}
	}
	for _, id := range officers {
		if u := cat.users[id]; u == nil || (!u.Active && (cur == nil || !slices.Contains(cur.Officers, id))) {
			return badRequest("Invalid host officer")
		}
	}
	return nil
}

// saveHosts stores the hosts and keeps events.host_subteam_id on the first host team, so
// hostSubteam keeps working for older clients. It returns the hosts as stored.
func saveHosts(ctx context.Context, w *store.Queries, id string, teams, officers []string, now int64) (*store.EventHosts, error) {
	if err := w.SetEventHostTeams(ctx, id, teams); err != nil {
		return nil, err
	}
	if err := w.SetEventHostOfficers(ctx, id, officers); err != nil {
		return nil, err
	}
	first := store.Opt[string]{Set: true, Null: true}
	if len(teams) > 0 {
		first = store.Opt[string]{Set: true, V: teams[0]}
	}
	if err := w.UpdateEvent(ctx, id, store.EventPatch{HostSubteamID: first}, now); err != nil {
		return nil, err
	}
	return &store.EventHosts{Teams: teams, Officers: officers}, nil
}

func currentHosts(ctx context.Context, q *store.Queries, id string) (*store.EventHosts, error) {
	all, err := q.EventHostsFor(ctx, []string{id})
	if err != nil {
		return nil, err
	}
	if h := all[id]; h != nil {
		return h, nil
	}
	return &store.EventHosts{}, nil
}

func hostSnapshot(snap map[string]any, h *store.EventHosts) map[string]any {
	if h == nil {
		h = &store.EventHosts{}
	}
	snap["hostTeamIds"] = append([]string{}, h.Teams...)
	snap["hostOfficerIds"] = append([]string{}, h.Officers...)
	return snap
}

// hostProfiles lists the host officers for the event page: the lead first, each with
// their role (title) and team names.
func (s *Server) hostProfiles(ctx context.Context, q *store.Queries, cat *catalog, e *store.Event) ([]HostProfile, error) {
	h, err := currentHosts(ctx, q, e.ID)
	if err != nil {
		return nil, err
	}
	teams, err := q.OfficerTeams(ctx)
	if err != nil {
		return nil, err
	}
	if err := cat.loadFormer(ctx, s, q); err != nil {
		return nil, err
	}
	out := []HostProfile{}
	for _, id := range leadFirst(h.Officers, e.HostUserID) {
		u := cat.users[id]
		if u == nil {
			continue
		}
		p := HostProfile{UserSummary: cat.host(u), Title: u.Title, Teams: []string{}, Lead: e.HostUserID != nil && *e.HostUserID == id}
		if cat.former[id] {
			p.Title = nil
			out = append(out, p)
			continue
		}
		for _, t := range teams[id] {
			if team := cat.teamByID[t]; team != nil {
				p.Teams = append(p.Teams, team.Name)
			}
		}
		out = append(out, p)
	}
	return out, nil
}
