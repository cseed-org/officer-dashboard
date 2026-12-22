package api

import (
	"encoding/json"
	"officerdashboard/internal/store"
	"reflect"
	"strings"
	"testing"
)

func readBuildspace(t *testing.T, e *testEnv) store.Buildspace {
	t.Helper()
	r := e.mustOK(e.get("/api/buildspace-launchpad", e.officer()))
	var b store.Buildspace
	if err := json.Unmarshal(r.Raw, &b); err != nil {
		t.Fatal(err)
	}
	return b
}
func TestBuildspaceMembershipActivityAndValidation(t *testing.T) {
	e := newEnv(t)
	officer := e.officer()
	expectStatus(t, "anonymous", e.get("/api/buildspace-launchpad", anon), 401)
	p := map[string]any{"name": "Test project", "description": "Prototype", "track": "Software", "stage": "Building", "links": []string{"https://example.org"}, "mentorIds": []string{"bs-mentor-maya"}}
	e.mustOK(e.do("PUT", "/api/buildspace-launchpad/projects/test-project", p, officer))
	p["mentorIds"] = []string{"bs-mentor-maya", "bs-mentor-maya"}
	expectStatus(t, "duplicate mentors", e.do("PUT", "/api/buildspace-launchpad/projects/test-project", p, officer), 400)
	p["mentorIds"] = []string{"missing"}
	expectStatus(t, "missing mentor", e.do("PUT", "/api/buildspace-launchpad/projects/test-project", p, officer), 400)
	p["mentorIds"] = []string{}
	p["track"] = "Other"
	expectStatus(t, "track", e.do("PUT", "/api/buildspace-launchpad/projects/test-project", p, officer), 400)
	p["track"] = "Software"
	p["links"] = []string{"javascript:alert(1)"}
	expectStatus(t, "unsafe link", e.do("PUT", "/api/buildspace-launchpad/projects/test-project", p, officer), 400)
	person := map[string]any{"name": "Builder", "projectId": "test-project", "joinedOn": "2026-10-01", "memberId": nil, "discordId": "123456789012345678"}
	e.mustOK(e.do("PUT", "/api/buildspace-launchpad/people/test-person", person, officer))
	person["memberId"] = "missing"
	expectStatus(t, "invalid member", e.do("PUT", "/api/buildspace-launchpad/people/test-person", person, officer), 400)
	memberID := strings.Repeat("b", 71)
	e.member(memberID, "Pax", "Example", "pax@example.org")
	person["memberId"] = memberID
	saved := e.mustOK(e.do("PUT", "/api/buildspace-launchpad/people/test-person", person, officer))
	if got := saved.str("person", "memberId"); got != memberID {
		t.Fatalf("saved memberId = %q, want %q", got, memberID)
	}
	a := map[string]any{"projectId": "test-project", "personId": "test-person", "mentorId": nil, "purchaseId": nil, "kind": "weekly", "date": "2026-10-31", "body": "Prototype works", "status": "on-track"}
	e.mustOK(e.post("/api/buildspace-launchpad/activity", a, officer))
	a["personId"] = "bs-person-01"
	expectStatus(t, "cross-project builder", e.post("/api/buildspace-launchpad/activity", a, officer), 400)
	a["personId"] = nil
	expectStatus(t, "weekly requires person", e.post("/api/buildspace-launchpad/activity", a, officer), 400)
	a["kind"] = "mentor"
	a["mentorId"] = "bs-mentor-jordan"
	expectStatus(t, "unassigned mentor", e.post("/api/buildspace-launchpad/activity", a, officer), 400)
	a["mentorId"] = "bs-mentor-maya"
	e.mustOK(e.post("/api/buildspace-launchpad/activity", a, officer))
	a["kind"] = "purchase"
	a["mentorId"] = nil
	a["purchaseId"] = "req-0005"
	a["status"] = "open"
	e.mustOK(e.post("/api/buildspace-launchpad/activity", a, officer))
	b := readBuildspace(t, e)
	if b.WeekStart != "2026-10-26" || b.Today != "2026-10-31" {
		t.Fatalf("incorrect week %s %s", b.WeekStart, b.Today)
	}
	var linked store.BuildspaceActivity
	for _, v := range b.Activity {
		if v.ProjectID == "test-project" && v.Kind == "purchase" {
			linked = v
		}
	}
	if linked.PurchaseStatus == nil || *linked.PurchaseStatus != "submitted" {
		t.Fatal("finance status not joined")
	}
	if linked.PurchaseNeededBy == nil || *linked.PurchaseNeededBy != "2026-11-12" {
		t.Fatal("finance deadline not joined")
	}
	expectStatus(t, "finance owns linked status", e.post("/api/buildspace-launchpad/activity/"+linked.ID+"/resolve", nil, officer), 400)
	a["kind"] = "request"
	a["purchaseId"] = nil
	e.mustOK(e.post("/api/buildspace-launchpad/activity", a, officer))
	for _, v := range readBuildspace(t, e).Activity {
		if v.ProjectID == "test-project" && v.Kind == "request" {
			e.mustOK(e.post("/api/buildspace-launchpad/activity/"+v.ID+"/resolve", nil, officer))
			// A second officer resolving the same request is refused, not audited again.
			expectStatus(t, "already resolved", e.post("/api/buildspace-launchpad/activity/"+v.ID+"/resolve", nil, e.as("user-marcus")), 409)
		}
	}
	// Requests stored before the status was checked against the kind.
	e.exec(`UPDATE buildspace_launchpad_activity SET status='needs-help' WHERE project_id='test-project' AND kind='request'`)
	for _, v := range readBuildspace(t, e).Activity {
		if v.ProjectID == "test-project" && v.Kind == "request" && v.Status == "needs-help" {
			expectStatus(t, "not open", e.post("/api/buildspace-launchpad/activity/"+v.ID+"/resolve", nil, officer), 409)
		}
	}
	// A contact retyped away from mentor keeps the project it already mentors but can't be newly assigned.
	e.mustOK(e.do("PATCH", "/api/contacts/bs-mentor-maya", map[string]any{"type": "speaker"}, officer))
	p["links"] = []string{"https://example.org"}
	p["mentorIds"] = []string{"bs-mentor-maya"}
	e.mustOK(e.do("PUT", "/api/buildspace-launchpad/projects/test-project", p, officer))
	p2 := with(p, "name", "Other project")
	expectStatus(t, "speaker as new mentor", e.do("PUT", "/api/buildspace-launchpad/projects/other-project", p2, officer), 400)
	person["projectId"] = "bs-moss"
	expectStatus(t, "history protected", e.do("PUT", "/api/buildspace-launchpad/people/test-person", person, officer), 409)
}

