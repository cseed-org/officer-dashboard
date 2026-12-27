package api

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestEventHostsAndLead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// Without a lead, whoever creates the event leads it.
	mine := e.mustOK(e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "Mine", "startsAt": "2026-12-04T02:00:00Z"}, e.as("user-ava")))
	if mine.str("event", "host", "id") != "user-ava" || mine.str("event", "hostOfficers", 0, "id") != "user-ava" {
		t.Fatalf("default lead %s", mine.Raw)
	}
	expectStatus(t, "no lead", e.post("/api/events", map[string]any{"hostTeamIds": []string{"team-events"}, "name": "x", "startsAt": "2026-12-04T02:00:00Z", "hostUserId": nil}, e.officer()), 400)

	// Several teams and chosen officers; the lead is always a host, listed first.
	created := e.mustOK(e.post("/api/events", map[string]any{"name": "Team night", "startsAt": "2026-12-05T02:00:00Z", "hostUserId": "user-marcus",
		"hostTeamIds": []string{"team-build", "team-coordination", "team-build"}, "hostOfficerIds": []string{"user-ava"}}, e.officer()))
	id := created.str("event", "id")
	if got := ids(created, "hostOfficers"); got != "user-marcus,user-ava" {
		t.Fatalf("officers %s", got)
	}
	if got := ids(created, "hostTeams"); got != "team-build,team-coordination" || created.str("event", "hostSubteam", "id") != "team-build" {
		t.Fatalf("teams %s / %s", got, created.Raw)
	}
	expectStatus(t, "unknown team", e.do("PATCH", "/api/events/"+id, map[string]any{"hostTeamIds": []string{"nope"}}, e.officer()), 400)
	expectStatus(t, "unknown officer", e.do("PATCH", "/api/events/"+id, map[string]any{"hostOfficerIds": []string{"nope"}}, e.officer()), 400)

	// Picking officers keeps the lead; the lead handing on adds the new lead first.
	upd := e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"hostOfficerIds": []string{"user-ava"}}, e.officer()))
	if got := ids(upd, "hostOfficers"); got != "user-marcus,user-ava" {
		t.Fatalf("lead dropped: %s", got)
	}
	upd = e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"hostUserId": "user-ava"}, e.as("user-marcus")))
	if got := ids(upd, "hostOfficers"); got != "user-ava,user-marcus" {
		t.Fatalf("new lead %s", got)
	}

	// An older client's hostSubteamId still sets the first host team.
	upd = e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"hostSubteamId": "team-coordination"}, e.officer()))
	if ids(upd, "hostTeams") != "team-coordination,team-build" || upd.str("event", "hostSubteam", "id") != "team-coordination" {
		t.Fatalf("legacy team %s", upd.Raw)
	}

	// The event page lists each host with role and teams, the lead marked.
	detail := e.mustOK(e.get("/api/events/"+id, e.officer()))
	if detail.str("event", "hostProfiles", 0, "id") != "user-ava" || detail.at("event", "hostProfiles", 0, "lead") != true || detail.at("event", "hostProfiles", 1, "lead") != false {
		t.Fatalf("profiles %s", detail.Raw)
	}
	if _, ok := detail.at("event", "hostProfiles", 0, "teams").([]any); !ok {
		t.Fatalf("profile teams %s", detail.Raw)
	}

	// The audit log records the hosts.
	if after, _ := e.scalar(`SELECT after_json FROM audit_log WHERE entity_id = ? AND action = 'event.updated' ORDER BY rowid DESC LIMIT 1`, id).(string); !strings.Contains(after, `"hostOfficerIds":["user-ava","user-marcus"]`) {
		t.Fatalf("audit %s", after)
	}

	// D-39: an event saved before leads existed must get one with its next change.
	e.exec(`UPDATE events SET host_user_id = NULL WHERE id = ?`, id)
	refused := e.do("PATCH", "/api/events/"+id, map[string]any{"location": "Room 2"}, e.officer())
	expectStatus(t, "change without a lead", refused, 400)
	if !strings.Contains(string(refused.Raw), "has no lead") || !strings.Contains(string(refused.Raw), "hostUserId") {
		t.Fatalf("lead missing answer %s", refused.Raw)
	}
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"location": "Room 2", "hostUserId": "user-ava"}, e.officer()))

	// Removing a team moves its events' host teams to the chosen one.
	expectStatus(t, "team removed", e.do("DELETE", "/api/subteams/team-coordination?reassignTo=team-build", nil, e.owner()), 204)
	after := e.mustOK(e.get("/api/events/"+id, e.officer()))
	if ids(after, "hostTeams") != "team-build" {
		t.Fatalf("reassigned %s", after.Raw)
	}
}

