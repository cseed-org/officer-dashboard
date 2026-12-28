package api

import (
	"slices"
	"strings"
	"testing"
)

const formerPath = "/api/meeting-notes/former"

func checkFormerReply(t *testing.T, label string, r reply, status int) {
	t.Helper()
	expectStatus(t, label, r, status)
	for _, marker := range []string{"quokka", "user-ava", "marked attendee", hackathonEvent, "marked event", "marked task"} {
		if strings.Contains(strings.ToLower(string(r.Raw)), marker) {
			t.Errorf("%s revealed %q: %s", label, marker, r.Raw)
		}
	}
}

func TestFormerMeetingAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	t.Cleanup(e.srv.WaitBackground)
	owner, writer := e.owner(), e.officer()
	e.exec("UPDATE users SET name='Marked attendee' WHERE id='user-ava'")
	e.exec("UPDATE events SET name='Marked event' WHERE id=?", hackathonEvent)
	e.exec("INSERT INTO subteams(id, name) VALUES('team-admin-test','Test admin')")
	e.exec("INSERT INTO officer_subteams(user_id, subteam_id) VALUES('user-director','team-admin-test')")
	e.exec("INSERT INTO team_permissions(subteam_id, permission) VALUES('team-admin-test','admin')")
	draft := e.draft("items", []any{meetingItem("task", "Marked task", hackathonEvent)})
	private := e.draft()
	e.mustOK(e.step(private, "private", writer))
	_, token := e.dobbyToken(dobbyScopes...)
	_, other := e.dobbyToken("agent:jobs")
	_, grant := connectAgent(t, e, "user-leadership", "Owner agent")
	e.exec("UPDATE users SET active=0 WHERE id='user-priya'")
	for _, tc := range []struct {
		label  string
		who    actor
		status int
	}{
		{"admin", e.director(), 403}, {"officer", e.as("user-marcus"), 403},
		{"former", writer, 401}, {"agent", bearer(grant.str("access_token")), 401},
		{"Dobby", dobby(token, discordOwner, ""), 401}, {"service", bearer(other), 401},
		{"builder", e.portalLogin("lp-account-alex"), 401}, {"mentor", e.portalLogin("lp-account-maya"), 401}, {"anonymous", anon, 401},
	} {
		checkFormerReply(t, tc.label, e.get(formerPath, tc.who), tc.status)
		for _, id := range []string{draft, private} {
			checkFormerReply(t, tc.label, e.do("DELETE", formerPath+"/"+id, nil, tc.who), tc.status)
		}
	}
	listed := e.get(formerPath, owner)
	checkFormerReply(t, "owner", listed, 200)
	if len(listed.list("items")) != 2 {
		t.Fatalf("list: %s", listed.Raw)
	}
	for i := range listed.list("items") {
		id := listed.str("items", i, "id")
		if len(listed.at("items", i).(map[string]any)) != 4 || listed.str("items", i, "date") != "2026-10-30" || listed.str("items", i, "recorder") == "" || listed.str("items", i, "status") != map[string]string{draft: "draft", private: "private"}[id] {
			t.Fatalf("list: %s", listed.Raw)
		}
	}
	attendee := e.as("user-ava")
	if e.mustOK(e.get("/api/meeting-notes/"+private, attendee)).at("meeting", "readOnly") != true {
		t.Error("private notes still editable")
	}
	expectStatus(t, "attendee", e.resave(private, attendee), 403)
	for _, id := range []string{draft, private} {
		path := "/api/meeting-notes/" + id
		checkFormerReply(t, "owner read", e.get(path, owner), 404)
		checkFormerReply(t, "owner save", e.do("PUT", path, meetingBody("version", 1), owner), 404)
		meetingAccess{env: e, id: id}.recorderOnly(t, "owner", owner, 404)
		checkFormerReply(t, "delete", e.do("DELETE", formerPath+"/"+id, nil, owner), 200)
		checkFormerReply(t, "again", e.do("DELETE", formerPath+"/"+id, nil, owner), 404)
		if n := e.scalar(`SELECT count(*) FROM audit_log WHERE entity_id=? AND action='meeting_note.deleted' AND actor_user_id='user-leadership' AND created_at>0 AND json_extract(before_json,'$.recorderId')='user-priya' AND before_json NOT LIKE '%quokka%' AND after_json IS NULL`, id); n != int64(1) {
			t.Errorf("audit for %s: %v", id, n)
		}
	}
}