// 05-finance-021: a draft the caller can't open links to an activity no more than a missing request does.
func TestActivityLinksOnlyPurchasesTheCallerCanOpen(t *testing.T) {
	e := newEnv(t)
	draft := e.mustOK(e.post("/api/requests", purchase, e.officer())).str("request", "id")
	project := e.scalar(`SELECT project_id FROM buildspace_launchpad_people WHERE id = 'bs-person-01'`)
	link := func(who actor, id string) reply {
		return e.post("/api/buildspace-launchpad/activity", map[string]any{"projectId": project, "kind": "purchase", "date": "2026-10-31", "body": "Parts", "status": "open", "purchaseId": id}, who)
	}
	other := e.as("user-ava")
	hidden, missing := link(other, draft), link(other, "nope")
	if missing.Status != 400 || hidden.Status != 400 || string(hidden.Raw) != string(missing.Raw) {
		t.Errorf("a draft: %d %s, want the 400 of a missing request: %d %s", hidden.Status, hidden.Raw, missing.Status, missing.Raw)
	}
	expectStatus(t, "the requester links their draft", link(e.officer(), draft), 200)
	expectStatus(t, "an approver links a draft", link(e.director(), draft), 200)
	// A token links nothing: its purchaseId is dropped, whatever it names.
	bot := bearer(e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "bot", "scopes": []string{"ingest:buildspace"}}, e.director())).str("plaintext"))
	for _, id := range []string{draft, "nope"} {
		e.mustOK(e.post("/api/ingest/buildspace-launchpad", map[string]any{"discordId": "100000000000000001", "externalId": "m-" + id, "kind": "weekly", "date": "2026-10-31", "body": "x", "status": "on-track", "purchaseId": id}, bot))
	}
	if n := e.scalar(`SELECT count(*) FROM buildspace_launchpad_activity WHERE purchase_id = ?`, draft); n != int64(2) {
		t.Errorf("%v activities link the draft, want the requester's and the approver's", n)
	}
	e.mustOK(e.post("/api/requests/"+draft+"/submit", nil, e.officer()))
	expectStatus(t, "another officer links a submitted request", link(other, draft), 200)
}
func TestBuildspaceDiscordScopedReplayAndIdentity(t *testing.T) {
	e := newEnv(t)
	issued := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Buildspace + Launchpad bot", "scopes": []string{"ingest:buildspace"}, "expiresInDays": 30}, e.director()))
	token := issued.at("plaintext").(string)
	actor := bearer(token)
	payload := map[string]any{"discordId": "100000000000000001", "externalId": "message-1", "kind": "weekly", "date": "2026-10-31", "body": "Got feedback", "status": "needs-help"}
	expectStatus(t, "session not sufficient", e.post("/api/ingest/buildspace-launchpad", payload, e.officer()), 401)
	e.mustOK(e.post("/api/ingest/buildspace-launchpad", payload, actor))
	e.mustOK(e.post("/api/ingest/buildspace-launchpad", payload, actor))
	n := 0
	for _, a := range readBuildspace(t, e).Activity {
		if a.ExternalID != nil && *a.ExternalID == "message-1" {
			n++
			if a.PersonID == nil || *a.PersonID != "bs-person-01" {
				t.Fatal("wrong identity")
			}
		}
	}
	if n != 1 {
		t.Fatalf("retry duplicated update: %d", n)
	}
	payload["body"] = "Conflicting update"
	expectStatus(t, "replay conflict", e.post("/api/ingest/buildspace-launchpad", payload, actor), 409)
	payload["externalId"] = "message-2"
	payload["discordId"] = "999999999999999999"
	payload["personId"] = "bs-person-01"
	expectStatus(t, "cannot spoof builder", e.post("/api/ingest/buildspace-launchpad", payload, actor), 400)
	payload["discordId"] = "100000000000000001"
	payload["kind"] = "mentor"
	expectStatus(t, "bot weekly only", e.post("/api/ingest/buildspace-launchpad", payload, actor), 400)
	payload["kind"] = "weekly"
	wrong := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Luma token", "scopes": []string{"ingest:luma"}}, e.director()))
	expectStatus(t, "wrong scope", e.post("/api/ingest/buildspace-launchpad", payload, bearer(wrong.at("plaintext").(string))), 403)
	e.mustOK(e.do("DELETE", "/api/admin/tokens/"+issued.at("token", "id").(string), nil, e.director()))
	expectStatus(t, "revoked", e.post("/api/ingest/buildspace-launchpad", payload, actor), 401)
}