// D-48: every event needs a host team. An event saved before that rule keeps working
// until its next change, which must pick one.
func TestEventHostTeamRequired(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	start := "2026-12-05T02:00:00Z"
	for name, body := range map[string]map[string]any{
		"no team":      {"name": "x", "startsAt": start},
		"empty teams":  {"name": "x", "startsAt": start, "hostTeamIds": []string{}},
		"null subteam": {"name": "x", "startsAt": start, "hostSubteamId": nil},
	} {
		r := e.post("/api/events", body, e.officer())
		expectStatus(t, name, r, 400)
		if r.str("error", "details", "fieldErrors", "hostTeamIds", 0) != teamRequired {
			t.Fatalf("%s: %s", name, r.Raw)
		}
	}
	// An older client's hostSubteamId alone still counts.
	legacy := e.mustOK(e.post("/api/events", map[string]any{"name": "Legacy", "startsAt": start, "hostSubteamId": "team-build"}, e.officer()))
	if ids(legacy, "hostTeams") != "team-build" {
		t.Fatalf("legacy team %s", legacy.Raw)
	}
	id := e.mustOK(e.post("/api/events", map[string]any{"name": "Teamed", "startsAt": start, "hostTeamIds": []string{"team-events"}}, e.officer())).str("event", "id")

	// A stored team stays when a change leaves it out, and cannot be cleared.
	e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"location": "Room 1"}, e.officer()))
	expectStatus(t, "clear teams", e.do("PATCH", "/api/events/"+id, map[string]any{"hostTeamIds": []string{}}, e.officer()), 400)
	expectStatus(t, "clear subteam", e.do("PATCH", "/api/events/"+id, map[string]any{"hostSubteamId": nil}, e.officer()), 400)

	// An old event with no team: any change is refused until it picks one.
	e.exec(`DELETE FROM event_host_teams WHERE event_id = ?`, id)
	e.exec(`UPDATE events SET host_subteam_id = NULL WHERE id = ?`, id)
	refused := e.do("PATCH", "/api/events/"+id, map[string]any{"location": "Room 2"}, e.officer())
	expectStatus(t, "change without a team", refused, 400)
	if refused.str("error", "message") != teamMissingMsg || refused.str("error", "details", "fieldErrors", "hostTeamIds", 0) != teamRequired {
		t.Fatalf("team missing answer %s", refused.Raw)
	}
	fixed := e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"location": "Room 2", "hostTeamIds": []string{"team-design"}}, e.officer()))
	if ids(fixed, "hostTeams") != "team-design" {
		t.Fatalf("team picked %s", fixed.Raw)
	}
}

