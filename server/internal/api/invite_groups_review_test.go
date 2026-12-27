package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"officerdashboard/internal/accesssync"
)

// inviter makes Priya someone who may invite and give the Events team, but not approve sign-in changes.
func (g *groupEnv) inviter() actor {
	g.t.Helper()
	g.exec(`INSERT INTO subteams(id,name) VALUES('team-inviters','Inviters')`)
	g.grant("team-inviters", "invite_officers")
	g.exec(`INSERT INTO officer_subteams(user_id,subteam_id) VALUES('user-priya','team-inviters')`)
	who := g.via("user-priya")
	g.mustOK(g.get("/api/invite-groups", who)) // records the email Priya signs in with
	g.pass()
	return who
}

func (g *groupEnv) approvals() int64 {
	g.t.Helper()
	return g.scalar(`SELECT count(*) FROM audit_log WHERE action='access.approved' AND json_extract(after_json,'$.inviteGroupId') IS NOT NULL`).(int64)
}

// wantInGroup checks how many emails the Access group has after a pass.
func (g *groupEnv) wantInGroup(label string, want int) {
	g.t.Helper()
	g.pass()
	if n := len(g.fake.Emails()); n != want {
		g.t.Fatalf("%s: %d emails in the Access group, want %d", label, n, want)
	}
}

// Someone who may approve sign-in changes approves the emails of their own request, never those
// that already wait in the same group.
func TestInviteGroupApprovesOnlyThisRequest(t *testing.T) {
	t.Parallel()
	g := newGroupSyncEnv(t)
	who := g.inviter()
	r := g.mustOK(g.post("/api/invite-groups", groupBody(several("Held", 11)), who))
	if r.str("access") != "held" {
		t.Fatalf("setup: %s", r.Raw)
	}
	path := "/api/invite-groups/" + r.str("group", "id")
	personID := r.str("group", "people", 0, "id")
	g.wantInGroup("setup", 2)

	add := g.mustOK(g.post(path+"/people", map[string]any{"people": []map[string]any{person("One", "one@example.edu")}}, g.boss()))
	if add.str("access") != "held" {
		t.Errorf("adding one to a waiting group: access %q, want held", add.str("access"))
	}
	g.wantInGroup("after adding one", 2)

	fix := g.mustOK(g.do("PATCH", path+"/people/"+personID, map[string]any{"email": "fixed@example.edu"}, g.boss()))
	if fix.str("access") != "held" {
		t.Errorf("fixing one in a waiting group: access %q, want held", fix.str("access"))
	}
	g.wantInGroup("after fixing one", 2)
	if n := g.approvals(); n != 0 {
		t.Errorf("%d approvals, want none", n)
	}
	// Read and approved by hand, they all go in. Then one more is only this request's.
	g.approve()
	g.wantInGroup("approved by hand", 14)
	add = g.mustOK(g.post(path+"/people", map[string]any{"people": several("Own", 11)}, g.boss()))
	if add.str("access") != "approved" || g.approvals() != 1 {
		t.Errorf("only this request's: %s, %d approvals", add.str("access"), g.approvals())
	}
	g.wantInGroup("their own eleven", 25)
}