func TestBuildspaceLegacyAPIAlias(t *testing.T) {
	e := newEnv(t)
	testBuildspaceLegacyWrites(t, e)
	expectStatus(t, "legacy anonymous", e.get("/api/buildspace", anon), 401)
	legacy := e.mustOK(e.get("/api/buildspace", e.officer()))
	canonical := e.mustOK(e.get("/api/buildspace-launchpad", e.officer()))
	if string(legacy.Raw) != string(canonical.Raw) {
		t.Fatal("legacy and canonical responses differ")
	}
}

func testBuildspaceLegacyWrites(t *testing.T, e *testEnv) {
	issued := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Legacy bot", "scopes": []string{"ingest:buildspace"}, "expiresInDays": 30}, e.director()))
	payload := map[string]any{"discordId": "100000000000000001", "externalId": "legacy-message", "kind": "weekly", "date": "2026-10-31", "body": "Legacy progress", "status": "on-track"}
	expectStatus(t, "legacy ingest rejects session", e.post("/api/ingest/buildspace", payload, e.officer()), 401)
	actor := bearer(issued.at("plaintext").(string))
	e.mustOK(e.post("/api/ingest/buildspace", payload, actor))
	e.mustOK(e.post("/api/ingest/buildspace-launchpad", payload, actor))
	count := 0
	for _, a := range readBuildspace(t, e).Activity {
		if a.ExternalID != nil && *a.ExternalID == "legacy-message" {
			count++
			if a.Body != "Legacy progress" {
				t.Fatal("legacy ingest body changed")
			}
		}
	}
	if count != 1 {
		t.Fatalf("legacy replay created %d entries", count)
	}
	expectStatus(t, "legacy schedule enforces leadership", e.do("PUT", "/api/buildspace/schedule", map[string]any{"dueWeekday": 3, "dueTime": nil}, e.officer()), 403)
}