// D-53: a Luma ingest makes events with no lead or host team. Changing only the status
// (publish, cancel) goes through; any other change still asks for both.
func TestIngestedEventStatusWithoutHosts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tok := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "hosts ingest", "scopes": []string{"ingest:luma"}}, e.director())).str("plaintext")
	e.mustOK(e.post("/api/ingest/luma", map[string]any{"event": map[string]any{"lumaId": "evt-nohosts", "name": "Spring Gala", "startsAt": "2026-12-05T02:00:00Z"}, "guests": []any{}}, bearer(tok)))
	ev, err := e.db.Read().EventByLumaID(context.Background(), "evt-nohosts")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/events/" + ev.ID
	got := e.mustOK(e.get(path, e.officer()))
	if got.at("event", "host") != nil || ids(got, "hostTeams") != "" {
		t.Fatalf("ingested hosts %s", got.Raw)
	}
	cancelled := e.mustOK(e.do("PATCH", path, map[string]any{"status": "cancelled"}, e.officer()))
	if cancelled.str("event", "status") != "cancelled" {
		t.Fatalf("cancel %s", cancelled.Raw)
	}
	// Any other change, such as an editor save, needs the lead, then a host team.
	save := map[string]any{"status": "published", "name": "Spring Gala", "location": "Hall", "hostOfficerIds": []string{}}
	if r := e.do("PATCH", path, save, e.officer()); r.Status != 400 || r.str("error", "message") != leadMissingMsg {
		t.Fatalf("lead missing answer %d %s", r.Status, r.Raw)
	}
	save["hostUserId"] = "user-ava"
	if r := e.do("PATCH", path, save, e.officer()); r.Status != 400 || r.str("error", "message") != teamMissingMsg {
		t.Fatalf("team missing answer %d %s", r.Status, r.Raw)
	}
	save["hostTeamIds"] = []string{}
	if r := e.do("PATCH", path, save, e.officer()); r.Status != 400 || r.str("error", "details", "fieldErrors", "hostTeamIds", 0) != teamRequired {
		t.Fatalf("empty teams answer %d %s", r.Status, r.Raw)
	}
	save["hostTeamIds"] = []string{"team-events"}
	saved := e.mustOK(e.do("PATCH", path, save, e.officer()))
	if ids(saved, "hostTeams") != "team-events" || saved.str("event", "host", "id") != "user-ava" {
		t.Fatalf("saved %s", saved.Raw)
	}
}

// statusOnly must see every field of eventInput: a field added without updating it would let
// a status-only PATCH carry that change past the lead and host team rules (D-53).
func TestStatusOnlyCoversEveryEventField(t *testing.T) {
	t.Parallel()
	var base eventInput
	base.Status.Set = true
	if !base.statusOnly() {
		t.Fatal("status alone is not status-only")
	}
	typ := reflect.TypeOf(base)
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		if name == "Status" {
			continue
		}
		f := reflect.ValueOf(&base).Elem().Field(i)
		if f.Type() == reflect.TypeOf(eventTexts{}) {
			for j := 0; j < f.NumField(); j++ {
				if !f.Type().Field(j).IsExported() {
					continue // what a text was made from changes nothing by itself
				}
				in := base
				reflect.ValueOf(&in).Elem().Field(i).Field(j).FieldByName("Set").SetBool(true)
				if in.statusOnly() {
					t.Errorf("statusOnly ignores eventInput.%s.%s", name, f.Type().Field(j).Name)
				}
			}
			continue
		}
		// Each way the field can be sent: a validate.Field's Set, or each Set flag of hostInput.
		var flags []string
		switch {
		case f.Kind() == reflect.Struct && f.FieldByName("Set").IsValid():
			flags = []string{"Set"}
		case f.Type() == reflect.TypeOf(hostInput{}):
			for j := 0; j < f.NumField(); j++ {
				if f.Field(j).Kind() == reflect.Bool {
					flags = append(flags, f.Type().Field(j).Name)
				}
			}
		default:
			t.Fatalf("eventInput.%s: unknown field type %s; teach statusOnly and this test about it", name, f.Type())
		}
		for _, flag := range flags {
			in := base
			reflect.ValueOf(&in).Elem().Field(i).FieldByName(flag).SetBool(true)
			if in.statusOnly() {
				t.Errorf("statusOnly ignores eventInput.%s.%s", name, flag)
			}
		}
	}
}

// ids joins the ids of a list under event.
func ids(r reply, key string) string {
	list, _ := r.at("event", key).([]any)
	out := []string{}
	for _, it := range list {
		out = append(out, it.(map[string]any)["id"].(string))
	}
	return strings.Join(out, ",")
}