// More than ten new people wait when nobody approved them, also when they come in several batches,
// groups and hours. Single invites go on as before.
func TestInviteGroupAdditionsAreCountedOverTwentyFourHours(t *testing.T) {
	t.Parallel()
	g := newGroupSyncEnv(t)
	who := g.inviter() // 2 emails in the group
	first := g.mustOK(g.post("/api/invite-groups", groupBody(several("First", 6)), who))
	g.wantInGroup("six", 8)
	g.clock = g.clock.Add(time.Hour)
	who = through(g.as("user-priya"), g.personNow("user-priya@access.example"))

	path := "/api/invite-groups/" + first.str("group", "id") + "/people"
	r := g.mustOK(g.post(path, map[string]any{"people": several("Second", 4)}, who))
	if r.str("access") != "adding" {
		t.Errorf("ten in all: access %q, want adding", r.str("access"))
	}
	g.wantInGroup("ten in all", 12)

	// Another group, another inviter: the eleventh waits.
	r = g.mustOK(g.post("/api/invite-groups", groupBody(several("Third", 3)), who))
	if r.str("access") != "held" {
		t.Errorf("past ten: %s", r.Raw)
	}
	g.wantInGroup("past ten", 12)
	if list := g.mustOK(g.get("/api/invite-groups", who)); !strings.Contains(string(list.Raw), `"state":"held"`) {
		t.Errorf("no row says it waits: %s", list.Raw)
	}

	// An officer invited on their own still gets in while the group waits.
	g.mustOK(g.post("/api/invites", map[string]any{"name": "Sam", "discordId": newDiscord1, "subteamIds": []string{"team-events"}, "schoolEmail": "sam@example.edu"}, who))
	g.wantInGroup("a single invite", 13)
	// So does a removal.
	g.mustOK(g.do("DELETE", "/api/invite-groups/"+first.str("group", "id")+"/people/"+first.str("group", "people", 0, "id"), nil, who))
	g.wantInGroup("a removal", 12)

	// Approved ones don't count for the next: three approved, and still ten that nobody approved.
	fp := g.mustOK(g.get("/api/admin/access-sync", g.ownerNow())).str("held", "fingerprint")
	g.mustOK(g.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": fp}, g.ownerNow()))
	g.wantInGroup("approved", 15)
	if n := g.scalar(`SELECT count(*) FROM audit_log WHERE action='access.added' AND json_extract(after_json,'$.groupId') IS NOT NULL AND json_extract(after_json,'$.approved')=1`); n != int64(3) {
		t.Errorf("%v additions are recorded as approved, want 3", n)
	}

	// Once the ten are a day old, the next go through on their own.
	g.clock = g.clock.Add(25 * time.Hour)
	who = through(g.as("user-priya"), g.personNow("user-priya@access.example"))
	r = g.mustOK(g.post("/api/invite-groups", groupBody(several("Later", 10)), who))
	if r.str("access") != "adding" {
		t.Errorf("a day later: access %q, want adding", r.str("access"))
	}
	g.wantInGroup("a day later", 25)
}

// An approver whose batch passes the limit only with earlier ones approves their own batch.
func TestInviteGroupApproverPassesTheDailyLimit(t *testing.T) {
	t.Parallel()
	g := newGroupSyncEnv(t)
	who := g.inviter()
	g.mustOK(g.post("/api/invite-groups", groupBody(several("First", 10)), who))
	g.wantInGroup("ten", 12)
	r := g.mustOK(g.post("/api/invite-groups", groupBody(several("Own", 2)), g.boss()))
	if r.str("access") != "approved" {
		t.Errorf("access %q, want approved", r.str("access"))
	}
	g.wantInGroup("two more", 14)
}

// Near Cloudflare's rule limit the people of a group stay out, and what waits next to them can still
// be approved without letting them in.
func TestInviteGroupNearTheRuleLimit(t *testing.T) {
	t.Parallel()
	g := newGroupSyncEnv(t)
	for i := range accesssync.MaxRules - 13 {
		g.fake.HandAdd(fmt.Sprintf(`{"ip":{"ip":"10.0.%d.%d/32"}}`, i/250, i%250))
	}
	g.pass()
	r := g.mustOK(g.post("/api/invite-groups", groupBody(several("Late", 20)), g.boss()))
	if r.str("access") != "held" || g.approvals() != 0 {
		t.Fatalf("access %q, %d approvals", r.str("access"), g.approvals())
	}
	g.pass()
	st := g.mustOK(g.get("/api/admin/access-sync", g.boss()))
	if st.at("held", "approvable") != false { // it would let nobody in
		t.Fatalf("the held plan: %s", st.Raw)
	}
	res := g.post("/api/admin/access-sync/approve", map[string]any{"fingerprint": st.str("held", "fingerprint")}, g.boss())
	expectStatus(t, "approving only the group", res, 409)
	for i := range 11 {
		g.mustOK(g.post("/api/invites", map[string]any{"name": "Single", "discordId": fmt.Sprintf("2000000000000001%02d", i), "subteamIds": []string{"team-events"}, "schoolEmail": fmt.Sprintf("single%d@example.edu", i)}, g.boss()))
	}
	g.pass()
	g.approve()
	got := strings.Join(g.fake.Emails(), " ")
	if !strings.Contains(got, "single10@") || strings.Contains(got, "late") {
		t.Errorf("after approving next to a group that doesn't fit: %s", got)
	}
}

// Lowering turns two letters that aren't ASCII into ASCII ones, so such an email is refused as it came.
func TestInviteGroupRefusesAnEmailThatIsNotASCII(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	_, token := g.invite(person("Kim", "kim@example.edu"))
	for label, email := range map[string]string{"Kelvin sign": "\u212Aim@example.edu", "dotted capital I": "K\u0130m@example.edu", "wide space": "kim@example.edu\u3000"} {
		wantRedirect(t, label, g.join(token, newDiscord1, email), "/join?error=unavailable")
		r := g.mustOK(g.get("/api/join?token="+token, actor{headers: map[string]string{"Cf-Access-Jwt-Assertion": g.signer.person(email)}}))
		if r.at("valid") != false {
			t.Errorf("%s: the link says it works: %s", label, r.Raw)
		}
	}
	wantRedirect(t, "ASCII in capitals", g.join(token, newDiscord1, " KIM@Example.EDU "), "/onboarding")
}

// An officer known only by the old contact email, and a member marked as a former officer, are skipped.
func TestInviteGroupSkipsTheOldContactEmailAndMarkedMembers(t *testing.T) {
	t.Parallel()
	g := newGroupEnv(t)
	g.exec(`UPDATE users SET email=' Ava.Old@Example.edu ', school_email=NULL, personal_email=NULL WHERE id='user-ava'`)
	g.exec(`UPDATE users SET email='riley.old@example.edu', active=0 WHERE id='user-riley'`)
	g.exec(`UPDATE users SET email='marcus.old@example.edu' WHERE id='user-marcus'`)
	member := func(id, first, uw, personal string, former int) {
		g.exec(`INSERT INTO members_mirror(person_id,first_name,last_name,uw_email,join_date,has_been_officer,record_json) VALUES(?,?,'Test',?,'2024-01-01',?,?)`, id, first, uw, former,
			fmt.Sprintf(`{"person_id":%q,"first_name":%q,"last_name":"Test","uw_email":%q,"personal_email":%q,"join_date":"2024-01-01","has_been_cseed_officer":%d}`, id, first, uw, personal, former))
	}
	member("m-old", "Old", "Old@example.edu", "old.home@example.com", 1)
	member("m-plain", "Plain", "plain@example.edu", "", 0)
	member("m-marcus", "Marcus", "marcus.old@example.edu", "marcus.home@example.com", 1) // an officer now
	r := g.mustOK(g.post("/api/invite-groups", groupBody([]map[string]any{
		person("Ava", "ava.old@example.edu"), person("Riley", "riley.old@example.edu"), person("Old", "old@example.edu"), person("Old Home", "old.home@example.com"),
		person("Plain", "plain@example.edu"), person("Marcus Home", "marcus.home@example.com"),
	}), g.boss()))
	got := skippedReasons(r)
	want := map[string]string{"ava.old@example.edu": "officer", "riley.old@example.edu": "account_off", "old@example.edu": "former_member", "old.home@example.com": "former_member"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("skipped = %v\nwant %v", got, want)
	}
	// Fixing an email is refused for the same reasons, next to the field.
	for i := range r.list("group", "people") {
		if r.str("group", "people", i, "name") != "Plain" {
			continue
		}
		for email, msg := range map[string]string{"ava.old@example.edu": "An officer already has this email", "old@example.edu": "marked as a former officer"} {
			res := g.do("PATCH", "/api/invite-groups/"+r.str("group", "id")+"/people/"+r.str("group", "people", i, "id"), map[string]any{"email": email}, g.boss())
			if res.Status != http.StatusBadRequest || !strings.Contains(string(res.Raw), msg) {
				t.Errorf("%s: %d %s", email, res.Status, res.Raw)
			}
		}
	}
}