// A returning builder's old record in an archived cohort gives up its Discord ID when an
// officer adds them again; a builder in an active cohort keeps theirs.
func TestBuildspaceOfficerReusesDiscordFromArchivedCohort(t *testing.T) {
	e := newEnv(t)
	officer := e.officer()
	const discord = "300000000000000006"
	e.exec(`UPDATE buildspace_launchpad_people SET discord_id=? WHERE id='bs-person-13'`, discord)
	p := map[string]any{"name": "Rowan Diaz", "projectId": "bs-moss", "joinedOn": "2026-10-31", "discordId": discord}
	e.mustOK(e.do("PUT", "/api/buildspace-launchpad/people/rowan-again", p, officer))
	if e.scalar(`SELECT discord_id FROM buildspace_launchpad_people WHERE id='bs-person-13'`) != nil || e.scalar(`SELECT discord_id FROM buildspace_launchpad_people WHERE id='rowan-again'`) != discord {
		t.Fatal("the Discord ID did not move to the new record")
	}
	if e.scalar(`SELECT count(*) FROM audit_log WHERE action='buildspace_launchpad.person.saved' AND entity_id='bs-person-13' AND before_json LIKE '%'||?||'%' AND after_json NOT LIKE '%'||?||'%'`, discord, discord).(int64) != 1 {
		t.Fatal("release not audited on the old record")
	}
	expectStatus(t, "held in an active cohort", e.do("PUT", "/api/buildspace-launchpad/people/rowan-third", p, officer), 409)
}

func TestBuildspaceRenameReachesPortalAccount(t *testing.T) {
	e := newEnv(t)
	e.mustOK(e.do("PUT", "/api/buildspace-launchpad/people/bs-person-01", map[string]any{"name": "Alex Rivera", "projectId": "bs-moss", "joinedOn": "2026-10-05", "discordId": "100000000000000001"}, e.officer()))
	if me := e.mustOK(e.get("/api/portal/me", e.portalLogin("lp-account-alex"))); me.str("account", "name") != "Alex Rivera" {
		t.Fatalf("portal header %s", me.Raw)
	}
	for _, v := range e.mustOK(e.get("/api/buildspace-launchpad", e.officer())).list("accounts") {
		if a := v.(map[string]any); a["id"] == "lp-account-alex" && a["name"] != "Alex Rivera" {
			t.Fatalf("Invites table %v", a["name"])
		}
	}
}