// Removing a member turns their account off and keeps its name. An event they host says "A former
// officer" in the list, on its page and on the Design board, and saving it keeps them as its host.
func TestAnEventLeavesAFormerHostUnnamed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/events", map[string]any{"name": "Team night", "startsAt": "2026-11-12T02:00:00Z", "status": "published", "designNeed": "needed",
		"hostTeamIds": []string{"team-events"}, "hostUserId": "user-ava", "hostOfficerIds": []string{"user-marcus"}}, e.officer())).str("event", "id")
	e.exec(`UPDATE users SET title = 'Robot lead', avatar_url = 'https://cdn.example/ava.png', school_email = 'ava@uw.example' WHERE id = 'user-ava'`)
	name := e.scalar(`SELECT name FROM users WHERE id = 'user-ava'`).(string)
	check := func(when, want string) {
		t.Helper()
		events, board, page := e.mustOK(e.get("/api/events?when=all&limit=100", e.officer())), e.mustOK(e.get("/api/design-requests", e.officer())), e.mustOK(e.get("/api/events/"+id, e.officer()))
		find := func(r reply, list string) int {
			for i := range r.list(list) {
				if r.str(list, i, "id") == id {
					return i
				}
			}
			t.Fatalf("%s: the event is not in %s: %s", when, list, r.Raw)
			return 0
		}
		i, j := find(events, "items"), find(board, "upcomingEvents")
		for where, got := range map[string]any{
			"list, lead": events.at("items", i, "host"), "list, officer": events.at("items", i, "hostOfficers", 0), "design": board.at("upcomingEvents", j, "host"),
			"page, lead": page.at("event", "host"), "page, host": page.at("event", "hostProfiles", 0),
		} {
			h := got.(map[string]any)
			if h["id"] != "user-ava" || h["name"] != want {
				t.Errorf("%s, %s: %v, want %s", when, where, h, want)
			}
			if (h["avatarUrl"] == nil) != (want == "A former officer") {
				t.Errorf("%s, %s: the picture %v", when, where, h["avatarUrl"])
			}
		}
		if title := page.at("event", "hostProfiles", 0, "title"); (title == nil) != (want == "A former officer") {
			t.Errorf("%s: the title %v", when, title)
		}
		if page.str("event", "hostProfiles", 1, "name") == "A former officer" {
			t.Errorf("%s: the other host is unnamed too", when)
		}
	}
	check("active", name)
	// The account is off and they are still a member: named.
	e.exec(`UPDATE users SET active = 0 WHERE id = 'user-ava'`)
	e.exec(`INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES('m-ava','Ava','Seed','AVA@uw.example','2025-10-01',0,'{}')`)
	check("off, a member", name)
	e.exec(`DELETE FROM members_mirror WHERE person_id = 'm-ava'`)
	check("off, no member", "A former officer")
	// The editor sends the hosts back with every save.
	saved := e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"name": "Team evening", "hostUserId": "user-ava", "hostOfficerIds": []string{"user-ava", "user-marcus"}}, e.officer()))
	if ids(saved, "hostOfficers") != "user-ava,user-marcus" || saved.str("event", "host", "name") != "A former officer" {
		t.Errorf("saved %s", saved.Raw)
	}
	check("after a save", "A former officer")
}

// hostSubteam is the first of hostTeams, also when a change names both and they disagree.
func TestHostTeamFieldsStayTogether(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.mustOK(e.post("/api/events", map[string]any{"name": "Team night", "startsAt": "2026-12-05T02:00:00Z", "hostTeamIds": []string{"team-build", "team-coordination"}}, e.officer())).str("event", "id")
	same := []string{"team-build", "team-coordination"}
	check := func(why string, body map[string]any) {
		t.Helper()
		got := e.mustOK(e.do("PATCH", "/api/events/"+id, body, e.officer()))
		if ids(got, "hostTeams") != "team-build,team-coordination" || got.str("event", "hostSubteam", "id") != "team-build" {
			t.Errorf("%s: %s", why, got.Raw)
		}
	}
	check("another team", map[string]any{"hostTeamIds": same, "hostSubteamId": "team-events"})
	check("no team", map[string]any{"hostTeamIds": same, "hostSubteamId": nil})
	e.exec(`UPDATE events SET host_subteam_id = 'team-events' WHERE id = ?`, id)
	check("an event whose fields disagree already", map[string]any{"hostTeamIds": same})
	if got := e.mustOK(e.do("PATCH", "/api/events/"+id, map[string]any{"hostSubteamId": "team-coordination"}, e.officer())); ids(got, "hostTeams") != "team-coordination,team-build" || got.str("event", "hostSubteam", "id") != "team-coordination" {
		t.Errorf("hostSubteamId alone: %s", got.Raw)
	}
}