func TestFormerMeetingDeleteRechecksAtCommit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, change string
		status       int
	}{
		{"demoted owner", "UPDATE users SET is_owner=0 WHERE id='user-leadership'", 403},
		{"inactive owner", "UPDATE users SET active=0, is_owner=0 WHERE id='user-leadership'", 403},
		{"returning writer", "UPDATE users SET active=1 WHERE id='user-priya'", 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			owner, id := e.owner(), e.draft()
			e.mustOK(e.post("/api/admin/owners/user-ava", nil, owner))
			e.exec("UPDATE users SET active=0 WHERE id='user-priya'")
			r := changedAtCommit(t, e, tc.change, func() reply {
				return e.do("DELETE", formerPath+"/"+id, nil, owner)
			})
			checkFormerReply(t, tc.name, r, tc.status)
			if e.scalar("SELECT count(*) FROM meeting_notes WHERE id=?", id) != int64(1) ||
				e.scalar("SELECT count(*) FROM audit_log WHERE entity_id=?", id) != int64(0) {
				t.Fatal("refused delete changed the draft or its audit trail")
			}
		})
	}
}

func TestFormerMeetingReturnsAndConcurrentDelete(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.owner()
	id := e.draft()
	path := formerPath + "/" + id
	for _, active := range []int{1, 0, 1, 0} {
		e.exec("UPDATE users SET active=? WHERE id='user-priya'", active)
		if n := len(e.mustOK(e.get(formerPath, owner)).list("items")); n != 1-active {
			t.Fatalf("active %d: %d notes", active, n)
		}
		if active == 1 {
			checkFormerReply(t, "active", e.do("DELETE", path, nil, owner), 404)
		}
	}
	e.mustOK(e.post("/api/admin/owners/user-ava", nil, owner))
	results := make(chan int, 2)
	for _, who := range []actor{owner, e.as("user-ava")} {
		go func() { results <- e.do("DELETE", path, nil, who).Status }()
	}
	got := []int{<-results, <-results}
	slices.Sort(got)
	if !slices.Equal(got, []int{200, 404}) || e.scalar("SELECT count(*) FROM audit_log WHERE entity_id=?", id) != int64(1) {
		t.Fatalf("two owners: %v", got)
	}
}

func TestFormerMeetingEventCleanup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	t.Cleanup(e.srv.WaitBackground)
	owner, writer := e.owner(), e.officer()
	for _, private := range []bool{false, true} {
		e.exec("UPDATE users SET active=1 WHERE id='user-priya'")
		e.exec("UPDATE events SET description='Original' WHERE id IN (?,?)", hackathonEvent, kickoffEvent)
		id := e.draft("items", []any{meetingItem("decision", secretText, hackathonEvent, kickoffEvent)})
		e.mustOK(e.step(id, "share", writer))
		e.exec("UPDATE events SET description=replace(description,?, 'Hand edit') WHERE id IN (?,?)", secretText, hackathonEvent, kickoffEvent)
		if private {
			e.mustOK(e.step(id, "private", writer, "edited", "keep"))
		}
		e.exec("UPDATE events SET description='Link removed' WHERE id=?", hackathonEvent)
		e.exec("UPDATE users SET active=0 WHERE id='user-priya'")
		r := e.mustOK(e.do("DELETE", formerPath+"/"+id, nil, owner))
		if r.at("missing") != true || strings.Contains(string(r.Raw), "Hand edit") || strings.Contains(string(r.Raw), secretTitle) {
			t.Fatalf("notice: %s", r.Raw)
		}
		if private {
			checkFormerReply(t, "private", r, 200)
			if len(r.list("events")) != 0 {
				t.Errorf("private event: %s", r.Raw)
			}
		} else if r.str("events", 0, "id") != hackathonEvent || len(r.list("events")) != 1 {
			t.Errorf("missing event: %s", r.Raw)
		}
		if e.eventNotes(hackathonEvent) != "Link removed" || e.eventNotes(kickoffEvent) != "Original" {
			t.Error("event parts not handled")
		}
	}
}