func TestBuildspaceActivityKindAndStatusMatch(t *testing.T) {
	e := newEnv(t)
	officer := e.officer()
	portal := e.portalLogin("lp-account-alex")
	issued := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Bot", "scopes": []string{"ingest:buildspace"}, "expiresInDays": 30}, e.director()))
	bot := bearer(issued.str("plaintext"))
	entry := map[string]any{"projectId": "bs-moss", "personId": "bs-person-01", "mentorId": "bs-mentor-maya", "date": "2026-10-31", "body": "Entry"}
	own := map[string]any{"date": "2026-10-31", "body": "Entry"}
	allowed := map[string]string{"request": "open resolved", "purchase": "open resolved", "weekly": "on-track needs-help resolved", "mentor": "on-track needs-help resolved", "absence": "on-track needs-help resolved"}
	for kind, statuses := range allowed {
		for _, status := range []string{"open", "resolved", "on-track", "needs-help"} {
			want := 400
			if strings.Contains(statuses, status) {
				want = 200
			}
			expectStatus(t, "officer "+kind+" "+status, e.post("/api/buildspace-launchpad/activity", with(entry, "kind", kind, "status", status), officer), want)
			if kind == "purchase" || kind == "mentor" || status == "resolved" {
				continue
			}
			expectStatus(t, "portal "+kind+" "+status, e.post("/api/portal/builder/activity", with(own, "kind", kind, "status", status), portal), want)
		}
	}
	checkIn := map[string]any{"discordId": "100000000000000001", "externalId": "pair", "kind": "weekly", "date": "2026-10-31", "body": "Entry", "status": "open"}
	expectStatus(t, "ingest weekly open", e.post("/api/ingest/buildspace-launchpad", checkIn, bot), 400)
	// The bot may still retry a check-in that was stored before the pair was checked.
	e.exec(`INSERT INTO buildspace_launchpad_activity(id,project_id,person_id,kind,date,body,status,source,external_id,created_at) VALUES('old-pair','bs-moss','bs-person-01','weekly','2026-10-31','Entry','open','discord','old-pair',1)`)
	expectStatus(t, "retry of an old entry", e.post("/api/ingest/buildspace-launchpad", with(checkIn, "externalId", "old-pair"), bot), 200)
}

// Register writes must not read the activity history: a row that cannot be read stands in for it.
func TestBuildspaceWritesDoNotReadTheHistory(t *testing.T) {
	e := newEnv(t)
	officer, director := e.officer(), e.director()
	issued := e.mustOK(e.post("/api/admin/tokens", map[string]any{"name": "Bot", "scopes": []string{"ingest:buildspace"}, "expiresInDays": 30}, director))
	e.exec(`INSERT INTO buildspace_launchpad_activity(id,project_id,person_id,kind,date,body,status,source,created_at) SELECT 'unreadable',project_id,id,'absence','2026-01-01','x','resolved','manual','x' FROM buildspace_launchpad_people WHERE id='bs-person-13'`)
	const root = "/api/buildspace-launchpad"
	project := map[string]any{"name": "Empty", "description": "", "track": "Software", "stage": "Building", "links": []string{}, "mentorIds": []string{}}
	person := map[string]any{"name": "Alex Kim", "projectId": "bs-moss", "joinedOn": "2026-10-05", "discordId": "100000000000000001"}
	entry := map[string]any{"projectId": "bs-moss", "personId": "bs-person-01", "kind": "weekly", "date": "2026-10-30", "body": "Entry", "status": "on-track"}
	checkIn := map[string]any{"discordId": "100000000000000001", "externalId": "m-1", "kind": "weekly", "date": "2026-10-31", "body": "Entry", "status": "on-track"}
	expectStatus(t, "project", e.do("PUT", root+"/projects/empty", project, officer), 200)
	expectStatus(t, "activity", e.post(root+"/activity", entry, officer), 200)
	expectStatus(t, "ingest", e.post("/api/ingest/buildspace-launchpad", checkIn, bearer(issued.str("plaintext"))), 200)
	expectStatus(t, "resolve", e.post(root+"/activity/bs-a2/resolve", nil, officer), 200)
	expectStatus(t, "resolve a missing entry", e.post(root+"/activity/missing/resolve", nil, officer), 404)
	expectStatus(t, "builder", e.do("PUT", root+"/people/new-builder", with(person, "projectId", "empty", "discordId", nil), officer), 200)
	expectStatus(t, "mentor invite", e.post(root+"/mentors/bs-mentor-jordan/invite", map[string]any{"method": "link"}, director), 200)
	expectStatus(t, "auto-assign preview", e.post(root+"/cohorts/cohort-fall-2026/auto-assign/preview", nil, director), 200)
	expectStatus(t, "archive", e.post(root+"/people/new-builder/archive", nil, officer), 200)
	expectStatus(t, "restore", e.post(root+"/people/new-builder/restore", nil, officer), 200)
	expectStatus(t, "delete a builder with history", e.do("DELETE", root+"/people/bs-person-01", nil, director), 409)
	expectStatus(t, "delete a builder", e.do("DELETE", root+"/people/new-builder", nil, director), 200)
	expectStatus(t, "delete a project", e.do("DELETE", root+"/projects/empty", nil, director), 200)

	// The answers stay those of the register.
	saved := e.mustOK(e.do("PUT", root+"/people/bs-person-01", person, officer))
	settings := e.mustOK(e.do("PUT", root+"/mentors/bs-mentor-jordan/settings", map[string]any{"available": false, "maxProjects": 4}, director))
	register := e.mustOK(e.get(root, officer))
	for list, got := range map[string]any{"people": saved.at("person"), "mentors": settings.at("mentor")} {
		row, _ := got.(map[string]any)
		for _, v := range register.list(list) {
			if v := v.(map[string]any); v["id"] == row["id"] && reflect.DeepEqual(v, row) {
				got = nil
			}
		}
		if got != nil {
			t.Errorf("%s: %v differs from the register", list, got)
		}
	}
}

// The register says beforehand which deletes the server refuses, archived builders and old entries included.
func TestBuildspaceRegisterKnowsWhatCanBeDeleted(t *testing.T) {
	e := newEnv(t)
	officer, director := e.officer(), e.director()
	const root = "/api/buildspace-launchpad"
	for _, id := range []string{"hidden", "empty"} {
		e.mustOK(e.do("PUT", root+"/projects/"+id, map[string]any{"name": id, "description": "", "track": "Software", "stage": "Building", "links": []string{}, "mentorIds": []string{}}, officer))
	}
	for id, project := range map[string]string{"archived": "hidden", "quiet": "bs-moss", "early": "bs-moss"} {
		e.mustOK(e.do("PUT", root+"/people/"+id, map[string]any{"name": id, "projectId": project, "joinedOn": "2026-01-01"}, officer))
	}
	e.mustOK(e.post(root+"/people/archived/archive", nil, officer))
	e.exec(`INSERT INTO buildspace_launchpad_activity(id,project_id,person_id,kind,date,body,status,source,created_at) VALUES('old','bs-moss','early','weekly','2026-01-05','x','on-track','manual',1),('wide','bs-moss',NULL,'absence','2026-01-05','x','on-track','manual',1)`)
	b := readBuildspace(t, e)
	if b.Project("hidden").BuilderCount != 1 || b.Project("empty").BuilderCount != 0 || !b.Person("early").HasActivity || b.Person("quiet").HasActivity {
		t.Fatalf("hidden %+v, empty %+v, early %+v, quiet %+v", b.Project("hidden"), b.Project("empty"), b.Person("early"), b.Person("quiet"))
	}
	status := func(refused bool) int {
		if refused {
			return 409
		}
		return 200
	}
	for _, p := range b.Projects {
		expectStatus(t, "project "+p.ID, e.do("DELETE", root+"/projects/"+p.ID, nil, director), status(p.BuilderCount > 0 || p.LastActivityDate != nil))
	}
	for _, p := range b.People {
		expectStatus(t, "builder "+p.ID, e.do("DELETE", root+"/people/"+p.ID, nil, director), status(p.HasActivity))
	}
}

// 08-programs-032: only a wrong mentor is a 400; a database error stays a 500.
func TestBuildspaceProjectSaveKeepsDatabaseErrors(t *testing.T) {
	e := newEnv(t)
	project := map[string]any{"name": "New", "description": "", "track": "Software", "stage": "Building", "links": []string{}, "mentorIds": []string{"bs-mentor-maya"}}
	save := func() reply { return e.do("PUT", "/api/buildspace-launchpad/projects/new", project, e.officer()) }
	e.exec(`INSERT INTO contact_outreach(id,contact_id,officer_id,date,channel,outcome,created_at) VALUES('unreadable','bs-mentor-maya','user-priya','2026-10-01','email','interested','x')`)
	expectStatus(t, "mentor with unreadable outreach", save(), 200)
	e.exec(`UPDATE contacts SET topics='[1]' WHERE id='bs-mentor-maya'`)
	expectStatus(t, "unreadable mentor", save(), 500)
}
